package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
)

func TestHealthIsPublic(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodGet, "/api/v1/health", "", nil)
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("health status=%d body=%v", status, body)
	}
}

func TestMetaRequiresBossTokenAndReportsRuntimes(t *testing.T) {
	env := newTestEnv(t)
	_, agentToken, _ := env.createLeader("周", "dsh", "")

	if status, _ := env.do(http.MethodGet, "/api/v1/meta", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/meta", agentToken, nil); status != http.StatusForbidden {
		t.Fatalf("agent token: status = %d, want 403", status)
	}
	status, body := env.do(http.MethodGet, "/api/v1/meta", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss token: status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	if data["db_schema_version"].(float64) != float64(sqlite.LatestVersion) {
		t.Fatalf("db_schema_version = %v, want %d", data["db_schema_version"], sqlite.LatestVersion)
	}
	runtimes, ok := data["runtimes"].(map[string]any)
	if !ok || len(runtimes) != len(shared.Runtimes()) {
		t.Fatalf("runtimes = %v, want one entry per supported runtime", data["runtimes"])
	}
}

func TestCreateLeaderCreatesTokenAndDirectRoom(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "周", "runtime": "dsh", "model": "claude-haiku",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	agent := data["agent"].(map[string]any)
	if agent["role"] != shared.RoleLeader || agent["status"] != shared.AgentCreated {
		t.Fatalf("agent = %v", agent)
	}
	if token, _ := data["token"].(string); token == "" {
		t.Fatalf("token not returned")
	}
	roomID := data["roomId"].(string)

	status, body = env.do(http.MethodGet, "/api/v1/rooms/"+roomID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("room status = %d body=%v", status, body)
	}
	detail := body["data"].(map[string]any)
	room := detail["room"].(map[string]any)
	if room["kind"] != shared.RoomDirect {
		t.Fatalf("room kind = %v", room["kind"])
	}
	members := detail["members"].([]any)
	roles := map[string]bool{}
	for _, m := range members {
		roles[m.(map[string]any)["role"].(string)] = true
	}
	if !roles[shared.RoleBoss] || !roles[shared.RoleLeader] {
		t.Fatalf("members = %v, want boss+leader", members)
	}

	status, body = env.do(http.MethodGet, "/api/v1/rooms?agentId="+agent["id"].(string), env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["rooms"].([]any)) != 1 {
		t.Fatalf("rooms list = %d %v", status, body)
	}

	// Invalid runtime is rejected.
	status, _ = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{"name": "x", "runtime": "gpt"})
	if status != http.StatusBadRequest {
		t.Fatalf("invalid runtime status = %d, want 400", status)
	}
}

func TestAgentStartStopSpawnsRuntimePort(t *testing.T) {
	env := newTestEnv(t)
	agentID, _, _ := env.createLeader("周", "dsh", "model-x")

	status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("start status = %d body=%v", status, body)
	}
	agent := body["data"].(map[string]any)["agent"].(map[string]any)
	if agent["status"] != shared.AgentIdle {
		t.Fatalf("status after start = %v", agent["status"])
	}

	spec, ok := env.rt.spawns[agentID]
	if !ok {
		t.Fatalf("runtime Spawn not called")
	}
	if !strings.HasSuffix(spec.Cwd, filepath.Join("agents", agentID, "work")) {
		t.Fatalf("cwd = %q", spec.Cwd)
	}
	if spec.MCPURL != "http://127.0.0.1:4517/mcp" || spec.TokenEnv != "AG_AGENT_TOKEN" {
		t.Fatalf("spec = %+v", spec)
	}
	if spec.Env["AG_AGENT_TOKEN"] == "" {
		t.Fatalf("agent token env missing")
	}
	if fi, err := os.Stat(spec.Cwd); err != nil || !fi.IsDir() {
		t.Fatalf("work dir not created: %v", err)
	}

	status, body = env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/stop", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("stop status = %d body=%v", status, body)
	}
	if got := body["data"].(map[string]any)["agent"].(map[string]any)["status"]; got != shared.AgentStopped {
		t.Fatalf("status after stop = %v", got)
	}

	// Config patch is accepted and mirrored onto the agent row.
	status, body = env.do(http.MethodPatch, "/api/v1/agents/"+agentID+"/config", env.boss, map[string]any{"model": "new-model"})
	if status != http.StatusOK {
		t.Fatalf("patch status = %d body=%v", status, body)
	}
	detail := body["data"].(map[string]any)
	if detail["agent"].(map[string]any)["model"] != "new-model" {
		t.Fatalf("patched agent = %v", detail["agent"])
	}
	if cfg := detail["config"].(map[string]any); cfg["model"] != "new-model" {
		t.Fatalf("config = %v", cfg)
	}
}

