package hub

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// seedHubCoS creates the singleton cos + boss room and backfills
// membership and the fixed cos site the way POST /api/v1/cos does (B2; Boss
// has no site), so the B3 meeting HTTP tests do not depend on the cos HTTP
// routes landing first.
func seedHubCoS(t *testing.T, e *testEnv) (secID, bossRoomID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	secID = "sec-" + id.New("a")[2:]
	sec := shared.Agent{
		ID: secID, Role: shared.RoleCoS, Name: "Old Humpy",
		Status: shared.AgentCreated, Runtime: shared.RuntimeDSH,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := e.store.CreateAgent(ctx, sec, `{"role":"cos","skills":["talk-to-leaders"]}`); err != nil {
		t.Fatalf("seed cos agent: %v", err)
	}
	bossRoomID = id.New("room")
	room := shared.Room{ID: bossRoomID, Kind: shared.RoomBoss, Title: "Old Humpy", Status: shared.RoomOpen, CreatedAt: now}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: bossRoomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: bossRoomID, AgentID: secID, Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now},
	}
	if err := e.store.CreateRoom(ctx, room, members); err != nil {
		t.Fatalf("seed boss room: %v", err)
	}
	allRooms, err := e.store.ListRooms(ctx)
	if err != nil {
		t.Fatalf("list rooms: %v", err)
	}
	for _, r := range allRooms {
		if r.ID == bossRoomID {
			continue
		}
		if r.Kind == shared.RoomLeader || r.Kind == shared.RoomAcceptance || r.Kind == shared.RoomMeeting {
			if _, found, ferr := e.store.GetRoomMemberByAgent(ctx, r.ID, secID); ferr == nil && !found {
				_ = e.store.AddRoomMember(ctx, shared.RoomMember{
					ID: id.New("mbr"), RoomID: r.ID, AgentID: secID, Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now,
				})
			}
		}
	}
	_ = e.store.SetSite(ctx, secID, bossRoomID, now)
	return secID, bossRoomID
}

func meetingErrorCode(body map[string]any) string {
	if e, ok := body["error"].(map[string]any); ok {
		code, _ := e["code"].(string)
		return code
	}
	return ""
}

func meetingDataMap(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no data object: %v", body)
	}
	return data
}

