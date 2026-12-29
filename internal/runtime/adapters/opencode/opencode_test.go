package opencode_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/opencode"
	"agent-groups/internal/runtime/adapters/testutil"
)

type rec = map[string]any

func fakeBin(t *testing.T) string {
	t.Helper()
	return testutil.Build(t, "internal/runtime/adapters/opencode/testdata/fakeopencode")
}

func startAdapter(t *testing.T, agentDir string, mutate func(*opencode.Config)) *testutil.Harness {
	t.Helper()
	cfg := opencode.Config{
		Config: adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-opencode-test",
				Runtime:        "opencode",
				PermissionMode: "workspace-write",
			},
			Cwd: agentDir,
			Env: map[string]string{"AG_AGENT_DIR": agentDir},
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

func waitReady(t *testing.T, h *testutil.Harness, wantSession string, wantResumed bool) *adapterproto.Frame {
	t.Helper()
	ready := h.WaitFrame(t, 15*time.Second, func(f *adapterproto.Frame) bool { return f.Type == "ready" })
	if ready.Protocol != adapterproto.Protocol {
		t.Fatalf("ready.protocol = %d, want %d", ready.Protocol, adapterproto.Protocol)
	}
	if ready.Runtime != "opencode" {
		t.Fatalf("ready.runtime = %q, want opencode", ready.Runtime)
	}
	if !strings.HasPrefix(ready.SessionID, "ses_") {
		t.Fatalf("ready.sessionId = %q, want ses_*", ready.SessionID)
	}
	if wantSession != "" && ready.SessionID != wantSession {
		t.Fatalf("ready.sessionId = %q, want %q", ready.SessionID, wantSession)
	}
	if ready.Resumed != wantResumed {
		t.Fatalf("ready.resumed = %v, want %v", ready.Resumed, wantResumed)
	}
	return ready
}

func waitEvent(t *testing.T, h *testutil.Harness, timeout time.Duration, event string, pred func(map[string]any) bool) *adapterproto.Frame {
	t.Helper()
	return h.WaitFrame(t, timeout, func(f *adapterproto.Frame) bool {
		if f.Type != "event" || f.Event != event {
			return false
		}
		var data map[string]any
		_ = json.Unmarshal(f.Data, &data)
		return pred == nil || pred(data)
	})
}

func waitData(t *testing.T, h *testutil.Harness, timeout time.Duration, event string, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	f := waitEvent(t, h, timeout, event, pred)
	var data map[string]any
	_ = json.Unmarshal(f.Data, &data)
	return data
}

func waitTurnEnd(t *testing.T, h *testutil.Harness, requestID, reason string) map[string]any {
	t.Helper()
	return waitData(t, h, 10*time.Second, "turn.end", func(data map[string]any) bool {
		if data["requestId"] != requestID {
			return false
		}
		if reason != "" && data["reason"] != reason {
			t.Fatalf("turn.end reason = %v, want %q (%v)", data["reason"], reason, data)
		}
		return true
	})
}

// waitTextContains accumulates streamed text events until the accumulated text
// contains want, and returns the full accumulated text.
func waitTextContains(t *testing.T, h *testutil.Harness, timeout time.Duration, want string) string {
	t.Helper()
	var b strings.Builder
	waitEvent(t, h, timeout, "text", func(data map[string]any) bool {
		if s, ok := data["text"].(string); ok {
			b.WriteString(s)
		}
		return strings.Contains(b.String(), want)
	})
	return b.String()
}

func readRecords(t *testing.T, path string) []rec {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fake records: %v", err)
	}
	var out []rec
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var r rec
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("decode fake record: %v (%s)", err, line)
		}
		out = append(out, r)
	}
	return out
}

func recordsOf(recs []rec, typ string) []rec {
	var out []rec
	for _, r := range recs {
		if r["type"] == typ {
			out = append(out, r)
		}
	}
	return out
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("value is not an object: %#v", v)
	}
	return m
}

func recordString(t *testing.T, rs ...rec) string {
	t.Helper()
	var b strings.Builder
	for _, r := range rs {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatalf("marshal record: %v", err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return b.String()
}

func waitProcessGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server process %d is still alive after %s", pid, timeout)
}

func num(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return -1
}

// TestUsageDeltaAcrossTurns verifies session.usage.updated cumulative tokens
// are converted to per-turn deltas on turn.end (input/output/reasoning/cache).
func TestUsageDeltaAcrossTurns(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("FAKE_OPENCODE_USAGE_TURNS", `[
		{"input":10,"output":4,"reasoning":2,"cache":{"read":1,"write":1}},
		{"input":25,"output":9,"reasoning":3,"cache":{"read":4,"write":2}}
	]`)
	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "turn one", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 send_result = %+v", res)
	}
	raw1 := waitData(t, h, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	if tokens, ok := raw1["tokens"].(map[string]any); !ok || num(tokens["input"]) != 10 {
		t.Fatalf("turn1 raw usage event = %#v, want cumulative input 10", raw1)
	}
	end1 := waitTurnEnd(t, h, "r1", "end_turn")
	assertTurnUsage(t, "turn1", end1["usage"], 10, 4, 2, 1, 1)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "turn two", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 send_result = %+v", res)
	}
	raw2 := waitData(t, h, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	if tokens, ok := raw2["tokens"].(map[string]any); !ok || num(tokens["input"]) != 25 {
		t.Fatalf("turn2 raw usage event = %#v, want cumulative input 25", raw2)
	}
	end2 := waitTurnEnd(t, h, "r2", "end_turn")
	assertTurnUsage(t, "turn2", end2["usage"], 15, 5, 1, 3, 1)

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit after stop: %v", err)
	}
}

