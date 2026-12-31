package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestTaskAnchorColumnsAndRoundTrip covers the #85 T1 anchor storage: the
// nullable anchor columns exist after migration, CreateTask/GetTask/ListTasks
// round-trip them, legacy (unset) values stay NULL/empty, and UpdateTask can
// write anchors back (used later by dispatch anchoring).
func TestTaskAnchorColumnsAndRoundTrip(t *testing.T) {
	db, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "proj-anchor")
	seedTaskT3Issue(t, store, "proj-anchor", "iss-anchor")
	now := "2026-01-01T00:00:00Z"

	// The migration adds nullable TEXT columns with no NOT NULL / default.
	want := map[string]bool{}
	for _, name := range []string{"thread_root_id", "dispatch_message_id", "dispatch_room_id"} {
		want[name] = false
	}
	rows, err := db.Query(`PRAGMA table_info(tasks)`)
	if err != nil {
		t.Fatalf("table_info(tasks): %v", err)
	}
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		if _, ok := want[name]; !ok {
			continue
		}
		want[name] = true
		if notnull != 0 {
			t.Fatalf("column %s is NOT NULL, want nullable", name)
		}
		if dflt.Valid {
			t.Fatalf("column %s default = %q, want NULL default", name, dflt.String)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info rows: %v", err)
	}
	_ = rows.Close()
	for name, found := range want {
		if !found {
			t.Fatalf("tasks table missing anchor column %s", name)
		}
	}

	// Task without anchors: stored as NULL and read back as empty strings.
	legacy := shared.Task{ID: "t-legacy", IssueID: "iss-anchor", Title: "legacy task", CreatedAt: now, UpdatedAt: now}
	if err := store.CreateTask(ctx, legacy); err != nil {
		t.Fatalf("create legacy task: %v", err)
	}
	gotLegacy, ok, err := store.GetTask(ctx, "t-legacy")
	if err != nil || !ok {
		t.Fatalf("get legacy task: ok=%v err=%v", ok, err)
	}
	if gotLegacy.ThreadRootID != "" || gotLegacy.DispatchMessageID != "" || gotLegacy.DispatchRoomID != "" {
		t.Fatalf("legacy task anchors = %+v, want empty", gotLegacy)
	}
	var rawRoot, rawDispatchMsg, rawDispatchRoom sql.NullString
	if err := db.QueryRow(`SELECT thread_root_id, dispatch_message_id, dispatch_room_id FROM tasks WHERE id = ?`, "t-legacy").
		Scan(&rawRoot, &rawDispatchMsg, &rawDispatchRoom); err != nil {
		t.Fatalf("read raw legacy anchors: %v", err)
	}
	if rawRoot.Valid || rawDispatchMsg.Valid || rawDispatchRoom.Valid {
		t.Fatalf("legacy anchor columns should be NULL: %+v/%+v/%+v", rawRoot, rawDispatchMsg, rawDispatchRoom)
	}

	// Anchored task: CreateTask writes all three; GetTask/ListTasks/
	// ListTasksByOwner return them.
	anchored := shared.Task{
		ID: "t-anchored", IssueID: "iss-anchor", Title: "anchored task",
		OwnerAgentID: "ag-worker", Status: shared.TaskInProgress,
		ThreadRootID: "msg_root", DispatchMessageID: "msg_dispatch", DispatchRoomID: "room_office",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateTask(ctx, anchored); err != nil {
		t.Fatalf("create anchored task: %v", err)
	}
	got, ok, err := store.GetTask(ctx, "t-anchored")
	if err != nil || !ok {
		t.Fatalf("get anchored task: ok=%v err=%v", ok, err)
	}
	if got.ThreadRootID != "msg_root" || got.DispatchMessageID != "msg_dispatch" || got.DispatchRoomID != "room_office" {
		t.Fatalf("GetTask anchors = %q/%q/%q", got.ThreadRootID, got.DispatchMessageID, got.DispatchRoomID)
	}
	listed, err := store.ListTasks(ctx, "iss-anchor")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("ListTasks len = %d, want 2", len(listed))
	}
	byID := map[string]shared.Task{}
	for _, task := range listed {
		byID[task.ID] = task
	}
	if l := byID["t-anchored"]; l.ThreadRootID != "msg_root" || l.DispatchMessageID != "msg_dispatch" || l.DispatchRoomID != "room_office" {
		t.Fatalf("ListTasks anchors = %q/%q/%q", l.ThreadRootID, l.DispatchMessageID, l.DispatchRoomID)
	}
	if l := byID["t-legacy"]; l.ThreadRootID != "" || l.DispatchMessageID != "" || l.DispatchRoomID != "" {
		t.Fatalf("ListTasks legacy anchors = %+v, want empty", l)
	}
	owned, err := store.ListTasksByOwner(ctx, "ag-worker")
	if err != nil {
		t.Fatalf("ListTasksByOwner: %v", err)
	}
	if len(owned) != 1 || owned[0].ThreadRootID != "msg_root" || owned[0].DispatchMessageID != "msg_dispatch" || owned[0].DispatchRoomID != "room_office" {
		t.Fatalf("ListTasksByOwner anchors = %+v", owned)
	}

	// UpdateTask persists anchor changes (write-back path for #85 T2) and can
	// clear them back to NULL.
	got.ThreadRootID, got.DispatchMessageID, got.DispatchRoomID = "msg_root2", "msg_dispatch2", "room_office2"
	got.UpdatedAt = "2026-01-02T00:00:00Z"
	if err := store.UpdateTask(ctx, got); err != nil {
		t.Fatalf("UpdateTask set anchors: %v", err)
	}
	reloaded, _, _ := store.GetTask(ctx, "t-anchored")
	if reloaded.ThreadRootID != "msg_root2" || reloaded.DispatchMessageID != "msg_dispatch2" || reloaded.DispatchRoomID != "room_office2" {
		t.Fatalf("after UpdateTask anchors = %q/%q/%q", reloaded.ThreadRootID, reloaded.DispatchMessageID, reloaded.DispatchRoomID)
	}
	reloaded.ThreadRootID, reloaded.DispatchMessageID, reloaded.DispatchRoomID = "", "", ""
	if err := store.UpdateTask(ctx, reloaded); err != nil {
		t.Fatalf("UpdateTask clear anchors: %v", err)
	}
	cleared, _, _ := store.GetTask(ctx, "t-anchored")
	if cleared.ThreadRootID != "" || cleared.DispatchMessageID != "" || cleared.DispatchRoomID != "" {
		t.Fatalf("cleared anchors = %+v, want empty", cleared)
	}
	if err := db.QueryRow(`SELECT thread_root_id, dispatch_message_id, dispatch_room_id FROM tasks WHERE id = ?`, "t-anchored").
		Scan(&rawRoot, &rawDispatchMsg, &rawDispatchRoom); err != nil {
		t.Fatalf("read raw cleared anchors: %v", err)
	}
	if rawRoot.Valid || rawDispatchMsg.Valid || rawDispatchRoom.Valid {
		t.Fatalf("cleared anchor columns should be NULL: %+v/%+v/%+v", rawRoot, rawDispatchMsg, rawDispatchRoom)
	}
}

