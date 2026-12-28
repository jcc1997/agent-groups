package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	localNodeHelperModeEnv   = "AG_TEST_LOCALNODE_HELPER"
	localNodeHelperMarkerEnv = "AG_TEST_LOCALNODE_MARKER"
)

// TestLocalNodeHelperProcess is the child entrypoint for the local-node
// shutdown tests. Without the mode env var it is a no-op; with it, it records
// start and received signals and exits on SIGTERM (or hangs in "hang" mode so
// the parent must escalate to SIGKILL).
func TestLocalNodeHelperProcess(t *testing.T) {
	mode := os.Getenv(localNodeHelperModeEnv)
	if mode == "" {
		return
	}
	marker := os.Getenv(localNodeHelperMarkerEnv)
	appendMarker := func(s string) {
		f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			os.Exit(3)
		}
		_, _ = f.WriteString(s + "\n")
		_ = f.Close()
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM)
	appendMarker("started")
	select {
	case sig := <-sigCh:
		appendMarker(fmt.Sprintf("signal:%d", int(sig.(syscall.Signal))))
		if mode == "hang" {
			time.Sleep(30 * time.Second)
		}
		os.Exit(0)
	case <-time.After(30 * time.Second):
		os.Exit(2)
	}
}

func localNodeHelperCmd(t *testing.T, mode, marker string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLocalNodeHelperProcess$")
	cmd.Env = append(os.Environ(),
		localNodeHelperModeEnv+"="+mode,
		localNodeHelperMarkerEnv+"="+marker,
	)
	return cmd
}

func waitMarkerContains(t *testing.T, path, want string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(path)
		if strings.Contains(string(raw), want) {
			return string(raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
	raw, _ := os.ReadFile(path)
	t.Fatalf("marker %s never contained %q; content=%q", path, want, string(raw))
	return ""
}

func TestLocalNodeProcessStopsGracefullyOnSIGTERM(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "events")
	logFile, err := os.CreateTemp(t.TempDir(), "node.log")
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	proc, err := startLocalNodeProcess(localNodeHelperCmd(t, "graceful", marker), logFile, "node-test", "node.log", slog.Default(), 3*time.Second)
	if err != nil {
		t.Fatalf("startLocalNodeProcess: %v", err)
	}
	waitMarkerContains(t, marker, "started", 5*time.Second)
	select {
	case <-proc.done:
		t.Fatalf("local node child exited before Stop was called")
	default:
	}

	start := time.Now()
	proc.stop()
	elapsed := time.Since(start)
	proc.stop() // idempotent
	if elapsed > 2*time.Second {
		t.Fatalf("graceful stop took %s, want well under the 3s grace", elapsed)
	}
	raw, _ := os.ReadFile(marker)
	if !strings.Contains(string(raw), "signal:15") {
		t.Fatalf("child did not receive SIGTERM before exit; marker=%q", string(raw))
	}
	if proc.cmd.ProcessState == nil || !proc.cmd.ProcessState.Exited() {
		t.Fatalf("child was not reaped cleanly: state=%v", proc.cmd.ProcessState)
	}
}

func TestLocalNodeProcessKillsAfterGrace(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "events")
	logFile, err := os.CreateTemp(t.TempDir(), "node.log")
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	const grace = 200 * time.Millisecond
	proc, err := startLocalNodeProcess(localNodeHelperCmd(t, "hang", marker), logFile, "node-test", "node.log", slog.Default(), grace)
	if err != nil {
		t.Fatalf("startLocalNodeProcess: %v", err)
	}
	waitMarkerContains(t, marker, "started", 5*time.Second)
	select {
	case <-proc.done:
		t.Fatalf("local node child exited before Stop was called")
	default:
	}

	start := time.Now()
	proc.stop()
	elapsed := time.Since(start)
	if elapsed < grace {
		t.Fatalf("stop returned after %s, before the %s grace elapsed", elapsed, grace)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("stop escalation took %s, want bounded", elapsed)
	}
	raw, _ := os.ReadFile(marker)
	if !strings.Contains(string(raw), "signal:15") {
		t.Fatalf("child did not receive the graceful SIGTERM first; marker=%q", string(raw))
	}
	if proc.cmd.ProcessState == nil || proc.cmd.ProcessState.Success() {
		t.Fatalf("hung child was not force-killed and reaped: state=%v", proc.cmd.ProcessState)
	}
}

func TestLocalNodeProcessStartErrorClosesLog(t *testing.T) {
	logFile, err := os.CreateTemp(t.TempDir(), "node.log")
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	cmd := exec.Command(filepath.Join(t.TempDir(), "missing-binary"))
	if _, err := startLocalNodeProcess(cmd, logFile, "node-test", "node.log", slog.Default(), time.Second); err == nil {
		t.Fatalf("start of missing binary unexpectedly succeeded")
	}
	if _, err := logFile.Write([]byte("x")); err == nil {
		t.Fatalf("log writer was not closed on start error")
	}
}

// TestShutdownBudgetFitsSystemdTimeoutStopSec guards the alignment with
// deploy/agent-groups-hub.service TimeoutStopSec=20: worst-case graceful
// shutdown must finish with margin before systemd SIGKILLs the cgroup.
func TestShutdownBudgetFitsSystemdTimeoutStopSec(t *testing.T) {
	total := hubHTTPShutdownTimeout + hubAppShutdownTimeout + localNodeStopTimeout
	const systemdTimeout = 20 * time.Second
	if total >= systemdTimeout {
		t.Fatalf("shutdown budget %s >= systemd TimeoutStopSec %s", total, systemdTimeout)
	}
	if total > 16*time.Second {
		t.Fatalf("shutdown budget %s exceeds documented 16s (3s+5s+8s)", total)
	}
}
