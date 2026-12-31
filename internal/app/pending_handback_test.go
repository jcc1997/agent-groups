package app

import (
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// pinPendingHandbackNow pins the pending-handback clock for age/stale checks.
func pinPendingHandbackNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := pendingHandbackNow
	pendingHandbackNow = func() time.Time { return now }
	t.Cleanup(func() { pendingHandbackNow = prev })
}

func workTaskReadMap(t *testing.T, e *m7Env, agentID, taskID string) map[string]any {
	t.Helper()
	out, terr := workCallToolFull(t, e, agentID, "task_read", map[string]any{"taskId": taskID})
	if terr != nil {
		t.Fatalf("task_read %s: %v", taskID, terr)
	}
	return out
}

func workIssueReadMap(t *testing.T, e *m7Env, agentID, issueID string) map[string]any {
	t.Helper()
	out, terr := workCallToolFull(t, e, agentID, "issue_read", map[string]any{"issueId": issueID})
	if terr != nil {
		t.Fatalf("issue_read %s: %v", issueID, terr)
	}
	return out
}

func workOverviewPendingHandbacks(t *testing.T, e *m7Env) []shared.PendingHandback {
	t.Helper()
	ov, err := e.app.WorkOverview(e.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	return ov.PendingHandbacks
}

func backdateMessage(t *testing.T, e *m7Env, msgID string, at time.Time) {
	t.Helper()
	if _, err := e.db.Exec(`UPDATE messages SET created_at = ? WHERE id = ?`, at.UTC().Format(time.RFC3339), msgID); err != nil {
		t.Fatalf("backdate message %s: %v", msgID, err)
	}
}

// TestPendingHandbackVisibleInReadModels covers the read-side visibility:
// task_read carries pendingHandback on the task, issue_read exposes it on the
// same task list, and work_overview lists it with submitter + age.
func TestPendingHandbackVisibleInReadModels(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue HB", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task HB", nil)
	req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "Task HB 做完，证据见 PR", "taskId": task.ID,
	})
	reqID := messageID(t, req)

	taskOut := workTaskReadMap(t, f.e, f.leader, task.ID)
	hb, ok := taskOut["pendingHandback"].(map[string]any)
	if !ok {
		t.Fatalf("task_read pendingHandback = %#v, want object", taskOut["pendingHandback"])
	}
	if hb["messageId"] != reqID || hb["taskId"] != task.ID || hb["issueId"] != issue.ID {
		t.Fatalf("task_read pendingHandback = %v", hb)
	}
	if hb["status"] != shared.RequestStatusPending || hb["authorName"] != "阿牛" {
		t.Fatalf("task_read pendingHandback status/author = %v", hb)
	}
	if _, ok := hb["ageSeconds"].(float64); !ok {
		t.Fatalf("task_read pendingHandback missing ageSeconds: %v", hb)
	}
	if hb["stale"] != false {
		t.Fatalf("fresh pending handback must not be stale: %v", hb)
	}

	issueOut := workIssueReadMap(t, f.e, f.leader, issue.ID)
	rawTasks, ok := issueOut["tasks"].([]any)
	if !ok || len(rawTasks) != 1 {
		t.Fatalf("issue_read tasks = %#v", issueOut["tasks"])
	}
	issueTask, ok := rawTasks[0].(map[string]any)
	if !ok {
		t.Fatalf("issue_read task shape = %#v", rawTasks[0])
	}
	if issueTask["pendingHandback"] == nil {
		t.Fatalf("issue_read task missing pendingHandback: %v", issueTask)
	}

	// work_overview (CoS only) exposes the pending handback list over JSON.
	ovOut, terr := workCallToolFull(t, f.e, f.cosID, "work_overview", map[string]any{})
	if terr != nil {
		t.Fatalf("work_overview: %v", terr)
	}
	list, ok := ovOut["pendingHandbacks"].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("work_overview pendingHandbacks = %#v", ovOut["pendingHandbacks"])
	}
	item, ok := list[0].(map[string]any)
	if !ok {
		t.Fatalf("work_overview pendingHandbacks item = %#v", list[0])
	}
	if item["messageId"] != reqID || item["taskId"] != task.ID || item["issueId"] != issue.ID {
		t.Fatalf("work_overview pendingHandback item = %v", item)
	}
	if item["authorName"] != "阿牛" || item["status"] != shared.RequestStatusPending {
		t.Fatalf("work_overview pendingHandback author/status = %v", item)
	}
	if item["age"] == nil || item["ageSeconds"] == nil {
		t.Fatalf("work_overview pendingHandback missing age: %v", item)
	}
	if item["stale"] != false {
		t.Fatalf("fresh pending handback reported stale: %v", item)
	}

	// Approving clears the pending projection everywhere.
	t5CatchUp(t, f.e, f.leader, f.office)
	if _, derr := t5SayDecision(t, f.e, f.leader, f.office, reqID, true, "", "", "hb-approve"); derr != nil {
		t.Fatalf("approve handback: %v", derr)
	}
	if got := workOverviewPendingHandbacks(t, f.e); len(got) != 0 {
		t.Fatalf("pending handbacks after approve = %+v", got)
	}
	after := workTaskReadMap(t, f.e, f.leader, task.ID)
	if after["pendingHandback"] != nil {
		t.Fatalf("task_read pendingHandback after approve = %v", after["pendingHandback"])
	}
}

