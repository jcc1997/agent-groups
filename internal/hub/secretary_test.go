package hub

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/token"
)

// ----- M7 (B2) HTTP: secretary / sites / agent lifecycle -----

func TestSecretaryHTTPNotFoundAuthAndCreate(t *testing.T) {
	env := newTestEnv(t)

	// Auth: every new endpoint requires the boss token.
	for _, path := range []string{"/api/v1/secretary", "/api/v1/sites"} {
		status, body := env.do(http.MethodGet, path, "", nil)
		if status != http.StatusUnauthorized {
			t.Fatalf("GET %s without token = %d %v, want 401", path, status, body)
		}
		if code := errCodeOf(body); code != shared.CodeUnauthorized {
			t.Fatalf("GET %s unauthenticated error code = %q, want UNAUTHORIZED", path, code)
		}
	}

	// Before creation: 404 SECRETARY_NOT_CREATED (never auto-created).
	status, body := env.do(http.MethodGet, "/api/v1/secretary", env.boss, nil)
	if status != http.StatusNotFound {
		t.Fatalf("GET /secretary before create = %d %v, want 404", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeSecretaryNotCreated {
		t.Fatalf("GET /secretary error code = %q, want SECRETARY_NOT_CREATED", code)
	}

	// Existing instance: a leader exists before the secretary (leader room,
	// office, boss site on the leader room).
	leaderID, leaderToken, leaderRoom := env.createLeader("Leader A", "dsh", "model-a")

	// Agent tokens cannot use the boss control plane.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/secretary"},
		{http.MethodPost, "/api/v1/secretary"},
		{http.MethodGet, "/api/v1/sites"},
	} {
		status, body := env.do(tc.method, tc.path, leaderToken, map[string]any{"runtime": "dsh"})
		if status != http.StatusForbidden {
			t.Fatalf("%s %s with agent token = %d %v, want 403", tc.method, tc.path, status, body)
		}
		if code := errCodeOf(body); code != shared.CodeForbidden {
			t.Fatalf("%s %s agent-token error code = %q, want FORBIDDEN", tc.method, tc.path, code)
		}
	}

	// POST /secretary: one-time create with defaults.
	status, body = env.do(http.MethodPost, "/api/v1/secretary", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /secretary = %d %v", status, body)
	}
	data := dataOf(t, body)
	agent := data["agent"].(map[string]any)
	if agent["id"] != "secretary" || agent["role"] != shared.RoleSecretary || agent["name"] != "Old Humpy" {
		t.Fatalf("created secretary agent = %v", agent)
	}
	if agent["status"] != shared.AgentCreated {
		t.Fatalf("POST /secretary status = %v, want created (no auto start)", agent["status"])
	}
	rawToken, _ := data["token"].(string)
	if rawToken == "" {
		t.Fatalf("POST /secretary token missing: %v", data)
	}
	bossRoomID, _ := data["roomId"].(string)
	if bossRoomID == "" || data["currentRoomId"] != bossRoomID {
		t.Fatalf("POST /secretary roomId/currentRoomId = %v/%v", data["roomId"], data["currentRoomId"])
	}
	if skills, ok := data["skills"].([]any); !ok || len(skills) != 1 || skills[0] != "boss-communication" {
		t.Fatalf("POST /secretary skills = %v, want [boss-communication]", data["skills"])
	}
	if data["config"] == nil || data["effectiveConfig"] == nil {
		t.Fatalf("POST /secretary missing config projections: %v", data)
	}
	if _, has := data["prompt"]; !has {
		t.Fatalf("POST /secretary missing prompt field: %v", data)
	}

	// The returned raw token is a real per-agent bearer token bound to the
	// secretary (not the boss token) and authenticates /mcp.
	info, revoked, found, err := env.store.LookupTokenAny(t.Context(), token.Hash(rawToken))
	if err != nil || !found || revoked {
		t.Fatalf("secretary token lookup: found=%v revoked=%v err=%v", found, revoked, err)
	}
	if info.Kind != token.KindAgent || info.AgentID != "secretary" {
		t.Fatalf("secretary token identity = %+v", info)
	}
	if resp := env.mcpCall(rawToken, "tools/list", map[string]any{}); resp == nil {
		t.Fatalf("secretary token could not call /mcp")
	}

	// Boss room: kind=boss, members boss + secretary, sites at boss room.
	room, ok, err := env.store.GetRoom(t.Context(), bossRoomID)
	if err != nil || !ok || room.Kind != shared.RoomBoss {
		t.Fatalf("boss room = %+v ok=%v err=%v", room, ok, err)
	}
	members, _ := env.store.RoomMembers(t.Context(), bossRoomID)
	if len(members) != 2 {
		t.Fatalf("boss room members = %+v, want boss+secretary", members)
	}
	for _, pid := range []string{shared.BossMemberID, "secretary"} {
		site, has, serr := env.store.GetSite(t.Context(), pid)
		if serr != nil || !has || site.CurrentRoomID != bossRoomID {
			t.Fatalf("site %s = %+v has=%v err=%v, want boss room %s", pid, site, has, serr, bossRoomID)
		}
	}
	// The existing leader room was backfilled with the secretary.
	if _, isMember, merr := env.store.GetRoomMemberByAgent(t.Context(), leaderRoom, "secretary"); merr != nil || !isMember {
		t.Fatalf("secretary not backfilled into existing leader room (member=%v err=%v)", isMember, merr)
	}

	// Duplicate POST → 409 SECRETARY_EXISTS.
	status, body = env.do(http.MethodPost, "/api/v1/secretary", env.boss, map[string]any{"runtime": "dsh"})
	if status != http.StatusConflict {
		t.Fatalf("duplicate POST /secretary = %d %v, want 409", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeSecretaryExists {
		t.Fatalf("duplicate POST /secretary error code = %q, want SECRETARY_EXISTS", code)
	}

	// GET /secretary: full projection, never a token/secret.
	status, body = env.do(http.MethodGet, "/api/v1/secretary", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /secretary = %d %v", status, body)
	}
	infoData := dataOf(t, body)
	if infoData["agent"].(map[string]any)["id"] != "secretary" {
		t.Fatalf("GET /secretary agent = %v", infoData["agent"])
	}
	if infoData["roomId"] != bossRoomID || infoData["currentRoomId"] != bossRoomID {
		t.Fatalf("GET /secretary rooms = %v / %v, want %s", infoData["roomId"], infoData["currentRoomId"], bossRoomID)
	}
	if cr, ok := infoData["currentRoom"].(map[string]any); !ok || cr["id"] != bossRoomID || cr["kind"] != shared.RoomBoss {
		t.Fatalf("GET /secretary currentRoom = %v", infoData["currentRoom"])
	}
	if _, has := infoData["token"]; has {
		t.Fatalf("GET /secretary leaked token field: %v", infoData)
	}
	if strings.Contains(mustJSON(t, body), rawToken) {
		t.Fatalf("GET /secretary response contains the raw agent token")
	}
	if infoData["effectiveConfig"] == nil || infoData["config"] == nil {
		t.Fatalf("GET /secretary missing config projections")
	}

	// GET /sites: array of every principal (boss, secretary, leader).
	status, body = env.do(http.MethodGet, "/api/v1/sites", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /sites = %d %v", status, body)
	}
	sites, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("GET /sites data = %T, want array: %v", body["data"], body["data"])
	}
	if len(sites) != 3 {
		t.Fatalf("GET /sites entries = %d, want boss+secretary+leader: %v", len(sites), sites)
	}
	first := sites[0].(map[string]any)
	second := sites[1].(map[string]any)
	third := sites[2].(map[string]any)
	if first["agentId"] != shared.BossMemberID || first["role"] != shared.RoleBoss || first["currentRoomId"] != bossRoomID {
		t.Fatalf("sites[0] = %v, want boss in boss room", first)
	}
	if second["agentId"] != "secretary" || second["role"] != shared.RoleSecretary || second["currentRoomId"] != bossRoomID {
		t.Fatalf("sites[1] = %v, want secretary in boss room", second)
	}
	if secRoom, ok := second["room"].(map[string]any); !ok || secRoom["id"] != bossRoomID || secRoom["kind"] != shared.RoomBoss {
		t.Fatalf("sites[1].room = %v", second["room"])
	}
	if third["agentId"] != leaderID || third["role"] != shared.RoleLeader || third["currentRoomId"] != leaderRoom {
		t.Fatalf("sites[2] = %v, want leader in leader room", third)
	}

	// GET /agents excludes the secretary; ?role=secretary returns it; detail
	// is readable for the secretary; POST /agents refuses role=secretary.
	status, body = env.do(http.MethodGet, "/api/v1/agents", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /agents = %d %v", status, body)
	}
	agents := body["data"].(map[string]any)["agents"].([]any)
	if len(agents) != 1 || agents[0].(map[string]any)["id"] != leaderID {
		t.Fatalf("GET /agents = %v, want only leader %s (secretary excluded)", agents, leaderID)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents?role=secretary", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /agents?role=secretary = %d %v", status, body)
	}
	secAgents := body["data"].(map[string]any)["agents"].([]any)
	if len(secAgents) != 1 || secAgents[0].(map[string]any)["id"] != "secretary" {
		t.Fatalf("GET /agents?role=secretary = %v", secAgents)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents/secretary", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /agents/secretary = %d %v", status, body)
	}
	secDetail := body["data"].(map[string]any)
	if secDetail["agent"].(map[string]any)["role"] != shared.RoleSecretary {
		t.Fatalf("GET /agents/secretary detail = %v", secDetail)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"runtime": "dsh", "model": "m", "provider": "p", "role": "secretary",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("POST /agents role=secretary = %d %v, want 400", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeBadArg {
		t.Fatalf("POST /agents role=secretary error code = %q, want BAD_ARG", code)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"runtime": "dsh", "model": "m", "provider": "p", "slug": "secretary",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("POST /agents slug=secretary = %d %v, want 400", status, body)
	}

	// GET /rooms hides the office room; office is unreadable for the boss.
	office, hasOffice, oerr := env.store.OfficeRoomForLeader(t.Context(), leaderID)
	if oerr != nil || !hasOffice {
		t.Fatalf("leader has no office room: has=%v err=%v", hasOffice, oerr)
	}
	status, body = env.do(http.MethodGet, "/api/v1/rooms", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /rooms = %d %v", status, body)
	}
	rooms := body["data"].(map[string]any)["rooms"].([]any)
	roomIDs := map[string]bool{}
	for _, raw := range rooms {
		r := raw.(map[string]any)["room"].(map[string]any)
		rid := r["id"].(string)
		roomIDs[rid] = true
		if r["kind"] == shared.RoomOffice || rid == office.ID {
			t.Fatalf("GET /rooms leaked office room: %v", r)
		}
	}
	if !roomIDs[bossRoomID] || !roomIDs[leaderRoom] {
		t.Fatalf("GET /rooms missing boss/leader rooms: %v", roomIDs)
	}
	if status, body := env.do(http.MethodGet, "/api/v1/rooms/"+office.ID, env.boss, nil); status != http.StatusForbidden {
		t.Fatalf("GET /rooms/office = %d %v, want 403", status, body)
	}
}

func TestSecretaryHTTPRestartResetDelete(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("Leader A", "dsh", "model-a")
	status, body := env.do(http.MethodPost, "/api/v1/secretary", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /secretary = %d %v", status, body)
	}

	// Agent tokens are not allowed on lifecycle endpoints.
	for _, path := range []string{
		"/api/v1/agents/" + leaderID + "/restart",
		"/api/v1/agents/" + leaderID + "/reset-session",
	} {
		if status, body := env.do(http.MethodPost, path, leaderToken, map[string]any{}); status != http.StatusForbidden {
			t.Fatalf("POST %s with agent token = %d %v, want 403", path, status, body)
		}
	}
	if status, _ := env.do(http.MethodDelete, "/api/v1/agents/"+leaderID, leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("DELETE agent with agent token = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/restart", "", map[string]any{}); status != http.StatusUnauthorized {
		t.Fatalf("POST restart without token = %d, want 401", status)
	}

	// Restart: stop → start; returns the updated agent detail.
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/restart", env.boss, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("POST restart = %d %v", status, body)
	}
	detail := dataOf(t, body)
	agent := detail["agent"].(map[string]any)
	if agent["id"] != leaderID || agent["status"] != shared.AgentIdle {
		t.Fatalf("restart detail agent = %v, want idle", agent)
	}
	if _, spawned := env.rt.spawns[leaderID]; !spawned {
		t.Fatalf("restart did not spawn the runtime for %s", leaderID)
	}

	// Reset session: clears the persisted session id and restarts a running
	// agent; returns the updated detail.
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/reset-session", env.boss, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("POST reset-session = %d %v", status, body)
	}
	detail = dataOf(t, body)
	agent = detail["agent"].(map[string]any)
	if agent["id"] != leaderID || agent["status"] != shared.AgentIdle {
		t.Fatalf("reset-session detail agent = %v, want idle", agent)
	}
	if sid, _ := agent["sessionId"].(string); sid != "" {
		t.Fatalf("sessionId after reset-session = %q, want cleared", sid)
	}

	// Restart / reset on the secretary itself.
	if status, body := env.do(http.MethodPost, "/api/v1/agents/secretary/restart", env.boss, map[string]any{}); status != http.StatusOK {
		t.Fatalf("POST restart secretary = %d %v", status, body)
	} else if got := dataOf(t, body)["agent"].(map[string]any); got["status"] != shared.AgentIdle || got["role"] != shared.RoleSecretary {
		t.Fatalf("secretary restart detail = %v", got)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/agents/secretary/reset-session", env.boss, map[string]any{}); status != http.StatusOK {
		t.Fatalf("POST reset-session secretary = %d %v", status, body)
	} else if got := dataOf(t, body)["agent"].(map[string]any); got["status"] != shared.AgentIdle {
		t.Fatalf("secretary reset-session detail = %v", got)
	}

	// Missing agents → 404 for all lifecycle endpoints.
	if status, _ := env.do(http.MethodPost, "/api/v1/agents/nope/restart", env.boss, map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("POST restart missing = %d, want 404", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/agents/nope/reset-session", env.boss, map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("POST reset-session missing = %d, want 404", status)
	}
	if status, _ := env.do(http.MethodDelete, "/api/v1/agents/nope", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("DELETE missing agent = %d, want 404", status)
	}

	// Secretary is undeletable → 403 SECRETARY_UNDELETABLE.
	status, body = env.do(http.MethodDelete, "/api/v1/agents/secretary", env.boss, nil)
	if status != http.StatusForbidden {
		t.Fatalf("DELETE secretary = %d %v, want 403", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeSecretaryUndeletable {
		t.Fatalf("DELETE secretary error code = %q, want SECRETARY_UNDELETABLE", code)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/secretary", env.boss, nil); status != http.StatusOK {
		t.Fatalf("secretary unreadable after rejected delete: %d", status)
	}

	// Ordinary agent: soft archive (stop + revoke token + status archived).
	status, body = env.do(http.MethodDelete, "/api/v1/agents/"+leaderID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("DELETE agent = %d %v", status, body)
	}
	delData := dataOf(t, body)
	if delData["deleted"] != true {
		t.Fatalf("DELETE agent data = %v, want deleted:true", delData)
	}
	if got := delData["agent"].(map[string]any)["status"]; got != shared.AgentArchived {
		t.Fatalf("DELETE agent status = %v, want archived", got)
	}
	// Row stays readable for history; the agent token is revoked.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+leaderID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET archived agent = %d %v, want 200 (soft archive)", status, body)
	}
	if got := dataOf(t, body)["agent"].(map[string]any)["status"]; got != shared.AgentArchived {
		t.Fatalf("archived agent status = %v", got)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/restart", env.boss, map[string]any{}); status != http.StatusConflict {
		t.Fatalf("restart archived agent = %d %v, want 409", status, body)
	}
}

func TestSecretaryHTTPSitesAndSSEEvents(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, leaderRoom := env.createLeader("Leader A", "dsh", "model-a")

	// Open the boss SSE stream before triggering events.
	req, err := http.NewRequest(http.MethodGet, env.server.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)
	time.Sleep(120 * time.Millisecond) // let the handler subscribe to the bus

	// 1) POST /secretary moves boss + secretary to the boss room → site.changed.
	status, body := env.do(http.MethodPost, "/api/v1/secretary", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /secretary = %d %v", status, body)
	}
	bossRoomID := dataOf(t, body)["roomId"].(string)
	seenBoss, seenSec := false, false
	deadline := time.Now().Add(3 * time.Second)
	for (!seenBoss || !seenSec) && time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != "site.changed" {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		if data["currentRoomId"] != bossRoomID {
			continue
		}
		if data["agentId"] == shared.BossMemberID && data["reason"] == "room_enter" {
			seenBoss = true
		}
		if data["agentId"] == "secretary" && data["role"] == shared.RoleSecretary && data["reason"] == "room_enter" {
			seenSec = true
		}
	}
	if !seenBoss || !seenSec {
		t.Fatalf("SSE site.changed for boss/secretary not delivered (boss=%v secretary=%v)", seenBoss, seenSec)
	}

	// 2) Approval card in the leader room + boss decision → message.updated.
	if _, toolErr := env.toolData(leaderToken, "room_say", map[string]any{
		"roomId": "",
		"messages": []map[string]any{
			{"kind": "approval_request", "text": "审批", "data": map[string]any{"action": "deploy"}},
		},
	}); toolErr != nil {
		t.Fatalf("room_say approval_request: %v", toolErr)
	}
	_, msgsBody := env.do(http.MethodGet, "/api/v1/rooms/"+leaderRoom+"/messages?afterSeq=0", env.boss, nil)
	var cardID string
	for _, raw := range msgsBody["data"].(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["kind"] == shared.MessageApprovalRequest {
			cardID = m["id"].(string)
		}
	}
	if cardID == "" {
		t.Fatalf("approval card message not found in leader room: %v", msgsBody)
	}
	if status, decBody := env.do(http.MethodPost, "/api/v1/rooms/"+leaderRoom+"/messages", env.boss, map[string]any{
		"kind": "decision", "data": map[string]any{"refMessageId": cardID, "decision": "approved"},
	}); status != http.StatusOK {
		t.Fatalf("decision POST = %d %v", status, decBody)
	}
	seenUpdated := false
	deadline = time.Now().Add(3 * time.Second)
	for !seenUpdated && time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != "message.updated" {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		msg, _ := data["message"].(map[string]any)
		card, _ := msg["card"].(map[string]any)
		if msg["id"] == cardID && card["kind"] == shared.CardApproval && card["status"] == shared.CardApproved {
			seenUpdated = true
		}
	}
	if !seenUpdated {
		t.Fatalf("SSE message.updated (approval approved) not delivered")
	}

	// 3) Meeting created via boss HTTP → meeting.updated over SSE.
	status, meetBody := env.do(http.MethodPost, "/api/v1/meetings", env.boss, map[string]any{
		"title": "Sync", "participantIds": []string{leaderID},
	})
	if status != http.StatusOK {
		t.Fatalf("POST /meetings = %d %v", status, meetBody)
	}
	meetingID := dataOf(t, meetBody)["meetingId"].(string)
	seenMeeting := false
	deadline = time.Now().Add(3 * time.Second)
	for !seenMeeting && time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != "meeting.updated" {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		m, _ := data["meeting"].(map[string]any)
		if m["id"] == meetingID && m["status"] == shared.MeetingOpen {
			seenMeeting = true
		}
	}
	if !seenMeeting {
		t.Fatalf("SSE meeting.updated (created) not delivered")
	}

	// 4) SSE must not leak office-room events: a niuma's office message stays
	// hidden from the boss stream, while the same stream remains usable.
	niumaRes, nerr := env.app.CreateNiuma(t.Context(), leaderID, shared.WorkerCreateInput{
		Name: "Niuma A", Runtime: "dsh", Prompt: "work",
	}, shared.BossMemberID)
	if nerr != nil {
		t.Fatalf("CreateNiuma: %v", nerr)
	}
	officeID := niumaRes.RoomID
	if _, toolErr := env.toolData(niumaRes.Token, "room_say", map[string]any{
		"roomId": officeID, "text": "secret office chatter",
	}); toolErr != nil {
		t.Fatalf("niuma room_say in office: %v", toolErr)
	}
	// Verify the office message did not arrive on the boss SSE stream (bounded
	// read: the next event must not be an office message).
	ev, ok := readSSEFrame(t, br, 300*time.Millisecond)
	if ok {
		data, _ := ev["data"].(map[string]any)
		if data["roomId"] == officeID {
			t.Fatalf("office event leaked to boss SSE: %v", ev)
		}
		msg, _ := data["message"].(map[string]any)
		if msg != nil && msg["roomId"] == officeID {
			t.Fatalf("office message event leaked to boss SSE: %v", ev)
		}
	}
}

// ----- test helpers -----

func dataOf(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	if body["ok"] != true {
		t.Fatalf("response not ok: %v", body)
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("response data is %T, want object: %v", body["data"], body["data"])
	}
	return data
}

func errCodeOf(body map[string]any) string {
	errObj, _ := body["error"].(map[string]any)
	code, _ := errObj["code"].(string)
	return code
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}
