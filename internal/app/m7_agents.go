package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// errAgentArchiveRaced marks the atomic archive transition finding the row
// already archived (or gone) inside the delete transaction.
var errAgentArchiveRaced = errors.New("agent archive raced")

// loadAgentForAdmin loads an agent for an administrative lifecycle action and
// maps a missing row to NOT_FOUND.
func (a *App) loadAgentForAdmin(ctx context.Context, agentID string) (shared.Agent, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, mapNotFound("agent not found")
	}
	return agent, nil
}

// RestartAgent implements POST /api/v1/agents/{id}/restart: stop → start
// regardless of the previous lifecycle state. The actor is only used for audit
// attribution (boss over HTTP, the cos via the agent_* MCP tools). An explicit
// restart consumes (clears) any queued "restart when idle" intent.
func (a *App) RestartAgent(ctx context.Context, actorID, agentID string) (shared.AgentDetail, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	return a.restartAgentLocked(ctx, actorID, agentID, "")
}

// restartAgentLocked is the stop → start restart path under the caller-held
// per-agent lifecycle lock. trigger is empty for explicit restarts and
// "when_idle" for the automatic deferred-restart trigger; it is recorded in
// the agent.restart audit detail.
func (a *App) restartAgentLocked(ctx context.Context, actorID, agentID, trigger string) (shared.AgentDetail, error) {
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if agent.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be restarted; create a new agent instead")
	}
	previousStatus := agent.Status
	unresolved := a.hasUnresolvedErrorEpisode(ctx, agentID)
	// Restart consumes any pending when-idle intent (the caller owns it now);
	// stopAgentLocked also clears it defensively.
	if _, cerr := a.store.ClearAgentRestartPending(ctx, agentID, nowString()); cerr != nil {
		return shared.AgentDetail{}, internal(cerr)
	}
	auditDetail := func(result string) map[string]any {
		detail := map[string]any{
			"previousStatus": previousStatus,
			"runtime":        agent.Runtime,
			"result":         result,
		}
		if trigger != "" {
			detail["trigger"] = trigger
		}
		return detail
	}
	if _, serr := a.stopAgentLocked(ctx, agentID); serr != nil {
		a.audit(ctx, a.store, actorID, "agent.restart", agentID, auditDetail(recoveryResultFailed))
		return shared.AgentDetail{}, serr
	}
	if _, serr := a.startAgent(ctx, agentID, recoveryActionRestart, previousStatus == shared.AgentError || unresolved); serr != nil {
		a.audit(ctx, a.store, actorID, "agent.restart", agentID, auditDetail(recoveryResultFailed))
		return shared.AgentDetail{}, serr
	}
	a.audit(ctx, a.store, actorID, "agent.restart", agentID, auditDetail(recoveryResultOK))
	return a.GetAgentDetail(ctx, agentID)
}

// RestartAgentWhenIdle implements the "restart when idle" choice (PRD 6.2):
// while the agent has an active turn/start (starting/running/stalled) the
// intent is persisted on the agent row (idempotent) and the turn is not
// interrupted; the restart runs automatically once the agent becomes idle.
// When nothing is in flight (idle/stopped/error/created) "when idle" is now,
// so it restarts immediately with the existing stop → start semantics. Archived
// agents are refused with CONFLICT. The returned detail carries
// agent.restartPending=true when the restart was queued.
func (a *App) RestartAgentWhenIdle(ctx context.Context, actorID, agentID string) (shared.AgentDetail, error) {
	actorID = firstNonEmpty(strings.TrimSpace(actorID), shared.BossMemberID)
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if agent.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be restarted; create a new agent instead")
	}
	// Fast path: queue while active without waiting on the lifecycle lock
	// (a slow Spawn may hold it). The conditional UPDATE is atomic with the
	// status, so a racing idle transition falls through to the locked path.
	if agentRestartActive(agent.Status) {
		if detail, queued, qerr := a.queueAgentRestart(ctx, actorID, agentID, agent.Status, agent.RestartPending); qerr != nil {
			return shared.AgentDetail{}, qerr
		} else if queued {
			return detail, nil
		}
	}
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	fresh, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if fresh.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be restarted; create a new agent instead")
	}
	if agentRestartActive(fresh.Status) {
		if detail, queued, qerr := a.queueAgentRestart(ctx, actorID, agentID, fresh.Status, fresh.RestartPending); qerr != nil {
			return shared.AgentDetail{}, qerr
		} else if queued {
			return detail, nil
		}
	}
	return a.restartAgentLocked(ctx, actorID, agentID, "when_idle")
}

