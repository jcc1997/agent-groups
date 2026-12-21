package node

import (
	"encoding/json"
	"testing"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// TestAgentEventFromRuntimeCarriesErrorClassification pins the executor's
// runtime.Event → node.agent.event mapping for the explicit error
// classification fields (P1 review counter-example 3).
func TestAgentEventFromRuntimeCarriesErrorClassification(t *testing.T) {
	in := runtime.Event{
		Type: runtime.EventStatus, AgentID: "a1", Status: "error",
		Error: "TURN_TIMEOUT: hard timeout", SessionID: "sess-1",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: false, ErrorRecoverable: false,
	}
	got := agentEventFromRuntime(in)
	if got.ErrorCode != "TURN_TIMEOUT" || got.ErrorRetryable || got.ErrorRecoverable {
		t.Fatalf("error classification mapping = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/false/false",
			got.ErrorCode, got.ErrorRetryable, got.ErrorRecoverable)
	}
	if got.SessionID != "sess-1" || got.Status != "error" {
		t.Fatalf("event mapping lost session/status: %+v", got)
	}

	retryable := runtime.Event{
		Type: runtime.EventStatus, AgentID: "a1", Status: "stalled",
		Error: "TURN_TIMEOUT: retryable", SessionID: "sess-1",
		ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	}
	got = agentEventFromRuntime(retryable)
	if got.ErrorCode != "TURN_TIMEOUT" || !got.ErrorRetryable || !got.ErrorRecoverable {
		t.Fatalf("recoverable mapping = code:%q retryable:%v recoverable:%v, want TURN_TIMEOUT/true/true",
			got.ErrorCode, got.ErrorRetryable, got.ErrorRecoverable)
	}

	// Round-trip through JSON (the actual wire boundary).
	raw := mustJSON(got)
	var wire nodewire.AgentEvent
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal wire event: %v", err)
	}
	if wire != got {
		t.Fatalf("wire roundtrip = %+v, want %+v", wire, got)
	}
}
