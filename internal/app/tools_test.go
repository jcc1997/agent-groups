package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func TestRoomSayBatchSeqContiguousAndIdempotent(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	args := map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"我先说结论"}},
			{"kind": "text", "content": []any{"分支已就绪"}},
			{"kind": "approval_request", "content": []any{"想改部署配置"}, "data": map[string]any{
				"action": "修改工作区外文件", "summary": "改部署配置", "risk": "影响线上",
				"options": []string{"允许", "拒绝"},
			}},
		},
		"clientRequestId": "batch-1",
	}
	data, toolErr := env.callToolFull(agentID, "room_say", args)
	if toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	msgs := data.(map[string]any)["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v, want 3", msgs)
	}
	seen := map[string]bool{}
	for i, raw := range msgs {
		msg := raw.(map[string]any)
		if int(msg["seq"].(float64)) != i+1 {
			t.Fatalf("seq[%d] = %v, want %d (contiguous)", i, msg["seq"], i+1)
		}
		if seen[msg["id"].(string)] {
			t.Fatalf("duplicate id %v", msg["id"])
		}
		seen[msg["id"].(string)] = true
	}
	cardID := msgs[2].(map[string]any)["id"].(string)

	// CR-004: card state is derived from messages; the room_say response itself
	// carries the card projection.
	cards := env.pendingCards(agentID)
	if len(cards) != 1 || cards[0].Kind != shared.CardApproval || cards[0].ID != cardID || cards[0].Status != shared.CardPending {
		t.Fatalf("pending cards = %+v, want one pending approval card for %s", cards, cardID)
	}
	cardProj, ok := msgs[2].(map[string]any)["card"].(map[string]any)
	if !ok || cardProj["id"] != cardID || cardProj["status"] != shared.CardPending || cardProj["title"] != "修改工作区外文件" {
		t.Fatalf("room_say card projection = %v", msgs[2])
	}

	// Replay returns the exact same batch and does not duplicate rows.
	replay, toolErr := env.callToolFull(agentID, "room_say", args)
	if toolErr != nil {
		t.Fatalf("room_say replay: %v", toolErr)
	}
	replayed := replay.(map[string]any)["messages"].([]any)
	if len(replayed) != 3 {
		t.Fatalf("replay messages = %v", replayed)
	}
	for i := range replayed {
		if replayed[i].(map[string]any)["id"] != msgs[i].(map[string]any)["id"] {
			t.Fatalf("replay[%d] = %v, want %v", i, replayed[i], msgs[i])
		}
	}
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 50)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(page.Messages) != 3 {
		t.Fatalf("stored messages = %d, want 3", len(page.Messages))
	}
}

func TestRoomSayBatchAllowsMultiplePendingCardsAndValidatesAtomically(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	// First approval card.
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "approval_request", "content": []any{"第一次审批"}, "data": map[string]any{"action": "a1"}},
		},
	}); toolErr != nil {
		t.Fatalf("first approval: %v", toolErr)
	}

	// CR-004: multiple unresolved cards may coexist (no one-pending rule and no
	// TODO_EXISTS); a second approval card plus its text message are persisted.
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"补充说明"}},
			{"kind": "approval_request", "content": []any{"第二次审批"}, "data": map[string]any{"action": "a2"}},
		},
		"clientRequestId": "batch-two",
	}); toolErr != nil {
		t.Fatalf("second pending approval card: %v", toolErr)
	}
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 50)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(page.Messages) != 3 {
		t.Fatalf("messages after second batch = %d, want 3", len(page.Messages))
	}
	if cards := env.pendingCards(agentID); len(cards) != 2 {
		t.Fatalf("pending cards = %+v, want 2 coexisting cards", cards)
	}

	// Batch validation still runs before any insert: an invalid card later in
	// the batch rejects the whole batch and persists nothing.
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"这条不应该落库"}},
			{"kind": "approval_request", "content": []any{"缺少 action"}, "data": map[string]any{"summary": "没有 action"}},
		},
		"clientRequestId": "batch-invalid",
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("invalid approval batch: want BAD_ARG, got %v", toolErr)
	}
	page, err = env.app.ListMessagesPage(context.Background(), roomID, "", 0, 50)
	if err != nil {
		t.Fatalf("list messages after rejected batch: %v", err)
	}
	if len(page.Messages) != 3 {
		t.Fatalf("messages after rolled-back batch = %d, want 3 (nothing new persisted)", len(page.Messages))
	}
}

func TestRoomSayGateRequiresCaughtUp(t *testing.T) {
	// Long window so the boss message is still un-delivered when room_say runs.
	env := newAppEnvWindow(t, 300*time.Millisecond)
	agentID, _, roomID := env.createLeader("周")

	if _, err := env.bossText(roomID, "boss message", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	// Before the delivery envelope is accepted, posting is blocked.
	_, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"reply"}}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("want NOT_CAUGHT_UP before delivery, got %v", toolErr)
	}
	for _, want := range []string{"room_read", "read cursor", "wait for a new delivery", "room_enter", "CoS", "restart"} {
		if !strings.Contains(toolErr.Hint, want) {
			t.Fatalf("NOT_CAUGHT_UP hint must give an actionable recovery path (missing %q): %q", want, toolErr.Hint)
		}
	}

	sends := env.waitSends(agentID, 1)
	if len(sends) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(sends))
	}
	env.waitCaughtUp(agentID, roomID)

	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"reply"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after caught up: %v", toolErr)
	}
}

