package pi_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/pi"
	"agent-groups/internal/runtime/adapters/testutil"
)

func startPi(t *testing.T, mutate func(*pi.Config)) (*testutil.Harness, string) {
	t.Helper()
	return startPiIn(t, t.TempDir(), mutate)
}

func startPiIn(t *testing.T, agentDir string, mutate func(*pi.Config)) (*testutil.Harness, string) {
	t.Helper()
	t.Setenv("AG_AGENT_DIR", agentDir)
	cfg := pi.Config{
		Config: adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-pi-test",
				Runtime:        "pi",
				Model:          "deepseek-v4.1-flash",
				Provider:       "opencode-go",
				PermissionMode: "workspace-write",
			},
			Cwd: agentDir,
			Env: map[string]string{"AG_AGENT_DIR": agentDir},
		},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	adapter, err := pi.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return testutil.StartAdapter(t, adapter.Run), agentDir
}

func waitReady(t *testing.T, harness *testutil.Harness, wantSession string) *adapterproto.Frame {
	t.Helper()
	ready := harness.WaitFrame(t, 15*time.Second, func(frame *adapterproto.Frame) bool { return frame.Type == "ready" })
	if ready.Protocol != adapterproto.Protocol {
		t.Fatalf("ready.protocol = %d, want %d", ready.Protocol, adapterproto.Protocol)
	}
	if ready.Runtime != "pi" {
		t.Fatalf("ready.runtime = %q, want pi", ready.Runtime)
	}
	if strings.TrimSpace(ready.SessionID) == "" {
		t.Fatalf("ready.sessionId is empty")
	}
	if wantSession != "" && ready.SessionID != wantSession {
		t.Fatalf("ready.sessionId = %q, want %q", ready.SessionID, wantSession)
	}
	return ready
}

// waitPiArgs waits for fakepi to dump its argv and decodes it.
func waitPiArgs(t *testing.T, path string) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			var args []string
			if err := json.Unmarshal(data, &args); err != nil {
				t.Fatalf("decode fake pi args: %v (%s)", err, data)
			}
			return args
		}
		if time.Now().After(deadline) {
			t.Fatalf("read fake pi args %s: %v", path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func piArgValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func piHasArg(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag {
			return true
		}
	}
	return false
}

const (
	piSessionHintFile = "pi-session-hint.json"
	piLegacyHintFile  = "pi-session-file.txt"
)

func decodeData(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode event data: %v (%s)", err, raw)
	}
}

