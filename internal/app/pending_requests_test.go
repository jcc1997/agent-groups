package app

import (
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func pendingRequestsByKind(t *testing.T, items []shared.PendingRequest, kind string) shared.PendingRequest {
	t.Helper()
	for _, item := range items {
		if item.Kind == kind {
			return item
		}
	}
	t.Fatalf("pending_requests missing kind %s: %+v", kind, items)
	return shared.PendingRequest{}
}

// seedPendingRequests creates one pending request of each kind (handback,
// final_rollup, proposal) on one issue/task and returns their message ids.
func seedPendingRequests(t *testing.T) (*workDecisionEnv, shared.Issue, shared.Task, string, string, string) {
	t.Helper()
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Pending", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Pending", nil)
	handback := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "Task Pending 做完，证据见 PR", "taskId": task.ID,
	})
	rollup := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 Issue Pending", "issueIds": []string{issue.ID},
	})
	proposal := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"body": "提个建议", "projectId": f.p1, "title": "新 issue 标题",
		"background": "背景", "desiredResult": "结果",
	})
	return f, issue, task, messageID(t, handback), messageID(t, rollup), messageID(t, proposal)
}

// TestPendingRequestsUnified covers the unified "当前待审批" read model: all
// three request kinds in one list, oldest first, with author, targets, age and
// a deep link back to the request card; the CoS tool returns the same rows.
func TestPendingRequestsUnified(t *testing.T) {
	f, issue, task, handbackID, rollupID, proposalID := seedPendingRequests(t)

	res, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{})
	if err != nil {
		t.Fatalf("PendingRequests: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 3 {
		t.Fatalf("PendingRequests total=%d items=%d, want 3", res.Total, len(res.Items))
	}
	if res.Limit != pendingRequestsDefaultLimit {
		t.Fatalf("PendingRequests limit=%d, want %d", res.Limit, pendingRequestsDefaultLimit)
	}
	// Oldest first: same-second creation ties break on kind
	// (final_rollup < handback < proposal).
	for i := 1; i < len(res.Items); i++ {
		if res.Items[i-1].CreatedAt > res.Items[i].CreatedAt {
			t.Fatalf("PendingRequests not oldest-first: %+v", res.Items)
		}
	}

	hb := pendingRequestsByKind(t, res.Items, shared.RequestKindHandback)
	if hb.RequestMessageID != handbackID || hb.RoomID != f.office {
		t.Fatalf("handback row = %+v", hb)
	}
	if hb.AuthorID != f.niuma || hb.AuthorName == "" {
		t.Fatalf("handback author = %+v", hb)
	}
	if hb.TaskID != task.ID || hb.TaskTitle != "Task Pending" || hb.IssueID != issue.ID ||
		hb.IssueTitle != "Issue Pending" || hb.ProjectID != f.p1 {
		t.Fatalf("handback targets = %+v", hb)
	}
	if hb.Status != shared.RequestStatusPending || hb.Age == "" || hb.AgeSeconds < 0 {
		t.Fatalf("handback lifecycle = %+v", hb)
	}
	if hb.Link != "/rooms/"+f.office+"#msg-"+handbackID {
		t.Fatalf("handback link = %q", hb.Link)
	}
	if len(hb.Targets) != 1 || hb.Targets[0].TaskID != task.ID || hb.Targets[0].IssueID != issue.ID {
		t.Fatalf("handback targets list = %+v", hb.Targets)
	}
	if hb.Body == "" {
		t.Fatalf("handback body summary missing: %+v", hb)
	}

	rollup := pendingRequestsByKind(t, res.Items, shared.RequestKindFinalRollup)
	if rollup.RequestMessageID != rollupID || rollup.RoomID != f.leaderRoom {
		t.Fatalf("final_rollup row = %+v", rollup)
	}
	if rollup.IssueID != issue.ID || rollup.IssueTitle != "Issue Pending" || rollup.ProjectID != f.p1 {
		t.Fatalf("final_rollup target = %+v", rollup)
	}
	if len(rollup.IssueIDs) != 1 || rollup.IssueIDs[0] != issue.ID {
		t.Fatalf("final_rollup issueIds = %+v", rollup.IssueIDs)
	}
	if len(rollup.Targets) != 1 || rollup.Targets[0].IssueID != issue.ID || rollup.Targets[0].IssueNumber != issue.Number {
		t.Fatalf("final_rollup targets = %+v", rollup.Targets)
	}
	if rollup.AuthorID != f.leader {
		t.Fatalf("final_rollup author = %+v", rollup)
	}

	proposal := pendingRequestsByKind(t, res.Items, shared.RequestKindProposal)
	if proposal.RequestMessageID != proposalID || proposal.Title != "新 issue 标题" {
		t.Fatalf("proposal row = %+v", proposal)
	}
	if proposal.AuthorID != f.leader || proposal.Status != shared.RequestStatusPending {
		t.Fatalf("proposal author/status = %+v", proposal)
	}
	if proposal.Link != "/rooms/"+f.leaderRoom+"#msg-"+proposalID {
		t.Fatalf("proposal link = %q", proposal.Link)
	}

	// The CoS MCP tool returns the same rows (JSON shape check).
	toolOut, terr := workCallToolFull(t, f.e, f.cosID, "pending_requests", map[string]any{})
	if terr != nil {
		t.Fatalf("pending_requests tool: %v", terr)
	}
	if total, _ := toolOut["total"].(float64); int(total) != 3 {
		t.Fatalf("tool total = %v, want 3", toolOut["total"])
	}
	rawItems, ok := toolOut["items"].([]any)
	if !ok || len(rawItems) != 3 {
		t.Fatalf("tool items = %v", toolOut["items"])
	}
	first, _ := rawItems[0].(map[string]any)
	if adminStr(first, "kind") == "" || adminStr(first, "requestMessageId") == "" || adminStr(first, "link") == "" {
		t.Fatalf("tool item shape = %v", first)
	}
}