// TestPendingHandbackStaleAfterThreshold covers age/stale derivation: a
// handback pending longer than 24h is reported stale in work_overview and
// task_read; a fresh one is not.
func TestPendingHandbackStaleAfterThreshold(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Stale", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Stale", nil)
	req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "Task Stale 做完", "taskId": task.ID,
	})
	reqID := messageID(t, req)

	fresh := workOverviewPendingHandbacks(t, f.e)
	if len(fresh) != 1 || fresh[0].Stale || fresh[0].AgeSeconds > 60 || fresh[0].Age == "" {
		t.Fatalf("fresh pending handback = %+v", fresh)
	}

	backdateMessage(t, f.e, reqID, time.Now().UTC().Add(-25*time.Hour))

	stale := workOverviewPendingHandbacks(t, f.e)
	if len(stale) != 1 {
		t.Fatalf("pending handbacks after backdate = %+v", stale)
	}
	if !stale[0].Stale || stale[0].AgeSeconds < shared.PendingHandbackStaleAfter {
		t.Fatalf("backdated pending handback not stale: %+v", stale[0])
	}
	if stale[0].Age != "1d" {
		t.Fatalf("backdated pending handback age = %q, want 1d", stale[0].Age)
	}

	taskOut := workTaskReadMap(t, f.e, f.leader, task.ID)
	hb, ok := taskOut["pendingHandback"].(map[string]any)
	if !ok {
		t.Fatalf("task_read pendingHandback = %#v", taskOut["pendingHandback"])
	}
	if hb["stale"] != true {
		t.Fatalf("task_read pendingHandback not stale: %v", hb)
	}
}

// TestTaskDoneSupersedesPendingHandback covers auto-supersede when a task is
// closed outside the approval flow (here: Leader task_status=done): the
// pending handback becomes superseded, a message.updated event is published,
// and work_overview/task_read stop advertising it.
func TestTaskDoneSupersedesPendingHandback(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Done", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Done", nil)
	req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "Task Done 做完", "taskId": task.ID,
	})
	reqID := messageID(t, req)
	assertRequestStatus(t, f.e, reqID, shared.RequestStatusPending, "before done")

	eventBefore := f.e.app.Bus().LastID()
	if _, terr := workCallToolFull(t, f.e, f.leader, "task_status", map[string]any{
		"taskId": task.ID, "status": shared.TaskDone,
	}); terr != nil {
		t.Fatalf("task_status done: %v", terr)
	}

	assertRequestStatus(t, f.e, reqID, shared.RequestStatusSuperseded, "after task done")
	ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqID)
	if len(ups) != 1 {
		t.Fatalf("superseded handback message.updated count = %d, want 1", len(ups))
	}
	if views := t5RequestsOf(t, ups[0]); views[0]["status"] != shared.RequestStatusSuperseded {
		t.Fatalf("message.updated projection = %v", views[0])
	}
	if got := workOverviewPendingHandbacks(t, f.e); len(got) != 0 {
		t.Fatalf("pending handbacks after task done = %+v", got)
	}
	taskOut := workTaskReadMap(t, f.e, f.leader, task.ID)
	if taskOut["pendingHandback"] != nil {
		t.Fatalf("task_read pendingHandback after done = %v", taskOut["pendingHandback"])
	}
}

// TestHandbackReplaceSupersedesPrevious covers replace semantics: sending a
// new handback card for the same task supersedes the older pending card so a
// task never shows two pending handbacks.
func TestHandbackReplaceSupersedesPrevious(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Replace", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Replace", nil)
	first := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "第一次交回", "taskId": task.ID,
	})
	firstID := messageID(t, first)

	eventBefore := f.e.app.Bus().LastID()
	second := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "替换交回", "taskId": task.ID,
	})
	secondID := messageID(t, second)

	assertRequestStatus(t, f.e, firstID, shared.RequestStatusSuperseded, "replaced card")
	assertRequestStatus(t, f.e, secondID, shared.RequestStatusPending, "replacement card")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, firstID); len(ups) != 1 {
		t.Fatalf("replaced handback message.updated count = %d, want 1", len(ups))
	}
	pending := workOverviewPendingHandbacks(t, f.e)
	if len(pending) != 1 || pending[0].MessageID != secondID {
		t.Fatalf("pending handbacks after replace = %+v", pending)
	}
	taskOut := workTaskReadMap(t, f.e, f.leader, task.ID)
	hb, ok := taskOut["pendingHandback"].(map[string]any)
	if !ok || hb["messageId"] != secondID {
		t.Fatalf("task_read pendingHandback after replace = %v", taskOut["pendingHandback"])
	}

	// The replacement card still approves normally.
	t5CatchUp(t, f.e, f.leader, f.office)
	if _, derr := t5SayDecision(t, f.e, f.leader, f.office, secondID, true, "", "", "replace-approve"); derr != nil {
		t.Fatalf("approve replacement handback: %v", derr)
	}
	got, found, err := f.e.store.GetTask(f.ctx, task.ID)
	if err != nil || !found || got.Status != shared.TaskDone {
		t.Fatalf("task after approving replacement = %+v found=%v err=%v", got, found, err)
	}
}

