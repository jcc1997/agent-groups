package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/events"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/runtime"
)

// ----- B2 cos / agent-admin test harness (self-contained) -----

type secFakeRuntime struct {
	mu          sync.Mutex
	spawns      map[string]runtime.AgentSpec
	spawnCounts map[string]int
	stops       []string
	events      chan runtime.Event
}

func newSecFakeRuntime() *secFakeRuntime {
	return &secFakeRuntime{
		spawns:      map[string]runtime.AgentSpec{},
		spawnCounts: map[string]int{},
		events:      make(chan runtime.Event, 256),
	}
}

func (f *secFakeRuntime) Spawn(_ context.Context, spec runtime.AgentSpec) error {
	f.mu.Lock()
	f.spawns[spec.AgentID] = spec
	f.spawnCounts[spec.AgentID]++
	f.mu.Unlock()
	select {
	case f.events <- runtime.Event{Type: runtime.EventReady, AgentID: spec.AgentID, Status: shared.AgentIdle}:
	default:
	}
	return nil
}

func (f *secFakeRuntime) Send(_ context.Context, _ string, _ string, mode runtime.Mode) (runtime.Mode, error) {
	return mode, nil
}

func (f *secFakeRuntime) Cancel(context.Context, string) error { return nil }

func (f *secFakeRuntime) Stop(_ context.Context, agentID string) error {
	f.mu.Lock()
	f.stops = append(f.stops, agentID)
	f.mu.Unlock()
	return nil
}

func (f *secFakeRuntime) Events() <-chan runtime.Event { return f.events }

func (f *secFakeRuntime) spawnCount(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spawnCounts[agentID]
}

func (f *secFakeRuntime) stopCount(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, id := range f.stops {
		if id == agentID {
			n++
		}
	}
	return n
}

type secEnv struct {
	t     *testing.T
	ctx   context.Context
	app   *App
	store *sqlite.Store
	db    *sqlite.DB
	rt    *secFakeRuntime
	dir   string
}

func newSecEnv(t *testing.T) *secEnv {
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
	rt := newSecFakeRuntime()
	a := New(Deps{
		Store: store, Runtime: rt, DataDir: dir, Version: "test",
		MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: 20 * time.Millisecond,
		Knowledge: files.NewKnowledgeWriter(dir), Boards: boards.New(dir),
		MCPQPS: 100000,
	})
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	t.Cleanup(func() {
		cancel()
		shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		a.Shutdown(shutdown)
		_ = db.Close()
	})
	return &secEnv{t: t, ctx: ctx, app: a, store: store, db: db, rt: rt, dir: dir}
}

func (e *secEnv) createLeader(name string) (agentID, rawToken, roomID string) {
	e.t.Helper()
	res, err := e.app.CreateLeader(e.ctx, shared.CreateAgentInput{
		Name: name, Runtime: shared.RuntimeDSH, Model: "test-model", Provider: "test-provider",
	})
	if err != nil {
		e.t.Fatalf("create leader %s: %v", name, err)
	}
	return res.Agent.ID, res.Token, res.RoomID
}

func (e *secEnv) createCoS(in CreateCoSInput) (CreateCoSResult, error) {
	if in.Runtime == "" {
		in.Runtime = shared.RuntimeDSH
	}
	return e.app.CreateCoS(e.ctx, in)
}

func (e *secEnv) mustCreateCoS(in CreateCoSInput) CreateCoSResult {
	e.t.Helper()
	res, err := e.createCoS(in)
	if err != nil {
		e.t.Fatalf("create cos: %v", err)
	}
	return res
}

