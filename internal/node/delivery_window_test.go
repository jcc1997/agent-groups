package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// N1 — Node delivery windows (deterministic, current guarantees only).
//
// These tests record what the Node executor currently guarantees across the
// three process-exit windows of a seq>0 delivery. They do not assume
// exactly-once:
//
//   - Window 1: the Node process exits before the runtime receives the delivery.
//   - Window 2: the Node process exits after the runtime received the delivery
//     but before the checkpoint (state.json lastAppliedSeq) is persisted.
//   - Window 3: the Node process exits after the checkpoint is persisted but
//     before the ACK reaches the Hub.
//
// Control strategy (no fixed sleeps as evidence):
//
//   - race-free barriers are channel handshakes inside a test-double
//     executorBackend.sendHook (the only runtime side effect is the stub's
//     in-memory send record, which represents "the runtime received it");
//   - "process exit" is modeled by closing the first Executor ("crashed")
//     while the in-flight Send is held at the barrier, then starting a fresh
//     Executor over the same node data directory (restart);
//   - ACK delivery is modeled by the ReplyFunc: a reply that returns an error
//     never reaches the Hub, and a successful reply is the reconnect ACK;
//   - every assertion reads what the real executor persisted (state.json) or
//     returned in the ACK frame, never a fixed-time wait.
//
// Window 2 limitation (marked as a gap): the executor has no production hook
// between a successful
// backend.SendWithRequestID return and persistState, so the test holds the
// Send at the "runtime accepted, before it returned / before checkpoint"
// barrier and tears the executor down there. The persisted state and visible
// ACK outcome are identical to a crash inside that span, but instructions
// between Send-return and the state.json rename are not individually
// injected.

const deliveryWindowTimeout = 10 * time.Second

// deliveryWindowStub returns a test-double backend whose Send is intercepted
// by hook. It reuses the package's stubBackend (stub_test.go) so lifecycle
// fields and counters behave like the other executor tests.
func deliveryWindowStub(hook func(ctx context.Context, stub *stubBackend, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)) *stubBackend {
	stub := newStubBackend()
	stub.sendHook = func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		return hook(ctx, stub, agentID, text, mode, requestID)
	}
	return stub
}

// deliveryWindowStart starts agentID on exec and fails the test unless the
// start ACK is successful. The start ACK is returned only after the executor
// persisted the baseline state.json.
func deliveryWindowStart(t *testing.T, exec *Executor, cmdID, agentID, token, sessionID string) nodewire.Ack {
	t.Helper()
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:   agentID,
			Runtime:   "fake",
			SessionID: sessionID,
		},
		Token: token,
	}
	ack := dispatchAck(t, exec, startFrame(cmdID, agentID, spec))
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("start %s: ack = %+v", agentID, ack)
	}
	return ack
}

// deliveryWindowPersisted reads state.json directly without touching *testing.T
// so it can be called from a ReplyFunc running on the executor worker.
func deliveryWindowPersisted(dataDir, agentID string) (persistedAgentState, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "agents", agentID, "state.json"))
	if err != nil {
		return persistedAgentState{}, err
	}
	var p persistedAgentState
	if err := json.Unmarshal(raw, &p); err != nil {
		return persistedAgentState{}, err
	}
	return p, nil
}

// deliveryWindowSpawnCount counts how many times the stub backend was asked to
// spawn agentID (a post-checkpoint replay must not wake/spawn the stopped agent).
func deliveryWindowSpawnCount(stub *stubBackend, agentID string) int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	n := 0
	for _, spec := range stub.spawns {
		if spec.AgentID == agentID {
			n++
		}
	}
	return n
}

