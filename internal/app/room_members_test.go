package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/id"
)

// ----- room_members / whoami.currentRoomMembers test helpers -----

func waitRoomMemberStatus(t *testing.T, e *m7Env, agentID, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ag, found, err := e.store.GetAgent(e.ctx, agentID)
		if err == nil && found && ag.Status == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	ag, found, err := e.store.GetAgent(e.ctx, agentID)
	t.Fatalf("agent %s did not reach status %q (found=%v status=%q err=%v)", agentID, want, found, ag.Status, err)
}

func setRoomMemberStatus(t *testing.T, e *m7Env, agentID, status string) {
	t.Helper()
	if err := e.store.UpdateAgentStatus(e.ctx, agentID, status, "", nowString()); err != nil {
		t.Fatalf("set agent %s status %q: %v", agentID, status, err)
	}
}

func callRoomMembers(t *testing.T, call func(agentID, tool string, args any) (map[string]any, *shared.Error), agentID string, args map[string]any) (string, []map[string]any) {
	t.Helper()
	out, serr := call(agentID, "room_members", args)
	if serr != nil {
		t.Fatalf("room_members(%v) as %s: %v", args, agentID, serr)
	}
	if out["truncated"] == true {
		t.Fatalf("room_members(%v) unexpectedly spilled: %v", args, out)
	}
	raw, err := json.Marshal(out["members"])
	if err != nil {
		t.Fatalf("marshal room_members members: %v", err)
	}
	var members []map[string]any
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatalf("decode room_members members: %v", err)
	}
	roomID, _ := out["roomId"].(string)
	return roomID, members
}

func findAgentMember(t *testing.T, members []map[string]any, agentID string) map[string]any {
	t.Helper()
	for _, m := range members {
		if m["agentId"] == agentID {
			return m
		}
	}
	t.Fatalf("member %q missing from %v", agentID, members)
	return nil
}

func findRoleMember(t *testing.T, members []map[string]any, role string) map[string]any {
	t.Helper()
	for _, m := range members {
		if m["role"] == role {
			return m
		}
	}
	t.Fatalf("role %q missing from %v", role, members)
	return nil
}

func assertMemberKeys(t *testing.T, m map[string]any, agentMember bool) {
	t.Helper()
	allowed := map[string]bool{"role": true, "displayName": true, "joinedAt": true}
	if agentMember {
		allowed["agentId"] = true
		allowed["status"] = true
	}
	for k := range m {
		if !allowed[k] {
			t.Fatalf("member leaked unexpected field %q: %v", k, m)
		}
	}
	for _, k := range []string{"role", "displayName", "joinedAt"} {
		if s, _ := m[k].(string); s == "" {
			t.Fatalf("member missing %s: %v", k, m)
		}
	}
	if agentMember {
		if s, _ := m["agentId"].(string); s == "" {
			t.Fatalf("agent member missing agentId: %v", m)
		}
		if s, _ := m["status"].(string); s == "" {
			t.Fatalf("agent member missing status: %v", m)
		}
	} else {
		if _, has := m["agentId"]; has {
			t.Fatalf("non-agent member must not have agentId: %v", m)
		}
		if _, has := m["status"]; has {
			t.Fatalf("non-agent member must not have status: %v", m)
		}
	}
}

// assertRoomMemberOrder checks the documented deterministic ordering:
// joinedAt ascending, then role (boss → leader → cos → niuma → other),
// then agentId, displayName, status.
func assertRoomMemberOrder(t *testing.T, members []map[string]any) {
	t.Helper()
	rank := map[string]int{shared.RoleBoss: 0, shared.RoleLeader: 1, shared.RoleCoS: 2, shared.RoleNiuma: 3}
	for i := 1; i < len(members); i++ {
		prev, cur := members[i-1], members[i]
		pj, cj := prev["joinedAt"].(string), cur["joinedAt"].(string)
		if pj > cj {
			t.Fatalf("members not sorted by joinedAt at %d: %v then %v", i, prev, cur)
		}
		if pj != cj {
			continue
		}
		pr, cr := rank[prev["role"].(string)], rank[cur["role"].(string)]
		if pr > cr {
			t.Fatalf("members not sorted by role at tie %d: %v then %v", i, prev, cur)
		}
		if pr != cr {
			continue
		}
		if prev["role"].(string) != cur["role"].(string) {
			if prev["role"].(string) > cur["role"].(string) {
				t.Fatalf("members not sorted by role name at tie %d: %v then %v", i, prev, cur)
			}
			continue
		}
		pa, _ := prev["agentId"].(string)
		ca, _ := cur["agentId"].(string)
		if pa > ca {
			t.Fatalf("members not sorted by agentId at tie %d: %v then %v", i, prev, cur)
		}
		if pa != ca {
			continue
		}
		pd, cd := prev["displayName"].(string), cur["displayName"].(string)
		if pd > cd || (pd == cd && prev["status"].(string) > cur["status"].(string)) {
			t.Fatalf("members not sorted deterministically at tie %d: %v then %v", i, prev, cur)
		}
	}
}

