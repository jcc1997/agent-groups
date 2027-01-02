package app

import (
	"context"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// agentLastError is the most recent failure the hub observed for an agent
// (runtime fatal/spawn failure). It is persisted on the agents row so the
// diagnostic survives a Hub restart and is cleared when the agent recovers.
type agentLastError struct {
	Message string
	Kind    string
	Code    string
	At      string
}

// classifyLastErrorKind maps an explicit error code onto lastErrorKind. It
// never inspects the human-readable message text.
func classifyLastErrorKind(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case runtime.CodeModelUnavailable:
		return "model_unavailable"
	case runtime.CodeAuthRequired:
		return "auth"
	case runtime.CodeRuntimeInitTimeout:
		// Adapter process started but never finished its initialize handshake
		// (usually host load / slow startup) — distinct from generic other.
		return "init_timeout"
	case "RATE_LIMITED":
		// Rate-limited is a distinct, non-retryable failure (#50).
		return "rate_limited"
	case runtime.CodeUpstreamUnavailable:
		// Model-provider upstream outage (503 / no healthy upstream); a
		// distinct non-retryable failure (#97).
		return "upstream_unavailable"
	case "TURN_TIMEOUT", "TURN_TIMEOUT_ESCALATED":
		return "timeout"
	case shared.CodeNodeOffline:
		return "node_offline"
	case runtime.CodeRuntimeNotFound, runtime.CodeSpawnFailed, runtime.CodeReadyTimeout,
		shared.CodeRuntimeUnavailable, shared.CodeRuntimeConfigRequired,
		runtime.CodeRuntimeVersionUnsupported:
		return "runtime_unavailable"
	default:
		return "other"
	}
}

func (a *App) setLastError(agentID, message string) {
	a.setLastErrorWithCode(agentID, message, "")
}

// setLastErrorWithCode records the diagnostic + explicit classification (kind
// comes only from code) and persists it on the agents row.
func (a *App) setLastErrorWithCode(agentID, message, code string) {
	agentID = strings.TrimSpace(agentID)
	message = strings.TrimSpace(message)
	if agentID == "" || message == "" {
		return
	}
	message = truncateRunes(message, maxMessageRunes)
	code = strings.TrimSpace(code)
	at := time.Now().UTC().Format(time.RFC3339)
	info := agentLastError{Message: message, Kind: classifyLastErrorKind(code), Code: code, At: at}
	a.lastErrMu.Lock()
	if a.lastErrors == nil {
		a.lastErrors = map[string]agentLastError{}
	}
	a.lastErrors[agentID] = info
	a.lastErrMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.store.SetAgentLastError(ctx, agentID, info.Message, info.Kind, info.Code, info.At); err != nil {
		a.log.Warn("persist agent last error failed", "agentId", agentID, "error", err)
	}
	// A new error diagnostic invalidates any stale explicit error class; the
	// runtime-event path records the new class right after setLastError.
	a.clearAgentErrorClass(agentID)
}

func (a *App) clearLastError(agentID string) {
	agentID = strings.TrimSpace(agentID)
	a.lastErrMu.Lock()
	delete(a.lastErrors, agentID)
	a.lastErrMu.Unlock()
	// The interrupted turn id is a companion projection of a stalled timeout
	// diagnostic; clearing lastError (recovery/healthy turn off the stall)
	// must never leave a stale interruptedTurnId behind.
	a.clearInterruptedTurnID(agentID)
	// Drop the notice dedup entry too so a later interruption notifies again.
	a.clearStalledNoticeDedup(agentID)
	if agentID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := a.store.ClearAgentLastError(ctx, agentID); err != nil {
			a.log.Warn("clear persisted agent last error failed", "agentId", agentID, "error", err)
		}
	}
	a.clearAgentErrorClass(agentID)
}

// lastErrorInfoFor returns the in-memory latest diagnostic when present.
func (a *App) lastErrorInfoFor(agentID string) (agentLastError, bool) {
	a.lastErrMu.Lock()
	defer a.lastErrMu.Unlock()
	info, ok := a.lastErrors[agentID]
	return info, ok
}

// lastErrorFor returns the last recorded failure message for diagnostic read
// surfaces (GET /api/v1/agents/{id}, delivery errors). Empty when none.
func (a *App) lastErrorFor(agentID string) string {
	a.lastErrMu.Lock()
	defer a.lastErrMu.Unlock()
	return a.lastErrors[agentID].Message
}

// errorCodeOf extracts an explicit structured code from an error without
// inspecting message text.
func errorCodeOf(err error) string {
	if err == nil {
		return ""
	}
	if se, ok := shared.AsError(err); ok {
		return se.Code
	}
	return runtime.CodeOf(err)
}
