package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

func newExecutorWithIdleTTL(t *testing.T, ttlMS string) (*Executor, string, string) {
	t.Helper()
	t.Setenv("AG_NODE_IDLE_TTL_MS", ttlMS)
	t.Setenv("AG_DSH_HOST_HOME", t.TempDir())
	t.Setenv("DSH_HOME", t.TempDir())
	dataDir := t.TempDir()
	root := t.TempDir()
	exec, err := NewExecutor(dataDir, root, "test-version", testLogger())
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}
	t.Cleanup(func() { _ = exec.Close() })
	return exec, dataDir, root
}

func snapshotFor(exec *Executor, agentID string) (nodewire.AgentSnapshot, bool) {
	for _, snap := range exec.Snapshot() {
		if snap.AgentID == agentID {
			return snap, true
		}
	}
	return nodewire.AgentSnapshot{}, false
}

func waitProcessState(t *testing.T, exec *Executor, agentID, want string, timeout time.Duration) nodewire.AgentSnapshot {
	t.Helper()
	var got nodewire.AgentSnapshot
	waitFor(t, timeout, "agent "+agentID+" processState="+want, func() bool {
		snap, ok := snapshotFor(exec, agentID)
		if ok && snap.ProcessState == want {
			got = snap
			return true
		}
		return false
	})
	return got
}

func readPersistedState(t *testing.T, dataDir, agentID string) (persistedAgentState, os.FileInfo) {
	t.Helper()
	path := filepath.Join(dataDir, "agents", agentID, "state.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read state.json: %v", err)
	}
	var p persistedAgentState
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decode state.json: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state.json: %v", err)
	}
	return p, info
}

// waitPersistedState polls state.json until pred holds. The in-memory state (and
// any snapshot frame) is published just before the atomic state.json rename, so
// tests that observe "sleeping" via Snapshot() should wait for the file too.
func waitPersistedState(t *testing.T, dataDir, agentID string, timeout time.Duration, what string, pred func(persistedAgentState) bool) persistedAgentState {
	t.Helper()
	var got persistedAgentState
	waitFor(t, timeout, what, func() bool {
		raw, err := os.ReadFile(filepath.Join(dataDir, "agents", agentID, "state.json"))
		if err != nil {
			return false
		}
		var p persistedAgentState
		if json.Unmarshal(raw, &p) != nil {
			return false
		}
		if pred(p) {
			got = p
			return true
		}
		return false
	})
	return got
}

func turnActiveForTest(exec *Executor, agentID string) bool {
	exec.mu.Lock()
	defer exec.mu.Unlock()
	if st := exec.agents[agentID]; st != nil {
		return st.turnActive
	}
	return false
}

func TestIdleTTLFromEnv(t *testing.T) {
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"", defaultIdleTTL},
		{"abc", defaultIdleTTL},
		{"-1", defaultIdleTTL},
		{"0", 0},
		{"50", 50 * time.Millisecond},
		{"600000", 10 * time.Minute},
	}
	for _, tc := range cases {
		t.Setenv("AG_NODE_IDLE_TTL_MS", tc.raw)
		if got := idleTTLFromEnv(); got != tc.want {
			t.Fatalf("idleTTLFromEnv(%q) = %s, want %s", tc.raw, got, tc.want)
		}
	}
}

