package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestContainerMountCloneAndPortAllocation(t *testing.T) {
	gitOrSkipApp(t)
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{
		"name": "ctr-project", "containerConfig": map[string]any{"ports": []string{"18081:80"}},
	})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	repoDir := filepath.Join(env.dir, "workspaces", projectID, "repo")

	build, toolErr := env.callTool(leaderID, "image_build", map[string]any{"projectId": projectID, "tag": "app:dev"})
	if toolErr != nil {
		t.Fatalf("image_build: %v", toolErr)
	}
	imageID := build.(map[string]any)["imageId"].(string)
	waitImageStatus(t, env, projectID, imageID, shared.ImageReady)

	// mode=mount: bind the project repo into /workspace + project default port.
	mountCtr, toolErr := env.callTool(leaderID, "container_create", map[string]any{
		"projectId": projectID, "imageId": imageID, "mode": "mount", "ports": []string{"18081:80"},
	})
	if toolErr != nil {
		t.Fatalf("container_create mount: %v", toolErr)
	}
	mountMap := mountCtr.(map[string]any)
	if mountMap["mode"] != "mount" {
		t.Fatalf("container = %v", mountMap)
	}
	portsJSON, _ := json.Marshal(mountMap["ports"])
	if !strings.Contains(string(portsJSON), "18081:80") {
		t.Fatalf("container ports = %s", portsJSON)
	}
	runs := env.docker.Runs()
	if len(runs) != 1 || len(runs[0].Mounts) != 1 || runs[0].Mounts[0] != repoDir+":/workspace" {
		t.Fatalf("docker mount request = %+v", runs)
	}
	if len(runs[0].Ports) != 1 || runs[0].Ports[0] != "18081:80" {
		t.Fatalf("docker ports = %v", runs[0].Ports)
	}

	// Same host port in the same project → 409 CONFLICT.
	if _, toolErr := env.callTool(leaderID, "container_create", map[string]any{
		"projectId": projectID, "imageId": imageID, "ports": []string{"18081:80"},
	}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("port conflict: want CONFLICT, got %v", toolErr)
	}

	// mode=clone: copy the repo into the container instead of mounting.
	cloneCtr, toolErr := env.callTool(leaderID, "container_create", map[string]any{
		"projectId": projectID, "imageId": imageID, "mode": "clone", "ports": []string{":8081"},
	})
	if toolErr != nil {
		t.Fatalf("container_create clone: %v", toolErr)
	}
	_ = cloneCtr
	runs = env.docker.Runs()
	last := runs[len(runs)-1]
	if last.CloneFrom != repoDir || len(last.Mounts) != 0 {
		t.Fatalf("docker clone request = %+v", last)
	}
	if len(last.Ports) != 1 || !strings.Contains(last.Ports[0], ":8081") {
		t.Fatalf("ephemeral port mapping = %v", last.Ports)
	}

	// No container_config ports → OS ephemeral host port for container 8080.
	proj2, _ := env.callTool(leaderID, "project_create", map[string]any{"name": "ephemeral"})
	project2ID := proj2.(map[string]any)["id"].(string)
	build2, _ := env.callTool(leaderID, "image_build", map[string]any{"projectId": project2ID, "tag": "ep:dev"})
	image2 := build2.(map[string]any)["imageId"].(string)
	waitImageStatus(t, env, project2ID, image2, shared.ImageReady)
	ctr, toolErr := env.callTool(leaderID, "container_create", map[string]any{
		"projectId": project2ID, "imageId": image2,
	})
	if toolErr != nil {
		t.Fatalf("container_create ephemeral: %v", toolErr)
	}
	ports := ctr.(map[string]any)["ports"].([]any)
	if len(ports) != 1 || !strings.Contains(ports[0].(string), ":8080") {
		t.Fatalf("ephemeral ports = %v", ports)
	}
	_ = ctx
}
