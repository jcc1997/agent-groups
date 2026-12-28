package node

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// Residual T6 #1: a duplicate-seq ack must preserve the original application's
// degraded metadata (both explicit false for a busy accepted followup and true
// for an idle degradation) instead of inventing duplicate-applied-mode true.
func TestT7DuplicateAckPreservesDegradedMetadataAcrossRestart(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	dataDir := t.TempDir()
	root := t.TempDir()

	stub1 := newStubBackend()
	stub1.resultHook = func(_ context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error) {
		switch text {
		case "busy-followup":
			return runtime.DeliveryResult{Applied: runtime.ModeFollowup, Degraded: false}, nil
		case "idle-degrade":
			return runtime.DeliveryResult{Applied: runtime.ModeFollowup, Degraded: true, DegradeReason: "agent-idle"}, nil
		default:
			return runtime.DeliveryResult{Applied: mode}, nil
		}
	}
	exec1 := newExecutor(stub1, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec1.Close() })

	for _, agentID := range []string{"busy-agent", "idle-agent"} {
		spec := nodewire.AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: agentID,
				Runtime: "fake",
			},
		}
		if ack := dispatchAck(t, exec1, startFrame("cmd-start-"+agentID, agentID, spec)); ack.ErrorCode != "" {
			t.Fatalf("start %s: %+v", agentID, ack)
		}
	}

	// Busy accepted followup: applied=followup (requested steer) with explicit
	// non-degraded metadata.
	busyAck := dispatchAck(t, exec1, deliverFrame("dlv-busy-1", "busy-agent", "busy-followup", "steer", 1))
	if busyAck.ErrorCode != "" || busyAck.AppliedMode != "followup" || busyAck.Degraded == nil || *busyAck.Degraded || busyAck.DegradeReason != "" {
		t.Fatalf("busy seq1 ack = %+v, want followup non-degraded (explicit false)", busyAck)
	}
	rawAck, err := json.Marshal(busyAck)
	if err != nil || !strings.Contains(string(rawAck), `"degraded":false`) {
		t.Fatalf("explicit false ack JSON = %s err=%v, want degraded:false present", rawAck, err)
	}
	busyDup := dispatchAck(t, exec1, deliverFrame("dlv-busy-1-replay", "busy-agent", "busy-followup-replay", "followup", 1))
	if busyDup.ErrorCode != "" || busyDup.AppliedMode != "followup" || busyDup.Degraded == nil || *busyDup.Degraded || busyDup.DegradeReason != "" {
		t.Fatalf("busy replay ack = %+v, want preserved non-degraded", busyDup)
	}
	if stub1.recordSendCount() != 1 {
		t.Fatalf("busy duplicate re-sent: sends=%d, want 1", stub1.recordSendCount())
	}

	// Idle-degraded accept: applied=followup with degraded=true/reason.
	idleAck := dispatchAck(t, exec1, deliverFrame("dlv-idle-1", "idle-agent", "idle-degrade", "steer", 1))
	if idleAck.ErrorCode != "" || idleAck.AppliedMode != "followup" || idleAck.Degraded == nil || !*idleAck.Degraded || idleAck.DegradeReason != "agent-idle" {
		t.Fatalf("idle seq1 ack = %+v, want followup degraded=true reason agent-idle", idleAck)
	}
	idleDup := dispatchAck(t, exec1, deliverFrame("dlv-idle-1-replay", "idle-agent", "idle-degrade-replay", "followup", 1))
	if idleDup.ErrorCode != "" || idleDup.AppliedMode != "followup" || idleDup.Degraded == nil || !*idleDup.Degraded || idleDup.DegradeReason != "agent-idle" {
		t.Fatalf("idle replay ack = %+v, want preserved degraded=true reason agent-idle", idleDup)
	}
	if stub1.recordSendCount() != 2 {
		t.Fatalf("idle duplicate re-sent: sends=%d, want 2", stub1.recordSendCount())
	}

	busyP, _ := readPersistedState(t, dataDir, "busy-agent")
	if busyP.LastAppliedSeq != 1 || busyP.LastAppliedMode != "followup" || busyP.LastAppliedDegraded || busyP.LastAppliedDegradeReason != "" {
		t.Fatalf("busy persisted state = %+v, want seq1 followup degraded=false", busyP)
	}
	idleP, _ := readPersistedState(t, dataDir, "idle-agent")
	if idleP.LastAppliedSeq != 1 || idleP.LastAppliedMode != "followup" || !idleP.LastAppliedDegraded || idleP.LastAppliedDegradeReason != "agent-idle" {
		t.Fatalf("idle persisted state = %+v, want seq1 followup degraded=true reason agent-idle", idleP)
	}
	if err := exec1.Close(); err != nil {
		t.Fatalf("close first executor: %v", err)
	}

	// Node restart over the same data dir: duplicate acks still replay the
	// persisted degraded metadata (no Send, no invented degradation).
	stub2 := newStubBackend()
	exec2 := newExecutor(stub2, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	busyRestart := dispatchAck(t, exec2, deliverFrame("dlv-busy-restart", "busy-agent", "busy-followup-replay", "followup", 1))
	if busyRestart.ErrorCode != "" || busyRestart.AppliedMode != "followup" ||
		busyRestart.Degraded == nil || *busyRestart.Degraded || busyRestart.DegradeReason != "" ||
		busyRestart.ProcessState != nodewire.ProcessStateStopped || busyRestart.SessionID != "sess-busy-agent" {
		t.Fatalf("busy duplicate after restart ack = %+v, want preserved non-degraded stopped/session", busyRestart)
	}
	idleRestart := dispatchAck(t, exec2, deliverFrame("dlv-idle-restart", "idle-agent", "idle-degrade-replay", "followup", 1))
	if idleRestart.ErrorCode != "" || idleRestart.AppliedMode != "followup" ||
		idleRestart.Degraded == nil || !*idleRestart.Degraded || idleRestart.DegradeReason != "agent-idle" {
		t.Fatalf("idle duplicate after restart ack = %+v, want preserved degraded=true reason agent-idle", idleRestart)
	}
	if stub2.recordSendCount() != 0 {
		t.Fatalf("duplicate acks after restart re-sent: %d", stub2.recordSendCount())
	}
}