// TestExecutorIdleSleepWakeSameSession covers the M6.4 F5 Node path end to end
// with the real runtime.Manager fake runtime: idle TTL -> sleeping (process
// stopped, session kept, state.json 0600) -> deliver auto-wakes the same
// session and replies -> idle TTL arms again.
func TestExecutorIdleSleepWakeSameSession(t *testing.T) {
	exec, dataDir, _ := newExecutorWithIdleTTL(t, "120")
	mcp := newMCPStub(t)
	events := collectExecutorEvents(exec)

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "sleeper",
			Runtime: "fake",
			MCPURL:  mcp.server.URL,
		},
		Token: "sleeper-secret-token",
	}
	ack := dispatchAck(t, exec, startFrame("cmd_start_sleeper", "sleeper", spec))
	if ack.ErrorCode != "" || ack.ProcessState != nodewire.ProcessStateActive || ack.SessionID != "fake-sleeper" {
		t.Fatalf("start ack = %+v", ack)
	}

	// TTL expires: runtime process is stopped, session + spec stay available.
	snap := waitProcessState(t, exec, "sleeper", nodewire.ProcessStateSleeping, 8*time.Second)
	if snap.SessionID != "fake-sleeper" {
		t.Fatalf("sleeping snapshot = %+v, want sessionId fake-sleeper", snap)
	}
	if state, err := exec.backend.State("sleeper"); err != nil || state != runtime.StateStopped {
		t.Fatalf("runtime state after idle sleep = %q (err=%v), want stopped", state, err)
	}
	if got := exec.backend.SessionID("sleeper"); got != "fake-sleeper" {
		t.Fatalf("manager session after idle sleep = %q, want fake-sleeper", got)
	}

	// state.json: 0600, session/state/lastAppliedSeq only, never the token.
	waitPersistedState(t, dataDir, "sleeper", 5*time.Second, "state.json sleeping", func(p persistedAgentState) bool {
		return p.ProcessState == nodewire.ProcessStateSleeping
	})
	p, info := readPersistedState(t, dataDir, "sleeper")
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %o, want 600", info.Mode().Perm())
	}
	if p.Version != stateFileVersion || p.AgentID != "sleeper" || p.SessionID != "fake-sleeper" ||
		p.ProcessState != nodewire.ProcessStateSleeping || p.LastAppliedSeq != 0 {
		t.Fatalf("state.json = %+v", p)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "agents", "sleeper", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sleeper-secret-token") {
		t.Fatalf("state.json leaked the agent token: %s", raw)
	}

	// A delivery auto-wakes the agent with the same session and replies.
	dack := dispatchAck(t, exec, deliverFrame("dlv_wake_1", "sleeper", "wake up", "followup", 0))
	if dack.ErrorCode != "" {
		t.Fatalf("wake deliver ack error: %+v", dack)
	}
	if dack.AppliedMode != "followup" || dack.SessionID != "fake-sleeper" || dack.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("wake deliver ack = %+v", dack)
	}
	waitFor(t, 5*time.Second, "fake reply after wake", func() bool {
		says := mcp.says()
		return len(says) == 1 && says[0] == "收到: wake up"
	})
	snap = waitProcessState(t, exec, "sleeper", nodewire.ProcessStateActive, 5*time.Second)
	if snap.SessionID != "fake-sleeper" {
		t.Fatalf("active snapshot after wake = %+v", snap)
	}
	waitFor(t, 5*time.Second, "turn.finished event", func() bool {
		return events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }) == 1
	})
	// state.json reflects the wake.
	p, _ = readPersistedState(t, dataDir, "sleeper")
	if p.ProcessState != nodewire.ProcessStateActive || p.SessionID != "fake-sleeper" {
		t.Fatalf("state.json after wake = %+v", p)
	}

	// After the turn the idle timer arms again -> sleeping again with the same session.
	snap = waitProcessState(t, exec, "sleeper", nodewire.ProcessStateSleeping, 8*time.Second)
	if snap.SessionID != "fake-sleeper" {
		t.Fatalf("second sleeping snapshot = %+v", snap)
	}
	waitPersistedState(t, dataDir, "sleeper", 5*time.Second, "state.json sleeping after second sleep", func(p persistedAgentState) bool {
		return p.ProcessState == nodewire.ProcessStateSleeping && p.SessionID == "fake-sleeper"
	})
	p, _ = readPersistedState(t, dataDir, "sleeper")
	if p.ProcessState != nodewire.ProcessStateSleeping || p.SessionID != "fake-sleeper" {
		t.Fatalf("state.json after second sleep = %+v", p)
	}
}

