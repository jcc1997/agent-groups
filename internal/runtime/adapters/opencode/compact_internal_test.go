package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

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

func onlyCompactResult(t *testing.T, buf *bytes.Buffer) compactResultFrame {
	t.Helper()
	frames := decodeCompactResults(t, buf)
	if len(frames) != 1 {
		t.Fatalf("compact_result frames = %d, want 1 (%s)", len(frames), buf.String())
	}
	return frames[0]
}

func newCompactUnitAdapter(buf *bytes.Buffer, sessionID string) *Adapter {
	a := &Adapter{
		emit:        adapterutil.NewEmitter(buf),
		stopCh:      make(chan struct{}),
		sessionID:   sessionID,
		turnTimeout: time.Hour,
	}
	attachUnitTurnEngine(a, nil)
	return a
}

// Compact before a session exists must fail explicitly (NO_SESSION), not ok.
func TestOpencodeCompactWithoutSessionReturnsNoSession(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "")

	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c-not-ready"})

	f := onlyCompactResult(t, &buf)
	if f.RequestID != "c-not-ready" || f.OK {
		t.Fatalf("compact_result = %+v, want ok=false for c-not-ready", f)
	}
	if f.Error == nil || f.Error.Code != "NO_SESSION" {
		t.Fatalf("compact_result error = %+v, want NO_SESSION", f.Error)
	}
}

// Compact during an active turn is refused (TURN_ACTIVE), mirroring codex.
func TestOpencodeCompactRejectedWhileTurnActiveUnit(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.turns.HandleSend(adapterproto.Inbound{RequestID: "r-active", Text: "unit"}, "followup")
	if a.turns.ActiveTurn() == nil {
		t.Fatalf("test setup: turn is not active")
	}

	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c-active"})

	f := onlyCompactResult(t, &buf)
	if f.OK {
		t.Fatalf("compact_result ok = true, want TURN_ACTIVE rejection")
	}
	if f.Error == nil || f.Error.Code != "TURN_ACTIVE" {
		t.Fatalf("compact_result error = %+v, want TURN_ACTIVE", f.Error)
	}
}

// At most one compaction in flight: a second request is COMPACT_IN_PROGRESS.
func TestOpencodeCompactRejectedWhileInFlight(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-running"
	a.compactSeq = 1

	a.handleCompact(adapterproto.Inbound{Type: "compact", RequestID: "c-second"})

	f := onlyCompactResult(t, &buf)
	if f.OK {
		t.Fatalf("compact_result ok = true, want COMPACT_IN_PROGRESS")
	}
	if f.Error == nil || f.Error.Code != "COMPACT_IN_PROGRESS" {
		t.Fatalf("compact_result error = %+v, want COMPACT_IN_PROGRESS", f.Error)
	}
	if !a.compactPending || a.compactReqID != "c-running" {
		t.Fatalf("in-flight compaction state was clobbered: pending=%v reqID=%q", a.compactPending, a.compactReqID)
	}
}

// A rejected POST /compact answers COMPACT_START_FAILED and clears state.
func TestOpencodeCompactStartFailureAnswersError(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-start"
	a.compactSeq = 7

	a.onCompactResult(compactResult{seq: 7, err: errors.New("HTTP 500: compact rejected")})

	f := onlyCompactResult(t, &buf)
	if f.RequestID != "c-start" || f.OK {
		t.Fatalf("compact_result = %+v, want ok=false COMPACT_START_FAILED", f)
	}
	if f.Error == nil || f.Error.Code != "COMPACT_START_FAILED" {
		t.Fatalf("compact_result error = %+v, want COMPACT_START_FAILED", f.Error)
	}
	if a.compactPending || a.compactReqID != "" {
		t.Fatalf("compaction state not cleared after start failure: pending=%v reqID=%q", a.compactPending, a.compactReqID)
	}
}

// A result for an older/newer seq (already timed out) is ignored.
func TestOpencodeCompactStaleStartResultIgnored(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-new"
	a.compactSeq = 9

	a.onCompactResult(compactResult{seq: 8, err: errors.New("late failure")})

	if frames := decodeCompactResults(t, &buf); len(frames) != 0 {
		t.Fatalf("stale start result produced compact_result: %+v", frames)
	}
	if !a.compactPending || a.compactReqID != "c-new" {
		t.Fatalf("stale result clobbered the in-flight compaction: pending=%v reqID=%q", a.compactPending, a.compactReqID)
	}
}

