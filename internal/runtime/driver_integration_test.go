package runtime

// Env-gated integration tests proving the v0.3 in-process drivers spawn and
// drive the real vendor CLIs (no adapter subprocess). Skipped by default so
// `go test ./...` stays hermetic:
//
//	AG_RUN_REAL_DRIVER_INTEGRATION=1 go test ./internal/runtime/ -run TestRealDriver -v
//
// Requirements: real `codex` / `claude` binaries with a logged-in CLI. The test
// sends one minimal turn and asserts turn.end; it costs one cheap model call.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	realDriverSelfTest(t, "codex", "Reply with exactly: PONG")
}
