// Package workspace owns the project git repository and per-agent worktree
// lifecycle (D1 §3.2 workspace, B2): base repo at
// <data>/workspaces/<projectId>/repo, one worktree per agent at
// <data>/workspaces/<projectId>/wt/<agentId> (branch agent/<agentId>).
//
// The runtime never creates worktrees; the app ensures they exist before Spawn
// and passes the absolute path via AgentSpec.WorktreePath.
package workspace

import (
	"context"
	"errors"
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

// Manager performs local git repository/worktree operations.
type Manager struct {
	dataDir string
	gitBin  string
	log     *slog.Logger
	mu      sync.Mutex
}

// New builds a workspace manager rooted at the data directory.
func New(dataDir string, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	bin, _ := exec.LookPath("git")
	return &Manager{dataDir: dataDir, gitBin: bin, log: logger}
}

// Available reports whether the host has a git binary.
func (m *Manager) Available() bool { return m.gitBin != "" }

// RepoPath returns <data>/workspaces/<projectId>/repo.
func (m *Manager) RepoPath(projectID string) string {
	return filepath.Join(m.dataDir, "workspaces", safeSegment(projectID), "repo")
}

// WorktreePath returns <data>/workspaces/<projectId>/wt/<agentId>.
func (m *Manager) WorktreePath(projectID, agentID string) string {
	return filepath.Join(m.dataDir, "workspaces", safeSegment(projectID), "wt", safeSegment(agentID))
}

// BranchName is the per-agent worktree branch convention.
func (m *Manager) BranchName(agentID string) string { return "agent/" + safeSegment(agentID) }

func (m *Manager) runGit(ctx context.Context, dir string, args ...string) (string, error) {
	if !m.Available() {
		return "", errors.New("git binary not found in PATH (workspace requires git)")
	}
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, m.gitBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Agent Groups", "GIT_AUTHOR_EMAIL=local",
		"GIT_COMMITTER_NAME=Agent Groups", "GIT_COMMITTER_EMAIL=local",
	)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// EnsureRepo creates the base repository when missing: clone repo_url when set,
// otherwise `git init` + initial commit (B2 lead ruling).
func (m *Manager) EnsureRepo(ctx context.Context, project shared.Project) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	repo := m.RepoPath(project.ID)
	if _, err := os.Stat(filepath.Join(repo, ".git")); err == nil {
		return repo, false, nil
	}
	if !m.Available() {
		return "", false, errors.New("git binary not found in PATH (workspace requires git)")
	}
	if err := os.MkdirAll(filepath.Dir(repo), 0o700); err != nil {
		return "", false, err
	}
	if strings.TrimSpace(project.RepoURL) != "" {
		// Clone into a temp dir then rename so a failed clone leaves no repo.
		tmp := repo + ".tmp"
		_ = os.RemoveAll(tmp)
		if _, err := m.runGit(ctx, filepath.Dir(repo), "clone", "--quiet", project.RepoURL, tmp); err != nil {
			_ = os.RemoveAll(tmp)
			return "", false, fmt.Errorf("clone project repo: %w", err)
		}
		if err := os.Rename(tmp, repo); err != nil {
			return "", false, err
		}
		if branch := strings.TrimSpace(project.DefaultBranch); branch != "" {
			_, _ = m.runGit(ctx, repo, "checkout", "-q", branch)
		}
		return repo, true, nil
	}
	if err := os.MkdirAll(repo, 0o700); err != nil {
		return "", false, err
	}
	if _, err := m.runGit(ctx, repo, "init", "-q"); err != nil {
		return "", false, fmt.Errorf("init project repo: %w", err)
	}
	readme := filepath.Join(repo, "README.md")
	if _, err := os.Stat(readme); os.IsNotExist(err) {
		_ = os.WriteFile(readme, []byte("# "+project.Name+"\n\nCreated by Agent Groups.\n"), 0o600)
	}
	if _, err := m.runGit(ctx, repo, "add", "-A"); err != nil {
		return "", false, err
	}
	if _, err := m.runGit(ctx, repo, "commit", "-q", "-m", "init: project "+project.ID); err != nil {
		return "", false, err
	}
	return repo, true, nil
}

// EnsureWorktree creates the agent worktree when missing (branch agent/<id>).
func (m *Manager) EnsureWorktree(ctx context.Context, projectID, agentID, baseBranch string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	repo := m.RepoPath(projectID)
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		return "", false, fmt.Errorf("project repo missing for %s: %w", projectID, err)
	}
	wt := m.WorktreePath(projectID, agentID)
	if info, err := os.Stat(wt); err == nil && info.IsDir() {
		return wt, false, nil
	}
	branch := m.BranchName(agentID)
	// Drop stale registration (dir removed manually) before re-adding.
	_, _ = m.runGit(ctx, repo, "worktree", "prune")
	_ = os.RemoveAll(wt)
	args := []string{"worktree", "add", "-q", "-b", branch, wt}
	if strings.TrimSpace(baseBranch) != "" {
		args = append(args, baseBranch)
	}
	if _, err := m.runGit(ctx, repo, args...); err == nil {
		return wt, true, nil
	}
	// Branch already exists (e.g. worktree removed but branch kept): reuse it.
	if _, err := m.runGit(ctx, repo, "worktree", "add", "-q", wt, branch); err != nil {
		return "", false, fmt.Errorf("create worktree: %w", err)
	}
	return wt, true, nil
}

// RemoveWorktree removes one agent worktree (`git worktree remove --force`).
func (m *Manager) RemoveWorktree(ctx context.Context, projectID, agentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	repo := m.RepoPath(projectID)
	wt := m.WorktreePath(projectID, agentID)
	if _, err := os.Stat(repo); err == nil {
		_, _ = m.runGit(ctx, repo, "worktree", "remove", "--force", wt)
		_, _ = m.runGit(ctx, repo, "worktree", "prune")
	}
	if err := os.RemoveAll(wt); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// RemoveProjectWorktrees removes every worktree of a project (archive path).
func (m *Manager) RemoveProjectWorktrees(ctx context.Context, projectID string) error {
	entries, err := os.ReadDir(filepath.Join(m.dataDir, "workspaces", safeSegment(projectID), "wt"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := m.RemoveWorktree(ctx, projectID, entry.Name()); err != nil {
			m.log.Warn("remove worktree failed", "projectId", projectID, "agentId", entry.Name(), "error", err)
		}
	}
	return nil
}

// BindingExists reports whether the agent worktree directory exists.
func (m *Manager) BindingExists(projectID, agentID string) bool {
	info, err := os.Stat(m.WorktreePath(projectID, agentID))
	return err == nil && info.IsDir()
}

// RepoExists reports whether the project base repo exists.
func (m *Manager) RepoExists(projectID string) bool {
	_, err := os.Stat(filepath.Join(m.RepoPath(projectID), ".git"))
	return err == nil
}

// RepoDirForMount returns the mount source directory for a container.
func (m *Manager) RepoDirForMount(projectID string) string { return m.RepoPath(projectID) }

func safeSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "x"
	}
	return out
}