// A missing completion event ends in an explicit COMPACT_TIMEOUT.
func TestOpencodeCompactTimeoutAnswersError(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-timeout"
	a.compactSeq = 4

	a.onCompactTimeout(4)

	f := onlyCompactResult(t, &buf)
	if f.RequestID != "c-timeout" || f.OK {
		t.Fatalf("compact_result = %+v, want ok=false COMPACT_TIMEOUT", f)
	}
	if f.Error == nil || f.Error.Code != "COMPACT_TIMEOUT" {
		t.Fatalf("compact_result error = %+v, want COMPACT_TIMEOUT", f.Error)
	}
	if a.compactPending || a.compactReqID != "" {
		t.Fatalf("compaction state not cleared after timeout: pending=%v reqID=%q", a.compactPending, a.compactReqID)
	}

	// A late timeout for the old seq must not fire a second result.
	a.onCompactTimeout(4)
	if frames := decodeCompactResults(t, &buf); len(frames) != 1 {
		t.Fatalf("late timeout produced an extra compact_result: %+v", frames)
	}
}

// session.compaction.ended for this session resolves the in-flight compaction
// with ok; a foreign-session event is ignored, and a late duplicate is a no-op.
func TestOpencodeCompactEndedEventResolvesInFlight(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-ended"
	a.compactSeq = 2

	// Foreign session first: no result, state preserved.
	a.handleEvent(opencodeEvent{Type: "session.compaction.ended", Data: json.RawMessage(`{"sessionID":"ses_other"}`)})
	if frames := decodeCompactResults(t, &buf); len(frames) != 0 {
		t.Fatalf("foreign-session ended produced compact_result: %+v", frames)
	}
	if !a.compactPending {
		t.Fatalf("foreign-session ended cleared the in-flight compaction")
	}

	a.handleEvent(opencodeEvent{Type: "session.compaction.ended", Data: json.RawMessage(`{"sessionID":"ses_unit","reason":"manual"}`)})
	f := onlyCompactResult(t, &buf)
	if f.RequestID != "c-ended" || !f.OK {
		t.Fatalf("compact_result = %+v, want ok for c-ended", f)
	}
	if a.compactPending || a.compactReqID != "" {
		t.Fatalf("compaction state not cleared after ended: pending=%v reqID=%q", a.compactPending, a.compactReqID)
	}

	// A duplicate/late ended event (or an auto-compaction) is ignored.
	a.handleEvent(opencodeEvent{Type: "session.compaction.ended", Data: json.RawMessage(`{"sessionID":"ses_unit"}`)})
	if frames := decodeCompactResults(t, &buf); len(frames) != 1 {
		t.Fatalf("duplicate ended produced an extra compact_result: %+v", frames)
	}
}

// session.compaction.failed resolves the in-flight compaction as COMPACT_FAILED
// with the runtime's message.
func TestOpencodeCompactFailedEventAnswersError(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-fail"
	a.compactSeq = 3

	a.handleEvent(opencodeEvent{Type: "session.compaction.failed", Data: json.RawMessage(
		`{"sessionID":"ses_unit","reason":"manual","error":{"type":"compaction.failed","message":"summarisation failed"}}`)})

	f := onlyCompactResult(t, &buf)
	if f.RequestID != "c-fail" || f.OK {
		t.Fatalf("compact_result = %+v, want ok=false COMPACT_FAILED", f)
	}
	if f.Error == nil || f.Error.Code != "COMPACT_FAILED" {
		t.Fatalf("compact_result error = %+v, want COMPACT_FAILED", f.Error)
	}
	if want := "summarisation failed"; f.Error.Message == "" || !bytes.Contains([]byte(f.Error.Message), []byte(want)) {
		t.Fatalf("compact_result message = %q, want the failure message", f.Error.Message)
	}
	if a.compactPending {
		t.Fatalf("compaction state not cleared after failed event")
	}
}

// started/delta events are progress only: they never produce a result and do
// not clear the in-flight compaction.
func TestOpencodeCompactionProgressEventsAreNoOps(t *testing.T) {
	var buf bytes.Buffer
	a := newCompactUnitAdapter(&buf, "ses_unit")
	a.compactPending = true
	a.compactReqID = "c-progress"
	a.compactSeq = 5

	// started re-arms the timeout timer (compactTimeout default; stopped below).
	a.handleEvent(opencodeEvent{Type: "session.compaction.started", Data: json.RawMessage(`{"sessionID":"ses_unit","reason":"manual"}`)})
	a.handleEvent(opencodeEvent{Type: "session.compaction.delta", Data: json.RawMessage(`{"sessionID":"ses_unit","text":"## summary"}`)})
	if a.compactTimer != nil {
		a.compactTimer.Stop()
	}

	if frames := decodeCompactResults(t, &buf); len(frames) != 0 {
		t.Fatalf("progress events produced compact_result: %+v", frames)
	}
	if !a.compactPending || a.compactReqID != "c-progress" {
		t.Fatalf("progress events cleared the in-flight compaction")
	}
}
