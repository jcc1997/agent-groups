package app

import (
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// TestAttentionKeepsAnomalyOnIssueWithPendingRequest reproduces the review
// finding: an issue that has an undecided request AND an anomaly (here the
// task owner is idle while the task is in_progress) is one work_overview group
// whose primary kind is awaiting_request. Attention must keep the anomaly.
func TestAttentionKeepsAnomalyOnIssueWithPendingRequest(t *testing.T) {
	f, issue, task, _, _, _ := seedPendingRequests(t)
	workOverviewSetAgentStatus(t, f, f.niuma, shared.AgentIdle, nowString())

	ov, err := f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{IssueID: issue.ID})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered: %v", err)
	}
	var group *shared.WorkOverviewAttention
	for i := range ov.Attention {
		if ov.Attention[i].IssueID == issue.ID {
			group = &ov.Attention[i]
		}
	}
	if group == nil {
		t.Fatalf("work_overview has no attention group for issue %s: %+v", issue.ID, ov.Attention)
	}
	if group.Kind != work.AttentionAwaitingRequest || !containsString(group.Kinds, work.AttentionIdleInProgress) {
		t.Fatalf("precondition: group primary=%s kinds=%v, want awaiting primary with idle_in_progress", group.Kind, group.Kinds)
	}

	anomaly, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassAnomaly})
	if err != nil {
		t.Fatalf("Attention anomaly: %v", err)
	}
	found := false
	for _, item := range anomaly.Items {
		if item.IssueID == issue.ID && item.Kind == work.AttentionIdleInProgress && item.TaskID == task.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("idle_in_progress for issue %s dropped by attention: %+v", issue.ID, anomaly.Items)
	}

	// The approval for the same issue must still be there (from PendingRequests).
	approval, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassApproval})
	if err != nil {
		t.Fatalf("Attention approval: %v", err)
	}
	if approval.Total == 0 {
		t.Fatalf("approval rows missing for issue with pending request")
	}
}

// TestAttentionApprovalTotalIsRealAbove100 covers the approval total and order
// when PendingRequests holds more than one page: total is the real count and
// the approval rows keep PendingRequests order.
func TestAttentionApprovalTotalIsRealAbove100(t *testing.T) {
	f := newWorkDecisionEnv(t)
	const n = 101
	for i := 0; i < n; i++ {
		workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
			"title": "Proposal " + string(rune('A'+i%26)) + string(rune('a'+i/26)), "projectId": f.p1,
			"background": "bg", "desiredResult": "dr",
		})
	}
	pending, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{Limit: pendingRequestsMaxLimit})
	if err != nil {
		t.Fatalf("PendingRequests: %v", err)
	}
	if pending.Total != n {
		t.Fatalf("pending total = %d, want %d", pending.Total, n)
	}
	res, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassApproval, Limit: attentionMaxLimit})
	if err != nil {
		t.Fatalf("Attention approval: %v", err)
	}
	if res.Total != n {
		t.Fatalf("attention approval total = %d, want real total %d", res.Total, n)
	}
	if len(res.Items) != attentionMaxLimit {
		t.Fatalf("attention approval items = %d, want %d", len(res.Items), attentionMaxLimit)
	}
	for i := range res.Items {
		if res.Items[i].RequestMessageID != pending.Items[i].RequestMessageID {
			t.Fatalf("approval order differs at %d: attention=%s pending=%s", i, res.Items[i].RequestMessageID, pending.Items[i].RequestMessageID)
		}
	}
}

// TestAttentionSecondaryKindFilterFindsGroup: an issue whose task is both
// idle-in-progress (primary) and stale must be found by the secondary kind,
// and the returned item must list every grouped kind.
func TestAttentionSecondaryKindFilterFindsGroup(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Stale", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Stale", func(tk *shared.Task) {
		tk.Status = shared.TaskInProgress
		tk.UpdatedAt = "2026-01-01T00:00:00Z"
	})
	workOverviewSetAgentStatus(t, f, f.niuma, shared.AgentIdle, nowString())

	res, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Kind: work.AttentionStaleTask})
	if err != nil {
		t.Fatalf("kind=stale_task: %v", err)
	}
	var group *shared.AttentionItem
	for i := range res.Items {
		if res.Items[i].IssueID == issue.ID && res.Items[i].TaskID == task.ID {
			group = &res.Items[i]
		}
	}
	if group == nil {
		t.Fatalf("secondary kind stale_task did not find the group for %s: %+v", issue.ID, res.Items)
	}
	if group.Kind != work.AttentionIdleInProgress || !containsString(group.Kinds, work.AttentionStaleTask) || !containsString(group.Kinds, work.AttentionIdleInProgress) {
		t.Fatalf("group kind=%s kinds=%v, want primary idle_in_progress with stale_task listed", group.Kind, group.Kinds)
	}
}

// TestAttentionAgentAnomalyProjectFallback: an agent error with no issue takes
// the agent's own defaultProjectId, else the leader's, else is unattributed.
func TestAttentionAgentAnomalyProjectFallback(t *testing.T) {
	f, _, _, _, _, _ := seedPendingRequests(t)
	p2 := f.seedProject("Project Two")
	workOverviewSetAgentStatus(t, f, f.niuma, shared.AgentError, nowString())
	put := func(agentID, cfg string) {
		t.Helper()
		if err := f.e.store.PutAgentConfig(f.ctx, agentID, cfg, "test", "", "", nowString()); err != nil {
			t.Fatalf("put config %s: %v", agentID, err)
		}
	}
	hasNiumaError := func(projectID string) bool {
		res, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassAnomaly, ProjectID: projectID})
		if err != nil {
			t.Fatalf("Attention project=%q: %v", projectID, err)
		}
		for _, item := range res.Items {
			if item.Kind == work.AttentionAgentError && item.AgentID == f.niuma {
				return true
			}
		}
		return false
	}

	put(f.leader, `{"defaultProjectId":"`+f.p1+`"}`)
	if !hasNiumaError(f.p1) {
		t.Fatalf("niuma error without own project must fall back to leader project %s", f.p1)
	}
	put(f.niuma, `{"defaultProjectId":"`+p2.ID+`"}`)
	if hasNiumaError(f.p1) || !hasNiumaError(p2.ID) {
		t.Fatalf("own defaultProjectId must win over leader fallback")
	}
	put(f.niuma, `{}`)
	put(f.leader, `{}`)
	if hasNiumaError(f.p1) || hasNiumaError(p2.ID) {
		t.Fatalf("unattributed agent error must not match any project filter")
	}
	all, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassAnomaly})
	if err != nil {
		t.Fatalf("Attention all anomalies: %v", err)
	}
	found := false
	for _, item := range all.Items {
		if item.Kind == work.AttentionAgentError && item.AgentID == f.niuma {
			found = true
		}
	}
	if !found {
		t.Fatalf("unattributed agent error must still appear without a project filter")
	}
}
