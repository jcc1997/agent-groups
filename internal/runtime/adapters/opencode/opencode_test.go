package opencode_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/opencode"
	"agent-groups/internal/runtime/adapters/testutil"
)

type fakeRecord struct {
	Args       []string          `json:"args"`
	Session    string            `json:"session"`
	Model      string            `json:"model"`
	Format     string            `json:"format"`
	Auto       bool              `json:"auto"`
	Standalone bool              `json:"standalone"`
	Message    string            `json:"message"`
	Cwd        string            `json:"cwd"`
	Env        map[string]string `json:"env"`
}

func fakeBin(t *testing.T) string {
	t.Helper()
	return testutil.Build(t, "internal/runtime/adapters/opencode/testdata/fakeopencode")
}

// startAdapter builds and starts the OpenCode adapter against the fake CLI.
func startAdapter(t *testing.T, agentDir string, mutate func(*opencode.Config)) *testutil.Harness {
	t.Helper()
	cfg := opencode.Config{
		Config: adapterproto.Config{
			AgentID:        "ag-opencode-test",
			Runtime:        "opencode",
			Cwd:            agentDir,
			PermissionMode: "workspace-write",
			Env:            map[string]string{"AG_AGENT_DIR": agentDir},
		},
		OpencodeBin: fakeBin(t),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	adapter, err := opencode.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return testutil.StartAdapter(t, adapter.Run)
}

func waitReady(t *testing.T, h *testutil.Harness) *adapterproto.Frame {
	t.Helper()
	ready := h.WaitFrame(t, 15*time.Second, func(f *adapterproto.Frame) bool { return f.Type == "ready" })
	if ready.Protocol != adapterproto.Protocol {
		t.Fatalf("ready.protocol = %d, want %d", ready.Protocol, adapterproto.Protocol)
	}
	if ready.Runtime != "opencode" {
		t.Fatalf("ready.runtime = %q, want opencode", ready.Runtime)
	}
	if ready.SessionID != "" && !strings.HasPrefix(ready.SessionID, "ses_") {
		t.Fatalf("ready.sessionId = %q, want a ses_* session id or empty (fresh agent)", ready.SessionID)
	}
	return ready
}

// waitSessionReady waits for the follow-up ready frame that announces the
// session id OpenCode created implicitly on the first turn.
func waitSessionReady(t *testing.T, h *testutil.Harness, want string) *adapterproto.Frame {
	t.Helper()
	ready := h.WaitFrame(t, 15*time.Second, func(f *adapterproto.Frame) bool {
		return f.Type == "ready" && f.SessionID != ""
	})
	if want != "" && ready.SessionID != want {
		t.Fatalf("session ready.sessionId = %q, want %q", ready.SessionID, want)
	}
	if !strings.HasPrefix(ready.SessionID, "ses_") {
		t.Fatalf("discovered sessionId = %q, want ses_*", ready.SessionID)
	}
	return ready
}

func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("file %s did not appear within %s", path, timeout)
}

func waitEvent(t *testing.T, h *testutil.Harness, timeout time.Duration, event string, pred func(*adapterproto.Frame, map[string]any) bool) *adapterproto.Frame {
	t.Helper()
	return h.WaitFrame(t, timeout, func(f *adapterproto.Frame) bool {
		if f.Type != "event" || f.Event != event {
			return false
		}
		var data map[string]any
		_ = json.Unmarshal(f.Data, &data)
		return pred == nil || pred(f, data)
	})
}

func waitTurnEnd(t *testing.T, h *testutil.Harness, requestID, reason string) {
	t.Helper()
	waitEvent(t, h, 10*time.Second, "turn.end", func(_ *adapterproto.Frame, data map[string]any) bool {
		if data["requestId"] != requestID {
			return false
		}
		if reason != "" && data["reason"] != reason {
			t.Fatalf("turn.end reason = %v, want %q", data["reason"], reason)
		}
		return true
	})
}

