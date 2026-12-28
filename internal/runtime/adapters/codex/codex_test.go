package codex_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/codex"
	"agent-groups/internal/runtime/adapters/testutil"
)

func startCodex(t *testing.T, mutate func(*codex.Config)) (*testutil.Harness, string) {
	t.Helper()
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	cfg := codex.Config{
		Config: adapterproto.Config{
			AgentID:        "ag-codex-test",
			Runtime:        "codex",
			Model:          "gpt-5.6-luna",
			Provider:       "custom",
			Cwd:            agentDir,
			PermissionMode: "workspace-write",
		},
		CodexHome: filepath.Join(agentDir, "codex-home"),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	adapter, err := codex.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	return harness, agentDir
}

func waitReady(t *testing.T, harness *testutil.Harness, wantSession string) *adapterproto.Frame {
	t.Helper()
	ready := harness.WaitFrame(t, 10*time.Second, func(frame *adapterproto.Frame) bool { return frame.Type == "ready" })
	if ready.Protocol != adapterproto.Protocol {
		t.Fatalf("ready.protocol = %d, want %d", ready.Protocol, adapterproto.Protocol)
	}
	if ready.Runtime != "codex" {
		t.Fatalf("ready.runtime = %q, want codex", ready.Runtime)
	}
	if wantSession != "" && ready.SessionID != wantSession {
		t.Fatalf("ready.sessionId = %q, want %q", ready.SessionID, wantSession)
	}
	return ready
}

func TestCodexFollowupSteerCancelStop(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	recordPath := filepath.Join(t.TempDir(), "codex-records")
	t.Setenv("FAKE_CODEX_RECORD", recordPath)
	t.Setenv("FAKE_CODEX_HOLD_MS", "800")

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")

	// followup turn
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hello", Mode: "followup"})
	result := harness.WaitResult(t, "r1", 5*time.Second)
	if !result.OKValue() || result.Mode() != "followup" {
		t.Fatalf("followup result = ok:%v applied:%q", result.OKValue(), result.Mode())
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.start"
	})

	// mid-turn steer: accepted with appliedMode=steer, no separate turn.end
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "change direction", Mode: "steer"})
	steerResult := harness.WaitResult(t, "r2", 5*time.Second)
	if !steerResult.OKValue() || steerResult.Mode() != "steer" {
		t.Fatalf("steer result = ok:%v applied:%q err:%v", steerResult.OKValue(), steerResult.Mode(), steerResult.Error)
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})

	// cancel interrupts the next active turn
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "long task", Mode: "followup"})
	if res := harness.WaitResult(t, "r3", 5*time.Second); !res.OKValue() {
		t.Fatalf("r3 result not ok: %v", res.Error)
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.start"
	})
	harness.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "r4"})
	cancelResult := harness.WaitResult(t, "r4", 5*time.Second)
	if cancelResult.Type != "cancel_result" || !cancelResult.OKValue() {
		t.Fatalf("cancel result = %v ok:%v", cancelResult.Type, cancelResult.OKValue())
	}
	if cancelResult.Cancelled == nil || !*cancelResult.Cancelled {
		t.Fatalf("cancel_result.cancelled = %v, want true", cancelResult.Cancelled)
	}
	interrupted := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})
	var data struct {
		Reason string `json:"reason"`
	}
	if err := jsonUnmarshal(interrupted.Data, &data); err != nil || data.Reason != "interrupted" {
		t.Fatalf("turn.end reason = %q (err=%v), want interrupted", data.Reason, err)
	}

	// steer with no active turn must be rejected, never silently degraded
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r5", Text: "steer idle", Mode: "steer"})
	rejected := harness.WaitResult(t, "r5", 5*time.Second)
	if rejected.OKValue() {
		t.Fatalf("idle steer should be rejected, got ok=true")
	}
	if rejected.Error == nil || rejected.Error.Code != "UNSUPPORTED_MODE" {
		t.Fatalf("idle steer error = %v, want UNSUPPORTED_MODE", rejected.Error)
	}

	records, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read fake codex records: %v", err)
	}
	if !strings.Contains(string(records), "turn:turn-1") || !strings.Contains(string(records), "steer:change direction") {
		t.Fatalf("fake codex did not observe turn/steer traffic:\n%s", records)
	}

	// graceful stop via the adapter contract
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

type recordedCodexCall struct {
	Method string `json:"method"`
	Params struct {
		Sandbox string `json:"sandbox"`
	} `json:"params"`
}

