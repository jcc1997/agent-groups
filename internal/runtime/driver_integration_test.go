package runtime

// Env-gated integration tests proving the v0.3 in-process drivers spawn and
// drive the real vendor CLIs (no adapter subprocess). Skipped by default so
// `go test ./...` stays hermetic:
//
//	AG_RUN_REAL_DRIVER_INTEGRATION=1 go test ./internal/runtime/ -run TestRealDriver -v
//
// Issues: real `codex` / `claude` binaries with a logged-in CLI. The test
// sends one minimal turn and asserts turn.end; it costs one cheap model call.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func realDriverSelfTest(t *testing.T, runtimeName, prompt string) {
	t.Helper()
	if os.Getenv("AG_RUN_REAL_DRIVER_INTEGRATION") != "1" {
		t.Skip("set AG_RUN_REAL_DRIVER_INTEGRATION=1 to run real vendor-CLI driver tests")
	}
	bin := runtimeName
	if _, err := exec.LookPath(bin); err != nil {
		t.Skipf("%s not available in PATH: %v", bin, err)
	}
	model := map[string]string{"codex": "gpt-5.6-luna", "claude": "haiku"}[runtimeName]
	if model == "" {
		t.Skipf("no model configured for %s smoke", runtimeName)
	}

	dir, err := os.MkdirTemp("", "agrt-real-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	m := NewManager(ManagerDeps{
		DataDir:        dir,
		Version:        "integration",
		Logger:         testLogger(),
		ReadyTimeout:   120 * time.Second,
		PrepareTimeout: 60 * time.Second,
		StopTimeout:    10 * time.Second,
		RequestTimeout: 30 * time.Second,
		RestartMax:     0,
	})
	t.Cleanup(func() { _ = m.Close() })
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	spec := specFor(runtimeName, "ag-real-"+runtimeName)
	spec.Model = model
	spec.Provider = ""
	spec.MCPURL = ""
	// Remediation B1: verify the real CLIs accept the app-composed prompt
	// injection mechanism (Claude/Pi --append-system-prompt, Codex
	// developerInstructions) while still completing a turn.
	spec.Role = "leader"
	spec.ProjectID = "proj-real"
	spec.SystemPrompt = "平台注入测试：你是 agent-groups 的 leader，回复保持简短。"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Skipf("real %s CLI could not become ready in this environment: %v", runtimeName, err)
	}
	session := m.SessionID(spec.AgentID)
	if session == "" {
		t.Fatalf("real %s driver reported no session id", runtimeName)
	}
	applied, err := m.Send(ctx, spec.AgentID, prompt, ModeFollowup)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q", applied)
	}
	finished := sink.waitFor(t, 3*time.Minute, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == spec.AgentID
	})
	t.Logf("real %s driver turn: session=%s status=%q", runtimeName, session, finished.Status)
	if err := m.Stop(ctx, spec.AgentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	agentDir := filepath.Join(m.deps.DataDir, "agents", spec.AgentID)
	if _, err := os.Stat(agentDir + "/agent.pid"); !os.IsNotExist(err) {
		t.Fatalf("agent.pid should be removed after stop (err=%v)", err)
	}
}

func TestRealDriverClaude(t *testing.T) {
	realDriverSelfTest(t, "claude", "Reply with exactly: PONG")
}

func TestRealDriverCodex(t *testing.T) {
	if os.Getenv("AG_RUN_REAL_DRIVER_INTEGRATION") == "1" {
		isolateRealCodexHome(t)
	}
	realDriverSelfTest(t, "codex", "Reply with exactly: PONG")
}

