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

func TestGitignoreAnchorsRuntimeAgentsAndTracksKnowledgeAgents(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	// A legacy .gitignore with the unanchored agents/ line (as-built v1–v6).
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.db\nagents/\nlogs/\n"), 0o600); err != nil {
		t.Fatalf("write legacy gitignore: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("x = 1\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "knowledge", "agents", "sec-1"), 0o700); err != nil {
		t.Fatalf("mkdir knowledge: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "knowledge", "agents", "sec-1", "notes.md"), []byte("# notes\n"), 0o600); err != nil {
		t.Fatalf("write knowledge file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o700); err != nil {
		t.Fatalf("mkdir runtime agents: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agents", "runtime.bin"), []byte("runtime"), 0o600); err != nil {
		t.Fatalf("write runtime file: %v", err)
	}

	c := New(dir, true, 10*time.Millisecond, nil)
	c.Trigger("knowledge-write", "knowledge/agents/sec-1/notes.md")
	waitStatus(t, c, 5*time.Second)

	files := gitOut(t, dir, "ls-files")
	if !strings.Contains(files, "knowledge/agents/sec-1/notes.md") {
		t.Fatalf("knowledge/agents file not tracked (anchored /agents/ missing?): %q", files)
	}
	if strings.Contains(files, "agents/runtime.bin") {
		t.Fatalf("runtime agents/ dir should stay ignored: %q", files)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("read gitignore: %v", err)
	}
	if strings.Contains(string(raw), "\nagents/\n") || !strings.Contains(string(raw), "/agents/") {
		t.Fatalf(".gitignore not repaired to anchored /agents/: %q", raw)
	}
}

func TestRepairGitignore(t *testing.T) {
	got := repairGitignore("hub.sock\nagents/\nknowledge/\n")
	if strings.Contains(got, "\nagents/\n") || !strings.Contains(got, "\n/agents/\n") {
		t.Fatalf("repairGitignore = %q", got)
	}
	if !strings.Contains(got, "\n/images/\n") {
		t.Fatalf("repairGitignore should ignore the image pool: %q", got)
	}
	if got := repairGitignore("hub.sock\n/agents/\n/images/\n"); got != "hub.sock\n/agents/\n/images/\n" {
		t.Fatalf("already-anchored gitignore should be unchanged, got %q", got)
	}
	if got := repairGitignore("hub.sock\n/agents/\n"); !strings.Contains(got, "\n/images/\n") {
		t.Fatalf("repairGitignore should add /images/ to an old ignore file: %q", got)
	}
}
