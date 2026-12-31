package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func startIdle(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	if _, err := env.app.StartAgent(context.Background(), agentID); err != nil {
		t.Fatalf("start agent %s: %v", agentID, err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)
}

func errorEventsFor(t *testing.T, env *appEnv, agentID string) []shared.AgentErrorEvent {
	t.Helper()
	events, err := env.app.ListAgentErrorEvents(context.Background(), agentID, 100)
	if err != nil {
		t.Fatalf("list error events: %v", err)
	}
	return events
}

func agentErrorNotices(t *testing.T, env *appEnv, agentID string) []shared.Notice {
	t.Helper()
	notices, err := env.store.ListNotices(context.Background(), agentID, "", 200)
	if err != nil {
		t.Fatalf("list notices: %v", err)
	}
	var out []shared.Notice
	for _, n := range notices {
		if n.Kind == "agent.error" {
			out = append(out, n)
		}
	}
	return out
}

func waitErrorEventCount(t *testing.T, env *appEnv, agentID string, n int) []shared.AgentErrorEvent {
	t.Helper()
	var out []shared.AgentErrorEvent
	waitUntil(t, "error event count", func() bool {
		out = errorEventsFor(t, env, agentID)
		return len(out) >= n
	})
	return out
}

func TestModelUnavailablePersistedAndSurvivesRestart(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	startIdle(t, env, leaderID)
	ctx := context.Background()

	// Verify existing GET /agents/{id} projections are present alongside the
	// new last-error fields.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	waitStatus(t, env, leaderID, shared.AgentRunning)
	// applyRuntimeStatus persists the running status before applyRuntimeWorking
	// fills the in-memory working projection, so wait for the projection instead
	// of reading it right after the status flips (load-time flake).
	var (
		d0  shared.AgentDetail
		err error
	)
	waitUntil(t, "agent working projection", func() bool {
		d0, err = env.app.GetAgentDetail(ctx, leaderID)
		return err == nil && d0.Agent.Working && d0.Agent.WorkingSince != ""
	})
	if err != nil || !d0.Agent.Working || d0.Agent.WorkingSince == "" {
		t.Fatalf("working projection = %+v err=%v, want workingSince", d0.Agent, err)
	}

	const modelMsg = "model test-model is not available"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
		Error: modelMsg, ErrorCode: runtime.CodeModelUnavailable,
		ErrorRetryable: false, ErrorRecoverable: false, SessionID: "sess-model",
	}
	waitStatus(t, env, leaderID, shared.AgentError)
	detail, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("agent detail: %v", err)
	}
	if detail.Agent.LastError != modelMsg || detail.Agent.LastErrorKind != "model_unavailable" ||
		detail.Agent.LastErrorCode != runtime.CodeModelUnavailable || detail.Agent.LastErrorAt == "" {
		t.Fatalf("last error projection = %q/%q/%q/%q, want model_unavailable fields",
			detail.Agent.LastError, detail.Agent.LastErrorKind, detail.Agent.LastErrorCode, detail.Agent.LastErrorAt)
	}
	if _, perr := time.Parse(time.RFC3339, detail.Agent.LastErrorAt); perr != nil {
		t.Fatalf("lastErrorAt %q is not RFC3339: %v", detail.Agent.LastErrorAt, perr)
	}

	// Simulated Hub restart: a fresh App over the same store sees persisted fields.
	rebuilt := New(Deps{Store: env.store, Runtime: env.rt, DataDir: env.dir})
	after, err := rebuilt.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("rebuilt detail: %v", err)
	}
	if after.Agent.LastError != modelMsg || after.Agent.LastErrorKind != "model_unavailable" ||
		after.Agent.LastErrorCode != runtime.CodeModelUnavailable || after.Agent.LastErrorAt == "" {
		t.Fatalf("persisted last error after rebuild = %+v", after.Agent)
	}
	if after.Agent.NodeID != detail.Agent.NodeID {
		t.Fatalf("nodeId projection changed after rebuild: %q vs %q", after.Agent.NodeID, detail.Agent.NodeID)
	}

	// Duplicate same-kind/code error events do not create a second episode.
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
		Error: modelMsg, ErrorCode: runtime.CodeModelUnavailable, SessionID: "sess-model",
	}
	waitUntil(t, "duplicate error processed", func() bool {
		evs := errorEventsFor(t, env, leaderID)
		return len(evs) == 1
	})
	time.Sleep(80 * time.Millisecond)
	if evs := errorEventsFor(t, env, leaderID); len(evs) != 1 || evs[0].Attempts != 1 {
		t.Fatalf("events after duplicate error = %+v, want one episode attempts=1", evs)
	}

	// Recovery through retry clears the persisted diagnostic.
	if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err != nil {
		t.Fatalf("retry: %v", err)
	}
	waitStatus(t, env, leaderID, shared.AgentIdle)
	cleared, err := rebuilt.GetAgentDetail(ctx, leaderID)
	if err != nil || cleared.Agent.LastError != "" || cleared.Agent.LastErrorKind != "" ||
		cleared.Agent.LastErrorCode != "" || cleared.Agent.LastErrorAt != "" {
		t.Fatalf("last error after recovery = %+v err=%v, want cleared", cleared.Agent, err)
	}
}

