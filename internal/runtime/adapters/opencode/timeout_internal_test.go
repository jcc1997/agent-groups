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
// events, stale timeout signals, events after timeout/cancel, and events while
// the post-timeout/cancel barrier waits for the next execution.started do not.
func TestNoteTurnProgressGuards(t *testing.T) {
	a := &Adapter{
		sessionID:   "ses_active",
		turnTimeout: 50 * time.Millisecond,
		timeouts:    make(chan turnTimeoutSignal, 1),
		stopCh:      make(chan struct{}),
	}
	defer close(a.stopCh)
	turn := &turnState{requestID: "r1", toolNames: map[string]string{}, toolStarted: map[string]bool{}}
	a.turn = turn
	defer func() {
		if turn.timer != nil {
			turn.timer.Stop()
		}
	}()
	active := opencodeEvent{Type: "session.text.delta", Data: json.RawMessage(`{"sessionID":"ses_active","delta":"x"}`)}
	foreign := opencodeEvent{Type: "session.text.delta", Data: json.RawMessage(`{"sessionID":"ses_other","delta":"x"}`)}

	for i := 1; i <= 3; i++ {
		if !a.noteTurnProgress(active) {
			t.Fatalf("active-session progress #%d did not reset the timer", i)
		}
		if turn.timerGen != uint64(i) {
			t.Fatalf("timerGen after progress #%d = %d, want %d", i, turn.timerGen, i)
		}
	}
	if a.noteTurnProgress(foreign) {
		t.Fatalf("foreign-session progress reset the timer")
	}
	if turn.timerGen != 3 {
		t.Fatalf("timerGen after foreign progress = %d, want 3", turn.timerGen)
	}

	// Stale timer callbacks (wrong generation / turn) must be ignored.
	a.onTurnTimeout(turnTimeoutSignal{requestID: "r1", gen: turn.timerGen - 1})
	a.onTurnTimeout(turnTimeoutSignal{requestID: "r2", gen: turn.timerGen})
	if turn.timedOut {
		t.Fatalf("stale timeout signal marked the turn timed out")
	}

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
	if turn.timerGen != 3 {
		t.Fatalf("timerGen after barrier rejection = %d, want 3", turn.timerGen)
	}
	a.handleEvent(opencodeEvent{Type: "session.execution.started", Data: json.RawMessage(`{"sessionID":"ses_active"}`)})
	if turn.awaitingExecutionStart {
		t.Fatalf("fresh execution.started did not lift the progress barrier")
	}
	if turn.timerGen != 4 {
		t.Fatalf("timerGen after execution.started = %d, want 4", turn.timerGen)
	}
}

// TestFinishTurnStopsTimerAndArmsStaleProgressBarrier verifies a timed-out
// turn stops its timer and carries a progress barrier into the next turn.
func TestFinishTurnStopsTimerAndArmsStaleProgressBarrier(t *testing.T) {
	a := &Adapter{
		sessionID:   "ses_active",
		turnTimeout: time.Hour,
		timeouts:    make(chan turnTimeoutSignal, 1),
		stopCh:      make(chan struct{}),
		emit:        adapterutil.NewEmitter(io.Discard),
	}
	defer close(a.stopCh)
	turn := &turnState{requestID: "r1", toolNames: map[string]string{}, toolStarted: map[string]bool{}}
	a.turn = turn
	a.armTurnTimer(turn, time.Hour)
	timer := turn.timer
	turn.timedOut = true
	a.finishTurn()
	if a.turn != nil {
		t.Fatalf("finishTurn left an active turn")
	}
	if timer == nil || turn.timer != nil {
		t.Fatalf("finishTurn did not clear/stop the idle timer")
	}
	if !a.staleProgressBarrier {
		t.Fatalf("timed-out finishTurn did not arm the stale-progress barrier")
	}
}
