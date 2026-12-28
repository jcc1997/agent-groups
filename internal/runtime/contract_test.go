package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Manager: explicit AgentRuntime contract
// ---------------------------------------------------------------------------

func TestManagerAgentRuntimeContract(t *testing.T) {
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Unknown agent: every observation reports unknown/unsupported/no-cache.
	if active, known := m.ActiveTurn("missing"); active || known {
		t.Fatalf("ActiveTurn(missing) = %v, %v; want false, false", active, known)
	}
	if active, turnID, known := m.ActiveTurnInfo("missing"); active || turnID != "" || known {
		t.Fatalf("ActiveTurnInfo(missing) = %v, %q, %v; want false, \"\", false", active, turnID, known)
	}
	if !m.UnknownActiveTurnFallsBackToDB() {
		t.Fatalf("UnknownActiveTurnFallsBackToDB = false, want true (Manager keeps legacy DB fallback)")
	}
	if out, err := m.PersistToolOutput(ctx, "missing", "kb_read", "{}"); !errors.Is(err, ErrUnsupported) || out != (ToolOutput{}) {
		t.Fatalf("PersistToolOutput = %+v, %v; want zero, ErrUnsupported", out, err)
	}
	if _, err := m.State("missing"); !IsCode(err, CodeAgentNotFound) {
		t.Fatalf("State(missing) error = %v, want CodeAgentNotFound", err)
	}
	if _, ok := m.CachedDelivery("missing", "req"); ok {
		t.Fatalf("CachedDelivery(missing) = cached, want miss")
	}
	if err := m.CancelWithToken(ctx, "missing", "turn-token"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CancelWithToken(missing) = %v, want ErrUnsupported", err)
	}
	if got := m.SessionID("missing"); got != "" {
		t.Fatalf("SessionID(missing) = %q, want empty", got)
	}
	if got := m.RuntimeVersion("missing"); got != "" {
		t.Fatalf("RuntimeVersion(missing) = %q, want empty", got)
	}
	if res, err := m.SendWithSeqResult(ctx, "missing", "hello", ModeFollowup, "req-missing", 7); !IsCode(err, CodeAgentNotFound) || res.Applied != "" {
		t.Fatalf("SendWithSeqResult(missing) = %+v, %v; want CodeAgentNotFound", res, err)
	}
	m.ForgetSession("missing") // documented no-op

	// Known agent: spawn the in-process fake runtime.
	const agentID = "ag-contract-manager"
	if err := m.Spawn(ctx, specFor("fake", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if got := m.SessionID(agentID); got != "fake-"+agentID {
		t.Fatalf("SessionID = %q, want fake-%s", got, agentID)
	}
	// The fake runtime reports no vendor version: unknown until set.
	if got := m.RuntimeVersion(agentID); got != "" {
		t.Fatalf("RuntimeVersion before set = %q, want empty", got)
	}
	m.agent(agentID).setRuntimeVersion("fake-ver-7")
	if got := m.RuntimeVersion(agentID); got != "fake-ver-7" {
		t.Fatalf("RuntimeVersion = %q, want fake-ver-7", got)
	}
	if st, err := m.State(agentID); err != nil || st != StateIdle {
		t.Fatalf("State = %q, %v; want idle", st, err)
	}
	if active, known := m.ActiveTurn(agentID); active || !known {
		t.Fatalf("ActiveTurn idle = %v, %v; want false, true", active, known)
	}
	if active, turnID, known := m.ActiveTurnInfo(agentID); active || turnID != "" || !known {
		t.Fatalf("ActiveTurnInfo idle = %v, %q, %v; want false, \"\", true", active, turnID, known)
	}

	// SendWithSeqResult accepts seq (ignored in-process) and caches a
	// successful applied result by requestID.
	if _, ok := m.CachedDelivery(agentID, "req-contract-1"); ok {
		t.Fatalf("CachedDelivery before send = hit, want miss")
	}
	first, err := m.SendWithSeqResult(ctx, agentID, "hello", ModeFollowup, "req-contract-1", 42)
	if err != nil {
		t.Fatalf("SendWithSeqResult: %v", err)
	}
	if first.Applied != ModeFollowup {
		t.Fatalf("SendWithSeqResult applied = %q, want followup", first.Applied)
	}
	cached, ok := m.CachedDelivery(agentID, "req-contract-1")
	if !ok || cached != first {
		t.Fatalf("CachedDelivery = %+v, %v; want %+v, true", cached, ok, first)
	}
	// A retry with the same requestID (even with a different seq) returns the
	// cached result instead of starting a second turn.
	again, err := m.SendWithSeqResult(ctx, agentID, "hello again", ModeFollowup, "req-contract-1", 99)
	if err != nil || again != first {
		t.Fatalf("cached SendWithSeqResult = %+v, %v; want %+v, nil", again, err, first)
	}

	// Active turn identity and conditional (TurnID-bound) cancel.
	sup := m.agent(agentID)
	sup.mu.Lock()
	sup.state = StateRunning
	sup.currentTurnID = "turn-77"
	sup.mu.Unlock()
	if active, known := m.ActiveTurn(agentID); !active || !known {
		t.Fatalf("ActiveTurn running = %v, %v; want true, true", active, known)
	}
	if active, turnID, known := m.ActiveTurnInfo(agentID); !active || turnID != "turn-77" || !known {
		t.Fatalf("ActiveTurnInfo running = %v, %q, %v; want true, turn-77, true", active, turnID, known)
	}
	if st, err := m.State(agentID); err != nil || st != StateRunning {
		t.Fatalf("State running = %q, %v; want running", st, err)
	}
	if cancelled, err := m.CancelTurn(ctx, agentID, "turn-other"); err != nil || cancelled {
		t.Fatalf("CancelTurn mismatch = %v, %v; want false, nil", cancelled, err)
	}
	if cancelled, err := m.CancelTurn(ctx, agentID, "turn-77"); err != nil || !cancelled {
		t.Fatalf("CancelTurn match = %v, %v; want true, nil", cancelled, err)
	}
	// Token-bound cancel is unsupported in-process.
	if err := m.CancelWithToken(ctx, agentID, "turn-77"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("CancelWithToken = %v, want ErrUnsupported", err)
	}
	// ForgetSession is a no-op for the in-process manager (no separate cache).
	m.ForgetSession(agentID)
	if got := m.SessionID(agentID); got != "fake-"+agentID {
		t.Fatalf("SessionID after ForgetSession = %q, want unchanged", got)
	}
}

// ---------------------------------------------------------------------------
// Legacy Port adapter: fallback chain + unknown/unsupported defaults
// ---------------------------------------------------------------------------

type portOnlyFake struct {
	spawns      []AgentSpec
	sends       []string
	cancels     []string
	stops       []string
	events      chan Event
	sendApplied Mode
	sendErr     error
}

func newPortOnlyFake() *portOnlyFake {
	return &portOnlyFake{events: make(chan Event, 8)}
}

func (p *portOnlyFake) Spawn(_ context.Context, spec AgentSpec) error {
	p.spawns = append(p.spawns, spec)
	return nil
}

func (p *portOnlyFake) Send(_ context.Context, agentID, text string, mode Mode) (Mode, error) {
	p.sends = append(p.sends, agentID+":"+text)
	return p.sendApplied, p.sendErr
}

func (p *portOnlyFake) Cancel(_ context.Context, agentID string) error {
	p.cancels = append(p.cancels, agentID)
	return nil
}

func (p *portOnlyFake) Stop(_ context.Context, agentID string) error {
	p.stops = append(p.stops, agentID)
	return nil
}

func (p *portOnlyFake) Events() <-chan Event { return p.events }

type seqResultFake struct {
	*portOnlyFake
	calls []string
	req   string
	seq   int64
	res   DeliveryResult
}

func (f *seqResultFake) SendWithSeqResult(_ context.Context, _ string, _ string, _ Mode, requestID string, seq int64) (DeliveryResult, error) {
	f.calls = append(f.calls, "SendWithSeqResult")
	f.req, f.seq = requestID, seq
	return f.res, nil
}

func (f *seqResultFake) SendWithSeq(_ context.Context, _ string, _ string, mode Mode, requestID string, seq int64) (Mode, error) {
	f.calls = append(f.calls, "SendWithSeq")
	return ModeFollowup, nil
}

func (f *seqResultFake) SendWithRequestIDResult(_ context.Context, _ string, _ string, _ Mode, requestID string) (DeliveryResult, error) {
	f.calls = append(f.calls, "SendWithRequestIDResult")
	return DeliveryResult{}, nil
}

func (f *seqResultFake) SendWithRequestID(_ context.Context, _ string, _ string, _ Mode, requestID string) (Mode, error) {
	f.calls = append(f.calls, "SendWithRequestID")
	return ModeFollowup, nil
}

type seqOnlyFake struct {
	*portOnlyFake
	seqCalls int
	req      string
	seq      int64
}

func (f *seqOnlyFake) SendWithSeq(_ context.Context, _ string, _ string, mode Mode, requestID string, seq int64) (Mode, error) {
	f.seqCalls++
	f.req, f.seq = requestID, seq
	return "", nil // empty Applied must normalize to the requested mode
}

func (f *seqOnlyFake) SendWithRequestIDResult(_ context.Context, _ string, _ string, _ Mode, _ string) (DeliveryResult, error) {
	f.seqCalls = -1000
	return DeliveryResult{Applied: ModeFollowup}, nil
}

type requestResultFake struct {
	*portOnlyFake
	calls   int
	req     string
	applied Mode
}

func (f *requestResultFake) SendWithRequestIDResult(_ context.Context, _ string, _ string, mode Mode, requestID string) (DeliveryResult, error) {
	f.calls++
	f.req = requestID
	f.applied = mode
	return DeliveryResult{}, nil // empty Applied must normalize
}

func (f *requestResultFake) SendWithRequestID(_ context.Context, _ string, _ string, _ Mode, _ string) (Mode, error) {
	f.calls = -1000
	return ModeFollowup, nil
}

type requestIDFake struct {
	*portOnlyFake
	calls int
	req   string
}

func (f *requestIDFake) SendWithRequestID(_ context.Context, _ string, _ string, mode Mode, requestID string) (Mode, error) {
	f.calls++
	f.req = requestID
	return "", nil // empty Applied must normalize
}

func TestAsAgentRuntimeLegacyPortFallback(t *testing.T) {
	if got := AsAgentRuntime(nil); got != nil {
		t.Fatalf("AsAgentRuntime(nil) = %v, want nil", got)
	}
	// Already an AgentRuntime: returned unchanged.
	manager := &Manager{}
	if got := AsAgentRuntime(manager); got != manager {
		t.Fatalf("AsAgentRuntime(*Manager) returned a wrapper, want same instance")
	}

	ctx := context.Background()

	t.Run("port only uses Send and defaults unknown", func(t *testing.T) {
		base := newPortOnlyFake()
		base.sendApplied = "" // Port.Send returning empty must normalize to mode
		rt := AsAgentRuntime(base)
		if rt == nil {
			t.Fatalf("AsAgentRuntime = nil")
		}
		// Port methods delegate.
		if err := rt.Spawn(ctx, AgentSpec{AgentID: "a"}); err != nil || len(base.spawns) != 1 {
			t.Fatalf("Spawn delegate: err=%v spawns=%d", err, len(base.spawns))
		}
		if err := rt.Cancel(ctx, "a"); err != nil || len(base.cancels) != 1 {
			t.Fatalf("Cancel delegate: err=%v cancels=%d", err, len(base.cancels))
		}
		if err := rt.Stop(ctx, "a"); err != nil || len(base.stops) != 1 {
			t.Fatalf("Stop delegate: err=%v stops=%d", err, len(base.stops))
		}
		if rt.Events() != base.events {
			t.Fatalf("Events returned a different channel")
		}
		res, err := rt.SendWithSeqResult(ctx, "a", "hi", ModeSteer, "req-1", 5)
		if err != nil || res.Applied != ModeSteer {
			t.Fatalf("SendWithSeqResult = %+v, %v; want steer, nil", res, err)
		}
		if len(base.sends) != 1 || base.sends[0] != "a:hi" {
			t.Fatalf("fallback Send calls = %v", base.sends)
		}

		if active, known := rt.ActiveTurn("a"); active || known {
			t.Fatalf("ActiveTurn = %v, %v; want false, false", active, known)
		}
		if active, turnID, known := rt.ActiveTurnInfo("a"); active || turnID != "" || known {
			t.Fatalf("ActiveTurnInfo = %v, %q, %v; want false, \"\", false", active, turnID, known)
		}
		if !rt.UnknownActiveTurnFallsBackToDB() {
			t.Fatalf("UnknownActiveTurnFallsBackToDB = false, want true (legacy Port keeps DB fallback)")
		}
		if out, err := rt.PersistToolOutput(ctx, "a", "kb_read", "{}"); !errors.Is(err, ErrUnsupported) || out != (ToolOutput{}) {
			t.Fatalf("PersistToolOutput = %+v, %v; want zero, ErrUnsupported", out, err)
		}
		if _, err := rt.State("a"); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("State error = %v, want ErrUnsupported", err)
		}
		if _, ok := rt.CachedDelivery("a", "req-1"); ok {
			t.Fatalf("CachedDelivery = hit, want miss")
		}
		if cancelled, err := rt.CancelTurn(ctx, "a", "turn"); cancelled || !errors.Is(err, ErrUnsupported) {
			t.Fatalf("CancelTurn = %v, %v; want false, ErrUnsupported", cancelled, err)
		}
		if err := rt.CancelWithToken(ctx, "a", "token"); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("CancelWithToken = %v, want ErrUnsupported", err)
		}
		if got := rt.SessionID("a"); got != "" {
			t.Fatalf("SessionID = %q, want empty", got)
		}
		if got := rt.RuntimeVersion("a"); got != "" {
			t.Fatalf("RuntimeVersion = %q, want empty", got)
		}
		rt.ForgetSession("a") // no-op
	})

	t.Run("priority SendWithSeqResult over legacy send methods", func(t *testing.T) {
		f := &seqResultFake{portOnlyFake: newPortOnlyFake(), res: DeliveryResult{Applied: ModeSteer}}
		rt := AsAgentRuntime(f)
		res, err := rt.SendWithSeqResult(ctx, "a", "hi", ModeFollowup, "req-2", 11)
		if err != nil || res.Applied != ModeSteer {
			t.Fatalf("result = %+v, %v", res, err)
		}
		if len(f.calls) != 1 || f.calls[0] != "SendWithSeqResult" {
			t.Fatalf("send calls = %v, want [SendWithSeqResult]", f.calls)
		}
		if f.req != "req-2" || f.seq != 11 {
			t.Fatalf("request/seq = %q/%d, want req-2/11", f.req, f.seq)
		}
		if len(f.portOnlyFake.sends) != 0 {
			t.Fatalf("Port.Send called after SendWithSeqResult = %v", f.portOnlyFake.sends)
		}
	})

	t.Run("SendWithSeq preferred over SendWithRequestIDResult", func(t *testing.T) {
		f := &seqOnlyFake{portOnlyFake: newPortOnlyFake()}
		rt := AsAgentRuntime(f)
		res, err := rt.SendWithSeqResult(ctx, "a", "hi", ModeSteer, "req-3", 12)
		if err != nil || res.Applied != ModeSteer {
			t.Fatalf("result = %+v, %v; want normalized steer", res, err)
		}
		if f.seqCalls != 1 || f.req != "req-3" || f.seq != 12 {
			t.Fatalf("SendWithSeq calls=%d req=%q seq=%d", f.seqCalls, f.req, f.seq)
		}
		if len(f.portOnlyFake.sends) != 0 {
			t.Fatalf("Port.Send called = %v", f.portOnlyFake.sends)
		}
	})

	t.Run("SendWithRequestIDResult preferred over SendWithRequestID", func(t *testing.T) {
		f := &requestResultFake{portOnlyFake: newPortOnlyFake()}
		rt := AsAgentRuntime(f)
		res, err := rt.SendWithSeqResult(ctx, "a", "hi", ModeSteer, "req-4", 13)
		if err != nil || res.Applied != ModeSteer {
			t.Fatalf("result = %+v, %v; want normalized steer", res, err)
		}
		if f.calls != 1 || f.req != "req-4" || f.applied != ModeSteer {
			t.Fatalf("SendWithRequestIDResult calls=%d req=%q mode=%q", f.calls, f.req, f.applied)
		}
	})

	t.Run("SendWithRequestID preferred over Send", func(t *testing.T) {
		f := &requestIDFake{portOnlyFake: newPortOnlyFake()}
		rt := AsAgentRuntime(f)
		res, err := rt.SendWithSeqResult(ctx, "a", "hi", ModeFollowup, "req-5", 14)
		if err != nil || res.Applied != ModeFollowup {
			t.Fatalf("result = %+v, %v; want normalized followup", res, err)
		}
		if f.calls != 1 || f.req != "req-5" {
			t.Fatalf("SendWithRequestID calls=%d req=%q", f.calls, f.req)
		}
	})

	t.Run("existing optional extensions are delegated", func(t *testing.T) {
		f := &richLegacyFake{
			portOnlyFake: newPortOnlyFake(),
			active:       true, activeKnown: true, turnID: "turn-rich",
			state:  StateRunning,
			cached: DeliveryResult{Applied: ModeSteer}, cachedOK: true,
			cancelled: true, session: "sess-rich", version: "ver-rich",
			toolOutput: ToolOutput{TmpDir: "/node/tmp", File: "output.txt", Bytes: 12},
		}
		rt := AsAgentRuntime(f)
		if active, known := rt.ActiveTurn("a"); !active || !known {
			t.Fatalf("ActiveTurn = %v, %v", active, known)
		}
		if active, turnID, known := rt.ActiveTurnInfo("a"); !active || turnID != "turn-rich" || !known {
			t.Fatalf("ActiveTurnInfo = %v, %q, %v", active, turnID, known)
		}
		if st, err := rt.State("a"); err != nil || st != StateRunning {
			t.Fatalf("State = %q, %v", st, err)
		}
		if res, ok := rt.CachedDelivery("a", "req"); !ok || res.Applied != ModeSteer {
			t.Fatalf("CachedDelivery = %+v, %v", res, ok)
		}
		if cancelled, err := rt.CancelTurn(ctx, "a", "turn-rich"); err != nil || !cancelled {
			t.Fatalf("CancelTurn = %v, %v", cancelled, err)
		}
		if err := rt.CancelWithToken(ctx, "a", "tok"); err != nil {
			t.Fatalf("CancelWithToken = %v", err)
		}
		if got := rt.SessionID("a"); got != "sess-rich" {
			t.Fatalf("SessionID = %q", got)
		}
		if got := rt.RuntimeVersion("a"); got != "ver-rich" {
			t.Fatalf("RuntimeVersion = %q", got)
		}
		if out, err := rt.PersistToolOutput(ctx, "a", "kb_read", "{}"); err != nil || out != f.toolOutput {
			t.Fatalf("PersistToolOutput = %+v, %v; want %+v, nil", out, err, f.toolOutput)
		}
		rt.ForgetSession("a")
		if len(f.forgotten) != 1 || f.forgotten[0] != "a" {
			t.Fatalf("ForgetSession calls = %v", f.forgotten)
		}
	})
}

