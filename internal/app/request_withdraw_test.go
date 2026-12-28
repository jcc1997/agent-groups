package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func requestStatusOf(t *testing.T, e *m7Env, requestID string) string {
	t.Helper()
	view := workRequestView(t, e, requestID)
	status, _ := view["status"].(string)
	return status
}

func assertRequestStatus(t *testing.T, e *m7Env, requestID, want, label string) {
	t.Helper()
	if got := requestStatusOf(t, e, requestID); got != want {
		t.Fatalf("%s request %s status = %q, want %q", label, requestID, got, want)
	}
}

func awaitingCoSIDs(t *testing.T, e *m7Env) map[string]bool {
	t.Helper()
	ov, err := e.app.WorkOverview(e.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	out := map[string]bool{}
	for _, item := range ov.AwaitingCoS {
		if item.RequestMessageID != "" {
			out[item.RequestMessageID] = true
		}
	}
	return out
}

// TestIssueCancelWithdrawsPendingRequests covers issue-level withdrawal:
// cancelling an issue marks undecided final_rollup requests targeting it and
// handback requests for its tasks as withdrawn, publishes message.updated for
// each, clears issue pendingRequest/work_overview, and leaves unrelated or
// already-decided requests untouched. Repeated cancel is an idempotent no-op.
func TestIssueCancelWithdrawsPendingRequests(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issueA := f.seedIssue(f.p1, f.leader, "Issue A", nil)
	taskA1 := f.seedTask(issueA.ID, f.niuma, "Task A1", nil)
	taskA2 := f.seedTask(issueA.ID, f.niuma, "Task A2", nil)
	issueB := f.seedIssue(f.p1, f.leader, "Issue B", nil)
	taskB := f.seedTask(issueB.ID, f.niuma, "Task B", nil)
	issueC := f.seedIssue(f.p1, f.leader, "Issue C", nil)

	reqMulti := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 A+C", "issueIds": []string{issueA.ID, issueC.ID},
	}))
	reqRollupA := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 A", "issueIds": []string{issueA.ID},
	}))
	reqRollupB := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 B", "issueIds": []string{issueB.ID},
	}))
	reqHandA := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "A1 做完", "taskId": taskA1.ID,
	}))
	reqHandDecided := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "A2 做完", "taskId": taskA2.ID,
	}))
	reqHandB := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "B 做完", "taskId": taskB.ID,
	}))
	reqProposal := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"body": "提个建议", "projectId": f.p1, "title": "新 issue", "background": "背景", "desiredResult": "结果",
	}))

	// Reject one request first: it is already decided and must not be overwritten.
	t5CatchUp(t, f.e, f.leader, f.office)
	if _, terr := t5SayDecision(t, f.e, f.leader, f.office, reqHandDecided, false, "还差一点", "", "withdraw-reject"); terr != nil {
		t.Fatalf("reject handback: %v", terr)
	}
	assertRequestStatus(t, f.e, reqHandDecided, shared.RequestStatusRejected, "pre-cancel")

	// Before cancel: issue A has pending final rollup and work_overview lists it.
	readA, err := f.e.app.ReadIssue(f.ctx, issueA.ID)
	if err != nil || readA.Issue.PendingRequest == nil {
		t.Fatalf("issue A pending before cancel = %+v err=%v", readA.Issue.PendingRequest, err)
	}
	if ids := awaitingCoSIDs(t, f.e); !ids[reqRollupA] || !ids[reqMulti] || !ids[reqRollupB] || !ids[reqProposal] {
		t.Fatalf("awaitingCoS before cancel = %v", ids)
	}

	eventBefore := f.e.app.Bus().LastID()
	cancelled, err := f.e.app.BossCancelIssue(f.ctx, issueA.ID, "不需要了")
	if err != nil || cancelled.Status != shared.IssueCancelled {
		t.Fatalf("BossCancelIssue = %+v err=%v", cancelled, err)
	}

	for _, id := range []string{reqRollupA, reqMulti, reqHandA} {
		assertRequestStatus(t, f.e, id, shared.RequestStatusWithdrawn, "after cancel")
		ups := t5UpdatedEventsFor(t, f.e, eventBefore, id)
		if len(ups) != 1 {
			t.Fatalf("withdrawn request %s message.updated count = %d, want 1", id, len(ups))
		}
		view := t5RequestsOf(t, ups[0])[0]
		if view["status"] != shared.RequestStatusWithdrawn {
			t.Fatalf("withdrawn request %s event projection = %v", id, view)
		}
		if _, hasPendingWith := view["pendingWith"]; hasPendingWith {
			t.Fatalf("withdrawn request %s event kept pendingWith: %v", id, view)
		}
	}
	// Unrelated pending requests and the already-rejected request stay untouched.
	assertRequestStatus(t, f.e, reqRollupB, shared.RequestStatusPending, "unrelated")
	assertRequestStatus(t, f.e, reqHandB, shared.RequestStatusPending, "unrelated")
	assertRequestStatus(t, f.e, reqProposal, shared.RequestStatusPending, "unrelated")
	assertRequestStatus(t, f.e, reqHandDecided, shared.RequestStatusRejected, "decided")
	for _, id := range []string{reqRollupB, reqHandB, reqProposal, reqHandDecided} {
		if ups := t5UpdatedEventsFor(t, f.e, eventBefore, id); len(ups) != 0 {
			t.Fatalf("unrelated/decided request %s published %d updates", id, len(ups))
		}
	}

	// Projections: cancelled/affected issues no longer show pendingRequest;
	// work_overview drops the withdrawn requests but keeps the unrelated ones.
	readA, err = f.e.app.ReadIssue(f.ctx, issueA.ID)
	if err != nil || readA.Issue.PendingRequest != nil {
		t.Fatalf("issue A pending after cancel = %+v err=%v", readA.Issue.PendingRequest, err)
	}
	readC, err := f.e.app.ReadIssue(f.ctx, issueC.ID)
	if err != nil || readC.Issue.PendingRequest != nil {
		t.Fatalf("issue C pending after cancel = %+v err=%v", readC.Issue.PendingRequest, err)
	}
	readB, err := f.e.app.ReadIssue(f.ctx, issueB.ID)
	if err != nil || readB.Issue.PendingRequest == nil || readB.Issue.PendingRequest.MessageID != reqRollupB {
		t.Fatalf("issue B pending after cancel = %+v err=%v", readB.Issue.PendingRequest, err)
	}
	ids := awaitingCoSIDs(t, f.e)
	if ids[reqRollupA] || ids[reqMulti] {
		t.Fatalf("awaitingCoS kept withdrawn requests: %v", ids)
	}
	if !ids[reqRollupB] || !ids[reqProposal] {
		t.Fatalf("awaitingCoS lost unrelated requests: %v", ids)
	}

	// A decision racing after the withdrawal is rejected as already withdrawn
	// and never overwrites the withdrawn state.
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, reqRollupA, true, "", "", "withdraw-after-cancel"); terr == nil ||
		terr.Code != shared.CodeConflict || !strings.Contains(terr.Message, "withdrawn") {
		t.Fatalf("decision after withdraw = %v, want CONFLICT already withdrawn", terr)
	}
	assertRequestStatus(t, f.e, reqRollupA, shared.RequestStatusWithdrawn, "after late decision")

	// Repeat cancel: idempotent, no errors and no extra message.updated events.
	eventBefore = f.e.app.Bus().LastID()
	again, err := f.e.app.BossCancelIssue(f.ctx, issueA.ID, "再次取消")
	if err != nil || again.Status != shared.IssueCancelled {
		t.Fatalf("repeat cancel = %+v err=%v", again, err)
	}
	for _, id := range []string{reqRollupA, reqMulti, reqHandA} {
		if ups := t5UpdatedEventsFor(t, f.e, eventBefore, id); len(ups) != 0 {
			t.Fatalf("repeat cancel republished %s: %d", id, len(ups))
		}
	}
}

