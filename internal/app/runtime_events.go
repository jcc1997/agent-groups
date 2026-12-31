package app

import (
	"context"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// consumeRuntimeEvents updates agent status from normalized runtime events and
// republishes them as SSE agent.status (D1 §6.1, D2 §1.2).
func (a *App) consumeRuntimeEvents(ctx context.Context) {
	events := a.runtime.Events()
	if events == nil {
		<-ctx.Done()
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			a.handleRuntimeEvent(ctx, ev)
		}
	}
}

func (a *App) handleRuntimeEvent(ctx context.Context, ev runtime.Event) {
	if ev.AgentID == "" {
		return
	}
	switch ev.Type {
	case runtime.EventTurnStarted:
		a.turnStarted(ev.AgentID)
	case runtime.EventTurnFinished:
		// Record this turn's token usage (tokens only, never cost) before
		// turnFinished writes the turn end record, then accumulate it into the
		// agent's persisted cumulative row.
		if len(ev.Usage) > 0 {
			usage := clampUsageCounters(ev.Usage)
			a.noteTurnUsage(ev.AgentID, usage)
			if counts, ok := tokenUsageFromMap(usage); ok {
				dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				at := nowString()
				if err := a.store.AddAgentTokenUsage(dbCtx, ev.AgentID, counts, at); err != nil {
					a.log.Warn("record agent token usage failed", "agentId", ev.AgentID, "error", err)
				}
				// Append one time-series event per write (issue 99) so the
				// dashboard token chart can bucket consumption over time.
				if err := a.store.AddAgentTokenUsageEvent(dbCtx, shared.AgentTokenUsageEvent{
					AgentID: ev.AgentID, At: at,
					Input: counts.Input, Output: counts.Output, Reasoning: counts.Reasoning,
					CacheRead: counts.CacheRead, CacheWrite: counts.CacheWrite,
				}); err != nil {
					a.log.Warn("record agent token usage event failed", "agentId", ev.AgentID, "error", err)
				}
				cancel()
			}
		}
		// Consume the reply-contract state synchronously with this event,
		// before the slower status/DB projections below: otherwise a tool call
		// from the next turn (MCP HTTP) can land while this turn is still being
		// processed, get folded into this turn's marks and then be wiped by the
		// next turn.started (misclassified as deliveredNoReply + bogus
		// reminder; see turns.go). Side effects run after the projections.
		outcome := a.consumeTurnFinished(ev.AgentID)
		// A finished turn frees runtime queue capacity: after recording the
		// turn, retry any deliveries left pending by QUEUE_FULL/backpressure.
		defer func() {
			a.turnFinishedSideEffects(ctx, ev.AgentID, outcome)
			a.kickPendingDrain(ev.AgentID)
		}()
	case runtime.EventReady:
		// A (re)started idle runtime can accept previously deferred deliveries.
		defer func() {
			a.kickPendingDrain(ev.AgentID)
			a.scheduleNoticeCheck(ctx, ev.AgentID)
		}()
	case runtime.EventStatus:
		if ev.Status == shared.AgentIdle {
			defer func() {
				a.kickPendingDrain(ev.AgentID)
				a.scheduleNoticeCheck(ctx, ev.AgentID)
			}()
		}
	}
	// Lifecycle status first (existing agent.status semantics), then the
	// ephemeral working indicator: start/clear must still happen when the DB
	// status transition is rejected or the event carries no persisted status.
	a.applyRuntimeStatus(ctx, ev)
	a.applyRuntimeWorking(ctx, ev)
}