// TestRealDriverClaudeMidTurnSteer is the real-CLI check for 4-T6's Claude
// steer path: while a turn is running (a Bash tool command is active), a
// ModeSteer send is accepted (applied=steer) and the same turn receives the
// steer text at the next step boundary instead of continuing the original
// instruction or starting a second turn. Claude Code does not abort an already
// running tool; the model's next step sees the steer. A second followup turn
// then completes on the same session.
func TestRealDriverClaudeMidTurnSteer(t *testing.T) {
	if os.Getenv("AG_RUN_REAL_DRIVER_INTEGRATION") != "1" {
		t.Skip("set AG_RUN_REAL_DRIVER_INTEGRATION=1 to run real vendor-CLI driver tests")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skipf("claude not available in PATH: %v", err)
	}
	dir, err := os.MkdirTemp("", "agrt-real-steer-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	m := NewManager(ManagerDeps{
		DataDir:           dir,
		Version:           "integration",
		Logger:            testLogger(),
		EmitAssistantText: true,
		ReadyTimeout:      120 * time.Second,
		PrepareTimeout:    60 * time.Second,
		StopTimeout:       10 * time.Second,
		RequestTimeout:    30 * time.Second,
		RestartMax:        0,
	})
	t.Cleanup(func() { _ = m.Close() })
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	spec := specFor("claude", "ag-real-claude-steer")
	spec.Model = "haiku"
	spec.Provider = ""
	// Non-empty MCPURL keeps the Claude CLI's built-in tools enabled (an empty
	// URL switches the adapter to hermetic --tools "" mode). No MCP call is
	// made by this prompt; the port is deliberately unreachable.
	spec.MCPURL = "http://127.0.0.1:1/mcp"
	spec.TokenEnv = "AG_AGENT_TOKEN"
	spec.Env = map[string]string{"AG_AGENT_TOKEN": "aga_testtoken"}
	spec.PermissionMode = "danger-full-access"
	spec.SystemPrompt = "Reply briefly."
	if err := m.Spawn(ctx, spec); err != nil {
		t.Skipf("real claude CLI could not become ready in this environment: %v", err)
	}
	session := m.SessionID(spec.AgentID)
	if session == "" {
		t.Fatalf("real claude driver reported no session id")
	}
	applied, err := m.Send(ctx, spec.AgentID,
		"Use the Bash tool to run `sleep 8`. Do not do anything else before it finishes. After it finishes, reply exactly FIRST_DONE.",
		ModeFollowup)
	if err != nil || applied != ModeFollowup {
		t.Fatalf("initial followup: applied=%q err=%v", applied, err)
	}
	sink.waitFor(t, 30*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnStarted && ev.AgentID == spec.AgentID
	})
	time.Sleep(2 * time.Second)
	steerApplied, err := m.Send(ctx, spec.AgentID,
		"STOP. After the command finishes, do not reply FIRST_DONE. Reply exactly STEERED and nothing else.",
		ModeSteer)
	if err != nil || steerApplied != ModeSteer {
		t.Fatalf("mid-turn steer: applied=%q err=%v", steerApplied, err)
	}
	finished := sink.waitFor(t, 60*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == spec.AgentID
	})
	if finished.Status != "completed" {
		t.Fatalf("steered turn status = %q, want completed", finished.Status)
	}
	evs := sink.all()
	var firstTexts []string
	turnsFinished := 0
	for _, ev := range evs {
		if ev.AgentID != spec.AgentID {
			continue
		}
		if ev.Type == EventTurnText {
			firstTexts = append(firstTexts, ev.Text)
		}
		if ev.Type == EventTurnFinished {
			turnsFinished++
		}
	}
	joined := strings.Join(firstTexts, "\n")
	t.Logf("real claude steer: session=%s turnStatus=%q turnsFinished=%d texts=%q", session, finished.Status, turnsFinished, joined)
	if turnsFinished != 1 {
		t.Fatalf("steer started extra turns: turnsFinished=%d, want 1", turnsFinished)
	}
	if !strings.Contains(joined, "STEERED") || strings.Contains(joined, "FIRST_DONE") {
		t.Fatalf("first turn did not honor mid-turn steer: texts=%q", joined)
	}
	// Follow-up on the same session still works normally.
	before := len(sink.all())
	if applied2, err := m.Send(ctx, spec.AgentID, "Reply exactly SECOND_DONE.", ModeFollowup); err != nil || applied2 != ModeFollowup {
		t.Fatalf("second followup: applied=%q err=%v", applied2, err)
	}
	deadline := time.Now().Add(90 * time.Second)
	var secondTexts []string
	for time.Now().Before(deadline) {
		evs = sink.all()
		secondTexts = nil
		done := false
		for _, ev := range evs[before:] {
			if ev.AgentID != spec.AgentID {
				continue
			}
			if ev.Type == EventTurnText {
				secondTexts = append(secondTexts, ev.Text)
			}
			if ev.Type == EventTurnFinished && ev.Status == "completed" {
				done = true
			}
		}
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	joined2 := strings.Join(secondTexts, "\n")
	t.Logf("real claude second turn: session=%s texts=%q", m.SessionID(spec.AgentID), joined2)
	if !strings.Contains(joined2, "SECOND_DONE") {
		t.Fatalf("second turn did not complete on the same session: texts=%q", joined2)
	}
	if got := m.SessionID(spec.AgentID); got != session {
		t.Fatalf("session changed from %q to %q", session, got)
	}
	if err := m.Stop(ctx, spec.AgentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}
