package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// Regression for T5a review M1: reconcile recovery's SSE agent.status must not
// carry the stale old lastError fields after the DB row was cleared.
func TestAutoReconcileSSEClearsLastErrorFields(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	startIdle(t, env, leaderID)
	env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
		Error: "TURN_TIMEOUT: turn did not finish", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true, SessionID: "sess-sse"}
	waitStatus(t, env, leaderID, shared.AgentError)
	waitErrorEventCount(t, env, leaderID, 1)

	_, ch, cancel := env.app.Bus().Subscribe(env.app.Bus().LastID(), 32)
	defer cancel()
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "timeout", SessionID: "sess-sse"}
	waitStatus(t, env, leaderID, shared.AgentIdle)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type != "agent.status" {
				continue
			}
			var payload struct {
				Agent  shared.Agent `json:"agent"`
				Reason string       `json:"reason"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				t.Fatalf("decode agent.status: %v", err)
			}
			if payload.Reason != "reconcile.recovered" {
				continue
			}
			if payload.Agent.LastError != "" || payload.Agent.LastErrorKind != "" ||
				payload.Agent.LastErrorCode != "" || payload.Agent.LastErrorAt != "" {
				t.Fatalf("reconcile SSE carried stale lastError fields: %+v", payload.Agent)
			}
			return
		case <-deadline:
			t.Fatalf("timed out waiting for reconcile.recovered SSE")
		}
	}
}

// Regression for T5a review M2: reset_session marks recovered/ok only after a
// real wasRunning restart succeeds; an error status remains error and keeps
// lastError, and a failed restart leaves the episode unresolved/failed.
func TestResetSessionRecoverySemantics(t *testing.T) {
	ctx := context.Background()

	t.Run("error reset does not clear lastError or mark recovered", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model test-model unavailable", ErrorCode: runtime.CodeModelUnavailable}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)

		detail, err := env.app.ResetAgentSession(ctx, shared.BossMemberID, leaderID)
		if err != nil {
			t.Fatalf("reset error agent: %v", err)
		}
		if detail.Agent.Status != shared.AgentError || detail.Agent.LastError == "" ||
			detail.Agent.LastErrorCode != runtime.CodeModelUnavailable {
			t.Fatalf("error reset detail = %+v", detail.Agent)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].RecoveryAction == recoveryActionResetSession ||
			evs[0].RecoveredAt != "" || evs[0].Attempts != 1 {
			t.Fatalf("error reset event = %+v", evs)
		}
	})

	t.Run("wasRunning restart success records reset_session ok", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model test-model unavailable", ErrorCode: runtime.CodeModelUnavailable}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)
		// Simulate a running agent whose error episode is still open.
		if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("set idle: %v", err)
		}

		detail, err := env.app.ResetAgentSession(ctx, shared.BossMemberID, leaderID)
		if err != nil || detail.Agent.Status != shared.AgentIdle || detail.Agent.LastError != "" {
			t.Fatalf("reset wasRunning success: status=%q lastError=%q err=%v", detail.Agent.Status, detail.Agent.LastError, err)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].RecoveryAction != recoveryActionResetSession ||
			evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt == "" || evs[0].Attempts != 2 {
			t.Fatalf("reset wasRunning success event = %+v", evs)
		}
	})

	t.Run("wasRunning restart failure records failed and keeps episode open", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		leaderID, _, _ := env.createLeader("周")
		startIdle(t, env, leaderID)
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: leaderID, Status: shared.AgentError,
			Error: "model test-model unavailable", ErrorCode: runtime.CodeModelUnavailable}
		waitStatus(t, env, leaderID, shared.AgentError)
		waitErrorEventCount(t, env, leaderID, 1)
		waitUntil(t, "initial cos notice", func() bool { return len(agentErrorNotices(t, env, cosID)) == 1 })
		if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("set idle: %v", err)
		}
		env.rt.setSpawnErr(leaderID, shared.NewError(shared.CodeRuntimeUnavailable, "node offline"))

		_, err := env.app.ResetAgentSession(ctx, shared.BossMemberID, leaderID)
		if err == nil {
			t.Fatalf("reset wasRunning with failing spawn succeeded")
		}
		if got := env.agent(leaderID).Status; got != shared.AgentError {
			t.Fatalf("status after failed reset restart = %q, want error", got)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].RecoveryAction != recoveryActionResetSession ||
			evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" || evs[0].Attempts != 2 {
			t.Fatalf("failed reset restart event = %+v", evs)
		}
		detail, derr := env.app.GetAgentDetail(ctx, leaderID)
		if derr != nil || detail.Agent.LastErrorCode != shared.CodeRuntimeUnavailable {
			t.Fatalf("lastError after failed reset restart = %+v err=%v", detail.Agent, derr)
		}
		if got := len(agentErrorNotices(t, env, cosID)); got != 1 {
			t.Fatalf("cos notices after failed reset restart = %d, want 1", got)
		}
	})
}

// Regression for T5a review M3: an error retry/restart pre-start failure must
// restore status=error, publish, keep a single episode/Notice even when the
// new code differs, and never create an episode for a stopped never-errored
// agent.
func TestRecoveryPreStartFailureSemantics(t *testing.T) {
	ctx := context.Background()

	t.Run("error retry pre-start failure restores error with one episode/notice", func(t *testing.T) {
		env := newNodeModeEnv(t)
		cosID, _ := env.seedCoS()
		node := addTestNode(t, env, "node-pre-fail", fakeCaps, nil)
		env.app.SetLocalNodeID(node.ID)
		created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake, NodeID: node.ID})
		if err != nil {
			t.Fatalf("create leader: %v", err)
		}
		leaderID := created.Agent.ID
		if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentError, "sess-pre", nowString()); err != nil {
			t.Fatalf("seed error status: %v", err)
		}
		env.app.recordErrorEpisode(ctx, leaderID, "model test-model unavailable", runtime.CodeModelUnavailable)
		waitUntil(t, "initial notice", func() bool { return len(agentErrorNotices(t, env, cosID)) == 1 })
		// Remove the runtime capability: validateNodeForStart fails with a
		// different explicit code (RUNTIME_UNAVAILABLE) before Spawn.
		if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
			Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
			Capabilities: json.RawMessage(`{"runtimes":[{"id":"dsh"}]}`),
		}); err != nil {
			t.Fatalf("refresh node capabilities: %v", err)
		}

		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err == nil {
			t.Fatalf("retry with unavailable runtime succeeded")
		}
		if got := env.agent(leaderID).Status; got != shared.AgentError {
			t.Fatalf("status after pre-start failure = %q, want error", got)
		}
		detail, derr := env.app.GetAgentDetail(ctx, leaderID)
		if derr != nil || detail.Agent.LastErrorKind != "runtime_unavailable" ||
			detail.Agent.LastErrorCode != shared.CodeRuntimeUnavailable {
			t.Fatalf("lastError after pre-start failure = %+v err=%v", detail.Agent, derr)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionRetry ||
			evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" {
			t.Fatalf("event after pre-start failure = %+v", evs)
		}
		if got := len(agentErrorNotices(t, env, cosID)); got != 1 {
			t.Fatalf("cos notices after pre-start failure = %d, want 1", got)
		}
	})

	t.Run("stopped never-error pre-start failure creates no episode/notice", func(t *testing.T) {
		env := newNodeModeEnv(t)
		cosID, _ := env.seedCoS()
		node := addTestNode(t, env, "node-stopped-fail", fakeCaps, nil)
		env.app.SetLocalNodeID(node.ID)
		created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake, NodeID: node.ID})
		if err != nil {
			t.Fatalf("create leader: %v", err)
		}
		agentID := created.Agent.ID
		if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("seed stopped status: %v", err)
		}
		if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
			Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
			Capabilities: json.RawMessage(`{"runtimes":[{"id":"dsh"}]}`),
		}); err != nil {
			t.Fatalf("refresh node capabilities: %v", err)
		}
		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, agentID); err == nil {
			t.Fatalf("retry stopped with unavailable runtime succeeded")
		}
		if got := env.agent(agentID).Status; got != shared.AgentStopped {
			t.Fatalf("status after stopped pre-start failure = %q, want stopped", got)
		}
		if evs := errorEventsFor(t, env, agentID); len(evs) != 0 {
			t.Fatalf("stopped pre-start failure created events: %+v", evs)
		}
		if got := len(agentErrorNotices(t, env, cosID)); got != 0 {
			t.Fatalf("stopped pre-start failure created %d notices, want 0", got)
		}
		detail, derr := env.app.GetAgentDetail(ctx, agentID)
		if derr != nil || detail.Agent.LastError != "" {
			t.Fatalf("stopped pre-start failure lastError = %+v err=%v", detail.Agent, derr)
		}
	})
}