func TestAgentErrorNoticesRecipientsAndDedupe(t *testing.T) {
	ctx := context.Background()

	t.Run("niuma -> leader + cos, dedupe, new episode after recovery resends", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		res, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{Name: "小周", Runtime: shared.RuntimeFake, Model: "bad-model"}, shared.BossMemberID)
		if err != nil {
			t.Fatalf("create niuma: %v", err)
		}
		niumaID := res.Agent.ID
		startIdle(t, env, niumaID)

		sendErr := func() {
			env.rt.events <- runtime.Event{
				Type: runtime.EventStatus, AgentID: niumaID, Status: shared.AgentError,
				Error: "model bad-model not found", ErrorCode: runtime.CodeModelUnavailable,
			}
		}
		sendErr()
		waitStatus(t, env, niumaID, shared.AgentError)
		waitErrorEventCount(t, env, niumaID, 1)
		for name, recipient := range map[string]string{"leader": leaderID, "cos": cosID} {
			waitUntil(t, "agent.error notice for "+name, func() bool {
				return len(agentErrorNotices(t, env, recipient)) == 1
			})
			n := agentErrorNotices(t, env, recipient)[0]
			var payload map[string]any
			if err := json.Unmarshal(n.Payload, &payload); err != nil {
				t.Fatalf("notice payload: %v", err)
			}
			for _, key := range []string{"agentId", "agentName", "role", "kind", "code", "model", "runtime", "nodeId", "nodeName", "at", "message", "hint"} {
				if _, ok := payload[key]; !ok {
					t.Fatalf("notice payload missing %q: %s", key, n.Payload)
				}
			}
			if payload["agentId"] != niumaID || payload["kind"] != "model_unavailable" || payload["code"] != runtime.CodeModelUnavailable {
				t.Fatalf("notice payload = %s", n.Payload)
			}
			if !strings.Contains(payload["message"].(string), "小周") || !strings.Contains(payload["message"].(string), "bad-model") {
				t.Fatalf("notice readable message = %q", payload["message"])
			}
		}

		// Duplicate same-kind/code error does not send another notice/event.
		sendErr()
		time.Sleep(100 * time.Millisecond)
		if got := len(agentErrorNotices(t, env, leaderID)); got != 1 {
			t.Fatalf("leader notices after duplicate = %d, want 1", got)
		}
		if got := len(agentErrorNotices(t, env, cosID)); got != 1 {
			t.Fatalf("cos notices after duplicate = %d, want 1", got)
		}
		// Recover, then a new error opens a new episode and resends.
		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, niumaID); err != nil {
			t.Fatalf("retry niuma: %v", err)
		}
		waitStatus(t, env, niumaID, shared.AgentIdle)
		sendErr()
		waitStatus(t, env, niumaID, shared.AgentError)
		waitErrorEventCount(t, env, niumaID, 2)
		waitUntil(t, "resent notices", func() bool {
			return len(agentErrorNotices(t, env, leaderID)) == 2 && len(agentErrorNotices(t, env, cosID)) == 2
		})
	})

	t.Run("leader -> cos only", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model gone", ErrorCode: runtime.CodeModelUnavailable}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)
		waitUntil(t, "cos notice", func() bool { return len(agentErrorNotices(t, env, cosID)) == 1 })
		if got := len(agentErrorNotices(t, env, leaderID)); got != 0 {
			t.Fatalf("leader notices = %d, want 0", got)
		}
	})

	t.Run("cos -> no notice", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		startIdle(t, env, cosID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: cosID, Status: shared.AgentError,
			Error: "model gone", ErrorCode: runtime.CodeModelUnavailable}
		waitStatus(t, env, cosID, shared.AgentError)
		waitErrorEventCount(t, env, cosID, 1)
		time.Sleep(100 * time.Millisecond)
		for _, recipient := range []string{cosID} {
			if got := len(agentErrorNotices(t, env, recipient)); got != 0 {
				t.Fatalf("cos received %d agent.error notices, want 0", got)
			}
		}
	})
}

