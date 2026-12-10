package app

import (
	"context"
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
			{"kind": "text", "text": "我先说结论"},
			{"kind": "text", "text": "分支已就绪"},
			{"kind": "approval_request", "text": "想改部署配置", "data": map[string]any{
				"action": "修改工作区外文件", "summary": "改部署配置", "risk": "影响线上",
				"options": []string{"允许", "拒绝"},
			}},
		},
		"clientRequestId": "batch-1",
	}
	data, toolErr := env.callTool(agentID, "room_say", args)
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

	todos := env.pendingTodos(agentID)
	if len(todos) != 1 || todos[0].Kind != shared.TodoApproval || todos[0].RefID != cardID {
		t.Fatalf("todos = %+v, want one approval todo for the card", todos)
	}

	// Replay returns the exact same batch and does not duplicate rows.
	replay, toolErr := env.callTool(agentID, "room_say", args)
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

func TestRoomSayBatchRollsBackOnTodoExists(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	// First approval card opens the single pending todo.
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "approval_request", "text": "第一次审批", "data": map[string]any{"action": "a1"}},
		},
	}); toolErr != nil {
		t.Fatalf("first approval: %v", toolErr)
	}

	// A second batch that would create another todo must fail atomically: the
	// text message before the card must NOT be persisted either (D3 §2.5).
	_, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "text": "这条不应该落库"},
			{"kind": "approval_request", "text": "第二次审批", "data": map[string]any{"action": "a2"}},
		},
		"clientRequestId": "batch-doomed",
	})
	if toolErr == nil || toolErr.Code != shared.CodeTodoExists {
		t.Fatalf("want TODO_EXISTS, got %v", toolErr)
	}
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 50)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(page.Messages) != 1 {
		t.Fatalf("messages after rolled-back batch = %d, want 1", len(page.Messages))
	}
	// The replay of the failed batch is not considered applied either.
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "text": "这条不应该落库"},
			{"kind": "approval_request", "text": "第二次审批", "data": map[string]any{"action": "a2"}},
		},
		"clientRequestId": "batch-doomed",
	}); toolErr == nil || toolErr.Code != shared.CodeTodoExists {
		t.Fatalf("replay of failed batch: want TODO_EXISTS, got %v", toolErr)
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
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "reply"}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("want NOT_CAUGHT_UP before delivery, got %v", toolErr)
	}

	sends := env.waitSends(agentID, 1)
	if len(sends) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(sends))
	}
	env.waitCaughtUp(agentID, roomID)

	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "reply"}},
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
			"messages": []map[string]any{{"kind": kind, "text": "x",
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
			{"kind": "approval_request", "text": "审批", "data": map[string]any{"action": "a"}},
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
	if todos := env.pendingTodos(agentID); len(todos) != 0 {
		t.Fatalf("pending todos after decision = %+v", todos)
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
	reqData, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "登录改造", "acceptance": "能登录",
	})
	if toolErr != nil {
		t.Fatalf("requirement_create: %v", toolErr)
	}
	requirementID := reqData.(map[string]any)["id"].(string)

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
		"requirementId": requirementID, "summary": "x",
	}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma acceptance_submit: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	accData, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": requirementID,
		"branch":        "feat/login",
		"summary":       "完成登录改造",
		"howVerified":   "go test ./...",
		"evidence":      []string{"commit:abc"},
	})
	if toolErr != nil {
		t.Fatalf("acceptance_submit: %v", toolErr)
	}
	acc := accData.(map[string]any)
	roomID := acc["roomId"].(string)
	cardID := acc["messageId"].(string)

	room, found, err := env.store.GetRoom(ctx, roomID)
	if err != nil || !found {
		t.Fatalf("acceptance room not found: %v", err)
	}
	if room.Kind != shared.RoomAcceptance || room.RequirementID != requirementID {
		t.Fatalf("acceptance room = %+v", room)
	}
	todos := env.pendingTodos(leaderID)
	if len(todos) != 1 || todos[0].Kind != shared.TodoAcceptance || todos[0].RefID != cardID {
		t.Fatalf("acceptance todos = %+v", todos)
	}

	// A second acceptance submit is blocked by the pending todo.
	if _, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": requirementID, "summary": "again",
	}); toolErr == nil || toolErr.Code != shared.CodeTodoExists {
		t.Fatalf("second acceptance_submit: want TODO_EXISTS, got %v", toolErr)
	}

	// Boss accepts: requirement accepted, room closed, memory written.
	if _, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + cardID + `","decision":"approved","note":"通过"}`),
	}); err != nil {
		t.Fatalf("accept decision: %v", err)
	}
	req, found, err := env.store.GetRequirement(ctx, requirementID)
	if err != nil || !found {
		t.Fatalf("requirement: %v", err)
	}
	if req.Status != shared.RequirementAccepted || req.ClosedAt == "" {
		t.Fatalf("requirement after accept = %+v", req)
	}
	room, _, _ = env.store.GetRoom(ctx, roomID)
	if room.Status != shared.RoomClosed {
		t.Fatalf("acceptance room status = %v", room.Status)
	}
	if todos := env.pendingTodos(leaderID); len(todos) != 0 {
		t.Fatalf("todos after accept = %+v", todos)
	}
	// Rejected path: resubmission reopens the requirement.
	req2, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "第二个需求",
	})
	if toolErr != nil {
		t.Fatalf("second requirement: %v", toolErr)
	}
	req2ID := req2.(map[string]any)["id"].(string)
	acc2, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": req2ID, "summary": "第二轮验收",
	})
	if toolErr != nil {
		t.Fatalf("second acceptance: %v", toolErr)
	}
	acc2Map := acc2.(map[string]any)
	if _, err := env.app.BossSendMessage(ctx, acc2Map["roomId"].(string), shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + acc2Map["messageId"].(string) + `","decision":"rejected"}`),
	}); err != nil {
		t.Fatalf("reject decision: %v", err)
	}
	req2Read, found, err := env.store.GetRequirement(ctx, req2ID)
	if err != nil || !found {
		t.Fatalf("requirement2: %v", err)
	}
	if req2Read.Status != shared.RequirementOpen {
		t.Fatalf("requirement2 status after reject = %v, want open (rework)", req2Read.Status)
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

	req, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "需求1", "goal": "g",
	})
	if toolErr != nil {
		t.Fatalf("requirement_create: %v", toolErr)
	}
	requirementID := req.(map[string]any)["id"].(string)
	reqUpdated, toolErr := env.callTool(leaderID, "requirement_update", map[string]any{
		"requirementId": requirementID, "title": "需求1改", "status": shared.RequirementDraft,
	})
	if toolErr != nil {
		t.Fatalf("requirement_update: %v", toolErr)
	}
	if reqUpdated.(map[string]any)["title"] != "需求1改" {
		t.Fatalf("requirement_update = %v", reqUpdated)
	}

	task, toolErr := env.callTool(leaderID, "task_create", map[string]any{
		"requirementId": requirementID, "title": "任务1", "branch": "feat/x",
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
	list, toolErr := env.callTool(leaderID, "task_list", map[string]any{"requirementId": requirementID})
	if toolErr != nil || len(list.(map[string]any)["tasks"].([]any)) != 1 {
		t.Fatalf("task_list = %v err=%v", list, toolErr)
	}

	// niuma cannot create projects/requirements/tasks.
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
			{"kind": "approval_request", "text": "审批", "data": map[string]any{"action": "a"}},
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

	// The decision + notice are coalesced into one envelope that includes the
	// pending notice marker and marks it delivered.
	sends := env.waitSends(agentID, 1)
	if len(sends) == 0 || !strings.Contains(sends[len(sends)-1].text, "pending_notices") {
		t.Fatalf("delivery envelope = %+v, want merged notice", sends)
	}

	var notice map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list, toolErr := env.callTool(agentID, "notice_list", map[string]any{})
		if toolErr != nil {
			t.Fatalf("notice_list: %v", toolErr)
		}
		notices := list.(map[string]any)["notices"].([]any)
		if len(notices) != 1 {
			t.Fatalf("notices = %v", notices)
		}
		notice = notices[0].(map[string]any)
		if notice["status"] == shared.NoticeDelivered {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if notice["kind"] != "approval.resolved" || notice["status"] != shared.NoticeDelivered {
		t.Fatalf("notice = %v", notice)
	}
	read, toolErr := env.callTool(agentID, "notice_read", map[string]any{"noticeId": notice["id"]})
	if toolErr != nil {
		t.Fatalf("notice_read: %v", toolErr)
	}
	if read.(map[string]any)["id"] != notice["id"] {
		t.Fatalf("notice_read = %v", read)
	}
	if _, toolErr := env.callTool(agentID, "notice_read", map[string]any{"noticeId": "not_missing"}); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("notice_read missing: want NOT_FOUND, got %v", toolErr)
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

func TestNoticeCardCreatesNoTodo(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	data, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "notice", "text": "知会：我先去跑测试", "data": map[string]any{"topic": "progress"}},
		},
	})
	if toolErr != nil {
		t.Fatalf("notice card: %v", toolErr)
	}
	msg := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	if msg["kind"] != shared.MessageNotice {
		t.Fatalf("message kind = %v", msg["kind"])
	}
	if todos := env.pendingTodos(agentID); len(todos) != 0 {
		t.Fatalf("notice must not create a todo, got %+v", todos)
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
			{"kind": "text", "text": "线程第一条"},
			{"kind": "text", "text": "线程第二条"},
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
		if int(msg["seq"].(float64)) != i+1 {
			t.Fatalf("thread seq[%d] = %v", i, msg["seq"])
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
	if len(page.Messages) != 2 || page.Messages[0].Text != "线程第一条" {
		t.Fatalf("thread page = %+v", page.Messages)
	}
	roomPage, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil || len(roomPage.Messages) != 1 {
		t.Fatalf("room page = %+v err=%v", roomPage.Messages, err)
	}

	read, toolErr := env.callTool(agentID, "room_read", map[string]any{
		"roomId": roomID, "threadRootId": root.ID,
	})
	if toolErr != nil {
		t.Fatalf("room_read thread: %v", toolErr)
	}
	if got := len(read.(map[string]any)["messages"].([]any)); got != 2 {
		t.Fatalf("room_read thread messages = %d, want 2", got)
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
	req, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": project.(map[string]any)["id"], "title": "需求",
	})
	if toolErr != nil {
		t.Fatalf("requirement_create: %v", toolErr)
	}
	acc, toolErr := env.callTool(leaderID, "acceptance_submit", map[string]any{
		"requirementId": req.(map[string]any)["id"], "summary": "做完了",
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

func TestTodosStatusAllFilter(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "approval_request", "text": "审批", "data": map[string]any{"action": "a"}},
		},
	}); toolErr != nil {
		t.Fatalf("approval card: %v", toolErr)
	}
	pending, err := env.app.ListTodos(context.Background(), shared.TodoPending, "")
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending todos = %+v err=%v", pending, err)
	}
	all, err := env.app.ListTodos(context.Background(), "", "")
	if err != nil || len(all) != 1 {
		t.Fatalf("all todos = %+v err=%v", all, err)
	}
	msg, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	if _, err := env.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
		Kind: shared.MessageDecision,
		Data: []byte(`{"refMessageId":"` + msg.Messages[0].ID + `","decision":"approved"}`),
	}); err != nil {
		t.Fatalf("decision: %v", err)
	}
	if pending, _ := env.app.ListTodos(context.Background(), shared.TodoPending, ""); len(pending) != 0 {
		t.Fatalf("pending after decision = %+v", pending)
	}
	all, err = env.app.ListTodos(context.Background(), "", "")
	if err != nil || len(all) != 1 || all[0].Status != shared.TodoDone {
		t.Fatalf("all todos after decision = %+v err=%v", all, err)
	}
	done, err := env.app.ListTodos(context.Background(), shared.TodoDone, "")
	if err != nil || len(done) != 1 {
		t.Fatalf("done todos = %+v err=%v", done, err)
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
			"messages":        []map[string]any{{"kind": "text", "text": "hello"}},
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
	req, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "白板需求",
	})
	if toolErr != nil {
		t.Fatalf("requirement_create: %v", toolErr)
	}
	requirementID := req.(map[string]any)["id"].(string)

	// Pages + blocks.
	if _, toolErr := env.callTool(leaderID, "page_create", map[string]any{
		"requirementId": requirementID, "title": "设计", "pageId": "design",
	}); toolErr != nil {
		t.Fatalf("page_create: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "page_create", map[string]any{
		"requirementId": requirementID, "title": "引用页", "pageId": "refs",
	}); toolErr != nil {
		t.Fatalf("page_create refs: %v", toolErr)
	}
	first, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"requirementId": requirementID, "pageId": "design", "text": "第一块",
	})
	if toolErr != nil {
		t.Fatalf("block_insert: %v", toolErr)
	}
	firstID := first.(map[string]any)["block"].(map[string]any)["id"].(string)
	second, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"requirementId": requirementID, "pageId": "design", "afterBlockId": firstID, "text": "第二块",
	})
	if toolErr != nil {
		t.Fatalf("block_insert after: %v", toolErr)
	}
	secondID := second.(map[string]any)["block"].(map[string]any)["id"].(string)

	board, toolErr := env.callTool(leaderID, "board_read", map[string]any{"requirementId": requirementID})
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
	if design["path"] != "boards/"+requirementID+"/design.md" {
		t.Fatalf("page path = %v", design["path"])
	}
	// Markdown is the truth source.
	mdPath := filepath.Join(env.dir, "boards", requirementID, "design.md")
	raw, err := os.ReadFile(mdPath)
	if err != nil || !strings.Contains(string(raw), "^"+firstID) {
		t.Fatalf("board markdown = %q err=%v", string(raw), err)
	}

	// Cross-page reference blocks deletion of the target block.
	refBlock, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"requirementId": requirementID, "pageId": "refs", "text": "参见 ((design#" + secondID + "))",
	})
	if toolErr != nil {
		t.Fatalf("ref block: %v", toolErr)
	}
	refBlockID := refBlock.(map[string]any)["block"].(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(leaderID, "block_delete", map[string]any{
		"requirementId": requirementID, "pageId": "design", "blockId": secondID,
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("delete referenced block: want CONFLICT, got %v", toolErr)
	}
	// Dangling reference shows up as a warning after the reference removal.
	if _, toolErr := env.callTool(leaderID, "block_patch", map[string]any{
		"requirementId": requirementID, "pageId": "refs", "blockId": refBlockID, "text": "no refs now",
	}); toolErr != nil {
		t.Fatalf("block_patch: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "block_delete", map[string]any{
		"requirementId": requirementID, "pageId": "design", "blockId": secondID,
	}); toolErr != nil {
		t.Fatalf("delete unreferenced block: %v", toolErr)
	}

	// Block move within and across pages keeps the id stable.
	moved, toolErr := env.callTool(leaderID, "block_move", map[string]any{
		"requirementId": requirementID, "pageId": "design", "blockId": firstID,
		"targetPageId": "refs",
	})
	if toolErr != nil {
		t.Fatalf("block_move: %v", toolErr)
	}
	if moved.(map[string]any)["pageId"] != "refs" {
		t.Fatalf("moved = %v", moved)
	}
	board, _ = env.callTool(leaderID, "board_read", map[string]any{"requirementId": requirementID})
	if got := len(board.(map[string]any)["pages"].([]any)); got != 3 {
		t.Fatalf("pages after move = %d", got)
	}

	// page_delete refuses to orphan a referenced page.
	if _, toolErr := env.callTool(leaderID, "page_create", map[string]any{
		"requirementId": requirementID, "title": "Empty", "pageId": "empty",
	}); toolErr != nil {
		t.Fatalf("page_create empty: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "page_delete", map[string]any{
		"requirementId": requirementID, "pageId": "empty",
	}); toolErr != nil {
		t.Fatalf("page_delete: %v", toolErr)
	}

	// Closed requirements make the board read-only.
	if err := env.store.SetRequirementStatus(ctx, requirementID, shared.RequirementAccepted, nowString(), nowString()); err != nil {
		t.Fatalf("close requirement: %v", err)
	}
	if _, toolErr := env.callTool(leaderID, "block_insert", map[string]any{
		"requirementId": requirementID, "pageId": "design", "text": "closed",
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("write to closed requirement board: want CONFLICT, got %v", toolErr)
	}
	board, toolErr = env.callTool(leaderID, "board_read", map[string]any{"requirementId": requirementID})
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
	if _, toolErr := env.callTool(niuma.ID, "board_read", map[string]any{"requirementId": requirementID}); toolErr != nil {
		t.Fatalf("niuma board_read: %v", toolErr)
	}
	otherID, _, _ := env.createLeader("别人")
	if _, toolErr := env.callTool(otherID, "board_read", map[string]any{"requirementId": requirementID}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("foreign leader board_read: want FORBIDDEN, got %v", toolErr)
	}
}

func TestKnowledgeAndMemoryTools(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "kbproj"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)

	// kb_write + kb_index + FTS search.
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

	// Large output materializes under the agent cwd tmp dir (D3 §2.2).
	var big strings.Builder
	for i := 0; i < 300; i++ {
		big.WriteString("line with enough content to exceed the inline limit\n")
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
	if bigMap["truncated"] != true || bigMap["tmpDir"] == "" {
		t.Fatalf("big read = %v", bigMap)
	}
	tmpFile := filepath.Join(bigMap["tmpDir"].(string), "output.txt")
	if raw, err := os.ReadFile(tmpFile); err != nil || len(raw) < 1000 {
		t.Fatalf("materialized output = %d bytes err=%v", len(raw), err)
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

	// memory_capture writes a memory file.
	mem, toolErr := env.callTool(leaderID, "memory_capture", map[string]any{
		"projectId": projectID, "text": "boss 偏好小步提交", "category": "preference",
	})
	if toolErr != nil {
		t.Fatalf("memory_capture: %v", toolErr)
	}
	memPath := mem.(map[string]any)["path"].(string)
	if !strings.HasPrefix(memPath, "memory/preference/") {
		t.Fatalf("memory path = %s", memPath)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "projects", projectID, "knowledge", memPath)); err != nil {
		t.Fatalf("memory file: %v", err)
	}

	// boss memories: add/read/update.
	added, toolErr := env.callTool(leaderID, "boss_memory_add", map[string]any{
		"projectId": projectID, "text": "boss 喜欢短回复", "category": "style", "importance": 7,
	})
	if toolErr != nil {
		t.Fatalf("boss_memory_add: %v", toolErr)
	}
	memoryID := added.(map[string]any)["id"].(string)
	memRead, toolErr := env.callTool(leaderID, "boss_memory_read", map[string]any{
		"projectId": projectID, "status": "active",
	})
	if toolErr != nil || len(memRead.(map[string]any)["memories"].([]any)) != 1 {
		t.Fatalf("boss_memory_read = %v err=%v", memRead, toolErr)
	}
	updated, toolErr := env.callTool(leaderID, "boss_memory_update", map[string]any{
		"memoryId": memoryID, "text": "boss 喜欢一句话回复", "importance": 9,
	})
	if toolErr != nil {
		t.Fatalf("boss_memory_update: %v", toolErr)
	}
	if updated.(map[string]any)["importance"].(float64) != 9 {
		t.Fatalf("updated memory = %v", updated)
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

func TestContainerAsyncStateMachine(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "containers"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)

	// image_build is async: returns immediately, then becomes ready.
	build, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "app:dev", "clientRequestId": "build-1",
	})
	if toolErr != nil {
		t.Fatalf("image_build: %v", toolErr)
	}
	imageID := build.(map[string]any)["imageId"].(string)
	if build.(map[string]any)["status"] != shared.ImageBuilding {
		t.Fatalf("build = %v", build)
	}
	// Idempotent replay returns the same image id.
	replay, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "app:dev", "clientRequestId": "build-1",
	})
	if toolErr != nil || replay.(map[string]any)["imageId"] != imageID {
		t.Fatalf("image_build replay = %v err=%v", replay, toolErr)
	}
	waitImageStatus(t, env, projectID, imageID, shared.ImageReady)
	images, toolErr := env.callTool(leaderID, "image_list", map[string]any{"projectId": projectID})
	if toolErr != nil || len(images.(map[string]any)["images"].([]any)) != 1 {
		t.Fatalf("image_list = %v err=%v", images, toolErr)
	}
	if env.docker.BuildCount() != 1 {
		t.Fatalf("docker builds = %d, want 1", env.docker.BuildCount())
	}

	// Created → started → exec → logs → stopped → removed.
	ctr, toolErr := env.callTool(leaderID, "container_create", map[string]any{
		"projectId": projectID, "imageId": imageID, "mode": "mount", "name": "demo",
	})
	if toolErr != nil {
		t.Fatalf("container_create: %v", toolErr)
	}
	containerID := ctr.(map[string]any)["id"].(string)
	if ctr.(map[string]any)["status"] != shared.ContainerCreated {
		t.Fatalf("container = %v", ctr)
	}
	started, toolErr := env.callTool(leaderID, "container_start", map[string]any{"containerId": containerID})
	if toolErr != nil || started.(map[string]any)["status"] != shared.ContainerRunning {
		t.Fatalf("container_start = %v err=%v", started, toolErr)
	}

	// Exec async: returns running, then succeeded with output.
	execData, toolErr := env.callTool(leaderID, "container_exec", map[string]any{
		"containerId": containerID, "command": "go test ./...", "clientRequestId": "exec-1",
	})
	if toolErr != nil {
		t.Fatalf("container_exec: %v", toolErr)
	}
	execID := execData.(map[string]any)["execId"].(string)
	waitExecStatus(t, env, containerID, execID, shared.ExecSucceeded)
	logs, toolErr := env.callTool(leaderID, "container_logs", map[string]any{
		"containerId": containerID, "execId": execID,
	})
	if toolErr != nil {
		t.Fatalf("container_logs: %v", toolErr)
	}
	logsMap := logs.(map[string]any)
	lines := logsMap["lines"].([]any)
	if len(lines) == 0 || !strings.Contains(lines[0].(string), "go test") {
		t.Fatalf("exec logs = %v", logsMap)
	}
	if logsMap["exitCode"].(float64) != 0 {
		t.Fatalf("exec exitCode = %v", logsMap["exitCode"])
	}

	// Container logs without execId come from the docker runner.
	ctrLogs, toolErr := env.callTool(leaderID, "container_logs", map[string]any{
		"containerId": containerID, "tail": 1,
	})
	if toolErr != nil || len(ctrLogs.(map[string]any)["lines"].([]any)) != 1 {
		t.Fatalf("container logs = %v err=%v", ctrLogs, toolErr)
	}

	stopped, toolErr := env.callTool(leaderID, "container_stop", map[string]any{"containerId": containerID})
	if toolErr != nil || stopped.(map[string]any)["status"] != shared.ContainerStopped {
		t.Fatalf("container_stop = %v err=%v", stopped, toolErr)
	}
	removed, toolErr := env.callTool(leaderID, "container_remove", map[string]any{"containerId": containerID})
	if toolErr != nil || removed.(map[string]any)["status"] != shared.ContainerRemoved {
		t.Fatalf("container_remove = %v err=%v", removed, toolErr)
	}
	// Exec on a stopped container is a conflict.
	if _, toolErr := env.callTool(leaderID, "container_exec", map[string]any{
		"containerId": containerID, "command": "true",
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("exec stopped container: want CONFLICT, got %v", toolErr)
	}

	// Failed builds flip the image to failed.
	failedBuild, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "broken:fail",
	})
	if toolErr != nil {
		t.Fatalf("failed image_build: %v", toolErr)
	}
	failedID := failedBuild.(map[string]any)["imageId"].(string)
	waitImageStatus(t, env, projectID, failedID, shared.ImageFailed)
	// container_create on a failed image is a conflict.
	if _, toolErr := env.callTool(leaderID, "container_create", map[string]any{
		"projectId": projectID, "imageId": failedID,
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("create from failed image: want CONFLICT, got %v", toolErr)
	}
}

