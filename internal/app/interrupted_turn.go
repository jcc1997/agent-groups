package app

import (
	"strings"

	"agent-groups/internal/runtime"
)

// isTimeoutErrorCode reports whether code is one of the supervisor's explicit
// retryable-timeout classifications (S1 of #42).
func isTimeoutErrorCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "TURN_TIMEOUT", "TURN_TIMEOUT_ESCALATED":
		return true
	}
	return false
}

// isTimeoutTurnEnd reports whether ev is a turn.finished carrying a timeout
// classification, i.e. a turn that was interrupted by a retryable timeout.
func isTimeoutTurnEnd(ev runtime.Event) bool {
	return ev.Type == runtime.EventTurnFinished && isTimeoutErrorCode(ev.ErrorCode)
}

// stalledReasonForCode returns a readable, sanitized diagnostic for a stalled
// event that arrived without an Error message. Only explicit timeout codes
// yield text; any other code returns "" so nothing is fabricated.
func stalledReasonForCode(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "TURN_TIMEOUT":
		return "TURN_TIMEOUT: turn interrupted by timeout"
	case "TURN_TIMEOUT_ESCALATED":
		return "TURN_TIMEOUT_ESCALATED: turn repeatedly interrupted by timeout"
	}
	return ""
}

// setInterruptedTurnID records the TurnID of the most recent retryable-timeout
// interrupted turn for an agent. An empty turnID clears the entry instead of
// fabricating a value. The projection is intentionally in-memory only (no DB
// schema / wire change), so it does not survive a Hub restart.
func (a *App) setInterruptedTurnID(agentID, turnID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	turnID = strings.TrimSpace(turnID)
	a.interruptedTurnMu.Lock()
	defer a.interruptedTurnMu.Unlock()
	if turnID == "" {
		delete(a.interruptedTurnIDs, agentID)
		return
	}
	if a.interruptedTurnIDs == nil {
		a.interruptedTurnIDs = map[string]string{}
	}
	a.interruptedTurnIDs[agentID] = turnID
}

func (a *App) clearInterruptedTurnID(agentID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	a.interruptedTurnMu.Lock()
	delete(a.interruptedTurnIDs, agentID)
	a.interruptedTurnMu.Unlock()
}

// interruptedTurnIDFor returns the recorded interrupted turn id, or "" when
// none is set.
func (a *App) interruptedTurnIDFor(agentID string) string {
	a.interruptedTurnMu.Lock()
	defer a.interruptedTurnMu.Unlock()
	return a.interruptedTurnIDs[agentID]
}
