package claude_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/protocol"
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
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-claude-test",
				Runtime:        "claude",
				Model:          "haiku",
				SessionID:      "sess-claude-1",
				PermissionMode: "workspace-write",
			},
			Cwd: agentDir,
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
//
// A simple create-then-write can be observed between the two steps, so an
// os.ReadFile success with empty/partial content is not ready yet; only return
// once the file holds parseable JSON (all callers read an args dump).
func waitFile(t *testing.T, path string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := "file not readable yet"
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && json.Valid(trimmed) {
				return data
			}
			last = "file is empty or not complete JSON yet"
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			t.Fatalf("read %s: %s", path, last)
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
		AgentSpec: protocol.AgentSpec{
			AgentID:        "ag-claude-test",
			Runtime:        "claude",
			Model:          "haiku",
			SessionID:      "sess-gone",
			PermissionMode: "workspace-write",
		},
		Cwd: agentDir,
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
		AgentSpec: protocol.AgentSpec{
			AgentID:        "ag-claude-late",
			Runtime:        "claude",
			Model:          "haiku",
			SessionID:      "sess-gone",
			PermissionMode: "workspace-write",
		},
		Cwd: agentDir,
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
			AgentSpec: protocol.AgentSpec{
				AgentID: "ag-missing",
				Runtime: "claude",
				Model:   "haiku",
			},
			Cwd: agentDir,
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

// decodeDumpedArgs waits for the fake CLI argv dump and decodes it.
func decodeDumpedArgs(t *testing.T, path string) []string {
	t.Helper()
	data := waitFile(t, path, 5*time.Second)
	var args []string
	if err := json.Unmarshal(bytes.TrimSpace(data), &args); err != nil {
		t.Fatalf("decode claude args: %v", err)
	}
	return args
}

// allowedPlatformTools returns the --allowedTools values from claude argv.
func allowedPlatformTools(args []string) []string {
	var out []string
	for i, arg := range args {
		if arg != "--allowedTools" {
			continue
		}
		for _, next := range args[i+1:] {
			if strings.HasPrefix(next, "--") {
				break
			}
			out = append(out, next)
		}
	}
	return out
}

// In-process drivers receive the agent token in cfg.Env (runtime driverConfig),
// not in the hub process environment; tools/list must authenticate with that
// token (and fall back to AG_AGENT_TOKEN like the supervisor does), otherwise
// the adapter silently uses the stub allowlist and Claude denies platform tool
// calls.
func TestClaudeAllowlistUsesTokenFromConfigEnv(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")

	cases := []struct {
		name        string
		mcpTokenEnv string
		tokenEnv    string
		cfgEnv      map[string]string
		wantToken   string
	}{
		{
			name:        "configured token env",
			mcpTokenEnv: "AG_AGENT_TOKEN",
			tokenEnv:    "AG_AGENT_TOKEN",
			cfgEnv:      map[string]string{"AG_AGENT_TOKEN": "cfg-env-token"},
			wantToken:   "cfg-env-token",
		},
		{
			name:        "custom token env",
			mcpTokenEnv: "CUSTOM_AGENT_TOKEN",
			tokenEnv:    "CUSTOM_AGENT_TOKEN",
			cfgEnv:      map[string]string{"CUSTOM_AGENT_TOKEN": "custom-env-token"},
			wantToken:   "custom-env-token",
		},
		{
			name:        "AG_AGENT_TOKEN fallback in cfg.Env",
			mcpTokenEnv: "CUSTOM_AGENT_TOKEN",
			tokenEnv:    "CUSTOM_AGENT_TOKEN",
			cfgEnv:      map[string]string{"AG_AGENT_TOKEN": "fallback-env-token"},
			wantToken:   "fallback-env-token",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dumpPath := filepath.Join(t.TempDir(), "claude-args.json")
			t.Setenv("FAKE_CLAUDE_DUMP_ARGS", dumpPath)
			// A stale process-env token must not win over cfg.Env.
			t.Setenv("AG_AGENT_TOKEN", "wrong-process-token")

			var mu sync.Mutex
			var gotAuth []string
			mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth := r.Header.Get("Authorization")
				mu.Lock()
				gotAuth = append(gotAuth, auth)
				mu.Unlock()
				if auth != "Bearer "+tc.wantToken {
					http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"unauthorized"}}`, http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"issue_update"},{"name":"task_assign"},{"name":"knowledge_read"}]}}`))
			}))
			defer mcp.Close()

			harness, _ := startClaude(t, func(cfg *claude.Config) {
				cfg.MCP.URL = mcp.URL
				cfg.MCP.TokenEnv = tc.mcpTokenEnv
				cfg.TokenEnv = tc.tokenEnv
				cfg.Env = tc.cfgEnv
			})
			waitReady(t, harness, "sess-claude-1")

			args := decodeDumpedArgs(t, dumpPath)
			allowed := map[string]bool{}
			for _, tool := range allowedPlatformTools(args) {
				allowed[tool] = true
			}
			for _, want := range []string{
				"mcp__platform__issue_update",
				"mcp__platform__task_assign",
				"mcp__platform__knowledge_read",
			} {
				if !allowed[want] {
					t.Fatalf("--allowedTools missing %q: %v", want, args)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(gotAuth) == 0 || gotAuth[0] != "Bearer "+tc.wantToken {
				t.Fatalf("tools/list Authorization = %v, want Bearer %s", gotAuth, tc.wantToken)
			}
		})
	}
}

