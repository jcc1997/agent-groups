package app

import (
	"strings"
	"time"
)

// agentLastError is the most recent failure the hub observed for an agent
// (runtime fatal/spawn failure). It is a diagnostic projection: in-memory only,
// cleared when the agent becomes idle/running again. Before this, the UI only
// showed status=error and deliveries said "agent is error" — the actual reason
// lived in node logs on another machine.
type agentLastError struct {
	Message string
	At      string
}

func (a *App) setLastError(agentID, message string) {
	agentID = strings.TrimSpace(agentID)
	message = strings.TrimSpace(message)
	if agentID == "" || message == "" {
		return
	}
	if len(message) > 4000 {
		message = message[:4000]
	}
	a.lastErrMu.Lock()
	defer a.lastErrMu.Unlock()
	if a.lastErrors == nil {
		a.lastErrors = map[string]agentLastError{}
	}
	a.lastErrors[agentID] = agentLastError{Message: message, At: time.Now().UTC().Format(time.RFC3339)}
	// A new error diagnostic invalidates any stale explicit error class; the
	// runtime-event path records the new class right after setLastError.
	a.clearAgentErrorClass(agentID)
}

func (a *App) clearLastError(agentID string) {
	a.lastErrMu.Lock()
	delete(a.lastErrors, agentID)
	a.lastErrMu.Unlock()
	a.clearAgentErrorClass(agentID)
}

// lastErrorFor returns the last recorded failure message for diagnostic read
// surfaces (GET /api/v1/agents/{id}, delivery errors). Empty when none.
func (a *App) lastErrorFor(agentID string) string {
	a.lastErrMu.Lock()
	defer a.lastErrMu.Unlock()
	return a.lastErrors[agentID].Message
}
