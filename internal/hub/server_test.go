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
	if logDir, _ := data["log_dir"].(string); !strings.HasSuffix(logDir, "logs") {
		t.Fatalf("log_dir = %v", data["log_dir"])
	}
	logs, _ := data["logs"].(map[string]any)
	if hubLog, _ := logs["hub"].(string); !strings.HasSuffix(hubLog, "logs/hub.log") {
		t.Fatalf("logs.hub = %v", logs["hub"])
	}
}

func TestCreateLeaderCreatesTokenAndLeaderRoom(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "周", "runtime": "dsh", "model": "claude-haiku", "provider": "anthropic",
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
	if room["kind"] != shared.RoomLeader {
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
	if status != http.StatusOK {
		t.Fatalf("rooms list = %d %v", status, body)
	}
	listed := body["data"].(map[string]any)["rooms"].([]any)
	foundLeaderRoom := false
	for _, raw := range listed {
		item := raw.(map[string]any)
		if item["room"].(map[string]any)["id"] == roomID {
			foundLeaderRoom = true
			if len(item["members"].([]any)) != 2 {
				t.Fatalf("leader room summary members = %v, want boss+leader", item["members"])
			}
		}
	}
	if !foundLeaderRoom {
		t.Fatalf("rooms list = %v, missing leader room %s", listed, roomID)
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
	// M6.3: the hub no longer materializes runtime directories; the node picks
	// its own workspace and Cwd must not point at a Hub path.
	if spec.Cwd != "" {
		t.Fatalf("hub must not set a runtime cwd, got %q", spec.Cwd)
	}
	if spec.MCPURL != "http://127.0.0.1:4517/mcp" || spec.TokenEnv != "AG_AGENT_TOKEN" {
		t.Fatalf("spec = %+v", spec)
	}
	if spec.Env["AG_AGENT_TOKEN"] == "" {
		t.Fatalf("agent token env missing")
	}
	if fi, err := os.Stat(filepath.Join(env.dir, "agents", agentID)); err == nil && fi.IsDir() {
		t.Fatalf("hub created a per-agent runtime dir: %s", filepath.Join(env.dir, "agents", agentID))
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
		"kind": "text", "content": []any{"hello leader"},
	})
	if status != http.StatusOK {
		t.Fatalf("post message status = %d body=%v", status, body)
	}
	msg := body["data"].(map[string]any)["message"].(map[string]any)
	if msg["seq"].(float64) != 1 || msg["authorKind"] != shared.AuthorBoss {
		t.Fatalf("message = %v", msg)
	}
	if _, hasText := msg["text"]; hasText {
		t.Fatalf("message JSON must not carry text: %v", msg)
	}
	if content, ok := msg["content"].([]any); !ok || len(content) != 1 || content[0] != "hello leader" {
		t.Fatalf("message content = %v", msg["content"])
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
	pageMsg := page["messages"].([]any)[0].(map[string]any)
	if _, hasText := pageMsg["text"]; hasText {
		t.Fatalf("listed message JSON must not carry text: %v", pageMsg)
	}
	if content, ok := pageMsg["content"].([]any); !ok || len(content) != 1 || content[0] != "hello leader" {
		t.Fatalf("listed message content = %v", pageMsg["content"])
	}

	// clientRequestId is idempotent for boss messages.
	status, again := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"hello leader"}, "clientRequestId": "c1",
	})
	if status != http.StatusOK {
		t.Fatalf("idempotent post status = %d", status)
	}
	first := again["data"].(map[string]any)["message"].(map[string]any)["id"]
	status, replay := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"hello leader"}, "clientRequestId": "c1",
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
		"kind": "text", "content": []any{"sse hello"},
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
	if _, hasText := message["text"]; hasText {
		t.Fatalf("SSE message JSON must not carry text: %v", message)
	}
	if content, ok := message["content"].([]any); !ok || len(content) != 1 || content[0] != "sse hello" {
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
	for _, want := range []string{"whoami", "room_read", "room_say", "no_reply", "notice_list", "acceptance_submit"} {
		if !names[want] {
			t.Fatalf("tool %q missing from %v", want, names)
		}
	}
	if names["notice_read"] {
		t.Fatalf("deleted tool notice_read still listed in %v", names)
	}

	who, errPayload := env.toolData(mcpToken, "whoami", map[string]any{})
	if errPayload != nil {
		t.Fatalf("whoami error: %v", errPayload)
	}
	whoData := who.(map[string]any)
	if whoData["agentId"] != agentID || whoData["roomId"] != roomID || whoData["currentRoomId"] != roomID || whoData["homeRoomId"] != roomID {
		t.Fatalf("whoami = %v", whoData)
	}
	if _, legacy := whoData["bossRoomId"]; legacy {
		t.Fatalf("whoami must not expose retired bossRoomId: %v", whoData)
	}

	data, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"收到"}},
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
			{"kind": "text", "content": []any{"收到"}},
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
			"kind":    "approval_request",
			"content": []any{"想改工作区外的部署配置"},
			"data":    map[string]any{"action": "修改工作区外文件", "summary": "改部署配置", "risk": "影响线上"},
		}},
	})
	if errPayload != nil {
		t.Fatalf("room_say approval error: %v", errPayload)
	}
	card := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	cardID := card["id"].(string)
	cardProj, ok := card["card"].(map[string]any)
	if !ok || cardProj["kind"] != shared.CardApproval || cardProj["id"] != cardID || cardProj["status"] != shared.CardPending {
		t.Fatalf("room_say card projection = %v", card["card"])
	}

	// CR-004: GET /api/v1/todos is gone (no todo table / route / SSE events).
	if status, _ := env.do(http.MethodGet, "/api/v1/todos", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("GET /api/v1/todos status = %d, want 404 (removed)", status)
	}
	// The approval card is readable from the room timeline with derived state.
	status, pageBody := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("messages status = %d body=%v", status, pageBody)
	}
	msgs := pageBody["data"].(map[string]any)["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["card"] == nil {
		t.Fatalf("approval card message = %v", msgs)
	}
	if p := msgs[0].(map[string]any)["card"].(map[string]any); p["status"] != shared.CardPending || p["kind"] != shared.CardApproval || p["id"] != cardID {
		t.Fatalf("approval card projection = %v", p)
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

	// Derived card state flips to approved on the message read path.
	_, pageBody = env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	for _, raw := range pageBody["data"].(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == cardID {
			p := m["card"].(map[string]any)
			if p["status"] != shared.CardApproved {
				t.Fatalf("card after decision = %v, want approved", p)
			}
		}
	}

	// Duplicate decision is a conflict.
	status, _ = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "decision",
		"data": map[string]any{"refMessageId": cardID, "decision": "rejected"},
	})
	if status != http.StatusConflict {
		t.Fatalf("duplicate decision status = %d, want 409", status)
	}

	// Decision is delivered to the agent as a normal room envelope, followed by
	// the unified notice push containing the resolution as a system line.
	sends := env.waitSends(agentID, 2)
	seenDecision := false
	seenNotice := false
	for _, s := range sends {
		if strings.Contains(s.text, "[decision]") {
			seenDecision = true
		}
		if strings.Contains(s.text, "system - 1") && strings.Contains(s.text, "- approval.resolved") {
			seenNotice = true
			if strings.Contains(s.text, "pending_notices") {
				t.Fatalf("notice push used legacy pending_notices: %+v", s)
			}
		}
	}
	if !seenDecision || !seenNotice {
		t.Fatalf("leader sends = %+v, want decision + unified notice", sends)
	}

	// The push already marked the system notice delivered; pulling returns the
	// unified {rooms, system} shape with no pending system line left.
	notices, errPayload := env.toolData(mcpToken, "notice_list", map[string]any{})
	if errPayload != nil {
		t.Fatalf("notice_list error: %v", errPayload)
	}
	noticeShape := notices.(map[string]any)
	if _, ok := noticeShape["rooms"].([]any); !ok {
		t.Fatalf("notice_list rooms = %#v", noticeShape["rooms"])
	}
	if got := noticeShape["system"].([]any); len(got) != 0 {
		t.Fatalf("notice_list system = %v, want empty after push delivered it", got)
	}
}