// TestPendingRequestsFilters covers kind/issueId/authorId/staleOnly/limit,
// the 24h stale threshold on all kinds and the empty result shape.
func TestPendingRequestsFilters(t *testing.T) {
	f, issue, _, handbackID, rollupID, proposalID := seedPendingRequests(t)

	// Empty database (fresh env) → total 0 with a non-nil items array.
	emptyEnv := newWorkDecisionEnv(t)
	empty, err := emptyEnv.e.app.PendingRequests(emptyEnv.ctx, shared.PendingRequestFilter{})
	if err != nil {
		t.Fatalf("empty PendingRequests: %v", err)
	}
	if empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("empty PendingRequests = %+v", empty)
	}

	// kind filters.
	for _, tc := range []struct {
		kind string
		id   string
	}{
		{shared.RequestKindHandback, handbackID},
		{shared.RequestKindFinalRollup, rollupID},
		{shared.RequestKindProposal, proposalID},
	} {
		res, rerr := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{Kind: tc.kind})
		if rerr != nil {
			t.Fatalf("kind=%s: %v", tc.kind, rerr)
		}
		if res.Total != 1 || len(res.Items) != 1 || res.Items[0].RequestMessageID != tc.id {
			t.Fatalf("kind=%s rows = %+v", tc.kind, res.Items)
		}
	}
	// issueId matches the handback and the final_rollup targeting that issue.
	byIssue, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{IssueID: issue.ID})
	if err != nil {
		t.Fatalf("issueId filter: %v", err)
	}
	if byIssue.Total != 2 {
		t.Fatalf("issueId filter total = %d, want 2: %+v", byIssue.Total, byIssue.Items)
	}
	// authorId filters by submitter.
	byAuthor, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{AuthorID: f.leader})
	if err != nil {
		t.Fatalf("authorId filter: %v", err)
	}
	if byAuthor.Total != 2 {
		t.Fatalf("authorId filter total = %d, want 2", byAuthor.Total)
	}
	byNiuma, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{AuthorID: f.niuma})
	if err != nil || byNiuma.Total != 1 || byNiuma.Items[0].Kind != shared.RequestKindHandback {
		t.Fatalf("niuma authorId filter = %+v err=%v", byNiuma, err)
	}
	// limit caps the page but keeps the total.
	limited, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{Limit: 1})
	if err != nil {
		t.Fatalf("limit: %v", err)
	}
	if limited.Total != 3 || len(limited.Items) != 1 || limited.Limit != 1 {
		t.Fatalf("limited = total %d items %d limit %d", limited.Total, len(limited.Items), limited.Limit)
	}

	// stale: fresh rows are not stale; backdating past 24h flips staleOnly.
	fresh, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{StaleOnly: true})
	if err != nil || fresh.Total != 0 {
		t.Fatalf("fresh staleOnly = %+v err=%v", fresh, err)
	}
	backdateMessage(t, f.e, handbackID, time.Now().UTC().Add(-25*time.Hour))
	stale, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{StaleOnly: true})
	if err != nil {
		t.Fatalf("staleOnly: %v", err)
	}
	if stale.Total != 1 || len(stale.Items) != 1 {
		t.Fatalf("staleOnly rows = %+v", stale.Items)
	}
	staleRow := stale.Items[0]
	if staleRow.RequestMessageID != handbackID || !staleRow.Stale ||
		staleRow.AgeSeconds < shared.PendingHandbackStaleAfter || staleRow.Age != "1d" {
		t.Fatalf("stale row = %+v", staleRow)
	}
	// The non-stale kinds are unaffected by the backdated handback.
	all, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{})
	if err != nil || all.Total != 3 {
		t.Fatalf("all after backdate = %+v err=%v", all, err)
	}

	// invalid kind → BAD_ARG (tool path surfaces it as a domain error).
	if _, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{Kind: "nope"}); err == nil {
		t.Fatalf("invalid kind: want BAD_ARG, got nil")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("invalid kind err = %v, want BAD_ARG", err)
	}
	if _, terr := workCallToolFull(t, f.e, f.cosID, "pending_requests", map[string]any{"kind": "nope"}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("tool invalid kind = %v, want BAD_ARG", terr)
	}
}

