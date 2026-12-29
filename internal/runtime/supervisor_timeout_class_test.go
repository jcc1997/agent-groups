package runtime

import (
	"context"
	"strings"
	"testing"
	"time"
)

// C 方案（源头分类）回归：可重试的 TURN_TIMEOUT 由 supervisor 归类为可恢复的
// `stalled`，连续超过阈值才升级为 `error`，不可重试错误仍为 `error`。
// 对应 issue req_20261220T034101_2ece041d。

func newTimeoutClassSupervisor(t *testing.T) (*agentSupervisor, *eventSink) {
	t.Helper()
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	return newSupervisor(m, specFor("dsh", "ag-timeout-class")), sink
}

func emitRetryableTimeout(sup *agentSupervisor) {
	sup.handleRuntimeEvent("error", map[string]any{
		"code": "TURN_TIMEOUT", "message": "opencode turn did not finish within 10m0s", "retryable": true,
	}, nil, "")
}

func emitTurnFinished(sup *agentSupervisor, reason string) {
	sup.handleRuntimeEvent("turn.finished", map[string]any{"reason": reason}, nil, "")
}

func emitTurnFinishedData(sup *agentSupervisor, data map[string]any) {
	sup.handleRuntimeEvent("turn.finished", data, nil, "")
}

// waitTimeoutStatuses waits until at least n TURN_TIMEOUT status events were
// collected and returns them in emission order.
func waitTimeoutStatuses(t *testing.T, sink *eventSink, n int) []Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var out []Event
		for _, ev := range sink.all() {
			if ev.Type == EventStatus && strings.Contains(ev.Error, "TURN_TIMEOUT") {
				out = append(out, ev)
			}
		}
		if len(out) >= n {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected %d TURN_TIMEOUT status events; collected: %s", n, describeEvents(sink.all()))
	return nil
}

func TestSupervisorRetryableTurnTimeoutIsStalledNotError(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	emitRetryableTimeout(sup)

	got := waitTimeoutStatuses(t, sink, 1)
	if got[0].Status != "stalled" {
		t.Fatalf("first retryable TURN_TIMEOUT status = %q, want stalled (must not be terminal error)", got[0].Status)
	}
	if !strings.Contains(got[0].Error, "TURN_TIMEOUT") {
		t.Fatalf("timeout event lost its diagnostic: %q", got[0].Error)
	}
	if got[0].ErrorCode != "TURN_TIMEOUT" || !got[0].ErrorRetryable || !got[0].ErrorRecoverable {
		t.Fatalf("retryable stall classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/true/true",
			got[0].ErrorCode, got[0].ErrorRetryable, got[0].ErrorRecoverable)
	}
}

func TestSupervisorRetryableTurnTimeoutEscalatesAfterThreshold(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	for i := 0; i < retryableTimeoutEscalationThreshold; i++ {
		emitRetryableTimeout(sup)
		// The timeout turn always ends with reason=timeout: it must not reset
		// the consecutive counter.
		emitTurnFinished(sup, "timeout")
	}

	got := waitTimeoutStatuses(t, sink, retryableTimeoutEscalationThreshold)
	want := make([]string, retryableTimeoutEscalationThreshold)
	for i := range want {
		want[i] = "stalled"
	}
	want[len(want)-1] = "error"
	for i, ev := range got {
		if ev.Status != want[i] {
			t.Fatalf("timeout %d status = %q, want %q (all: %v)", i+1, ev.Status, want[i], statusesOf(got))
		}
		if i < len(got)-1 {
			if ev.ErrorCode != "TURN_TIMEOUT" || !ev.ErrorRetryable || !ev.ErrorRecoverable {
				t.Fatalf("timeout %d classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/true/true",
					i+1, ev.ErrorCode, ev.ErrorRetryable, ev.ErrorRecoverable)
			}
		}
	}
	last := got[len(got)-1]
	if !strings.Contains(last.Error, "TURN_TIMEOUT_ESCALATED") {
		t.Fatalf("escalated timeout error = %q, want the independent TURN_TIMEOUT_ESCALATED marker", last.Error)
	}
	if last.ErrorCode != "TURN_TIMEOUT_ESCALATED" || last.ErrorRecoverable {
		t.Fatalf("escalated classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT_ESCALATED/* /false",
			last.ErrorCode, last.ErrorRetryable, last.ErrorRecoverable)
	}
}

func TestSupervisorRetryableTimeoutStreakResetsOnNormalTurnEnd(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	emitRetryableTimeout(sup)
	emitTurnFinished(sup, "completed") // normal turn end breaks the streak
	emitRetryableTimeout(sup)

	got := waitTimeoutStatuses(t, sink, 2)
	for i, ev := range got {
		if ev.Status != "stalled" {
			t.Fatalf("timeout %d after a normal turn = %q, want stalled (streak reset); all: %v", i+1, ev.Status, statusesOf(got))
		}
	}
}

