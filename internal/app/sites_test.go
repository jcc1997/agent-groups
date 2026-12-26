package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/events"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// ----- B1 (M7 site/card/delivery) test harness (self-contained; distinct from
// the legacy testenv_test.go helpers owned by B5) -----

type m7Send struct {
	agentID string
	text    string
}

type m7FakeRuntime struct {
	mu     sync.Mutex
	sends  []m7Send
	spawns map[string]runtime.AgentSpec
	events chan runtime.Event
}

func (f *m7FakeRuntime) Spawn(_ context.Context, spec runtime.AgentSpec) error {
	f.mu.Lock()
	if f.spawns == nil {
		f.spawns = map[string]runtime.AgentSpec{}
	}
	f.spawns[spec.AgentID] = spec
	f.mu.Unlock()
	select {
	case f.events <- runtime.Event{Type: runtime.EventReady, AgentID: spec.AgentID, Status: shared.AgentIdle}:
	default:
	}
	return nil
}

func (f *m7FakeRuntime) Send(_ context.Context, agentID, text string, mode runtime.Mode) (runtime.Mode, error) {
	f.mu.Lock()
	f.sends = append(f.sends, m7Send{agentID: agentID, text: text})
	f.mu.Unlock()
	return mode, nil
}

func (f *m7FakeRuntime) Cancel(context.Context, string) error { return nil }
func (f *m7FakeRuntime) Stop(context.Context, string) error   { return nil }
func (f *m7FakeRuntime) Events() <-chan runtime.Event         { return f.events }

func (f *m7FakeRuntime) sendsFor(agentID string) []m7Send {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]m7Send, 0, len(f.sends))
	for _, s := range f.sends {
		if s.agentID == agentID {
			out = append(out, s)
		}
	}
	return out
}

type m7Env struct {
	t     *testing.T
	ctx   context.Context
	app   *App
	store *sqlite.Store
	db    *sqlite.DB
	rt    *m7FakeRuntime
	dir   string
}

func newM7Env(t *testing.T) *m7Env {
	t.Helper()
	return newM7EnvOpts(t, 20*time.Millisecond, nil)
}

func newM7EnvWindow(t *testing.T, window time.Duration) *m7Env {
	t.Helper()
	return newM7EnvOpts(t, window, nil)
}

