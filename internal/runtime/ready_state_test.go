package runtime

// Regression for req_20261220T110836_449d89ee: a reconnect ready handshake
// must not overwrite an active turn's running state with idle. The turn events
// own StateRunning → StateIdle; ready only settles the lifecycle state.

import (
	"context"
	"testing"
	"time"
)

func TestReconnectReadyKeepsRunningState(t *testing.T) {
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const id = "ag-ready-running"
	if err := m.Spawn(ctx, specFor("fake", id)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == id })

	sup := m.agent(id)
	if sup == nil {
		t.Fatalf("no supervisor for %s", id)
	}
	// An active turn owns StateRunning (the runtime event handler is its writer).
	sup.handleRuntimeEvent("turn.started", map[string]any{"turn": 1}, nil, "")
	if st, err := m.State(id); err != nil || st != StateRunning {
		t.Fatalf("state after turn.started = %q, %v; want running", st, err)
	}

	// Reconnect handshake for the same agent/session (e.g. plugin socket drop).
	sup.handleReady("fake-"+id, true, "fake")

	if st, err := m.State(id); err != nil || st != StateRunning {
		t.Fatalf("state after reconnect ready = %q, %v; want running (turn still active)", st, err)
	}

	// The turn's own terminal event still settles the state back to idle.
	sup.handleRuntimeEvent("turn.finished", map[string]any{"turn": 1, "reason": "completed"}, nil, "")
	if st, err := m.State(id); err != nil || st != StateIdle {
		t.Fatalf("state after turn.finished = %q, %v; want idle", st, err)
	}
	if err := m.Stop(ctx, id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestHandleReadyFirstVsRestart (RT-05): the first ready stays EventReady
// only; a non-first ready that settles the supervisor to idle emits the
// existing "ready" status plus an "idle" status for Hub convergence, while a
// reconnect during an active turn emits only "ready" and keeps running.
func TestHandleReadyFirstVsRestart(t *testing.T) {
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	const id = "ag-ready-first-restart"
	sup := newSupervisor(m, specFor("fake", id))
	sup.setState(StateSpawning)

	sup.handleReady("sess-1", false, "fake")
	sink.waitFor(t, 2*time.Second, func(ev Event) bool {
		return ev.Type == EventReady && ev.AgentID == id && ev.Status == "ready"
	})
	readyCount := 0
	for _, ev := range sink.all() {
		if ev.AgentID == id {
			if ev.Type == EventReady {
				readyCount++
			}
			if ev.Type == EventStatus && ev.Status == "idle" {
				t.Fatalf("first ready emitted unexpected idle status: %s", describeEvents(sink.all()))
			}
		}
	}
	if readyCount != 1 {
		t.Fatalf("first ready EventReady count = %d, want 1", readyCount)
	}

	// Non-first ready after a crash restart (state was Spawning → Idle).
	sup.setState(StateSpawning)
	sup.handleReady("sess-1", true, "fake")
	sink.waitFor(t, 2*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == id && ev.Status == "ready"
	})
	sink.waitFor(t, 2*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == id && ev.Status == "idle"
	})
	if st := sup.currentState(); st != StateIdle {
		t.Fatalf("state after restart ready = %q, want idle", st)
	}

	// Reconnect ready during an active turn: running is preserved and no idle
	// status is emitted.
	sup.handleRuntimeEvent("turn.started", map[string]any{"turnId": "t1"}, nil, "")
	beforeIdle := countStatus(sink.all(), id, "idle")
	sup.handleReady("sess-1", true, "fake")
	if st := sup.currentState(); st != StateRunning {
		t.Fatalf("state after reconnect ready = %q, want running", st)
	}
	time.Sleep(50 * time.Millisecond)
	if afterIdle := countStatus(sink.all(), id, "idle"); afterIdle != beforeIdle {
		t.Fatalf("reconnect ready during active turn emitted idle status (before=%d after=%d): %s", beforeIdle, afterIdle, describeEvents(sink.all()))
	}
}

func countStatus(events []Event, agentID, status string) int {
	n := 0
	for _, ev := range events {
		if ev.AgentID == agentID && ev.Type == EventStatus && ev.Status == status {
			n++
		}
	}
	return n
}