func (a *App) applyRuntimeStatus(ctx context.Context, ev runtime.Event) {
	status := agents.StatusFromRuntimeEvent(string(ev.Type), ev.Status)
	if status == "" {
		return
	}
	// A retryable-timeout turn.finished (S1 of #42 carries the explicit
	// classification) must not look like a healthy idle: keep the agent
	// stalled and let the recovery path (next clean turn) clear it.
	if isTimeoutTurnEnd(ev) {
		status = shared.AgentStalled
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	agent, found, err := a.store.GetAgent(dbCtx, ev.AgentID)
	if err != nil || !found {
		return
	}
	if agent.Status == shared.AgentError && status == shared.AgentIdle {
		if a.tryRecoverAgentFromError(dbCtx, agent, ev) {
			return
		}
	}
	if !agents.CanTransition(agent.Status, status) {
		if status != shared.AgentError {
			return
		}
		// Fatal runtime errors always surface as error.
	}
	if ev.Type == runtime.EventFatal {
		a.runtimeFatalMu.Lock()
		a.runtimeFatal[agent.Runtime]++
		a.runtimeFatalMu.Unlock()
	}
	sessionID := ""
	if a.runtime != nil {
		sessionID = a.runtime.SessionID(ev.AgentID)
	}
	updated, err := a.store.UpdateAgentStatusFrom(dbCtx, ev.AgentID, status, sessionID, nowString(), agents.AllowedFrom(status))
	if err != nil {
		a.log.Warn("update agent status failed", "agentId", ev.AgentID, "error", err)
		return
	}
	if !updated {
		// A concurrent stop/archive won the race; late events must not revive it.
		return
	}
	agent.Status = status
	agent.UpdatedAt = nowString()
	a.updateLastErrorForStatus(dbCtx, ev.AgentID, status, ev, sessionID)
	if fresh, ok, gerr := a.store.GetAgent(dbCtx, ev.AgentID); gerr == nil && ok {
		agent = fresh
	}
	// InterruptedTurnID is an in-memory projection (not persisted); attach it
	// before publishing the agent.status snapshot.
	agent.InterruptedTurnID = a.interruptedTurnIDFor(agent.ID)
	a.publish("agent.status", map[string]any{"agent": agent, "reason": string(ev.Type)})
	if status == shared.AgentIdle {
		a.scheduleNoticeCheck(ctx, ev.AgentID)
		// A queued "restart when idle" intent runs now that no turn is active
		// (turn.finished/ready/status=idle all converge here). Async, so the
		// runtime event loop never blocks on the restart's stop -> start.
		a.triggerPendingRestart(ctx, ev.AgentID)
		// A queued compact intent (#54 C2a) also runs at the idle boundary so
		// compaction never interrupts an active turn.
		a.triggerPendingCompact(ctx, ev.AgentID)
	}
}

// updateLastErrorForStatus keeps the in-memory lastError projection and the
// explicit error classification in line with the status that was actually
// persisted for a runtime event. It must be called only after
// UpdateAgentStatusFrom succeeded: a rejected transition (for example
// turn.finished -> idle while the agent stays in error) leaves both untouched,
// whereas a real transition into idle/running (or into starting while
// recovering from error) clears them.
func (a *App) updateLastErrorForStatus(ctx context.Context, agentID, status string, ev runtime.Event, sessionID string) {
	switch status {
	case shared.AgentError:
		msg := strings.TrimSpace(ev.Error)
		if msg == "" {
			msg = "runtime error (no detail reported)"
		}
		a.setLastErrorWithCode(agentID, msg, ev.ErrorCode)
		// Record THIS error's explicit classification (default zero value is
		// non-recoverable; never inferred from ev.Error text).
		a.recordAgentErrorClass(agentID, ev, sessionID)
		a.recordErrorEpisode(ctx, agentID, msg, ev.ErrorCode)
		a.log.Warn("agent runtime error", "agentId", agentID, "error", msg,
			"errorCode", ev.ErrorCode, "retryable", ev.ErrorRetryable, "recoverable", ev.ErrorRecoverable)
	case shared.AgentStalled:
		// Recoverable stalls (e.g. retryable TURN_TIMEOUT) carry an explicit
		// error detail: keep it visible as lastError (kind=timeout) without
		// opening a terminal error episode/notice, until the next successful
		// running/idle transition clears it.
		msg := strings.TrimSpace(ev.Error)
		if msg == "" {
			// A timeout-interrupted turn.finished arrives after the
			// status=stalled event and carries no Error text. Keep the
			// existing diagnostic if it landed; otherwise synthesize a
			// readable reason from the explicit classification code so the
			// stall is never left unexplained.
			if _, has := a.lastErrorInfoFor(agentID); !has {
				msg = stalledReasonForCode(ev.ErrorCode)
			}
		}
		if msg != "" {
			a.setLastErrorWithCode(agentID, msg, ev.ErrorCode)
		}
		if isTimeoutTurnEnd(ev) {
			a.setInterruptedTurnID(agentID, ev.TurnID)
			// S3 of #42: alert the management chain once per interrupted turn.
			// Recovery is left to the recipient (no auto restart/retry).
			a.maybeSendStalledNotice(ctx, agentID, ev)
		}
	case shared.AgentIdle, shared.AgentRunning, shared.AgentStarting:
		a.clearLastError(agentID)
	}
}