func requireRoomToolError(t *testing.T, call func(agentID, tool string, args any) (map[string]any, *shared.Error), agentID, tool string, args map[string]any, code, messagePart string) {
	t.Helper()
	out, serr := call(agentID, tool, args)
	if serr == nil {
		t.Fatalf("%s(%v) as %s unexpectedly succeeded: %v", tool, args, agentID, out)
	}
	if serr.Code != code {
		t.Fatalf("%s(%v) as %s code = %s, want %s (%v)", tool, args, agentID, serr.Code, code, serr)
	}
	if messagePart != "" && !strings.Contains(serr.Message, messagePart) {
		t.Fatalf("%s(%v) message = %q, want containing %q", tool, args, serr.Message, messagePart)
	}
}

// TestRoomMembersDefaultCurrentRoomAndRoles covers default current-room
// resolution, explicit roomId, role/field shapes for boss/leader/cos/
// niuma, membership authorization, unknown rooms and invalid args.
func TestRoomMembersDefaultCurrentRoomAndRoles(t *testing.T) {
	e := newM7Env(t)
	leaderA, leaderRoom := e.createLeader("Leader A")
	leaderB, leaderBRoom := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()
	niumaA, officeRoom := e.createNiuma(leaderA, "Niuma One")
	waitRoomMemberStatus(t, e, niumaA, shared.AgentIdle)
	setRoomMemberStatus(t, e, leaderA, shared.AgentRunning)
	setRoomMemberStatus(t, e, secID, shared.AgentStopped)
	setRoomMemberStatus(t, e, leaderB, shared.AgentError)
	_ = bossRoom

	call := func(agentID, tool string, args any) (map[string]any, *shared.Error) {
		return e.callTool(agentID, tool, args)
	}

	// Leader A default current room = its leader room (boss + leader + cos).
	roomID, members := callRoomMembers(t, call, leaderA, map[string]any{})
	if roomID != leaderRoom || len(members) != 3 {
		t.Fatalf("leader A default room=%s members=%v, want %s with boss/leader/cos", roomID, members, leaderRoom)
	}
	assertRoomMemberOrder(t, members)
	boss := findRoleMember(t, members, shared.RoleBoss)
	assertMemberKeys(t, boss, false)
	if boss["displayName"] != "Boss" {
		t.Fatalf("boss member = %v", boss)
	}
	leaderM := findAgentMember(t, members, leaderA)
	assertMemberKeys(t, leaderM, true)
	if leaderM["role"] != shared.RoleLeader || leaderM["displayName"] != "Leader A" || leaderM["status"] != shared.AgentRunning {
		t.Fatalf("leader member = %v", leaderM)
	}
	secM := findAgentMember(t, members, secID)
	assertMemberKeys(t, secM, true)
	if secM["role"] != shared.RoleCoS || secM["displayName"] != "Old Humpy" || secM["status"] != shared.AgentStopped {
		t.Fatalf("cos member = %v", secM)
	}
	if raw, _ := json.Marshal(members); strings.Contains(string(raw), "token-") || strings.Contains(string(raw), "session") || strings.Contains(string(raw), "config") {
		t.Fatalf("room_members leaked private fields: %s", raw)
	}

	// Niuma default current room = shared office (leader + niuma; no boss/cos).
	roomID, members = callRoomMembers(t, call, niumaA, map[string]any{})
	if roomID != officeRoom || len(members) != 2 {
		t.Fatalf("niuma default room=%s members=%v, want office %s", roomID, members, officeRoom)
	}
	assertRoomMemberOrder(t, members)
	for _, m := range members {
		if m["role"] == shared.RoleBoss {
			t.Fatalf("office exposed boss member: %v", members)
		}
	}
	leaderM = findAgentMember(t, members, leaderA)
	if leaderM["role"] != shared.RoleLeader || leaderM["status"] != shared.AgentRunning {
		t.Fatalf("office leader member = %v", leaderM)
	}
	niumaM := findAgentMember(t, members, niumaA)
	assertMemberKeys(t, niumaM, true)
	if niumaM["role"] != shared.RoleNiuma || niumaM["displayName"] != "Niuma One" || niumaM["status"] != shared.AgentIdle {
		t.Fatalf("office niuma member = %v", niumaM)
	}

	// Explicit roomId works from another current room (leader A -> its office).
	roomID, explicit := callRoomMembers(t, call, leaderA, map[string]any{"roomId": officeRoom})
	if roomID != officeRoom || !reflect.DeepEqual(explicit, members) {
		t.Fatalf("explicit office room=%s members=%v, want same as niuma default %v", roomID, explicit, members)
	}

	// Only members may query: niuma cannot read a leader room, another leader
	// cannot read leader A's room, and the cos cannot read the office.
	requireRoomToolError(t, call, niumaA, "room_members", map[string]any{"roomId": leaderRoom}, shared.CodeForbidden, "not a member")
	requireRoomToolError(t, call, leaderB, "room_members", map[string]any{"roomId": leaderRoom}, shared.CodeForbidden, "not a member")
	requireRoomToolError(t, call, secID, "room_members", map[string]any{"roomId": officeRoom}, shared.CodeForbidden, "not a member")
	_ = leaderBRoom

	// Unknown room is NOT_FOUND (even when the caller is not a member); invalid
	// argument types are BAD_ARG.
	requireRoomToolError(t, call, leaderA, "room_members", map[string]any{"roomId": "room_missing"}, shared.CodeNotFound, "room not found")
	requireRoomToolError(t, call, niumaA, "room_members", map[string]any{"roomId": "room_missing"}, shared.CodeNotFound, "room not found")
	requireRoomToolError(t, call, leaderA, "room_members", map[string]any{"roomId": 123}, shared.CodeBadArg, "invalid tool arguments")
}