// newM7EnvOpts builds the B1/B4 test env and lets tests tweak Deps (e.g. Git).
func newM7EnvOpts(t *testing.T, window time.Duration, mutate func(*Deps)) *m7Env {
	t.Helper()
	dir := t.TempDir()
	if err := config.WriteDefault(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatalf("write default config: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := db.NewStore()
	rt := &m7FakeRuntime{events: make(chan runtime.Event, 128)}
	deps := Deps{
		Store: store, Runtime: rt, DataDir: dir, Version: "test",
		MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: window,
		Knowledge: files.NewKnowledgeWriter(dir), Boards: boards.New(dir),
		MCPQPS: 100000,
	}
	if mutate != nil {
		mutate(&deps)
	}
	a := New(deps)
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	t.Cleanup(func() {
		cancel()
		shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		a.Shutdown(shutdown)
		_ = db.Close()
	})
	return &m7Env{t: t, ctx: ctx, app: a, store: store, db: db, rt: rt, dir: dir}
}

func (e *m7Env) createLeader(name string) (agentID, roomID string) {
	e.t.Helper()
	res, err := e.app.CreateLeader(e.ctx, shared.CreateAgentInput{
		Name: name, Runtime: shared.RuntimeDSH, Model: "test-model", Provider: "test-provider",
	})
	if err != nil {
		e.t.Fatalf("create leader %s: %v", name, err)
	}
	return res.Agent.ID, res.RoomID
}

func (e *m7Env) createNiuma(leaderID, name string) (agentID, roomID string) {
	e.t.Helper()
	res, err := e.app.CreateNiuma(e.ctx, leaderID, shared.WorkerCreateInput{
		Name: name, Runtime: shared.RuntimeDSH, Prompt: "do the work",
	}, shared.BossMemberID)
	if err != nil {
		e.t.Fatalf("create niuma %s: %v", name, err)
	}
	return res.Agent.ID, res.RoomID
}

// seedCoS inserts the singleton cos agent + boss room and adds the
// cos to every existing leader/acceptance room (what B2's POST /cos
// does in production), plus the cos fixed site = boss room (Boss has no site).
func (e *m7Env) seedCoS() (agentID, bossRoomID string) {
	e.t.Helper()
	now := nowString()
	secID := "sec-" + id.New("a")[2:]
	sec := shared.Agent{ID: secID, Role: shared.RoleCoS, Name: "Old Humpy", Status: shared.AgentCreated, Runtime: shared.RuntimeDSH, NodeID: "", CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateAgent(e.ctx, sec, `{"role":"cos","skills":["talk-to-leaders"]}`); err != nil {
		e.t.Fatalf("seed cos agent: %v", err)
	}
	bossRoomID = id.New("room")
	room := shared.Room{ID: bossRoomID, Kind: shared.RoomBoss, Title: "Old Humpy", Status: shared.RoomOpen, CreatedAt: now}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: bossRoomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: bossRoomID, AgentID: secID, Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now},
	}
	if err := e.store.CreateRoom(e.ctx, room, members); err != nil {
		e.t.Fatalf("seed boss room: %v", err)
	}
	allRooms, err := e.store.ListRooms(e.ctx)
	if err != nil {
		e.t.Fatalf("list rooms: %v", err)
	}
	for _, r := range allRooms {
		if r.ID == bossRoomID {
			continue
		}
		if r.Kind == shared.RoomLeader || r.Kind == shared.RoomAcceptance || r.Kind == shared.RoomMeeting {
			if _, found, err := e.store.GetRoomMemberByAgent(e.ctx, r.ID, secID); err == nil && !found {
				_ = e.store.AddRoomMember(e.ctx, shared.RoomMember{
					ID: id.New("mbr"), RoomID: r.ID, AgentID: secID, Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now,
				})
			}
		}
	}
	_ = e.store.SetSite(e.ctx, secID, bossRoomID, now)
	return secID, bossRoomID
}

func (e *m7Env) siteRoom(principalID string) string {
	e.t.Helper()
	s, err := e.app.CurrentSite(e.ctx, principalID)
	if err != nil {
		e.t.Fatalf("current site %s: %v", principalID, err)
	}
	return s.CurrentRoomID
}

func (e *m7Env) siteRow(principalID string) string {
	e.t.Helper()
	s, ok, err := e.store.GetSite(e.ctx, principalID)
	if err != nil || !ok {
		e.t.Fatalf("site row %s: ok=%v err=%v", principalID, ok, err)
	}
	return s.CurrentRoomID
}

func (e *m7Env) eventsSince(after int64) []events.Event {
	replay, _, cancel := e.app.Bus().Subscribe(after, 512)
	cancel()
	return replay
}

func (e *m7Env) eventTypesSince(after int64) map[string][]json.RawMessage {
	out := map[string][]json.RawMessage{}
	for _, ev := range e.eventsSince(after) {
		out[ev.Type] = append(out[ev.Type], ev.Data)
	}
	return out
}

func (e *m7Env) bossSend(roomID, text string, mentions ...string) shared.Message {
	e.t.Helper()
	msg, err := e.app.BossSendMessage(e.ctx, roomID, shared.BossMessageInput{Kind: shared.MessageText, Content: shared.TextContent(text), Mentions: mentions})
	if err != nil {
		e.t.Fatalf("boss send: %v", err)
	}
	return msg
}

func (e *m7Env) bossDecide(roomID, refID, decision string) shared.Message {
	e.t.Helper()
	data, _ := json.Marshal(shared.DecisionData{RefMessageID: refID, Decision: decision})
	msg, err := e.app.BossSendMessage(e.ctx, roomID, shared.BossMessageInput{Kind: shared.MessageDecision, Data: data})
	if err != nil {
		e.t.Fatalf("boss decide: %v", err)
	}
	return msg
}

func (e *m7Env) callTool(agentID, tool string, args any) (map[string]any, *shared.Error) {
	e.t.Helper()
	raw, _ := json.Marshal(args)
	data, err := e.app.CallTool(e.ctx, agentID, tool, raw)
	if err != nil {
		if se, ok := shared.AsError(err); ok {
			return nil, se
		}
		e.t.Fatalf("tool %s: non-domain error %v", tool, err)
	}
	encoded, _ := json.Marshal(data)
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		e.t.Fatalf("decode tool result: %v", err)
	}
	return out, nil
}

