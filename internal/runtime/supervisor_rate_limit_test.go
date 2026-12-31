package runtime

import (
	"strings"
	"testing"
	"time"
)

func emitRateLimited(sup *agentSupervisor, message string) {
	sup.handleRuntimeEvent("error", map[string]any{
		"code": "RATE_LIMITED", "message": message, "retryable": true,
	}, nil, "")
}

// TestSupervisorRateLimitedIsTerminalNotStalled pins #50 R3: a RATE_LIMITED
// error event is a terminal, non-retryable, non-recoverable error — even when
// the adapter marks it retryable=true (NormalizeError forces false) — and the
// detail carries the actionable rate-limit hint.
func TestSupervisorRateLimitedIsTerminalNotStalled(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	emitRateLimited(sup, "rate_limit_error: too many requests")

	ev := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.ErrorCode == "RATE_LIMITED"
	})
	if ev.Status != "error" {
		t.Fatalf("status = %q, want error", ev.Status)
	}
	if ev.ErrorRetryable || ev.ErrorRecoverable {
		t.Fatalf("retryable=%v recoverable=%v, want false/false", ev.ErrorRetryable, ev.ErrorRecoverable)
	}
	if !strings.Contains(ev.Error, "RATE_LIMITED") || !strings.Contains(ev.Error, "限流") ||
		!strings.Contains(ev.Error, "不自动重试") {
		t.Fatalf("detail = %q, want RATE_LIMITED + actionable rate-limit hint", ev.Error)
	}
	if sink.has(func(ev Event) bool { return ev.Status == "stalled" }) {
		t.Fatalf("rate limit must not be stalled: %s", describeEvents(sink.all()))
	}
}

// TestSupervisorRateLimitDoesNotRaiseTimeoutStreakOrEscalate pins that
// RATE_LIMITED never advances retryableTimeoutStreak and three consecutive
// rate limits never produce TURN_TIMEOUT_ESCALATED.
func TestSupervisorRateLimitDoesNotRaiseTimeoutStreakOrEscalate(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)

	// Seed streak=1 with a retryable timeout (stalled).
	emitRetryableTimeout(sup)
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.ErrorCode == "TURN_TIMEOUT" && ev.Status == "stalled"
	})

	// Three consecutive RATE_LIMITED errors must stay terminal error and must
	// not touch the streak.
	for i := 0; i < 3; i++ {
		emitRateLimited(sup, "workspace concurrency limit reached")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		n := 0
		for _, ev := range sink.all() {
			if ev.Type == EventStatus && ev.ErrorCode == "RATE_LIMITED" {
				n++
			}
		}
		if n >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(sink.all()); got == 0 {
		t.Fatal("no events collected")
	}

	// A second retryable timeout: streak is now 2 (below threshold 3) so it
	// stays stalled. If the rate limits had incremented the streak, this would
	// have hit 3 and escalated.
	emitRetryableTimeout(sup)
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.ErrorCode == "TURN_TIMEOUT" && ev.Status == "stalled"
	})
	time.Sleep(50 * time.Millisecond)

	if sink.has(func(ev Event) bool { return ev.ErrorCode == "TURN_TIMEOUT_ESCALATED" }) {
		t.Fatalf("unexpected timeout escalation after rate limits: %s", describeEvents(sink.all()))
	}
	for _, ev := range sink.all() {
		switch ev.ErrorCode {
		case "RATE_LIMITED":
			if ev.Status != "error" || ev.ErrorRetryable || ev.ErrorRecoverable {
				t.Fatalf("rate-limit event = %+v, want error non-retryable non-recoverable", ev)
			}
		case "TURN_TIMEOUT":
			if ev.Status != "stalled" {
				t.Fatalf("timeout status = %q, want stalled (rate limits must not advance streak): %s",
					ev.Status, describeEvents(sink.all()))
			}
		}
	}
}
