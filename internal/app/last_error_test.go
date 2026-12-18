package app

import (
	"context"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func waitAgentLastError(t *testing.T, env *appEnv, agentID, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := env.app.lastErrorFor(agentID); got == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("agent %s lastError = %q, want %q", agentID, env.app.lastErrorFor(agentID), want)
}

// TestLastErrorKeptWhileErrorSurvivesTurnFinishedAndClearedOnRecovery is the
// regression for the TURN_TIMEOUT diagnostic disappearing: the adapter emits
// status=error (hub persists status=error + lastError) and then
// turn.finished/turn.end, which maps to idle. error -> idle is not a valid
// transition, so the agent stays error and lastError must survive; only a
// transition the store actually persisted into running/idle clears it.
func TestLastErrorKeptWhileErrorSurvivesTurnFinishedAndClearedOnRecovery(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	const errMsg = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError, Error: errMsg,
	}
	waitStatus(t, env, agentID, shared.AgentError)
	waitAgentLastError(t, env, agentID, errMsg)
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil || detail.Agent.LastError != errMsg {
		t.Fatalf("detail.Agent.LastError = %q err=%v, want %q", detail.Agent.LastError, err, errMsg)
	}

	// The adapter's turn.finished/turn.end maps to idle. The transition is
	// rejected because the persisted status is error; the reason must stay.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "timeout"}
	time.Sleep(100 * time.Millisecond)
	if got := env.agent(agentID).Status; got != shared.AgentError {
		t.Fatalf("status after turn.finished while error = %q, want error", got)
	}
	if got := env.app.lastErrorFor(agentID); got != errMsg {
		t.Fatalf("lastError after rejected turn.finished = %q, want preserved %q", got, errMsg)
	}
	detail, err = env.app.GetAgentDetail(ctx, agentID)
	if err != nil || detail.Agent.LastError != errMsg {
		t.Fatalf("detail.Agent.LastError after turn.finished = %q err=%v, want %q", detail.Agent.LastError, err, errMsg)
	}

	// A successful transition to running clears the diagnostic. Simulate the
	// recovery path error -> starting (persisted by StartAgent) + a running
	// runtime event.
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentStarting, "", nowString()); err != nil {
		t.Fatalf("persist starting: %v", err)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
	waitStatus(t, env, agentID, shared.AgentRunning)
	waitAgentLastError(t, env, agentID, "")
	detail, err = env.app.GetAgentDetail(ctx, agentID)
	if err != nil || detail.Agent.LastError != "" {
		t.Fatalf("detail.Agent.LastError after transition to running = %q err=%v, want empty", detail.Agent.LastError, err)
	}

	// Error again, then recover normally through StartAgent: error -> starting
	// -> ready/idle is a successful persisted transition and clears lastError.
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError, Error: errMsg,
	}
	waitStatus(t, env, agentID, shared.AgentError)
	waitAgentLastError(t, env, agentID, errMsg)

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("recover start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)
	waitAgentLastError(t, env, agentID, "")
	detail, err = env.app.GetAgentDetail(ctx, agentID)
	if err != nil || detail.Agent.LastError != "" {
		t.Fatalf("detail.Agent.LastError after recovery to idle = %q err=%v, want empty", detail.Agent.LastError, err)
	}
}