func TestDeliveryCoalescesWindow(t *testing.T) {
	env := newAppEnvWindow(t, 200*time.Millisecond)
	agentID, _, roomID := env.createLeader("周")

	for _, text := range []string{"第一条", "第二条", "第三条"} {
		if _, err := env.bossText(roomID, text, ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
	}
	sends := env.waitSends(agentID, 1)
	if len(sends) != 1 {
		t.Fatalf("deliveries = %d, want exactly one coalesced send", len(sends))
	}
	envelope := sends[0].text
	for _, want := range []string{"第一条", "第二条", "第三条", "#1", "#3", roomID, "room_say", "no_reply"} {
		if !strings.Contains(envelope, want) {
			t.Fatalf("envelope missing %q:\n%s", want, envelope)
		}
	}
	if sends[0].mode != "followup" {
		t.Fatalf("mode = %v", sends[0].mode)
	}

	// Wait a bit: no extra delivery should be produced for the same window.
	time.Sleep(300 * time.Millisecond)
	if got := len(env.rt.sendsFor(agentID)); got != 1 {
		t.Fatalf("deliveries after window = %d, want 1", got)
	}
}

func TestDecisionValidationAndDuplicate(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	// Agent cannot send decision/acceptance kinds via room_say.
	for _, kind := range []string{shared.MessageDecision, shared.MessageAcceptance} {
		_, toolErr := env.callTool(agentID, "room_say", map[string]any{
			"roomId": roomID,
			"messages": []map[string]any{{"kind": kind, "content": []any{"x"},
				"data": map[string]any{"refMessageId": "msg", "decision": "approved"}}},
		})
		if toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("kind %s: want FORBIDDEN, got %v", kind, toolErr)
		}
	}

	// Open an approval card (seq 1) and a boss text message (seq 2).
	data, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "approval_request", "content": []any{"审批"}, "data": map[string]any{"action": "a"}},
		},
	})
	if toolErr != nil {
		t.Fatalf("approval card: %v", toolErr)
	}
	cardID := data.(map[string]any)["messages"].([]any)[0].(map[string]any)["id"].(string)
	textMsg, err := env.bossText(roomID, "plain text", "")
	if err != nil {
		t.Fatalf("boss text: %v", err)
	}

	decide := func(ref, decision string) (shared.Message, *shared.Error) {
		msg, err := env.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
			Kind: shared.MessageDecision,
			Data: []byte(`{"refMessageId":"` + ref + `","decision":"` + decision + `"}`),
		})
		if err != nil {
			e, _ := shared.AsError(err)
			return shared.Message{}, e
		}
		return msg, nil
	}

	if _, toolErr := decide(textMsg.ID, "approved"); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("decision on text message: want BAD_ARG, got %v", toolErr)
	}
	if _, toolErr := decide("msg_missing", "approved"); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("decision on missing card: want NOT_FOUND, got %v", toolErr)
	}
	msg, toolErr := decide(cardID, "approved")
	if toolErr != nil {
		t.Fatalf("valid decision: %v", toolErr)
	}
	if msg.Kind != shared.MessageDecision || msg.Reference != cardID {
		t.Fatalf("decision message = %+v", msg)
	}
	if cards := env.pendingCards(agentID); len(cards) != 0 {
		t.Fatalf("pending cards after decision = %+v", cards)
	}
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 50)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	cardStatus := ""
	for _, m := range page.Messages {
		if m.ID == cardID && m.Card != nil {
			cardStatus = m.Card.Status
		}
	}
	if cardStatus != shared.CardApproved {
		t.Fatalf("derived card status = %q, want approved", cardStatus)
	}
	if _, toolErr := decide(cardID, "rejected"); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("duplicate decision: want CONFLICT, got %v", toolErr)
	}
}

func TestAcceptanceSubmitFlowAndLeaderOnly(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	projectData, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "demo"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := projectData.(map[string]any)["id"].(string)
	reqData, toolErr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": projectID, "title": "登录改造", "acceptance": "能登录",
	})
	if toolErr != nil {
		t.Fatalf("issue_create: %v", toolErr)
	}
	issueID := reqData.(map[string]any)["id"].(string)
	secID, _ := env.seedCoS()

	// A niuma cannot submit acceptance.
	niuma := shared.Agent{
		ID: "ag_niuma_test", Role: shared.RoleNiuma, Name: "牛马", LeaderID: leaderID,
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}
	if err := env.store.CreateAgent(ctx, niuma, "{}"); err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if _, toolErr := env.callTool(niuma.ID, "acceptance_submit", map[string]any{
		"issueId": issueID, "summary": "x",
	}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma acceptance_submit: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	accData, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId":     issueID,
		"branch":      "feat/login",
		"summary":     "完成登录改造",
		"howVerified": "go test ./...",
		"evidence":    []string{"commit:abc"},
	})
	if toolErr != nil {
		t.Fatalf("acceptance_submit: %v", toolErr)
	}
	acc := accData.(map[string]any)
	roomID := acc["roomId"].(string)
	cardID := acc["messageId"].(string)

	room, found, err := env.store.GetRoom(ctx, roomID)
	if err != nil || !found {
		t.Fatalf("acceptance card room not found: %v", err)
	}
	// Conversation-first acceptance: the card lives in the leader's own room,
	// no separate acceptance room is created.
	if room.Kind != shared.RoomLeader {
		t.Fatalf("acceptance card room = %+v, want the leader room", room)
	}
	// M7 membership: boss + leader + cos; niuma is never a leader-room member.
	members, err := env.store.RoomMembers(ctx, roomID)
	if err != nil {
		t.Fatalf("acceptance members: %v", err)
	}
	memberIDs := map[string]string{}
	roleSet := map[string]bool{}
	for _, m := range members {
		memberIDs[m.AgentID] = m.Role
		roleSet[m.Role] = true
	}
	if !roleSet[shared.RoleBoss] || !roleSet[shared.RoleLeader] || !roleSet[shared.RoleCoS] || memberIDs[secID] != shared.RoleCoS {
		t.Fatalf("acceptance members = %+v, want boss+leader+cos", members)
	}
	if _, isMember := memberIDs[niuma.ID]; isMember {
		t.Fatalf("niuma must not join the acceptance room: %+v", members)
	}
	cards := env.pendingCards(leaderID)
	if len(cards) != 1 || cards[0].Kind != shared.CardAcceptance || cards[0].ID != cardID || cards[0].Status != shared.CardPending {
		t.Fatalf("acceptance pending cards = %+v", cards)
	}
	if cards[0].IssueID != issueID || cards[0].Round != 1 {
		t.Fatalf("acceptance card fields = %+v", cards[0])
	}

	// The acceptance card is updatable: a second submit for the same
	// issue set rewrites it (round 2) instead of adding a card.
	accSecondData, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": issueID, "summary": "again",
	})
	if toolErr != nil {
		t.Fatalf("second acceptance_submit: %v", toolErr)
	}
	secondAcc := accSecondData.(map[string]any)
	if secondAcc["roomId"] != roomID || secondAcc["messageId"] != cardID || int(secondAcc["round"].(float64)) != 2 {
		t.Fatalf("second acceptance = %v, want the same card updated to round 2", secondAcc)
	}
	if cards := env.pendingCards(leaderID); len(cards) != 1 || cards[0].ID != cardID {
		t.Fatalf("pending cards after second submit = %+v, want only the updated card", cards)
	}

	// A card covering a different issue set is a separate pending card
	// (used below to pin the terminal guard).
	reqExtra := closureIssue(t, env, leaderID, projectID, "同项目第二个 issue")
	peerData, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueIds": []string{issueID, reqExtra}, "summary": "跨 issue 卡",
	})
	if toolErr != nil {
		t.Fatalf("peer acceptance_submit: %v", toolErr)
	}
	peerAcc := peerData.(map[string]any)
	peerCardID := peerAcc["messageId"].(string)
	peerRoomID := peerAcc["roomId"].(string)
	if peerCardID == cardID {
		t.Fatalf("peer acceptance reused the first card: %v", peerAcc)
	}

	// Boss accepts: issue accepted, leader room stays open, memory written.
	if _, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + cardID + `","decision":"approved","note":"通过"}`),
	}); err != nil {
		t.Fatalf("accept decision: %v", err)
	}
	req, found, err := env.store.GetIssue(ctx, issueID)
	if err != nil || !found {
		t.Fatalf("issue: %v", err)
	}
	if req.Status != shared.IssueAccepted || req.ClosedAt == "" {
		t.Fatalf("issue after accept = %+v", req)
	}
	room, _, _ = env.store.GetRoom(ctx, roomID)
	if room.Status != shared.RoomOpen {
		t.Fatalf("leader room status after accept = %v, want open", room.Status)
	}
	// Deciding the first card only resolves it: the peer card remains.
	if cards := env.pendingCards(leaderID); len(cards) != 1 || cards[0].ID != peerCardID || cards[0].Status != shared.CardPending {
		t.Fatalf("pending cards after first accept = %+v", cards)
	}
	// Rejecting a leftover pending card on an already-terminal issue
	// resolves that card but must NOT resurrect the accepted issue.
	if _, err := env.app.BossSendMessage(ctx, peerRoomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + peerCardID + `","decision":"rejected","note":"移动端仍溢出"}`),
	}); err != nil {
		t.Fatalf("reject peer acceptance: %v", err)
	}
	if cards := env.pendingCards(leaderID); len(cards) != 0 {
		t.Fatalf("pending cards after all decisions = %+v", cards)
	}
	afterReject, _, _ := env.store.GetIssue(ctx, issueID)
	if afterReject.Status != shared.IssueAccepted || afterReject.ClosedAt == "" || afterReject.ClosedAt != req.ClosedAt {
		t.Fatalf("issue after rejecting leftover card = %+v, want terminal accepted preserved (closedAt=%q)", afterReject, req.ClosedAt)
	}
	if peer := closureIssueState(t, env, reqExtra); peer.Status != shared.IssueOpen {
		t.Fatalf("peer issue after rejecting the shared card = %+v, want open", peer)
	}
	// Rejected path: resubmission reopens the issue.
	req2, toolErr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": projectID, "title": "第二个 issue",
	})
	if toolErr != nil {
		t.Fatalf("second issue: %v", toolErr)
	}
	req2ID := req2.(map[string]any)["id"].(string)
	acc2, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": req2ID, "summary": "第二轮验收",
	})
	if toolErr != nil {
		t.Fatalf("second acceptance: %v", toolErr)
	}
	acc2Map := acc2.(map[string]any)
	if _, err := env.app.BossSendMessage(ctx, acc2Map["roomId"].(string), shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + acc2Map["messageId"].(string) + `","decision":"rejected","note":"验收点未满足"}`),
	}); err != nil {
		t.Fatalf("reject decision: %v", err)
	}
	req2Read, found, err := env.store.GetIssue(ctx, req2ID)
	if err != nil || !found {
		t.Fatalf("issue2: %v", err)
	}
	if req2Read.Status != shared.IssueOpen {
		t.Fatalf("issue2 status after reject = %v, want open (rework)", req2Read.Status)
	}
}

