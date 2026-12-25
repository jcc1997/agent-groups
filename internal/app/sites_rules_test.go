package app

import (
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// T3a site rules: CoS is fixed in CoS Chat, Niuma is fixed in its team office,
// Leader moves with its sends/room_enter and can be force-recalled, and Boss
// has no site row. These are end-to-end app tests backed by real SQLite.

func t3aSiteChangedEvents(t *testing.T, e *m7Env, before int64) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range e.eventTypesSince(before)["site.changed"] {
		var p map[string]any
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatalf("decode site.changed: %v", err)
		}
		out = append(out, p)
	}
	return out
}

func t3aAssertNoSiteEventsFor(t *testing.T, label string, events []map[string]any, agentIDs ...string) {
	t.Helper()
	want := make(map[string]bool, len(agentIDs))
	for _, id := range agentIDs {
		want[id] = true
	}
	for _, p := range events {
		if agentID, _ := p["agentId"].(string); want[agentID] {
			t.Fatalf("%s: unexpected site.changed for %s: %v", label, agentID, p)
		}
	}
}

func t3aAssertHasSiteEvent(t *testing.T, label string, events []map[string]any, agentID, reason, roomID string) {
	t.Helper()
	for _, p := range events {
		if p["agentId"] == agentID && p["reason"] == reason && p["currentRoomId"] == roomID {
			return
		}
	}
	t.Fatalf("%s: missing site.changed for %s reason=%s room=%s in %v", label, agentID, reason, roomID, events)
}

func t3aCoSCursor(t *testing.T, e *m7Env, agentID, roomID string) int64 {
	t.Helper()
	cursor, err := e.store.CursorGet(e.ctx, agentID, rooms.RoomScope(roomID))
	if err != nil {
		t.Fatalf("cursor get %s/%s: %v", agentID, roomID, err)
	}
	return cursor
}

// t3aAssertOffSiteCoSSendKeepsUnread verifies an off-site CoS room_say did not
// advance its cursor in that room: default room_read still returns the prior
// unread message, then advances the room cursor to the max returned seq and
// clears the unread state.
func t3aAssertOffSiteCoSSendKeepsUnread(t *testing.T, e *m7Env, agentID, roomID string, priorSeq, cursorBeforeSend int64) {
	t.Helper()
	cursor, err := e.store.CursorGet(e.ctx, agentID, rooms.RoomScope(roomID))
	if err != nil {
		t.Fatalf("cursor after off-site cos room_say: %v", err)
	}
	if cursor != cursorBeforeSend {
		t.Fatalf("cursor after off-site cos room_say = %d, want %d (must not swallow unread)", cursor, cursorBeforeSend)
	}
	room, found, rerr := e.store.GetRoom(e.ctx, roomID)
	if rerr != nil || !found {
		t.Fatalf("get room for unread check: found=%v err=%v", found, rerr)
	}
	agent, found, aerr := e.store.GetAgent(e.ctx, agentID)
	if aerr != nil || !found {
		t.Fatalf("get agent for unread check: found=%v err=%v", found, aerr)
	}
	unreadBefore, uerr := e.app.hasUnreadVisibleAfter(e.ctx, e.store, room, agent, cursor)
	if uerr != nil || !unreadBefore {
		t.Fatalf("room unread before room_read after off-site cos room_say = %v err=%v, want true", unreadBefore, uerr)
	}
	seqs := roomReadSeqs(t, e, agentID, map[string]any{"roomId": roomID})
	sawPrior := false
	var maxRead int64
	for _, seq := range seqs {
		if seq == priorSeq {
			sawPrior = true
		}
		if seq > maxRead {
			maxRead = seq
		}
	}
	if !sawPrior {
		t.Fatalf("default room_read after off-site cos room_say seqs = %v, want prior seq %d", seqs, priorSeq)
	}
	if maxRead < priorSeq {
		t.Fatalf("default room_read after off-site cos room_say max = %d, want >= prior seq %d", maxRead, priorSeq)
	}
	cursorAfter, cerr := e.store.CursorGet(e.ctx, agentID, rooms.RoomScope(roomID))
	if cerr != nil {
		t.Fatalf("cursor after room_read: %v", cerr)
	}
	if cursorAfter != maxRead {
		t.Fatalf("cursor after room_read = %d, want max returned seq %d (room_read marks returned messages read)", cursorAfter, maxRead)
	}
	unreadAfter, uerr := e.app.hasUnreadVisibleAfter(e.ctx, e.store, room, agent, cursorAfter)
	if uerr != nil || unreadAfter {
		t.Fatalf("room unread after room_read = %v err=%v, want false", unreadAfter, uerr)
	}
}

func t3aAssertBossNoSiteRow(t *testing.T, e *m7Env, label string) {
	t.Helper()
	if _, has, err := e.store.GetSite(e.ctx, shared.BossMemberID); err != nil || has {
		t.Fatalf("%s: boss site row has=%v err=%v, want none", label, has, err)
	}
}

