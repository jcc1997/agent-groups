package sqlite

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestUpdateIssueCASOnlyChangesProvidedColumnsAndDetectsConflict(t *testing.T) {
	store := openIssueT2TestStore(t)
	ctx := context.Background()
	seedIssueT2Project(t, store, "proj-cas")
	now := "2026-01-01T00:00:00Z"
	if err := store.CreateIssue(ctx, shared.Issue{
		ID: "iss_cas", ProjectID: "proj-cas", Title: "title", Goal: "goal",
		OwnerAgentID: "leader-a", Status: shared.IssueOpen, Priority: shared.IssuePriorityMedium,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	expected, found, err := store.GetIssue(ctx, "iss_cas")
	if err != nil || !found {
		t.Fatalf("get issue: found=%v err=%v", found, err)
	}

	// A same-second content change succeeds and leaves untouched columns as-is.
	next := expected
	next.Goal = "goal-2"
	next.UpdatedAt = now
	ok, err := store.UpdateIssueCAS(ctx, expected, next)
	if err != nil || !ok {
		t.Fatalf("UpdateIssueCAS success path: ok=%v err=%v", ok, err)
	}
	after, _, _ := store.GetIssue(ctx, "iss_cas")
	if after.Goal != "goal-2" || after.Title != "title" || after.Status != shared.IssueOpen ||
		after.OwnerAgentID != "leader-a" || after.UpdatedAt != now {
		t.Fatalf("after CAS update = %+v", after)
	}
	if ok, err := store.UpdateIssueCAS(ctx, after, after); err != nil || !ok {
		t.Fatalf("no-op CAS on current row: ok=%v err=%v", ok, err)
	}

	// Another writer changes the owner within the same second (updated_at
	// unchanged). A stale expected snapshot must still be rejected because the
	// CAS compares every mutable column, not just updated_at.
	if err := store.SetIssueOwner(ctx, "iss_cas", "leader-b", now); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	staleNext := after
	staleNext.Title = "stale title"
	staleNext.UpdatedAt = "2026-01-01T00:00:00Z" // same second as the owner write
	ok, err = store.UpdateIssueCAS(ctx, after, staleNext)
	if err != nil {
		t.Fatalf("stale UpdateIssueCAS error: %v", err)
	}
	if ok {
		t.Fatalf("stale UpdateIssueCAS succeeded after same-second owner change")
	}
	if ok, err := store.UpdateIssueCAS(ctx, after, after); err != nil || ok {
		t.Fatalf("stale no-op CAS: ok=%v err=%v", ok, err)
	}
	final, _, _ := store.GetIssue(ctx, "iss_cas")
	if final.Title != "title" || final.OwnerAgentID != "leader-b" || final.Goal != "goal-2" {
		t.Fatalf("stale CAS modified row: %+v", final)
	}
}