func TestWorkToolsCRUDAndPermissions(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "demo", "description": "d"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)

	read, toolErr := env.callTool(leaderID, "project_read", map[string]any{"projectId": projectID})
	if toolErr != nil {
		t.Fatalf("project_read: %v", toolErr)
	}
	if read.(map[string]any)["project"].(map[string]any)["name"] != "demo" {
		t.Fatalf("project_read = %v", read)
	}

	updated, toolErr := env.callTool(leaderID, "project_update", map[string]any{
		"projectId": projectID, "description": "updated",
	})
	if toolErr != nil || updated.(map[string]any)["description"] != "updated" {
		t.Fatalf("project_update = %v err=%v", updated, toolErr)
	}

	req, toolErr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": projectID, "title": "issue 1", "goal": "g",
	})
	if toolErr != nil {
		t.Fatalf("issue_create: %v", toolErr)
	}
	issueID := req.(map[string]any)["id"].(string)
	reqUpdated, toolErr := env.callTool(leaderID, "issue_update", map[string]any{
		"issueId": issueID, "title": "issue 1改", "status": shared.IssueDraft,
	})
	if toolErr != nil {
		t.Fatalf("issue_update: %v", toolErr)
	}
	if reqUpdated.(map[string]any)["title"] != "issue 1改" {
		t.Fatalf("issue_update = %v", reqUpdated)
	}

	task, toolErr := env.callTool(leaderID, "task_create", map[string]any{
		"issueId": issueID, "title": "任务1", "branch": "feat/x",
	})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID := task.(map[string]any)["id"].(string)
	taskUpdated, toolErr := env.callTool(leaderID, "task_update", map[string]any{
		"taskId": taskID, "status": shared.TaskInProgress, "mrUrl": "http://mr/1",
	})
	if toolErr != nil {
		t.Fatalf("task_update: %v", toolErr)
	}
	taskObj := taskUpdated.(map[string]any)
	if taskObj["status"] != shared.TaskInProgress || taskObj["mrUrl"] != "http://mr/1" {
		t.Fatalf("task_update = %v", taskObj)
	}
	if _, toolErr := env.callTool(leaderID, "task_read", map[string]any{"taskId": taskID}); toolErr != nil {
		t.Fatalf("task_read: %v", toolErr)
	}
	list, toolErr := env.callTool(leaderID, "task_list", map[string]any{"issueId": issueID})
	if toolErr != nil || len(list.(map[string]any)["tasks"].([]any)) != 1 {
		t.Fatalf("task_list = %v err=%v", list, toolErr)
	}

	// niuma cannot create projects/issues/tasks.
	niuma := shared.Agent{
		ID: "ag_niuma_work", Role: shared.RoleNiuma, Name: "牛马", LeaderID: leaderID,
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}
	if err := env.store.CreateAgent(ctx, niuma, "{}"); err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if _, toolErr := env.callTool(niuma.ID, "project_create", map[string]any{"name": "x"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma project_create: want TOOL_FORBIDDEN, got %v", toolErr)
	}
}