// TestMigrationAddsTaskAnchorColumnsToV100 covers upgrading an existing v100
// database: the task-anchor migration adds the columns and old task rows read back
// with empty anchors (NULL), not blocked.
func TestMigrationAddsTaskAnchorColumnsToV100(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	ctx := context.Background()
	now := "2026-01-01T00:00:00Z"

	// Build a v100 database (base schema only) with an existing task row.
	db, err := openWithMigrations(path, nil)
	if err != nil {
		t.Fatalf("open v100: %v", err)
	}
	if v, _ := db.SchemaVersion(); v != BaseVersion {
		t.Fatalf("v100 user_version = %d, want %d", v, BaseVersion)
	}
	store := db.NewStore()
	if err := store.CreateProject(ctx, shared.Project{ID: "proj-old", Name: "old", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create proj-old: %v", err)
	}
	if err := store.CreateIssue(ctx, shared.Issue{ID: "iss-old", ProjectID: "proj-old", Title: "old issue", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create iss-old: %v", err)
	}
	// Insert the legacy row with v100 SQL: the new CreateTask already writes
	// the anchor columns (added by a later migration), which do not exist yet
	// on this database.
	if _, err := db.Exec(`INSERT INTO tasks (id, issue_id, project_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, created_at, updated_at)
		VALUES ('t-old', 'iss-old', 'proj-old', 1, 'old task', '', '', '', 'backlog', NULL, '', '', '[]', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert t-old (v100): %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close v100: %v", err)
	}

	// Open() applies the pending migrations (including the task-anchor one).
	db2, err := Open(path)
	if err != nil {
		t.Fatalf("open upgrade: %v", err)
	}
	defer func() { _ = db2.Close() }()
	if v, _ := db2.SchemaVersion(); v != LatestVersion {
		t.Fatalf("upgraded user_version = %d, want %d", v, LatestVersion)
	}
	if LatestVersion < 101 {
		t.Fatalf("LatestVersion = %d, want >= 101 (post-release migrations exist)", LatestVersion)
	}
	store2 := db2.NewStore()
	got, ok, err := store2.GetTask(ctx, "t-old")
	if err != nil || !ok {
		t.Fatalf("get old task after migration: ok=%v err=%v", ok, err)
	}
	if got.Title != "old task" || got.ThreadRootID != "" || got.DispatchMessageID != "" || got.DispatchRoomID != "" {
		t.Fatalf("old task after migration = %+v, want intact with empty anchors", got)
	}
	var root, dispatchMsg, dispatchRoom sql.NullString
	if err := db2.QueryRow(`SELECT thread_root_id, dispatch_message_id, dispatch_room_id FROM tasks WHERE id = ?`, "t-old").
		Scan(&root, &dispatchMsg, &dispatchRoom); err != nil {
		t.Fatalf("read raw old anchors: %v", err)
	}
	if root.Valid || dispatchMsg.Valid || dispatchRoom.Valid {
		t.Fatalf("old row anchor columns should be NULL: %+v/%+v/%+v", root, dispatchMsg, dispatchRoom)
	}
}
