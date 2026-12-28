package app

import (
	"context"
	"time"

	"agent-groups/internal/domain/shared"
)

// Deferred "restart when idle" (PRD 6.2 / PRD-03).
//
// A running agent whose runtime/model config changed must be restarted to pick
// the new config up. "Wait until it is idle" persists an intent on the agent
// row (agents.restart_pending) instead of interrupting the current turn. When
// the agent next becomes idle (runtime turn.finished/ready/status=idle, error
// recovery to idle, node hello convergence, or Hub startup for an already-idle
// agent) the intent is consumed atomically and applied as the normal stop →
// start restart (latest config, same RestartAgent semantics and audit).
//
// Failure handling: the intent is consumed before the restart attempt, so a
// failed stop/spawn clears pending and records the existing failure surface
// (agent.restart audit result=failed, lastError/error episode from startAgent,
// warn log) and never retries in a loop. An explicit stop/archive/restart/
// reset_session also clears the intent (except the restart/reset that consumes
// it by running it).

// pendingRestartActor is the audit actor for an automatically executed deferred
// restart (the requester is recorded on the agent.restart_scheduled audit).
const pendingRestartActor = "system"

// agentRestartActive reports whether the agent has an in-flight turn or start
// such that "restart when idle" must queue instead of interrupting it.
func agentRestartActive(status string) bool {
	switch status {
	case shared.AgentStarting, shared.AgentRunning, shared.AgentStalled:
		return true
	}
	return false
}

// queueAgentRestart persists the pending-restart intent for an active agent
// (idempotent) and returns the updated detail. queued is false when the agent
// stopped being active or the intent was cleared concurrently, telling the
// caller to re-evaluate under the lifecycle lock.
func (a *App) queueAgentRestart(ctx context.Context, actorID, agentID, previousStatus string, alreadyPending bool) (shared.AgentDetail, bool, error) {
	set := false
	if !alreadyPending {
		var err error
		set, err = a.store.SetAgentRestartPendingIfActive(ctx, agentID, nowString())
		if err != nil {
			return shared.AgentDetail{}, false, internal(err)
		}
		if !set {
			// Either a concurrent request already set pending, or the status
			// changed (e.g. became idle/archived). Re-read to decide.
			ag, found, gerr := a.store.GetAgent(ctx, agentID)
			if gerr != nil {
				return shared.AgentDetail{}, false, internal(gerr)
			}
			if !found || ag.Status == shared.AgentArchived || !ag.RestartPending || !agentRestartActive(ag.Status) {
				return shared.AgentDetail{}, false, nil
			}
		}
	}
	if set {
		a.audit(ctx, a.store, actorID, "agent.restart_scheduled", agentID, map[string]any{
			"when":           "idle",
			"previousStatus": previousStatus,
		})
	}
	detail, derr := a.GetAgentDetail(ctx, agentID)
	if derr != nil {
		return shared.AgentDetail{}, false, derr
	}
	if !detail.Agent.RestartPending {
		// A racing stop/archive/restart cleared it; let the caller re-evaluate.
		return shared.AgentDetail{}, false, nil
	}
	if set {
		a.publish("agent.status", map[string]any{"agent": detail.Agent, "reason": "restart_scheduled"})
	}
	return detail, true, nil
}

// clearPendingRestart clears a queued intent, logging (but not failing the
// enclosing lifecycle action) on storage errors.
func (a *App) clearPendingRestart(ctx context.Context, agentID string) {
	if _, err := a.store.ClearAgentRestartPending(ctx, agentID, nowString()); err != nil {
		a.log.Warn("clear pending restart failed", "agentId", agentID, "error", err)
	}
}

// triggerPendingRestart checks whether agentID is an idle agent with a queued
// deferred restart and, if so, applies it in a background goroutine so the
// caller (runtime event loop, node hello, startup) is never blocked and no
// lock is held across the restart. Safe to call repeatedly/concurrently: the
// consumer claims the intent atomically under the lifecycle lock.
func (a *App) triggerPendingRestart(ctx context.Context, agentID string) {
	if agentID == "" || a.store == nil {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ag, found, err := a.store.GetAgent(readCtx, agentID)
	if err != nil || !found || !ag.RestartPending || ag.Status != shared.AgentIdle {
		return
	}
	go a.applyPendingRestart(agentID)
}

// applyPendingRestart consumes the queued intent and runs the stop → start
// restart with the latest config. It re-checks status/pending under the
// per-agent lifecycle lock so duplicate idle/turn.finished events, a racing
// stop/archive or a racing manual restart can never trigger two restarts.
func (a *App) applyPendingRestart(agentID string) {
	ctx, cancel := context.WithTimeout(a.appContext(), 60*time.Second)
	defer cancel()
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	ag, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found || !ag.RestartPending || ag.Status != shared.AgentIdle {
		return
	}
	consumed, cerr := a.store.ClearAgentRestartPending(ctx, agentID, nowString())
	if cerr != nil {
		a.log.Warn("consume pending restart failed", "agentId", agentID, "error", cerr)
		return
	}
	if !consumed {
		return
	}
	if _, rerr := a.restartAgentLocked(ctx, pendingRestartActor, agentID, "when_idle"); rerr != nil {
		// restartAgentLocked already audited agent.restart result=failed and
		// startAgent recorded lastError/error; the intent stayed consumed so
		// repeated idle events cannot loop.
		a.log.Warn("scheduled restart failed", "agentId", agentID, "error", rerr)
	}
}

// resumePendingRestarts re-applies persisted pending-restart intents for agents
// that are already idle when the Hub starts. In node mode an idle agent whose
// node is not connected yet is skipped here and retried when that node's hello
// arrives (triggerPendingRestartsForNode), so startup never races a missing
// node into a failed stop/start.
func (a *App) resumePendingRestarts(ctx context.Context) {
	if a.store == nil {
		return
	}
	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("resume pending restarts: list agents failed", "error", err)
		return
	}
	for _, ag := range all {
		if !ag.RestartPending || ag.Status != shared.AgentIdle {
			continue
		}
		if a.nodeExecution && !a.IsNodeConnected(ag.NodeID) {
			continue
		}
		a.triggerPendingRestart(ctx, ag.ID)
	}
}

// triggerPendingRestartsForNode resumes pending-restart intents for an idle
// agent of nodeID after its node hello/snapshot converged the DB status.
func (a *App) triggerPendingRestartsForNode(ctx context.Context, nodeID string) {
	if nodeID == "" || a.store == nil {
		return
	}
	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("node hello pending restarts: list agents failed", "nodeId", nodeID, "error", err)
		return
	}
	for _, ag := range all {
		if ag.NodeID != nodeID || !ag.RestartPending || ag.Status != shared.AgentIdle {
			continue
		}
		a.triggerPendingRestart(ctx, ag.ID)
	}
}
