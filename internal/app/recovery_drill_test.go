package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// CP1 recovery drill (003 direction review item 1; req_20261220T034101_2ece041d,
// req_20261220T105937_f0906d49): verify the three paths after the C fix on the
// #48 candidate, in the isolated test environment only (never ~/.agent-groups):
//
//  1. normal: one turn completes, delivery applied, cursor advances;
//  2. retryable timeout: TURN_TIMEOUT classifies the agent as recoverable
//     `stalled` (not terminal error), the pending row is not finalized, and
//     after turn.finished/idle it is applied automatically, the cursor advances
//     and room_say works;
//  3. true terminal: a non-retryable error still ends in `error`, is never
//     auto-recovered, and keeps its diagnostic (the manual path is documented
//     in docs/engineering/recovery-drill-2026-12-21.md).
//
// Every path records trigger -> received -> processed -> next action and must
// finish within the declared recovery deadline below.
const recoveryDrillDeadline = 30 * time.Second

type drillMark struct {
	at     time.Duration
	stage  string
	detail string
}

type drillTimeline struct {
	t       *testing.T
	started time.Time
	marks   []drillMark
}

func newDrillTimeline(t *testing.T) *drillTimeline {
	t.Helper()
	return &drillTimeline{t: t, started: time.Now()}
}

// mark records one of the four drill moments. The declared deadline is fixed
// before the run (recoveryDrillDeadline), never adjusted afterwards.
func (d *drillTimeline) mark(stage, format string, args ...any) time.Duration {
	at := time.Since(d.started)
	detail := fmt.Sprintf(format, args...)
	d.marks = append(d.marks, drillMark{at: at, stage: stage, detail: detail})
	d.t.Logf("drill %-9s +%s  %s", stage, at.Round(time.Millisecond), detail)
	return at
}

// requireDeadline fails with the full timeline when recovery took longer than
// the declared limit.
func (d *drillTimeline) requireDeadline() {
	d.t.Helper()
	if len(d.marks) == 0 {
		d.t.Fatalf("drill recorded no marks")
	}
	total := d.marks[len(d.marks)-1].at
	if total > recoveryDrillDeadline {
		var b strings.Builder
		for _, m := range d.marks {
			fmt.Fprintf(&b, "\n  +%s %s: %s", m.at.Round(time.Millisecond), m.stage, m.detail)
		}
		d.t.Fatalf("recovery took %s, declared deadline %s%s", total, recoveryDrillDeadline, b.String())
	}
}

// requireNoDuplicateEffects pins the "no duplicate side effects" drill
// assertion: exactly one delivery row was accepted by the node, once.
func requireNoDuplicateEffects(t *testing.T, gate *queueGate, applied []shared.Delivery) {
	t.Helper()
	accepted := gate.acceptedPayloads()
	if len(accepted) != 1 || len(applied) != 1 {
		t.Fatalf("duplicate delivery side effect: accepted=%+v applied=%+v, want exactly 1 each", accepted, applied)
	}
	if accepted[0].DeliveryID != applied[0].ID || accepted[0].Seq != applied[0].Seq {
		t.Fatalf("accepted %s/seq%d != applied %s/seq%d",
			accepted[0].DeliveryID, accepted[0].Seq, applied[0].ID, applied[0].Seq)
	}
}

// requireNoReorder pins "no reordering": accepted seqs strictly increase.
func requireNoReorder(t *testing.T, gate *queueGate) {
	t.Helper()
	seqs := gate.attemptSeqs()
	for i := 1; i < len(seqs); i++ {
		if seqs[i] < seqs[i-1] {
			t.Fatalf("delivery attempts out of order: %v", seqs)
		}
	}
}

// TestRecoveryDrillNormalPath is path 1: an idle agent receives one message,
// the delivery is applied once and the cursor advances.
func TestRecoveryDrillNormalPath(t *testing.T) {
	line := newDrillTimeline(t)
	env := newBackpressureNodeEnv(t, 20*time.Millisecond, 80*time.Millisecond)
	gate := &queueGate{}
	agentID, roomID, nodeID, _ := setupBackpressureLeader(t, env, gate, "node-drill-normal")
	ctx := context.Background()

	line.mark("trigger", "boss message to an idle agent")
	if _, err := env.bossText(roomID, "drill normal path", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	waitUntil(t, "node receives the delivery", func() bool { return len(gate.attemptSeqs()) >= 1 })
	line.mark("received", "node got deliver seq %v", gate.attemptSeqs())

	applied := m64WaitDeliveries(t, env, agentID, "applied", 1)
	waitUntil(t, "cursor advances", func() bool {
		cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID)
		return cur >= 1
	})
	cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID)
	line.mark("processed", "delivery %s applied, cursor=%d", applied[0].ID, cur)

	// Next action: the agent can take the next message (turn finished, idle).
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "idle",
	})
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "normal path next action"}},
	}); toolErr != nil {
		t.Fatalf("room_say on the normal path = %v, want success", toolErr)
	}
	line.mark("next action", "room_say accepted after the turn finished")

	requireNoDuplicateEffects(t, gate, applied)
	requireNoReorder(t, gate)
	line.requireDeadline()
}