func (e *m7Env) createProjectAsBoss(t testing.TB, args map[string]any) (map[string]any, *shared.Error) {
	e.t.Helper()
	out, err := projectCreateAsBoss(t, e.app, args)
	if err != nil {
		return nil, err
	}
	return out.(map[string]any), nil
}

func (e *m7Env) updateProjectAsBoss(t testing.TB, args map[string]any) (map[string]any, *shared.Error) {
	e.t.Helper()
	out, err := projectUpdateAsBoss(t, e.app, args)
	if err != nil {
		return nil, err
	}
	return out.(map[string]any), nil
}

func (e *m7Env) waitCaughtUp(agentID, roomID string) {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		latest, _ := e.store.LatestSeq(e.ctx, roomID, "")
		cursor, _ := e.store.CursorGet(e.ctx, agentID, rooms.RoomScope(roomID))
		if cursor >= latest {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("agent %s did not catch up room %s", agentID, roomID)
}

func (e *m7Env) waitSends(agentID string, n int) []m7Send {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s := e.rt.sendsFor(agentID); len(s) >= n {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	return e.rt.sendsFor(agentID)
}

// ----- site model tests -----

func TestM7ListSitesDefaultsLeaderNiumaNoBoss(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := e.createLeader("Leader A")
	niumaID, officeRoom := e.createNiuma(leaderID, "Niuma A")

	sites, err := e.app.ListSites(e.ctx)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	byID := map[string]shared.Site{}
	for _, s := range sites {
		byID[s.AgentID] = s
	}
	if _, ok := byID[shared.BossMemberID]; ok {
		t.Fatalf("ListSites included Boss (boss has no site): %+v", sites)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row: has=%v err=%v, want none", has, serr)
	}
	if _, serr := e.app.CurrentSite(e.ctx, shared.BossMemberID); serr == nil {
		t.Fatalf("CurrentSite(boss) succeeded, want NOT_FOUND")
	} else if se, ok := shared.AsError(serr); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("CurrentSite(boss) error = %v, want NOT_FOUND", serr)
	}
	leader, ok := byID[leaderID]
	if !ok || leader.CurrentRoomID != leaderRoom || leader.Room.Kind != shared.RoomLeader || leader.Role != shared.RoleLeader {
		t.Fatalf("leader default site = %+v (room %s)", leader, leaderRoom)
	}
	niuma, ok := byID[niumaID]
	if !ok || niuma.CurrentRoomID != officeRoom || niuma.Room.Kind != shared.RoomOffice || niuma.Role != shared.RoleNiuma {
		t.Fatalf("niuma default site = %+v (office %s)", niuma, officeRoom)
	}
	if officeRoom == leaderRoom {
		t.Fatalf("office and leader room should differ")
	}
}

func TestM7CoSSiteFixedAndBossHasNoSite(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()

	// Seed: Boss has no site row; CoS is fixed in CoS Chat (boss room).
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss initial site row: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos initial site = %s, want CoS Chat %s", got, bossRoom)
	}

	// Boss posts in leader B's room: Boss still has no site and CoS stays in
	// CoS Chat with no site.changed event for either.
	before := e.app.Bus().LastID()
	e.bossSend(roomB, "hello B")
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after send: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after boss send = %s, want CoS Chat %s", got, bossRoom)
	}
	evs := e.eventTypesSince(before)
	for _, raw := range evs["site.changed"] {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["agentId"] == shared.BossMemberID || p["agentId"] == secID {
			t.Fatalf("boss send emitted site.changed for boss/cos: %v", p)
		}
	}

	// Boss posts in leader A's room after A moved to its office: A is
	// force-recalled there; Boss/CoS still do not move.
	e.createNiuma(leaderA, "Niuma A")
	leaderAOffice := e.officeFor(t, leaderA)
	if _, err := e.app.RoomEnter(e.ctx, leaderA, leaderAOffice); err != nil {
		t.Fatalf("leader A room_enter office: %v", err)
	}
	if got := e.siteRow(leaderA); got != leaderAOffice {
		t.Fatalf("leader A site = %s, want office %s", got, leaderAOffice)
	}
	before = e.app.Bus().LastID()
	e.bossSend(roomA, "recall A")
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leader A site after boss leader-room message = %s, want %s", got, roomA)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("leader B site should stay %s, got %s", roomB, got)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after recall = %s, want CoS Chat %s", got, bossRoom)
	}
	evs = e.eventTypesSince(before)
	recallFound := false
	for _, raw := range evs["site.changed"] {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["agentId"] == shared.BossMemberID || p["agentId"] == secID {
			t.Fatalf("boss leader-room send emitted site.changed for boss/cos: %v", p)
		}
		if p["agentId"] == leaderA && p["reason"] == SiteReasonForceRecall && p["currentRoomId"] == roomA {
			recallFound = true
		}
	}
	if !recallFound {
		t.Fatalf("no force_recall site.changed for leader A: %v", evs["site.changed"])
	}
}

