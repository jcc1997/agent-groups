package pi

import (
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

type timeoutTestHost struct{}

func (timeoutTestHost) BeginTurn(adapterproto.Inbound) bool { return true }
func (timeoutTestHost) InjectSteer(*adapterutil.Turn, adapterproto.Inbound) adapterutil.SteerResult {
	return adapterutil.SteerUnavailable
}
func (timeoutTestHost) AbandonActiveTurn(*adapterutil.Turn) {}
func (timeoutTestHost) TurnFinished(*adapterutil.Turn)      {}
func (timeoutTestHost) Logf(string, ...any)                 {}

// TestPiTurnTimeoutDefaultDisabledAndExplicitClamp verifies the pi adapter
// disables whole-turn wall-clock timeouts by default and clamps an explicit
// opt-in override to the 30m ceiling.
func TestPiTurnTimeoutDefaultDisabledAndExplicitClamp(t *testing.T) {
	defaultAdapter, err := New(Config{})
	if err != nil {
		t.Fatalf("New default: %v", err)
	}
	if got := defaultAdapter.turnTimeout(); got != 0 {
		t.Fatalf("default turnTimeout = %s, want disabled (0)", got)
	}
	defaultAdapter.turns.SetHost(timeoutTestHost{})
	defaultAdapter.turns.HandleSend(adapterproto.Inbound{Type: "send", RequestID: "req-default", Text: "hi", Mode: "followup"}, "followup")
	if defaultAdapter.turns.ActiveTurn() == nil {
		t.Fatal("default adapter did not start a turn")
	}
	if ch := defaultAdapter.turns.TimeoutChan(); ch != nil {
		t.Fatal("default adapter armed a turn timeout timer")
	}
	defaultAdapter.turns.FinishTurn("completed", nil, "")

	explicit, err := New(Config{TurnTimeoutMs: 600000})
	if err != nil {
		t.Fatalf("New explicit: %v", err)
	}
	if got := explicit.turnTimeout(); got != 10*time.Minute {
		t.Fatalf("explicit turnTimeout = %s, want 10m", got)
	}
	explicit.turns.SetHost(timeoutTestHost{})
	explicit.turns.HandleSend(adapterproto.Inbound{Type: "send", RequestID: "req-explicit", Text: "hi", Mode: "followup"}, "followup")
	if explicit.turns.ActiveTurn() == nil {
		t.Fatal("explicit adapter did not start a turn")
	}
	if ch := explicit.turns.TimeoutChan(); ch == nil {
		t.Fatal("explicit adapter did not arm a turn timeout timer")
	}
	explicit.turns.FinishTurn("completed", nil, "")

	clamped, err := New(Config{TurnTimeoutMs: int((31 * time.Minute) / time.Millisecond)})
	if err != nil {
		t.Fatalf("New clamped: %v", err)
	}
	if got := clamped.turnTimeout(); got != maxTurnTimeout {
		t.Fatalf("over-ceiling turnTimeout = %s, want %s", got, maxTurnTimeout)
	}
}