// TestRoomMembersStatusesArchivedDanglingAndOrder covers every agent status
// form, archived members kept in the list, dangling legacy rows, and repeated
// deterministic ordering.
func TestRoomMembersStatusesArchivedDanglingAndOrder(t *testing.T) {
	e := newM7Env(t)
	leader, _ := e.createLeader("Leader A")
	niumas := make([]string, 0, 5)
	officeRoom := ""
	for i := 0; i < 5; i++ {
		before := e.app.Bus().LastID()
		id, room := e.createNiuma(leader, fmt.Sprintf("Niuma %d", i+1))
		// createNiuma queues an async ready event; let it apply before the
		// test writes any status directly (a late ready would reset it to idle).
		waitRuntimeReadyApplied(t, e.app.Bus(), before, id)
		niumas = append(niumas, id)
		officeRoom = room
		waitRoomMemberStatus(t, e, id, shared.AgentIdle)
	}
	setRoomMemberStatus(t, e, leader, shared.AgentRunning)

	// n[0] stays idle; n[1] stops through the real API; n[2] errors; n[3]
	// runs; n[4] is archived (soft-deleted) while its room_members row stays.
	if _, err := e.app.StopAgent(e.ctx, niumas[1]); err != nil {
		t.Fatalf("StopAgent: %v", err)
	}
	setRoomMemberStatus(t, e, niumas[2], shared.AgentError)
	setRoomMemberStatus(t, e, niumas[3], shared.AgentRunning)
	if _, err := e.app.DeleteAgent(e.ctx, shared.BossMemberID, niumas[4]); err != nil {
		t.Fatalf("DeleteAgent: %v", err)
	}
	if ag, found, err := e.store.GetAgent(e.ctx, niumas[4]); err != nil || !found || ag.Status != shared.AgentArchived {
		t.Fatalf("archived niuma status = %q", ag.Status)
	}
	// Legacy dangling membership (agent record no longer exists) is retained
	// and reported as status left rather than dropping the member row.
	if err := e.store.AddRoomMember(e.ctx, shared.RoomMember{
		ID: id.New("mbr"), RoomID: officeRoom, AgentID: "ghost-niuma", Role: shared.RoleNiuma,
		DisplayName: "Ghost", JoinedAt: nowString(),
	}); err != nil {
		t.Fatalf("add dangling member: %v", err)
	}

	call := func(agentID, tool string, args any) (map[string]any, *shared.Error) {
		return e.callTool(agentID, tool, args)
	}
	_, members := callRoomMembers(t, call, leader, map[string]any{"roomId": officeRoom})
	wantLen := 1 + len(niumas) + 1 // leader + five niuma + dangling ghost
	if len(members) != wantLen {
		t.Fatalf("office members = %d (%v), want %d", len(members), members, wantLen)
	}
	if len(members) != len(e.storeRoomMembers(t, officeRoom)) {
		t.Fatalf("archived/dangling rows were dropped: response=%d rows=%d", len(members), len(e.storeRoomMembers(t, officeRoom)))
	}
	assertRoomMemberOrder(t, members)
	gotStatus := map[string]string{}
	for _, m := range members {
		if aid, ok := m["agentId"].(string); ok && aid != "" {
			assertMemberKeys(t, m, true)
			gotStatus[aid] = m["status"].(string)
			continue
		}
		assertMemberKeys(t, m, false)
	}
	wantStatus := map[string]string{
		leader:        shared.AgentRunning,
		niumas[0]:     shared.AgentIdle,
		niumas[1]:     shared.AgentStopped,
		niumas[2]:     shared.AgentError,
		niumas[3]:     shared.AgentRunning,
		niumas[4]:     shared.AgentArchived,
		"ghost-niuma": roomMemberStatusLeft,
	}
	if !reflect.DeepEqual(gotStatus, wantStatus) {
		t.Fatalf("member statuses = %v, want %v", gotStatus, wantStatus)
	}

	// Repeated calls (including from a niuma member's default room) return the
	// exact same order; no map/DB iteration ordering leaks through.
	_, again := callRoomMembers(t, call, leader, map[string]any{"roomId": officeRoom})
	_, niumaView := callRoomMembers(t, call, niumas[0], map[string]any{})
	if !reflect.DeepEqual(members, again) || !reflect.DeepEqual(members, niumaView) {
		t.Fatalf("room_members order is not deterministic:\nfirst=%v\nagain=%v\nniuma=%v", members, again, niumaView)
	}
}