// TestPendingRequestsToolPermission covers the CoS-only gate: leaders and
// niuma get TOOL_FORBIDDEN, the CoS succeeds.
func TestPendingRequestsToolPermission(t *testing.T) {
	f, _, _, _, _, _ := seedPendingRequests(t)
	if _, terr := workCallToolFull(t, f.e, f.cosID, "pending_requests", map[string]any{}); terr != nil {
		t.Fatalf("cos pending_requests: %v", terr)
	}
	for _, actor := range []string{f.leader, f.niuma} {
		if _, terr := f.e.callTool(actor, "pending_requests", map[string]any{}); terr == nil || terr.Code != shared.CodeToolForbidden {
			t.Fatalf("actor %s pending_requests = %v, want TOOL_FORBIDDEN", actor, terr)
		}
	}
}

// TestPendingRequestsProjectFilter covers the projectId filter (target issue /
// task project; a final_rollup with several issueIds matches when any issue is
// in the project) and the projectIds/multiProject projection.
func TestPendingRequestsProjectFilter(t *testing.T) {
	f, _, _, _, _, _ := seedPendingRequests(t)
	res, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{ProjectID: f.p1})
	if err != nil {
		t.Fatalf("projectId filter: %v", err)
	}
	// handback + final_rollup target the issue in f.p1; the proposal belongs to
	// f.p1 through its projectId, so it matches too.
	if res.Total != 3 || len(res.Items) != 3 {
		t.Fatalf("projectId filter total=%d items=%d, want 3", res.Total, len(res.Items))
	}
	sawProposal := false
	for _, row := range res.Items {
		if row.Kind == shared.RequestKindProposal {
			sawProposal = true
		}
		if row.ProjectID != f.p1 || len(row.ProjectIDs) != 1 || row.ProjectIDs[0] != f.p1 || row.MultiProject {
			t.Fatalf("project fields = %+v", row)
		}
	}
	if !sawProposal {
		t.Fatalf("proposal in f.p1 must match a projectId filter: %+v", res.Items)
	}
	if other, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{ProjectID: "prj-other"}); err != nil || other.Total != 0 {
		t.Fatalf("foreign projectId filter = %+v err=%v", other, err)
	}
}