// TestUsageRollbackUsesCurrentValue verifies a cumulative counter that goes
// backwards is treated as the current value for that turn (no negative delta).
func TestUsageRollbackUsesCurrentValue(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("FAKE_OPENCODE_USAGE_TURNS", `[
		{"input":100,"output":200,"reasoning":10,"cache":{"read":5,"write":5}},
		{"input":130,"output":20,"reasoning":12,"cache":{"read":2,"write":7}}
	]`)
	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "turn one", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 send_result = %+v", res)
	}
	waitData(t, h, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	end1 := waitTurnEnd(t, h, "r1", "end_turn")
	assertTurnUsage(t, "turn1", end1["usage"], 100, 200, 10, 5, 5)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "turn two", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 send_result = %+v", res)
	}
	waitData(t, h, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	end2 := waitTurnEnd(t, h, "r2", "end_turn")
	// input advanced 100->130 (delta 30); output/read rolled back (use current
	// 20/2); reasoning advanced 10->12 (delta 2); write advanced 5->7 (delta 2).
	assertTurnUsage(t, "turn2", end2["usage"], 30, 20, 2, 2, 2)

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit after stop: %v", err)
	}
}

// TestUsageAbsentNoTurnEndUsage verifies turn.end carries no usage when the
// session emitted no usage update.
func TestUsageAbsentNoTurnEndUsage(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("FAKE_OPENCODE_NO_USAGE", "1")
	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "no usage", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 send_result = %+v", res)
	}
	end := waitTurnEnd(t, h, "r1", "end_turn")
	if usage, ok := end["usage"]; ok {
		t.Fatalf("turn.end unexpectedly carried usage: %#v", usage)
	}

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit after stop: %v", err)
	}
}

// TestUsageDeltaResumesFromPersistedBaseline proves a resumed session after
// adapter restart reports only the new per-turn delta: turn 1 emits cumulative
// 12, then after restart turn 2 emits cumulative 24 and turn.end reports 12
// (not 24).
func TestUsageDeltaResumesFromPersistedBaseline(t *testing.T) {
	agentDir := t.TempDir()
	h1 := startAdapter(t, agentDir, nil)
	ready1 := waitReady(t, h1, "", false)
	sid := ready1.SessionID

	h1.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "first", Mode: "followup"})
	if res := h1.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 send_result = %+v", res)
	}
	waitData(t, h1, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	assertTurnUsage(t, "turn1", waitTurnEnd(t, h1, "r1", "end_turn")["usage"], 12, 6, 0, 0, 0)
	h1.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h1.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter1 exit: %v", err)
	}

	statePath := filepath.Join(agentDir, "opencode", "usage.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read persisted usage baseline: %v", err)
	}
	var persisted map[string]any
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("decode persisted usage baseline: %v", err)
	}
	if persisted["sessionId"] != sid || num(persisted["input"]) != 12 || num(persisted["output"]) != 6 {
		t.Fatalf("persisted usage baseline = %#v, want session %s input 12 output 6", persisted, sid)
	}
	if info, err := os.Stat(statePath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("usage baseline file mode = %v err=%v, want 0600", info, err)
	}

	h2 := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.SessionID = sid })
	waitReady(t, h2, sid, true)
	h2.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "second", Mode: "followup"})
	if res := h2.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 send_result = %+v", res)
	}
	raw2 := waitData(t, h2, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	if tokens, ok := raw2["tokens"].(map[string]any); !ok || num(tokens["input"]) != 24 {
		t.Fatalf("turn2 raw usage event = %#v, want cumulative input 24", raw2)
	}
	assertTurnUsage(t, "turn2 resumed", waitTurnEnd(t, h2, "r2", "end_turn")["usage"], 12, 6, 0, 0, 0)
	h2.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h2.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter2 exit: %v", err)
	}
}

func assertTurnUsage(t *testing.T, label string, raw any, input, output, reasoning, cacheRead, cacheWrite float64) {
	t.Helper()
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("%s: turn.end usage = %#v, want object", label, raw)
	}
	cache, _ := m["cache"].(map[string]any)
	got := map[string]float64{
		"input": num(m["input"]), "output": num(m["output"]), "reasoning": num(m["reasoning"]),
		"cache.read": num(cache["read"]), "cache.write": num(cache["write"]),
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
}

