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

// autoGitWaitTimeout bounds how long tests wait for a debounced auto-git
// commit to land. The 10ms debounce is quick on an idle machine, but under a
// loaded `go test ./...` the git subprocess can take several seconds.
const autoGitWaitTimeout = 20 * time.Second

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
	status := waitStatus(t, c, autoGitWaitTimeout)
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
	waitStatus(t, c, autoGitWaitTimeout)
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
	waitScheduler := c.StartScheduler(ctx, 20*time.Millisecond)
	// Cancel must happen before waiting for the scheduler: waitScheduler blocks
	// until ctx is cancelled, so the old defer order (wait first, cancel second)
	// turned a failed assertion into a 10m go test timeout.
	defer func() {
		cancel()
		waitScheduler()
	}()
	// Wait for the scheduler's daily snapshot instead of a fixed 3s window: git
	// subprocesses can take far longer than that under load (same budget as the
	// other auto-git waits, autoGitWaitTimeout).
	deadline := time.Now().Add(autoGitWaitTimeout)
	for {
		log = gitOut(t, dir, "log", "--oneline")
		if strings.Count(log, "daily snapshot") >= 2 {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Count(log, "daily snapshot") < 2 {
		t.Fatalf("scheduler did not commit daily snapshot: %q", log)
	}
	cancel()
	waitScheduler()
}

// TestSchedulerWaitReturnsAfterCancel pins the shutdown ordering used by
// TestAutoGitDailySnapshotAndGC: cancelling ctx must release the scheduler so
// waitScheduler() returns promptly. A defer order that waits before cancelling
// used to block until the go test timeout on a failed assertion.
func TestSchedulerWaitReturnsAfterCancel(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	c := New(dir, true, 5*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	waitScheduler := c.StartScheduler(ctx, 20*time.Millisecond)
	cancel()

	done := make(chan struct{})
	go func() {
		waitScheduler()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("scheduler wait did not return after cancel")
	}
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
	waitStatus(t, c, autoGitWaitTimeout)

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

func TestAutoGitNeverCommitsRuntimeArtifacts(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	writeFile("config.toml", "x = 1\n")
	writeFile("obs/traces.jsonl", "{\"name\":\"span\"}\n")
	writeFile("obs/metrics.jsonl", "{\"ts\":\"now\"}\n")
	writeFile("node-dist/v1.0.1/manifest.json", "{\"version\":\"v1.0.1\"}\n")
	writeFile("node-dist/v1.0.1/agent-groups-linux-amd64", "binary")
	writeFile("knowledge/p1/.doc-123.tmp", "scratch")

	c := New(dir, true, 10*time.Millisecond, nil)
	c.Trigger("kb-write", "knowledge/p1/doc.md")
	status := waitStatus(t, c, autoGitWaitTimeout)
	if status.LastCommitMessage == "" {
		t.Fatalf("no commit recorded: %+v", status)
	}
	files := gitOut(t, dir, "ls-files")
	if !strings.Contains(files, "config.toml") {
		t.Fatalf("config.toml not tracked: %q", files)
	}
	for _, bad := range []string{"obs/", "node-dist/", ".tmp"} {
		if strings.Contains(files, bad) {
			t.Fatalf("runtime artifact %q entered git: %q", bad, files)
		}
	}
	// Runtime files stay on disk; they are only excluded from git.
	runtimeFiles := []string{
		"obs/traces.jsonl",
		"obs/metrics.jsonl",
		"node-dist/v1.0.1/manifest.json",
		"node-dist/v1.0.1/agent-groups-linux-amd64",
	}
	for _, rel := range runtimeFiles {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("runtime file %s was removed from disk: %v", rel, err)
		}
	}
}

func TestAutoGitRepairsLegacyRepoTrackingRuntimeArtifacts(t *testing.T) {
	gitAvailable(t)
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	write(".gitignore", "hub.sock\n*.db\nagents/\nlogs/\n")
	write("config.toml", "x = 1\n")
	write("obs/traces.jsonl", "{\"trace\":1}\n")
	write("obs/metrics.jsonl", "{\"metric\":1}\n")
	write("node-dist/v1.0.1/agent-groups-linux-amd64", "binary")
	write("knowledge/agents/sec-1/notes.md", "# notes\n")
	write("agents/runtime.bin", "token")

	// Simulate a legacy data-dir repo where auto-git had tracked obs/ and node-dist/.
	gitOut(t, dir, "init", "-q")
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "-c", "user.name=Test", "-c", "user.email=test@local", "commit", "-q", "-m", "legacy")
	legacy := gitOut(t, dir, "ls-files")
	if !strings.Contains(legacy, "obs/traces.jsonl") || !strings.Contains(legacy, "node-dist/v1.0.1/agent-groups-linux-amd64") {
		t.Fatalf("setup failed, legacy tracked files = %q", legacy)
	}

	c := New(dir, true, time.Second, nil)
	if err := c.Checkpoint(context.Background(), "repair-ignore"); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	files := gitOut(t, dir, "ls-files")
	for _, bad := range []string{"obs/", "node-dist/", "agents/runtime.bin"} {
		if strings.Contains(files, bad) {
			t.Fatalf("legacy runtime artifact %q still tracked after repair: %q", bad, files)
		}
	}
	for _, want := range []string{"config.toml", "knowledge/agents/sec-1/notes.md"} {
		if !strings.Contains(files, want) {
			t.Fatalf("data file %q missing after repair: %q", want, files)
		}
	}
	// Untracked from the index, not deleted from disk.
	runtimeFiles := []string{
		"obs/traces.jsonl",
		"obs/metrics.jsonl",
		"node-dist/v1.0.1/agent-groups-linux-amd64",
	}
	for _, rel := range runtimeFiles {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("tracked-but-ignored file %s was deleted from disk: %v", rel, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("read gitignore: %v", err)
	}
	for _, want := range []string{"/agents/", "/images/", "/obs/", "/node-dist/", "*.tmp"} {
		if !strings.Contains(string(raw), want+"\n") {
			t.Fatalf(".gitignore missing %q after repair: %q", want, raw)
		}
	}
	tree := gitOut(t, dir, "ls-tree", "-r", "--name-only", "HEAD")
	for _, bad := range []string{"obs/", "node-dist/"} {
		if strings.Contains(tree, bad) {
			t.Fatalf("repair commit tree still contains %q: %q", bad, tree)
		}
	}
	// A subsequent checkpoint with no changes makes no new commit.
	before := gitOut(t, dir, "rev-parse", "HEAD")
	if err := c.Checkpoint(context.Background(), "noop"); err != nil {
		t.Fatalf("second checkpoint: %v", err)
	}
	if after := gitOut(t, dir, "rev-parse", "HEAD"); after != before {
		t.Fatalf("no-op checkpoint created a commit: %s -> %s", before, after)
	}
}

func TestRepairGitignore(t *testing.T) {
	got := repairGitignore("hub.sock\nagents/\nknowledge/\n")
	if strings.Contains(got, "\nagents/\n") || !strings.Contains(got, "\n/agents/\n") {
		t.Fatalf("repairGitignore = %q", got)
	}
	for _, want := range []string{"/images/", "/obs/", "/node-dist/", "*.tmp"} {
		if !strings.Contains(got, want+"\n") {
			t.Fatalf("repairGitignore should add %q: %q", want, got)
		}
	}
	full := "hub.sock\n/agents/\n/images/\n/obs/\n/node-dist/\n*.tmp\n"
	if got := repairGitignore(full); got != full {
		t.Fatalf("already-complete gitignore should be unchanged, got %q", got)
	}
	if got := repairGitignore("hub.sock\n/agents/\n"); !strings.Contains(got, "\n/images/\n") {
		t.Fatalf("repairGitignore should add /images/ to an old ignore file: %q", got)
	}
	// Bare obs/ and node-dist/ are anchored so nested knowledge dirs stay tracked.
	got = repairGitignore("obs/\nnode-dist/\n")
	if strings.Contains(got, "\nobs/\n") || strings.Contains(got, "\nnode-dist/\n") {
		t.Fatalf("bare runtime dirs not anchored: %q", got)
	}
	if !strings.Contains(got, "/obs/\n") || !strings.Contains(got, "/node-dist/\n") {
		t.Fatalf("anchored runtime dirs missing: %q", got)
	}
}
