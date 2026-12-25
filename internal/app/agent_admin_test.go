package app

import (
	"context"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// TestCoSNodePlacementDefaultAndExplicit verifies the M7/M6.3 placement
// rule for the cos: an omitted nodeId defaults to the tracked local node
// (the same default as a leader), an explicit nodeId is honored and stored on
// the agents row, and unknown/revoked nodes are rejected before anything is
// written (no half-created cos/boss room).
func TestCoSNodePlacementDefaultAndExplicit(t *testing.T) {
	ctx := context.Background()

	// Default: local node wins when the form does not pin a nodeId.
	env := newNodeModeEnv(t)
	local := addTestNode(t, env, "local-node", fakeCaps, nil)
	other := addTestNode(t, env, "second-node", fakeCaps, nil)
	env.app.SetLocalNodeID(local.ID)
	res, err := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("CreateCoS default node: %v", err)
	}
	if res.Agent.NodeID != local.ID {
		t.Fatalf("cos default nodeId = %q, want local %q", res.Agent.NodeID, local.ID)
	}
	stored, found, gerr := env.store.GetAgent(ctx, "cos")
	if gerr != nil || !found || stored.NodeID != local.ID {
		t.Fatalf("stored cos nodeId = %q found=%v err=%v, want %q", stored.NodeID, found, gerr, local.ID)
	}

	// Explicit: another online node may be selected.
	env2 := newNodeModeEnv(t)
	local2 := addTestNode(t, env2, "local-node", fakeCaps, nil)
	other2 := addTestNode(t, env2, "second-node", fakeCaps, nil)
	env2.app.SetLocalNodeID(local2.ID)
	res2, err := env2.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake, NodeID: other2.ID})
	if err != nil {
		t.Fatalf("CreateCoS explicit node: %v", err)
	}
	if res2.Agent.NodeID != other2.ID {
		t.Fatalf("cos explicit nodeId = %q, want %q", res2.Agent.NodeID, other2.ID)
	}

	// Unknown node → NOT_FOUND, nothing written.
	env3 := newNodeModeEnv(t)
	addTestNode(t, env3, "local-node", fakeCaps, nil)
	if _, err := env3.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake, NodeID: "node_missing"}); err == nil {
		t.Fatalf("CreateCoS on unknown node succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("unknown node error = %v, want NOT_FOUND", err)
	}
	if agents, _ := env3.store.ListAgents(ctx); len(agents) != 0 {
		t.Fatalf("rejected create left agents: %+v", agents)
	}
	if rooms, _ := env3.store.ListRooms(ctx); len(rooms) != 0 {
		t.Fatalf("rejected create left rooms: %+v", rooms)
	}

	// Revoked node → NODE_OFFLINE, nothing written.
	env4 := newNodeModeEnv(t)
	local4 := addTestNode(t, env4, "local-node", fakeCaps, nil)
	revoked := addTestNode(t, env4, "revoked-node", fakeCaps, nil)
	env4.app.SetLocalNodeID(local4.ID)
	if rerr := env4.app.RevokeNode(ctx, revoked.ID); rerr != nil {
		t.Fatalf("revoke node: %v", rerr)
	}
	if _, err := env4.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake, NodeID: revoked.ID}); err == nil {
		t.Fatalf("CreateCoS on revoked node succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline {
		t.Fatalf("revoked node error = %v, want NODE_OFFLINE", err)
	}
	if agents, _ := env4.store.ListAgents(ctx); len(agents) != 0 {
		t.Fatalf("rejected create on revoked node left agents: %+v", agents)
	}

	// Local node not tracked and no online node → NODE_OFFLINE on default.
	env5 := newNodeModeEnv(t)
	_ = local
	_ = other
	_ = other2
	if _, err := env5.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake}); err == nil {
		t.Fatalf("CreateCoS without any node succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline {
		t.Fatalf("no-node error = %v, want NODE_OFFLINE", err)
	}
}

// TestBossSiteChangeDoesNotQueueBossDelivery pins Boss having no site: boss
// moves (send/meeting) must never create an agent_sites row, a site.changed
// event, or any deliveries/runtime sends for principal "boss"; the CoS stays
// fixed in CoS Chat and receives Boss messages directly there.
func TestBossSiteChangeDoesNotQueueBossDelivery(t *testing.T) {
	e := newSecEnv(t)
	res := e.mustCreateCoS(CreateCoSInput{Model: "m", Provider: "p"})
	bossRoom := res.RoomID
	secID := "cos"

	leaderID, _, _ := e.createLeader("Leader A")
	created, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{
		Title: "Sync", ParticipantIDs: []string{leaderID},
	})
	if err != nil {
		t.Fatalf("CreateMeetingDirect: %v", err)
	}
	meetingID, _ := created["meetingId"].(string)
	if meetingID == "" {
		t.Fatalf("meeting create response = %v", created)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after meeting create: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after meeting create = %s, want CoS Chat %s", got, bossRoom)
	}

	// Boss speaks in CoS Chat: the CoS receives it directly; no boss delivery.
	if _, err := e.app.BossSendMessage(e.ctx, bossRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("boss note"),
	}); err != nil {
		t.Fatalf("boss send in boss room: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	secDelivered := false
	for time.Now().Before(deadline) {
		var bossRows, secRows int
		_ = e.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE agent_id = ?`, shared.BossMemberID).Scan(&bossRows)
		_ = e.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE agent_id = ? AND room_id = ?`, secID, bossRoom).Scan(&secRows)
		if bossRows > 0 {
			t.Fatalf("boss send queued %d delivery row(s) for principal boss", bossRows)
		}
		if secRows >= 1 {
			secDelivered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !secDelivered {
		t.Fatalf("cos did not receive the Boss message in CoS Chat")
	}

	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID); err != nil {
		t.Fatalf("CloseMeeting: %v", err)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after close: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after close = %s, want CoS Chat %s", got, bossRoom)
	}
	time.Sleep(80 * time.Millisecond)
	var bossRows int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE agent_id = ?`, shared.BossMemberID).Scan(&bossRows); err != nil {
		t.Fatalf("count boss deliveries: %v", err)
	}
	if bossRows != 0 {
		t.Fatalf("deliveries for principal boss = %d, want 0", bossRows)
	}
}
