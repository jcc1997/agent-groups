// Package autogit implements ADR-0010 local auto-git: debounced commits of the
// file-based data under the data directory. No remote, no manual backup,
// failures never block business operations (D4 §3).
package autogit

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
)

// DefaultDebounce is used when no debounce is configured (D4: 5–10s).
const DefaultDebounce = 5 * time.Second

// ignoreFile is the data-dir .gitignore written on repo initialization (D4 §3.2).
const ignoreFile = `hub.sock
*.sock
*.db
*.db-wal
*.db-shm
*.db.bak
*.lock
logs/
workspaces/
/agents/
tmp/
cache/
/images/
/obs/
/node-dist/
*.tmp
.DS_Store
`

// Tracer creates spans for auto-git operations (obs-shape §3 autogit.commit).
type Tracer interface {
	StartSpan(ctx context.Context, name string, attributes map[string]any) (context.Context, Span)
}

// Span is one observability span handle.
type Span interface {
	End(attributes map[string]any)
}

// Committer queues debounced auto commits.
type Committer struct {
	dir      string
	enabled  bool
	debounce time.Duration
	log      *slog.Logger

	mu      sync.Mutex
	timer   *time.Timer
	trigger string
	summary string
	status  shared.GitStatus

	commitMu sync.Mutex // serialises actual git runs

	tracerMu sync.Mutex
	tracer   Tracer
}

// SetTracer wires the OTel tracer for autogit.commit spans (optional).
func (c *Committer) SetTracer(t Tracer) {
	c.tracerMu.Lock()
	c.tracer = t
	c.tracerMu.Unlock()
}

// New builds a committer rooted at the data directory.
func New(dir string, enabled bool, debounce time.Duration, logger *slog.Logger) *Committer {
	if debounce <= 0 {
		debounce = DefaultDebounce
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Committer{
		dir:      dir,
		enabled:  enabled,
		debounce: debounce,
		log:      logger,
		status: shared.GitStatus{
			Enabled:     enabled,
			Initialized: isGitRepo(dir),
			DebounceMs:  int(debounce / time.Millisecond),
		},
	}
}

// Trigger schedules one debounced commit (non-blocking, last trigger wins).
func (c *Committer) Trigger(trigger, summary string) {
	if !c.enabled {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.trigger = trigger
	c.summary = summary
	if c.timer == nil {
		c.timer = time.AfterFunc(c.debounce, func() {
			c.mu.Lock()
			trigger, summary := c.trigger, c.summary
			c.trigger, c.summary = "", ""
			c.mu.Unlock()
			if err := c.commit(context.Background(), trigger, summary); err != nil {
				c.log.Warn("auto-git commit failed", "trigger", trigger, "error", err)
			}
		})
		return
	}
	c.timer.Reset(c.debounce)
}

// Checkpoint commits synchronously (used before DB migrations/upgrades).
func (c *Committer) Checkpoint(ctx context.Context, trigger string) error {
	if !c.enabled {
		return nil
	}
	return c.commit(ctx, trigger, "checkpoint")
}

// StartScheduler runs the daily snapshot + `git gc --auto` maintenance loop
// (D4 §3.1/§3.3; B4 H8). The goroutine stops when ctx is cancelled.
func (c *Committer) StartScheduler(ctx context.Context, interval time.Duration) (wait func()) {
	if !c.enabled {
		return func() {}
	}
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.DailySnapshot(ctx); err != nil {
					c.log.Warn("daily auto-git snapshot failed", "error", err)
				}
				if err := c.GCAuto(ctx); err != nil {
					c.log.Warn("auto-git gc failed", "error", err)
				}
			}
		}
	}()
	return func() { <-done }
}

// DailySnapshot commits file data with the daily trigger (D4 §3.1).
func (c *Committer) DailySnapshot(ctx context.Context) error {
	return c.commit(ctx, "daily snapshot", "")
}

// GCAuto runs `git gc --auto` in the data-dir repo (D4 §3.3).
func (c *Committer) GCAuto(ctx context.Context) error {
	if !c.enabled {
		return nil
	}
	git, err := c.gitPath()
	if err != nil {
		return err
	}
	if !isGitRepo(c.dir) {
		return nil
	}
	c.commitMu.Lock()
	defer c.commitMu.Unlock()
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	_, err = c.runGit(runCtx, git, "gc", "--auto")
	return err
}

// Close flushes a pending debounced commit (hub shutdown path).
func (c *Committer) Close() {
	c.mu.Lock()
	timer := c.timer
	trigger, summary := c.trigger, c.summary
	c.trigger, c.summary = "", ""
	c.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if trigger != "" {
		if err := c.commit(context.Background(), trigger, summary); err != nil {
			c.log.Warn("auto-git flush failed", "error", err)
		}
	}
}

// Status returns the current auto-git status for /settings and E2E E8.
func (c *Committer) Status() shared.GitStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := c.status
	status.Enabled = c.enabled
	status.Initialized = isGitRepo(c.dir)
	status.DebounceMs = int(c.debounce / time.Millisecond)
	return status
}