// ResetAgentSession implements POST /api/v1/agents/{id}/reset-session:
//   - a running agent (starting/idle/running/stalled) is stopped, its persisted
//     session_id is cleared, and it is started again on a fresh session;
//   - a stopped/created/error agent keeps its state and only its session_id is
//     cleared (it stays not-running);
//   - knowledge files are never touched.
func (a *App) ResetAgentSession(ctx context.Context, actorID, agentID string) (shared.AgentDetail, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if agent.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be reset; create a new agent instead")
	}
	// Explicit session reset consumes a queued "restart when idle" intent: a
	// running agent is restarted right here and a non-running one stays put.
	if _, cerr := a.store.ClearAgentRestartPending(ctx, agentID, nowString()); cerr != nil {
		return shared.AgentDetail{}, internal(cerr)
	}
	wasRunning := false
	switch agent.Status {
	case shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
		wasRunning = true
	}
	previousStatus := agent.Status
	unresolved := a.hasUnresolvedErrorEpisode(ctx, agentID)
	if wasRunning {
		if _, serr := a.stopAgentLocked(ctx, agentID); serr != nil {
			return shared.AgentDetail{}, serr
		}
	}
	if serr := a.store.SetAgentSession(ctx, agentID, "", nowString()); serr != nil {
		return shared.AgentDetail{}, internal(serr)
	}
	if a.runtime != nil {
		// Forget the runtime's cached session id as well; otherwise the next
		// auto-wake / start would fill the cleared spec.SessionID from memory
		// and resume the session we just reset. (No-op for runtimes without a
		// session cache.)
		a.runtime.ForgetSession(agentID)
	}
	// An error (or otherwise non-running) agent keeps its state and lastError:
	// reset-session only clears the session and never marks an unrecovered
	// episode recovered. The recovery action/result is decided by startAgent
	// after a real wasRunning restart succeeds (startAgent clears lastError).
	if wasRunning {
		if _, serr := a.startAgent(ctx, agentID, recoveryActionResetSession, unresolved); serr != nil {
			a.audit(ctx, a.store, actorID, "agent.reset_session", agentID, map[string]any{
				"wasRunning":     wasRunning,
				"previousStatus": previousStatus,
				"sessionCleared": true,
				"result":         recoveryResultFailed,
			})
			return shared.AgentDetail{}, serr
		}
	}
	a.audit(ctx, a.store, actorID, "agent.reset_session", agentID, map[string]any{
		"wasRunning":     wasRunning,
		"previousStatus": previousStatus,
		"sessionCleared": true,
	})
	return a.GetAgentDetail(ctx, agentID)
}

// RetryAgent implements POST /api/v1/agents/{id}/retry (PRD 4.12).
//   - error: stop→start (same recovery path as restart), recording action=retry;
//   - stopped: start, recording action=retry when an error episode is open;
//   - idle with an unreplied last turn (no_reply/deliveredNoReply): enqueue one
//     system reminder telling the agent to answer via room_say;
//   - running/starting (or any other non-retryable status): explicit conflict.
func (a *App) RetryAgent(ctx context.Context, actorID, agentID string) (shared.AgentDetail, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if agent.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be retried; create a new agent instead")
	}
	previousStatus := agent.Status
	switch agent.Status {
	case shared.AgentError:
		if _, serr := a.stopAgentLocked(ctx, agentID); serr != nil {
			a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
				"previousStatus": previousStatus, "result": recoveryResultFailed,
			})
			return shared.AgentDetail{}, serr
		}
		if _, serr := a.startAgent(ctx, agentID, recoveryActionRetry, true); serr != nil {
			a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
				"previousStatus": previousStatus, "result": recoveryResultFailed,
			})
			return shared.AgentDetail{}, serr
		}
		a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
			"previousStatus": previousStatus, "result": recoveryResultOK,
		})
		return a.GetAgentDetail(ctx, agentID)
	case shared.AgentStopped:
		unresolved := a.hasUnresolvedErrorEpisode(ctx, agentID)
		if _, serr := a.startAgent(ctx, agentID, recoveryActionRetry, unresolved); serr != nil {
			a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
				"previousStatus": previousStatus, "result": recoveryResultFailed,
			})
			return shared.AgentDetail{}, serr
		}
		a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
			"previousStatus": previousStatus, "result": recoveryResultOK,
		})
		return a.GetAgentDetail(ctx, agentID)
	case shared.AgentIdle:
		lt := a.lastTurn(agentID)
		if lt == nil || (lt.Status != turnStatusDeliveredNoReply && lt.Status != turnStatusNoReply) {
			return shared.AgentDetail{}, shared.Conflict("agent's last turn is not unreplied; nothing to retry")
		}
		token := lt.At + "|" + lt.Status + "|" + lt.RoomID
		now := time.Now()
		duplicate := false
		var prevReminded bool
		var prevLastRemind time.Time
		a.turnsMu.Lock()
		st := a.turns[agentID]
		if st == nil {
			st = &turnState{last: lt}
			a.turns[agentID] = st
		}
		if st.manualRetryFor == token {
			duplicate = true
		} else {
			prevReminded = st.reminded
			prevLastRemind = st.lastRemind
			st.manualRetryFor = token
			// Count this manual reminder as the reminder for the current
			// no-reply streak so turnFinished does not immediately send a
			// second automatic reminder even after the 10m cooldown.
			st.reminded = true
			st.lastRemind = now
		}
		a.turnsMu.Unlock()
		if duplicate {
			a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
				"previousStatus": previousStatus, "trigger": "unreplied", "result": "deduplicated",
			})
			return a.GetAgentDetail(ctx, agentID)
		}
		// Roll back the optimistic dedupe/reminder state if the dispatcher
		// drops or fails to send the reminder; guarded by the token so a newer
		// turn can never be clobbered by a late failure.
		rollback := func() {
			a.turnsMu.Lock()
			defer a.turnsMu.Unlock()
			cur := a.turns[agentID]
			if cur == nil || cur.manualRetryFor != token {
				return
			}
			cur.manualRetryFor = ""
			cur.reminded = prevReminded
			cur.lastRemind = prevLastRemind
		}
		a.enqueueSystemReminderWithRollback(agentID, unrepliedRetryText, rollback)
		if a.hasUnresolvedErrorEpisode(ctx, agentID) {
			a.recordRecoveryAttempt(ctx, agentID, recoveryActionRetry, recoveryResultOK, true)
		}
		a.audit(ctx, a.store, actorID, "agent.retry", agentID, map[string]any{
			"previousStatus": previousStatus, "trigger": "unreplied", "result": recoveryResultOK,
		})
		return a.GetAgentDetail(ctx, agentID)
	case shared.AgentRunning, shared.AgentStarting:
		return shared.AgentDetail{}, shared.Conflict("agent is " + agent.Status + "; cannot retry while a turn is active").
			WithHint("wait for the current turn to finish, or restart the agent explicitly")
	default:
		return shared.AgentDetail{}, shared.Conflict("agent is " + agent.Status + "; retry is not supported in this state")
	}
}

