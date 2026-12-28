package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/id"
)

// t5SeedRequestProject creates a minimal active project directly through the
// store (no audit/events) for request-card target fixtures.
func t5SeedRequestProject(t *testing.T, ctx context.Context, store *sqlite.Store, name string) shared.Project {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	p := shared.Project{
		ID: id.New("prj"), Name: name, Status: shared.ProjectActive,
		Playbook: work.StarterPlaybook(), CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateProject(ctx, p); err != nil {
		t.Fatalf("seed request project %s: %v", name, err)
	}
	return p
}

func t5SeedRequestIssue(t *testing.T, ctx context.Context, store *sqlite.Store, projectID, ownerID, title string) shared.Issue {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	issue := shared.Issue{
		ID: id.New("iss"), ProjectID: projectID, Title: title, Goal: "goal " + title,
		OwnerAgentID: ownerID, Priority: shared.IssuePriorityMedium, Status: shared.IssueOpen,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateIssue(ctx, issue); err != nil {
		t.Fatalf("seed request issue %s: %v", title, err)
	}
	got, found, err := store.GetIssue(ctx, issue.ID)
	if err != nil || !found {
		t.Fatalf("read request issue %s: found=%v err=%v", issue.ID, found, err)
	}
	return got
}

func t5SeedRequestTask(t *testing.T, ctx context.Context, store *sqlite.Store, issueID, ownerID, title string) shared.Task {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	task := shared.Task{
		ID: id.New("tsk"), IssueID: issueID, Title: title, Description: "desc " + title,
		CompletionCriteria: "criteria " + title, Brief: "brief " + title,
		Status: shared.TaskInProgress, OwnerAgentID: ownerID, Branch: "feat/" + title,
		DependsOn: "[]", CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateTask(ctx, task); err != nil {
		t.Fatalf("seed request task %s: %v", title, err)
	}
	got, found, err := store.GetTask(ctx, task.ID)
	if err != nil || !found {
		t.Fatalf("read request task %s: found=%v err=%v", task.ID, found, err)
	}
	return got
}

// t5EnsureRequestTargets fills in valid kind-specific target fields when a
// test helper-built request card omits them, so mechanism tests that are not
// about target validation still send a card that would be approvable.
func t5EnsureRequestTargets(t *testing.T, e *m7Env, agentID, kind string, part map[string]any) {
	t.Helper()
	switch kind {
	case shared.RequestKindHandback:
		if _, ok := part["taskId"]; ok {
			return
		}
		p := t5SeedRequestProject(t, e.ctx, e.store, "t5 handback fixtures")
		issue := t5SeedRequestIssue(t, e.ctx, e.store, p.ID, agentID, "t5 handback issue")
		task := t5SeedRequestTask(t, e.ctx, e.store, issue.ID, agentID, "t5 handback task")
		part["taskId"] = task.ID
	case shared.RequestKindFinalRollup:
		if _, ok := part["issueIds"]; ok {
			return
		}
		p := t5SeedRequestProject(t, e.ctx, e.store, "t5 rollup fixtures")
		issue := t5SeedRequestIssue(t, e.ctx, e.store, p.ID, agentID, "t5 rollup issue")
		part["issueIds"] = []string{issue.ID}
	case shared.RequestKindProposal:
		if _, ok := part["title"]; !ok {
			part["title"] = "t5 proposal title"
		}
		if _, ok := part["background"]; !ok {
			part["background"] = "t5 proposal background"
		}
		if _, ok := part["desiredResult"]; !ok {
			part["desiredResult"] = "t5 proposal desired result"
		}
		if _, ok := part["projectId"]; !ok {
			part["projectId"] = t5SeedRequestProject(t, e.ctx, e.store, "t5 proposal fixtures").ID
		}
	}
}

// registerRequestDecisionStubs installs no-op handlers for the three request
// kinds so mechanism tests keep their pre-work-handler semantics. Tests for
// real request effects use newM7Env (or re-register the real handlers).
func registerRequestDecisionStubs(a *App) {
	stub := func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
		return shared.RequestResult{}, nil
	}
	for _, kind := range []string{shared.RequestKindHandback, shared.RequestKindFinalRollup, shared.RequestKindProposal} {
		a.RegisterRequestDecisionHandler(kind, stub)
	}
}

func t5Env(t *testing.T) (e *m7Env, leader, leaderRoom, niuma, office, cosID string) {
	t.Helper()
	e = newM7Env(t)
	registerRequestDecisionStubs(e.app)
	leader, leaderRoom = e.createLeader("Leader")
	niuma, office = e.createNiuma(leader, "阿牛")
	cosID, _ = e.seedCoS()
	return e, leader, leaderRoom, niuma, office, cosID
}

func t5ReqPart(kind, body, url string) map[string]any {
	m := map[string]any{"type": "request", "kind": kind, "body": body}
	if url != "" {
		m["url"] = url
	}
	return m
}

func t5SendRequest(t *testing.T, e *m7Env, agentID, roomID, kind, body, url, replyTo string) map[string]any {
	t.Helper()
	part := t5ReqPart(kind, body, url)
	t5EnsureRequestTargets(t, e, agentID, kind, part)
	args := map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{part}}},
	}
	if replyTo != "" {
		args["reply_to"] = replyTo
	}
	out, terr := e.callTool(agentID, "room_say", args)
	if terr != nil {
		t.Fatalf("send %s request by %s in %s: %v", kind, agentID, roomID, terr)
	}
	return officeSentMessages(t, out)[0]
}

func t5SayDecision(t *testing.T, e *m7Env, agentID, roomID, requestID string, approve bool, text, replyTo, clientID string) (map[string]any, *shared.Error) {
	t.Helper()
	content := []any{map[string]any{"type": "decision", "request": requestID, "approve": approve}}
	if text != "" {
		content = append(content, text)
	}
	msg := map[string]any{"kind": "text", "content": content}
	args := map[string]any{"roomId": roomID, "messages": []map[string]any{msg}}
	if replyTo != "" {
		args["reply_to"] = replyTo
	}
	if clientID != "" {
		args["clientRequestId"] = clientID
	}
	out, terr := e.callTool(agentID, "room_say", args)
	if terr != nil {
		return nil, terr
	}
	return officeSentMessages(t, out)[0], nil
}

func t5CatchUp(t *testing.T, e *m7Env, agentID, roomID string) []int64 {
	t.Helper()
	return roomReadSeqs(t, e, agentID, map[string]any{"roomId": roomID})
}

func t5Latest(t *testing.T, e *m7Env, roomID string) int64 {
	t.Helper()
	seq, err := e.store.LatestSeq(e.ctx, roomID, "")
	if err != nil {
		t.Fatalf("latest seq %s: %v", roomID, err)
	}
	return seq
}

func t5MessageMap(t *testing.T, e *m7Env, msgID string) map[string]any {
	t.Helper()
	m, found, err := e.store.GetMessage(e.ctx, msgID)
	if err != nil || !found {
		t.Fatalf("get message %s: found=%v err=%v", msgID, found, err)
	}
	decorated := e.app.DecorateMessage(e.ctx, m)
	raw, err := json.Marshal(decorated)
	if err != nil {
		t.Fatalf("marshal decorated message: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode decorated message: %v", err)
	}
	return out
}

func t5RequestsOf(t *testing.T, msg map[string]any) []map[string]any {
	t.Helper()
	raw, ok := msg["requests"].([]any)
	if !ok {
		t.Fatalf("message missing requests array: %v", msg)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("request entry not object: %#v", item)
		}
		out = append(out, m)
	}
	return out
}

func t5DecisionsOf(t *testing.T, msg map[string]any) []map[string]any {
	t.Helper()
	raw, ok := msg["decisions"].([]any)
	if !ok {
		t.Fatalf("message missing decisions array: %v", msg)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("decision entry not object: %#v", item)
		}
		out = append(out, m)
	}
	return out
}

