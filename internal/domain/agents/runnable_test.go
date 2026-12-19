package agents

import (
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestRunnableStatuses(t *testing.T) {
	runnable := map[string]bool{
		shared.AgentStarting: true, shared.AgentIdle: true, shared.AgentRunning: true, shared.AgentStalled: true,
		shared.AgentCreated: false, shared.AgentStopped: false, shared.AgentError: false, shared.AgentArchived: false,
	}
	for status, want := range runnable {
		if got := Runnable(status); got != want {
			t.Fatalf("Runnable(%s) = %v, want %v", status, got, want)
		}
	}
}
