package node

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// stubBackend is a controllable executorBackend for concurrency tests; it lets
// tests block Spawn/Send deterministically without a real runtime.
type stubBackend struct {
	mu       sync.Mutex
	agents   []string
	spawns   []runtime.AgentSpec
	sends    []stubSend
	sessions map[string]string
	versions map[string]string
	states   map[string]runtime.State
	closed   bool
	// stopCalls counts Stop invocations that reached the default handler.
	stopCalls int
	// cancelCalls counts unconditional Cancel invocations that reached the
	// default handler (token-bound cancels go through cancelTurnHook).
	cancelCalls int

	events     chan runtime.Event
	eventsOnce sync.Once

	spawnHook      func(ctx context.Context, spec runtime.AgentSpec) error
	sendHook       func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
	resultHook     func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error)
	cancelTurnHook func(ctx context.Context, agentID, expectedTurnID string) (bool, error)
	stopHook       func(ctx context.Context, agentID string) error
	cancelHook     func(ctx context.Context, agentID string) error
}

type stubSend struct {
	AgentID   string
	Text      string
	Mode      runtime.Mode
	RequestID string
}

func newStubBackend() *stubBackend {
	return &stubBackend{
		sessions: map[string]string{},
		versions: map[string]string{},
		states:   map[string]runtime.State{},
		events:   make(chan runtime.Event, 64),
	}
}

func (s *stubBackend) rememberLocked(agentID string) {
	for _, id := range s.agents {
		if id == agentID {
			return
		}
	}
	s.agents = append(s.agents, agentID)
}

func (s *stubBackend) Spawn(ctx context.Context, spec runtime.AgentSpec) error {
	if s.spawnHook != nil {
		if err := s.spawnHook(ctx, spec); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rememberLocked(spec.AgentID)
	s.spawns = append(s.spawns, spec)
	if s.sessions[spec.AgentID] == "" {
		s.sessions[spec.AgentID] = "sess-" + spec.AgentID
	}
	if s.versions[spec.AgentID] == "" {
		s.versions[spec.AgentID] = "stub-runtime-1"
	}
	s.states[spec.AgentID] = runtime.StateIdle
	return nil
}

func (s *stubBackend) SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
	if s.sendHook != nil {
		return s.sendHook(ctx, agentID, text, mode, requestID)
	}
	s.recordSend(agentID, text, mode, requestID)
	return mode, nil
}

// SendWithRequestIDResult implements resultSendBackend so executor tests can
// inject degraded/reason metadata like the real runtime.Manager does.
func (s *stubBackend) SendWithRequestIDResult(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error) {
	if s.resultHook != nil {
		s.recordSend(agentID, text, mode, requestID)
		return s.resultHook(ctx, agentID, text, mode, requestID)
	}
	applied, err := s.SendWithRequestID(ctx, agentID, text, mode, requestID)
	if err != nil {
		return runtime.DeliveryResult{}, err
	}
	return runtime.DeliveryResult{Applied: applied}, nil
}

func (s *stubBackend) recordSend(agentID, text string, mode runtime.Mode, requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sends = append(s.sends, stubSend{AgentID: agentID, Text: text, Mode: mode, RequestID: requestID})
	s.states[agentID] = runtime.StateRunning
}

func (s *stubBackend) recordSendCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sends)
}

func (s *stubBackend) sentTexts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.sends))
	for _, send := range s.sends {
		out = append(out, send.Text)
	}
	return out
}

func (s *stubBackend) Cancel(ctx context.Context, agentID string) error {
	s.mu.Lock()
	hook := s.cancelHook
	s.mu.Unlock()
	if hook != nil {
		return hook(ctx, agentID)
	}
	s.mu.Lock()
	s.cancelCalls++
	s.mu.Unlock()
	return nil
}

func (s *stubBackend) unconditionalCancelCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelCalls
}

func (s *stubBackend) CancelTurn(ctx context.Context, agentID, expectedTurnID string) (bool, error) {
	s.mu.Lock()
	hook := s.cancelTurnHook
	s.mu.Unlock()
	if hook != nil {
		return hook(ctx, agentID, expectedTurnID)
	}
	if err := s.Cancel(ctx, agentID); err != nil {
		return false, err
	}
	return true, nil
}

func (s *stubBackend) Stop(ctx context.Context, agentID string) error {
	if s.stopHook != nil {
		return s.stopHook(ctx, agentID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopCalls++
	s.states[agentID] = runtime.StateStopped
	return nil
}

func (s *stubBackend) stopCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopCalls
}

func (s *stubBackend) Events() <-chan runtime.Event { return s.events }

func (s *stubBackend) SessionID(agentID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[agentID]
}

func (s *stubBackend) RuntimeVersion(agentID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.versions[agentID]
}

func (s *stubBackend) State(agentID string) (runtime.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.states[agentID]
	if !ok {
		return "", errors.New("unknown agent")
	}
	return state, nil
}

func (s *stubBackend) Agents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.agents...)
}

func (s *stubBackend) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.eventsOnce.Do(func() { close(s.events) })
	return nil
}