// TestExecutorExplicitStopNeverAutoWakes: an explicit hub.agent.stop marks the
// agent stopped; a later deliver is rejected with AGENT_NOT_RUNNING and never
// wakes it. hub.agent.start reactivates.
func TestExecutorExplicitStopNeverAutoWakes(t *testing.T) {
	exec, dataDir, _ := newExecutorWithIdleTTL(t, "80")
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "stopper",
			Runtime: "fake",
		},
	}
	if ack := dispatchAck(t, exec, startFrame("cmd_start_stopper", "stopper", spec)); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}

	stopAck := dispatchAck(t, exec, stopFrame("cmd_stop_stopper", "stopper"))
	if stopAck.ErrorCode != "" || stopAck.ProcessState != nodewire.ProcessStateStopped || stopAck.SessionID != "fake-stopper" {
		t.Fatalf("stop ack = %+v", stopAck)
	}
	waitProcessState(t, exec, "stopper", nodewire.ProcessStateStopped, 5*time.Second)

	dack := dispatchAck(t, exec, deliverFrame("dlv_stopped_1", "stopper", "hello?", "followup", 0))
	if dack.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("deliver to explicitly stopped agent ErrorCode = %q, want %q", dack.ErrorCode, shared.CodeAgentNotRunning)
	}

	// Stay stopped well past the idle TTL: no sleep flip, no automatic wake.
	time.Sleep(250 * time.Millisecond)
	snap, ok := snapshotFor(exec, "stopper")
	if !ok || snap.ProcessState != nodewire.ProcessStateStopped || snap.SessionID != "fake-stopper" {
		t.Fatalf("snapshot after rejected deliver = %+v (ok=%v)", snap, ok)
	}
	p, _ := readPersistedState(t, dataDir, "stopper")
	if p.ProcessState != nodewire.ProcessStateStopped || p.SessionID != "fake-stopper" {
		t.Fatalf("state.json after explicit stop = %+v", p)
	}

	// hub.agent.start always reactivates a stopped agent.
	again := dispatchAck(t, exec, startFrame("cmd_start_stopper_2", "stopper", spec))
	if again.ErrorCode != "" || again.ProcessState != nodewire.ProcessStateActive || again.SessionID != "fake-stopper" {
		t.Fatalf("restart ack = %+v", again)
	}
	okAck := dispatchAck(t, exec, deliverFrame("dlv_stopped_2", "stopper", "now awake", "followup", 0))
	if okAck.ErrorCode != "" || okAck.AppliedMode != "followup" {
		t.Fatalf("deliver after explicit restart = %+v", okAck)
	}

	// Sleeping -> explicit stop -> stopped; deliver still does not wake.
	waitProcessState(t, exec, "stopper", nodewire.ProcessStateSleeping, 8*time.Second)
	stopAck = dispatchAck(t, exec, stopFrame("cmd_stop_stopper_3", "stopper"))
	if stopAck.ErrorCode != "" || stopAck.ProcessState != nodewire.ProcessStateStopped {
		t.Fatalf("stop-from-sleep ack = %+v", stopAck)
	}
	dack = dispatchAck(t, exec, deliverFrame("dlv_stopped_3", "stopper", "still stopped?", "followup", 0))
	if dack.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("deliver after sleep->stop ErrorCode = %q, want %q", dack.ErrorCode, shared.CodeAgentNotRunning)
	}
}

// TestExecutorIdleTimerRespectsTurnAndQueue: a running turn keeps the agent
// active beyond the TTL; an in-flight/queued delivery also prevents sleep; the
// timer only fires once the queue is drained and the turn has finished.
func TestExecutorIdleTimerRespectsTurnAndQueue(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "150")
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	// --- turnActive gate (events) ---
	if ack := dispatchAck(t, exec, startFrame("cmd_turn", "turn-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "turn-agent",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: "turn-agent"}
	waitFor(t, 5*time.Second, "turnActive=true", func() bool { return turnActiveForTest(exec, "turn-agent") })
	time.Sleep(350 * time.Millisecond) // > 2x TTL while a turn is active
	if snap, _ := snapshotFor(exec, "turn-agent"); snap.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("agent slept during an active turn: %+v", snap)
	}
	if stops := stub.stopCount(); stops != 0 {
		t.Fatalf("Stop called %d times during an active turn, want 0", stops)
	}
	stub.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: "turn-agent"}
	waitProcessState(t, exec, "turn-agent", nodewire.ProcessStateSleeping, 5*time.Second)
	if stops := stub.stopCount(); stops != 1 {
		t.Fatalf("Stop calls after turn finished = %d, want 1", stops)
	}

	// --- in-flight + queued deliveries prevent sleep ---
	stub2 := newStubBackend()
	entered := make(chan string, 2)
	release := make(chan struct{})
	stub2.sendHook = func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		entered <- text
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		stub2.recordSend(agentID, text, mode, requestID)
		return mode, nil
	}
	exec2 := newExecutor(stub2, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	if ack := dispatchAck(t, exec2, startFrame("cmd_inflight", "inflight-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "inflight-agent",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	ack1 := make(chan nodewire.Ack, 1)
	ack2 := make(chan nodewire.Ack, 1)
	exec2.Dispatch(deliverFrame("dlv_inf_1", "inflight-agent", "first", "followup", 0), replyTo(ack1))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first delivery never started")
	}
	exec2.Dispatch(deliverFrame("dlv_inf_2", "inflight-agent", "second", "followup", 0), replyTo(ack2))
	time.Sleep(350 * time.Millisecond) // > 2x TTL with one in-flight and one queued delivery
	if snap, _ := snapshotFor(exec2, "inflight-agent"); snap.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("agent slept with deliveries in flight/queued: %+v", snap)
	}
	if stops := stub2.stopCount(); stops != 0 {
		t.Fatalf("Stop called %d times with deliveries pending, want 0", stops)
	}
	close(release)
	if a1 := waitAckCh(t, ack1, "inflight ack 1"); a1.ErrorCode != "" {
		t.Fatalf("ack 1 = %+v", a1)
	}
	if a2 := waitAckCh(t, ack2, "inflight ack 2"); a2.ErrorCode != "" {
		t.Fatalf("ack 2 = %+v", a2)
	}
	waitProcessState(t, exec2, "inflight-agent", nodewire.ProcessStateSleeping, 5*time.Second)
}

