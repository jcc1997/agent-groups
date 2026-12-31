package codex_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/protocol"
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
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-codex-test",
				Runtime:        "codex",
				Model:          "gpt-5.6-luna",
				Provider:       "custom",
				PermissionMode: "workspace-write",
			},
			Cwd: agentDir,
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
		Reason   string `json:"reason"`
		TimedOut *bool  `json:"timedOut"`
	}
	if err := jsonUnmarshal(interrupted.Data, &data); err != nil || data.Reason != "interrupted" {
		t.Fatalf("turn.end reason = %q (err=%v), want interrupted", data.Reason, err)
	}
	if data.TimedOut != nil && *data.TimedOut {
		t.Fatalf("user-cancelled turn.end carries the timeout marker: %s", interrupted.Data)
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

// TestCodexHomeIsolationIgnoresAmbientCODEXHOME guards the #57 regression: an
// ambient CODEX_HOME exported in the parent process (developer shell, another
// agent, CI) must not redirect the adapter's per-agent home or make it write
// into a shared host CODEX_HOME. An explicit Config.CodexHome still wins.
func TestCodexHomeIsolationIgnoresAmbientCODEXHOME(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")

	const mcpURL = "http://127.0.0.1:9099/mcp"
	cases := []struct {
		name     string
		explicit bool
	}{
		{name: "ambient CODEX_HOME ignored when agent dir is known"},
		{name: "explicit Config.CodexHome still wins"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agentDir := t.TempDir()
			ambient := t.TempDir()
			t.Setenv("CODEX_HOME", ambient)

			explicitHome := filepath.Join(t.TempDir(), "explicit-codex-home")
			wantHome := filepath.Join(agentDir, "codex-home")
			cfg := codex.Config{
				Config: adapterproto.Config{
					AgentSpec: protocol.AgentSpec{
						AgentID:        "ag-codex-home",
						Runtime:        "codex",
						Model:          "gpt-5.6-luna",
						Provider:       "custom",
						PermissionMode: "workspace-write",
					},
					Cwd: agentDir,
					MCP: adapterproto.MCP{URL: mcpURL, TokenEnv: "AG_AGENT_TOKEN"},
					Env: map[string]string{"AG_AGENT_DIR": agentDir},
				},
			}
			if tc.explicit {
				cfg.CodexHome = explicitHome
				wantHome = explicitHome
			}

			adapter, err := codex.New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			harness := testutil.StartAdapter(t, adapter.Run)
			waitReady(t, harness, "thread-1")

			cfgPath := filepath.Join(wantHome, "config.toml")
			info, err := os.Stat(cfgPath)
			if err != nil {
				t.Fatalf("config.toml not written to per-agent home %s: %v", wantHome, err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %v, want 0600", cfgPath, info.Mode().Perm())
			}
			data, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatalf("read %s: %v", cfgPath, err)
			}
			if !strings.Contains(string(data), fmt.Sprintf("url = %q", mcpURL)) ||
				!strings.Contains(string(data), `bearer_token_env_var = "AG_AGENT_TOKEN"`) {
				t.Fatalf("%s missing managed platform MCP entry:\n%s", cfgPath, data)
			}
			// The ambient CODEX_HOME must stay untouched (no host config pollution).
			for _, name := range []string{"config.toml", "auth.json"} {
				if _, err := os.Stat(filepath.Join(ambient, name)); !os.IsNotExist(err) {
					t.Fatalf("ambient CODEX_HOME %s was written (%s stat err=%v); per-agent isolation leaked", ambient, name, err)
				}
			}

			harness.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := harness.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}
		})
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
// in Config.normalize: explicit workspace-write maps to workspace-write,
// read-only/readonly/plan map to read-only, and empty/default/full-access
// aliases/unknown modes default to danger-full-access. An explicit
// Config.Sandbox always wins over PermissionMode. Assertions use the
// thread/start params recorded by fakecodex (the actual wire payload).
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
		{name: "default", permissionMode: "default", wantSandbox: "danger-full-access"},
		{name: "empty permission mode", permissionMode: "", wantSandbox: "danger-full-access"},
		{name: "unknown fallback", permissionMode: "unknown-mode", wantSandbox: "danger-full-access"},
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
			AgentSpec: protocol.AgentSpec{
				AgentID: "ag-missing",
				Runtime: "codex",
				Model:   "gpt-5.6-luna",
			},
			Cwd: agentDir,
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
// returns the retryable flags of every TURN_TIMEOUT error event seen in it plus
// the decoded turn.end payload.
func waitCodexTimeoutTurn(t *testing.T, harness *testutil.Harness, timeout time.Duration) ([]bool, map[string]any) {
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
			var end map[string]any
			if err := json.Unmarshal(frame.Data, &end); err != nil {
				t.Fatalf("decode turn.end: %v (%s)", err, frame.Data)
			}
			return retryables, end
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
		got, end := waitCodexTimeoutTurn(t, harness, 5*time.Second)
		if len(got) != 1 || !got[0] {
			t.Fatalf("turn %s TURN_TIMEOUT retryable flags = %v, want exactly one retryable TURN_TIMEOUT", reqID, got)
		}
		// Codex answers the adapter's timeout interrupt with status=interrupted.
		// The turn.end must carry the structured timeout marker so the supervisor
		// keeps counting consecutive timeout turns instead of resetting on the
		// literal "interrupted" reason.
		if reason, _ := end["reason"].(string); reason != "interrupted" {
			t.Fatalf("turn %s timeout turn.end reason = %q, want interrupted (%v)", reqID, reason, end)
		}
		if timedOut, _ := end["timedOut"].(bool); !timedOut {
			t.Fatalf("turn %s timeout turn.end missing timedOut=true marker: %v", reqID, end)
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

// codexTurnEndUsage returns the turn.end usage object from frames (nil/false
// when the event carried no usage field).
func codexTurnEndUsage(t *testing.T, frames []*adapterproto.Frame) (map[string]any, bool) {
	t.Helper()
	var end *adapterproto.Frame
	for _, frame := range frames {
		if frame.Type == "event" && frame.Event == "turn.end" {
			end = frame
		}
	}
	if end == nil {
		t.Fatalf("no turn.end frame: %v", describeCodexFrames(frames))
	}
	var data struct {
		Reason string         `json:"reason"`
		Usage  map[string]any `json:"usage"`
	}
	if err := json.Unmarshal(end.Data, &data); err != nil {
		t.Fatalf("decode turn.end: %v (%s)", err, end.Data)
	}
	if data.Usage == nil {
		return nil, false
	}
	return data.Usage, true
}

func assertCodexTurnUsage(t *testing.T, label string, usage map[string]any, input, output, reasoning, cacheRead, cacheWrite float64) {
	t.Helper()
	if usage == nil {
		t.Fatalf("%s: turn.end carried no usage", label)
	}
	num := func(v any) float64 {
		f, _ := v.(float64)
		return f
	}
	cache, _ := usage["cache"].(map[string]any)
	got := map[string]float64{
		"input":       num(usage["input"]),
		"output":      num(usage["output"]),
		"reasoning":   num(usage["reasoning"]),
		"cache.read":  num(cache["read"]),
		"cache.write": num(cache["write"]),
	}
	want := map[string]float64{
		"input": input, "output": output, "reasoning": reasoning,
		"cache.read": cacheRead, "cache.write": cacheWrite,
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s: usage[%s] = %v, want %v (full=%#v)", label, k, got[k], v, usage)
		}
	}
	for k := range usage {
		switch k {
		case "input", "output", "reasoning", "cache":
		default:
			t.Fatalf("%s: unexpected usage key %q: %#v", label, k, usage)
		}
	}
	for k := range cache {
		if k != "read" && k != "write" {
			t.Fatalf("%s: unexpected cache key %q: %#v", label, k, cache)
		}
	}
}

// TestCodexTurnUsageMapsTokenUsageNotification pins RT-03 for Codex: app-server
// `thread/tokenUsage/updated` carries tokenUsage.total as thread-cumulative
// TokenUsageBreakdown counters. The adapter maps them to the shared shape
// (input exclusive of cache.read; Codex has no cache-write counter) and puts
// the turn delta on turn.end.
func TestCodexTurnUsageMapsTokenUsageNotification(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_TOKEN_USAGE_TURNS", `[
		{"inputTokens":100,"cachedInputTokens":20,"outputTokens":30,"reasoningOutputTokens":5}
	]`)

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "usage-1", Text: "count tokens", Mode: "followup"})
	if res := harness.WaitResult(t, "usage-1", 5*time.Second); !res.OKValue() {
		t.Fatalf("send_result = %+v", res)
	}
	usage, ok := codexTurnEndUsage(t, collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second))
	if !ok {
		t.Fatalf("turn.end carried no usage")
	}
	// inputTokens 100 includes cachedInputTokens 20 -> input 80, cache.read 20.
	assertCodexTurnUsage(t, "turn1", usage, 80, 30, 5, 20, 0)

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestCodexUsageAbsentOmitsTurnEndUsage verifies a turn with no token usage
// notification emits no usage field instead of fabricated zeros.
func TestCodexUsageAbsentOmitsTurnEndUsage(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "nousage-1", Text: "no usage", Mode: "followup"})
	if res := harness.WaitResult(t, "nousage-1", 5*time.Second); !res.OKValue() {
		t.Fatalf("send_result = %+v", res)
	}
	if _, ok := codexTurnEndUsage(t, collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second)); ok {
		t.Fatalf("turn.end unexpectedly carried usage")
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestCodexUsageDeltaAcrossTurnsAndDuplicateNotification pins delta semantics:
// each turn reports only its increment over the previous thread-cumulative
// total, and a duplicated notification with the same total adds nothing.
func TestCodexUsageDeltaAcrossTurnsAndDuplicateNotification(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_TOKEN_USAGE_TURNS", `[
		{"inputTokens":100,"cachedInputTokens":20,"outputTokens":30,"reasoningOutputTokens":5},
		{"inputTokens":250,"cachedInputTokens":70,"outputTokens":80,"reasoningOutputTokens":12}
	]`)
	t.Setenv("FAKE_CODEX_USAGE_DUPLICATE", "1")

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	for _, tc := range []struct {
		requestID string
		label     string
		input     float64
		output    float64
		reasoning float64
		read      float64
	}{
		{requestID: "turn-1", label: "turn1", input: 80, output: 30, reasoning: 5, read: 20},
		{requestID: "turn-2", label: "turn2", input: 100, output: 50, reasoning: 7, read: 50},
	} {
		harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: tc.requestID, Text: tc.requestID, Mode: "followup"})
		if res := harness.WaitResult(t, tc.requestID, 5*time.Second); !res.OKValue() {
			t.Fatalf("%s send_result = %+v", tc.requestID, res)
		}
		usage, ok := codexTurnEndUsage(t, collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second))
		if !ok {
			t.Fatalf("%s: turn.end carried no usage", tc.label)
		}
		assertCodexTurnUsage(t, tc.label, usage, tc.input, tc.output, tc.reasoning, tc.read, 0)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestCodexUsageRollbackUsesCurrentValue verifies a cumulative total that goes
// backwards is treated as the current value for that turn (no negative delta).
func TestCodexUsageRollbackUsesCurrentValue(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	t.Setenv("FAKE_CODEX_TOKEN_USAGE_TURNS", `[
		{"inputTokens":100,"cachedInputTokens":10,"outputTokens":20,"reasoningOutputTokens":2},
		{"inputTokens":40,"cachedInputTokens":5,"outputTokens":3,"reasoningOutputTokens":1}
	]`)

	harness, _ := startCodex(t, nil)
	waitReady(t, harness, "thread-1")
	for _, tc := range []struct {
		requestID string
		label     string
		input     float64
		output    float64
		reasoning float64
		read      float64
	}{
		{requestID: "rb-1", label: "turn1", input: 90, output: 20, reasoning: 2, read: 10},
		{requestID: "rb-2", label: "turn2", input: 35, output: 3, reasoning: 1, read: 5},
	} {
		harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: tc.requestID, Text: tc.requestID, Mode: "followup"})
		if res := harness.WaitResult(t, tc.requestID, 5*time.Second); !res.OKValue() {
			t.Fatalf("%s send_result = %+v", tc.requestID, res)
		}
		usage, ok := codexTurnEndUsage(t, collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second))
		if !ok {
			t.Fatalf("%s: turn.end carried no usage", tc.label)
		}
		assertCodexTurnUsage(t, tc.label, usage, tc.input, tc.output, tc.reasoning, tc.read, 0)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestCodexUsageResumesFromPersistedBaseline proves a resumed thread after an
// adapter restart reports only the new per-turn delta against the persisted
// thread baseline, then updates (0600) that baseline.
func TestCodexUsageResumesFromPersistedBaseline(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	t.Setenv("FAKE_CODEX_TOKEN_USAGE_TURNS", `[
		{"inputTokens":80,"cachedInputTokens":10,"outputTokens":20,"reasoningOutputTokens":4}
	]`)
	statePath := filepath.Join(agentDir, "codex-usage.json")
	// Previous adapter run ended thread-1 at cumulative input 30, output 10,
	// reasoning 2, cacheRead 5 (raw inputTokens 35 includes cached 5).
	if err := os.WriteFile(statePath, []byte(`{"threadId":"thread-1","input":30,"output":10,"reasoning":2,"cacheRead":5,"cacheWrite":0}`), 0o600); err != nil {
		t.Fatalf("write usage baseline: %v", err)
	}
	adapter, err := codex.New(codex.Config{
		Config: adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-codex-usage",
				Runtime:        "codex",
				Model:          "gpt-5.6-luna",
				Provider:       "custom",
				SessionID:      "thread-1",
				PermissionMode: "workspace-write",
			},
			Cwd: agentDir,
			Env: map[string]string{"AG_AGENT_DIR": agentDir},
		},
		CodexHome: filepath.Join(agentDir, "codex-home"),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	waitReady(t, harness, "thread-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "resume-1", Text: "resume counting", Mode: "followup"})
	if res := harness.WaitResult(t, "resume-1", 5*time.Second); !res.OKValue() {
		t.Fatalf("send_result = %+v", res)
	}
	usage, ok := codexTurnEndUsage(t, collectCodexFramesUntilTurnEnd(t, harness, 5*time.Second))
	if !ok {
		t.Fatalf("resumed turn end carried no usage")
	}
	// Current cumulative mapped counters: input 80-10=70, output 20,
	// reasoning 4, cacheRead 10. Delta vs persisted baseline: 40/10/2/5.
	assertCodexTurnUsage(t, "resumed turn", usage, 40, 10, 2, 5, 0)

	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read updated baseline: %v", err)
	}
	var persisted struct {
		ThreadID   string  `json:"threadId"`
		Input      float64 `json:"input"`
		Output     float64 `json:"output"`
		Reasoning  float64 `json:"reasoning"`
		CacheRead  float64 `json:"cacheRead"`
		CacheWrite float64 `json:"cacheWrite"`
	}
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("decode updated baseline: %v (%s)", err, raw)
	}
	if persisted.ThreadID != "thread-1" || persisted.Input != 70 || persisted.Output != 20 ||
		persisted.Reasoning != 4 || persisted.CacheRead != 10 || persisted.CacheWrite != 0 {
		t.Fatalf("persisted baseline = %+v, want thread-1 70/20/4/10/0", persisted)
	}
	if info, err := os.Stat(statePath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("usage baseline mode = %v err=%v, want 0600", info, err)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}