// TestIssueArchiveWithdrawsPendingRequests covers the archive trigger (for
// example an accepted issue archived with a legacy undecided request still
// linked to it or its tasks).
func TestIssueArchiveWithdrawsPendingRequests(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issueD := f.seedIssue(f.p1, f.leader, "Issue D", nil)
	taskD := f.seedTask(issueD.ID, f.niuma, "Task D", nil)
	issueE := f.seedIssue(f.p1, f.leader, "Issue E", nil)

	reqRollupD := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 D", "issueIds": []string{issueD.ID},
	}))
	reqHandD := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "D 做完", "taskId": taskD.ID,
	}))
	reqRollupE := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 E", "issueIds": []string{issueE.ID},
	}))

	// Simulate legacy state: the issue became accepted without a decision row.
	stored := workStoredIssue(t, f.e, issueD.ID)
	stored.Status = shared.IssueAccepted
	stored.ClosedAt = nowString()
	if err := f.e.store.UpdateIssue(f.ctx, stored); err != nil {
		t.Fatalf("seed accepted issue D: %v", err)
	}
	eventBefore := f.e.app.Bus().LastID()
	archived := true
	if _, err := f.e.app.UpdateIssueBy(f.ctx, f.cosID, issueD.ID, IssuePatchInput{Archived: &archived}); err != nil {
		t.Fatalf("archive issue D: %v", err)
	}

	for _, id := range []string{reqRollupD, reqHandD} {
		assertRequestStatus(t, f.e, id, shared.RequestStatusWithdrawn, "after archive")
		if ups := t5UpdatedEventsFor(t, f.e, eventBefore, id); len(ups) != 1 {
			t.Fatalf("archive withdrawn request %s message.updated count = %d, want 1", id, len(ups))
		}
	}
	assertRequestStatus(t, f.e, reqRollupE, shared.RequestStatusPending, "unrelated")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqRollupE); len(ups) != 0 {
		t.Fatalf("archive published unrelated request updates: %d", len(ups))
	}
}