func TestBossMessagePersistsAndDelivers(t *testing.T) {
	env := newTestEnv(t)
	agentID, _, roomID := env.createLeader("周", "dsh", "")
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, body)
	}

	status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "text": "hello leader",
	})
	if status != http.StatusOK {
		t.Fatalf("post message status = %d body=%v", status, body)
	}
	msg := body["data"].(map[string]any)["message"].(map[string]any)
	if msg["seq"].(float64) != 1 || msg["authorKind"] != shared.AuthorBoss {
		t.Fatalf("message = %v", msg)
	}

	sends := env.waitSends(agentID, 1)
	if len(sends) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(sends))
	}
	if !strings.Contains(sends[0].text, "hello leader") || !strings.Contains(sends[0].text, roomID) {
		t.Fatalf("envelope = %q", sends[0].text)
	}
	if sends[0].mode != "followup" {
		t.Fatalf("mode = %v", sends[0].mode)
	}

	// The delivery advanced the agent cursor; room_say is now allowed.
	status, pageBody := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("messages status = %d", status)
	}
	page := pageBody["data"].(map[string]any)
	if len(page["messages"].([]any)) != 1 || page["latestSeq"].(float64) != 1 {
		t.Fatalf("page = %v", page)
	}

	// clientRequestId is idempotent for boss messages.
	status, again := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "text": "hello leader", "clientRequestId": "c1",
	})
	if status != http.StatusOK {
		t.Fatalf("idempotent post status = %d", status)
	}
	first := again["data"].(map[string]any)["message"].(map[string]any)["id"]
	status, replay := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "text": "hello leader", "clientRequestId": "c1",
	})
	if status != http.StatusOK {
		t.Fatalf("replay status = %d", status)
	}
	second := replay["data"].(map[string]any)["message"].(map[string]any)["id"]
	if first != second {
		t.Fatalf("idempotent replay returned %v then %v", first, second)
	}
}

func TestSSEStreamsEventWithLastEventID(t *testing.T) {
	env := newTestEnv(t)
	agentID, _, roomID := env.createLeader("周", "dsh", "")
	_ = agentID
	after := env.app.Bus().LastID()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		env.server.URL+"/api/v1/events?after="+fmt.Sprintf("%d", after), nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("events request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events status = %d", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)

	if status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "text": "sse hello",
	}); status != http.StatusOK {
		t.Fatalf("post status = %d body=%v", status, body)
	}

	ev, ok := readSSEFrame(t, br, 3*time.Second)
	if !ok {
		t.Fatalf("no SSE frame received")
	}
	if ev["type"] != "message.created" {
		t.Fatalf("event type = %v", ev["type"])
	}
	data := ev["data"].(map[string]any)
	if data["roomId"] != roomID {
		t.Fatalf("event data = %v", data)
	}
	message := data["message"].(map[string]any)
	if message["text"] != "sse hello" {
		t.Fatalf("message = %v", message)
	}
}

