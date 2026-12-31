package codex

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// TestCodexTurnTimeoutNormalizeDefaultDisabledAndClamp verifies codex has no
// default whole-turn wall-clock limit and clamps explicit opt-in overrides to
// 30s..30m.
func TestCodexTurnTimeoutNormalizeDefaultDisabledAndClamp(t *testing.T) {
	cwd := t.TempDir()
	cases := []struct {
		name string
		in   int64
		want int64
	}{
		{"default disabled", 0, 0},
		{"explicit 10m honored", 600000, 600000},
		{"above ceiling clamps to 30m", 2400000, 1800000},
		{"below floor clamps to 30s", 1000, 30000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{
				Config:        adapterproto.Config{Cwd: cwd},
				TurnTimeoutMs: tc.in,
			}
			if err := cfg.normalize(); err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if cfg.TurnTimeoutMs != tc.want {
				t.Fatalf("TurnTimeoutMs = %d, want %d", cfg.TurnTimeoutMs, tc.want)
			}
		})
	}
}

func newTimerGuardAdapter(t *testing.T, timeoutMs int64) *Adapter {
	t.Helper()
	var buf bytes.Buffer
	a := &Adapter{
		cfg:     Config{TurnTimeoutMs: timeoutMs},
		emit:    adapterutil.NewEmitter(&buf),
		pending: make(map[int64]pendingCall),
		timerCh: make(chan timerEvent, 16),
		done:    make(chan struct{}),
	}
	a.turns = newTestTurnEngine(a)
	return a
}

// TestCodexDefaultTurnTimeoutSchedulesNoTimer verifies both timerTurnLimit
// scheduling paths (turn/start ack and turn/started) do not arm a timer when
// TurnTimeoutMs is 0, while an explicit timeout still does.
func TestCodexDefaultTurnTimeoutSchedulesNoTimer(t *testing.T) {
	a := newTimerGuardAdapter(t, 0)
	startActiveTurn(a.turns, "req-1", "turn-1")
	a.turnSeq = 1
	a.onTurnStarted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"turn-1"}}`))
	select {
	case ev := <-a.timerCh:
		t.Fatalf("default codex scheduled timer event %+v, want none", ev)
	case <-time.After(50 * time.Millisecond):
	}

	// Drive the turn/start ack callback directly to cover the second schedule
	// site without a vendor process.
	a2 := newTimerGuardAdapter(t, 0)
	startActiveTurn(a2.turns, "req-2", "turn-2")
	if !a2.beginTurn(adapterproto.Inbound{Type: "send", RequestID: "req-2", Text: "hi", Mode: "followup"}) {
		t.Fatal("beginTurn returned false")
	}
	call, ok := a2.pending[a2.nextID]
	if !ok {
		t.Fatal("beginTurn did not register turn/start request")
	}
	call.cb(callResult{result: json.RawMessage(`{"turn":{"id":"turn-2"}}`)})
	select {
	case ev := <-a2.timerCh:
		t.Fatalf("default codex turn/start ack scheduled timer event %+v, want none", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestCodexExplicitTurnTimeoutSchedulesTimer(t *testing.T) {
	a := newTimerGuardAdapter(t, 20)
	startActiveTurn(a.turns, "req-3", "turn-3")
	a.turnSeq = 3
	a.onTurnStarted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"turn-3"}}`))
	got := waitTimerEvent(t, a.timerCh)
	if got.kind != timerTurnLimit {
		t.Fatalf("timer event kind = %v, want timerTurnLimit", got.kind)
	}

	a2 := newTimerGuardAdapter(t, 20)
	startActiveTurn(a2.turns, "req-4", "turn-4")
	if !a2.beginTurn(adapterproto.Inbound{Type: "send", RequestID: "req-4", Text: "hi", Mode: "followup"}) {
		t.Fatal("beginTurn returned false")
	}
	call, ok := a2.pending[a2.nextID]
	if !ok {
		t.Fatal("beginTurn did not register turn/start request")
	}
	call.cb(callResult{result: json.RawMessage(`{"turn":{"id":"turn-4"}}`)})
	sawLimit := false
	for i := 0; i < 2 && !sawLimit; i++ {
		ev := waitTimerEvent(t, a2.timerCh)
		if ev.kind == timerTurnLimit {
			sawLimit = true
		}
	}
	if !sawLimit {
		t.Fatal("explicit codex turn/start ack did not schedule timerTurnLimit")
	}
}

func waitTimerEvent(t *testing.T, ch <-chan timerEvent) timerEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for codex timer event")
		return timerEvent{}
	}
}