// TestExecutorWakeFailureStaysSleeping: a failed wake keeps the agent sleeping
// with a clear ack error; a later delivery can retry the wake.
func TestExecutorWakeFailureStaysSleeping(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "60")
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	if ack := dispatchAck(t, exec, startFrame("cmd_wakefail", "wakefail-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "wakefail-agent",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	waitProcessState(t, exec, "wakefail-agent", nodewire.ProcessStateSleeping, 5*time.Second)

	stub.spawnHook = func(ctx context.Context, spec runtime.AgentSpec) error {
		return &runtime.Error{Code: runtime.CodeSpawnFailed, Message: "wake boom", Retryable: true}
	}
	dack := dispatchAck(t, exec, deliverFrame("dlv_wakefail_1", "wakefail-agent", "try wake", "followup", 0))
	if dack.ErrorCode != runtime.CodeSpawnFailed {
		t.Fatalf("failed wake ErrorCode = %q, want %q (ack=%+v)", dack.ErrorCode, runtime.CodeSpawnFailed, dack)
	}
	if snap, _ := snapshotFor(exec, "wakefail-agent"); snap.ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("state after failed wake = %+v, want sleeping", snap)
	}
	if stub.recordSendCount() != 0 {
		t.Fatalf("failed wake still called SendWithRequestID (%d sends)", stub.recordSendCount())
	}

	// Retry with a working Spawn: wake succeeds and the delivery is applied.
	stub.spawnHook = nil
	dack = dispatchAck(t, exec, deliverFrame("dlv_wakefail_2", "wakefail-agent", "try again", "followup", 0))
	if dack.ErrorCode != "" || dack.AppliedMode != "followup" || dack.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("retry wake ack = %+v", dack)
	}
	if texts := stub.sentTexts(); len(texts) != 1 || texts[0] != "try again" {
		t.Fatalf("sent texts after retry = %v", texts)
	}
}

// TestExecutorStatePersistenceAcrossRestart: state.json survives a Node
// restart; the loaded entry reports processState=stopped + persisted session
// (no in-memory spec), deliver is rejected, and hub.agent.start resumes with
// the persisted session even when the wire spec has no sessionId.
func TestExecutorStatePersistenceAcrossRestart(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0") // disable idle sleep for the first executor
	dataDir := t.TempDir()
	root := t.TempDir()

	stub1 := newStubBackend()
	exec1 := newExecutor(stub1, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec1.Close() })
	ack := dispatchAck(t, exec1, startFrame("cmd_persist_1", "persist-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "persist-agent",
			Runtime: "fake",
		},
	}))
	if ack.ErrorCode != "" || ack.ProcessState != nodewire.ProcessStateActive || ack.SessionID != "sess-persist-agent" {
		t.Fatalf("start ack = %+v", ack)
	}
	p, info := readPersistedState(t, dataDir, "persist-agent")
	if info.Mode().Perm() != 0o600 || p.SessionID != "sess-persist-agent" || p.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("state.json before restart = %+v (mode %o)", p, info.Mode().Perm())
	}
	if err := exec1.Close(); err != nil {
		t.Fatalf("close first executor: %v", err)
	}

	// "Restart": a fresh Executor over the same node data directory.
	stub2 := newStubBackend()
	var resumedSession string
	stub2.spawnHook = func(ctx context.Context, spec runtime.AgentSpec) error {
		resumedSession = spec.SessionID
		return nil
	}
	exec2 := newExecutor(stub2, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	// A detached state.json entry (never started in this Node run) is no longer
	// reported in snapshots/digests until hub.agent.start revives it.
	if snaps := exec2.Snapshot(); len(snaps) != 0 {
		t.Fatalf("snapshot after Node restart = %+v, want no detached entries", snaps)
	}
	if digest := exec2.HealthDigest(); len(digest) != 0 {
		t.Fatalf("health digest after Node restart = %+v, want no detached entries", digest)
	}

	// No cached spec after restart: deliver never wakes, it reports NOT_RUNNING.
	dack := dispatchAck(t, exec2, deliverFrame("dlv_after_restart", "persist-agent", "hi", "followup", 0))
	if dack.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("deliver after restart ErrorCode = %q, want %q", dack.ErrorCode, shared.CodeAgentNotRunning)
	}
	if stub2.recordSendCount() != 0 {
		t.Fatalf("deliver after restart called SendWithRequestID (%d)", stub2.recordSendCount())
	}

	// On restart the hub's sessionId (its agents.session_id is the single source
	// of truth) is carried in the start spec; the node no longer invents a
	// session id from its cache when the hub sends an empty one.
	sack := dispatchAck(t, exec2, startFrame("cmd_persist_2", "persist-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:   "persist-agent",
			Runtime:   "fake",
			SessionID: "sess-persist-agent",
		},
	}))
	if sack.ErrorCode != "" || sack.ProcessState != nodewire.ProcessStateActive || sack.SessionID != "sess-persist-agent" {
		t.Fatalf("start after restart ack = %+v", sack)
	}
	if resumedSession != "sess-persist-agent" {
		t.Fatalf("Spawn after restart got SessionID %q, want sess-persist-agent", resumedSession)
	}
	if snap, ok := snapshotFor(exec2, "persist-agent"); !ok ||
		snap.ProcessState != nodewire.ProcessStateActive || snap.SessionID != "sess-persist-agent" {
		t.Fatalf("snapshot after restart start = %+v (ok=%v)", snap, ok)
	}
	dack2 := dispatchAck(t, exec2, deliverFrame("dlv_after_restart_2", "persist-agent", "hello again", "followup", 0))
	if dack2.ErrorCode != "" || dack2.AppliedMode != "followup" || dack2.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("deliver after resumed start = %+v", dack2)
	}
}