// deliveryWindowReplayAck sends a delivery frame and returns the ACK produced
// by the executor for it. Unlike dispatchAck it lets the caller choose the
// delivery mode (used to prove the persisted applied mode wins on replay).
func deliveryWindowReplayAck(t *testing.T, exec *Executor, deliveryID, agentID, text, mode string, seq int64) nodewire.Ack {
	t.Helper()
	ackCh := make(chan nodewire.Ack, 1)
	exec.Dispatch(deliverFrame(deliveryID, agentID, text, mode, seq), replyTo(ackCh))
	return waitAckCh(t, ackCh, deliveryID)
}

// TestDeliveryWindow1ExitBeforeRuntimeReceives covers the window where the
// Node process exits before the runtime receives the delivery:
//
//	barrier: the delivery reaches the runtime boundary, the runtime has NOT
//	         received it; the process is closed there.
//	observed: runtime receives=0, persisted seq=0, no ACK delivered.
//	reconnect: a fresh Node loads state.json (stopped, session kept, seq 0),
//	           the Hub wakes it and replays seq 1; the runtime receives the
//	           delivery exactly once and the ACK advances the checkpoint.
func TestDeliveryWindow1ExitBeforeRuntimeReceives(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	const agentID = "win1-agent"
	const token = "win1-secret-token"
	const seq int64 = 1
	dataDir := t.TempDir()
	root := t.TempDir()

	// ---- Node process #1: exits before the runtime receives the delivery ----
	runtimeBoundary := make(chan struct{})
	var boundaryOnce sync.Once
	stub1 := deliveryWindowStub(func(ctx context.Context, stub *stubBackend, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		// Arrived at the runtime boundary, but no runtime receive happened:
		// keep stub.recordSend uncalled.
		boundaryOnce.Do(func() { close(runtimeBoundary) })
		<-ctx.Done()
		return "", ctx.Err()
	})
	exec1 := newExecutor(stub1, root, dataDir, "test-version", testLogger())
	deliveryWindowStart(t, exec1, "cmd-win1-start", agentID, token, "")

	// Simulate the dead connection: any ACK produced during teardown is dropped.
	firstAckCh := make(chan nodewire.Ack, 1)
	exec1.Dispatch(deliverFrame("dlv-win1-1", agentID, "window 1 payload", "followup", seq), func(f nodewire.Frame) error {
		var ack nodewire.Ack
		_ = json.Unmarshal(f.Payload, &ack)
		select {
		case firstAckCh <- ack:
		default:
		}
		return errors.New("simulated node exit: ACK cannot reach the Hub")
	})
	select {
	case <-runtimeBoundary:
	case <-time.After(deliveryWindowTimeout):
		t.Fatal("delivery never reached the runtime boundary barrier")
	}

	if got := stub1.recordSendCount(); got != 0 {
		t.Fatalf("runtime receives before crash = %d, want 0", got)
	}
	beforeCrash, err := deliveryWindowPersisted(dataDir, agentID)
	if err != nil {
		t.Fatalf("read state.json before crash: %v", err)
	}
	if beforeCrash.LastAppliedSeq != 0 {
		t.Fatalf("checkpoint before crash = %d, want 0", beforeCrash.LastAppliedSeq)
	}

	// "Process exit": Close cancels the blocked Send and releases the worker.
	if err := exec1.Close(); err != nil {
		t.Fatalf("close crashed executor: %v", err)
	}
	select {
	case ack := <-firstAckCh:
		// Not delivered to the Hub connection in the crash model; recorded only
		// to prove no successful ACK was even produced by the canceled Send.
		if ack.ErrorCode == "" || ack.Seq != seq {
			t.Fatalf("unexpected crash-path ack = %+v, want an error ack for seq %d", ack, seq)
		}
	case <-time.After(deliveryWindowTimeout):
		t.Fatal("crashed executor did not release the in-flight delivery")
	}
	afterCrash, err := deliveryWindowPersisted(dataDir, agentID)
	if err != nil {
		t.Fatalf("read state.json after crash: %v", err)
	}
	if afterCrash.LastAppliedSeq != 0 || afterCrash.LastAppliedMode != "" {
		t.Fatalf("checkpoint advanced on a pre-runtime exit: %+v", afterCrash)
	}
	if got := stub1.recordSendCount(); got != 0 {
		t.Fatalf("runtime receives after crash = %d, want 0", got)
	}

	// ---- Node process #2: restart on the same dataDir and reconnect ----
	stub2 := newStubBackend()
	exec2 := newExecutor(stub2, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	restarted, ok := snapshotFor(exec2, agentID)
	if !ok || restarted.ProcessState != nodewire.ProcessStateStopped ||
		restarted.SessionID != "sess-"+agentID || restarted.LastAppliedSeq != 0 {
		t.Fatalf("restart snapshot = %+v (found=%v), want stopped / session / lastAppliedSeq 0", restarted, ok)
	}

	// Reconnect: the Hub wakes the stopped entry with the persisted session and
	// replays the delivery that was never acknowledged.
	startAck := deliveryWindowStart(t, exec2, "cmd-win1-start-reconnect", agentID, token, restarted.SessionID)
	if startAck.SessionID != "sess-"+agentID || startAck.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("reconnect start ack = %+v, want same session and active", startAck)
	}
	reconnectAck := deliveryWindowReplayAck(t, exec2, "dlv-win1-1", agentID, "window 1 payload", "followup", seq)
	if reconnectAck.ErrorCode != "" || reconnectAck.Seq != seq || reconnectAck.DeliveryID != "dlv-win1-1" ||
		reconnectAck.AppliedMode != "followup" || reconnectAck.ProcessState != nodewire.ProcessStateActive ||
		reconnectAck.SessionID != "sess-"+agentID {
		t.Fatalf("reconnect ack = %+v, want applied followup seq %d in the persisted session", reconnectAck, seq)
	}

	if got := stub2.recordSendCount(); got != 1 {
		t.Fatalf("runtime receives after reconnect = %d, want exactly 1", got)
	}
	if got := stub1.recordSendCount() + stub2.recordSendCount(); got != 1 {
		t.Fatalf("total runtime receives across the window = %d, want exactly 1", got)
	}
	final, info := readPersistedState(t, dataDir, agentID)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %o, want 600", info.Mode().Perm())
	}
	if final.LastAppliedSeq != seq || final.LastAppliedMode != "followup" ||
		final.ProcessState != nodewire.ProcessStateActive || final.SessionID != "sess-"+agentID {
		t.Fatalf("final state.json = %+v, want active/followup/seq %d/same session", final, seq)
	}
	finalSnap, ok := snapshotFor(exec2, agentID)
	if !ok || finalSnap.LastAppliedSeq != seq || finalSnap.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("final snapshot = %+v (found=%v)", finalSnap, ok)
	}

	t.Logf("window=1 control=sendHook barrier before runtime receive + executor teardown; "+
		"runtimeReceives(before/after)=%d/%d; persistedSeq(before/after)=%d/%d; "+
		"reconnectAck={seq:%d appliedMode:%q processState:%q sessionId:%q errorCode:%q}; "+
		"final={state:%s lastAppliedSeq:%d sessionId:%s}",
		stub1.recordSendCount(), stub2.recordSendCount(),
		afterCrash.LastAppliedSeq, final.LastAppliedSeq,
		reconnectAck.Seq, reconnectAck.AppliedMode, reconnectAck.ProcessState, reconnectAck.SessionID, reconnectAck.ErrorCode,
		final.ProcessState, final.LastAppliedSeq, final.SessionID)
}