// TestT5RequestSendValidationAndProjection covers the request content part:
// allowed kinds/roles, body/unknown-kind rejection with no side effects,
// multiple requests in one message, ordering with text/link parts, and pending
// projection (pendingWith Leader or CoS).
func TestT5RequestSendValidationAndProjection(t *testing.T) {
	e, leader, leaderRoom, niuma, office, cosID := t5Env(t)

	handback1 := t5ReqPart(shared.RequestKindHandback, "task 1 已完成", "https://example.com/t/1")
	t5EnsureRequestTargets(t, e, niuma, shared.RequestKindHandback, handback1)
	handback2 := t5ReqPart(shared.RequestKindHandback, "task 2 已完成", "")
	t5EnsureRequestTargets(t, e, niuma, shared.RequestKindHandback, handback2)
	content := []any{
		"请确认",
		map[string]any{"type": "link", "url": "https://example.com/doc"},
		handback1,
		handback2,
	}
	out, terr := e.callTool(niuma, "room_say", map[string]any{
		"roomId":   office,
		"messages": []map[string]any{{"kind": "text", "content": content}},
	})
	if terr != nil {
		t.Fatalf("valid handback batch: %v", terr)
	}
	msg := officeSentMessages(t, out)[0]
	reqs := t5RequestsOf(t, msg)
	if len(reqs) != 2 {
		t.Fatalf("request projection count = %d, want 2: %v", len(reqs), reqs)
	}
	for i, r := range reqs {
		if r["status"] != shared.RequestStatusPending {
			t.Fatalf("request[%d].status = %v, want pending", i, r["status"])
		}
		pw, ok := r["pendingWith"].(map[string]any)
		if !ok || pw["id"] != leader || pw["name"] != "Leader" || pw["role"] != shared.RoleLeader {
			t.Fatalf("request[%d].pendingWith = %v, want leader %s/Leader", i, r["pendingWith"], leader)
		}
		if _, has := r["decidedBy"]; has {
			t.Fatalf("pending request[%d] has decidedBy: %v", i, r)
		}
	}
	stored, found, err := e.store.GetMessage(e.ctx, messageID(t, msg))
	if err != nil || !found {
		t.Fatalf("stored request message: found=%v err=%v", found, err)
	}
	if len(stored.Content) != 4 || stored.Content[0].Type != "" || stored.Content[1].Type != shared.ContentTypeLink ||
		stored.Content[2].Type != shared.ContentTypeRequest || stored.Content[3].Type != shared.ContentTypeRequest {
		t.Fatalf("stored content order = %+v, want text,link,request,request", stored.Content)
	}

	cases := []struct {
		name, agent, room, code string
		content                 []any
	}{
		{"leader handback", leader, leaderRoom, shared.CodeForbidden, []any{t5ReqPart(shared.RequestKindHandback, "x", "")}},
		{"niuma proposal", niuma, office, shared.CodeForbidden, []any{t5ReqPart(shared.RequestKindProposal, "x", "")}},
		{"cos final_rollup", cosID, leaderRoom, shared.CodeForbidden, []any{t5ReqPart(shared.RequestKindFinalRollup, "x", "")}},
		{"niuma handback missing body", niuma, office, shared.CodeBadArg, []any{map[string]any{"type": "request", "kind": "handback", "body": "  "}}},
		{"niuma unknown kind", niuma, office, shared.CodeBadArg, []any{map[string]any{"type": "request", "kind": "bogus", "body": "x"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := t5Latest(t, e, tc.room)
			_, terr := e.callTool(tc.agent, "room_say", map[string]any{
				"roomId":   tc.room,
				"messages": []map[string]any{{"kind": "text", "content": tc.content}},
			})
			if terr == nil || terr.Code != tc.code {
				t.Fatalf("error = %v, want %s", terr, tc.code)
			}
			if got := t5Latest(t, e, tc.room); got != before {
				t.Fatalf("invalid request changed latestSeq %d -> %d", before, got)
			}
		})
	}

	for _, kind := range []string{shared.RequestKindFinalRollup, shared.RequestKindProposal} {
		t.Run("leader "+kind, func(t *testing.T) {
			m := t5SendRequest(t, e, leader, leaderRoom, kind, kind+" body", "https://example.com/"+kind, "")
			rs := t5RequestsOf(t, m)
			if len(rs) != 1 || rs[0]["status"] != shared.RequestStatusPending {
				t.Fatalf("%s request projection = %v", kind, rs)
			}
			pw, ok := rs[0]["pendingWith"].(map[string]any)
			if !ok || pw["id"] != cosID || pw["name"] != "CoS" || pw["role"] != shared.RoleCoS {
				t.Fatalf("%s pendingWith = %v, want CoS %s", kind, rs[0]["pendingWith"], cosID)
			}
		})
	}
}

// TestT5DecisionValidationAutoThreadAndProjection covers decision authorization,
// rejection reason requirement, same-request-once conflict with actual result,
// whole-batch rejection, auto-thread rules (single/multiple/explicit/thread
// request), and request/decision projections.
func TestT5DecisionValidationAutoThreadAndProjection(t *testing.T) {
	t.Run("approval validation and auto thread from main request", func(t *testing.T) {
		e, leader, _, niuma, office, _ := t5Env(t)
		other, _ := e.createNiuma(leader, "阿花")
		req := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "done", "https://example.com/h/1", "")
		reqID := messageID(t, req)
		t5CatchUp(t, e, leader, office)

		before := t5Latest(t, e, office)
		// author self-approval and unrelated niuma are FORBIDDEN with no side effects.
		for _, tc := range []struct{ name, agent string }{{"self", niuma}, {"unrelated niuma", other}} {
			_, terr := t5SayDecision(t, e, tc.agent, office, reqID, true, "", "", "")
			if terr == nil || terr.Code != shared.CodeForbidden {
				t.Fatalf("%s decision error = %v, want FORBIDDEN", tc.name, terr)
			}
			if got := t5Latest(t, e, office); got != before {
				t.Fatalf("%s decision created a message: %d -> %d", tc.name, before, got)
			}
			if _, found, _ := e.store.GetRequestDecision(e.ctx, reqID); found {
				t.Fatalf("%s decision stored a record", tc.name)
			}
		}
		// Reject without text is BAD_ARG and no side effects.
		if _, terr := t5SayDecision(t, e, leader, office, reqID, false, "", "", ""); terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("reject without reason = %v, want BAD_ARG", terr)
		}
		if got := t5Latest(t, e, office); got != before {
			t.Fatalf("reject without reason created a message: %d -> %d", before, got)
		}
		// Approval needs no text; single decision with no reply_to auto-enters
		// the request's thread (main request becomes the thread root).
		decMsg, terr := t5SayDecision(t, e, leader, office, reqID, true, "", "", "t5-approve")
		if terr != nil {
			t.Fatalf("leader approve: %v", terr)
		}
		if decMsg["threadRootId"] != reqID {
			t.Fatalf("auto-thread decision threadRootId = %v, want request %s", decMsg["threadRootId"], reqID)
		}
		decSummaries := t5DecisionsOf(t, decMsg)
		if len(decSummaries) != 1 {
			t.Fatalf("decision summaries = %v, want 1", decSummaries)
		}
		ds := decSummaries[0]
		if ds["request"] != reqID || ds["kind"] != shared.RequestKindHandback || ds["approve"] != true ||
			ds["title"] != "done" || ds["url"] != "https://example.com/h/1" {
			t.Fatalf("decision summary = %v", ds)
		}
		actor, _ := ds["decidedBy"].(map[string]any)
		if actor["id"] != leader || actor["name"] != "Leader" || actor["role"] != shared.RoleLeader || actor["isBoss"] != nil {
			t.Fatalf("decision summary decidedBy = %v", ds["decidedBy"])
		}
		decID := messageID(t, decMsg)
		reqView := t5RequestsOf(t, t5MessageMap(t, e, reqID))[0]
		if reqView["status"] != shared.RequestStatusApproved || reqView["decisionMessageId"] != decID ||
			reqView["decidedAt"] == "" || reqView["pendingWith"] != nil {
			t.Fatalf("approved request projection = %v", reqView)
		}
		da, _ := reqView["decidedBy"].(map[string]any)
		if da["id"] != leader || da["name"] != "Leader" || da["role"] != shared.RoleLeader || da["isBoss"] != nil {
			t.Fatalf("approved request decidedBy = %v", reqView["decidedBy"])
		}
		// Already decided: reject whole message and return the actual result.
		after := t5Latest(t, e, office)
		_, again := t5SayDecision(t, e, leader, office, reqID, false, "改一下", "", "")
		if again == nil || again.Code != shared.CodeConflict {
			t.Fatalf("second decision = %v, want CONFLICT", again)
		}
		raw, _ := json.Marshal(again)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		details, _ := payload["details"].(map[string]any)
		actual, _ := details["actual"].(map[string]any)
		if details["requestId"] != reqID || actual["status"] != shared.RequestStatusApproved || actual["approve"] != true ||
			actual["decisionMessageId"] != decID || actual["decidedBy"].(map[string]any)["id"] != leader {
			t.Fatalf("already-decided error details = %v", details)
		}
		if got := t5Latest(t, e, office); got != after {
			t.Fatalf("duplicate decision created a message: %d -> %d", after, got)
		}
	})

	t.Run("multiple decisions default main and one invalid drops whole message", func(t *testing.T) {
		e, leader, leaderRoom, _, _, cosID := t5Env(t)
		req1 := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "final 1", "https://example.com/f/1", "")
		t5CatchUp(t, e, cosID, leaderRoom)
		req1ID := messageID(t, req1)

		before := t5Latest(t, e, leaderRoom)
		args := map[string]any{
			"roomId": leaderRoom,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				map[string]any{"type": "decision", "request": req1ID, "approve": true},
				map[string]any{"type": "decision", "request": "msg_missing", "approve": true},
			}}},
		}
		_, terr := e.callTool(cosID, "room_say", args)
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("mixed invalid decisions error = %v, want BAD_ARG", terr)
		}
		raw, _ := json.Marshal(terr)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		details, _ := payload["details"].(map[string]any)
		if details["requestId"] != "msg_missing" || details["reason"] != "request_not_found" {
			t.Fatalf("mixed invalid details = %v", details)
		}
		if got := t5Latest(t, e, leaderRoom); got != before {
			t.Fatalf("invalid multi decision created messages: %d -> %d", before, got)
		}
		if _, found, _ := e.store.GetRequestDecision(e.ctx, req1ID); found {
			t.Fatalf("invalid multi decision stored partial decision")
		}

		// Multiple decision parts in one message default to the main timeline.
		e2, leader2, room2, _, _, cos2 := t5Env(t)
		r1 := t5SendRequest(t, e2, leader2, room2, shared.RequestKindFinalRollup, "multi 1", "", "")
		r2 := t5SendRequest(t, e2, leader2, room2, shared.RequestKindProposal, "multi 2", "", "")
		t5CatchUp(t, e2, cos2, room2)
		out, terr := e2.callTool(cos2, "room_say", map[string]any{
			"roomId": room2,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				map[string]any{"type": "decision", "request": messageID(t, r1), "approve": true},
				"顺便批两个",
				map[string]any{"type": "decision", "request": messageID(t, r2), "approve": true},
			}}},
		})
		if terr != nil {
			t.Fatalf("multi decision approve: %v", terr)
		}
		multiMsg := officeSentMessages(t, out)[0]
		if multiMsg["threadRootId"] != nil && multiMsg["threadRootId"] != "" {
			t.Fatalf("multi decision threadRootId = %v, want main (empty)", multiMsg["threadRootId"])
		}
		ms := t5DecisionsOf(t, multiMsg)
		if len(ms) != 2 || ms[0]["kind"] != shared.RequestKindFinalRollup || ms[1]["kind"] != shared.RequestKindProposal {
			t.Fatalf("multi decision summaries = %v", ms)
		}
		for i, r := range []map[string]any{r1, r2} {
			view := t5RequestsOf(t, t5MessageMap(t, e2, messageID(t, r)))[0]
			if view["status"] != shared.RequestStatusApproved || view["decisionMessageId"] != messageID(t, multiMsg) {
				t.Fatalf("multi request[%d] projection = %v", i, view)
			}
		}
	})

	t.Run("decision content rejects interrupt and obeys T4 overlap gate", func(t *testing.T) {
		e, leader, leaderRoom, niuma, office, cosID := t5Env(t)
		// Legal interrupt role/room pair (Leader in office) plus a handback
		// decision must still be rejected: decision messages cannot interrupt.
		req := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "handback with interrupt", "", "")
		reqID := messageID(t, req)
		before := t5Latest(t, e, office)
		_, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId": office, "interrupt": true,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				map[string]any{"type": "decision", "request": reqID, "approve": true},
			}}},
		})
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("decision with interrupt error = %v, want BAD_ARG", terr)
		}
		t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, reqID, "decision_interrupt_forbidden")
		if got := t5Latest(t, e, office); got != before {
			t.Fatalf("interrupt decision created message: %d -> %d", before, got)
		}
		if _, found, _ := e.store.GetRequestDecision(e.ctx, reqID); found {
			t.Fatalf("interrupt decision stored decision record")
		}

		// T4 overlap gate: CoS in the Leader room who has not read the new
		// final_rollup request is blocked with NOT_CAUGHT_UP and no side effects;
		// the blocking request is marked read so an immediate retry succeeds.
		finalReq := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "gate me", "", "")
		finalID := messageID(t, finalReq)
		blockedSeq := t5Latest(t, e, leaderRoom)
		_, gateErr := t5SayDecision(t, e, cosID, leaderRoom, finalID, true, "", "", "")
		if gateErr == nil || gateErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("ungated CoS decision error = %v, want NOT_CAUGHT_UP", gateErr)
		}
		raw, _ := json.Marshal(gateErr)
		var gp map[string]any
		_ = json.Unmarshal(raw, &gp)
		gdetails, _ := gp["details"].(map[string]any)
		gmsgs, _ := gdetails["messages"].([]any)
		if len(gmsgs) != 1 || gmsgs[0].(map[string]any)["id"] != finalID {
			t.Fatalf("gate blockers = %v, want request %s", gdetails, finalID)
		}
		blocker := gmsgs[0].(map[string]any)
		blockerReqs, _ := blocker["requests"].([]any)
		if blocker["text"] != "" || len(blockerReqs) != 1 || blockerReqs[0].(map[string]any)["kind"] != shared.RequestKindFinalRollup ||
			blockerReqs[0].(map[string]any)["body"] != "gate me" {
			t.Fatalf("request-only blocker detail = %v, want requests kind/body", blocker)
		}
		if got := t5Latest(t, e, leaderRoom); got != blockedSeq {
			t.Fatalf("blocked decision created message: %d -> %d", blockedSeq, got)
		}
		if _, found, _ := e.store.GetRequestDecision(e.ctx, finalID); found {
			t.Fatalf("blocked decision stored decision record")
		}
		retry, terr := t5SayDecision(t, e, cosID, leaderRoom, finalID, true, "", "", "t5-gate-retry")
		if terr != nil {
			t.Fatalf("decision retry after gate: %v", terr)
		}
		if retry["threadRootId"] != finalID {
			t.Fatalf("retry decision threadRootId = %v, want %s", retry["threadRootId"], finalID)
		}
		if got := t5Latest(t, e, leaderRoom); got != blockedSeq+1 {
			t.Fatalf("retry decision latestSeq = %d, want %d", got, blockedSeq+1)
		}
	})

	t.Run("auto thread follows request thread and explicit reply_to wins", func(t *testing.T) {
		e, leader, leaderRoom, _, _, cosID := t5Env(t)
		rootOut, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId": leaderRoom, "messages": []map[string]any{{"kind": "text", "content": []any{"topic root"}}},
		})
		if terr != nil {
			t.Fatalf("topic root: %v", terr)
		}
		root := officeSentMessages(t, rootOut)[0]
		rootID := messageID(t, root)
		inThread := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "in thread", "", rootID)
		t5CatchUp(t, e, cosID, leaderRoom)
		dec, terr := t5SayDecision(t, e, cosID, leaderRoom, messageID(t, inThread), true, "", "", "")
		if terr != nil {
			t.Fatalf("decision on thread request: %v", terr)
		}
		if dec["threadRootId"] != rootID {
			t.Fatalf("thread request decision threadRootId = %v, want existing thread %s", dec["threadRootId"], rootID)
		}

		// Explicit reply_to on a single decision overrides auto-thread.
		otherRootOut, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId": leaderRoom, "messages": []map[string]any{{"kind": "text", "content": []any{"other root"}}},
		})
		if terr != nil {
			t.Fatalf("other root: %v", terr)
		}
		otherRoot := officeSendID(t, otherRootOut)
		mainReq := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindProposal, "explicit test", "", "")
		t5CatchUp(t, e, cosID, leaderRoom)
		explicit, terr := t5SayDecision(t, e, cosID, leaderRoom, messageID(t, mainReq), true, "", otherRoot, "")
		if terr != nil {
			t.Fatalf("explicit reply_to decision: %v", terr)
		}
		if explicit["threadRootId"] != otherRoot {
			t.Fatalf("explicit reply_to decision threadRootId = %v, want %s", explicit["threadRootId"], otherRoot)
		}
	})
}

