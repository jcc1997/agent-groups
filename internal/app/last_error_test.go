package app

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

// TestLastErrorPreservedOnRejectedTurnFinishedAndClearedOnRecovery is the
// regression for the TURN_TIMEOUT diagnostic lifetime: a non-recoverable error
// survives a rejected turn.finished, while a retryable TURN_TIMEOUT is
// reconciled error->idle by I3 (positive evidence) and clears the diagnostic.
func TestLastErrorPreservedOnRejectedTurnFinishedAndClearedOnRecovery(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)

	// A non-recoverable error is not reconciled: turn.finished is rejected and
	// the diagnostic must survive.
	const hardErr = "RUNTIME_EXIT: process gone"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError, Error: hardErr,
	}
	waitStatus(t, env, agentID, shared.AgentError)
	waitAgentLastError(t, env, agentID, hardErr)
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "error"}
	time.Sleep(100 * time.Millisecond)
	if got := env.agent(agentID).Status; got != shared.AgentError {
		t.Fatalf("status after turn.finished while error = %q, want error", got)
	}
	if got := env.app.lastErrorFor(agentID); got != hardErr {
		t.Fatalf("lastError after rejected turn.finished = %q, want preserved %q", got, hardErr)
	}

	// A retryable TURN_TIMEOUT with positive evidence (and explicit runtime
	// classification) is recovered by I3 and the diagnostic is cleared by the
	// persisted error->idle transition.
	const errMsg = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	retryableErr := runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError,
		Error: errMsg, SessionID: "sess-last-error",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	}
	env.rt.events <- retryableErr
	waitStatus(t, env, agentID, shared.AgentError)
	waitAgentLastError(t, env, agentID, errMsg)
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "timeout", SessionID: "sess-last-error"}
	waitStatus(t, env, agentID, shared.AgentIdle)
	waitAgentLastError(t, env, agentID, "")
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil || detail.Agent.LastError != "" {
		t.Fatalf("detail.Agent.LastError after I3 recovery = %q err=%v, want empty", detail.Agent.LastError, err)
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
	env.rt.events <- retryableErr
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

// TestErrorMessagesTruncateOnRuneBoundary covers CODE-12: long diagnostics are
// capped at 4000 runes (not bytes) without splitting multi-byte characters on
// the lastError, error-episode and recovery-failure paths.
func TestErrorMessagesTruncateOnRuneBoundary(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, _ := env.createLeader("周")
	ctx := context.Background()

	longCJK := strings.Repeat("错", 5000)
	env.app.setLastErrorWithCode(agentID, longCJK, "")
	got := env.app.lastErrorFor(agentID)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 4000 {
		t.Fatalf("lastError runes=%d valid=%v, want 4000 valid runes",
			utf8.RuneCountInString(got), utf8.ValidString(got))
	}

	ev, ok := env.app.recordErrorEpisode(ctx, agentID, longCJK, "TURN_TIMEOUT")
	if !ok {
		t.Fatalf("recordErrorEpisode did not open an episode")
	}
	if !utf8.ValidString(ev.Message) || utf8.RuneCountInString(ev.Message) != 4000 {
		t.Fatalf("episode message runes=%d valid=%v, want 4000 valid runes",
			utf8.RuneCountInString(ev.Message), utf8.ValidString(ev.Message))
	}

	longEmoji := strings.Repeat("😀", 5000)
	env.app.recordRecoveryFailure(ctx, agentID, longEmoji, "TURN_TIMEOUT")
	latest, found, err := env.store.GetLatestAgentErrorEvent(ctx, agentID)
	if err != nil || !found {
		t.Fatalf("GetLatestAgentErrorEvent: found=%v err=%v", found, err)
	}
	if !utf8.ValidString(latest.Message) || utf8.RuneCountInString(latest.Message) != 4000 {
		t.Fatalf("recovery message runes=%d valid=%v, want 4000 valid runes",
			utf8.RuneCountInString(latest.Message), utf8.ValidString(latest.Message))
	}
}
