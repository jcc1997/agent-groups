package app

import (
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/platform/events"
)

// waitRuntimeReadyApplied waits until the runtime "ready" event emitted when
// an agent is spawned has been applied by the app's runtime event loop.
//
// createNiuma / worker_spawn start the runtime and the in-process runtime
// queues an EventReady that the app applies asynchronously (idle->idle). Tests
// that write an agent status directly to the store right after the spawn can
// otherwise be overwritten back to idle when that queued ready event lands
// late under load. Capture after = bus.LastID() before the create/spawn call,
// then call this before writing a status by hand.
func waitRuntimeReadyApplied(t *testing.T, bus *events.Bus, after int64, agentID string) {
	t.Helper()
	replay, ch, cancel := bus.Subscribe(after, 256)
	defer cancel()
	isReady := func(ev events.Event) bool {
		if ev.Type != "agent.status" {
			return false
		}
		var p struct {
			Reason string `json:"reason"`
			Agent  struct {
				ID string `json:"id"`
			} `json:"agent"`
		}
		if json.Unmarshal(ev.Data, &p) != nil {
			return false
		}
		return p.Reason == "ready" && p.Agent.ID == agentID
	}
	for _, ev := range replay {
		if isReady(ev) {
			return
		}
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-ch:
			if isReady(ev) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for ready event of agent %s to be applied", agentID)
		}
	}
}
