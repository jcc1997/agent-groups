package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func gitOrSkipApp(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed; skipping workspace test")
	}
}

func gitRunApp(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@local"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func seedSourceRepoApp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRunApp(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	gitRunApp(t, dir, "add", "-A")
	gitRunApp(t, dir, "commit", "-q", "-m", "seed")
	gitRunApp(t, dir, "branch", "-M", "main")
	return dir
}

func TestWorkspaceProjectRepoWorktreesAndArchive(t *testing.T) {
	gitOrSkipApp(t)
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	// project_create clones repoUrl / inits local repo when empty (migration v3).
	source := seedSourceRepoApp(t)
	cloned, toolErr := env.callTool(leaderID, "project_create", map[string]any{
		"name": "clone-project", "repoUrl": source, "defaultBranch": "main",
	})
	if toolErr != nil {
		t.Fatalf("project_create clone: %v", toolErr)
	}
	clonedProject := cloned.(map[string]any)
	if clonedProject["repoUrl"] != source || clonedProject["defaultBranch"] != "main" {
		t.Fatalf("project repo fields = %v", clonedProject)
	}
	repoDir := filepath.Join(env.dir, "workspaces", clonedProject["id"].(string), "repo")
	if _, err := os.Stat(filepath.Join(repoDir, "main.go")); err != nil {
		t.Fatalf("cloned project repo: %v", err)
	}

	local, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "local-project"})
	if toolErr != nil {
		t.Fatalf("project_create local: %v", toolErr)
	}
	localProjectID := local.(map[string]any)["id"].(string)
	if _, err := os.Stat(filepath.Join(env.dir, "workspaces", localProjectID, "repo", ".git")); err != nil {
		t.Fatalf("local project repo not initialized: %v", err)
	}

	// Leader default project → StartAgent ensures the worktree and passes it to
	// the runtime as WorktreePath (cwd) + branch.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"defaultProjectId":"`+localProjectID+`"}`)); err != nil {
		t.Fatalf("patch leader default project: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	leaderSpec := env.rt.spawns[leaderID]
	wantWt := filepath.Join(env.dir, "workspaces", localProjectID, "wt", leaderID)
	if leaderSpec.WorktreePath != wantWt {
		t.Fatalf("spec.WorktreePath = %q, want %q", leaderSpec.WorktreePath, wantWt)
	}
	if leaderSpec.Branch != "agent/"+leaderID {
		t.Fatalf("spec.Branch = %q", leaderSpec.Branch)
	}
	if info, err := os.Stat(wantWt); err != nil || !info.IsDir() {
		t.Fatalf("leader worktree missing: %v", err)
	}
	detail, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if detail.Workspace == nil || detail.Workspace.ProjectID != localProjectID || detail.Worktree != wantWt || detail.Branch == "" {
		t.Fatalf("detail workspace = %+v worktree=%q branch=%q", detail.Workspace, detail.Worktree, detail.Branch)
	}

	// Worker spawn with projectId gets its own worktree.
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发", "projectId": localProjectID})
	niumaSpec := env.rt.spawns[niumaID]
	if niumaSpec.WorktreePath != filepath.Join(env.dir, "workspaces", localProjectID, "wt", niumaID) {
		t.Fatalf("niuma worktree = %q", niumaSpec.WorktreePath)
	}

	// task_assign switches the owner worktree to the task's requirement project.
	other, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "other-project"})
	if toolErr != nil {
		t.Fatalf("project_create other: %v", toolErr)
	}
	otherProjectID := other.(map[string]any)["id"].(string)
	req, _ := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": otherProjectID, "title": "跨项目任务",
	})
	task, toolErr := env.callTool(leaderID, "task_create", map[string]any{
		"requirementId": req.(map[string]any)["id"], "title": "切项目",
	})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{
		"taskId": task.(map[string]any)["id"], "ownerAgentId": niumaID,
	}); toolErr != nil {
		t.Fatalf("task_assign: %v", toolErr)
	}
	niumaDetail, _ := env.app.GetAgentDetail(ctx, niumaID)
	if niumaDetail.Workspace == nil || niumaDetail.Workspace.ProjectID != otherProjectID {
		t.Fatalf("niuma workspace after assign = %+v", niumaDetail.Workspace)
	}
	if _, err := os.Stat(niumaDetail.Workspace.Path); err != nil {
		t.Fatalf("niuma other-project worktree missing: %v", err)
	}

	// project archive removes worktrees (B2 lead ruling).
	if _, toolErr := env.callTool(leaderID, "project_update", map[string]any{
		"projectId": otherProjectID, "status": shared.ProjectArchived,
	}); toolErr != nil {
		t.Fatalf("project_update archived: %v", toolErr)
	}
	if info, err := os.Stat(filepath.Join(env.dir, "workspaces", otherProjectID, "wt", niumaID)); err == nil && info.IsDir() {
		t.Fatalf("worktree not removed on project archive")
	}
}
