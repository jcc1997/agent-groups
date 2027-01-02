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

// TestExecutorSeqDeliveryIdempotent covers the M6.5 in-process seq path with
// the real runtime.Manager fake runtime: seq 1 applies once and persists
// lastAppliedSeq/lastAppliedMode before the ack; a replayed seq 1 (different
// command id, so the done cache does not answer) is acknowledged from state
// without Send/turn; seq 2 advances; seq=0 keeps the legacy path and never
// moves the checkpoint.
func TestExecutorSeqDeliveryIdempotent(t *testing.T) {
	exec, dataDir, _ := newExecutorWithIdleTTL(t, "0")
	mcp := newMCPStub(t)
	events := collectExecutorEvents(exec)

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "seq-agent",
			Runtime: "fake",
			MCPURL:  mcp.server.URL,
		},
		Token: "seq-secret-token",
	}
	if ack := dispatchAck(t, exec, startFrame("cmd_seq_start", "seq-agent", spec)); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}

	// seq 1: applied once; state.json is ALREADY persisted when the ack frame
	// arrives (inspect the file from inside the reply callback).
	stateFile := filepath.Join(dataDir, "agents", "seq-agent", "state.json")
	replyCh := make(chan nodewire.Ack, 1)
	var atAck persistedAgentState
	var atAckErr error
	exec.Dispatch(deliverFrame("dlv-seq-1", "seq-agent", "one", "followup", 1), func(f nodewire.Frame) error {
		var a nodewire.Ack
		_ = json.Unmarshal(f.Payload, &a)
		raw, err := os.ReadFile(stateFile)
		if err == nil {
			atAckErr = json.Unmarshal(raw, &atAck)
		} else {
			atAckErr = err
		}
		replyCh <- a
		return nil
	})
	a1 := waitAckCh(t, replyCh, "seq1")
	if atAckErr != nil || atAck.LastAppliedSeq != 1 || atAck.LastAppliedMode != "followup" {
		t.Fatalf("state.json was not persisted before the ack: %+v (err=%v)", atAck, atAckErr)
	}
	if a1.ErrorCode != "" || a1.Seq != 1 || a1.AppliedMode != "followup" ||
		a1.SessionID != "fake-seq-agent" || a1.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("seq1 ack = %+v", a1)
	}
	p, info := readPersistedState(t, dataDir, "seq-agent")
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode = %o, want 600", info.Mode().Perm())
	}
	if p.LastAppliedSeq != 1 || p.LastAppliedMode != "followup" || p.SessionID != "fake-seq-agent" ||
		p.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("state.json after seq1 = %+v", p)
	}
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "seq-secret-token") {
		t.Fatalf("state.json leaked the agent token: %s", raw)
	}
	if says := mcp.says(); len(says) != 1 || says[0] != "收到: one" {
		t.Fatalf("room_say after seq1 = %v", says)
	}
	waitFor(t, 5*time.Second, "turn.finished after seq1", func() bool {
		return events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }) == 1
	})

	// Replayed seq 1 with a DIFFERENT command/delivery id (bypasses the done
	// cache): success ack from persisted state, persisted mode wins over the
	// requested mode, no Send, no room_say, no new turn.
	dup := dispatchAck(t, exec, deliverFrame("dlv-seq-1-replay", "seq-agent", "one-replayed", "steer", 1))
	if dup.ErrorCode != "" || dup.Seq != 1 || dup.AppliedMode != "followup" ||
		dup.SessionID != "fake-seq-agent" || dup.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("duplicate seq1 ack = %+v (want success, Seq=1, persisted AppliedMode=followup)", dup)
	}
	if says := mcp.says(); len(says) != 1 {
		t.Fatalf("duplicate seq1 re-ran the turn: room_say = %v", says)
	}
	if got := events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }); got != 1 {
		t.Fatalf("duplicate seq1 produced %d turn.finished events, want 1", got)
	}

	// Same command id (M6.3 done cache) still answers with the cached ack too.
	dupCache := dispatchAck(t, exec, deliverFrame("dlv-seq-1", "seq-agent", "one", "followup", 1))
	if dupCache.ErrorCode != "" || dupCache.AppliedMode != "followup" || dupCache.Seq != 1 {
		t.Fatalf("done-cache duplicate seq1 ack = %+v", dupCache)
	}

	// seq 2 is new: applies once, advances seq + applied mode.
	a2 := dispatchAck(t, exec, deliverFrame("dlv-seq-2", "seq-agent", "two", "steer", 2))
	if a2.ErrorCode != "" || a2.Seq != 2 || a2.AppliedMode != "steer" {
		t.Fatalf("seq2 ack = %+v", a2)
	}
	p, _ = readPersistedState(t, dataDir, "seq-agent")
	if p.LastAppliedSeq != 2 || p.LastAppliedMode != "steer" {
		t.Fatalf("state.json after seq2 = %+v", p)
	}
	if says := mcp.says(); len(says) != 2 || says[1] != "收到: two" {
		t.Fatalf("room_say after seq2 = %v", says)
	}
	waitFor(t, 5*time.Second, "turn.finished after seq2", func() bool {
		return events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }) == 2
	})

	// seq=0 keeps the M6.3 path: it executes, never moves the checkpoint and
	// still uses the command-id done cache.
	a0 := dispatchAck(t, exec, deliverFrame("dlv-seq-zero", "seq-agent", "zero", "followup", 0))
	if a0.ErrorCode != "" || a0.AppliedMode != "followup" {
		t.Fatalf("seq=0 ack = %+v", a0)
	}
	if says := mcp.says(); len(says) != 3 || says[2] != "收到: zero" {
		t.Fatalf("room_say after seq=0 = %v", says)
	}
	p, _ = readPersistedState(t, dataDir, "seq-agent")
	if p.LastAppliedSeq != 2 || p.LastAppliedMode != "steer" {
		t.Fatalf("seq=0 delivery moved the checkpoint: %+v", p)
	}
	a0dup := dispatchAck(t, exec, deliverFrame("dlv-seq-zero", "seq-agent", "zero", "followup", 0))
	if a0dup.ErrorCode != "" {
		t.Fatalf("seq=0 duplicate ack = %+v", a0dup)
	}
	if says := mcp.says(); len(says) != 3 {
		t.Fatalf("seq=0 duplicate re-ran the turn: room_say = %v", says)
	}
}