func (e *m7Env) storeRoomMembers(t *testing.T, roomID string) []shared.RoomMember {
	t.Helper()
	rows, err := e.store.RoomMembers(e.ctx, roomID)
	if err != nil {
		t.Fatalf("RoomMembers(%s): %v", roomID, err)
	}
	return rows
}

// roomReadStateSnapshot serializes every table a read-only member/whoami call
// could possibly touch, so equality proves no DB mutation or audit happened.
func roomReadStateSnapshot(t *testing.T, db *sqlite.DB) string {
	t.Helper()
	queries := []string{
		`SELECT id, actor_id, action, COALESCE(target,''), COALESCE(detail,'') FROM audit_log ORDER BY id`,
		`SELECT id, room_id, COALESCE(agent_id,''), role, display_name, joined_at FROM room_members ORDER BY id`,
		`SELECT id, room_id, author_id, seq, content, kind FROM messages ORDER BY id`,
		`SELECT id, role, name, COALESCE(leader_id,''), status, COALESCE(archived_at,'') FROM agents ORDER BY id`,
		`SELECT agent_id, current_room_id, updated_at FROM agent_sites ORDER BY agent_id`,
		`SELECT id, kind, title, status FROM rooms ORDER BY id`,
		`SELECT id, agent_id, status, attempts FROM deliveries ORDER BY id`,
	}
	var b strings.Builder
	for _, q := range queries {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatalf("snapshot query %q: %v", q, err)
		}
		for rows.Next() {
			cols, cerr := rows.Columns()
			if cerr != nil {
				_ = rows.Close()
				t.Fatalf("snapshot columns: %v", cerr)
			}
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				_ = rows.Close()
				t.Fatalf("snapshot scan: %v", err)
			}
			for _, v := range vals {
				b.WriteString(fmt.Sprintf("%v|", v))
			}
			b.WriteString("\n")
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("snapshot rows: %v", err)
		}
		_ = rows.Close()
		b.WriteString("--\n")
	}
	return b.String()
}