// TestDeliveryWindow2ExitAfterRuntimeReceivesBeforeCheckpoint covers the
// at-least-once window where the runtime already received the delivery but the
// Node process exited before persisting the Seq checkpoint:
//
//	barrier: the test double records the runtime receive, then the process is
//	         closed before Send returns / persistState runs.
//	observed: runtime receives=1, persisted seq=0, no ACK delivered.
//	reconnect: state.json still reports seq 0, so the Hub replays seq 1 and the
//	           same runtime receives it AGAIN (total 2 — duplicate application
//	           is possible in this window; exactly-once is not guaranteed).
//	closure: once the checkpoint persists, any later replay of seq 1 is
//	         acknowledged from state without calling the runtime (total stays 2).
func TestDeliveryWindow2ExitAfterRuntimeReceivesBeforeCheckpoint(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	const agentID = "win2-agent"
	const token = "win2-secret-token"
	const seq int64 = 1
	dataDir := t.TempDir()
	root := t.TempDir()

	// ---- Node process #1: runtime receives, then the process exits before
	// the Seq checkpoint is persisted ----
	runtimeReceived := make(chan struct{})
	var receivedOnce sync.Once
	stub1 := deliveryWindowStub(func(ctx context.Context, stub *stubBackend, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		// The runtime accepted/applied the message: record the receive.
		stub.recordSend(agentID, text, mode, requestID)
		receivedOnce.Do(func() { close(runtimeReceived) })
		// Hold the in-flight Send until the process is torn down; no return
		// value reaches handleDeliver, so the checkpoint never advances.
		<-ctx.Done()
		return "", ctx.Err()
	})
	exec1 := newExecutor(stub1, root, dataDir, "test-version", testLogger())
	deliveryWindowStart(t, exec1, "cmd-win2-start", agentID, token, "")

	exec1.Dispatch(deliverFrame("dlv-win2-1", agentID, "window 2 payload", "followup", seq), func(nodewire.Frame) error {
		return errors.New("simulated node exit: ACK cannot reach the Hub")
	})
	select {
	case <-runtimeReceived:
	case <-time.After(deliveryWindowTimeout):
		t.Fatal("delivery never reached the runtime-received barrier")
	}

	if got := stub1.recordSendCount(); got != 1 {
		t.Fatalf("runtime receives before crash = %d, want 1", got)
	}
	// The runtime has the message, but no checkpoint can have been persisted
	// yet: handleDeliver persists only after SendWithRequestID returns.
	if p, err := deliveryWindowPersisted(dataDir, agentID); err != nil || p.LastAppliedSeq != 0 {
		t.Fatalf("state.json at runtime-received barrier = %+v (err=%v), want lastAppliedSeq 0", p, err)
	}

	if err := exec1.Close(); err != nil {
		t.Fatalf("close crashed executor: %v", err)
	}
	afterCrash, _ := readPersistedState(t, dataDir, agentID)
	if afterCrash.LastAppliedSeq != 0 || afterCrash.LastAppliedMode != "" {
		t.Fatalf("checkpoint advanced despite the crash before persistence: %+v", afterCrash)
	}

	// ---- Node process #2: restart on the same dataDir; replay re-delivers ----
	stub2 := newStubBackend()
	exec2 := newExecutor(stub2, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	restarted, ok := snapshotFor(exec2, agentID)
	if !ok || restarted.ProcessState != nodewire.ProcessStateStopped ||
		restarted.SessionID != "sess-"+agentID || restarted.LastAppliedSeq != 0 {
		t.Fatalf("restart snapshot = %+v (found=%v), want stopped / session / lastAppliedSeq 0", restarted, ok)
	}
	startAck := deliveryWindowStart(t, exec2, "cmd-win2-start-reconnect", agentID, token, restarted.SessionID)
	if startAck.ErrorCode != "" || startAck.SessionID != "sess-"+agentID {
		t.Fatalf("reconnect start ack = %+v", startAck)
	}

	reconnectAck := deliveryWindowReplayAck(t, exec2, "dlv-win2-1", agentID, "window 2 payload", "followup", seq)
	if reconnectAck.ErrorCode != "" || reconnectAck.Seq != seq || reconnectAck.DeliveryID != "dlv-win2-1" ||
		reconnectAck.AppliedMode != "followup" || reconnectAck.ProcessState != nodewire.ProcessStateActive ||
		reconnectAck.SessionID != "sess-"+agentID {
		t.Fatalf("reconnect ack = %+v, want applied followup seq %d in the persisted session", reconnectAck, seq)
	}
	if got := stub2.recordSendCount(); got != 1 {
		t.Fatalf("runtime receives after reconnect = %d, want 1 (replay of the unpersisted seq)", got)
	}
	if total := stub1.recordSendCount() + stub2.recordSendCount(); total != 2 {
		t.Fatalf("total runtime receives across the window = %d, want 2 (duplicate in the pre-checkpoint window)", total)
	}

	// After the checkpoint persists, a later duplicate replay is acknowledged
	// from state: no third runtime receive, and the persisted applied mode wins.
	dupAck := deliveryWindowReplayAck(t, exec2, "dlv-win2-1-replay", agentID, "window 2 duplicate", "steer", seq)
	if dupAck.ErrorCode != "" || dupAck.Seq != seq || dupAck.AppliedMode != "followup" ||
		dupAck.ProcessState != nodewire.ProcessStateActive || dupAck.SessionID != "sess-"+agentID {
		t.Fatalf("post-checkpoint duplicate ack = %+v, want applied followup from persisted state", dupAck)
	}
	if got := stub2.recordSendCount(); got != 1 {
		t.Fatalf("post-checkpoint duplicate called runtime: sends=%d, want 1", got)
	}
	if total := stub1.recordSendCount() + stub2.recordSendCount(); total != 2 {
		t.Fatalf("total runtime receives after duplicate replay = %d, want 2", total)
	}

	final, info := readPersistedState(t, dataDir, agentID)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %o, want 600", info.Mode().Perm())
	}
	if final.LastAppliedSeq != seq || final.LastAppliedMode != "followup" ||
		final.ProcessState != nodewire.ProcessStateActive || final.SessionID != "sess-"+agentID {
		t.Fatalf("final state.json = %+v, want active/followup/seq %d/same session", final, seq)
	}
	finalSnap, ok := snapshotFor(exec2, agentID)
	if !ok || finalSnap.LastAppliedSeq != seq || finalSnap.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("final snapshot = %+v (found=%v)", finalSnap, ok)
	}

	t.Logf("window=2 control=sendHook barrier after runtime receive + executor teardown before persistState; "+
		"runtimeReceives(before/after/total)=%d/%d/%d; persistedSeq(before/after)=%d/%d; "+
		"reconnectAck={seq:%d appliedMode:%q processState:%q sessionId:%q errorCode:%q}; "+
		"duplicateAck={appliedMode:%q seq:%d}; final={state:%s lastAppliedSeq:%d sessionId:%s}",
		stub1.recordSendCount(), stub2.recordSendCount(), stub1.recordSendCount()+stub2.recordSendCount(),
		afterCrash.LastAppliedSeq, final.LastAppliedSeq,
		reconnectAck.Seq, reconnectAck.AppliedMode, reconnectAck.ProcessState, reconnectAck.SessionID, reconnectAck.ErrorCode,
		dupAck.AppliedMode, dupAck.Seq,
		final.ProcessState, final.LastAppliedSeq, final.SessionID)
}