func TestNoticeInboxAndDeliveredMerge(t *testing.T) {
	env := newAppEnvWindow(t, 200*time.Millisecond)
	agentID, _, roomID := env.createLeader("周")

	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "approval_request", "content": []any{"审批"}, "data": map[string]any{"action": "a"}},
		},
	}); toolErr != nil {
		t.Fatalf("approval card: %v", toolErr)
	}
	cardMsg, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 50)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	cardID := cardMsg.Messages[0].ID
	if _, err := env.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + cardID + `","decision":"approved"}`),
	}); err != nil {
		t.Fatalf("decision: %v", err)
	}

	// The decision is a normal room delivery; the resolution notice is not
	// merged as pending_notices into the room envelope anymore.
	sends := env.waitSends(agentID, 1)
	if len(sends) == 0 || !strings.Contains(sends[len(sends)-1].text, "decision") {
		t.Fatalf("decision delivery = %+v", sends)
	}
	for _, s := range sends {
		if strings.Contains(s.text, "pending_notices") {
			t.Fatalf("delivery envelope still has pending_notices: %+v", s)
		}
	}

	// The cron agent is not idle yet, so the system notice stays pending until
	// pulled via notice_list (one-line kind fallback, no message payload).
	listedRaw, toolErr := env.callTool(agentID, "notice_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("notice_list: %v", toolErr)
	}
	listed := listedRaw.(map[string]any)
	if _, ok := listed["rooms"].([]any); !ok {
		t.Fatalf("notice_list rooms = %#v, want array", listed["rooms"])
	}
	system, _ := listed["system"].([]any)
	if len(system) != 1 || system[0] != "approval.resolved" {
		t.Fatalf("notice_list system = %v, want [approval.resolved]", system)
	}

	// Pulling counts as seen: a second pull is empty, even after idling.
	againRaw, toolErr := env.callTool(agentID, "notice_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("notice_list again: %v", toolErr)
	}
	if got := againRaw.(map[string]any)["system"].([]any); len(got) != 0 {
		t.Fatalf("notice_list after pull system = %v, want empty", got)
	}
	if _, err := env.app.StartAgent(context.Background(), agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	time.Sleep(350 * time.Millisecond)
	for _, s := range env.rt.sendsFor(agentID) {
		if strings.Contains(s.text, "system - 1") {
			t.Fatalf("delivered system notice re-pushed after pull: %+v", s)
		}
	}

	// notice_read is deleted: the unknown tool fails with TOOL_NOT_FOUND.
	if _, toolErr := env.callTool(agentID, "notice_read", map[string]any{"noticeId": "not_any"}); toolErr == nil || toolErr.Code != shared.CodeToolNotFound {
		t.Fatalf("notice_read: want TOOL_NOT_FOUND, got %v", toolErr)
	}
}

func TestAgentStatusFromRuntimeEvents(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	if got := env.agent(agentID).Status; got != shared.AgentIdle {
		t.Fatalf("status after start = %v, want idle", got)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, Status: shared.AgentRunning}
	waitStatus(t, env, agentID, shared.AgentRunning)
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: shared.AgentIdle}
	waitStatus(t, env, agentID, shared.AgentIdle)
}

func waitStatus(t *testing.T, env *appEnv, agentID, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if env.agent(agentID).Status == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("agent %s status = %s, want %s", agentID, env.agent(agentID).Status, want)
}

func TestNoticeCardHasNoticeProjectionAndCreatesNoPendingCard(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	data, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "notice", "content": []any{"知会：我先去跑测试"}, "data": map[string]any{"topic": "progress"}},
		},
	})
	if toolErr != nil {
		t.Fatalf("notice card: %v", toolErr)
	}
	msg := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	if msg["kind"] != shared.MessageNotice {
		t.Fatalf("message kind = %v", msg["kind"])
	}
	card, ok := msg["card"].(map[string]any)
	if !ok || card["kind"] != shared.CardNotice || card["text"] != "知会：我先去跑测试" {
		t.Fatalf("notice card projection = %v", msg["card"])
	}
	if cards := env.pendingCards(agentID); len(cards) != 0 {
		t.Fatalf("notice must not create a pending card, got %+v", cards)
	}
}

func TestThreadMessages(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	root, err := env.bossText(roomID, "thread root", "")
	if err != nil {
		t.Fatalf("boss root: %v", err)
	}
	// Wait until the root delivery advanced the agent cursor past the gate.
	if sends := env.waitSends(agentID, 1); len(sends) != 1 {
		t.Fatalf("root deliveries = %d, want 1", len(sends))
	}
	env.waitCaughtUp(agentID, roomID)

	data, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId":       roomID,
		"threadRootId": root.ID,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"线程第一条"}},
			{"kind": "text", "content": []any{"线程第二条"}},
		},
	})
	if toolErr != nil {
		t.Fatalf("thread room_say: %v", toolErr)
	}
	msgs := data.(map[string]any)["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("thread messages = %v", msgs)
	}
	for i, raw := range msgs {
		msg := raw.(map[string]any)
		if int(msg["seq"].(float64)) != int(root.Seq)+i+1 {
			t.Fatalf("thread seq[%d] = %v, want %d (room-global seq after root)", i, msg["seq"], int(root.Seq)+i+1)
		}
		if msg["threadRootId"] != root.ID {
			t.Fatalf("threadRootId = %v", msg["threadRootId"])
		}
	}

	// Thread read returns only thread messages; room page stays thread-free.
	page, err := env.app.ListMessagesPage(context.Background(), roomID, root.ID, 0, 10)
	if err != nil {
		t.Fatalf("thread page: %v", err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Content.PlainText() != "线程第一条" {
		t.Fatalf("thread page = %+v", page.Messages)
	}
	roomPage, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil || len(roomPage.Messages) != 3 {
		t.Fatalf("room timeline page = %+v err=%v, want root + 2 thread replies", roomPage.Messages, err)
	}

	read, toolErr := env.callTool(agentID, "room_read", map[string]any{
		"roomId": roomID, "threadRootId": root.ID,
	})
	if toolErr != nil {
		t.Fatalf("room_read thread: %v", toolErr)
	}
	readMsgs := read.(map[string]any)["messages"].([]any)
	if len(readMsgs) != 3 {
		t.Fatalf("room_read thread messages = %d, want 3 (root + 2 replies)", len(readMsgs))
	}
	if first := readMsgs[0].(map[string]any); first["id"] != root.ID {
		t.Fatalf("room_read thread first message = %v, want root %s", first["id"], root.ID)
	}
}

func TestAcceptanceApprovedStopsNiuma(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	niuma := shared.Agent{
		ID: "ag_niuma_stop", Role: shared.RoleNiuma, Name: "牛马", LeaderID: leaderID,
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}
	if err := env.store.CreateAgent(ctx, niuma, "{}"); err != nil {
		t.Fatalf("create niuma: %v", err)
	}

	project, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "demo"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	req, toolErr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": project.(map[string]any)["id"], "title": "issue",
	})
	if toolErr != nil {
		t.Fatalf("issue_create: %v", toolErr)
	}
	acc, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": req.(map[string]any)["id"], "summary": "做完了",
	})
	if toolErr != nil {
		t.Fatalf("acceptance_submit: %v", toolErr)
	}
	accMap := acc.(map[string]any)
	if _, err := env.app.BossSendMessage(ctx, accMap["roomId"].(string), shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + accMap["messageId"].(string) + `","decision":"approved"}`),
	}); err != nil {
		t.Fatalf("accept decision: %v", err)
	}

	if got := env.agent(niuma.ID).Status; got != shared.AgentStopped {
		t.Fatalf("niuma status = %v, want stopped", got)
	}
	if got := env.rt.stopsFor(niuma.ID); got != 1 {
		t.Fatalf("runtime Stop calls for niuma = %d, want 1", got)
	}
}

func TestMetaExposesFakeRuntimeOnlyWhenEnabled(t *testing.T) {
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	env := newAppEnv(t)
	meta, err := env.app.Meta(context.Background())
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	fake, ok := meta.Runtimes[shared.RuntimeFake]
	if !ok || !fake.Available || fake.State != "ready" {
		t.Fatalf("fake runtime in meta = %+v ok=%v", fake, ok)
	}
}

