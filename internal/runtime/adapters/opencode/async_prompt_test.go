package opencode_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

func writeDelayFile(t *testing.T, path string, ms int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d\n", ms)), 0o600); err != nil {
		t.Fatalf("write prompt delay file: %v", err)
	}
}

// slowPromptDelayMs holds the fake server's POST /prompt well past the test's
// setup horizon (waitRecord + delay-file write + cancel under load), so a
// "slow prompt" is still in flight when the test cancels/stops it. The next
// prompt always rewrites the delay file to 0, so this never slows a test.
const slowPromptDelayMs = 30_000

// waitRecord polls the fake server record file until a record of type typ
// matching pred appears.
func waitRecord(t *testing.T, recordPath, typ string, pred func(map[string]any) bool, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(recordPath); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var r map[string]any
				if json.Unmarshal([]byte(line), &r) != nil {
					continue
				}
				if r["type"] == typ && (pred == nil || pred(r)) {
					return r
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	raw, _ := os.ReadFile(recordPath)
	t.Fatalf("record %s not found within %s; records:\n%s", typ, timeout, raw)
	return nil
}

// waitMatchingFrames consumes frames until every wanted requestId/type pair
// has been seen (or timeout), tolerating either emission order.
func waitMatchingFrames(t *testing.T, h interface {
	WaitFrame(t *testing.T, timeout time.Duration, pred func(*adapterproto.Frame) bool) *adapterproto.Frame
}, timeout time.Duration, want map[string]string) map[string]*adapterproto.Frame {
	t.Helper()
	got := map[string]*adapterproto.Frame{}
	deadline := time.Now().Add(timeout)
	for len(got) < len(want) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("frames not seen within %s; got %d/%d", timeout, len(got), len(want))
		}
		frame := h.WaitFrame(t, remaining, func(f *adapterproto.Frame) bool {
			if _, ok := got[f.RequestID]; ok {
				return false
			}
			typ, ok := want[f.RequestID]
			return ok && f.Type == typ
		})
		got[frame.RequestID] = frame
	}
	return got
}

// TestCancelDuringSlowPromptReturnsPromptly verifies the OpenCode event loop
// handles cancel while POST /prompt is still in flight: cancel_result and the
// pending send_result return promptly (not after the slow prompt), the prompt
// HTTP request is aborted, and the next turn still works.
func TestCancelDuringSlowPromptReturnsPromptly(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	delayFile := filepath.Join(t.TempDir(), "prompt-delay")
	writeDelayFile(t, delayFile, slowPromptDelayMs)
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_DELAY_FILE", delayFile)

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "slow cancel", Mode: "followup"})
	waitRecord(t, recordPath, "prompt_received", func(r map[string]any) bool { return r["text"] == "slow cancel" }, 5*time.Second)

	writeDelayFile(t, delayFile, 0)
	start := time.Now()
	h.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
	frames := waitMatchingFrames(t, h, time.Second, map[string]string{
		"c1": "cancel_result",
		"r1": "send_result",
	})
	if elapsed := time.Since(start); elapsed > 800*time.Millisecond {
		t.Fatalf("cancel during slow prompt took %s, want < 800ms", elapsed)
	}
	cres := frames["c1"]
	if !cres.OKValue() || cres.Cancelled == nil || !*cres.Cancelled {
		t.Fatalf("cancel_result = %+v", cres)
	}
	sres := frames["r1"]
	if sres.OKValue() {
		t.Fatalf("cancelled pending prompt reported ok: %+v", sres)
	}
	if sres.Error == nil || sres.Error.Code != "CANCELLED" {
		t.Fatalf("pending prompt cancel error = %+v, want CANCELLED", sres.Error)
	}

	// The next turn still works; the cancelled prompt never became a turn.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after cancel", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 5*time.Second); !res.OKValue() {
		t.Fatalf("r2 result = %+v", res)
	}
	waitTextContains(t, h, 5*time.Second, "echo=after cancel")
	waitTurnEnd(t, h, "r2", "end_turn")
	// The fake records prompt_abandoned from the cancelled HTTP request's
	// context callback. Under load that goroutine can be scheduled after the
	// adapter has already reported the cancel; stop kills the fake process
	// group, so wait for the record before stopping (assertions unchanged).
	waitRecord(t, recordPath, "prompt_abandoned", func(r map[string]any) bool { return r["text"] == "slow cancel" }, 10*time.Second)
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 5*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}

	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "prompt_abandoned")); n != 1 {
		t.Fatalf("prompt_abandoned = %d, want 1: %s", n, recordString(t, recs...))
	}
	prompts := recordsOf(recs, "prompt")
	if len(prompts) != 1 || prompts[0]["text"] != "after cancel" {
		t.Fatalf("accepted prompts = %s", recordString(t, prompts...))
	}
}

// TestStopDuringSlowPromptReturnsPromptly verifies stop shuts the adapter
// down promptly while a POST /prompt is still pending instead of waiting for
// the prompt timeout.
func TestStopDuringSlowPromptReturnsPromptly(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	delayFile := filepath.Join(t.TempDir(), "prompt-delay")
	writeDelayFile(t, delayFile, slowPromptDelayMs)
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_DELAY_FILE", delayFile)

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "slow stop", Mode: "followup"})
	waitRecord(t, recordPath, "prompt_received", func(r map[string]any) bool { return r["text"] == "slow stop" }, 5*time.Second)

	start := time.Now()
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 1500*time.Millisecond); err != nil {
		t.Fatalf("adapter exit during slow prompt: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("stop during slow prompt took %s, want < 1.5s", elapsed)
	}
}