func (e *m7Env) officeFor(t *testing.T, leaderID string) string {
	t.Helper()
	r, ok, err := e.store.OfficeRoomForLeader(e.ctx, leaderID)
	if err != nil || !ok {
		t.Fatalf("office room for %s: ok=%v err=%v", leaderID, ok, err)
	}
	return r.ID
}

func TestM7MentionsForceRecallRules(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader A")
	leaderB, _ := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()

	// Boss creates a meeting with both leaders: everyone enters meeting room.
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Sync", Agenda: "agenda", ParticipantIDs: []string{leaderA, leaderB},
	})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingRoom := res["roomId"].(string)
	if got := e.siteRoom(leaderB); got != meetingRoom {
		t.Fatalf("leader B meeting enter site = %s, want %s", got, meetingRoom)
	}

	// Leader B leaves the meeting via room_enter (explicit, member + open).
	leaderBRoom := e.leaderRoomOf(t, leaderB)
	if _, err := e.app.RoomEnter(e.ctx, leaderB, leaderBRoom); err != nil {
		t.Fatalf("leader B room_enter leader room: %v", err)
	}

	// A leader's mention must NOT force-recall.
	before := e.app.Bus().LastID()
	leaderMentionOut, serr := e.callTool(leaderA, "room_say", map[string]any{
		"roomId": meetingRoom, "mentions": []string{leaderB},
		"messages": []map[string]any{{"kind": "text", "content": []any{"hey B"}}},
	})
	if serr != nil {
		t.Fatalf("leader A room_say mention: %v", serr)
	}
	leaderMention := officeSentMessages(t, leaderMentionOut)[0]
	if got := e.siteRow(leaderB); got != leaderBRoom {
		t.Fatalf("leader mention moved leader B to %s (want stay %s)", got, leaderBRoom)
	}
	_ = before

	// Boss mention in the meeting room recalls the current member B.
	before = e.app.Bus().LastID()
	bossMention := e.bossSend(meetingRoom, "B please come back", leaderB)
	if got := e.siteRow(leaderB); got != meetingRoom {
		t.Fatalf("boss mention site = %s, want meeting room %s", got, meetingRoom)
	}
	evs := e.eventTypesSince(before)
	found := false
	for _, raw := range evs["site.changed"] {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["agentId"] == leaderB && p["reason"] == SiteReasonForceRecall && p["currentRoomId"] == meetingRoom {
			found = true
		}
	}
	if !found {
		t.Fatalf("boss mention recall event missing: %v", evs["site.changed"])
	}

	// Non-member mention must not pull anyone in nor fail: create leader C, have
	// leader B (member) mention C in the meeting room.
	leaderC, leaderCRoom := e.createLeader("Leader C")
	before = e.app.Bus().LastID()
	e.waitCaughtUp(leaderB, meetingRoom)
	leaderBSayOut, serr := e.callTool(leaderB, "room_say", map[string]any{
		"roomId": meetingRoom, "mentions": []string{leaderC},
		"messages": []map[string]any{{"kind": "text", "content": []any{"C not here"}}},
	})
	if serr != nil {
		t.Fatalf("leader B room_say non-member mention: %v", serr)
	}
	leaderBSay := officeSentMessages(t, leaderBSayOut)[0]
	if got := e.siteRow(leaderC); got != leaderCRoom {
		t.Fatalf("non-member mention moved leader C to %s", got)
	}
	_ = before

	// CoS mention (CoS is fixed in CoS Chat but is a meeting member and may
	// speak there) first hits the overlap gate for the unread meeting messages
	// (rejection must not recall B), then the retry recalls the current member
	// Leader B. Leader B leaves again, then cos mentions B.
	if _, err := e.app.RoomEnter(e.ctx, leaderB, leaderBRoom); err != nil {
		t.Fatalf("leader B leave meeting again: %v", err)
	}
	// CoS room_say must not move the cos (fixed CoS Chat) but the mention
	// recalls B after the overlap retry.
	before = e.app.Bus().LastID()
	t3aCallOffSiteCoSOverlapThenRetry(t, e, secID, meetingRoom, map[string]any{
		"roomId": meetingRoom, "mentions": []string{leaderB},
		"clientRequestId": "m7-cos-mention-leader",
		"messages":        []map[string]any{{"kind": "text", "content": []any{"B please join"}}},
	}, []int64{messageSeq(t, leaderMention), bossMention.Seq, messageSeq(t, leaderBSay)})
	if got := e.siteRow(leaderB); got != meetingRoom {
		t.Fatalf("cos mention site = %s, want %s", got, meetingRoom)
	}
	t3aAssertHasSiteEvent(t, "cos mention recall", t3aSiteChangedEvents(t, e, before), leaderB, SiteReasonForceRecall, meetingRoom)
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site = %s, want CoS Chat %s", got, bossRoom)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after cos mention: has=%v err=%v, want none", has, serr)
	}
}