// TestDeliveryWindow3ExitAfterCheckpointBeforeAck covers the window where the
// Node persisted the Seq checkpoint but the ACK never reached the Hub:
//
//	barrier: a ReplyFunc observes state.json already carrying lastAppliedSeq=seq
//	         and then fails the ACK write (ACK lost to a process exit).
//	observed: runtime receives=1, persisted seq=1, Hub never receives an ACK.
//	reconnect: the restarted Node loads lastAppliedSeq=1 from state.json; a
//	           replayed seq<=1 is acknowledged from persisted state with the
//	           persisted applied mode and ZERO runtime sends (total stays 1).
//	note: in the real Hub flow, node.hello carries this same lastAppliedSeq and
//	      the Hub settles the payment row without even sending a replay
//	      (covered by internal/app M6.5 tests and test/distributed/
//	      delivery-windows.mjs); this test pins the Node-side contract that
//	      makes that settlement safe.
func TestDeliveryWindow3ExitAfterCheckpointBeforeAck(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	const agentID = "win3-agent"
	const token = "win3-secret-token"
	const seq int64 = 1
	dataDir := t.TempDir()
	root := t.TempDir()

	// ---- Node process #1: checkpoint persists, then the ACK is lost ----
	stub1 := newStubBackend()
	exec1 := newExecutor(stub1, root, dataDir, "test-version", testLogger())
	deliveryWindowStart(t, exec1, "cmd-win3-start", agentID, token, "")

	ackLostCh := make(chan nodewire.Ack, 1)
	checkpointAtAckCh := make(chan persistedAgentState, 1)
	ackReplyErrCh := make(chan error, 1)
	ackReply := func(f nodewire.Frame) error {
		var ack nodewire.Ack
		if err := json.Unmarshal(f.Payload, &ack); err != nil {
			ackReplyErrCh <- err
			return err
		}
		// The executor calls the reply only after handleDeliver persisted the
		// checkpoint. Read state.json from inside the reply to prove that
		// ordering deterministically (no sleep / polling).
		p, err := deliveryWindowPersisted(dataDir, agentID)
		if err != nil {
			ackReplyErrCh <- err
			return err
		}
		checkpointAtAckCh <- p
		ackLostCh <- ack
		// Simulate the process dying before the ACK frame reaches the Hub: the
		// reply fails, so the Hub-side command never gets a successful ACK.
		err = errors.New("simulated process exit: ACK write lost before reaching the Hub")
		ackReplyErrCh <- err
		return err
	}
	exec1.Dispatch(deliverFrame("dlv-win3-1", agentID, "window 3 payload", "followup", seq), ackReply)

	var checkpointAtAck persistedAgentState
	select {
	case checkpointAtAck = <-checkpointAtAckCh:
	case <-time.After(deliveryWindowTimeout):
		t.Fatal("delivery ACK reply was never produced after the runtime send")
	}
	var ackBeforeLoss nodewire.Ack
	select {
	case ackBeforeLoss = <-ackLostCh:
	case <-time.After(deliveryWindowTimeout):
		t.Fatal("executor produced no ACK frame to lose")
	}
	select {
	case <-ackReplyErrCh:
	case <-time.After(deliveryWindowTimeout):
		t.Fatal("reply callback did not finish")
	}

	if checkpointAtAck.LastAppliedSeq != seq || checkpointAtAck.LastAppliedMode != "followup" ||
		checkpointAtAck.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("state.json when ACK reply ran = %+v, want checkpoint seq %d persisted BEFORE ACK", checkpointAtAck, seq)
	}
	if ackBeforeLoss.ErrorCode != "" || ackBeforeLoss.Seq != seq || ackBeforeLoss.AppliedMode != "followup" ||
		ackBeforeLoss.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("ACK produced before the simulated loss = %+v, want a successful seq %d ACK", ackBeforeLoss, seq)
	}
	if got := stub1.recordSendCount(); got != 1 {
		t.Fatalf("runtime receives before crash = %d, want 1", got)
	}

	if err := exec1.Close(); err != nil {
		t.Fatalf("close crashed executor: %v", err)
	}
	// The ACK was lost, but the checkpoint survived on disk.
	afterCrash, _ := readPersistedState(t, dataDir, agentID)
	if afterCrash.LastAppliedSeq != seq || afterCrash.LastAppliedMode != "followup" {
		t.Fatalf("checkpoint lost before ACK: %+v", afterCrash)
	}

	// ---- Node process #2: restart on the same dataDir, reconnect with the
	// persisted checkpoint ----
	stub2 := newStubBackend()
	exec2 := newExecutor(stub2, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	restarted, ok := snapshotFor(exec2, agentID)
	if !ok || restarted.ProcessState != nodewire.ProcessStateStopped ||
		restarted.SessionID != "sess-"+agentID || restarted.LastAppliedSeq != seq {
		t.Fatalf("restart snapshot = %+v (found=%v), want stopped / session / lastAppliedSeq %d", restarted, ok, seq)
	}

	// A replay of seq 1 arriving after the restart must be answered from the
	// persisted checkpoint: success ACK, persisted mode wins over the requested
	// mode, current state is reported as stopped, and the runtime is NOT called
	// and NOT woken.
	reconnectAck := deliveryWindowReplayAck(t, exec2, "dlv-win3-1", agentID, "window 3 payload (ack-loss replay)", "steer", seq)
	if reconnectAck.ErrorCode != "" || reconnectAck.Seq != seq || reconnectAck.DeliveryID != "dlv-win3-1" ||
		reconnectAck.AppliedMode != "followup" || reconnectAck.ProcessState != nodewire.ProcessStateStopped ||
		reconnectAck.SessionID != "sess-"+agentID {
		t.Fatalf("reconnect ack from persisted checkpoint = %+v, want success seq %d appliedMode followup processState stopped same session", reconnectAck, seq)
	}
	if got := stub2.recordSendCount(); got != 0 {
		t.Fatalf("post-checkpoint replay called the runtime: sends=%d, want 0", got)
	}
	if total := stub1.recordSendCount() + stub2.recordSendCount(); total != 1 {
		t.Fatalf("total runtime receives across the window = %d, want exactly 1", total)
	}
	if got := deliveryWindowSpawnCount(stub2, agentID); got != 0 {
		t.Fatalf("post-checkpoint replay spawned the stopped agent: spawns=%d, want 0", got)
	}

	final, info := readPersistedState(t, dataDir, agentID)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %o, want 600", info.Mode().Perm())
	}
	if final.LastAppliedSeq != seq || final.LastAppliedMode != "followup" ||
		final.ProcessState != nodewire.ProcessStateActive || final.SessionID != "sess-"+agentID {
		t.Fatalf("final state.json = %+v, want active/followup/seq %d/same session", final, seq)
	}
	finalSnap, ok := snapshotFor(exec2, agentID)
	if !ok || finalSnap.ProcessState != nodewire.ProcessStateStopped ||
		finalSnap.LastAppliedSeq != seq || finalSnap.SessionID != "sess-"+agentID {
		t.Fatalf("final snapshot = %+v (found=%v), want stopped / seq %d / same session", finalSnap, ok, seq)
	}
	if state, serr := exec2.backend.State(agentID); serr == nil && state == runtime.StateRunning {
		t.Fatalf("post-checkpoint replay started a runtime: state=%q", state)
	}

	t.Logf("window=3 control=reply callback observes persisted state.json then ACK write fails (lost), executor torn down; "+
		"runtimeReceives(before/after/total)=%d/%d/%d; persistedSeq(beforeAck/afterCrash/final)=%d/%d/%d; "+
		"ackGeneratedBeforeLoss={seq:%d appliedMode:%q processState:%q errorCode:%q}; "+
		"reconnectAck={seq:%d appliedMode:%q processState:%q sessionId:%q errorCode:%q}; "+
		"final={snapshotState:%s lastAppliedSeq:%d sessionId:%s}",
		stub1.recordSendCount(), stub2.recordSendCount(), stub1.recordSendCount()+stub2.recordSendCount(),
		checkpointAtAck.LastAppliedSeq, afterCrash.LastAppliedSeq, final.LastAppliedSeq,
		ackBeforeLoss.Seq, ackBeforeLoss.AppliedMode, ackBeforeLoss.ProcessState, ackBeforeLoss.ErrorCode,
		reconnectAck.Seq, reconnectAck.AppliedMode, reconnectAck.ProcessState, reconnectAck.SessionID, reconnectAck.ErrorCode,
		finalSnap.ProcessState, finalSnap.LastAppliedSeq, finalSnap.SessionID)
}
