package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// F2 I1/I4 regressions: terminal failure classification, retry budget ->
// dead-letter, visibility/audit and manual requeue of the original row
// (req_20261220T034101_2ece041d).

func newDeadLetterEnv(t *testing.T, mutate func(*Deps)) *appEnv {
	t.Helper()
	env := newAppEnvOpts(t, func(d *Deps) {
		d.Runtime = nil
		d.DeliveryWindow = 15 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 5 * time.Millisecond
		d.DeliveryPendingRetryBase = 10 * time.Millisecond
		d.DeliveryPendingRetryMax = 20 * time.Millisecond
		d.DeliveryBackpressureMaxAttempts = 2
		d.DeliveryBackpressureMaxAge = time.Hour
		d.DeliveryTransportMaxAttempts = 100
		d.DeliveryTransportMaxAge = 24 * time.Hour
		if mutate != nil {
			mutate(d)
		}
	})
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled: nodeExecution=%v broker=%v", env.app.nodeExecution, env.app.broker)
	}
	return env
}

type deadLetterFixture struct {
	env     *appEnv
	agentID string
	roomID  string
	nodeID  string
	rowID   string
	rowSeq  int64
	gate    *queueGate
	conn    *fakeNodeConn
}

// setupDeadLettered drives one QUEUE_FULL delivery until the retry budget is
// exhausted and the row becomes an abandoned dead-letter.
func setupDeadLettered(t *testing.T, mutate func(*Deps)) *deadLetterFixture {
	t.Helper()
	env := newDeadLetterEnv(t, mutate)
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-dead-letter")
	if _, err := env.bossText(roomID, "dead-letter me", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, "pending", 1)
	rowID, rowSeq := pending[0].ID, pending[0].Seq
	failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
	if len(failed) != 1 || failed[0].ID != rowID {
		t.Fatalf("failed rows = %+v, want the original row %s", failed, rowID)
	}
	if failed[0].FailureClass != deliveryFailureAbandoned.String() {
		t.Fatalf("failure class = %q, want abandoned (%+v)", failed[0].FailureClass, failed[0])
	}
	// The status write lands before the visibility/audit writes: wait for both
	// audits so a following snapshot cannot race a late audit row.
	waitAuditAtLeast(t, env, "delivery.dead_lettered", agentID, 1)
	waitAuditAtLeast(t, env, "delivery.failed", agentID, 1)
	return &deadLetterFixture{env: env, agentID: agentID, roomID: roomID, nodeID: nodeID,
		rowID: rowID, rowSeq: rowSeq, gate: gate, conn: conn}
}

// waitAuditAtLeast waits until audit_log has at least want rows for action +
// target. failDeliveryRow writes the terminal status before its audits, so
// tests must not snapshot between those writes.
func waitAuditAtLeast(t *testing.T, env *appEnv, action, target string, want int) {
	t.Helper()
	waitUntil(t, "audit "+action+" for "+target, func() bool {
		var n int
		if err := env.db.QueryRow(
			`SELECT count(*) FROM audit_log WHERE action = ? AND target = ?`, action, target).Scan(&n); err != nil {
			return false
		}
		return n >= want
	})
}

// snapshotDeliveryWorld serialises the tables the requeue contract must not
// touch on a rejected call.
func snapshotDeliveryWorld(t *testing.T, env *appEnv, agentID string) string {
	t.Helper()
	read := func(q string, args ...any) string {
		var s string
		if err := env.db.QueryRow(q, args...).Scan(&s); err != nil {
			t.Fatalf("snapshot query: %v", err)
		}
		return s
	}
	return strings.Join([]string{
		read(`SELECT status || '|' || COALESCE(session_id,'') || '|' || updated_at FROM agents WHERE id = ?`, agentID),
		read(`SELECT COALESCE(group_concat(id || '|' || status || '|' || attempts || '|' || COALESCE(last_error,'') || '|' || COALESCE(failure_class,''), ';'), '') FROM (SELECT * FROM deliveries ORDER BY id)`),
		read(`SELECT COALESCE(group_concat(member_id || '|' || scope || '|' || last_seq, ';'), '') FROM (SELECT * FROM cursors ORDER BY member_id, scope)`),
		read(`SELECT COALESCE(group_concat(id || '|' || status, ';'), '') FROM (SELECT * FROM notices ORDER BY id)`),
		read(`SELECT COALESCE(group_concat(id || '|' || action || '|' || COALESCE(target,'') || '|' || detail, ';'), '') FROM (SELECT * FROM audit_log ORDER BY id)`),
	}, "\n")
}

