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
		defer func() { a.turnFinished(ctx, ev.AgentID) }()
	}
	status := agents.StatusFromRuntimeEvent(string(ev.Type), ev.Status)
	if status == "" {
		return
	}
	if status == shared.AgentError {
		msg := strings.TrimSpace(ev.Error)
		if msg == "" {
			msg = "runtime error (no detail reported)"
		}
		a.setLastError(ev.AgentID, msg)
		a.log.Warn("agent runtime error", "agentId", ev.AgentID, "error", msg)
	} else if status == shared.AgentIdle || status == shared.AgentRunning {
		a.clearLastError(ev.AgentID)
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	agent, found, err := a.store.GetAgent(dbCtx, ev.AgentID)
	if err != nil || !found {
		return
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
	if provider, ok := a.runtime.(interface{ SessionID(string) string }); ok {
		sessionID = provider.SessionID(ev.AgentID)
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
	a.publish("agent.status", map[string]any{"agent": agent, "reason": string(ev.Type)})
}