func meetingListIDs(data map[string]any) []string {
	raw, _ := data["meetings"].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			if id, _ := m["id"].(string); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

func meetingHasID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func meetingStringList(v any) []string {
	out := []string{}
	switch raw := v.(type) {
	case []any:
		for _, item := range raw {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, raw...)
	}
	return out
}

// TestMeetingHTTPAuthValidationCreateClose exercises the boss-token-only
// /api/v1/meetings routes: auth, validation, direct create, list/detail,
// idempotent confirm on an open meeting, close and conflict mapping.
func TestMeetingHTTPAuthValidationCreateClose(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, leaderRoom := env.createLeader("Leader A", shared.RuntimeFake, "")
	_, _, _ = env.createLeader("Leader B", shared.RuntimeFake, "")
	secID, bossRoom := seedHubCoS(t, env)

	// Auth: boss token only; agent tokens (even the cos's) get 403 on HTTP.
	if status, _ := env.do(http.MethodGet, "/api/v1/meetings", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET /meetings without token = %d, want 401", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/meetings", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("GET /meetings with agent token = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/meetings", leaderToken, map[string]any{"title": "x"}); status != http.StatusForbidden {
		t.Fatalf("POST /meetings with agent token = %d, want 403", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/meetings/mtg_x/confirm", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("confirm with agent token = %d, want 403", status)
	}

	// Validation: missing title / bad participant → structured 400.
	status, body := env.do(http.MethodPost, "/api/v1/meetings", env.boss, map[string]any{"agenda": "no title"})
	if status != http.StatusBadRequest || meetingErrorCode(body) != shared.CodeBadArg {
		t.Fatalf("POST /meetings without title = %d %v, want 400 BAD_ARG", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/meetings", env.boss, map[string]any{
		"title": "bad invite", "participantIds": []string{"ag_missing"},
	})
	if status != http.StatusBadRequest || meetingErrorCode(body) != shared.CodeMeetingParticipantInvalid {
		t.Fatalf("POST /meetings bad participant = %d %v, want 400 MEETING_PARTICIPANT_INVALID", status, body)
	}
	// Unknown meeting → 404 NOT_FOUND.
	if status, body = env.do(http.MethodGet, "/api/v1/meetings/mtg_missing", env.boss, nil); status != http.StatusNotFound || meetingErrorCode(body) != shared.CodeNotFound {
		t.Fatalf("GET missing meeting = %d %v, want 404 NOT_FOUND", status, body)
	}
	if status, body = env.do(http.MethodPost, "/api/v1/meetings/mtg_missing/confirm", env.boss, nil); status != http.StatusNotFound || meetingErrorCode(body) != shared.CodeNotFound {
		t.Fatalf("confirm missing meeting = %d %v, want 404 NOT_FOUND", status, body)
	}

	// Direct create (= meeting_create): open meeting + room + everyone enters.
	// Explicitly naming boss/cos is legal and deduplicated.
	status, body = env.do(http.MethodPost, "/api/v1/meetings", env.boss, map[string]any{
		"title": "Kickoff", "agenda": "agenda 1",
		"participantIds": []string{leaderID, "boss", secID},
	})
	if status != http.StatusOK {
		t.Fatalf("POST /meetings = %d %v", status, body)
	}
	created := meetingDataMap(t, body)
	meetingID, _ := created["meetingId"].(string)
	roomID, _ := created["roomId"].(string)
	if meetingID == "" || roomID == "" || created["status"] != shared.MeetingOpen || created["entered"] != true {
		t.Fatalf("create response = %v", created)
	}
	participants, _ := created["participants"].([]any)
	if len(participants) != 3 {
		t.Fatalf("create participants = %v, want boss+cos+leader (deduped)", created["participants"])
	}

	// Global list carries participants (name/role) and the default statuses.
	status, body = env.do(http.MethodGet, "/api/v1/meetings", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /meetings = %d %v", status, body)
	}
	ids := meetingListIDs(meetingDataMap(t, body))
	if len(ids) != 1 || ids[0] != meetingID {
		t.Fatalf("default list ids = %v, want [%s]", ids, meetingID)
	}
	status, body = env.do(http.MethodGet, "/api/v1/meetings?status=requested", env.boss, nil)
	if status != http.StatusOK || len(meetingListIDs(meetingDataMap(t, body))) != 0 {
		t.Fatalf("requested list = %d %v, want empty", status, body)
	}
	// Invalid status → 400 BAD_ARG.
	if status, body = env.do(http.MethodGet, "/api/v1/meetings?status=bogus", env.boss, nil); status != http.StatusBadRequest || meetingErrorCode(body) != shared.CodeBadArg {
		t.Fatalf("invalid status filter = %d %v, want 400 BAD_ARG", status, body)
	}

	// Detail: roomId/participants/agenda/times.
	status, body = env.do(http.MethodGet, "/api/v1/meetings/"+meetingID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /meetings/{id} = %d %v", status, body)
	}
	detail := meetingDataMap(t, body)
	if detail["id"] != meetingID || detail["roomId"] != roomID || detail["status"] != shared.MeetingOpen || detail["title"] != "Kickoff" || detail["agenda"] != "agenda 1" {
		t.Fatalf("meeting detail = %v", detail)
	}
	dps, _ := detail["participants"].([]any)
	if len(dps) != 3 || detail["createdAt"] == "" || detail["confirmedAt"] == "" {
		t.Fatalf("meeting detail participants/times = %v", detail)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/meetings/"+meetingID, leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("GET detail with agent token = %d, want 403", status)
	}

	// The meeting room is a regular kind=meeting room with the meeting projection.
	status, body = env.do(http.MethodGet, "/api/v1/rooms/"+roomID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET meeting room = %d %v", status, body)
	}
	roomDetail := meetingDataMap(t, body)
	room, _ := roomDetail["room"].(map[string]any)
	if room["kind"] != shared.RoomMeeting || room["status"] != shared.RoomOpen || room["title"] != "Kickoff" {
		t.Fatalf("meeting room = %v", room)
	}
	roomMeeting, _ := roomDetail["meeting"].(map[string]any)
	if roomMeeting["id"] != meetingID {
		t.Fatalf("room meeting projection = %v", roomDetail["meeting"])
	}

	// Confirm on an already-open meeting is an idempotent replay: same roomId.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/confirm", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("confirm open meeting = %d %v", status, body)
	}
	replay := meetingDataMap(t, body)
	if replay["roomId"] != roomID || replay["status"] != shared.MeetingOpen || replay["entered"] != true {
		t.Fatalf("confirm replay = %v, want same room %s", replay, roomID)
	}
	// Site assertions: only the Leader enters the meeting room; Boss has no
	// site and CoS stays fixed in CoS Chat.
	ctx := context.Background()
	if site, ok, err := env.store.GetSite(ctx, leaderID); err != nil || !ok || site.CurrentRoomID != roomID {
		t.Fatalf("leader site after create = %+v ok=%v err=%v, want %s", site, ok, err, roomID)
	}
	if _, has, serr := env.store.GetSite(ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after create: has=%v err=%v, want none", has, serr)
	}
	if site, ok, err := env.store.GetSite(ctx, secID); err != nil || !ok || site.CurrentRoomID != bossRoom {
		t.Fatalf("cos site after create = %+v ok=%v err=%v, want CoS Chat %s", site, ok, err, bossRoom)
	}

	// Close through the meeting endpoint: closed + restored + read-only room.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/close", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("POST /meetings/{id}/close = %d %v", status, body)
	}
	closed := meetingDataMap(t, body)
	if closed["meetingId"] != meetingID || closed["status"] != shared.MeetingClosed || closed["roomId"] != roomID {
		t.Fatalf("close response = %v", closed)
	}
	if restored := meetingStringList(closed["restored"]); !meetingHasID(restored, leaderID) || meetingHasID(restored, "boss") || meetingHasID(restored, secID) {
		t.Fatalf("close restored = %v, want only the Leader", closed["restored"])
	}
	// Sites: leader → leader room; Boss has no site; CoS stays in CoS Chat.
	if site, _, _ := env.store.GetSite(ctx, leaderID); site.CurrentRoomID != leaderRoom {
		t.Fatalf("leader site after close = %q, want %q", site.CurrentRoomID, leaderRoom)
	}
	if _, has, serr := env.store.GetSite(ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, serr)
	}
	if site, _, _ := env.store.GetSite(ctx, secID); site.CurrentRoomID != bossRoom {
		t.Fatalf("cos site after close = %q, want %q", site.CurrentRoomID, bossRoom)
	}
	// Lists: default + status=closed include it; status=cancelled does not.
	_, body = env.do(http.MethodGet, "/api/v1/meetings?status=closed", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); !meetingHasID(ids, meetingID) {
		t.Fatalf("closed list = %v, want %s", ids, meetingID)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings?status=cancelled", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); len(ids) != 0 {
		t.Fatalf("cancelled list = %v, want empty", ids)
	}
	// Confirm on a closed meeting → 409 MEETING_STATE_CONFLICT.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/confirm", env.boss, nil)
	if status != http.StatusConflict || meetingErrorCode(body) != shared.CodeMeetingStateConflict {
		t.Fatalf("confirm closed meeting = %d %v, want 409 MEETING_STATE_CONFLICT", status, body)
	}
	// Closing again is idempotent.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/close", env.boss, nil)
	if status != http.StatusOK || meetingDataMap(t, body)["status"] != shared.MeetingClosed {
		t.Fatalf("idempotent close = %d %v", status, body)
	}
}