// TestRoomMembersAndWhoamiAreReadOnly proves successful and rejected
// room_members / whoami calls never mutate rows, site state, deliveries or the
// audit log (no room.members audit, no read receipts).
func TestRoomMembersAndWhoamiAreReadOnly(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	secID, bossRoom := env.seedCoS()
	niumaID, _, officeRoom := env.spawnWorker(leaderID, map[string]any{"name": "Niuma One", "runtime": "fake"})

	// Drain any startup status write before the baseline snapshot.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if ag, ok, err := env.store.GetAgent(ctx, niumaID); err == nil && ok && ag.Status == shared.AgentIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("niuma did not settle to idle")
		}
		time.Sleep(5 * time.Millisecond)
	}

	before := roomReadStateSnapshot(t, env.db)
	call := func(agentID, tool string, args any) (map[string]any, *shared.Error) {
		out, serr := env.callTool(agentID, tool, args)
		if serr == nil {
			m, ok := out.(map[string]any)
			if !ok {
				t.Fatalf("%s returned non-map %T", tool, out)
			}
			return m, nil
		}
		return nil, serr
	}

	for _, tc := range []struct {
		agentID string
		tool    string
		args    map[string]any
	}{
		{leaderID, "room_members", map[string]any{}},
		{leaderID, "room_members", map[string]any{"roomId": officeRoom}},
		{niumaID, "room_members", map[string]any{}},
		{secID, "room_members", map[string]any{}},
		{leaderID, "whoami", map[string]any{}},
		{niumaID, "whoami", map[string]any{}},
		{secID, "whoami", map[string]any{}},
	} {
		out, serr := call(tc.agentID, tc.tool, tc.args)
		if serr != nil {
			t.Fatalf("%s as %s failed: %v", tc.tool, tc.agentID, serr)
		}
		if out["roomId"] == nil && tc.tool == "room_members" {
			t.Fatalf("room_members missing roomId: %v", out)
		}
	}

	// Rejected / malformed reads are also side-effect free.
	requireRoomToolError(t, call, niumaID, "room_members", map[string]any{"roomId": leaderRoom}, shared.CodeForbidden, "not a member")
	requireRoomToolError(t, call, leaderID, "room_members", map[string]any{"roomId": "room_missing"}, shared.CodeNotFound, "room not found")
	requireRoomToolError(t, call, leaderID, "room_members", map[string]any{"roomId": 7}, shared.CodeBadArg, "invalid tool arguments")

	after := roomReadStateSnapshot(t, env.db)
	if before != after {
		t.Fatalf("read-only room_members/whoami calls mutated DB state:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, has, err := env.store.GetSite(ctx, shared.BossMemberID); err != nil || has {
		t.Fatalf("boss site row present after read-only calls: has=%v err=%v", has, err)
	}
	if cs, has, err := env.store.GetSite(ctx, secID); err != nil || !has || cs.CurrentRoomID != bossRoom {
		t.Fatalf("cos site = %+v has=%v err=%v, want CoS Chat %s", cs, has, err, bossRoom)
	}
}

