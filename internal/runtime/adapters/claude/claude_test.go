package claude_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/claude"
	"agent-groups/internal/runtime/adapters/testutil"
)

func startClaude(t *testing.T, mutate func(*claude.Config)) (*testutil.Harness, string) {
	t.Helper()
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	cfg := claude.Config{
		Config: adapterproto.Config{
			AgentID:        "ag-claude-test",
			Runtime:        "claude",
			Model:          "haiku",
			Cwd:            agentDir,
			SessionID:      "sess-claude-1",
			PermissionMode: "workspace-write",
		},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	adapter, err := claude.New(cfg)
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
	if ready.Runtime != "claude" {
		t.Fatalf("ready.runtime = %q, want claude", ready.Runtime)
	}
	if wantSession != "" && ready.SessionID != wantSession {
		t.Fatalf("ready.sessionId = %q, want %q", ready.SessionID, wantSession)
	}
	return ready
}

// waitFile polls until a fixture has written its sidecar file. "ready" only
// means the adapter spawned the CLI; a loaded machine may take longer for the
// child process to execute its own startup code and write its dump.
func waitFile(t *testing.T, path string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("read %s: %v", path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func decodeData(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode event data: %v (%s)", err, raw)
	}
}

func TestClaudeFollowupSteerCancelRespawnStop(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	recordPath := filepath.Join(t.TempDir(), "claude-records")
	t.Setenv("FAKE_CLAUDE_RECORD", recordPath)
	t.Setenv("FAKE_CLAUDE_TURN_MS", "900")

	harness, _ := startClaude(t, nil)
	waitReady(t, harness, "sess-claude-1")

	// followup turn with a mid-turn steer injected into the same turn
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "first", Mode: "followup"})
	if res := harness.WaitResult(t, "r1", 5*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("followup result = ok:%v applied:%q err:%v", res.OKValue(), res.Mode(), res.Error)
	}
	harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.start"
	})
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "steer-mid", Mode: "steer"})
	steerResult := harness.WaitResult(t, "r2", 5*time.Second)
	if !steerResult.OKValue() || steerResult.Mode() != "steer" {
		t.Fatalf("steer result = ok:%v applied:%q err:%v", steerResult.OKValue(), steerResult.Mode(), steerResult.Error)
	}
	turnEnd := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})
	var endData struct {
		Reason string `json:"reason"`
		Steers int    `json:"steers"`
	}
	decodeData(t, turnEnd.Data, &endData)
	if endData.Reason != "completed" {
		t.Fatalf("turn.end reason = %q, want completed", endData.Reason)
	}
	if endData.Steers != 1 {
		t.Fatalf("turn.end steers = %d, want 1", endData.Steers)
	}

	// cancel kills the CLI and reports a cancelled turn
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "long", Mode: "followup"})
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
	cancelledTurn := harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})
	decodeData(t, cancelledTurn.Data, &endData)
	if endData.Reason != "cancelled" {
		t.Fatalf("cancelled turn reason = %q, want cancelled", endData.Reason)
	}

	// the adapter must lazily respawn the CLI (with --resume) on the next send
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r5", Text: "after cancel", Mode: "followup"})
	if res := harness.WaitResult(t, "r5", 10*time.Second); !res.OKValue() {
		t.Fatalf("post-cancel send result not ok: %v", res.Error)
	}
	harness.WaitFrame(t, 10*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "event" && frame.Event == "turn.end"
	})

	records, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read fake claude records: %v", err)
	}
	if !strings.Contains(string(records), "user:first") || !strings.Contains(string(records), "user:steer-mid") {
		t.Fatalf("fake claude did not observe both messages:\n%s", records)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestClaudeIdleSteerDegradesExplicitly(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	harness, _ := startClaude(t, nil)
	waitReady(t, harness, "sess-claude-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "s1", Text: "idle steer", Mode: "steer"})
	result := harness.WaitResult(t, "s1", 5*time.Second)
	if !result.OKValue() {
		t.Fatalf("idle steer result not ok: %v", result.Error)
	}
	if result.Mode() != "followup" {
		t.Fatalf("idle steer appliedMode = %q, want followup", result.Mode())
	}
	if result.Degraded == nil || !*result.Degraded {
		t.Fatalf("idle steer degraded = %v, want true (explicit degradation)", result.Degraded)
	}
	if result.DegradeReason != "agent-idle" {
		t.Fatalf("idle steer degradeReason = %q, want agent-idle", result.DegradeReason)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// A session id from the hub can point at a conversation Claude no longer has
// (e.g. a session created with --session-id that never ran a turn). The adapter
// must start it fresh instead of dying with RESUME_FAILED and entering the
// supervisor retry loop (the Funny Sam bug).
func TestClaudeMissingTranscriptStartsFresh(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	t.Setenv("FAKE_CLAUDE_RESUME_FAIL", "1")
	t.Setenv("HOME", t.TempDir())
	harness, _ := startClaude(t, func(cfg *claude.Config) {
		cfg.SessionID = "sess-gone"
	})
	ready := waitReady(t, harness, "sess-gone")
	if ready.Resumed {
		t.Fatalf("ready.resumed = true, want false (fresh session)")
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// When a transcript exists but Claude still says the conversation is gone
// (deleted/corrupt/cwd changed), the adapter retries once with a fresh session
// under the same id instead of reporting RESUME_FAILED.
func TestClaudeResumeFailureFallsBackToFreshSession(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	t.Setenv("FAKE_CLAUDE_RESUME_FAIL", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	resolved, err := filepath.EvalSymlinks(agentDir)
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	var slug strings.Builder
	for _, r := range resolved {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			slug.WriteRune(r)
		} else {
			slug.WriteByte('-')
		}
	}
	dir := filepath.Join(home, ".claude", "projects", slug.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir transcript dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sess-gone.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	cfg := claude.Config{Config: adapterproto.Config{
		AgentID: "ag-claude-test", Runtime: "claude", Model: "haiku",
		Cwd: agentDir, SessionID: "sess-gone", PermissionMode: "workspace-write",
	}}
	adapter, err := claude.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	// Under load the fake CLI's resume failure can arrive after the resume
	// startup grace, so the first ready frame may still claim the resumed
	// session before the late-fallback path re-announces the fresh one. Wait
	// for the fresh ready frame; either way the adapter must end up fresh.
	ready := harness.WaitFrame(t, 15*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "ready" && !frame.Resumed
	})
	if ready.Protocol != adapterproto.Protocol {
		t.Fatalf("ready.protocol = %d, want %d", ready.Protocol, adapterproto.Protocol)
	}
	if ready.Runtime != "claude" {
		t.Fatalf("ready.runtime = %q, want claude", ready.Runtime)
	}
	if ready.Resumed {
		t.Fatalf("ready.resumed = true after fallback, want false")
	}
	if ready.SessionID == "" || ready.SessionID == "sess-gone" {
		t.Fatalf("fallback should rotate to a fresh session id, got %q", ready.SessionID)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// A resume failure can be discovered only after waitStartup's grace window has
// already emitted a ready frame for the resumed session (slow/loaded machine).
// The adapter must recover with a fresh session and re-announce ready instead
// of exiting with RESUME_FAILED.
func TestClaudeLateResumeFailureFallsBackToFreshSession(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	t.Setenv("FAKE_CLAUDE_RESUME_FAIL", "1")
	// Larger than the resume startup grace: the first ready frame reports the
	// resumed session, then the CLI exits with "No conversation found".
	t.Setenv("FAKE_CLAUDE_RESUME_FAIL_DELAY_MS", "2500")
	home := t.TempDir()
	t.Setenv("HOME", home)
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	resolved, err := filepath.EvalSymlinks(agentDir)
	if err != nil {
		t.Fatalf("eval symlinks: %v", err)
	}
	var slug strings.Builder
	for _, r := range resolved {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			slug.WriteRune(r)
		} else {
			slug.WriteByte('-')
		}
	}
	dir := filepath.Join(home, ".claude", "projects", slug.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir transcript dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sess-gone.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	cfg := claude.Config{Config: adapterproto.Config{
		AgentID: "ag-claude-late", Runtime: "claude", Model: "haiku",
		Cwd: agentDir, SessionID: "sess-gone", PermissionMode: "workspace-write",
	}}
	adapter, err := claude.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	// The first ready may still claim the resumed session; recovery is the
	// later ready frame that reports the rotated fresh session.
	ready := harness.WaitFrame(t, 10*time.Second, func(frame *adapterproto.Frame) bool {
		return frame.Type == "ready" && !frame.Resumed
	})
	if ready.SessionID == "" || ready.SessionID == "sess-gone" {
		t.Fatalf("fallback should rotate to a fresh session id, got %q", ready.SessionID)
	}
	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

func TestClaudeMissingBinaryIsRUNTIMENotFound(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("AG_AGENT_DIR", agentDir)
	cfg := claude.Config{
		Config: adapterproto.Config{
			AgentID: "ag-missing",
			Runtime: "claude",
			Model:   "haiku",
			Cwd:     agentDir,
		},
		ClaudeBin: filepath.Join(agentDir, "definitely-not-a-claude-binary"),
	}
	adapter, err := claude.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	harness := testutil.StartAdapter(t, adapter.Run)
	fatal := harness.WaitFrame(t, 15*time.Second, func(frame *adapterproto.Frame) bool { return frame.Type == "fatal" })
	if fatal.Error == nil || fatal.Error.Code != "RUNTIME_NOT_FOUND" {
		t.Fatalf("fatal error = %v, want RUNTIME_NOT_FOUND", fatal.Error)
	}
	if err := harness.WaitExit(t, 10*time.Second); err == nil {
		t.Fatalf("adapter should exit non-zero on missing binary")
	}
}

// Real-machine smoke regression: Claude denies MCP tool calls unless they are
// allowlisted on the CLI; the adapter must pass --allowedTools for every tool
// advertised by the platform MCP endpoint.
func TestClaudeAllowlistsPlatformMCPTools(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	dumpPath := filepath.Join(t.TempDir(), "claude-args.json")
	t.Setenv("FAKE_CLAUDE_DUMP_ARGS", dumpPath)
	t.Setenv("AG_AGENT_TOKEN", "test-agent-token")

	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-agent-token" {
			http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"unauthorized"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"room_say"},{"name":"room_read"}]}}`))
	}))
	defer mcp.Close()

	harness, _ := startClaude(t, func(cfg *claude.Config) {
		cfg.MCP.URL = mcp.URL
		cfg.MCP.TokenEnv = "AG_AGENT_TOKEN"
	})
	waitReady(t, harness, "sess-claude-1")

	data := waitFile(t, dumpPath, 5*time.Second)
	var args []string
	if err := json.Unmarshal(bytes.TrimSpace(data), &args); err != nil {
		t.Fatalf("decode claude args: %v", err)
	}
	allowed := false
	foundRoomSay := false
	for i, arg := range args {
		if arg == "--allowedTools" {
			allowed = true
			for _, next := range args[i+1:] {
				if strings.HasPrefix(next, "--") {
					break
				}
				if next == "mcp__platform__room_say" {
					foundRoomSay = true
				}
			}
		}
	}
	if !allowed || !foundRoomSay {
		t.Fatalf("claude args missing MCP allowlist: %v", args)
	}
}

// flagValue returns the value following every occurrence of flag in args and
// the number of occurrences.
func flagValue(args []string, flag string) (string, int) {
	value, count := "", 0
	for i, arg := range args {
		if arg != flag {
			continue
		}
		count++
		if i+1 < len(args) {
			value = args[i+1]
		}
	}
	return value, count
}

// TestClaudePermissionModeArgs pins the CLI permission flags derived from the
// platform permissionMode. Evidence is args-level only: fakeclaude dumps its
// argv via FAKE_CLAUDE_DUMP_ARGS and no real Claude CLI is available in tests.
// leader/niuma default to danger-full-access, which maps to
// --permission-mode bypassPermissions and the --allow-dangerously-skip-permissions
// opt-in that recent Claude Code requires; workspace-write and read-only stay
// on restricted modes and must never receive that bypass flag.
func TestClaudePermissionModeArgs(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")

	cases := []struct {
		name           string
		permissionMode string
		wantMode       string
		wantBypass     bool
	}{
		{name: "danger-full-access", permissionMode: "danger-full-access", wantMode: "bypassPermissions", wantBypass: true},
		{name: "bypassPermissions alias", permissionMode: "bypasspermissions", wantMode: "bypassPermissions", wantBypass: true},
		{name: "workspace-write", permissionMode: "workspace-write", wantMode: "acceptEdits", wantBypass: false},
		{name: "read-only", permissionMode: "read-only", wantMode: "plan", wantBypass: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dumpPath := filepath.Join(t.TempDir(), "claude-args.json")
			t.Setenv("FAKE_CLAUDE_DUMP_ARGS", dumpPath)
			harness, _ := startClaude(t, func(cfg *claude.Config) {
				cfg.PermissionMode = tc.permissionMode
			})
			waitReady(t, harness, "sess-claude-1")
			data := waitFile(t, dumpPath, 5*time.Second)

			harness.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := harness.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}

			var args []string
			if err := json.Unmarshal(bytes.TrimSpace(data), &args); err != nil {
				t.Fatalf("decode claude args: %v", err)
			}
			mode, modeCount := flagValue(args, "--permission-mode")
			if modeCount != 1 || mode != tc.wantMode {
				t.Fatalf("permissionMode=%q: --permission-mode = %q (count=%d), want %q; args=%v", tc.permissionMode, mode, modeCount, tc.wantMode, args)
			}
			_, bypassCount := flagValue(args, "--allow-dangerously-skip-permissions")
			if tc.wantBypass && bypassCount != 1 {
				t.Fatalf("permissionMode=%q: --allow-dangerously-skip-permissions count = %d, want 1; args=%v", tc.permissionMode, bypassCount, args)
			}
			if !tc.wantBypass && bypassCount != 0 {
				t.Fatalf("permissionMode=%q: --allow-dangerously-skip-permissions must be absent, got count=%d; args=%v", tc.permissionMode, bypassCount, args)
			}
		})
	}
}

// TestClaudeTurnTimeoutErrorIsRetryable verifies the claude adapter marks its
// TURN_TIMEOUT error event retryable so the supervisor classifies the agent as
// recoverable (stalled) instead of terminal error.
func TestClaudeTurnTimeoutErrorIsRetryable(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	t.Setenv("FAKE_CLAUDE_TURN_MS", "5000")

	harness, _ := startClaude(t, func(cfg *claude.Config) {
		cfg.TurnTimeoutMs = 150
	})
	waitReady(t, harness, "sess-claude-1")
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
