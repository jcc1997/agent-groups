package app

import (
	"context"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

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
// attribution (boss over HTTP, the secretary via the agent_* MCP tools).
func (a *App) RestartAgent(ctx context.Context, actorID, agentID string) (shared.AgentDetail, error) {
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if agent.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be restarted; create a new agent instead")
	}
	previousStatus := agent.Status
	if _, serr := a.StopAgent(ctx, agentID); serr != nil {
		return shared.AgentDetail{}, serr
	}
	if _, serr := a.StartAgent(ctx, agentID); serr != nil {
		return shared.AgentDetail{}, serr
	}
	a.audit(ctx, a.store, actorID, "agent.restart", agentID, map[string]any{
		"previousStatus": previousStatus,
		"runtime":        agent.Runtime,
	})
	return a.GetAgentDetail(ctx, agentID)
}

// ResetAgentSession implements POST /api/v1/agents/{id}/reset-session:
//   - a running agent (starting/idle/running/stalled) is stopped, its persisted
//     session_id is cleared, and it is started again on a fresh session;
//   - a stopped/created/error agent keeps its state and only its session_id is
//     cleared (it stays not-running);
//   - knowledge files are never touched.
func (a *App) ResetAgentSession(ctx context.Context, actorID, agentID string) (shared.AgentDetail, error) {
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, err
	}
	if agent.Status == shared.AgentArchived {
		return shared.AgentDetail{}, shared.Conflict("agent is archived").
			WithHint("archived agents cannot be reset; create a new agent instead")
	}
	wasRunning := false
	switch agent.Status {
	case shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
		wasRunning = true
	}
	previousStatus := agent.Status
	if wasRunning {
		if _, serr := a.StopAgent(ctx, agentID); serr != nil {
			return shared.AgentDetail{}, serr
		}
	}
	if serr := a.store.SetAgentSession(ctx, agentID, "", nowString()); serr != nil {
		return shared.AgentDetail{}, internal(serr)
	}
	if a.broker != nil {
		// Forget the broker's last-seen session id as well; otherwise the next
		// auto-wake / start would fill the cleared spec.SessionID from memory
		// and resume the session we just reset.
		a.broker.ForgetSession(agentID)
	}
	a.clearLastError(agentID)
	if wasRunning {
		if _, serr := a.StartAgent(ctx, agentID); serr != nil {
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

// DeleteAgent implements DELETE /api/v1/agents/{id}: the secretary is
// undeletable (403 SECRETARY_UNDELETABLE); every other agent is soft-archived
// (stop runtime, revoke its agent token, status=archived, audit agent.delete).
// The row (and its rooms/messages) is retained for history.
func (a *App) DeleteAgent(ctx context.Context, actorID, agentID string) (shared.Agent, error) {
	agent, err := a.loadAgentForAdmin(ctx, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	if agent.Role == shared.RoleSecretary {
		return shared.Agent{}, shared.NewError(shared.CodeSecretaryUndeletable, "the secretary cannot be deleted").
			WithHint("the secretary is a global singleton; stop it or reset its session instead")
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
		if err := q.UpdateAgentStatus(ctx, agentID, shared.AgentArchived, "", now); err != nil {
			return err
		}
		return a.auditWith(ctx, q, actorID, "agent.delete", agentID, "", "", map[string]any{
			"role":           agent.Role,
			"name":           agent.Name,
			"previousStatus": previousStatus,
			"archived":       true,
		})
	})
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	a.publishAgentStatus(ctx, agentID, "deleted")
	updated, _, gerr := a.store.GetAgent(ctx, agentID)
	if gerr != nil {
		return shared.Agent{}, internal(gerr)
	}
	return updated, nil
}