func TestT3aCoSSiteFixedAcrossBossMeetingAcceptanceAndRooms(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	niumaA, officeA := e.createNiuma(leaderA, "Niuma A")
	secID, bossRoom := e.seedCoS()

	assertFixed := func(label string) {
		t.Helper()
		if got := e.siteRow(secID); got != bossRoom {
			t.Fatalf("%s: cos site row = %s, want CoS Chat %s", label, got, bossRoom)
		}
		if got := e.siteRoom(secID); got != bossRoom {
			t.Fatalf("%s: CurrentSite(cos) = %s, want CoS Chat %s", label, got, bossRoom)
		}
		t3aAssertBossNoSiteRow(t, e, label)
	}
	applySiteChange := func(principalID, roomID string) []SiteChange {
		t.Helper()
		var changes []SiteChange
		if err := e.store.WithTx(e.ctx, func(q ports.Queries) error {
			var aerr error
			changes, aerr = e.app.ApplySiteChangeTx(e.ctx, q, principalID, roomID, SiteReasonRoomEnter, principalID, "")
			return aerr
		}); err != nil {
			t.Fatalf("ApplySiteChangeTx(%s, %s): %v", principalID, roomID, err)
		}
		return changes
	}

	assertFixed("initial")
	sites, err := e.app.ListSites(e.ctx)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	byID := map[string]shared.Site{}
	for _, s := range sites {
		byID[s.AgentID] = s
	}
	if _, ok := byID[shared.BossMemberID]; ok {
		t.Fatalf("ListSites projected Boss: %+v", sites)
	}
	if got := byID[secID]; got.CurrentRoomID != bossRoom || got.Role != shared.RoleCoS {
		t.Fatalf("ListSites cos = %+v, want CoS Chat %s", got, bossRoom)
	}
	if got := byID[leaderA]; got.CurrentRoomID != roomA {
		t.Fatalf("ListSites leader A = %+v, want room %s", got, roomA)
	}
	if got := byID[leaderB]; got.CurrentRoomID != roomB {
		t.Fatalf("ListSites leader B = %+v, want room %s", got, roomB)
	}
	if got := byID[niumaA]; got.CurrentRoomID != officeA {
		t.Fatalf("ListSites niuma A = %+v, want office %s", got, officeA)
	}
	if _, serr := e.app.CurrentSite(e.ctx, shared.BossMemberID); serr == nil {
		t.Fatalf("CurrentSite(boss) succeeded, want NOT_FOUND")
	} else if se, ok := shared.AsError(serr); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("CurrentSite(boss) = %v, want NOT_FOUND", serr)
	}

	// Direct site moves (including legacy boss/CoS/Niuma paths) are no-ops.
	before := e.app.Bus().LastID()
	if cs := applySiteChange(shared.BossMemberID, roomA); len(cs) != 0 {
		t.Fatalf("boss ApplySiteChangeTx changes = %+v, want none", cs)
	}
	if cs := applySiteChange(secID, roomA); len(cs) != 0 {
		t.Fatalf("cos ApplySiteChangeTx changes = %+v, want none", cs)
	}
	if cs := applySiteChange(niumaA, roomA); len(cs) != 0 {
		t.Fatalf("niuma ApplySiteChangeTx changes = %+v, want none", cs)
	}
	assertFixed("after direct ApplySiteChangeTx")
	t3aAssertNoSiteEventsFor(t, "direct ApplySiteChangeTx", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID, niumaA)

	// Boss speaks in CoS Chat: the CoS receives that directly (and stays put).
	before = e.app.Bus().LastID()
	e.bossSend(bossRoom, "hello cos")
	e.waitSends(secID, 1)
	assertFixed("after boss CoS Chat send")
	t3aAssertNoSiteEventsFor(t, "boss CoS Chat send", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// Boss changes rooms: a leader-room message force-recalls Leader A from its
	// office, while Boss has no site and CoS stays in CoS Chat with no event.
	if _, err := e.app.RoomEnter(e.ctx, leaderA, officeA); err != nil {
		t.Fatalf("leader A room_enter office: %v", err)
	}
	before = e.app.Bus().LastID()
	bossRecall := e.bossSend(roomA, "A come back")
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leader A site after boss leader-room message = %s, want %s", got, roomA)
	}
	assertFixed("after boss leader-room send")
	t3aAssertNoSiteEventsFor(t, "boss leader-room send", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// CoS room_say in a Leader room keeps CoS Chat fixed (even with unread in
	// the room because CoS is no longer directly delivered there).
	before = e.app.Bus().LastID()
	cursorBeforeSend := t3aCoSCursor(t, e, secID, roomA)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   roomA,
		"messages": []map[string]any{{"kind": "text", "content": []any{"cos to leader A"}}},
	}); terr != nil {
		t.Fatalf("cos room_say in leader room: %v", terr)
	}
	assertFixed("after cos room_say leader room")
	t3aAssertOffSiteCoSSendKeepsUnread(t, e, secID, roomA, bossRecall.Seq, cursorBeforeSend)
	t3aAssertNoSiteEventsFor(t, "cos room_say leader room", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// CoS in a team (office) room: office membership stays T6 scope (CoS is not
	// an office member), so seed membership for this fixture only to exercise
	// the fixed-site rule on a successful team-room room_say.
	now := nowString()
	if aerr := e.store.AddRoomMember(e.ctx, shared.RoomMember{
		ID: id.New("mbr"), RoomID: officeA, AgentID: secID, Role: shared.RoleCoS, DisplayName: "Old Humpy", JoinedAt: now,
	}); aerr != nil {
		t.Fatalf("seed cos office membership fixture: %v", aerr)
	}
	priorTeam := sayInOffice(t, e, niumaA, officeA, "", nil, "team prior")
	before = e.app.Bus().LastID()
	cursorBeforeSend = t3aCoSCursor(t, e, secID, officeA)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   officeA,
		"messages": []map[string]any{{"kind": "text", "content": []any{"cos to team room"}}},
	}); terr != nil {
		t.Fatalf("cos room_say in team room: %v", terr)
	}
	assertFixed("after cos room_say team room")
	t3aAssertOffSiteCoSSendKeepsUnread(t, e, secID, officeA, messageSeq(t, priorTeam), cursorBeforeSend)
	t3aAssertNoSiteEventsFor(t, "cos room_say team room", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// CoS room_enter is a fixed-site no-op returning CoS Chat.
	before = e.app.Bus().LastID()
	enterOut, err := e.app.RoomEnter(e.ctx, secID, roomA)
	if err != nil {
		t.Fatalf("cos room_enter: %v", err)
	}
	if enterOut["noOp"] != true || enterOut["fixedSite"] != true || enterOut["currentRoomId"] != bossRoom || enterOut["roomId"] != bossRoom {
		t.Fatalf("cos room_enter result = %v, want fixed CoS Chat %s", enterOut, bossRoom)
	}
	assertFixed("after cos room_enter")
	t3aAssertNoSiteEventsFor(t, "cos room_enter", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// Meeting enter/leave only moves Leaders; CoS stays in CoS Chat.
	before = e.app.Bus().LastID()
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "T3a sync", Agenda: "agenda", ParticipantIDs: []string{leaderA, leaderB},
	})
	if err != nil {
		t.Fatalf("CreateMeetingDirect: %v", err)
	}
	meetingRoom := res["roomId"].(string)
	meetingID := res["meetingId"].(string)
	if got := e.siteRow(leaderA); got != meetingRoom {
		t.Fatalf("leader A site after meeting enter = %s, want %s", got, meetingRoom)
	}
	if got := e.siteRow(leaderB); got != meetingRoom {
		t.Fatalf("leader B site after meeting enter = %s, want %s", got, meetingRoom)
	}
	assertFixed("after meeting enter")
	t3aAssertNoSiteEventsFor(t, "meeting enter", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	meetingPrior := e.bossSend(meetingRoom, "meeting prior")
	before = e.app.Bus().LastID()
	cursorBeforeSend = t3aCoSCursor(t, e, secID, meetingRoom)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   meetingRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{"cos in meeting"}}},
	}); terr != nil {
		t.Fatalf("cos room_say in meeting: %v", terr)
	}
	assertFixed("after cos room_say meeting")
	t3aAssertOffSiteCoSSendKeepsUnread(t, e, secID, meetingRoom, meetingPrior.Seq, cursorBeforeSend)
	t3aAssertNoSiteEventsFor(t, "cos room_say meeting", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	before = e.app.Bus().LastID()
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID); err != nil {
		t.Fatalf("CloseMeeting: %v", err)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leader A site after meeting close = %s, want %s", got, roomA)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("leader B site after meeting close = %s, want %s", got, roomB)
	}
	assertFixed("after meeting close")
	t3aAssertNoSiteEventsFor(t, "meeting close", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// Acceptance submit + Boss decision keep CoS fixed and Boss without a site.
	now = nowString()
	proj := shared.Project{ID: "proj-t3a", Name: "T3a", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if perr := e.store.CreateProject(e.ctx, proj); perr != nil {
		t.Fatalf("create project: %v", perr)
	}
	req := shared.Issue{ID: "req-t3a", ProjectID: proj.ID, Title: "T3a acceptance", Goal: "g", OwnerAgentID: leaderA, Status: shared.IssueOpen, CreatedAt: now, UpdatedAt: now}
	if ierr := e.store.CreateIssue(e.ctx, req); ierr != nil {
		t.Fatalf("create issue: %v", ierr)
	}
	before = e.app.Bus().LastID()
	accOut, terr := e.callTool(leaderA, "acceptance_submit", map[string]any{
		"issueId": req.ID, "summary": "done", "howVerified": "go test", "evidence": []string{"cmd:go test"}, "branch": "feat/x",
	})
	if terr != nil {
		t.Fatalf("acceptance_submit: %v", terr)
	}
	accRoom, _ := accOut["roomId"].(string)
	cardID, _ := accOut["acceptanceId"].(string)
	if accRoom == "" || cardID == "" {
		t.Fatalf("acceptance_submit response = %v", accOut)
	}
	assertFixed("after acceptance_submit")
	t3aAssertNoSiteEventsFor(t, "acceptance_submit", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	before = e.app.Bus().LastID()
	e.bossSend(accRoom, "reviewing acceptance")
	e.bossDecide(accRoom, cardID, shared.DecisionApproved)
	assertFixed("after acceptance decision")
	t3aAssertNoSiteEventsFor(t, "acceptance open/close", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)
}

func TestT3aLeaderSiteMovesRoomEnterAndForceRecall(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	_, officeA := e.createNiuma(leaderA, "Niuma A")
	_, officeB := e.createNiuma(leaderB, "Niuma B")
	secID, bossRoom := e.seedCoS()
	_ = roomB

	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leader A initial site = %s, want %s", got, roomA)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("leader B initial site = %s, want %s", got, roomB)
	}

	// Leader room_enter to its team office works and emits room_enter.
	before := e.app.Bus().LastID()
	enterOut, err := e.app.RoomEnter(e.ctx, leaderA, officeA)
	if err != nil {
		t.Fatalf("leader A room_enter office: %v", err)
	}
	if enterOut["currentRoomId"] != officeA || enterOut["previousRoomId"] != roomA || enterOut["roomId"] != officeA {
		t.Fatalf("leader A room_enter result = %v", enterOut)
	}
	if got := e.siteRow(leaderA); got != officeA {
		t.Fatalf("leader A site after room_enter office = %s, want %s", got, officeA)
	}
	t3aAssertHasSiteEvent(t, "leader room_enter office", t3aSiteChangedEvents(t, e, before), leaderA, SiteReasonRoomEnter, officeA)

	// Leader room_say to its own Leader room moves site there.
	before = e.app.Bus().LastID()
	if _, terr := e.callTool(leaderA, "room_say", map[string]any{
		"roomId":   roomA,
		"messages": []map[string]any{{"kind": "text", "content": []any{"back in leader room"}}},
	}); terr != nil {
		t.Fatalf("leader A room_say leader room: %v", terr)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leader A site after room_say leader room = %s, want %s", got, roomA)
	}
	t3aAssertHasSiteEvent(t, "leader room_say leader room", t3aSiteChangedEvents(t, e, before), leaderA, SiteReasonSend, roomA)

	// Leader room_say to its team office moves site there too.
	before = e.app.Bus().LastID()
	if _, terr := e.callTool(leaderA, "room_say", map[string]any{
		"roomId":   officeA,
		"messages": []map[string]any{{"kind": "text", "content": []any{"back in team room"}}},
	}); terr != nil {
		t.Fatalf("leader A room_say team room: %v", terr)
	}
	if got := e.siteRow(leaderA); got != officeA {
		t.Fatalf("leader A site after room_say team room = %s, want %s", got, officeA)
	}
	t3aAssertHasSiteEvent(t, "leader room_say team room", t3aSiteChangedEvents(t, e, before), leaderA, SiteReasonSend, officeA)

	// Meeting room: Boss mention force-recalls a Leader who moved back to its
	// office.
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "T3a recall", Agenda: "agenda", ParticipantIDs: []string{leaderA, leaderB},
	})
	if err != nil {
		t.Fatalf("CreateMeetingDirect: %v", err)
	}
	meetingRoom := res["roomId"].(string)
	if _, err := e.app.RoomEnter(e.ctx, leaderB, officeB); err != nil {
		t.Fatalf("leader B room_enter office: %v", err)
	}
	before = e.app.Bus().LastID()
	e.bossSend(meetingRoom, "B please rejoin", leaderB)
	if got := e.siteRow(leaderB); got != meetingRoom {
		t.Fatalf("leader B site after boss mention = %s, want %s", got, meetingRoom)
	}
	t3aAssertHasSiteEvent(t, "boss mention recall", t3aSiteChangedEvents(t, e, before), leaderB, SiteReasonForceRecall, meetingRoom)

	// CoS mention also force-recalls a Leader; CoS itself stays in CoS Chat.
	if _, err := e.app.RoomEnter(e.ctx, leaderB, officeB); err != nil {
		t.Fatalf("leader B leave meeting again: %v", err)
	}
	before = e.app.Bus().LastID()
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   meetingRoom,
		"mentions": []string{leaderB},
		"messages": []map[string]any{{"kind": "text", "content": []any{"B please join"}}},
	}); terr != nil {
		t.Fatalf("cos mention room_say: %v", terr)
	}
	if got := e.siteRow(leaderB); got != meetingRoom {
		t.Fatalf("leader B site after cos mention = %s, want %s", got, meetingRoom)
	}
	t3aAssertHasSiteEvent(t, "cos mention recall", t3aSiteChangedEvents(t, e, before), leaderB, SiteReasonForceRecall, meetingRoom)
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after mention recall = %s, want CoS Chat %s", got, bossRoom)
	}
}