func TestMCPWhoAmIAndRoomSayAndNoReply(t *testing.T) {
	env := newTestEnv(t)
	agentID, mcpToken, roomID := env.createLeader("周", "dsh", "")
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, body)
	}

	// MCP auth: agent token required.
	initBody := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}}
	if status, _ := env.do(http.MethodPost, "/mcp", "", initBody); status != http.StatusUnauthorized {
		t.Fatalf("no token status = %d", status)
	}
	if status, _ := env.do(http.MethodPost, "/mcp", env.boss, initBody); status != http.StatusForbidden {
		t.Fatalf("boss token status = %d", status)
	}
	initResp := env.mcpCall(mcpToken, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	result := initResp["result"].(map[string]any)
	if result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize result = %v", result)
	}

	// tools/list now exposes the M1/M2/M3 tools.
	listResp := env.mcpCall(mcpToken, "tools/list", nil)
	tools := listResp["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 8 {
		t.Fatalf("tools = %v, want the platform tool surface", tools)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"whoami", "room_read", "room_say", "no_reply", "notice_list", "notice_read", "acceptance_submit"} {
		if !names[want] {
			t.Fatalf("tool %q missing from %v", want, names)
		}
	}

	who, errPayload := env.toolData(mcpToken, "whoami", map[string]any{})
	if errPayload != nil {
		t.Fatalf("whoami error: %v", errPayload)
	}
	whoData := who.(map[string]any)
	if whoData["agentId"] != agentID || whoData["roomId"] != roomID || whoData["bossRoomId"] != roomID {
		t.Fatalf("whoami = %v", whoData)
	}

	data, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "text": "收到"},
		},
		"clientRequestId": "say-1",
	})
	if errPayload != nil {
		t.Fatalf("room_say error: %v", errPayload)
	}
	msgs := data.(map[string]any)["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["seq"].(float64) != 1 {
		t.Fatalf("room_say = %v", data)
	}

	// Replay with the same clientRequestId returns the same batch.
	replay, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "text": "收到"},
		},
		"clientRequestId": "say-1",
	})
	if errPayload != nil {
		t.Fatalf("room_say replay error: %v", errPayload)
	}
	replayMsgs := replay.(map[string]any)["messages"].([]any)
	if len(replayMsgs) != 1 || replayMsgs[0].(map[string]any)["id"] != msgs[0].(map[string]any)["id"] {
		t.Fatalf("replay = %v want same message as %v", replay, msgs)
	}

	if data, errPayload := env.toolData(mcpToken, "no_reply", map[string]any{"reason": "just ack"}); errPayload != nil {
		t.Fatalf("no_reply error: %v", errPayload)
	} else if data.(map[string]any)["marked"] != "no_reply" {
		t.Fatalf("no_reply = %v", data)
	}
}

func TestApprovalCardAndBossDecision(t *testing.T) {
	env := newTestEnv(t)
	agentID, mcpToken, roomID := env.createLeader("周", "dsh", "")
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, body)
	}

	data, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{{
			"kind": "approval_request",
			"text": "想改工作区外的部署配置",
			"data": map[string]any{"action": "修改工作区外文件", "summary": "改部署配置", "risk": "影响线上"},
		}},
	})
	if errPayload != nil {
		t.Fatalf("room_say approval error: %v", errPayload)
	}
	card := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	cardID := card["id"].(string)

	status, todosBody := env.do(http.MethodGet, "/api/v1/todos", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("todos status = %d", status)
	}
	todos := todosBody["data"].(map[string]any)["todos"].([]any)
	if len(todos) != 1 {
		t.Fatalf("todos = %v, want 1 pending", todos)
	}
	todo := todos[0].(map[string]any)
	if todo["kind"] != shared.TodoApproval || todo["refId"] != cardID {
		t.Fatalf("todo = %v", todo)
	}

	// Duplicate decision target validation errors.
	status, _ = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "decision", "data": map[string]any{"refMessageId": "msg_missing", "decision": "approved"},
	})
	if status != http.StatusNotFound {
		t.Fatalf("decision on missing card status = %d, want 404", status)
	}

	status, decBody := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "decision",
		"data": map[string]any{"refMessageId": cardID, "decision": "approved", "note": "可以"},
	})
	if status != http.StatusOK {
		t.Fatalf("decision status = %d body=%v", status, decBody)
	}
	decision := decBody["data"].(map[string]any)["message"].(map[string]any)
	if decision["kind"] != shared.MessageDecision || decision["reference"] != cardID {
		t.Fatalf("decision message = %v", decision)
	}

	_, todosBody = env.do(http.MethodGet, "/api/v1/todos", env.boss, nil)
	if got := len(todosBody["data"].(map[string]any)["todos"].([]any)); got != 0 {
		t.Fatalf("pending todos after decision = %d, want 0", got)
	}

	// Duplicate decision is a conflict.
	status, _ = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "decision",
		"data": map[string]any{"refMessageId": cardID, "decision": "rejected"},
	})
	if status != http.StatusConflict {
		t.Fatalf("duplicate decision status = %d, want 409", status)
	}

	// Decision is delivered to the agent.
	sends := env.waitSends(agentID, 1)
	if len(sends) == 0 || !strings.Contains(sends[len(sends)-1].text, "decision") {
		t.Fatalf("decision delivery missing: %+v", sends)
	}

	// The leader inbox got the resolution notice (it may already be merged into
	// the delivery envelope and marked delivered).
	notices, errPayload := env.toolData(mcpToken, "notice_list", map[string]any{})
	if errPayload != nil {
		t.Fatalf("notice_list error: %v", errPayload)
	}
	noticeList := notices.(map[string]any)["notices"].([]any)
	if len(noticeList) < 1 {
		t.Fatalf("notices = %v, want >=1", noticeList)
	}
	if got := noticeList[0].(map[string]any)["kind"]; got != "approval.resolved" {
		t.Fatalf("notice kind = %v", got)
	}
}

