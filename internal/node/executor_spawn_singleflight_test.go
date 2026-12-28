package node

// Regression tests for static review RT-12 at the Node executor boundary:
// hub.agent.start with a changed spec must explicitly stop the old runtime and
// spawn the new spec (instead of silently keeping the old process while
// recording the new spec), while an unchanged spec stays an idempotent reuse.

import (
	"context"
	"errors"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

func stubStartSpec(agentID, model, prompt, sessionID string) nodewire.AgentSpec {
	return nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:      agentID,
			Runtime:      "fake",
			Model:        model,
			SystemPrompt: prompt,
			SessionID:    sessionID,
		},
		Token: "agent-token-secret",
	}
}

func TestExecutorHandleStartSpecChangeRestartsRuntime(t *testing.T) {
	stub := newStubBackend()
	root := t.TempDir()
	exec := newExecutor(stub, root, t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	const agentID = "agent-spec-change"
	stub.mu.Lock()
	stub.sessions[agentID] = "sess-1"
	stub.mu.Unlock()

	spec := stubStartSpec(agentID, "model-1", "prompt-1", "sess-1")
	ack := dispatchAck(t, exec, startFrame("cmd_start_1", agentID, spec))
	if ack.ErrorCode != "" || ack.SessionID != "sess-1" {
		t.Fatalf("initial start ack = %+v", ack)
	}
	if len(stub.spawns) != 1 || stub.stopCount() != 0 {
		t.Fatalf("initial start spawns=%d stops=%d, want 1/0", len(stub.spawns), stub.stopCount())
	}

	// Same spec (new command id): idempotent, no Stop, delegated Spawn reuse.
	ack = dispatchAck(t, exec, startFrame("cmd_start_2", agentID, spec))
	if ack.ErrorCode != "" || ack.SessionID != "sess-1" {
		t.Fatalf("duplicate start ack = %+v", ack)
	}
	if len(stub.spawns) != 2 || stub.stopCount() != 0 {
		t.Fatalf("duplicate start spawns=%d stops=%d, want 2/0", len(stub.spawns), stub.stopCount())
	}

	// Model change: explicit Stop before Spawn; new spec applied.
	modelChanged := spec
	modelChanged.Model = "model-2"
	ack = dispatchAck(t, exec, startFrame("cmd_start_3", agentID, modelChanged))
	if ack.ErrorCode != "" {
		t.Fatalf("model change ack = %+v", ack)
	}
	if stub.stopCount() != 1 {
		t.Fatalf("model change stops = %d, want 1", stub.stopCount())
	}
	stub.mu.Lock()
	last := stub.spawns[len(stub.spawns)-1]
	stub.mu.Unlock()
	if last.Model != "model-2" || last.AgentID != agentID {
		t.Fatalf("model change spawned spec = %+v", last)
	}

	// Prompt change: restart as well (cached prompt artifacts must not stay
	// stale while the node records the new spec).
	promptChanged := modelChanged
	promptChanged.SystemPrompt = "prompt-2"
	ack = dispatchAck(t, exec, startFrame("cmd_start_4", agentID, promptChanged))
	if ack.ErrorCode != "" {
		t.Fatalf("prompt change ack = %+v", ack)
	}
	if stub.stopCount() != 2 {
		t.Fatalf("prompt change stops = %d, want 2", stub.stopCount())
	}
	stub.mu.Lock()
	last = stub.spawns[len(stub.spawns)-1]
	stub.mu.Unlock()
	if last.SystemPrompt != "prompt-2" {
		t.Fatalf("prompt change spawned spec prompt = %q", last.SystemPrompt)
	}

	// Session change (e.g. hub reset/new session): restart.
	sessionChanged := promptChanged
	sessionChanged.SessionID = "sess-2"
	ack = dispatchAck(t, exec, startFrame("cmd_start_5", agentID, sessionChanged))
	if ack.ErrorCode != "" {
		t.Fatalf("session change ack = %+v", ack)
	}
	if stub.stopCount() != 3 {
		t.Fatalf("session change stops = %d, want 3", stub.stopCount())
	}
	stub.mu.Lock()
	last = stub.spawns[len(stub.spawns)-1]
	stub.mu.Unlock()
	if last.SessionID != "sess-2" {
		t.Fatalf("session change spawned spec session = %q, want sess-2", last.SessionID)
	}

	// Reset session (empty SessionID after a non-empty one): restart.
	reset := sessionChanged
	reset.SessionID = ""
	ack = dispatchAck(t, exec, startFrame("cmd_start_6", agentID, reset))
	if ack.ErrorCode != "" {
		t.Fatalf("reset session ack = %+v", ack)
	}
	if stub.stopCount() != 4 {
		t.Fatalf("reset session stops = %d, want 4", stub.stopCount())
	}
	spawnsAfterReset := len(stub.spawns)

	// Repeating the exact reset request is idempotent (no Stop).
	ack = dispatchAck(t, exec, startFrame("cmd_start_7", agentID, reset))
	if ack.ErrorCode != "" {
		t.Fatalf("repeat reset ack = %+v", ack)
	}
	if stub.stopCount() != 4 {
		t.Fatalf("repeat reset stops = %d, want 4", stub.stopCount())
	}
	if len(stub.spawns) != spawnsAfterReset+1 {
		t.Fatalf("repeat reset spawns = %d, want %d", len(stub.spawns), spawnsAfterReset+1)
	}
}

func TestExecutorHandleStartOmittedTokenStaysIdempotent(t *testing.T) {
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	const agentID = "agent-empty-token"
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
			Model:   "m1",
		},
	}
	if ack := dispatchAck(t, exec, startFrame("cmd_start_1", agentID, spec)); ack.ErrorCode != "" {
		t.Fatalf("first start ack = %+v", ack)
	}
	if ack := dispatchAck(t, exec, startFrame("cmd_start_2", agentID, spec)); ack.ErrorCode != "" {
		t.Fatalf("second start ack = %+v", ack)
	}
	if got := stub.stopCount(); got != 0 {
		t.Fatalf("omitted-token repeat start stops = %d, want 0", got)
	}
}

