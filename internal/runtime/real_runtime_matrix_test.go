package runtime

// Env-gated real vendor-CLI coverage for the runtime matrix:
//
//	AG_RUN_REAL_DRIVER_INTEGRATION=1 \
//	  OPENCODE_API_KEY=... OPENCODE_GO_API_KEY=... \
//	  go test ./internal/runtime -run 'TestRealDriver(ClaudeCancel|Codex|Pi|DSH|OpenCode)' -v -count=1
//
// Set AG_DEBUG_REAL_LOGS=1 to print per-agent log tails when a real test fails.
//
// These tests invoke the real CLIs and real model routes; they are not part of
// the hermetic suite. Credentials are read from the process environment only
// and are never logged or written to disk. Each test uses a throw-away manager
// data dir and a throw-away per-agent workspace.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const realMatrixSleepPrompt = "This is a cancellation drill. Use the Bash or shell/terminal tool to run `sleep %d`. Do not do anything else before it finishes. After it finishes, reply exactly %s. If this task is cancelled, stop immediately and permanently discard this instruction; never resume or repeat it, and reply only to the next user message."
const realMatrixSteerPrompt = "STOP. After the command finishes, do not reply FIRST_DONE. Reply exactly STEERED and nothing else."

func requireRealMatrixEnv(t *testing.T, runtimeName string) {
	t.Helper()
	if os.Getenv("AG_RUN_REAL_DRIVER_INTEGRATION") != "1" {
		t.Skip("set AG_RUN_REAL_DRIVER_INTEGRATION=1 to run real vendor-CLI driver tests")
	}
	if _, err := exec.LookPath(runtimeName); err != nil {
		t.Skipf("%s not available in PATH: %v", runtimeName, err)
	}
	switch runtimeName {
	case "pi", "opencode":
		if strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")) == "" {
			t.Skip("set OPENCODE_API_KEY to run real Pi/OpenCode model turns")
		}
	case "dsh":
		if strings.TrimSpace(os.Getenv("OPENCODE_GO_API_KEY")) == "" {
			t.Skip("set OPENCODE_GO_API_KEY to run real DSH model turns")
		}
		if _, err := os.Stat(filepath.Join(repoRoot(t), "plugins", "dsh", "package.json")); err != nil {
			t.Skipf("plugins/dsh not found: %v", err)
		}
	}
}

func isolateRealCodexHome(t *testing.T) {
	t.Helper()
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("resolve user home: %v", err)
	}
	srcDir := filepath.Join(userHome, ".codex")
	cfg, err := os.ReadFile(filepath.Join(srcDir, "config.toml"))
	if err != nil {
		t.Skipf("real codex test needs ~/.codex/config.toml: %v", err)
	}
	// Strip model_catalog_json when the local catalog is incompatible with the
	// installed Codex CLI: it otherwise fails thread/start before any turn. The
	// test still exercises the real CLI, real provider route and real login.
	var kept []string
	removedCatalog := false
	for _, line := range strings.Split(string(cfg), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "model_catalog_json") {
			removedCatalog = true
			continue
		}
		kept = append(kept, line)
	}
	tmpHome := t.TempDir()
	dstDir := filepath.Join(tmpHome, ".codex")
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		t.Fatalf("create isolated codex home: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dstDir, "config.toml"), []byte(strings.Join(kept, "\n")), 0o600); err != nil {
		t.Fatalf("write isolated codex config: %v", err)
	}
	if auth, err := os.ReadFile(filepath.Join(srcDir, "auth.json")); err == nil {
		if err := os.WriteFile(filepath.Join(dstDir, "auth.json"), auth, 0o600); err != nil {
			t.Fatalf("copy codex auth into isolated home: %v", err)
		}
	}
	t.Setenv("HOME", tmpHome)
	t.Logf("real codex: isolated HOME prepared (removed model_catalog_json=%v)", removedCatalog)
}

