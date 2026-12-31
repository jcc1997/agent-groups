package app

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func captureBrokerLogs(t *testing.T, env *appEnv) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	env.app.log = slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return buf
}

func snapshotOf(agentIDs ...string) []nodewire.AgentSnapshot {
	out := make([]nodewire.AgentSnapshot, 0, len(agentIDs))
	for _, id := range agentIDs {
		out = append(out, nodewire.AgentSnapshot{AgentID: id, ProcessState: nodewire.ProcessStateActive})
	}
	return out
}

// TestFilterSnapshotAgentsWarnsOncePerNodeAgent pins #83 V1: the same
// node+agent invalid entry WARNs only once across repeated snapshots (later
// occurrences log at DEBUG) and is always dropped (filtering unchanged).
func TestFilterSnapshotAgentsWarnsOncePerNodeAgent(t *testing.T) {
	env := newNodeModeEnv(t)
	node := addTestNode(t, env, "node-noise", `{"runtimes":[{"id":"fake"}]}`, nil)
	buf := captureBrokerLogs(t, env)

	snaps := snapshotOf("ag-ghost")
	for i := 0; i < 3; i++ {
		if kept := env.app.broker.filterSnapshotAgents(node.ID, snaps); len(kept) != 0 {
			t.Fatalf("filterSnapshotAgents kept %d invalid entries on pass %d, want 0", len(kept), i+1)
		}
	}
	logs := buf.String()
	if got := strings.Count(logs, "level=WARN"); got != 1 {
		t.Fatalf("invalid snapshot WARN count = %d, want 1 (later occurrences must be DEBUG):\n%s", got, logs)
	}
	if !strings.Contains(logs, "node snapshot entry ignored: agent not owned by node or unknown/archived") {
		t.Fatalf("first WARN message missing:\n%s", logs)
	}
	if !strings.Contains(logs, "agentId=ag-ghost") || !strings.Contains(logs, "nodeId="+node.ID) {
		t.Fatalf("WARN missing node/agent fields:\n%s", logs)
	}
	if got := strings.Count(logs, "level=DEBUG"); got < 2 {
		t.Fatalf("repeat invalid snapshots logged DEBUG count = %d, want >= 2:\n%s", got, logs)
	}
}

// The dedupe key is node+agent: different agents WARN once each, and the same
// agent on another node WARNs once for that node too.
func TestFilterSnapshotAgentsWarnsEachAgentAndNodeOnce(t *testing.T) {
	env := newNodeModeEnv(t)
	nodeA := addTestNode(t, env, "node-a", `{"runtimes":[{"id":"fake"}]}`, nil)
	nodeB := addTestNode(t, env, "node-b", `{"runtimes":[{"id":"fake"}]}`, nil)
	buf := captureBrokerLogs(t, env)

	snaps := snapshotOf("ag-ghost-1", "ag-ghost-2")
	if kept := env.app.broker.filterSnapshotAgents(nodeA.ID, snaps); len(kept) != 0 {
		t.Fatalf("nodeA kept %d invalid entries, want 0", len(kept))
	}
	if kept := env.app.broker.filterSnapshotAgents(nodeB.ID, snaps); len(kept) != 0 {
		t.Fatalf("nodeB kept %d invalid entries, want 0", len(kept))
	}
	logs := buf.String()
	if got := strings.Count(logs, "level=WARN"); got != 4 {
		t.Fatalf("WARN count = %d, want 4 (2 agents x 2 nodes):\n%s", got, logs)
	}
	for _, id := range []string{"ag-ghost-1", "ag-ghost-2"} {
		if got := strings.Count(logs, "agentId="+id); got != 2 {
			t.Fatalf("agentId=%s appears %d times, want 2 (once per node):\n%s", id, got, logs)
		}
	}
}