// Without any token the adapter must fall back to the full platform tool list,
// never the deleted memory_capture tool, and prefix every entry with
// mcp__platform__.
func TestClaudeAllowlistFallbackCoversPlatformTools(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	dumpPath := filepath.Join(t.TempDir(), "claude-args.json")
	t.Setenv("FAKE_CLAUDE_DUMP_ARGS", dumpPath)
	t.Setenv("AG_AGENT_TOKEN", "")

	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("tools/list should not be called without a token")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer mcp.Close()

	harness, _ := startClaude(t, func(cfg *claude.Config) {
		cfg.MCP.URL = mcp.URL
		cfg.MCP.TokenEnv = "AG_AGENT_TOKEN"
	})
	waitReady(t, harness, "sess-claude-1")

	allowed := allowedPlatformTools(decodeDumpedArgs(t, dumpPath))
	if len(allowed) == 0 {
		t.Fatalf("fallback --allowedTools is empty")
	}
	seen := map[string]bool{}
	for _, tool := range allowed {
		if !strings.HasPrefix(tool, "mcp__platform__") {
			t.Fatalf("fallback allowlist entry %q missing mcp__platform__ prefix: %v", tool, allowed)
		}
		seen[strings.TrimPrefix(tool, "mcp__platform__")] = true
	}
	if seen["memory_capture"] {
		t.Fatalf("fallback allowlist still lists removed tool memory_capture")
	}
	for _, core := range []string{
		"whoami", "room_read", "room_say", "issue_update", "task_assign",
		"knowledge_read", "worker_spawn", "board_edit", "skill_list",
	} {
		if !seen[core] {
			t.Fatalf("fallback allowlist missing core tool %q: %v", core, allowed)
		}
	}
}

