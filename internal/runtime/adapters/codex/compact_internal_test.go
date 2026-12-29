package codex

import (
	"bytes"
	"encoding/json"
	"testing"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

type compactResultFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	OK        bool   `json:"ok"`
	Error     *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeCompactResult(t *testing.T, buf *bytes.Buffer) compactResultFrame {
	t.Helper()
	var f compactResultFrame
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &f); err != nil {
		t.Fatalf("decode compact_result: %v (%s)", err, buf.String())
	}
	return f
}

// Compact before a thread exists must fail explicitly (NO_SESSION), not ok.
func TestCompactWithoutThreadReturnsNoSession(t *testing.T) {
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf)}

	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c-not-ready"})

	f := decodeCompactResult(t, &buf)
	if f.Type != "compact_result" || f.RequestID != "c-not-ready" || f.OK {
		t.Fatalf("compact_result = %+v, want compact_result ok=false for c-not-ready", f)
	}
	if f.Error == nil || f.Error.Code != "NO_SESSION" {
		t.Fatalf("compact_result error = %+v, want NO_SESSION", f.Error)
	}
}

// Compact during an active turn is refused rather than disturbing the turn.
func TestCompactRejectedWhileTurnActive(t *testing.T) {
	var buf bytes.Buffer
	a := &Adapter{emit: adapterutil.NewEmitter(&buf), threadID: "thread-1"}
	a.turns = newTestTurnEngine(a)
	startActiveTurn(a.turns, "req-active", "turn-1")

	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c-active"})

	f := decodeCompactResult(t, &buf)
	if f.OK {
		t.Fatalf("compact_result ok = true, want TURN_ACTIVE rejection")
	}
	if f.Error == nil || f.Error.Code != "TURN_ACTIVE" {
		t.Fatalf("compact_result error = %+v, want TURN_ACTIVE", f.Error)
	}
}