// recordedThreadSandbox extracts the sandbox from the last thread/start params
// line recorded by fakecodex.
func recordedThreadSandbox(t *testing.T, raw []byte) string {
	t.Helper()
	found := false
	sandbox := ""
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var call recordedCodexCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatalf("decode codex record %q: %v", line, err)
		}
		if call.Method == "thread/start" {
			found = true
			sandbox = call.Params.Sandbox
		}
	}
	if !found {
		t.Fatalf("no thread/start params recorded:\n%s", raw)
	}
	return sandbox
}

// TestCodexSandboxMapping covers the PermissionMode -> thread sandbox mapping
// in Config.normalize: full-access modes map to danger-full-access,
// read-only/readonly/plan map to read-only, and workspace-write/default/empty
// (and unknown modes) fall back to workspace-write. An explicit Config.Sandbox
// always wins over PermissionMode. Assertions use the thread/start params
// recorded by fakecodex (the actual wire payload).
func TestCodexSandboxMapping(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")

	cases := []struct {
		name            string
		permissionMode  string
		explicitSandbox string
		wantSandbox     string
	}{
		{name: "danger-full-access", permissionMode: "danger-full-access", wantSandbox: "danger-full-access"},
		{name: "bypassPermissions alias", permissionMode: "bypasspermissions", wantSandbox: "danger-full-access"},
		{name: "full alias", permissionMode: "full", wantSandbox: "danger-full-access"},
		{name: "read-only", permissionMode: "read-only", wantSandbox: "read-only"},
		{name: "readonly alias", permissionMode: "readonly", wantSandbox: "read-only"},
		{name: "plan alias", permissionMode: "plan", wantSandbox: "read-only"},
		{name: "workspace-write", permissionMode: "workspace-write", wantSandbox: "workspace-write"},
		{name: "default", permissionMode: "default", wantSandbox: "workspace-write"},
		{name: "empty permission mode", permissionMode: "", wantSandbox: "workspace-write"},
		{name: "unknown fallback", permissionMode: "unknown-mode", wantSandbox: "workspace-write"},
		{
			name: "explicit sandbox restricts full access", permissionMode: "danger-full-access",
			explicitSandbox: "read-only", wantSandbox: "read-only",
		},
		{
			name: "explicit sandbox elevates read-only", permissionMode: "read-only",
			explicitSandbox: "danger-full-access", wantSandbox: "danger-full-access",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recordPath := filepath.Join(t.TempDir(), "codex-records")
			t.Setenv("FAKE_CODEX_RECORD_PARAMS", recordPath)
			harness, _ := startCodex(t, func(cfg *codex.Config) {
				cfg.PermissionMode = tc.permissionMode
				cfg.Sandbox = tc.explicitSandbox
			})
			waitReady(t, harness, "thread-1")
			records, err := os.ReadFile(recordPath)
			if err != nil {
				t.Fatalf("read fake codex records: %v", err)
			}
			got := recordedThreadSandbox(t, records)
			harness.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := harness.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}
			if got != tc.wantSandbox {
				t.Fatalf("permissionMode=%q explicitSandbox=%q: thread/start sandbox = %q, want %q\nrecords:\n%s",
					tc.permissionMode, tc.explicitSandbox, got, tc.wantSandbox, records)
			}
		})
	}
}

