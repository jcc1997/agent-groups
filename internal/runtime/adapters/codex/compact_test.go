package codex_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/codex"
	"agent-groups/internal/runtime/adapters/testutil"
)

func startCompactCodex(t *testing.T, env map[string]string) *testutil.Harness {
	t.Helper()
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	for key, value := range env {
		t.Setenv(key, value)
	}
	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	return harness
}

func waitCompactResult(t *testing.T, harness *testutil.Harness, requestID string, timeout time.Duration) *adapterproto.Frame {
	t.Helper()
	return harness.WaitFrame(t, timeout, func(frame *adapterproto.Frame) bool {
		return frame.Type == "compact_result" && frame.RequestID == requestID
	})
}

// TestCodexCompactSuccess pins the happy path (#54 C1): the adapter sends
// thread/compact/start {threadId} and only answers ok after thread/compacted.
func TestCodexCompactSuccess(t *testing.T) {
	recordPath := filepath.Join(t.TempDir(), "params.jsonl")
	harness := startCompactCodex(t, map[string]string{"FAKE_CODEX_RECORD_PARAMS": recordPath})

	harness.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c1"})
	res := waitCompactResult(t, harness, "c1", 5*time.Second)
	if !res.OKValue() {
		t.Fatalf("compact_result = ok:%v err:%v, want ok", res.OKValue(), res.Error)
	}
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read recorded codex params: %v", err)
	}
	if !strings.Contains(string(raw), "thread/compact/start") ||
		!strings.Contains(string(raw), `"threadId":"thread-1"`) {
		t.Fatalf("codex did not receive thread/compact/start with threadId:\n%s", raw)
	}
}

// TestCodexCompactStartFailure: a rejected thread/compact/start surfaces as an
// explicit compact_result error, never ok.
func TestCodexCompactStartFailure(t *testing.T) {
	harness := startCompactCodex(t, map[string]string{"FAKE_CODEX_COMPACT_FAIL": "1"})

	harness.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c2"})
	res := waitCompactResult(t, harness, "c2", 5*time.Second)
	if res.OKValue() {
		t.Fatalf("compact_result ok = true, want failure for rejected start")
	}
	if res.Error == nil || res.Error.Code != "COMPACT_START_FAILED" {
		t.Fatalf("compact_result error = %+v, want COMPACT_START_FAILED", res.Error)
	}
}

// TestCodexCompactTimeout: when the app-server accepts the start but never
// emits thread/compacted, the adapter answers an explicit COMPACT_TIMEOUT.
func TestCodexCompactTimeout(t *testing.T) {
	old := codex.SetCompactTimeoutForTest(120 * time.Millisecond)
	t.Cleanup(func() { codex.SetCompactTimeoutForTest(old) })
	harness := startCompactCodex(t, map[string]string{"FAKE_CODEX_COMPACT_NO_EVENT": "1"})

	harness.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c3"})
	res := waitCompactResult(t, harness, "c3", 5*time.Second)
	if res.OKValue() {
		t.Fatalf("compact_result ok = true, want COMPACT_TIMEOUT")
	}
	if res.Error == nil || res.Error.Code != "COMPACT_TIMEOUT" {
		t.Fatalf("compact_result error = %+v, want COMPACT_TIMEOUT", res.Error)
	}
}

// TestCodexCompactCompletesFromContextCompactionItem pins the non-deprecated
// completion channel: item/completed with a contextCompaction item must finish
// the compact even though no thread/compacted notification arrives.
func TestCodexCompactCompletesFromContextCompactionItem(t *testing.T) {
	harness := startCompactCodex(t, map[string]string{"FAKE_CODEX_COMPACT_ITEM": "1"})

	harness.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c-item"})
	res := waitCompactResult(t, harness, "c-item", 5*time.Second)
	if !res.OKValue() {
		t.Fatalf("compact_result = ok:%v err:%v, want ok via contextCompaction item", res.OKValue(), res.Error)
	}
}
