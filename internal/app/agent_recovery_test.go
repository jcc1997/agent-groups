package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// I3 regressions: finite, evidence-backed error recovery with an hourly quota
// and zero side effects on every rejection (req_20261220T034101_2ece041d).

func setupErrorAgent(t *testing.T, env *appEnv, lastError string) (agentID, roomID string) {
	t.Helper()
	agentID, roomID = m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentError, "sess-err", nowString()); err != nil {
		t.Fatalf("seed error status: %v", err)
	}
	if lastError != "" {
		env.app.setLastError(agentID, lastError)
	}
	return agentID, roomID
}

func seedRecoveryAudits(t *testing.T, env *appEnv, agentID string, n int, age time.Duration) {
	t.Helper()
	at := time.Now().Add(-age).UTC().Format(time.RFC3339)
	for i := 0; i < n; i++ {
		if err := env.store.InsertAuditEntry(context.Background(), shared.AuditEntry{
			ActorID: "system", Action: "agent.reconcile_recovered", Target: agentID, Detail: "{}", CreatedAt: at,
		}); err != nil {
			t.Fatalf("seed recovery audit: %v", err)
		}
	}
}

func agentStatus(t *testing.T, env *appEnv, agentID string) string {
	t.Helper()
	ag, found, err := env.store.GetAgent(context.Background(), agentID)
	if err != nil || !found {
		t.Fatalf("get agent %s: found=%v err=%v", agentID, found, err)
	}
	return ag.Status
}

func applyStatusEvent(env *appEnv, agentID string, ev runtime.Event) {
	ev.AgentID = agentID
	env.app.applyRuntimeStatus(context.Background(), ev)
}

func TestAgentRecoveryFromRetryableTimeout(t *testing.T) {
	cases := []struct {
		name string
		ev   runtime.Event
		want string
	}{
		{"turn.finished", runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout"}, "turn.finished"},
		{"status idle", runtime.Event{Type: runtime.EventStatus, Status: shared.AgentIdle}, "status=idle"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newAppEnv(t)
			agentID, _ := setupErrorAgent(t, env, "TURN_TIMEOUT: opencode turn did not finish within 10m0s")
			applyStatusEvent(env, agentID, tc.ev)
			if got := agentStatus(t, env, agentID); got != shared.AgentIdle {
				t.Fatalf("status after %s = %q, want idle", tc.name, got)
			}
			if got := env.app.lastErrorFor(agentID); got != "" {
				t.Fatalf("lastError after recovery = %q, want cleared", got)
			}
			var detail string
			if err := env.db.QueryRow(
				`SELECT detail FROM audit_log WHERE action = 'agent.reconcile_recovered' AND target = ?`, agentID).Scan(&detail); err != nil {
				t.Fatalf("recovery audit missing: %v", err)
			}
			for _, want := range []string{`"previousStatus":"error"`, `"newStatus":"idle"`,
				`"errorClass":"retryable_turn_timeout"`, `"evidenceEvent":"` + tc.want + `"`,
				`"nodeProcessState":"not_applicable"`, `"reconcileCountInWindow":1`, `"window":"1h"`} {
				if !strings.Contains(detail, want) {
					t.Fatalf("recovery audit = %s, missing %q", detail, want)
				}
			}
		})
	}
}

func TestAgentRecoveryRejectionsHaveNoSideEffects(t *testing.T) {
	timeout := "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	baseEvent := runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout"}

	runReject := func(t *testing.T, name string, lastError string, ev runtime.Event, setup func(env *appEnv, agentID, roomID string)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			env := newAppEnv(t)
			agentID, roomID := setupErrorAgent(t, env, lastError)
			if setup != nil {
				setup(env, agentID, roomID)
			}
			before := snapshotDeliveryWorld(t, env, agentID)
			applyStatusEvent(env, agentID, ev)
			if got := agentStatus(t, env, agentID); got != shared.AgentError {
				t.Fatalf("status = %q, want error (recovery must be rejected)", got)
			}
			if after := snapshotDeliveryWorld(t, env, agentID); after != before {
				t.Fatalf("rejected recovery changed state:\nbefore=%s\nafter=%s", before, after)
			}
		})
	}

	runReject(t, "missing positive evidence", timeout,
		runtime.Event{Type: runtime.EventStatus, Status: "running"}, nil)
	runReject(t, "non-retryable error", "RUNTIME_EXIT: process gone", baseEvent, nil)
	runReject(t, "escalated timeout is excluded", "TURN_TIMEOUT_ESCALATED: too many consecutive timeouts", baseEvent, nil)
	runReject(t, "quota exhausted", timeout, baseEvent, func(env *appEnv, agentID, _ string) {
		seedRecoveryAudits(t, env, agentID, defaultAgentRecoveryPerHour, 0)
	})
	runReject(t, "in-flight delivery", timeout, baseEvent, func(env *appEnv, agentID, roomID string) {
		env.app.setInflight(agentID, roomID)
		t.Cleanup(func() { env.app.clearInflight(agentID) })
	})

	t.Run("node process not active", func(t *testing.T) {
		env := newBackpressureNodeEnv(t, 10*time.Millisecond, 20*time.Millisecond)
		gate := &queueGate{}
		agentID, _, nodeID, _ := setupBackpressureLeader(t, env, gate, "node-recovery-inactive")
		if err := env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentError, "sess-bp", nowString()); err != nil {
			t.Fatalf("seed error: %v", err)
		}
		env.app.setLastError(agentID, timeout)
		env.app.HandleNodeSnapshot(nodeID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
			m64Snap(agentID, nodewire.ProcessStateStopped, "sess-bp"),
		}})
		before := snapshotDeliveryWorld(t, env, agentID)
		applyStatusEvent(env, agentID, baseEvent)
		if got := agentStatus(t, env, agentID); got != shared.AgentError {
			t.Fatalf("status with stopped node process = %q, want error", got)
		}
		if after := snapshotDeliveryWorld(t, env, agentID); after != before {
			t.Fatalf("rejected recovery changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})
}

func TestAgentRecoveryQuotaWindow(t *testing.T) {
	env := newAppEnv(t)
	agentID, _ := setupErrorAgent(t, env, "TURN_TIMEOUT: opencode turn did not finish within 10m0s")
	// Three old reconciliations are outside the rolling window.
	seedRecoveryAudits(t, env, agentID, defaultAgentRecoveryPerHour, 2*time.Hour)
	applyStatusEvent(env, agentID, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout"})
	if got := agentStatus(t, env, agentID); got != shared.AgentIdle {
		t.Fatalf("status with only old audits = %q, want idle", got)
	}

	// A fresh process sees the recent rows in the DB (durable quota state).
	env2 := newAppEnv(t)
	agentID2, _ := setupErrorAgent(t, env2, "TURN_TIMEOUT: opencode turn did not finish within 10m0s")
	seedRecoveryAudits(t, env2, agentID2, defaultAgentRecoveryPerHour, 5*time.Minute)
	applyStatusEvent(env2, agentID2, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout"})
	if got := agentStatus(t, env2, agentID2); got != shared.AgentError {
		t.Fatalf("status with recent audits = %q, want error", got)
	}
}
