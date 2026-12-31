package work

import (
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestDeriveIssueStage(t *testing.T) {
	tasks := func(statuses ...string) []shared.Task {
		out := make([]shared.Task, 0, len(statuses))
		for _, status := range statuses {
			out = append(out, shared.Task{Status: status})
		}
		return out
	}
	cases := []struct {
		name      string
		status    string
		pendingFR bool
		tasks     []shared.Task
		want      string
	}{
		{name: "accepted", status: shared.IssueAccepted, tasks: tasks(shared.TaskInProgress), want: StageAccepted},
		{name: "legacy closed maps to accepted", status: shared.IssueClosed, want: StageAccepted},
		{name: "cancelled", status: shared.IssueCancelled, want: ""},
		{name: "pending final rollup beats tasks", status: shared.IssueOpen, pendingFR: true, tasks: tasks(shared.TaskInProgress), want: StageAwaitingAcceptance},
		{name: "accepting with pending rollup is awaiting acceptance", status: shared.IssueAccepting, pendingFR: true, want: StageAwaitingAcceptance},
		{name: "all tasks done", status: shared.IssueOpen, tasks: tasks(shared.TaskDone, shared.TaskDone), want: StageAwaitingEvidence},
		{name: "done plus cancelled is evidence", status: shared.IssueOpen, tasks: tasks(shared.TaskDone, shared.TaskCancelled), want: StageAwaitingEvidence},
		{name: "all cancelled is still developing", status: shared.IssueOpen, tasks: tasks(shared.TaskCancelled), want: StageDeveloping},
		{name: "no tasks is developing", status: shared.IssueOpen, want: StageDeveloping},
		{name: "draft no tasks is developing", status: shared.IssueDraft, want: StageDeveloping},
		{name: "in progress task is developing", status: shared.IssueOpen, tasks: tasks(shared.TaskDone, shared.TaskInProgress), want: StageDeveloping},
		{name: "blocked task is developing", status: shared.IssueOpen, tasks: tasks(shared.TaskBlocked), want: StageDeveloping},
		{name: "backlog task is developing", status: shared.IssueOpen, tasks: tasks(shared.TaskDone, shared.TaskBacklog), want: StageDeveloping},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveIssueStage(tc.status, tc.pendingFR, tc.tasks); got != tc.want {
				t.Fatalf("DeriveIssueStage(%q,%v) = %q, want %q", tc.status, tc.pendingFR, got, tc.want)
			}
		})
	}
}

func TestAttentionKindRankOrder(t *testing.T) {
	ordered := []string{
		AttentionAwaitingRequest,
		AttentionAgentError,
		AttentionAgentStalled,
		AttentionIdleInProgress,
		AttentionTaskStale,
		AttentionStaleIssue,
		AttentionStaleTask,
	}
	last := -1
	for _, kind := range ordered {
		rank := AttentionKindRank(kind)
		if rank <= last {
			t.Fatalf("rank(%s) = %d, want strictly greater than %d", kind, rank, last)
		}
		last = rank
	}
	if AttentionKindRank("unknown") <= last {
		t.Fatalf("unknown kind should sort last, got rank %d", AttentionKindRank("unknown"))
	}
}