// TestMeetingHTTPRequestConfirmCloseSSE walks the full request→confirm→close
// HTTP flow driven by a leader MCP meeting_request, and verifies the SSE
// passthrough for meeting.updated / room.updated / message.updated /
// site.changed plus the requested→cancelled path and its list filtering.
func TestMeetingHTTPRequestConfirmCloseSSE(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("Leader A", shared.RuntimeFake, "")
	otherID, _, _ := env.createLeader("Leader B", shared.RuntimeFake, "")
	secID, bossRoom := seedHubCoS(t, env)

	// Leader requests a meeting through MCP (only its own leader room).
	reqData, errPayload := env.toolData(leaderToken, "meeting_request", map[string]any{
		"title": "Design review", "agenda": "1) scope", "participantIds": []string{otherID},
	})
	if errPayload != nil {
		t.Fatalf("meeting_request via MCP: %v", errPayload)
	}
	requested := reqData.(map[string]any)
	meetingID, _ := requested["meetingId"].(string)
	if meetingID == "" || requested["status"] != shared.MeetingRequested {
		t.Fatalf("meeting_request result = %v", requested)
	}

	// List default + status=requested both include it; cancelled does not.
	_, body := env.do(http.MethodGet, "/api/v1/meetings", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); !meetingHasID(ids, meetingID) {
		t.Fatalf("default list = %v, want requested meeting %s", ids, meetingID)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings?status=requested", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); !meetingHasID(ids, meetingID) {
		t.Fatalf("requested list = %v, want %s", ids, meetingID)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings?status=cancelled", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); len(ids) != 0 {
		t.Fatalf("cancelled list before cancel = %v, want empty", ids)
	}
	// Detail of a requested meeting: no roomId yet, 4 participants.
	_, body = env.do(http.MethodGet, "/api/v1/meetings/"+meetingID, env.boss, nil)
	pendingDetail := meetingDataMap(t, body)
	if pendingDetail["status"] != shared.MeetingRequested || pendingDetail["roomId"] != nil {
		t.Fatalf("requested detail = %v", pendingDetail)
	}
	if ps, _ := pendingDetail["participants"].([]any); len(ps) != 4 {
		t.Fatalf("requested participants = %v, want boss+cos+leaderA+leaderB", pendingDetail["participants"])
	}

	// Open the SSE stream before confirming, then confirm over HTTP.
	after := env.app.Bus().LastID()
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	defer cancelSSE()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet,
		env.server.URL+"/api/v1/events?after="+fmt.Sprintf("%d", after), nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+env.boss)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d", sseResp.StatusCode)
	}
	sseReader := bufio.NewReader(sseResp.Body)

	status, body := env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/confirm", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("confirm requested meeting = %d %v", status, body)
	}
	confirmed := meetingDataMap(t, body)
	roomID, _ := confirmed["roomId"].(string)
	if roomID == "" || confirmed["status"] != shared.MeetingOpen || confirmed["entered"] != true {
		t.Fatalf("confirm response = %v", confirmed)
	}
	// Only the two Leaders enter the meeting room; Boss has no site and CoS
	// stays fixed in CoS Chat.
	ctx := context.Background()
	for _, principal := range []string{leaderID, otherID} {
		if site, _, _ := env.store.GetSite(ctx, principal); site.CurrentRoomID != roomID {
			t.Fatalf("site[%s] after confirm = %q, want meeting room %q", principal, site.CurrentRoomID, roomID)
		}
	}
	if _, has, serr := env.store.GetSite(ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after confirm: has=%v err=%v, want none", has, serr)
	}
	if site, _, _ := env.store.GetSite(ctx, secID); site.CurrentRoomID != bossRoom {
		t.Fatalf("cos site after confirm = %q, want CoS Chat %q", site.CurrentRoomID, bossRoom)
	}

	// SSE must carry the confirm updates (meeting.updated / room.updated /
	// message.updated / site.changed) to the boss stream.
	wanted := map[string]bool{"meeting.updated": true, "room.updated": true, "message.updated": true, "site.changed": true}
	seen := map[string]map[string]any{}
	deadline := time.Now().Add(5 * time.Second)
	for len(seen) < len(wanted) && time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, sseReader, 500*time.Millisecond)
		if !ok {
			break
		}
		typ, _ := ev["type"].(string)
		if wanted[typ] {
			if _, dup := seen[typ]; !dup {
				data, _ := ev["data"].(map[string]any)
				seen[typ] = data
			}
		}
	}
	for typ := range wanted {
		if seen[typ] == nil {
			t.Fatalf("SSE missing %s event (seen types: %v)", typ, seen)
		}
	}
	mu, _ := seen["meeting.updated"]["meeting"].(map[string]any)
	if mu["id"] != meetingID || mu["status"] != shared.MeetingOpen || mu["roomId"] != roomID {
		t.Fatalf("meeting.updated payload = %v", seen["meeting.updated"])
	}
	muMsg, _ := seen["message.updated"]["message"].(map[string]any)
	muCard, _ := muMsg["card"].(map[string]any)
	if seen["message.updated"]["roomId"] == "" || muCard["status"] != shared.CardConfirmed || muCard["meetingId"] != meetingID {
		t.Fatalf("message.updated payload = %v", seen["message.updated"])
	}
	if siteData := seen["site.changed"]; siteData["currentRoomId"] != roomID || siteData["reason"] != "meeting_enter" {
		t.Fatalf("site.changed payload = %v", siteData)
	}

	// Close via HTTP: closed list includes it; default list too.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/close", env.boss, nil)
	if status != http.StatusOK || meetingDataMap(t, body)["status"] != shared.MeetingClosed {
		t.Fatalf("close meeting = %d %v", status, body)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings?status=closed", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); !meetingHasID(ids, meetingID) {
		t.Fatalf("closed list = %v, want %s", ids, meetingID)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings/"+meetingID, env.boss, nil)
	if d := meetingDataMap(t, body); d["status"] != shared.MeetingClosed || d["closedAt"] == "" {
		t.Fatalf("closed detail = %v", d)
	}

	// Leader is restored to its leader room and can submit a second request;
	// closing a requested meeting cancels it (cancelled only in explicit filter).
	req2, errPayload := env.toolData(leaderToken, "meeting_request", map[string]any{"title": "Cancel me"})
	if errPayload != nil {
		t.Fatalf("second meeting_request: %v", errPayload)
	}
	meeting2, _ := req2.(map[string]any)["meetingId"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meeting2+"/close", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("cancel requested meeting = %d %v", status, body)
	}
	cancelData := meetingDataMap(t, body)
	if cancelData["status"] != shared.MeetingCancelled || cancelData["roomId"] != nil {
		t.Fatalf("cancel response = %v", cancelData)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); meetingHasID(ids, meeting2) {
		t.Fatalf("default list must exclude cancelled meeting %s: %v", meeting2, ids)
	}
	_, body = env.do(http.MethodGet, "/api/v1/meetings?status=cancelled", env.boss, nil)
	if ids := meetingListIDs(meetingDataMap(t, body)); !meetingHasID(ids, meeting2) {
		t.Fatalf("cancelled list = %v, want %s", ids, meeting2)
	}
	// Confirming a cancelled meeting → 409 MEETING_STATE_CONFLICT.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meeting2+"/confirm", env.boss, nil)
	if status != http.StatusConflict || meetingErrorCode(body) != shared.CodeMeetingStateConflict {
		t.Fatalf("confirm cancelled meeting = %d %v, want 409 MEETING_STATE_CONFLICT", status, body)
	}
	// A leader cannot close a meeting through HTTP (agent token is rejected).
	if status, _ := env.do(http.MethodPost, "/api/v1/meetings/"+meeting2+"/close", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("leader HTTP close = %d, want 403", status)
	}
}

