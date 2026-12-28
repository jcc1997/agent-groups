package runtime

import (
	"errors"
	"fmt"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// Error codes are the unified runtime error model from D2 §1.4. The manager
// maps adapter/plugin failures onto these codes so the domain can distinguish
// retryable transport problems from contract violations.
const (
	CodeBusy                  = "BUSY"
	CodeUnsupportedMode       = "UNSUPPORTED_MODE"
	CodeTurnFailed            = "TURN_FAILED"
	CodeDeliverTimeout        = "DELIVER_TIMEOUT"
	CodeProtocolMismatch      = "PROTOCOL_MISMATCH"
	CodePluginVersionMismatch = "PLUGIN_VERSION_MISMATCH"

	// Manager-internal codes (not part of the external D2 table but exposed to
	// the hub so it can render actionable state).
	CodeAgentNotFound = "AGENT_NOT_FOUND"
	CodeNotReady      = "NOT_READY"
	CodeInvalidSpec   = "INVALID_ARGUMENT"
	CodeStopped       = "STOPPED"
	CodeInternal      = "INTERNAL_ERROR"
	// CodeDriverFrameTooLarge reports a driver frame line above
	// adapterproto.MaxLineBytes; the supervisor cancels the driver and treats
	// it as a driver failure.
	CodeDriverFrameTooLarge = "DRIVER_FRAME_TOO_LARGE"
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
	code, retryable := adapterutil.NormalizeError(e.Code, e.Message, e.Retryable)
	return &Error{Code: code, Message: e.Message, Retryable: retryable}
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

// errStopped is an internal sentinel: the supervisor is shutting down and must
// not restart the runtime.
var errStopped = newError(CodeStopped, false, "agent runtime is stopping")
