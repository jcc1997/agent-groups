package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/token"
)

func TestBossReadAPIsAndKnowledgeFiles(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "demo", "description": "d"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	req, toolErr := env.callTool(leaderID, "requirement_create", map[string]any{
		"projectId": projectID, "title": "需求A",
	})
	if toolErr != nil {
		t.Fatalf("requirement_create: %v", toolErr)
	}
	requirementID := req.(map[string]any)["id"].(string)
	task, toolErr := env.callTool(leaderID, "task_create", map[string]any{
		"requirementId": requirementID, "title": "任务A",
	})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID := task.(map[string]any)["id"].(string)

	projects, err := env.app.BossProjects(ctx)
	if err != nil || len(projects) != 1 || projects[0].ID != projectID {
		t.Fatalf("projects = %+v err=%v", projects, err)
	}
	detail, err := env.app.BossProjectDetail(ctx, projectID)
	if err != nil || len(detail.Requirements) != 1 || detail.Project.Name != "demo" {
		t.Fatalf("project detail = %+v err=%v", detail, err)
	}
	requirements, err := env.app.BossRequirements(ctx, projectID)
	if err != nil || len(requirements) != 1 {
		t.Fatalf("requirements = %+v err=%v", requirements, err)
	}
	reqDetail, err := env.app.BossRequirementDetail(ctx, requirementID)
	if err != nil || len(reqDetail.Tasks) != 1 || reqDetail.Requirement.Title != "需求A" {
		t.Fatalf("requirement detail = %+v err=%v", reqDetail, err)
	}
	tasks, err := env.app.BossTasks(ctx, requirementID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}
	taskRead, err := env.app.BossTask(ctx, taskID)
	if err != nil || taskRead.Title != "任务A" {
		t.Fatalf("task = %+v err=%v", taskRead, err)
	}

	// Knowledge files: write one, then tree/file reads it; traversal is rejected.
	writer := env.app.knowledge
	if _, err := writer.WriteKnowledge(ctx, projectID, "decisions/auth.md", "# auth\nrefresh tokens"); err != nil {
		t.Fatalf("write knowledge: %v", err)
	}
	tree, err := env.app.KnowledgeTree(ctx, projectID)
	if err != nil || len(tree.Files) != 1 || tree.Files[0].Path != "decisions/auth.md" {
		t.Fatalf("knowledge tree = %+v err=%v", tree, err)
	}
	file, err := env.app.KnowledgeFile(ctx, projectID, "decisions/auth.md")
	if err != nil || !strings.Contains(file["content"].(string), "refresh tokens") {
		t.Fatalf("knowledge file = %+v err=%v", file, err)
	}
	if _, err := env.app.KnowledgeFile(ctx, projectID, "../config.toml"); err == nil {
		t.Fatalf("path traversal must be rejected")
	}
	// The acceptance memory writer uses the same tree (M3 smoke).
	if _, err := writer.WriteKnowledge(ctx, projectID, "acceptance/req_x.md", "# 验收"); err != nil {
		t.Fatalf("write acceptance memory: %v", err)
	}
	tree, err = env.app.KnowledgeTree(ctx, projectID)
	if err != nil || len(tree.Files) != 2 {
		t.Fatalf("knowledge tree after acceptance = %+v err=%v", tree, err)
	}
}

func TestSettingsAtomicWriteAndRestartFlag(t *testing.T) {
	env := newAppEnv(t)

	cfg, err := env.app.Settings()
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if cfg.Server.Port != 4517 || cfg.Obs.LogLevel != "info" {
		t.Fatalf("default settings = %+v", cfg)
	}

	next, restartRequired, err := env.app.UpdateSettings([]byte(`{"obs":{"logLevel":"debug"}}`))
	if err != nil {
		t.Fatalf("patch settings: %v", err)
	}
	if restartRequired {
		t.Fatalf("log level change must not require restart")
	}
	if next.Obs.LogLevel != "debug" {
		t.Fatalf("patched log level = %v", next.Obs.LogLevel)
	}
	raw, err := os.ReadFile(env.app.SettingsPath())
	if err != nil || !strings.Contains(string(raw), `log_level = "debug"`) {
		t.Fatalf("config.toml = %q err=%v", string(raw), err)
	}

	next, restartRequired, err = env.app.UpdateSettings([]byte(`{"server":{"port":45991}}`))
	if err != nil {
		t.Fatalf("patch server port: %v", err)
	}
	if !restartRequired || next.Server.Port != 45991 {
		t.Fatalf("server port patch = %+v restart=%v", next, restartRequired)
	}

	// Invalid settings are rejected and do not corrupt the file.
	if _, _, err := env.app.UpdateSettings([]byte(`{"server":{"port":0}}`)); err == nil {
		t.Fatalf("invalid settings must be rejected")
	}
	after, err := env.app.Settings()
	if err != nil || after.Server.Port != 45991 {
		t.Fatalf("settings after rejected patch = %+v err=%v", after, err)
	}
}

func TestRotateBossTokenRevokesOldToken(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	oldRaw, oldHash := token.Generate(token.KindBoss)
	if err := env.store.InsertToken(ctx, "tok_boss_old", oldHash, token.KindBoss, "", nowString()); err != nil {
		t.Fatalf("insert old boss token: %v", err)
	}
	if info, found, err := env.store.LookupToken(ctx, oldHash); err != nil || !found || info.Kind != token.KindBoss {
		t.Fatalf("old token before rotate = %+v found=%v err=%v", info, found, err)
	}

	rotated, err := env.app.RotateBossToken(ctx)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if rotated.Token == "" || rotated.Token == oldRaw {
		t.Fatalf("rotated token = %q", rotated.Token)
	}
	if _, found, err := env.store.LookupToken(ctx, oldHash); err != nil || found {
		t.Fatalf("old token must be revoked, found=%v err=%v", found, err)
	}
	if info, found, err := env.store.LookupToken(ctx, token.Hash(rotated.Token)); err != nil || !found || info.Kind != token.KindBoss {
		t.Fatalf("new token = %+v found=%v err=%v", info, found, err)
	}
}

func TestKnowledgeReadWriteDelete(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "kb"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	writer := env.app.knowledge
	if _, err := writer.WriteKnowledge(ctx, projectID, "notes/a.md", "hello"); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, err := writer.ReadKnowledge(ctx, projectID, "notes/a.md")
	if err != nil || string(raw) != "hello" {
		t.Fatalf("read = %q err=%v", string(raw), err)
	}
	if err := writer.DeleteKnowledge(ctx, projectID, "notes/a.md"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := writer.ReadKnowledge(ctx, projectID, "notes/a.md"); !os.IsNotExist(err) {
		t.Fatalf("read after delete err = %v, want IsNotExist", err)
	}
	// Files land under <data>/projects/<id>/knowledge (D4 §1).
	if _, err := os.Stat(filepath.Join(env.dir, "projects", projectID, "knowledge")); err != nil {
		t.Fatalf("knowledge root: %v", err)
	}
}

var _ = shared.RuntimeFake