// TestResidentTurnsAndEvents covers the core resident-driver contract: one
// server process and one session serve multiple turns; text streams without
// loss/duplication; tool, usage and turn events map; stop cleans up the server.
func TestResidentTurnsAndEvents(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)

	h := startAdapter(t, agentDir, nil)
	ready := waitReady(t, h, "", false)
	if ready.Model != "deepseek-v4.1-flash-free" || ready.Provider != "opencode" {
		t.Fatalf("ready model/provider = %q/%q, want default free model", ready.Model, ready.Provider)
	}
	if ready.RuntimeVersion != "opencode v2.6.0 (fake)" {
		t.Fatalf("ready.runtimeVersion = %q, want probed --version", ready.RuntimeVersion)
	}
	sid := ready.SessionID

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hello opencode USE_TOOL", Mode: "followup"})
	res := h.WaitResult(t, "r1", 10*time.Second)
	if !res.OKValue() || res.Mode() != "followup" || res.Degraded != nil && *res.Degraded {
		t.Fatalf("send_result = ok:%v applied:%q degraded:%v err:%v", res.OKValue(), res.Mode(), res.Degraded, res.Error)
	}
	waitEvent(t, h, 10*time.Second, "turn.start", func(d map[string]any) bool { return d["requestId"] == "r1" })
	waitData(t, h, 10*time.Second, "status", func(d map[string]any) bool {
		return d["phase"] == "tool_start" && d["tool"] == "platform_room_say" && d["toolCallId"] == "call-1"
	})
	waitData(t, h, 10*time.Second, "status", func(d map[string]any) bool {
		return d["phase"] == "tool_end" && d["tool"] == "platform_room_say" && d["toolCallId"] == "call-1" && d["ok"] == true
	})
	wantText1 := fmt.Sprintf("tool=platform_room_say; turn=1; session=%s; echo=hello opencode USE_TOOL", sid)
	text1 := waitTextContains(t, h, 10*time.Second, "echo=hello opencode USE_TOOL")
	if text1 != wantText1 {
		t.Fatalf("turn1 text = %q, want %q", text1, wantText1)
	}
	usage := waitData(t, h, 10*time.Second, "usage", func(d map[string]any) bool {
		return d["tokens"] != nil
	})
	if tokens, ok := usage["tokens"].(map[string]any); !ok || num(tokens["input"]) != 12 {
		t.Fatalf("usage event = %#v", usage)
	}
	end1 := waitTurnEnd(t, h, "r1", "end_turn")
	if num(end1["toolCalls"]) != 1 {
		t.Fatalf("turn.end toolCalls = %v, want 1", end1["toolCalls"])
	}
	if end1["usage"] == nil {
		t.Fatalf("turn.end missing usage: %#v", end1)
	}

	// Second turn on the SAME server process and session.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "second turn", Mode: "followup"})
	if res2 := h.WaitResult(t, "r2", 10*time.Second); !res2.OKValue() || res2.Mode() != "followup" {
		t.Fatalf("r2 send_result = ok:%v applied:%q", res2.OKValue(), res2.Mode())
	}
	waitEvent(t, h, 10*time.Second, "turn.start", func(d map[string]any) bool { return d["requestId"] == "r2" })
	wantText2 := fmt.Sprintf("turn=2; session=%s; echo=second turn", sid)
	text2 := waitTextContains(t, h, 10*time.Second, "echo=second turn")
	if text2 != wantText2 {
		t.Fatalf("turn2 text = %q, want %q", text2, wantText2)
	}
	waitData(t, h, 10*time.Second, "usage", func(d map[string]any) bool { return d["tokens"] != nil })
	waitTurnEnd(t, h, "r2", "end_turn")

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit after stop: %v", err)
	}

	recs := readRecords(t, recordPath)
	starts := recordsOf(recs, "server_start")
	if len(starts) != 1 {
		t.Fatalf("server_start records = %d, want 1 (single resident server): %s", len(starts), recordString(t, starts...))
	}
	argsJSON := recordString(t, starts[0])
	for _, flag := range []string{`"serve"`, `"--stdio"`, `"--port"`, `"0"`, `"--hostname"`, `"127.0.0.1"`} {
		if !strings.Contains(argsJSON, flag) {
			t.Fatalf("server argv missing %s: %s", flag, argsJSON)
		}
	}
	if strings.Contains(argsJSON, "run") {
		t.Fatalf("server argv must not use one-shot run: %s", argsJSON)
	}
	env := asMap(t, starts[0]["env"])
	if env["HOME"] != filepath.Join(agentDir, "opencode-home") {
		t.Fatalf("child HOME = %v, want isolated %s", env["HOME"], filepath.Join(agentDir, "opencode-home"))
	}
	if env["PWD"] != agentDir {
		t.Fatalf("child PWD = %v, want %s", env["PWD"], agentDir)
	}
	if env["OPENCODE_DISABLE_PROJECT_CONFIG"] != "1" {
		t.Fatalf("child env missing OPENCODE_DISABLE_PROJECT_CONFIG=1: %v", env)
	}
	if env["OPENCODE_PASSWORD_SET"] != "true" {
		t.Fatalf("child env missing generated OPENCODE_PASSWORD: %v", env)
	}

	creates := recordsOf(recs, "session_create")
	if len(creates) != 1 {
		t.Fatalf("session_create records = %d, want 1", len(creates))
	}
	permJSON := recordString(t, creates[0])
	for _, want := range []string{"*hub.log*", "*hub-data*", "*/.agent-groups*", "*auth.json*", "*opencode.db*", "deny", `"platform_*"`, `"allow"`} {
		if !strings.Contains(permJSON, want) {
			t.Fatalf("session permissions ruleset missing %q: %s", want, permJSON)
		}
	}
	if _, hasAuto := creates[0]["--auto"]; hasAuto {
		t.Fatalf("session_create unexpectedly carries --auto: %s", permJSON)
	}

	prompts := recordsOf(recs, "prompt")
	if len(prompts) != 2 {
		t.Fatalf("prompt records = %d, want 2", len(prompts))
	}
	for i, p := range prompts {
		if p["sessionID"] != sid {
			t.Fatalf("prompt[%d] sessionID = %v, want %s", i, p["sessionID"], sid)
		}
		if p["delivery"] != "queue" {
			t.Fatalf("prompt[%d] delivery = %v, want queue", i, p["delivery"])
		}
	}

	// stop closed the resident server and left no orphan.
	waitProcessGone(t, int(num(starts[0]["pid"])), 5*time.Second)
}

