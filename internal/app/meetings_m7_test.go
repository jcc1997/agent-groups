package app

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
)

// ----- local helpers for the B3 meetings tests -----

// meetingTestAudit reads the newest audit_log row for action from the test DB
// (delegated_by is derived server-side from the actor's role).
func meetingTestAudit(t *testing.T, e *m7Env, action string) (actor, delegatedBy, detail string) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		t.Fatalf("open test db for audit: %v", err)
	}
	defer func() { _ = db.Close() }()
	err = db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(detail, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`,
		action,
	).Scan(&actor, &delegatedBy, &detail)
	if err != nil {
		t.Fatalf("read audit %q: %v", action, err)
	}
	return actor, delegatedBy, detail
}

func meetingTestAuditCount(t *testing.T, e *m7Env, action string) int {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		t.Fatalf("open test db for audit count: %v", err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatalf("count audit %q: %v", action, err)
	}
	return n
}

// meetingTestCard finds the meeting_request card message for meetingID in roomID.
func meetingTestCard(t *testing.T, e *m7Env, roomID, meetingID string) (shared.Message, *shared.Card) {
	t.Helper()
	page := e.messagePage(roomID)
	for i := range page.Messages {
		m := page.Messages[i]
		if m.Kind == shared.MessageMeetingRequest && m.Card != nil && m.Card.MeetingID == meetingID {
			return m, m.Card
		}
	}
	t.Fatalf("meeting_request card for %s not found in room %s", meetingID, roomID)
	return shared.Message{}, nil
}

// meetingTestIDs normalizes a JSON-decoded or Go []string list of ids.
func meetingTestIDs(v any) []string {
	out := []string{}
	switch raw := v.(type) {
	case []string:
		out = append(out, raw...)
	case []any:
		for _, item := range raw {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func meetingTestSameIDs(got any, want ...string) bool {
	sortedWant := append([]string(nil), want...)
	sort.Strings(sortedWant)
	g := meetingTestIDs(got)
	if len(g) != len(sortedWant) {
		return false
	}
	for i := range g {
		if g[i] != sortedWant[i] {
			return false
		}
	}
	return true
}

func meetingTestRoomCount(e *m7Env, kind string) int {
	rooms, err := e.store.ListRooms(e.ctx)
	if err != nil {
		return -1
	}
	n := 0
	for _, r := range rooms {
		if r.Kind == kind {
			n++
		}
	}
	return n
}

func meetingTestSiteEvents(t *testing.T, raw []json.RawMessage, reason string) int {
	t.Helper()
	n := 0
	for _, r := range raw {
		var payload struct {
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal(r, &payload); err == nil && payload.Reason == reason {
			n++
		}
	}
	return n
}

// TestMeetingM7RequestValidation covers meeting_request: leader-only, own
// leader-room-only (nested rejection), participant validation/dedupe, project &
// issue links, card/message projections and the no-room/no-site contract.
func TestMeetingM7RequestValidation(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()
	niuma, _ := e.createNiuma(leaderA, "Niuma A")
	niumaArchived, _ := e.createNiuma(leaderA, "Niuma B")

	// niuma cannot request meetings.
	if _, serr := e.callTool(niuma, "meeting_request", map[string]any{"title": "x"}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma meeting_request: want TOOL_FORBIDDEN, got %v", serr)
	}

	// Unknown / empty participant ids → MEETING_PARTICIPANT_INVALID (HTTP 400).
	for i, ids := range [][]string{{"ag_missing"}, {""}, {leaderB, "ag_missing"}} {
		if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{
			"title": "bad participants", "participantIds": ids,
		}); serr == nil || serr.Code != shared.CodeMeetingParticipantInvalid {
			t.Fatalf("case %d: want MEETING_PARTICIPANT_INVALID, got %v", i, serr)
		} else if shared.HTTPStatus(serr.Code) != 400 {
			t.Fatalf("MEETING_PARTICIPANT_INVALID HTTP status = %d, want 400", shared.HTTPStatus(serr.Code))
		}
	}
	// Archived agents are not valid participants.
	if err := e.store.UpdateAgentStatus(e.ctx, niumaArchived, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive niuma: %v", err)
	}
	if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{
		"title": "archived participant", "participantIds": []string{niumaArchived},
	}); serr == nil || serr.Code != shared.CodeMeetingParticipantInvalid {
		t.Fatalf("archived participant: want MEETING_PARTICIPANT_INVALID, got %v", serr)
	}

	// Unknown project / issue references are NOT_FOUND.
	if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "p", "projectId": "proj_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("missing project: want NOT_FOUND, got %v", serr)
	}
	if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "r", "issueId": "iss_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("missing issue: want NOT_FOUND, got %v", serr)
	}
	now := nowString()
	for _, p := range []shared.Project{
		{ID: "proj_meet", Name: "Meet Project", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now},
		{ID: "proj_other", Name: "Other Project", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now},
	} {
		if err := e.store.CreateProject(e.ctx, p); err != nil {
			t.Fatalf("create project: %v", err)
		}
	}
	if err := e.store.CreateIssue(e.ctx, shared.Issue{
		ID: "iss_meet", ProjectID: "proj_meet", Title: "Meet Issue", Status: shared.IssueOpen,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	// An issue must belong to the supplied project.
	if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{
		"title": "mismatch", "projectId": "proj_other", "issueId": "iss_meet",
	}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("project/issue mismatch: want BAD_ARG, got %v", serr)
	}

	roomsBefore := meetingTestRoomCount(e, shared.RoomMeeting)

	// Valid request: self/boss/cos are auto-included and deduplicated;
	// participantIds may name them (legal, no error) without duplicating rows.
	beforeEvents := e.app.Bus().LastID()
	res, serr := e.callTool(leaderA, "meeting_request", map[string]any{
		"title":          "  Q4 发布对齐  ",
		"agenda":         " 1) 范围 2) 时间 ",
		"participantIds": []string{leaderA, "boss", secID, leaderB, leaderB, leaderB},
		"issueId":        "iss_meet",
	})
	if serr != nil {
		t.Fatalf("meeting_request: %v", serr)
	}
	meetingID, _ := res["meetingId"].(string)
	if meetingID == "" || res["status"] != shared.MeetingRequested {
		t.Fatalf("meeting_request result = %v", res)
	}
	if got := meetingTestRoomCount(e, shared.RoomMeeting); got != roomsBefore {
		t.Fatalf("meeting_request created a meeting room: %d → %d", roomsBefore, got)
	}

	mtg, err := e.app.GetMeetingDetail(e.ctx, meetingID)
	if err != nil {
		t.Fatalf("meeting detail: %v", err)
	}
	if mtg.Status != shared.MeetingRequested || mtg.RoomID != "" || mtg.ConfirmedAt != "" || mtg.ClosedAt != "" {
		t.Fatalf("requested meeting = %+v", mtg)
	}
	if mtg.Title != "Q4 发布对齐" || mtg.Agenda != "1) 范围 2) 时间" {
		t.Fatalf("meeting title/agenda not trimmed: %+v", mtg)
	}
	if mtg.CreatedBy != leaderA || mtg.ProjectID != "proj_meet" || mtg.IssueID != "iss_meet" {
		t.Fatalf("meeting links/creator = %+v", mtg)
	}
	if len(mtg.Participants) != 4 {
		t.Fatalf("participants = %+v, want boss+cos+leaderA+leaderB (deduped)", mtg.Participants)
	}
	wantRoles := map[string]string{"boss": shared.RoleBoss, secID: shared.RoleCoS, leaderA: shared.RoleLeader, leaderB: shared.RoleLeader}
	wantNames := map[string]string{"boss": "Boss", secID: "Old Humpy", leaderA: "Leader A", leaderB: "Leader B"}
	seen := map[string]bool{}
	for _, p := range mtg.Participants {
		if seen[p.AgentID] {
			t.Fatalf("duplicate participant %s: %+v", p.AgentID, mtg.Participants)
		}
		seen[p.AgentID] = true
		if wantRoles[p.AgentID] != p.Role {
			t.Fatalf("participant %s role = %q, want %q", p.AgentID, p.Role, wantRoles[p.AgentID])
		}
		if wantNames[p.AgentID] != p.Name {
			t.Fatalf("participant %s name = %q, want %q", p.AgentID, p.Name, wantNames[p.AgentID])
		}
	}

	// No site may change on request (leader stays in its leader room; CoS
	// fixed in CoS Chat; Boss has no site; Niuma fixed in its team office).
	for principal, want := range map[string]string{
		leaderA: roomA, leaderB: roomB, secID: bossRoom, niuma: e.siteRow(niuma),
	} {
		if got := e.siteRow(principal); got != want {
			t.Fatalf("meeting_request moved site[%s] to %s, want %s", principal, got, want)
		}
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("meeting_request created boss site row: has=%v err=%v", has, serr)
	}

	// meeting_request card in the leader room + message projection.
	cardMsg, card := meetingTestCard(t, e, roomA, meetingID)
	if card.Kind != shared.CardMeetingRequest || card.Status != shared.CardPending || card.Title != "Q4 发布对齐" || card.Agenda != "1) 范围 2) 时间" {
		t.Fatalf("meeting_request card = %+v", card)
	}
	if !meetingTestSameIDs(card.ParticipantIDs, leaderA, leaderB) {
		t.Fatalf("card participantIds = %+v, want [%s %s]", card.ParticipantIDs, leaderA, leaderB)
	}
	if card.ProjectID != "proj_meet" || card.IssueID != "iss_meet" || card.ID != cardMsg.ID {
		t.Fatalf("card links/id = %+v (msg %s)", card, cardMsg.ID)
	}
	if cardMsg.AuthorID != leaderA || cardMsg.AuthorKind != shared.RoleLeader || cardMsg.Kind != shared.MessageMeetingRequest {
		t.Fatalf("card message author/kind = %+v", cardMsg)
	}
	cards, err := e.app.PendingCards(e.ctx, leaderA)
	if err != nil || len(cards) != 1 || cards[0].MeetingID != meetingID || cards[0].Kind != shared.CardMeetingRequest {
		t.Fatalf("pending cards after request = %+v err=%v", cards, err)
	}
	// Events: message.created + meeting.updated, never room.updated on request.
	evs := e.eventTypesSince(beforeEvents)
	if len(evs["message.created"]) != 1 || len(evs["meeting.updated"]) != 1 || len(evs["room.updated"]) != 0 {
		t.Fatalf("request events message.created=%d meeting.updated=%d room.updated=%d",
			len(evs["message.created"]), len(evs["meeting.updated"]), len(evs["room.updated"]))
	}
	// Audit: actor=leader, no delegated_by.
	actor, delegated, detailJSON := meetingTestAudit(t, e, "meeting.request")
	if actor != leaderA || delegated != "" {
		t.Fatalf("meeting.request audit actor=%q delegated=%q, want %q/''", actor, delegated, leaderA)
	}
	if !strings.Contains(detailJSON, meetingID) || !strings.Contains(detailJSON, roomA) {
		t.Fatalf("meeting.request audit detail = %s", detailJSON)
	}

	// Multiple pending requests are allowed; empty participantIds = boss + cos + requester only.
	second, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "第二个会议"})
	if serr != nil {
		t.Fatalf("second meeting_request: %v", serr)
	}
	secondID, _ := second["meetingId"].(string)
	if secondID == "" || secondID == meetingID {
		t.Fatalf("second meeting_request id = %q (first %q)", secondID, meetingID)
	}
	secondDetail, err := e.app.GetMeetingDetail(e.ctx, secondID)
	if err != nil {
		t.Fatalf("second meeting detail: %v", err)
	}
	if len(secondDetail.Participants) != 3 {
		t.Fatalf("empty participantIds participants = %+v, want boss+cos+requester", secondDetail.Participants)
	}
	_, secondCard := meetingTestCard(t, e, roomA, secondID)
	if !meetingTestSameIDs(secondCard.ParticipantIDs, leaderA) {
		t.Fatalf("second card participantIds = %+v, want [%s]", secondCard.ParticipantIDs, leaderA)
	}
	if got, _ := e.app.PendingCards(e.ctx, leaderA); len(got) != 2 {
		t.Fatalf("pending meeting cards = %d, want 2 (multiple pending allowed)", len(got))
	}

	// Nested meeting request: a leader sited inside a meeting room is rejected.
	out, derr := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "进行中的会议", ParticipantIDs: []string{leaderA},
	})
	if derr != nil {
		t.Fatalf("create direct meeting: %v", derr)
	}
	meetingRoom, _ := out["roomId"].(string)
	if e.siteRow(leaderA) != meetingRoom {
		t.Fatalf("leaderA not sited in meeting room before nested request: %s", e.siteRow(leaderA))
	}
	if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "nested"}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("nested meeting_request: want TOOL_FORBIDDEN, got %v", serr)
	}
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, out["meetingId"].(string)); err != nil {
		t.Fatalf("close nested meeting: %v", err)
	}
	if e.siteRow(leaderA) != roomA {
		t.Fatalf("leaderA not restored to leader room after close: %s", e.siteRow(leaderA))
	}
	// Back in its own leader room the leader can request again.
	if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "回到自己的房间"}); serr != nil {
		t.Fatalf("meeting_request after returning to leader room: %v", serr)
	}
	// A leader sitting in its office is also rejected (only the leader room is allowed).
	office, hasOffice, oerr := e.store.OfficeRoomForLeader(e.ctx, leaderA)
	if oerr != nil {
		t.Fatalf("office room for leader: %v", oerr)
	}
	if hasOffice && office.ID != "" {
		if _, rerr := e.app.RoomEnter(e.ctx, leaderA, office.ID); rerr != nil {
			t.Fatalf("room_enter office: %v", rerr)
		}
		if _, serr := e.callTool(leaderA, "meeting_request", map[string]any{"title": "from office"}); serr == nil || serr.Code != shared.CodeToolForbidden {
			t.Fatalf("meeting_request from office: want TOOL_FORBIDDEN, got %v", serr)
		}
	}

	// meeting_create validation: title required, invalid participant rejected.
	if _, serr := e.callTool(secID, "meeting_create", map[string]any{"title": "  "}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("meeting_create empty title: want BAD_ARG, got %v", serr)
	}
	if _, serr := e.callTool(secID, "meeting_create", map[string]any{"title": "bad invite", "participantIds": []string{"ag_missing"}}); serr == nil || serr.Code != shared.CodeMeetingParticipantInvalid {
		t.Fatalf("meeting_create bad participant: want MEETING_PARTICIPANT_INVALID, got %v", serr)
	}
}

// TestMeetingM7ConfirmIdempotentSitesAndAudit covers the requested→open
// transition: room+members, pre-meeting sites, site enter, card/events, audit
// attribution (cos delegated_by=boss), idempotent replay, role
// enforcement and close restoration.
func TestMeetingM7ConfirmIdempotentSitesAndAudit(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()
	niumaID, _ := e.createNiuma(leaderA, "Niuma A")
	officeRoom := e.siteRow(niumaID)

	// Only boss/cos may confirm/create/close; leaders and niuma get TOOL_FORBIDDEN.
	for _, tc := range []struct {
		actor string
		tool  string
		args  map[string]any
	}{
		{leaderA, "meeting_confirm", map[string]any{"meetingId": "mtg_x"}},
		{niumaID, "meeting_confirm", map[string]any{"meetingId": "mtg_x"}},
		{leaderA, "meeting_create", map[string]any{"title": "x"}},
		{leaderA, "meeting_close", map[string]any{"meetingId": "mtg_x"}},
	} {
		if _, serr := e.callTool(tc.actor, tc.tool, tc.args); serr == nil || serr.Code != shared.CodeToolForbidden {
			t.Fatalf("%s as %s: want TOOL_FORBIDDEN, got %v", tc.tool, tc.actor, serr)
		}
	}

	req, err := e.app.RequestMeeting(e.ctx, leaderA, MeetingCreateInput{
		Title: "Design sync", Agenda: "a", ParticipantIDs: []string{leaderB, niumaID},
	})
	if err != nil {
		t.Fatalf("request meeting: %v", err)
	}
	if _, pending := meetingTestCard(t, e, roomA, req.ID); pending.Status != shared.CardPending {
		t.Fatalf("request card before confirm = %+v", pending)
	}

	before := e.app.Bus().LastID()
	out, serr := e.callTool(secID, "meeting_confirm", map[string]any{"meetingId": req.ID})
	if serr != nil {
		t.Fatalf("meeting_confirm as cos: %v", serr)
	}
	roomID, _ := out["roomId"].(string)
	if roomID == "" || out["meetingId"] != req.ID || out["status"] != shared.MeetingOpen || out["entered"] != true {
		t.Fatalf("confirm result = %v", out)
	}
	participantsOut, _ := out["participants"].([]any)
	if len(participantsOut) != 5 {
		t.Fatalf("confirm participants = %v, want 5", out["participants"])
	}

	// Room: kind=meeting, all five members, meeting projection attached.
	detail, err := e.app.GetRoom(e.ctx, roomID)
	if err != nil {
		t.Fatalf("meeting room detail: %v", err)
	}
	if detail.Room.Kind != shared.RoomMeeting || detail.Room.Title != "Design sync" || detail.Room.Status != shared.RoomOpen {
		t.Fatalf("meeting room = %+v", detail.Room)
	}
	if detail.Meeting == nil || detail.Meeting.ID != req.ID || detail.Meeting.Status != shared.MeetingOpen {
		t.Fatalf("room meeting projection = %+v", detail.Meeting)
	}
	if len(detail.Members) != 5 {
		t.Fatalf("meeting room members = %+v, want 5", detail.Members)
	}
	memberRoles := map[string]int{}
	for _, m := range detail.Members {
		memberRoles[m.Role]++
	}
	if memberRoles[shared.RoleBoss] != 1 || memberRoles[shared.RoleCoS] != 1 || memberRoles[shared.RoleLeader] != 2 || memberRoles[shared.RoleNiuma] != 1 {
		t.Fatalf("meeting room member roles = %v", memberRoles)
	}

	mtg, _, _ := e.store.GetMeeting(e.ctx, req.ID)
	if mtg.RoomID != roomID || mtg.Status != shared.MeetingOpen || mtg.ConfirmedBy != secID || mtg.ConfirmedAt == "" {
		t.Fatalf("confirmed meeting row = %+v", mtg)
	}

	// Only Leaders enter the meeting room; Boss has no site, CoS stays in CoS
	// Chat and Niuma stays in its team office. Pre-meeting sites captured.
	for _, principal := range []string{leaderA, leaderB} {
		if got := e.siteRow(principal); got != roomID {
			t.Fatalf("site[%s] after confirm = %s, want meeting room %s", principal, got, roomID)
		}
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after confirm: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after confirm = %s, want CoS Chat %s", got, bossRoom)
	}
	if got := e.siteRow(niumaID); got != officeRoom {
		t.Fatalf("niuma site after confirm = %s, want office %s", got, officeRoom)
	}
	preRows, err := e.store.ListMeetingParticipants(e.ctx, req.ID)
	if err != nil {
		t.Fatalf("list participants: %v", err)
	}
	wantPre := map[string]string{"boss": "", secID: bossRoom, leaderA: roomA, leaderB: roomB, niumaID: officeRoom}
	if len(preRows) != 5 {
		t.Fatalf("meeting_participants rows = %d, want 5", len(preRows))
	}
	for _, p := range preRows {
		if p.PreMeetingSiteID != wantPre[p.AgentID] {
			t.Fatalf("preMeetingSiteId[%s] = %q, want %q", p.AgentID, p.PreMeetingSiteID, wantPre[p.AgentID])
		}
	}

	// Card becomes confirmed and events were emitted exactly once.
	_, confirmedCard := meetingTestCard(t, e, roomA, req.ID)
	if confirmedCard.Status != shared.CardConfirmed {
		t.Fatalf("card after confirm = %+v, want confirmed", confirmedCard)
	}
	evs := e.eventTypesSince(before)
	if len(evs["meeting.updated"]) != 1 || len(evs["room.updated"]) != 1 || len(evs["message.updated"]) != 1 {
		t.Fatalf("confirm events meeting.updated=%d room.updated=%d message.updated=%d, want 1/1/1",
			len(evs["meeting.updated"]), len(evs["room.updated"]), len(evs["message.updated"]))
	}
	if len(evs["site.changed"]) != 2 || meetingTestSiteEvents(t, evs["site.changed"], SiteReasonMeetingEnter) != 2 {
		t.Fatalf("confirm site.changed = %d (meeting_enter=%d), want 2 (leaders only)",
			len(evs["site.changed"]), meetingTestSiteEvents(t, evs["site.changed"], SiteReasonMeetingEnter))
	}
	if len(evs["message.created"]) != 0 {
		t.Fatalf("confirm emitted message.created unexpectedly: %d", len(evs["message.created"]))
	}

	// Audit: actor=cos, delegated_by=boss (derived server-side).
	actor, delegated, detailJSON := meetingTestAudit(t, e, "meeting.confirm")
	if actor != secID || delegated != shared.BossMemberID {
		t.Fatalf("meeting.confirm audit actor=%q delegated=%q, want %q/boss", actor, delegated, secID)
	}
	if !strings.Contains(detailJSON, req.ID) || !strings.Contains(detailJSON, roomID) {
		t.Fatalf("meeting.confirm audit detail = %s", detailJSON)
	}

	// Idempotent replay: same roomId, same participants, no new room / events.
	beforeReplay := e.app.Bus().LastID()
	again, err := e.app.ConfirmMeeting(e.ctx, shared.BossMemberID, req.ID)
	if err != nil {
		t.Fatalf("idempotent confirm: %v", err)
	}
	if again["roomId"] != roomID || again["status"] != shared.MeetingOpen || again["entered"] != true {
		t.Fatalf("idempotent confirm = %v, want same room %s", again, roomID)
	}
	replayEvs := e.eventTypesSince(beforeReplay)
	for _, typ := range []string{"meeting.updated", "room.updated", "message.updated", "site.changed"} {
		if len(replayEvs[typ]) != 0 {
			t.Fatalf("idempotent confirm re-emitted %s (%d)", typ, len(replayEvs[typ]))
		}
	}
	if n := meetingTestRoomCount(e, shared.RoomMeeting); n != 1 {
		t.Fatalf("meeting rooms after replay = %d, want 1", n)
	}
	if rows, _ := e.store.ListMeetingParticipants(e.ctx, req.ID); len(rows) != 5 {
		t.Fatalf("participants after replay = %d, want 5", len(rows))
	}
	if n := meetingTestAuditCount(t, e, "meeting.confirm"); n != 1 {
		t.Fatalf("meeting.confirm audit rows after replay = %d, want 1", n)
	}

	// Closing as cos: all still-in-meeting members restore their pre sites.
	beforeClose := e.app.Bus().LastID()
	closed, serr := e.callTool(secID, "meeting_close", map[string]any{"meetingId": req.ID})
	if serr != nil {
		t.Fatalf("meeting_close as cos: %v", serr)
	}
	if closed["status"] != shared.MeetingClosed || closed["roomId"] != roomID {
		t.Fatalf("close result = %v", closed)
	}
	if !meetingTestSameIDs(closed["restored"], leaderA, leaderB) {
		t.Fatalf("close restored = %v, want the two Leaders", closed["restored"])
	}
	if !meetingTestSameIDs(closed["stayed"], "boss", secID, niumaID) {
		t.Fatalf("close stayed = %v, want boss+cos+niuma (never moved)", closed["stayed"])
	}
	for principal, want := range map[string]string{
		secID: bossRoom, leaderA: roomA, leaderB: roomB, niumaID: officeRoom,
	} {
		if got := e.siteRow(principal); got != want {
			t.Fatalf("site[%s] after close = %s, want %s", principal, got, want)
		}
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, serr)
	}
	roomAfter, _, _ := e.store.GetRoom(e.ctx, roomID)
	if roomAfter.Status != shared.RoomClosed {
		t.Fatalf("room status after close = %s, want closed", roomAfter.Status)
	}
	mtgAfter, _, _ := e.store.GetMeeting(e.ctx, req.ID)
	if mtgAfter.Status != shared.MeetingClosed || mtgAfter.ClosedAt == "" || mtgAfter.ClosedBy != secID {
		t.Fatalf("meeting row after close = %+v", mtgAfter)
	}
	if mtgAfter.Minutes != "" {
		t.Fatalf("meeting close required/added minutes: %+v", mtgAfter)
	}
	closeEvs := e.eventTypesSince(beforeClose)
	if len(closeEvs["meeting.updated"]) != 1 || len(closeEvs["room.closed"]) != 1 || len(closeEvs["message.updated"]) != 1 {
		t.Fatalf("close events meeting.updated=%d room.closed=%d message.updated=%d, want 1/1/1",
			len(closeEvs["meeting.updated"]), len(closeEvs["room.closed"]), len(closeEvs["message.updated"]))
	}
	if len(closeEvs["site.changed"]) != 2 || meetingTestSiteEvents(t, closeEvs["site.changed"], SiteReasonMeetingLeave) != 2 {
		t.Fatalf("close site.changed = %d (meeting_leave=%d), want 2 (leaders only)",
			len(closeEvs["site.changed"]), meetingTestSiteEvents(t, closeEvs["site.changed"], SiteReasonMeetingLeave))
	}
	actor, delegated, _ = meetingTestAudit(t, e, "meeting.close")
	if actor != secID || delegated != shared.BossMemberID {
		t.Fatalf("meeting.close audit actor=%q delegated=%q, want %q/boss", actor, delegated, secID)
	}
	// Closed meetings remain readable; posting is rejected (read-only history).
	if _, err := e.app.ListMessagesPage(e.ctx, roomID, "", 0, 50); err != nil {
		t.Fatalf("closed meeting room read: %v", err)
	}
	if _, err := e.app.BossSendMessage(e.ctx, roomID, shared.BossMessageInput{Kind: shared.MessageText, Content: shared.TextContent("late")}); err == nil {
		t.Fatalf("posting to a closed meeting room should fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeRoomClosed {
		t.Fatalf("posting to closed meeting room error = %v, want ROOM_CLOSED", err)
	}

	// Confirm on non-requested states → 409 MEETING_STATE_CONFLICT.
	if _, err := e.app.ConfirmMeeting(e.ctx, shared.BossMemberID, req.ID); err == nil {
		t.Fatalf("confirm on closed meeting should conflict")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeMeetingStateConflict || shared.HTTPStatus(e.Code) != 409 {
		t.Fatalf("confirm on closed meeting error = %v, want MEETING_STATE_CONFLICT", err)
	}
	// Closing an already-closed meeting is an idempotent no-op.
	beforeAgain := e.app.Bus().LastID()
	againClose, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, req.ID)
	if err != nil || againClose["status"] != shared.MeetingClosed {
		t.Fatalf("idempotent close = %v err=%v", againClose, err)
	}
	if evs := e.eventTypesSince(beforeAgain); len(evs["meeting.updated"]) != 0 || len(evs["site.changed"]) != 0 {
		t.Fatalf("idempotent close re-emitted events: %v", evs)
	}
	// Unknown meeting → NOT_FOUND.
	if _, err := e.app.ConfirmMeeting(e.ctx, shared.BossMemberID, "mtg_missing"); err == nil {
		t.Fatalf("confirm unknown meeting should fail")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("confirm unknown meeting error = %v, want NOT_FOUND", err)
	}
	if _, serr := e.callTool(secID, "meeting_confirm", map[string]any{}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("meeting_confirm without meetingId: want BAD_ARG, got %v", serr)
	}
}

// TestMeetingM7ConfirmConcurrent hammers ConfirmMeeting from concurrent
// goroutines (boss HTTP path + cos MCP path): exactly one room may be
// created and every caller must receive the same roomId.
func TestMeetingM7ConfirmConcurrent(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader A")
	leaderB, _ := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()
	req, err := e.app.RequestMeeting(e.ctx, leaderA, MeetingCreateInput{Title: "Concurrent", ParticipantIDs: []string{leaderB}})
	if err != nil {
		t.Fatalf("request meeting: %v", err)
	}

	const workers = 8
	before := e.app.Bus().LastID()
	type result struct {
		roomID string
		err    error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			actor := shared.BossMemberID
			if i%2 == 1 {
				actor = secID
			}
			out, cerr := e.app.ConfirmMeeting(e.ctx, actor, req.ID)
			roomID, _ := out["roomId"].(string)
			results <- result{roomID: roomID, err: cerr}
		}(i)
	}
	wg.Wait()
	close(results)

	var roomID string
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent confirm error: %v", r.err)
		}
		if r.roomID == "" {
			t.Fatalf("concurrent confirm returned empty roomId")
		}
		if roomID == "" {
			roomID = r.roomID
		} else if r.roomID != roomID {
			t.Fatalf("concurrent confirm returned two rooms: %s vs %s", roomID, r.roomID)
		}
	}
	if n := meetingTestRoomCount(e, shared.RoomMeeting); n != 1 {
		t.Fatalf("meeting rooms after concurrent confirm = %d, want 1", n)
	}
	for _, principal := range []string{leaderA, leaderB} {
		if got := e.siteRow(principal); got != roomID {
			t.Fatalf("site[%s] after concurrent confirm = %s, want %s", principal, got, roomID)
		}
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after concurrent confirm: has=%v err=%v", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after concurrent confirm = %s, want CoS Chat %s", got, bossRoom)
	}
	if rows, _ := e.store.ListMeetingParticipants(e.ctx, req.ID); len(rows) != 4 {
		t.Fatalf("participants after concurrent confirm = %d, want 4", len(rows))
	}
	// Only the winning caller emits events / audit (the replay path is silent).
	evs := e.eventTypesSince(before)
	if len(evs["meeting.updated"]) != 1 || len(evs["room.updated"]) != 1 || len(evs["message.updated"]) != 1 {
		t.Fatalf("concurrent events meeting.updated=%d room.updated=%d message.updated=%d, want 1/1/1",
			len(evs["meeting.updated"]), len(evs["room.updated"]), len(evs["message.updated"]))
	}
	if len(evs["site.changed"]) != 2 {
		t.Fatalf("concurrent site.changed = %d, want 2 (leaders only)", len(evs["site.changed"]))
	}
	if n := meetingTestAuditCount(t, e, "meeting.confirm"); n != 1 {
		t.Fatalf("concurrent meeting.confirm audit rows = %d, want 1", n)
	}
}

// TestMeetingM7CloseRestoreAndCancel covers open→closed site restoration: still
// in-meeting Leader members return to preMeetingSiteId, recalled members keep
// their current site, a closed pre-meeting room falls back to the home room,
// Boss has no site / CoS stays in CoS Chat / Niuma stays in its office, and
// requested→cancelled declines the card without touching rooms/sites.
func TestMeetingM7CloseRestoreAndCancel(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	leaderC, roomC := e.createLeader("Leader C")
	_, roomD := e.createLeader("Spare D")
	secID, bossRoom := e.seedCoS()

	// CoS directly creates the meeting (no request card).
	before := e.app.Bus().LastID()
	out, serr := e.callTool(secID, "meeting_create", map[string]any{
		"title": "Close semantics", "agenda": "agenda",
		"participantIds": []string{leaderA, leaderB, leaderC},
	})
	if serr != nil {
		t.Fatalf("meeting_create as cos: %v", serr)
	}
	meetingID, _ := out["meetingId"].(string)
	roomID, _ := out["roomId"].(string)
	if meetingID == "" || roomID == "" || out["status"] != shared.MeetingOpen || out["entered"] != true {
		t.Fatalf("meeting_create result = %v", out)
	}
	mtg, _, _ := e.store.GetMeeting(e.ctx, meetingID)
	if mtg.CreatedBy != secID || mtg.ConfirmedBy != secID || mtg.ConfirmedAt == "" {
		t.Fatalf("direct-created meeting = %+v", mtg)
	}
	actor, delegated, detailJSON := meetingTestAudit(t, e, "meeting.create")
	if actor != secID || delegated != shared.BossMemberID {
		t.Fatalf("meeting.create audit actor=%q delegated=%q, want %q/boss", actor, delegated, secID)
	}
	if !strings.Contains(detailJSON, meetingID) || !strings.Contains(detailJSON, roomID) {
		t.Fatalf("meeting.create audit detail = %s", detailJSON)
	}
	// No request card exists for a direct create.
	if evs := e.eventTypesSince(before); len(evs["meeting.updated"]) != 1 || len(evs["room.updated"]) != 1 || len(evs["message.created"]) != 0 {
		t.Fatalf("create events meeting.updated=%d room.updated=%d message.created=%d, want 1/1/0",
			len(evs["meeting.updated"]), len(evs["room.updated"]), len(evs["message.created"]))
	}

	// Leader B is recalled to its own room mid-meeting: close must keep it there.
	if _, err := e.app.RoomEnter(e.ctx, leaderB, roomB); err != nil {
		t.Fatalf("recall leaderB to own room: %v", err)
	}
	// Leader C's pre-meeting room closes mid-meeting: fall back to its home room.
	if err := e.store.SetMeetingParticipantPreSite(e.ctx, meetingID, leaderC, roomD); err != nil {
		t.Fatalf("set leaderC pre site: %v", err)
	}
	if err := e.store.CloseRoom(e.ctx, roomD, nowString()); err != nil {
		t.Fatalf("close spare pre room: %v", err)
	}

	beforeClose := e.app.Bus().LastID()
	closed, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID)
	if err != nil {
		t.Fatalf("close meeting: %v", err)
	}
	if closed["status"] != shared.MeetingClosed || closed["roomId"] != roomID {
		t.Fatalf("close result = %v", closed)
	}
	// Restored = Leaders still sited in the meeting room (A, C); stayed = the
	// recalled leader B plus fixed/no-site principals (Boss, CoS).
	if !meetingTestSameIDs(closed["restored"], leaderA, leaderC) {
		t.Fatalf("restored = %v, want leaderA+leaderC", closed["restored"])
	}
	if !meetingTestSameIDs(closed["stayed"], "boss", secID, leaderB) {
		t.Fatalf("stayed = %v, want boss+cos+leaderB", closed["stayed"])
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leaderA site after close = %s, want pre site %s", got, roomA)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("recalled leaderB site after close = %s, want preserved %s", got, roomB)
	}
	if got := e.siteRow(leaderC); got != roomC {
		t.Fatalf("leaderC site after close = %s, want home fallback %s", got, roomC)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after close = %s, want CoS Chat %s", got, bossRoom)
	}
	closedRoom, _, _ := e.store.GetRoom(e.ctx, roomID)
	if closedRoom.Status != shared.RoomClosed {
		t.Fatalf("meeting room status = %s, want closed", closedRoom.Status)
	}
	closedMtg, _, _ := e.store.GetMeeting(e.ctx, meetingID)
	if closedMtg.Status != shared.MeetingClosed || closedMtg.ClosedBy != shared.BossMemberID || closedMtg.ClosedAt == "" {
		t.Fatalf("closed meeting row = %+v", closedMtg)
	}
	closeEvs := e.eventTypesSince(beforeClose)
	if len(closeEvs["meeting.updated"]) != 1 || len(closeEvs["room.closed"]) != 1 || len(closeEvs["message.updated"]) != 0 {
		t.Fatalf("close events meeting.updated=%d room.closed=%d message.updated=%d, want 1/1/0",
			len(closeEvs["meeting.updated"]), len(closeEvs["room.closed"]), len(closeEvs["message.updated"]))
	}
	if len(closeEvs["site.changed"]) != 2 || meetingTestSiteEvents(t, closeEvs["site.changed"], SiteReasonMeetingLeave) != 2 {
		t.Fatalf("close site.changed = %d (meeting_leave=%d), want 2 (leaders only)",
			len(closeEvs["site.changed"]), meetingTestSiteEvents(t, closeEvs["site.changed"], SiteReasonMeetingLeave))
	}
	actor, delegated, _ = meetingTestAudit(t, e, "meeting.close")
	if actor != shared.BossMemberID || delegated != "" {
		t.Fatalf("meeting.close audit actor=%q delegated=%q, want boss/''", actor, delegated)
	}

	// Closed room is read-only for sending / room_enter.
	if _, err := e.app.RoomEnter(e.ctx, leaderA, roomID); err == nil {
		t.Fatalf("room_enter into a closed meeting room should fail")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeRoomClosed {
		t.Fatalf("room_enter closed meeting error = %v, want ROOM_CLOSED", err)
	}

	// requested → cancelled: card declined, no room created, no site change.
	req, err := e.app.RequestMeeting(e.ctx, leaderA, MeetingCreateInput{Title: "Cancel me"})
	if err != nil {
		t.Fatalf("request meeting for cancel: %v", err)
	}
	_, pending := meetingTestCard(t, e, roomA, req.ID)
	if pending.Status != shared.CardPending {
		t.Fatalf("cancel target card = %+v, want pending", pending)
	}
	roomsBeforeCancel := meetingTestRoomCount(e, shared.RoomMeeting)
	beforeCancel := e.app.Bus().LastID()
	cancelled, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, req.ID)
	if err != nil {
		t.Fatalf("cancel requested meeting: %v", err)
	}
	if cancelled["status"] != shared.MeetingCancelled {
		t.Fatalf("cancel status = %v, want cancelled", cancelled)
	}
	if _, hasRoom := cancelled["roomId"]; hasRoom {
		t.Fatalf("cancelled meeting should not return a roomId: %v", cancelled)
	}
	if got := meetingTestIDs(cancelled["restored"]); len(got) != 0 {
		t.Fatalf("cancel restored = %v, want empty", got)
	}
	if got := meetingTestIDs(cancelled["stayed"]); len(got) != 0 {
		t.Fatalf("cancel stayed = %v, want empty", got)
	}
	if got := meetingTestRoomCount(e, shared.RoomMeeting); got != roomsBeforeCancel {
		t.Fatalf("cancel created a meeting room: %d → %d", roomsBeforeCancel, got)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("cancel moved leaderA site to %s", got)
	}
	cancelledRow, _, _ := e.store.GetMeeting(e.ctx, req.ID)
	if cancelledRow.Status != shared.MeetingCancelled || cancelledRow.RoomID != "" || cancelledRow.ClosedBy != shared.BossMemberID || cancelledRow.ClosedAt == "" {
		t.Fatalf("cancelled meeting row = %+v", cancelledRow)
	}
	_, declined := meetingTestCard(t, e, roomA, req.ID)
	if declined.Status != shared.CardDeclined {
		t.Fatalf("card after cancel = %+v, want declined", declined)
	}
	cancelEvs := e.eventTypesSince(beforeCancel)
	if len(cancelEvs["meeting.updated"]) != 1 || len(cancelEvs["message.updated"]) != 1 {
		t.Fatalf("cancel events meeting.updated=%d message.updated=%d, want 1/1",
			len(cancelEvs["meeting.updated"]), len(cancelEvs["message.updated"]))
	}
	if len(cancelEvs["room.closed"]) != 0 || len(cancelEvs["site.changed"]) != 0 || len(cancelEvs["room.updated"]) != 0 {
		t.Fatalf("cancel emitted room/site events: room.closed=%d site.changed=%d room.updated=%d",
			len(cancelEvs["room.closed"]), len(cancelEvs["site.changed"]), len(cancelEvs["room.updated"]))
	}
	actor, delegated, _ = meetingTestAudit(t, e, "meeting.decline")
	if actor != shared.BossMemberID || delegated != "" {
		t.Fatalf("meeting.decline audit actor=%q delegated=%q, want boss/''", actor, delegated)
	}
	// Cancelled meetings cannot be confirmed (409) and closing again is idempotent.
	if _, err := e.app.ConfirmMeeting(e.ctx, shared.BossMemberID, req.ID); err == nil {
		t.Fatalf("confirm cancelled meeting should conflict")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeMeetingStateConflict {
		t.Fatalf("confirm cancelled meeting error = %v, want MEETING_STATE_CONFLICT", err)
	}
	beforeIdem := e.app.Bus().LastID()
	if again, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, req.ID); err != nil || again["status"] != shared.MeetingCancelled {
		t.Fatalf("idempotent cancel = %v err=%v", again, err)
	}
	if evs := e.eventTypesSince(beforeIdem); len(evs["meeting.updated"]) != 0 || len(evs["message.updated"]) != 0 {
		t.Fatalf("idempotent cancel re-emitted events: %v", evs)
	}
}

// TestMeetingM7CloseAfterBossRecall: if the boss (and therefore the cos
// following it) was recalled to a leader room mid-meeting, close leaves all
// recalled members where they are (restored is empty, stayed lists them).
func TestMeetingM7CloseAfterBossRecall(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()
	out, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Boss recall", ParticipantIDs: []string{leaderA},
	})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingID := out["meetingId"].(string)
	roomID := out["roomId"].(string)
	// Boss speaks in leader A's room: Boss has no site, CoS stays in CoS Chat,
	// and the leader-room force-recall pulls leader A to roomA.
	e.bossSend(roomA, "back to your room")
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after recall: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after boss recall = %s, want CoS Chat %s", got, bossRoom)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leaderA site after boss recall = %s, want %s", got, roomA)
	}
	closed, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID)
	if err != nil {
		t.Fatalf("close recalled meeting: %v", err)
	}
	if closed["status"] != shared.MeetingClosed {
		t.Fatalf("close status = %v", closed)
	}
	if got := meetingTestIDs(closed["restored"]); len(got) != 0 {
		t.Fatalf("restored after boss recall = %v, want empty", got)
	}
	if !meetingTestSameIDs(closed["stayed"], "boss", secID, leaderA) {
		t.Fatalf("stayed after boss recall = %v, want boss+cos+leaderA", closed["stayed"])
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leaderA site after close = %s, want preserved %s", got, roomA)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after close = %s, want CoS Chat %s", got, bossRoom)
	}
	roomAfter, _, _ := e.store.GetRoom(e.ctx, roomID)
	if roomAfter.Status != shared.RoomClosed {
		t.Fatalf("meeting room = %s, want closed", roomAfter.Status)
	}
}

// TestMeetingM7ListDetailFilters covers ListMeetings default/cancelled status
// filtering, projectId filtering and detail fields.
func TestMeetingM7ListDetailFilters(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader A")
	e.seedCoS()
	now := nowString()
	for _, id := range []string{"proj_one", "proj_two"} {
		if err := e.store.CreateProject(e.ctx, shared.Project{
			ID: id, Name: id, Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create project %s: %v", id, err)
		}
	}

	requested, err := e.app.RequestMeeting(e.ctx, leaderA, MeetingCreateInput{
		Title: "Requested one", Agenda: "agenda one", ProjectID: "proj_one",
	})
	if err != nil {
		t.Fatalf("request meeting: %v", err)
	}
	open1, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Open one", ProjectID: "proj_one",
	})
	if err != nil {
		t.Fatalf("create open1: %v", err)
	}
	open2, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Open two", ProjectID: "proj_two",
	})
	if err != nil {
		t.Fatalf("create open2: %v", err)
	}
	// Close open1 → closed (keeps project one).
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, open1["meetingId"].(string)); err != nil {
		t.Fatalf("close open1: %v", err)
	}
	// Request then cancel → cancelled with project one.
	cancelReq, err := e.app.RequestMeeting(e.ctx, leaderA, MeetingCreateInput{Title: "Cancelled one", ProjectID: "proj_one"})
	if err != nil {
		t.Fatalf("request cancelled: %v", err)
	}
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, cancelReq.ID); err != nil {
		t.Fatalf("cancel request: %v", err)
	}

	idsOf := func(list []shared.Meeting) []string {
		out := make([]string, 0, len(list))
		for _, m := range list {
			out = append(out, m.ID)
		}
		sort.Strings(out)
		return out
	}
	sameIDs := func(list []shared.Meeting, want ...string) bool {
		got := idsOf(list)
		sortedWant := append([]string(nil), want...)
		sort.Strings(sortedWant)
		if len(got) != len(sortedWant) {
			return false
		}
		for i := range got {
			if got[i] != sortedWant[i] {
				return false
			}
		}
		return true
	}

	// Default list: requested|open|closed, cancelled excluded.
	all, err := e.app.ListMeetings(e.ctx, "", "")
	if err != nil {
		t.Fatalf("ListMeetings default: %v", err)
	}
	if !sameIDs(all, requested.ID, open1["meetingId"].(string), open2["meetingId"].(string)) {
		t.Fatalf("default list = %v, want requested+open1+open2 (no cancelled)", idsOf(all))
	}
	for _, m := range all {
		if len(m.Participants) < 2 || m.Participants[0].AgentID != shared.BossMemberID || m.Participants[0].Name != "Boss" {
			t.Fatalf("list participants projection for %s = %+v", m.ID, m.Participants)
		}
	}
	// Explicit cancelled only.
	cancelled, err := e.app.ListMeetings(e.ctx, "cancelled", "")
	if err != nil || !sameIDs(cancelled, cancelReq.ID) {
		t.Fatalf("cancelled list = %v err=%v, want [%s]", idsOf(cancelled), err, cancelReq.ID)
	}
	// status=requested only.
	reqOnly, err := e.app.ListMeetings(e.ctx, "requested", "")
	if err != nil || !sameIDs(reqOnly, requested.ID) {
		t.Fatalf("requested list = %v err=%v", idsOf(reqOnly), err)
	}
	// status=open,closed union.
	oc, err := e.app.ListMeetings(e.ctx, "open,closed", "")
	if err != nil || !sameIDs(oc, open1["meetingId"].(string), open2["meetingId"].(string)) {
		t.Fatalf("open,closed list = %v err=%v", idsOf(oc), err)
	}
	// project filter: default statuses under proj_one → requested + closed.
	p1, err := e.app.ListMeetings(e.ctx, "", "proj_one")
	if err != nil || !sameIDs(p1, requested.ID, open1["meetingId"].(string)) {
		t.Fatalf("project one list = %v err=%v", idsOf(p1), err)
	}
	p2, err := e.app.ListMeetings(e.ctx, "", "proj_two")
	if err != nil || !sameIDs(p2, open2["meetingId"].(string)) {
		t.Fatalf("project two list = %v err=%v", idsOf(p2), err)
	}
	// project filter + explicit cancelled.
	p1c, err := e.app.ListMeetings(e.ctx, "cancelled", "proj_one")
	if err != nil || !sameIDs(p1c, cancelReq.ID) {
		t.Fatalf("project one cancelled = %v err=%v", idsOf(p1c), err)
	}
	// Unknown status → BAD_ARG.
	if _, err := e.app.ListMeetings(e.ctx, "bogus", ""); err == nil {
		t.Fatalf("invalid status should fail")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("invalid status error = %v, want BAD_ARG", err)
	}

	// Detail exposes links/agenda/times and participants.
	d, err := e.app.GetMeetingDetail(e.ctx, requested.ID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if d.Title != "Requested one" || d.Agenda != "agenda one" || d.ProjectID != "proj_one" || d.Status != shared.MeetingRequested {
		t.Fatalf("detail = %+v", d)
	}
	if d.CreatedAt == "" || len(d.Participants) != 3 {
		t.Fatalf("detail participants/createdAt = %+v", d)
	}
	closedDetail, err := e.app.GetMeetingDetail(e.ctx, open1["meetingId"].(string))
	if err != nil {
		t.Fatalf("closed detail: %v", err)
	}
	if closedDetail.RoomID == "" || closedDetail.ClosedAt == "" || closedDetail.Status != shared.MeetingClosed {
		t.Fatalf("closed detail = %+v", closedDetail)
	}
	if _, err := e.app.GetMeetingDetail(e.ctx, "mtg_missing"); err == nil {
		t.Fatalf("missing detail should fail")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("missing detail error = %v, want NOT_FOUND", err)
	}
}
