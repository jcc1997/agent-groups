package sqlite

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestMigrateIssueStatuses(t *testing.T) {
	store := openIssueT2TestStore(t)
	ctx := context.Background()
	seedIssueT2Project(t, store, "proj-71")
	now := "2026-01-01T00:00:00Z"

	newIssue := func(id, status, frame string) {
		t.Helper()
		if err := store.CreateIssue(ctx, shared.Issue{
			ID: id, ProjectID: "proj-71", Title: id, Status: status, Frame: frame,
			Priority: shared.IssuePriorityMedium, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create issue %s: %v", id, err)
		}
	}
	newTask := func(id, issueID, status, branch, mrURL string) {
		t.Helper()
		if err := store.CreateTask(ctx, shared.Task{
			ID: id, IssueID: issueID, Title: id, Status: status, Branch: branch, MRURL: mrURL,
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create task %s: %v", id, err)
		}
	}

	newIssue("iss_draft", shared.IssueDraft, "")
	newIssue("iss_open_plan", shared.IssueOpen, "")
	newIssue("iss_open_frame", shared.IssueOpen, "怎样算完成：能答是或否")
	newIssue("iss_open_task", shared.IssueOpen, "")
	newIssue("iss_open_branch", shared.IssueOpen, "")
	newIssue("iss_accepting", shared.IssueAccepting, "")
	newIssue("iss_closed", shared.IssueClosed, "")
	newIssue("iss_ready", shared.IssueReady, "")

	newTask("tsk_open_task", "iss_open_task", shared.TaskInProgress, "", "")
	newTask("tsk_open_branch", "iss_open_branch", shared.TaskBacklog, "issue/71-issue-status-model", "")

	report, err := store.MigrateIssueStatuses(ctx)
	if err != nil {
		t.Fatalf("MigrateIssueStatuses: %v", err)
	}
	if report.Total != 8 || report.Changed != 6 || report.Unchanged != 2 {
		t.Fatalf("report summary = total %d changed %d unchanged %d, want 8/6/2",
			report.Total, report.Changed, report.Unchanged)
	}

	want := map[string]string{
		"iss_draft":       shared.IssueDraft,
		"iss_open_plan":   shared.IssueDiscussing,
		"iss_open_frame":  shared.IssueReady,
		"iss_open_task":   shared.IssueInProgress,
		"iss_open_branch": shared.IssueInProgress,
		"iss_accepting":   shared.IssueInProgress,
		"iss_closed":      shared.IssueAccepted,
		"iss_ready":       shared.IssueReady,
	}
	for id, wantStatus := range want {
		got, found, err := store.GetIssue(ctx, id)
		if err != nil || !found {
			t.Fatalf("get issue %s: found=%v err=%v", id, found, err)
		}
		if got.Status != wantStatus {
			t.Errorf("%s status = %q, want %q", id, got.Status, wantStatus)
		}
	}

	wantCounts := map[string]int{
		shared.IssueDraft:      1,
		shared.IssueDiscussing: 1,
		shared.IssueReady:      2,
		shared.IssueInProgress: 3,
		shared.IssueAccepted:   1,
	}
	for status, wantN := range wantCounts {
		if got := report.Counts[status]; got != wantN {
			t.Errorf("report count[%q] = %d, want %d", status, got, wantN)
		}
	}

	// Idempotent: a second run changes nothing and reports the new statuses.
	again, err := store.MigrateIssueStatuses(ctx)
	if err != nil {
		t.Fatalf("second MigrateIssueStatuses: %v", err)
	}
	if again.Total != report.Total || again.Changed != 0 || again.Unchanged != report.Total {
		t.Fatalf("second run = total %d changed %d unchanged %d, want %d/0/%d",
			again.Total, again.Changed, again.Unchanged, report.Total, report.Total)
	}
}
