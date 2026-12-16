package app

import (
	"encoding/json"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestM7AdminVisibilityHidesOfficeRooms: office rooms are agent-only; boss room
// lists and SSE filtering keep them out while leader/boss/meeting/acceptance
// rooms remain visible (B1 admin helper verification for M7).
func TestM7AdminVisibilityHidesOfficeRooms(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	_, _ = e.seedSecretary()
	niumaID, officeRoom := e.createNiuma(leaderA, "Niuma A")
	_ = niumaID

	// Meeting room + acceptance room.
	mtg, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{Title: "Sync", ParticipantIDs: []string{leaderA, leaderB}})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingRoom := mtg["roomId"].(string)
	now := nowString()
	proj := shared.Project{ID: "proj-vis", Name: "P", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	_ = e.store.CreateProject(e.ctx, proj)
	req := shared.Requirement{ID: "req-vis", ProjectID: proj.ID, Title: "验收", OwnerAgentID: leaderA, Status: shared.RequirementOpen, CreatedAt: now, UpdatedAt: now}
	_ = e.store.CreateRequirement(e.ctx, req)
	accOut, serr := e.callTool(leaderA, "acceptance_submit", map[string]any{"requirementId": req.ID, "summary": "done"})
	if serr != nil {
		t.Fatalf("acceptance_submit: %v", serr)
	}
	accRoom := accOut["roomId"].(string)
	bossRoom, ok, _ := e.store.BossRoom(e.ctx)
	if !ok {
		t.Fatalf("boss room missing after seedSecretary")
	}

	rooms, err := e.app.BossRooms(e.ctx, "")
	if err != nil {
		t.Fatalf("BossRooms: %v", err)
	}
	seen := map[string]bool{}
	for _, r := range rooms {
		seen[r.Room.ID] = true
		if r.Room.Kind == shared.RoomOffice {
			t.Fatalf("BossRooms leaked office room %s", r.Room.ID)
		}
	}
	for _, id := range []string{bossRoom.ID, roomA, roomB, meetingRoom, accRoom} {
		if !seen[id] {
			t.Fatalf("BossRooms missing visible room %s", id)
		}
	}
	if seen[officeRoom] {
		t.Fatalf("BossRooms includes office room %s", officeRoom)
	}

	// RoomVisibleToBoss: office hidden; every other kind visible; unknown false.
	checks := []struct {
		roomID string
		want   bool
	}{
		{officeRoom, false},
		{bossRoom.ID, true},
		{roomA, true},
		{roomB, true},
		{meetingRoom, true},
		{accRoom, true},
		{"room-missing", false},
	}
	for _, c := range checks {
		got, err := e.app.RoomVisibleToBoss(e.ctx, c.roomID)
		if err != nil {
			t.Fatalf("RoomVisibleToBoss %s: %v", c.roomID, err)
		}
		if got != c.want {
			t.Fatalf("RoomVisibleToBoss %s = %v, want %v", c.roomID, got, c.want)
		}
	}

	// SSE visibility: message.created / message.updated in office rooms are
	// hidden from the boss; leader-room events pass; site.changed/meeting.updated
	// are not room-scoped and pass through.
	officeCreated, _ := json.Marshal(map[string]any{
		"roomId":  officeRoom,
		"message": map[string]any{"id": "m1", "roomId": officeRoom, "kind": "text", "text": "secret niuma chatter"},
	})
	if e.app.BossEventVisible("message.created", officeCreated) {
		t.Fatalf("office message.created leaked to boss SSE")
	}
	officeUpdated, _ := json.Marshal(map[string]any{
		"roomId":  officeRoom,
		"message": map[string]any{"id": "m1", "roomId": officeRoom, "kind": "text"},
	})
	if e.app.BossEventVisible("message.updated", officeUpdated) {
		t.Fatalf("office message.updated leaked to boss SSE")
	}
	leaderCreated, _ := json.Marshal(map[string]any{
		"roomId":  roomA,
		"message": map[string]any{"id": "m2", "roomId": roomA, "kind": "text", "text": "hello boss"},
	})
	if !e.app.BossEventVisible("message.created", leaderCreated) {
		t.Fatalf("leader room message.created hidden from boss SSE")
	}
	leaderUpdated, _ := json.Marshal(map[string]any{
		"roomId":  roomA,
		"message": map[string]any{"id": "m3", "roomId": roomA, "kind": "approval_request"},
	})
	if !e.app.BossEventVisible("message.updated", leaderUpdated) {
		t.Fatalf("leader room message.updated hidden from boss SSE")
	}
	siteChanged, _ := json.Marshal(map[string]any{
		"agentId": leaderA, "role": shared.RoleLeader, "previousRoomId": roomA, "currentRoomId": officeRoom, "reason": SiteReasonRoomEnter,
	})
	if !e.app.BossEventVisible("site.changed", siteChanged) {
		t.Fatalf("site.changed filtered out")
	}
	meetingUpdated, _ := json.Marshal(map[string]any{"meeting": map[string]any{"id": "mtg_1", "status": "open"}})
	if !e.app.BossEventVisible("meeting.updated", meetingUpdated) {
		t.Fatalf("meeting.updated filtered out")
	}
}

// TestM7AgentListHidesSecretaryByDefault: GET /agents excludes the secretary
// unless role=secretary is requested explicitly.
func TestM7AgentListHidesSecretaryByDefault(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	secID, _ := e.seedSecretary()

	defaultList, err := e.app.ListAgentsFiltered(e.ctx, "", "")
	if err != nil {
		t.Fatalf("ListAgentsFiltered default: %v", err)
	}
	for _, ag := range defaultList {
		if ag.Role == shared.RoleSecretary || ag.ID == secID {
			t.Fatalf("default /agents list leaked secretary %s", ag.ID)
		}
	}
	if len(defaultList) != 1 || defaultList[0].ID != leaderID {
		t.Fatalf("default agents = %+v, want only leader %s", defaultList, leaderID)
	}
	secretaries, err := e.app.ListAgentsFiltered(e.ctx, "", shared.RoleSecretary)
	if err != nil {
		t.Fatalf("ListAgentsFiltered role=secretary: %v", err)
	}
	if len(secretaries) != 1 || secretaries[0].ID != secID {
		t.Fatalf("role=secretary list = %+v, want [%s]", secretaries, secID)
	}
	leaders, _ := e.app.ListAgentsFiltered(e.ctx, "", shared.RoleLeader)
	if len(leaders) != 1 || leaders[0].ID != leaderID {
		t.Fatalf("role=leader list = %+v", leaders)
	}
}