func TestT3aNiumaSiteFixedAndNotRecallable(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	niumaA, office := e.createNiuma(leaderA, "Niuma A")
	secID, bossRoom := e.seedCoS()

	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma initial site = %s, want office %s", got, office)
	}

	// Leader posts a root mentioning Niuma, then Niuma replies in the thread.
	root := sayInOffice(t, e, leaderA, office, "", []string{niumaA}, "root for Niuma")
	e.waitSends(niumaA, 1)
	e.waitCaughtUp(niumaA, office)

	before := e.app.Bus().LastID()
	reply := sayInOffice(t, e, niumaA, office, messageID(t, root), nil, "thread reply")
	if got, _ := reply["threadRootId"].(string); got != messageID(t, root) {
		t.Fatalf("niuma thread reply threadRootId = %q, want %q", got, messageID(t, root))
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after thread room_say = %s, want office %s", got, office)
	}
	t3aAssertNoSiteEventsFor(t, "niuma thread room_say", t3aSiteChangedEvents(t, e, before), niumaA)

	// Niuma main-timeline room_say also keeps the office site.
	before = e.app.Bus().LastID()
	sayInOffice(t, e, niumaA, office, "", nil, "main reply")
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after main room_say = %s, want office %s", got, office)
	}
	t3aAssertNoSiteEventsFor(t, "niuma main room_say", t3aSiteChangedEvents(t, e, before), niumaA)

	// room_enter is rejected for Niuma (own office, leader room, meeting room).
	for _, roomID := range []string{office, roomA} {
		if _, err := e.app.RoomEnter(e.ctx, niumaA, roomID); err == nil {
			t.Fatalf("niuma room_enter %s succeeded, want FORBIDDEN", roomID)
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden {
			t.Fatalf("niuma room_enter %s = %v, want FORBIDDEN", roomID, err)
		}
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after rejected room_enter = %s, want office %s", got, office)
	}

	// Niuma is a meeting participant but is never moved into the meeting room,
	// and Boss/CoS mentions never force-recall it out of the office.
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "T3a niuma meeting", Agenda: "agenda", ParticipantIDs: []string{leaderA, niumaA},
	})
	if err != nil {
		t.Fatalf("CreateMeetingDirect: %v", err)
	}
	meetingRoom := res["roomId"].(string)
	if got := e.siteRow(leaderA); got != meetingRoom {
		t.Fatalf("leader A site after meeting enter = %s, want %s", got, meetingRoom)
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after meeting enter = %s, want office %s", got, office)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after meeting enter = %s, want CoS Chat %s", got, bossRoom)
	}
	if _, err := e.app.RoomEnter(e.ctx, niumaA, meetingRoom); err == nil {
		t.Fatalf("niuma room_enter meeting room succeeded, want FORBIDDEN")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden {
		t.Fatalf("niuma room_enter meeting room = %v, want FORBIDDEN", err)
	}

	before = e.app.Bus().LastID()
	e.bossSend(meetingRoom, "Niuma please join", niumaA)
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after boss mention = %s, want office %s", got, office)
	}
	t3aAssertNoSiteEventsFor(t, "boss mention niuma", t3aSiteChangedEvents(t, e, before), niumaA)

	before = e.app.Bus().LastID()
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   meetingRoom,
		"mentions": []string{niumaA},
		"messages": []map[string]any{{"kind": "text", "content": []any{"Niuma please join"}}},
	}); terr != nil {
		t.Fatalf("cos mention niuma room_say: %v", terr)
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after cos mention = %s, want office %s", got, office)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after mentioning niuma = %s, want CoS Chat %s", got, bossRoom)
	}
	t3aAssertNoSiteEventsFor(t, "cos mention niuma", t3aSiteChangedEvents(t, e, before), niumaA, secID)

	// Closing the meeting also leaves Niuma fixed in its office.
	before = e.app.Bus().LastID()
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, res["meetingId"].(string)); err != nil {
		t.Fatalf("CloseMeeting: %v", err)
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("niuma site after meeting close = %s, want office %s", got, office)
	}
	t3aAssertNoSiteEventsFor(t, "meeting close niuma", t3aSiteChangedEvents(t, e, before), niumaA)
}