func officeSendID(t *testing.T, out map[string]any) string {
	t.Helper()
	return messageID(t, officeSentMessages(t, out)[0])
}

// TestT5RequestDecisionHandlers covers registered callbacks: called exactly
// once per request part inside the same transaction, optional result stored,
// approve=false also invokes the handler, unregistered kinds no-op, and a
// handler error rolls back the message, decision row and handler DB effects.
func TestT5RequestDecisionHandlers(t *testing.T) {
	e, leader, leaderRoom, niuma, office, cosID := t5Env(t)
	ctx := e.ctx
	handlerCalls := 0
	approvedEffects := 0
	seenApprove := make([]bool, 0)
	e.app.RegisterRequestDecisionHandler(shared.RequestKindHandback, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
		// The message, decision row and handler run in the same transaction:
		// both rows are visible through q here and disappear if the handler errors.
		if _, found, err := q.GetMessage(ctx, decMsg.ID); err != nil || !found {
			return shared.RequestResult{}, fmt.Errorf("decision message not visible in handler tx: found=%v err=%v", found, err)
		}
		if _, found, err := q.GetRequestDecision(ctx, reqMsg.ID); err != nil || !found {
			return shared.RequestResult{}, fmt.Errorf("request decision row not visible in handler tx: found=%v err=%v", found, err)
		}
		handlerCalls++
		seenApprove = append(seenApprove, dec.Approve)
		if dec.Approve {
			approvedEffects++
			return shared.RequestResult{Label: "task 已完成", RefID: "task_42", URL: "https://example.com/task/42"}, nil
		}
		return shared.RequestResult{}, nil
	})

	req := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "handback body", "", "")
	reqID := messageID(t, req)
	t5CatchUp(t, e, leader, office)
	// Invalid decisions never reach the handler.
	beforeInvalid := t5Latest(t, e, office)
	if _, terr := t5SayDecision(t, e, leader, office, reqID, false, "", "", ""); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("reject without reason error = %v, want BAD_ARG", terr)
	}
	if _, terr := t5SayDecision(t, e, niuma, office, reqID, true, "", "", ""); terr == nil || terr.Code != shared.CodeForbidden {
		t.Fatalf("self decision error = %v, want FORBIDDEN", terr)
	}
	if handlerCalls != 0 || approvedEffects != 0 || t5Latest(t, e, office) != beforeInvalid {
		t.Fatalf("invalid decisions reached handler or changed room: calls=%d effects=%d", handlerCalls, approvedEffects)
	}
	dec, terr := t5SayDecision(t, e, leader, office, reqID, true, "", "", "")
	if terr != nil {
		t.Fatalf("approve handback with handler: %v", terr)
	}
	_ = dec
	if handlerCalls != 1 || len(seenApprove) != 1 || !seenApprove[0] || approvedEffects != 1 {
		t.Fatalf("handler after approve: calls=%d approve=%v effects=%d", handlerCalls, seenApprove, approvedEffects)
	}
	view := t5RequestsOf(t, t5MessageMap(t, e, reqID))[0]
	result, _ := view["result"].(map[string]any)
	if view["status"] != shared.RequestStatusApproved || result["label"] != "task 已完成" ||
		result["refId"] != "task_42" || result["url"] != "https://example.com/task/42" {
		t.Fatalf("approved request result projection = %v", view)
	}

	// Reject also calls the handler; the test handler only changes state on
	// approve, proving approve=false leaves its business state unchanged.
	rejectReq := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "reject body", "", "")
	t5CatchUp(t, e, leader, office)
	_, terr = t5SayDecision(t, e, leader, office, messageID(t, rejectReq), false, "请补充测试", "", "")
	if terr != nil {
		t.Fatalf("reject handback with handler: %v", terr)
	}
	if handlerCalls != 2 || len(seenApprove) != 2 || seenApprove[1] || approvedEffects != 1 {
		t.Fatalf("handler after reject: calls=%d approve=%v effects=%d", handlerCalls, seenApprove, approvedEffects)
	}
	rejectView := t5RequestsOf(t, t5MessageMap(t, e, messageID(t, rejectReq)))[0]
	if rejectView["status"] != shared.RequestStatusRejected || rejectView["reason"] != "请补充测试" {
		t.Fatalf("rejected request projection = %v", rejectView)
	}
	if _, has := rejectView["result"]; has {
		t.Fatalf("rejected request unexpectedly has result: %v", rejectView)
	}

	// Unregistered kind: no-op success.
	e.app.RegisterRequestDecisionHandler(shared.RequestKindFinalRollup, nil)
	finalReq := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "final body", "", "")
	t5CatchUp(t, e, cosID, leaderRoom)
	if _, terr := t5SayDecision(t, e, cosID, leaderRoom, messageID(t, finalReq), true, "", "", ""); terr != nil {
		t.Fatalf("unregistered final_rollup decision: %v", terr)
	}

	// Handler error rolls back the whole transaction, including side effects
	// performed through the same transactional Queries handle.
	e.app.RegisterRequestDecisionHandler(shared.RequestKindHandback, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
		if err := q.InsertAudit(ctx, "handler-test", "handler.effect", reqMsg.ID, "{}", nowString()); err != nil {
			return shared.RequestResult{}, err
		}
		return shared.RequestResult{}, errors.New("handler boom")
	})
	failReq := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "will fail", "", "")
	failID := messageID(t, failReq)
	t5CatchUp(t, e, leader, office)
	before := t5Latest(t, e, office)
	var auditBefore int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'handler.effect'`).Scan(&auditBefore); err != nil {
		t.Fatalf("count handler.effect before: %v", err)
	}
	_, terr = t5SayDecision(t, e, leader, office, failID, true, "", "", "")
	if terr == nil {
		t.Fatalf("handler error decision succeeded, want error")
	}
	if got := t5Latest(t, e, office); got != before {
		t.Fatalf("handler error stored a message: %d -> %d", before, got)
	}
	if _, found, _ := e.store.GetRequestDecision(ctx, failID); found {
		t.Fatalf("handler error stored a request decision row")
	}
	var auditAfter int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'handler.effect'`).Scan(&auditAfter); err != nil {
		t.Fatalf("count handler.effect after: %v", err)
	}
	if auditAfter != auditBefore {
		t.Fatalf("handler side effect survived rollback: %d -> %d", auditBefore, auditAfter)
	}
}