// TestTaskCancelWithdrawsHandback covers task-level withdrawal through both
// task_status and task_update, leaving other tasks/issues and decided requests
// untouched, and idempotent repeat cancellation.
func TestTaskCancelWithdrawsHandback(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issueF := f.seedIssue(f.p1, f.leader, "Issue F", nil)
	taskF1 := f.seedTask(issueF.ID, f.niuma, "Task F1", nil)
	taskF2 := f.seedTask(issueF.ID, f.niuma, "Task F2", nil)
	issueG := f.seedIssue(f.p1, f.leader, "Issue G", nil)
	taskG := f.seedTask(issueG.ID, f.niuma, "Task G", nil)

	reqF1 := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "F1 做完", "taskId": taskF1.ID,
	}))
	reqF2 := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "F2 做完", "taskId": taskF2.ID,
	}))
	reqG := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "G 做完", "taskId": taskG.ID,
	}))
	reqRollup := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 F", "issueIds": []string{issueF.ID},
	}))

	// task_status cancel by the task's own niuma is rejected (AG-12) with no
	// task change and no request withdrawal.
	eventBefore := f.e.app.Bus().LastID()
	if _, terr := workCallToolFull(t, f.e, f.niuma, "task_status", map[string]any{
		"taskId": taskF1.ID, "status": shared.TaskCancelled, "reason": "不用做了",
	}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("niuma task_status cancelled: want BAD_ARG, got %v", terr)
	}
	assertRequestStatus(t, f.e, reqF1, shared.RequestStatusPending, "niuma task_status cancel rejected")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqF1); len(ups) != 0 {
		t.Fatalf("rejected niuma cancel published message.updated = %v", ups)
	}

	// task_status cancel by the responsible leader withdraws the handback.
	eventBefore = f.e.app.Bus().LastID()
	if _, terr := workCallToolFull(t, f.e, f.leader, "task_status", map[string]any{
		"taskId": taskF1.ID, "status": shared.TaskCancelled, "reason": "不用做了",
	}); terr != nil {
		t.Fatalf("task_status cancelled: %v", terr)
	}
	assertRequestStatus(t, f.e, reqF1, shared.RequestStatusWithdrawn, "task_status cancel")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqF1); len(ups) != 1 || t5RequestsOf(t, ups[0])[0]["status"] != shared.RequestStatusWithdrawn {
		t.Fatalf("task_status cancel message.updated = %v", ups)
	}
	assertRequestStatus(t, f.e, reqF2, shared.RequestStatusPending, "other task")
	assertRequestStatus(t, f.e, reqG, shared.RequestStatusPending, "other issue")
	assertRequestStatus(t, f.e, reqRollup, shared.RequestStatusPending, "same issue rollup")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqF2); len(ups) != 0 {
		t.Fatalf("task cancel published other task updates: %d", len(ups))
	}

	// task_update cancel by the responsible leader.
	eventBefore = f.e.app.Bus().LastID()
	if _, terr := workCallToolFull(t, f.e, f.leader, "task_update", map[string]any{
		"taskId": taskF2.ID, "status": shared.TaskCancelled,
	}); terr != nil {
		t.Fatalf("task_update cancelled: %v", terr)
	}
	assertRequestStatus(t, f.e, reqF2, shared.RequestStatusWithdrawn, "task_update cancel")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqF2); len(ups) != 1 {
		t.Fatalf("task_update cancel message.updated count = %d, want 1", len(ups))
	}
	assertRequestStatus(t, f.e, reqG, shared.RequestStatusPending, "other issue")
	assertRequestStatus(t, f.e, reqRollup, shared.RequestStatusPending, "same issue rollup")
	if readG, err := f.e.app.ReadIssue(f.ctx, issueF.ID); err != nil || readG.Issue.PendingRequest == nil || readG.Issue.PendingRequest.MessageID != reqRollup {
		t.Fatalf("issue F pending after task cancels = %+v err=%v", readG.Issue.PendingRequest, err)
	}

	// Repeat cancel: no errors, no extra request updates.
	eventBefore = f.e.app.Bus().LastID()
	if _, terr := workCallToolFull(t, f.e, f.leader, "task_update", map[string]any{
		"taskId": taskF2.ID, "status": shared.TaskCancelled,
	}); terr != nil {
		t.Fatalf("repeat task cancel: %v", terr)
	}
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqF2); len(ups) != 0 {
		t.Fatalf("repeat task cancel republished request updates: %d", len(ups))
	}
}