func TestT3aBossHasNoSiteAndUnreadProjection(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := e.createLeader("Leader A")
	_, office := e.createNiuma(leaderID, "Niuma A")
	secID, bossRoom := e.seedCoS()
	_ = office

	// Boss has no site row; unread projections still use the Boss read cursor.
	t3aAssertBossNoSiteRow(t, e, "initial")
	if _, err := e.app.CurrentSite(e.ctx, shared.BossMemberID); err == nil {
		t.Fatalf("CurrentSite(boss) succeeded, want NOT_FOUND")
	}

	// Boss posts in the leader room, Leader replies: Boss-side unread sees the
	// reply (cursor advanced by Boss send, not by Leader reply).
	e.bossSend(leaderRoom, "boss to leader")
	e.waitSends(leaderID, 1)
	e.waitCaughtUp(leaderID, leaderRoom)
	if _, terr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId":   leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{"leader reply"}}},
	}); terr != nil {
		t.Fatalf("leader room_say: %v", terr)
	}
	bossCursor, err := e.store.CursorGet(e.ctx, shared.BossMemberID, rooms.RoomScope(leaderRoom))
	if err != nil {
		t.Fatalf("boss cursor: %v", err)
	}
	wantUnread, err := e.store.CountMessagesAfter(e.ctx, leaderRoom, bossCursor)
	if err != nil {
		t.Fatalf("count messages after boss cursor: %v", err)
	}
	if wantUnread <= 0 {
		t.Fatalf("leader room boss-unread = %d after leader reply, want > 0", wantUnread)
	}
	summaries, err := e.app.BossRooms(e.ctx, "")
	if err != nil {
		t.Fatalf("BossRooms: %v", err)
	}
	foundLeader := false
	for _, s := range summaries {
		if s.Room.ID == leaderRoom {
			foundLeader = true
			if s.UnreadCount != wantUnread {
				t.Fatalf("BossRooms leader unread = %d, want %d", s.UnreadCount, wantUnread)
			}
		}
	}
	if !foundLeader {
		t.Fatalf("BossRooms missing leader room %s", leaderRoom)
	}
	roomDetail, err := e.app.GetRoom(e.ctx, leaderRoom)
	if err != nil {
		t.Fatalf("GetRoom: %v", err)
	}
	if roomDetail.UnreadCount != wantUnread {
		t.Fatalf("GetRoom leader unread = %d, want %d", roomDetail.UnreadCount, wantUnread)
	}
	leaderDetail, err := e.app.GetAgentDetail(e.ctx, leaderID)
	if err != nil {
		t.Fatalf("GetAgentDetail leader: %v", err)
	}
	if leaderDetail.Agent.UnreadCount != wantUnread {
		t.Fatalf("GET /agents leader unread = %d, want %d (Boss cursor)", leaderDetail.Agent.UnreadCount, wantUnread)
	}
	agents, err := e.app.ListAgentsFiltered(e.ctx, "", shared.RoleLeader)
	if err != nil {
		t.Fatalf("ListAgentsFiltered: %v", err)
	}
	for _, ag := range agents {
		if ag.ID == leaderID && ag.UnreadCount != wantUnread {
			t.Fatalf("GET /agents list leader unread = %d, want %d", ag.UnreadCount, wantUnread)
		}
	}

	// Boss reading the room advances only the Boss cursor and clears the
	// Boss-side projections; no Boss site row is created.
	if _, rerr := e.app.ListMessagesPage(e.ctx, leaderRoom, "", 0, 100); rerr != nil {
		t.Fatalf("boss read leader room: %v", rerr)
	}
	roomDetail, _ = e.app.GetRoom(e.ctx, leaderRoom)
	if roomDetail.UnreadCount != 0 {
		t.Fatalf("GetRoom leader unread after Boss read = %d, want 0", roomDetail.UnreadCount)
	}
	leaderDetail, _ = e.app.GetAgentDetail(e.ctx, leaderID)
	if leaderDetail.Agent.UnreadCount != 0 {
		t.Fatalf("GET /agents leader unread after Boss read = %d, want 0", leaderDetail.Agent.UnreadCount)
	}
	t3aAssertBossNoSiteRow(t, e, "after Boss read leader room")

	// CoS Chat: Boss sends, CoS replies, then GET /cos and GET /agents (CoS)
	// report the Boss-side unread until Boss reads CoS Chat.
	baseSecSends := len(e.rt.sendsFor(secID))
	e.bossSend(bossRoom, "boss to cos")
	e.waitSends(secID, baseSecSends+1)
	e.waitCaughtUp(secID, bossRoom)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   bossRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{"cos reply"}}},
	}); terr != nil {
		t.Fatalf("cos room_say boss room: %v", terr)
	}
	bossCursor, _ = e.store.CursorGet(e.ctx, shared.BossMemberID, rooms.RoomScope(bossRoom))
	wantCosUnread, _ := e.store.CountMessagesAfter(e.ctx, bossRoom, bossCursor)
	if wantCosUnread <= 0 {
		t.Fatalf("cos chat boss-unread = %d after cos reply, want > 0", wantCosUnread)
	}
	cosInfo, err := e.app.GetCoS(e.ctx)
	if err != nil {
		t.Fatalf("GetCoS: %v", err)
	}
	if cosInfo.UnreadCount != wantCosUnread {
		t.Fatalf("GET /cos unread = %d, want %d", cosInfo.UnreadCount, wantCosUnread)
	}
	cosDetail, err := e.app.GetAgentDetail(e.ctx, secID)
	if err != nil {
		t.Fatalf("GetAgentDetail cos: %v", err)
	}
	if cosDetail.Agent.UnreadCount != wantCosUnread {
		t.Fatalf("GET /agents cos unread = %d, want %d", cosDetail.Agent.UnreadCount, wantCosUnread)
	}
	if _, rerr := e.app.ListMessagesPage(e.ctx, bossRoom, "", 0, 100); rerr != nil {
		t.Fatalf("boss read cos chat: %v", rerr)
	}
	cosInfo, _ = e.app.GetCoS(e.ctx)
	if cosInfo.UnreadCount != 0 {
		t.Fatalf("GET /cos unread after Boss read = %d, want 0", cosInfo.UnreadCount)
	}
	cosDetail, _ = e.app.GetAgentDetail(e.ctx, secID)
	if cosDetail.Agent.UnreadCount != 0 {
		t.Fatalf("GET /agents cos unread after Boss read = %d, want 0", cosDetail.Agent.UnreadCount)
	}
	t3aAssertBossNoSiteRow(t, e, "after unread projections")
}

