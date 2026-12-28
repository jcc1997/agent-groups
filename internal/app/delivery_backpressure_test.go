package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// newBackpressureNodeEnv builds a node-mode app whose pending-delivery
// auto-drain uses short test backoff bounds.
func newBackpressureNodeEnv(t *testing.T, base, max time.Duration) *appEnv {
	t.Helper()
	env := newAppEnvOpts(t, func(d *Deps) {
		d.Runtime = nil
		d.DeliveryWindow = 15 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 5 * time.Millisecond
		d.DeliveryPendingRetryBase = base
		d.DeliveryPendingRetryMax = max
	})
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled: nodeExecution=%v broker=%v", env.app.nodeExecution, env.app.broker)
	}
	return env
}

// queueGate is a controlled fake node: while busy every deliver ack is
// QUEUE_FULL (the runtime follow-up queue is full); once capacity is freed it
// acks success. It records every attempted seq and every accepted payload.
type queueGate struct {
	mu       sync.Mutex
	busy     bool
	attempts []int64
	accepted []nodewire.AgentDeliver
}

func (g *queueGate) setBusy(busy bool) {
	g.mu.Lock()
	g.busy = busy
	g.mu.Unlock()
}

func (g *queueGate) isBusy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.busy
}

func (g *queueGate) recordAttempt(seq int64) {
	g.mu.Lock()
	g.attempts = append(g.attempts, seq)
	g.mu.Unlock()
}

func (g *queueGate) recordAccepted(p nodewire.AgentDeliver) {
	g.mu.Lock()
	g.accepted = append(g.accepted, p)
	g.mu.Unlock()
}

func (g *queueGate) attemptSeqs() []int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]int64(nil), g.attempts...)
}

func (g *queueGate) acceptedPayloads() []nodewire.AgentDeliver {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]nodewire.AgentDeliver(nil), g.accepted...)
}

