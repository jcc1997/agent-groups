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
