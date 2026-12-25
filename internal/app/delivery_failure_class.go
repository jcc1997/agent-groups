package app

import (
	"context"

	"agent-groups/internal/domain/shared"
)

// Delivery failure classification (F2 I1, req_20261220T034101_2ece041d).
//
// A terminal delivery failure is either:
//   - abandoned: an explicit dead-letter. The row will not be retried
//     automatically; the sender is notified, the dead-letter is audited and a
//     CoS/Boss can requeue it manually (same id/seq/message_ids).
//   - deferred: terminal for now, but the message can be re-offered later by
//     backlog (site changed, agent stopped, runtime unavailable). No
//     dead-letter notice; the cursor is intentionally left untouched.
//
// Only abandoned rows are dead letters. The physical delivery status stays
// `failed` for both; failure_class carries the split.
type deliveryFailureClass string

const (
	deliveryFailureAbandoned deliveryFailureClass = "abandoned"
	deliveryFailureDeferred  deliveryFailureClass = "deferred"
)

func (c deliveryFailureClass) String() string { return string(c) }

// isAbandoned reports whether the class is an explicit dead-letter.
func (c deliveryFailureClass) isAbandoned() bool { return c == deliveryFailureAbandoned }

// classifyAgentTerminalFailure classifies a row failed because its target agent
// is in a terminal lifecycle state.
func classifyAgentTerminalFailure(status, lastError string) deliveryFailureClass {
	switch status {
	case shared.AgentArchived:
		return deliveryFailureAbandoned
	case shared.AgentStopped:
		return deliveryFailureDeferred
	case shared.AgentError:
		// Messages to an errored agent are dead-lettered immediately so they are
		// visible and manually requeueable instead of looping retries while the
		// agent stays in error (e.g. MODEL_UNAVAILABLE).
		return deliveryFailureAbandoned
	}
	return deliveryFailureDeferred
}

// classifyDeliverySendError classifies a terminal send error.
func (a *App) classifyDeliverySendError(ctx context.Context, agentID string, err error) deliveryFailureClass {
	se, ok := shared.AsError(err)
	if !ok {
		return deliveryFailureDeferred
	}
	switch se.Code {
	case shared.CodeAgentNotRunning:
		agent, found, gerr := a.store.GetAgent(ctx, agentID)
		if gerr != nil || !found {
			return deliveryFailureAbandoned
		}
		switch agent.Status {
		case shared.AgentStopped:
			return deliveryFailureDeferred
		case shared.AgentError, shared.AgentArchived:
			return deliveryFailureAbandoned
		}
		return deliveryFailureDeferred
	case shared.CodeRuntimeUnavailable, shared.CodeRuntimeConfigRequired, shared.CodeRuntimeVersionUnsupported,
		shared.CodeNodeImmutable, shared.CodeNodeOffline:
		// Placement/config/offline problems can be fixed and retried later.
		return deliveryFailureDeferred
	case shared.CodeBadArg, shared.CodeForbidden, shared.CodeNotFound, shared.CodeUnauthorized,
		shared.CodeProtocolMismatch:
		return deliveryFailureAbandoned
	}
	return deliveryFailureAbandoned
}