// TestExecutorSnapshotSignalOnLifecycle verifies the coalescing snapshot signal
// fires on start, idle sleep, wake and explicit stop, and Snapshot() reflects
// the latest state at each point.
func TestExecutorSnapshotSignalOnLifecycle(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "120")
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	expectSignal := func(what string) {
		t.Helper()
		select {
		case <-exec.SnapshotSignal():
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for snapshot signal: %s", what)
		}
	}
	stateOf := func() string {
		snap, _ := snapshotFor(exec, "sig-agent")
		return snap.ProcessState
	}

	if ack := dispatchAck(t, exec, startFrame("cmd_sig_start", "sig-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "sig-agent",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	expectSignal("start")
	if got := stateOf(); got != nodewire.ProcessStateActive {
		t.Fatalf("state after start signal = %q, want active", got)
	}

	waitProcessState(t, exec, "sig-agent", nodewire.ProcessStateSleeping, 5*time.Second)
	expectSignal("idle sleep")
	if got := stateOf(); got != nodewire.ProcessStateSleeping {
		t.Fatalf("state after sleep signal = %q, want sleeping", got)
	}

	dack := dispatchAck(t, exec, deliverFrame("dlv_sig_wake", "sig-agent", "wake", "followup", 0))
	if dack.ErrorCode != "" || dack.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("wake deliver ack = %+v", dack)
	}
	expectSignal("wake")
	if got := stateOf(); got != nodewire.ProcessStateActive {
		t.Fatalf("state after wake signal = %q, want active", got)
	}

	stopAck := dispatchAck(t, exec, stopFrame("cmd_sig_stop", "sig-agent"))
	if stopAck.ErrorCode != "" || stopAck.ProcessState != nodewire.ProcessStateStopped {
		t.Fatalf("stop ack = %+v", stopAck)
	}
	expectSignal("explicit stop")
	if got := stateOf(); got != nodewire.ProcessStateStopped {
		t.Fatalf("state after stop signal = %q, want stopped", got)
	}
}

