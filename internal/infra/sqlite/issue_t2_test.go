package sqlite

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
)

func openIssueT2TestStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "issue-t2.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.NewStore()
}

func seedIssueT2Project(t *testing.T, store *Store, id string) {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	if err := store.CreateProject(context.Background(), shared.Project{ID: id, Name: id, Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create project %s: %v", id, err)
	}
}

func TestIssueT2NumbersAndFieldsRoundTrip(t *testing.T) {
	store := openIssueT2TestStore(t)
	ctx := context.Background()
	seedIssueT2Project(t, store, "proj-a")
	seedIssueT2Project(t, store, "proj-b")
	now := "2026-01-01T00:00:00Z"

	// Number==0 auto-assigns per project from 1; defaults draft/medium/empty.
	for i, tc := range []struct{ id, project string }{
		{"iss_a1", "proj-a"}, {"iss_a2", "proj-a"}, {"iss_b1", "proj-b"},
	} {
		if err := store.CreateIssue(ctx, shared.Issue{
			ID: tc.id, ProjectID: tc.project, Title: "t", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create issue %d: %v", i, err)
		}
	}
	a1, ok, err := store.GetIssue(ctx, "iss_a1")
	if err != nil || !ok {
		t.Fatalf("get a1: ok=%v err=%v", ok, err)
	}
	if a1.Number != 1 || a1.Status != shared.IssueDraft || a1.Priority != shared.IssuePriorityMedium ||
		a1.Track != "" || a1.WaitingOnIssueID != "" || a1.Frame != "" || a1.ArchivedAt != "" || a1.AcceptanceRound != 0 {
		t.Fatalf("defaults = %+v", a1)
	}
	a2, _, _ := store.GetIssue(ctx, "iss_a2")
	b1, _, _ := store.GetIssue(ctx, "iss_b1")
	if a2.Number != 2 || b1.Number != 1 {
		t.Fatalf("project-local numbers: a2=%d b1=%d, want 2/1", a2.Number, b1.Number)
	}

	// All new fields round-trip through CreateIssue/UpdateIssue/ListIssues.
	full := shared.Issue{
		ID: "iss_a3", ProjectID: "proj-a", Number: 9, Title: "full", Goal: "goal text",
		OwnerAgentID: "leader-1", Status: shared.IssueOpen, AcceptanceRound: 2, Priority: shared.IssuePriorityHigh,
		Track: "研发", WaitingOnIssueID: "iss_a1", Frame: "frame text",
		ArchivedAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateIssue(ctx, full); err != nil {
		t.Fatalf("create full: %v", err)
	}
	got, ok, err := store.GetIssue(ctx, "iss_a3")
	if err != nil || !ok || got.Number != 9 || got.Priority != shared.IssuePriorityHigh || got.Track != "研发" ||
		got.Goal != "goal text" || got.AcceptanceRound != 2 ||
		got.WaitingOnIssueID != "iss_a1" || got.Frame != "frame text" || got.ArchivedAt != now || got.OwnerAgentID != "leader-1" {
		t.Fatalf("full roundtrip = %+v ok=%v err=%v", got, ok, err)
	}
	got.Frame = "frame 2"
	got.Goal = "goal 2"
	got.AcceptanceRound = 3
	got.Priority = shared.IssuePriorityLow
	got.WaitingOnIssueID = ""
	got.ArchivedAt = ""
	if err := store.UpdateIssue(ctx, got); err != nil {
		t.Fatalf("update full: %v", err)
	}
	after, _, _ := store.GetIssue(ctx, "iss_a3")
	if after.Frame != "frame 2" || after.Goal != "goal 2" || after.AcceptanceRound != 3 ||
		after.Priority != shared.IssuePriorityLow || after.WaitingOnIssueID != "" || after.ArchivedAt != "" {
		t.Fatalf("updated full = %+v", after)
	}
	// Next auto number continues from max number in this project only.
	if err := store.CreateIssue(ctx, shared.Issue{ID: "iss_a4", ProjectID: "proj-a", Title: "next", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create next: %v", err)
	}
	next, _, _ := store.GetIssue(ctx, "iss_a4")
	if next.Number != 10 {
		t.Fatalf("next auto number = %d, want 10", next.Number)
	}
	list, err := store.ListIssues(ctx, "proj-a")
	if err != nil || len(list) != 4 {
		t.Fatalf("list proj-a = %d err=%v", len(list), err)
	}
	for i := 1; i < len(list); i++ {
		if list[i-1].Number >= list[i].Number {
			t.Fatalf("list order by number: %+v", list)
		}
	}
}

func TestIssueT2ConcurrentAutonumbering(t *testing.T) {
	store := openIssueT2TestStore(t)
	ctx := context.Background()
	seedIssueT2Project(t, store, "proj-c")
	now := "2026-01-01T00:00:00Z"
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- store.CreateIssue(ctx, shared.Issue{
				ID: "iss_c" + string(rune('A'+i)), ProjectID: "proj-c", Title: "concurrent",
				CreatedAt: now, UpdatedAt: now,
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent create: %v", err)
		}
	}
	list, err := store.ListIssues(ctx, "proj-c")
	if err != nil || len(list) != n {
		t.Fatalf("concurrent list len=%d err=%v", len(list), err)
	}
	seen := map[int]bool{}
	for _, issue := range list {
		if issue.Number < 1 || issue.Number > n || seen[issue.Number] {
			t.Fatalf("duplicate/out-of-range number %d in %+v", issue.Number, list)
		}
		seen[issue.Number] = true
	}
}