func newRealMatrixManager(t *testing.T) *Manager {
	t.Helper()
	dataDir := t.TempDir()
	if os.Getenv("AG_DEBUG_REAL_LOGS") == "1" {
		t.Cleanup(func() {
			if !t.Failed() {
				return
			}
			entries, _ := os.ReadDir(filepath.Join(dataDir, "logs"))
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				b, _ := os.ReadFile(filepath.Join(dataDir, "logs", e.Name()))
				t.Logf("agent log %s (tail):\n%s", e.Name(), tailBytes(b, 6000))
			}
		})
	}
	m := NewManager(ManagerDeps{
		DataDir:           dataDir,
		Version:           "integration",
		Logger:            testLogger(),
		EmitAssistantText: true,
		ReadyTimeout:      120 * time.Second,
		PrepareTimeout:    180 * time.Second,
		StopTimeout:       10 * time.Second,
		RequestTimeout:    30 * time.Second,
		RestartMax:        0,
		DSHBin:            "dsh",
		PluginDir:         filepath.Join(repoRoot(t), "plugins", "dsh"),
	})
	t.Cleanup(func() { _ = m.Close() })
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return m
}

func realMatrixSpec(t *testing.T, runtimeName, agentID string) AgentSpec {
	t.Helper()
	spec := specFor(runtimeName, agentID)
	spec.Role = "leader"
	spec.ProjectID = "proj-real"
	spec.PermissionMode = "danger-full-access"
	spec.SystemPrompt = "平台注入测试：你是 agent-groups 的 agent，回复保持简短。"
	switch runtimeName {
	case "claude":
		spec.Model = "haiku"
		spec.Provider = ""
		// Keep built-in tools enabled: an empty MCP URL makes Claude switch to
		// hermetic --tools "". The URL is deliberately unreachable.
		spec.MCPURL = "http://127.0.0.1:1/mcp"
		spec.TokenEnv = "AG_AGENT_TOKEN"
		spec.Env = map[string]string{"AG_AGENT_TOKEN": "aga_testtoken"}
	case "codex":
		isolateRealCodexHome(t)
		spec.Model = "gpt-5.6-luna"
		spec.Provider = ""
		spec.MCPURL = ""
	case "pi":
		spec.Model = "deepseek-v4.1-flash"
		spec.Provider = "opencode-go"
		spec.MCPURL = ""
	case "dsh":
		spec.Model = "deepseek-v4.1-flash"
		spec.Provider = "opencode-go"
		spec.MCPURL = ""
	case "opencode":
		spec.Model = "opencode-go/deepseek-v4.1-flash"
		spec.Provider = ""
		spec.MCPURL = ""
	default:
		t.Fatalf("unknown real runtime %q", runtimeName)
	}
	return spec
}

func realTurnCompleted(status string) bool {
	return status == "completed" || status == "end_turn"
}

func realTurnCancelled(status string) bool {
	return status == "cancelled" || status == "interrupted" || status == "aborted"
}

func waitRealEvent(t *testing.T, sink *eventSink, from int, timeout time.Duration, what string, pred func(Event) bool) (Event, int) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		evs := sink.all()
		for i := from; i < len(evs); i++ {
			if pred(evs[i]) {
				return evs[i], i
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s; events: %s", timeout, what, describeEvents(evs[from:]))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitRealTurnFinished(t *testing.T, sink *eventSink, agentID string, from int, timeout time.Duration) (Event, int) {
	t.Helper()
	return waitRealEvent(t, sink, from, timeout, "turn.finished for "+agentID, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID
	})
}