// TestRecoveryDrillRetryableTimeoutPath is path 2: a retryable TURN_TIMEOUT must
// be recoverable (`stalled`), not terminal. The pending row stays pending and is
// applied after turn.finished without any manual agent_start or site switch.
func TestRecoveryDrillRetryableTimeoutPath(t *testing.T) {
	line := newDrillTimeline(t)
	env := newBackpressureNodeEnv(t, 20*time.Millisecond, 80*time.Millisecond)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-drill-timeout")
	ctx := context.Background()

	// Long turn in progress: the message stays pending and the cursor does not move.
	if _, err := env.bossText(roomID, "blocked on a long turn", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, "pending", 1)
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor = %d while pending, want 0", cur)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "blocked"}},
	}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("room_say while pending = %v, want NOT_CAUGHT_UP", toolErr)
	}

	// Trigger: the C-fixed supervisor classifies a retryable TURN_TIMEOUT as
	// `stalled` and forwards the explicit error classification.
	line.mark("trigger", "retryable TURN_TIMEOUT injected (C classification: stalled)")
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "stalled",
		Error:     "TURN_TIMEOUT: opencode turn did not finish within 10m0s",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	})
	waitUntil(t, "agent stalled after retryable TURN_TIMEOUT", func() bool {
		ag, found, err := env.store.GetAgent(ctx, agentID)
		return err == nil && found && ag.Status == shared.AgentStalled
	})
	line.mark("received", "agent status=stalled persisted (not error); pending row %s kept", pending[0].ID)

	// Capacity frees and the turn ends: the pending row drains on turn.finished.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})
	applied := m64WaitDeliveries(t, env, agentID, "applied", 1)
	waitUntil(t, "cursor advances", func() bool {
		cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID)
		return cur >= 1
	})
	cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID)
	line.mark("processed", "delivery %s applied automatically, cursor=%d", applied[0].ID, cur)

	// Next action: speak again in the same room, no manual rescue.
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "text": "unblocked"}},
	}); toolErr != nil {
		t.Fatalf("room_say after recovery = %v, want success", toolErr)
	}
	line.mark("next action", "room_say accepted without agent_start or site switch")

	ag, _, _ := env.store.GetAgent(ctx, agentID)
	if ag.Status == shared.AgentError {
		t.Fatalf("agent stayed terminal error after a retryable timeout")
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("agent auto-woken with %d hub.agent.start frames, want 0", len(starts))
	}
	requireNoDuplicateEffects(t, gate, applied)
	requireNoReorder(t, gate)
	line.requireDeadline()
}

// TestRecoveryDrillTerminalErrorPath is path 3: a non-retryable error is a true
// terminal state. Positive idle evidence must not recover it, and the
// diagnostic must survive (no swallowed error). The manual path is documented.
func TestRecoveryDrillTerminalErrorPath(t *testing.T) {
	line := newDrillTimeline(t)
	env := newBackpressureNodeEnv(t, 20*time.Millisecond, 80*time.Millisecond)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-drill-terminal")
	ctx := context.Background()

	if _, err := env.bossText(roomID, "will hit a true terminal error", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	_ = m64WaitDeliveries(t, env, agentID, "pending", 1)
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })

	line.mark("trigger", "non-retryable RUNTIME_EXIT injected (true terminal)")
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "error",
		Error:     "RUNTIME_EXIT: process exited unexpectedly",
		ErrorCode: "RUNTIME_EXIT", ErrorRetryable: false, ErrorRecoverable: false,
	})
	waitUntil(t, "agent in terminal error", func() bool {
		ag, found, err := env.store.GetAgent(ctx, agentID)
		return err == nil && found && ag.Status == shared.AgentError
	})
	if got := env.app.lastErrorFor(agentID); !strings.Contains(got, "RUNTIME_EXIT") {
		t.Fatalf("terminal error swallowed: lastError = %q, want the RUNTIME_EXIT diagnostic", got)
	}
	line.mark("received", "agent status=error, lastError keeps RUNTIME_EXIT")

	failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
	line.mark("processed", "delivery %s retained failed (%s): %s",
		failed[0].ID, failed[0].FailureClass, failed[0].LastError)

	// Positive evidence (turn finished, idle) must NOT undo a true terminal error.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventStatus, Status: "idle",
	})
	ag, _, _ := env.store.GetAgent(ctx, agentID)
	if ag.Status != shared.AgentError {
		t.Fatalf("terminal error auto-recovered to %q, want error", ag.Status)
	}
	if got := env.app.lastErrorFor(agentID); !strings.Contains(got, "RUNTIME_EXIT") {
		t.Fatalf("terminal error cleared by idle evidence: lastError = %q", got)
	}
	count, err := env.store.CountAuditEntries(ctx, "agent.reconcile_recovered", agentID,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339))
	if err != nil || count != 0 {
		t.Fatalf("reconcile_recovered audits = %d err=%v, want 0 for a true terminal error", count, err)
	}

	// The message is not lost: the failed row still references it and the room
	// keeps the message for a manual retry (agent_start + resend/requeue).
	page, perr := env.app.ListMessagesPage(ctx, roomID, "", 0, 20)
	if perr != nil || len(page.Messages) != 1 {
		t.Fatalf("room messages after terminal error = %d err=%v, want the original message kept", len(page.Messages), perr)
	}
	if !strings.Contains(failed[0].MessageIDs, page.Messages[0].ID) {
		t.Fatalf("failed delivery %s lost message %s", failed[0].MessageIDs, page.Messages[0].ID)
	}
	line.mark("next action", "manual path only (documented): agent_start, then resend or delivery_requeue if dead-lettered")

	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("terminal error agent auto-started with %d frames, want 0", len(starts))
	}
	requireNoReorder(t, gate)
	line.requireDeadline()
}