func TestAcceptanceFlowClosesIssueAndRoom(t *testing.T) {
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

	reqData, errPayload := env.toolData(mcpToken, "issue_create", map[string]any{
		"projectId": projectID, "title": "登录改造", "acceptance": "可以登录",
	})
	if errPayload != nil {
		t.Fatalf("issue_create error: %v", errPayload)
	}
	issueID := reqData.(map[string]any)["id"].(string)

	taskData, errPayload := env.toolData(mcpToken, "task_create", map[string]any{
		"issueId": issueID, "title": "实现登录", "branch": "feat/login",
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
		"issueId":     issueID,
		"branch":      "feat/login",
		"summary":     "完成登录改造",
		"howVerified": "go test ./...",
		"evidence":    []string{"commit:abc123"},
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

	// CR-004: the acceptance card is a message with a derived pending projection;
	// there is no todo surface (GET /api/v1/todos is 404).
	if status, _ := env.do(http.MethodGet, "/api/v1/todos", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("GET /api/v1/todos status = %d, want 404", status)
	}
	status, msgBody := env.do(http.MethodGet, "/api/v1/rooms/"+acceptanceRoomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("acceptance messages = %d %v", status, msgBody)
	}
	accMsgs := msgBody["data"].(map[string]any)["messages"].([]any)
	if len(accMsgs) != 1 || accMsgs[0].(map[string]any)["card"] == nil {
		t.Fatalf("acceptance card message = %v", accMsgs)
	}
	accCard := accMsgs[0].(map[string]any)["card"].(map[string]any)
	if accCard["kind"] != shared.CardAcceptance || accCard["status"] != shared.CardPending || accCard["id"] != acceptanceCardID {
		t.Fatalf("acceptance card projection = %v", accCard)
	}

	status, decBody := env.do(http.MethodPost, "/api/v1/rooms/"+acceptanceRoomID+"/messages", env.boss, map[string]any{
		"kind": "decision",
		"data": map[string]any{"refMessageId": acceptanceCardID, "decision": "approved", "note": "通过"},
	})
	if status != http.StatusOK {
		t.Fatalf("acceptance decision status = %d body=%v", status, decBody)
	}

	// Leader room stays open, issue accepted, card derived status approved.
	_, roomBody := env.do(http.MethodGet, "/api/v1/rooms/"+acceptanceRoomID, env.boss, nil)
	if roomStatus := roomBody["data"].(map[string]any)["room"].(map[string]any)["status"]; roomStatus != shared.RoomOpen {
		t.Fatalf("leader room status = %v, want open", roomStatus)
	}
	reqRead, errPayload := env.toolData(mcpToken, "issue_read", map[string]any{"issueId": issueID})
	if errPayload != nil {
		t.Fatalf("issue_read error: %v", errPayload)
	}
	reqObj := reqRead.(map[string]any)["issue"].(map[string]any)
	if reqObj["status"] != shared.IssueAccepted {
		t.Fatalf("issue status = %v", reqObj["status"])
	}
	_, msgBody = env.do(http.MethodGet, "/api/v1/rooms/"+acceptanceRoomID+"/messages?afterSeq=0", env.boss, nil)
	for _, raw := range msgBody["data"].(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == acceptanceCardID {
			if st := m["card"].(map[string]any)["status"]; st != shared.CardApproved {
				t.Fatalf("acceptance card after approve = %v, want approved", st)
			}
		}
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

	// Leader rooms are permanent and cannot be closed via this endpoint.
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
	status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{"kind": "text", "content": []any{"hi"}})
	if status != http.StatusConflict {
		t.Fatalf("post to closed room status = %d body=%v", status, body)
	}
	if body["error"].(map[string]any)["code"] != shared.CodeRoomClosed {
		t.Fatalf("error = %v", body["error"])
	}
	_, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"hi"}}},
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

