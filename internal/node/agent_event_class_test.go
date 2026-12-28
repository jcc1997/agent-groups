package node

import (
	"encoding/json"
	"reflect"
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
	if !reflect.DeepEqual(wire, got) {
		t.Fatalf("wire roundtrip = %+v, want %+v", wire, got)
	}
}

// TestAgentEventFromRuntimeCarriesUsage pins the additive turn-usage mapping
// through agentEventFromRuntime and its JSON wire round-trip.
func TestAgentEventFromRuntimeCarriesUsage(t *testing.T) {
	usage := map[string]any{
		"input": 12.0, "output": 6.0, "reasoning": 1.0,
		"cache": map[string]any{"read": 2.0, "write": 1.0},
	}
	in := runtime.Event{Type: runtime.EventTurnFinished, AgentID: "a1", Status: "completed", Usage: usage}
	got := agentEventFromRuntime(in)
	if !reflect.DeepEqual(got.Usage, usage) {
		t.Fatalf("usage mapping = %#v, want %#v", got.Usage, usage)
	}
	var wire nodewire.AgentEvent
	if err := json.Unmarshal(mustJSON(got), &wire); err != nil {
		t.Fatalf("unmarshal wire event: %v", err)
	}
	if !reflect.DeepEqual(wire.Usage, usage) {
		t.Fatalf("wire usage roundtrip = %#v, want %#v", wire.Usage, usage)
	}

	// No usage -> omitted from JSON and nil after decode (old behavior).
	plain := agentEventFromRuntime(runtime.Event{Type: runtime.EventTurnFinished, AgentID: "a1"})
	if plain.Usage != nil {
		t.Fatalf("plain usage = %#v, want nil", plain.Usage)
	}
	raw := mustJSON(plain)
	if string(raw) == "" || json.Valid(raw) && containsUsageKey(raw) {
		t.Fatalf("plain event must omit usage: %s", raw)
	}
}

func containsUsageKey(raw []byte) bool {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	_, ok := m["usage"]
	return ok
}