// TestHandbackApproveSupersedesSiblingPending covers legacy/duplicate pending
// cards: when one handback is approved, every other undecided handback for the
// same task becomes superseded.
func TestHandbackApproveSupersedesSiblingPending(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Siblings", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Siblings", nil)
	first := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "旧卡", "taskId": task.ID,
	})
	firstID := messageID(t, first)
	second := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "新卡", "taskId": task.ID,
	})
	secondID := messageID(t, second)

	// Simulate a legacy duplicate: drop the derived superseded row so both
	// cards are undecided again (stored message content is untouched).
	if _, err := f.e.db.Exec(`DELETE FROM request_decisions WHERE request_message_id = ?`, firstID); err != nil {
		t.Fatalf("restore legacy duplicate: %v", err)
	}
	if pending := workOverviewPendingHandbacks(t, f.e); len(pending) != 2 {
		t.Fatalf("legacy duplicate pending handbacks = %+v", pending)
	}

	t5CatchUp(t, f.e, f.leader, f.office)
	if _, derr := t5SayDecision(t, f.e, f.leader, f.office, secondID, true, "", "", "sibling-approve"); derr != nil {
		t.Fatalf("approve handback: %v", derr)
	}
	assertRequestStatus(t, f.e, secondID, shared.RequestStatusApproved, "approved card")
	assertRequestStatus(t, f.e, firstID, shared.RequestStatusSuperseded, "sibling card")
	if pending := workOverviewPendingHandbacks(t, f.e); len(pending) != 0 {
		t.Fatalf("pending handbacks after approve = %+v", pending)
	}
}

// TestTaskReassignSupersedesPendingHandback covers reassignment: task_assign
// and task_update owner changes supersede the old owner's pending handback.
func TestTaskReassignSupersedesPendingHandback(t *testing.T) {
	f := newWorkDecisionEnv(t)
	other, _ := f.e.createNiuma(f.leader, "二牛")
	issue := f.seedIssue(f.p1, f.leader, "Issue Reassign", nil)
	taskA := f.seedTask(issue.ID, f.niuma, "Task Assign", nil)
	taskB := f.seedTask(issue.ID, f.niuma, "Task Update", nil)
	reqA := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "A 交回", "taskId": taskA.ID,
	})
	reqB := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "B 交回", "taskId": taskB.ID,
	})

	if _, terr := workCallToolFull(t, f.e, f.leader, "task_assign", map[string]any{
		"taskId": taskA.ID, "ownerAgentId": other,
	}); terr != nil {
		t.Fatalf("task_assign: %v", terr)
	}
	assertRequestStatus(t, f.e, messageID(t, reqA), shared.RequestStatusSuperseded, "reassigned via task_assign")

	if _, terr := workCallToolFull(t, f.e, f.leader, "task_update", map[string]any{
		"taskId": taskB.ID, "ownerAgentId": other,
	}); terr != nil {
		t.Fatalf("task_update owner: %v", terr)
	}
	assertRequestStatus(t, f.e, messageID(t, reqB), shared.RequestStatusSuperseded, "reassigned via task_update")

	if pending := workOverviewPendingHandbacks(t, f.e); len(pending) != 0 {
		t.Fatalf("pending handbacks after reassignment = %+v", pending)
	}
}