func TestErrorEventsRecoveryActionsAndRetrySemantics(t *testing.T) {
	ctx := context.Background()

	t.Run("switch_model + restart + reset_session + auto_reconcile", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model test-model unavailable", ErrorCode: runtime.CodeModelUnavailable, SessionID: "sess-1"}
		waitStatus(t, env, leaderID, shared.AgentError)
		events := waitErrorEventCount(t, env, leaderID, 1)
		if events[0].Attempts != 1 || events[0].Role != shared.RoleLeader || events[0].Kind != "model_unavailable" ||
			events[0].Runtime == "" || events[0].Model != "test-model" || events[0].At == "" {
			t.Fatalf("initial event fields = %+v", events[0])
		}

		// PATCH model while errored records switch_model attempt + audit from→to.
		detail, err := env.app.UpdateAgentConfigBy(ctx, shared.BossMemberID, leaderID, json.RawMessage(`{"model":"next-model"}`))
		if err != nil {
			t.Fatalf("patch model: %v", err)
		}
		if detail.Agent.Model != "next-model" {
			t.Fatalf("patched model = %q", detail.Agent.Model)
		}
		events = errorEventsFor(t, env, leaderID)
		if len(events) != 1 || events[0].RecoveryAction != recoveryActionSwitchModel || events[0].Attempts != 2 ||
			events[0].RecoveryResult != recoveryResultOK || events[0].RecoveredAt != "" {
			t.Fatalf("event after switch_model = %+v", events)
		}
		var auditDetail string
		waitUntil(t, "switch_model audit", func() bool {
			return env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'agent.switch_model' AND target = ?`, leaderID).Scan(&auditDetail) == nil
		})
		for _, want := range []string{`"fromModel":"test-model"`, `"toModel":"next-model"`, `"from"`, `"to"`} {
			if !strings.Contains(auditDetail, want) {
				t.Fatalf("switch_model audit = %s, missing %q", auditDetail, want)
			}
		}

		// restart recovers: action restart, attempts +1, recoveredAt set.
		if _, err := env.app.RestartAgent(ctx, shared.BossMemberID, leaderID); err != nil {
			t.Fatalf("restart: %v", err)
		}
		waitStatus(t, env, leaderID, shared.AgentIdle)
		events = errorEventsFor(t, env, leaderID)
		if events[0].RecoveryAction != recoveryActionRestart || events[0].Attempts != 3 ||
			events[0].RecoveryResult != recoveryResultOK || events[0].RecoveredAt == "" {
			t.Fatalf("event after restart = %+v", events[0])
		}

		// reset-session on an error agent only clears the session: status stays
		// error, lastError and the open episode are preserved (never marked ok).
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "runtime gone", ErrorCode: shared.CodeRuntimeUnavailable, SessionID: "sess-2"}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 2)
		if _, err := env.app.ResetAgentSession(ctx, shared.BossMemberID, leaderID); err != nil {
			t.Fatalf("reset session: %v", err)
		}
		if got := env.agent(leaderID).Status; got != shared.AgentError {
			t.Fatalf("status after error reset_session = %q, want error", got)
		}
		detail, err = env.app.GetAgentDetail(ctx, leaderID)
		if err != nil || detail.Agent.LastError == "" || detail.Agent.LastErrorCode != shared.CodeRuntimeUnavailable {
			t.Fatalf("lastError after error reset_session = %+v err=%v", detail.Agent, err)
		}
		events = errorEventsFor(t, env, leaderID)
		if len(events) != 2 || events[0].RecoveryAction == recoveryActionResetSession ||
			events[0].RecoveredAt != "" || events[0].Attempts != 1 {
			t.Fatalf("event after error reset_session = %+v", events)
		}
	})

	t.Run("auto reconcile records event", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "TURN_TIMEOUT: turn did not finish", ErrorCode: "TURN_TIMEOUT",
			ErrorRetryable: true, ErrorRecoverable: true, SessionID: "sess-auto"}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)
		env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "timeout", SessionID: "sess-auto"}
		waitStatus(t, env, leaderID, shared.AgentIdle)
		waitUntil(t, "auto reconcile event", func() bool {
			evs := errorEventsFor(t, env, leaderID)
			return len(evs) == 1 && evs[0].RecoveryAction == recoveryActionAutoReconcile &&
				evs[0].RecoveryResult == recoveryResultOK && evs[0].RecoveredAt != "" && evs[0].Attempts == 2
		})
	})

	t.Run("model_unavailable never auto-reconciles even with recoverable=true", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model xyz not found", ErrorCode: runtime.CodeModelUnavailable,
			ErrorRetryable: false, ErrorRecoverable: true, SessionID: "sess-m"}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)
		env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "timeout", SessionID: "sess-m"}
		time.Sleep(120 * time.Millisecond)
		if got := env.agent(leaderID).Status; got != shared.AgentError {
			t.Fatalf("status after reconcile evidence = %q, want error", got)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].Attempts != 1 || evs[0].RecoveryAction != "" {
			t.Fatalf("model_unavailable event changed by rejected reconcile: %+v", evs)
		}
	})

	t.Run("retry success and failure update attempts/lastError without duplicate notice", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model test-model unavailable", ErrorCode: runtime.CodeModelUnavailable}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)
		waitUntil(t, "cos error notice", func() bool { return len(agentErrorNotices(t, env, cosID)) == 1 })

		env.rt.setSpawnErr(leaderID, shared.NewError(runtime.CodeModelUnavailable, "model still unavailable"))
		_, rerr := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID)
		if rerr == nil {
			t.Fatalf("retry with failing spawn succeeded")
		}
		waitStatus(t, env, leaderID, shared.AgentError)
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionRetry ||
			evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" {
			t.Fatalf("event after failed retry = %+v", evs)
		}
		if got := len(agentErrorNotices(t, env, cosID)); got != 1 {
			t.Fatalf("cos notices after failed retry = %d, want 1 (no duplicate)", got)
		}
		detail, err := env.app.GetAgentDetail(ctx, leaderID)
		if err != nil || detail.Agent.LastErrorCode != runtime.CodeModelUnavailable ||
			detail.Agent.LastErrorKind != "model_unavailable" || !strings.Contains(detail.Agent.LastError, "still unavailable") {
			t.Fatalf("last error after failed retry = %+v err=%v", detail.Agent, err)
		}

		env.rt.setSpawnErr(leaderID, nil)
		detail, err = env.app.RetryAgent(ctx, shared.BossMemberID, leaderID)
		if err != nil || detail.Agent.Status != shared.AgentIdle {
			t.Fatalf("retry success: status=%q err=%v", detail.Agent.Status, err)
		}
		evs = errorEventsFor(t, env, leaderID)
		if evs[0].Attempts != 3 || evs[0].RecoveryAction != recoveryActionRetry ||
			evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt == "" {
			t.Fatalf("event after successful retry = %+v", evs[0])
		}
	})
}

func TestRetryAgentStates(t *testing.T) {
	ctx := context.Background()
	t.Run("stopped starts", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		if _, err := env.app.StopAgent(ctx, leaderID); err != nil {
			t.Fatalf("stop: %v", err)
		}
		waitStatus(t, env, leaderID, shared.AgentStopped)
		before := env.rt.spawnCountFor(leaderID)
		detail, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID)
		if err != nil || detail.Agent.Status != shared.AgentIdle {
			t.Fatalf("retry stopped: status=%q err=%v", detail.Agent.Status, err)
		}
		if env.rt.spawnCountFor(leaderID) != before+1 {
			t.Fatalf("stopped retry did not spawn")
		}
	})

	t.Run("idle unreplied enqueues one reminder delivery", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.app.turnsMu.Lock()
		env.app.turns[leaderID] = &turnState{last: &shared.LastTurn{Status: turnStatusDeliveredNoReply, At: nowString()}}
		env.app.turnsMu.Unlock()
		env.app.turnsMu.Lock()
		env.app.turns[leaderID].lastRemind = time.Now().Add(-11 * time.Minute)
		env.app.turns[leaderID].reminded = false
		env.app.turnsMu.Unlock()
		before := len(env.rt.sendsFor(leaderID))
		detail, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID)
		if err != nil || detail.Agent.ID != leaderID {
			t.Fatalf("retry unreplied: err=%v detail=%+v", err, detail.Agent)
		}
		// Consecutive retry of the same unreplied lastTurn is idempotent.
		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err != nil {
			t.Fatalf("duplicate retry unreplied: %v", err)
		}
		sends := env.waitSends(leaderID, before+1)
		if len(sends) < before+1 || !strings.Contains(sends[len(sends)-1].text, "room_say") {
			t.Fatalf("reminder sends = %+v, want one room_say reminder", sends)
		}
		// The turn ending without a reply must not immediately enqueue the
		// automatic reminder a second time after the cooldown expired.
		env.app.turnFinished(ctx, leaderID)
		time.Sleep(150 * time.Millisecond)
		if got := len(env.rt.sendsFor(leaderID)); got != before+1 {
			t.Fatalf("reminder sends after retry = %d, want exactly %d", got, before+1)
		}
	})

	t.Run("idle replied returns conflict", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.app.turnsMu.Lock()
		env.app.turns[leaderID] = &turnState{last: &shared.LastTurn{Status: turnStatusReplied, At: nowString()}}
		env.app.turnsMu.Unlock()
		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err == nil {
			t.Fatalf("retry replied idle succeeded, want explicit error")
		}
	})

	t.Run("running returns explicit error without spawning", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
		waitStatus(t, env, leaderID, shared.AgentRunning)
		before := env.rt.spawnCountFor(leaderID)
		_, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID)
		if err == nil {
			t.Fatalf("retry running succeeded, want explicit error")
		}
		if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeConflict {
			t.Fatalf("retry running error = %v, want CONFLICT", err)
		}
		if env.rt.spawnCountFor(leaderID) != before || env.agent(leaderID).Status != shared.AgentRunning {
			t.Fatalf("running retry triggered side effects")
		}
	})
}

func TestMessagesToErrorAgentDeadLetterWithoutRetryLoop(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("周")
	startIdle(t, env, leaderID)
	env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
		Error: "model test-model unavailable", ErrorCode: runtime.CodeModelUnavailable}
	waitStatus(t, env, leaderID, shared.AgentError)

	if _, err := env.bossText(roomID, "hello error agent", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	failed := m64WaitDeliveries(t, env, leaderID, "failed", 1)
	if len(failed) != 1 || failed[0].FailureClass != deliveryFailureAbandoned.String() {
		t.Fatalf("failed deliveries = %+v, want one abandoned row", failed)
	}
	attempts := failed[0].Attempts
	time.Sleep(250 * time.Millisecond)
	rows, err := env.store.ListDeliveriesByStatus(ctx, "failed", 100)
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	for _, r := range rows {
		if r.AgentID == leaderID && r.Attempts != attempts {
			t.Fatalf("delivery attempts grew while agent error: %d -> %d", attempts, r.Attempts)
		}
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("sends to error agent = %+v, want none", sends)
	}
}
