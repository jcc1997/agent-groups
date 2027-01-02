package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func openPatrolTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "patrol.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.NewStore()
}

func TestPatrolMigrationV109(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "patrol-mig.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	v, err := db.SchemaVersion()
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if v != LatestVersion || v < 109 {
		t.Fatalf("user_version = %d, want %d (>= 109)", v, LatestVersion)
	}
	for _, want := range []struct{ kind, name string }{
		{"table", "patrol_state"},
		{"table", "patrol_runs"},
		{"index", "idx_patrol_state_target"},
		{"index", "idx_patrol_runs_status"},
	} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = ? AND name = ?`, want.kind, want.name).Scan(&name); err != nil {
			t.Fatalf("%s %s missing: %v", want.kind, want.name, err)
		}
	}
}

func TestPatrolStateUpsertListDelete(t *testing.T) {
	store := openPatrolTestStore(t)
	ctx := context.Background()

	// Insert a few rows out of key order so List ordering is exercised.
	initial := []shared.PatrolState{
		{
			Key: "task_stale:task-b", Rule: "task_stale", SubjectID: "task-b",
			TargetAgentID: "leader-a", FirstSeenAt: "2026-01-01T00:00:00Z",
			LastNotifiedAt: "2026-01-01T00:00:00Z", NotifyCount: 1,
			UpdatedAt: "2026-01-01T00:00:00Z",
		},
		{
			Key: "task_idle:task-a", Rule: "task_idle", SubjectID: "task-a",
			TargetAgentID: "leader-a", FirstSeenAt: "2026-01-01T00:05:00Z",
			LastNotifiedAt: "2026-01-01T00:05:00Z", NotifyCount: 1,
			UpdatedAt: "2026-01-01T00:05:00Z",
		},
		{
			Key: "pending_overdue:msg-1", Rule: "pending_overdue", SubjectID: "msg-1",
			TargetAgentID: "cos", FirstSeenAt: "2026-01-01T00:10:00Z",
			LastNotifiedAt: "2026-01-01T00:10:00Z", NotifyCount: 2,
			UpdatedAt: "2026-01-01T00:10:00Z",
		},
	}
	for _, s := range initial {
		if err := store.UpsertPatrolState(ctx, s); err != nil {
			t.Fatalf("UpsertPatrolState(%s): %v", s.Key, err)
		}
	}

	list, err := store.ListPatrolStates(ctx)
	if err != nil {
		t.Fatalf("ListPatrolStates: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("ListPatrolStates = %d, want 3", len(list))
	}
	// Ordered by key ascending.
	if list[0].Key != "pending_overdue:msg-1" || list[1].Key != "task_idle:task-a" || list[2].Key != "task_stale:task-b" {
		t.Fatalf("ListPatrolStates order = %s,%s,%s", list[0].Key, list[1].Key, list[2].Key)
	}

	// Upsert overwrites the existing row (no duplicate) and updates count.
	updated := shared.PatrolState{
		Key: "task_idle:task-a", Rule: "task_idle", SubjectID: "task-a",
		TargetAgentID: "leader-b", FirstSeenAt: "2026-01-01T00:05:00Z",
		LastNotifiedAt: "2026-01-01T01:05:00Z", NotifyCount: 3,
		UpdatedAt: "2026-01-01T01:05:00Z",
	}
	if err := store.UpsertPatrolState(ctx, updated); err != nil {
		t.Fatalf("UpsertPatrolState(overwrite): %v", err)
	}
	list, err = store.ListPatrolStates(ctx)
	if err != nil {
		t.Fatalf("ListPatrolStates after upsert: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("ListPatrolStates after overwrite = %d, want 3 (no duplicate)", len(list))
	}
	if list[1] != updated {
		t.Fatalf("overwritten row = %+v, want %+v", list[1], updated)
	}

	// Delete multiple keys.
	if err := store.DeletePatrolStates(ctx, []string{"task_idle:task-a", "pending_overdue:msg-1"}); err != nil {
		t.Fatalf("DeletePatrolStates: %v", err)
	}
	list, err = store.ListPatrolStates(ctx)
	if err != nil {
		t.Fatalf("ListPatrolStates after delete: %v", err)
	}
	if len(list) != 1 || list[0].Key != "task_stale:task-b" {
		t.Fatalf("ListPatrolStates after delete = %+v, want only task_stale:task-b", list)
	}

	// Empty delete is a no-op.
	if err := store.DeletePatrolStates(ctx, nil); err != nil {
		t.Fatalf("DeletePatrolStates(empty): %v", err)
	}
	list, err = store.ListPatrolStates(ctx)
	if err != nil {
		t.Fatalf("ListPatrolStates after empty delete: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("DeletePatrolStates(empty) removed rows: %+v", list)
	}
}

func TestPatrolRunCreateGetUpdateList(t *testing.T) {
	store := openPatrolTestStore(t)
	ctx := context.Background()

	runs := []shared.PatrolRun{
		{
			ID: "run-1", Kind: "release", Name: "alpha.26", Status: shared.PatrolRunRunning,
			Note: "started", URL: "https://example.test/pr/1",
			StartedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
		},
		{
			ID: "run-2", Kind: "verify", Name: "verify.md", Status: shared.PatrolRunFailed,
			Note: "bad", StartedAt: "2026-01-01T02:00:00Z", UpdatedAt: "2026-01-01T02:10:00Z",
			FinishedAt: "2026-01-01T02:10:00Z",
		},
		{
			ID: "run-3", Kind: "release", Name: "alpha.27", Status: shared.PatrolRunPassed,
			StartedAt: "2026-01-01T01:00:00Z", UpdatedAt: "2026-01-01T01:30:00Z",
			FinishedAt: "2026-01-01T01:30:00Z",
		},
		{
			ID: "run-0", Kind: "release", Name: "alpha.26", Status: shared.PatrolRunRunning,
			StartedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
		},
	}
	for _, r := range runs {
		if err := store.CreatePatrolRun(ctx, r); err != nil {
			t.Fatalf("CreatePatrolRun(%s): %v", r.ID, err)
		}
	}

	got, ok, err := store.GetPatrolRun(ctx, "run-1")
	if err != nil || !ok {
		t.Fatalf("GetPatrolRun(run-1) ok=%v err=%v", ok, err)
	}
	if got != runs[0] {
		t.Fatalf("GetPatrolRun(run-1) = %+v, want %+v", got, runs[0])
	}
	if _, ok, err := store.GetPatrolRun(ctx, "missing"); err != nil || ok {
		t.Fatalf("GetPatrolRun(missing) ok=%v err=%v, want not found", ok, err)
	}

	// Update mutable fields.
	got.Status = shared.PatrolRunPassed
	got.Note = "done"
	got.UpdatedAt = "2026-01-01T00:20:00Z"
	got.FinishedAt = "2026-01-01T00:20:00Z"
	if err := store.UpdatePatrolRun(ctx, got); err != nil {
		t.Fatalf("UpdatePatrolRun: %v", err)
	}
	after, ok, err := store.GetPatrolRun(ctx, "run-1")
	if err != nil || !ok {
		t.Fatalf("GetPatrolRun after update ok=%v err=%v", ok, err)
	}
	if after != got {
		t.Fatalf("after update = %+v, want %+v", after, got)
	}

	// All runs ordered by started_at DESC, then id.
	all, err := store.ListPatrolRuns(ctx, "")
	if err != nil {
		t.Fatalf("ListPatrolRuns(all): %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("ListPatrolRuns(all) = %d, want 4", len(all))
	}
	wantOrder := []string{"run-2", "run-3", "run-0", "run-1"} // run-0/run-1 tie -> id ASC
	for i, id := range wantOrder {
		if all[i].ID != id {
			t.Fatalf("ListPatrolRuns order[%d] = %s, want %s (all=%v)", i, all[i].ID, id, idsOfRuns(all))
		}
	}

	// Status filter.
	running, err := store.ListPatrolRuns(ctx, shared.PatrolRunRunning)
	if err != nil {
		t.Fatalf("ListPatrolRuns(running): %v", err)
	}
	if len(running) != 1 || running[0].ID != "run-0" {
		t.Fatalf("ListPatrolRuns(running) = %v, want only run-0", idsOfRuns(running))
	}
	failed, err := store.ListPatrolRuns(ctx, shared.PatrolRunFailed)
	if err != nil {
		t.Fatalf("ListPatrolRuns(failed): %v", err)
	}
	if len(failed) != 1 || failed[0].ID != "run-2" {
		t.Fatalf("ListPatrolRuns(failed) = %v, want only run-2", idsOfRuns(failed))
	}
}

func idsOfRuns(runs []shared.PatrolRun) []string {
	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.ID
	}
	return ids
}
