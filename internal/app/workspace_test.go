package app

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestF11HubHasNoWorkspaceRepoOrWorktreeBoundary pins M6.3b / F11: after a
// project is created, bound as the leader's defaultProjectId and the agent is
// started, the Hub data dir holds no repo clone, no git repo/worktree, no
// workspaces/ tree and no per-agent runtime directory. Execution working
// directories are node-local; project repoUrl/defaultBranch are metadata only.
func TestF11HubHasNoWorkspaceRepoOrWorktreeBoundary(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("周")

	// project_create keeps repoUrl/defaultBranch as metadata. An unreachable
	// URL must not be cloned or fetched (the old Hub path failed here).
	const repoURL = "https://example.invalid/team/never-cloned.git"
	created, toolErr := env.callTool(leaderID, "project_create", map[string]any{
		"name": "边界项目", "repoUrl": repoURL, "defaultBranch": "main",
	})
	if toolErr != nil {
		t.Fatalf("project_create metadata-only: %v", toolErr)
	}
	project := created.(map[string]any)
	projectID, _ := project["id"].(string)
	if projectID == "" {
		t.Fatalf("project id missing: %v", project)
	}
	if project["repoUrl"] != repoURL || project["defaultBranch"] != "main" {
		t.Fatalf("project repo metadata = %v", project)
	}

	// The boss setup create path is metadata-only too.
	bossProject, err := env.app.CreateBossProject(ctx, "Boss 首个项目", "引导创建")
	if err != nil {
		t.Fatalf("CreateBossProject metadata-only: %v", err)
	}
	if bossProject.ID == "" || bossProject.Name != "Boss 首个项目" {
		t.Fatalf("boss project = %+v", bossProject)
	}

	// The project row and its metadata are still readable through the API/tool.
	read, toolErr := env.callTool(leaderID, "project_read", map[string]any{"projectId": projectID})
	if toolErr != nil {
		t.Fatalf("project_read: %v", toolErr)
	}
	row := read.(map[string]any)["project"].(map[string]any)
	if row["name"] != "边界项目" || row["repoUrl"] != repoURL || row["defaultBranch"] != "main" {
		t.Fatalf("project row = %v", row)
	}

	// Set leader defaultProjectId, then start the agent. The old Hub path
	// created a project repo + worktree at start; now nothing of the sort is
	// created and no Hub-local worktree/branch reaches the runtime spec.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"defaultProjectId":"`+projectID+`"}`)); err != nil {
		t.Fatalf("set defaultProjectId: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader with default project: %v", err)
	}
	spec, ok := env.rt.spawns[leaderID]
	if !ok {
		t.Fatalf("runtime Spawn not called")
	}
	if spec.Cwd != "" || spec.WorktreePath != "" || spec.Branch != "" {
		t.Fatalf("hub passed workspace/worktree to runtime: cwd=%q worktree=%q branch=%q",
			spec.Cwd, spec.WorktreePath, spec.Branch)
	}
	if _, has := spec.Env["AG_AGENT_WORKTREE"]; has {
		t.Fatalf("spec env still carries AG_AGENT_WORKTREE")
	}
	if _, has := spec.Env["AG_AGENT_BRANCH"]; has {
		t.Fatalf("spec env still carries AG_AGENT_BRANCH")
	}
	if spec.Env["AG_AGENT_PROJECT_ID"] != projectID {
		t.Fatalf("AG_AGENT_PROJECT_ID = %q, want %q", spec.Env["AG_AGENT_PROJECT_ID"], projectID)
	}

	// Tool/API detail shape stays read-only compatible and carries no
	// workspace binding from the old B2 path.
	detail, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("get agent detail: %v", err)
	}
	if detail.Workspace != nil || detail.Worktree != "" || detail.Branch != "" {
		t.Fatalf("detail workspace = %+v worktree=%q branch=%q", detail.Workspace, detail.Worktree, detail.Branch)
	}
	rawDetail, merr := json.Marshal(detail)
	if merr != nil {
		t.Fatalf("marshal detail: %v", merr)
	}
	for _, legacyKey := range []string{`"workspace"`, `"worktree"`, `"branch"`} {
		if strings.Contains(string(rawDetail), legacyKey) {
			t.Fatalf("detail JSON still exposes %s: %s", legacyKey, rawDetail)
		}
	}

	// F11 boundary on disk: no workspaces/, no repo/worktree/.git anywhere
	// under the Hub data dir, and no per-agent runtime directory.
	if _, err := os.Stat(filepath.Join(env.dir, "workspaces")); !os.IsNotExist(err) {
		t.Fatalf("hub created workspaces/ (stat err=%v)", err)
	}
	agentsDir := filepath.Join(env.dir, "agents")
	entries, rerr := os.ReadDir(agentsDir)
	if rerr != nil {
		t.Fatalf("read agents dir: %v", rerr)
	}
	if len(entries) == 0 {
		t.Fatalf("expected hub token files under %s", agentsDir)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatalf("hub created per-agent runtime directory %s", filepath.Join(agentsDir, entry.Name()))
		}
	}
	if _, err := os.Stat(filepath.Join(agentsDir, leaderID)); !os.IsNotExist(err) {
		t.Fatalf("hub created agents/%s runtime dir (stat err=%v)", leaderID, err)
	}
	var repoArtifacts []string
	werr := filepath.WalkDir(env.dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if name == ".git" || name == "workspaces" || name == "wt" || name == "repo" {
			rel, _ := filepath.Rel(env.dir, path)
			repoArtifacts = append(repoArtifacts, filepath.ToSlash(rel))
		}
		return nil
	})
	if werr != nil {
		t.Fatalf("walk data dir: %v", werr)
	}
	if len(repoArtifacts) > 0 {
		t.Fatalf("hub created repo/worktree artifacts: %v", repoArtifacts)
	}

	// Issues, tasks and task_assign still work; assigning a task no
	// longer switches/creates a worktree for its owner.
	reqOut, toolErr := env.callTool(leaderID, "issue_create", map[string]any{
		"projectId": projectID, "title": "边界 issue",
	})
	if toolErr != nil {
		t.Fatalf("issue_create: %v", toolErr)
	}
	reqID, _ := reqOut.(map[string]any)["id"].(string)
	if reqID == "" {
		t.Fatalf("issue id missing: %v", reqOut)
	}
	taskOut, toolErr := env.callTool(leaderID, "task_create", map[string]any{
		"issueId": reqID, "title": "边界任务",
	})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID, _ := taskOut.(map[string]any)["id"].(string)
	if taskID == "" {
		t.Fatalf("task id missing: %v", taskOut)
	}
	if _, toolErr := env.callTool(leaderID, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": leaderID,
	}); toolErr != nil {
		t.Fatalf("task_assign: %v", toolErr)
	}
	readBack, toolErr := env.callTool(leaderID, "project_read", map[string]any{"projectId": projectID})
	if toolErr != nil {
		t.Fatalf("project_read after task: %v", toolErr)
	}
	if reqs, _ := readBack.(map[string]any)["issues"].([]any); len(reqs) != 1 {
		t.Fatalf("project issues = %v", readBack.(map[string]any)["issues"])
	}

	// Project whiteboards are .board.jsonl files under the project knowledge
	// root, never the retired issue-board or <data>/boards paths/workspace.
	if _, toolErr := env.callTool(leaderID, "board_edit", map[string]any{
		"projectId": projectID, "path": "boards/workspace.board.jsonl",
		"ops": []map[string]any{{"op": "insert", "type": "markdown", "text": "边界白板块"}},
	}); toolErr != nil {
		t.Fatalf("board_edit: %v", toolErr)
	}
	boardPath := filepath.Join(env.dir, "projects", projectID, "knowledge", "boards", "workspace.board.jsonl")
	if raw, err := os.ReadFile(boardPath); err != nil || !strings.Contains(string(raw), "边界白板块") {
		t.Fatalf("board file missing/without node at %s: err=%v content=%q", boardPath, err, raw)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "boards")); !os.IsNotExist(err) {
		t.Fatalf("legacy boards/ dir must not be created (stat err=%v)", err)
	}

	// Project knowledge still uses projects/<pid>/knowledge.
	if _, toolErr := env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": projectID, "path": "design/api.md",
		"content": "# API\n\n边界项目知识文档\n",
	}); toolErr != nil {
		t.Fatalf("knowledge_write: %v", toolErr)
	}
	knowledgePath := filepath.Join(env.dir, "projects", projectID, "knowledge", "design", "api.md")
	if raw, err := os.ReadFile(knowledgePath); err != nil || !strings.Contains(string(raw), "边界项目知识文档") {
		t.Fatalf("project knowledge missing at %s: err=%v content=%q", knowledgePath, err, raw)
	}
	// Boss knowledge read API serves the same projects/<pid>/knowledge truth,
	// listing both the markdown doc and the whiteboard file.
	tree, kerr := env.app.KnowledgeTree(ctx, projectID)
	if kerr != nil || len(tree.Files) != 2 ||
		tree.Files[0].Path != "boards/workspace.board.jsonl" || tree.Files[1].Path != "design/api.md" {
		t.Fatalf("KnowledgeTree = %+v err=%v", tree, kerr)
	}
	doc, kerr := env.app.KnowledgeFile(ctx, projectID, "design/api.md")
	if kerr != nil || !strings.Contains(doc["content"].(string), "边界项目知识文档") {
		t.Fatalf("KnowledgeFile = %v err=%v", doc, kerr)
	}
	// Boss project read API still returns the row + issues + metadata.
	projectDetail, derr := env.app.BossProjectDetail(ctx, projectID)
	if derr != nil || projectDetail.Project.RepoURL != repoURL || projectDetail.Project.DefaultBranch != "main" || len(projectDetail.Issues) != 1 {
		t.Fatalf("BossProjectDetail = %+v err=%v", projectDetail, derr)
	}

	// Archiving the project is metadata-only: no worktree cleanup needed and
	// the row/board/knowledge remain readable.
	if _, toolErr := env.callTool(leaderID, "project_update", map[string]any{
		"projectId": projectID, "status": "archived",
	}); toolErr != nil {
		t.Fatalf("project_update archive: %v", toolErr)
	}
	archived, toolErr := env.callTool(leaderID, "project_read", map[string]any{"projectId": projectID})
	if toolErr != nil {
		t.Fatalf("project_read archived: %v", toolErr)
	}
	if got := archived.(map[string]any)["project"].(map[string]any)["status"]; got != "archived" {
		t.Fatalf("archived project status = %v", got)
	}
	if _, err := os.Stat(boardPath); err != nil {
		t.Fatalf("board file disappeared after project archive: %v", err)
	}
	if _, err := os.Stat(knowledgePath); err != nil {
		t.Fatalf("knowledge file disappeared after project archive: %v", err)
	}
}