// TestExecutorSeqFailureDoesNotAdvanceCheckpoint: a failed Send never advances
// lastAppliedSeq; seq gaps are processed (checkpoint = max seen), and a lower
// seq received after a higher one is acknowledged from state (duplicate).
func TestExecutorSeqFailureDoesNotAdvanceCheckpoint(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	dataDir := t.TempDir()
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	if ack := dispatchAck(t, exec, startFrame("cmd_seqfail_start", "seq-fail", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "seq-fail",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}

	// Gap at seq 2 (no seq 1 ever arrived): still processed, checkpoint=2.
	gapAck := dispatchAck(t, exec, deliverFrame("dlv-gap-2", "seq-fail", "two", "followup", 2))
	if gapAck.ErrorCode != "" || gapAck.Seq != 2 {
		t.Fatalf("seq gap ack = %+v", gapAck)
	}
	if snap, _ := snapshotFor(exec, "seq-fail"); snap.LastAppliedSeq != 2 {
		t.Fatalf("snapshot after gap seq2 = %+v", snap)
	}

	// Failed Send for seq 3: error ack, checkpoint stays 2, state.json too.
	stub.sendHook = func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		return "", &runtime.Error{Code: runtime.CodeDeliverTimeout, Message: "deliver timeout", Retryable: true}
	}
	failAck := dispatchAck(t, exec, deliverFrame("dlv-fail-3", "seq-fail", "boom", "followup", 3))
	if failAck.ErrorCode != runtime.CodeDeliverTimeout || failAck.Seq != 3 {
		t.Fatalf("failed seq3 ack = %+v", failAck)
	}
	if snap, _ := snapshotFor(exec, "seq-fail"); snap.LastAppliedSeq != 2 {
		t.Fatalf("failed deliver advanced checkpoint: %+v", snap)
	}
	p, _ := readPersistedState(t, dataDir, "seq-fail")
	if p.LastAppliedSeq != 2 || p.LastAppliedMode != "followup" {
		t.Fatalf("state.json after failed seq3 = %+v", p)
	}
	if stub.recordSendCount() != 1 {
		t.Fatalf("sends after failed seq3 = %d, want 1 (only seq2)", stub.recordSendCount())
	}

	// Retry seq 3 with a working Send: applies once and advances to 3.
	stub.sendHook = nil
	okAck := dispatchAck(t, exec, deliverFrame("dlv-fail-3-retry", "seq-fail", "boom", "steer", 3))
	if okAck.ErrorCode != "" || okAck.Seq != 3 || okAck.AppliedMode != "steer" {
		t.Fatalf("retry seq3 ack = %+v", okAck)
	}
	if snap, _ := snapshotFor(exec, "seq-fail"); snap.LastAppliedSeq != 3 {
		t.Fatalf("snapshot after seq3 = %+v", snap)
	}

	// Seq 7 (another gap) is processed; checkpoint becomes 7.
	if ack := dispatchAck(t, exec, deliverFrame("dlv-gap-7", "seq-fail", "seven", "followup", 7)); ack.ErrorCode != "" || ack.Seq != 7 {
		t.Fatalf("gap seq7 ack = %+v", ack)
	}
	if snap, _ := snapshotFor(exec, "seq-fail"); snap.LastAppliedSeq != 7 {
		t.Fatalf("snapshot after seq7 = %+v", snap)
	}
	// Lower seq 5 arrives after 7: acknowledged from state as duplicate (no Send).
	sendsBefore := stub.recordSendCount()
	lowAck := dispatchAck(t, exec, deliverFrame("dlv-late-5", "seq-fail", "five", "followup", 5))
	if lowAck.ErrorCode != "" || lowAck.Seq != 5 || lowAck.AppliedMode != "followup" {
		t.Fatalf("late seq5 ack = %+v", lowAck)
	}
	if stub.recordSendCount() != sendsBefore {
		t.Fatalf("late seq5 called Send: sends=%d, want %d", stub.recordSendCount(), sendsBefore)
	}
	if snap, _ := snapshotFor(exec, "seq-fail"); snap.LastAppliedSeq != 7 {
		t.Fatalf("late lower seq changed checkpoint: %+v", snap)
	}
	p, _ = readPersistedState(t, dataDir, "seq-fail")
	if p.LastAppliedSeq != 7 || p.LastAppliedMode != "followup" {
		t.Fatalf("state.json after seq7/late5 = %+v", p)
	}
}