// The fallback is a safety net: it must stay in sync with the platform tool
// registry so a fallback never hides a registered tool, and must not reference
// deleted tools such as memory_capture.
func TestFallbackPlatformToolsMatchesRegistry(t *testing.T) {
	fallback := claude.FallbackPlatformTools()
	seen := map[string]bool{}
	for _, name := range fallback {
		if seen[name] {
			t.Fatalf("fallback lists duplicate tool %q", name)
		}
		seen[name] = true
	}
	for _, removed := range []string{"memory_capture", "boss_memory_read", "boss_memory_add", "boss_memory_update"} {
		if seen[removed] {
			t.Fatalf("fallback lists removed tool %q", removed)
		}
	}
	var a app.App
	registered := map[string]bool{}
	for _, spec := range a.ToolSpecs() {
		registered[spec.Name] = true
	}
	var missing, extra []string
	for name := range registered {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	for name := range seen {
		if !registered[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("fallbackPlatformTools out of sync with app tool registry: missing=%v extra=%v", missing, extra)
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
// Runtime startup defaults to danger-full-access (and empty/default/unknown
// adapter configs fall back to it), mapping to --permission-mode
// bypassPermissions plus --allow-dangerously-skip-permissions; explicit
// workspace-write and read-only stay on restricted modes and must never
// receive that bypass flag.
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
		{name: "empty permission mode defaults to full access", permissionMode: "", wantMode: "bypassPermissions", wantBypass: true},
		{name: "default permission mode maps to full access", permissionMode: "default", wantMode: "bypassPermissions", wantBypass: true},
		{name: "unknown permission mode defaults to full access", permissionMode: "unknown-mode", wantMode: "bypassPermissions", wantBypass: true},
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

// claudeTurnEnd is the subset of a turn.end event the usage contract tests
// inspect. Usage is RawMessage so a missing key is distinguishable from zeros.
type claudeTurnEnd struct {
	Reason    string          `json:"reason"`
	RequestID string          `json:"requestId"`
	Usage     json.RawMessage `json:"usage"`
}

// collectClaudeFramesUntilTurnEnd reads adapter frames in order until the
// turn.end for requestID, returning every frame seen.
func collectClaudeFramesUntilTurnEnd(t *testing.T, harness *testutil.Harness, requestID string, timeout time.Duration) []*adapterproto.Frame {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var frames []*adapterproto.Frame
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for turn.end %s; frames seen: %d", requestID, len(frames))
		}
		frame := harness.WaitFrame(t, remaining, func(frame *adapterproto.Frame) bool { return true })
		frames = append(frames, frame)
		if frame.Type == "event" && frame.Event == "turn.end" {
			var end claudeTurnEnd
			if err := json.Unmarshal(frame.Data, &end); err == nil && end.RequestID == requestID {
				return frames
			}
		}
	}
}

// turnEndsByRequest extracts every turn.end event in frames keyed by requestId.
func claudeTurnEnds(frames []*adapterproto.Frame) map[string]claudeTurnEnd {
	out := map[string]claudeTurnEnd{}
	for _, frame := range frames {
		if frame.Type != "event" || frame.Event != "turn.end" {
			continue
		}
		var end claudeTurnEnd
		if err := json.Unmarshal(frame.Data, &end); err == nil {
			out[end.RequestID] = end
		}
	}
	return out
}

func assertClaudeTurnUsage(t *testing.T, label string, raw json.RawMessage, input, output, reasoning, cacheRead, cacheWrite float64) {
	t.Helper()
	if len(raw) == 0 {
		t.Fatalf("%s: turn.end carried no usage", label)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: decode turn.end usage: %v (%s)", label, err, raw)
	}
	num := func(v any) float64 {
		f, _ := v.(float64)
		return f
	}
	cache, _ := m["cache"].(map[string]any)
	got := map[string]float64{
		"input":       num(m["input"]),
		"output":      num(m["output"]),
		"reasoning":   num(m["reasoning"]),
		"cache.read":  num(cache["read"]),
		"cache.write": num(cache["write"]),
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
	// Token-only contract: only the shared counters may appear; total_cost_usd
	// and any cost/amount field must never be copied.
	for k := range m {
		switch k {
		case "input", "output", "reasoning", "cache":
		default:
			t.Fatalf("%s: unexpected usage key %q: %#v", label, k, m)
		}
	}
	for k := range cache {
		if k != "read" && k != "write" {
			t.Fatalf("%s: unexpected cache key %q: %#v", label, k, cache)
		}
	}
}

// TestClaudeTurnUsageMapsResultUsage pins RT-03 for Claude Code: the
// stream-json result.usage object (input_tokens, output_tokens,
// cache_read_input_tokens, cache_creation_input_tokens) is mapped onto the
// turn.end usage shape; total_cost_usd is ignored.
func TestClaudeTurnUsageMapsResultUsage(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	t.Setenv("FAKE_CLAUDE_USAGE", `{"input_tokens":120,"output_tokens":45,"cache_read_input_tokens":1000,"cache_creation_input_tokens":200}`)

	harness, _ := startClaude(t, nil)
	waitReady(t, harness, "sess-claude-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "usage-1", Text: "count tokens", Mode: "followup"})
	if res := harness.WaitResult(t, "usage-1", 5*time.Second); !res.OKValue() {
		t.Fatalf("send_result = %+v", res)
	}
	end := claudeTurnEnds(collectClaudeFramesUntilTurnEnd(t, harness, "usage-1", 5*time.Second))["usage-1"]
	if end.Reason != "completed" {
		t.Fatalf("turn.end reason = %q, want completed", end.Reason)
	}
	assertClaudeTurnUsage(t, "turn1", end.Usage, 120, 45, 0, 1000, 200)

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestClaudeUsageAbsentOmitsTurnEndUsage verifies a result without a usage
// object does not invent usage (turn.end has no usage field).
func TestClaudeUsageAbsentOmitsTurnEndUsage(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")

	harness, _ := startClaude(t, nil)
	waitReady(t, harness, "sess-claude-1")
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "nousage-1", Text: "no usage", Mode: "followup"})
	if res := harness.WaitResult(t, "nousage-1", 5*time.Second); !res.OKValue() {
		t.Fatalf("send_result = %+v", res)
	}
	end := claudeTurnEnds(collectClaudeFramesUntilTurnEnd(t, harness, "nousage-1", 5*time.Second))["nousage-1"]
	if len(end.Usage) != 0 {
		t.Fatalf("turn.end unexpectedly carried usage: %s", end.Usage)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestClaudeUsageNotDoubleCounted pins per-turn semantics: each result.usage
// is mapped for its own turn (not accumulated across turns), and a later turn
// without usage omits usage instead of carrying the previous turn's.
func TestClaudeUsageNotDoubleCounted(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")
	t.Setenv("FAKE_CLAUDE_USAGE_TURNS", `[
		{"input_tokens":10,"output_tokens":4,"cache_read_input_tokens":2,"cache_creation_input_tokens":1},
		{"input_tokens":25,"output_tokens":9,"cache_read_input_tokens":4,"cache_creation_input_tokens":2}
	]`)

	harness, _ := startClaude(t, nil)
	waitReady(t, harness, "sess-claude-1")

	for _, tc := range []struct {
		requestID string
		input     float64
		output    float64
		read      float64
		write     float64
	}{
		{requestID: "turn-a", input: 10, output: 4, read: 2, write: 1},
		{requestID: "turn-b", input: 25, output: 9, read: 4, write: 2},
	} {
		harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: tc.requestID, Text: tc.requestID, Mode: "followup"})
		if res := harness.WaitResult(t, tc.requestID, 5*time.Second); !res.OKValue() {
			t.Fatalf("%s send_result = %+v", tc.requestID, res)
		}
		frames := collectClaudeFramesUntilTurnEnd(t, harness, tc.requestID, 10*time.Second)
		ends := claudeTurnEnds(frames)
		if len(ends) != 1 {
			t.Fatalf("%s: turn.end count = %d, want 1", tc.requestID, len(ends))
		}
		assertClaudeTurnUsage(t, tc.requestID, ends[tc.requestID].Usage, tc.input, tc.output, 0, tc.read, tc.write)
	}

	// A third turn with no configured usage must omit usage entirely.
	harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "turn-c", Text: "three", Mode: "followup"})
	if res := harness.WaitResult(t, "turn-c", 5*time.Second); !res.OKValue() {
		t.Fatalf("turn-c send_result = %+v", res)
	}
	endC := claudeTurnEnds(collectClaudeFramesUntilTurnEnd(t, harness, "turn-c", 5*time.Second))["turn-c"]
	if len(endC.Usage) != 0 {
		t.Fatalf("turn-c unexpectedly carried usage: %s", endC.Usage)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// claudeTurnEndReason decodes the reason of a turn.end event frame.
func claudeTurnEndReason(t *testing.T, frame *adapterproto.Frame) string {
	t.Helper()
	var data struct {
		Reason string `json:"reason"`
	}
	decodeData(t, frame.Data, &data)
	return data.Reason
}

// TestClaudeStaleProcessOutputDoesNotAffectNewTurn pins RT-08: after a
// cancelled or timed-out turn drops its CLI process, that old process can keep
// emitting stream-json lines (system/init, assistant, result success or error)
// before it exits. Those lines belong to the old process generation and must
// be discarded so they never complete, pollute or error the new turn already
// running on the successor process.
func TestClaudeStaleProcessOutputDoesNotAffectNewTurn(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/claude/testdata/fakeclaude")
	testutil.InstallFakeCLI(t, fake, "claude")

	for _, tc := range []struct {
		name        string
		interrupt   string
		staleError  bool
		staleMs     string
		t2Ms        string
		timeoutMs   int
		minDuration int64
	}{
		// Cancel: the old process flushes at 400ms while the successor takes 1200ms.
		{name: "cancel-success-result", interrupt: "cancel", staleMs: "400", t2Ms: "1200", minDuration: 800},
		{name: "cancel-error-result", interrupt: "cancel", staleError: true, staleMs: "400", t2Ms: "1200", minDuration: 800},
		// Timeout: the turn timeout is shared by both processes, so the
		// successor's real turn must stay under it while outlasting the stale
		// flush (250ms stale, 700ms real turn, 1500ms timeout).
		{name: "timeout-success-result", interrupt: "timeout", staleMs: "250", t2Ms: "700", timeoutMs: 1500, minDuration: 500},
		{name: "timeout-error-result", interrupt: "timeout", staleError: true, staleMs: "250", t2Ms: "700", timeoutMs: 1500, minDuration: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turnFile := filepath.Join(t.TempDir(), "turn-ms")
			if err := os.WriteFile(turnFile, []byte("5000"), 0o600); err != nil {
				t.Fatalf("write turn file: %v", err)
			}
			t.Setenv("FAKE_CLAUDE_TURN_FILE", turnFile)
			t.Setenv("FAKE_CLAUDE_STALE_ON_EOF_MS", tc.staleMs)
			if tc.staleError {
				t.Setenv("FAKE_CLAUDE_STALE_ON_EOF_ERROR", "1")
			}
			harness, _ := startClaude(t, func(cfg *claude.Config) {
				if tc.timeoutMs > 0 {
					cfg.TurnTimeoutMs = tc.timeoutMs
				}
			})
			waitReady(t, harness, "sess-claude-1")

			harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "t1", Text: "old turn", Mode: "followup"})
			if res := harness.WaitResult(t, "t1", 5*time.Second); !res.OKValue() {
				t.Fatalf("t1 send result = %v", res.Error)
			}
			harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
				return frame.Type == "event" && frame.Event == "turn.start"
			})

			switch tc.interrupt {
			case "cancel":
				harness.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
				if res := harness.WaitResult(t, "c1", 5*time.Second); !res.OKValue() {
					t.Fatalf("cancel result = %v", res.Error)
				}
				harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
					return frame.Type == "event" && frame.Event == "turn.end" && claudeTurnEndReason(t, frame) == "cancelled"
				})
			case "timeout":
				harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
					if frame.Type != "event" || frame.Event != "error" {
						return false
					}
					var data struct {
						Code string `json:"code"`
					}
					decodeData(t, frame.Data, &data)
					return data.Code == "TURN_TIMEOUT"
				})
				harness.WaitFrame(t, 5*time.Second, func(frame *adapterproto.Frame) bool {
					return frame.Type == "event" && frame.Event == "turn.end" && claudeTurnEndReason(t, frame) == "timeout"
				})
			}

			// The successor process runs its own real turn while the dropped
			// process flushes its stale output after EOF.
			if err := os.WriteFile(turnFile, []byte(tc.t2Ms), 0o600); err != nil {
				t.Fatalf("write t2 turn ms: %v", err)
			}
			harness.Send(t, adapterproto.Inbound{Type: "send", RequestID: "t2", Text: "new turn", Mode: "followup"})
			frames := collectClaudeFramesUntilTurnEnd(t, harness, "t2", 10*time.Second)

			var texts, errorCodes []string
			type turnEndData struct {
				Reason     string `json:"reason"`
				RequestID  string `json:"requestId"`
				DurationMs int64  `json:"durationMs"`
			}
			var t2End *turnEndData
			for _, frame := range frames {
				if frame.Type != "event" {
					continue
				}
				switch frame.Event {
				case "text":
					var data struct {
						Text string `json:"text"`
					}
					decodeData(t, frame.Data, &data)
					texts = append(texts, data.Text)
				case "error":
					var data struct {
						Code string `json:"code"`
					}
					decodeData(t, frame.Data, &data)
					errorCodes = append(errorCodes, data.Code)
				case "turn.end":
					var end turnEndData
					decodeData(t, frame.Data, &end)
					if end.RequestID == "t2" {
						if t2End != nil {
							t.Fatalf("duplicate turn.end for t2: %+v", end)
						}
						cp := end
						t2End = &cp
					}
				}
			}
			if t2End == nil {
				t.Fatalf("no turn.end for t2; frames: %d", len(frames))
			}
			if t2End.Reason != "completed" {
				t.Fatalf("t2 turn.end reason = %q, want completed", t2End.Reason)
			}
			if t2End.DurationMs < tc.minDuration {
				t.Fatalf("t2 turn.end durationMs = %d, want >= %d (stale result ended the new turn early)", t2End.DurationMs, tc.minDuration)
			}
			if len(errorCodes) > 0 {
				t.Fatalf("stale output produced error events for t2: %v", errorCodes)
			}
			if len(texts) != 1 || texts[0] != "new turn" {
				t.Fatalf("text events = %v, want only the new turn's answer", texts)
			}

			harness.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := harness.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}
		})
	}
}
