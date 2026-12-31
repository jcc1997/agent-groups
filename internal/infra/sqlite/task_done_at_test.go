package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

// taskDoneAt reads done_at and done_source straight from the row.
func taskDoneAt(t *testing.T, db *DB, id string) (doneAt, doneSource any) {
	t.Helper()
	if err := db.QueryRow(`SELECT done_at, done_source FROM tasks WHERE id = ?`, id).Scan(&doneAt, &doneSource); err != nil {
		t.Fatalf("read done columns for %s: %v", id, err)
	}
	return doneAt, doneSource
}

func TestTaskDoneAtFollowsStatusTransitions(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "p_done")
	seedTaskT3Issue(t, store, "p_done", "i_done")

	task := shared.Task{ID: "t_done", IssueID: "i_done", Title: "T", Status: shared.TaskInProgress, DependsOn: "[]",
		CreatedAt: "2026-12-31T01:00:00Z", UpdatedAt: "2026-12-31T01:00:00Z"}
	if err := store.CreateTask(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}

	// Entering done stamps done_at with the transition time, recorded source.
	task.Status = shared.TaskDone
	task.UpdatedAt = "2026-12-31T02:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("update to done: %v", err)
	}
	got, ok, err := store.GetTask(ctx, "t_done")
	if err != nil || !ok {
		t.Fatalf("get task: ok=%v err=%v", ok, err)
	}
	if got.DoneAt != "2026-12-31T02:00:00Z" || got.DoneSource != "recorded" {
		t.Fatalf("after done: doneAt=%q source=%q", got.DoneAt, got.DoneSource)
	}

	// Editing other fields while done keeps the original done_at.
	task.Title = "T renamed"
	task.UpdatedAt = "2026-12-31T05:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("edit while done: %v", err)
	}
	got, _, _ = store.GetTask(ctx, "t_done")
	if got.DoneAt != "2026-12-31T02:00:00Z" || got.DoneSource != "recorded" {
		t.Fatalf("done_at changed by an edit: doneAt=%q source=%q", got.DoneAt, got.DoneSource)
	}

	// Leaving done clears both columns.
	task.Status = shared.TaskInProgress
	task.UpdatedAt = "2026-12-31T06:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, _, _ = store.GetTask(ctx, "t_done")
	if got.DoneAt != "" || got.DoneSource != "" {
		t.Fatalf("after reopen: doneAt=%q source=%q, want cleared", got.DoneAt, got.DoneSource)
	}

	// Completing again stamps a new done_at.
	task.Status = shared.TaskDone
	task.UpdatedAt = "2026-12-31T07:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("second done: %v", err)
	}
	got, _, _ = store.GetTask(ctx, "t_done")
	if got.DoneAt != "2026-12-31T07:00:00Z" || got.DoneSource != "recorded" {
		t.Fatalf("second done: doneAt=%q source=%q", got.DoneAt, got.DoneSource)
	}
}

func TestTaskCreatedDoneStampsDoneAt(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "p_cd")
	seedTaskT3Issue(t, store, "p_cd", "i_cd")

	for _, numbered := range []bool{false, true} {
		id := "t_cd_plain"
		number := 0
		if numbered {
			id, number = "t_cd_numbered", 7
		}
		if err := store.CreateTask(ctx, shared.Task{ID: id, IssueID: "i_cd", Number: number, Title: "T", Status: shared.TaskDone,
			DependsOn: "[]", CreatedAt: "2026-12-31T01:00:00Z", UpdatedAt: "2026-12-31T01:30:00Z"}); err != nil {
			t.Fatalf("create done task %s: %v", id, err)
		}
		got, _, _ := store.GetTask(ctx, id)
		if got.DoneAt != "2026-12-31T01:30:00Z" || got.DoneSource != "recorded" {
			t.Fatalf("%s: doneAt=%q source=%q", id, got.DoneAt, got.DoneSource)
		}
	}
}

func TestTaskDoneAtBackfillFromAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	// Build a v104 database (everything before the done_at migration).
	var pre []migration
	for _, m := range migrations {
		if m.version <= 104 {
			pre = append(pre, m)
		}
	}
	if pre[len(pre)-1].version != 104 {
		t.Fatalf("expected v104 to be the last pre-done_at migration, got v%d", pre[len(pre)-1].version)
	}
	db, err := openWithMigrations(path, pre)
	if err != nil {
		t.Fatalf("open v104: %v", err)
	}
	store := db.NewStore()
	seedTaskT3Project(t, store, "p_bf")
	seedTaskT3Issue(t, store, "p_bf", "i_bf")
	// All seeded tasks carry an updated_at that must never become done_at.
	for _, id := range []string{"t_complete", "t_status", "t_none", "t_open"} {
		if _, err := db.Exec(`INSERT INTO tasks (id, issue_id, project_id, number, title, status, depends_on, created_at, updated_at)
			VALUES (?, 'i_bf', 'p_bf', 0, ?, ?, '[]', '2026-12-01T00:00:00Z', '2026-12-31T23:00:00Z')`,
			id, id, shared.TaskInProgress); err != nil {
			t.Fatalf("seed task %s: %v", id, err)
		}
	}
	if _, err := db.Exec(`UPDATE tasks SET status = 'done' WHERE id IN ('t_complete', 't_status', 't_none')`); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	audits := []struct{ action, target, detail, at string }{
		// t_complete: task.complete wins over an earlier status=done audit.
		{"task.status", "t_complete", `{"status":"done"}`, "2026-12-31T08:00:00Z"},
		{"task.complete", "t_complete", `{}`, "2026-12-31T10:00:00Z"},
		// t_status: no task.complete, earliest status=done from task.status.
		{"task.update", "t_status", `{"status":"in_progress"}`, "2026-12-31T06:00:00Z"},
		{"task.status", "t_status", `{"status":"done"}`, "2026-12-31T09:30:00Z"},
		{"task.status", "t_status", `{"status":"done"}`, "2026-12-31T11:00:00Z"},
		// t_none: done but no done audit at all; updated_at must not be used.
		{"task.status", "t_none", `{"status":"in_progress"}`, "2026-12-31T07:00:00Z"},
		// t_open: a done audit exists but the task is not done now.
		{"task.status", "t_open", `{"status":"done"}`, "2026-12-31T05:00:00Z"},
	}
	for _, a := range audits {
		if _, err := db.Exec(`INSERT INTO audit_log (actor_id, action, target, detail, created_at) VALUES ('x', ?, ?, ?, ?)`,
			a.action, a.target, a.detail, a.at); err != nil {
			t.Fatalf("seed audit %s: %v", a.action, err)
		}
	}
	_ = db.Close()

	db, err = openWithMigrations(path, migrations)
	if err != nil {
		t.Fatalf("migrate to done_at: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}

	cases := map[string]struct {
		at, source any
	}{
		"t_complete": {"2026-12-31T10:00:00Z", "audit"},
		"t_status":   {"2026-12-31T09:30:00Z", "audit"},
		"t_none":     {nil, nil},
		"t_open":     {nil, nil},
	}
	for id, want := range cases {
		at, source := taskDoneAt(t, db, id)
		if at != want.at || source != want.source {
			t.Fatalf("%s: done_at=%v source=%v, want %v/%v", id, at, source, want.at, want.source)
		}
	}
}
