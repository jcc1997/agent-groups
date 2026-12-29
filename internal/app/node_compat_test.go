package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodedist"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

// newNodeModeEnvVersion is newNodeModeEnv with a chosen hub build label (for
// compatibility tests; the default test env reports "test").
func newNodeModeEnvVersion(t *testing.T, hubVersion string) *appEnv {
	t.Helper()
	env := newAppEnvOpts(t, func(d *Deps) {
		d.Runtime = nil
		d.Version = hubVersion
	})
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled: nodeExecution=%v broker=%v", env.app.nodeExecution, env.app.broker)
	}
	return env
}

func requireAppError(t *testing.T, err error, code string) *shared.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %s, got nil", code)
	}
	e, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("error = %v (%T), want *shared.Error %s", err, err, code)
	}
	if e.Code != code {
		t.Fatalf("error = %s (%s), want %s", e.Code, e.Message, code)
	}
	if strings.TrimSpace(e.Hint) == "" {
		t.Fatalf("error %s must carry an actionable hint: %+v", e.Code, e)
	}
	return e
}

// writeTestDistFile creates one artifact file for compatibility/update tests.
func writeTestDistFile(dir, name, body string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755)
}

func joinCompatTestNode(t *testing.T, env *appEnv, name, versionLabel string) shared.Node {
	t.Helper()
	ctx := context.Background()
	raw, _, err := env.app.IssueNodeJoinToken(ctx)
	if err != nil {
		t.Fatalf("issue join token: %v", err)
	}
	joined, err := env.app.JoinNode(ctx, shared.NodeJoinInput{
		Token: raw, Name: name, Version: versionLabel, Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	})
	if err != nil {
		t.Fatalf("join node %s: %v", versionLabel, err)
	}
	return joined.Node
}

// TestNodeHelloCompatibilityProjection: `compatible`/`compatRange` are derived
// from the node's reported build (join, hello and API reads). Incompatible
// nodes MUST still be accepted on hello so they can be updated.
func TestNodeHelloCompatibilityProjection(t *testing.T) {
	env := newNodeModeEnvVersion(t, "v0.2.0-alpha.3")
	ctx := context.Background()
	rangeStr := version.CompatRangeString()

	old := joinCompatTestNode(t, env, "old-node", "v0.1.0")
	if old.Compatible || old.CompatRange != rangeStr {
		t.Fatalf("joined old node = compatible:%v range:%q, want false %q", old.Compatible, old.CompatRange, rangeStr)
	}
	// node.hello from an incompatible build still connects (no handshake
	// rejection); only ProtocolVersion gate + placement checks apply.
	hello := nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "v0.1.0", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	}
	connected, err := env.app.NodeConnected(ctx, old.ID, hello)
	if err != nil {
		t.Fatalf("incompatible node hello must still connect: %v", err)
	}
	if connected.Status != shared.NodeOnline {
		t.Fatalf("old node status = %q, want online", connected.Status)
	}
	if connected.Compatible {
		t.Fatal("old node v0.1.0 must project compatible=false")
	}
	if connected.CompatRange != rangeStr {
		t.Fatalf("old node compatRange = %q, want %q", connected.CompatRange, rangeStr)
	}

	mid := joinCompatTestNode(t, env, "mid-node", "v0.2.0-alpha.2")
	if !mid.Compatible {
		t.Fatal("v0.2.0-alpha.2 must be compatible (inside >=0.2.0 <0.3.0)")
	}
	// Same build as the hub is compatible by the same-binary rule.
	same := joinCompatTestNode(t, env, "hub-build-node", "v0.2.0-alpha.3")
	if !same.Compatible {
		t.Fatal("node on the hub's own build label must be compatible")
	}
	high := joinCompatTestNode(t, env, "too-new-node", "v0.3.0")
	if high.Compatible {
		t.Fatal("v0.3.0 must be incompatible (upper bound is exclusive)")
	}
	low := joinCompatTestNode(t, env, "rc-node", "v0.1.0-rc.6")
	if low.Compatible {
		t.Fatal("v0.1.0-rc.6 must be incompatible (below lower bound)")
	}

	// Reconnect with a compatible build flips the projection back.
	fixed, err := env.app.NodeConnected(ctx, old.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "v0.2.0-alpha.2", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	})
	if err != nil || !fixed.Compatible {
		t.Fatalf("after compatible hello: compatible=%v err=%v", fixed.Compatible, err)
	}

	// List/Get API projections carry the same fields.
	list, err := env.app.ListNodes(ctx)
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	byID := map[string]shared.Node{}
	for _, n := range list {
		byID[n.ID] = n
		if n.CompatRange != rangeStr {
			t.Fatalf("ListNodes node %s compatRange = %q", n.ID, n.CompatRange)
		}
	}
	if !byID[old.ID].Compatible || byID[high.ID].Compatible || byID[same.ID].Compatible == false {
		t.Fatalf("ListNodes compatibility mismatch: old=%v mid=%v high=%v same=%v",
			byID[old.ID].Compatible, byID[mid.ID].Compatible, byID[high.ID].Compatible, byID[same.ID].Compatible)
	}
	got, err := env.app.GetNode(ctx, high.ID)
	if err != nil || got.Compatible || got.CompatRange != rangeStr {
		t.Fatalf("GetNode(high) = compatible:%v range:%q err:%v", got.Compatible, got.CompatRange, err)
	}
}