func TestCodexResumeThread(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	harness, _ := startCodex(t, func(cfg *codex.Config) {
		cfg.SessionID = "thread-existing"
	})
	waitReady(t, harness, "thread-existing")
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestCodexResumeFailureFallsBackToNewThread(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_RESUME_FAIL", "1")
	harness, _ := startCodex(t, func(cfg *codex.Config) {
		cfg.SessionID = "thread-gone"
	})
	ready := waitReady(t, harness, "")
	if ready.SessionID != "thread-1" {
		t.Fatalf("fallback ready.sessionId = %q, want thread-1", ready.SessionID)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestCodexMissingBinaryIsRUNTIMENotFound(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	cfg := codex.Config{
		Config: adapterproto.Config{
			AgentID: "ag-missing",
			Runtime: "codex",
			Model:   "gpt-5.6-luna",
			Cwd:     agentDir,
		},
		CodexBin: filepath.Join(agentDir, "definitely-not-a-codex-binary"),
	}
	adapter, err := codex.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	fatal := harness.WaitFrame(t, 10*time.Second, func(frame *adapterproto.Frame) bool { return frame.Type == "fatal" })
	if fatal.Error == nil || fatal.Error.Code != "RUNTIME_NOT_FOUND" {
		t.Fatalf("fatal error = %v, want RUNTIME_NOT_FOUND", fatal.Error)
	}
	if exitErr := harness.WaitExit(t, 10*time.Second); exitErr == nil {
		t.Fatalf("adapter should exit non-zero on fatal")
	}
}

func jsonUnmarshal(raw []byte, target any) error { return json.Unmarshal(raw, target) }

func TestCodexSandboxFollowsPermissionMode(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	recordPath := filepath.Join(t.TempDir(), "codex-records")
	t.Setenv("FAKE_CODEX_RECORD_PARAMS", recordPath)
	harness, _ := startCodex(t, func(cfg *codex.Config) {
		cfg.PermissionMode = "danger-full-access"
	})
	waitReady(t, harness, "thread-1")
	records, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read fake codex records: %v", err)
	}
	if !strings.Contains(string(records), `"sandbox":"danger-full-access"`) {
		t.Fatalf("thread/start sandbox does not follow permission mode:\n%s", records)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// waitCodexTimeoutTurn consumes frames until the current turn's turn.end and
// returns the retryable flags of every TURN_TIMEOUT error event seen in it.
func waitCodexTimeoutTurn(t *testing.T, harness *testutil.Harness, timeout time.Duration) []bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var retryables []bool
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for turn.end; TURN_TIMEOUT events so far: %v", retryables)
		}
		frame := harness.WaitFrame(t, remaining, func(frame *adapterproto.Frame) bool {
			if frame.Type != "event" {
				return false
			}
			if frame.Event == "turn.end" {
				return true
			}
			if frame.Event != "error" {
				return false
			}
			var probe struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(frame.Data, &probe)
			return probe.Code == "TURN_TIMEOUT"
		})
		if frame.Event == "turn.end" {
			return retryables
		}
		var data struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable *bool  `json:"retryable"`
		}
		if err := json.Unmarshal(frame.Data, &data); err != nil {
			t.Fatalf("decode TURN_TIMEOUT error: %v", err)
		}
		if data.Message == "" {
			t.Fatalf("TURN_TIMEOUT error lost its message: %+v", data)
		}
		retryables = append(retryables, data.Retryable != nil && *data.Retryable)
	}
}

// TestCodexTurnTimeoutEmitsOncePerTurn verifies that the two timerTurnLimit
// schedules per turn (turn/start response and turn/started notification)
// collapse to one retryable TURN_TIMEOUT error event, and a later new turn can
// still time out once.
func TestCodexTurnTimeoutEmitsOncePerTurn(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_HOLD_MS", "5000")
	oldMin := codex.SetMinTurnLimitForTest(50 * time.Millisecond)
	t.Cleanup(func() { codex.SetMinTurnLimitForTest(oldMin) })

	harness, _ := startCodex(t, func(cfg *codex.Config) {
		cfg.TurnTimeoutMs = 150
	})
	waitReady(t, harness, "thread-1")

	for _, reqID := range []string{"timeout-1", "timeout-2"} {
		harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: reqID, Text: "hold past timeout", Mode: "followup"})
		got := waitCodexTimeoutTurn(t, harness, 5*time.Second)
		if len(got) != 1 || !got[0] {
			t.Fatalf("turn %s TURN_TIMEOUT retryable flags = %v, want exactly one retryable TURN_TIMEOUT", reqID, got)
		}
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// collectCodexFramesUntilTurnEnd reads adapter frames in order until the
// current turn's turn.end event, returning every frame seen (including
// send_result and earlier progress events).
func collectCodexFramesUntilTurnEnd(t *testing.T, harness *testutil.Harness, timeout time.Duration) []*adapterproto.Frame {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var frames []*adapterproto.Frame
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for turn.end; frames: %v", describeCodexFrames(frames))
		}
		frame := harness.WaitFrame(t, remaining, func(*adapterproto.Frame) bool { return true })
		frames = append(frames, frame)
		if frame.Type == "event" && frame.Event == "turn.end" {
			return frames
		}
	}
}

func describeCodexFrames(frames []*adapterproto.Frame) []string {
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		if frame.Type == "event" {
			out = append(out, "event:"+frame.Event+" "+string(frame.Data))
			continue
		}
		out = append(out, frame.Type+"(req="+frame.RequestID+")")
	}
	return out
}

