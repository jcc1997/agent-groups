package node

import (
	"context"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapters/testutil"
)

// installFakeOpencode puts the fakeopencode server on PATH as `opencode` so the
// real opencode adapter (inside the node's runtime.Manager) spawns it.
func installFakeOpencode(t *testing.T) {
	t.Helper()
	fake := testutil.Build(t, "internal/runtime/adapters/opencode/testdata/fakeopencode")
	testutil.InstallFakeCLI(t, fake, "opencode")
}

// startOpencodeNodeAgent starts an opencode agent through the real
// runtime.Manager + the real opencode adapter, backed by the fakeopencode
// server binary (no vendor CLI / network needed).
func startOpencodeNodeAgent(t *testing.T, exec *Executor, agentID string) nodewire.Ack {
	t.Helper()
	installFakeOpencode(t)
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:        agentID,
			Runtime:        "opencode",
			PermissionMode: "workspace-write",
		},
		Token: "tok-" + agentID,
	}
	ack := dispatchAck(t, exec, startFrame("cmd_start_"+agentID, agentID, spec))
	return ack
}

// #149: hub.agent.compact on a node-mode opencode agent must reach the real
// adapter and ack ok quickly (the adapter waits for session.compaction.ended),
// not hang until the hub's 4m node ack timeout.
func TestExecutorCompactOpencodeNodeMode(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	const agentID = "ag-oc-compact"

	startAck := startOpencodeNodeAgent(t, exec, agentID)
	if startAck.ErrorCode != "" || startAck.Error != "" {
		t.Fatalf("start opencode agent = %+v, want ok", startAck)
	}
	if startAck.SessionID == "" {
		t.Fatalf("start ack has no sessionId: %+v", startAck)
	}

	started := time.Now()
	ack := dispatchAck(t, exec, compactFrame("cmd_compact_"+agentID, agentID))
	elapsed := time.Since(started)
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("compact ack = %+v, want ok (elapsed %s)", ack, elapsed)
	}
	if elapsed > 30*time.Second {
		t.Fatalf("compact ack took %s, want a fast ack", elapsed)
	}
	if ack.SessionID != startAck.SessionID {
		t.Fatalf("compact ack sessionId = %q, want preserved %q", ack.SessionID, startAck.SessionID)
	}
}

// #149 sleeping wake path: an idle-sleeping opencode agent is woken (session
// preserved) and compacted in one hub.agent.compact command, and the ack is ok.
func TestExecutorCompactOpencodeWakesSleepingAgent(t *testing.T) {
	exec, _, _ := newExecutorWithIdleTTL(t, "80")
	const agentID = "ag-oc-compact-sleep"

	startAck := startOpencodeNodeAgent(t, exec, agentID)
	if startAck.ErrorCode != "" || startAck.Error != "" {
		t.Fatalf("start opencode agent = %+v, want ok", startAck)
	}
	waitProcessState(t, exec, agentID, nodewire.ProcessStateSleeping, 20*time.Second)

	ack := dispatchAck(t, exec, compactFrame("cmd_compact_"+agentID, agentID))
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("compact sleeping opencode agent = %+v, want ok", ack)
	}
	if snap, _ := snapshotFor(exec, agentID); snap.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("processState after wake+compact = %q, want active", snap.ProcessState)
	}
}

// #149 root cause: the node's WebSocket read loop must hand hub.agent.compact
// to the Executor (it used to drop the frame silently, so the Hub waited 4m
// for an ack that never came). This drives the real Client.RunWS + Executor +
// runtime.Manager + opencode adapter end to end.
func TestRunWSCompactOpencodeReachesExecutor(t *testing.T) {
	installFakeOpencode(t)
	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = NewClient(hub.srv.URL).RunWS(ctx, Config{
			HubURL: hub.srv.URL, NodeID: "node-1", Name: "test-node", Token: "node-token",
		}, exec)
	}()
	hub.waitHello(t)

	const agentID = "ag-oc-ws-compact"
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID, Runtime: "opencode", PermissionMode: "workspace-write",
		},
		Token: "tok-" + agentID,
	}
	hub.send(t, startFrame("cmd_start_ws_oc", agentID, spec))
	startAck := hub.waitAck(t, "cmd_start_ws_oc")
	if startAck.ErrorCode != "" || startAck.Error != "" || startAck.SessionID == "" {
		t.Fatalf("start ack = %+v, want ok with sessionId", startAck)
	}

	hub.send(t, compactFrame("cmd_compact_ws_oc", agentID))
	ack := hub.waitAck(t, "cmd_compact_ws_oc")
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("compact ack = %+v, want ok", ack)
	}
	if ack.SessionID != startAck.SessionID {
		t.Fatalf("compact ack sessionId = %q, want preserved %q", ack.SessionID, startAck.SessionID)
	}
}