// RT-14: Codex ends a timed-out turn with turn.finished(reason=interrupted)
// after answering the adapter's turn/interrupt. The structured timedOut
// marker must preserve the streak even though the literal reason is not
// "timeout", so the third consecutive timeout escalates.
func TestSupervisorRetryableTimeoutEscalatesWithTimedOutInterruptedTurnEnd(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	for i := 0; i < retryableTimeoutEscalationThreshold; i++ {
		emitRetryableTimeout(sup)
		emitTurnFinishedData(sup, map[string]any{"reason": "interrupted", "timedOut": true})
	}

	got := waitTimeoutStatuses(t, sink, retryableTimeoutEscalationThreshold)
	for i, ev := range got {
		want := "stalled"
		if i == retryableTimeoutEscalationThreshold-1 {
			want = "error"
		}
		if ev.Status != want {
			t.Fatalf("timeout %d with interrupted timedOut turn.finished = %q, want %q; all: %v", i+1, ev.Status, want, statusesOf(got))
		}
	}
	last := got[len(got)-1]
	if last.ErrorCode != "TURN_TIMEOUT_ESCALATED" || last.ErrorRecoverable || !strings.Contains(last.Error, "TURN_TIMEOUT_ESCALATED") {
		t.Fatalf("escalated classification = code:%q retryable:%v recoverable:%v error:%q, want TURN_TIMEOUT_ESCALATED non-recoverable",
			last.ErrorCode, last.ErrorRetryable, last.ErrorRecoverable, last.Error)
	}
}

// A user cancel ends a Codex turn with reason=interrupted without a timeout
// marker; it must break the timeout streak.
func TestSupervisorRetryableTimeoutStreakResetsOnUserInterrupt(t *testing.T) {
	for _, reason := range []string{"cancelled", "interrupted"} {
		t.Run(reason, func(t *testing.T) {
			sup, sink := newTimeoutClassSupervisor(t)
			emitRetryableTimeout(sup)
			emitTurnFinishedData(sup, map[string]any{"reason": reason})
			emitRetryableTimeout(sup)

			got := waitTimeoutStatuses(t, sink, 2)
			for i, ev := range got {
				if ev.Status != "stalled" {
					t.Fatalf("timeout %d after %s = %q, want stalled (streak reset); all: %v", i+1, reason, ev.Status, statusesOf(got))
				}
			}
		})
	}
}

// A successful turn after one timed-out turn resets the streak so the next
// timeout is again a recoverable stalled stall, not an immediate escalation.
func TestSupervisorRetryableTimeoutStreakResetsAfterSuccessfulTurn(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	emitRetryableTimeout(sup)
	emitTurnFinishedData(sup, map[string]any{"reason": "interrupted", "timedOut": true})
	emitTurnFinished(sup, "completed")
	emitRetryableTimeout(sup)

	got := waitTimeoutStatuses(t, sink, 2)
	for i, ev := range got {
		if ev.Status != "stalled" {
			t.Fatalf("timeout %d = %q, want stalled after success reset; all: %v", i+1, ev.Status, statusesOf(got))
		}
	}
}

func TestSupervisorNonRetryableErrorStillTerminal(t *testing.T) {
	cases := []struct {
		name          string
		data          map[string]any
		wantCode      string
		wantRetryable bool
	}{
		{"non-retryable TURN_TIMEOUT", map[string]any{"code": "TURN_TIMEOUT", "message": "hard timeout", "retryable": false}, "TURN_TIMEOUT", false},
		{"retryable non-timeout error", map[string]any{"code": "PROVIDER_OVERLOADED", "message": "overloaded", "retryable": true}, "PROVIDER_OVERLOADED", true},
		{"no classification", map[string]any{"code": "RUNTIME_UNAVAILABLE", "message": "binary missing"}, "RUNTIME_UNAVAILABLE", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sup, sink := newTimeoutClassSupervisor(t)
			sup.handleRuntimeEvent("error", tc.data, nil, "")
			ev := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
				return ev.Type == EventStatus && ev.Status == "error"
			})
			if !strings.Contains(ev.Error, tc.data["code"].(string)) {
				t.Fatalf("error event lost its code: %q", ev.Error)
			}
			if ev.ErrorCode != tc.wantCode || ev.ErrorRetryable != tc.wantRetryable || ev.ErrorRecoverable {
				t.Fatalf("error classification = code:%q retryable:%v recoverable:%v, want %q/%v/false",
					ev.ErrorCode, ev.ErrorRetryable, ev.ErrorRecoverable, tc.wantCode, tc.wantRetryable)
			}
		})
	}
}