func TestDeliveryFailureClassification(t *testing.T) {
	cases := []struct {
		name   string
		status string
		err    string
		want   deliveryFailureClass
	}{
		{"stopped is deferred", shared.AgentStopped, "agent is stopped", deliveryFailureDeferred},
		{"archived is abandoned", shared.AgentArchived, "agent is archived", deliveryFailureAbandoned},
		{"error with timeout is abandoned", shared.AgentError, "agent is error: TURN_TIMEOUT: opencode turn did not finish", deliveryFailureAbandoned},
		{"error without timeout is deferred", shared.AgentError, "agent is error: RUNTIME_EXIT: process gone", deliveryFailureDeferred},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyAgentTerminalFailure(tc.status, tc.err); got != tc.want {
				t.Fatalf("classifyAgentTerminalFailure(%q,%q) = %q, want %q", tc.status, tc.err, got, tc.want)
			}
		})
	}

	if got := deliveryRetryClassFor("QUEUE_FULL: queue is full"); got != deliveryRetryBackpressure {
		t.Fatalf("QUEUE_FULL class = %q, want backpressure", got)
	}
	if got := deliveryRetryClassFor("NODE_OFFLINE: node disconnected"); got != deliveryRetryTransport {
		t.Fatalf("NODE_OFFLINE class = %q, want transport", got)
	}
	if got := deliveryRetryClassFor(""); got != deliveryRetryTransport {
		t.Fatalf("unknown class = %q, want transport", got)
	}
}

func TestDeliveryRetryBudgetPerClass(t *testing.T) {
	env := newDeadLetterEnv(t, nil)
	now := time.Now()
	base := shared.Delivery{CreatedAt: now.Format(time.RFC3339), Attempts: 2}

	backpressure := base
	backpressure.LastError = "QUEUE_FULL: too many queued sends"
	if exhausted, _ := env.app.deliveryBudgetExhausted(backpressure, now); !exhausted {
		t.Fatalf("backpressure row at %d attempts should be exhausted", backpressure.Attempts)
	}
	transport := base
	transport.LastError = "NODE_OFFLINE: node disconnected"
	if exhausted, reason := env.app.deliveryBudgetExhausted(transport, now); exhausted {
		t.Fatalf("transport row at %d attempts must not be exhausted yet: %s", transport.Attempts, reason)
	}
	old := transport
	old.CreatedAt = now.Add(-25 * time.Hour).Format(time.RFC3339)
	if exhausted, _ := env.app.deliveryBudgetExhausted(old, now); !exhausted {
		t.Fatalf("transport row older than 24h should be exhausted")
	}
}

func TestDeliveryDeadLetterOnBudgetExhaustion(t *testing.T) {
	f := setupDeadLettered(t, nil)
	failed := m65RowsOf(f.env, f.agentID, "failed")
	if len(failed) != 1 || !strings.Contains(failed[0].LastError, "retry budget exhausted") {
		t.Fatalf("failed rows = %+v, want one budget-exhausted dead-letter", failed)
	}
	if pending := m65RowsOf(f.env, f.agentID, "pending"); len(pending) != 0 {
		t.Fatalf("pending rows after dead-letter = %+v, want none", pending)
	}

	var detail string
	if err := f.env.db.QueryRow(
		`SELECT detail FROM audit_log WHERE action = 'delivery.dead_lettered' AND target = ? ORDER BY id DESC LIMIT 1`,
		f.agentID).Scan(&detail); err != nil {
		t.Fatalf("dead-letter audit missing: %v", err)
	}
	for _, want := range []string{f.rowID, `"attempts":2`, `"failureClass":"abandoned"`, "messageIds"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("dead-letter audit detail = %s, missing %q", detail, want)
		}
	}

	// The row is not retried any more: attempts stay frozen.
	attempts := failed[0].Attempts
	time.Sleep(120 * time.Millisecond)
	again := m65RowsOf(f.env, f.agentID, "failed")
	if len(again) != 1 || again[0].Attempts != attempts {
		t.Fatalf("dead-letter row kept retrying: before=%d after=%+v", attempts, again)
	}
}