// richLegacyFake implements Port plus the optional extension methods a test
// fake such as app's fakeRuntime may provide.
type richLegacyFake struct {
	*portOnlyFake
	active      bool
	activeKnown bool
	turnID      string
	state       State
	stateErr    error
	cached      DeliveryResult
	cachedOK    bool
	cancelled   bool
	cancelErr   error
	tokenErr    error
	session     string
	version     string
	forgotten   []string
	toolOutput  ToolOutput
	toolErr     error
}

func (f *richLegacyFake) ActiveTurn(string) (bool, bool) { return f.active, f.activeKnown }
func (f *richLegacyFake) ActiveTurnInfo(string) (bool, string, bool) {
	return f.active, f.turnID, f.activeKnown
}
func (f *richLegacyFake) State(string) (State, error) { return f.state, f.stateErr }
func (f *richLegacyFake) CachedDelivery(string, string) (DeliveryResult, bool) {
	return f.cached, f.cachedOK
}
func (f *richLegacyFake) CancelTurn(context.Context, string, string) (bool, error) {
	return f.cancelled, f.cancelErr
}
func (f *richLegacyFake) CancelWithToken(context.Context, string, string) error {
	return f.tokenErr
}
func (f *richLegacyFake) SessionID(string) string      { return f.session }
func (f *richLegacyFake) RuntimeVersion(string) string { return f.version }
func (f *richLegacyFake) ForgetSession(agentID string) { f.forgotten = append(f.forgotten, agentID) }
func (f *richLegacyFake) PersistToolOutput(context.Context, string, string, string) (ToolOutput, error) {
	return f.toolOutput, f.toolErr
}