func TestCardStatusDerivedOnMessageReads(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "approval_request", "content": []any{"审批"}, "data": map[string]any{"action": "a"}},
		},
	}); toolErr != nil {
		t.Fatalf("approval card: %v", toolErr)
	}
	pending := env.pendingCards(agentID)
	if len(pending) != 1 || pending[0].Status != shared.CardPending {
		t.Fatalf("pending cards = %+v", pending)
	}
	msg, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(msg.Messages) != 1 || msg.Messages[0].Card == nil || msg.Messages[0].Card.Status != shared.CardPending {
		t.Fatalf("card projection while pending = %+v", msg.Messages)
	}
	if _, err := env.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + msg.Messages[0].ID + `","decision":"approved"}`),
	}); err != nil {
		t.Fatalf("decision: %v", err)
	}
	if pending := env.pendingCards(agentID); len(pending) != 0 {
		t.Fatalf("pending after decision = %+v", pending)
	}
	msg, err = env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil {
		t.Fatalf("messages after decision: %v", err)
	}
	if len(msg.Messages) != 2 || msg.Messages[0].Card == nil || msg.Messages[0].Card.Status != shared.CardApproved {
		t.Fatalf("card projection after decision = %+v", msg.Messages)
	}
}

func TestClientRequestIDScopedPerActor(t *testing.T) {
	env := newAppEnv(t)
	aID, _, aRoom := env.createLeader("A")
	bID, _, bRoom := env.createLeader("B")

	say := func(agentID, roomID string) string {
		t.Helper()
		data, toolErr := env.callTool(agentID, "room_say", map[string]any{
			"roomId":          roomID,
			"messages":        []map[string]any{{"kind": "text", "content": []any{"hello"}}},
			"clientRequestId": "same-request-id",
		})
		if toolErr != nil {
			t.Fatalf("room_say %s: %v", agentID, toolErr)
		}
		return data.(map[string]any)["messages"].([]any)[0].(map[string]any)["id"].(string)
	}
	idA := say(aID, aRoom)
	idB := say(bID, bRoom)
	if idA == idB {
		t.Fatalf("cross-agent clientRequestId collided: both returned %s", idA)
	}
	if replay := say(aID, aRoom); replay != idA {
		t.Fatalf("agent A replay = %s, want %s", replay, idA)
	}

	// Boss uses the same request id without colliding with either agent.
	bossMsg1, err := env.bossText(aRoom, "boss same id", "same-request-id")
	if err != nil {
		t.Fatalf("boss text: %v", err)
	}
	if bossMsg1.ID == idA || bossMsg1.ClientMsgID != "same-request-id" {
		t.Fatalf("boss message = %+v", bossMsg1)
	}
	bossMsg2, err := env.bossText(aRoom, "boss same id", "same-request-id")
	if err != nil || bossMsg2.ID != bossMsg1.ID {
		t.Fatalf("boss replay = %+v err=%v", bossMsg2, err)
	}
}

func TestWhiteboardToolsAndCrossPageRefs(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "wb"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	req, toolErr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": projectID, "title": "白板 issue",
	})
	if toolErr != nil {
		t.Fatalf("issue_create: %v", toolErr)
	}
	issueID := req.(map[string]any)["id"].(string)

	// Pages + blocks.
	if _, toolErr := env.callTool(leaderID, "page_create", map[string]any{
		"issueId": issueID, "title": "设计", "pageId": "design",
	}); toolErr != nil {
		t.Fatalf("page_create: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "page_create", map[string]any{
		"issueId": issueID, "title": "引用页", "pageId": "refs",
	}); toolErr != nil {
		t.Fatalf("page_create refs: %v", toolErr)
	}
	first, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"issueId": issueID, "pageId": "design", "text": "第一块",
	})
	if toolErr != nil {
		t.Fatalf("block_insert: %v", toolErr)
	}
	firstID := first.(map[string]any)["block"].(map[string]any)["id"].(string)
	second, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"issueId": issueID, "pageId": "design", "afterBlockId": firstID, "text": "第二块",
	})
	if toolErr != nil {
		t.Fatalf("block_insert after: %v", toolErr)
	}
	secondID := second.(map[string]any)["block"].(map[string]any)["id"].(string)

	board, toolErr := env.callTool(leaderID, "board_read", map[string]any{"issueId": issueID})
	if toolErr != nil {
		t.Fatalf("board_read: %v", toolErr)
	}
	boardMap := board.(map[string]any)
	pages := boardMap["pages"].([]any)
	if len(pages) != 3 || boardMap["readOnly"] != false { // auto main page + design + refs
		t.Fatalf("board = %v", boardMap)
	}
	var design map[string]any
	for _, raw := range pages {
		page := raw.(map[string]any)
		if page["pageId"] == "design" {
			design = page
		}
	}
	if design == nil || len(design["blocks"].([]any)) != 2 {
		t.Fatalf("design page = %v", design)
	}
	boardRel := filepath.Join("projects", projectID, "issues", issueID, "board")
	if design["path"] != filepath.ToSlash(filepath.Join(boardRel, "design.md")) {
		t.Fatalf("page path = %v", design["path"])
	}
	// Markdown is the truth source.
	mdPath := filepath.Join(env.dir, boardRel, "design.md")
	raw, err := os.ReadFile(mdPath)
	if err != nil || !strings.Contains(string(raw), "^"+firstID) {
		t.Fatalf("board markdown = %q err=%v", string(raw), err)
	}

	// Cross-page reference blocks deletion of the target block.
	refBlock, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"issueId": issueID, "pageId": "refs", "text": "参见 ((design#" + secondID + "))",
	})
	if toolErr != nil {
		t.Fatalf("ref block: %v", toolErr)
	}
	refBlockID := refBlock.(map[string]any)["block"].(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(leaderID, "block_delete", map[string]any{
		"issueId": issueID, "pageId": "design", "blockId": secondID,
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("delete referenced block: want CONFLICT, got %v", toolErr)
	}
	// Dangling reference shows up as a warning after the reference removal.
	if _, toolErr := env.callTool(leaderID, "block_patch", map[string]any{
		"issueId": issueID, "pageId": "refs", "blockId": refBlockID, "text": "no refs now",
	}); toolErr != nil {
		t.Fatalf("block_patch: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "block_delete", map[string]any{
		"issueId": issueID, "pageId": "design", "blockId": secondID,
	}); toolErr != nil {
		t.Fatalf("delete unreferenced block: %v", toolErr)
	}

	// Block move within and across pages keeps the id stable.
	moved, toolErr := env.callTool(leaderID, "block_move", map[string]any{
		"issueId": issueID, "pageId": "design", "blockId": firstID,
		"targetPageId": "refs",
	})
	if toolErr != nil {
		t.Fatalf("block_move: %v", toolErr)
	}
	if moved.(map[string]any)["pageId"] != "refs" {
		t.Fatalf("moved = %v", moved)
	}
	board, _ = env.callTool(leaderID, "board_read", map[string]any{"issueId": issueID})
	if got := len(board.(map[string]any)["pages"].([]any)); got != 3 {
		t.Fatalf("pages after move = %d", got)
	}

	// page_delete refuses to orphan a referenced page.
	if _, toolErr := env.callTool(leaderID, "page_create", map[string]any{
		"issueId": issueID, "title": "Empty", "pageId": "empty",
	}); toolErr != nil {
		t.Fatalf("page_create empty: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "page_delete", map[string]any{
		"issueId": issueID, "pageId": "empty",
	}); toolErr != nil {
		t.Fatalf("page_delete: %v", toolErr)
	}

	// Closed issues make the board read-only.
	if err := env.store.SetIssueStatus(ctx, issueID, shared.IssueAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("close issue: %v", err)
	}
	if _, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"issueId": issueID, "pageId": "design", "text": "closed",
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("write to closed issue board: want CONFLICT, got %v", toolErr)
	}
	board, toolErr = env.callTool(leaderID, "board_read", map[string]any{"issueId": issueID})
	if toolErr != nil || board.(map[string]any)["readOnly"] != true {
		t.Fatalf("closed board = %v err=%v", board, toolErr)
	}

	// niuma of the owning leader can read; a foreign leader cannot.
	niuma := shared.Agent{
		ID: "ag_wb_niuma", Role: shared.RoleNiuma, Name: "牛马", LeaderID: leaderID,
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}
	if err := env.store.CreateAgent(ctx, niuma, "{}"); err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if _, toolErr := env.callTool(niuma.ID, "board_read", map[string]any{"issueId": issueID}); toolErr != nil {
		t.Fatalf("niuma board_read: %v", toolErr)
	}
	otherID, _, _ := env.createLeader("别人")
	if _, toolErr := env.callTool(otherID, "board_read", map[string]any{"issueId": issueID}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader board_read: want FORBIDDEN, got %v", toolErr)
	}
}

