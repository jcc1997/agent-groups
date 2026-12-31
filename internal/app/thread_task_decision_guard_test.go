package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

func t2CatchUp(t *testing.T, e *m7Env, agentID, roomID string) {
	t.Helper()
	if _, terr := e.callTool(agentID, "room_read", map[string]any{"roomId": roomID, "limit": 100}); terr != nil {
		t.Fatalf("room_read %s: %v", agentID, terr)
	}
}

func t2RootWithTask(t *testing.T, e *m7Env, leaderID, roomID, taskID, text string) map[string]any {
	t.Helper()
	out, terr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{text + " " + taskID}}},
	})
	if terr != nil {
		t.Fatalf("root room_say: %v", terr)
	}
	return officeSentMessages(t, out)[0]
}

func t2SeedTask(t *testing.T, e *m7Env, issueID, ownerID, title string) shared.Task {
	t.Helper()
	now := "2026-01-01T00:00:00Z"
	task := shared.Task{
		ID: id.New("task"), IssueID: issueID, Title: title, Description: "desc " + title,
		CompletionCriteria: "criteria " + title, Brief: "brief " + title,
		Status: shared.TaskInProgress, OwnerAgentID: ownerID, Branch: "feat/" + title,
		DependsOn: "[]", CreatedAt: now, UpdatedAt: now,
	}
	if err := e.store.CreateTask(e.ctx, task); err != nil {
		t.Fatalf("seed task %s: %v", title, err)
	}
	got, found, err := e.store.GetTask(e.ctx, task.ID)
	if err != nil || !found {
		t.Fatalf("read task %s: found=%v err=%v", task.ID, found, err)
	}
	return got
}

func t2SeedTwoTasks(t *testing.T, e *m7Env, ownerID string) (taskA, taskB shared.Task) {
	t.Helper()
	project := t5SeedRequestProject(t, e.ctx, e.store, "thread decision guard")
	issue := t5SeedRequestIssue(t, e.ctx, e.store, project.ID, ownerID, "thread decision issue")
	taskA = t2SeedTask(t, e, issue.ID, ownerID, "任务 A")
	taskB = t2SeedTask(t, e, issue.ID, ownerID, "任务 B")
	return taskA, taskB
}

func t2SendHandback(t *testing.T, e *m7Env, agentID, roomID, taskID, body, replyTo string) (map[string]any, *shared.Error) {
	t.Helper()
	part := map[string]any{"type": "request", "kind": shared.RequestKindHandback, "taskId": taskID, "body": body}
	args := map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "content": []any{part}}},
	}
	if replyTo != "" {
		args["reply_to"] = replyTo
	}
	out, terr := e.callTool(agentID, "room_say", args)
	if terr != nil {
		return nil, terr
	}
	return officeSentMessages(t, out)[0], nil
}

func TestDecisionThreadOwnershipRejectsWrongTaskThread(t *testing.T) {
	e, leader, _, niuma, office, _ := t5Env(t)
	taskA, taskB := t2SeedTwoTasks(t, e, niuma)
	rootA := t2RootWithTask(t, e, leader, office, taskA.ID, "handoff")
	plain := t2RootWithTask(t, e, leader, office, "", "topic")

	t2CatchUp(t, e, niuma, office)
	hb, terr := t2SendHandback(t, e, niuma, office, taskB.ID, "B done", "")
	if terr != nil {
		t.Fatalf("main handback for task B: %v", terr)
	}
	t2CatchUp(t, e, leader, office)
	before := t5Latest(t, e, office)
	_, derr := t5SayDecision(t, e, leader, office, messageID(t, hb), true, "", messageID(t, rootA), "")
	if derr == nil {
		t.Fatalf("decision for task %s in task %s thread succeeded; want rejection", taskB.ID, taskA.ID)
	}
	if derr.Code != shared.CodeBadArg {
		t.Fatalf("decision mismatch code = %v, want BAD_ARG (%v)", derr.Code, derr)
	}
	details, _ := derr.Details.(map[string]any)
	if details["reason"] != "decision_thread_mismatch" {
		t.Fatalf("decision mismatch details = %#v, want reason decision_thread_mismatch", derr.Details)
	}
	if !strings.Contains(derr.Hint, messageID(t, hb)) {
		t.Fatalf("decision mismatch hint should point at the request message, got %q", derr.Hint)
	}
	if got := t5Latest(t, e, office); got != before {
		t.Fatalf("wrong-thread decision created a message: latest %d -> %d", before, got)
	}
	if _, found, err := e.store.GetRequestDecision(e.ctx, messageID(t, hb)); err != nil || found {
		t.Fatalf("wrong-thread decision stored a decision row: found=%v err=%v", found, err)
	}

	// A different, unanchored thread still contradicts a task-anchored request.
	_, plainErr := t5SayDecision(t, e, leader, office, messageID(t, hb), true, "", messageID(t, plain), "")
	if plainErr == nil || plainErr.Code != shared.CodeBadArg {
		t.Fatalf("decision in an unanchored different thread = %v, want BAD_ARG", plainErr)
	}
	if pdetails, _ := plainErr.Details.(map[string]any); pdetails["reason"] != "decision_thread_mismatch" {
		t.Fatalf("unanchored wrong-thread details = %#v", plainErr.Details)
	}
	if got := t5Latest(t, e, office); got != before {
		t.Fatalf("unanchored wrong-thread decision created a message: latest %d -> %d", before, got)
	}

	// Replying to the request itself is the legitimate path and succeeds.
	dec, derrOK := t5SayDecision(t, e, leader, office, messageID(t, hb), true, "", messageID(t, hb), "")
	if derrOK != nil {
		t.Fatalf("decision replying to the request message: %v", derrOK)
	}
	if dec["threadRootId"] != messageID(t, hb) {
		t.Fatalf("decision threadRootId = %v, want request thread %s", dec["threadRootId"], messageID(t, hb))
	}
}