// TestCodexWillRetryErrorIsNonTerminalProgress pins RT-04: Codex app-server
// emits an `error` notification with willRetry:true before retrying a
// transient stream failure itself. The adapter must not turn that into a
// terminal `error` event (the supervisor would drive the Hub agent into
// terminal `error`, where the later turn.completed idle transition is
// rejected); it keeps the diagnostic as non-terminal retry progress, and the
// retried turn still completes normally.
func TestCodexWillRetryErrorIsNonTerminalProgress(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_ERROR_WILLRETRY", "1")

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "retry-1", Text: "retry me", Mode: "followup"})
	frames := collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second)

	var sendOK bool
	var retryProgress *adapterproto.Frame
	for _, frame := range frames {
		if frame.Type == "send_result" && frame.RequestID == "retry-1" {
			sendOK = frame.OKValue()
		}
		if frame.Type != "event" {
			continue
		}
		if frame.Event == "error" {
			t.Fatalf("willRetry:true Codex error emitted a terminal error event: %s", frame.Data)
		}
		if frame.Event != "status" {
			continue
		}
		var data struct {
			Phase string `json:"phase"`
		}
		_ = json.Unmarshal(frame.Data, &data)
		if data.Phase == "agent_retry" {
			retryProgress = frame
		}
	}
	if !sendOK {
		t.Fatalf("send_result retry-1 not ok; frames: %v", describeCodexFrames(frames))
	}
	if retryProgress == nil {
		t.Fatalf("willRetry:true error lost its diagnostic progress event; frames: %v", describeCodexFrames(frames))
	}
	var progress struct {
		Phase     string `json:"phase"`
		Code      string `json:"code"`
		Message   string `json:"message"`
		WillRetry *bool  `json:"willRetry"`
		ThreadID  string `json:"threadId"`
		TurnID    string `json:"turnId"`
	}
	if err := json.Unmarshal(retryProgress.Data, &progress); err != nil {
		t.Fatalf("decode agent_retry progress: %v", err)
	}
	if progress.Code != "streamDisconnected" || !strings.Contains(progress.Message, "transient stream error") ||
		progress.WillRetry == nil || !*progress.WillRetry {
		t.Fatalf("agent_retry progress lost diagnostic fields: %+v", progress)
	}
	if progress.ThreadID != "thread-1" || progress.TurnID != "turn-1" {
		t.Fatalf("agent_retry progress thread/turn = %q/%q, want thread-1/turn-1", progress.ThreadID, progress.TurnID)
	}
	last := frames[len(frames)-1]
	var end struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(last.Data, &end); err != nil || end.Reason != "completed" {
		t.Fatalf("turn.end reason = %q (err=%v), want completed after retry", end.Reason, err)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestCodexTerminalErrorEmitsTerminalErrorEvent pins the other half of RT-04:
// Codex app-server `error` notifications with willRetry:false remain terminal
// error events with the diagnostic code/message (no retryable=true).
func TestCodexTerminalErrorEmitsTerminalErrorEvent(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_ERROR_WILLRETRY", "0")

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "terminal-1", Text: "fail me", Mode: "followup"})
	frames := collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second)

	var errFrame *adapterproto.Frame
	for _, frame := range frames {
		if frame.Type == "event" && frame.Event == "error" {
			errFrame = frame
		}
	}
	if errFrame == nil {
		t.Fatalf("willRetry:false Codex error produced no terminal error event; frames: %v", describeCodexFrames(frames))
	}
	var data struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		WillRetry *bool  `json:"willRetry"`
		Retryable *bool  `json:"retryable"`
	}
	if err := json.Unmarshal(errFrame.Data, &data); err != nil {
		t.Fatalf("decode terminal error: %v", err)
	}
	if data.Code != "streamDisconnected" || !strings.Contains(data.Message, "transient stream error") {
		t.Fatalf("terminal error lost diagnostic fields: %+v", data)
	}
	if data.WillRetry == nil || *data.WillRetry {
		t.Fatalf("terminal error willRetry = %v, want false", data.WillRetry)
	}
	if data.Retryable != nil && *data.Retryable {
		t.Fatalf("terminal error must not be retryable: %+v", data)
	}
	last := frames[len(frames)-1]
	var end struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(last.Data, &end); err != nil || end.Reason != "failed" {
		t.Fatalf("turn.end reason = %q (err=%v), want failed", end.Reason, err)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}