func (e *m7Env) leaderRoomOf(t *testing.T, leaderID string) string {
	t.Helper()
	r, ok, err := e.store.LeaderRoomForAgent(e.ctx, leaderID)
	if err != nil || !ok {
		t.Fatalf("leader room for %s: ok=%v err=%v", leaderID, ok, err)
	}
	return r.ID
}

func TestM7RoomEnterRules(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	niumaID, officeRoom := e.createNiuma(leaderA, "Niuma A")
	secID, bossRoom := e.seedCoS()

	// Non-member cannot enter another leader's room.
	_, err := e.app.RoomEnter(e.ctx, leaderB, roomA)
	if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden {
		t.Fatalf("non-member room_enter: want FORBIDDEN, got %v", err)
	}
	// Niuma cannot enter an acceptance room (not a member + not allowed kind).
	_, err = e.app.RoomEnter(e.ctx, niumaID, roomA)
	if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden {
		t.Fatalf("niuma room_enter leader room: want FORBIDDEN, got %v", err)
	}
	// Closed room rejected.
	closedRoom := shared.Room{ID: id.New("room"), Kind: shared.RoomMeeting, Title: "closed", Status: shared.RoomClosed, CreatedAt: nowString()}
	if cerr := e.store.CreateRoom(e.ctx, closedRoom, []shared.RoomMember{{ID: id.New("mbr"), RoomID: closedRoom.ID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: nowString()}}); cerr != nil {
		t.Fatalf("seed closed room: %v", cerr)
	}
	_ = e.store.AddRoomMember(e.ctx, shared.RoomMember{ID: id.New("mbr"), RoomID: closedRoom.ID, AgentID: leaderA, Role: shared.RoleLeader, DisplayName: "Leader A", JoinedAt: nowString()})
	if _, err := e.app.RoomEnter(e.ctx, leaderA, closedRoom.ID); err == nil {
		t.Fatalf("room_enter closed room should fail")
	}

	// Leader explicitly switches to its office: own site only, event emitted.
	before := e.app.Bus().LastID()
	out, err := e.app.RoomEnter(e.ctx, leaderA, officeRoom)
	if err != nil {
		t.Fatalf("leader room_enter office: %v", err)
	}
	if out["previousRoomId"] != roomA || out["currentRoomId"] != officeRoom || out["roomId"] != officeRoom {
		t.Fatalf("room_enter result = %v", out)
	}
	if got := e.siteRow(leaderA); got != officeRoom {
		t.Fatalf("leader site = %s, want office %s", got, officeRoom)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("leader B site unexpectedly moved to %s", got)
	}
	evs := e.eventTypesSince(before)
	if len(evs["site.changed"]) == 0 {
		t.Fatalf("room_enter did not publish site.changed")
	}
	var p map[string]any
	_ = json.Unmarshal(evs["site.changed"][0], &p)
	if p["reason"] != SiteReasonRoomEnter || p["previousRoomId"] != roomA || p["currentRoomId"] != officeRoom {
		t.Fatalf("room_enter site.changed = %v", p)
	}

	// Niuma room_enter is rejected even for its own team room (site always office).
	if _, err := e.app.RoomEnter(e.ctx, niumaID, officeRoom); err == nil {
		t.Fatalf("niuma room_enter own office succeeded, want rejection")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden {
		t.Fatalf("niuma room_enter own office error = %v, want FORBIDDEN", err)
	}
	if got := e.siteRow(niumaID); got != officeRoom {
		t.Fatalf("niuma site = %s, want team office %s", got, officeRoom)
	}

	// CoS room_enter is a no-op returning its fixed CoS Chat site.
	secOut, err := e.app.RoomEnter(e.ctx, secID, roomA)
	if err != nil {
		t.Fatalf("cos room_enter: %v", err)
	}
	if secOut["noOp"] != true || secOut["currentRoomId"] != bossRoom || secOut["roomId"] != bossRoom {
		t.Fatalf("cos room_enter result = %v, want CoS Chat %s", secOut, bossRoom)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site moved to %s, want CoS Chat %s", got, bossRoom)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row present after cos room_enter: has=%v err=%v", has, serr)
	}
}

