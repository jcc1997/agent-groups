package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func gitOrSkip(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed; skipping workspace test")
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@local"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func seedSourceRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("seed\n"), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "seed")
	gitRun(t, dir, "branch", "-M", "main")
	return dir
}

func TestInitCloneWorktreeLifecycle(t *testing.T) {
	gitOrSkip(t)
	m := New(t.TempDir(), nil)
	ctx := context.Background()

	// local init when repo_url is empty.
	project := shared.Project{ID: "proj_a", Name: "A", RepoURL: ""}
	repo, created, err := m.EnsureRepo(ctx, project)
	if err != nil || !created || !m.RepoExists("proj_a") {
		t.Fatalf("init repo = %q created=%v err=%v", repo, created, err)
	}
	if _, created, err = m.EnsureRepo(ctx, project); err != nil || created {
		t.Fatalf("second ensure repo created=%v err=%v", created, err)
	}

	// clone when repo_url points at a local repo.
	source := seedSourceRepo(t)
	cloneProject := shared.Project{ID: "proj_b", Name: "B", RepoURL: source, DefaultBranch: "main"}
	repoB, created, err := m.EnsureRepo(ctx, cloneProject)
	if err != nil || !created {
		t.Fatalf("clone repo created=%v err=%v", created, err)
	}
	if _, err := os.Stat(filepath.Join(repoB, "README.md")); err != nil {
		t.Fatalf("cloned file missing: %v", err)
	}

	// worktree per agent + stable binding + idempotent ensure.
	wt, created, err := m.EnsureWorktree(ctx, "proj_a", "ag_1", "")
	if err != nil || !created || !m.BindingExists("proj_a", "ag_1") {
		t.Fatalf("worktree created=%v err=%v", created, err)
	}
	if wt != m.WorktreePath("proj_a", "ag_1") {
		t.Fatalf("worktree path = %q", wt)
	}
	if _, created, err := m.EnsureWorktree(ctx, "proj_a", "ag_1", ""); err != nil || created {
		t.Fatalf("idempotent worktree created=%v err=%v", created, err)
	}
	if err := os.WriteFile(filepath.Join(wt, "work.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write worktree file: %v", err)
	}
	if err := m.RemoveWorktree(ctx, "proj_a", "ag_1"); err != nil {
		t.Fatalf("remove worktree: %v", err)
	}
	if m.BindingExists("proj_a", "ag_1") {
		t.Fatalf("worktree still exists after remove")
	}
	// re-create reuses the branch that git kept.
	if _, _, err := m.EnsureWorktree(ctx, "proj_a", "ag_1", ""); err != nil {
		t.Fatalf("recreate worktree: %v", err)
	}
	if err := m.RemoveProjectWorktrees(ctx, "proj_a"); err != nil {
		t.Fatalf("remove project worktrees: %v", err)
	}
	if m.BindingExists("proj_a", "ag_1") {
		t.Fatalf("project worktree cleanup failed")
	}
}
