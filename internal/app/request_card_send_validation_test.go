package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// workInsertRequestMessage stores a request message directly through the
// store, bypassing room_say send-time validation. Tests use it to simulate a
// legacy/forged stored request when exercising approval/projection defense in
// depth; valid request cards are sent through workSendRequest/workSendRequestParts.
func workInsertRequestMessage(t *testing.T, e *m7Env, authorID, roomID string, parts ...map[string]any) shared.Message {
	t.Helper()
	raw, err := json.Marshal(parts)
	if err != nil {
		t.Fatalf("marshal inserted request parts: %v", err)
	}
	var content shared.Content
	if err := json.Unmarshal(raw, &content); err != nil {
		t.Fatalf("decode inserted request parts: %v", err)
	}
	authorKind := ""
	if ag, found, gerr := e.store.GetAgent(e.ctx, authorID); gerr != nil {
		t.Fatalf("lookup inserted request author %s: %v", authorID, gerr)
	} else if found {
		authorKind = ag.Role
	}
	msg := shared.Message{
		ID: id.New("msg"), RoomID: roomID, Seq: t5Latest(t, e, roomID) + 1,
		AuthorID: authorID, AuthorKind: authorKind,
		Content: content, Kind: shared.MessageText,
		Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
	}
	if err := e.store.InsertMessage(e.ctx, msg); err != nil {
		t.Fatalf("insert request message: %v", err)
	}
	return msg
}

type rcsvTableCounts struct {
	messages         int
	deliveries       int
	notices          int
	audits           int
	requestDecisions int
	outbox           int
	threadFollowers  int
}