func TestKnowledgeToolsAndMemoryRemoved(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "kbproj"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)

	// kb_write + kb_index + FTS search (project knowledge stays on kb_*).
	content := "# 认证方案\n\n使用 refresh token 轮换，避免长期 token。\n"
	if _, toolErr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "decisions/auth.md", "content": content,
	}); toolErr != nil {
		t.Fatalf("kb_write: %v", toolErr)
	}
	indexed, toolErr := env.callTool(leaderID, "kb_index", map[string]any{"projectId": projectID})
	if toolErr != nil {
		t.Fatalf("kb_index: %v", toolErr)
	}
	if indexed.(map[string]any)["documents"].(float64) != 1 {
		t.Fatalf("indexed = %v", indexed)
	}
	search, toolErr := env.callTool(leaderID, "kb_search", map[string]any{
		"projectId": projectID, "query": "refresh",
	})
	if toolErr != nil {
		t.Fatalf("kb_search: %v", toolErr)
	}
	hits := search.(map[string]any)["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["path"] != "decisions/auth.md" {
		t.Fatalf("kb_search hits = %v", hits)
	}
	// 2-char query falls back to LIKE.
	short, toolErr := env.callTool(leaderID, "kb_search", map[string]any{
		"projectId": projectID, "query": "认证",
	})
	if toolErr != nil || len(short.(map[string]any)["hits"].([]any)) != 1 {
		t.Fatalf("kb_search short = %v err=%v", short, toolErr)
	}

	// kb_read inline for small files.
	read, toolErr := env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "decisions/auth.md",
	})
	if toolErr != nil {
		t.Fatalf("kb_read: %v", toolErr)
	}
	if read.(map[string]any)["truncated"] != false || !strings.Contains(read.(map[string]any)["content"].(string), "refresh token") {
		t.Fatalf("kb_read = %v", read)
	}

	// Default kb_read of a large file returns the full content so
	// limitToolResult spills the complete JSON. This in-process test env has
	// no Node broker, so the spill is the isolated Hub-local fallback;
	// production relays to the executing Node's local tmp.
	var big strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&big, "line-%03d with enough content to exceed the inline limit\n", i)
	}
	if _, toolErr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "big.md", "content": big.String(),
	}); toolErr != nil {
		t.Fatalf("kb_write big: %v", toolErr)
	}
	bigRead, toolErr := env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "big.md",
	})
	if toolErr != nil {
		t.Fatalf("kb_read big: %v", toolErr)
	}
	bigMap := bigRead.(map[string]any)
	if bigMap["truncated"] != true || bigMap["file"] != "output.txt" || bigMap["tmpDir"] == "" {
		t.Fatalf("big default read should spill full result metadata: %v", bigMap)
	}
	if got := int(bigMap["lines"].(float64)); got != 300 {
		t.Fatalf("big default read envelope lines = %d, want 300 real content lines", got)
	}
	if _, hasContent := bigMap["content"]; hasContent {
		t.Fatalf("spilled kb_read must not include inline content: %v", bigMap)
	}
	if _, hasNext := bigMap["nextOffset"]; hasNext {
		t.Fatalf("default full-content spill must not claim nextOffset: %v", bigMap)
	}
	bigRaw, rerr := os.ReadFile(filepath.Join(bigMap["tmpDir"].(string), "output.txt"))
	if rerr != nil {
		t.Fatalf("read spilled kb_read output: %v", rerr)
	}
	if !strings.Contains(string(bigRaw), "line-299 ") || !strings.Contains(string(bigRaw), "line-000 ") {
		t.Fatalf("spilled kb_read JSON does not contain the full 300-line file: %d bytes", len(bigRaw))
	}
	if int(bigMap["bytes"].(float64)) != len(bigRaw) {
		t.Fatalf("kb_read envelope bytes = %v, want full JSON length %d", bigMap["bytes"], len(bigRaw))
	}
	if preview, _ := bigMap["preview"].(string); preview == "" || len(preview) > maxPreviewBytes {
		t.Fatalf("kb_read preview length = %d, want 1..%d", len(preview), maxPreviewBytes)
	}

	// Explicit pagination: a bounded inline window + nextOffset even though
	// the file is large; no tmp spill and a window that fits returns directly.
	pageBig, toolErr := env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "big.md", "offsetLines": 0, "maxLines": 5,
	})
	if toolErr != nil {
		t.Fatalf("kb_read explicit window: %v", toolErr)
	}
	pageMap := pageBig.(map[string]any)
	if _, hasTmp := pageMap["tmpDir"]; hasTmp {
		t.Fatalf("explicit kb_read window must stay inline: %v", pageMap)
	}
	if pageMap["truncated"] != true || int(pageMap["nextOffset"].(float64)) != 5 {
		t.Fatalf("explicit kb_read window metadata = %v, want truncated nextOffset=5", pageMap)
	}
	pageContent, _ := pageMap["content"].(string)
	if lines := strings.Split(pageContent, "\n"); len(lines) != 5 || !strings.HasPrefix(lines[0], "line-000 ") {
		t.Fatalf("explicit kb_read window content = %q", pageContent)
	}
	if raw, _ := json.Marshal(pageMap); len(raw) > maxInlineBytes {
		t.Fatalf("explicit kb_read window envelope = %d bytes, want <= %d", len(raw), maxInlineBytes)
	}

	// kb_context assembles searched fragments with a budget.
	kbctx, toolErr := env.callTool(leaderID, "kb_context", map[string]any{
		"projectId": projectID, "query": "refresh",
	})
	if toolErr != nil {
		t.Fatalf("kb_context: %v", toolErr)
	}
	if !strings.Contains(kbctx.(map[string]any)["context"].(string), "decisions/auth.md") {
		t.Fatalf("kb_context = %v", kbctx)
	}

	// M7 / CR-004: DB-backed memory was deleted (no tables, no tools).
	for _, removed := range []string{"memory_capture", "boss_memory_read", "boss_memory_add", "boss_memory_update"} {
		if _, toolErr := env.callTool(leaderID, removed, map[string]any{}); toolErr == nil || toolErr.Code != shared.CodeToolNotFound {
			t.Fatalf("%s must be removed, got %v", removed, toolErr)
		}
	}
	for _, spec := range env.app.ToolSpecs() {
		switch spec.Name {
		case "memory_capture", "boss_memory_read", "boss_memory_add", "boss_memory_update":
			t.Fatalf("removed memory tool %q still registered", spec.Name)
		}
	}

	// niuma cannot write knowledge (D3 §2.7).
	niuma := shared.Agent{
		ID: "ag_kb_niuma", Role: shared.RoleNiuma, Name: "牛马", LeaderID: leaderID,
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}
	if err := env.store.CreateAgent(ctx, niuma, "{}"); err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if _, toolErr := env.callTool(niuma.ID, "kb_write", map[string]any{
		"projectId": projectID, "path": "n.md", "content": "x",
	}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma kb_write: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// kb_delete removes the file and read returns NOT_FOUND.
	if _, toolErr := env.callTool(leaderID, "kb_delete", map[string]any{
		"projectId": projectID, "path": "decisions/auth.md",
	}); toolErr != nil {
		t.Fatalf("kb_delete: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "decisions/auth.md",
	}); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("kb_read deleted: want NOT_FOUND, got %v", toolErr)
	}
}

