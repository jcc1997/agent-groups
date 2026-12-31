package app

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// S2 (#42): a timeout-classified turn.finished must keep the agent stalled,
// preserve the timeout lastError, and record interruptedTurnId, instead of
// silently flipping to a healthy idle. A later clean turn.finished recovers to
// idle and clears both projections.
func TestTimeoutInterruptedTurnFinishedKeepsStalledAndRecordsTurnID(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	const timeoutMsg = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "t-1"}
	waitStatus(t, env, agentID, shared.AgentRunning)

	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentStalled,
		Error: timeoutMsg, ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	}
	waitStatus(t, env, agentID, shared.AgentStalled)

	// S1's timeout-classified turn.finished (codex shape: status=interrupted).
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, TurnID: "t-1",
		Status: "interrupted", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true,
	}
	waitUntil(t, "interruptedTurnId=t-1 recorded", func() bool {
		return env.app.interruptedTurnIDFor(agentID) == "t-1"
	})

	if got := env.agent(agentID).Status; got != shared.AgentStalled {
		t.Fatalf("status after timeout turn.finished = %q, want stalled", got)
	}
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	if detail.Agent.Status != shared.AgentStalled ||
		detail.Agent.LastError != timeoutMsg ||
		detail.Agent.LastErrorKind != "timeout" ||
		detail.Agent.LastErrorCode != "TURN_TIMEOUT" ||
		detail.Agent.InterruptedTurnID != "t-1" {
		t.Fatalf("detail after timeout turn.finished = status:%q lastError:%q/%q/%q interruptedTurnId:%q, "+
			"want stalled/%q/timeout/TURN_TIMEOUT/t-1",
			detail.Agent.Status, detail.Agent.LastError, detail.Agent.LastErrorKind,
			detail.Agent.LastErrorCode, detail.Agent.InterruptedTurnID, timeoutMsg)
	}

	// A clean turn.finished recovers to idle and clears lastError +
	// interruptedTurnId so no stale id lingers.
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, TurnID: "t-2", Status: "completed",
	}
	waitStatus(t, env, agentID, shared.AgentIdle)
	waitAgentLastError(t, env, agentID, "")
	waitUntil(t, "interruptedTurnId cleared", func() bool {
		return env.app.interruptedTurnIDFor(agentID) == ""
	})
	detail, err = env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail after recovery: %v", err)
	}
	if detail.Agent.LastError != "" || detail.Agent.InterruptedTurnID != "" {
		t.Fatalf("detail after clean finish = lastError:%q interruptedTurnId:%q, want both empty",
			detail.Agent.LastError, detail.Agent.InterruptedTurnID)
	}
}

// If the preceding status=stalled event never reached the Hub (e.g. after a
// restart), the timeout-classified turn.finished must still leave a readable,
// sanitized lastError instead of an empty diagnostic.
func TestTimeoutTurnFinishedWithoutPriorStalledSynthesizesLastError(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "t-9"}
	waitStatus(t, env, agentID, shared.AgentRunning)
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, TurnID: "t-9",
		Status: "timeout", ErrorCode: "TURN_TIMEOUT",
	}
	waitUntil(t, "interruptedTurnId=t-9 recorded", func() bool {
		return env.app.interruptedTurnIDFor(agentID) == "t-9"
	})

	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	if detail.Agent.Status != shared.AgentStalled {
		t.Fatalf("status = %q, want stalled", detail.Agent.Status)
	}
	if detail.Agent.LastError == "" || detail.Agent.LastErrorKind != "timeout" ||
		detail.Agent.LastErrorCode != "TURN_TIMEOUT" {
		t.Fatalf("synthesized lastError = %q/%q/%q, want non-empty timeout/TURN_TIMEOUT",
			detail.Agent.LastError, detail.Agent.LastErrorKind, detail.Agent.LastErrorCode)
	}
}

// A plain turn.finished (no timeout classification) keeps mapping to idle.
func TestPlainTurnFinishedStillMapsToIdle(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "t-1"}
	waitStatus(t, env, agentID, shared.AgentRunning)
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: agentID, TurnID: "t-1", Status: "completed",
	}
	waitStatus(t, env, agentID, shared.AgentIdle)
	if got := env.app.interruptedTurnIDFor(agentID); got != "" {
		t.Fatalf("plain turn.finished set interruptedTurnId = %q, want empty", got)
	}
}