// Residual T6 #2: Snapshot and command acks share one TurnActive source, and
// observeEvent updates (turn active changes) trigger a snapshot signal even
// when the session did not change.
func TestT7ExecutorSnapshotAndAckShareTurnActiveAndSignal(t *testing.T) {
	stub := newStubBackend()
	root := t.TempDir()
	exec := newExecutor(stub, root, t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	const agentID = "turn-sync-agent"
	startAck := dispatchAck(t, exec, startFrame("cmd-turn-start", agentID, nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
		},
	}))
	if startAck.ErrorCode != "" {
		t.Fatalf("start: %+v", startAck)
	}
	snap, ok := snapshotFor(exec, agentID)
	if !ok || snap.TurnActive == nil || *snap.TurnActive || startAck.TurnActive == nil || *startAck.TurnActive {
		t.Fatalf("initial snapshot/ack turnActive = snap:%+v ack:%+v, want both false", snap, startAck)
	}
	drainSignals := func() {
		for {
			select {
			case <-exec.SnapshotSignal():
			default:
				return
			}
		}
	}
	drainSignals()

	// Backend state supplies the unified source; a turn.started event with no
	// session change must still signal a snapshot update and report active.
	stub.mu.Lock()
	stub.states[agentID] = runtime.StateRunning
	stub.mu.Unlock()
	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
	select {
	case <-exec.SnapshotSignal():
	case <-time.After(2 * time.Second):
		t.Fatalf("turn.started did not trigger SnapshotSignal")
	}
	snap, _ = snapshotFor(exec, agentID)
	if snap.TurnActive == nil || !*snap.TurnActive || snap.EventSeq != 1 {
		t.Fatalf("snapshot after turn.started = %+v, want TurnActive=true EventSeq=1", snap)
	}
	cancelAck := dispatchAck(t, exec, cancelFrame("cmd-turn-cancel-1", agentID))
	if cancelAck.ErrorCode != "" || cancelAck.TurnActive == nil || !*cancelAck.TurnActive || cancelAck.EventSeq != snap.EventSeq {
		t.Fatalf("cancel ack after turn.started = %+v, want TurnActive=true EventSeq=%d", cancelAck, snap.EventSeq)
	}

	// turn.finished flips both snapshot and later acks back to inactive.
	stub.mu.Lock()
	stub.states[agentID] = runtime.StateIdle
	stub.mu.Unlock()
	stub.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID}
	select {
	case <-exec.SnapshotSignal():
	case <-time.After(2 * time.Second):
		t.Fatalf("turn.finished did not trigger SnapshotSignal")
	}
	snap, _ = snapshotFor(exec, agentID)
	if snap.TurnActive == nil || *snap.TurnActive || snap.EventSeq != 2 {
		t.Fatalf("snapshot after turn.finished = %+v, want TurnActive=false EventSeq=2", snap)
	}
	cancelAck2 := dispatchAck(t, exec, cancelFrame("cmd-turn-cancel-2", agentID))
	if cancelAck2.ErrorCode != "" || cancelAck2.TurnActive == nil || *cancelAck2.TurnActive || cancelAck2.EventSeq != snap.EventSeq {
		t.Fatalf("cancel ack after turn.finished = %+v, want TurnActive=false EventSeq=%d", cancelAck2, snap.EventSeq)
	}
	drainSignals()
}