func TestT3aCoSDirectDeliveryGateUsesFixedSite(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()

	// Leader and Boss messages in the leader room: the Leader is sited there,
	// while CoS is fixed in CoS Chat and must not be directly delivered.
	if _, terr := e.callTool(leaderA, "room_say", map[string]any{
		"roomId":   roomA,
		"messages": []map[string]any{{"kind": "text", "content": []any{"leader update"}}},
	}); terr != nil {
		t.Fatalf("leader room_say: %v", terr)
	}
	e.bossSend(roomA, "boss update")
	e.waitSends(leaderA, 1)
	time.Sleep(100 * time.Millisecond) // > delivery window

	if sends := e.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("cos received direct delivery while fixed in CoS Chat: %+v", sends)
	}
	for _, status := range []string{shared.DeliveryPending, shared.DeliveryDispatched, shared.DeliveryApplied, shared.DeliveryFailed} {
		rows, derr := e.store.ListDeliveriesByStatus(e.ctx, status, 200)
		if derr != nil {
			t.Fatalf("ListDeliveriesByStatus(%s): %v", status, derr)
		}
		for _, row := range rows {
			if row.AgentID == secID && row.RoomID == roomA {
				t.Fatalf("delivery row for CoS in leader room (%s): %+v", status, row)
			}
		}
	}

	// CoS has visible unread in the leader room (room latest > cursor) but the
	// site gate keeps it out of direct delivery.
	cursor, err := e.store.CursorGet(e.ctx, secID, rooms.RoomScope(roomA))
	if err != nil {
		t.Fatalf("cos cursor leader room: %v", err)
	}
	latest, err := e.store.LatestSeq(e.ctx, roomA, "")
	if err != nil {
		t.Fatalf("leader room latest seq: %v", err)
	}
	if latest <= cursor {
		t.Fatalf("leader room latest seq %d <= cos cursor %d, want unread", latest, cursor)
	}
	cosAgent, found, err := e.store.GetAgent(e.ctx, secID)
	if err != nil || !found {
		t.Fatalf("get cos agent: found=%v err=%v", found, err)
	}
	room, found, err := e.store.GetRoom(e.ctx, roomA)
	if err != nil || !found {
		t.Fatalf("get leader room: found=%v err=%v", found, err)
	}
	unread, err := e.app.hasUnreadVisibleAfter(e.ctx, e.store, room, cosAgent, cursor)
	if err != nil || !unread {
		t.Fatalf("cos unread in leader room = %v err=%v, want true", unread, err)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after gated leader-room messages = %s, want CoS Chat %s", got, bossRoom)
	}

	// Boss message in CoS Chat is directly delivered to CoS.
	e.bossSend(bossRoom, "hello cos")
	if sends := e.waitSends(secID, 1); len(sends) == 0 {
		t.Fatalf("cos did not receive direct Boss message in CoS Chat")
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after CoS Chat delivery = %s, want CoS Chat %s", got, bossRoom)
	}
}