// TestT5BossRequestDecisionAndConcurrency covers Boss HTTP-path approvals via
// BossSendMessage: author CoS, decidedBy Boss isBoss=true, audit actor Boss,
// reject reason requirement, non-member room rejection, and concurrent
// Boss/CoS decisions on one request yielding exactly one winner with the loser
// receiving CONFLICT actual-result details.
func TestT5BossRequestDecisionAndConcurrency(t *testing.T) {
	t.Run("boss approve and reject", func(t *testing.T) {
		e, leader, leaderRoom, niuma, office, cosID := t5Env(t)
		handlerResult := false
		e.app.RegisterRequestDecisionHandler(shared.RequestKindFinalRollup, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
			if dec.Approve {
				handlerResult = true
				return shared.RequestResult{Label: "issue 已完成", RefID: "issue_1", URL: "https://example.com/i/1"}, nil
			}
			return shared.RequestResult{}, nil
		})
		req := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "final via boss", "https://example.com/f/9", "")
		reqID := messageID(t, req)
		msg, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
			Kind: shared.MessageText,
			Content: shared.Content{
				shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}),
				shared.TextPart("同意"),
			},
		})
		if err != nil {
			t.Fatalf("boss approve: %v", err)
		}
		if msg.AuthorID != cosID || msg.AuthorKind != shared.AuthorCoS {
			t.Fatalf("boss decision author = %s/%s, want cos %s", msg.AuthorID, msg.AuthorKind, cosID)
		}
		if msg.ThreadRootID != reqID {
			t.Fatalf("boss decision threadRootId = %v, want auto thread %s", msg.ThreadRootID, reqID)
		}
		if !handlerResult {
			t.Fatalf("boss approve did not invoke request decision handler")
		}
		rawMsg, _ := json.Marshal(msg)
		var msgMap map[string]any
		_ = json.Unmarshal(rawMsg, &msgMap)
		ds := t5DecisionsOf(t, msgMap)[0]
		actor := ds["decidedBy"].(map[string]any)
		if ds["approve"] != true || actor["id"] != shared.BossMemberID || actor["name"] != "Boss" || actor["isBoss"] != true {
			t.Fatalf("boss decision summary = %v", ds)
		}
		reqView := t5RequestsOf(t, t5MessageMap(t, e, reqID))[0]
		if reqView["status"] != shared.RequestStatusApproved || reqView["decisionMessageId"] != msg.ID {
			t.Fatalf("boss approved request view = %v", reqView)
		}
		if result, _ := reqView["result"].(map[string]any); result["label"] != "issue 已完成" {
			t.Fatalf("boss approved request result = %v", reqView["result"])
		}
		var actorID, delegated, detail string
		if err := e.db.QueryRow(`SELECT actor_id, COALESCE(delegated_by, ''), detail FROM audit_log WHERE action = 'request.decision' AND target = ? ORDER BY id DESC LIMIT 1`, msg.ID).Scan(&actorID, &delegated, &detail); err != nil {
			t.Fatalf("read boss request.decision audit: %v", err)
		}
		if actorID != shared.BossMemberID || !strings.Contains(detail, cosID) {
			t.Fatalf("boss decision audit actor=%q delegated=%q detail=%s", actorID, delegated, detail)
		}

		// Rejection without text is rejected; with text succeeds with Boss attribution.
		req2 := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindProposal, "proposal via boss", "", "")
		req2ID := messageID(t, req2)
		_, err = e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: req2ID, Approve: false})},
		})
		if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("boss reject without text err = %v, want BAD_ARG", err)
		}
		rej, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
			Kind: shared.MessageText,
			Content: shared.Content{
				shared.DecisionPart(shared.DecisionContent{Request: req2ID, Approve: false}),
				shared.TextPart("先补测试"),
			},
		})
		if err != nil {
			t.Fatalf("boss reject with text: %v", err)
		}
		if rej.AuthorID != cosID || rej.AuthorKind != shared.AuthorCoS {
			t.Fatalf("boss reject author = %s/%s, want cos %s", rej.AuthorID, rej.AuthorKind, cosID)
		}
		rejView := t5RequestsOf(t, t5MessageMap(t, e, req2ID))[0]
		if rejView["status"] != shared.RequestStatusRejected || rejView["reason"] != "先补测试" ||
			rejView["decidedBy"].(map[string]any)["isBoss"] != true {
			t.Fatalf("boss rejected request view = %v", rejView)
		}

		// T6: Boss may decide in a team room without membership (speaks as CoS).
		reqOffice := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "office boss decision", "", "")
		officeMsg, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: messageID(t, reqOffice), Approve: true})},
		})
		if err != nil {
			t.Fatalf("boss decision in team room: %v", err)
		}
		if officeMsg.AuthorID != cosID || officeMsg.AuthorKind != shared.AuthorCoS || !officeMsg.BossAuthored {
			t.Fatalf("boss office decision = author %s/%s bossAuthored=%v, want cos/%s true", officeMsg.AuthorID, officeMsg.AuthorKind, officeMsg.BossAuthored, cosID)
		}
	})

	t.Run("concurrent boss and cos decision only one wins", func(t *testing.T) {
		e, leader, leaderRoom, _, _, cosID := t5Env(t)
		for iter := 0; iter < 3; iter++ {
			t5CatchUp(t, e, leader, leaderRoom)
			req := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, fmt.Sprintf("race %d", iter), "", "")
			reqID := messageID(t, req)
			t5CatchUp(t, e, cosID, leaderRoom)
			before := t5Latest(t, e, leaderRoom)

			rawArgs, _ := json.Marshal(map[string]any{
				"roomId": leaderRoom, "clientRequestId": fmt.Sprintf("t5-race-cos-%d", iter),
				"messages": []map[string]any{{"kind": "text", "content": []any{
					map[string]any{"type": "decision", "request": reqID, "approve": true},
				}}},
			})
			type result struct {
				who string
				err error
			}
			start := make(chan struct{})
			results := make(chan result, 2)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				_, err := e.app.BossSendMessage(context.Background(), leaderRoom, shared.BossMessageInput{
					Kind:            shared.MessageText,
					Content:         shared.Content{shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true})},
					ClientRequestID: fmt.Sprintf("t5-race-boss-%d", iter),
				})
				results <- result{who: "boss", err: err}
			}()
			go func() {
				defer wg.Done()
				<-start
				_, err := e.app.CallTool(context.Background(), cosID, "room_say", rawArgs)
				results <- result{who: "cos", err: err}
			}()
			close(start)
			wg.Wait()
			close(results)

			winner, loser := "", ""
			var loserErr error
			for r := range results {
				if r.err == nil {
					if winner != "" {
						t.Fatalf("iteration %d: both decisions succeeded", iter)
					}
					winner = r.who
				} else {
					if loser != "" {
						t.Fatalf("iteration %d: both decisions failed: %v / %v", iter, loserErr, r.err)
					}
					loser = r.who
					loserErr = r.err
				}
			}
			if winner == "" || loser == "" {
				t.Fatalf("iteration %d: winner=%q loser=%q", iter, winner, loser)
			}
			se, ok := shared.AsError(loserErr)
			if !ok || se.Code != shared.CodeConflict {
				t.Fatalf("iteration %d loser %s error = %v, want CONFLICT", iter, loser, loserErr)
			}
			rawErr, _ := json.Marshal(se)
			var ep map[string]any
			_ = json.Unmarshal(rawErr, &ep)
			details, _ := ep["details"].(map[string]any)
			actual, _ := details["actual"].(map[string]any)
			if details["requestId"] != reqID || actual["status"] != shared.RequestStatusApproved || actual["approve"] != true {
				t.Fatalf("iteration %d conflict details = %v", iter, details)
			}
			if actual["decidedBy"].(map[string]any)["id"] == "" {
				t.Fatalf("iteration %d conflict actual missing decidedBy: %v", iter, actual)
			}
			rec, found, err := e.store.GetRequestDecision(e.ctx, reqID)
			if err != nil || !found || rec.Status != shared.RequestStatusApproved {
				t.Fatalf("iteration %d stored decision = %+v found=%v err=%v", iter, rec, found, err)
			}
			if winner == "boss" && !rec.DecidedBy.IsBoss {
				t.Fatalf("iteration %d boss won but decidedBy not boss: %+v", iter, rec.DecidedBy)
			}
			if winner == "cos" && rec.DecidedBy.IsBoss {
				t.Fatalf("iteration %d cos won but decidedBy boss: %+v", iter, rec.DecidedBy)
			}
			if got := t5Latest(t, e, leaderRoom); got != before+1 {
				t.Fatalf("iteration %d latestSeq after race = %d, want %d (one decision message)", iter, got, before+1)
			}
		}
	})
}