// TestRequestWithdrawTool covers the submitter withdraw tool: only the author
// can withdraw, only an undecided handback request, and a second withdraw (or
// any withdraw after a decision) is a CONFLICT.
func TestRequestWithdrawTool(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Withdraw", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Withdraw", nil)
	req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "Task Withdraw 做完", "taskId": task.ID,
	})
	reqID := messageID(t, req)

	// The Leader (recipient, not author) cannot withdraw the submitter's card.
	if _, terr := workCallToolFull(t, f.e, f.leader, "request_withdraw", map[string]any{
		"requestMessageId": reqID,
	}); terr == nil || terr.Code != shared.CodeForbidden {
		t.Fatalf("leader withdraw = %v, want FORBIDDEN", terr)
	}
	// A non-handback request is out of scope.
	rollup := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批", "issueIds": []string{issue.ID},
	})
	if _, terr := workCallToolFull(t, f.e, f.leader, "request_withdraw", map[string]any{
		"requestMessageId": messageID(t, rollup),
	}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("non-handback withdraw = %v, want BAD_ARG", terr)
	}

	eventBefore := f.e.app.Bus().LastID()
	out, terr := workCallToolFull(t, f.e, f.niuma, "request_withdraw", map[string]any{
		"requestMessageId": reqID,
	})
	if terr != nil {
		t.Fatalf("author withdraw: %v", terr)
	}
	if out["status"] != shared.RequestStatusWithdrawn || out["requestMessageId"] != reqID {
		t.Fatalf("withdraw result = %v", out)
	}
	assertRequestStatus(t, f.e, reqID, shared.RequestStatusWithdrawn, "withdrawn")
	if ups := t5UpdatedEventsFor(t, f.e, eventBefore, reqID); len(ups) != 1 {
		t.Fatalf("withdrawn handback message.updated count = %d, want 1", len(ups))
	}
	if pending := workOverviewPendingHandbacks(t, f.e); len(pending) != 0 {
		t.Fatalf("pending handbacks after withdraw = %+v", pending)
	}
	taskOut := workTaskReadMap(t, f.e, f.leader, task.ID)
	if taskOut["pendingHandback"] != nil {
		t.Fatalf("task_read pendingHandback after withdraw = %v", taskOut["pendingHandback"])
	}

	// Withdrawing an already withdrawn card conflicts.
	if _, terr := workCallToolFull(t, f.e, f.niuma, "request_withdraw", map[string]any{
		"requestMessageId": reqID,
	}); terr == nil || terr.Code != shared.CodeConflict {
		t.Fatalf("second withdraw = %v, want CONFLICT", terr)
	}

	// Withdrawing after an approval conflicts with the existing decision.
	second := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "再交回", "taskId": task.ID,
	})
	secondID := messageID(t, second)
	t5CatchUp(t, f.e, f.leader, f.office)
	if _, derr := t5SayDecision(t, f.e, f.leader, f.office, secondID, true, "", "", "withdraw-conflict-approve"); derr != nil {
		t.Fatalf("approve second handback: %v", derr)
	}
	if _, terr := workCallToolFull(t, f.e, f.niuma, "request_withdraw", map[string]any{
		"requestMessageId": secondID,
	}); terr == nil || terr.Code != shared.CodeConflict {
		t.Fatalf("withdraw after approval = %v, want CONFLICT", terr)
	}
}

// TestLegacyPendingHandbackOnDoneTaskStaysVisibleStale covers old data: an
// undecided handback left on an already-done task is not rewritten; it stays
// visible in work_overview as stale with taskStatus=done, while task_read does
// not advertise "待审批" on a done task.
func TestLegacyPendingHandbackOnDoneTaskStaysVisibleStale(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "Issue Legacy", nil)
	task := f.seedTask(issue.ID, f.niuma, "Task Legacy", nil)
	req := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"body": "Task Legacy 做完", "taskId": task.ID,
	})
	reqID := messageID(t, req)
	if _, terr := workCallToolFull(t, f.e, f.leader, "task_status", map[string]any{
		"taskId": task.ID, "status": shared.TaskDone,
	}); terr != nil {
		t.Fatalf("task_status done: %v", terr)
	}
	// Legacy shape: the task is done but the handback has no decision row.
	if _, err := f.e.db.Exec(`DELETE FROM request_decisions WHERE request_message_id = ?`, reqID); err != nil {
		t.Fatalf("simulate legacy pending: %v", err)
	}
	backdateMessage(t, f.e, reqID, time.Now().UTC().Add(-26*time.Hour))

	pending := workOverviewPendingHandbacks(t, f.e)
	if len(pending) != 1 {
		t.Fatalf("legacy pending handbacks = %+v", pending)
	}
	if !pending[0].Stale || pending[0].TaskStatus != shared.TaskDone || pending[0].MessageID != reqID {
		t.Fatalf("legacy pending handback = %+v", pending[0])
	}
	assertRequestStatus(t, f.e, reqID, shared.RequestStatusPending, "legacy unchanged")
	taskOut := workTaskReadMap(t, f.e, f.leader, task.ID)
	if taskOut["pendingHandback"] != nil {
		t.Fatalf("done task must not advertise pendingHandback: %v", taskOut["pendingHandback"])
	}
}

func decodePendingHandbackJSON(t *testing.T, raw any) shared.PendingHandback {
	t.Helper()
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal pending handback: %v", err)
	}
	var out shared.PendingHandback
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("decode pending handback: %v", err)
	}
	return out
}