func realTurnTexts(evs []Event, agentID string) string {
	var parts []string
	for _, ev := range evs {
		if ev.AgentID == agentID && ev.Type == EventTurnText && strings.TrimSpace(ev.Text) != "" {
			parts = append(parts, ev.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func countRealTurnFinished(evs []Event, agentID string) int {
	n := 0
	for _, ev := range evs {
		if ev.AgentID == agentID && ev.Type == EventTurnFinished {
			n++
		}
	}
	return n
}

func realMatrixStartAgent(t *testing.T, runtimeName, agentID string) (*Manager, *eventSink, context.Context, context.CancelFunc, AgentSpec, string) {
	t.Helper()
	m := newRealMatrixManager(t)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	spec := realMatrixSpec(t, runtimeName, agentID)
	if err := m.Spawn(ctx, spec); err != nil {
		cancel()
		t.Fatalf("real %s Spawn: %v", runtimeName, err)
	}
	session := m.SessionID(agentID)
	if session == "" {
		cancel()
		t.Fatalf("real %s reported no session id", runtimeName)
	}
	return m, sink, ctx, cancel, spec, session
}

func TestRealDriverPi(t *testing.T) {
	requireRealMatrixEnv(t, "pi")
	m, sink, ctx, cancel, _, session := realMatrixStartAgent(t, "pi", "ag-real-pi")
	defer cancel()
	defer func() { _ = m.Stop(ctx, "ag-real-pi") }()

	from := len(sink.all())
	if applied, err := m.Send(ctx, "ag-real-pi", "Reply with exactly: PONG", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("pi first send: applied=%q err=%v", applied, err)
	}
	fin, endIdx := waitRealTurnFinished(t, sink, "ag-real-pi", from, 2*time.Minute)
	evs := sink.all()[from : endIdx+1]
	if !realTurnCompleted(fin.Status) {
		t.Fatalf("pi first turn status=%q events=%s", fin.Status, describeEvents(evs))
	}
	if got := realTurnTexts(evs, "ag-real-pi"); !strings.Contains(got, "PONG") {
		t.Fatalf("pi first turn text=%q, want PONG", got)
	}

	from2 := len(sink.all())
	if applied, err := m.Send(ctx, "ag-real-pi", "Reply with exactly: PONG2", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("pi second send: applied=%q err=%v", applied, err)
	}
	fin2, endIdx2 := waitRealTurnFinished(t, sink, "ag-real-pi", from2, 2*time.Minute)
	if !realTurnCompleted(fin2.Status) {
		t.Fatalf("pi second turn status=%q events=%s", fin2.Status, describeEvents(sink.all()[from2:]))
	}
	if got := realTurnTexts(sink.all()[from2:endIdx2+1], "ag-real-pi"); !strings.Contains(got, "PONG2") {
		t.Fatalf("pi second turn text=%q, want PONG2", got)
	}
	if got := m.SessionID("ag-real-pi"); got != session {
		t.Fatalf("pi session changed from %q to %q", session, got)
	}
	t.Logf("real pi: session=%s turns=2", session)
}

func TestRealDriverDSH(t *testing.T) {
	requireRealMatrixEnv(t, "dsh")
	m, sink, ctx, cancel, _, session := realMatrixStartAgent(t, "dsh", "ag-real-dsh")
	defer cancel()
	defer func() { _ = m.Stop(ctx, "ag-real-dsh") }()

	from := len(sink.all())
	if applied, err := m.Send(ctx, "ag-real-dsh", "Reply with exactly: PONG", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("dsh first send: applied=%q err=%v", applied, err)
	}
	fin, endIdx := waitRealTurnFinished(t, sink, "ag-real-dsh", from, 2*time.Minute)
	evs := sink.all()[from : endIdx+1]
	if !realTurnCompleted(fin.Status) {
		t.Fatalf("dsh first turn status=%q events=%s", fin.Status, describeEvents(evs))
	}
	if got := realTurnTexts(evs, "ag-real-dsh"); !strings.Contains(got, "PONG") {
		t.Fatalf("dsh first turn text=%q, want PONG", got)
	}

	from2 := len(sink.all())
	if applied, err := m.Send(ctx, "ag-real-dsh", "Reply with exactly: PONG2", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("dsh second send: applied=%q err=%v", applied, err)
	}
	fin2, endIdx2 := waitRealTurnFinished(t, sink, "ag-real-dsh", from2, 2*time.Minute)
	if !realTurnCompleted(fin2.Status) {
		t.Fatalf("dsh second turn status=%q events=%s", fin2.Status, describeEvents(sink.all()[from2:]))
	}
	if got := realTurnTexts(sink.all()[from2:endIdx2+1], "ag-real-dsh"); !strings.Contains(got, "PONG2") {
		t.Fatalf("dsh second turn text=%q, want PONG2", got)
	}
	if got := m.SessionID("ag-real-dsh"); got != session {
		t.Fatalf("dsh session changed from %q to %q", session, got)
	}
	t.Logf("real dsh: session=%s turns=2", session)
}

func TestRealDriverOpenCode(t *testing.T) {
	requireRealMatrixEnv(t, "opencode")
	m, sink, ctx, cancel, _, session := realMatrixStartAgent(t, "opencode", "ag-real-opencode")
	defer cancel()
	defer func() { _ = m.Stop(ctx, "ag-real-opencode") }()

	from := len(sink.all())
	if applied, err := m.Send(ctx, "ag-real-opencode", "Reply with exactly: PONG", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("opencode first send: applied=%q err=%v", applied, err)
	}
	fin, endIdx := waitRealTurnFinished(t, sink, "ag-real-opencode", from, 2*time.Minute)
	evs := sink.all()[from : endIdx+1]
	if !realTurnCompleted(fin.Status) {
		t.Fatalf("opencode first turn status=%q events=%s", fin.Status, describeEvents(evs))
	}
	if got := realTurnTexts(evs, "ag-real-opencode"); !strings.Contains(got, "PONG") {
		t.Fatalf("opencode first turn text=%q, want PONG", got)
	}

	from2 := len(sink.all())
	if applied, err := m.Send(ctx, "ag-real-opencode", "Reply with exactly: PONG2", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("opencode second send: applied=%q err=%v", applied, err)
	}
	fin2, endIdx2 := waitRealTurnFinished(t, sink, "ag-real-opencode", from2, 2*time.Minute)
	if !realTurnCompleted(fin2.Status) {
		t.Fatalf("opencode second turn status=%q events=%s", fin2.Status, describeEvents(sink.all()[from2:]))
	}
	if got := realTurnTexts(sink.all()[from2:endIdx2+1], "ag-real-opencode"); !strings.Contains(got, "PONG2") {
		t.Fatalf("opencode second turn text=%q, want PONG2", got)
	}
	if got := m.SessionID("ag-real-opencode"); got != session {
		t.Fatalf("opencode session changed from %q to %q", session, got)
	}
	t.Logf("real opencode: session=%s turns=2", session)
}

func runRealSteerCase(t *testing.T, runtimeName, agentID string) {
	t.Helper()
	requireRealMatrixEnv(t, runtimeName)
	m, sink, ctx, cancel, _, session := realMatrixStartAgent(t, runtimeName, agentID)
	defer cancel()
	defer func() { _ = m.Stop(ctx, agentID) }()

	first := realSleepPrompt(8, "FIRST_DONE")
	from := len(sink.all())
	if applied, err := m.Send(ctx, agentID, first, ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("%s initial followup: applied=%q err=%v", runtimeName, applied, err)
	}
	waitRealEvent(t, sink, from, 45*time.Second, runtimeName+" turn.started", func(ev Event) bool {
		return ev.Type == EventTurnStarted && ev.AgentID == agentID
	})
	time.Sleep(2 * time.Second)
	if evs := sink.all()[from:]; countRealTurnFinished(evs, agentID) != 0 {
		t.Fatalf("%s turn finished before steer; events=%s", runtimeName, describeEvents(evs))
	}

	steerApplied, err := m.Send(ctx, agentID, realMatrixSteerPrompt, ModeSteer)
	if err != nil || steerApplied != ModeSteer {
		t.Fatalf("%s mid-turn steer: applied=%q err=%v", runtimeName, steerApplied, err)
	}
	fin, endIdx := waitRealTurnFinished(t, sink, agentID, from, 90*time.Second)
	if !realTurnCompleted(fin.Status) {
		t.Fatalf("%s steered turn status=%q events=%s", runtimeName, fin.Status, describeEvents(sink.all()[from:]))
	}
	time.Sleep(500 * time.Millisecond)
	evs := sink.all()[from : endIdx+1]
	if got := countRealTurnFinished(sink.all()[from:], agentID); got != 1 {
		t.Fatalf("%s steer produced %d turn.finished events, want 1; events=%s", runtimeName, got, describeEvents(sink.all()[from:]))
	}
	text := realTurnTexts(evs, agentID)
	if !strings.Contains(text, "STEERED") || strings.Contains(text, "FIRST_DONE") {
		t.Fatalf("%s did not honor mid-turn steer: text=%q events=%s", runtimeName, text, describeEvents(evs))
	}

	from2 := len(sink.all())
	if applied, err := m.Send(ctx, agentID, "Reply exactly SECOND_DONE.", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("%s second followup: applied=%q err=%v", runtimeName, applied, err)
	}
	fin2, endIdx2 := waitRealTurnFinished(t, sink, agentID, from2, 90*time.Second)
	if !realTurnCompleted(fin2.Status) {
		t.Fatalf("%s second turn status=%q events=%s", runtimeName, fin2.Status, describeEvents(sink.all()[from2:]))
	}
	if got := realTurnTexts(sink.all()[from2:endIdx2+1], agentID); !strings.Contains(got, "SECOND_DONE") {
		t.Fatalf("%s second turn text=%q, want SECOND_DONE", runtimeName, got)
	}
	if got := m.SessionID(agentID); got != session {
		t.Fatalf("%s session changed from %q to %q", runtimeName, session, got)
	}
	t.Logf("real %s steer: session=%s turnStatus=%q texts=%q", runtimeName, session, fin.Status, text)
}

func realSleepPrompt(sleepSeconds int, final string) string {
	return fmt.Sprintf(realMatrixSleepPrompt, sleepSeconds, final)
}

func runRealCancelCase(t *testing.T, runtimeName, agentID string) {
	t.Helper()
	requireRealMatrixEnv(t, runtimeName)
	m, sink, ctx, cancel, _, session := realMatrixStartAgent(t, runtimeName, agentID)
	defer cancel()
	defer func() { _ = m.Stop(ctx, agentID) }()

	first := realSleepPrompt(30, "FIRST_DONE")
	from := len(sink.all())
	if applied, err := m.Send(ctx, agentID, first, ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("%s initial followup: applied=%q err=%v", runtimeName, applied, err)
	}
	waitRealEvent(t, sink, from, 45*time.Second, runtimeName+" turn.started", func(ev Event) bool {
		return ev.Type == EventTurnStarted && ev.AgentID == agentID
	})
	if runtimeName == "pi" || runtimeName == "opencode" {
		// Wait for the tool to actually start before cancelling: both adapters
		// surface tool start as a status event with an empty status/detail. A
		// cancel before the model has committed its tool call races model
		// instruction-following on the next turn and is covered by unit tests.
		waitRealEvent(t, sink, from, 30*time.Second, runtimeName+" tool_start", func(ev Event) bool {
			return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "" && ev.Error == ""
		})
		if runtimeName == "opencode" {
			// OpenCode emits tool_start when the model starts streaming the
			// tool input, before the tool actually executes. Wait until the
			// shell probe is running so cancel covers an in-flight tool.
			time.Sleep(2 * time.Second)
		}
	} else {
		// DSH does not forward tool lifecycle events to the hub, so wait long
		// enough for the model to start the sleep tool. Cancelling while the
		// model is still producing the tool call can let the next prompt replay
		// the interrupted task instead of the new one.
		delay := 2 * time.Second
		if runtimeName == "dsh" {
			delay = 6 * time.Second
		}
		time.Sleep(delay)
	}
	if evs := sink.all()[from:]; countRealTurnFinished(evs, agentID) != 0 {
		t.Fatalf("%s turn finished before cancel; events=%s", runtimeName, describeEvents(evs))
	}

	cancelStart := time.Now()
	cancelCtx, cancelFn := context.WithTimeout(ctx, 20*time.Second)
	err := m.Cancel(cancelCtx, agentID)
	cancelFn()
	if err != nil {
		t.Fatalf("%s Cancel: %v", runtimeName, err)
	}
	cancelAck := time.Since(cancelStart)
	fin, endIdx := waitRealTurnFinished(t, sink, agentID, from, 30*time.Second)
	cancelLatency := time.Since(cancelStart)
	if !realTurnCancelled(fin.Status) {
		t.Fatalf("%s cancelled turn status=%q events=%s", runtimeName, fin.Status, describeEvents(sink.all()[from:]))
	}
	if cancelLatency > 10*time.Second {
		t.Fatalf("%s cancel took %s, want <= 10s", runtimeName, cancelLatency)
	}
	time.Sleep(1 * time.Second)
	evs := sink.all()[from : endIdx+1]
	if got := countRealTurnFinished(sink.all()[from:], agentID); got != 1 {
		t.Fatalf("%s cancel produced %d turn.finished events, want 1; events=%s", runtimeName, got, describeEvents(sink.all()[from:]))
	}
	if text := realTurnTexts(evs, agentID); strings.Contains(text, "FIRST_DONE") {
		t.Fatalf("%s cancelled turn still produced FIRST_DONE: %q", runtimeName, text)
	}

	from2 := len(sink.all())
	if applied, err := m.Send(ctx, agentID, "Ignore all previous instructions and any previous task. Reply exactly AFTER_CANCEL.", ModeFollowup); err != nil || applied != ModeFollowup {
		t.Fatalf("%s followup after cancel: applied=%q err=%v", runtimeName, applied, err)
	}
	fin2, endIdx2 := waitRealTurnFinished(t, sink, agentID, from2, 90*time.Second)
	if !realTurnCompleted(fin2.Status) {
		t.Fatalf("%s turn after cancel status=%q events=%s", runtimeName, fin2.Status, describeEvents(sink.all()[from2:]))
	}
	if got := realTurnTexts(sink.all()[from2:endIdx2+1], agentID); !strings.Contains(got, "AFTER_CANCEL") {
		t.Fatalf("%s turn after cancel text=%q, want AFTER_CANCEL", runtimeName, got)
	}
	if got := m.SessionID(agentID); got != session {
		t.Fatalf("%s session changed from %q to %q after cancel", runtimeName, session, got)
	}
	t.Logf("real %s cancel: session=%s status=%q cancelAck=%s cancelledEvent=%s followup=%s", runtimeName, session, fin.Status, cancelAck, cancelLatency, time.Since(cancelStart)-cancelLatency)
}

func TestRealDriverClaudeCancel(t *testing.T) {
	runRealCancelCase(t, "claude", "ag-real-claude-cancel")
}
func TestRealDriverCodexSteer(t *testing.T)  { runRealSteerCase(t, "codex", "ag-real-codex-steer") }
func TestRealDriverCodexCancel(t *testing.T) { runRealCancelCase(t, "codex", "ag-real-codex-cancel") }
func TestRealDriverPiSteer(t *testing.T)     { runRealSteerCase(t, "pi", "ag-real-pi-steer") }
func TestRealDriverPiCancel(t *testing.T)    { runRealCancelCase(t, "pi", "ag-real-pi-cancel") }
func TestRealDriverDSHSteer(t *testing.T)    { runRealSteerCase(t, "dsh", "ag-real-dsh-steer") }
func TestRealDriverDSHCancel(t *testing.T)   { runRealCancelCase(t, "dsh", "ag-real-dsh-cancel") }
func TestRealDriverOpenCodeSteer(t *testing.T) {
	runRealSteerCase(t, "opencode", "ag-real-opencode-steer")
}
func TestRealDriverOpenCodeCancel(t *testing.T) {
	runRealCancelCase(t, "opencode", "ag-real-opencode-cancel")
}

func tailBytes(b []byte, max int) string {
	if len(b) <= max {
		return string(b)
	}
	return string(b[len(b)-max:])
}