// TestNodeVersionIncompatibleBlocksCreateAndStart: placing a new agent
// (leader/niuma) or starting an agent on an incompatible node is rejected with
// NODE_VERSION_INCOMPATIBLE + an update hint; restored compatibility lets the
// start proceed.
func TestNodeVersionIncompatibleBlocksCreateAndStart(t *testing.T) {
	env := newNodeModeEnvVersion(t, "v0.2.0-alpha.3")
	ctx := context.Background()

	old := addTestNodeWithVersion(t, env, "old-node", "v0.1.0", fakeCaps, nil)
	if old.Compatible {
		t.Fatal("v0.1.0 node must be incompatible with hub v0.2.0-alpha.3")
	}
	env.app.SetLocalNodeID(old.ID)

	// 1) Creation on an incompatible node (default placement) is rejected and
	// leaves no agent row behind.
	_, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "旧节点", Runtime: shared.RuntimeFake})
	e := requireAppError(t, err, shared.CodeNodeVersionIncompatible)
	if !strings.Contains(e.Message, "v0.1.0") || !strings.Contains(e.Message, ">=0.2.0 <0.3.0") {
		t.Fatalf("create error should name node build/range: %+v", e)
	}
	if !strings.Contains(e.Hint, "/update") {
		t.Fatalf("create error hint should point at node update: %q", e.Hint)
	}
	if all, lerr := env.store.ListAgents(ctx); lerr != nil || len(all) != 0 {
		t.Fatalf("rejected create persisted agents: %v err=%v", all, lerr)
	}

	// 2) A compatible node accepts creation.
	good := addTestNodeWithVersion(t, env, "good-node", "v0.2.0-alpha.2", fakeCaps, nil)
	env.app.SetLocalNodeID(good.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "新节点", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create leader on compatible node: %v", err)
	}
	if leader.Agent.NodeID != good.ID {
		t.Fatalf("leader nodeId = %q, want %q", leader.Agent.NodeID, good.ID)
	}

	// 3) An explicit incompatible placement is rejected at creation too
	// (worker/niuma path, same resolveNodeForCreate check).
	_, err = env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Name: "旧节点 niuma", Runtime: shared.RuntimeFake, Prompt: "x", NodeID: old.ID,
	}, shared.BossMemberID)
	requireAppError(t, err, shared.CodeNodeVersionIncompatible)

	// 4) The good node reconnects reporting an old incompatible build: start is
	// rejected before any hub.agent.start frame is sent and the agent stays
	// created.
	if _, err := env.app.NodeConnected(ctx, good.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "v0.1.0", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	}); err != nil {
		t.Fatalf("hello downgrade: %v", err)
	}
	conn, _ := env.app.nodeConns[good.ID].(*fakeNodeConn)
	_, err = env.app.StartAgent(ctx, leader.Agent.ID)
	e = requireAppError(t, err, shared.CodeNodeVersionIncompatible)
	if !strings.Contains(e.Hint, "/update") {
		t.Fatalf("start error hint should point at node update: %q", e.Hint)
	}
	if frames := conn.framesOfType(nodewire.TypeAgentStart); len(frames) != 0 {
		t.Fatalf("incompatible start sent %d hub.agent.start frames, want 0", len(frames))
	}
	stored, found, err := env.store.GetAgent(ctx, leader.Agent.ID)
	if err != nil || !found || stored.Status != shared.AgentCreated {
		t.Fatalf("agent after rejected start = %+v found=%v err=%v", stored, found, err)
	}

	// 5) Once the node reports a compatible build again, start succeeds.
	if n, err := env.app.NodeConnected(ctx, good.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "v0.2.0-alpha.2", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	}); err != nil || !n.Compatible {
		t.Fatalf("restore compatible hello: compatible=%v err=%v", n.Compatible, err)
	}
	if _, err := env.app.StartAgent(ctx, leader.Agent.ID); err != nil {
		t.Fatalf("start after compatibility restored: %v", err)
	}
	if frames := conn.framesOfType(nodewire.TypeAgentStart); len(frames) != 1 {
		t.Fatalf("hub.agent.start frames after restore = %d, want 1", len(frames))
	}
}

// TestNodeUpdateAvailabilityProjection: nodes API reports updateAvailable /
// latestVersion from <dataDir>/node-dist without requiring one.
func TestNodeUpdateAvailabilityProjection(t *testing.T) {
	env := newNodeModeEnvVersion(t, "v0.2.0-alpha.3")
	ctx := context.Background()
	node := addTestNodeWithVersion(t, env, "node", "v0.2.0-alpha.2", fakeCaps, nil)
	got, err := env.app.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if got.UpdateAvailable || got.LatestVersion != "" {
		t.Fatalf("no node-dist published yet: updateAvailable=%v latest=%q", got.UpdateAvailable, got.LatestVersion)
	}
	// Publish a newer compatible build for linux-amd64.
	distDir := env.app.dataDir + "/node-dist/v0.2.0-alpha.3"
	if err := writeTestDistFile(distDir, "agent-groups-linux-amd64", "new-node-binary"); err != nil {
		t.Fatalf("write dist: %v", err)
	}
	if _, err := nodedist.WriteManifest(distDir, "v0.2.0-alpha.3"); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	got, err = env.app.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode after dist: %v", err)
	}
	if !got.UpdateAvailable || got.LatestVersion != "v0.2.0-alpha.3" {
		t.Fatalf("after publishing: updateAvailable=%v latest=%q, want true v0.2.0-alpha.3", got.UpdateAvailable, got.LatestVersion)
	}
	list, err := env.app.ListNodes(ctx)
	if err != nil || len(list) != 1 || !list[0].UpdateAvailable || list[0].LatestVersion != "v0.2.0-alpha.3" {
		t.Fatalf("ListNodes update projection = %+v err=%v", list, err)
	}
}