// TestPromptAndMCPConfigAreIsolated checks the per-agent HOME/XDG/config
// isolation, instructions + MCP config rendering and that secrets stay out of
// files, records and frames.
func TestPromptAndMCPConfigAreIsolated(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	const marker = "OC_PROMPT_MARKER_9f3a"
	const token = "tok_super_secret_opencode_test_123456"
	const mcpURL = "http://127.0.0.1:59999/mcp"

	h := startAdapter(t, agentDir, func(cfg *opencode.Config) {
		cfg.SystemPrompt = "You are a test agent.\n" + marker + "\n"
		cfg.MCP = adapterproto.MCP{URL: mcpURL}
		cfg.Env["AG_AGENT_TOKEN"] = token
	})
	ready := waitReady(t, h, "", false)
	_ = ready

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "ping", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("send failed: %v", res.Error)
	}
	waitTurnEnd(t, h, "r1", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}

	configDir := filepath.Join(agentDir, "opencode")
	instrPath := filepath.Join(configDir, "instructions.md")
	configPath := filepath.Join(configDir, "opencode.json")
	if info, err := os.Stat(configDir); err != nil {
		t.Fatalf("config dir missing: %v", err)
	} else if info.Mode().Perm() != 0o700 {
		t.Fatalf("config dir mode = %v, want 0700", info.Mode().Perm())
	}
	if info, err := os.Stat(filepath.Join(agentDir, "opencode-home")); err != nil {
		t.Fatalf("opencode-home missing: %v", err)
	} else if info.Mode().Perm() != 0o700 {
		t.Fatalf("opencode-home mode = %v, want 0700", info.Mode().Perm())
	}
	instrInfo, err := os.Stat(instrPath)
	if err != nil {
		t.Fatalf("instructions.md missing: %v", err)
	}
	if instrInfo.Mode().Perm() != 0o600 {
		t.Fatalf("instructions.md mode = %v, want 0600", instrInfo.Mode().Perm())
	}
	instrData, _ := os.ReadFile(instrPath)
	if !strings.Contains(string(instrData), marker) {
		t.Fatalf("instructions.md missing system prompt marker")
	}
	cfgInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("opencode.json missing: %v", err)
	}
	if cfgInfo.Mode().Perm() != 0o600 {
		t.Fatalf("opencode.json mode = %v, want 0600", cfgInfo.Mode().Perm())
	}
	cfgData, _ := os.ReadFile(configPath)
	cfgText := string(cfgData)
	if strings.Contains(cfgText, token) {
		t.Fatalf("opencode.json leaked the agent token literal")
	}
	if strings.Contains(cfgText, "OPENCODE_PASSWORD") {
		t.Fatalf("opencode.json must not contain the server password")
	}
	var doc struct {
		Model        string   `json:"model"`
		Instructions []string `json:"instructions"`
		MCP          struct {
			Servers map[string]struct {
				Type     string            `json:"type"`
				URL      string            `json:"url"`
				OAuth    bool              `json:"oauth"`
				Protocol string            `json:"protocol"`
				Codemode bool              `json:"codemode"`
				Headers  map[string]string `json:"headers"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(cfgData, &doc); err != nil {
		t.Fatalf("decode opencode.json: %v", err)
	}
	if doc.Model != "opencode/deepseek-v4.1-flash-free" {
		t.Fatalf("config model = %q, want free default", doc.Model)
	}
	if len(doc.Instructions) != 1 || doc.Instructions[0] != instrPath {
		t.Fatalf("config instructions = %v, want [%s]", doc.Instructions, instrPath)
	}
	platform, ok := doc.MCP.Servers["platform"]
	if !ok {
		t.Fatalf("config MCP missing platform server: %s", cfgText)
	}
	if platform.Type != "remote" || platform.URL != mcpURL || platform.OAuth || platform.Protocol != "legacy" || platform.Codemode {
		t.Fatalf("platform MCP config mismatch: %+v", platform)
	}
	if platform.Headers["Authorization"] != "Bearer {env:AG_AGENT_TOKEN}" {
		t.Fatalf("platform MCP auth header = %q, want env interpolation", platform.Headers["Authorization"])
	}

	// The token stays out of every adapter-managed file (the fake's own record
	// contains the child env snapshot purely as a test assertion aid).
	for _, path := range []string{instrPath, configPath, filepath.Join(configDir, "session.txt")} {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), token) {
			t.Fatalf("%s leaked the agent token literal", path)
		}
	}
	recs := readRecords(t, recordPath)
	start := recordsOf(recs, "server_start")[0]
	env := asMap(t, start["env"])
	if env["AG_AGENT_TOKEN"] != token {
		t.Fatalf("child env did not receive AG_AGENT_TOKEN")
	}
	if env["OPENCODE_CONFIG"] != configPath || env["OPENCODE_CONFIG_DIR"] != configDir {
		t.Fatalf("child config env mismatch: %v", env)
	}
	if env["XDG_DATA_HOME"] != filepath.Join(agentDir, "opencode-home", ".local", "share") {
		t.Fatalf("child XDG_DATA_HOME = %v", env["XDG_DATA_HOME"])
	}
}

// TestQueueAndSteer verifies the explicit followup queue and native mid-turn
// steer delivery (no degradation), plus idle-steer degradation to followup.
func TestQueueAndSteer(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_SLEEP_MS", "400")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "first", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("r1 result = ok:%v mode:%q", res.OKValue(), res.Mode())
	}
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "queued second", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() || res.Mode() != "followup" {
		t.Fatalf("r2 result = ok:%v mode:%q", res.OKValue(), res.Mode())
	}
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r3", Text: "steer mid", Mode: "steer"})
	res3 := h.WaitResult(t, "r3", 10*time.Second)
	if !res3.OKValue() || res3.Mode() != "steer" {
		t.Fatalf("mid-turn steer result = ok:%v applied:%q err:%v", res3.OKValue(), res3.Mode(), res3.Error)
	}
	if res3.Degraded != nil && *res3.Degraded {
		t.Fatalf("mid-turn steer must not be degraded")
	}

	end1 := waitTurnEnd(t, h, "r1", "end_turn")
	if num(end1["steers"]) != 1 {
		t.Fatalf("turn.end steers = %v, want 1", end1["steers"])
	}
	waitTurnEnd(t, h, "r2", "end_turn")

	// Idle steer starts a fresh turn and is explicitly reported as degraded.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r4", Text: "idle steer", Mode: "steer"})
	res4 := h.WaitResult(t, "r4", 10*time.Second)
	if !res4.OKValue() || res4.Mode() != "followup" {
		t.Fatalf("idle steer result = ok:%v applied:%q", res4.OKValue(), res4.Mode())
	}
	if res4.Degraded == nil || !*res4.Degraded {
		t.Fatalf("idle steer must be flagged degraded=true")
	}
	if res4.DegradeReason != "agent-idle" {
		t.Fatalf("idle steer degradeReason = %q, want agent-idle", res4.DegradeReason)
	}
	waitTurnEnd(t, h, "r4", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}

	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "server_start")); n != 1 {
		t.Fatalf("server_start records = %d, want 1", n)
	}
	prompts := recordsOf(recs, "prompt")
	if len(prompts) != 4 {
		t.Fatalf("prompt records = %d, want 4: %s", len(prompts), recordString(t, recs...))
	}
	// Wire order: r1 immediate, r3 steer sent inside the running turn, r2 queued
	// locally and sent after r1 finished, r4 idle steer as a new turn.
	got := []string{}
	for _, p := range prompts {
		got = append(got, fmt.Sprintf("%v:%v:%v", p["text"], p["delivery"], p["steered"]))
	}
	want := []string{"first:queue:false", "steer mid:steer:true", "queued second:queue:false", "idle steer:queue:false"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("prompt wire sequence = %v, want %v", got, want)
	}
}

// TestCancelInterruptAndRecover verifies cancel → POST /interrupt →
// execution.interrupted → turn.end cancelled, with the same server/session
// serving the next turn.
func TestCancelInterruptAndRecover(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	waitEvent(t, h, 10*time.Second, "turn.start", func(d map[string]any) bool { return d["requestId"] == "r1" })
	time.Sleep(250 * time.Millisecond)

	h.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
	cres := h.WaitResult(t, "c1", 10*time.Second)
	if cres.Type != "cancel_result" || !cres.OKValue() || cres.Cancelled == nil || !*cres.Cancelled {
		t.Fatalf("cancel_result = %+v", cres)
	}
	waitTurnEnd(t, h, "r1", "cancelled")

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after cancel", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 result: %v", res.Error)
	}
	text := waitTextContains(t, h, 10*time.Second, "echo=after cancel")
	if !strings.Contains(text, "echo=after cancel") {
		t.Fatalf("r2 text = %q", text)
	}
	waitTurnEnd(t, h, "r2", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}

	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "server_start")); n != 1 {
		t.Fatalf("server_start = %d, want 1 (same resident server reused after cancel)", n)
	}
	if n := len(recordsOf(recs, "interrupt")); n != 1 {
		t.Fatalf("interrupt calls = %d, want 1", n)
	}
	prompts := recordsOf(recs, "prompt")
	if len(prompts) != 2 || prompts[1]["text"] != "after cancel" {
		t.Fatalf("prompts = %s", recordString(t, prompts...))
	}
}

// TestTurnTimeoutIsReportedAndRecoverable verifies the per-turn timeout maps to
// an error event (TURN_TIMEOUT) + turn.end timeout and the server stays usable.
func TestTurnTimeoutIsReportedAndRecoverable(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")

	h := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.TurnTimeoutMs = 300 })
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	waitData(t, h, 10*time.Second, "error", func(d map[string]any) bool {
		return d["code"] == "TURN_TIMEOUT" && d["retryable"] == true
	})
	waitTurnEnd(t, h, "r1", "timeout")

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after timeout", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 result: %v", res.Error)
	}
	text := waitTextContains(t, h, 10*time.Second, "echo=after timeout")
	if !strings.Contains(text, "echo=after timeout") {
		t.Fatalf("r2 text = %q", text)
	}
	waitTurnEnd(t, h, "r2", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "server_start")); n != 1 {
		t.Fatalf("server_start = %d, want 1 (server reused after timeout)", n)
	}
	if n := len(recordsOf(recs, "interrupt")); n != 1 {
		t.Fatalf("interrupt calls = %d, want 1", n)
	}
}

// TestTurnIdleTimeoutResetsOnProgress proves the OpenCode turn timeout is an
// inactivity budget rather than a wall-clock per-turn cap: a turn that runs
// several times longer than TurnTimeoutMs but keeps emitting meaningful
// progress for its active session finishes normally with no TURN_TIMEOUT.
func TestTurnIdleTimeoutResetsOnProgress(t *testing.T) {
	for _, kind := range []string{"text", "tool", "usage", "permission"} {
		t.Run(kind, func(t *testing.T) {
			const timeoutMs = 300
			agentDir := t.TempDir()
			recordPath := filepath.Join(t.TempDir(), "record.jsonl")
			t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
			t.Setenv("FAKE_OPENCODE_SLEEP_MS", "800")
			t.Setenv("FAKE_OPENCODE_PROGRESS_MS", "50")
			t.Setenv("FAKE_OPENCODE_PROGRESS_KIND", kind)

			h := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.TurnTimeoutMs = timeoutMs })
			waitReady(t, h, "", false)

			h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "long progressive", Mode: "followup"})
			if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
				t.Fatalf("r1 result: %v", res.Error)
			}
			text := waitTextContains(t, h, 10*time.Second, "echo=long progressive")
			if !strings.Contains(text, "echo=long progressive") {
				t.Fatalf("r1 text = %q", text)
			}
			waitTurnEnd(t, h, "r1", "end_turn")
			h.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := h.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}
			recs := readRecords(t, recordPath)
			if n := len(recordsOf(recs, "interrupt")); n != 0 {
				t.Fatalf("interrupt calls = %d, want 0 (progressing turn must not time out)", n)
			}
			if n := len(recordsOf(recs, "server_start")); n != 1 {
				t.Fatalf("server_start = %d, want 1", n)
			}
		})
	}
}

// TestForeignSessionProgressDoesNotExtendIdleTimeout proves progress events
// for another session cannot keep a silent, stalled turn alive: it still times
// out with the existing TURN_TIMEOUT shape, is interrupted and recoverable.
func TestForeignSessionProgressDoesNotExtendIdleTimeout(t *testing.T) {
	const timeoutMs = 300
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")
	t.Setenv("FAKE_OPENCODE_FOREIGN_PROGRESS_MS", "30")

	h := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.TurnTimeoutMs = timeoutMs })
	waitReady(t, h, "", false)

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang with foreign noise", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	errData := waitData(t, h, 10*time.Second, "error", func(d map[string]any) bool {
		return d["code"] == "TURN_TIMEOUT"
	})
	if errData["retryable"] != true {
		t.Fatalf("TURN_TIMEOUT retryable = %v, want true", errData["retryable"])
	}
	if msg, _ := errData["message"].(string); !strings.Contains(msg, "opencode turn did not finish within") {
		t.Fatalf("TURN_TIMEOUT message = %q", msg)
	}
	waitTurnEnd(t, h, "r1", "timeout")

	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after foreign progress", Mode: "followup"})
	if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 result: %v", res.Error)
	}
	text := waitTextContains(t, h, 10*time.Second, "echo=after foreign progress")
	if !strings.Contains(text, "echo=after foreign progress") {
		t.Fatalf("r2 text = %q", text)
	}
	waitTurnEnd(t, h, "r2", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "server_start")); n != 1 {
		t.Fatalf("server_start = %d, want 1 (server reused after timeout)", n)
	}
	if n := len(recordsOf(recs, "interrupt")); n != 1 {
		t.Fatalf("interrupt calls = %d, want 1", n)
	}
}

// TestIdleTimerStopsAfterTurnEndAndCancel verifies the per-turn idle timer is
// stopped at normal turn end and at cancel: waiting longer than the timeout
// while idle produces no TURN_TIMEOUT/interrupt and the next turn still works.
func TestIdleTimerStopsAfterTurnEndAndCancel(t *testing.T) {
	t.Run("after turn end", func(t *testing.T) {
		const timeoutMs = 200
		agentDir := t.TempDir()
		recordPath := filepath.Join(t.TempDir(), "record.jsonl")
		t.Setenv("FAKE_OPENCODE_RECORD", recordPath)

		h := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.TurnTimeoutMs = timeoutMs })
		waitReady(t, h, "", false)

		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "quick one", Mode: "followup"})
		if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
			t.Fatalf("r1 result: %v", res.Error)
		}
		waitTextContains(t, h, 10*time.Second, "echo=quick one")
		waitTurnEnd(t, h, "r1", "end_turn")
		time.Sleep(350 * time.Millisecond) // > timeout, while idle

		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "second one", Mode: "followup"})
		if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
			t.Fatalf("r2 result: %v", res.Error)
		}
		waitTextContains(t, h, 10*time.Second, "echo=second one")
		waitTurnEnd(t, h, "r2", "end_turn")
		h.Send(t, adapterproto.Inbound{Type: "stop"})
		if err := h.WaitExit(t, 10*time.Second); err != nil {
			t.Fatalf("adapter exit: %v", err)
		}
		recs := readRecords(t, recordPath)
		if n := len(recordsOf(recs, "interrupt")); n != 0 {
			t.Fatalf("interrupt calls = %d, want 0", n)
		}
		if n := len(recordsOf(recs, "server_start")); n != 1 {
			t.Fatalf("server_start = %d, want 1", n)
		}
	})

	t.Run("after cancel", func(t *testing.T) {
		const timeoutMs = 250
		agentDir := t.TempDir()
		recordPath := filepath.Join(t.TempDir(), "record.jsonl")
		t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
		t.Setenv("FAKE_OPENCODE_HANG_FIRST", "1")

		h := startAdapter(t, agentDir, func(cfg *opencode.Config) { cfg.TurnTimeoutMs = timeoutMs })
		waitReady(t, h, "", false)

		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "hang please", Mode: "followup"})
		if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
			t.Fatalf("r1 result: %v", res.Error)
		}
		waitEvent(t, h, 10*time.Second, "turn.start", func(d map[string]any) bool { return d["requestId"] == "r1" })
		h.Send(t, adapterproto.Inbound{Type: "cancel", RequestID: "c1"})
		cres := h.WaitResult(t, "c1", 10*time.Second)
		if cres.Type != "cancel_result" || !cres.OKValue() || cres.Cancelled == nil || !*cres.Cancelled {
			t.Fatalf("cancel_result = %+v", cres)
		}
		waitTurnEnd(t, h, "r1", "cancelled")
		time.Sleep(350 * time.Millisecond) // > timeout, while idle

		h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "after cancel", Mode: "followup"})
		if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
			t.Fatalf("r2 result: %v", res.Error)
		}
		waitTextContains(t, h, 10*time.Second, "echo=after cancel")
		waitTurnEnd(t, h, "r2", "end_turn")
		h.Send(t, adapterproto.Inbound{Type: "stop"})
		if err := h.WaitExit(t, 10*time.Second); err != nil {
			t.Fatalf("adapter exit: %v", err)
		}
		recs := readRecords(t, recordPath)
		if n := len(recordsOf(recs, "interrupt")); n != 1 {
			t.Fatalf("interrupt calls = %d, want 1 (only the cancel interrupt)", n)
		}
		if n := len(recordsOf(recs, "server_start")); n != 1 {
			t.Fatalf("server_start = %d, want 1", n)
		}
	})
}

// TestProviderErrorsMapAndRecover verifies structured provider failures map to
// the existing error taxonomy and the resident driver keeps serving afterwards.
func TestProviderErrorsMapAndRecover(t *testing.T) {
	cases := []struct {
		kind      string
		wantCode  string
		retryable bool
	}{
		{"quota", "RATE_LIMITED", false},
		{"free-limit", "RATE_LIMITED", false},
		{"auth", "AUTH_REQUIRED", false},
		{"model", "MODEL_UNAVAILABLE", false},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			agentDir := t.TempDir()
			recordPath := filepath.Join(t.TempDir(), "record.jsonl")
			t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
			t.Setenv("FAKE_OPENCODE_ERROR", tc.kind)
			t.Setenv("FAKE_OPENCODE_ERROR_ONCE", "1")

			h := startAdapter(t, agentDir, nil)
			waitReady(t, h, "", false)
			h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "fail once", Mode: "followup"})
			if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
				t.Fatalf("r1 result: %v", res.Error)
			}
			waitData(t, h, 10*time.Second, "error", func(d map[string]any) bool {
				return d["code"] == tc.wantCode && d["retryable"] == tc.retryable
			})
			waitTurnEnd(t, h, "r1", "error")

			h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "recover", Mode: "followup"})
			if res := h.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
				t.Fatalf("r2 result: %v", res.Error)
			}
			text := waitTextContains(t, h, 10*time.Second, "echo=recover")
			if !strings.Contains(text, "echo=recover") {
				t.Fatalf("r2 text = %q", text)
			}
			waitTurnEnd(t, h, "r2", "end_turn")
			h.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := h.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}
			recs := readRecords(t, recordPath)
			if n := len(recordsOf(recs, "server_start")); n != 1 {
				t.Fatalf("server_start = %d, want 1 (same server after provider error)", n)
			}
		})
	}
}

// TestServerCrashIsFatalToDriver verifies an unexpected server exit fails the
// active turn with RUNTIME_EXIT and returns an error so the supervisor restarts
// the driver (the persisted session id is reused for resume).
func TestServerCrashIsFatalToDriver(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_CRASH_ON_PROMPT", "1")

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "crash", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	waitData(t, h, 10*time.Second, "error", func(d map[string]any) bool {
		return d["code"] == "RUNTIME_EXIT" && d["retryable"] == false
	})
	waitTurnEnd(t, h, "r1", "error")
	if err := h.WaitExit(t, 10*time.Second); err == nil {
		t.Fatalf("adapter Run returned nil after server crash; want error so supervisor restarts")
	}
}

// TestSessionResumeAcrossRestart exercises stop→start: adapter 1 creates a
// session; a new adapter with the persisted session id sends POST /api/session
// with that id and continues the same session (turn counter continues).
func TestSessionResumeAcrossRestart(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)

	h1 := startAdapter(t, agentDir, nil)
	ready1 := waitReady(t, h1, "", false)
	sid := ready1.SessionID
	h1.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "first", Mode: "followup"})
	if res := h1.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("r1 result: %v", res.Error)
	}
	text1 := waitTextContains(t, h1, 10*time.Second, "echo=first")
	if !strings.Contains(text1, "turn=1") {
		t.Fatalf("r1 text = %q, want turn=1", text1)
	}
	waitTurnEnd(t, h1, "r1", "end_turn")
	h1.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h1.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter1 exit: %v", err)
	}
	recs1 := readRecords(t, recordPath)
	if n := len(recordsOf(recs1, "server_start")); n != 1 {
		t.Fatalf("server_start after first adapter = %d, want 1", n)
	}

	// New driver process for the same agent, resuming with the persisted id.
	h2 := startAdapter(t, agentDir, func(cfg *opencode.Config) {
		cfg.SessionID = sid
	})
	ready2 := waitReady(t, h2, sid, true)
	_ = ready2
	h2.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r2", Text: "second", Mode: "followup"})
	if res := h2.WaitResult(t, "r2", 10*time.Second); !res.OKValue() {
		t.Fatalf("r2 result: %v", res.Error)
	}
	text2 := waitTextContains(t, h2, 10*time.Second, "echo=second")
	want2 := fmt.Sprintf("turn=2; session=%s; echo=second", sid)
	if text2 != want2 {
		t.Fatalf("resumed turn text = %q, want %q", text2, want2)
	}
	waitTurnEnd(t, h2, "r2", "end_turn")
	h2.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h2.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter2 exit: %v", err)
	}

	recs := readRecords(t, recordPath)
	if n := len(recordsOf(recs, "server_start")); n != 2 {
		t.Fatalf("server_start = %d, want 2 (one per resident driver)", n)
	}
	creates := recordsOf(recs, "session_create")
	if len(creates) != 2 {
		t.Fatalf("session_create = %d, want 2", len(creates))
	}
	if id, _ := creates[0]["id"].(string); id != "" {
		t.Fatalf("first session_create id = %q, want empty (fresh)", id)
	}
	if creates[1]["id"] != sid {
		t.Fatalf("second session_create id = %v, want resumed %s", creates[1]["id"], sid)
	}
	// Resuming an existing session must align its stored model with the
	// current config (OpenCode keeps model on the session itself).
	switches := recordsOf(recs, "session_model_switch")
	if len(switches) != 1 || switches[0]["sessionID"] != sid {
		t.Fatalf("session_model_switch on resume = %s, want one for %s", recordString(t, switches...), sid)
	}
	prompts := recordsOf(recs, "prompt")
	if len(prompts) != 2 || prompts[0]["sessionID"] != sid || prompts[1]["sessionID"] != sid {
		t.Fatalf("prompts across restart = %s", recordString(t, prompts...))
	}
}

// TestPermissionAskedPolicy verifies the driver answers permission.asked
// events according to the mode/action/resource policy.
func TestPermissionAskedPolicy(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		action     string
		resource   string
		wantDecide string
	}{
		{"platform MCP tool allowed", "", "platform_room_say", "room_say", "once"},
		{"sensitive read rejected", "", "read", "/Users/x/.agent-groups/hub-data/state.db", "reject"},
		{"env read rejected", "", "read", ".env", "reject"},
		{"bash rejected in workspace-write", "", "bash", "ls -la", "reject"},
		{"bash allowed in danger-full-access", "danger-full-access", "bash", "echo hi", "once"},
		{"workspace edit allowed", "", "edit", "PLACEHOLDER", "once"},
		{"edit outside workspace rejected", "", "edit", "/tmp/elsewhere.txt", "reject"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agentDir := t.TempDir()
			recordPath := filepath.Join(t.TempDir(), "record.jsonl")
			t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
			t.Setenv("FAKE_OPENCODE_ASK_PERMISSION", "1")
			t.Setenv("FAKE_OPENCODE_PERM_ACTION", tc.action)
			resource := tc.resource
			if resource == "PLACEHOLDER" {
				resource = filepath.Join(agentDir, "notes.txt")
			}
			t.Setenv("FAKE_OPENCODE_PERM_RESOURCE", resource)

			h := startAdapter(t, agentDir, func(cfg *opencode.Config) {
				if tc.mode != "" {
					cfg.PermissionMode = tc.mode
				}
			})
			waitReady(t, h, "", false)
			h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "please ask", Mode: "followup"})
			if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
				t.Fatalf("r1 result: %v", res.Error)
			}
			waitData(t, h, 10*time.Second, "status", func(d map[string]any) bool {
				return d["phase"] == "permission" && d["decision"] == tc.wantDecide
			})
			text := waitTextContains(t, h, 10*time.Second, "permission="+tc.wantDecide)
			if !strings.Contains(text, "permission="+tc.wantDecide) {
				t.Fatalf("text = %q, want permission=%s", text, tc.wantDecide)
			}
			waitTurnEnd(t, h, "r1", "end_turn")
			h.Send(t, adapterproto.Inbound{Type: "stop"})
			if err := h.WaitExit(t, 10*time.Second); err != nil {
				t.Fatalf("adapter exit: %v", err)
			}
			recs := readRecords(t, recordPath)
			replies := recordsOf(recs, "permission_reply")
			if len(replies) != 1 {
				t.Fatalf("permission_reply records = %d, want 1", len(replies))
			}
			if replies[0]["decision"] != tc.wantDecide {
				t.Fatalf("permission_reply decision = %v, want %s", replies[0]["decision"], tc.wantDecide)
			}
		})
	}
}

func TestInvalidSendAndMissingBinary(t *testing.T) {
	agentDir := t.TempDir()
	recordPath := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)

	h := startAdapter(t, agentDir, nil)
	waitReady(t, h, "", false)
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "e1", Text: "   ", Mode: "followup"})
	if res := h.WaitResult(t, "e1", 5*time.Second); res.OKValue() || res.Error == nil || res.Error.Code != "INVALID_ARGUMENT" {
		t.Fatalf("empty text result = ok:%v err:%+v", res.OKValue(), res.Error)
	}
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "e2", Text: "hi", Mode: "bogus"})
	if res := h.WaitResult(t, "e2", 5*time.Second); res.OKValue() || res.Error == nil || res.Error.Code != "UNSUPPORTED_MODE" {
		t.Fatalf("bad mode result = ok:%v err:%+v", res.OKValue(), res.Error)
	}
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "still works", Mode: "followup"})
	if res := h.WaitResult(t, "r1", 10*time.Second); !res.OKValue() {
		t.Fatalf("valid send after invalid sends failed: %v", res.Error)
	}
	waitTurnEnd(t, h, "r1", "end_turn")
	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}

	// Missing binary surfaces RUNTIME_NOT_FOUND as a fatal frame and exit error.
	h2 := startAdapter(t, t.TempDir(), func(cfg *opencode.Config) {
		cfg.OpencodeBin = filepath.Join(t.TempDir(), "no-such-opencode")
	})
	fatal := h2.WaitFrame(t, 10*time.Second, func(f *adapterproto.Frame) bool {
		return f.Type == "fatal" || f.Type == "ready"
	})
	if fatal.Type != "fatal" || fatal.Error == nil || fatal.Error.Code != "RUNTIME_NOT_FOUND" {
		t.Fatalf("missing binary frame = %+v (error=%+v)", fatal, fatal.Error)
	}
	if err := h2.WaitExit(t, 10*time.Second); err == nil {
		t.Fatalf("missing binary: Run returned nil, want error")
	}
}