func TestPiFollowupSteerCancelStop(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	recordPath := filepath.Join(t.TempDir(), "pi-records")
	t.Setenv("FAKE_PI_RECORD", recordPath)
	t.Setenv("FAKE_PI_HOLD_MS", "900")

	harness, _ := startPi(t, nil)
	waitReady(t, harness, "")

	// followup starts a run; the text is emitted at turn_end
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hello pi", Mode: "followup"})
	if res := harness.WaitResult(t, "r1", 5*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("followup result = ok:%v applied:%q err:%v", res.OKValue(), res.Mode(), res.Error)
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.start"
	})
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "steer mid", Mode: "steer"})
	steerResult := harness.WaitResult(t, "r2", 5*time.Second)
	if !steerResult.OKValue() || steerResult.Mode() != "steer" {
		t.Fatalf("steer result = ok:%v applied:%q err:%v", steerResult.OKValue(), steerResult.Mode(), steerResult.Error)
	}
	turnEnd := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})
	var endData struct {
		Reason string `json:"reason"`
	}
	decodeData(t, turnEnd.Data, &endData)
	if endData.Reason != "end_turn" {
		t.Fatalf("turn.end reason = %q, want end_turn", endData.Reason)
	}

	// cancel aborts the active run and settles it as aborted
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "long run", Mode: "followup"})
	if res := harness.WaitResult(t, "r3", 5*time.Second); !res.OKValue() {
		t.Fatalf("r3 result not ok: %v", res.Error)
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.start"
	})
	harness.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "r4"})
	cancelResult := harness.WaitResult(t, "r4", 5*time.Second)
	if cancelResult.Type != "cancel_result" || !cancelResult.OKValue() {
		t.Fatalf("cancel result = %v ok:%v err:%v", cancelResult.Type, cancelResult.OKValue(), cancelResult.Error)
	}
	if cancelResult.Cancelled == nil || !*cancelResult.Cancelled {
		t.Fatalf("cancel_result.cancelled = %v, want true", cancelResult.Cancelled)
	}
	abortedEnd := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})
	decodeData(t, abortedEnd.Data, &endData)
	if endData.Reason != "aborted" {
		t.Fatalf("aborted turn reason = %q, want aborted", endData.Reason)
	}

	records, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read fake pi records: %v", err)
	}
	if !strings.Contains(string(records), "steer:steer mid") {
		t.Fatalf("fake pi did not observe steer traffic:\n%s", records)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestPiFollowupQueuedWhileActive verifies a followup sent during an active
// turn is acknowledged once when queued, runs after the active turn ends, and
// does not emit a duplicate send_result when its prompt is dispatched.
func TestPiFollowupQueuedWhileActive(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	t.Setenv("FAKE_PI_HOLD_MS", "300")

	harness, _ := startPi(t, nil)
	waitReady(t, harness, "")

	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "q1", Text: "first", Mode: "followup"})
	if res := harness.WaitResult(t, "q1", 5*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("q1 result = ok:%v applied:%q err:%v", res.OKValue(), res.Mode(), res.Error)
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		if frame.Type != "event" || frame.Event != "turn.start" {
			return false
		}
		var data struct {
			RequestID string `json:"requestId"`
		}
		return json.Unmarshal(frame.Data, &data) == nil && data.RequestID == "q1"
	})

	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "q2", Text: "queued", Mode: "followup"})
	if res := harness.WaitResult(t, "q2", 5*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("q2 result = ok:%v applied:%q err:%v", res.OKValue(), res.Mode(), res.Error)
	}

	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		if frame.Type != "event" || frame.Event != "turn.end" {
			return false
		}
		var data struct {
			RequestID string `json:"requestId"`
			Reason    string `json:"reason"`
		}
		return json.Unmarshal(frame.Data, &data) == nil && data.RequestID == "q1" && data.Reason == "end_turn"
	})
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		if frame.Type != "event" || frame.Event != "turn.start" {
			return false
		}
		var data struct {
			RequestID string `json:"requestId"`
		}
		return json.Unmarshal(frame.Data, &data) == nil && data.RequestID == "q2"
	})
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		if frame.Type == "send_result" && frame.RequestID == "q2" {
			t.Fatalf("duplicate send_result for queued q2 after dispatch: %+v", frame)
		}
		if frame.Type != "event" || frame.Event != "turn.end" {
			return false
		}
		var data struct {
			RequestID string `json:"requestId"`
			Reason    string `json:"reason"`
		}
		return json.Unmarshal(frame.Data, &data) == nil && data.RequestID == "q2" && data.Reason == "end_turn"
	})

	stopPi(t, harness)
}