func TestMetaIncludesFakeRuntimeInE2EMode(t *testing.T) {
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	env := newTestEnv(t)
	status, body := env.do(http.MethodGet, "/api/v1/meta", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("meta status = %d", status)
	}
	runtimes := body["data"].(map[string]any)["runtimes"].(map[string]any)
	fake, ok := runtimes["fake"].(map[string]any)
	if !ok || fake["available"] != true || fake["state"] != "ready" {
		t.Fatalf("fake runtime in meta = %v", runtimes["fake"])
	}
}

func TestM4BossReadAPIsSettingsAndTokenRotate(t *testing.T) {
	env := newTestEnv(t)
	agentID, mcpToken, _ := env.createLeader("周", "dsh", "")

	projData, errPayload := env.toolData(mcpToken, "project_create", map[string]any{"name": "demo"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	reqData, errPayload := env.toolData(mcpToken, "issue_create", map[string]any{
		"projectId": projectID, "title": "issue A",
	})
	if errPayload != nil {
		t.Fatalf("issue_create: %v", errPayload)
	}
	issueID := reqData.(map[string]any)["id"].(string)
	taskData, errPayload := env.toolData(mcpToken, "task_create", map[string]any{
		"issueId": issueID, "title": "任务A",
	})
	if errPayload != nil {
		t.Fatalf("task_create: %v", errPayload)
	}
	taskID := taskData.(map[string]any)["id"].(string)

	// Read APIs.
	status, body := env.do(http.MethodGet, "/api/v1/projects", env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["projects"].([]any)) != 1 {
		t.Fatalf("projects = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("project detail = %d %v", status, body)
	}
	if got := len(body["data"].(map[string]any)["issues"].([]any)); got != 1 {
		t.Fatalf("project issues = %d", got)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues?projectId="+projectID, env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["issues"].([]any)) != 1 {
		t.Fatalf("issues = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID, env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["tasks"].([]any)) != 1 {
		t.Fatalf("issue detail = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/tasks?issueId="+issueID, env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["tasks"].([]any)) != 1 {
		t.Fatalf("tasks = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/tasks/"+taskID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("task = %d %v", status, body)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/tasks", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("tasks without issueId = %d, want 400", status)
	}

	// Knowledge tree/file (content truth is markdown on disk).
	knowledgeDir := filepath.Join(env.dir, "projects", projectID, "knowledge", "decisions")
	if err := os.MkdirAll(knowledgeDir, 0o700); err != nil {
		t.Fatalf("mkdir knowledge: %v", err)
	}
	if err := os.WriteFile(filepath.Join(knowledgeDir, "auth.md"), []byte("# auth\nuse refresh tokens"), 0o600); err != nil {
		t.Fatalf("write knowledge: %v", err)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/tree", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("knowledge tree = %d %v", status, body)
	}
	files := body["data"].(map[string]any)["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["path"] != "decisions/auth.md" {
		t.Fatalf("knowledge files = %v", files)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/file?path=decisions/auth.md", env.boss, nil)
	if status != http.StatusOK || !strings.Contains(body["data"].(map[string]any)["content"].(string), "refresh tokens") {
		t.Fatalf("knowledge file = %d %v", status, body)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/knowledge/file?path=../../config.toml", env.boss, nil); status != http.StatusInternalServerError && status != http.StatusBadRequest {
		t.Fatalf("traversal status = %d, want 400/500", status)
	}

	// Settings read/patch (atomic config.toml write + reload).
	status, body = env.do(http.MethodGet, "/api/v1/settings", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("settings = %d %v", status, body)
	}
	settings := body["data"].(map[string]any)
	if settings["server"].(map[string]any)["port"].(float64) != 4517 {
		t.Fatalf("settings = %v", settings)
	}
	status, body = env.do(http.MethodPatch, "/api/v1/settings", env.boss, map[string]any{"obs": map[string]any{"logLevel": "debug"}})
	if status != http.StatusOK {
		t.Fatalf("patch settings = %d %v", status, body)
	}
	if body["data"].(map[string]any)["restartRequired"] != false {
		t.Fatalf("patch settings restartRequired = %v", body["data"])
	}
	status, body = env.do(http.MethodGet, "/api/v1/settings", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["obs"].(map[string]any)["logLevel"] != "debug" {
		t.Fatalf("settings after patch = %d %v", status, body)
	}
	if status, _ := env.do(http.MethodPatch, "/api/v1/settings", env.boss, map[string]any{"server": map[string]any{"port": 0}}); status != http.StatusBadRequest {
		t.Fatalf("invalid settings status = %d, want 400", status)
	}

	// CR-004: no /todos endpoint; approval cards live in the leader room as
	// messages with a derived card projection (pending -> approved).
	status, body = env.do(http.MethodGet, "/api/v1/todos?status=all", env.boss, nil)
	if status != http.StatusNotFound {
		t.Fatalf("GET /api/v1/todos = %d %v, want 404 (removed)", status, body)
	}
	if _, toolErr := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": "",
		"messages": []map[string]any{
			{"kind": "approval_request", "content": []any{"审批"}, "data": map[string]any{"action": "a"}},
		},
	}); toolErr != nil {
		t.Fatalf("approval card: %v", toolErr)
	}
	// The card lives in the leader's leader room.
	_, roomsBody := env.do(http.MethodGet, "/api/v1/rooms?agentId="+agentID, env.boss, nil)
	roomID := roomsBody["data"].(map[string]any)["rooms"].([]any)[0].(map[string]any)["room"].(map[string]any)["id"].(string)
	_, msgsBody := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	firstMsg := msgsBody["data"].(map[string]any)["messages"].([]any)[0].(map[string]any)
	cardID := firstMsg["id"].(string)
	if p := firstMsg["card"].(map[string]any); p["status"] != shared.CardPending {
		t.Fatalf("approval card projection = %v", p)
	}
	if status, decBody := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "decision", "data": map[string]any{"refMessageId": cardID, "decision": "approved"},
	}); status != http.StatusOK {
		t.Fatalf("decision = %d %v", status, decBody)
	}
	_, msgsBody = env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	approved := false
	for _, raw := range msgsBody["data"].(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == cardID {
			p := m["card"].(map[string]any)
			if p["status"] != shared.CardApproved {
				t.Fatalf("card after decision = %v, want approved", p)
			}
			approved = true
		}
	}
	if !approved {
		t.Fatalf("approval card %s missing from timeline", cardID)
	}

	// Token rotate: old token dies immediately, new raw token works once returned.
	status, body = env.do(http.MethodPost, "/api/v1/token/rotate", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("rotate = %d %v", status, body)
	}
	newToken := body["data"].(map[string]any)["token"].(string)
	if newToken == "" || newToken == env.boss {
		t.Fatalf("rotated token = %q", newToken)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/meta", env.boss, nil); status != http.StatusUnauthorized {
		t.Fatalf("old token after rotate = %d, want 401", status)
	}
	env.boss = newToken
	if status, _ := env.do(http.MethodGet, "/api/v1/meta", env.boss, nil); status != http.StatusOK {
		t.Fatalf("new token after rotate = %d, want 200", status)
	}
}

func TestBossBoardReadAPI(t *testing.T) {
	env := newTestEnv(t)
	_, mcpToken, _ := env.createLeader("周", "dsh", "")
	proj, errPayload := env.toolData(mcpToken, "project_create", map[string]any{"name": "wb"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := proj.(map[string]any)["id"].(string)
	req, errPayload := env.toolData(mcpToken, "issue_create", map[string]any{
		"projectId": projectID, "title": "白板 issue",
	})
	if errPayload != nil {
		t.Fatalf("issue_create: %v", errPayload)
	}
	issueID := req.(map[string]any)["id"].(string)
	if _, errPayload := env.toolData(mcpToken, "block_insert", map[string]any{
		"issueId": issueID, "pageId": "main", "text": "白板第一块",
	}); errPayload != nil {
		t.Fatalf("block_insert: %v", errPayload)
	}

	status, body := env.do(http.MethodGet, "/api/v1/boards/"+issueID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("board read = %d %v", status, body)
	}
	board := body["data"].(map[string]any)
	if board["issueId"] != issueID || board["readOnly"] != true {
		t.Fatalf("board = %v", board)
	}
	pages := board["pages"].([]any)
	if len(pages) != 1 {
		t.Fatalf("board pages = %v", pages)
	}
	page := pages[0].(map[string]any)
	if page["pageId"] != "main" || len(page["blocks"].([]any)) != 1 {
		t.Fatalf("board page = %v", page)
	}
	block := page["blocks"].([]any)[0].(map[string]any)
	if block["text"] != "白板第一块" || block["id"] == "" {
		t.Fatalf("board block = %v", block)
	}
	// Markdown truth source exists on disk.
	boardPath := filepath.Join(env.dir, "projects", projectID, "issues", issueID, "board", "main.md")
	if _, err := os.Stat(boardPath); err != nil {
		t.Fatalf("board markdown missing: %v", err)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/boards/iss_missing", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("missing board status = %d, want 404", status)
	}
}

// TestAgentLifecycleAdminEndpoints pins the M7 control-plane endpoints:
// restart / reset-session / delete (soft archive + token revocation) and the
// cos's undeletable singleton rule.
func TestAgentLifecycleAdminEndpoints(t *testing.T) {
	env := newTestEnv(t)
	agentID, mcpToken, _ := env.createLeader("周", "fake", "")

	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start = %d %v", status, body)
	}

	// restart: stop → start, agent comes back idle.
	status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentIdle {
		t.Fatalf("restart = %d %v", status, body)
	}
	// reset-session on a running agent: stop → clear session → start again.
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/reset-session", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentIdle {
		t.Fatalf("reset-session running = %d %v", status, body)
	}
	// reset-session on a stopped agent stays stopped.
	if status, _ := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/stop", env.boss, nil); status != http.StatusOK {
		t.Fatalf("stop failed: %d", status)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/reset-session", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentStopped {
		t.Fatalf("reset-session stopped = %d %v", status, body)
	}

	// DELETE: soft archive + token revocation; the row remains readable.
	status, body = env.do(http.MethodDelete, "/api/v1/agents/"+agentID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentArchived {
		t.Fatalf("delete agent = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+agentID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentArchived {
		t.Fatalf("archived agent detail = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, nil); status != http.StatusConflict {
		t.Fatalf("restart archived agent = %d %v, want 409", status, body)
	}
	// The revoked agent token can no longer call /mcp.
	if status, _ := env.do(http.MethodPost, "/mcp", mcpToken, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}); status != http.StatusUnauthorized {
		t.Fatalf("revoked agent token /mcp = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodDelete, "/api/v1/agents/agent_missing", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("delete missing agent = %d, want 404", status)
	}

	// CoS: restart/reset are allowed, DELETE is refused with
	// COS_UNDELETABLE.
	status, body = env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	secID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+secID+"/restart", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentIdle {
		t.Fatalf("restart cos = %d %v", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+secID+"/reset-session", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentIdle {
		t.Fatalf("reset cos session = %d %v", status, body)
	}
	status, body = env.do(http.MethodDelete, "/api/v1/agents/"+secID, env.boss, nil)
	if status != http.StatusForbidden || body["error"].(map[string]any)["code"] != shared.CodeCoSUndeletable {
		t.Fatalf("delete cos = %d %v, want 403 COS_UNDELETABLE", status, body)
	}
}