func t5UpdatedEventsFor(t *testing.T, e *m7Env, afterID int64, msgID string) []map[string]any {
	t.Helper()
	replay, _, cancel := e.app.Bus().Subscribe(afterID, 512)
	cancel()
	out := make([]map[string]any, 0)
	for _, ev := range replay {
		if ev.Type != "message.updated" {
			continue
		}
		var payload struct {
			RoomID  string         `json:"roomId"`
			Message map[string]any `json:"message"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("decode message.updated: %v", err)
		}
		if payload.Message["id"] != msgID {
			continue
		}
		if payload.RoomID == "" || payload.RoomID != payload.Message["roomId"] {
			t.Fatalf("message.updated roomId = %q, message.roomId = %v", payload.RoomID, payload.Message["roomId"])
		}
		payload.Message["_eventRoomId"] = payload.RoomID
		out = append(out, payload.Message)
	}
	return out
}

func t5SawMessageCreated(e *m7Env, afterID int64, msgID string) bool {
	replay, _, cancel := e.app.Bus().Subscribe(afterID, 512)
	cancel()
	for _, ev := range replay {
		if ev.Type != "message.created" {
			continue
		}
		var payload struct {
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
		}
		if json.Unmarshal(ev.Data, &payload) == nil && payload.Message.ID == msgID {
			return true
		}
	}
	return false
}

func TestT5RequestDecisionPublishesMessageUpdated(t *testing.T) {
	t.Run("room_say decision, result update and withdrawal", func(t *testing.T) {
		e, leader, _, niuma, office, _ := t5Env(t)
		req := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "publish me", "", "")
		reqID := messageID(t, req)
		t5CatchUp(t, e, leader, office)

		before := e.app.Bus().LastID()
		dec, terr := t5SayDecision(t, e, leader, office, reqID, true, "", "", "")
		if terr != nil {
			t.Fatalf("room_say approve: %v", terr)
		}
		decID := messageID(t, dec)
		updates := t5UpdatedEventsFor(t, e, before, reqID)
		if len(updates) != 1 {
			t.Fatalf("room_say decision message.updated count = %d, want 1", len(updates))
		}
		view := t5RequestsOf(t, updates[0])[0]
		if updates[0]["_eventRoomId"] != office || view["status"] != shared.RequestStatusApproved ||
			view["decisionMessageId"] != decID {
			t.Fatalf("room_say request update = %v", updates[0])
		}
		if !t5SawMessageCreated(e, before, decID) {
			t.Fatalf("room_say decision did not publish message.created for %s", decID)
		}
		// Result update republishes the request with the result projection.
		beforeResult := e.app.Bus().LastID()
		if err := e.app.UpdateRequestDecisionResult(e.ctx, reqID, shared.RequestResult{
			Label: "task 已完成", RefID: "task_42", URL: "https://example.com/task/42",
		}, ""); err != nil {
			t.Fatalf("UpdateRequestDecisionResult: %v", err)
		}
		updates = t5UpdatedEventsFor(t, e, beforeResult, reqID)
		if len(updates) != 1 {
			t.Fatalf("result update message.updated count = %d, want 1", len(updates))
		}
		view = t5RequestsOf(t, updates[0])[0]
		result, _ := view["result"].(map[string]any)
		if view["status"] != shared.RequestStatusApproved || result["label"] != "task 已完成" ||
			result["refId"] != "task_42" || result["url"] != "https://example.com/task/42" {
			t.Fatalf("result update request projection = %v", view)
		}

		// Withdrawing an undecided request publishes withdrawn state.
		pending := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "withdraw me", "", "")
		pendingID := messageID(t, pending)
		beforeWithdraw := e.app.Bus().LastID()
		if err := e.app.WithdrawRequest(e.ctx, pendingID, ""); err != nil {
			t.Fatalf("WithdrawRequest: %v", err)
		}
		updates = t5UpdatedEventsFor(t, e, beforeWithdraw, pendingID)
		if len(updates) != 1 {
			t.Fatalf("withdraw message.updated count = %d, want 1", len(updates))
		}
		view = t5RequestsOf(t, updates[0])[0]
		if view["status"] != shared.RequestStatusWithdrawn {
			t.Fatalf("withdraw request projection = %v", view)
		}

		// Updating a missing request publishes nothing.
		beforeMissing := e.app.Bus().LastID()
		if err := e.app.UpdateRequestDecisionResult(e.ctx, "msg_missing", shared.RequestResult{Label: "nope"}, ""); err != nil {
			t.Fatalf("missing result update: %v", err)
		}
		if updates := t5UpdatedEventsFor(t, e, beforeMissing, "msg_missing"); len(updates) != 0 {
			t.Fatalf("missing request produced message.updated: %v", updates)
		}
	})

	t.Run("boss http decision", func(t *testing.T) {
		e, leader, leaderRoom, _, _, _ := t5Env(t)
		req := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "boss publishes", "https://example.com/f", "")
		reqID := messageID(t, req)
		before := e.app.Bus().LastID()
		msg, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
			Kind: shared.MessageText,
			Content: shared.Content{
				shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}),
				shared.TextPart("同意"),
			},
		})
		if err != nil {
			t.Fatalf("boss decision: %v", err)
		}
		updates := t5UpdatedEventsFor(t, e, before, reqID)
		if len(updates) != 1 {
			t.Fatalf("boss decision message.updated count = %d, want 1", len(updates))
		}
		view := t5RequestsOf(t, updates[0])[0]
		actor, _ := view["decidedBy"].(map[string]any)
		if updates[0]["_eventRoomId"] != leaderRoom || view["status"] != shared.RequestStatusApproved ||
			view["decisionMessageId"] != msg.ID || actor["isBoss"] != true {
			t.Fatalf("boss decision request update = %v", updates[0])
		}
		if !t5SawMessageCreated(e, before, msg.ID) {
			t.Fatalf("boss decision did not publish message.created for %s", msg.ID)
		}
	})
}

func t5ErrorDetailsFor(t *testing.T, terr *shared.Error) map[string]any {
	t.Helper()
	if terr == nil {
		t.Fatalf("want structured error, got nil")
	}
	raw, err := json.Marshal(terr)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	details, _ := payload["details"].(map[string]any)
	if details == nil {
		t.Fatalf("error missing details: %s", raw)
	}
	return details
}

func t5AssertPartDetails(t *testing.T, terr *shared.Error, wantCode string, msgIdx, partIdx int, wantRequestID, wantReason string) {
	t.Helper()
	if terr == nil || terr.Code != wantCode {
		t.Fatalf("error = %v, want %s", terr, wantCode)
	}
	details := t5ErrorDetailsFor(t, terr)
	if details["messageIndex"] != float64(msgIdx) || details["partIndex"] != float64(partIdx) ||
		details["requestId"] != wantRequestID || details["reason"] != wantReason {
		t.Fatalf("error details = %v, want messageIndex=%d partIndex=%d requestId=%q reason=%q",
			details, msgIdx, partIdx, wantRequestID, wantReason)
	}
}

// TestT5MainHandbackDecisionReachesRequester proves a main-conversation
// handback request (no mentions) auto-threads the decision and makes the
// Niuma root author a thread follower so delivery, unread and default
// room_read all expose the approval/rejection.
func TestT5MainHandbackDecisionReachesRequester(t *testing.T) {
	for _, tc := range []struct {
		name    string
		approve bool
		text    string
	}{
		{"approved", true, "同意"},
		{"rejected", false, "请补充测试"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A longer coalescing window keeps the queued delivery pending long
			// enough to assert unread/default room_read before delivery advances
			// the room cursor.
			e := newM7EnvWindow(t, 250*time.Millisecond)
			registerRequestDecisionStubs(e.app)
			leader, _ := e.createLeader("Leader")
			niuma, office := e.createNiuma(leader, "阿牛")
			req := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "main handback", "", "")
			reqID := messageID(t, req)
			if joined, err := e.store.IsThreadFollower(e.ctx, reqID, niuma); err != nil || joined {
				t.Fatalf("pre-decision follower state = %v/%v, want false", joined, err)
			}
			t5CatchUp(t, e, leader, office)
			dec, terr := t5SayDecision(t, e, leader, office, reqID, tc.approve, tc.text, "", "")
			if terr != nil {
				t.Fatalf("decision: %v", terr)
			}
			decID := messageID(t, dec)
			if joined, err := e.store.IsThreadFollower(e.ctx, reqID, niuma); err != nil || !joined {
				t.Fatalf("Niuma root author is not a thread follower: joined=%v err=%v", joined, err)
			}
			if unread := e.app.unreadCountForAgent(e.ctx, e.store, niuma, office); unread != 1 {
				t.Fatalf("requester unread = %d, want 1 for decision %s", unread, decID)
			}
			out, terr := e.callTool(niuma, "room_read", map[string]any{"roomId": office})
			if terr != nil {
				t.Fatalf("requester room_read: %v", terr)
			}
			var decView map[string]any
			for _, item := range out["messages"].([]any) {
				m := item.(map[string]any)
				if m["id"] == decID {
					decView = m
				}
			}
			if decView == nil {
				t.Fatalf("default room_read did not return decision %s: %v", decID, out["messages"])
			}
			decs, _ := decView["decisions"].([]any)
			if len(decs) != 1 || decs[0].(map[string]any)["approve"] != tc.approve ||
				decs[0].(map[string]any)["request"] != reqID {
				t.Fatalf("requester decision projection = %v", decView)
			}
			raw, _ := json.Marshal(decView["content"])
			if !strings.Contains(string(raw), tc.text) {
				t.Fatalf("decision content for requester = %s, want reason/approval text %q", raw, tc.text)
			}
			sends := e.waitSends(niuma, 1)
			if len(sends) == 0 || !strings.Contains(sends[len(sends)-1].text, tc.text) {
				t.Fatalf("requester deliveries = %+v, want decision text %q", sends, tc.text)
			}
		})
	}
}

func t5InsertRequestMessage(t *testing.T, e *m7Env, roomID, id, authorID, authorKind, kind, body string) shared.Message {
	t.Helper()
	m := shared.Message{
		ID: id, RoomID: roomID, Seq: t5Latest(t, e, roomID) + 1,
		AuthorID: authorID, AuthorKind: authorKind,
		Content:   shared.Content{shared.RequestPart(shared.RequestContent{Kind: kind, Body: body})},
		Kind:      shared.MessageText,
		Data:      json.RawMessage("{}"),
		Mentions:  json.RawMessage("[]"),
		CreatedAt: nowString(),
	}
	if err := e.store.InsertMessage(e.ctx, m); err != nil {
		t.Fatalf("insert forged request %s: %v", id, err)
	}
	return m
}

// TestT5RequestPlacementValidationAndRecheck covers recipient membership/room
// kind validation on request send and decision revalidation of orphan requests.
func TestT5RequestPlacementValidationAndRecheck(t *testing.T) {
	t.Run("leader final_rollup in office where cos is not a member", func(t *testing.T) {
		e, leader, _, _, office, _ := t5Env(t)
		before := t5Latest(t, e, office)
		_, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"messages": []map[string]any{{"kind": "text", "content": []any{t5ReqPart(shared.RequestKindFinalRollup, "orphan", "")}}},
		})
		t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, "", "recipient_not_member")
		if got := t5Latest(t, e, office); got != before {
			t.Fatalf("invalid final_rollup placement created a message: %d -> %d", before, got)
		}
	})

	t.Run("niuma handback in unrelated meeting room", func(t *testing.T) {
		e, _, _, niuma, _, _ := t5Env(t)
		now := nowString()
		roomID := "room_t5_unrelated_office"
		room := shared.Room{ID: roomID, Kind: shared.RoomOffice, Title: "unrelated", Status: shared.RoomOpen, CreatedAt: now}
		members := []shared.RoomMember{{ID: "mbr_t5_meeting_niuma", RoomID: roomID, AgentID: niuma, Role: shared.RoleNiuma, DisplayName: "阿牛", JoinedAt: now}}
		if err := e.store.CreateRoom(e.ctx, room, members); err != nil {
			t.Fatalf("create unrelated office room: %v", err)
		}
		before := t5Latest(t, e, roomID)
		_, terr := e.callTool(niuma, "room_say", map[string]any{
			"roomId":   roomID,
			"messages": []map[string]any{{"kind": "text", "content": []any{t5ReqPart(shared.RequestKindHandback, "orphan", "")}}},
		})
		t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, "", "recipient_not_member")
		if got := t5Latest(t, e, roomID); got != before {
			t.Fatalf("invalid handback placement created a message: %d -> %d", before, got)
		}
	})

	t.Run("decision revalidates orphan request room kind", func(t *testing.T) {
		e, leader, _, _, _, cosID := t5Env(t)
		now := nowString()
		roomID := "room_t5_orphan_office"
		room := shared.Room{ID: roomID, Kind: shared.RoomOffice, Title: "orphan room", Status: shared.RoomOpen, CreatedAt: now}
		members := []shared.RoomMember{
			{ID: "mbr_t5_orphan_leader", RoomID: roomID, AgentID: leader, Role: shared.RoleLeader, DisplayName: "Leader", JoinedAt: now},
			{ID: "mbr_t5_orphan_cos", RoomID: roomID, AgentID: cosID, Role: shared.RoleCoS, DisplayName: "CoS", JoinedAt: now},
		}
		if err := e.store.CreateRoom(e.ctx, room, members); err != nil {
			t.Fatalf("create orphan office room: %v", err)
		}
		orphan := t5InsertRequestMessage(t, e, roomID, "msg_t5_orphan_final", leader, shared.AuthorLeader, shared.RequestKindFinalRollup, "orphan")
		before := t5Latest(t, e, roomID)
		_, terr := t5SayDecision(t, e, cosID, roomID, orphan.ID, true, "", "", "")
		t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, orphan.ID, "invalid_request_room")
		if got := t5Latest(t, e, roomID); got != before {
			t.Fatalf("invalid orphan decision created a message: %d -> %d", before, got)
		}
		if _, found, _ := e.store.GetRequestDecision(e.ctx, orphan.ID); found {
			t.Fatalf("invalid orphan decision stored a decision row")
		}
	})

	t.Run("decision revalidates stored request author role", func(t *testing.T) {
		t.Run("niuma-authored final_rollup", func(t *testing.T) {
			e, _, leaderRoom, niuma, _, cosID := t5Env(t)
			forged := t5InsertRequestMessage(t, e, leaderRoom, "msg_t5_niuma_final", niuma, shared.AuthorNiuma, shared.RequestKindFinalRollup, "forged final")
			before := t5Latest(t, e, leaderRoom)
			_, terr := t5SayDecision(t, e, cosID, leaderRoom, forged.ID, true, "", "", "")
			t5AssertPartDetails(t, terr, shared.CodeForbidden, 0, 0, forged.ID, "request_author_role_forbidden")
			if got := t5Latest(t, e, leaderRoom); got != before {
				t.Fatalf("forged niuma final_rollup decision created a message: %d -> %d", before, got)
			}
			if _, found, _ := e.store.GetRequestDecision(e.ctx, forged.ID); found {
				t.Fatalf("forged niuma final_rollup stored a decision row")
			}
		})
		t.Run("leader-authored handback", func(t *testing.T) {
			e, leader, _, _, office, _ := t5Env(t)
			forged := t5InsertRequestMessage(t, e, office, "msg_t5_leader_handback", leader, shared.AuthorLeader, shared.RequestKindHandback, "forged handback")
			before := t5Latest(t, e, office)
			_, terr := t5SayDecision(t, e, leader, office, forged.ID, true, "", "", "")
			t5AssertPartDetails(t, terr, shared.CodeForbidden, 0, 0, forged.ID, "request_author_role_forbidden")
			if got := t5Latest(t, e, office); got != before {
				t.Fatalf("forged leader handback decision created a message: %d -> %d", before, got)
			}
			if _, found, _ := e.store.GetRequestDecision(e.ctx, forged.ID); found {
				t.Fatalf("forged leader handback stored a decision row")
			}
		})
	})

	t.Run("decision revalidates stored request author membership", func(t *testing.T) {
		e, _, leaderRoom, _, _, cosID := t5Env(t)
		otherLeader, _ := e.createLeader("Other Leader")
		forged := t5InsertRequestMessage(t, e, leaderRoom, "msg_t5_nonmember_author", otherLeader, shared.AuthorLeader, shared.RequestKindFinalRollup, "nonmember author")
		before := t5Latest(t, e, leaderRoom)
		_, terr := t5SayDecision(t, e, cosID, leaderRoom, forged.ID, true, "", "", "")
		t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, forged.ID, "request_author_not_member")
		if got := t5Latest(t, e, leaderRoom); got != before {
			t.Fatalf("non-member author decision created a message: %d -> %d", before, got)
		}
		if _, found, _ := e.store.GetRequestDecision(e.ctx, forged.ID); found {
			t.Fatalf("non-member author decision stored a decision row")
		}
	})
}

func TestT5EarlyValidationDetails(t *testing.T) {
	e, leader, leaderRoom, niuma, office, _ := t5Env(t)

	// Request part after a text segment keeps real partIndex.
	_, terr := e.callTool(niuma, "room_say", map[string]any{
		"roomId": office,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			"前缀",
			map[string]any{"type": "request", "kind": shared.RequestKindHandback, "body": "  "},
		}}},
	})
	t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 1, "", "request_body_required")

	_, terr = e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			t5ReqPart(shared.RequestKindHandback, "wrong role", ""),
		}}},
	})
	t5AssertPartDetails(t, terr, shared.CodeForbidden, 0, 0, "", "request_role_forbidden")

	_, terr = e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			"说明",
			map[string]any{"type": "decision", "request": "   ", "approve": true},
		}}},
	})
	t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 1, "", "request_required")

	_, terr = e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			map[string]any{"type": "decision", "request": "msg_req_x", "approve": false},
		}}},
	})
	t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, "msg_req_x", "reject_reason_required")

	// Request/decision content parts require kind=text; details identify the
	// first offending part (and referenced request id for decision parts).
	_, terr = e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": shared.MessageNotice, "content": []any{
			"通知",
			t5ReqPart(shared.RequestKindFinalRollup, "needs text kind", ""),
		}}},
	})
	t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 1, "", "content_requires_text_kind")

	_, terr = e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": shared.MessageNotice, "content": []any{
			map[string]any{"type": "decision", "request": "msg_notice_decision", "approve": true},
		}}},
	})
	t5AssertPartDetails(t, terr, shared.CodeBadArg, 0, 0, "msg_notice_decision", "content_requires_text_kind")
}

// TestT5DecisionOnlyBlockerDetails covers object-only decision messages as
// overlap blockers: details.messages carries the decision summary (request id,
// approve, referenced request kind) instead of only an empty text field.
func TestT5DecisionOnlyBlockerDetails(t *testing.T) {
	e, leader, leaderRoom, _, _, cosID := t5Env(t)
	req := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindFinalRollup, "decision blocker", "", "")
	reqID := messageID(t, req)
	t5CatchUp(t, e, cosID, leaderRoom)
	if _, terr := t5SayDecision(t, e, cosID, leaderRoom, reqID, true, "", "", ""); terr != nil {
		t.Fatalf("decision-only approval: %v", terr)
	}
	// Leader has not read the decision; replying in the thread is blocked.
	_, terr := e.callTool(leader, "room_say", map[string]any{
		"roomId":   leaderRoom,
		"reply_to": reqID,
		"messages": []map[string]any{{"kind": "text", "content": []any{"收到"}}},
	})
	if terr == nil || terr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("leader thread reply error = %v, want NOT_CAUGHT_UP", terr)
	}
	details := t5ErrorDetailsFor(t, terr)
	msgs, _ := details["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("decision blocker messages = %v", details)
	}
	blocker := msgs[0].(map[string]any)
	decs, _ := blocker["decisions"].([]any)
	if blocker["text"] != "" || len(decs) != 1 {
		t.Fatalf("decision-only blocker detail = %v", blocker)
	}
	d := decs[0].(map[string]any)
	if d["request"] != reqID || d["approve"] != true || d["kind"] != shared.RequestKindFinalRollup {
		t.Fatalf("decision blocker summary = %v", d)
	}
}

// TestT5RequestDecisionNoopAndClientMsgID covers no-op update/withdraw
// publication, missing ids as no-op, and unscoped clientMsgId in events.
func TestT5RequestDecisionNoopAndClientMsgID(t *testing.T) {
	e, leader, _, niuma, office, _ := t5Env(t)

	// Withdrawing a plain text (non-request) message is a no-op: no row, no event.
	plainOut, plainTerr := e.callTool(niuma, "room_say", map[string]any{
		"roomId": office, "messages": []map[string]any{{"kind": "text", "content": []any{"普通文本"}}},
	})
	if plainTerr != nil {
		t.Fatalf("plain text send: %v", plainTerr)
	}
	plainID := messageID(t, officeSentMessages(t, plainOut)[0])
	before := e.app.Bus().LastID()
	if err := e.app.WithdrawRequest(e.ctx, plainID, ""); err != nil {
		t.Fatalf("withdraw plain text: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, plainID); len(ups) != 0 {
		t.Fatalf("withdraw plain text published %d updates", len(ups))
	}
	if _, found, _ := e.store.GetRequestDecision(e.ctx, plainID); found {
		t.Fatalf("withdraw plain text stored a request decision row")
	}

	// Pending request has no decision row: result update changes nothing and
	// must not publish; withdrawal changes state and publishes once.
	pending := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "pending", "", "")
	pendingID := messageID(t, pending)
	before = e.app.Bus().LastID()
	if err := e.app.UpdateRequestDecisionResult(e.ctx, pendingID, shared.RequestResult{Label: "pending result"}, ""); err != nil {
		t.Fatalf("pending result update: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, pendingID); len(ups) != 0 {
		t.Fatalf("pending result update published %d updates", len(ups))
	}
	before = e.app.Bus().LastID()
	if err := e.app.WithdrawRequest(e.ctx, pendingID, ""); err != nil {
		t.Fatalf("withdraw pending: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, pendingID); len(ups) != 1 || t5RequestsOf(t, ups[0])[0]["status"] != shared.RequestStatusWithdrawn {
		t.Fatalf("withdraw pending updates = %v", ups)
	}
	before = e.app.Bus().LastID()
	if err := e.app.WithdrawRequest(e.ctx, pendingID, ""); err != nil {
		t.Fatalf("repeat withdraw: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, pendingID); len(ups) != 0 {
		t.Fatalf("repeat withdraw published %d updates", len(ups))
	}

	// Request created with a raw clientRequestId: the decision update event
	// exposes the raw clientRequestId, never the internal scoped value.
	rawReqPart := t5ReqPart(shared.RequestKindHandback, "client id request", "")
	t5EnsureRequestTargets(t, e, niuma, shared.RequestKindHandback, rawReqPart)
	out, terr := e.callTool(niuma, "room_say", map[string]any{
		"roomId":          office,
		"clientRequestId": "raw-req-1",
		"messages":        []map[string]any{{"kind": "text", "content": []any{rawReqPart}}},
	})
	if terr != nil {
		t.Fatalf("request with clientRequestId: %v", terr)
	}
	req := officeSentMessages(t, out)[0]
	reqID := messageID(t, req)
	t5CatchUp(t, e, leader, office)
	before = e.app.Bus().LastID()
	if _, terr := t5SayDecision(t, e, leader, office, reqID, true, "好", "", ""); terr != nil {
		t.Fatalf("approve client id request: %v", terr)
	}
	ups := t5UpdatedEventsFor(t, e, before, reqID)
	if len(ups) != 1 || ups[0]["clientMsgId"] != "raw-req-1" {
		t.Fatalf("request update clientMsgId = %v, want raw-req-1", ups)
	}

	// Identical result update is a no-op and must not publish again.
	result := shared.RequestResult{Label: "完成", RefID: "ref-1"}
	before = e.app.Bus().LastID()
	if err := e.app.UpdateRequestDecisionResult(e.ctx, reqID, result, ""); err != nil {
		t.Fatalf("first result update: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, reqID); len(ups) != 1 {
		t.Fatalf("first result update published %d updates", len(ups))
	}
	before = e.app.Bus().LastID()
	if err := e.app.UpdateRequestDecisionResult(e.ctx, reqID, result, ""); err != nil {
		t.Fatalf("identical result update: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, reqID); len(ups) != 0 {
		t.Fatalf("identical result update published %d updates", len(ups))
	}

	// Approved request cannot be withdrawn; no event and state stays approved.
	before = e.app.Bus().LastID()
	if err := e.app.WithdrawRequest(e.ctx, reqID, ""); err != nil {
		t.Fatalf("withdraw approved: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, reqID); len(ups) != 0 {
		t.Fatalf("withdraw approved published %d updates", len(ups))
	}
	if view := t5RequestsOf(t, t5MessageMap(t, e, reqID))[0]; view["status"] != shared.RequestStatusApproved {
		t.Fatalf("approved request changed after withdraw: %v", view)
	}

	// Missing ids are uniform no-ops (Update and Withdraw) with no events.
	before = e.app.Bus().LastID()
	if err := e.app.UpdateRequestDecisionResult(e.ctx, "msg_missing_t5", shared.RequestResult{Label: "x"}, ""); err != nil {
		t.Fatalf("missing update: %v", err)
	}
	if err := e.app.WithdrawRequest(e.ctx, "msg_missing_t5", ""); err != nil {
		t.Fatalf("missing withdraw: %v", err)
	}
	if ups := t5UpdatedEventsFor(t, e, before, "msg_missing_t5"); len(ups) != 0 {
		t.Fatalf("missing request published %d updates", len(ups))
	}
}

// TestT5MixedRequestPartsRevalidation proves every request part in a stored
// request message is revalidated (author role, membership, recipient/room)
// before any handler runs, while a valid multi-request same-kind message still
// approves and invokes the handler once per request part.
func TestT5MixedRequestPartsRevalidation(t *testing.T) {
	t.Run("forged mixed handback and final_rollup rejected before handlers", func(t *testing.T) {
		e, leader, _, niuma, office, _ := t5Env(t)
		finalCalls, handbackCalls := 0, 0
		e.app.RegisterRequestDecisionHandler(shared.RequestKindFinalRollup, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
			finalCalls++
			return shared.RequestResult{}, nil
		})
		e.app.RegisterRequestDecisionHandler(shared.RequestKindHandback, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
			handbackCalls++
			return shared.RequestResult{}, nil
		})
		forged := shared.Message{
			ID: "msg_t5_mixed_forged", RoomID: office, Seq: t5Latest(t, e, office) + 1,
			AuthorID: niuma, AuthorKind: shared.AuthorNiuma,
			Content: shared.Content{
				shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "ok"}),
				shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "forged"}),
			},
			Kind: shared.MessageText, Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
		}
		if err := e.store.InsertMessage(e.ctx, forged); err != nil {
			t.Fatalf("insert forged mixed request: %v", err)
		}
		t5CatchUp(t, e, leader, office)
		before := e.app.Bus().LastID()
		latest := t5Latest(t, e, office)
		_, terr := t5SayDecision(t, e, leader, office, forged.ID, true, "", "", "")
		if terr == nil || terr.Code != shared.CodeForbidden {
			t.Fatalf("mixed forged decision error = %v, want FORBIDDEN", terr)
		}
		details := t5ErrorDetailsFor(t, terr)
		if details["messageIndex"] != float64(0) || details["partIndex"] != float64(0) ||
			details["requestPartIndex"] != float64(1) || details["requestId"] != forged.ID ||
			details["reason"] != "request_author_role_forbidden" {
			t.Fatalf("mixed forged details = %v, want offending request part index 1", details)
		}
		if finalCalls != 0 || handbackCalls != 0 {
			t.Fatalf("rejected mixed request called handlers: final=%d handback=%d", finalCalls, handbackCalls)
		}
		if got := t5Latest(t, e, office); got != latest {
			t.Fatalf("rejected mixed decision created a message: %d -> %d", latest, got)
		}
		if _, found, _ := e.store.GetRequestDecision(e.ctx, forged.ID); found {
			t.Fatalf("rejected mixed decision stored a decision row")
		}
		if ups := t5UpdatedEventsFor(t, e, before, forged.ID); len(ups) != 0 {
			t.Fatalf("rejected mixed decision published updates: %v", ups)
		}
	})

	t.Run("valid multiple same-kind request parts approve together", func(t *testing.T) {
		e, leader, _, niuma, office, _ := t5Env(t)
		calls := 0
		e.app.RegisterRequestDecisionHandler(shared.RequestKindHandback, func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
			calls++
			return shared.RequestResult{Label: fmt.Sprintf("part %d done", calls)}, nil
		})
		firstHB := t5ReqPart(shared.RequestKindHandback, "first handback", "")
		t5EnsureRequestTargets(t, e, niuma, shared.RequestKindHandback, firstHB)
		secondHB := t5ReqPart(shared.RequestKindHandback, "second handback", "")
		t5EnsureRequestTargets(t, e, niuma, shared.RequestKindHandback, secondHB)
		out, terr := e.callTool(niuma, "room_say", map[string]any{
			"roomId": office,
			"messages": []map[string]any{{"kind": "text", "content": []any{
				firstHB,
				secondHB,
			}}},
		})
		if terr != nil {
			t.Fatalf("send multi request: %v", terr)
		}
		req := officeSentMessages(t, out)[0]
		reqID := messageID(t, req)
		t5CatchUp(t, e, leader, office)
		if _, terr := t5SayDecision(t, e, leader, office, reqID, true, "", "", ""); terr != nil {
			t.Fatalf("approve multi request: %v", terr)
		}
		if calls != 2 {
			t.Fatalf("handback handler calls = %d, want 2 (one per request part)", calls)
		}
		reqs := t5RequestsOf(t, t5MessageMap(t, e, reqID))
		if len(reqs) != 2 || reqs[0]["status"] != shared.RequestStatusApproved || reqs[1]["status"] != shared.RequestStatusApproved {
			t.Fatalf("approved multi request projection = %v", reqs)
		}
		if result, _ := reqs[0]["result"].(map[string]any); result["label"] != "part 1 done" {
			t.Fatalf("multi request result = %v, want first non-empty result", reqs[0]["result"])
		}
	})
}