// DeleteAgent implements DELETE /api/v1/agents/{id}: the cos is
// undeletable (403 COS_UNDELETABLE); every other agent is soft-archived
// (stop runtime, revoke its agent token, status=archived, audit agent.delete).
// The row (and its rooms/messages) is retained for history.
func (a *App) DeleteAgent(ctx context.Context, actorID, agentID string) (shared.Agent, error) {
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	if agent.Role == shared.RoleCoS {
		return shared.Agent{}, shared.NewError(shared.CodeCoSUndeletable, "the cos cannot be deleted").
			WithHint("the cos is a global singleton; stop it or reset its session instead")
	}
	if agent.Status == shared.AgentArchived {
		return agent, nil
	}
	previousStatus := agent.Status
	// Best effort: stop the runtime first (errors are logged, not fatal, so the
	// archive always succeeds).
	if serr := a.runtime.Stop(ctx, agentID); serr != nil {
		if _, ok := shared.AsError(serr); !ok {
			a.log.Warn("runtime stop failed during delete", "agentId", agentID, "error", serr)
		}
	}
	now := nowString()
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.RevokeAgentTokens(ctx, agentID, now); err != nil {
			return err
		}
		// Archiving cancels any queued "restart when idle" intent.
		if _, cerr := q.ClearAgentRestartPending(ctx, agentID, now); cerr != nil {
			return cerr
		}
		// Conditional archive: archived is terminal, so only a non-archived
		// row may transition. Every other status is allowed (delete archives a
		// running/idle/error/created agent directly).
		moved, uerr := q.UpdateAgentStatusFrom(ctx, agentID, shared.AgentArchived, "", now, []string{
			shared.AgentCreated, shared.AgentStarting, shared.AgentIdle, shared.AgentRunning,
			shared.AgentStalled, shared.AgentStopped, shared.AgentError,
		})
		if uerr != nil {
			return uerr
		}
		if !moved {
			return errAgentArchiveRaced
		}
		return a.auditWith(ctx, q, actorID, "agent.delete", agentID, "", "", map[string]any{
			"role":           agent.Role,
			"name":           agent.Name,
			"previousStatus": previousStatus,
			"archived":       true,
		})
	})
	if err != nil {
		if errors.Is(err, errAgentArchiveRaced) {
			current, found, gerr := a.store.GetAgent(ctx, agentID)
			if gerr != nil {
				return shared.Agent{}, internal(gerr)
			}
			if found && current.Status == shared.AgentArchived {
				return current, nil
			}
		}
		return shared.Agent{}, internal(err)
	}
	a.publishAgentStatus(ctx, agentID, "deleted")
	updated, _, gerr := a.store.GetAgent(ctx, agentID)
	if gerr != nil {
		return shared.Agent{}, internal(gerr)
	}
	return updated, nil
}