// TestExecutorSeqSleepingDuplicateDoesNotWake: while an agent is idle-sleeping,
// a duplicate seq is acknowledged from state with ProcessState=sleeping and
// never wakes/restarts the runtime; a NEW seq wakes it with the same session
// and advances the checkpoint.
func TestExecutorSeqSleepingDuplicateDoesNotWake(t *testing.T) {
	exec, dataDir, _ := newExecutorWithIdleTTL(t, "120")
	mcp := newMCPStub(t)
	events := collectExecutorEvents(exec)

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "seq-sleeper",
			Runtime: "fake",
			MCPURL:  mcp.server.URL,
		},
		Token: "seq-sleeper-token",
	}
	if ack := dispatchAck(t, exec, startFrame("cmd_seqsleep_start", "seq-sleeper", spec)); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	a1 := dispatchAck(t, exec, deliverFrame("dlv-sleept-1", "seq-sleeper", "one", "followup", 1))
	if a1.ErrorCode != "" || a1.Seq != 1 || a1.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("seq1 ack = %+v", a1)
	}
	waitFor(t, 5*time.Second, "turn.finished after seq1", func() bool {
		return events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }) == 1
	})
	waitProcessState(t, exec, "seq-sleeper", nodewire.ProcessStateSleeping, 8*time.Second)
	waitPersistedState(t, dataDir, "seq-sleeper", 5*time.Second, "state.json sleeping after seq1", func(p persistedAgentState) bool {
		return p.ProcessState == nodewire.ProcessStateSleeping
	})
	p, _ := readPersistedState(t, dataDir, "seq-sleeper")
	if p.LastAppliedSeq != 1 || p.LastAppliedMode != "followup" || p.ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("state.json while sleeping after seq1 = %+v", p)
	}

	// Duplicate seq 1 while sleeping: success ack, ProcessState stays sleeping,
	// no wake (runtime stays stopped), no Send, no room_say/turn.
	dup := dispatchAck(t, exec, deliverFrame("dlv-sleept-1-replay", "seq-sleeper", "one-again", "followup", 1))
	if dup.ErrorCode != "" || dup.Seq != 1 || dup.AppliedMode != "followup" ||
		dup.ProcessState != nodewire.ProcessStateSleeping || dup.SessionID != "fake-seq-sleeper" {
		t.Fatalf("duplicate seq1 while sleeping ack = %+v (want success, sleeping, same session)", dup)
	}
	if snap, _ := snapshotFor(exec, "seq-sleeper"); snap.ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("duplicate seq1 woke the sleeping agent: %+v", snap)
	}
	if state, err := exec.backend.State("seq-sleeper"); err != nil || state != runtime.StateStopped {
		t.Fatalf("runtime state after duplicate seq1 = %q (err=%v), want stopped", state, err)
	}
	if says := mcp.says(); len(says) != 1 {
		t.Fatalf("duplicate seq1 while sleeping re-ran the turn: room_say = %v", says)
	}
	if got := events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }); got != 1 {
		t.Fatalf("duplicate seq1 while sleeping produced %d turn.finished events, want 1", got)
	}
	p, _ = readPersistedState(t, dataDir, "seq-sleeper")
	if p.ProcessState != nodewire.ProcessStateSleeping || p.LastAppliedSeq != 1 {
		t.Fatalf("state.json changed by duplicate seq1: %+v", p)
	}

	// The SAME delivery/command id retried while sleeping must not be answered
	// with the stale cached "active" ack from the in-memory done cache either:
	// seq>0 acks are built from the current state.
	sameID := dispatchAck(t, exec, deliverFrame("dlv-sleept-1", "seq-sleeper", "one", "followup", 1))
	if sameID.ErrorCode != "" || sameID.Seq != 1 || sameID.ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("same-id duplicate seq1 while sleeping ack = %+v (want success with sleeping ProcessState)", sameID)
	}
	if snap, _ := snapshotFor(exec, "seq-sleeper"); snap.ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("same-id duplicate seq1 woke the sleeping agent: %+v", snap)
	}
	if says := mcp.says(); len(says) != 1 {
		t.Fatalf("same-id duplicate seq1 while sleeping re-ran the turn: room_say = %v", says)
	}

	// A NEW seq 2 wakes the sleeping agent with the same session and replies.
	a2 := dispatchAck(t, exec, deliverFrame("dlv-sleept-2", "seq-sleeper", "two", "followup", 2))
	if a2.ErrorCode != "" || a2.Seq != 2 || a2.AppliedMode != "followup" ||
		a2.ProcessState != nodewire.ProcessStateActive || a2.SessionID != "fake-seq-sleeper" {
		t.Fatalf("seq2 wake ack = %+v", a2)
	}
	waitFor(t, 5*time.Second, "room_say after wake seq2", func() bool {
		says := mcp.says()
		return len(says) == 2 && says[1] == "收到: two"
	})
	waitFor(t, 5*time.Second, "second turn.finished", func() bool {
		return events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnFinished }) == 2
	})
	waitProcessState(t, exec, "seq-sleeper", nodewire.ProcessStateSleeping, 8*time.Second)
	waitPersistedState(t, dataDir, "seq-sleeper", 5*time.Second, "state.json sleeping after seq2", func(p persistedAgentState) bool {
		return p.ProcessState == nodewire.ProcessStateSleeping && p.LastAppliedSeq == 2
	})
	snap, _ := snapshotFor(exec, "seq-sleeper")
	if snap.LastAppliedSeq != 2 || snap.SessionID != "fake-seq-sleeper" {
		t.Fatalf("snapshot after wake seq2 = %+v", snap)
	}
	p, _ = readPersistedState(t, dataDir, "seq-sleeper")
	if p.LastAppliedSeq != 2 || p.ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("state.json after wake seq2 = %+v", p)
	}

	// Duplicate seq 2 while sleeping again also does not wake.
	dup2 := dispatchAck(t, exec, deliverFrame("dlv-sleept-2-replay", "seq-sleeper", "two-again", "followup", 2))
	if dup2.ErrorCode != "" || dup2.ProcessState != nodewire.ProcessStateSleeping || dup2.Seq != 2 {
		t.Fatalf("duplicate seq2 while sleeping ack = %+v", dup2)
	}
	if says := mcp.says(); len(says) != 2 {
		t.Fatalf("duplicate seq2 while sleeping re-ran the turn: room_say = %v", says)
	}
}