// TestReconcileCancelConvergenceWithdrawsRequests covers the explicit task
// reconcile path converging a cancelled issue: open tasks become cancelled and
// legacy undecided requests tied to the issue/tasks are withdrawn in the same
// transaction.
func TestReconcileCancelConvergenceWithdrawsRequests(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue R", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task R", nil)
	rollup := messageID(t, workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 R", "issueIds": []string{issue.ID},
	}))
	handback := messageID(t, workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "R 做完", "taskId": task.ID,
	}))

	// Legacy state: the issue was cancelled without going through the app path.
	stored := workStoredIssue(t, f.e, issue.ID)
	stored.Status = shared.IssueCancelled
	stored.ClosedAt = nowString()
	if err := f.e.store.UpdateIssue(f.ctx, stored); err != nil {
		t.Fatalf("seed cancelled issue: %v", err)
	}
	eventBefore := f.e.app.Bus().LastID()
	if _, err := f.e.app.BossReconcileIssueTasks(f.ctx, issue.ID, shared.TaskReconcileInput{Reason: "cleanup"}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if got := workStoredTask(t, f.e, task.ID).Status; got != shared.TaskCancelled {
		t.Fatalf("reconciled task status = %s, want cancelled", got)
	}
	for _, id := range []string{rollup, handback} {
		assertRequestStatus(t, f.e, id, shared.RequestStatusWithdrawn, "after reconcile")
		if ups := t5UpdatedEventsFor(t, f.e, eventBefore, id); len(ups) != 1 {
			t.Fatalf("reconcile withdrawn request %s message.updated count = %d, want 1", id, len(ups))
		}
	}
}
