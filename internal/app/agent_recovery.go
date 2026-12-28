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
// global state machine: only this path performs the error->idle recovery.

const (
	// defaultAgentRecoveryPerHour bounds how often one agent may be reconciled
	// out of error in a rolling hour. It is also the guard that keeps C's
	// "3 consecutive timeouts -> error" meaningful (escalated errors are
	// classified non-recoverable and never reach this path).
	defaultAgentRecoveryPerHour = 3
	agentRecoveryWindow         = time.Hour
)

// agentErrorClass is the explicit classification of the agent's CURRENT error
// (in-memory only; recorded when a status=error event is persisted, cleared on
// recovery / entry into idle/running/starting / new-session mismatch / any new
// lastError). Recoverability is never inferred from error text.
type agentErrorClass struct {
	Code        string
	Retryable   bool
	Recoverable bool
	SessionID   string
	RecordedAt  string
}

// recordAgentErrorClass stores the explicit classification carried by ev.
// Missing fields are zero values = non-recoverable (old nodes / restarts).
func (a *App) recordAgentErrorClass(agentID string, ev runtime.Event, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	sess := strings.TrimSpace(ev.SessionID)
	if sess == "" {
		sess = strings.TrimSpace(sessionID)
	}
	a.errClassMu.Lock()
	defer a.errClassMu.Unlock()
	if a.errClasses == nil {
		a.errClasses = map[string]agentErrorClass{}
	}
	a.errClasses[agentID] = agentErrorClass{
		Code:        strings.TrimSpace(ev.ErrorCode),
		Retryable:   ev.ErrorRetryable,
		Recoverable: ev.ErrorRecoverable,
		SessionID:   sess,
		RecordedAt:  time.Now().UTC().Format(time.RFC3339),
	}
}

func (a *App) clearAgentErrorClass(agentID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	a.errClassMu.Lock()
	delete(a.errClasses, agentID)
	a.errClassMu.Unlock()
}

func (a *App) agentErrorClassFor(agentID string) (agentErrorClass, bool) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return agentErrorClass{}, false
	}
	a.errClassMu.Lock()
	defer a.errClassMu.Unlock()
	c, ok := a.errClasses[agentID]
	return c, ok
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

	// Trust only the explicit classification recorded when THIS error was
	// persisted. Missing (restart / old node / spawn failure), escalated,
	// non-retryable or text-only errors are rejected with zero DB side effects.
	class, ok := a.agentErrorClassFor(agent.ID)
	if !ok || !class.Recoverable {
		return false
	}
	// Explicit non-recoverable classifications (model unavailable, auth,
	// node/runtime unavailable, escalated timeout) are never auto-reconciled,
	// even if a buggy/malicious event carried ErrorRecoverable=true.
	if isNonRecoverableCode(class.Code) {
		return false
	}
	if latest, found, lerr := a.store.GetLatestAgentErrorEvent(ctx, agent.ID); lerr == nil && found && latest.RecoveredAt == "" {
		if latest.Kind == "model_unavailable" || latest.Kind == "auth" || latest.Kind == "node_offline" ||
			latest.Kind == "runtime_unavailable" || isNonRecoverableCode(latest.Code) {
			return false
		}
	}
	// Session must not cross: if both the stored error session and the incoming
	// recovery-evidence session are non-empty and differ, this is a different
	// runtime session — clear the stale classification and reject. A new
	// session must wait for its own explicit error classification.
	incomingSession := strings.TrimSpace(ev.SessionID)
	if incomingSession == "" {
		if provider, ok := a.runtime.(interface{ SessionID(string) string }); ok {
			incomingSession = strings.TrimSpace(provider.SessionID(agent.ID))
		}
	}
	if class.SessionID != "" && incomingSession != "" && class.SessionID != incomingSession {
		a.clearAgentErrorClass(agent.ID)
		return false
	}
	lastError := a.lastErrorFor(agent.ID)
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
	a.recordRecoveryAttempt(ctx, agent.ID, recoveryActionAutoReconcile, recoveryResultOK, true)
	previousStatus := agent.Status
	agent.Status = shared.AgentIdle
	agent.UpdatedAt = nowString()
	agent.LastError, agent.LastErrorKind, agent.LastErrorCode, agent.LastErrorAt = "", "", "", ""
	a.publish("agent.status", map[string]any{"agent": agent, "reason": "reconcile.recovered"})
	if err := a.auditWith(ctx, a.store, "system", "agent.reconcile_recovered", agent.ID, "", "", map[string]any{
		"previousStatus":         previousStatus,
		"newStatus":              shared.AgentIdle,
		"errorClass":             "retryable_turn_timeout",
		"errorCode":              class.Code,
		"errorRetryable":         class.Retryable,
		"errorSessionId":         class.SessionID,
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
	a.scheduleNoticeCheck(ctx, agent.ID)
	a.triggerPendingRestart(ctx, agent.ID)
	return true
}