// TestMeetingHTTPRoomCloseBranch checks that POST /api/v1/rooms/{id}/close on a
// meeting room goes through the same state machine (meeting → closed, sites
// restored) and stays idempotent.
func TestMeetingHTTPRoomCloseBranch(t *testing.T) {
	env := newTestEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A", shared.RuntimeFake, "")
	secID, bossRoom := seedHubCoS(t, env)

	status, body := env.do(http.MethodPost, "/api/v1/meetings", env.boss, map[string]any{
		"title": "Room close", "participantIds": []string{leaderID},
	})
	if status != http.StatusOK {
		t.Fatalf("create meeting: %d %v", status, body)
	}
	created := meetingDataMap(t, body)
	meetingID, _ := created["meetingId"].(string)
	roomID, _ := created["roomId"].(string)

	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/close", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("POST /rooms/{id}/close = %d %v", status, body)
	}
	roomData, _ := meetingDataMap(t, body)["room"].(map[string]any)
	if roomData["status"] != shared.RoomClosed || roomData["kind"] != shared.RoomMeeting {
		t.Fatalf("room close response = %v", roomData)
	}
	// The meeting row is closed (same state machine), not just the room.
	status, body = env.do(http.MethodGet, "/api/v1/meetings/"+meetingID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET meeting after room close: %d %v", status, body)
	}
	closedDetail := meetingDataMap(t, body)
	if closedDetail["status"] != shared.MeetingClosed || closedDetail["closedAt"] == "" {
		t.Fatalf("meeting after room close = %v, want closed", closedDetail)
	}
	// Sites: leader → leader room; Boss has no site; CoS stays in CoS Chat.
	ctx := context.Background()
	if site, _, _ := env.store.GetSite(ctx, leaderID); site.CurrentRoomID != leaderRoom {
		t.Fatalf("leader site after room close = %q, want %q", site.CurrentRoomID, leaderRoom)
	}
	if _, has, serr := env.store.GetSite(ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after room close: has=%v err=%v, want none", has, serr)
	}
	if site, _, _ := env.store.GetSite(ctx, secID); site.CurrentRoomID != bossRoom {
		t.Fatalf("cos site after room close = %q, want %q", site.CurrentRoomID, bossRoom)
	}
	// Confirm after the room-level close → 409 conflict.
	status, body = env.do(http.MethodPost, "/api/v1/meetings/"+meetingID+"/confirm", env.boss, nil)
	if status != http.StatusConflict || meetingErrorCode(body) != shared.CodeMeetingStateConflict {
		t.Fatalf("confirm after room close = %d %v, want 409 MEETING_STATE_CONFLICT", status, body)
	}
	// Closing the same closed room again is idempotent.
	if status, _ := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/close", env.boss, nil); status != http.StatusOK {
		t.Fatalf("second room close status = %d, want 200", status)
	}
}