// TestExecutorSeqCheckpointAcrossRestart: state.json persists lastAppliedSeq /
// lastAppliedMode; after a Node restart a replayed seq<=lastAppliedSeq is
// acknowledged from state without Spawn/Send; a new seq on the restart-loaded
// stopped entry is rejected until hub.agent.start revives it (persisted session
// is used), then applies and advances the checkpoint.
func TestExecutorSeqCheckpointAcrossRestart(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	dataDir := t.TempDir()
	root := t.TempDir()

	stub1 := newStubBackend()
	exec1 := newExecutor(stub1, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec1.Close() })
	token := "restart-seq-secret-token"
	if ack := dispatchAck(t, exec1, startFrame("cmd_rs_start", "restart-seq", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "restart-seq",
			Runtime: "fake",
		},
		Token: token,
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	if ack := dispatchAck(t, exec1, deliverFrame("dlv-rs-1", "restart-seq", "one", "followup", 1)); ack.ErrorCode != "" {
		t.Fatalf("seq1 failed: %+v", ack)
	}
	if ack := dispatchAck(t, exec1, deliverFrame("dlv-rs-2", "restart-seq", "two", "steer", 2)); ack.ErrorCode != "" || ack.AppliedMode != "steer" {
		t.Fatalf("seq2 failed: %+v", ack)
	}
	p, info := readPersistedState(t, dataDir, "restart-seq")
	if info.Mode().Perm() != 0o600 || p.LastAppliedSeq != 2 || p.LastAppliedMode != "steer" ||
		p.SessionID != "sess-restart-seq" || p.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("state.json before restart = %+v (mode %o)", p, info.Mode().Perm())
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "agents", "restart-seq", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), token) {
		t.Fatalf("state.json leaked the agent token: %s", raw)
	}
	if err := exec1.Close(); err != nil {
		t.Fatalf("close first executor: %v", err)
	}

	// Restart: a fresh Executor over the same node data directory.
	stub2 := newStubBackend()
	var spawnSessions []string
	stub2.spawnHook = func(ctx context.Context, spec runtime.AgentSpec) error {
		spawnSessions = append(spawnSessions, spec.SessionID)
		return nil
	}
	exec2 := newExecutor(stub2, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec2.Close() })

	// V2: a detached state.json entry is not reported in snapshots/digests until
	// hub.agent.start revives it.
	if snaps := exec2.Snapshot(); len(snaps) != 0 {
		t.Fatalf("snapshot after restart = %+v, want no detached entries", snaps)
	}
	if digest := exec2.HealthDigest(); len(digest) != 0 {
		t.Fatalf("health digest after restart = %+v, want no detached entries", digest)
	}

	// Ack-loss replay of seq 2 after restart: success ack from state, no
	// Spawn, no Send; ProcessState echoes stopped (not active).
	dup := dispatchAck(t, exec2, deliverFrame("dlv-rs-2-replay", "restart-seq", "two again", "followup", 2))
	if dup.ErrorCode != "" || dup.Seq != 2 || dup.AppliedMode != "steer" ||
		dup.ProcessState != nodewire.ProcessStateStopped || dup.SessionID != "sess-restart-seq" {
		t.Fatalf("replayed seq2 after restart ack = %+v", dup)
	}
	if stub2.recordSendCount() != 0 || len(spawnSessions) != 0 {
		t.Fatalf("replayed seq2 after restart woke/sent: sends=%d spawns=%v", stub2.recordSendCount(), spawnSessions)
	}
	// The SAME delivery id as the pre-restart delivery also dedupes (the M6.3
	// done cache is gone after restart; state.json lastAppliedSeq answers).
	sameDup := dispatchAck(t, exec2, deliverFrame("dlv-rs-2", "restart-seq", "two", "followup", 2))
	if sameDup.ErrorCode != "" || sameDup.Seq != 2 || sameDup.AppliedMode != "steer" || sameDup.ProcessState != nodewire.ProcessStateStopped {
		t.Fatalf("same-id replayed seq2 after restart ack = %+v", sameDup)
	}
	if stub2.recordSendCount() != 0 || len(spawnSessions) != 0 {
		t.Fatalf("same-id replayed seq2 after restart woke/sent: sends=%d spawns=%v", stub2.recordSendCount(), spawnSessions)
	}

	// A new seq 3 on the restart-loaded stopped entry: deliver does not wake.
	n3 := dispatchAck(t, exec2, deliverFrame("dlv-rs-3", "restart-seq", "three", "followup", 3))
	if n3.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("new seq3 on stopped restart entry ErrorCode = %q, want %q", n3.ErrorCode, shared.CodeAgentNotRunning)
	}
	if p2, _ := readPersistedState(t, dataDir, "restart-seq"); p2.LastAppliedSeq != 2 {
		t.Fatalf("rejected seq3 advanced checkpoint: %+v", p2)
	}

	// hub.agent.start revives it with the session id carried by the hub spec
	// (the node no longer fills an empty spec.SessionID from its own cache).
	sa := dispatchAck(t, exec2, startFrame("cmd_rs_start2", "restart-seq", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:   "restart-seq",
			Runtime:   "fake",
			SessionID: "sess-restart-seq",
		},
		Token: token,
	}))
	if sa.ErrorCode != "" || sa.ProcessState != nodewire.ProcessStateActive || sa.SessionID != "sess-restart-seq" {
		t.Fatalf("start after restart ack = %+v", sa)
	}
	if len(spawnSessions) != 1 || spawnSessions[0] != "sess-restart-seq" {
		t.Fatalf("Spawn after restart sessions = %v, want [sess-restart-seq]", spawnSessions)
	}
	// After revive the entry is locally present again and still carries the
	// persisted lastAppliedSeq.
	if snap, ok := snapshotFor(exec2, "restart-seq"); !ok ||
		snap.ProcessState != nodewire.ProcessStateActive ||
		snap.SessionID != "sess-restart-seq" || snap.LastAppliedSeq != 2 {
		t.Fatalf("snapshot after revive = %+v (ok=%v)", snap, ok)
	}
	ok3 := dispatchAck(t, exec2, deliverFrame("dlv-rs-3b", "restart-seq", "three", "followup", 3))
	if ok3.ErrorCode != "" || ok3.Seq != 3 || ok3.AppliedMode != "followup" || ok3.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("seq3 after revive ack = %+v", ok3)
	}
	if stub2.recordSendCount() != 1 {
		t.Fatalf("sends after seq3 = %d, want 1", stub2.recordSendCount())
	}
	p3, _ := readPersistedState(t, dataDir, "restart-seq")
	if p3.LastAppliedSeq != 3 || p3.LastAppliedMode != "followup" || p3.SessionID != "sess-restart-seq" {
		t.Fatalf("state.json after seq3 = %+v", p3)
	}

	// Duplicate seq 3 (different delivery id) is served from state, no Send.
	dup3 := dispatchAck(t, exec2, deliverFrame("dlv-rs-3-replay", "restart-seq", "three again", "followup", 3))
	if dup3.ErrorCode != "" || dup3.Seq != 3 || dup3.AppliedMode != "followup" || dup3.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("duplicate seq3 ack = %+v", dup3)
	}
	if stub2.recordSendCount() != 1 {
		t.Fatalf("duplicate seq3 re-ran Send: sends=%d, want 1", stub2.recordSendCount())
	}
	// The same delivery id as the applied seq3 is also answered from state
	// (seq>0 bypasses the in-memory done cache to report the current state).
	same3 := dispatchAck(t, exec2, deliverFrame("dlv-rs-3b", "restart-seq", "three", "followup", 3))
	if same3.ErrorCode != "" || same3.Seq != 3 || same3.AppliedMode != "followup" || same3.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("same-id duplicated seq3 ack = %+v", same3)
	}
	if stub2.recordSendCount() != 1 {
		t.Fatalf("same-id duplicated seq3 re-ran Send: sends=%d, want 1", stub2.recordSendCount())
	}
}