// TestPendingRequestsSkipsNonExecutable covers the "非可执行卡不返回" rule and
// the one-time reconcile that supersedes legacy pending rows:
//   - a Handback left undecided on a done task is not returned;
//   - a Final Rollup whose issue is already accepted is not returned;
//   - the startup reconcile supersedes the legacy handback (idempotent).
func TestPendingRequestsSkipsNonExecutable(t *testing.T) {
	f, issue, task, handbackID, rollupID, _ := seedPendingRequests(t)

	before, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{})
	if err != nil || before.Total != 3 {
		t.Fatalf("baseline pending = %+v err=%v", before, err)
	}

	// Legacy handback on a done task: the P2a auto-supersede is undone (delete
	// the derived decision row) to simulate the pre-cleanup stock rows.
	if _, terr := workCallToolFull(t, f.e, f.leader, "task_status", map[string]any{
		"taskId": task.ID, "status": shared.TaskDone,
	}); terr != nil {
		t.Fatalf("task_status done: %v", terr)
	}
	if _, derr := f.e.db.Exec(`DELETE FROM request_decisions WHERE request_message_id = ?`, handbackID); derr != nil {
		t.Fatalf("restore legacy handback: %v", derr)
	}
	if got := workRequestView(t, f.e, handbackID); got["status"] != shared.RequestStatusPending {
		t.Fatalf("legacy handback status = %v, want pending", got["status"])
	}
	// The unified read model must not return the non-executable handback.
	afterHandback, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{Kind: shared.RequestKindHandback})
	if err != nil {
		t.Fatalf("pending after done: %v", err)
	}
	if afterHandback.Total != 0 {
		t.Fatalf("done-task handback returned: %+v", afterHandback.Items)
	}
	// ...while the CoS tool agrees (same read source).
	toolOut, terr := workCallToolFull(t, f.e, f.cosID, "pending_requests", map[string]any{"kind": "handback"})
	if terr != nil {
		t.Fatalf("pending_requests tool: %v", terr)
	}
	if total, _ := toolOut["total"].(float64); int(total) != 0 {
		t.Fatalf("tool total for non-executable handback = %v, want 0", toolOut["total"])
	}

	// Final Rollup whose issue is already accepted is not executable either.
	loaded, found, gerr := f.e.store.GetIssue(f.ctx, issue.ID)
	if gerr != nil || !found {
		t.Fatalf("load issue: found=%v err=%v", found, gerr)
	}
	loaded.Status = shared.IssueAccepted
	loaded.ClosedAt = nowString()
	if uerr := f.e.store.UpdateIssue(f.ctx, loaded); uerr != nil {
		t.Fatalf("accept issue: %v", uerr)
	}
	afterRollup, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{Kind: shared.RequestKindFinalRollup})
	if err != nil {
		t.Fatalf("pending after issue accepted: %v", err)
	}
	if afterRollup.Total != 0 {
		t.Fatalf("accepted-issue final_rollup returned: %+v", afterRollup.Items)
	}

	// The one-time reconcile supersedes the legacy undecided handback →
	// message view becomes superseded and a re-run changes nothing.
	f.e.app.reconcileStalePendingRequestsOnStartup(f.ctx)
	assertRequestStatus(t, f.e, handbackID, shared.RequestStatusSuperseded, "reconciled legacy handback")
	again := workRequestView(t, f.e, handbackID)
	if again["status"] != shared.RequestStatusSuperseded {
		t.Fatalf("reconciled handback status = %v", again["status"])
	}
	changed, rerr := f.e.app.requests.ReconcileStalePendingRequests(f.ctx, f.e.app.store, nowString())
	if rerr != nil || len(changed) != 0 {
		t.Fatalf("reconcile idempotency: changed=%v err=%v", changed, rerr)
	}
	// The proposal stays pending and executable through all of this.
	left, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{})
	if err != nil || left.Total != 1 || left.Items[0].Kind != shared.RequestKindProposal {
		t.Fatalf("pending after reconcile = %+v err=%v", left, err)
	}
	_ = rollupID
}