// TestExecutorPerAgentFIFO proves commands for one agent run strictly in order
// (the second delivery does not start while the first is blocked).
func TestExecutorPerAgentFIFO(t *testing.T) {
	stub := newStubBackend()
	started := make(chan string, 4)
	release := make(chan struct{})

	var traceMu sync.Mutex
	var gotTraceparent string
	stub.sendHook = func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		if tp := traceparentFromContext(ctx); tp != "" {
			traceMu.Lock()
			gotTraceparent = tp
			traceMu.Unlock()
		}
		if text == "first" {
			started <- agentID
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		stub.recordSend(agentID, text, mode, requestID)
		return mode, nil
	}

	root := t.TempDir()
	exec := newExecutor(stub, root, t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	ack1 := make(chan nodewire.Ack, 1)
	ack2 := make(chan nodewire.Ack, 1)

	first := deliverFrame("dlv-fifo-1", "agent-fifo", "first", "followup", 0)
	first.Payload = mustJSON(nodewire.AgentDeliver{
		CommandID: "dlv-fifo-1", DeliveryID: "dlv-fifo-1", AgentID: "agent-fifo",
		Text: "first", Mode: "followup", Traceparent: "00-11111111111111111111111111111111-2222222222222222-01",
	})
	exec.Dispatch(first, replyTo(ack1))
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first delivery never started")
	}

	exec.Dispatch(deliverFrame("dlv-fifo-2", "agent-fifo", "second", "followup", 0), replyTo(ack2))

	// The second job must not complete while the first is still blocked.
	select {
	case ack := <-ack2:
		t.Fatalf("second command completed before the first (FIFO violated): %+v", ack)
	case <-time.After(200 * time.Millisecond):
	}
	if got := stub.recordSendCount(); got != 0 {
		t.Fatalf("second delivery invoked the runtime while first was blocked (sends=%d)", got)
	}

	close(release)
	a1 := waitAckCh(t, ack1, "fifo ack 1")
	a2 := waitAckCh(t, ack2, "fifo ack 2")
	if a1.ErrorCode != "" || a2.ErrorCode != "" {
		t.Fatalf("fifo acks = %+v / %+v", a1, a2)
	}
	if a1.AppliedMode != "followup" || a2.AppliedMode != "followup" {
		t.Fatalf("fifo applied modes = %q / %q", a1.AppliedMode, a2.AppliedMode)
	}
	if texts := stub.sentTexts(); len(texts) != 2 || texts[0] != "first" || texts[1] != "second" {
		t.Fatalf("send order = %v, want [first second]", texts)
	}
	if a1.DeliveryID != "dlv-fifo-1" || a2.DeliveryID != "dlv-fifo-2" {
		t.Fatalf("delivery ids = %q / %q", a1.DeliveryID, a2.DeliveryID)
	}

	stub.mu.Lock()
	sends := append([]stubSend(nil), stub.sends...)
	stub.mu.Unlock()
	if len(sends) != 2 || sends[0].RequestID != "dlv-fifo-1" || sends[1].RequestID != "dlv-fifo-2" {
		t.Fatalf("request ids = %+v, want delivery ids as request ids", sends)
	}
	traceMu.Lock()
	trace := gotTraceparent
	traceMu.Unlock()
	if trace != "00-11111111111111111111111111111111-2222222222222222-01" {
		t.Fatalf("traceparent passed to runtime = %q", trace)
	}

	// A duplicate of the completed first command is served from the done cache:
	// same ack, no new runtime call.
	dup := dispatchAck(t, exec, first)
	if dup.ErrorCode != "" || dup.AppliedMode != "followup" {
		t.Fatalf("duplicate ack = %+v", dup)
	}
	if got := stub.recordSendCount(); got != 2 {
		t.Fatalf("duplicate command re-ran runtime: sends=%d, want 2", got)
	}
}

// TestExecutorDifferentAgentsRunConcurrently proves workers are per-agent, not
// one global serial queue.
func TestExecutorDifferentAgentsRunConcurrently(t *testing.T) {
	stub := newStubBackend()
	blocked := make(chan string, 1)
	release := make(chan struct{})
	stub.spawnHook = func(ctx context.Context, spec runtime.AgentSpec) error {
		if spec.AgentID == "slow-agent" {
			blocked <- spec.AgentID
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}

	root := t.TempDir()
	exec := newExecutor(stub, root, t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	slowAck := make(chan nodewire.Ack, 1)
	fastAck := make(chan nodewire.Ack, 1)
	exec.Dispatch(startFrame("cmd_slow", "slow-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "slow-agent",
			Runtime: "fake",
		},
	}), replyTo(slowAck))
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("slow spawn never started")
	}
	exec.Dispatch(startFrame("cmd_fast", "fast-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "fast-agent",
			Runtime: "fake",
		},
	}), replyTo(fastAck))
	fast := waitAckCh(t, fastAck, "fast agent ack")
	if fast.ErrorCode != "" || fast.SessionID != "sess-fast-agent" {
		t.Fatalf("fast agent ack = %+v", fast)
	}
	// Slow agent is still blocked at this point.
	select {
	case ack := <-slowAck:
		t.Fatalf("slow agent ack arrived while its Spawn was blocked: %+v", ack)
	default:
	}
	close(release)
	slow := waitAckCh(t, slowAck, "slow agent ack")
	if slow.ErrorCode != "" || slow.SessionID != "sess-slow-agent" {
		t.Fatalf("slow agent ack = %+v", slow)
	}
}