func TestExecutorHandleStartStopFailureDoesNotSpawn(t *testing.T) {
	stub := newStubBackend()
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	const agentID = "agent-stop-fail"
	spec := stubStartSpec(agentID, "model-1", "prompt-1", "")
	if ack := dispatchAck(t, exec, startFrame("cmd_start_1", agentID, spec)); ack.ErrorCode != "" {
		t.Fatalf("initial start ack = %+v", ack)
	}
	stub.stopHook = func(ctx context.Context, agentID string) error {
		return errors.New("stop failed")
	}
	changed := spec
	changed.Model = "model-2"
	ack := dispatchAck(t, exec, startFrame("cmd_start_2", agentID, changed))
	if ack.ErrorCode == "" {
		t.Fatalf("start succeeded although stopping the old runtime failed: %+v", ack)
	}
	if len(stub.spawns) != 1 {
		t.Fatalf("spawns = %d after failed stop, want 1 (must not spawn a duplicate)", len(stub.spawns))
	}
}

func TestExecutorHandleStartSpecChangeWithManager(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	events := collectExecutorEvents(exec)
	const agentID = "agent-spec-manager"
	readyCount := func() int {
		return events.count(func(ev runtime.Event) bool {
			return ev.Type == runtime.EventReady && ev.AgentID == agentID
		})
	}

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: agentID,
			Runtime: "fake",
			Model:   "m1",
		},
		Token: "tok",
	}
	if ack := dispatchAck(t, exec, startFrame("cmd_start_1", agentID, spec)); ack.ErrorCode != "" {
		t.Fatalf("first start ack = %+v", ack)
	}
	waitFor(t, 5*time.Second, "first ready event", func() bool { return readyCount() == 1 })

	// Unchanged (new command id) start reuses the alive runtime: no new ready.
	if ack := dispatchAck(t, exec, startFrame("cmd_start_2", agentID, spec)); ack.ErrorCode != "" {
		t.Fatalf("duplicate start ack = %+v", ack)
	}
	time.Sleep(50 * time.Millisecond)
	if got := readyCount(); got != 1 {
		t.Fatalf("duplicate start produced %d ready events, want 1 (idempotent reuse)", got)
	}

	// Changed model restarts the runtime: a second ready event appears.
	changed := spec
	changed.Model = "m2"
	if ack := dispatchAck(t, exec, startFrame("cmd_start_3", agentID, changed)); ack.ErrorCode != "" {
		t.Fatalf("changed-model start ack = %+v", ack)
	}
	waitFor(t, 5*time.Second, "second ready event after model change", func() bool { return readyCount() == 2 })

	// Session change restarts too.
	sessionChanged := changed
	sessionChanged.SessionID = "sess-new"
	if ack := dispatchAck(t, exec, startFrame("cmd_start_4", agentID, sessionChanged)); ack.ErrorCode != "" {
		t.Fatalf("session-change start ack = %+v", ack)
	}
	waitFor(t, 5*time.Second, "third ready event after session change", func() bool { return readyCount() == 3 })

	// Reset session (empty after non-empty) restarts once more.
	reset := sessionChanged
	reset.SessionID = ""
	if ack := dispatchAck(t, exec, startFrame("cmd_start_5", agentID, reset)); ack.ErrorCode != "" {
		t.Fatalf("reset-session start ack = %+v", ack)
	}
	waitFor(t, 5*time.Second, "fourth ready event after reset-session", func() bool { return readyCount() == 4 })
}