func readRecords(t *testing.T, path string) []fakeRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fake records: %v", err)
	}
	var out []fakeRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var rec fakeRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode fake record: %v (%s)", err, line)
		}
		out = append(out, rec)
	}
	return out
}

func hasArg(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestFollowupEventsAndModelFlags(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)

	h := startAdapter(t, agentDir, nil)
	ready := waitReady(t, h)
	if ready.Resumed {
		t.Fatalf("fresh ready.resumed = true, want false")
	}
	if ready.Model != "deepseek-v4.1-flash-free" || ready.Provider != "opencode" {
		t.Fatalf("ready model/provider = %q/%q, want default free split", ready.Model, ready.Provider)
	}
	if ready.RuntimeVersion != "opencode v2.0.32 (fake)" {
		t.Fatalf("ready.runtimeVersion = %q, want probed --version", ready.RuntimeVersion)
	}

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hello opencode USE_TOOL", Mode: "followup"})
	res := h.WaitResult(t, "r1", 10*time.Second)
	if !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("send_result = ok:%v applied:%q err:%v", res.OKValue(), res.Mode(), res.Error)
	}
	waitEvent(t, h, 10*time.Second, "turn.start", func(_ *adapterproto.Frame, data map[string]any) bool {
		return data["requestId"] == "r1"
	})
	waitEvent(t, h, 10*time.Second, "status", func(_ *adapterproto.Frame, data map[string]any) bool {
		return data["phase"] == "tool_end" && data["tool"] == "platform_room_say" && data["toolCallId"] == "call-1"
	})
	waitEvent(t, h, 10*time.Second, "text", func(_ *adapterproto.Frame, data map[string]any) bool {
		return strings.Contains(data["text"].(string), "echo=hello opencode USE_TOOL")
	})
	discovered := waitSessionReady(t, h, "")
	waitTurnEnd(t, h, "r1", "end_turn")

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit after stop: %v", err)
	}

	recs := readRecords(t, recordPath)
	if len(recs) != 1 {
		t.Fatalf("fake opencode invocations = %d, want 1", len(recs))
	}
	rec := recs[0]
	if rec.Session != discovered.SessionID {
		t.Fatalf("discovered session = %q, want the id reported by the JSONL %q", discovered.SessionID, rec.Session)
	}
	if rec.Model != "opencode/deepseek-v4.1-flash-free" {
		t.Fatalf("--model = %q, want opencode/deepseek-v4.1-flash-free", rec.Model)
	}
	if !rec.Standalone || !rec.Auto || rec.Format != "json" {
		t.Fatalf("flags standalone=%v auto=%v format=%q; want true/true/json", rec.Standalone, rec.Auto, rec.Format)
	}
	if !contains(rec.Args, "--standalone") {
		t.Fatalf("argv missing --standalone: %v", rec.Args)
	}
	if !hasArg(rec.Args, "--model", "opencode/deepseek-v4.1-flash-free") {
		t.Fatalf("argv model mismatch: %v", rec.Args)
	}
	// Fresh session: the first turn must NOT pass a (not-yet-existing) --session
	// id; OpenCode rejects that on free models. The id is discovered from JSONL.
	if contains(rec.Args, "--session") {
		t.Fatalf("fresh first turn must not pass --session: %v", rec.Args)
	}
	if rec.Message != "hello opencode USE_TOOL" {
		t.Fatalf("stdin message = %q", rec.Message)
	}
	wantCwd, _ := filepath.EvalSymlinks(agentDir)
	gotCwd, _ := filepath.EvalSymlinks(rec.Cwd)
	if gotCwd != wantCwd {
		t.Fatalf("child cwd = %q, want %q", rec.Cwd, agentDir)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestPromptAndMCPConfigAreIsolated(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	const token = "tok_super_secret_opencode_test_123456"
	const prompt = "You are the smoke leader.\nUNIQUE_SYSTEM_MARKER_5512\nUse room_say."

	h := startAdapter(t, agentDir, func(cfg *opencode.Config) {
		cfg.SystemPrompt = prompt
		cfg.Env["AG_AGENT_TOKEN"] = token
		cfg.MCP = adapterproto.MCP{URL: "http://127.0.0.1:45999/mcp", TokenEnv: "AG_AGENT_TOKEN"}
	})
	ready := waitReady(t, h)
	if ready.Model != "deepseek-v4.1-flash-free" || ready.Provider != "opencode" {
		t.Fatalf("empty model/provider must default to the free opencode model, got %q/%q", ready.Model, ready.Provider)
	}

	configPath := filepath.Join(agentDir, "opencode", "opencode.json")
	instrPath := filepath.Join(agentDir, "opencode", "instructions.md")
	rawConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	rawInstr, err := os.ReadFile(instrPath)
	if err != nil {
		t.Fatalf("read instructions: %v", err)
	}
	if strings.Contains(string(rawConfig), token) {
		t.Fatalf("config file leaks the agent token literal")
	}
	if string(rawInstr) != prompt+"\n" {
		t.Fatalf("instructions file = %q, want the final SystemPrompt verbatim", string(rawInstr))
	}
	for _, path := range []string{configPath, instrPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("%s mode = %o, want 0600", path, perm)
		}
	}
	for _, dir := range []string{filepath.Join(agentDir, "opencode"), filepath.Join(agentDir, "opencode-home")} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %s: %v", dir, err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Fatalf("%s mode = %o, want 0700", dir, perm)
		}
	}

	var doc struct {
		Model        string   `json:"model"`
		Instructions []string `json:"instructions"`
		MCP          struct {
			Servers map[string]struct {
				Type     string            `json:"type"`
				URL      string            `json:"url"`
				OAuth    *bool             `json:"oauth"`
				Protocol string            `json:"protocol"`
				Codemode *bool             `json:"codemode"`
				Headers  map[string]string `json:"headers"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(rawConfig, &doc); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if doc.Model != "opencode/deepseek-v4.1-flash-free" {
		t.Fatalf("config.model = %q", doc.Model)
	}
	if len(doc.Instructions) != 1 || doc.Instructions[0] != instrPath {
		t.Fatalf("config.instructions = %v, want [%s]", doc.Instructions, instrPath)
	}
	srv, ok := doc.MCP.Servers["platform"]
	if !ok {
		t.Fatalf("config missing mcp.servers.platform: %s", rawConfig)
	}
	if srv.Type != "remote" || srv.URL != "http://127.0.0.1:45999/mcp" {
		t.Fatalf("mcp server type/url = %q/%q", srv.Type, srv.URL)
	}
	if srv.OAuth == nil || *srv.OAuth {
		t.Fatalf("mcp oauth must be explicitly false, got %v", srv.OAuth)
	}
	if srv.Protocol != "legacy" {
		t.Fatalf("mcp protocol = %q, want legacy (hub MCP 2025-06-18)", srv.Protocol)
	}
	if srv.Codemode == nil || *srv.Codemode {
		t.Fatalf("mcp codemode must be explicitly false (native tools), got %v", srv.Codemode)
	}
	if got := srv.Headers["Authorization"]; got != "Bearer {env:AG_AGENT_TOKEN}" {
		t.Fatalf("mcp Authorization = %q, want env interpolation", got)
	}

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hi", Mode: "followup"})
	res := h.WaitResult(t, "r1", 10*time.Second)
	if !res.OKValue() {
		t.Fatalf("send failed: %v", res.Error)
	}
	waitTurnEnd(t, h, "r1", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("exit: %v", err)
	}

	recs := readRecords(t, recordPath)
	if len(recs) != 1 {
		t.Fatalf("record count = %d", len(recs))
	}
	env := recs[0].Env
	if env["HOME"] != filepath.Join(agentDir, "opencode-home") {
		t.Fatalf("child HOME = %q, want per-agent isolated home", env["HOME"])
	}
	if !strings.HasPrefix(env["XDG_DATA_HOME"], filepath.Join(agentDir, "opencode-home")) {
		t.Fatalf("child XDG_DATA_HOME = %q is not isolated", env["XDG_DATA_HOME"])
	}
	if env["OPENCODE_CONFIG"] != configPath || env["OPENCODE_CONFIG_DIR"] != filepath.Join(agentDir, "opencode") {
		t.Fatalf("OPENCODE_CONFIG(_DIR) = %q/%q", env["OPENCODE_CONFIG"], env["OPENCODE_CONFIG_DIR"])
	}
	if env["OPENCODE_DISABLE_PROJECT_CONFIG"] != "1" {
		t.Fatalf("OPENCODE_DISABLE_PROJECT_CONFIG = %q, want 1", env["OPENCODE_DISABLE_PROJECT_CONFIG"])
	}
	if env["AG_AGENT_TOKEN"] != token {
		t.Fatalf("AG_AGENT_TOKEN was not passed through the child env")
	}
	if env["AG_AGENT_DIR"] != agentDir {
		t.Fatalf("AG_AGENT_DIR = %q, want %q", env["AG_AGENT_DIR"], agentDir)
	}
	// cmd.Dir alone does not update PWD; OpenCode derives its workspace from
	// the environment, so the child PWD must be the agent cwd (never the hub's
	// repo working directory).
	if gotPwd, wantPwd := mustEval(t, env["PWD"]), mustEval(t, agentDir); gotPwd != wantPwd {
		t.Fatalf("child PWD = %q, want agent cwd %q", env["PWD"], agentDir)
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return p
	}
	return resolved
}

func TestSessionResumeRecallsPreviousTurn(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	first := startAdapter(t, agentDir, nil)
	waitReady(t, first)
	var sid string

	first.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "remember ALPHA_MARKER_9876", Mode: "followup"})
	waitEvent(t, first, 10*time.Second, "text", func(_ *adapterproto.Frame, data map[string]any) bool {
		return strings.Contains(data["text"].(string), "ALPHA_MARKER_9876")
	})
	discovered := waitSessionReady(t, first, "")
	sid = discovered.SessionID
	waitTurnEnd(t, first, "r1", "end_turn")
	first.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := first.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("first exit: %v", err)
	}

	second := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.SessionID = sid })
	ready2 := waitReady(t, second)
	if ready2.SessionID != sid {
		t.Fatalf("resumed sessionId = %q, want %q", ready2.SessionID, sid)
	}
	if !ready2.Resumed {
		t.Fatalf("ready.resumed = false for a resumed session")
	}
	second.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "RECALL the marker", Mode: "followup"})
	waitEvent(t, second, 10*time.Second, "text", func(_ *adapterproto.Frame, data map[string]any) bool {
		txt, _ := data["text"].(string)
		return strings.Contains(txt, "ALPHA_MARKER_9876") && strings.Contains(txt, "turn=2")
	})
	waitTurnEnd(t, second, "r2", "end_turn")
	second.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := second.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("second exit: %v", err)
	}
	recs := readRecords(t, recordPath)
	if len(recs) != 2 {
		t.Fatalf("fake invocations = %d, want 2", len(recs))
	}
	if contains(recs[0].Args, "--session") {
		t.Fatalf("first (fresh) invocation passed --session: %v", recs[0].Args)
	}
	if !hasArg(recs[1].Args, "--session", sid) || recs[1].Session != sid {
		t.Fatalf("resumed invocation did not pass --session %q: %v (session=%q)", sid, recs[1].Args, recs[1].Session)
	}
}

func TestQueueAndSteerDegradeToFollowup(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_SLEEP_MS", "500")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "m1", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("r1 result: ok=%v applied=%q", res.OKValue(), res.Mode())
	}
	// While r1 is running: steer degrades to the next followup explicitly.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "m2", Mode: "steer"})
	res2 := h.WaitResult(t, "r2", 10*time.Second)
	if !res2.OKValue() || res2.Mode() != "followup" || res2.Degraded == nil || !*res2.Degraded {
		t.Fatalf("queued steer result = ok:%v applied:%q degraded:%v, want ok/followup/degraded", res2.OKValue(), res2.Mode(), res2.Degraded)
	}
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "m3", Mode: "followup"})
	if res := h.WaitResult(t, "r3", 10*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("r3 result: ok=%v applied=%q", res.OKValue(), res.Mode())
	}

	var ended []string
	for len(ended) < 3 {
		frame := waitEvent(t, h, 15*time.Second, "turn.end", nil)
		var data map[string]any
		_ = json.Unmarshal(frame.Data, &data)
		ended = append(ended, data["requestId"].(string))
	}
	if strings.Join(ended, ",") != "r1,r2,r3" {
		t.Fatalf("turn.end order = %v, want r1,r2,r3", ended)
	}
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("exit: %v", err)
	}
	recs := readRecords(t, recordPath)
	if len(recs) != 3 || recs[0].Message != "m1" || recs[1].Message != "m2" || recs[2].Message != "m3" {
		t.Fatalf("fake invocations = %+v, want m1,m2,m3 in order", recs)
	}
}

func TestCancelKillsTurnAndAdapterRecovers(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	waitEvent(t, h, 10*time.Second, "turn.start", func(_ *adapterproto.Frame, data map[string]any) bool {
		return data["requestId"] == "r1"
	})
	// Wait until the fake is actually inside its hang so the cancel below is
	// not racing process startup (it must observe a real in-flight turn).
	waitForFile(t, filepath.Join(agentDir, "opencode-home", "fake-opencode-hang"), 5*time.Second)
	h.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
	cancel := h.WaitResult(t, "c1", 10*time.Second)
	if cancel.Type != "cancel_result" || !cancel.OKValue() || cancel.Cancelled == nil || !*cancel.Cancelled {
		t.Fatalf("cancel_result = type:%s ok:%v cancelled:%v", cancel.Type, cancel.OKValue(), cancel.Cancelled)
	}
	waitTurnEnd(t, h, "r1", "cancelled")
	if _, err := os.Stat(filepath.Join(agentDir, "agent.pid")); !os.IsNotExist(err) {
		t.Fatalf("agent.pid still present after cancel (err=%v)", err)
	}

	// The driver is reusable after a cancelled turn.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after cancel", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 result: %v", res.Error)
	}
	waitEvent(t, h, 10*time.Second, "text", func(_ *adapterproto.Frame, data map[string]any) bool {
		return strings.Contains(data["text"].(string), "echo=after cancel")
	})
	waitTurnEnd(t, h, "r2", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("exit: %v", err)
	}
}

func TestTurnTimeoutIsReportedAndRecoverable(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")

	h := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.TurnTimeoutMs = 1200 })
	waitReady(t, h)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	waitEvent(t, h, 10*time.Second, "error", func(_ *adapterproto.Frame, data map[string]any) bool {
		return data["code"] == "TURN_TIMEOUT"
	})
	waitTurnEnd(t, h, "r1", "timeout")

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after timeout", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 result: %v", res.Error)
	}
	waitEvent(t, h, 10*time.Second, "text", func(_ *adapterproto.Frame, data map[string]any) bool {
		return strings.Contains(data["text"].(string), "echo=after timeout")
	})
	waitTurnEnd(t, h, "r2", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("exit: %v", err)
	}
}

func TestProviderErrorsMapAndRecover(t *testing.T) {
	t.Run("quota once", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("FAKE_OPENCODE_ERROR", "quota")
		t.Setenv("FAKE_OPENCODE_ERROR_ONCE", "1")
		h := startAdapter(t, agentDir, nil)
		waitReady(t, h)
		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "quota", Mode: "followup"})
		if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
			t.Fatalf("send_result before provider error should be ok: %v", res.Error)
		}
		waitEvent(t, h, 10*time.Second, "error", func(_ *adapterproto.Frame, data map[string]any) bool {
			msg, _ := data["message"].(string)
			return data["code"] == "TURN_FAILED" && data["retryable"] == true && strings.Contains(msg, "provider.quota") && strings.Contains(msg, "status 429")
		})
		waitTurnEnd(t, h, "r1", "error")
		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after quota", Mode: "followup"})
		waitEvent(t, h, 10*time.Second, "text", func(_ *adapterproto.Frame, data map[string]any) bool {
			return strings.Contains(data["text"].(string), "echo=after quota")
		})
		waitTurnEnd(t, h, "r2", "end_turn")
		h.Send(t, adapterproto.Inbound{Type: "stop"})
		if err := h.WaitExit(t, 10*time.Second); err != nil {
			t.Fatalf("exit: %v", err)
		}
	})
	t.Run("auth", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("FAKE_OPENCODE_ERROR", "auth")
		h := startAdapter(t, agentDir, nil)
		waitReady(t, h)
		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "auth", Mode: "followup"})
		waitEvent(t, h, 10*time.Second, "error", func(_ *adapterproto.Frame, data map[string]any) bool {
			return data["code"] == "AUTH_REQUIRED"
		})
		waitTurnEnd(t, h, "r1", "error")
		h.Send(t, adapterproto.Inbound{Type: "stop"})
		if err := h.WaitExit(t, 10*time.Second); err != nil {
			t.Fatalf("exit: %v", err)
		}
	})
	t.Run("crash stderr tail", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("FAKE_OPENCODE_ERROR", "crash")
		h := startAdapter(t, agentDir, nil)
		waitReady(t, h)
		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "crash", Mode: "followup"})
		waitEvent(t, h, 10*time.Second, "error", func(_ *adapterproto.Frame, data map[string]any) bool {
			msg, _ := data["message"].(string)
			return data["code"] == "RUNTIME_EXIT" && strings.Contains(msg, "fake opencode crashes")
		})
		waitTurnEnd(t, h, "r1", "error")
		h.Send(t, adapterproto.Inbound{Type: "stop"})
		if err := h.WaitExit(t, 10*time.Second); err != nil {
			t.Fatalf("exit: %v", err)
		}
	})
}

func TestInvalidSendAndMissingBinary(t *testing.T) {
	t.Run("invalid send", func(t *testing.T) {
		agentDir := t.TempDir()
		h := startAdapter(t, agentDir, nil)
		waitReady(t, h)
		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "e1", Text: "   ", Mode: "followup"})
		res := h.WaitResult(t, "e1", 5*time.Second)
		if res.OKValue() || res.Error == nil || res.Error.Code != "INVALID_ARGUMENT" {
			t.Fatalf("empty text result = ok:%v err:%v", res.OKValue(), res.Error)
		}
		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "e2", Text: "x", Mode: "bogus"})
		res = h.WaitResult(t, "e2", 5*time.Second)
		if res.OKValue() || res.Error == nil || res.Error.Code != "UNSUPPORTED_MODE" {
			t.Fatalf("bad mode result = ok:%v err:%v", res.OKValue(), res.Error)
		}
		h.Send(t, adapterproto.Inbound{Type: "stop"})
		if err := h.WaitExit(t, 10*time.Second); err != nil {
			t.Fatalf("exit: %v", err)
		}
	})
	t.Run("missing binary", func(t *testing.T) {
		agentDir := t.TempDir()
		cfg := opencode.Config{
			Config: adapterproto.Config{
				AgentID: "ag-opencode-missing", Runtime: "opencode", Cwd: agentDir,
				Env: map[string]string{"AG_AGENT_DIR": agentDir},
			},
			OpencodeBin: filepath.Join(agentDir, "no-such-opencode"),
		}
		adapter, err := opencode.New(cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		h := testutil.StartAdapter(t, adapter.Run)
		fatal := h.WaitFrame(t, 10*time.Second, func(f *adapterproto.Frame) bool { return f.Type == "fatal" })
		if fatal.Error == nil || fatal.Error.Code != "RUNTIME_NOT_FOUND" {
			t.Fatalf("fatal = %+v, want RUNTIME_NOT_FOUND", fatal.Error)
		}
		if err := h.WaitExit(t, 10*time.Second); err == nil {
			t.Fatalf("adapter exited nil after RUNTIME_NOT_FOUND")
		}
	})
}
