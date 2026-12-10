package autogit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func gitAvailable(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed; skipping auto-git test")
	}
	return git
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	cmd := exec.Command(git, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func waitStatus(t *testing.T, c *Committer, timeout time.Duration) shared.GitStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		status := c.Status()
		if status.Initialized && status.LastCommitMessage != "" {
			return status
		}
		time.Sleep(10 * time.Millisecond)
	}
	return c.Status()
}

func TestAutoGitCommitsFileDataAndIgnoresRuntimeFiles(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "projects", "p1"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[server]\nport = 4517\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "projects", "p1", "kb.md"), []byte("# kb\n"), 0o600); err != nil {
		t.Fatalf("write kb: %v", err)
	}
	// Runtime files that must never enter git.
	if err := os.WriteFile(filepath.Join(dir, "hub.db"), []byte("db"), 0o600); err != nil {
		t.Fatalf("write db: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o700); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logs", "hub.log"), []byte("log"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	c := New(dir, true, 10*time.Millisecond, nil)
	c.Trigger("kb-write", "projects/p1/kb.md")
	status := waitStatus(t, c, 5*time.Second)
	if status.LastCommitMessage == "" || !strings.Contains(status.LastCommitMessage, "auto: kb-write projects/p1/kb.md") {
		t.Fatalf("status = %+v", status)
	}
	log := gitOut(t, dir, "log", "--oneline")
	if !strings.Contains(log, "auto: kb-write") {
		t.Fatalf("git log = %q", log)
	}
	if strings.Count(log, "auto:") != 1 {
		t.Fatalf("expected exactly one auto commit, log=%q", log)
	}
	files := gitOut(t, dir, "ls-files")
	if !strings.Contains(files, "config.toml") || !strings.Contains(files, "projects/p1/kb.md") {
		t.Fatalf("tracked files = %q", files)
	}
	for _, ignored := range []string{"hub.db", "logs/"} {
		if strings.Contains(files, ignored) {
			t.Fatalf("ignored file %q is tracked: %q", ignored, files)
		}
	}
	// The ignore file itself is tracked.
	if !strings.Contains(files, ".gitignore") {
		t.Fatalf("gitignore not tracked: %q", files)
	}
}

func TestAutoGitDebounceCoalescesTriggers(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	c := New(dir, true, 80*time.Millisecond, nil)
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(string(rune('a'+i))), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		c.Trigger("kb-write", "f.txt")
	}
	waitStatus(t, c, 5*time.Second)
	log := gitOut(t, dir, "log", "--oneline")
	if strings.Count(log, "auto:") != 1 {
		t.Fatalf("debounce did not coalesce: %q", log)
	}
}

func TestAutoGitCheckpointAndDisabled(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	c := New(dir, true, time.Second, nil)
	if err := c.Checkpoint(context.Background(), "pre-migration"); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	log := gitOut(t, dir, "log", "--oneline")
	if !strings.Contains(log, "auto: pre-migration") {
		t.Fatalf("checkpoint log = %q", log)
	}

	disabledDir := t.TempDir()
	disabled := New(disabledDir, false, 10*time.Millisecond, nil)
	disabled.Trigger("kb-write", "x")
	if status := disabled.Status(); status.Enabled || status.Initialized {
		t.Fatalf("disabled status = %+v", status)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(disabledDir, ".git")); !os.IsNotExist(err) {
		t.Fatalf("disabled committer created a git repo")
	}
}

func TestAutoGitDailySnapshotAndGC(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	c := New(dir, true, 5*time.Millisecond, nil)
	if err := c.DailySnapshot(context.Background()); err != nil {
		t.Fatalf("daily snapshot: %v", err)
	}
	log := gitOut(t, dir, "log", "--oneline")
	if !strings.Contains(log, "auto: daily snapshot") {
		t.Fatalf("daily log = %q", log)
	}
	if err := c.GCAuto(context.Background()); err != nil {
		t.Fatalf("gc auto: %v", err)
	}
	// Scheduler runs snapshot+gc with a short interval; at least one commit appears.
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o600); err != nil {
		t.Fatalf("write b: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitScheduler := c.StartScheduler(ctx, 20*time.Millisecond)
	defer waitScheduler()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		log = gitOut(t, dir, "log", "--oneline")
		if strings.Contains(log, "b.txt") || strings.Count(log, "daily snapshot") >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if strings.Count(log, "daily snapshot") < 2 {
		t.Fatalf("scheduler did not commit daily snapshot: %q", log)
	}
	cancel()
	waitScheduler()
}