func (e *secEnv) auditRow(action string) (actorID, delegatedBy, target, detail string) {
	e.t.Helper()
	row := e.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(target, ''), detail FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`, action)
	if err := row.Scan(&actorID, &delegatedBy, &target, &detail); err != nil {
		e.t.Fatalf("read audit row %s: %v", action, err)
	}
	return
}

func (e *secEnv) auditCount(action string) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		e.t.Fatalf("count audit %s: %v", action, err)
	}
	return n
}

func (e *secEnv) eventsSince(after int64) []events.Event {
	replay, _, cancel := e.app.Bus().Subscribe(after, 512)
	cancel()
	return replay
}

func (e *secEnv) siteRow(principalID string) string {
	e.t.Helper()
	site, ok, err := e.store.GetSite(e.ctx, principalID)
	if err != nil || !ok {
		e.t.Fatalf("site row %s: ok=%v err=%v", principalID, ok, err)
	}
	return site.CurrentRoomID
}

func (e *secEnv) memberOf(roomID, agentID string) bool {
	e.t.Helper()
	_, ok, err := e.store.GetRoomMemberByAgent(e.ctx, roomID, agentID)
	if err != nil {
		e.t.Fatalf("get member %s/%s: %v", roomID, agentID, err)
	}
	return ok
}

func asDomainErr(t *testing.T, err error, want string) *shared.Error {
	t.Helper()
	se, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("want domain error %s, got %v", want, err)
	}
	if se.Code != want {
		t.Fatalf("error code = %s (%s), want %s", se.Code, se.Message, want)
	}
	return se
}

// ----- cos GET / POST -----

func TestCoSGetNotCreated(t *testing.T) {
	e := newSecEnv(t)
	_, err := e.app.GetCoS(e.ctx)
	se := asDomainErr(t, err, shared.CodeCoSNotCreated)
	if shared.HTTPStatus(se.Code) != 404 {
		t.Fatalf("COS_NOT_CREATED status = %d, want 404", shared.HTTPStatus(se.Code))
	}
}

func TestCoSCreateDefaultsBossRoomSitesAndToken(t *testing.T) {
	e := newSecEnv(t)
	res := e.mustCreateCoS(CreateCoSInput{Model: "sec-model", Provider: "sec-provider"})

	// Defaults: fixed id/role, Old Humpy, five CoS skills, created (NOT started).
	if res.Agent.ID != "cos" || res.Agent.Role != shared.RoleCoS {
		t.Fatalf("agent identity = %+v", res.Agent)
	}
	if res.Agent.Name != "Old Humpy" {
		t.Fatalf("default name = %q, want Old Humpy", res.Agent.Name)
	}
	if res.Agent.Status != shared.AgentCreated {
		t.Fatalf("status after create = %s, want created (no auto start)", res.Agent.Status)
	}
	if res.Agent.Runtime != shared.RuntimeDSH || res.Agent.Model != "sec-model" {
		t.Fatalf("runtime/model = %s/%s", res.Agent.Runtime, res.Agent.Model)
	}
	// Effective.SkillIDs is sorted; the five CoS role defaults are selected.
	wantDefaultSkills := "chat-requirements,kickoff-project,review-frame,show-boss-page,talk-to-leaders"
	if len(res.Skills) != 5 || strings.Join(res.Skills, ",") != wantDefaultSkills {
		t.Fatalf("default skills = %v, want [%s]", res.Skills, wantDefaultSkills)
	}
	if res.Token == "" {
		t.Fatalf("one-time token missing")
	}
	if raw, ok := e.app.readAgentToken("cos"); !ok || raw != res.Token {
		t.Fatalf("agent token file = %q (ok=%v), want the returned one-time token", raw, ok)
	}
	if e.rt.spawnCount("cos") != 0 {
		t.Fatalf("cos was auto-started (%d spawns), want 0", e.rt.spawnCount("cos"))
	}
	if res.Config == nil || res.EffectiveConfig == nil {
		t.Fatalf("config/effectiveConfig missing: %s / %s", res.Config, res.EffectiveConfig)
	}

	// Boss room: kind=boss, members = boss + cos, title non-empty.
	bossRoomID := res.RoomID
	if bossRoomID == "" || res.CurrentRoomID != bossRoomID {
		t.Fatalf("roomId/currentRoomId = %q/%q", bossRoomID, res.CurrentRoomID)
	}
	room, ok, err := e.store.GetRoom(e.ctx, bossRoomID)
	if err != nil || !ok {
		t.Fatalf("boss room missing: ok=%v err=%v", ok, err)
	}
	if room.Kind != shared.RoomBoss || room.Title == "" || room.Status != shared.RoomOpen {
		t.Fatalf("boss room = %+v", room)
	}
	members, err := e.store.RoomMembers(e.ctx, bossRoomID)
	if err != nil {
		t.Fatalf("boss room members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("boss room members = %d, want 2: %+v", len(members), members)
	}
	roles := map[string]bool{}
	for _, m := range members {
		roles[m.Role] = true
	}
	if !roles[shared.RoleBoss] || !roles[shared.RoleCoS] {
		t.Fatalf("boss room roles = %v", roles)
	}
	if res.CurrentRoom == nil || res.CurrentRoom.ID != bossRoomID || res.CurrentRoom.Kind != shared.RoomBoss {
		t.Fatalf("currentRoom = %+v", res.CurrentRoom)
	}

	// agent_sites: Boss has no site row; cos is fixed in CoS Chat (boss room).
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow("cos"); got != bossRoomID {
		t.Fatalf("cos site = %s, want boss room %s", got, bossRoomID)
	}

	// Audit: cos.create by boss actor (not delegated).
	actor, delegated, target, _ := e.auditRow("cos.create")
	if actor != shared.BossMemberID || delegated != "" || target != "cos" {
		t.Fatalf("cos.create audit = actor:%q delegated:%q target:%q", actor, delegated, target)
	}

	// GET /cos projection.
	info, err := e.app.GetCoS(e.ctx)
	if err != nil {
		t.Fatalf("GetCoS: %v", err)
	}
	if info.Agent.ID != "cos" || info.RoomID != bossRoomID || info.CurrentRoomID != bossRoomID {
		t.Fatalf("GetCoS = %+v", info)
	}
	if info.CurrentRoom == nil || info.CurrentRoom.Kind != shared.RoomBoss {
		t.Fatalf("GetCoS currentRoom = %+v", info.CurrentRoom)
	}
	if len(info.Skills) != 5 || strings.Join(info.Skills, ",") != "chat-requirements,kickoff-project,review-frame,show-boss-page,talk-to-leaders" {
		t.Fatalf("GetCoS skills = %v, want five CoS defaults", info.Skills)
	}
	if len(info.Config) == 0 || len(info.EffectiveConfig) == 0 {
		t.Fatalf("GetCoS config projections missing")
	}
	if info.UnreadCount != 0 {
		t.Fatalf("unreadCount = %d, want 0", info.UnreadCount)
	}

	// ListSites: agent principals only (cos in CoS Chat; Boss has no site).
	sites, err := e.app.ListSites(e.ctx)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	if len(sites) != 1 || sites[0].AgentID != "cos" {
		t.Fatalf("ListSites = %+v, want only cos (Boss has no site)", sites)
	}
	if sites[0].Role != shared.RoleCoS || sites[0].Room.Kind != shared.RoomBoss || sites[0].CurrentRoomID != bossRoomID {
		t.Fatalf("cos site entry = %+v, want CoS Chat %s", sites[0], bossRoomID)
	}

	// Agents list: excluded by default, available via role=cos.
	list, err := e.app.ListAgentsFiltered(e.ctx, "", "")
	if err != nil {
		t.Fatalf("ListAgentsFiltered: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("default agents list leaked cos: %+v", list)
	}
	secList, _ := e.app.ListAgentsFiltered(e.ctx, "", shared.RoleCoS)
	if len(secList) != 1 || secList[0].ID != "cos" {
		t.Fatalf("role=cos list = %+v", secList)
	}
	// Detail readable for cos.
	if detail, derr := e.app.GetAgentDetail(e.ctx, "cos"); derr != nil || detail.Agent.ID != "cos" {
		t.Fatalf("GetAgentDetail(cos) = %+v err=%v", detail, derr)
	}
}

func TestCoSCreateRejectsBadInput(t *testing.T) {
	e := newSecEnv(t)
	if _, err := e.app.CreateCoS(e.ctx, CreateCoSInput{Runtime: ""}); err == nil {
		t.Fatalf("empty runtime accepted")
	} else {
		asDomainErr(t, err, shared.CodeBadArg)
	}
	if _, err := e.createCoS(CreateCoSInput{Runtime: "bogus"}); err == nil {
		t.Fatalf("bogus runtime accepted")
	} else {
		asDomainErr(t, err, shared.CodeBadArg)
	}
	if _, err := e.createCoS(CreateCoSInput{Runtime: shared.RuntimeDSH, Skills: []string{"nope"}}); err == nil {
		t.Fatalf("unknown skill accepted")
	} else {
		asDomainErr(t, err, shared.CodeBadArg)
	}
	// No half-created state after validation failures.
	if list, _ := e.store.ListAgents(e.ctx); len(list) != 0 {
		t.Fatalf("failed validation created agents: %+v", list)
	}
	if rooms, _ := e.store.ListRooms(e.ctx); len(rooms) != 0 {
		t.Fatalf("failed validation created rooms: %+v", rooms)
	}
	// Custom name/prompt/skills are honored.
	res := e.mustCreateCoS(CreateCoSInput{
		Runtime: shared.RuntimeDSH, Name: "Ada Lovelace", Prompt: "be brief",
		Skills: []string{"talk-to-leaders", "advance-issue"},
	})
	if res.Agent.Name != "Ada Lovelace" || res.Prompt != "be brief" {
		t.Fatalf("custom name/prompt = %q / %q", res.Agent.Name, res.Prompt)
	}
	// Effective skill ids are sorted (Effective.SkillIDs contract).
	if len(res.Skills) != 2 || res.Skills[0] != "advance-issue" || res.Skills[1] != "talk-to-leaders" {
		t.Fatalf("custom skills = %v, want [advance-issue talk-to-leaders]", res.Skills)
	}
	// systemPrompt is accepted as an alias when prompt is absent.
	e2 := newSecEnv(t)
	res2 := e2.mustCreateCoS(CreateCoSInput{Runtime: shared.RuntimeDSH, SystemPrompt: "from systemPrompt"})
	if res2.Prompt != "from systemPrompt" {
		t.Fatalf("SystemPrompt alias not applied: %q", res2.Prompt)
	}
}

func TestCoSInfoStaysInCoSChat(t *testing.T) {
	e := newSecEnv(t)
	leaderID, _, leaderRoom := e.createLeader("Leader A")
	res := e.mustCreateCoS(CreateCoSInput{Model: "m", Provider: "p"})
	bossRoom := res.RoomID

	// Boss posts in the leader room: Boss has no site, CoS stays in CoS Chat
	// (no site.changed for Boss/CoS), and the leader is force-recalled.
	if _, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("focus on this leader"),
	}); err != nil {
		t.Fatalf("boss send in leader room: %v", err)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after send: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow("cos"); got != bossRoom {
		t.Fatalf("cos site = %s, want CoS Chat %s", got, bossRoom)
	}
	info, err := e.app.GetCoS(e.ctx)
	if err != nil {
		t.Fatalf("GetCoS: %v", err)
	}
	if info.RoomID != bossRoom || info.CurrentRoomID != bossRoom {
		t.Fatalf("GetCoS roomId/currentRoomId = %s/%s, want %s", info.RoomID, info.CurrentRoomID, bossRoom)
	}
	if info.CurrentRoom == nil || info.CurrentRoom.ID != bossRoom || info.CurrentRoom.Kind != shared.RoomBoss {
		t.Fatalf("GetCoS currentRoom = %+v, want CoS Chat %s", info.CurrentRoom, bossRoom)
	}
	if info.Agent.CurrentRoomID != bossRoom || info.Agent.RoomID != bossRoom {
		t.Fatalf("agent projection currentRoomId/roomId = %s/%s, want %s/%s", info.Agent.CurrentRoomID, info.Agent.RoomID, bossRoom, bossRoom)
	}
	if info.UnreadCount != 0 {
		t.Fatalf("cos unreadCount = %d, want 0 (CoS Chat empty)", info.UnreadCount)
	}
	// The leader was force-recalled into its room by the boss's leader-room message.
	if got := e.siteRow(leaderID); got != leaderRoom {
		t.Fatalf("leader site = %s, want %s", got, leaderRoom)
	}
}

func TestCoSCreateDuplicateConflict(t *testing.T) {
	e := newSecEnv(t)
	first := e.mustCreateCoS(CreateCoSInput{})
	if _, err := e.createCoS(CreateCoSInput{}); err == nil {
		t.Fatalf("duplicate cos create succeeded")
	} else {
		se := asDomainErr(t, err, shared.CodeCoSExists)
		if shared.HTTPStatus(se.Code) != 409 {
			t.Fatalf("COS_EXISTS status = %d, want 409", shared.HTTPStatus(se.Code))
		}
	}
	// Still exactly one cos / one boss room / no duplicate rooms.
	agents, _ := e.store.ListAgents(e.ctx)
	if len(agents) != 1 || agents[0].ID != "cos" {
		t.Fatalf("agents after duplicate = %+v", agents)
	}
	rooms, _ := e.store.ListRooms(e.ctx)
	if len(rooms) != 1 || rooms[0].ID != first.RoomID {
		t.Fatalf("rooms after duplicate = %+v", rooms)
	}
	if e.auditCount("cos.create") != 1 {
		t.Fatalf("cos.create audits = %d, want 1", e.auditCount("cos.create"))
	}
}

func TestCoSCreateConcurrentSingleton(t *testing.T) {
	e := newSecEnv(t)
	const n = 8
	type outcome struct {
		res CreateCoSResult
		err error
	}
	outcomes := make([]outcome, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, err := e.app.CreateCoS(e.ctx, CreateCoSInput{Runtime: shared.RuntimeDSH, Model: "m", Provider: "p"})
			outcomes[i] = outcome{res: res, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	successes, exists := 0, 0
	var bossRoom string
	for _, o := range outcomes {
		if o.err == nil {
			successes++
			bossRoom = o.res.RoomID
			continue
		}
		if se, ok := shared.AsError(o.err); ok && se.Code == shared.CodeCoSExists {
			exists++
			continue
		}
		t.Fatalf("unexpected concurrent create error: %v", o.err)
	}
	if successes != 1 || exists != n-1 {
		t.Fatalf("concurrent create = %d success / %d COS_EXISTS, want 1/%d", successes, exists, n-1)
	}
	agents, _ := e.store.ListAgents(e.ctx)
	if len(agents) != 1 || agents[0].Role != shared.RoleCoS {
		t.Fatalf("agents after concurrent create = %+v", agents)
	}
	rooms, _ := e.store.ListRooms(e.ctx)
	if len(rooms) != 1 || rooms[0].ID != bossRoom || rooms[0].Kind != shared.RoomBoss {
		t.Fatalf("rooms after concurrent create = %+v", rooms)
	}
	// CoS is fixed in the single boss room and Boss has no site row; only one audit.
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow("cos"); got != bossRoom {
		t.Fatalf("cos site = %s, want %s", got, bossRoom)
	}
	if got := e.auditCount("cos.create"); got != 1 {
		t.Fatalf("cos.create audits = %d, want 1", got)
	}
}

// ----- cos creation backfill / membership -----

func TestCoSCreateBackfillsRoomsAndNewLeaderIncludesCoS(t *testing.T) {
	e := newSecEnv(t)
	leaderA, _, roomA := e.createLeader("Leader A")
	_, _, roomB := e.createLeader("Leader B")
	officeA, ok, err := e.store.OfficeRoomForLeader(e.ctx, leaderA)
	if err != nil || !ok {
		t.Fatalf("office for leader A: ok=%v err=%v", ok, err)
	}

	mkRoom := func(id, kind, status string) {
		t.Helper()
		now := nowString()
		if err := e.store.CreateRoom(e.ctx, shared.Room{ID: id, Kind: kind, Title: id, Status: status, CreatedAt: now}, []shared.RoomMember{
			{ID: newSecMemberID(), RoomID: id, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
			{ID: newSecMemberID(), RoomID: id, AgentID: leaderA, Role: shared.RoleLeader, DisplayName: "Leader A", JoinedAt: now},
		}); err != nil {
			t.Fatalf("create %s room: %v", kind, err)
		}
	}
	mkRoom("room_acc", shared.RoomAcceptance, shared.RoomOpen)
	mkRoom("room_meet_open", shared.RoomMeeting, shared.RoomOpen)
	mkRoom("room_meet_closed", shared.RoomMeeting, shared.RoomClosed)

	before := e.app.Bus().LastID()
	res := e.mustCreateCoS(CreateCoSInput{})

	for _, roomID := range []string{roomA, roomB, "room_acc", "room_meet_open"} {
		if !e.memberOf(roomID, "cos") {
			t.Fatalf("cos not backfilled into %s", roomID)
		}
	}
	if e.memberOf("room_meet_closed", "cos") {
		t.Fatalf("cos was added to a closed meeting room")
	}
	if e.memberOf(officeA.ID, "cos") {
		t.Fatalf("cos must not be a member of an office room")
	}
	// Existing memberships untouched: boss+leader(+cos) and boss+leader.
	membersA, _ := e.store.RoomMembers(e.ctx, roomA)
	if len(membersA) != 3 {
		t.Fatalf("leader room A members = %d, want 3: %+v", len(membersA), membersA)
	}

	// A leader created after the cos automatically gets the cos in
	// its new leader room; the office room stays leader/niuma-only.
	leaderC, _, roomC := e.createLeader("Leader C")
	if !e.memberOf(roomC, "cos") {
		t.Fatalf("new leader room %s missing cos", roomC)
	}
	officeC, ok, err := e.store.OfficeRoomForLeader(e.ctx, leaderC)
	if err != nil || !ok {
		t.Fatalf("office for leader C: ok=%v err=%v", ok, err)
	}
	if e.memberOf(officeC.ID, "cos") {
		t.Fatalf("cos added to new office room")
	}

	// CoS is fixed in the boss room and Boss has no site row; creating the
	// singleton publishes only the CoS fixed-site event (CoS Chat).
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after cos create: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow("cos"); got != res.RoomID {
		t.Fatalf("cos site = %s, want boss room %s", got, res.RoomID)
	}
	sawCosSiteEvent := false
	for _, ev := range e.eventsSince(before) {
		if ev.Type != "site.changed" {
			continue
		}
		var payload map[string]any
		if jerr := json.Unmarshal(ev.Data, &payload); jerr != nil {
			t.Fatalf("decode site.changed: %v", jerr)
		}
		if payload["agentId"] == shared.BossMemberID {
			t.Fatalf("cos create emitted SiteChanged for Boss: %v", payload)
		}
		if payload["agentId"] == "cos" {
			if payload["currentRoomId"] != res.RoomID || payload["role"] != shared.RoleCoS {
				t.Fatalf("cos create site.changed = %v, want fixed CoS Chat %s", payload, res.RoomID)
			}
			sawCosSiteEvent = true
		}
	}
	if !sawCosSiteEvent {
		t.Fatalf("cos create did not emit site.changed for cos")
	}

	// ListSites includes agent principals only (cos, leaders; no Boss) and the
	// cos entry is CoS Chat (boss room).
	sites, err := e.app.ListSites(e.ctx)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	byID := map[string]shared.Site{}
	for _, s := range sites {
		byID[s.AgentID] = s
	}
	if _, hasBoss := byID[shared.BossMemberID]; hasBoss {
		t.Fatalf("ListSites included Boss: %+v", sites)
	}
	if byID["cos"].CurrentRoomID != res.RoomID || byID["cos"].Role != shared.RoleCoS {
		t.Fatalf("ListSites cos = %+v", byID["cos"])
	}
	if _, ok := byID[leaderC]; !ok {
		t.Fatalf("ListSites missing leader C: %+v", sites)
	}
}

// ----- agent lifecycle: restart / reset-session / delete -----

func TestAgentAdminRestartStopStart(t *testing.T) {
	e := newSecEnv(t)
	leaderID, _, _ := e.createLeader("Leader A")

	detail, err := e.app.RestartAgent(e.ctx, shared.BossMemberID, leaderID)
	if err != nil {
		t.Fatalf("RestartAgent (created): %v", err)
	}
	if detail.Agent.Status != shared.AgentIdle {
		t.Fatalf("status after restart = %s, want idle", detail.Agent.Status)
	}
	if got := e.rt.spawnCount(leaderID); got != 1 {
		t.Fatalf("spawns after restart = %d, want 1", got)
	}
	if got := e.rt.stopCount(leaderID); got != 1 {
		t.Fatalf("stops after restart = %d, want 1", got)
	}
	actor, delegated, target, _ := e.auditRow("agent.restart")
	if actor != shared.BossMemberID || delegated != "" || target != leaderID {
		t.Fatalf("agent.restart audit = actor:%q delegated:%q target:%q", actor, delegated, target)
	}

	// Restart again from a running state: always stop → start.
	detail, err = e.app.RestartAgent(e.ctx, shared.BossMemberID, leaderID)
	if err != nil {
		t.Fatalf("RestartAgent (running): %v", err)
	}
	if got := e.rt.spawnCount(leaderID); got != 2 {
		t.Fatalf("spawns after second restart = %d, want 2", got)
	}
	if got := e.rt.stopCount(leaderID); got != 2 {
		t.Fatalf("stops after second restart = %d, want 2", got)
	}

	if _, err := e.app.RestartAgent(e.ctx, shared.BossMemberID, "missing"); err == nil {
		t.Fatalf("restart missing agent succeeded")
	} else {
		asDomainErr(t, err, shared.CodeNotFound)
	}

	// Archived agents cannot be restarted.
	if _, derr := e.app.DeleteAgent(e.ctx, shared.BossMemberID, leaderID); derr != nil {
		t.Fatalf("DeleteAgent: %v", derr)
	}
	if _, err := e.app.RestartAgent(e.ctx, shared.BossMemberID, leaderID); err == nil {
		t.Fatalf("restart archived agent succeeded")
	} else {
		asDomainErr(t, err, shared.CodeConflict)
	}

	// The cos can be restarted through the same path.
	res := e.mustCreateCoS(CreateCoSInput{})
	if _, err := e.app.RestartAgent(e.ctx, shared.BossMemberID, "cos"); err != nil {
		t.Fatalf("restart cos: %v", err)
	}
	if e.rt.spawnCount("cos") != 1 || e.rt.spawnCount(res.Agent.ID) != 1 {
		t.Fatalf("cos spawns = %d, want 1", e.rt.spawnCount("cos"))
	}
}

func TestAgentAdminResetSession(t *testing.T) {
	e := newSecEnv(t)
	leaderID, _, _ := e.createLeader("Leader A")

	// 1) created (not running): session cleared, stays created, no spawn.
	if err := e.store.SetAgentSession(e.ctx, leaderID, "sess-created", nowString()); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	detail, err := e.app.ResetAgentSession(e.ctx, shared.BossMemberID, leaderID)
	if err != nil {
		t.Fatalf("ResetAgentSession (created): %v", err)
	}
	if detail.Agent.Status != shared.AgentCreated {
		t.Fatalf("created agent status after reset = %s, want created", detail.Agent.Status)
	}
	if detail.Agent.SessionID != "" {
		t.Fatalf("session id after reset = %q, want cleared", detail.Agent.SessionID)
	}
	if got := e.rt.spawnCount(leaderID); got != 0 {
		t.Fatalf("created agent was started by reset (%d spawns)", got)
	}

	// 2) running (idle): stop → clear session → start again on a fresh session.
	if _, err := e.app.StartAgent(e.ctx, leaderID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := e.store.SetAgentSession(e.ctx, leaderID, "sess-running", nowString()); err != nil {
		t.Fatalf("seed running session: %v", err)
	}
	detail, err = e.app.ResetAgentSession(e.ctx, shared.BossMemberID, leaderID)
	if err != nil {
		t.Fatalf("ResetAgentSession (running): %v", err)
	}
	if detail.Agent.Status != shared.AgentIdle {
		t.Fatalf("running agent status after reset = %s, want idle", detail.Agent.Status)
	}
	if detail.Agent.SessionID != "" {
		t.Fatalf("session id after running reset = %q, want cleared", detail.Agent.SessionID)
	}
	if got := e.rt.spawnCount(leaderID); got != 2 {
		t.Fatalf("spawns after running reset = %d, want 2 (start + reset)", got)
	}

	// 3) stopped: session cleared, stays stopped, no restart.
	if _, err := e.app.StopAgent(e.ctx, leaderID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := e.store.SetAgentSession(e.ctx, leaderID, "sess-stopped", nowString()); err != nil {
		t.Fatalf("seed stopped session: %v", err)
	}
	detail, err = e.app.ResetAgentSession(e.ctx, shared.BossMemberID, leaderID)
	if err != nil {
		t.Fatalf("ResetAgentSession (stopped): %v", err)
	}
	if detail.Agent.Status != shared.AgentStopped {
		t.Fatalf("stopped agent status after reset = %s, want stopped", detail.Agent.Status)
	}
	if detail.Agent.SessionID != "" {
		t.Fatalf("session id after stopped reset = %q, want cleared", detail.Agent.SessionID)
	}
	if got := e.rt.spawnCount(leaderID); got != 2 {
		t.Fatalf("stopped agent was restarted by reset (%d spawns, want 2)", got)
	}

	// Audit rows: one per reset; boss actor, no delegation.
	if got := e.auditCount("agent.reset_session"); got != 3 {
		t.Fatalf("agent.reset_session audits = %d, want 3", got)
	}
	actor, delegated, target, _ := e.auditRow("agent.reset_session")
	if actor != shared.BossMemberID || delegated != "" || target != leaderID {
		t.Fatalf("agent.reset_session audit = actor:%q delegated:%q target:%q", actor, delegated, target)
	}

	if _, err := e.app.ResetAgentSession(e.ctx, shared.BossMemberID, "missing"); err == nil {
		t.Fatalf("reset missing agent succeeded")
	} else {
		asDomainErr(t, err, shared.CodeNotFound)
	}
}

func TestAgentAdminDeleteSoftArchive(t *testing.T) {
	e := newSecEnv(t)
	leaderID, rawToken, _ := e.createLeader("Leader A")
	if _, err := e.app.StartAgent(e.ctx, leaderID); err != nil {
		t.Fatalf("start: %v", err)
	}
	hash := token.Hash(rawToken)
	if _, revoked, found, err := e.store.LookupTokenAny(e.ctx, hash); err != nil || !found || revoked {
		t.Fatalf("token before delete: found=%v revoked=%v err=%v", found, revoked, err)
	}

	agent, err := e.app.DeleteAgent(e.ctx, shared.BossMemberID, leaderID)
	if err != nil {
		t.Fatalf("DeleteAgent: %v", err)
	}
	if agent.Status != shared.AgentArchived {
		t.Fatalf("status after delete = %s, want archived", agent.Status)
	}
	if got := e.rt.stopCount(leaderID); got < 1 {
		t.Fatalf("runtime not stopped on delete (stops=%d)", got)
	}
	_, revoked, found, err := e.store.LookupTokenAny(e.ctx, hash)
	if err != nil || !found || !revoked {
		t.Fatalf("token after delete: found=%v revoked=%v err=%v", found, revoked, err)
	}
	actor, delegated, target, _ := e.auditRow("agent.delete")
	if actor != shared.BossMemberID || delegated != "" || target != leaderID {
		t.Fatalf("agent.delete audit = actor:%q delegated:%q target:%q", actor, delegated, target)
	}
	// Soft: the row is still readable; a second delete is idempotent.
	if fresh, ok, _ := e.store.GetAgent(e.ctx, leaderID); !ok || fresh.Status != shared.AgentArchived {
		t.Fatalf("archived agent row missing/changed: %+v ok=%v", fresh, ok)
	}
	if again, err := e.app.DeleteAgent(e.ctx, shared.BossMemberID, leaderID); err != nil || again.Status != shared.AgentArchived {
		t.Fatalf("idempotent delete = %+v err=%v", again, err)
	}
	if got := e.auditCount("agent.delete"); got != 1 {
		t.Fatalf("agent.delete audits = %d, want 1 (idempotent second delete)", got)
	}
	if _, err := e.app.StartAgent(e.ctx, leaderID); err == nil {
		t.Fatalf("archived agent restarted")
	}

	// Missing agent → 404 NOT_FOUND.
	if _, err := e.app.DeleteAgent(e.ctx, shared.BossMemberID, "missing"); err == nil {
		t.Fatalf("delete missing agent succeeded")
	} else {
		asDomainErr(t, err, shared.CodeNotFound)
	}

	// CoS is undeletable → 403 COS_UNDELETABLE.
	e2 := newSecEnv(t)
	e2.mustCreateCoS(CreateCoSInput{})
	_, err = e2.app.DeleteAgent(e2.ctx, shared.BossMemberID, "cos")
	se := asDomainErr(t, err, shared.CodeCoSUndeletable)
	if shared.HTTPStatus(se.Code) != 403 {
		t.Fatalf("COS_UNDELETABLE status = %d, want 403", shared.HTTPStatus(se.Code))
	}
	if ag, ok, _ := e2.store.GetAgent(e2.ctx, "cos"); !ok || ag.Status == shared.AgentArchived {
		t.Fatalf("cos was archived/deleted: %+v ok=%v", ag, ok)
	}
	if e2.auditCount("agent.delete") != 0 {
		t.Fatalf("cos delete wrote an audit row")
	}
}

// ----- agent management guards / config runtime switch -----

func TestAgentAdminCreateRejectsCoSRoleAndReservedID(t *testing.T) {
	e := newSecEnv(t)
	_, err := e.app.CreateLeader(e.ctx, shared.CreateAgentInput{Runtime: shared.RuntimeDSH, Role: shared.RoleCoS})
	if err == nil {
		t.Fatalf("CreateLeader accepted role=cos")
	} else {
		asDomainErr(t, err, shared.CodeBadArg)
	}
	_, err = e.app.CreateLeader(e.ctx, shared.CreateAgentInput{Runtime: shared.RuntimeDSH, Slug: "cos"})
	if err == nil {
		t.Fatalf("CreateLeader accepted reserved slug cos")
	} else {
		asDomainErr(t, err, shared.CodeBadArg)
	}
	// Nothing was created by the rejected calls.
	if list, _ := e.store.ListAgents(e.ctx); len(list) != 0 {
		t.Fatalf("rejected create left agents: %+v", list)
	}
}

func TestAgentAdminRuntimeSwitchClearsSession(t *testing.T) {
	e := newSecEnv(t)
	e.mustCreateCoS(CreateCoSInput{Model: "m1", Provider: "p"})
	if err := e.store.SetAgentSession(e.ctx, "cos", "sess-old", nowString()); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	detail, err := e.app.UpdateAgentConfigBy(e.ctx, shared.BossMemberID, "cos", json.RawMessage(`{"runtime":"codex","model":"m2"}`))
	if err != nil {
		t.Fatalf("UpdateAgentConfigBy runtime: %v", err)
	}
	if detail.Agent.Runtime != shared.RuntimeCodex || detail.Agent.Model != "m2" {
		t.Fatalf("runtime/model after switch = %s/%s", detail.Agent.Runtime, detail.Agent.Model)
	}
	if detail.Agent.SessionID != "" {
		t.Fatalf("session id after runtime switch = %q, want cleared", detail.Agent.SessionID)
	}
	// A model-only change keeps the session.
	if err := e.store.SetAgentSession(e.ctx, "cos", "sess-keep", nowString()); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	detail, err = e.app.UpdateAgentConfigBy(e.ctx, shared.BossMemberID, "cos", json.RawMessage(`{"model":"m3"}`))
	if err != nil {
		t.Fatalf("UpdateAgentConfigBy model: %v", err)
	}
	if detail.Agent.SessionID != "sess-keep" {
		t.Fatalf("model-only change cleared session: %q", detail.Agent.SessionID)
	}
	// Config audit records the boss actor.
	audits, err := e.store.ListAgentConfigAudits(e.ctx, "cos", 10)
	if err != nil || len(audits) < 2 {
		t.Fatalf("config audits = %+v err=%v", audits, err)
	}
	for _, a := range audits {
		if a.ChangedBy != shared.BossMemberID {
			t.Fatalf("config audit changedBy = %q, want boss", a.ChangedBy)
		}
	}
}

func TestAgentAdminCoSRenameKeepsIdentityAndSyncsMembers(t *testing.T) {
	e := newSecEnv(t)
	leaderID, _, leaderRoom := e.createLeader("Leader A")
	e.mustCreateCoS(CreateCoSInput{})

	detail, err := e.app.UpdateAgentConfigBy(e.ctx, shared.BossMemberID, "cos", json.RawMessage(`{"name":"Wise Hana"}`))
	if err != nil {
		t.Fatalf("rename cos: %v", err)
	}
	if detail.Agent.ID != "cos" || detail.Agent.Role != shared.RoleCoS {
		t.Fatalf("rename changed id/role: %+v", detail.Agent)
	}
	if detail.Agent.Name != "Wise Hana" {
		t.Fatalf("name after rename = %q", detail.Agent.Name)
	}
	// Room membership display names follow the rename (boss room + leader room).
	for _, roomID := range []string{detail.RoomID, leaderRoom} {
		members, _ := e.store.RoomMembers(e.ctx, roomID)
		found := false
		for _, m := range members {
			if m.AgentID == "cos" {
				found = true
				if m.DisplayName != "Wise Hana" {
					t.Fatalf("room %s cos displayName = %q, want Wise Hana", roomID, m.DisplayName)
				}
			}
		}
		if !found {
			t.Fatalf("cos not a member of room %s", roomID)
		}
	}
	info, err := e.app.GetCoS(e.ctx)
	if err != nil || info.Agent.Name != "Wise Hana" {
		t.Fatalf("GetCoS after rename = %+v err=%v", info, err)
	}
	// Audit identity is unchanged: actor is still cos (delegated_by boss
	// when the cos itself performs an admin action).
	_, err = e.app.UpdateAgentConfigBy(e.ctx, "cos", leaderID, json.RawMessage(`{"name":"Leader Renamed"}`))
	if err != nil {
		t.Fatalf("cos-actor update: %v", err)
	}
	audits, _ := e.store.ListAgentConfigAudits(e.ctx, leaderID, 5)
	if len(audits) == 0 || audits[0].ChangedBy != "cos" {
		t.Fatalf("cos-actor config audit = %+v", audits)
	}
	// The leader's leader room membership display name is also in sync.
	members, _ := e.store.RoomMembers(e.ctx, leaderRoom)
	for _, m := range members {
		if m.AgentID == leaderID && m.DisplayName != "Leader Renamed" {
			t.Fatalf("leader room displayName = %q, want Leader Renamed", m.DisplayName)
		}
	}
}

func TestAgentAdminDelegatedAuditActor(t *testing.T) {
	e := newSecEnv(t)
	e.mustCreateCoS(CreateCoSInput{})
	// CoS acts as the actor for a leader create: audit actor = cos,
	// delegated_by = boss.
	res, err := e.app.CreateLeaderBy(e.ctx, "cos", shared.CreateAgentInput{
		Name: "Leader By Sec", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil {
		t.Fatalf("CreateLeaderBy(cos): %v", err)
	}
	actor, delegated, target, _ := e.auditRow("agent.create")
	if actor != "cos" || delegated != shared.BossMemberID || target != res.Agent.ID {
		t.Fatalf("agent.create audit = actor:%q delegated:%q target:%q", actor, delegated, target)
	}
	if _, err := e.app.DeleteAgent(e.ctx, "cos", res.Agent.ID); err != nil {
		t.Fatalf("DeleteAgent(cos actor): %v", err)
	}
	actor, delegated, _, _ = e.auditRow("agent.delete")
	if actor != "cos" || delegated != shared.BossMemberID {
		t.Fatalf("agent.delete audit = actor:%q delegated:%q", actor, delegated)
	}
}

// ----- shared office room + membership -----

func TestAgentAdminSharedOfficePerLeader(t *testing.T) {
	e := newSecEnv(t)
	leaderID, _, leaderRoom := e.createLeader("Leader A")
	office, ok, err := e.store.OfficeRoomForLeader(e.ctx, leaderID)
	if err != nil || !ok {
		t.Fatalf("leader create must create an office room: ok=%v err=%v", ok, err)
	}
	if office.Kind != shared.RoomOffice || office.ID == leaderRoom {
		t.Fatalf("office room = %+v (leader room %s)", office, leaderRoom)
	}
	// CoS is not a member of the office.
	if e.memberOf(office.ID, "cos") {
		t.Fatalf("cos is a member of the office")
	}

	e.mustCreateCoS(CreateCoSInput{})

	// Two niuma share the leader's single office.
	n1, _, r1 := e.createNiumaAndReturn(leaderID, "Niuma A")
	n2, _, r2 := e.createNiumaAndReturn(leaderID, "Niuma B")
	if r1 != office.ID || r2 != office.ID {
		t.Fatalf("niuma office rooms = %s / %s, want shared %s", r1, r2, office.ID)
	}
	if n1 == n2 {
		t.Fatalf("duplicate niuma ids")
	}
	members, _ := e.store.RoomMembers(e.ctx, office.ID)
	byAgent := map[string]string{}
	for _, m := range members {
		byAgent[m.AgentID] = m.Role
	}
	if len(members) != 3 || byAgent[leaderID] != shared.RoleLeader || byAgent[n1] != shared.RoleNiuma || byAgent[n2] != shared.RoleNiuma {
		t.Fatalf("office members = %+v", members)
	}
	if _, has := byAgent["boss"]; has {
		t.Fatalf("boss is a member of the office")
	}
	if e.memberOf(office.ID, "cos") {
		t.Fatalf("cos is a member of the shared office")
	}
	// Both niuma default-site to the shared office.
	for _, id := range []string{n1, n2} {
		if got := e.siteRow(id); got != office.ID {
			t.Fatalf("niuma %s site = %s, want office %s", id, got, office.ID)
		}
	}
	// T6: Boss can see/read the office through /rooms and RoomVisibleToBoss.
	rooms, err := e.app.BossRooms(e.ctx, "")
	if err != nil {
		t.Fatalf("BossRooms: %v", err)
	}
	sawOffice := false
	for _, r := range rooms {
		if r.Room.Kind == shared.RoomOffice && r.Room.ID == office.ID {
			sawOffice = true
		}
	}
	if !sawOffice {
		t.Fatalf("BossRooms missing office room %s: %+v", office.ID, rooms)
	}
	if visible, verr := e.app.RoomVisibleToBoss(e.ctx, office.ID); verr != nil || !visible {
		t.Fatalf("RoomVisibleToBoss(office) = %v err=%v, want true", visible, verr)
	}
	// ListSites still lists both niuma on the shared office.
	sites, _ := e.app.ListSites(e.ctx)
	seen := map[string]string{}
	for _, s := range sites {
		seen[s.AgentID] = s.CurrentRoomID
	}
	if seen[n1] != office.ID || seen[n2] != office.ID {
		t.Fatalf("ListSites niuma sites = %s/%s, want %s", seen[n1], seen[n2], office.ID)
	}
}

// createNiumaAndReturn creates one niuma via the boss HTTP-equivalent path and
// returns its id, token and office room id.
func (e *secEnv) createNiumaAndReturn(leaderID, name string) (agentID, rawToken, roomID string) {
	e.t.Helper()
	res, err := e.app.CreateNiuma(e.ctx, leaderID, shared.WorkerCreateInput{
		Name: name, Runtime: shared.RuntimeDSH, Prompt: "do the work",
	}, shared.BossMemberID)
	if err != nil {
		e.t.Fatalf("create niuma %s: %v", name, err)
	}
	return res.Agent.ID, res.Token, res.RoomID
}

func newSecMemberID() string { return id.New("mbr") }
