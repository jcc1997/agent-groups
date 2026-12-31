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

// A task already done with no recorded completion time (a legacy row) must stay
// without one when it is edited: only a real transition into done stamps.
func TestTaskLegacyDoneEditKeepsDoneAtEmpty(t *testing.T) {
	db, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "p_legacy")
	seedTaskT3Issue(t, store, "p_legacy", "i_legacy")

	task := shared.Task{ID: "t_legacy", IssueID: "i_legacy", Title: "Legacy", Status: shared.TaskDone, DependsOn: "[]",
		CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"}
	if err := store.CreateTask(ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}
	// Simulate a legacy done row that predates done_at.
	if _, err := db.Exec(`UPDATE tasks SET done_at = NULL, done_source = NULL WHERE id = 't_legacy'`); err != nil {
		t.Fatalf("clear done_at: %v", err)
	}

	task.Title = "Legacy renamed"
	task.UpdatedAt = "2026-12-31T09:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("edit legacy done task: %v", err)
	}
	at, source := taskDoneAt(t, db, "t_legacy")
	if at != nil || source != nil {
		t.Fatalf("legacy done edit wrote done_at=%v source=%v, want NULL/NULL", at, source)
	}

	// Leaving and re-entering done is a real transition and stamps again.
	task.Status = shared.TaskInProgress
	task.UpdatedAt = "2026-12-31T10:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("reopen legacy: %v", err)
	}
	task.Status = shared.TaskDone
	task.UpdatedAt = "2026-12-31T11:00:00Z"
	if err := store.UpdateTask(ctx, task); err != nil {
		t.Fatalf("complete again: %v", err)
	}
	at, source = taskDoneAt(t, db, "t_legacy")
	if at != "2026-12-31T11:00:00Z" || source != "recorded" {
		t.Fatalf("after re-completing: done_at=%v source=%v", at, source)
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

// Backfill rules for migration v107, against audit rows seeded at v106.
func TestTaskDoneAtBackfillFromAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	var pre []migration
	for _, m := range migrations {
		if m.version <= 106 {
			pre = append(pre, m)
		}
	}
	if pre[len(pre)-1].version != 106 {
		t.Fatalf("expected v106 to be the last pre-done_at migration, got v%d", pre[len(pre)-1].version)
	}
	db, err := openWithMigrations(path, pre)
	if err != nil {
		t.Fatalf("open v106: %v", err)
	}
	store := db.NewStore()
	seedTaskT3Project(t, store, "p_bf")
	seedTaskT3Issue(t, store, "p_bf", "i_bf")
	tasks := []string{"t_complete", "t_reopen", "t_status", "t_title", "t_noise", "t_badjson", "t_none", "t_open"}
	// Every seeded task has an updated_at that must never become done_at.
	for _, id := range tasks {
		if _, err := db.Exec(`INSERT INTO tasks (id, issue_id, project_id, number, title, status, depends_on, created_at, updated_at)
			VALUES (?, 'i_bf', 'p_bf', 0, ?, ?, '[]', '2026-12-01T00:00:00Z', '2026-12-31T23:00:00Z')`,
			id, id, shared.TaskInProgress); err != nil {
			t.Fatalf("seed task %s: %v", id, err)
		}
	}
	for _, id := range []string{"t_complete", "t_reopen", "t_status", "t_title", "t_noise", "t_badjson", "t_none"} {
		if _, err := db.Exec(`UPDATE tasks SET status = 'done' WHERE id = ?`, id); err != nil {
			t.Fatalf("mark done: %v", err)
		}
	}
	audits := []struct{ action, target, detail, at string }{
		// t_complete: task.complete always counts as a transition into done.
		{"task.status", "t_complete", `{"status":"done","fromStatus":"in_progress"}`, "2026-12-31T08:00:00Z"},
		{"task.complete", "t_complete", `{}`, "2026-12-31T10:00:00Z"},
		// t_reopen: done, reopened, done again: the latest real transition wins.
		{"task.status", "t_reopen", `{"status":"done","fromStatus":"in_progress"}`, "2026-12-31T09:00:00Z"},
		{"task.status", "t_reopen", `{"status":"in_progress","fromStatus":"done"}`, "2026-12-31T10:00:00Z"},
		{"task.status", "t_reopen", `{"status":"done","fromStatus":"in_progress"}`, "2026-12-31T11:00:00Z"},
		// t_status: a done -> done audit is not a transition; the real one wins.
		{"task.status", "t_status", `{"status":"done","fromStatus":"done"}`, "2026-12-31T12:00:00Z"},
		{"task.status", "t_status", `{"status":"done","fromStatus":"in_progress"}`, "2026-12-31T09:30:00Z"},
		// t_title: only the status change counts; a later title edit does not.
		{"task.update", "t_title", `{"changed":["status"],"changes":{"status":{"from":"in_progress","to":"done"}}}`, "2026-12-31T06:30:00Z"},
		{"task.update", "t_title", `{"changed":["title"],"changes":{"title":{"from":"a","to":"b"}}}`, "2026-12-31T13:00:00Z"},
		// t_noise: a done -> done task.update and a done -> done task.status only.
		{"task.update", "t_noise", `{"changed":["status"],"changes":{"status":{"from":"done","to":"done"}}}`, "2026-12-31T07:30:00Z"},
		{"task.status", "t_noise", `{"status":"done","fromStatus":"done"}`, "2026-12-31T07:40:00Z"},
		// t_badjson: an invalid detail must not fail the migration; the valid complete wins.
		{"task.status", "t_badjson", `{not json`, "2026-12-31T05:00:00Z"},
		{"task.complete", "t_badjson", `{}`, "2026-12-31T14:00:00Z"},
		// t_none: done with no proof at all; updated_at must not be used.
		{"task.status", "t_none", `{"status":"in_progress","fromStatus":"backlog"}`, "2026-12-31T07:00:00Z"},
		// t_open: a real done transition exists but the task is open now.
		{"task.status", "t_open", `{"status":"done","fromStatus":"in_progress"}`, "2026-12-31T05:00:00Z"},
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
		t.Fatalf("migrate to done_at (invalid JSON must not fail it): %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}

	cases := map[string]struct {
		at, source any
	}{
		"t_complete": {"2026-12-31T10:00:00Z", "audit"},
		"t_reopen":   {"2026-12-31T11:00:00Z", "audit"},
		"t_status":   {"2026-12-31T09:30:00Z", "audit"},
		"t_title":    {"2026-12-31T06:30:00Z", "audit"},
		"t_noise":    {nil, nil},
		"t_badjson":  {"2026-12-31T14:00:00Z", "audit"},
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
