package shared

import (
	"errors"
	"fmt"
	"net/http"
)

// Error codes shared by the boss HTTP API and the MCP tool surface (D3 §4).
const (
	CodeBadArg                    = "BAD_ARG"
	CodeUnauthorized              = "UNAUTHORIZED"
	CodeTokenRevoked              = "TOKEN_REVOKED"
	CodeForbidden                 = "FORBIDDEN"
	CodeNotFound                  = "NOT_FOUND"
	CodeConflict                  = "CONFLICT"
	CodeRoomClosed                = "ROOM_CLOSED"
	CodeNotCaughtUp               = "NOT_CAUGHT_UP"
	CodeAsyncBusy                 = "ASYNC_BUSY"
	CodeRateLimited               = "RATE_LIMITED"
	CodePayloadTooLarge           = "PAYLOAD_TOO_LARGE"
	CodeToolFailed                = "TOOL_FAILED"
	CodeToolForbidden             = "TOOL_FORBIDDEN"
	CodeToolNotFound              = "TOOL_NOT_FOUND"
	CodeRuntimeUnavailable        = "RUNTIME_UNAVAILABLE"
	CodeRuntimeVersionUnsupported = "RUNTIME_VERSION_UNSUPPORTED"
	// CodeRuntimeConfigRequired means the runtime needs explicit model/provider
	// configuration before it can start a turn (B7 real smoke: DSH).
	CodeRuntimeConfigRequired = "RUNTIME_CONFIG_REQUIRED"
	CodeProtocolMismatch      = "PROTOCOL_MISMATCH"
	// Node execution / placement codes (M6.3, D8 §5/§10.2).
	CodeNodeOffline              = "NODE_OFFLINE"
	CodeNodeImmutable            = "NODE_IMMUTABLE"
	CodeNodeVersionIncompatible  = "NODE_VERSION_INCOMPATIBLE"
	CodeNodeUpdateUnavailable    = "NODE_UPDATE_UNAVAILABLE"
	CodeUpdateFailed             = "UPDATE_FAILED"
	CodeModelsRefreshUnsupported = "MODELS_REFRESH_UNSUPPORTED"
	CodeAgentNotRunning          = "AGENT_NOT_RUNNING"
	// CodeWakeTimeout is returned when an implicit wake (hub.agent.start sent
	// before a delivery / after AGENT_NOT_RUNNING) does not get a node start ack.
	CodeWakeTimeout = "WAKE_TIMEOUT"
	// CodeNodeAckTimeout is returned when a connected node does not acknowledge
	// a bounded command (e.g. hub.node.models.refresh) in time.
	CodeNodeAckTimeout = "NODE_ACK_TIMEOUT"
	CodeInternal       = "INTERNAL"
	// M7 secretary / meeting / knowledge codes (D3 §13.7).
	CodeSecretaryExists           = "SECRETARY_EXISTS"
	CodeSecretaryNotCreated       = "SECRETARY_NOT_CREATED"
	CodeSecretaryUndeletable      = "SECRETARY_UNDELETABLE"
	CodeSecretaryRequired         = "SECRETARY_REQUIRED"
	CodeMeetingStateConflict      = "MEETING_STATE_CONFLICT"
	CodeMeetingParticipantInvalid = "MEETING_PARTICIPANT_INVALID"
	CodeKnowledgePathInvalid      = "KNOWLEDGE_PATH_INVALID"
	CodeKnowledgeRootForbidden    = "KNOWLEDGE_ROOT_FORBIDDEN"
)

// Error is the structured error payload of the envelope (D3 §3.1).
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Hint      string `json:"hint,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
	Details   any    `json:"details,omitempty"`
}

// Error implements the error interface.
func (e *Error) Error() string { return e.Code + ": " + e.Message }

// NewError builds a structured domain error.
func NewError(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Errorf builds a structured domain error with formatting.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// WithHint returns a copy carrying a user-facing hint.
func (e *Error) WithHint(hint string) *Error {
	c := *e
	c.Hint = hint
	return &c
}

// WithRetryable returns a copy marked retryable.
func (e *Error) WithRetryable() *Error {
	c := *e
	c.Retryable = true
	return &c
}

// AsError extracts a *Error from err, if any.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// Convenience constructors (keep call sites short and consistent).

// BadArg reports an invalid or missing argument.
func BadArg(msg string) *Error { return NewError(CodeBadArg, msg) }

// Forbidden reports an authorization failure for a valid identity.
func Forbidden(msg string) *Error { return NewError(CodeForbidden, msg) }

// NotFound reports a missing resource.
func NotFound(msg string) *Error { return NewError(CodeNotFound, msg) }

// ForbiddenTool reports a role/policy tool denial (D3 §4 TOOL_FORBIDDEN).
func ForbiddenTool(msg string) *Error { return NewError(CodeToolForbidden, msg) }

// Conflict reports a state conflict.
func Conflict(msg string) *Error { return NewError(CodeConflict, msg) }

// InternalErr reports an unexpected server-side failure.
func InternalErr(msg string) *Error { return NewError(CodeInternal, msg) }

// HTTPStatus maps an error code to the HTTP status from D3 §4.
func HTTPStatus(code string) int {
	switch code {
	case CodeBadArg, CodeProtocolMismatch:
		return http.StatusBadRequest
	case CodeMeetingParticipantInvalid, CodeKnowledgePathInvalid:
		return http.StatusBadRequest
	case CodeUnauthorized, CodeTokenRevoked:
		return http.StatusUnauthorized
	case CodeForbidden, CodeToolForbidden, CodeToolNotFound, CodeSecretaryUndeletable, CodeKnowledgeRootForbidden:
		return http.StatusForbidden
	case CodeNotFound, CodeSecretaryNotCreated:
		return http.StatusNotFound
	case CodeConflict, CodeRoomClosed, CodeNotCaughtUp, CodeNodeImmutable, CodeAgentNotRunning,
		CodeSecretaryExists, CodeSecretaryRequired, CodeMeetingStateConflict,
		CodeNodeVersionIncompatible, CodeNodeUpdateUnavailable, CodeModelsRefreshUnsupported:
		return http.StatusConflict
	case CodeAsyncBusy, CodeRateLimited:
		return http.StatusTooManyRequests
	case CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeRuntimeUnavailable, CodeRuntimeVersionUnsupported, CodeNodeOffline:
		return http.StatusServiceUnavailable
	case CodeWakeTimeout, CodeNodeAckTimeout:
		return http.StatusGatewayTimeout
	case CodeToolFailed:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}

// RuntimeConfigRequired is the actionable fail-fast error for runtimes that
// cannot fall back to a CLI default model (DSH needs model + provider).
func RuntimeConfigRequired(runtimeName, missing string) *Error {
	return NewError(CodeRuntimeConfigRequired,
		"runtime "+runtimeName+" requires explicit "+missing+" before start").
		WithHint("PATCH /api/v1/agents/{id}/config with {\"model\":\"...\",\"provider\":\"...\"} (provider needs a *_API_KEY env), then start the agent").
		WithRetryable()
}
