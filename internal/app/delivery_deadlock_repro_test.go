package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// TestDeliveryDeadlockAfterTurnTimeoutErrorRepro is a deterministic,
// characterization repro of the production deadlock in
// req_20261220T034101_2ece041d + req_20261220T105937_f0906d49 (see
// docs/engineering/delivery-deadlock-investigation.md for the desired
// semantics, the failing pre-fix run, and the fix candidates).
//
// Chain pinned here (all on the 822331c baseline, test env only):
//
//  1. A boss message arrives while the agent's long turn occupies the
//     node: QUEUE_FULL leaves the delivery row pending and room_say is
//     NOT_CAUGHT_UP (cursor does not move).
//  2. The turn exceeds its budget: the runtime reports a *retryable*
//     TURN_TIMEOUT error event, translated to status=error, and the hub
//     persists agent status `error` (lastError = "TURN_TIMEOUT: ...").
//  3. The turn finishes and queue capacity frees, but nothing reconciles
//     error -> idle: agent status stays `error` (turn.finished and a
//     later status=idle are both rejected by the state machine).
//  4. Auto-drain then finalises the pending row `failed` with
//     "agent is error: TURN_TIMEOUT: ..." without sending it; the cursor
//     never advances and no message is accepted by the node.
//  5. room_read succeeds but does not advance the cursor, so room_say
//     keeps returning NOT_CAUGHT_UP. The only recoveries today are a
//     manual agent_start plus a site re-entry that re-queues the
//     seq>cursor backlog as fresh rows.
//
// Desired future assertions (fix candidates in the investigation doc):
// after step 3 the agent auto-recovers to a runnable status when the node
// process is idle, the pending row is applied instead of terminally
// failed (or re-queued), the cursor catches up, and room_say succeeds
// without manual start / site switch.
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
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "blocked"}},
	}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("room_say while pending = %v, want NOT_CAUGHT_UP", toolErr)
	}

	// 2) Retryable TURN_TIMEOUT (opencode inactivity budget) flips the
	// hub agent status to error.
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "error",
		Error: "TURN_TIMEOUT: opencode turn did not finish within 10m0s",
	})
	waitUntil(t, "agent status error after TURN_TIMEOUT", func() bool {
		ag, found, err := env.store.GetAgent(ctx, agentID)
		return err == nil && found && ag.Status == shared.AgentError
	})

	// 3) Turn ends, capacity frees, node reports finished + idle. The
	// hub status machine rejects error -> idle, so the agent stays
	// error even though the node process is idle.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "idle",
	})

	// 4) Auto-drain finalises the pending row as failed (never sent),
	// cursor stays behind, node accepts nothing, agent is not revived.
	failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
	if len(failed) != 1 || failed[0].ID != rowID ||
		!strings.Contains(failed[0].LastError, "agent is error") ||
		!strings.Contains(failed[0].LastError, "TURN_TIMEOUT") {
		t.Fatalf("failed rows = %+v, want original row failed with agent-is-error TURN_TIMEOUT", failed)
	}
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 0 {
		t.Fatalf("pending rows after terminal drain = %+v, want 0", rows)
	}
	if rows := m65RowsOf(env, agentID, "applied"); len(rows) != 0 {
		t.Fatalf("applied rows = %+v, want 0 (message never delivered)", rows)
	}
	if got := gate.acceptedPayloads(); len(got) != 0 {
		t.Fatalf("accepted payloads = %+v, want none", got)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("error agent auto-woken with %d hub.agent.start frames, want 0", len(starts))
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor = %d after failed row, want 0 (deadlock predicate)", cur)
	}
	if ag, found, err := env.store.GetAgent(ctx, agentID); err != nil || !found || ag.Status != shared.AgentError {
		t.Fatalf("agent status after turn.finished+idle = %q founded=%v err=%v, want error (no auto-recovery)", ag.Status, found, err)
	}

	// 5) room_read works but does not unblock room_say: reading is not
	// delivery, and the gate keys on cursor < latest.
	if _, toolErr := env.callTool(agentID, "room_read", map[string]any{
		"roomId": roomID, "limit": 10,
	}); toolErr != nil {
		t.Fatalf("room_read: %v", toolErr)
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor = %d after room_read, want 0 (read does not advance)", cur)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "still blocked"}},
	}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("room_say after room_read = %v, want NOT_CAUGHT_UP (deadlock)", toolErr)
	}
}

func sendNodeEvent(t *testing.T, env *appEnv, nodeID string, ev nodewire.AgentEvent) {
	t.Helper()
	payload, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal node event: %v", err)
	}
	env.app.HandleNodeFrame(nodeID, nodewire.Frame{
		ID: "evt-" + ev.Type + "-" + ev.Status, Type: nodewire.TypeNodeEvent, Payload: payload,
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
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "unblocked"}},
	}); toolErr != nil {
		t.Fatalf("room_say after recovery = %v, want success", toolErr)
	}
}
