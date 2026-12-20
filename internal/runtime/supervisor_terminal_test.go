package runtime

import (
	"io"
	"log/slog"
	"testing"
)

// TestSupervisorLateTurnFinishedKeepsTerminalState pins the stop/event race:
// once the supervisor reached a terminal state (stopped by stop(), or crashed),
// a late turn.finished from the runtime reader must not move it back to idle.
func TestSupervisorLateTurnFinishedKeepsTerminalState(t *testing.T) {
	newSup := func() *agentSupervisor {
		return newSupervisor(&Manager{
			log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			events: make(chan Event, 8),
		}, AgentSpec{AgentID: "agent-terminal", Runtime: "fake"})
	}

	for _, terminal := range []State{StateStopped, StateCrashed} {
		t.Run(string(terminal), func(t *testing.T) {
			s := newSup()
			s.setState(terminal)
			s.handleRuntimeEvent("turn.finished", map[string]any{"turnId": "turn-1", "reason": "done"}, nil, "")
			if got := s.currentState(); got != terminal {
				t.Fatalf("state after late turn.finished = %q, want terminal %q", got, terminal)
			}
		})
	}

	// Control: a non-terminal running supervisor still becomes idle.
	t.Run("running_to_idle", func(t *testing.T) {
		s := newSup()
		s.setState(StateRunning)
		s.handleRuntimeEvent("turn.finished", map[string]any{"turnId": "turn-2", "reason": "done"}, nil, "")
		if got := s.currentState(); got != StateIdle {
			t.Fatalf("state after turn.finished = %q, want %q", got, StateIdle)
		}
	})
}
