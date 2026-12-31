package codex

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapters/adapterutil"
)

func newInitTimeoutAdapter(t *testing.T) (*Adapter, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	a := &Adapter{
		emit:     adapterutil.NewEmitter(&buf),
		pending:  make(map[int64]pendingCall),
		done:     make(chan struct{}),
		agentDir: t.TempDir(),
	}
	return a, &buf
}

func decodeCodexFatalFrame(t *testing.T, buf *bytes.Buffer) adapterutil.FatalFrame {
	t.Helper()
	var frame adapterutil.FatalFrame
	if err := json.NewDecoder(bytes.NewReader(buf.Bytes())).Decode(&frame); err != nil {
		t.Fatalf("decode fatal frame: %v (%s)", err, buf.String())
	}
	return frame
}

// TestCodexInitializeRPCTimeoutGetsDedicatedCode pins #82 W3: when the codex
// app-server accepts the process but never answers `initialize` within
// initTimeout (RPC_TIMEOUT), the adapter reports the dedicated
// RUNTIME_INIT_TIMEOUT code (not generic RUNTIME_ERROR), marked retryable so a
// manager may retry — the platform still never auto-loops it.
func TestCodexInitializeRPCTimeoutGetsDedicatedCode(t *testing.T) {
	a, buf := newInitTimeoutAdapter(t)
	a.onInitialized(callResult{errCode: "RPC_TIMEOUT", errMsg: `codex app-server request "initialize" timed out`})

	frame := decodeCodexFatalFrame(t, buf)
	if frame.Type != "fatal" || frame.Error == nil {
		t.Fatalf("frame = %+v, want fatal with error", frame)
	}
	if frame.Error.Code != CodeRuntimeInitTimeout {
		t.Fatalf("fatal code = %q, want %q", frame.Error.Code, CodeRuntimeInitTimeout)
	}
	if !frame.Error.Retryable {
		t.Fatal("initialize timeout fatal must be retryable (manager-driven retry)")
	}
	if !strings.Contains(frame.Error.Message, "initialize failed") ||
		!strings.Contains(frame.Error.Message, "RPC_TIMEOUT") {
		t.Fatalf("fatal message = %q, want initialize failure with RPC_TIMEOUT", frame.Error.Message)
	}
}

// TestCodexInitializeNonTimeoutErrorKeepsGenericCode pins that other initialize
// failures keep the existing classification (no blanket retryable timeout code).
func TestCodexInitializeNonTimeoutErrorKeepsGenericCode(t *testing.T) {
	a, buf := newInitTimeoutAdapter(t)
	a.onInitialized(callResult{errCode: "RPC_ERROR", errMsg: "codex app-server initialize handshake broken"})

	frame := decodeCodexFatalFrame(t, buf)
	if frame.Error == nil || frame.Error.Code != "RUNTIME_ERROR" {
		t.Fatalf("fatal error = %+v, want RUNTIME_ERROR", frame.Error)
	}
	if frame.Error.Retryable {
		t.Fatal("generic initialize failure must stay non-retryable")
	}
}
