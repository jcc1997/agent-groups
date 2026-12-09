package runtime

import (
	"errors"
	"fmt"

	"agent-groups/internal/runtime/adapterproto"
)

// Error codes are the unified runtime error model from D2 §1.4. The manager
// maps adapter/plugin failures onto these codes so the domain can distinguish
// retryable transport problems from contract violations.
const (
	CodeRuntimeNotFound           = "RUNTIME_NOT_FOUND"
	CodeRuntimeVersionUnsupported = "RUNTIME_VERSION_UNSUPPORTED"
	CodeAuthRequired              = "AUTH_REQUIRED"
	CodeSpawnFailed               = "SPAWN_FAILED"
	CodeReadyTimeout              = "READY_TIMEOUT"
	CodeBusy                      = "BUSY"
	CodeUnsupportedMode           = "UNSUPPORTED_MODE"
	CodeTurnFailed                = "TURN_FAILED"
	CodeDeliverTimeout            = "DELIVER_TIMEOUT"
	CodeProtocolMismatch          = "PROTOCOL_MISMATCH"
	CodePluginVersionMismatch     = "PLUGIN_VERSION_MISMATCH"

	// Manager-internal codes (not part of the external D2 table but exposed to
	// the hub so it can render actionable state).
	CodeAgentNotFound = "AGENT_NOT_FOUND"
	CodeNotReady      = "NOT_READY"
	CodeInvalidSpec   = "INVALID_ARGUMENT"
	CodeStopped       = "STOPPED"
	CodeInternal      = "INTERNAL_ERROR"
)

// Error is a structured runtime error carrying a D2 error code.
type Error struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

func newError(code string, retryable bool, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Retryable: retryable}
}

func errorFromProto(e *adapterproto.Error) *Error {
	if e == nil {
		return newError(CodeInternal, false, "runtime reported an unspecified error")
	}
	return &Error{Code: e.Code, Message: e.Message, Retryable: e.Retryable}
}

// IsCode reports whether err is (or wraps) a *Error with one of the codes.
func IsCode(err error, codes ...string) bool {
	var re *Error
	if !errors.As(err, &re) {
		return false
	}
	for _, code := range codes {
		if re.Code == code {
			return true
		}
	}
	return false
}

// CodeOf returns the structured error code of err, or "" when it is not a
// runtime error.
func CodeOf(err error) string {
	var re *Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

// errStopped is an internal sentinel: the supervisor is shutting down and must
// not restart the runtime.
var errStopped = newError(CodeStopped, false, "agent runtime is stopping")
