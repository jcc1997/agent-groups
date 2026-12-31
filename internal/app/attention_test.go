package app

import (
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// TestAttentionUnified covers the unified attention query: class=approval rows
// come from PendingRequests (same fields/source, not recomputed) and
// class=anomaly rows from the work_overview attention anomaly kinds; both
// classes, filters, ordering, empty result and the CoS-only tool gate.
func TestAttentionUnified(t *testing.T) {
	f, issue, _, handbackID, rollupID, proposalID := seedPendingRequests(t)
	// One anomaly: the niuma agent enters error (its in-progress task also
	// shows up as idle/stale attention from work_overview).
	workOverviewSetAgentStatus(t, f, f.niuma, shared.AgentError, nowString())

	// Empty database → total 0 with a non-nil items array.
	emptyEnv := newWorkDecisionEnv(t)
	empty, err := emptyEnv.e.app.Attention(emptyEnv.ctx, shared.AttentionFilter{})
	if err != nil {
		t.Fatalf("empty Attention: %v", err)
	}
	if empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("empty Attention = %+v", empty)
	}

	// approval rows are exactly the PendingRequests read model (same source).
	pending, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{})
	if err != nil {
		t.Fatalf("PendingRequests: %v", err)
	}
	approval, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassApproval})
	if err != nil {
		t.Fatalf("Attention approval: %v", err)
	}
	if approval.Total != pending.Total || len(approval.Items) != len(pending.Items) {
		t.Fatalf("approval total=%d items=%d, want pending total=%d items=%d",
			approval.Total, len(approval.Items), pending.Total, len(pending.Items))
	}
	approvalByMsg := map[string]shared.AttentionItem{}
	for _, item := range approval.Items {
		if item.Class != shared.AttentionClassApproval {
			t.Fatalf("approval class filter leaked %+v", item)
		}
		approvalByMsg[item.RequestMessageID] = item
	}
	for _, p := range pending.Items {
		item, ok := approvalByMsg[p.RequestMessageID]
		if !ok {
			t.Fatalf("approval missing pending row %s", p.RequestMessageID)
		}
		if item.Kind != p.Kind || item.Title != p.Title || item.Body != p.Body ||
			item.AuthorID != p.AuthorID || item.AuthorName != p.AuthorName || item.RoomID != p.RoomID ||
			item.ProjectID != p.ProjectID || item.MultiProject != p.MultiProject ||
			item.IssueID != p.IssueID || item.IssueNumber != p.IssueNumber || item.IssueTitle != p.IssueTitle ||
			item.TaskID != p.TaskID || item.TaskNumber != p.TaskNumber || item.TaskTitle != p.TaskTitle ||
			item.Status != p.Status || item.CreatedAt != p.CreatedAt ||
			item.AgeSeconds != p.AgeSeconds || item.Age != p.Age || item.Stale != p.Stale ||
			item.URL != p.URL || item.Link != p.Link {
			t.Fatalf("approval item != pending row:\n item=%+v\n pend=%+v", item, p)
		}
		if len(item.Targets) != len(p.Targets) || len(item.IssueIDs) != len(p.IssueIDs) ||
			len(item.ProjectIDs) != len(p.ProjectIDs) {
			t.Fatalf("approval targets/issueIds/projectIds lost: %+v vs %+v", item, p)
		}
	}
	// Kind filter on approval (handback / final_rollup / proposal).
	for _, tc := range []struct{ kind, id string }{
		{shared.RequestKindHandback, handbackID},
		{shared.RequestKindFinalRollup, rollupID},
		{shared.RequestKindProposal, proposalID},
	} {
		res, rerr := f.e.app.Attention(f.ctx, shared.AttentionFilter{Kind: tc.kind})
		if rerr != nil {
			t.Fatalf("kind=%s: %v", tc.kind, rerr)
		}
		if res.Total != 1 || res.Items[0].Class != shared.AttentionClassApproval || res.Items[0].RequestMessageID != tc.id {
			t.Fatalf("kind=%s rows = %+v", tc.kind, res.Items)
		}
	}

	// class=anomaly rows carry the work_overview anomaly kinds, never the
	// awaiting_request approval projection.
	anomaly, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: shared.AttentionClassAnomaly})
	if err != nil {
		t.Fatalf("Attention anomaly: %v", err)
	}
	if anomaly.Total == 0 {
		t.Fatalf("expected anomaly rows, got none")
	}
	foundAgentError := false
	for _, item := range anomaly.Items {
		if item.Class != shared.AttentionClassAnomaly {
			t.Fatalf("anomaly class filter leaked %+v", item)
		}
		if item.Kind == work.AttentionAwaitingRequest {
			t.Fatalf("anomaly must not carry awaiting_request (approval comes from PendingRequests): %+v", item)
		}
		if item.Kind == work.AttentionAgentError && item.AgentID == f.niuma && item.AgentName != "" {
			foundAgentError = true
		}
	}
	if !foundAgentError {
		t.Fatalf("anomaly missing agent_error for %s: %+v", f.niuma, anomaly.Items)
	}
	// Kind filter on anomaly.
	agentErrors, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Kind: work.AttentionAgentError})
	if err != nil {
		t.Fatalf("kind=agent_error: %v", err)
	}
	if agentErrors.Total == 0 {
		t.Fatalf("kind=agent_error returned nothing")
	}
	for _, item := range agentErrors.Items {
		if item.Kind != work.AttentionAgentError {
			t.Fatalf("kind filter leaked %+v", item)
		}
	}

	// class defaults to all: approval rows sort first.
	all, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{})
	if err != nil {
		t.Fatalf("Attention all: %v", err)
	}
	if all.Total != approval.Total+anomaly.Total {
		t.Fatalf("all total=%d, want approval %d + anomaly %d", all.Total, approval.Total, anomaly.Total)
	}
	seenAnomaly := false
	for _, item := range all.Items {
		if item.Class == shared.AttentionClassAnomaly {
			seenAnomaly = true
			continue
		}
		if seenAnomaly {
			t.Fatalf("approval rows must sort before anomaly rows: %+v", all.Items)
		}
	}

	// projectId filter: approval matches the target issue project; anomaly
	// only when the item is issue/task-scoped in that project (agent_error has
	// no project).
	byProject, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{ProjectID: f.p1})
	if err != nil {
		t.Fatalf("projectId filter: %v", err)
	}
	projApproval := 0
	for _, item := range byProject.Items {
		if item.Class == shared.AttentionClassApproval {
			projApproval++
			if item.ProjectID != f.p1 {
				t.Fatalf("project filter leaked approval %+v", item)
			}
			continue
		}
		if item.ProjectID != f.p1 {
			t.Fatalf("project filter leaked anomaly %+v", item)
		}
	}
	// handback + final_rollup target f.p1 issues; the proposal belongs to f.p1
	// through its projectId, so all three match.
	if projApproval != 3 {
		t.Fatalf("project approval rows = %d, want 3 (handback + final_rollup + proposal)", projApproval)
	}
	// limit caps the page but keeps the total.
	limited, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Limit: 1})
	if err != nil {
		t.Fatalf("limit: %v", err)
	}
	if limited.Total != all.Total || len(limited.Items) != 1 || limited.Limit != 1 {
		t.Fatalf("limited total=%d items=%d limit=%d, want total %d", limited.Total, len(limited.Items), limited.Limit, all.Total)
	}
	// invalid class → BAD_ARG.
	if _, err := f.e.app.Attention(f.ctx, shared.AttentionFilter{Class: "nope"}); err == nil {
		t.Fatalf("invalid class: want BAD_ARG, got nil")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("invalid class err = %v, want BAD_ARG", err)
	}

	// The CoS MCP tool returns the same read model; leader/niuma are denied.
	toolOut, terr := workCallToolFull(t, f.e, f.cosID, "attention", map[string]any{})
	if terr != nil {
		t.Fatalf("attention tool: %v", terr)
	}
	if total, _ := toolOut["total"].(float64); int(total) != all.Total {
		t.Fatalf("tool total = %v, want %d", toolOut["total"], all.Total)
	}
	for _, actor := range []string{f.leader, f.niuma} {
		if _, terr := f.e.callTool(actor, "attention", map[string]any{}); terr == nil || terr.Code != shared.CodeToolForbidden {
			t.Fatalf("actor %s attention = %v, want TOOL_FORBIDDEN", actor, terr)
		}
	}
	_ = issue
}
