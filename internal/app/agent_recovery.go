package app

import (
	"context"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// Agent error reconciliation (F2 I3, req_20261220T034101_2ece041d).
//
// A runtime error is terminal in the agent state machine (error only goes to
// starting/stopped/archived), so a retryable turn timeout used to leave the
// agent stuck in error even after the node process was idle again. I3 allows one
// narrow, audited error->idle transition when there is positive evidence that
// the runtime is healthy, bounded by an hourly quota. It never changes the
// global state machine: only this path calls UpdateAgentStatusFrom(from=[error]).

const (
	// defaultAgentRecoveryPerHour bounds how often one agent may be reconciled
	// out of error in a rolling hour. It is also the guard that keeps C's
	// "3 consecutive timeouts -> error" meaningful: the escalated error is
	// explicitly not recoverable (see isRecoverableTurnTimeoutError).
	defaultAgentRecoveryPerHour = 3
	agentRecoveryWindow         = time.Hour
)

// isRecoverableTurnTimeoutError reports whether text describes a plain
// retryable turn timeout. C's escalated error (TURN_TIMEOUT_ESCALATED, emitted
// only after the consecutive-timeout threshold) is deliberately excluded so I3
// does not undo C's escalation.
func isRecoverableTurnTimeoutError(text string) bool {
	upper := strings.ToUpper(text)
	return strings.Contains(upper, "TURN_TIMEOUT") && !strings.Contains(upper, "TURN_TIMEOUT_ESCALATED")
}

// recoverableTimeoutEvidence returns the last error text and whether it
// classifies as a recoverable turn timeout. It prefers the in-memory
// lastError and falls back to the newest abandoned dead-letter row so a Hub
// restart does not lose the classification.
func (a *App) recoverableTimeoutEvidence(ctx context.Context, agentID string) (string, bool) {
	if msg := a.lastErrorFor(agentID); msg != "" {
		return msg, isRecoverableTurnTimeoutError(msg)
	}
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, []string{shared.DeliveryFailed})
	if err != nil {
		return "", false
	}
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		if row.FailureClass != deliveryFailureAbandoned.String() {
			continue
		}
		if isRecoverableTurnTimeoutError(row.LastError) {
			return row.LastError, true
		}
	}
	return "", false
}

// nodeProcessStateForReconcile returns the node's process state when the hub
// runs in node mode. In-process runtimes (tests, embedded execution) have no
// node process to check.
func (a *App) nodeProcessStateForReconcile(agentID string) (string, bool) {
	if !a.nodeExecution {
		return "not_applicable", true
	}
	if a.broker == nil {
		return "", false
	}
	p, ok := a.broker.agentProjection(agentID)
	if !ok {
		return "", false
	}
	return p.ProcessState, p.ProcessState == nodewire.ProcessStateActive
}

// tryRecoverAgentFromError attempts the I3 narrow recovery for one runtime
// event. It returns true only when the agent was actually moved error->idle.
// Every rejection happens before any write (zero side effects).
func (a *App) tryRecoverAgentFromError(ctx context.Context, agent shared.Agent, ev runtime.Event) bool {
	if agent.Status != shared.AgentError {
		return false
	}
	evidence := ""
	switch {
	case ev.Type == runtime.EventTurnFinished:
		evidence = "turn.finished"
	case ev.Type == runtime.EventStatus && ev.Status == shared.AgentIdle:
		evidence = "status=idle"
	default:
		return false
	}

	lastError, ok := a.recoverableTimeoutEvidence(ctx, agent.ID)
	if !ok {
		return false
	}
	processState, active := a.nodeProcessStateForReconcile(agent.ID)
	if !active {
		return false
	}
	if a.hasInflight(agent.ID) {
		return false
	}

	since := time.Now().UTC().Add(-agentRecoveryWindow).Format(time.RFC3339)
	count, err := a.store.CountAuditEntries(ctx, "agent.reconcile_recovered", agent.ID, since)
	if err != nil || count >= defaultAgentRecoveryPerHour {
		return false
	}

	sessionID := ""
	if provider, ok := a.runtime.(interface{ SessionID(string) string }); ok {
		sessionID = provider.SessionID(agent.ID)
	}
	updated, err := a.store.UpdateAgentStatusFrom(ctx, agent.ID, shared.AgentIdle, sessionID, nowString(), []string{shared.AgentError})
	if err != nil || !updated {
		return false
	}
	a.clearLastError(agent.ID)
	previousStatus := agent.Status
	agent.Status = shared.AgentIdle
	agent.UpdatedAt = nowString()
	a.publish("agent.status", map[string]any{"agent": agent, "reason": "reconcile.recovered"})
	if err := a.auditWith(ctx, a.store, "system", "agent.reconcile_recovered", agent.ID, "", "", map[string]any{
		"previousStatus":         previousStatus,
		"newStatus":              shared.AgentIdle,
		"errorClass":             "retryable_turn_timeout",
		"lastError":              lastError,
		"evidenceEvent":          evidence,
		"nodeProcessState":       processState,
		"reconcileCountInWindow": count + 1,
		"window":                 "1h",
	}); err != nil {
		a.log.Warn("agent reconcile audit write failed", "agentId", agent.ID, "error", err)
	}
	a.log.Warn("agent reconciled from error on positive runtime evidence",
		"agentId", agent.ID, "previousStatus", previousStatus, "lastError", lastError,
		"evidence", evidence, "nodeProcessState", processState, "countInWindow", count+1)
	return true
}