func rcsvCounts(t *testing.T, e *m7Env) rcsvTableCounts {
	t.Helper()
	count := func(table string) int {
		t.Helper()
		var n int
		if err := e.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	return rcsvTableCounts{
		messages:         count("messages"),
		deliveries:       count("deliveries"),
		notices:          count("notices"),
		audits:           count("audit_log"),
		requestDecisions: count("request_decisions"),
		outbox:           count("outbox"),
		threadFollowers:  count("thread_followers"),
	}
}

func rcsvAssertNoSideEffects(t *testing.T, e *m7Env, roomID string, beforeCounts rcsvTableCounts, beforeSeq, beforeEvents int64) {
	t.Helper()
	if got := rcsvCounts(t, e); got != beforeCounts {
		t.Fatalf("rejected request changed table counts: before=%+v after=%+v", beforeCounts, got)
	}
	if got := t5Latest(t, e, roomID); got != beforeSeq {
		t.Fatalf("rejected request changed room latestSeq %d -> %d", beforeSeq, got)
	}
	if evs := e.eventsSince(beforeEvents); len(evs) != 0 {
		// Background agent lifecycle events from fixture startup are unrelated
		// to the rejected send; no room/message/decision/work event may appear.
		for _, ev := range evs {
			if ev.Type == "agent.status" || ev.Type == "agent.working" {
				continue
			}
			t.Fatalf("rejected request published event %s: %s", ev.Type, string(ev.Data))
		}
	}
}

func rcsvAssertError(t *testing.T, label string, terr *shared.Error, wantCode string, wantMsgIndex, wantPartIndex int) {
	t.Helper()
	if terr == nil {
		t.Fatalf("%s: request was accepted, want %s", label, wantCode)
	}
	if terr.Code != wantCode {
		t.Fatalf("%s: error code = %s (%s), want %s", label, terr.Code, terr.Message, wantCode)
	}
	if strings.TrimSpace(terr.Message) == "" || strings.TrimSpace(terr.Hint) == "" {
		t.Fatalf("%s: error missing message/hint: message=%q hint=%q", label, terr.Message, terr.Hint)
	}
	details, ok := terr.Details.(map[string]any)
	if !ok {
		t.Fatalf("%s: error missing details: %+v", label, terr.Details)
	}
	if details["messageIndex"] != wantMsgIndex || details["partIndex"] != wantPartIndex {
		t.Fatalf("%s: error details = %+v, want messageIndex=%d partIndex=%d", label, details, wantMsgIndex, wantPartIndex)
	}
}

// TestRequestCardSendValidationRejectsInvalidTargets proves room_say rejects
// request cards whose targets would make them unapprovable (and invisible to
// work_overview/pendingRequest) before any message, delivery, notice, audit,
// decision row or event is written; approval of the same legacy stored card
// returns the same error code and hint.
func TestRequestCardSendValidationRejectsInvalidTargets(t *testing.T) {
	f := newWorkDecisionEnv(t)
	otherLeader, _ := f.e.createLeader("Leader B")
	otherNiuma, _ := f.e.createNiuma(otherLeader, "阿花")
	p2 := f.seedProject("Project Two").ID
	now := "2026-01-02T00:00:00Z"

	validIssue := f.seedIssue(f.p1, f.leader, "valid issue", nil)
	otherOwnerIssue := f.seedIssue(f.p1, otherLeader, "other leader issue", nil)
	otherProjectIssue := f.seedIssue(p2, f.leader, "other project issue", nil)
	acceptedIssue := f.seedIssue(f.p1, f.leader, "accepted issue", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = now
	})
	closedIssue := f.seedIssue(f.p1, f.leader, "closed issue", func(i *shared.Issue) {
		i.Status = shared.IssueClosed
		i.ClosedAt = now
	})
	cancelledIssue := f.seedIssue(f.p1, f.leader, "cancelled issue", func(i *shared.Issue) {
		i.Status = shared.IssueCancelled
		i.ClosedAt = now
	})
	archivedIssue := f.seedIssue(f.p1, f.leader, "archived issue", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = now
		i.ArchivedAt = now
	})

	otherNiumaTask := f.seedTask(validIssue.ID, otherNiuma, "other niuma task", nil)
	doneTask := f.seedTask(validIssue.ID, f.niuma, "done task", func(task *shared.Task) {
		task.Status = shared.TaskDone
	})
	cancelledTask := f.seedTask(validIssue.ID, f.niuma, "cancelled task", func(task *shared.Task) {
		task.Status = shared.TaskCancelled
	})
	backlogTask := f.seedTask(validIssue.ID, f.niuma, "backlog task", func(task *shared.Task) {
		task.Status = shared.TaskBacklog
	})
	cancelledIssueTask := f.seedTask(cancelledIssue.ID, f.niuma, "cancelled issue task", nil)

	cases := []struct {
		name       string
		actor      string
		room       string
		approver   string
		parts      []map[string]any
		wantCode   string
		wantHintTo string
	}{
		{
			name: "handback missing taskId", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, nil)},
			wantCode: shared.CodeBadArg, wantHintTo: "taskId",
		},
		{
			name: "handback unknown task", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, map[string]any{"taskId": "tsk_missing"})},
			wantCode: shared.CodeNotFound, wantHintTo: "task_list",
		},
		{
			name: "handback task owned by another niuma", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, map[string]any{"taskId": otherNiumaTask.ID})},
			wantCode: shared.CodeBadArg, wantHintTo: "ownerAgentId",
		},
		{
			name: "handback done task", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, map[string]any{"taskId": doneTask.ID})},
			wantCode: shared.CodeConflict, wantHintTo: "in_progress",
		},
		{
			name: "handback cancelled task", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, map[string]any{"taskId": cancelledTask.ID})},
			wantCode: shared.CodeConflict, wantHintTo: "in_progress",
		},
		{
			name: "handback backlog task", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, map[string]any{"taskId": backlogTask.ID})},
			wantCode: shared.CodeConflict, wantHintTo: "in_progress",
		},
		{
			name: "handback task under cancelled issue", actor: f.niuma, room: f.office, approver: f.leader,
			parts:    []map[string]any{workReqPart(shared.RequestKindHandback, map[string]any{"taskId": cancelledIssueTask.ID})},
			wantCode: shared.CodeConflict, wantHintTo: "cancelled or archived",
		},
		{
			name: "final_rollup missing issueIds", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, nil)},
			wantCode: shared.CodeBadArg, wantHintTo: "issueIds",
		},
		{
			name: "final_rollup empty issueIds", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{"", "  "}})},
			wantCode: shared.CodeBadArg, wantHintTo: "issueIds",
		},
		{
			name: "final_rollup unknown issue", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{validIssue.ID, "iss_missing"}})},
			wantCode: shared.CodeNotFound, wantHintTo: "issue_list",
		},
		{
			name: "final_rollup issue owned by another leader", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{otherOwnerIssue.ID}})},
			wantCode: shared.CodeBadArg, wantHintTo: "ownerAgentId",
		},
		{
			name: "final_rollup issues across projects", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{validIssue.ID, otherProjectIssue.ID}})},
			wantCode: shared.CodeBadArg, wantHintTo: "one project",
		},
		{
			name: "final_rollup accepted issue", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{acceptedIssue.ID}})},
			wantCode: shared.CodeConflict, wantHintTo: "already-completed",
		},
		{
			name: "final_rollup closed issue", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{closedIssue.ID}})},
			wantCode: shared.CodeConflict, wantHintTo: "already-completed",
		},
		{
			name: "final_rollup cancelled issue", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{cancelledIssue.ID}})},
			wantCode: shared.CodeConflict, wantHintTo: "cancelled or archived",
		},
		{
			name: "final_rollup archived issue", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{archivedIssue.ID}})},
			wantCode: shared.CodeConflict, wantHintTo: "cancelled or archived",
		},
		{
			name: "proposal missing title", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindProposal, map[string]any{"projectId": f.p1, "background": "b", "desiredResult": "d"})},
			wantCode: shared.CodeBadArg, wantHintTo: "title",
		},
		{
			name: "proposal missing background", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindProposal, map[string]any{"projectId": f.p1, "title": "t", "desiredResult": "d"})},
			wantCode: shared.CodeBadArg, wantHintTo: "background",
		},
		{
			name: "proposal missing desiredResult", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindProposal, map[string]any{"projectId": f.p1, "title": "t", "background": "b"})},
			wantCode: shared.CodeBadArg, wantHintTo: "desiredResult",
		},
		{
			name: "proposal unknown project", actor: f.leader, room: f.leaderRoom, approver: f.cosID,
			parts:    []map[string]any{workReqPart(shared.RequestKindProposal, map[string]any{"projectId": "prj_missing_send", "title": "t", "background": "b", "desiredResult": "d"})},
			wantCode: shared.CodeNotFound, wantHintTo: "project_list",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Send-time validation must reject with an actionable hint and no
			// side effects.
			beforeCounts := rcsvCounts(t, f.e)
			beforeSeq := t5Latest(t, f.e, tc.room)
			beforeEvents := f.e.app.Bus().LastID()
			_, terr := workCallToolFull(t, f.e, tc.actor, "room_say", map[string]any{
				"roomId":   tc.room,
				"messages": []map[string]any{{"kind": "text", "content": []any{tc.parts[0]}}},
			})
			rcsvAssertError(t, "send "+tc.name, terr, tc.wantCode, 0, 0)
			if !strings.Contains(terr.Hint, tc.wantHintTo) {
				t.Fatalf("send %s hint = %q, want mention of %q", tc.name, terr.Hint, tc.wantHintTo)
			}
			rcsvAssertNoSideEffects(t, f.e, tc.room, beforeCounts, beforeSeq, beforeEvents)

			// Approval of the same legacy stored request must fail with the same
			// code and hint, rolling back without a decision message/row/event.
			legacy := workInsertRequestMessage(t, f.e, tc.actor, tc.room, tc.parts...)
			t5CatchUp(t, f.e, tc.approver, tc.room)
			accBeforeCounts := rcsvCounts(t, f.e)
			accBeforeSeq := t5Latest(t, f.e, tc.room)
			accBeforeEvents := f.e.app.Bus().LastID()
			_, aerr := t5SayDecision(t, f.e, tc.approver, tc.room, legacy.ID, true, "", "", "rcsv-parity-"+strings.ReplaceAll(tc.name, " ", "-"))
			if aerr == nil || aerr.Code != tc.wantCode || strings.TrimSpace(aerr.Hint) == "" {
				t.Fatalf("approve %s error = %v, want %s with non-empty hint", tc.name, aerr, tc.wantCode)
			}
			if !strings.Contains(aerr.Hint, tc.wantHintTo) {
				t.Fatalf("approve %s hint = %q, want mention of %q", tc.name, aerr.Hint, tc.wantHintTo)
			}
			rcsvAssertNoSideEffects(t, f.e, tc.room, accBeforeCounts, accBeforeSeq, accBeforeEvents)
		})
	}

	t.Run("invalid request rejects whole batch with no side effects", func(t *testing.T) {
		beforeCounts := rcsvCounts(t, f.e)
		beforeSeq := t5Latest(t, f.e, f.leaderRoom)
		beforeEvents := f.e.app.Bus().LastID()
		_, terr := workCallToolFull(t, f.e, f.leader, "room_say", map[string]any{
			"roomId": f.leaderRoom,
			"messages": []map[string]any{
				{"kind": "text", "content": []any{"说一句"}},
				{"kind": "text", "content": []any{workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{"iss_missing_batch"}})}},
			},
		})
		rcsvAssertError(t, "send batch with invalid exchange", terr, shared.CodeNotFound, 1, 0)
		rcsvAssertNoSideEffects(t, f.e, f.leaderRoom, beforeCounts, beforeSeq, beforeEvents)
	})
}

