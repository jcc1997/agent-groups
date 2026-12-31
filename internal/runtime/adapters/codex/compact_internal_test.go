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

func newCompactUnitAdapter(t *testing.T) (*Adapter, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	a := &Adapter{
		emit:     adapterutil.NewEmitter(&buf),
		threadID: "thread-1",
		pending:  make(map[int64]pendingCall),
		timerCh:  make(chan timerEvent, 16),
		done:     make(chan struct{}),
	}
	a.turns = newTestTurnEngine(a)
	return a, &buf
}

func acceptNextCompactStart(t *testing.T, a *Adapter) {
	t.Helper()
	call, ok := a.pending[a.nextID]
	if !ok {
		t.Fatalf("no pending thread/compact/start (nextID=%d)", a.nextID)
	}
	delete(a.pending, a.nextID)
	call.cb(callResult{result: json.RawMessage(`{}`)})
}

func decodeCompactResults(t *testing.T, buf *bytes.Buffer) []compactResultFrame {
	t.Helper()
	var out []compactResultFrame
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for {
		var f compactResultFrame
		if err := dec.Decode(&f); err != nil {
			break
		}
		if f.Type == "compact_result" {
			out = append(out, f)
		}
	}
	return out
}

// TestCompactIgnoresStaleCompletionAfterTimeout covers the full late-completion
// race: a timed-out compact's thread/compacted must not resolve a newer compact,
// and the new one is completed by the contextCompaction item channel.
func TestCompactIgnoresStaleCompletionAfterTimeout(t *testing.T) {
	a, buf := newCompactUnitAdapter(t)

	// c1 is accepted, records its compact turn, then times out.
	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c1"})
	acceptNextCompactStart(t, a)
	seq1 := a.compactSeq
	a.onTurnStarted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"compact-1"}}`))
	if a.compactTurnID != "compact-1" {
		t.Fatalf("compactTurnID = %q, want compact-1", a.compactTurnID)
	}
	a.onTimer(timerEvent{kind: timerCompact, token: seq1})

	// Retry c2 immediately; its compact turn is compact-2.
	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c2"})
	acceptNextCompactStart(t, a)
	a.onTurnStarted(json.RawMessage(`{"threadId":"thread-1","turn":{"id":"compact-2"}}`))

	// A late completion for the timed-out turn, and a foreign turn, are ignored.
	a.onThreadCompacted(json.RawMessage(`{"threadId":"thread-1","turnId":"compact-1"}`))
	a.onThreadCompacted(json.RawMessage(`{"threadId":"thread-1","turnId":"compact-other"}`))
	if got := decodeCompactResults(t, buf); len(got) != 1 || got[0].RequestID != "c1" || got[0].OK {
		t.Fatalf("after stale completions = %+v, want only c1 timeout", got)
	}
	if !a.compactPending {
		t.Fatalf("stale completion cleared the in-flight c2")
	}

	// The real completion for compact-2 arrives on the contextCompaction item.
	a.onItemCompleted(json.RawMessage(`{"threadId":"thread-1","turnId":"compact-2","completedAtMs":1,"item":{"id":"cmp-2","type":"contextCompaction"}}`))
	got := decodeCompactResults(t, buf)
	if len(got) != 2 || got[1].RequestID != "c2" || !got[1].OK {
		t.Fatalf("results = %+v, want c1 timeout then c2 ok", got)
	}
}
