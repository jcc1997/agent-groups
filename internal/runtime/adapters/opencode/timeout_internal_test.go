package opencode

import (
	"encoding/json"
	"io"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// TestTurnTimeoutDefaultsAndCeiling pins the OpenCode idle-timeout defaults and
// the ceiling applied to explicit config, including values above the legacy
// 175s hard wall-clock cap of the other runtimes.
func TestTurnTimeoutDefaultsAndCeiling(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want time.Duration
	}{
		{
			name: "zero config uses 10m idle default",
			cfg:  Config{},
			want: 10 * time.Minute,
		},
		{
			name: "limits from driver config are honored",
			cfg: Config{Config: adapterproto.Config{
				Limits: adapterproto.Limits{TurnIdleTimeoutMs: 240000},
			}},
			want: 4 * time.Minute,
		},
		{
			name: "explicit 15m is not capped at 175s",
			cfg:  Config{TurnTimeoutMs: 900000},
			want: 15 * time.Minute,
		},
		{
			name: "explicit 20m is honored",
			cfg:  Config{TurnTimeoutMs: 1200000},
			want: 20 * time.Minute,
		},
		{
			name: "explicit above 30m clamps to ceiling",
			cfg:  Config{TurnTimeoutMs: 2400000},
			want: 30 * time.Minute,
		},
		{
			name: "limits above 30m clamp to ceiling",
			cfg: Config{Config: adapterproto.Config{
				Limits: adapterproto.Limits{TurnIdleTimeoutMs: 2400000},
			}},
			want: 30 * time.Minute,
		},
		{
			name: "explicit TurnTimeoutMs overrides limits",
			cfg: Config{
				Config:        adapterproto.Config{Limits: adapterproto.Limits{TurnIdleTimeoutMs: 240000}},
				TurnTimeoutMs: 900000,
			},
			want: 15 * time.Minute,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(tc.cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if a.turnTimeout != tc.want {
				t.Fatalf("turnTimeout = %s, want %s", a.turnTimeout, tc.want)
			}
		})
	}
}

// TestNoteTurnProgressGuards pins the idle-timer reset guards: only meaningful
// progress for the active turn's session resets the timer; foreign-session
// events, events after timeout/cancel, and events while the post-timeout/
// cancel barrier waits for the next execution.started do not.
func TestNoteTurnProgressGuards(t *testing.T) {
	a := &Adapter{
		sessionID:   "ses_active",
		turnTimeout: 50 * time.Millisecond,
		stopCh:      make(chan struct{}),
	}
	defer close(a.stopCh)
	timerCalls := 0
	engine := attachUnitTurnEngine(a, func(cfg *adapterutil.TurnEngineConfig) {
		cfg.NewTimer = func(d time.Duration) *time.Timer {
			timerCalls++
			return time.NewTimer(d)
		}
	})
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "unit"}, "followup")
	defer engine.StopTurnTimer()
	if timerCalls != 1 {
		t.Fatalf("timer calls after turn start = %d, want 1", timerCalls)
	}
	turn := unitTurnState()
	a.turn = turn
	active := opencodeEvent{Type: "session.text.delta", Data: json.RawMessage(`{"sessionID":"ses_active","delta":"x"}`)}
	foreign := opencodeEvent{Type: "session.text.delta", Data: json.RawMessage(`{"sessionID":"ses_other","delta":"x"}`)}

	for i := 1; i <= 3; i++ {
		if !a.noteTurnProgress(active) {
			t.Fatalf("active-session progress #%d did not reset the timer", i)
		}
		if want := i + 1; timerCalls != want {
			t.Fatalf("timer calls after progress #%d = %d, want %d", i, timerCalls, want)
		}
	}
	if a.noteTurnProgress(foreign) {
		t.Fatalf("foreign-session progress reset the timer")
	}
	if timerCalls != 4 {
		t.Fatalf("timer calls after foreign progress = %d, want 4", timerCalls)
	}

	// A timeout firing after cancel must be ignored and not mark the turn
	// timed out.
	turn.cancelRequested = true
	a.onTurnTimeout()
	if turn.timedOut {
		t.Fatalf("timeout after cancel marked the turn timed out")
	}
	turn.cancelRequested = false

	turn.timedOut = true
	if a.noteTurnProgress(active) {
		t.Fatalf("progress after timeout reset the timer")
	}
	turn.timedOut = false
	turn.cancelRequested = true
	if a.noteTurnProgress(active) {
		t.Fatalf("progress after cancel reset the timer")
	}
	turn.cancelRequested = false

	// After timeout/cancel the next turn waits for a fresh execution.started.
	turn.awaitingExecutionStart = true
	if a.noteTurnProgress(active) {
		t.Fatalf("progress crossed the post-timeout/cancel barrier")
	}
	if timerCalls != 4 {
		t.Fatalf("timer calls after barrier rejection = %d, want 4", timerCalls)
	}
	a.handleEvent(opencodeEvent{Type: "session.execution.started", Data: json.RawMessage(`{"sessionID":"ses_active"}`)})
	if turn.awaitingExecutionStart {
		t.Fatalf("fresh execution.started did not lift the progress barrier")
	}
	if timerCalls != 5 {
		t.Fatalf("timer calls after execution.started = %d, want 5", timerCalls)
	}
}

// TestFinishTurnStopsTimerAndArmsStaleProgressBarrier verifies a timed-out
// turn stops its timer and carries a progress barrier into the next turn.
func TestFinishTurnStopsTimerAndArmsStaleProgressBarrier(t *testing.T) {
	a := &Adapter{
		sessionID:   "ses_active",
		turnTimeout: 20 * time.Millisecond,
		stopCh:      make(chan struct{}),
		emit:        adapterutil.NewEmitter(io.Discard),
	}
	defer close(a.stopCh)
	engine := attachUnitTurnEngine(a, nil)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "unit"}, "followup")
	timerCh := engine.TimeoutChan()
	if timerCh == nil {
		t.Fatalf("active turn has no timeout channel")
	}
	turn := unitTurnState()
	turn.timedOut = true
	a.turn = turn
	a.finishTurn()
	if engine.ActiveTurn() != nil {
		t.Fatalf("finishTurn left an active turn")
	}
	if a.turn != nil {
		t.Fatalf("finishTurn left adapter turn state")
	}
	if engine.TimeoutChan() != nil {
		t.Fatalf("finishTurn did not clear/stop the idle timer")
	}
	select {
	case <-timerCh:
		t.Fatalf("finishTurn did not stop the idle timer")
	case <-time.After(40 * time.Millisecond):
	}
	if !a.staleProgressBarrier {
		t.Fatalf("timed-out finishTurn did not arm the stale-progress barrier")
	}
}
