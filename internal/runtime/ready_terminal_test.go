package runtime

// Regression tests for static review RT-11: handleReady bypassed the terminal
// state guard and ignored stopping, so a late ready handshake could revive a
// stopped/crashed supervisor to idle; Spawn also reused a supervisor without
// verifying a live run generation.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestHandleReadyRejectedInStoppingOrTerminalState: a ready handshake reaching
// a stopping or already-terminal supervisor must not change its state, session,
// readyCh or emit ready/idle events.
func TestHandleReadyRejectedInStoppingOrTerminalState(t *testing.T) {
	cases := []struct {
		name     string
		state    State
		stopping bool
	}{
		{"stopping", StateStopping, true},
		{"stopped", StateStopped, false},
		{"crashed", StateCrashed, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t, nil)
			id := "ag-ready-" + tc.name
			s := newSupervisor(m, specFor("fake", id))
			s.mu.Lock()
			s.state = tc.state
			s.stopping = tc.stopping
			s.mu.Unlock()
			s.handleReady("sess-late", true, "fake")

			if got := s.currentState(); got != tc.state {
				t.Fatalf("state after late ready = %q, want %q", got, tc.state)
			}
			if got := s.currentSessionID(); got != "" {
				t.Fatalf("late ready overwrote session to %q", got)
			}
			select {
			case <-s.readyCh:
				t.Fatalf("late ready released readyCh on a %s supervisor", tc.name)
			default:
			}
			if events := drainManagerEvents(m); len(events) != 0 {
				t.Fatalf("late ready emitted events on a %s supervisor: %s", tc.name, describeEvents(events))
			}
		})
	}
}

// TestHandleReadyWaitingForProcRecordRejectedAfterStop: a DSH ready handshake
// blocked on the host.pid record barrier while stop() runs must re-check
// stopping/terminal state when it resumes and be rejected.
func TestHandleReadyWaitingForProcRecordRejectedAfterStop(t *testing.T) {
	m := newTestManager(t, nil)
	const id = "ag-ready-proc-stop"
	s := newSupervisor(m, specFor("dsh", id))
	s.mu.Lock()
	s.started = true
	s.state = StateSpawning
	s.mu.Unlock()
	procCh := s.beginProcRecord()
	s.markEnded() // run loop already finished: stop() returns promptly

	done := make(chan struct{})
	go func() {
		s.handleReady("sess-late", false, "dsh")
		close(done)
	}()
	// stop() completes while the ready handshake is held at the pid barrier.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.stop(ctx, 50*time.Millisecond); err != nil {
		t.Fatalf("stop: %v", err)
	}
	s.finishProcRecord(procCh)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("handleReady did not return after the pid record barrier was released")
	}

	if got := s.currentState(); got != StateStopped {
		t.Fatalf("state after late ready = %q, want stopped", got)
	}
	if got := s.currentSessionID(); got != "" {
		t.Fatalf("late ready overwrote session to %q", got)
	}
	select {
	case <-s.readyCh:
		t.Fatalf("late ready released readyCh after stop")
	default:
	}
	if events := drainManagerEvents(m); len(events) != 0 {
		t.Fatalf("late ready emitted events after stop: %s", describeEvents(events))
	}
}

// TestDSHReadyFrameIgnoredForStoppingOrTerminalSupervisor: the DSH plugin path
// must drop a ready frame from a stopping/stopped/crashed supervisor instead of
// attaching the connection and reviving it.
func TestDSHReadyFrameIgnoredForStoppingOrTerminalSupervisor(t *testing.T) {
	cases := []struct {
		name     string
		state    State
		stopping bool
	}{
		{"stopping", StateStopping, true},
		{"stopped", StateStopped, false},
		{"crashed", StateCrashed, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t, nil)
			id := "ag-dsh-ready-" + tc.name
			s := newSupervisor(m, specFor("dsh", id))
			s.mu.Lock()
			s.state = tc.state
			s.stopping = tc.stopping
			s.mu.Unlock()
			s.markEnded()
			m.mu.Lock()
			m.agents[id] = s
			m.mu.Unlock()

			c, _ := newPipeDSHConn(t)
			if drop := s.handleDSHFrame(c, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-late", Resumed: true}); !drop {
				t.Fatalf("late ready frame on a %s supervisor was not dropped", tc.name)
			}
			if got := s.currentState(); got != tc.state {
				t.Fatalf("state after late DSH ready = %q, want %q", got, tc.state)
			}
			if s.getConn() != nil {
				t.Fatalf("late DSH ready attached a connection to a %s supervisor", tc.name)
			}
			if got := s.currentSessionID(); got != "" {
				t.Fatalf("late DSH ready overwrote session to %q", got)
			}
			if events := drainManagerEvents(m); len(events) != 0 {
				t.Fatalf("late DSH ready emitted events on a %s supervisor: %s", tc.name, describeEvents(events))
			}
		})
	}
}

// TestSpawnReplacesStoppingOrDeadGeneration: Spawn must only reuse an alive
// supervisor with a live run generation; a stopping supervisor or one whose
// run loop ended must be replaced by a fresh supervisor that becomes ready.
func TestSpawnReplacesStoppingOrDeadGeneration(t *testing.T) {
	cases := []struct {
		name     string
		state    State
		stopping bool
		ended    bool
	}{
		{"stopping", StateStopping, true, true},
		{"stopped", StateStopped, false, true},
		{"crashed", StateCrashed, false, true},
		{"ended_run", StateIdle, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			id := "ag-spawn-" + tc.name

			old := newSupervisor(m, specFor("fake", id))
			old.mu.Lock()
			old.started = true
			old.session = "stale-session"
			old.state = tc.state
			old.stopping = tc.stopping
			old.mu.Unlock()
			// Simulate a previously successful ready handshake: waitReady would
			// return nil immediately if Spawn incorrectly reused this supervisor.
			old.readyOnce.Do(func() { close(old.readyCh) })
			if tc.ended {
				old.markEnded()
			}
			m.mu.Lock()
			m.agents[id] = old
			m.mu.Unlock()

			if err := m.Spawn(ctx, specFor("fake", id)); err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			if got := m.agent(id); got == old {
				t.Fatalf("Spawn reused a %s supervisor without a valid live run generation", tc.name)
			}
			if got := m.SessionID(id); got != "fake-"+id {
				t.Fatalf("SessionID after Spawn = %q, want fake-%s (fresh supervisor)", got, id)
			}
			state, err := m.State(id)
			if err != nil || state != StateIdle {
				t.Fatalf("state after Spawn = %q, %v; want idle", state, err)
			}
			if err := m.Stop(ctx, id); err != nil {
				t.Fatalf("Stop: %v", err)
			}
		})
	}
}

// TestHandleReadyStopSerializedRace drives handleReady and stop concurrently:
// whatever the ordering, stop must leave the supervisor in the terminal stopped
// state (never idle) and the race detector must stay clean.
func TestHandleReadyStopSerializedRace(t *testing.T) {
	m := newTestManager(t, nil)
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("ag-ready-race-%d", i)
		s := newSupervisor(m, specFor("fake", id))
		s.mu.Lock()
		s.started = true
		s.state = StateSpawning
		s.mu.Unlock()
		s.markEnded()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			s.handleReady("sess-race", false, "fake")
		}()
		go func() {
			defer wg.Done()
			_ = s.stop(context.Background(), 50*time.Millisecond)
		}()
		wg.Wait()
		if got := s.currentState(); got != StateStopped {
			t.Fatalf("iteration %d: state after stop = %q, want stopped", i, got)
		}
	}
}