func TestAcceptanceFlowClosesRequirementAndRoom(t *testing.T) {
	env := newTestEnv(t)
	agentID, mcpToken, _ := env.createLeader("周", "dsh", "")
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, body)
	}

	projData, errPayload := env.toolData(mcpToken, "project_create", map[string]any{"name": "demo"})
	if errPayload != nil {
		t.Fatalf("project_create error: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)

	reqData, errPayload := env.toolData(mcpToken, "requirement_create", map[string]any{
		"projectId": projectID, "title": "登录改造", "acceptance": "可以登录",
	})
	if errPayload != nil {
		t.Fatalf("requirement_create error: %v", errPayload)
	}
	requirementID := reqData.(map[string]any)["id"].(string)

	taskData, errPayload := env.toolData(mcpToken, "task_create", map[string]any{
		"requirementId": requirementID, "title": "实现登录", "branch": "feat/login",
	})
	if errPayload != nil {
		t.Fatalf("task_create error: %v", errPayload)
	}
	taskID := taskData.(map[string]any)["id"].(string)
	updated, errPayload := env.toolData(mcpToken, "task_update", map[string]any{
		"taskId": taskID, "status": "done", "branch": "feat/login",
	})
	if errPayload != nil || updated.(map[string]any)["status"] != shared.TaskDone {
		t.Fatalf("task_update = %v err=%v", updated, errPayload)
	}

	accData, errPayload := env.toolData(mcpToken, "acceptance_submit", map[string]any{
		"requirementId": requirementID,
		"branch":        "feat/login",
		"summary":       "完成登录改造",
		"howVerified":   "go test ./...",
		"evidence":      []string{"commit:abc123"},
	})
	if errPayload != nil {
		t.Fatalf("acceptance_submit error: %v", errPayload)
	}
	acc := accData.(map[string]any)
	acceptanceRoomID := acc["roomId"].(string)
	acceptanceCardID := acc["messageId"].(string)
	if acceptanceRoomID == "" || acceptanceCardID == "" {
		t.Fatalf("acceptance = %v", acc)
	}

	// Acceptance creates a pending todo.
	_, todosBody := env.do(http.MethodGet, "/api/v1/todos", env.boss, nil)
	if got := len(todosBody["data"].(map[string]any)["todos"].([]any)); got != 1 {
		t.Fatalf("acceptance todos = %d, want 1", got)
	}

	status, decBody := env.do(http.MethodPost, "/api/v1/rooms/"+acceptanceRoomID+"/messages", env.boss, map[string]any{
		"kind": "decision",
		"data": map[string]any{"refMessageId": acceptanceCardID, "decision": "approved", "note": "通过"},
	})
	if status != http.StatusOK {
		t.Fatalf("acceptance decision status = %d body=%v", status, decBody)
	}

	// Room closed, requirement accepted, todo resolved.
	_, roomBody := env.do(http.MethodGet, "/api/v1/rooms/"+acceptanceRoomID, env.boss, nil)
	if roomStatus := roomBody["data"].(map[string]any)["room"].(map[string]any)["status"]; roomStatus != shared.RoomClosed {
		t.Fatalf("acceptance room status = %v", roomStatus)
	}
	reqRead, errPayload := env.toolData(mcpToken, "requirement_read", map[string]any{"requirementId": requirementID})
	if errPayload != nil {
		t.Fatalf("requirement_read error: %v", errPayload)
	}
	reqObj := reqRead.(map[string]any)["requirement"].(map[string]any)
	if reqObj["status"] != shared.RequirementAccepted {
		t.Fatalf("requirement status = %v", reqObj["status"])
	}
	_, todosBody = env.do(http.MethodGet, "/api/v1/todos", env.boss, nil)
	if got := len(todosBody["data"].(map[string]any)["todos"].([]any)); got != 0 {
		t.Fatalf("acceptance pending todos = %d, want 0", got)
	}

	// Knowledge memory file written under projects/<id>/knowledge/acceptance/.
	knowledgeDir := filepath.Join(env.dir, "projects", projectID, "knowledge", "acceptance")
	entries, err := os.ReadDir(knowledgeDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("knowledge memory not written: dir=%s err=%v", knowledgeDir, err)
	}
	raw, err := os.ReadFile(filepath.Join(knowledgeDir, entries[0].Name()))
	if err != nil || !strings.Contains(string(raw), "登录改造") {
		t.Fatalf("knowledge content = %q err=%v", string(raw), err)
	}
}

func TestRoomClosedRejectsMessages(t *testing.T) {
	env := newTestEnv(t)
	agentID, mcpToken, directRoomID := env.createLeader("周", "dsh", "")

	// Direct rooms are permanent and cannot be closed via this endpoint.
	if status, _ := env.do(http.MethodPost, "/api/v1/rooms/"+directRoomID+"/close", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("close direct room status = %d, want 400", status)
	}

	// Meeting/acceptance rooms can be closed.
	now := time.Now().UTC().Format(time.RFC3339)
	roomID := "room_meeting_test"
	meeting := shared.Room{ID: roomID, Kind: shared.RoomMeeting, Title: "会议", Status: shared.RoomOpen, CreatedAt: now}
	members := []shared.RoomMember{
		{ID: "mbr_boss_1", RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: "mbr_leader_1", RoomID: roomID, AgentID: agentID, Role: shared.RoleLeader, DisplayName: "周", JoinedAt: now},
	}
	if err := env.store.CreateRoom(context.Background(), meeting, members); err != nil {
		t.Fatalf("create meeting room: %v", err)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/close", env.boss, nil); status != http.StatusOK {
		t.Fatalf("close status = %d body=%v", status, body)
	}
	status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{"kind": "text", "text": "hi"})
	if status != http.StatusConflict {
		t.Fatalf("post to closed room status = %d body=%v", status, body)
	}
	if body["error"].(map[string]any)["code"] != shared.CodeRoomClosed {
		t.Fatalf("error = %v", body["error"])
	}
	_, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "hi"}},
	})
	if errPayload == nil || errPayload["code"] != shared.CodeRoomClosed {
		t.Fatalf("room_say closed error = %v", errPayload)
	}
}

func TestUnknownToolIsProtocolError(t *testing.T) {
	env := newTestEnv(t)
	_, mcpToken, _ := env.createLeader("周", "dsh", "")
	resp := env.mcpCall(mcpToken, "tools/call", map[string]any{"name": "nope", "arguments": map[string]any{}})
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("unknown tool isError = %v, want true", result["isError"])
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	errObj := payload["error"].(map[string]any)
	if errObj["code"] != shared.CodeToolNotFound {
		t.Fatalf("error code = %v", errObj["code"])
	}
}
