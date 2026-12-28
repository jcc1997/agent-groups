package runtime

// RT-14 conformance coverage: a retryable Codex TURN_TIMEOUT ends the turn
// after codex answers turn/interrupt with turn/completed(status=interrupted).
// That interrupted turn.finished must keep the supervisor's consecutive
// timeout streak intact, so three consecutive timeout turns escalate to the
// non-recoverable TURN_TIMEOUT_ESCALATED error. A successful turn (or a user
// cancel without the timeout marker) resets the streak.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapters/codex"
)

func startCodexTimeoutConformanceAgent(t *testing.T) (*Manager, *eventSink, context.Context, string, *conformanceEvidence) {
	t.Helper()
	oldManagerMin := turnTimeoutMinMs
	turnTimeoutMinMs = conformanceMinTimeoutMs
	t.Cleanup(func() { turnTimeoutMinMs = oldManagerMin })
	oldCodexMin := codex.SetMinTurnLimitForTest(time.Duration(conformanceMinTimeoutMs) * time.Millisecond)
	t.Cleanup(func() { codex.SetMinTurnLimitForTest(oldCodexMin) })

	installConformanceCLI(t, "codex")
	ev := setupConformanceEvidence(t, "codex")
	writeConformanceHold(t, ev.holdFile, conformanceTimeoutHoldMs)

	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.ReadyTimeout = 20 * time.Second
		deps.RequestTimeout = 10 * time.Second
		deps.StopTimeout = 5 * time.Second
		deps.RestartBackoff = 20 * time.Millisecond
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	const agentID = "ag-conf-codex-timeout-streak"
	spec := specFor("codex", agentID)
	spec.TurnTimeoutMs = conformanceTurnTimeoutMs
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn(%s): %v", agentID, err)
	}
	sink.waitFor(t, 15*time.Second, func(ev Event) bool {
		return ev.Type == EventReady && ev.AgentID == agentID
	})
	return m, sink, ctx, agentID, ev
}

func codexTimeoutStatuses(window []Event) []Event {
	var out []Event
	for _, ev := range window {
		if ev.Type == EventStatus && strings.Contains(ev.Error, "TURN_TIMEOUT") {
			out = append(out, ev)
		}
	}
	return out
}

func TestRuntimeConformanceCodexTimeoutEscalationWithInterruptedTurnEnd(t *testing.T) {
	m, sink, ctx, agentID, _ := startCodexTimeoutConformanceAgent(t)
	from := len(sink.all())

	for attempt := 1; attempt <= retryableTimeoutEscalationThreshold; attempt++ {
		text := fmt.Sprintf("conformance timeout streak turn %d", attempt)
		applied, err := m.Send(ctx, agentID, text, ModeFollowup)
		if err != nil || applied != ModeFollowup {
			t.Fatalf("timeout turn %d Send = %q, %v; want followup", attempt, applied, err)
		}
		_, next := conformanceWaitEvent(t, sink, agentID, from, 15*time.Second, "turn.started for "+text, isTurnStartedEvent)
		finish, end := conformanceWaitEvent(t, sink, agentID, next, 15*time.Second, "turn.finished for "+text, isTurnFinishedEvent)
		window := sink.all()[from:end]
		if err := validateTurnSequence(conformanceTurnEvents(window)); err != nil {
			t.Errorf("timeout turn %d ordering: %v; window: %s", attempt, err, describeEvents(window))
		}
		if got := conformanceCountEvents(window, EventTurnStarted); got != 1 {
			t.Errorf("timeout turn %d turn.started count = %d, want 1; window: %s", attempt, got, describeEvents(window))
		}
		if got := conformanceCountEvents(window, EventTurnFinished); got != 1 {
			t.Errorf("timeout turn %d turn.finished count = %d, want 1 (single terminal event); window: %s", attempt, got, describeEvents(window))
		}
		if finish.Status != "interrupted" {
			t.Fatalf("timeout turn %d finish status = %q, want interrupted (codex interrupt response); window: %s",
				attempt, finish.Status, describeEvents(window))
		}

		statuses := codexTimeoutStatuses(window)
		if len(statuses) != 1 {
			t.Fatalf("timeout turn %d emitted %d TURN_TIMEOUT status events, want 1; window: %s",
				attempt, len(statuses), describeEvents(window))
		}
		timeout := statuses[0]
		if attempt < retryableTimeoutEscalationThreshold {
			if timeout.Status != "stalled" {
				t.Fatalf("timeout turn %d status = %q, want stalled; window: %s", attempt, timeout.Status, describeEvents(window))
			}
			if timeout.ErrorCode != "TURN_TIMEOUT" || !timeout.ErrorRetryable || !timeout.ErrorRecoverable {
				t.Fatalf("timeout turn %d classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/true/true",
					attempt, timeout.ErrorCode, timeout.ErrorRetryable, timeout.ErrorRecoverable)
			}
		} else {
			if timeout.Status != "error" {
				t.Fatalf("escalated timeout turn %d status = %q, want error; window: %s", attempt, timeout.Status, describeEvents(window))
			}
			if timeout.ErrorCode != "TURN_TIMEOUT_ESCALATED" || timeout.ErrorRecoverable {
				t.Fatalf("escalated timeout turn %d classification = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT_ESCALATED/*/false",
					attempt, timeout.ErrorCode, timeout.ErrorRetryable, timeout.ErrorRecoverable)
			}
			if !strings.Contains(timeout.Error, "TURN_TIMEOUT_ESCALATED") {
				t.Fatalf("escalated timeout error = %q, want the independent TURN_TIMEOUT_ESCALATED marker", timeout.Error)
			}
		}
		from = end
	}
	t.Logf("codex timeout escalation: %d consecutive interrupted timeout turns escalated on the last turn", retryableTimeoutEscalationThreshold)
}

