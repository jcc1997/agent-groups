package opencode_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/opencode"
	"agent-groups/internal/runtime/adapters/testutil"
)

func waitCompactResult(t *testing.T, h *testutil.Harness, requestID string, timeout time.Duration) *adapterproto.Frame {
	t.Helper()
	return h.WaitFrame(t, timeout, func(f *adapterproto.Frame) bool {
		return f.Type == "compact_result" && f.RequestID == requestID
	})
}

func startCompactOpencode(t *testing.T, env map[string]string) (*testutil.Harness, string) {
	t.Helper()
	recordPath := filepath.Join(t.TempDir(), "records.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	for key, value := range env {
		t.Setenv(key, value)
	}
	h := startAdapter(t, t.TempDir(), nil)
	waitReady(t, h, "", false)
	return h, recordPath
}

func recordTypes(t *testing.T, recordPath string) []string {
	t.Helper()
	out := make([]string, 0)
	for _, r := range readRecords(t, recordPath) {
		if typ, _ := r["type"].(string); typ != "" {
			out = append(out, typ)
		}
	}
	return out
}

func waitRecordType(t *testing.T, recordPath, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, got := range recordTypes(t, recordPath) {
			if got == want {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for fake opencode record %q", want)
}

// TestOpencodeCompactSuccess pins the happy path (#146): the adapter POSTs
// /api/session/{id}/compact and answers ok only after session.compaction.ended;
// the session is kept (no reset/recreate) and the next turn still works.
func TestOpencodeCompactSuccess(t *testing.T) {
	h, recordPath := startCompactOpencode(t, nil)

	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c1"})
	res := waitCompactResult(t, h, "c1", 10*time.Second)
	if !res.OKValue() {
		t.Fatalf("compact_result = ok:%v err:%v, want ok after session.compaction.ended", res.OKValue(), res.Error)
	}

	types := recordTypes(t, recordPath)
	sawCompact, sessionCreates := false, 0
	for _, typ := range types {
		switch typ {
		case "session_compact":
			sawCompact = true
		case "session_create":
			sessionCreates++
		}
	}
	if !sawCompact {
		t.Fatalf("POST /api/session/{id}/compact was not called: %v", types)
	}
	if sessionCreates != 1 {
		t.Fatalf("session_create records = %d, want 1 (compact must not reset/recreate the session)", sessionCreates)
	}

	// The same session keeps working after the compaction.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r-after", Text: "after compact", Mode: "followup"})
	if send := h.WaitResult(t, "r-after", 10*time.Second); !send.OKValue() {
		t.Fatalf("send after compact = %v/%v, want ok", send.OKValue(), send.Error)
	}
	waitTurnEnd(t, h, "r-after", "end_turn")

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter did not stop cleanly: %v", err)
	}
}

// TestOpencodeCompactRejected: a rejected POST /compact (HTTP 500) is an
// explicit COMPACT_START_FAILED, never a silent success.
func TestOpencodeCompactRejected(t *testing.T) {
	h, _ := startCompactOpencode(t, map[string]string{"FAKE_OPENCODE_COMPACT_ERROR": "1"})

	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-rejected"})
	res := waitCompactResult(t, h, "c-rejected", 10*time.Second)
	if res.OKValue() {
		t.Fatalf("compact_result ok = true, want COMPACT_START_FAILED for rejected request")
	}
	if res.Error == nil || res.Error.Code != "COMPACT_START_FAILED" {
		t.Fatalf("compact_result error = %+v, want COMPACT_START_FAILED", res.Error)
	}
}

// TestOpencodeCompactFailedEvent: session.compaction.failed resolves the
// in-flight compaction as an explicit COMPACT_FAILED error.
func TestOpencodeCompactFailedEvent(t *testing.T) {
	h, _ := startCompactOpencode(t, map[string]string{"FAKE_OPENCODE_COMPACT_FAIL": "1"})

	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-failed"})
	res := waitCompactResult(t, h, "c-failed", 10*time.Second)
	if res.OKValue() {
		t.Fatalf("compact_result ok = true, want COMPACT_FAILED after session.compaction.failed")
	}
	if res.Error == nil || res.Error.Code != "COMPACT_FAILED" {
		t.Fatalf("compact_result error = %+v, want COMPACT_FAILED", res.Error)
	}
	if !strings.Contains(res.Error.Message, "summarisation failed") {
		t.Fatalf("compact_result message = %q, want the runtime failure message", res.Error.Message)
	}
}

// TestOpencodeCompactTimeout: the server accepts the request but never emits
// session.compaction.ended/failed -> explicit COMPACT_TIMEOUT.
func TestOpencodeCompactTimeout(t *testing.T) {
	old := opencode.SetCompactTimeoutForTest(150 * time.Millisecond)
	t.Cleanup(func() { opencode.SetCompactTimeoutForTest(old) })
	h, _ := startCompactOpencode(t, map[string]string{"FAKE_OPENCODE_COMPACT_HANG": "1"})

	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-hang"})
	res := waitCompactResult(t, h, "c-hang", 10*time.Second)
	if res.OKValue() {
		t.Fatalf("compact_result ok = true, want COMPACT_TIMEOUT")
	}
	if res.Error == nil || res.Error.Code != "COMPACT_TIMEOUT" {
		t.Fatalf("compact_result error = %+v, want COMPACT_TIMEOUT", res.Error)
	}
}

// TestOpencodeCompactInProgress: a second compact while one is in flight is
// refused with COMPACT_IN_PROGRESS (at most one compaction at a time).
func TestOpencodeCompactInProgress(t *testing.T) {
	h, recordPath := startCompactOpencode(t, map[string]string{"FAKE_OPENCODE_COMPACT_HANG": "1"})

	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-first"})
	// Wait until the first request reached the server so the second one is
	// guaranteed to see a compaction in flight.
	waitRecordType(t, recordPath, "session_compact")
	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-second"})

	res := waitCompactResult(t, h, "c-second", 10*time.Second)
	if res.OKValue() {
		t.Fatalf("second compact_result ok = true, want COMPACT_IN_PROGRESS")
	}
	if res.Error == nil || res.Error.Code != "COMPACT_IN_PROGRESS" {
		t.Fatalf("second compact_result error = %+v, want COMPACT_IN_PROGRESS", res.Error)
	}
}

// TestOpencodeCompactRejectedWhileTurnActive: compact during an active turn is
// refused (TURN_ACTIVE) instead of disturbing the running turn.
func TestOpencodeCompactRejectedWhileTurnActive(t *testing.T) {
	h, _ := startCompactOpencode(t, map[string]string{"FAKE_OPENCODE_SLEEP_MS": "3000"})

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r-active", Text: "slow turn", Mode: "followup"})
	waitEvent(t, h, 10*time.Second, "turn.start", func(d map[string]any) bool { return d["requestId"] == "r-active" })

	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-turn-active"})
	res := waitCompactResult(t, h, "c-turn-active", 10*time.Second)
	if res.OKValue() {
		t.Fatalf("compact_result ok = true, want TURN_ACTIVE while a turn is running")
	}
	if res.Error == nil || res.Error.Code != "TURN_ACTIVE" {
		t.Fatalf("compact_result error = %+v, want TURN_ACTIVE", res.Error)
	}
}