func TestMeetingFlow(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoomID := env.createLeader("周")
	otherLeaderID, _, otherRoomID := env.createLeader("李")
	secID, bossRoom := env.seedCoS()
	ctx := context.Background()

	requested, toolErr := env.callTool(leaderID, "meeting_request", map[string]any{
		"title": "设计评审", "agenda": "1) 方案 2) 排期", "participantIds": []string{otherLeaderID},
	})
	if toolErr != nil {
		t.Fatalf("meeting_request: %v", toolErr)
	}
	requestedMap := requested.(map[string]any)
	meetingID := requestedMap["meetingId"].(string)
	if requestedMap["status"] != shared.MeetingRequested {
		t.Fatalf("meeting_request result = %v", requestedMap)
	}

	// request → card in the leader room + requested meeting row; NO room is
	// created, no site changes, no todo (CR-004).
	meeting, err := env.app.GetMeetingDetail(ctx, meetingID)
	if err != nil {
		t.Fatalf("meeting detail: %v", err)
	}
	if meeting.Status != shared.MeetingRequested || meeting.RoomID != "" {
		t.Fatalf("requested meeting = %+v", meeting)
	}
	if len(meeting.Participants) != 4 { // boss + cos + requester + invitee
		t.Fatalf("meeting participants = %+v", meeting.Participants)
	}
	page, err := env.app.ListMessagesPage(ctx, leaderRoomID, "", 0, 50)
	if err != nil {
		t.Fatalf("leader messages: %v", err)
	}
	var requestCard shared.Message
	for _, m := range page.Messages {
		if m.Kind == shared.MessageMeetingRequest && m.Card != nil && m.Card.MeetingID == meetingID {
			requestCard = m
		}
	}
	if requestCard.ID == "" || requestCard.Card.Status != shared.CardPending || requestCard.Card.Title != "设计评审" {
		t.Fatalf("meeting_request card = %+v", requestCard)
	}
	if len(requestCard.Card.ParticipantIDs) != 2 || requestCard.Card.ParticipantIDs[0] != leaderID || requestCard.Card.ParticipantIDs[1] != otherLeaderID {
		t.Fatalf("meeting_request card participantIds = %+v", requestCard.Card.ParticipantIDs)
	}
	if site, _ := env.app.CurrentSite(ctx, leaderID); site.CurrentRoomID != leaderRoomID {
		t.Fatalf("meeting_request changed leader site to %s", site.CurrentRoomID)
	}
	cards := env.pendingCards(leaderID)
	if len(cards) != 1 || cards[0].Kind != shared.CardMeetingRequest || cards[0].MeetingID != meetingID || cards[0].Status != shared.CardPending {
		t.Fatalf("meeting pending cards = %+v", cards)
	}

	// CR-004: a second meeting request is allowed while the first is pending.
	second, toolErr := env.callTool(leaderID, "meeting_request", map[string]any{"title": "第二个会议"})
	if toolErr != nil {
		t.Fatalf("second meeting_request: %v", toolErr)
	}
	secondID := second.(map[string]any)["meetingId"].(string)
	if secondID == meetingID {
		t.Fatalf("second meeting_request reused meeting id %s", meetingID)
	}

	// Only boss/cos can close a meeting: a leader's meeting_close tool is
	// rejected (boss HTTP / cos MCP own the state machine).
	if _, toolErr := env.callTool(leaderID, "meeting_close", map[string]any{"meetingId": secondID}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader meeting_close: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// Boss confirms: room created + all participants enter + card confirmed.
	confirmed, err := env.app.ConfirmMeeting(ctx, shared.BossMemberID, meetingID)
	if err != nil {
		t.Fatalf("confirm meeting: %v", err)
	}
	roomID := confirmed["roomId"].(string)
	if confirmed["status"] != shared.MeetingOpen || confirmed["entered"] != true || roomID == "" {
		t.Fatalf("confirm result = %v", confirmed)
	}
	detail, err := env.app.GetRoom(ctx, roomID)
	if err != nil {
		t.Fatalf("meeting room detail: %v", err)
	}
	if detail.Room.Kind != shared.RoomMeeting || detail.Meeting == nil || detail.Meeting.ID != meetingID {
		t.Fatalf("meeting room detail = %+v", detail)
	}
	page, _ = env.app.ListMessagesPage(ctx, leaderRoomID, "", 0, 50)
	for _, m := range page.Messages {
		if m.ID == requestCard.ID && (m.Card == nil || m.Card.Status != shared.CardConfirmed) {
			t.Fatalf("meeting_request card after confirm = %+v", m.Card)
		}
	}
	for _, principal := range []string{leaderID, otherLeaderID} {
		site, serr := env.app.CurrentSite(ctx, principal)
		if serr != nil || site.CurrentRoomID != roomID {
			t.Fatalf("site of %s after confirm = %+v err=%v, want %s", principal, site, serr, roomID)
		}
	}
	if _, has, gerr := env.store.GetSite(ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("boss site row after confirm: has=%v err=%v, want none", has, gerr)
	}
	if site, serr := env.app.CurrentSite(ctx, secID); serr != nil || site.CurrentRoomID != bossRoom {
		t.Fatalf("cos site after confirm = %+v err=%v, want CoS Chat %s", site, serr, bossRoom)
	}

	// Confirm is idempotent: same roomId, no second room.
	again, err := env.app.ConfirmMeeting(ctx, shared.BossMemberID, meetingID)
	if err != nil || again["roomId"] != roomID {
		t.Fatalf("idempotent confirm = %v err=%v", again, err)
	}

	// Boss closes the meeting room: meeting closed, room read-only, leaders
	// restored to their leader rooms (Boss has no site; CoS stays in CoS Chat).
	closed, err := env.app.CloseRoom(ctx, roomID)
	if err != nil || closed.Status != shared.RoomClosed {
		t.Fatalf("boss close meeting = %+v err=%v", closed, err)
	}
	meeting, found, err := env.store.GetMeeting(ctx, meetingID)
	if err != nil || !found || meeting.Status != shared.MeetingClosed {
		t.Fatalf("meeting after close = %+v found=%v err=%v", meeting, found, err)
	}
	if site, _ := env.app.CurrentSite(ctx, leaderID); site.CurrentRoomID != leaderRoomID {
		t.Fatalf("leader site after close = %s, want %s", site.CurrentRoomID, leaderRoomID)
	}
	if site, _ := env.app.CurrentSite(ctx, otherLeaderID); site.CurrentRoomID != otherRoomID {
		t.Fatalf("invitee site after close = %s, want %s", site.CurrentRoomID, otherRoomID)
	}
	if _, has, gerr := env.store.GetSite(ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, gerr)
	}
	if site, _ := env.app.CurrentSite(ctx, secID); site.CurrentRoomID != bossRoom {
		t.Fatalf("cos site after close = %s, want CoS Chat %s", site.CurrentRoomID, bossRoom)
	}

	// Cancelling an unconfirmed request: requested → cancelled, no room, card declined.
	cancelled, err := env.app.CloseMeeting(ctx, shared.BossMemberID, secondID)
	if err != nil || cancelled["status"] != shared.MeetingCancelled {
		t.Fatalf("cancel requested meeting = %v err=%v", cancelled, err)
	}
	m2, _, _ := env.store.GetMeeting(ctx, secondID)
	if m2.RoomID != "" || m2.Status != shared.MeetingCancelled {
		t.Fatalf("cancelled meeting = %+v", m2)
	}
	page, _ = env.app.ListMessagesPage(ctx, leaderRoomID, "", 0, 50)
	for _, m := range page.Messages {
		if m.Kind == shared.MessageMeetingRequest && m.Card != nil && m.Card.MeetingID == secondID {
			if m.Card.Status != shared.CardDeclined {
				t.Fatalf("cancelled meeting card = %+v, want declined", m.Card)
			}
		}
	}
	if cards := env.pendingCards(leaderID); len(cards) != 0 {
		t.Fatalf("pending cards after close/cancel = %+v", cards)
	}

	// Invalid participants are rejected with MEETING_PARTICIPANT_INVALID.
	if _, toolErr := env.callTool(leaderID, "meeting_request", map[string]any{
		"title": "坏邀请", "participantIds": []string{"ag_missing"},
	}); toolErr == nil || toolErr.Code != shared.CodeMeetingParticipantInvalid {
		t.Fatalf("invalid participant: want MEETING_PARTICIPANT_INVALID, got %v", toolErr)
	}

	// niuma cannot request meetings.
	niuma := shared.Agent{
		ID: "ag_meeting_niuma", Role: shared.RoleNiuma, Name: "牛马", LeaderID: leaderID,
		Status: shared.AgentIdle, Runtime: shared.RuntimeFake,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}
	if err := env.store.CreateAgent(ctx, niuma, "{}"); err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if _, toolErr := env.callTool(niuma.ID, "meeting_request", map[string]any{"title": "x"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma meeting_request: want TOOL_FORBIDDEN, got %v", toolErr)
	}
}

func TestToolResultOverflowPolicy(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, roomID := env.createLeader("周")
	longText := strings.Repeat("长消息内容 overflow test. ", 120) // > 1024 bytes
	if _, err := env.bossText(roomID, longText, ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	// Small tool results stay inline.
	who, toolErr := env.callTool(leaderID, "whoami", map[string]any{})
	if toolErr != nil {
		t.Fatalf("whoami: %v", toolErr)
	}
	if who.(map[string]any)["agentId"] != leaderID {
		t.Fatalf("whoami = %v", who)
	}
	// Large room_read results are materialized under the Hub-local tmp dir in
	// this in-process (no broker) unit-test fallback. Node-mode production
	// always relays to the executing Node's local tmp instead.
	page, toolErr := env.callTool(leaderID, "room_read", map[string]any{"roomId": roomID})
	if toolErr != nil {
		t.Fatalf("room_read: %v", toolErr)
	}
	pageMap := page.(map[string]any)
	if pageMap["truncated"] != true || pageMap["tmpDir"] == "" || pageMap["file"] != "output.txt" {
		t.Fatalf("overflow result = %v", pageMap)
	}
	outputFile := filepath.Join(pageMap["tmpDir"].(string), "output.txt")
	raw, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatalf("read tmp output: %v", err)
	}
	if !strings.Contains(string(raw), "长消息内容") || !strings.Contains(string(raw), "messages") {
		t.Fatalf("tmp output missing payload: %d bytes", len(raw))
	}
	if pageMap["bytes"] == nil || pageMap["lines"] == nil || pageMap["hint"] == nil {
		t.Fatalf("overflow metadata = %v", pageMap)
	}
	// The envelope always carries an inline preview: agents on other nodes
	// cannot read the hub-local tmp file.
	preview, _ := pageMap["preview"].(string)
	if preview == "" || len(preview) > maxPreviewBytes {
		t.Fatalf("preview bytes = %d, want 1..%d", len(preview), maxPreviewBytes)
	}
	if !strings.Contains(preview, "长消息内容") {
		t.Fatalf("preview missing payload head: %q", preview)
	}
	if hint, _ := pageMap["hint"].(string); strings.Contains(hint, "Hub 本机") || strings.Contains(hint, "远端节点不可读") {
		t.Fatalf("fallback hint still claims the old unreadable contract: %q", hint)
	}
}