func TestM7AcceptanceDoesNotMoveSiteAndCloseRestoresLeaderRoom(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()

	// Create project + issue directly for the acceptance flow.
	now := nowString()
	proj := shared.Project{ID: "proj-acc", Name: "P", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateProject(e.ctx, proj); err != nil {
		t.Fatalf("create project: %v", err)
	}
	req := shared.Issue{ID: "req-acc", ProjectID: proj.ID, Title: "对账", Goal: "g", OwnerAgentID: leaderID, Status: shared.IssueOpen, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateIssue(e.ctx, req); err != nil {
		t.Fatalf("create issue: %v", err)
	}

	// acceptance_submit: posts the card into the leader room, does NOT move any site.
	before := e.app.Bus().LastID()
	out, serr := e.callTool(leaderID, "acceptance_submit", map[string]any{
		"issueId": req.ID, "summary": "done", "howVerified": "go test", "evidence": []string{"cmd:go test ./..."}, "branch": "feat/x",
	})
	if serr != nil {
		t.Fatalf("acceptance_submit: %v", serr)
	}
	accRoom := out["roomId"].(string)
	cardID := out["acceptanceId"].(string)
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("acceptance_submit changed leader site to %s", got)
	}
	if _, has, gerr := e.store.GetSite(e.ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("acceptance_submit created boss site row: has=%v err=%v", has, gerr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("acceptance_submit moved cos site to %s, want CoS Chat %s", got, bossRoom)
	}
	// Room members: boss + leader + cos; niuma never.
	members, _ := e.store.RoomMembers(e.ctx, accRoom)
	roles := map[string]bool{}
	for _, m := range members {
		roles[m.Role] = true
	}
	if !roles[shared.RoleBoss] || !roles[shared.RoleLeader] || !roles[shared.RoleCoS] {
		t.Fatalf("acceptance members = %+v, want boss+leader+cos", members)
	}
	evs := e.eventTypesSince(before)
	if len(evs["todo.created"]) != 0 || len(evs["todo.updated"]) != 0 {
		t.Fatalf("acceptance_submit emitted todo events: %v", evs)
	}

	// Boss talks in the acceptance conversation (leader room): Boss has no
	// site and CoS stays in CoS Chat.
	e.bossSend(accRoom, "let me review")
	if _, has, gerr := e.store.GetSite(e.ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("boss site row after acceptance send: has=%v err=%v, want none", has, gerr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after boss acceptance send = %s, want CoS Chat %s", got, bossRoom)
	}
	// Leader also enters the acceptance conversation to respond.
	if _, err := e.app.RoomEnter(e.ctx, leaderID, accRoom); err != nil {
		t.Fatalf("leader room_enter acceptance: %v", err)
	}
	if got := e.siteRow(leaderID); got != accRoom {
		t.Fatalf("leader site = %s, want %s", got, accRoom)
	}

	// Approve: acceptance accepted, the leader room stays open, leader stays in
	// the leader room, Cos stays in CoS Chat, Boss has no site; no todo events.
	before = e.app.Bus().LastID()
	e.bossDecide(accRoom, cardID, shared.DecisionApproved)
	if _, has, gerr := e.store.GetSite(e.ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("boss site row after acceptance close: has=%v err=%v, want none", has, gerr)
	}
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("leader site after acceptance close = %s, want leader room %s", got, leaderRoom)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after acceptance close = %s, want CoS Chat %s", got, bossRoom)
	}
	evs = e.eventTypesSince(before)
	if len(evs["message.updated"]) == 0 {
		t.Fatalf("decision did not emit message.updated")
	}
	if len(evs["todo.created"]) != 0 || len(evs["todo.updated"]) != 0 {
		t.Fatalf("decision emitted todo events")
	}
	roomNow, _, _ := e.store.GetRoom(e.ctx, accRoom)
	if roomNow.Kind != shared.RoomLeader || roomNow.Status != shared.RoomOpen {
		t.Fatalf("leader room status = %+v, want open", roomNow)
	}
	acc, _, _ := e.store.GetAcceptance(e.ctx, cardID)
	if acc.Status != shared.AcceptanceAccepted {
		t.Fatalf("acceptance status = %s, want accepted", acc.Status)
	}
}

func TestM7MeetingEnterAndCloseSites(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()

	// Boss creates a meeting: only Leaders enter the meeting room; Boss has no
	// site, CoS stays in CoS Chat and Niuma stays in its team office.
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Q4 sync", Agenda: "agenda", ParticipantIDs: []string{leaderA, leaderB},
	})
	if err != nil {
		t.Fatalf("meeting_create: %v", err)
	}
	meetingRoom := res["roomId"].(string)
	meetingID := res["meetingId"].(string)
	for _, pid := range []string{leaderA, leaderB} {
		if got := e.siteRow(pid); got != meetingRoom {
			t.Fatalf("site[%s] = %s, want meeting room %s", pid, got, meetingRoom)
		}
	}
	if _, has, gerr := e.store.GetSite(e.ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("boss site row after meeting_create: has=%v err=%v, want none", has, gerr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after meeting_create = %s, want CoS Chat %s", got, bossRoom)
	}
	participants, _ := e.store.ListMeetingParticipants(e.ctx, meetingID)
	for _, p := range participants {
		want := map[string]string{shared.BossMemberID: "", secID: bossRoom, leaderA: roomA, leaderB: roomB}[p.AgentID]
		if p.PreMeetingSiteID != want {
			t.Fatalf("participant %s preMeetingSite = %q, want %q", p.AgentID, p.PreMeetingSiteID, want)
		}
	}

	// Leader B is recalled mid-meeting to its own leader room; close must keep
	// that site, while A (still in meeting) returns to roomA.
	if _, err := e.app.RoomEnter(e.ctx, leaderB, roomB); err != nil {
		t.Fatalf("leader B leave meeting: %v", err)
	}
	out, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID)
	if err != nil {
		t.Fatalf("meeting_close: %v", err)
	}
	if got := e.siteRow(leaderA); got != roomA {
		t.Fatalf("leader A after close = %s, want %s", got, roomA)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("recalled leader B after close = %s, want preserved %s", got, roomB)
	}
	if _, has, gerr := e.store.GetSite(e.ctx, shared.BossMemberID); gerr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, gerr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos after close = %s, want CoS Chat %s", got, bossRoom)
	}
	_ = out

	// Meeting close with a pre-meeting room already closed falls back to home:
	// A was in its leader room -> fine; cancel of a requested meeting does not
	// create a room or move sites.
	e2 := newM7Env(t)
	l1, l1room := e2.createLeader("Leader X")
	_, _ = e2.seedCoS()
	m2, err := e2.app.RequestMeeting(e2.ctx, l1, MeetingCreateInput{Title: "later", ParticipantIDs: []string{}})
	if err != nil {
		t.Fatalf("meeting_request: %v", err)
	}
	// requested: no room, no site changes.
	if m2.RoomID != "" {
		t.Fatalf("requested meeting has roomId %q", m2.RoomID)
	}
	if got := e2.siteRow(l1); got != l1room {
		t.Fatalf("meeting_request changed leader site to %s", got)
	}
	if _, err := e2.app.CloseMeeting(e2.ctx, shared.BossMemberID, m2.ID); err != nil {
		t.Fatalf("cancel requested meeting: %v", err)
	}
	m2b, _, _ := e2.store.GetMeeting(e2.ctx, m2.ID)
	if m2b.Status != shared.MeetingCancelled {
		t.Fatalf("cancelled meeting status = %s", m2b.Status)
	}
	if got := e2.siteRow(l1); got != l1room {
		t.Fatalf("cancelling requested meeting moved leader site to %s", got)
	}
}

