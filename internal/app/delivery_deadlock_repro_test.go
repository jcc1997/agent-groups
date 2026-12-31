package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// TestDeliveryDeadlockAfterTurnTimeoutErrorRepro is the deterministic
// end-to-end regression for the production deadlock in
// req_20261220T034101_2ece041d + req_20261220T105937_f0906d49.
// I1+I2+I3 are in:
// the chain below must now recover without a manual agent_start or site switch.
//
// Chain exercised here (test env only):
//
//  1. A boss message arrives while the agent's long turn occupies the
//     node: QUEUE_FULL leaves the delivery row pending and room_say is
//     NOT_CAUGHT_UP (cursor does not move).
//  2. A retryable TURN_TIMEOUT error event is injected as status=error, and
//     the hub persists agent status `error` (lastError = "TURN_TIMEOUT: ...").
//  3. The turn finishes and queue capacity frees. turn.finished is positive
//     evidence, so I3 reconciles error -> idle (Node active, no in-flight
//     delivery, timeout class, hourly quota).
//  4. The pending row is delivered, the cursor advances, and room_say works.
func TestDeliveryDeadlockAfterTurnTimeoutErrorRepro(t *testing.T) {
	env := newBackpressureNodeEnv(t, 20*time.Millisecond, 80*time.Millisecond)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-deadlock-repro")
	ctx := context.Background()

	// 1) Long turn in progress: boss message stays pending (QUEUE_FULL),
	// cursor untouched, room_say gated.
	if _, err := env.bossText(roomID, "blocked on long turn", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, "pending", 1)
	rowID := pending[0].ID
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor = %d while pending, want 0", cur)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"blocked"}}},
	}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("room_say while pending = %v, want NOT_CAUGHT_UP", toolErr)
	}

	// 2) Retryable TURN_TIMEOUT error event with explicit recoverable
	// classification flips the hub agent status to error.
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "error",
		Error: "TURN_TIMEOUT: opencode turn did not finish within 10m0s", SessionID: "sess-repro",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	})
	waitUntil(t, "agent status error after TURN_TIMEOUT", func() bool {
		ag, found, err := env.store.GetAgent(ctx, agentID)
		return err == nil && found && ag.Status == shared.AgentError
	})

	// 3) Turn ends and capacity frees. The pending row may be delivered or (if
	// the drain won the race with the injected error) dead-lettered; both
	// resolve the message. turn.finished/idle are positive evidence, so I3 must
	// reconcile error -> idle.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed", SessionID: "sess-repro",
	})
	waitUntil(t, "pending delivery resolved", func() bool {
		return len(m65RowsOf(env, agentID, "pending")) == 0 && len(m65RowsOf(env, agentID, "dispatched")) == 0
	})
	// Give the idle evidence one clean shot after the drain released the
	// per-agent delivery lock.
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "idle", SessionID: "sess-repro",
	})
	waitUntil(t, "agent recovered from timeout error", func() bool {
		ag, found, err := env.store.GetAgent(ctx, agentID)
		return err == nil && found && ag.Status == shared.AgentIdle
	})
	if got := env.app.lastErrorFor(agentID); got != "" {
		t.Fatalf("lastError after recovery = %q, want cleared", got)
	}
	if applied, failed := m65RowsOf(env, agentID, "applied"), m65RowsOf(env, agentID, "failed"); len(applied)+len(failed) != 1 ||
		(len(applied) == 1 && applied[0].ID != rowID) || (len(failed) == 1 && failed[0].ID != rowID) {
		t.Fatalf("delivery outcome applied=%+v failed=%+v, want the original row %s resolved", applied, failed, rowID)
	}
	// An applied row advances the cursor in the same transaction as the
	// terminal write, but a dead-lettered row (the other legal outcome here)
	// is finalised first and only then writes the resolved watermark
	// (failDeliveryRow: FinalizeDeliveryFailureCAS -> failure notice/audit ->
	// advanceResolvedWatermarkLocked). Under load the row can leave
	// pending/dispatched before the watermark is visible, so wait for the
	// caught-up position (cursor or resolved watermark) instead of sampling
	// once right after the row check.
	waitUntil(t, "caught-up seq (cursor or resolved watermark) >= 1", func() bool {
		return env.app.caughtUpSeq(ctx, agentID, roomID) >= 1
	})
	if got := env.app.caughtUpSeq(ctx, agentID, roomID); got < 1 {
		t.Fatalf("caught-up seq = %d, want >= 1 (cursor or resolved watermark)", got)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("error agent auto-woken with %d hub.agent.start frames, want 0", len(starts))
	}

	// 4) room_read works, and room_say succeeds without a manual agent_start or
	// site switch: the whole deadlock chain is gone.
	if _, toolErr := env.callTool(agentID, "room_read", map[string]any{
		"roomId": roomID, "limit": 10,
	}); toolErr != nil {
		t.Fatalf("room_read: %v", toolErr)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"recovered"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after recovery = %v, want success", toolErr)
	}
}

func sendNodeEvent(t *testing.T, env *appEnv, nodeID string, ev nodewire.AgentEvent) {
	t.Helper()
	payload, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal node event: %v", err)
	}
	env.app.HandleNodeFrame(nodeID, nodewire.Frame{
		ID: "evt-" + string(ev.Type) + "-" + ev.Status, Type: nodewire.TypeNodeEvent, Payload: payload,
	})
}

// TestDeliveryDeadlockCutByRetryableTimeoutClassification pins the hub half of
// the C fix (req_20261220T034101_2ece041d): once the node classifies a
// retryable TURN_TIMEOUT as the recoverable `stalled` status instead of
// terminal `error`, the pending delivery is applied, the cursor catches up and
// room_say succeeds without a manual agent_start or site switch.
//
// The red→green proof for the classification itself lives at its source in
// internal/runtime (TestSupervisorRetryableTurnTimeoutIsStalledNotError and
// TestDSHRetryableTimeoutKeepsAgentRecoverable): this app-level harness injects
// already-translated node events, so it cannot observe the supervisor change.
func TestDeliveryDeadlockCutByRetryableTimeoutClassification(t *testing.T) {
	env := newBackpressureNodeEnv(t, 20*time.Millisecond, 80*time.Millisecond)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, _ := setupBackpressureLeader(t, env, gate, "node-deadlock-stalled")
	ctx := context.Background()

	// Long turn in progress: the boss message is pending (QUEUE_FULL).
	if _, err := env.bossText(roomID, "blocked on long turn", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	_ = m64WaitDeliveries(t, env, agentID, "pending", 1)
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })

	// Fixed source classification: retryable TURN_TIMEOUT → stalled, not error.
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "stalled",
		Error: "TURN_TIMEOUT: opencode turn did not finish within 10m0s",
	})
	waitUntil(t, "agent stalled after retryable TURN_TIMEOUT", func() bool {
		ag, found, err := env.store.GetAgent(ctx, agentID)
		return err == nil && found && ag.Status == shared.AgentStalled
	})

	// Turn ends: capacity frees and the pending row drains on turn.finished.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})

	_ = m64WaitDeliveries(t, env, agentID, "applied", 1)
	waitUntil(t, "cursor caught up after applied delivery", func() bool {
		cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID)
		return cur >= 1
	})
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"unblocked"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after recovery = %v, want success", toolErr)
	}
}
