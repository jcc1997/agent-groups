//go:build unix

package codex_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/testutil"
)

// waitPidFile polls path until it holds a positive pid. The fake codex writes
// it asynchronously during startup, so readiness is checked by polling.
func waitPidFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pid file %s was not populated", path)
	return 0
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func waitPidGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidAlive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("child pid %d still alive after %s (process group kill did not reach it)", pid, timeout)
}

// TestCodexAgentProcessGroup pins RT-06: codex app-server must be spawned as
// its own process-group leader (Setpgid), and subprocesses it starts (shell
// and tool children) must inherit that group so kill(-pid) reaches all of
// them. Without Setpgid the app-server stays in the parent's group and
// kill(-pid) fails with ESRCH.
func TestCodexAgentProcessGroup(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	childPidPath := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("FAKE_CODEX_CHILD_PID_FILE", childPidPath)
	t.Setenv("FAKE_CODEX_HOLD_AFTER_EOF", "1")

	harness, agentDir := startCodex(t, nil)
	waitReady(t, harness, "thread-1")

	codexPID := waitPidFile(t, filepath.Join(filepath.Dir(agentDir), "agent.pid"))
	childPID := waitPidFile(t, childPidPath)
	t.Cleanup(func() {
		_ = syscall.Kill(-codexPID, syscall.SIGKILL)
		_ = syscall.Kill(codexPID, syscall.SIGKILL)
		_ = syscall.Kill(childPID, syscall.SIGKILL)
	})

	pgid, err := syscall.Getpgid(codexPID)
	if err != nil {
		t.Fatalf("Getpgid(codex %d): %v", codexPID, err)
	}
	if pgid != codexPID {
		t.Fatalf("codex app-server pgid = %d, want its own pid %d (Setpgid missing?)", pgid, codexPID)
	}
	childPGID, err := syscall.Getpgid(childPID)
	if err != nil {
		t.Fatalf("Getpgid(child %d): %v", childPID, err)
	}
	if childPGID != codexPID {
		t.Fatalf("codex child pgid = %d, want codex group %d", childPGID, codexPID)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
}

// TestCodexStopKillsProcessGroupChildren checks the real termination path:
// stopping the adapter must take down the app-server's child processes too,
// not only the app-server itself (the old fallback only signalled the single
// process).
func TestCodexStopKillsProcessGroupChildren(t *testing.T) {
	fake := testutil.Build(t, "internal/runtime/adapters/codex/testdata/fakecodex")
	testutil.InstallFakeCLI(t, fake, "codex")
	childPidPath := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("FAKE_CODEX_CHILD_PID_FILE", childPidPath)
	t.Setenv("FAKE_CODEX_HOLD_AFTER_EOF", "1")

	harness, agentDir := startCodex(t, nil)
	waitReady(t, harness, "thread-1")

	codexPID := waitPidFile(t, filepath.Join(filepath.Dir(agentDir), "agent.pid"))
	childPID := waitPidFile(t, childPidPath)
	t.Cleanup(func() {
		_ = syscall.Kill(-codexPID, syscall.SIGKILL)
		_ = syscall.Kill(codexPID, syscall.SIGKILL)
		_ = syscall.Kill(childPID, syscall.SIGKILL)
	})
	if !pidAlive(childPID) {
		t.Fatalf("fake codex child %d exited before stop", childPID)
	}

	harness.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := harness.WaitExit(t, 10*time.Second); err != nil {
		t.Fatalf("adapter exit: %v", err)
	}
	waitPidGone(t, childPID, 5*time.Second)
}
