package sqlite

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
)

func openTaskT3TestStore(t *testing.T) (*DB, *Store) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "task-t3.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, db.NewStore()
}

func seedTaskT3Project(t *testing.T, store *Store, projectID string) {
	t.Helper()
	ctx := context.Background()
	now := "2026-01-01T00:00:00Z"
	if err := store.CreateProject(ctx, shared.Project{ID: projectID, Name: projectID, Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create project %s: %v", projectID, err)
	}
}

func seedTaskT3Issue(t *testing.T, store *Store, projectID, issueID string) {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	if err := store.CreateIssue(context.Background(), shared.Issue{ID: issueID, ProjectID: projectID, Title: "issue", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create issue %s: %v", issueID, err)
	}
}

func TestTaskT3NumbersFieldsDefaultsAndRoundTrip(t *testing.T) {
	db, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "proj-a")
	seedTaskT3Project(t, store, "proj-b")
	seedTaskT3Issue(t, store, "proj-a", "iss-a1")
	seedTaskT3Issue(t, store, "proj-a", "iss-a2")
	seedTaskT3Issue(t, store, "proj-b", "iss-b1")
	now := "2026-01-01T00:00:00Z"

	// Direct store.CreateTask with Number=0 auto-numbers per project from 1
	// and fills defaults for the new columns.
	for _, tc := range []struct{ id, issue string }{
		{"task-a1", "iss-a1"}, {"task-a2", "iss-a2"}, {"task-b1", "iss-b1"},
	} {
		if err := store.CreateTask(ctx, shared.Task{
			ID: tc.id, IssueID: tc.issue, Title: "task " + tc.id, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create %s: %v", tc.id, err)
		}
	}
	a1, ok, err := store.GetTask(ctx, "task-a1")
	if err != nil || !ok {
		t.Fatalf("get task-a1: ok=%v err=%v", ok, err)
	}
	if a1.Number != 1 || a1.Status != shared.TaskBacklog || a1.Description != "" ||
		a1.CompletionCriteria != "" || a1.Brief != "" || a1.Branch != "" || a1.MRURL != "" ||
		a1.DependsOn != "[]" || len(a1.DependsOnIDs) != 0 || a1.OwnerAgentID != "" {
		t.Fatalf("defaults = %+v", a1)
	}
	a2, _, _ := store.GetTask(ctx, "task-a2")
	b1, _, _ := store.GetTask(ctx, "task-b1")
	if a2.Number != 2 || b1.Number != 1 {
		t.Fatalf("project-local task numbers: a2=%d b1=%d, want 2/1", a2.Number, b1.Number)
	}

	// New fields round-trip through CreateTask/GetTask/ListTasks/ListTasksByOwner.
	full := shared.Task{
		ID: "task-a3", IssueID: "iss-a1", Number: 9, Title: "full task",
		Description: "legacy description", CompletionCriteria: "tests pass and review done",
		Brief: "## Brief\n\nImplement it.", Status: shared.TaskDone, OwnerAgentID: "worker-1",
		Branch: "feat/t3", MRURL: "https://example.invalid/mr/3",
		DependsOnIDs: []string{"task-a1", "task-a2"}, CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateTask(ctx, full); err != nil {
		t.Fatalf("create full: %v", err)
	}
	got, ok, err := store.GetTask(ctx, "task-a3")
	if err != nil || !ok || got.Number != 9 || got.Title != "full task" || got.Description != "legacy description" ||
		got.CompletionCriteria != "tests pass and review done" || got.Brief != "## Brief\n\nImplement it." ||
		got.Status != shared.TaskDone || got.OwnerAgentID != "worker-1" || got.Branch != "feat/t3" ||
		got.MRURL != "https://example.invalid/mr/3" || got.DependsOn != `["task-a1","task-a2"]` ||
		len(got.DependsOnIDs) != 2 || got.DependsOnIDs[0] != "task-a1" || got.DependsOnIDs[1] != "task-a2" {
		t.Fatalf("full roundtrip = %+v ok=%v err=%v", got, ok, err)
	}
	list, err := store.ListTasks(ctx, "iss-a1")
	if err != nil || len(list) != 2 || list[0].Number != 1 || list[1].Number != 9 {
		t.Fatalf("list tasks ordered = %+v err=%v", list, err)
	}
	owned, err := store.ListTasksByOwner(ctx, "worker-1")
	if err != nil || len(owned) != 1 || owned[0].ID != "task-a3" || len(owned[0].DependsOnIDs) != 2 {
		t.Fatalf("list tasks by owner = %+v err=%v", owned, err)
	}

	// UpdateTask persists the new fields and dependency list.
	got.Brief = "updated brief"
	got.CompletionCriteria = "updated criteria"
	got.Description = ""
	got.Status = shared.TaskInProgress
	got.Branch = "feat/t3-v2"
	got.MRURL = ""
	got.DependsOn = ""
	got.DependsOnIDs = []string{"task-a2"}
	got.UpdatedAt = "2026-01-02T00:00:00Z"
	if err := store.UpdateTask(ctx, got); err != nil {
		t.Fatalf("update task: %v", err)
	}
	after, _, _ := store.GetTask(ctx, "task-a3")
	if after.Number != 9 || after.Brief != "updated brief" || after.CompletionCriteria != "updated criteria" ||
		after.Description != "" || after.Status != shared.TaskInProgress || after.Branch != "feat/t3-v2" ||
		after.MRURL != "" || after.DependsOn != `["task-a2"]` || len(after.DependsOnIDs) != 1 || after.DependsOnIDs[0] != "task-a2" {
		t.Fatalf("updated task = %+v", after)
	}

	// Malformed legacy depends_on reads tolerate as empty rather than failing.
	if _, err := db.Exec(`UPDATE tasks SET depends_on = 'not-json' WHERE id = ?`, "task-a2"); err != nil {
		t.Fatalf("corrupt depends_on: %v", err)
	}
	bad, _, err := store.GetTask(ctx, "task-a2")
	if err != nil || bad.DependsOn != "not-json" || len(bad.DependsOnIDs) != 0 {
		t.Fatalf("malformed depends_on read = %+v err=%v", bad, err)
	}
	badList, err := store.ListTasks(ctx, "iss-a2")
	if err != nil || len(badList) != 1 || len(badList[0].DependsOnIDs) != 0 {
		t.Fatalf("malformed depends_on list = %+v err=%v", badList, err)
	}

	// Automatic numbering continues from the project max, independently per project.
	if err := store.CreateTask(ctx, shared.Task{
		ID: "task-a4", IssueID: "iss-a2", Title: "next a", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create task-a4: %v", err)
	}
	if err := store.CreateTask(ctx, shared.Task{
		ID: "task-b2", IssueID: "iss-b1", Title: "next b", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create task-b2: %v", err)
	}
	nextA, _, _ := store.GetTask(ctx, "task-a4")
	nextB, _, _ := store.GetTask(ctx, "task-b2")
	if nextA.Number != 10 || nextB.Number != 2 {
		t.Fatalf("continued numbers a=%d b=%d, want 10/2", nextA.Number, nextB.Number)
	}

	// CreateTask for a missing issue fails cleanly rather than inserting a row.
	if err := store.CreateTask(ctx, shared.Task{
		ID: "task-missing", IssueID: "iss-missing", Title: "missing", CreatedAt: now, UpdatedAt: now,
	}); err == nil {
		t.Fatalf("CreateTask on missing issue succeeded")
	}

	// Legacy zero-number rows remain allowed (partial unique index only covers
	// positive numbers).
	if _, err := db.Exec(`INSERT INTO tasks (id, issue_id, number, title, created_at, updated_at) VALUES ('task-zero-1', 'iss-a1', 0, 'legacy1', ?, ?), ('task-zero-2', 'iss-a1', 0, 'legacy2', ?, ?)`, now, now, now, now); err != nil {
		t.Fatalf("insert legacy zero-number tasks: %v", err)
	}
}

func TestTaskT3ConcurrentProjectNumbering(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "proj-c1")
	seedTaskT3Project(t, store, "proj-c2")
	seedTaskT3Issue(t, store, "proj-c1", "iss-c1")
	seedTaskT3Issue(t, store, "proj-c1", "iss-c2")
	seedTaskT3Issue(t, store, "proj-c2", "iss-c3")
	now := "2026-01-01T00:00:00Z"
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n*2)
	numsA := make(chan int, n)
	numsB := make(chan int, n)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			id := "task-ca" + string(rune('A'+i))
			issue := "iss-c1"
			if i%2 == 1 {
				issue = "iss-c2"
			}
			if err := store.CreateTask(ctx, shared.Task{
				ID: id, IssueID: issue, Title: "concurrent", CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				errs <- err
				return
			}
			got, _, err := store.GetTask(ctx, id)
			if err != nil {
				errs <- err
				return
			}
			numsA <- got.Number
		}(i)
		go func(i int) {
			defer wg.Done()
			id := "task-cb" + string(rune('A'+i))
			if err := store.CreateTask(ctx, shared.Task{
				ID: id, IssueID: "iss-c3", Title: "concurrent", CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				errs <- err
				return
			}
			got, _, err := store.GetTask(ctx, id)
			if err != nil {
				errs <- err
				return
			}
			numsB <- got.Number
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent CreateTask: %v", err)
	}
	check := func(name string, ch chan int) {
		seen := map[int]bool{}
		for i := 0; i < n; i++ {
			num := <-ch
			if num < 1 || num > n || seen[num] {
				t.Fatalf("%s concurrent numbers invalid/duplicate: got %d (seen=%v)", name, num, seen)
			}
			seen[num] = true
		}
		for i := 1; i <= n; i++ {
			if !seen[i] {
				t.Fatalf("%s missing task number %d (seen=%v)", name, i, seen)
			}
		}
	}
	check("proj-c1", numsA)
	check("proj-c2", numsB)
}
