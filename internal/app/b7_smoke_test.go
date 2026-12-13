package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestImageBuildResolvesProjectRepoPathsAndLogsDiagnostics(t *testing.T) {
	gitOrSkipApp(t)
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")

	proj, toolErr := env.callTool(leaderID, "project_create", map[string]any{"name": "img"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := proj.(map[string]any)["id"].(string)
	repoDir := filepath.Join(env.dir, "workspaces", projectID, "repo")

	// 1) default context/dockerfile resolve against the project repo (absolute).
	build, toolErr := env.callTool(leaderID, "image_build", map[string]any{"projectId": projectID, "tag": "ok:ctx"})
	if toolErr != nil {
		t.Fatalf("image_build: %v", toolErr)
	}
	imageID := build.(map[string]any)["imageId"].(string)
	waitImageStatus(t, env, projectID, imageID, shared.ImageReady)
	builds := env.docker.Builds()
	if len(builds) != 1 {
		t.Fatalf("docker build count = %d", len(builds))
	}
	if builds[0].Dockerfile != filepath.Join(repoDir, "Dockerfile") {
		t.Fatalf("resolved dockerfile = %q, want %q", builds[0].Dockerfile, filepath.Join(repoDir, "Dockerfile"))
	}
	if builds[0].ContextPath != repoDir {
		t.Fatalf("resolved context = %q, want repo %q", builds[0].ContextPath, repoDir)
	}

	// 2) explicit relative subdir resolves under repo; absolute paths pass through.
	subBuild, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "ok:sub", "context": "sub/dir", "dockerfile": "Dockerfile.dev",
	})
	if toolErr != nil {
		t.Fatalf("image_build sub: %v", toolErr)
	}
	waitImageStatus(t, env, projectID, subBuild.(map[string]any)["imageId"].(string), shared.ImageReady)
	absCtx := filepath.Join(t.TempDir(), "abs-context")
	absDockerfile := filepath.Join(absCtx, "Dockerfile.alt")
	builds = env.docker.Builds()
	last := builds[len(builds)-1]
	if last.ContextPath != filepath.Join(repoDir, "sub", "dir") || last.Dockerfile != filepath.Join(repoDir, "Dockerfile.dev") {
		t.Fatalf("relative resolution = %+v", last)
	}
	absBuild, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "ok:abs", "context": absCtx, "dockerfile": absDockerfile,
	})
	if toolErr != nil {
		t.Fatalf("image_build abs: %v", toolErr)
	}
	waitImageStatus(t, env, projectID, absBuild.(map[string]any)["imageId"].(string), shared.ImageReady)
	builds = env.docker.Builds()
	last = builds[len(builds)-1]
	if last.ContextPath != absCtx || last.Dockerfile != absDockerfile {
		t.Fatalf("absolute paths must be preserved: %+v", last)
	}

	// 3) failure diagnostics: docker output (stdout/stderr) lands in the image log.
	failBuild, toolErr := env.callTool(leaderID, "image_build", map[string]any{
		"projectId": projectID, "tag": "fail:diag",
	})
	if toolErr != nil {
		t.Fatalf("image_build fail: %v", toolErr)
	}
	failID := failBuild.(map[string]any)["imageId"].(string)
	waitImageStatus(t, env, projectID, failID, shared.ImageFailed)
	images, _ := env.store.ListImages(context.Background(), projectID)
	var failed shared.Image
	for _, img := range images {
		if img.ID == failID {
			failed = img
		}
	}
	if failed.LogPath == "" {
		t.Fatalf("failed image has no log path")
	}
	logFile := failed.LogPath
	if !filepath.IsAbs(logFile) {
		logFile = filepath.Join(env.dir, logFile)
	}
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read image log: %v", err)
	}
	logText := string(raw)
	for _, want := range []string{"status=failed", "docker build failed", "Step 1/2", "Dockerfile not found"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("image log missing %q:\n%s", want, logText)
		}
	}
}

func TestDSHStartRequiresModelAndProvider(t *testing.T) {
	t.Setenv("AG_DSH_HOST_HOME", t.TempDir())
	env := newAppEnv(t)
	ctx := context.Background()
	result, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "无模型", Runtime: shared.RuntimeDSH, Model: "m1", Provider: "",
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	leaderID := result.Agent.ID
	if _, err := env.app.StartAgent(ctx, leaderID); err == nil {
		t.Fatalf("dsh start without provider must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeRuntimeConfigRequired {
		t.Fatalf("want RUNTIME_CONFIG_REQUIRED, got %v", err)
	}
	// PATCH provider via config, then start succeeds.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"provider":"pi-ai"}`)); err != nil {
		t.Fatalf("patch provider: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start after provider: %v", err)
	}
	spec := env.rt.spawns[leaderID]
	if spec.Provider != "pi-ai" || spec.Model != "m1" {
		t.Fatalf("spec model/provider = %q/%q", spec.Model, spec.Provider)
	}

	// codex/claude/pi keep CLI defaults: empty model/provider is allowed.
	for _, runtimeName := range []string{shared.RuntimeCodex, shared.RuntimeClaude, shared.RuntimePi} {
		res, cerr := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: runtimeName, Runtime: runtimeName})
		if cerr != nil {
			t.Fatalf("create %s leader: %v", runtimeName, cerr)
		}
		if _, cerr := env.app.StartAgent(ctx, res.Agent.ID); cerr != nil {
			t.Fatalf("%s start with empty model must be allowed: %v", runtimeName, cerr)
		}
	}
	// Model empty for DSH is also rejected.
	res2, _ := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "无模型2", Runtime: shared.RuntimeDSH, Provider: "pi-ai"})
	if _, err := env.app.StartAgent(ctx, res2.Agent.ID); err == nil {
		t.Fatalf("dsh start without model must fail")
	}
	_ = time.Second
}

func TestDSHStartInheritsLocalDefaults(t *testing.T) {
	home := t.TempDir()
	profileDir := filepath.Join(home, "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	patch := "- id: agent-default-model\n  config:\n    provider: opencode-go\n    model: deepseek-v4.1-flash\n"
	if err := os.WriteFile(filepath.Join(profileDir, "cordis.patch.yml"), []byte(patch), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AG_DSH_HOST_HOME", home)
	t.Setenv("AG_DSH_PROFILE", "web")

	env := newAppEnv(t)
	ctx := context.Background()
	result, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "继承默认", Runtime: shared.RuntimeDSH,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, result.Agent.ID); err != nil {
		t.Fatalf("start with local DSH defaults: %v", err)
	}
	spec := env.rt.spawns[result.Agent.ID]
	if spec.Provider != "opencode-go" || spec.Model != "deepseek-v4.1-flash" {
		t.Fatalf("spec model/provider = %q/%q", spec.Model, spec.Provider)
	}
}
