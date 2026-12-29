package node

import (
	"context"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// compactStubBackend augments stubBackend with a controllable Compact method
// (#54 C1b) so executor tests can drive success/failure without a real runtime.
type compactStubBackend struct {
	*stubBackend
	mu           sync.Mutex
	compactErr   error
	compactCalls []string
}

func (s *compactStubBackend) Compact(_ context.Context, agentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.compactCalls = append(s.compactCalls, agentID)
	return s.compactErr
}

func (s *compactStubBackend) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.compactCalls...)
}

func compactFrame(cmdID, agentID string) nodewire.Frame {
	return nodewire.Frame{
		ID:   cmdID,
		Type: nodewire.TypeAgentCompact,
		Payload: mustJSON(nodewire.AgentCompact{
			CommandID: cmdID, AgentID: agentID,
		}),
	}
}

func newCompactExecutor(t *testing.T, backend executorBackend) *Executor {
	t.Helper()
	exec := newExecutor(backend, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })
	return exec
}

// hub.agent.compact reaches backend.Compact and acks ok only after it returns.
func TestExecutorCompactDispatchesToBackend(t *testing.T) {
	stub := &compactStubBackend{stubBackend: newStubBackend()}
	stub.sessions["agent-compact"] = "sess-agent-compact"
	exec := newCompactExecutor(t, stub)

	ack := dispatchAck(t, exec, compactFrame("cmd_compact", "agent-compact"))
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("compact ack error = %+v, want ok", ack)
	}
	if got := stub.calls(); len(got) != 1 || got[0] != "agent-compact" {
		t.Fatalf("backend Compact calls = %v, want [agent-compact]", got)
	}
	if ack.SessionID != "sess-agent-compact" {
		t.Fatalf("compact ack sessionId = %q, want sess-agent-compact", ack.SessionID)
	}
}

// A compaction failure surfaces as an ack error, never ok.
func TestExecutorCompactFailureAcksErrorCode(t *testing.T) {
	stub := &compactStubBackend{
		stubBackend: newStubBackend(),
		compactErr:  &runtime.Error{Code: runtime.CodeTurnFailed, Message: "compact exploded"},
	}
	exec := newCompactExecutor(t, stub)

	ack := dispatchAck(t, exec, compactFrame("cmd_compact_fail", "agent-compact"))
	if ack.ErrorCode != runtime.CodeTurnFailed {
		t.Fatalf("compact failure ack code = %q, want %q (%+v)", ack.ErrorCode, runtime.CodeTurnFailed, ack)
	}
	if ack.Error == "" {
		t.Fatalf("compact failure ack missing error message")
	}
}

// An unsupported runtime acks COMPACT_UNSUPPORTED, both when backend.Compact
// returns runtime.ErrUnsupported and when the backend lacks the capability.
func TestExecutorCompactUnsupportedAcksUnsupported(t *testing.T) {
	t.Run("backend returns ErrUnsupported", func(t *testing.T) {
		stub := &compactStubBackend{stubBackend: newStubBackend(), compactErr: runtime.ErrUnsupported}
		exec := newCompactExecutor(t, stub)
		ack := dispatchAck(t, exec, compactFrame("cmd_compact_unsup", "agent-compact"))
		if ack.ErrorCode != nodewire.CodeAgentCompactUnsupported {
			t.Fatalf("unsupported compact ack code = %q, want %q", ack.ErrorCode, nodewire.CodeAgentCompactUnsupported)
		}
	})
	t.Run("backend lacks Compact capability", func(t *testing.T) {
		stub := newStubBackend() // no Compact method
		exec := newCompactExecutor(t, stub)
		ack := dispatchAck(t, exec, compactFrame("cmd_compact_nocap", "agent-compact"))
		if ack.ErrorCode != nodewire.CodeAgentCompactUnsupported {
			t.Fatalf("no-capability compact ack code = %q, want %q", ack.ErrorCode, nodewire.CodeAgentCompactUnsupported)
		}
	})
}

// An unsafe agent id is rejected before reaching the backend.
func TestExecutorCompactRejectsInvalidAgentID(t *testing.T) {
	stub := &compactStubBackend{stubBackend: newStubBackend()}
	exec := newCompactExecutor(t, stub)
	ack := dispatchAck(t, exec, compactFrame("cmd_compact_bad", "../escape"))
	if ack.ErrorCode != shared.CodeBadArg {
		t.Fatalf("invalid agent id compact ack code = %q, want %q", ack.ErrorCode, shared.CodeBadArg)
	}
	if len(stub.calls()) != 0 {
		t.Fatalf("backend Compact called for invalid agent id: %v", stub.calls())
	}
}