func TestT3aCoSDecisionsOffSitePreserveUnread(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()

	prior := e.bossSend(roomA, "boss asks approval")
	e.waitSends(leaderA, 1)
	e.waitCaughtUp(leaderA, roomA)
	cardOut, terr := e.callTool(leaderA, "room_say", map[string]any{
		"roomId": roomA,
		"messages": []map[string]any{{
			"kind": "approval_request", "content": []any{"approve deploy"},
			"data": map[string]any{"action": "deploy"},
		}},
	})
	if terr != nil {
		t.Fatalf("leader approval_request room_say: %v", terr)
	}
	cardID, _ := officeSentMessages(t, cardOut)[0]["id"].(string)
	if cardID == "" {
		t.Fatalf("approval card id missing in %v", cardOut)
	}

	// CoS room_say kind=decision in a non-site Leader room must not advance
	// the CoS cursor there (approval_request branch).
	before := e.app.Bus().LastID()
	cursorBeforeDecision := t3aCoSCursor(t, e, secID, roomA)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   roomA,
		"messages": []map[string]any{{"kind": "decision", "data": map[string]any{"refMessageId": cardID, "decision": "approved"}}},
	}); terr != nil {
		t.Fatalf("cos approval decision room_say: %v", terr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after approval decision = %s, want CoS Chat %s", got, bossRoom)
	}
	t3aAssertOffSiteCoSSendKeepsUnread(t, e, secID, roomA, prior.Seq, cursorBeforeDecision)
	t3aAssertNoSiteEventsFor(t, "cos approval decision", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)

	// Acceptance decision branch updates the card in place (no decision message
	// and no actor cursor set); verify it also leaves CoS cursor/unread intact.
	now := nowString()
	proj := shared.Project{ID: "proj-t3a-dec", Name: "T3a decisions", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if perr := e.store.CreateProject(e.ctx, proj); perr != nil {
		t.Fatalf("create project: %v", perr)
	}
	req := shared.Issue{ID: "req-t3a-dec", ProjectID: proj.ID, Title: "T3a decision", Goal: "g", OwnerAgentID: leaderA, Status: shared.IssueOpen, CreatedAt: now, UpdatedAt: now}
	if ierr := e.store.CreateIssue(e.ctx, req); ierr != nil {
		t.Fatalf("create issue: %v", ierr)
	}
	accOut, terr := e.callTool(leaderA, "acceptance_submit", map[string]any{
		"issueId": req.ID, "summary": "done", "howVerified": "go test", "evidence": []string{"cmd:go test"}, "branch": "feat/x",
	})
	if terr != nil {
		t.Fatalf("acceptance_submit: %v", terr)
	}
	accCardID, _ := accOut["acceptanceId"].(string)
	if accCardID == "" {
		t.Fatalf("acceptance card id missing in %v", accOut)
	}
	// The approval branch's room_read above advanced CoS's read position in
	// roomA; add a fresh unread message so the acceptance branch can prove the
	// decision itself does not advance the cursor and room_read still reads it.
	accPrior := e.bossSend(roomA, "boss before acceptance decision")
	before = e.app.Bus().LastID()
	cursorBeforeAccept := t3aCoSCursor(t, e, secID, roomA)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   roomA,
		"messages": []map[string]any{{"kind": "decision", "data": map[string]any{"refMessageId": accCardID, "decision": "approved"}}},
	}); terr != nil {
		t.Fatalf("cos acceptance decision room_say: %v", terr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after acceptance decision = %s, want CoS Chat %s", got, bossRoom)
	}
	t3aAssertOffSiteCoSSendKeepsUnread(t, e, secID, roomA, accPrior.Seq, cursorBeforeAccept)
	t3aAssertNoSiteEventsFor(t, "cos acceptance decision", t3aSiteChangedEvents(t, e, before), shared.BossMemberID, secID)
}