// TestDSHRetryableTimeoutKeepsAgentRecoverable drives the real supervisor loop
// through the fake DSH host: a retryable TURN_TIMEOUT must surface as `stalled`
// (not `error`) and the same agent must accept the next turn.
func TestDSHRetryableTimeoutKeepsAgentRecoverable(t *testing.T) {
	t.Setenv("FAKE_DSH_TIMEOUT_FIRST", "1")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const agentID = "ag-dsh-timeout-class"
	if err := m.Spawn(ctx, specFor("dsh", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == agentID })

	if _, err := m.Send(ctx, agentID, "first turn times out", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	timeout := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && strings.Contains(ev.Error, "TURN_TIMEOUT")
	})
	if timeout.Status != "stalled" {
		t.Fatalf("TURN_TIMEOUT status = %q, want stalled (terminal error would deadlock deliveries)", timeout.Status)
	}
	if timeout.ErrorCode != "TURN_TIMEOUT" || !timeout.ErrorRetryable || !timeout.ErrorRecoverable {
		t.Fatalf("DSH TURN_TIMEOUT classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/true/true",
			timeout.ErrorCode, timeout.ErrorRetryable, timeout.ErrorRecoverable)
	}
	if sink.has(func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "error" && strings.Contains(ev.Error, "TURN_TIMEOUT")
	}) {
		t.Fatalf("retryable TURN_TIMEOUT also emitted a terminal error event: %s", describeEvents(sink.all()))
	}

	// Recovery: the runtime ended the timed-out turn, so the next delivery must
	// start a fresh turn and finish normally.
	if _, err := m.Send(ctx, agentID, "second turn after timeout", ModeFollowup); err != nil {
		t.Fatalf("Send after timeout: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
	})
}

func statusesOf(events []Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = ev.Status
	}
	return out
}

// TestCodexWillRetryErrorKeepsAgentRecoverable drives the real supervisor loop
// through the fake codex CLI: an app-server `error` notification with
// willRetry:true must stay non-terminal (no status=error event; diagnostic kept
// as non-terminal progress) so the retried turn completes and the next turn can
// still be delivered. Before RT-04 the adapter emitted error, the supervisor
// marked status=error, and the Hub pinned the agent in terminal error.
func TestCodexWillRetryErrorKeepsAgentRecoverable(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	t.Setenv("FAKE_CODEX_ERROR_WILLRETRY", "1")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const agentID = "ag-codex-willretry"
	if err := m.Spawn(ctx, specFor("codex", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == agentID })

	if _, err := m.Send(ctx, agentID, "first turn retries", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	finished := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID
	})
	if finished.Status != "completed" {
		t.Fatalf("retried turn finished status = %q, want completed", finished.Status)
	}
	if sink.has(func(ev Event) bool {
		return ev.AgentID == agentID && ev.Type == EventStatus && ev.Status == "error"
	}) {
		t.Fatalf("willRetry:true codex error surfaced as terminal status=error: %s", describeEvents(sink.all()))
	}
	if !sink.has(func(ev Event) bool {
		return ev.AgentID == agentID && ev.Type == EventStatus && strings.Contains(ev.Error, "transient stream error")
	}) {
		t.Fatalf("willRetry:true codex error lost its diagnostic progress: %s", describeEvents(sink.all()))
	}

	// The agent must still accept and complete a subsequent delivery.
	if _, err := m.Send(ctx, agentID, "second turn", ModeFollowup); err != nil {
		t.Fatalf("Send after retried turn: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		n := 0
		for _, ev := range sink.all() {
			if ev.Type == EventTurnFinished && ev.AgentID == agentID {
				n++
			}
		}
		return n >= 2
	})
}

// S1 (#42): a timed-out turn.finished must carry the same retryable timeout
// classification as the preceding stalled status event so downstream
// consumers can tell an interrupted turn end from a healthy idle, while the
// adapter-reported Status is preserved. Non-timeout finishes keep these
// fields at their zero values.
func TestSupervisorTimedOutTurnFinishedCarriesTimeoutClassification(t *testing.T) {
	cases := []struct {
		name       string
		data       map[string]any
		wantStatus string
	}{
		{"codex interrupted+timedOut", map[string]any{"reason": "interrupted", "timedOut": true}, "interrupted"},
		{"claude timeout", map[string]any{"reason": "timeout"}, "timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sup, sink := newTimeoutClassSupervisor(t)
			emitRetryableTimeout(sup)
			emitTurnFinishedData(sup, tc.data)

			finish := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
				return ev.Type == EventTurnFinished
			})
			if finish.Status != tc.wantStatus {
				t.Fatalf("turn.finished status = %q, want %q (adapter-reported reason preserved)", finish.Status, tc.wantStatus)
			}
			if finish.ErrorCode != "TURN_TIMEOUT" || !finish.ErrorRetryable || !finish.ErrorRecoverable {
				t.Fatalf("timed-out turn.finished classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/true/true",
					finish.ErrorCode, finish.ErrorRetryable, finish.ErrorRecoverable)
			}
		})
	}
}

func TestSupervisorCleanTurnFinishedHasNoTimeoutClassification(t *testing.T) {
	sup, sink := newTimeoutClassSupervisor(t)
	emitTurnFinished(sup, "completed")

	finish := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished
	})
	if finish.ErrorCode != "" || finish.ErrorRetryable || finish.ErrorRecoverable {
		t.Fatalf("clean turn.finished classification = code:%q retryable:%v recoverable:%v, want empty/false/false",
			finish.ErrorCode, finish.ErrorRetryable, finish.ErrorRecoverable)
	}
}