// TestWhoamiCurrentRoomMembers covers the whoami convenience view, old keys,
// same shape/order as room_members, the current-room default, and following an
// explicit room_enter.
func TestWhoamiCurrentRoomMembers(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()
	niuma, officeRoom := e.createNiuma(leader, "Niuma One")
	waitRoomMemberStatus(t, e, niuma, shared.AgentIdle)
	setRoomMemberStatus(t, e, secID, shared.AgentStopped)
	call := func(agentID, tool string, args any) (map[string]any, *shared.Error) {
		return e.callTool(agentID, tool, args)
	}

	whoamiMembers := func(agentID string) (map[string]any, []map[string]any) {
		t.Helper()
		out, serr := call(agentID, "whoami", map[string]any{})
		if serr != nil {
			t.Fatalf("whoami as %s: %v", agentID, serr)
		}
		if out["truncated"] == true {
			t.Fatalf("whoami as %s unexpectedly spilled: %v", agentID, out)
		}
		raw, err := json.Marshal(out["currentRoomMembers"])
		if err != nil {
			t.Fatalf("marshal currentRoomMembers: %v", err)
		}
		var members []map[string]any
		if err := json.Unmarshal(raw, &members); err != nil {
			t.Fatalf("decode currentRoomMembers: %v", err)
		}
		return out, members
	}

	// Leader: old keys remain, plus currentRoomMembers matching room_members.
	who, members := whoamiMembers(leader)
	for _, key := range []string{"agentId", "role", "displayName", "leaderId", "currentRoomId", "currentRoom", "homeRoomId", "roomId", "rooms", "runtime", "model", "status", "cosId"} {
		if _, ok := who[key]; !ok {
			t.Fatalf("whoami missing legacy key %q: %v", key, who)
		}
	}
	if who["agentId"] != leader || who["role"] != shared.RoleLeader || who["currentRoomId"] != leaderRoom || who["roomId"] != leaderRoom || who["cosId"] != secID {
		t.Fatalf("whoami identity/site = %v", who)
	}
	roomID, direct := callRoomMembers(t, call, leader, map[string]any{})
	if roomID != leaderRoom || !reflect.DeepEqual(members, direct) {
		t.Fatalf("whoami members = %v, want room_members current-room %v", members, direct)
	}
	assertRoomMemberOrder(t, members)
	if m := findRoleMember(t, members, shared.RoleBoss); m["status"] != nil {
		t.Fatalf("boss member gained status: %v", m)
	}
	if m := findAgentMember(t, members, secID); m["status"] != shared.AgentStopped || m["role"] != shared.RoleCoS {
		t.Fatalf("cos member = %v", m)
	}

	// Niuma: current room = office; members exclude boss/cos.
	whoN, membersN := whoamiMembers(niuma)
	if whoN["currentRoomId"] != officeRoom || whoN["leaderId"] != leader {
		t.Fatalf("niuma whoami = %v", whoN)
	}
	_, directN := callRoomMembers(t, call, niuma, map[string]any{})
	if !reflect.DeepEqual(membersN, directN) || len(membersN) != 2 {
		t.Fatalf("niuma whoami members = %v, want office members %v", membersN, directN)
	}
	findAgentMember(t, membersN, leader)
	findAgentMember(t, membersN, niuma)

	// CoS: fixed in CoS Chat (boss room), members = boss + cos.
	whoS, membersS := whoamiMembers(secID)
	if whoS["currentRoomId"] != bossRoom {
		t.Fatalf("cos whoami currentRoomId = %v, want %s", whoS["currentRoomId"], bossRoom)
	}
	if _, has := whoS["cosId"]; has {
		t.Fatalf("cos whoami exposed cosId: %v", whoS)
	}
	if len(membersS) != 2 {
		t.Fatalf("cos whoami members = %v", membersS)
	}
	findRoleMember(t, membersS, shared.RoleBoss)
	findAgentMember(t, membersS, secID)

	// currentRoomMembers follows an explicit room_enter: leader moves from its
	// leader room to its office and immediately sees the office roster there.
	if _, serr := call(leader, "room_enter", map[string]any{"roomId": officeRoom}); serr != nil {
		t.Fatalf("room_enter office: %v", serr)
	}
	whoAfter, membersAfter := whoamiMembers(leader)
	if whoAfter["currentRoomId"] != officeRoom || whoAfter["roomId"] != officeRoom || whoAfter["homeRoomId"] != leaderRoom {
		t.Fatalf("whoami after room_enter = %v", whoAfter)
	}
	_, directAfter := callRoomMembers(t, call, leader, map[string]any{})
	if !reflect.DeepEqual(membersAfter, directAfter) || len(membersAfter) != 2 {
		t.Fatalf("whoami members after room_enter = %v, want %v", membersAfter, directAfter)
	}
	findAgentMember(t, membersAfter, leader)
	findAgentMember(t, membersAfter, niuma)

	// whoami stays inline for a normal 3-member leader room because the member
	// view shares the dedicated 4KB member-view budget with room_members.
	if budget := toolInlineByteBudget("whoami"); budget != memberViewInlineBytes {
		t.Fatalf("whoami inline budget = %d, want %d", budget, memberViewInlineBytes)
	}
	if budget := toolInlineByteBudget("room_members"); budget != memberViewInlineBytes {
		t.Fatalf("room_members inline budget = %d, want %d", budget, memberViewInlineBytes)
	}
	if budget := toolInlineByteBudget("room_read"); budget != maxInlineBytes {
		t.Fatalf("room_read inline budget = %d, want default %d", budget, maxInlineBytes)
	}
}

