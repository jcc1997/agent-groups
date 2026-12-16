package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// TestSecretaryNodePlacementDefaultAndExplicit verifies the M7/M6.3 placement
// rule for the secretary: an omitted nodeId defaults to the tracked local node
// (the same default as a leader), an explicit nodeId is honored and stored on
// the agents row, and unknown/revoked nodes are rejected before anything is
// written (no half-created secretary/boss room).
func TestSecretaryNodePlacementDefaultAndExplicit(t *testing.T) {
	ctx := context.Background()

	// Default: local node wins when the form does not pin a nodeId.
	env := newNodeModeEnv(t)
	local := addTestNode(t, env, "local-node", fakeCaps, nil)
	other := addTestNode(t, env, "second-node", fakeCaps, nil)
	env.app.SetLocalNodeID(local.ID)
	res, err := env.app.CreateSecretary(ctx, CreateSecretaryInput{Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("CreateSecretary default node: %v", err)
	}
	if res.Agent.NodeID != local.ID {
		t.Fatalf("secretary default nodeId = %q, want local %q", res.Agent.NodeID, local.ID)
	}
	stored, found, gerr := env.store.GetAgent(ctx, "secretary")
	if gerr != nil || !found || stored.NodeID != local.ID {
		t.Fatalf("stored secretary nodeId = %q found=%v err=%v, want %q", stored.NodeID, found, gerr, local.ID)
	}

	// Explicit: another online node may be selected.
	env2 := newNodeModeEnv(t)
	local2 := addTestNode(t, env2, "local-node", fakeCaps, nil)
	other2 := addTestNode(t, env2, "second-node", fakeCaps, nil)
	env2.app.SetLocalNodeID(local2.ID)
	res2, err := env2.app.CreateSecretary(ctx, CreateSecretaryInput{Runtime: shared.RuntimeFake, NodeID: other2.ID})
	if err != nil {
		t.Fatalf("CreateSecretary explicit node: %v", err)
	}
	if res2.Agent.NodeID != other2.ID {
		t.Fatalf("secretary explicit nodeId = %q, want %q", res2.Agent.NodeID, other2.ID)
	}

	// Unknown node → NOT_FOUND, nothing written.
	env3 := newNodeModeEnv(t)
	addTestNode(t, env3, "local-node", fakeCaps, nil)
	if _, err := env3.app.CreateSecretary(ctx, CreateSecretaryInput{Runtime: shared.RuntimeFake, NodeID: "node_missing"}); err == nil {
		t.Fatalf("CreateSecretary on unknown node succeeded")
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
	if _, err := env4.app.CreateSecretary(ctx, CreateSecretaryInput{Runtime: shared.RuntimeFake, NodeID: revoked.ID}); err == nil {
		t.Fatalf("CreateSecretary on revoked node succeeded")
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
	if _, err := env5.app.CreateSecretary(ctx, CreateSecretaryInput{Runtime: shared.RuntimeFake}); err == nil {
		t.Fatalf("CreateSecretary without any node succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline {
		t.Fatalf("no-node error = %v, want NODE_OFFLINE", err)
	}
}

// TestBossSiteChangeDoesNotQueueBossDelivery is the regression guard for the
// B1 boss-backlog bug: when the boss (and the following secretary) returns to
// the boss room on meeting close, the boss room backlog must be delivered to the
// secretary only. "boss" is a site principal, not a deliverable agent: no
// deliveries row / runtime send may ever be created for it.
func TestBossSiteChangeDoesNotQueueBossDelivery(t *testing.T) {
	e := newSecEnv(t)
	res := e.mustCreateSecretary(CreateSecretaryInput{Model: "m", Provider: "p"})
	bossRoom := res.RoomID

	// Boss + secretary leave the boss room for a meeting.
	created, err := e.app.CreateMeetingDirect(e.ctx, shared.BossMemberID, MeetingCreateInput{Title: "Sync"})
	if err != nil {
		t.Fatalf("CreateMeetingDirect: %v", err)
	}
	meetingID, _ := created["meetingId"].(string)
	if meetingID == "" {
		t.Fatalf("meeting create response = %v", created)
	}

	// While they are away, two messages land in the boss room backlog:
	//   seq1 authored by the secretary → backlog for boss (author != boss)
	//   seq2 authored by the boss      → backlog for secretary (author != secretary)
	now := nowString()
	for _, m := range []shared.Message{
		{ID: "msg_sec_backlog", RoomID: bossRoom, Seq: 1, AuthorID: "secretary", AuthorKind: shared.AuthorSecretary,
			Text: "secretary note", Kind: shared.MessageText, Mentions: json.RawMessage("[]"), CreatedAt: now},
		{ID: "msg_boss_backlog", RoomID: bossRoom, Seq: 2, AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
			Text: "boss note", Kind: shared.MessageText, Mentions: json.RawMessage("[]"), CreatedAt: now},
	} {
		if ierr := e.store.InsertMessage(e.ctx, m); ierr != nil {
			t.Fatalf("insert backlog message %s: %v", m.ID, ierr)
		}
	}

	// Meeting close: boss + secretary return to the boss room. The secretary's
	// backlog (seq2) is delivered; the boss gets no delivery at all.
	if _, err := e.app.CloseMeeting(e.ctx, shared.BossMemberID, meetingID); err != nil {
		t.Fatalf("CloseMeeting: %v", err)
	}
	if got := e.siteRow(shared.BossMemberID); got != bossRoom {
		t.Fatalf("boss site after close = %s, want boss room %s", got, bossRoom)
	}
	if got := e.siteRow("secretary"); got != bossRoom {
		t.Fatalf("secretary site after close = %s, want boss room %s", got, bossRoom)
	}

	deadline := time.Now().Add(3 * time.Second)
	secDelivered := false
	for time.Now().Before(deadline) {
		var bossRows, secRows int
		_ = e.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE agent_id = ?`, shared.BossMemberID).Scan(&bossRows)
		_ = e.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE agent_id = ? AND room_id = ?`, "secretary", bossRoom).Scan(&secRows)
		if bossRows > 0 {
			t.Fatalf("boss site change queued %d delivery row(s) for principal boss", bossRows)
		}
		if secRows >= 1 {
			secDelivered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !secDelivered {
		t.Fatalf("secretary did not receive the boss-room backlog after meeting close")
	}
	// Give the dispatcher a moment to flush anything late; boss must stay clean.
	time.Sleep(80 * time.Millisecond)
	var bossRows int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE agent_id = ?`, shared.BossMemberID).Scan(&bossRows); err != nil {
		t.Fatalf("count boss deliveries: %v", err)
	}
	if bossRows != 0 {
		t.Fatalf("deliveries for principal boss = %d, want 0", bossRows)
	}
}