// setupBackpressureLeader places an idle leader on a live fake node whose
// deliver acks are governed by gate.
func setupBackpressureLeader(t *testing.T, env *appEnv, gate *queueGate, nodeName string) (agentID, roomID, nodeID string, conn *fakeNodeConn) {
	t.Helper()
	conn = &fakeNodeConn{}
	node := addTestNode(t, env, nodeName, `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID = m64CreateLeader(t, env)
	ctx := context.Background()
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-bp", nowString()); err != nil {
		t.Fatalf("seed idle status: %v", err)
	}
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateActive, "sess-bp"),
	}})
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentDeliver {
			if ack, ok := autoAckNodeReply(frame); ok {
				payload, _ := json.Marshal(ack)
				env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			}
			return
		}
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			t.Errorf("decode deliver frame: %v", err)
			return
		}
		gate.recordAttempt(p.Seq)
		ack := nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID, Seq: p.Seq}
		if gate.isBusy() {
			ack.ErrorCode = "QUEUE_FULL"
			ack.Error = "too many queued sends; wait for the current turn to finish"
		} else {
			ack.AppliedMode = p.Mode
			gate.recordAccepted(p)
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	return agentID, roomID, node.ID, conn
}

func deliverSeqsOf(payloads []nodewire.AgentDeliver) []int64 {
	out := make([]int64, 0, len(payloads))
	for _, p := range payloads {
		out = append(out, p.Seq)
	}
	return out
}

// TestDeliveryAutoDrainRecoversAfterTransientFailureAndUnblocksRoomSay
// covers the in-process/transport path end to end: a delivery leaves the row
// pending after transient QUEUE_FULL failures, the agent is blocked on
// NOT_CAUGHT_UP while it is unread, then capacity returns with NO new message
// and NO reconnect — auto-drain applies the same row once (no duplicate send)
// and room_say succeeds.
func TestDeliveryAutoDrainRecoversAfterTransientFailureAndUnblocksRoomSay(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 15 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 5 * time.Millisecond
		d.DeliveryPendingRetryBase = 20 * time.Millisecond
		d.DeliveryPendingRetryMax = 80 * time.Millisecond
	})
	agentID, _, roomID := env.createLeader("周")
	ctx := context.Background()
	before := env.app.bus.LastID()
	env.rt.setSendErr(shared.NewError("QUEUE_FULL", "too many queued sends; wait for the current turn to finish"))

	if _, err := env.bossText(roomID, "stop and report", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, "pending", 1)
	rowID, rowSeq := pending[0].ID, pending[0].Seq

	// Auto-drain retries while the queue is still full; the row must stay
	// pending (never failed, no delivery.failed, cursor untouched). Rows are
	// transiently `dispatched` during each wire attempt, so wait for the
	// settled pending snapshot instead of reading immediately after an attempt.
	var settled []shared.Delivery
	waitUntil(t, "multiple failed delivery attempts settled pending", func() bool {
		if env.rt.attemptsFor(agentID) < 2 {
			return false
		}
		rows := m65RowsOf(env, agentID, "pending")
		if len(rows) != 1 || rows[0].ID != rowID || !strings.Contains(rows[0].LastError, "QUEUE_FULL") {
			return false
		}
		settled = rows
		return true
	})
	if rows := settled; len(rows) != 1 || rows[0].ID != rowID || !strings.Contains(rows[0].LastError, "QUEUE_FULL") {
		t.Fatalf("pending rows while backpressured = %+v, want original row pending with QUEUE_FULL", rows)
	}
	if rows := m65RowsOf(env, agentID, "applied"); len(rows) != 0 {
		t.Fatalf("applied rows while backpressured = %+v", rows)
	}
	if rows := m65RowsOf(env, agentID, "failed"); len(rows) != 0 {
		t.Fatalf("failed rows while backpressured = %+v", rows)
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced to %d for an unapplied pending row", cur)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"still blocked"}}},
	}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("room_say with unread pending = %v, want NOT_CAUGHT_UP", toolErr)
	}

	// Capacity returns; no new message, no hello/reconnect. Auto-drain applies
	// the pending row exactly once.
	env.rt.setSendErr(nil)
	applied := m64WaitDeliveries(t, env, agentID, "applied", 1)
	if len(applied) != 1 || applied[0].ID != rowID || applied[0].Seq != rowSeq {
		t.Fatalf("applied rows = %+v, want original row %s seq %d", applied, rowID, rowSeq)
	}
	env.waitCaughtUp(agentID, roomID)
	sends := env.rt.sendsFor(agentID)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "stop and report") {
		t.Fatalf("successful sends = %+v, want exactly one envelope for the pending row", sends)
	}
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 0 {
		t.Fatalf("pending rows after drain = %+v", rows)
	}
	if rows := m65RowsOf(env, agentID, "failed"); len(rows) != 0 {
		t.Fatalf("failed rows after recovery = %+v", rows)
	}
	if evs := deliveryEventTypes(env.app, before); evs["delivery.failed"] != 0 {
		t.Fatalf("transient backpressure published delivery.failed: %v", evs)
	}

	// Once the pending delivery is applied the cursor is caught up and the
	// agent can post its reply (no permanent NOT_CAUGHT_UP deadlock).
	res, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"resumed after backpressure"}}},
	})
	if toolErr != nil {
		t.Fatalf("room_say after pending applied: %v", toolErr)
	}
	msgs, _ := res.(map[string]any)["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("room_say result messages = %v, want 1", res)
	}
}

// TestDeliveryAutoDrainPendingInSeqOrderWithoutReconnect queues several
// deliveries while the node runtime queue is full: later messages persist as
// pending rows behind seq 1 and are never sent before it succeeds. When
// capacity frees, auto-drain applies them strictly in seq order exactly once,
// with no reconnect/hello/new message.
func TestDeliveryAutoDrainPendingInSeqOrderWithoutReconnect(t *testing.T) {
	env := newBackpressureNodeEnv(t, 20*time.Millisecond, 80*time.Millisecond)
	gate := &queueGate{busy: true}
	agentID, roomID, _, conn := setupBackpressureLeader(t, env, gate, "node-bp-order")
	ctx := context.Background()

	for i, text := range []string{"m-1", "m-2", "m-3"} {
		if _, err := env.bossText(roomID, text, ""); err != nil {
			t.Fatalf("bossText %s: %v", text, err)
		}
		m64WaitDeliveries(t, env, agentID, "pending", i+1)
	}
	var pending []shared.Delivery
	waitUntil(t, "three settled pending rows", func() bool {
		rows := m65RowsOf(env, agentID, "pending")
		if len(rows) != 3 {
			return false
		}
		pending = rows
		return true
	})
	sort.Slice(pending, func(i, j int) bool { return pending[i].Seq < pending[j].Seq })
	if len(pending) != 3 || pending[0].Seq != 1 || pending[1].Seq != 2 || pending[2].Seq != 3 {
		t.Fatalf("pending rows = %+v, want seq 1,2,3", pending)
	}

	// While capacity is full only seq 1 may be attempted; later rows stay
	// pending and never overtake it.
	attempts := gate.attemptSeqs()
	if len(attempts) == 0 {
		t.Fatalf("expected seq 1 delivery attempts while backpressured")
	}
	for _, seq := range attempts {
		if seq != 1 {
			t.Fatalf("seq %d was attempted while seq 1 remained pending: attempts=%v", seq, attempts)
		}
	}
	if acc := gate.acceptedPayloads(); len(acc) != 0 {
		t.Fatalf("accepted payloads while backpressured = %+v", acc)
	}
	if rows := m65RowsOf(env, agentID, "applied"); len(rows) != 0 {
		t.Fatalf("applied rows while backpressured = %+v", rows)
	}
	if rows := m65RowsOf(env, agentID, "failed"); len(rows) != 0 {
		t.Fatalf("failed rows while backpressured = %+v", rows)
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced to %d while all rows pending", cur)
	}

	// Capacity frees (current turn ended): no reconnect, no hello, no new
	// message. Auto-drain applies seq 1 → 2 → 3 in order, once each.
	gate.setBusy(false)
	m64WaitDeliveries(t, env, agentID, "applied", 3)
	waitUntil(t, "three accepted deliveries", func() bool {
		return len(gate.acceptedPayloads()) == 3
	})
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 0 {
		t.Fatalf("pending rows after auto-drain = %+v", rows)
	}
	env.waitCaughtUp(agentID, roomID)

	accepted := gate.acceptedPayloads()
	if got := deliverSeqsOf(accepted); len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("accepted seq order = %v, want [1 2 3]", got)
	}
	for i, p := range accepted {
		want := fmt.Sprintf("m-%d", i+1)
		if !strings.Contains(p.Text, want) {
			t.Fatalf("accepted envelope %d missing %q: %q", i, want, p.Text)
		}
		for j := 1; j <= 3; j++ {
			if other := fmt.Sprintf("m-%d", j); j != i+1 && strings.Contains(p.Text, other) {
				t.Fatalf("accepted envelope %d contains %q out of order: %q", i, other, p.Text)
			}
		}
	}

	applied := m65RowsOf(env, agentID, "applied")
	if len(applied) != 3 {
		t.Fatalf("applied rows = %+v, want 3", applied)
	}
	seen := map[int64]bool{}
	for _, r := range applied {
		if r.Seq <= 0 || seen[r.Seq] {
			t.Fatalf("applied rows have duplicate/invalid seq: %+v", applied)
		}
		seen[r.Seq] = true
	}
	if rows := m65RowsOf(env, agentID, "failed"); len(rows) != 0 {
		t.Fatalf("failed rows after ordered drain = %+v", rows)
	}

	// Give any stray retry a chance to duplicate; nothing more may be sent.
	time.Sleep(150 * time.Millisecond)
	if got := len(gate.acceptedPayloads()); got != 3 {
		t.Fatalf("accepted deliveries after drain = %d, want 3 (no duplicates): %v", got, deliverSeqsOf(gate.acceptedPayloads()))
	}
	if got := len(m65RowsOf(env, agentID, "applied")); got != 3 {
		t.Fatalf("applied rows after quiescence = %d, want 3", got)
	}
	if len(conn.framesOfType(nodewire.TypeAgentDeliver)) == 0 {
		t.Fatalf("expected deliver frames through the connected node")
	}
}

// TestDeliveryAutoDrainTriggeredByTurnFinished verifies the runtime event
// trigger: with the periodic backoff far in the future, a turn.finished event
// (queue capacity freed) immediately retries and applies the pending row.
func TestDeliveryAutoDrainTriggeredByTurnFinished(t *testing.T) {
	env := newBackpressureNodeEnv(t, 5*time.Second, 10*time.Second)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, _ := setupBackpressureLeader(t, env, gate, "node-bp-kick")
	if _, err := env.bossText(roomID, "deliver after turn ended", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "pending", 1)
	// Wait for the QUEUE_FULL ack to settle the row back to pending: it is
	// briefly `dispatched` while the wire attempt is in flight.
	waitUntil(t, "first backpressured attempt settled pending", func() bool {
		rows := m65RowsOf(env, agentID, "pending")
		return len(gate.attemptSeqs()) >= 1 && len(rows) == 1 && strings.Contains(rows[0].LastError, "QUEUE_FULL")
	})
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 1 {
		t.Fatalf("pending rows = %+v, want 1", rows)
	}

	// Free capacity; the backoff timer is 5s away, so only the event can
	// trigger the retry promptly.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID) // keep the reply-contract reminder out of this test
	payload, _ := json.Marshal(nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})
	env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: "evt-turn-finished-1", Type: nodewire.TypeNodeEvent, Payload: payload})

	m64WaitDeliveries(t, env, agentID, "applied", 1)
	accepted := gate.acceptedPayloads()
	if len(accepted) != 1 || accepted[0].Seq != 1 || !strings.Contains(accepted[0].Text, "deliver after turn ended") {
		t.Fatalf("accepted payloads after turn.finished kick = %+v, want seq1 with message", accepted)
	}
}

// TestDeliveryAutoDrainFinalisesPendingForErrorAgentWithoutWaking keeps the
// terminal semantics: a pending row for an agent that became error is failed
// by replay without any deliver frame, agent.start wake, or status revival;
// the cursor does not advance.
func TestDeliveryAutoDrainFinalisesPendingForErrorAgentWithoutWaking(t *testing.T) {
	env := newBackpressureNodeEnv(t, 5*time.Second, 10*time.Second)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-bp-terminal")
	ctx := context.Background()
	if _, err := env.bossText(roomID, "do not wake error agent", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "pending", 1)
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })
	attemptsBefore := len(gate.attemptSeqs())

	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentError, "sess-bp", nowString()); err != nil {
		t.Fatalf("mark agent error: %v", err)
	}
	// Capacity is irrelevant for a terminal agent; trigger an auto-drain pass.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	payload, _ := json.Marshal(nodewire.AgentEvent{
		AgentID: agentID, Type: nodewire.EventTurnFinished, Status: "completed",
	})
	env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: "evt-terminal-turn-finished", Type: nodewire.TypeNodeEvent, Payload: payload})

	failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
	if len(failed) != 1 || !strings.Contains(failed[0].LastError, "agent is error") {
		t.Fatalf("failed rows = %+v, want one failed with 'agent is error'", failed)
	}
	if got := len(gate.attemptSeqs()); got != attemptsBefore {
		t.Fatalf("deliver frames after agent error = %d -> %d, want no send", attemptsBefore, got)
	}
	if got := len(gate.acceptedPayloads()); got != 0 {
		t.Fatalf("accepted payloads for error agent = %+v, want none", gate.acceptedPayloads())
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("error agent was auto-woken with %d hub.agent.start frames", len(starts))
	}
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 0 {
		t.Fatalf("pending rows for error agent after drain = %+v", rows)
	}
	if rows := m65RowsOf(env, agentID, "applied"); len(rows) != 0 {
		t.Fatalf("applied rows for error agent = %+v", rows)
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced to %d for failed terminal row", cur)
	}
	if ag, _, err := env.store.GetAgent(ctx, agentID); err != nil || ag.Status != shared.AgentError {
		t.Fatalf("agent status after drain = %q (%v), want error", ag.Status, err)
	}
}
