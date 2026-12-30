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
//
// Review fix: recoverability is decided ONLY by the explicit classification
// recorded on the current error event (code/retryable/recoverable/session),
// never by string-matching TURN_TIMEOUT in the error text and never by falling
// back to old dead-letter rows.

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

// seedRecoverableTimeoutClass records the explicit classification the
// supervisor attaches to a recoverable TURN_TIMEOUT error.
func seedRecoverableTimeoutClass(env *appEnv, agentID, sessionID string) {
	env.app.recordAgentErrorClass(agentID, runtime.Event{
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true, SessionID: sessionID,
	}, sessionID)
}

func seedRecoverableTimeoutAgent(t *testing.T, env *appEnv, lastError, sessionID string) string {
	t.Helper()
	agentID, _ := setupErrorAgent(t, env, lastError)
	seedRecoverableTimeoutClass(env, agentID, sessionID)
	return agentID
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
	const timeout = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	cases := []struct {
		name string
		ev   runtime.Event
		want string
	}{
		{"turn.finished", runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-err"}, "turn.finished"},
		{"status idle", runtime.Event{Type: runtime.EventStatus, Status: shared.AgentIdle, SessionID: "sess-err"}, "status=idle"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newAppEnv(t)
			agentID := seedRecoverableTimeoutAgent(t, env, timeout, "sess-err")
			applyStatusEvent(env, agentID, tc.ev)
			if got := agentStatus(t, env, agentID); got != shared.AgentIdle {
				t.Fatalf("status after %s = %q, want idle", tc.name, got)
			}
			if got := env.app.lastErrorFor(agentID); got != "" {
				t.Fatalf("lastError after recovery = %q, want cleared", got)
			}
			if _, ok := env.app.agentErrorClassFor(agentID); ok {
				t.Fatalf("error classification not cleared after recovery")
			}
			var detail string
			if err := env.db.QueryRow(
				`SELECT detail FROM audit_log WHERE action = 'agent.reconcile_recovered' AND target = ?`, agentID).Scan(&detail); err != nil {
				t.Fatalf("recovery audit missing: %v", err)
			}
			for _, want := range []string{`"previousStatus":"error"`, `"newStatus":"idle"`,
				`"errorClass":"retryable_turn_timeout"`, `"errorCode":"TURN_TIMEOUT"`, `"errorSessionId":"sess-err"`,
				`"evidenceEvent":"` + tc.want + `"`,
				`"nodeProcessState":"not_applicable"`, `"reconcileCountInWindow":1`, `"window":"1h"`} {
				if !strings.Contains(detail, want) {
					t.Fatalf("recovery audit = %s, missing %q", detail, want)
				}
			}
		})
	}
}

// TestAgentRecoveryExplicitRecoverableRecordedOnErrorEvent drives the real
// runtime-event entry point: entering error records the explicit classification
// (code/retryable/recoverable/session) from the event, and the same-session
// turn.finished recovers + audits; the classification is cleared afterwards.
func TestAgentRecoveryExplicitRecoverableRecordedOnErrorEvent(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	const errMsg = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError,
		Error: errMsg, SessionID: "sess-explicit",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	}
	waitStatus(t, env, agentID, shared.AgentError)
	var class agentErrorClass
	var ok bool
	waitUntil(t, "recoverable error class recorded", func() bool {
		class, ok = env.app.agentErrorClassFor(agentID)
		return ok
	})
	if class.Code != "TURN_TIMEOUT" || !class.Retryable || !class.Recoverable || class.SessionID != "sess-explicit" {
		t.Fatalf("recorded error class = %+v ok=%v, want TURN_TIMEOUT/true/true/sess-explicit", class, ok)
	}
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, Status: "timeout", SessionID: "sess-explicit",
	}
	waitStatus(t, env, agentID, shared.AgentIdle)
	waitAgentLastError(t, env, agentID, "")
	// clearLastError clears the class after the lastError DB write, so poll
	// instead of asserting immediately once the in-memory lastError is gone.
	waitUntil(t, "error class cleared after recovery to idle", func() bool {
		_, ok := env.app.agentErrorClassFor(agentID)
		return !ok
	})
	var detail string
	waitUntil(t, "recovery audit written", func() bool {
		return env.db.QueryRow(
			`SELECT detail FROM audit_log WHERE action = 'agent.reconcile_recovered' AND target = ?`, agentID).Scan(&detail) == nil
	})
	for _, want := range []string{`"errorCode":"TURN_TIMEOUT"`, `"errorSessionId":"sess-explicit"`, `"evidenceEvent":"turn.finished"`} {
		if !strings.Contains(detail, want) {
			t.Fatalf("recovery audit = %s, missing %q", detail, want)
		}
	}
}

