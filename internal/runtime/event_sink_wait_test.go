package runtime

import (
	"testing"
	"time"
)

// #150: a "ready after restart" wait must be scoped past the restarting event
// and accept both ready signals. readyOnce only marks the FIRST ready as
// EventReady, so when the first spawn crashes before ever reporting ready the
// post-restart ready arrives as EventReady (not EventStatus status=ready).
func TestEventSinkWaitForSinceScopedReady(t *testing.T) {
	s := &eventSink{notify: make(chan struct{}, 1)}
	s.events = []Event{
		{Type: EventReady, AgentID: "ag", Status: "ready", SessionID: "first-spawn"},
		{Type: EventStatus, AgentID: "ag", Status: "restarting"},
		{Type: EventReady, AgentID: "ag", Status: "ready", SessionID: "post-restart-race"},
	}
	isRestarting := func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag" && ev.Status == "restarting"
	}
	mark := s.indexAfter(isRestarting)
	if mark != 2 {
		t.Fatalf("indexAfter(restarting) = %d, want 2", mark)
	}
	got := s.waitForSince(t, mark, time.Second, func(ev Event) bool { return isAgentReadySignal(ev, "ag") })
	if got.SessionID != "post-restart-race" {
		t.Fatalf("waitForSince matched %q, want the ready after restarting", got.SessionID)
	}

	// Both ready signal types count; other statuses never do.
	if !isAgentReadySignal(Event{Type: EventStatus, AgentID: "ag", Status: "ready"}, "ag") {
		t.Fatalf("EventStatus status=ready must count as a ready signal")
	}
	if !isAgentReadySignal(Event{Type: EventReady, AgentID: "ag", Status: "ready"}, "ag") {
		t.Fatalf("EventReady must count as a ready signal")
	}
	if isAgentReadySignal(Event{Type: EventStatus, AgentID: "ag", Status: "restarting"}, "ag") {
		t.Fatalf("restarting must not count as a ready signal")
	}
	if isAgentReadySignal(Event{Type: EventReady, AgentID: "other", Status: "ready"}, "ag") {
		t.Fatalf("another agent's ready must not match")
	}
}