func TestDecisionThreadOwnershipAllowsSameThreadAndMatchingTaskAnchor(t *testing.T) {
	e, leader, _, niuma, office, _ := t5Env(t)
	taskA, taskB := t2SeedTwoTasks(t, e, niuma)
	rootA := t2RootWithTask(t, e, leader, office, taskA.ID, "handoff A")
	rootB := t2RootWithTask(t, e, leader, office, taskB.ID, "handoff B")

	// Handback for task A inside task A's own thread, decided in the same thread.
	t2CatchUp(t, e, niuma, office)
	hbA, terr := t2SendHandback(t, e, niuma, office, taskA.ID, "A done", messageID(t, rootA))
	if terr != nil {
		t.Fatalf("handback A in its own thread: %v", terr)
	}
	t2CatchUp(t, e, leader, office)
	dec, derr := t5SayDecision(t, e, leader, office, messageID(t, hbA), true, "", messageID(t, rootA), "")
	if derr != nil {
		t.Fatalf("decision in the request's own thread: %v", derr)
	}
	if dec["threadRootId"] != messageID(t, rootA) {
		t.Fatalf("same-thread decision threadRootId = %v, want %s", dec["threadRootId"], messageID(t, rootA))
	}

	// Handback for task B in main, decided in a different thread that is
	// anchored to the same task B: allowed (same task anchor).
	t2CatchUp(t, e, niuma, office)
	hbB, terr := t2SendHandback(t, e, niuma, office, taskB.ID, "B done", "")
	if terr != nil {
		t.Fatalf("main handback for task B: %v", terr)
	}
	t2CatchUp(t, e, leader, office)
	decB, derr := t5SayDecision(t, e, leader, office, messageID(t, hbB), true, "", messageID(t, rootB), "")
	if derr != nil {
		t.Fatalf("decision in a thread anchored to the same task: %v", derr)
	}
	if decB["threadRootId"] != messageID(t, rootB) {
		t.Fatalf("same-anchor decision threadRootId = %v, want %s", decB["threadRootId"], messageID(t, rootB))
	}
}

func TestDecisionThreadOwnershipWrongRoomHint(t *testing.T) {
	e, leader, leaderRoom, niuma, office, cosID := t5Env(t)
	_ = leader
	_, _ = t2SeedTwoTasks(t, e, niuma)
	hb := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "done", "", "")
	_, derr := t5SayDecision(t, e, cosID, leaderRoom, messageID(t, hb), true, "", "", "")
	if derr == nil || derr.Code != shared.CodeBadArg {
		t.Fatalf("wrong-room decision = %v, want BAD_ARG", derr)
	}
	details, _ := derr.Details.(map[string]any)
	if details["reason"] != "request_not_in_room" {
		t.Fatalf("wrong-room details = %#v, want request_not_in_room", derr.Details)
	}
	if !strings.Contains(derr.Hint, office) || !strings.Contains(derr.Hint, messageID(t, hb)) {
		t.Fatalf("wrong-room hint should name the request room and message, got %q", derr.Hint)
	}
}

func TestHandbackThreadAnchorRejectsMismatchedThreadTask(t *testing.T) {
	e, leader, _, niuma, office, _ := t5Env(t)
	taskA, taskB := t2SeedTwoTasks(t, e, niuma)
	rootA := t2RootWithTask(t, e, leader, office, taskA.ID, "handoff A")
	plain := t2RootWithTask(t, e, leader, office, "", "plain topic")
	t2CatchUp(t, e, niuma, office)
	before := t5Latest(t, e, office)

	partB := map[string]any{"type": "request", "kind": "handback", "taskId": taskB.ID, "body": "B done"}
	_, terr := e.callTool(niuma, "room_say", map[string]any{
		"roomId":   office,
		"reply_to": messageID(t, rootA),
		"messages": []map[string]any{{"kind": "text", "content": []any{partB}}},
	})
	if terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("handback for %s in %s's thread = %v, want BAD_ARG", taskB.ID, taskA.ID, terr)
	}
	if !strings.Contains(terr.Hint, taskB.ID) {
		t.Fatalf("handback thread hint should name the handback task, got %q", terr.Hint)
	}
	if got := t5Latest(t, e, office); got != before {
		t.Fatalf("wrong-thread handback created a message: latest %d -> %d", before, got)
	}

	// Matching task in its own thread passes.
	partA := map[string]any{"type": "request", "kind": "handback", "taskId": taskA.ID, "body": "A done"}
	out, terr := e.callTool(niuma, "room_say", map[string]any{
		"roomId":   office,
		"reply_to": messageID(t, rootA),
		"messages": []map[string]any{{"kind": "text", "content": []any{partA}}},
	})
	if terr != nil {
		t.Fatalf("matching handback in own thread: %v", terr)
	}
	created := officeSentMessages(t, out)[0]
	if created["threadRootId"] != messageID(t, rootA) {
		t.Fatalf("matching handback threadRootId = %v, want %s", created["threadRootId"], messageID(t, rootA))
	}

	// An unanchored thread (no task id) does not block a handback.
	t2CatchUp(t, e, niuma, office)
	partB2 := map[string]any{"type": "request", "kind": "handback", "taskId": taskB.ID, "body": "B done again"}
	if _, terr := e.callTool(niuma, "room_say", map[string]any{
		"roomId":   office,
		"reply_to": messageID(t, plain),
		"messages": []map[string]any{{"kind": "text", "content": []any{partB2}}},
	}); terr != nil {
		t.Fatalf("handback in an unanchored thread: %v", terr)
	}
}