func TestRuntimeConformanceCodexTimeoutStreakResetsAfterSuccess(t *testing.T) {
	m, sink, ctx, agentID, ev := startCodexTimeoutConformanceAgent(t)
	from := len(sink.all())

	runTurn := func(text string) (Event, []Event, int) {
		t.Helper()
		applied, err := m.Send(ctx, agentID, text, ModeFollowup)
		if err != nil || applied != ModeFollowup {
			t.Fatalf("Send(%q) = %q, %v; want followup", text, applied, err)
		}
		_, next := conformanceWaitEvent(t, sink, agentID, from, 15*time.Second, "turn.started for "+text, isTurnStartedEvent)
		finish, end := conformanceWaitEvent(t, sink, agentID, next, 15*time.Second, "turn.finished for "+text, isTurnFinishedEvent)
		window := sink.all()[from:end]
		if err := validateTurnSequence(conformanceTurnEvents(window)); err != nil {
			t.Errorf("turn %q ordering: %v; window: %s", text, err, describeEvents(window))
		}
		if got := conformanceCountEvents(window, EventTurnFinished); got != 1 {
			t.Errorf("turn %q turn.finished count = %d, want 1; window: %s", text, got, describeEvents(window))
		}
		from = end
		return finish, window, end
	}

	// First timeout: stalled (streak=1).
	finish, window, _ := runTurn("conformance timeout before success")
	if finish.Status != "interrupted" {
		t.Fatalf("first timeout finish status = %q, want interrupted; window: %s", finish.Status, describeEvents(window))
	}
	statuses := codexTimeoutStatuses(window)
	if len(statuses) != 1 || statuses[0].Status != "stalled" {
		t.Fatalf("first timeout statuses = %s, want exactly one stalled TURN_TIMEOUT; window: %s", describeEvents(statuses), describeEvents(window))
	}

	// A successful turn resets the streak.
	writeConformanceHold(t, ev.holdFile, 0)
	finish, window, _ = runTurn("conformance success after timeout")
	if !conformanceNormalFinish(finish.Status) {
		t.Fatalf("success turn finish status = %q, want normal completion; window: %s", finish.Status, describeEvents(window))
	}
	if statuses := codexTimeoutStatuses(window); len(statuses) != 0 {
		t.Fatalf("normal turn emitted TURN_TIMEOUT statuses: %s", describeEvents(statuses))
	}

	// Another timeout must be stalled again, not escalated by the old streak.
	writeConformanceHold(t, ev.holdFile, conformanceTimeoutHoldMs)
	finish, window, _ = runTurn("conformance timeout after success")
	if finish.Status != "interrupted" {
		t.Fatalf("second timeout finish status = %q, want interrupted; window: %s", finish.Status, describeEvents(window))
	}
	statuses = codexTimeoutStatuses(window)
	if len(statuses) != 1 {
		t.Fatalf("timeout after success emitted %d TURN_TIMEOUT statuses, want 1; window: %s", len(statuses), describeEvents(window))
	}
	if statuses[0].Status != "stalled" || statuses[0].ErrorCode != "TURN_TIMEOUT" || !statuses[0].ErrorRecoverable {
		t.Fatalf("timeout after success classification = status:%q code:%q recoverable:%v, want stalled TURN_TIMEOUT recoverable (streak reset)",
			statuses[0].Status, statuses[0].ErrorCode, statuses[0].ErrorRecoverable)
	}
}