func TestAgentRecoveryRejectionsHaveNoSideEffects(t *testing.T) {
	timeout := "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	baseEvent := runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-err"}

	runReject := func(t *testing.T, name string, lastError string, class *runtime.Event, ev runtime.Event, setup func(env *appEnv, agentID, roomID string)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			env := newAppEnv(t)
			agentID, roomID := setupErrorAgent(t, env, lastError)
			if class != nil {
				env.app.recordAgentErrorClass(agentID, *class, class.SessionID)
			}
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

	recoverable := &runtime.Event{ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true, SessionID: "sess-err"}
	nonRetryable := &runtime.Event{ErrorCode: "TURN_TIMEOUT", ErrorRetryable: false, ErrorRecoverable: false, SessionID: "sess-err"}
	escalated := &runtime.Event{ErrorCode: "TURN_TIMEOUT_ESCALATED", ErrorRetryable: true, ErrorRecoverable: false, SessionID: "sess-err"}

	runReject(t, "missing positive evidence", timeout, recoverable,
		runtime.Event{Type: runtime.EventStatus, Status: "running", SessionID: "sess-err"}, nil)
	runReject(t, "non-retryable TURN_TIMEOUT explicit classification", "TURN_TIMEOUT: hard timeout", nonRetryable, baseEvent, nil)
	runReject(t, "text-only TURN_TIMEOUT without classification", timeout, nil, baseEvent, nil)
	runReject(t, "escalated timeout is excluded", "TURN_TIMEOUT_ESCALATED: too many consecutive timeouts", escalated, baseEvent, nil)
	runReject(t, "quota exhausted", timeout, recoverable, baseEvent, func(env *appEnv, agentID, _ string) {
		seedRecoveryAudits(t, env, agentID, defaultAgentRecoveryPerHour, 0)
	})
	runReject(t, "in-flight delivery", timeout, recoverable, baseEvent, func(env *appEnv, agentID, roomID string) {
		env.app.setInflight(agentID, roomID)
		t.Cleanup(func() { env.app.clearInflight(agentID) })
	})

	t.Run("legacy abandoned dead-letter TURN_TIMEOUT text is not evidence", func(t *testing.T) {
		env := newAppEnv(t)
		agentID, roomID := setupErrorAgent(t, env, "") // no current error text/classification
		row := insertDeliveryRow(t, env, agentID, roomID, []string{"msg-legacy"}, shared.DeliveryFailed, deliveryFailureAbandoned.String())
		if _, err := env.db.Exec(`UPDATE deliveries SET last_error = ? WHERE id = ?`, timeout, row.ID); err != nil {
			t.Fatalf("seed legacy dead-letter error: %v", err)
		}
		before := snapshotDeliveryWorld(t, env, agentID)
		applyStatusEvent(env, agentID, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout"})
		if got := agentStatus(t, env, agentID); got != shared.AgentError {
			t.Fatalf("status with only old dead-letter TURN_TIMEOUT text = %q, want error", got)
		}
		if after := snapshotDeliveryWorld(t, env, agentID); after != before {
			t.Fatalf("rejected recovery changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})

	t.Run("cross-session old error is rejected and clears stale classification", func(t *testing.T) {
		env := newAppEnv(t)
		agentID := seedRecoverableTimeoutAgent(t, env, timeout, "sess-old")
		before := snapshotDeliveryWorld(t, env, agentID)
		applyStatusEvent(env, agentID, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-new"})
		if got := agentStatus(t, env, agentID); got != shared.AgentError {
			t.Fatalf("status after cross-session evidence = %q, want error", got)
		}
		if after := snapshotDeliveryWorld(t, env, agentID); after != before {
			t.Fatalf("cross-session rejection changed state:\nbefore=%s\nafter=%s", before, after)
		}
		if _, ok := env.app.agentErrorClassFor(agentID); ok {
			t.Fatalf("stale error classification was not cleared on new session")
		}
		// Even a later event carrying the old session cannot reuse the cleared class.
		applyStatusEvent(env, agentID, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-old"})
		if got := agentStatus(t, env, agentID); got != shared.AgentError {
			t.Fatalf("status after cleared-class recovery attempt = %q, want error", got)
		}
	})

	t.Run("node process not active", func(t *testing.T) {
		env := newBackpressureNodeEnv(t, 10*time.Millisecond, 20*time.Millisecond)
		gate := &queueGate{}
		agentID, _, nodeID, _ := setupBackpressureLeader(t, env, gate, "node-recovery-inactive")
		if err := env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentError, "sess-bp", nowString()); err != nil {
			t.Fatalf("seed error: %v", err)
		}
		env.app.setLastError(agentID, timeout)
		seedRecoverableTimeoutClass(env, agentID, "sess-bp")
		env.app.HandleNodeSnapshot(nodeID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
			m64Snap(agentID, nodewire.ProcessStateStopped, "sess-bp"),
		}})
		before := snapshotDeliveryWorld(t, env, agentID)
		applyStatusEvent(env, agentID, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-bp"})
		if got := agentStatus(t, env, agentID); got != shared.AgentError {
			t.Fatalf("status with stopped node process = %q, want error", got)
		}
		if after := snapshotDeliveryWorld(t, env, agentID); after != before {
			t.Fatalf("rejected recovery changed state:\nbefore=%s\nafter=%s", before, after)
		}
	})
}

// TestReviewNonretryableTimeout is the PR #48 review counter-example 3:
// the supervisor classifies a retryable=false TURN_TIMEOUT as a terminal
// error whose text still starts with "TURN_TIMEOUT". The Hub must NOT recover
// it on turn.finished/status=idle; only the explicit classification counts.
func TestReviewNonretryableTimeout(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	const errMsg = "TURN_TIMEOUT: hard timeout"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError,
		Error: errMsg, SessionID: "sess-hard",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: false, ErrorRecoverable: false,
	}
	waitStatus(t, env, agentID, shared.AgentError)
	waitAgentLastError(t, env, agentID, errMsg)
	var class agentErrorClass
	var ok bool
	waitUntil(t, "non-retryable error class recorded", func() bool {
		class, ok = env.app.agentErrorClassFor(agentID)
		return ok
	})
	if class.Recoverable || class.Retryable || class.Code != "TURN_TIMEOUT" || class.SessionID != "sess-hard" {
		t.Fatalf("recorded non-retryable class = %+v ok=%v, want TURN_TIMEOUT/non-retryable/non-recoverable/sess-hard", class, ok)
	}

	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, Status: "timeout", SessionID: "sess-hard",
	}
	time.Sleep(100 * time.Millisecond)
	if got := env.agent(agentID).Status; got != shared.AgentError {
		t.Fatalf("status after turn.finished on non-retryable TURN_TIMEOUT = %q, want error", got)
	}
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentIdle, SessionID: "sess-hard",
	}
	time.Sleep(100 * time.Millisecond)
	if got := env.agent(agentID).Status; got != shared.AgentError {
		t.Fatalf("status after idle evidence on non-retryable TURN_TIMEOUT = %q, want error", got)
	}
	if got := env.app.lastErrorFor(agentID); got != errMsg {
		t.Fatalf("lastError after rejected recovery = %q, want preserved %q", got, errMsg)
	}
	var audits int
	if err := env.db.QueryRow(
		`SELECT COUNT(*) FROM audit_log WHERE action = 'agent.reconcile_recovered' AND target = ?`, agentID).Scan(&audits); err != nil {
		t.Fatalf("count recovery audits: %v", err)
	}
	if audits != 0 {
		t.Fatalf("non-retryable TURN_TIMEOUT wrote %d reconcile recovery audits, want 0", audits)
	}
}

func TestAgentRecoveryQuotaWindow(t *testing.T) {
	env := newAppEnv(t)
	agentID := seedRecoverableTimeoutAgent(t, env, "TURN_TIMEOUT: opencode turn did not finish within 10m0s", "sess-err")
	// Three old reconciliations are outside the rolling window.
	seedRecoveryAudits(t, env, agentID, defaultAgentRecoveryPerHour, 2*time.Hour)
	applyStatusEvent(env, agentID, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-err"})
	if got := agentStatus(t, env, agentID); got != shared.AgentIdle {
		t.Fatalf("status with only old audits = %q, want idle", got)
	}

	// A fresh process sees the recent rows in the DB (durable quota state).
	env2 := newAppEnv(t)
	agentID2 := seedRecoverableTimeoutAgent(t, env2, "TURN_TIMEOUT: opencode turn did not finish within 10m0s", "sess-err")
	seedRecoveryAudits(t, env2, agentID2, defaultAgentRecoveryPerHour, 5*time.Minute)
	applyStatusEvent(env2, agentID2, runtime.Event{Type: runtime.EventTurnFinished, Status: "timeout", SessionID: "sess-err"})
	if got := agentStatus(t, env2, agentID2); got != shared.AgentError {
		t.Fatalf("status with recent audits = %q, want error", got)
	}
}
