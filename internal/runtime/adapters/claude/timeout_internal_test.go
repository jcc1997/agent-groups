package claude

import (
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// TestClaudeTurnTimeoutDefaultDisabledAndExplicitClamp verifies the claude
// adapter has no default whole-turn wall-clock timeout and only clamps an
// explicit opt-in override to the 30m ceiling.
func TestClaudeTurnTimeoutDefaultDisabledAndExplicitClamp(t *testing.T) {
	cwd := t.TempDir()
	newAdapter := func(ms int) *Adapter {
		t.Helper()
		a, err := New(Config{
			Config:        adapterproto.Config{Cwd: cwd},
			TurnTimeoutMs: ms,
		})
		if err != nil {
			t.Fatalf("New(TurnTimeoutMs=%d): %v", ms, err)
		}
		return a
	}

	defaultAdapter := newAdapter(0)
	if defaultAdapter.turnTimeout != 0 {
		t.Fatalf("default turnTimeout = %s, want disabled (0)", defaultAdapter.turnTimeout)
	}
	defaultAdapter.turns.SetHost(testTurnHost{})
	defaultAdapter.turns.HandleSend(adapterproto.Inbound{Type: "send", RequestID: "req-default", Text: "hi", Mode: "followup"}, "followup")
	if defaultAdapter.turns.ActiveTurn() == nil {
		t.Fatal("default adapter did not start a turn")
	}
	if ch := defaultAdapter.turns.TimeoutChan(); ch != nil {
		t.Fatal("default adapter armed a turn timeout timer")
	}
	defaultAdapter.turns.FinishTurn("completed", nil, "")

	explicit := newAdapter(600000)
	if explicit.turnTimeout != 10*time.Minute {
		t.Fatalf("explicit turnTimeout = %s, want 10m", explicit.turnTimeout)
	}
	explicit.turns.SetHost(testTurnHost{})
	explicit.turns.HandleSend(adapterproto.Inbound{Type: "send", RequestID: "req-explicit", Text: "hi", Mode: "followup"}, "followup")
	if explicit.turns.ActiveTurn() == nil {
		t.Fatal("explicit adapter did not start a turn")
	}
	if ch := explicit.turns.TimeoutChan(); ch == nil {
		t.Fatal("explicit adapter did not arm a turn timeout timer")
	}
	explicit.turns.FinishTurn("completed", nil, "")

	clamped := newAdapter(int((31 * time.Minute) / time.Millisecond))
	if clamped.turnTimeout != maxTurnTimeout {
		t.Fatalf("over-ceiling turnTimeout = %s, want %s", clamped.turnTimeout, maxTurnTimeout)
	}
}