func TestDeliveryRequeueDeadLetterDeliversOriginalRow(t *testing.T) {
	f := setupDeadLettered(t, nil)
	secID, _ := f.env.seedSecretary()
	f.gate.setBusy(false)

	if _, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{
		"deliveryId": f.rowID, "reason": "dead-letter recovery regression",
	}); toolErr != nil {
		t.Fatalf("delivery_requeue: %v", toolErr)
	}

	applied := m64WaitDeliveries(t, f.env, f.agentID, "applied", 1)
	if len(applied) != 1 || applied[0].ID != f.rowID || applied[0].Seq != f.rowSeq {
		t.Fatalf("applied rows = %+v, want original row %s seq %d", applied, f.rowID, f.rowSeq)
	}
	accepted := f.gate.acceptedPayloads()
	if len(accepted) != 1 || accepted[0].DeliveryID != f.rowID || accepted[0].Seq != f.rowSeq {
		t.Fatalf("node accepted = %+v, want original delivery id/seq", accepted)
	}
	waitUntil(t, "cursor advances after requeued delivery", func() bool {
		cur, _ := f.env.store.CursorGet(context.Background(), f.agentID, "room:"+f.roomID)
		return cur >= 1
	})
	var n int
	if err := f.env.db.QueryRow(
		`SELECT count(*) FROM audit_log WHERE action = 'delivery.requeued_manual' AND target = ?`, f.agentID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("requeued_manual audit count = %d err=%v, want 1", n, err)
	}
}

func TestDeliveryRequeueRejectionsHaveNoSideEffects(t *testing.T) {
	t.Run("non-secretary caller", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		before := snapshotDeliveryWorld(t, f.env, f.agentID)
		_, toolErr := f.env.callTool(f.agentID, "delivery_requeue", map[string]any{"deliveryId": f.rowID})
		if toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
			t.Fatalf("requeue by leader = %v, want TOOL_FORBIDDEN", toolErr)
		}
		if after := snapshotDeliveryWorld(t, f.env, f.agentID); after != before {
			t.Fatalf("rejected requeue changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("unknown delivery", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		secID, _ := f.env.seedSecretary()
		before := snapshotDeliveryWorld(t, f.env, f.agentID)
		_, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": "dlv_missing"})
		if toolErr == nil || toolErr.Code != shared.CodeNotFound {
			t.Fatalf("unknown delivery = %v, want NOT_FOUND", toolErr)
		}
		if after := snapshotDeliveryWorld(t, f.env, f.agentID); after != before {
			t.Fatalf("rejected requeue changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("not failed", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		secID, _ := f.env.seedSecretary()
		pending, err := f.env.store.InsertDeliveryWithSeq(context.Background(), shared.Delivery{
			ID: "dlv-synthetic-pending", AgentID: f.agentID, RoomID: f.roomID, MessageIDs: "[]",
			RequestedMode: "followup", Status: shared.DeliveryPending, CreatedAt: nowString(),
		})
		if err != nil {
			t.Fatalf("insert pending row: %v", err)
		}
		before := snapshotDeliveryWorld(t, f.env, f.agentID)
		_, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": pending.ID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("requeue pending = %v, want CONFLICT", toolErr)
		}
		if after := snapshotDeliveryWorld(t, f.env, f.agentID); after != before {
			t.Fatalf("rejected requeue changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("deferred is not a dead-letter", func(t *testing.T) {
		env := newDeadLetterEnv(t, nil)
		gate := &queueGate{busy: true}
		agentID, roomID, _, _ := setupBackpressureLeader(t, env, gate, "node-deferred")
		ctx := context.Background()
		if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("stop agent: %v", err)
		}
		if _, err := env.bossText(roomID, "agent stopped", ""); err != nil {
			t.Fatalf("bossText: %v", err)
		}
		failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
		if failed[0].FailureClass != deliveryFailureDeferred.String() {
			t.Fatalf("class = %q, want deferred", failed[0].FailureClass)
		}
		waitAuditAtLeast(t, env, "delivery.failed", agentID, 1)
		secID, _ := env.seedSecretary()
		before := snapshotDeliveryWorld(t, env, agentID)
		_, toolErr := env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": failed[0].ID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("requeue deferred = %v, want CONFLICT", toolErr)
		}
		if after := snapshotDeliveryWorld(t, env, agentID); after != before {
			t.Fatalf("rejected requeue changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("agent not runnable", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		secID, _ := f.env.seedSecretary()
		ctx := context.Background()
		if err := f.env.store.UpdateAgentStatus(ctx, f.agentID, shared.AgentError, "sess-bp", nowString()); err != nil {
			t.Fatalf("set agent error: %v", err)
		}
		before := snapshotDeliveryWorld(t, f.env, f.agentID)
		_, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": f.rowID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("requeue to error agent = %v, want CONFLICT", toolErr)
		}
		if after := snapshotDeliveryWorld(t, f.env, f.agentID); after != before {
			t.Fatalf("rejected requeue changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})
}
