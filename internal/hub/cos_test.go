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

// ----- M7 (B2) HTTP: cos / sites / agent lifecycle -----

func TestCoSHTTPNotFoundAuthAndCreate(t *testing.T) {
	env := newTestEnv(t)

	// Auth: every new endpoint requires the boss token.
	for _, path := range []string{"/api/v1/cos", "/api/v1/sites"} {
		status, body := env.do(http.MethodGet, path, "", nil)
		if status != http.StatusUnauthorized {
			t.Fatalf("GET %s without token = %d %v, want 401", path, status, body)
		}
		if code := errCodeOf(body); code != shared.CodeUnauthorized {
			t.Fatalf("GET %s unauthenticated error code = %q, want UNAUTHORIZED", path, code)
		}
	}

	// Before creation: 404 COS_NOT_CREATED (never auto-created).
	status, body := env.do(http.MethodGet, "/api/v1/cos", env.boss, nil)
	if status != http.StatusNotFound {
		t.Fatalf("GET /cos before create = %d %v, want 404", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeCoSNotCreated {
		t.Fatalf("GET /cos error code = %q, want COS_NOT_CREATED", code)
	}

	// Existing instance: a leader exists before the cos (leader room, office;
	// Boss has no site row).
	leaderID, leaderToken, leaderRoom := env.createLeader("Leader A", "dsh", "model-a")

	// Agent tokens cannot use the boss control plane.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/cos"},
		{http.MethodPost, "/api/v1/cos"},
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

	// POST /cos: one-time create with defaults.
	status, body = env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
	}
	data := dataOf(t, body)
	agent := data["agent"].(map[string]any)
	if agent["id"] != "cos" || agent["role"] != shared.RoleCoS || agent["name"] != "Old Humpy" {
		t.Fatalf("created cos agent = %v", agent)
	}
	if agent["status"] != shared.AgentCreated {
		t.Fatalf("POST /cos status = %v, want created (no auto start)", agent["status"])
	}
	rawToken, _ := data["token"].(string)
	if rawToken == "" {
		t.Fatalf("POST /cos token missing: %v", data)
	}
	bossRoomID, _ := data["roomId"].(string)
	if bossRoomID == "" || data["currentRoomId"] != bossRoomID {
		t.Fatalf("POST /cos roomId/currentRoomId = %v/%v", data["roomId"], data["currentRoomId"])
	}
	if skills, ok := data["skills"].([]any); !ok || len(skills) != 5 ||
		strings.Join([]string{skills[0].(string), skills[1].(string), skills[2].(string), skills[3].(string), skills[4].(string)}, ",") != "chat-requirements,kickoff-project,review-frame,show-boss-page,talk-to-leaders" {
		t.Fatalf("POST /cos skills = %v, want five CoS defaults", data["skills"])
	}
	if data["config"] == nil || data["effectiveConfig"] == nil {
		t.Fatalf("POST /cos missing config projections: %v", data)
	}
	if _, has := data["prompt"]; !has {
		t.Fatalf("POST /cos missing prompt field: %v", data)
	}

	// The returned raw token is a real per-agent bearer token bound to the
	// cos (not the boss token) and authenticates /mcp.
	info, revoked, found, err := env.store.LookupTokenAny(t.Context(), token.Hash(rawToken))
	if err != nil || !found || revoked {
		t.Fatalf("cos token lookup: found=%v revoked=%v err=%v", found, revoked, err)
	}
	if info.Kind != token.KindAgent || info.AgentID != "cos" {
		t.Fatalf("cos token identity = %+v", info)
	}
	if resp := env.mcpCall(rawToken, "tools/list", map[string]any{}); resp == nil {
		t.Fatalf("cos token could not call /mcp")
	}

	// Boss room / CoS Chat: kind=boss, members boss + cos. Boss has no site
	// row; the cos is fixed in CoS Chat (boss room).
	room, ok, err := env.store.GetRoom(t.Context(), bossRoomID)
	if err != nil || !ok || room.Kind != shared.RoomBoss {
		t.Fatalf("boss room = %+v ok=%v err=%v", room, ok, err)
	}
	members, _ := env.store.RoomMembers(t.Context(), bossRoomID)
	if len(members) != 2 {
		t.Fatalf("boss room members = %+v, want boss+cos", members)
	}
	if _, has, serr := env.store.GetSite(t.Context(), shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row: has=%v err=%v, want none", has, serr)
	}
	if site, has, serr := env.store.GetSite(t.Context(), "cos"); serr != nil || !has || site.CurrentRoomID != bossRoomID {
		t.Fatalf("cos site = %+v has=%v err=%v, want CoS Chat %s", site, has, serr, bossRoomID)
	}
	// The existing leader room was backfilled with the cos.
	if _, isMember, merr := env.store.GetRoomMemberByAgent(t.Context(), leaderRoom, "cos"); merr != nil || !isMember {
		t.Fatalf("cos not backfilled into existing leader room (member=%v err=%v)", isMember, merr)
	}

	// Duplicate POST → 409 COS_EXISTS.
	status, body = env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "dsh"})
	if status != http.StatusConflict {
		t.Fatalf("duplicate POST /cos = %d %v, want 409", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeCoSExists {
		t.Fatalf("duplicate POST /cos error code = %q, want COS_EXISTS", code)
	}

	// GET /cos: full projection, never a token/secret.
	status, body = env.do(http.MethodGet, "/api/v1/cos", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /cos = %d %v", status, body)
	}
	infoData := dataOf(t, body)
	if infoData["agent"].(map[string]any)["id"] != "cos" {
		t.Fatalf("GET /cos agent = %v", infoData["agent"])
	}
	if infoData["roomId"] != bossRoomID || infoData["currentRoomId"] != bossRoomID {
		t.Fatalf("GET /cos rooms = %v / %v, want %s", infoData["roomId"], infoData["currentRoomId"], bossRoomID)
	}
	if cr, ok := infoData["currentRoom"].(map[string]any); !ok || cr["id"] != bossRoomID || cr["kind"] != shared.RoomBoss {
		t.Fatalf("GET /cos currentRoom = %v", infoData["currentRoom"])
	}
	if _, has := infoData["token"]; has {
		t.Fatalf("GET /cos leaked token field: %v", infoData)
	}
	if strings.Contains(mustJSON(t, body), rawToken) {
		t.Fatalf("GET /cos response contains the raw agent token")
	}
	if infoData["effectiveConfig"] == nil || infoData["config"] == nil {
		t.Fatalf("GET /cos missing config projections")
	}

	// GET /sites: every agent principal (cos, leader; Boss has no site).
	status, body = env.do(http.MethodGet, "/api/v1/sites", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /sites = %d %v", status, body)
	}
	sites, ok := body["data"].([]any)
	if !ok {
		t.Fatalf("GET /sites data = %T, want array: %v", body["data"], body["data"])
	}
	if len(sites) != 2 {
		t.Fatalf("GET /sites entries = %d, want cos+leader: %v", len(sites), sites)
	}
	first := sites[0].(map[string]any)
	second := sites[1].(map[string]any)
	if first["agentId"] != "cos" || first["role"] != shared.RoleCoS || first["currentRoomId"] != bossRoomID {
		t.Fatalf("sites[0] = %v, want cos in CoS Chat %s", first, bossRoomID)
	}
	if secRoom, ok := first["room"].(map[string]any); !ok || secRoom["id"] != bossRoomID || secRoom["kind"] != shared.RoomBoss {
		t.Fatalf("sites[0].room = %v", first["room"])
	}
	if second["agentId"] != leaderID || second["role"] != shared.RoleLeader || second["currentRoomId"] != leaderRoom {
		t.Fatalf("sites[1] = %v, want leader in leader room", second)
	}
	for _, raw := range sites {
		if raw.(map[string]any)["agentId"] == shared.BossMemberID {
			t.Fatalf("GET /sites included Boss: %v", sites)
		}
	}

	// GET /agents excludes the cos; ?role=cos returns it; detail
	// is readable for the cos; POST /agents refuses role=cos.
	status, body = env.do(http.MethodGet, "/api/v1/agents", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /agents = %d %v", status, body)
	}
	agents := body["data"].(map[string]any)["agents"].([]any)
	if len(agents) != 1 || agents[0].(map[string]any)["id"] != leaderID {
		t.Fatalf("GET /agents = %v, want only leader %s (cos excluded)", agents, leaderID)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents?role=cos", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /agents?role=cos = %d %v", status, body)
	}
	secAgents := body["data"].(map[string]any)["agents"].([]any)
	if len(secAgents) != 1 || secAgents[0].(map[string]any)["id"] != "cos" {
		t.Fatalf("GET /agents?role=cos = %v", secAgents)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents/cos", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /agents/cos = %d %v", status, body)
	}
	secDetail := body["data"].(map[string]any)
	if secDetail["agent"].(map[string]any)["role"] != shared.RoleCoS {
		t.Fatalf("GET /agents/cos detail = %v", secDetail)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"runtime": "dsh", "model": "m", "provider": "p", "role": "cos",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("POST /agents role=cos = %d %v, want 400", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeBadArg {
		t.Fatalf("POST /agents role=cos error code = %q, want BAD_ARG", code)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"runtime": "dsh", "model": "m", "provider": "p", "slug": "cos",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("POST /agents slug=cos = %d %v, want 400", status, body)
	}

	// T6: GET /rooms and GET /rooms/{office} expose the office room to Boss.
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
	}
	if !roomIDs[bossRoomID] || !roomIDs[leaderRoom] || !roomIDs[office.ID] {
		t.Fatalf("GET /rooms missing boss/leader/office rooms: %v", roomIDs)
	}
	if status, body := env.do(http.MethodGet, "/api/v1/rooms/"+office.ID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("GET /rooms/office = %d %v, want 200", status, body)
	}
}

