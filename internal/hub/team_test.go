package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestBossTeamEndpoints(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, directRoomID := env.createLeader("周", "fake", "")

	// Boss creates a niuma via the leaders endpoint.
	status, body := env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{
		"name": "开发一号", "runtime": "fake", "roleTemplate": "dev", "prompt": "负责后端",
	})
	if status != http.StatusOK {
		t.Fatalf("create worker status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	workerAgent := data["agent"].(map[string]any)
	niumaID := workerAgent["id"].(string)
	workRoomID := data["roomId"].(string)
	if workerAgent["role"] != shared.RoleNiuma || workerAgent["leaderId"] != leaderID {
		t.Fatalf("worker agent = %v", workerAgent)
	}
	if _, ok := body["data"].(map[string]any)["token"]; ok {
		t.Fatalf("boss worker create must not return the raw token")
	}

	// Boss creates a niuma through the generic agents API too (frontend rollout
	// guard reads agent.role).
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "开发二号", "role": "niuma", "leaderId": leaderID, "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /agents role=niuma status = %d body=%v", status, body)
	}
	agent2 := body["data"].(map[string]any)["agent"].(map[string]any)
	if agent2["role"] != shared.RoleNiuma || agent2["leaderId"] != leaderID {
		t.Fatalf("POST /agents niuma = %v", agent2)
	}
	// M7: all niuma of one leader share the leader's single office room.
	if room2 := body["data"].(map[string]any)["roomId"]; room2 != workRoomID {
		t.Fatalf("second niuma room = %v, want shared office %s", room2, workRoomID)
	}

	// Worker list (boss).
	status, body = env.do(http.MethodGet, "/api/v1/leaders/"+leaderID+"/workers", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("workers status = %d body=%v", status, body)
	}
	workers := body["data"].(map[string]any)["workers"].([]any)
	if len(workers) != 2 {
		t.Fatalf("workers = %v", workers)
	}
	firstWorker := workers[0].(map[string]any)
	if firstWorker["roomId"] != workRoomID || firstWorker["agent"].(map[string]any)["role"] != shared.RoleNiuma {
		t.Fatalf("worker summary = %v", firstWorker)
	}

	// Agents list filters.
	status, body = env.do(http.MethodGet, "/api/v1/agents?leaderId="+leaderID+"&role=niuma", env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["agents"].([]any)) != 2 {
		t.Fatalf("filtered agents = %d %v", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents?role=leader", env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["agents"].([]any)) != 1 {
		t.Fatalf("leader agents = %d %v", status, body)
	}

	// Office rooms are agent-only for the boss.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/rooms/" + workRoomID},
		{http.MethodGet, "/api/v1/rooms/" + workRoomID + "/messages"},
		{http.MethodPost, "/api/v1/rooms/" + workRoomID + "/messages"},
		{http.MethodPost, "/api/v1/rooms/" + workRoomID + "/close"},
	} {
		var reqBody any
		if tc.method == http.MethodPost {
			reqBody = map[string]any{"kind": "text", "text": "hi"}
		}
		status, resp := env.do(tc.method, tc.path, env.boss, reqBody)
		if status != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want 403 (work room hidden from boss)", tc.method, tc.path, status)
		}
		if resp["error"].(map[string]any)["code"] != shared.CodeForbidden {
			t.Fatalf("error = %v", resp["error"])
		}
	}
	// Boss rooms list excludes office rooms (only the leader room remains).
	status, body = env.do(http.MethodGet, "/api/v1/rooms", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("rooms status = %d", status)
	}
	rooms := body["data"].(map[string]any)["rooms"].([]any)
	if len(rooms) != 1 || rooms[0].(map[string]any)["room"].(map[string]any)["id"] != directRoomID {
		t.Fatalf("boss rooms = %v", rooms)
	}

	// Agent detail exposes role/leaderId/config/effective config/inherited.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+niumaID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("agent detail = %d %v", status, body)
	}
	detail := body["data"].(map[string]any)
	agentObj := detail["agent"].(map[string]any)
	if agentObj["role"] != shared.RoleNiuma || agentObj["leaderId"] != leaderID || agentObj["roomId"] != workRoomID {
		t.Fatalf("niuma detail = %v", agentObj)
	}
	if detail["config"] == nil || detail["effectiveConfig"] == nil {
		t.Fatalf("detail config/effectiveConfig = %v / %v", detail["config"], detail["effectiveConfig"])
	}

	// Leader config page permission aliases: PATCH stores + effective resolves.
	status, body = env.do(http.MethodPatch, "/api/v1/agents/"+leaderID+"/config", env.boss, map[string]any{
		"permissions": map[string]any{"allowWorkspaceOps": false, "maxNiuma": 3},
	})
	if status != http.StatusOK {
		t.Fatalf("patch leader config = %d %v", status, body)
	}
	leaderDetail := body["data"].(map[string]any)
	cfg := leaderDetail["config"].(map[string]any)
	perms := cfg["permissions"].(map[string]any)
	if perms["allowWorkspaceOps"] != false {
		t.Fatalf("stored permission alias = %v", perms)
	}
	eff := leaderDetail["effectiveConfig"].(map[string]any)
	effPerms := eff["permissions"].(map[string]any)
	if effPerms["allowWorkspaceOps"] != false || effPerms["maxNiuma"].(float64) != 3 {
		t.Fatalf("effective permissions = %v", effPerms)
	}

	// Start/stop reuse the generic agent endpoints for niuma.
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+niumaID+"/stop", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentStopped {
		t.Fatalf("stop niuma = %d %v", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+niumaID+"/start", env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["agent"].(map[string]any)["status"] != shared.AgentIdle {
		t.Fatalf("start niuma = %d %v", status, body)
	}
	_ = leaderToken
}

func TestBossRequirementCancelReopenEndpoints(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("周", "fake", "")
	_ = leaderID
	proj, errPayload := env.toolData(leaderToken, "project_create", map[string]any{"name": "p"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	req, errPayload := env.toolData(leaderToken, "requirement_create", map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "r",
	})
	if errPayload != nil {
		t.Fatalf("requirement_create: %v", errPayload)
	}
	reqID := req.(map[string]any)["id"].(string)

	status, body := env.do(http.MethodPost, "/api/v1/requirements/"+reqID+"/cancel", env.boss, map[string]any{"reason": "不需要了"})
	if status != http.StatusOK || body["data"].(map[string]any)["requirement"].(map[string]any)["status"] != shared.RequirementCancelled {
		t.Fatalf("cancel = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/requirements/"+reqID+"/reopen", env.boss, nil); status != http.StatusConflict {
		t.Fatalf("reopen cancelled = %d %v, want 409", status, body)
	}
	// Force accepted via store, then reopen increments the acceptance round.
	ctx := context.Background()
	before, found, err := env.store.GetRequirement(ctx, reqID)
	if err != nil || !found {
		t.Fatalf("get requirement: %v", err)
	}
	if err := env.store.SetRequirementStatus(ctx, reqID, shared.RequirementAccepted, time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set accepted: %v", err)
	}
	status, body = env.do(http.MethodPost, "/api/v1/requirements/"+reqID+"/reopen", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("reopen = %d %v", status, body)
	}
	reopened := body["data"].(map[string]any)["requirement"].(map[string]any)
	if reopened["status"] != shared.RequirementOpen || reopened["closedAt"] != nil {
		t.Fatalf("reopened = %v", reopened)
	}
	if int(reopened["acceptanceRound"].(float64)) != before.AcceptanceRound+1 {
		t.Fatalf("acceptanceRound = %v, want %d", reopened["acceptanceRound"], before.AcceptanceRound+1)
	}
}

func TestSSEFiltersWorkRoomMessages(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("周", "fake", "")
	status, body := env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{
		"name": "开发", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create worker = %d %v", status, body)
	}
	workRoomID := body["data"].(map[string]any)["roomId"].(string)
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
	br := bufio.NewReader(resp.Body)

	// Leader writes into the agent-only work room → message.created must be
	// filtered from the boss stream (lead ruling Q3).
	if _, errPayload := env.toolData(leaderToken, "room_say", map[string]any{
		"roomId": workRoomID,
		"messages": []map[string]any{
			{"kind": "text", "text": "内部沟通"},
		},
	}); errPayload != nil {
		t.Fatalf("leader room_say: %v", errPayload)
	}

	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		ev, ok := readSSEFrame(t, br, remaining)
		if !ok {
			return // no leak: timeout reached
		}
		if ev["type"] != "message.created" {
			continue
		}
		data := ev["data"].(map[string]any)
		if message, ok := data["message"].(map[string]any); ok && message["roomId"] == workRoomID {
			t.Fatalf("work-room message leaked to boss SSE: %v", ev)
		}
	}
}

var _ = strings.TrimSpace
var _ = json.Marshal

func TestConfigAuditAndRollbackEndpoints(t *testing.T) {
	env := newTestEnv(t)
	leaderID, _, _ := env.createLeader("周", "fake", "")

	if status, body := env.do(http.MethodPatch, "/api/v1/agents/"+leaderID+"/config", env.boss,
		map[string]any{"prompt": "版本一"}); status != http.StatusOK {
		t.Fatalf("patch config = %d %v", status, body)
	}
	status, body := env.do(http.MethodGet, "/api/v1/agents/"+leaderID+"/config/audits?limit=10", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("audits = %d %v", status, body)
	}
	audits := body["data"].(map[string]any)["audits"].([]any)
	if len(audits) == 0 {
		t.Fatalf("audits empty")
	}
	auditID := audits[0].(map[string]any)["id"].(string)

	status, _ = env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/config/rollback", env.boss,
		map[string]any{"auditId": auditID, "confirm": false})
	if status != http.StatusBadRequest {
		t.Fatalf("rollback without confirm = %d, want 400", status)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/config/rollback", env.boss,
		map[string]any{"auditId": auditID, "confirm": true})
	if status != http.StatusOK {
		t.Fatalf("rollback = %d %v", status, body)
	}
	cfg := body["data"].(map[string]any)["config"].(map[string]any)
	if cfg["prompt"] != "版本一" {
		t.Fatalf("rolled-back config = %v", cfg)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/agents/agent_missing/config/audits", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("unknown agent audits = %d, want 404", status)
	}
}

// TestOfficeHiddenAndSecretaryMembershipHTTP pins the M7 hub contract:
// secretary backfill into existing leader rooms, GET /agents secrecy, office
// invisibility for boss + secretary, and GET /sites principal coverage.
func TestOfficeHiddenAndSecretaryMembershipHTTP(t *testing.T) {
	env := newTestEnv(t)
	leaderID, _, leaderRoomID := env.createLeader("周", "fake", "")

	// Secretary created after the leader: POST /secretary backfills the existing
	// leader room and creates the boss room.
	status, body := env.do(http.MethodPost, "/api/v1/secretary", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("POST /secretary = %d %v", status, body)
	}
	sec := body["data"].(map[string]any)
	secAgent := sec["agent"].(map[string]any)
	secID := secAgent["id"].(string)
	secToken, _ := sec["token"].(string)
	if secAgent["role"] != shared.RoleSecretary || secID == "" || secToken == "" {
		t.Fatalf("secretary create result = %v", sec)
	}

	// The existing leader room now contains the secretary too.
	status, roomBody := env.do(http.MethodGet, "/api/v1/rooms/"+leaderRoomID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("leader room = %d %v", status, roomBody)
	}
	hasSecretary := false
	for _, raw := range roomBody["data"].(map[string]any)["members"].([]any) {
		m := raw.(map[string]any)
		if m["role"] == shared.RoleSecretary && m["agentId"] == secID {
			hasSecretary = true
		}
	}
	if !hasSecretary {
		t.Fatalf("leader room members missing secretary: %v", roomBody["data"].(map[string]any)["members"])
	}

	// GET /agents hides the singleton secretary unless ?role=secretary is asked.
	status, agentsBody := env.do(http.MethodGet, "/api/v1/agents", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("agents = %d %v", status, agentsBody)
	}
	for _, raw := range agentsBody["data"].(map[string]any)["agents"].([]any) {
		if raw.(map[string]any)["role"] == shared.RoleSecretary {
			t.Fatalf("default GET /agents leaked secretary: %v", raw)
		}
	}
	status, secAgentsBody := env.do(http.MethodGet, "/api/v1/agents?role=secretary", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("agents?role=secretary = %d %v", status, secAgentsBody)
	}
	secAgents := secAgentsBody["data"].(map[string]any)["agents"].([]any)
	if len(secAgents) != 1 || secAgents[0].(map[string]any)["id"] != secID {
		t.Fatalf("secretary agents = %v", secAgents)
	}

	// Create a niuma: it joins the leader's shared office.
	status, body = env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{
		"name": "开发", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create worker = %d %v", status, body)
	}
	niumaID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)
	officeID := body["data"].(map[string]any)["roomId"].(string)

	// Boss cannot read the office or see it in /rooms.
	if status, _ := env.do(http.MethodGet, "/api/v1/rooms/"+officeID, env.boss, nil); status != http.StatusForbidden {
		t.Fatalf("boss GET office = %d, want 403", status)
	}
	_, roomsBody := env.do(http.MethodGet, "/api/v1/rooms", env.boss, nil)
	for _, raw := range roomsBody["data"].(map[string]any)["rooms"].([]any) {
		r := raw.(map[string]any)["room"].(map[string]any)
		if r["id"] == officeID || r["kind"] == shared.RoomOffice {
			t.Fatalf("GET /rooms leaked office: %v", roomsBody)
		}
	}
	// Secretary is not an office member: its whoami room list has no office.
	who, errPayload := env.toolData(secToken, "whoami", map[string]any{})
	if errPayload != nil {
		t.Fatalf("secretary whoami error: %v", errPayload)
	}
	for _, raw := range who.(map[string]any)["rooms"].([]any) {
		if raw.(map[string]any)["kind"] == shared.RoomOffice {
			t.Fatalf("secretary whoami leaked office: %v", who)
		}
	}

	// GET /sites lists every principal: boss + secretary + leader + niuma.
	status, sitesBody := env.do(http.MethodGet, "/api/v1/sites", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /sites = %d %v", status, sitesBody)
	}
	sites := sitesBody["data"].([]any)
	siteIDs := map[string]bool{}
	for _, raw := range sites {
		site := raw.(map[string]any)
		siteIDs[site["agentId"].(string)] = true
		if site["currentRoomId"] == "" || site["room"] == nil {
			t.Fatalf("site missing room projection: %v", site)
		}
	}
	for _, want := range []string{shared.BossMemberID, secID, leaderID, niumaID} {
		if !siteIDs[want] {
			t.Fatalf("GET /sites missing principal %s: %v", want, sites)
		}
	}
}