// TestRunWSHelloAndSnapshotCarryLastAppliedSeq: node.hello (loaded from
// state.json) and node.agent.snapshot both expose LastAppliedSeq; a new seq
// advances it in the snapshot and a replay does not re-run Send.
func TestRunWSHelloAndSnapshotCarryLastAppliedSeq(t *testing.T) {
	t.Setenv("AG_NODE_IDLE_TTL_MS", "0")
	dataDir := t.TempDir()
	agentID := "seq-ws"
	dir := filepath.Join(dataDir, "agents", agentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := persistedAgentState{
		Version: stateFileVersion, AgentID: agentID,
		SessionID: "sess-seq-ws", ProcessState: nodewire.ProcessStateSleeping,
		LastAppliedSeq: 5, LastAppliedMode: "followup",
	}
	rawSeed, _ := json.Marshal(seed)
	if err := os.WriteFile(filepath.Join(dir, "state.json"), rawSeed, 0o600); err != nil {
		t.Fatal(err)
	}

	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), dataDir, "test-version", testLogger())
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
	// V2: the detached state.json entry is not reported before it is started.
	if len(hello.Agents) != 0 {
		t.Fatalf("hello.Agents = %+v, want no detached state.json entry before start", hello.Agents)
	}

	// Start revives the persisted entry (session fallback), then seq 6 applies.
	hub.send(t, startFrame("cmd_ws_start", agentID, nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
		},
	}))
	sack := hub.waitAck(t, "cmd_ws_start")
	if sack.ErrorCode != "" || sack.ProcessState != nodewire.ProcessStateActive || sack.SessionID != "sess-seq-ws" {
		t.Fatalf("start ack = %+v", sack)
	}
	// Once started, the entry is reported again and still carries the persisted
	// lastAppliedSeq checkpoint.
	waitLatestSnapshot(t, hub, 8*time.Second, "snapshot lastAppliedSeq=5", func(s nodewire.Snapshot) bool {
		e, ok := snapshotEntry(s, agentID)
		return ok && e.LastAppliedSeq == 5
	})

	deliver6 := nodewire.AgentDeliver{
		CommandID: "dlv-ws-seq-6", DeliveryID: "dlv-ws-seq-6", AgentID: agentID, Seq: 6, Text: "six", Mode: "followup",
	}
	hub.send(t, nodewire.Frame{ID: "dlv-ws-seq-6", Type: nodewire.TypeAgentDeliver, Payload: mustJSON(deliver6)})
	a6 := hub.waitAck(t, "dlv-ws-seq-6")
	if a6.ErrorCode != "" || a6.Seq != 6 || a6.AppliedMode != "followup" || a6.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("seq6 ack = %+v", a6)
	}
	waitLatestSnapshot(t, hub, 8*time.Second, "snapshot lastAppliedSeq=6", func(s nodewire.Snapshot) bool {
		e, ok := snapshotEntry(s, agentID)
		return ok && e.LastAppliedSeq == 6
	})

	// Replay seq 6 with a different delivery id: success ack, no second Send,
	// snapshot lastAppliedSeq stays 6.
	deliver6dup := nodewire.AgentDeliver{
		CommandID: "dlv-ws-seq-6-replay", DeliveryID: "dlv-ws-seq-6-replay", AgentID: agentID, Seq: 6, Text: "six again", Mode: "followup",
	}
	hub.send(t, nodewire.Frame{ID: "dlv-ws-seq-6-replay", Type: nodewire.TypeAgentDeliver, Payload: mustJSON(deliver6dup)})
	dup := hub.waitAck(t, "dlv-ws-seq-6-replay")
	if dup.ErrorCode != "" || dup.Seq != 6 || dup.AppliedMode != "followup" {
		t.Fatalf("replayed seq6 ack = %+v", dup)
	}
	if got := stub.recordSendCount(); got != 1 {
		t.Fatalf("sends after replay = %d, want 1", got)
	}
	waitLatestSnapshot(t, hub, 8*time.Second, "snapshot lastAppliedSeq=6 after replay", func(s nodewire.Snapshot) bool {
		e, ok := snapshotEntry(s, agentID)
		return ok && e.LastAppliedSeq == 6
	})

	cancel()
	select {
	case <-runErr:
	case <-time.After(10 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}

func snapshotEntry(s nodewire.Snapshot, agentID string) (nodewire.AgentSnapshot, bool) {
	for _, a := range s.Agents {
		if a.AgentID == agentID {
			return a, true
		}
	}
	return nodewire.AgentSnapshot{}, false
}