func TestPiIdleSteerDegradesToNewFollowupTurn(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	recordPath := filepath.Join(t.TempDir(), "pi-idle-records")
	t.Setenv("FAKE_PI_RECORD", recordPath)
	t.Setenv("FAKE_PI_HOLD_MS", "200")

	harness, _ := startPi(t, nil)
	waitReady(t, harness, "")

	// Idle steer must not sit unprocessed as applied=steer; like Claude/OpenCode
	// it explicitly degrades to followup and actually starts a new turn.
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r-idle", Text: "idle steer starts turn", Mode: "steer"})
	res := harness.WaitResult(t, "r-idle", 5*time.Second)
	if !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("idle steer result = ok:%v applied:%q err:%v", res.OKValue(), res.Mode(), res.Error)
	}
	if res.Degraded == nil || !*res.Degraded {
		t.Fatalf("idle steer degraded = %v, want true", res.Degraded)
	}
	if res.DegradeReason != "agent-idle" {
		t.Fatalf("idle steer degradeReason = %q, want agent-idle", res.DegradeReason)
	}
	turnEnd := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})
	var endData struct {
		Reason    string `json:"reason"`
		RequestID string `json:"requestId"`
	}
	decodeData(t, turnEnd.Data, &endData)
	if endData.Reason != "end_turn" || endData.RequestID != "r-idle" {
		t.Fatalf("idle steer turn.end = %+v, want r-idle/end_turn", endData)
	}
	if data, err := os.ReadFile(recordPath); err == nil && strings.Contains(string(data), "steer:") {
		t.Fatalf("idle steer must not use steer RPC: %s", data)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestPiUnsupportedModeIsRejected(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	harness, _ := startPi(t, nil)
	waitReady(t, harness, "")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "x1", Text: "hi", Mode: "interrupt"})
	result := harness.WaitResult(t, "x1", 5*time.Second)
	if result.OKValue() {
		t.Fatalf("unsupported mode should be rejected")
	}
	if result.Error == nil || result.Error.Code != "UNSUPPORTED_MODE" {
		t.Fatalf("error = %v, want UNSUPPORTED_MODE", result.Error)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestPiResumeSession(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	harness, _ := startPi(t, func(cfg *pi.Config) {
		cfg.SessionID = "sess-pi-existing"
	})
	ready := waitReady(t, harness, "sess-pi-existing")
	if !ready.Resumed {
		t.Fatalf("ready.resumed = false, want true for a resumed session")
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestPiMissingBinaryFailsFast(t *testing.T) {
	emptyDir := t.TempDir()
	t.Setenv("PATH", emptyDir) // no pi anywhere
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	cfg := pi.Config{
		Config: adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID: "ag-missing",
				Runtime: "pi",
				Model:   "deepseek-v4.1-flash",
			},
			Cwd: agentDir,
		},
		PiBin: filepath.Join(agentDir, "definitely-not-a-pi-binary"),
	}
	adapter, err := pi.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	fatal := harness.WaitFrame(t, 10*time.Second, func(frame *adapterproto.Frame) bool { return frame.Type == "fatal" })
	if fatal.Error == nil || fatal.Error.Code != "PI_SPAWN_FAILED" {
		t.Fatalf("fatal error = %v, want PI_SPAWN_FAILED", fatal.Error)
	}
	if err := harness.WaitExit(t, 10*time.Second); err == nil {
		t.Fatalf("adapter should exit non-zero when pi is missing")
	}
}

// TestPiTurnTimeoutErrorIsRetryable verifies the pi adapter marks its
// TURN_TIMEOUT error event retryable so the supervisor keeps the agent
// recoverable instead of terminal error.
func TestPiTurnTimeoutErrorIsRetryable(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	t.Setenv("FAKE_PI_HOLD_MS", "5000")
	oldMin := pi.SetMinTurnTimeoutForTest(50 * time.Millisecond)
	t.Cleanup(func() { pi.SetMinTurnTimeoutForTest(oldMin) })

	harness, _ := startPi(t, func(cfg *pi.Config) {
		cfg.TurnTimeoutMs = 150
	})
	waitReady(t, harness, "")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "timeout-1", Text: "hold past timeout", Mode: "followup"})

	errFrame := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		if frame.Type != "event" || frame.Event != "error" {
			return false
		}
		var probe struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(frame.Data, &probe)
		return probe.Code == "TURN_TIMEOUT"
	})
	var data struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable *bool  `json:"retryable"`
	}
	decodeData(t, errFrame.Data, &data)
	if data.Code != "TURN_TIMEOUT" || data.Retryable == nil || !*data.Retryable {
		t.Fatalf("TURN_TIMEOUT error data = %+v, want retryable=true", data)
	}
	if data.Message == "" {
		t.Fatalf("TURN_TIMEOUT error lost its message: %+v", data)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func waitPiTurnEnd(t *testing.T, harness *testutil.Harness, requestID string) map[string]any {
	t.Helper()
	frame := harness.WaitFrame(t, 10*time.Second, func(frame *adapterproto.Frame) bool {
		if frame.Type != "event" || frame.Event != "turn.end" {
			return false
		}
		var probe struct {
			RequestID string `json:"requestId"`
		}
		return json.Unmarshal(frame.Data, &probe) == nil && probe.RequestID == requestID
	})
	var data map[string]any
	if err := json.Unmarshal(frame.Data, &data); err != nil {
		t.Fatalf("decode turn.end data: %v (%s)", err, frame.Data)
	}
	return data
}

func piNum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return -1
}

func assertPiUsage(t *testing.T, label string, raw any, input, output, reasoning, cacheRead, cacheWrite float64) {
	t.Helper()
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("%s: turn.end usage = %#v, want object", label, raw)
	}
	cache, _ := m["cache"].(map[string]any)
	got := map[string]float64{
		"input": piNum(m["input"]), "output": piNum(m["output"]),
		"reasoning":  piNum(m["reasoning"]),
		"cache.read": piNum(cache["read"]), "cache.write": piNum(cache["write"]),
	}
	want := map[string]float64{
		"input": input, "output": output, "reasoning": reasoning,
		"cache.read": cacheRead, "cache.write": cacheWrite,
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s: usage[%s] = %v, want %v (full=%#v)", label, k, got[k], v, m)
		}
	}
	if len(cache) != 2 {
		t.Fatalf("%s: usage cache = %#v, want only read/write", label, cache)
	}
}

