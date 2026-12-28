package runtime

import (
	"io"
	"log/slog"
	"reflect"
	"testing"

	"agent-groups/internal/protocol"
)

// TestSupervisorLateTurnFinishedKeepsTerminalState pins the stop/event race:
// once the supervisor reached a terminal state (stopped by stop(), or crashed),
// a late turn.finished from the runtime reader must not move it back to idle.
func TestSupervisorLateTurnFinishedKeepsTerminalState(t *testing.T) {
	newSup := func() *agentSupervisor {
		return newSupervisor(&Manager{
			log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			events: make(chan Event, 8),
		}, AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: "agent-terminal",
				Runtime: "fake",
			},
		})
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

// TestSupervisorTurnFinishedCarriesUsage verifies turn.finished propagates the
// additive per-turn token usage from event data into runtime.Event.Usage, and
// leaves it nil when the runtime reported none.
func TestSupervisorTurnFinishedCarriesUsage(t *testing.T) {
	m := &Manager{
		log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		events: make(chan Event, 8),
	}
	s := newSupervisor(m, AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-usage",
			Runtime: "fake",
		},
	})
	usage := map[string]any{
		"input": 12.0, "output": 6.0, "reasoning": 1.0,
		"cache": map[string]any{"read": 2.0, "write": 1.0},
	}
	s.handleRuntimeEvent("turn.finished", map[string]any{
		"turnId": "turn-1", "reason": "completed", "usage": usage,
	}, nil, "")
	ev := <-m.events
	if ev.Type != EventTurnFinished || ev.TurnID != "turn-1" || ev.Status != "completed" {
		t.Fatalf("turn.finished event = %+v", ev)
	}
	if !reflect.DeepEqual(ev.Usage, usage) {
		t.Fatalf("turn.finished usage = %#v, want %#v", ev.Usage, usage)
	}

	s.handleRuntimeEvent("turn.finished", map[string]any{"turnId": "turn-2", "reason": "completed"}, nil, "")
	ev = <-m.events
	if ev.Usage != nil {
		t.Fatalf("turn.finished without usage = %#v, want nil", ev.Usage)
	}
}
