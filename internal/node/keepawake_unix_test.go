//go:build unix

package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestKeepAwakeProcessStopsSpawnedHelper exercises the default launcher with a
// harmless stand-in command so it can run without /usr/bin/caffeinate on Linux
// CI and on macOS.
func TestKeepAwakeProcessStopsSpawnedHelper(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "helper.pid")
	stop, err := startKeepAwakeProcess(context.Background(), keepAwakeSpec{
		Path: "/bin/sh",
		Args: []string{"-c", `echo $$ > "$1"; exec sleep 30`, "sh", pidFile},
	})
	if err != nil {
		t.Fatalf("startKeepAwakeProcess: %v", err)
	}
	pid := readHelperPID(t, pidFile)
	if !processAlive(pid) {
		t.Fatalf("stand-in helper %d is not running after start", pid)
	}
	stop()
	stop() // idempotent: must not panic or block a second time
	waitForProcessGone(t, pid)
}

func TestKeepAwakeProcessStopsOnContextCancel(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "helper.pid")
	ctx, cancel := context.WithCancel(context.Background())
	stop, err := startKeepAwakeProcess(ctx, keepAwakeSpec{
		Path: "/bin/sh",
		Args: []string{"-c", `echo $$ > "$1"; exec sleep 30`, "sh", pidFile},
	})
	if err != nil {
		cancel()
		t.Fatalf("startKeepAwakeProcess: %v", err)
	}
	t.Cleanup(stop)
	pid := readHelperPID(t, pidFile)
	cancel()
	waitForProcessGone(t, pid)
	stop()
}

func readHelperPID(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(pidFile)
		if err == nil {
			if raw := strings.TrimSpace(string(data)); raw != "" {
				pid, err := strconv.Atoi(raw)
				if err != nil {
					t.Fatalf("parse helper pid %q: %v", raw, err)
				}
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("stand-in helper did not write its pid to %s", pidFile)
	return 0
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func waitForProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("stand-in helper pid %d still alive after stop", pid)
}