// TestExecutorStopAllStopsEveryAgent: StopAll (hub.node.revoked path) stops all
// known agents, persists processState=stopped, signals a full snapshot and
// rejects later delivers without waking.
func TestExecutorStopAllStopsEveryAgent(t *testing.T) {
	exec, dataDir, _ := newExecutorWithIdleTTL(t, "0")
	agents := []string{"stopall-one", "stopall-two"}
	for _, id := range agents {
		if ack := dispatchAck(t, exec, startFrame("cmd_start_"+id, id, nodewire.AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: id,
				Runtime: "fake",
			},
		})); ack.ErrorCode != "" {
			t.Fatalf("start %s failed: %+v", id, ack)
		}
	}

	exec.StopAll(context.Background())

	for _, id := range agents {
		snap, ok := snapshotFor(exec, id)
		if !ok || snap.ProcessState != nodewire.ProcessStateStopped || snap.SessionID != "fake-"+id {
			t.Fatalf("snapshot %s after StopAll = %+v (ok=%v)", id, snap, ok)
		}
		p, _ := readPersistedState(t, dataDir, id)
		if p.ProcessState != nodewire.ProcessStateStopped || p.SessionID != "fake-"+id {
			t.Fatalf("state.json %s after StopAll = %+v", id, p)
		}
		if st, err := exec.backend.State(id); err != nil || st != runtime.StateStopped {
			t.Fatalf("runtime state %s after StopAll = %q (err=%v)", id, st, err)
		}
		if ack := dispatchAck(t, exec, deliverFrame("dlv_"+id, id, "hi", "followup", 0)); ack.ErrorCode != shared.CodeAgentNotRunning {
			t.Fatalf("deliver %s after StopAll ErrorCode = %q, want %q", id, ack.ErrorCode, shared.CodeAgentNotRunning)
		}
	}
	select {
	case <-exec.SnapshotSignal():
	case <-time.After(3 * time.Second):
		t.Fatal("no snapshot signal after StopAll")
	}
}

// waitLatestSnapshot waits until the newest node.agent.snapshot frame recorded
// by the fake hub satisfies pred. Snapshots are full views, so the newest frame
// is the authoritative state.
func waitLatestSnapshot(t *testing.T, hub *fakeHub, timeout time.Duration, what string, pred func(nodewire.Snapshot) bool) nodewire.Snapshot {
	t.Helper()
	var got nodewire.Snapshot
	waitFor(t, timeout, what, func() bool {
		snap, ok := hub.latestSnapshot()
		if ok && pred(snap) {
			got = snap
			return true
		}
		return false
	})
	return got
}

func snapshotHas(snap nodewire.Snapshot, agentID, processState string) bool {
	for _, a := range snap.Agents {
		if a.AgentID == agentID {
			return a.ProcessState == processState
		}
	}
	return false
}