func TestContainerUnavailableWithoutDocker(t *testing.T) {
	env := newAppEnv(t)
	env.app.docker = nil
	leaderID, _, _ := env.createLeader("周")
	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "nodocker"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "x:y",
	}); toolErr == nil || toolErr.Code != shared.CodeContainerUnavailable {
		t.Fatalf("image_build without docker: want CONTAINER_UNAVAILABLE, got %v", toolErr)
	}
}

func waitImageStatus(t *testing.T, env *appEnv, projectID, imageID, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		image, found, err := env.store.GetImage(context.Background(), imageID)
		if err == nil && found && image.Status == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	image, found, err := env.store.GetImage(context.Background(), imageID)
	t.Fatalf("image %s status = %+v found=%v err=%v, want %s", imageID, image, found, err, want)
}

func waitExecStatus(t *testing.T, env *appEnv, containerID, execID, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		exec, found, err := env.store.GetContainerExec(context.Background(), execID)
		if err == nil && found && exec.Status == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	exec, found, err := env.store.GetContainerExec(context.Background(), execID)
	t.Fatalf("exec %s status = %+v found=%v err=%v, want %s", execID, exec, found, err, want)
}

func TestMeetingFlow(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	requested, toolErr := env.callTool(leaderID, "meeting_request", map[string]any{"title": "设计评审"})
	if toolErr != nil {
		t.Fatalf("meeting_request: %v", toolErr)
	}
	requestedMap := requested.(map[string]any)
	meetingID := requestedMap["meetingId"].(string)
	roomID := requestedMap["roomId"].(string)
	todos := env.pendingTodos(leaderID)
	if len(todos) != 1 || todos[0].Kind != shared.TodoMeeting || todos[0].RefID != roomID {
		t.Fatalf("meeting todos = %+v", todos)
	}
	detail, err := env.app.GetRoom(ctx, roomID)
	if err != nil {
		t.Fatalf("room detail: %v", err)
	}
	if detail.Room.Kind != shared.RoomMeeting || detail.Meeting == nil || detail.Meeting.ID != meetingID {
		t.Fatalf("meeting room detail = %+v", detail)
	}
	// One pending todo at a time.
	if _, toolErr := env.callTool(leaderID, "meeting_request", map[string]any{"title": "第二个会议"}); toolErr == nil || toolErr.Code != shared.CodeTodoExists {
		t.Fatalf("second meeting_request: want TODO_EXISTS, got %v", toolErr)
	}
	// Boss closes the meeting room: room + meeting + todo all resolve.
	closed, err := env.app.CloseRoom(ctx, roomID)
	if err != nil || closed.Status != shared.RoomClosed {
		t.Fatalf("boss close meeting = %+v err=%v", closed, err)
	}
	if todos := env.pendingTodos(leaderID); len(todos) != 0 {
		t.Fatalf("pending todos after close = %+v", todos)
	}
	meeting, found, err := env.store.GetMeeting(ctx, meetingID)
	if err != nil || !found || meeting.Status != shared.MeetingClosed {
		t.Fatalf("meeting after close = %+v found=%v err=%v", meeting, found, err)
	}
	done, err := env.app.ListTodos(ctx, shared.TodoDone, leaderID)
	if err != nil || len(done) != 1 {
		t.Fatalf("done todos = %+v err=%v", done, err)
	}

	// The leader can close a meeting itself via the MCP tool.
	again, toolErr := env.callTool(leaderID, "meeting_request", map[string]any{"title": "第二个会议"})
	if toolErr != nil {
		t.Fatalf("meeting_request again: %v", toolErr)
	}
	againMap := again.(map[string]any)
	if _, toolErr := env.callTool(leaderID, "meeting_close", map[string]any{"meetingId": againMap["meetingId"]}); toolErr != nil {
		t.Fatalf("meeting_close: %v", toolErr)
	}
	room, err := env.app.GetRoom(ctx, againMap["roomId"].(string))
	if err != nil || room.Room.Status != shared.RoomClosed {
		t.Fatalf("room after meeting_close = %+v err=%v", room.Room, err)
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
	// Large room_read results are materialized under the agent cwd tmp dir.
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
}