func TestT3aStaleFixedSiteRowsRepaired(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	niumaA, office := e.createNiuma(leaderA, "Niuma A")
	secID, bossRoom := e.seedCoS()
	now := nowString()

	// Simulate legacy rows: Boss row exists, CoS is sited in a Leader room and
	// Niuma is outside its office. Startup normalization corrects all three.
	if err := e.store.SetSite(e.ctx, shared.BossMemberID, roomA, now); err != nil {
		t.Fatalf("seed stale boss site: %v", err)
	}
	if err := e.store.SetSite(e.ctx, secID, roomA, now); err != nil {
		t.Fatalf("seed stale cos site: %v", err)
	}
	if err := e.store.SetSite(e.ctx, niumaA, roomA, now); err != nil {
		t.Fatalf("seed stale niuma site: %v", err)
	}
	e.app.normalizeFixedSites(e.ctx) // same normalization App.Start runs.
	t3aAssertBossNoSiteRow(t, e, "after startup normalization")
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("normalized cos site row = %s, want CoS Chat %s", got, bossRoom)
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("normalized niuma site row = %s, want office %s", got, office)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("normalization changed leader site to %s, want %s", got, roomA)
	}

	// Stale rows written after startup are ignored and lazily repaired by
	// CurrentSite / ListSites; Boss is still absent from the projection even if
	// a stale Boss row exists.
	if err := e.store.SetSite(e.ctx, shared.BossMemberID, roomA, now); err != nil {
		t.Fatalf("re-seed stale boss site: %v", err)
	}
	if err := e.store.SetSite(e.ctx, secID, roomA, now); err != nil {
		t.Fatalf("re-seed stale cos site: %v", err)
	}
	if err := e.store.SetSite(e.ctx, niumaA, roomA, now); err != nil {
		t.Fatalf("re-seed stale niuma site: %v", err)
	}
	sites, err := e.app.ListSites(e.ctx)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	byID := map[string]shared.Site{}
	for _, s := range sites {
		byID[s.AgentID] = s
	}
	if _, ok := byID[shared.BossMemberID]; ok {
		t.Fatalf("ListSites projected stale Boss row: %+v", sites)
	}
	if got := byID[secID]; got.CurrentRoomID != bossRoom {
		t.Fatalf("ListSites cos after stale row = %+v, want CoS Chat %s", got, bossRoom)
	}
	if got := byID[niumaA]; got.CurrentRoomID != office {
		t.Fatalf("ListSites niuma after stale row = %+v, want office %s", got, office)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("lazily repaired cos row = %s, want CoS Chat %s", got, bossRoom)
	}
	if got := e.siteRow(niumaA); got != office {
		t.Fatalf("lazily repaired niuma row = %s, want office %s", got, office)
	}
	// Normalization is idempotent and removes the stale Boss row again.
	e.app.normalizeFixedSites(e.ctx)
	t3aAssertBossNoSiteRow(t, e, "after second normalization")
}