// TestMemberViewSpillOver4KBBudget proves the dedicated 4KB inline budget is
// enforced: a room with enough members spills to the standard truncated
// envelope (with a 4KB hint) and the full member view is recoverable from the
// materialized output. Normal rooms stay inline (covered above).
func TestMemberViewSpillOver4KBBudget(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoom := env.createLeader("Leader Spill")
	_, _ = env.seedCoS()
	// Enough dangling legacy members to push the compact view past 4KB.
	for i := 0; i < 40; i++ {
		if err := env.store.AddRoomMember(ctx, shared.RoomMember{
			ID: id.New("mbr"), RoomID: leaderRoom, AgentID: fmt.Sprintf("ghost-%02d", i),
			Role: shared.RoleNiuma, DisplayName: fmt.Sprintf("Ghost %02d", i), JoinedAt: nowString(),
		}); err != nil {
			t.Fatalf("add ghost member %d: %v", i, err)
		}
	}
	const wantMembers = 43 // boss + leader + cos + 40 ghosts

	out, serr := env.callTool(leaderID, "room_members", map[string]any{})
	if serr != nil {
		t.Fatalf("room_members large room: %v", serr)
	}
	inv, ok := out.(map[string]any)
	if !ok || inv["truncated"] != true || inv["file"] != "output.txt" {
		t.Fatalf("room_members large room = %v, want truncated envelope", out)
	}
	if b, _ := inv["bytes"].(float64); b <= float64(memberViewInlineBytes) {
		t.Fatalf("room_members bytes = %v, want > %d", inv["bytes"], memberViewInlineBytes)
	}
	if hint, _ := inv["hint"].(string); !strings.Contains(hint, "4KB") {
		t.Fatalf("room_members spill hint = %q, want 4KB budget", hint)
	}
	full, serr := env.callToolFull(leaderID, "room_members", map[string]any{})
	if serr != nil {
		t.Fatalf("room_members large room full: %v", serr)
	}
	fullMap, ok := full.(map[string]any)
	if !ok || fullMap["roomId"] != leaderRoom {
		t.Fatalf("room_members full payload = %#v", full)
	}
	if members, _ := fullMap["members"].([]any); len(members) != wantMembers {
		t.Fatalf("room_members full members = %d, want %d", len(members), wantMembers)
	}

	wout, serr := env.callTool(leaderID, "whoami", map[string]any{})
	if serr != nil {
		t.Fatalf("whoami large room: %v", serr)
	}
	winv, ok := wout.(map[string]any)
	if !ok || winv["truncated"] != true || winv["file"] != "output.txt" {
		t.Fatalf("whoami large room = %v, want truncated envelope", wout)
	}
	wfull, serr := env.callToolFull(leaderID, "whoami", map[string]any{})
	if serr != nil {
		t.Fatalf("whoami large room full: %v", serr)
	}
	wm, ok := wfull.(map[string]any)
	if !ok || wm["agentId"] != leaderID || wm["roomId"] != leaderRoom {
		t.Fatalf("whoami full payload = %#v", wfull)
	}
	if cur, _ := wm["currentRoomMembers"].([]any); len(cur) != wantMembers {
		t.Fatalf("whoami full currentRoomMembers = %d, want %d", len(cur), wantMembers)
	}
}