// TestRunWSSnapshotFramesAndHello covers the M6.4 wire side: hello carries the
// persisted snapshot (stopped entry loaded from state.json), and
// node.agent.snapshot frames report start -> idle sleep -> wake -> stop.
func TestRunWSSnapshotFramesAndHello(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "300")
	t.Setenv("AG_DSH_HOST_HOME", t.TempDir())
	t.Setenv("DSH_HOME", t.TempDir())
	dataDir := t.TempDir()

	// Simulate a previous Node run that persisted ghost-agent's session.
	ghostDir := filepath.Join(dataDir, "agents", "ghost-agent")
	if err := os.MkdirAll(ghostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ghostState := persistedAgentState{
		Version: stateFileVersion, AgentID: "ghost-agent",
		SessionID: "ghost-session-1", ProcessState: nodewire.ProcessStateSleeping, LastAppliedSeq: 0,
	}
	ghostRaw, _ := json.Marshal(ghostState)
	if err := os.WriteFile(filepath.Join(ghostDir, "state.json"), ghostRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	exec, err := NewExecutor(dataDir, t.TempDir(), "test-version", testLogger())
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}
	t.Cleanup(func() { _ = exec.Close() })

	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()

	hello := hub.waitHello(t)
	if hello.Protocol != nodewire.ProtocolVersion {
		t.Fatalf("hello.Protocol = %d, want %d", hello.Protocol, nodewire.ProtocolVersion)
	}
	// A state.json entry never started in this Node run is not reported (V2):
	// the persisted ghost-agent must not appear in hello.
	if len(hello.Agents) != 0 {
		t.Fatalf("hello.Agents = %+v, want no detached ghost entry", hello.Agents)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "agents", "ghost-agent", "state.json")); err != nil {
		t.Fatalf("persisted ghost-agent state.json was removed: %v", err)
	}

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "nap-agent",
			Runtime: "fake",
		},
		Token: "nap-secret-token",
	}
	hub.send(t, startFrame("cmd_snap_start", "nap-agent", spec))
	ack := hub.waitAck(t, "cmd_snap_start")
	if ack.ErrorCode != "" || ack.ProcessState != nodewire.ProcessStateActive || ack.SessionID != "fake-nap-agent" {
		t.Fatalf("start ack = %+v", ack)
	}

	// Full snapshot after start: only the locally started nap-agent appears.
	snap := waitLatestSnapshot(t, hub, 8*time.Second, "snapshot active", func(s nodewire.Snapshot) bool {
		return snapshotHas(s, "nap-agent", nodewire.ProcessStateActive)
	})
	if len(snap.Agents) != 1 {
		t.Fatalf("full snapshot agents = %+v, want only nap-agent", snap.Agents)
	}

	// Idle TTL expires -> sleeping snapshot (and state.json).
	snap = waitLatestSnapshot(t, hub, 8*time.Second, "snapshot sleeping", func(s nodewire.Snapshot) bool {
		return snapshotHas(s, "nap-agent", nodewire.ProcessStateSleeping)
	})
	for _, a := range snap.Agents {
		if a.AgentID == "nap-agent" && (a.SessionID != "fake-nap-agent" || a.Status != "stopped") {
			t.Fatalf("sleeping snapshot entry = %+v", a)
		}
	}

	// Deliver auto-wakes: ack ProcessState=active, then an active snapshot.
	deliver := nodewire.AgentDeliver{
		CommandID: "dlv_nap_wake", DeliveryID: "dlv_nap_wake", AgentID: "nap-agent",
		Text: "wake via ws", Mode: "followup",
	}
	hub.send(t, nodewire.Frame{ID: "dlv_nap_wake", Type: nodewire.TypeAgentDeliver, Payload: mustJSON(deliver)})
	dack := hub.waitAck(t, "dlv_nap_wake")
	if dack.ErrorCode != "" || dack.AppliedMode != "followup" || dack.SessionID != "fake-nap-agent" ||
		dack.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("wake deliver ack = %+v", dack)
	}
	waitLatestSnapshot(t, hub, 8*time.Second, "snapshot active after wake", func(s nodewire.Snapshot) bool {
		return snapshotHas(s, "nap-agent", nodewire.ProcessStateActive)
	})
	if fin := hub.waitEvent(t, "turn.finished after wake", func(ev nodewire.AgentEvent) bool {
		return ev.AgentID == "nap-agent" && ev.Type == nodewire.EventTurnFinished
	}); fin.SessionID != "fake-nap-agent" {
		t.Fatalf("turn.finished after wake = %+v", fin)
	}

	// Explicit stop -> stopped ack + stopped snapshot.
	hub.send(t, stopFrame("cmd_snap_stop", "nap-agent"))
	sack := hub.waitAck(t, "cmd_snap_stop")
	if sack.ErrorCode != "" || sack.ProcessState != nodewire.ProcessStateStopped {
		t.Fatalf("stop ack = %+v", sack)
	}
	waitLatestSnapshot(t, hub, 8*time.Second, "snapshot stopped", func(s nodewire.Snapshot) bool {
		return snapshotHas(s, "nap-agent", nodewire.ProcessStateStopped)
	})

	// Snapshots never carry the agent token.
	hub.mu.Lock()
	for _, f := range hub.frames {
		if f.Type == nodewire.TypeNodeSnapshot && strings.Contains(string(f.Payload), "nap-secret-token") {
			hub.mu.Unlock()
			t.Fatalf("node.agent.snapshot leaked the agent token: %s", f.Payload)
		}
	}
	hub.mu.Unlock()

	cancel()
	select {
	case err := <-runErr:
		if err == nil {
			t.Fatal("RunWS returned nil after cancel")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}

// TestExecutorStartEmptySessionDoesNotReuseCachedSession pins the hub-is-source-
// of-truth rule: after the hub clears an agent's session (reset-session /
// runtime switch) it sends an empty SessionID; the node must NOT fill it from
// its cached st.sessionID (the old wrong-runtime-UUID bug).
func TestExecutorStartEmptySessionDoesNotReuseCachedSession(t *testing.T) {
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	a1 := dispatchAck(t, exec, startFrame("cmd_empty_1", "fresh-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "fresh-agent",
			Runtime: "fake",
		},
	}))
	if a1.ErrorCode != "" || a1.SessionID != "sess-fresh-agent" {
		t.Fatalf("first start ack = %+v", a1)
	}
	if sa := dispatchAck(t, exec, stopFrame("cmd_empty_2", "fresh-agent")); sa.ErrorCode != "" {
		t.Fatalf("stop ack = %+v", sa)
	}

	// Hub cleared the session: spec.SessionID is empty → fresh session expected.
	a2 := dispatchAck(t, exec, startFrame("cmd_empty_3", "fresh-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "fresh-agent",
			Runtime: "fake",
		},
	}))
	if a2.ErrorCode != "" {
		t.Fatalf("second start ack = %+v", a2)
	}
	last := stub.spawns[len(stub.spawns)-1]
	if last.SessionID != "" {
		t.Fatalf("start with empty SessionID reused cached session %q (must be fresh)", last.SessionID)
	}
}