func TestCoSHTTPRestartResetDelete(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("Leader A", "dsh", "model-a")
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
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

	// Restart / reset on the cos itself.
	if status, body := env.do(http.MethodPost, "/api/v1/agents/cos/restart", env.boss, map[string]any{}); status != http.StatusOK {
		t.Fatalf("POST restart cos = %d %v", status, body)
	} else if got := dataOf(t, body)["agent"].(map[string]any); got["status"] != shared.AgentIdle || got["role"] != shared.RoleCoS {
		t.Fatalf("cos restart detail = %v", got)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/agents/cos/reset-session", env.boss, map[string]any{}); status != http.StatusOK {
		t.Fatalf("POST reset-session cos = %d %v", status, body)
	} else if got := dataOf(t, body)["agent"].(map[string]any); got["status"] != shared.AgentIdle {
		t.Fatalf("cos reset-session detail = %v", got)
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

	// CoS is undeletable → 403 COS_UNDELETABLE.
	status, body = env.do(http.MethodDelete, "/api/v1/agents/cos", env.boss, nil)
	if status != http.StatusForbidden {
		t.Fatalf("DELETE cos = %d %v, want 403", status, body)
	}
	if code := errCodeOf(body); code != shared.CodeCoSUndeletable {
		t.Fatalf("DELETE cos error code = %q, want COS_UNDELETABLE", code)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/cos", env.boss, nil); status != http.StatusOK {
		t.Fatalf("cos unreadable after rejected delete: %d", status)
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

func TestCoSHTTPSitesAndSSEEvents(t *testing.T) {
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

	// 1) POST /cos creates CoS Chat and fixes the cos site there; Boss has no
	// site, so creating the cos emits site.changed only for cos.
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
	}
	bossRoomID := dataOf(t, body)["roomId"].(string)
	if _, has, serr := env.store.GetSite(t.Context(), shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after POST /cos: has=%v err=%v, want none", has, serr)
	}
	if site, has, serr := env.store.GetSite(t.Context(), "cos"); serr != nil || !has || site.CurrentRoomID != bossRoomID {
		t.Fatalf("cos site after POST /cos = %+v has=%v err=%v, want CoS Chat %s", site, has, serr, bossRoomID)
	}
	seenCosSite := false
	deadline := time.Now().Add(3 * time.Second)
	for !seenCosSite && time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != "site.changed" {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		if data["agentId"] == shared.BossMemberID {
			t.Fatalf("POST /cos SSE emitted site.changed for Boss: %v", data)
		}
		if data["agentId"] == "cos" && data["currentRoomId"] == bossRoomID && data["role"] == shared.RoleCoS {
			seenCosSite = true
		}
	}
	if !seenCosSite {
		t.Fatalf("SSE site.changed (cos create) not delivered")
	}

	// 2) Approval card in the leader room + boss decision → message.updated.
	if _, toolErr := env.toolData(leaderToken, "room_say", map[string]any{
		"roomId": "",
		"messages": []map[string]any{
			{"kind": "approval_request", "content": []any{"审批"}, "data": map[string]any{"action": "deploy"}},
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
		"roomId": officeID, "content": []any{"secret office chatter"},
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
