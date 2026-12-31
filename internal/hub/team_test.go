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

	// T6: create CoS so Boss speaking in the team room uses the CoS identity.
	status, body = env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	bossRoomID := body["data"].(map[string]any)["roomId"].(string)

	// Boss can read the team room, list it, and post as CoS; close remains BAD_ARG.
	if status, body := env.do(http.MethodGet, "/api/v1/rooms/"+workRoomID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("Boss GET office = %d %v, want 200", status, body)
	}
	if status, body := env.do(http.MethodGet, "/api/v1/rooms/"+workRoomID+"/messages", env.boss, nil); status != http.StatusOK {
		t.Fatalf("Boss GET office messages = %d %v, want 200", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+workRoomID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"hi"},
	})
	if status != http.StatusOK {
		t.Fatalf("Boss POST office message = %d %v, want 200", status, body)
	}
	posted := body["data"].(map[string]any)["message"].(map[string]any)
	if posted["authorId"] != "cos" || posted["authorKind"] != shared.AuthorCoS || posted["bossAuthored"] != true {
		t.Fatalf("Boss office message = %v, want cos author + bossAuthored", posted)
	}
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+workRoomID+"/close", env.boss, nil)
	if status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != shared.CodeBadArg {
		t.Fatalf("POST office close = %d %v, want 400 BAD_ARG", status, body)
	}
	// Boss rooms list includes leader, office and CoS Chat rooms.
	status, body = env.do(http.MethodGet, "/api/v1/rooms", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("rooms status = %d", status)
	}
	rooms := body["data"].(map[string]any)["rooms"].([]any)
	roomIDs := map[string]bool{}
	for _, raw := range rooms {
		room := raw.(map[string]any)["room"].(map[string]any)
		roomIDs[room["id"].(string)] = true
	}
	for _, want := range []string{directRoomID, workRoomID, bossRoomID} {
		if !roomIDs[want] {
			t.Fatalf("boss rooms missing %s: %v", want, roomIDs)
		}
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

func TestBossIssueCancelReopenEndpoints(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("周", "fake", "")
	_ = leaderID
	proj, errPayload := env.createProjectAsBoss(map[string]any{"name": "p"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	req, errPayload := env.issueCreateLegacy(leaderToken, map[string]any{
		"projectId": proj.(map[string]any)["id"], "title": "r",
	})
	if errPayload != nil {
		t.Fatalf("issue_create: %v", errPayload)
	}
	reqID := req.(map[string]any)["id"].(string)

	status, body := env.do(http.MethodPost, "/api/v1/issues/"+reqID+"/cancel", env.boss, map[string]any{"reason": "不需要了"})
	if status != http.StatusOK || body["data"].(map[string]any)["issue"].(map[string]any)["status"] != shared.IssueCancelled {
		t.Fatalf("cancel = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/issues/"+reqID+"/reopen", env.boss, nil); status != http.StatusOK ||
		body["data"].(map[string]any)["issue"].(map[string]any)["status"] != shared.IssueReady {
		t.Fatalf("reopen cancelled = %d %v, want 200 ready", status, body)
	}
	// Force accepted via store, then reopen increments the acceptance round.
	ctx := context.Background()
	before, found, err := env.store.GetIssue(ctx, reqID)
	if err != nil || !found {
		t.Fatalf("get issue: %v", err)
	}
	if err := env.store.SetIssueStatus(ctx, reqID, shared.IssueAccepted, time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set accepted: %v", err)
	}
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+reqID+"/reopen", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("reopen = %d %v", status, body)
	}
	reopened := body["data"].(map[string]any)["issue"].(map[string]any)
	if reopened["status"] != shared.IssueReady || reopened["closedAt"] != nil {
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

	// Leader writes into the team room → T6 exposes message.created on the
	// boss SSE stream.
	if _, errPayload := env.toolData(leaderToken, "room_say", map[string]any{
		"roomId": workRoomID,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"内部沟通"}},
		},
	}); errPayload != nil {
		t.Fatalf("leader room_say: %v", errPayload)
	}

	sawOffice := false
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		ev, ok := readSSEFrame(t, br, remaining)
		if !ok {
			break
		}
		if ev["type"] != "message.created" {
			continue
		}
		data := ev["data"].(map[string]any)
		if message, ok := data["message"].(map[string]any); ok && message["roomId"] == workRoomID {
			sawOffice = true
			break
		}
	}
	if !sawOffice {
		t.Fatalf("work-room message.created not delivered to boss SSE")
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

// TestOfficeHiddenAndCoSMembershipHTTP pins the M7 hub contract:
// cos backfill into existing leader rooms, GET /agents secrecy, office
// invisibility for boss + cos, and GET /sites principal coverage.
func TestOfficeHiddenAndCoSMembershipHTTP(t *testing.T) {
	env := newTestEnv(t)
	leaderID, _, leaderRoomID := env.createLeader("周", "fake", "")

	// CoS created after the leader: POST /cos backfills the existing
	// leader room and creates the boss room.
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
	}
	sec := body["data"].(map[string]any)
	secAgent := sec["agent"].(map[string]any)
	secID := secAgent["id"].(string)
	secToken, _ := sec["token"].(string)
	if secAgent["role"] != shared.RoleCoS || secID == "" || secToken == "" {
		t.Fatalf("cos create result = %v", sec)
	}

	// The existing leader room now contains the cos too.
	status, roomBody := env.do(http.MethodGet, "/api/v1/rooms/"+leaderRoomID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("leader room = %d %v", status, roomBody)
	}
	hasCoS := false
	for _, raw := range roomBody["data"].(map[string]any)["members"].([]any) {
		m := raw.(map[string]any)
		if m["role"] == shared.RoleCoS && m["agentId"] == secID {
			hasCoS = true
		}
	}
	if !hasCoS {
		t.Fatalf("leader room members missing cos: %v", roomBody["data"].(map[string]any)["members"])
	}

	// GET /agents hides the singleton cos unless ?role=cos is asked.
	status, agentsBody := env.do(http.MethodGet, "/api/v1/agents", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("agents = %d %v", status, agentsBody)
	}
	for _, raw := range agentsBody["data"].(map[string]any)["agents"].([]any) {
		if raw.(map[string]any)["role"] == shared.RoleCoS {
			t.Fatalf("default GET /agents leaked cos: %v", raw)
		}
	}
	status, secAgentsBody := env.do(http.MethodGet, "/api/v1/agents?role=cos", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("agents?role=cos = %d %v", status, secAgentsBody)
	}
	secAgents := secAgentsBody["data"].(map[string]any)["agents"].([]any)
	if len(secAgents) != 1 || secAgents[0].(map[string]any)["id"] != secID {
		t.Fatalf("cos agents = %v", secAgents)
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

	// T6: Boss can read the office and see it in /rooms.
	if status, body := env.do(http.MethodGet, "/api/v1/rooms/"+officeID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("boss GET office = %d %v, want 200", status, body)
	}
	if status, body := env.do(http.MethodGet, "/api/v1/rooms/"+officeID+"/messages", env.boss, nil); status != http.StatusOK {
		t.Fatalf("boss GET office messages = %d %v, want 200", status, body)
	}
	_, roomsBody := env.do(http.MethodGet, "/api/v1/rooms", env.boss, nil)
	hasOffice := false
	for _, raw := range roomsBody["data"].(map[string]any)["rooms"].([]any) {
		r := raw.(map[string]any)["room"].(map[string]any)
		if r["id"] == officeID && r["kind"] == shared.RoomOffice {
			hasOffice = true
		}
	}
	if !hasOffice {
		t.Fatalf("GET /rooms missing office %s: %v", officeID, roomsBody)
	}
	// CoS is not an office member: its whoami room list has no office.
	who, errPayload := env.toolData(secToken, "whoami", map[string]any{})
	if errPayload != nil {
		t.Fatalf("cos whoami error: %v", errPayload)
	}
	for _, raw := range who.(map[string]any)["rooms"].([]any) {
		if raw.(map[string]any)["kind"] == shared.RoomOffice {
			t.Fatalf("cos whoami leaked office: %v", who)
		}
	}

	// GET /sites lists every agent principal: cos + leader + niuma (no Boss).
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
	if siteIDs[shared.BossMemberID] {
		t.Fatalf("GET /sites included Boss: %v", sites)
	}
	for _, want := range []string{secID, leaderID, niumaID} {
		if !siteIDs[want] {
			t.Fatalf("GET /sites missing principal %s: %v", want, sites)
		}
	}
}