func TestM7WhoamiSiteFields(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()
	_ = secID
	e.bossSend(bossRoom, "boss room hi")
	out, serr := e.callTool(leaderID, "whoami", map[string]any{})
	if serr != nil {
		t.Fatalf("whoami: %v", serr)
	}
	// boss spoke in boss room; leader stays in its leader room and cos stays fixed in CoS Chat.
	if out["agentId"] != leaderID || out["role"] != shared.RoleLeader {
		t.Fatalf("whoami identity = %v", out)
	}
	if out["currentRoomId"] != leaderRoom {
		t.Fatalf("whoami currentRoomId = %v, want %s", out["currentRoomId"], leaderRoom)
	}
	cur, _ := out["currentRoom"].(map[string]any)
	if cur["id"] != leaderRoom || cur["kind"] != shared.RoomLeader {
		t.Fatalf("whoami currentRoom = %v", out["currentRoom"])
	}
	if out["homeRoomId"] != leaderRoom {
		t.Fatalf("whoami homeRoomId = %v, want %s", out["homeRoomId"], leaderRoom)
	}
	if _, exists := out["bossRoomId"]; exists {
		t.Fatalf("whoami must not expose retired bossRoomId")
	}
	if out["cosId"] != secID {
		t.Fatalf("whoami cosId = %v, want %s", out["cosId"], secID)
	}
	if roomsList, ok := out["rooms"].([]any); !ok || len(roomsList) == 0 {
		t.Fatalf("whoami rooms = %v", out["rooms"])
	}

}

