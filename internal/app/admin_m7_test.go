package app

import (
	"encoding/json"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestM7AdminVisibilityHidesOfficeRooms: T6 opens office rooms to the boss:
// room lists, reads and SSE message events include team rooms while all other
// room kinds keep their visibility.
func TestM7AdminVisibilityHidesOfficeRooms(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	_, _ = e.seedCoS()
	niumaID, officeRoom := e.createNiuma(leaderA, "Niuma A")
	_ = niumaID

	// Meeting room + acceptance room.
	mtg, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{Title: "Sync", ParticipantIDs: []string{leaderA, leaderB}})
	if err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	meetingRoom := mtg["roomId"].(string)
	// Legacy acceptance room kind stays visible to the boss.
	now := nowString()
	accRoom := "room_vis_acc"
	if cerr := e.store.CreateRoom(e.ctx, shared.Room{ID: accRoom, Kind: shared.RoomAcceptance, Title: "验收", Status: shared.RoomOpen, CreatedAt: now}, []shared.RoomMember{
		{ID: "mbr_vis_acc_boss", RoomID: accRoom, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: "mbr_vis_acc_leader", RoomID: accRoom, AgentID: leaderA, Role: shared.RoleLeader, DisplayName: "Leader A", JoinedAt: now},
	}); cerr != nil {
		t.Fatalf("create legacy acceptance room: %v", cerr)
	}
	bossRoom, ok, _ := e.store.BossRoom(e.ctx)
	if !ok {
		t.Fatalf("boss room missing after seedCoS")
	}

	rooms, err := e.app.BossRooms(e.ctx, "")
	if err != nil {
		t.Fatalf("BossRooms: %v", err)
	}
	seen := map[string]bool{}
	for _, r := range rooms {
		seen[r.Room.ID] = true
	}
	for _, id := range []string{bossRoom.ID, roomA, roomB, meetingRoom, accRoom, officeRoom} {
		if !seen[id] {
			t.Fatalf("BossRooms missing visible room %s", id)
		}
	}

	// RoomVisibleToBoss: office and every other kind visible; unknown false.
	checks := []struct {
		roomID string
		want   bool
	}{
		{officeRoom, true},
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
	// visible to the boss (T6); leader-room events pass; site.changed/
	// meeting.updated are not room-scoped and pass through.
	officeCreated, _ := json.Marshal(map[string]any{
		"roomId":  officeRoom,
		"message": map[string]any{"id": "m1", "roomId": officeRoom, "kind": "text", "content": []any{"team chatter"}},
	})
	if !e.app.BossEventVisible("message.created", officeCreated) {
		t.Fatalf("office message.created hidden from boss SSE")
	}
	officeUpdated, _ := json.Marshal(map[string]any{
		"roomId":  officeRoom,
		"message": map[string]any{"id": "m1", "roomId": officeRoom, "kind": "text"},
	})
	if !e.app.BossEventVisible("message.updated", officeUpdated) {
		t.Fatalf("office message.updated hidden from boss SSE")
	}
	leaderCreated, _ := json.Marshal(map[string]any{
		"roomId":  roomA,
		"message": map[string]any{"id": "m2", "roomId": roomA, "kind": "text", "content": []any{"hello boss"}},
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

// TestM7AgentListHidesCoSByDefault: GET /agents excludes the cos
// unless role=cos is requested explicitly.
func TestM7AgentListHidesCoSByDefault(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	secID, _ := e.seedCoS()

	defaultList, err := e.app.ListAgentsFiltered(e.ctx, "", "")
	if err != nil {
		t.Fatalf("ListAgentsFiltered default: %v", err)
	}
	for _, ag := range defaultList {
		if ag.Role == shared.RoleCoS || ag.ID == secID {
			t.Fatalf("default /agents list leaked cos %s", ag.ID)
		}
	}
	if len(defaultList) != 1 || defaultList[0].ID != leaderID {
		t.Fatalf("default agents = %+v, want only leader %s", defaultList, leaderID)
	}
	secretaries, err := e.app.ListAgentsFiltered(e.ctx, "", shared.RoleCoS)
	if err != nil {
		t.Fatalf("ListAgentsFiltered role=cos: %v", err)
	}
	if len(secretaries) != 1 || secretaries[0].ID != secID {
		t.Fatalf("role=cos list = %+v, want [%s]", secretaries, secID)
	}
	leaders, _ := e.app.ListAgentsFiltered(e.ctx, "", shared.RoleLeader)
	if len(leaders) != 1 || leaders[0].ID != leaderID {
		t.Fatalf("role=leader list = %+v", leaders)
	}
}