// Filtering behaviour is unchanged: valid entries survive (dedupe keeps the
// first occurrence), while archived / unknown / foreign entries are dropped.
func TestFilterSnapshotAgentsBehaviorUnchanged(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "node-keep", `{"runtimes":[{"id":"fake"}]}`, nil)

	validID, _ := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentNode(ctx, validID, node.ID, nowString()); err != nil {
		t.Fatalf("assign valid agent node: %v", err)
	}
	archivedID, _ := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentNode(ctx, archivedID, node.ID, nowString()); err != nil {
		t.Fatalf("assign archived agent node: %v", err)
	}
	if err := env.store.UpdateAgentStatus(ctx, archivedID, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive agent: %v", err)
	}

	snaps := []nodewire.AgentSnapshot{
		{AgentID: validID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-first"},
		{AgentID: validID, ProcessState: nodewire.ProcessStateSleeping, SessionID: "sess-dup"},
		{AgentID: archivedID, ProcessState: nodewire.ProcessStateActive},
		{AgentID: "ag-unknown", ProcessState: nodewire.ProcessStateActive},
		{AgentID: "   ", ProcessState: nodewire.ProcessStateActive},
	}
	kept := env.app.broker.filterSnapshotAgents(node.ID, snaps)
	if len(kept) != 1 {
		t.Fatalf("filterSnapshotAgents kept %d entries, want 1: %+v", len(kept), kept)
	}
	if kept[0].AgentID != validID || kept[0].SessionID != "sess-first" {
		t.Fatalf("kept entry = %+v, want the first occurrence of the valid agent", kept[0])
	}
}

// A definitively invalid verdict is cached for the short TTL: the periodic
// snapshot path does not re-query the DB, and the TTL expiry lets a
// re-assigned agent back in.
func TestFilterSnapshotAgentsCachesInvalidVerdictAndExpires(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	nodeOther := addTestNode(t, env, "node-other", `{"runtimes":[{"id":"fake"}]}`, nil)
	node := addTestNode(t, env, "node-cache", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.SetLocalNodeID(nodeOther.ID) // new agents are placed on the other node
	broker := env.app.broker
	broker.snapshotInvalidTTL = 20 * time.Millisecond

	// The agent exists but is placed on another node -> invalid verdict here.
	leaderID, _ := m64CreateLeader(t, env)
	snaps := snapshotOf(leaderID)
	if kept := broker.filterSnapshotAgents(node.ID, snaps); len(kept) != 0 {
		t.Fatalf("foreign agent was kept, want dropped")
	}
	// The DB now says the agent belongs to this node (a change the broker did
	// not observe). The cached verdict answers without a DB query, so the entry
	// is still dropped until the TTL expires.
	if err := env.store.UpdateAgentNode(ctx, leaderID, node.ID, nowString()); err != nil {
		t.Fatalf("UpdateAgentNode: %v", err)
	}
	if kept := broker.filterSnapshotAgents(node.ID, snaps); len(kept) != 0 {
		t.Fatalf("cache hit expected: entry kept right after the DB change: %+v", kept)
	}
	// After the TTL the verdict expires: the next snapshot re-queries the DB
	// and keeps the now-valid agent.
	time.Sleep(40 * time.Millisecond)
	if kept := broker.filterSnapshotAgents(node.ID, snaps); len(kept) != 1 || kept[0].AgentID != leaderID {
		t.Fatalf("after TTL expiry kept = %+v, want the re-assigned agent", kept)
	}
}

// A Hub-side assignment drops the cached invalid verdict immediately, so a
// fresh placement is never hidden by the cache (even with a long TTL).
func TestAssignedNodeInvalidatesSnapshotInvalidCache(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	nodeOther := addTestNode(t, env, "node-other-assign", `{"runtimes":[{"id":"fake"}]}`, nil)
	node := addTestNode(t, env, "node-assign", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.SetLocalNodeID(nodeOther.ID) // new agents are placed on the other node
	broker := env.app.broker
	broker.snapshotInvalidTTL = time.Hour // only explicit invalidation can clear it

	leaderID, _ := m64CreateLeader(t, env) // status=created, placed on nodeOther
	snaps := snapshotOf(leaderID)
	if kept := broker.filterSnapshotAgents(node.ID, snaps); len(kept) != 0 {
		t.Fatalf("foreign agent was kept, want dropped")
	}
	// Hub assigns the agent to this node through the normal config-update path.
	patch := json.RawMessage(`{"nodeId":"` + node.ID + `"}`)
	if _, err := env.app.UpdateAgentConfigBy(ctx, shared.BossMemberID, leaderID, patch); err != nil {
		t.Fatalf("UpdateAgentConfigBy(nodeId): %v", err)
	}
	if kept := broker.filterSnapshotAgents(node.ID, snaps); len(kept) != 1 || kept[0].AgentID != leaderID {
		t.Fatalf("after Hub assignment kept = %+v, want the assigned agent (cache must be invalidated)", kept)
	}
}