// Simplified design: node executor forwards ExpectedTurnToken to the
// runtime/adapter conditional cancel; the backend decides no-op vs cancel in
// its own serial turn snapshot (executor does not guess from memory).
func TestT7ExecutorCancelBoundDelegatesToBackendCancelTurn(t *testing.T) {
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	const agentID = "bound-cancel-agent"
	if ack := dispatchAck(t, exec, startFrame("cmd-bound-start", agentID, nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start: %+v", ack)
	}
	stub.mu.Lock()
	stub.states[agentID] = runtime.StateRunning
	stub.mu.Unlock()
	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "turn-t1"}

	waitToken := func(want string) nodewire.AgentSnapshot {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if snap, ok := snapshotFor(exec, agentID); ok && snap.TurnToken == want && snap.TurnActive != nil && *snap.TurnActive {
				return snap
			}
			time.Sleep(10 * time.Millisecond)
		}
		snap, _ := snapshotFor(exec, agentID)
		t.Fatalf("snapshot = %+v, want active TurnToken=%q", snap, want)
		return snap
	}
	snap := waitToken("turn-t1")
	if snap.BootID == "" || snap.TurnRev == 0 {
		t.Fatalf("snapshot metadata = boot:%q rev:%d, want non-empty boot and positive rev", snap.BootID, snap.TurnRev)
	}
	if again := waitToken("turn-t1"); again.BootID != snap.BootID {
		t.Fatalf("BootID changed within one executor: %q vs %q", again.BootID, snap.BootID)
	}

	stub.mu.Lock()
	stub.cancelTurnHook = func(_ context.Context, _ string, expected string) (bool, error) {
		if expected != "turn-t1" {
			return false, nil
		}
		return true, nil
	}
	stub.mu.Unlock()
	cancelWith := func(cmdID, token string) nodewire.Ack {
		return dispatchAck(t, exec, nodewire.Frame{
			ID: cmdID, Type: nodewire.TypeAgentCancel,
			Payload: mustJSON(nodewire.AgentCancel{CommandID: cmdID, AgentID: agentID, ExpectedTurnToken: token}),
		})
	}
	ack := cancelWith("cmd-bound-cancel-t1", "turn-t1")
	if ack.ErrorCode != "" || ack.Cancelled == nil || !*ack.Cancelled {
		t.Fatalf("bound cancel T1 ack = %+v, want cancelled=true", ack)
	}
	// Backend returns cancelled=false for stale T1 after T2 starts; executor
	// must not fall back to unconditional Cancel.
	stub.mu.Lock()
	stub.cancelTurnHook = func(_ context.Context, _ string, expected string) (bool, error) {
		return expected == "turn-t2", nil
	}
	stub.mu.Unlock()
	stub.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID}
	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "turn-t2"}
	waitToken("turn-t2")
	stale := cancelWith("cmd-bound-cancel-t1-retry", "turn-t1")
	if stale.ErrorCode != "" || stale.Cancelled == nil || *stale.Cancelled {
		t.Fatalf("stale bound cancel ack = %+v, want success cancelled=false", stale)
	}
	if stale.TurnToken != "turn-t2" || stale.TurnActive == nil || !*stale.TurnActive {
		t.Fatalf("stale cancel ack turn = token:%q active:%v, want active T2", stale.TurnToken, stale.TurnActive)
	}
	// Neither bound cancel may fall back to an unconditional backend Cancel.
	if got := stub.unconditionalCancelCount(); got != 0 {
		t.Fatalf("bound cancels invoked unconditional Cancel %d time(s), want 0", got)
	}
}

// Live Snapshot() branch must expose the persisted last-applied mode/degraded
// metadata (not only the stopped fallback branch) so Hub replay settlement
// uses the real applied mode.
func TestT7ExecutorLiveSnapshotCarriesLastAppliedMode(t *testing.T) {
	stub := newStubBackend()
	stub.resultHook = func(_ context.Context, _, _ string, mode runtime.Mode, _ string) (runtime.DeliveryResult, error) {
		return runtime.DeliveryResult{Applied: runtime.ModeFollowup, Degraded: true, DegradeReason: "agent-idle"}, nil
	}
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })
	const agentID = "live-snapshot-agent"
	if ack := dispatchAck(t, exec, startFrame("cmd-live-start", agentID, nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start: %+v", ack)
	}
	if ack := dispatchAck(t, exec, deliverFrame("dlv-live-seq2", agentID, "steer accepted as followup", "steer", 2)); ack.ErrorCode != "" {
		t.Fatalf("deliver: %+v", ack)
	}
	snap, ok := snapshotFor(exec, agentID)
	if !ok {
		t.Fatalf("live snapshot missing agent")
	}
	if snap.LastAppliedSeq != 2 || snap.LastAppliedMode != string(runtime.ModeFollowup) ||
		!snap.LastAppliedDegraded || snap.LastAppliedDegradeReason != "agent-idle" {
		t.Fatalf("live snapshot applied metadata = seq:%d mode:%q degraded:%v reason:%q, want 2/followup/true/agent-idle",
			snap.LastAppliedSeq, snap.LastAppliedMode, snap.LastAppliedDegraded, snap.LastAppliedDegradeReason)
	}
}