func TestM7RoomReadDoesNotChangeSite(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := e.createLeader("Leader A")
	otherID, _ := e.createLeader("Leader B")
	// Give leader A a second room membership: create a meeting via boss.
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{Title: "m", ParticipantIDs: []string{leaderID, otherID}})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingRoom := res["roomId"].(string)
	// A entered the meeting during create; move A back to its leader room.
	if _, err := e.app.RoomEnter(e.ctx, leaderID, leaderRoom); err != nil {
		t.Fatalf("leader A room_enter leader room: %v", err)
	}
	// room_read on the meeting room succeeds (member, backlog) without moving site.
	if _, serr := e.callTool(leaderID, "room_read", map[string]any{"roomId": meetingRoom}); serr != nil {
		t.Fatalf("room_read meeting: %v", serr)
	}
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("room_read changed site to %s", got)
	}
}

// TestM7BossSiteChangeNeverQueuesDelivery pins Boss having no site: meeting
// and boss sends never create a boss agent_sites row, never emit
// site.changed for boss/cos, and never queue deliveries for principal "boss".
// Boss messages in CoS Chat are delivered directly to the fixed CoS.
func TestM7BossSiteChangeNeverQueuesDelivery(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leaderID, _ := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()

	// Boss creates and closes a meeting: only the leader moves; Boss/CoS stay
	// put (no site.changed event for either).
	res, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{Title: "Sync", ParticipantIDs: []string{leaderID}})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingID := res["meetingId"].(string)
	before := e.app.Bus().LastID()
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID); err != nil {
		t.Fatalf("close meeting: %v", err)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after close = %s, want CoS Chat %s", got, bossRoom)
	}
	for _, raw := range e.eventTypesSince(before)["site.changed"] {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["agentId"] == shared.BossMemberID || p["agentId"] == secID {
			t.Fatalf("meeting close emitted site.changed for boss/cos: %v", p)
		}
	}

	// Boss speaks in CoS Chat: direct delivery to the fixed CoS; no boss row.
	if _, err := e.app.BossSendMessage(e.ctx, bossRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("boss to cos"),
	}); err != nil {
		t.Fatalf("boss send in boss room: %v", err)
	}
	e.waitSends(secID, 1)
	e.waitCaughtUp(secID, bossRoom)
	time.Sleep(80 * time.Millisecond)

	rows, err := e.store.ListDeliveriesByStatus(e.ctx, "applied", 100)
	if err != nil {
		t.Fatalf("list deliveries: %v", err)
	}
	sawCos := false
	for _, row := range rows {
		if row.AgentID == shared.BossMemberID {
			t.Fatalf("delivery row created for boss principal: %+v", row)
		}
		if row.AgentID == secID && row.RoomID == bossRoom {
			sawCos = true
		}
	}
	if !sawCos {
		t.Fatalf("cos did not get a direct delivery in CoS Chat")
	}
	if sends := e.rt.sendsFor(shared.BossMemberID); len(sends) != 0 {
		t.Fatalf("runtime.Send was called for boss principal: %+v", sends)
	}
}