// TestRequestCardSendValidationValidFlowAppearsInWorkOverview proves valid
// request cards still send, project into pendingRequest/work_overview before a
// decision, and approve through the existing decision path.
func TestRequestCardSendValidationValidFlowAppearsInWorkOverview(t *testing.T) {
	f := newWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "valid flow issue", nil)
	task := f.seedTask(issue.ID, f.niuma, "valid flow task", nil)

	rollupReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请验收", "issueIds": []string{issue.ID},
	})
	rollupID := messageID(t, rollupReq)
	proposalReq := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"projectId": f.p1, "title": "有效提案", "background": "背景", "desiredResult": "结果",
	})
	proposalID := messageID(t, proposalReq)
	handbackReq := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"taskId": task.ID,
	})
	handbackID := messageID(t, handbackReq)

	read, err := f.e.app.ReadIssue(f.ctx, issue.ID)
	if err != nil {
		t.Fatalf("ReadIssue: %v", err)
	}
	if read.Issue.PendingRequest == nil || read.Issue.PendingRequest.MessageID != rollupID {
		t.Fatalf("pendingRequest = %+v, want final_rollup %s", read.Issue.PendingRequest, rollupID)
	}
	hbReqs := t5RequestsOf(t, t5MessageMap(t, f.e, handbackID))
	if len(hbReqs) != 1 || hbReqs[0]["status"] != shared.RequestStatusPending {
		t.Fatalf("handback request projection = %v", hbReqs)
	}

	overview, terr := workCallToolFull(t, f.e, f.cosID, "work_overview", map[string]any{})
	if terr != nil {
		t.Fatalf("work_overview: %v", terr)
	}
	awaiting, _ := overview["awaitingCoS"].([]any)
	foundRollup, foundProposal := false, false
	for _, raw := range awaiting {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if item["requestMessageId"] == rollupID && item["kind"] == shared.RequestKindFinalRollup {
			foundRollup = true
			ids, _ := item["issueIds"].([]any)
			if len(ids) != 1 || ids[0] != issue.ID {
				t.Fatalf("awaiting final_rollup issueIds = %v, want [%s]", item["issueIds"], issue.ID)
			}
		}
		if item["requestMessageId"] == proposalID && item["kind"] == shared.RequestKindProposal && item["title"] == "有效提案" {
			foundProposal = true
		}
	}
	if !foundRollup || !foundProposal {
		t.Fatalf("awaitingCoS = %+v, want valid final_rollup %s and proposal %s", overview["awaitingCoS"], rollupID, proposalID)
	}

	// Approval path accepts the same cards.
	t5CatchUp(t, f.e, f.leader, f.office)
	if _, terr := t5SayDecision(t, f.e, f.leader, f.office, handbackID, true, "", "", "rcsv-valid-hb"); terr != nil {
		t.Fatalf("approve handback: %v", terr)
	}
	if got := workStoredTask(t, f.e, task.ID); got.Status != shared.TaskDone {
		t.Fatalf("task status after handback approval = %q, want done", got.Status)
	}
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, rollupID, true, "", "", "rcsv-valid-rollup"); terr != nil {
		t.Fatalf("approve final_rollup: %v", terr)
	}
	if got := workStoredIssue(t, f.e, issue.ID); got.Status != shared.IssueAccepted {
		t.Fatalf("issue status after final_rollup approval = %q, want accepted", got.Status)
	}
	t5CatchUp(t, f.e, f.cosID, f.leaderRoom)
	if _, terr := t5SayDecision(t, f.e, f.cosID, f.leaderRoom, proposalID, true, "", "", "rcsv-valid-proposal"); terr != nil {
		t.Fatalf("approve proposal: %v", terr)
	}

	overview, terr = workCallToolFull(t, f.e, f.cosID, "work_overview", map[string]any{})
	if terr != nil {
		t.Fatalf("work_overview after approval: %v", terr)
	}
	awaiting, _ = overview["awaitingCoS"].([]any)
	for _, raw := range awaiting {
		item, _ := raw.(map[string]any)
		if item["requestMessageId"] == rollupID || item["requestMessageId"] == proposalID {
			t.Fatalf("approved request %v still in awaitingCoS", item["requestMessageId"])
		}
	}
}