// TestPiUsageSummedAcrossStepsAndToolResults verifies a hub turn that spans
// several Pi assistant messages (tool loop) plus nested tool-work usage is
// reported as the sum, mapped to the runtime.Event Usage tokens shape.
func TestPiUsageSummedAcrossStepsAndToolResults(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	t.Setenv("FAKE_PI_USAGE_TURNS", `[
		{"steps":[
			{"input":100,"output":20,"reasoning":5,"cacheRead":10,"cacheWrite":2},
			{"input":50,"output":7,"cacheRead":3,"cacheWrite":1}
		],"toolResults":[{"input":4,"output":2,"cacheRead":1,"cacheWrite":0}]}
	]`)

	harness, _ := startPi(t, nil)
	waitReady(t, harness, "")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "u1", Text: "usage turn", Mode: "followup"})
	if res := harness.WaitResult(t, "u1", 5*time.Second); !res.OKValue() {
		t.Fatalf("u1 send result = ok:%v err:%v", res.OKValue(), res.Error)
	}
	end := waitPiTurnEnd(t, harness, "u1")
	assertPiUsage(t, "multi-step", end["usage"], 154, 29, 5, 14, 3)

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestPiUsageRetriesAndTurnBoundary verifies usage from a retried low-level
// run stays in the same hub turn, and the next turn starts from zero (a turn
// with no usage omits the field; a later usage turn reports only its own).
func TestPiUsageRetriesAndTurnBoundary(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	t.Setenv("FAKE_PI_USAGE_TURNS", `[
		{"attempts":[
			{"steps":[{"input":10,"output":2,"cacheRead":1,"cacheWrite":1}]},
			{"steps":[{"input":20,"output":4,"reasoning":1}]}
		]},
		{},
		{"steps":[{"input":7,"output":3}]}
	]`)

	harness, _ := startPi(t, nil)
	waitReady(t, harness, "")

	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "retry", Mode: "followup"})
	if res := harness.WaitResult(t, "r1", 5*time.Second); !res.OKValue() {
		t.Fatalf("r1 send result = ok:%v err:%v", res.OKValue(), res.Error)
	}
	end1 := waitPiTurnEnd(t, harness, "r1")
	assertPiUsage(t, "retried turn", end1["usage"], 30, 6, 1, 1, 1)

	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "no usage", Mode: "followup"})
	if res := harness.WaitResult(t, "r2", 5*time.Second); !res.OKValue() {
		t.Fatalf("r2 send result = ok:%v err:%v", res.OKValue(), res.Error)
	}
	end2 := waitPiTurnEnd(t, harness, "r2")
	if usage, ok := end2["usage"]; ok {
		t.Fatalf("no-usage turn unexpectedly carried usage: %#v", usage)
	}

	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "after", Mode: "followup"})
	if res := harness.WaitResult(t, "r3", 5*time.Second); !res.OKValue() {
		t.Fatalf("r3 send result = ok:%v err:%v", res.OKValue(), res.Error)
	}
	end3 := waitPiTurnEnd(t, harness, "r3")
	assertPiUsage(t, "next turn", end3["usage"], 7, 3, 0, 0, 0)

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

type piSessionHint struct {
	SessionID   string `json:"sessionId"`
	SessionFile string `json:"sessionFile"`
}