func isGitRepo(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func (c *Committer) gitPath() (string, error) {
	return exec.LookPath("git")
}

func (c *Committer) runGit(ctx context.Context, git string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Dir = c.dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// commit runs the actual add+commit; failures are recorded in status, not fatal.
func (c *Committer) commit(ctx context.Context, trigger, summary string) error {
	if !c.enabled {
		return nil
	}
	start := time.Now()
	c.tracerMu.Lock()
	tracer := c.tracer
	c.tracerMu.Unlock()
	var span Span
	if tracer != nil {
		_, span = tracer.StartSpan(ctx, "autogit.commit", map[string]any{"trigger": trigger})
	}
	defer func() {
		if span != nil {
			span.End(map[string]any{"trigger": trigger, "duration_ms": time.Since(start).Milliseconds()})
		}
	}()
	c.commitMu.Lock()
	defer c.commitMu.Unlock()

	git, err := c.gitPath()
	if err != nil {
		c.setError("git binary not found in PATH")
		return fmt.Errorf("git not found: %w", err)
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		c.setError(err.Error())
		return err
	}
	if !isGitRepo(c.dir) {
		if _, err := c.runGit(ctx, git, "init", "-q"); err != nil {
			c.setError(err.Error())
			return err
		}
	}
	if err := ensureGitignore(c.dir); err != nil {
		c.setError(err.Error())
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := c.untrackRuntimeDirs(runCtx, git); err != nil {
		c.setError(err.Error())
		return err
	}
	if _, err := c.runGit(runCtx, git, "add", "-A"); err != nil {
		c.setError(err.Error())
		return err
	}
	out, err := c.runGit(runCtx, git, "status", "--porcelain")
	if err != nil {
		c.setError(err.Error())
		return err
	}
	if strings.TrimSpace(out) == "" {
		c.mu.Lock()
		c.status.Initialized = true
		c.status.LastError = ""
		c.mu.Unlock()
		return nil
	}
	message := "auto: " + trigger
	if strings.TrimSpace(summary) != "" {
		message += " " + strings.TrimSpace(summary)
	}
	if _, err := c.runGit(runCtx, git,
		"-c", "user.name=Agent Groups", "-c", "user.email=local",
		"commit", "-q", "-m", message); err != nil {
		c.setError(err.Error())
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	c.mu.Lock()
	c.status.Initialized = true
	c.status.LastError = ""
	c.status.LastCommitAt = now
	c.status.LastCommitMessage = message
	c.mu.Unlock()
	c.log.Info("auto-git commit", "message", message)
	return nil
}

func (c *Committer) setError(msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.LastError = msg
	if len(msg) > 500 {
		c.status.LastError = msg[:500]
	}
}

// ensureGitignore writes the default data-dir .gitignore when missing and
// repairs the legacy unanchored `agents/` line. M7: runtime dir is /agents/
// while knowledge/agents/** must be tracked by auto-git (D4 §9.1).
func ensureGitignore(dir string) error {
	ignorePath := filepath.Join(dir, ".gitignore")
	raw, err := os.ReadFile(ignorePath)
	if err != nil {
		if os.IsNotExist(err) {
			return os.WriteFile(ignorePath, []byte(ignoreFile), 0o600)
		}
		return err
	}
	updated := repairGitignore(string(raw))
	if updated == string(raw) {
		return nil
	}
	return os.WriteFile(ignorePath, []byte(updated), 0o600)
}

// untrackRuntimeDirs removes runtime artifacts that older .gitignore files did
// not list (obs/ traces and metrics, node-dist/ binaries) from the git index.
// Files stay on disk; the repaired .gitignore keeps them out of future commits.
func (c *Committer) untrackRuntimeDirs(ctx context.Context, git string) error {
	_, err := c.runGit(ctx, git, "rm", "-r", "-f", "--cached", "--ignore-unmatch", "--", "obs", "node-dist")
	return err
}

// requiredIgnoreEntries are appended by repairGitignore when missing from an
// existing data-dir .gitignore.
var requiredIgnoreEntries = []string{"/images/", "/obs/", "/node-dist/", "*.tmp"}

// repairGitignore anchors bare runtime-dir ignore lines (`agents`, `obs`,
// `node-dist`) to `/agents/`, `/obs/`, `/node-dist/` so nested knowledge
// content with the same directory name stays tracked, and ensures the runtime
// artifacts stay out of auto-git: the Hub image pool (/images/), observability
// files (/obs/), hosted node binaries (/node-dist/) and atomic-write scratch
// files (*.tmp).
func repairGitignore(content string) string {
	lines := strings.Split(content, "\n")
	present := map[string]bool{}
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case "agents/", "agents":
			lines[i] = "/agents/"
		case "obs/", "obs":
			lines[i] = "/obs/"
		case "node-dist/", "node-dist":
			lines[i] = "/node-dist/"
		case "images/", "/images/":
			present["/images/"] = true
		case "/obs/":
			present["/obs/"] = true
		case "/node-dist/":
			present["/node-dist/"] = true
		case "*.tmp":
			present["*.tmp"] = true
		}
	}
	var missing []string
	for _, want := range requiredIgnoreEntries {
		if !present[want] {
			missing = append(missing, want)
		}
	}
	if len(missing) == 0 {
		return strings.Join(lines, "\n")
	}
	out := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	if out != "" {
		out += "\n"
	}
	return out + strings.Join(missing, "\n") + "\n"
}