// TestObserveEventStatusReconcilesTurnActive (RT-05): a crash/restart/error or
// non-first ready status re-checks the authoritative backend state and clears
// a stale turnActive; a reconnect during a genuinely running turn keeps it.
func TestObserveEventStatusReconcilesTurnActive(t *testing.T) {
	cases := []struct {
		name       string
		eventType  runtime.EventType
		status     string
		backend    runtime.State
		wantActive bool
	}{
		{"restarting clears", runtime.EventStatus, "restarting", runtime.StateSpawning, false},
		{"ready after restart clears", runtime.EventStatus, "ready", runtime.StateIdle, false},
		{"idle clears", runtime.EventStatus, "idle", runtime.StateIdle, false},
		{"stalled idle clears", runtime.EventStatus, "stalled", runtime.StateIdle, false},
		{"error idle clears", runtime.EventStatus, "error", runtime.StateIdle, false},
		{"event ready idle clears", runtime.EventReady, "ready", runtime.StateIdle, false},
		{"ready while running keeps", runtime.EventStatus, "ready", runtime.StateRunning, true},
		{"stalled while running keeps", runtime.EventStatus, "stalled", runtime.StateRunning, true},
		{"error while running keeps", runtime.EventStatus, "error", runtime.StateRunning, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := newStubBackend()
			exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
			t.Cleanup(func() { _ = exec.Close() })
			const agentID = "status-reconcile"
			if ack := dispatchAck(t, exec, startFrame("cmd_start", agentID, nodewire.AgentSpec{
				AgentSpec: protocol.AgentSpec{
					AgentID: agentID,
					Runtime: "fake",
				},
			})); ack.ErrorCode != "" {
				t.Fatalf("start failed: %+v", ack)
			}
			stub.mu.Lock()
			stub.states[agentID] = tc.backend
			stub.mu.Unlock()
			exec.mu.Lock()
			st := exec.agents[agentID]
			st.turnActive = true
			st.activeTurnToken = "turn-1"
			beforeRev := st.turnRev
			exec.mu.Unlock()

			out := exec.observeEvent(runtime.Event{Type: tc.eventType, AgentID: agentID, Status: tc.status})
			if got := turnActiveForTest(exec, agentID); got != tc.wantActive {
				t.Fatalf("turnActive after %s/%s (backend=%s) = %v, want %v",
					tc.eventType, tc.status, tc.backend, got, tc.wantActive)
			}
			exec.mu.Lock()
			st = exec.agents[agentID]
			revAfter := st.turnRev
			tokenAfter := st.activeTurnToken
			exec.mu.Unlock()
			if !tc.wantActive {
				if tokenAfter != "" {
					t.Fatalf("activeTurnToken not cleared: %q", tokenAfter)
				}
				if revAfter <= beforeRev {
					t.Fatalf("turnRev did not advance on clear: %d -> %d", beforeRev, revAfter)
				}
				if out.TurnToken != "" {
					t.Fatalf("event TurnToken = %q, want empty after clear", out.TurnToken)
				}
			} else if tokenAfter != "turn-1" {
				t.Fatalf("activeTurnToken = %q, want turn-1 preserved", tokenAfter)
			}
		})
	}
}

// TestExecutorIdleSleepAfterCrashRestartStatus (RT-05): once a crash/restart
// status confirms the turn is over, the idle timer must arm and sleep the
// agent instead of staying busy forever.
func TestExecutorIdleSleepAfterCrashRestartStatus(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "150")
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })
	const agentID = "restart-idle"
	if ack := dispatchAck(t, exec, startFrame("cmd_start", agentID, nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
	waitFor(t, 5*time.Second, "turnActive=true", func() bool { return turnActiveForTest(exec, agentID) })
	time.Sleep(250 * time.Millisecond)
	if snap, _ := snapshotFor(exec, agentID); snap.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("agent slept during active turn: %+v", snap)
	}

	stub.mu.Lock()
	stub.states[agentID] = runtime.StateSpawning
	stub.mu.Unlock()
	stub.events <- runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: "restarting"}
	waitFor(t, 5*time.Second, "turnActive=false after restarting", func() bool { return !turnActiveForTest(exec, agentID) })
	waitProcessState(t, exec, agentID, nodewire.ProcessStateSleeping, 5*time.Second)
	if stops := stub.stopCount(); stops != 1 {
		t.Fatalf("Stop calls after crash restart idle sleep = %d, want 1", stops)
	}
}