func writeFakePiSession(t *testing.T, agentDir, sessionID string) string {
	t.Helper()
	path := filepath.Join(agentDir, "pi-agent", "sessions", sessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	header, err := json.Marshal(map[string]any{"type": "session", "id": sessionID})
	if err != nil {
		t.Fatalf("marshal session header: %v", err)
	}
	if err := os.WriteFile(path, append(header, '\n'), 0o600); err != nil {
		t.Fatalf("write session file: %v", err)
	}
	return path
}

func writePiSessionHint(t *testing.T, agentDir, sessionID, sessionFile string) string {
	t.Helper()
	path := filepath.Join(agentDir, piSessionHintFile)
	data, err := json.Marshal(piSessionHint{SessionID: sessionID, SessionFile: sessionFile})
	if err != nil {
		t.Fatalf("marshal hint: %v", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatalf("write hint: %v", err)
	}
	return path
}

func readPiSessionHint(t *testing.T, agentDir string) (piSessionHint, os.FileMode) {
	t.Helper()
	path := filepath.Join(agentDir, piSessionHintFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read session hint: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat session hint: %v", err)
	}
	var hint piSessionHint
	if err := json.Unmarshal(data, &hint); err != nil {
		t.Fatalf("decode session hint %q: %v", data, err)
	}
	return hint, info.Mode().Perm()
}

func stopPi(t *testing.T, harness *testutil.Harness) {
	t.Helper()
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestPiFreshStartGeneratesUniqueSessionAndClearsOldHint covers RT-17:
// without a Hub SessionID (first start and reset-session) the adapter must not
// fall back to the fixed agentId constant or a stale hint from the previous
// session. Two fresh starts in the same agent dir get different random ids,
// never pass --session, and replace the hint with the new session.
func TestPiFreshStartGeneratesUniqueSessionAndClearsOldHint(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	agentDir := t.TempDir()
	argsPath := filepath.Join(t.TempDir(), "pi-args.json")
	t.Setenv("FAKE_PI_DUMP_ARGS", argsPath)

	oldFile := writeFakePiSession(t, agentDir, "old-session")
	writePiSessionHint(t, agentDir, "old-session", oldFile)
	if err := os.WriteFile(filepath.Join(agentDir, piLegacyHintFile), []byte(oldFile+"\n"), 0o600); err != nil {
		t.Fatalf("write legacy hint: %v", err)
	}

	harness, _ := startPiIn(t, agentDir, nil)
	ready := waitReady(t, harness, "")
	args := waitPiArgs(t, argsPath)
	firstID := piArgValue(args, "--session-id")
	if firstID == "" || firstID == "ag-pi-test" || firstID == "old-session" {
		t.Fatalf("fresh session --session-id = %q, want a new random id (args=%v)", firstID, args)
	}
	if piHasArg(args, "--session") {
		t.Fatalf("fresh session must not resume with --session (args=%v)", args)
	}
	if ready.SessionID != firstID {
		t.Fatalf("ready.sessionId = %q, want launched session id %q", ready.SessionID, firstID)
	}
	if ready.Resumed {
		t.Fatalf("fresh session ready.resumed = true")
	}
	if _, err := os.Stat(filepath.Join(agentDir, piLegacyHintFile)); !os.IsNotExist(err) {
		t.Fatalf("legacy session hint still exists after fresh start (err=%v)", err)
	}
	hint, mode := readPiSessionHint(t, agentDir)
	if hint.SessionID != firstID || hint.SessionFile != filepath.Join(agentDir, "pi-agent", "sessions", firstID+".jsonl") {
		t.Fatalf("persisted hint = %+v, want session %q", hint, firstID)
	}
	if mode != 0o600 {
		t.Fatalf("session hint mode = %o, want 600", mode)
	}
	if info, err := os.Stat(hint.SessionFile); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("hint session file %s missing/not regular: %v", hint.SessionFile, err)
	}
	stopPi(t, harness)

	// reset-session: Hub passes an empty SessionID again in the same agent dir.
	if err := os.Remove(argsPath); err != nil {
		t.Fatalf("reset args dump: %v", err)
	}
	harness2, _ := startPiIn(t, agentDir, nil)
	ready2 := waitReady(t, harness2, "")
	args2 := waitPiArgs(t, argsPath)
	secondID := piArgValue(args2, "--session-id")
	if secondID == "" || secondID == "ag-pi-test" || secondID == firstID || secondID == "old-session" {
		t.Fatalf("reset session --session-id = %q, want a new id distinct from %q (args=%v)", secondID, firstID, args2)
	}
	if piHasArg(args2, "--session") {
		t.Fatalf("reset session must not resume the old session file (args=%v)", args2)
	}
	if ready2.SessionID != secondID || ready2.Resumed {
		t.Fatalf("reset ready = session:%q resumed:%v, want %q/false", ready2.SessionID, ready2.Resumed, secondID)
	}
	hint2, _ := readPiSessionHint(t, agentDir)
	if hint2.SessionID != secondID || hint2.SessionFile != filepath.Join(agentDir, "pi-agent", "sessions", secondID+".jsonl") {
		t.Fatalf("hint after reset = %+v, want session %q", hint2, secondID)
	}
	stopPi(t, harness2)
}

// TestPiHintResumesOnlyMatchingSession verifies a persisted hint resumes only
// when its recorded sessionId matches the Hub-requested SessionID.
func TestPiHintResumesOnlyMatchingSession(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")
	agentDir := t.TempDir()
	argsPath := filepath.Join(t.TempDir(), "pi-args.json")
	t.Setenv("FAKE_PI_DUMP_ARGS", argsPath)

	keepFile := writeFakePiSession(t, agentDir, "keep-session")
	writePiSessionHint(t, agentDir, "keep-session", keepFile)

	harness, _ := startPiIn(t, agentDir, func(cfg *pi.Config) { cfg.SessionID = "keep-session" })
	ready := waitReady(t, harness, "keep-session")
	if !ready.Resumed {
		t.Fatalf("matching hint ready.resumed = false, want true")
	}
	args := waitPiArgs(t, argsPath)
	if got := piArgValue(args, "--session"); got != keepFile {
		t.Fatalf("resume --session = %q, want %q (args=%v)", got, keepFile, args)
	}
	if piHasArg(args, "--session-id") {
		t.Fatalf("resume with matching hint must not pass --session-id (args=%v)", args)
	}
	hint, _ := readPiSessionHint(t, agentDir)
	if hint.SessionID != "keep-session" || hint.SessionFile != keepFile {
		t.Fatalf("hint after resume = %+v, want keep-session/%s", hint, keepFile)
	}
	stopPi(t, harness)
}

// TestPiStaleHintIsIgnoredAndCleaned verifies stale, legacy, missing-file and
// malformed hints are ignored (never used to resume an old session) and are
// replaced by the hint for the Hub-requested session.
func TestPiStaleHintIsIgnoredAndCleaned(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/pi/testdata/fakepi")
	testutil.InstallFakeCLI(t, fake, "pi")

	cases := []struct {
		name    string
		prepare func(t *testing.T, agentDir string)
	}{
		{
			name: "mismatched session id",
			prepare: func(t *testing.T, agentDir string) {
				oldFile := writeFakePiSession(t, agentDir, "old-session")
				writePiSessionHint(t, agentDir, "old-session", oldFile)
			},
		},
		{
			name: "legacy plain hint",
			prepare: func(t *testing.T, agentDir string) {
				oldFile := writeFakePiSession(t, agentDir, "old-session")
				if err := os.WriteFile(filepath.Join(agentDir, piLegacyHintFile), []byte(oldFile+"\n"), 0o600); err != nil {
					t.Fatalf("write legacy hint: %v", err)
				}
			},
		},
		{
			name: "missing session file",
			prepare: func(t *testing.T, agentDir string) {
				writePiSessionHint(t, agentDir, "new-session", filepath.Join(agentDir, "pi-agent", "sessions", "gone.jsonl"))
			},
		},
		{
			name: "malformed hint",
			prepare: func(t *testing.T, agentDir string) {
				if err := os.WriteFile(filepath.Join(agentDir, piSessionHintFile), []byte("not-json\n"), 0o600); err != nil {
					t.Fatalf("write malformed hint: %v", err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agentDir := t.TempDir()
			argsPath := filepath.Join(t.TempDir(), "pi-args.json")
			t.Setenv("FAKE_PI_DUMP_ARGS", argsPath)
			tc.prepare(t, agentDir)

			harness, _ := startPiIn(t, agentDir, func(cfg *pi.Config) { cfg.SessionID = "new-session" })
			ready := waitReady(t, harness, "new-session")
			if ready.SessionID != "new-session" {
				t.Fatalf("ready.sessionId = %q, want new-session (stale hint must not resume old session)", ready.SessionID)
			}
			args := waitPiArgs(t, argsPath)
			if got := piArgValue(args, "--session-id"); got != "new-session" {
				t.Fatalf("--session-id = %q, want new-session (args=%v)", got, args)
			}
			if piHasArg(args, "--session") {
				t.Fatalf("stale hint was used to resume with --session (args=%v)", args)
			}
			if _, err := os.Stat(filepath.Join(agentDir, piLegacyHintFile)); !os.IsNotExist(err) {
				t.Fatalf("legacy hint still exists after start (err=%v)", err)
			}
			hint, mode := readPiSessionHint(t, agentDir)
			wantFile := filepath.Join(agentDir, "pi-agent", "sessions", "new-session.jsonl")
			if hint.SessionID != "new-session" || hint.SessionFile != wantFile {
				t.Fatalf("hint after start = %+v, want new-session/%s", hint, wantFile)
			}
			if mode != 0o600 {
				t.Fatalf("hint mode = %o, want 600", mode)
			}
			stopPi(t, harness)
		})
	}
}