// TestSlowSteerDoesNotBlockCancel verifies a slow steer POST stays off the
// event loop: cancel/timeout handling still runs immediately, and the
// cancelled turn's pending steer is failed instead of being applied later.
func TestSlowSteerDoesNotBlockCancel(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	delayFile := filepath.Join(t.TempDir(), "prompt-delay")
	writeDelayFile(t, delayFile, 0)
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_DELAY_FILE", delayFile)
	t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 5*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %+v", res)
	}
	waitEvent(t, h, 5*time.Second, "turn.start", func(d map[string]any) bool { return d["requestId"] == "r1" })

	writeDelayFile(t, delayFile, slowPromptDelayMs)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "slow steer", Mode: "steer"})
	waitRecord(t, recordPath, "prompt_received", func(r map[string]any) bool { return r["text"] == "slow steer" }, 5*time.Second)
	writeDelayFile(t, delayFile, 0)

	start := time.Now()
	h.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
	cres := h.WaitResult(t, "c1", time.Second)
	if cres.Type != "cancel_result" || !cres.OKValue() || cres.Cancelled == nil || !*cres.Cancelled {
		t.Fatalf("cancel_result = %+v", cres)
	}
	sres := h.WaitResult(t, "r2", time.Second)
	if sres.OKValue() {
		t.Fatalf("steer on cancelled turn reported ok: %+v", sres)
	}
	if sres.Error == nil || sres.Error.Code != "STEER_FAILED" {
		t.Fatalf("cancelled steer error = %+v, want STEER_FAILED", sres.Error)
	}
	end := waitTurnEnd(t, h, "r1", "cancelled")
	if _, has := end["steers"]; has {
		t.Fatalf("cancelled turn counted a late steer: %v", end)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("cancel during slow steer took %s, want < 1.5s", elapsed)
	}
	// The fake records prompt_abandoned from the cancelled HTTP request's
	// context callback. Under load that goroutine can be scheduled after the
	// adapter has already reported the cancel; stop kills the fake process
	// group, so wait for the record before stopping (assertions unchanged).
	waitRecord(t, recordPath, "prompt_abandoned", func(r map[string]any) bool { return r["text"] == "slow steer" }, 10*time.Second)

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 5*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "prompt_abandoned")); n != 1 {
		t.Fatalf("prompt_abandoned = %d, want 1: %s", n, recordString(t, recs...))
	}
	if n := len(recordsOf(recs, "prompt")); n != 1 {
		t.Fatalf("accepted prompt records = %d, want 1 (steer must not be accepted): %s", n, recordString(t, recs...))
	}
}

// TestPromptRetryReusesIdempotencyKey verifies POST /prompt carries a stable
// OpenCode `id` derived from the delivery idempotency key: retrying a failed
// delivery with the same key sends the same id (so OpenCode dedupes), while a
// different delivery gets a different id.
func TestPromptRetryReusesIdempotencyKey(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_FAIL_ONCE", "1")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	first := adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "retry me", Mode: "followup", IdempotencyKey: "dlv-idem-1"}
	h.Send(t, first)
	res1 := h.WaitResult(t, "r1", 5*time.Second)
	if res1.OKValue() {
		t.Fatalf("first prompt unexpectedly succeeded: %+v", res1)
	}
	if res1.Error == nil || res1.Error.Code != "SPAWN_FAILED" {
		t.Fatalf("first prompt error = %+v, want SPAWN_FAILED", res1.Error)
	}

	// Hub retry of the same delivery: same idempotency key, new wire requestId.
	retry := adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "retry me", Mode: "followup", IdempotencyKey: "dlv-idem-1"}
	h.Send(t, retry)
	if res := h.WaitResult(t, "r2", 5*time.Second); !res.OKValue() {
		t.Fatalf("retry result = %+v", res)
	}
	waitTextContains(t, h, 5*time.Second, "echo=retry me")
	waitTurnEnd(t, h, "r2", "end_turn")

	// A distinct delivery gets a distinct prompt id.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "other", Mode: "followup", IdempotencyKey: "dlv-idem-2"})
	if res := h.WaitResult(t, "r3", 5*time.Second); !res.OKValue() {
		t.Fatalf("r3 result = %+v", res)
	}
	waitTextContains(t, h, 5*time.Second, "echo=other")
	waitTurnEnd(t, h, "r3", "end_turn")

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 5*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}

	recs := readRecords(t, recordPath)
	failed := recordsOf(recs, "prompt_failed")
	if len(failed) != 1 {
		t.Fatalf("prompt_failed = %d, want 1: %s", len(failed), recordString(t, recs...))
	}
	prompts := recordsOf(recs, "prompt")
	if len(prompts) != 2 {
		t.Fatalf("prompt records = %d, want 2: %s", len(prompts), recordString(t, recs...))
	}
	idFailed, _ := failed[0]["id"].(string)
	idRetry, _ := prompts[0]["id"].(string)
	idOther, _ := prompts[1]["id"].(string)
	if idFailed == "" || !strings.HasPrefix(idFailed, "msg_") {
		t.Fatalf("prompt id = %q, want msg_* idempotency key", idFailed)
	}
	if idRetry != idFailed {
		t.Fatalf("retry prompt id = %q, want same id as first attempt %q", idRetry, idFailed)
	}
	if idOther == "" || !strings.HasPrefix(idOther, "msg_") || idOther == idFailed {
		t.Fatalf("distinct delivery prompt id = %q, want distinct msg_* (first %q)", idOther, idFailed)
	}
}
