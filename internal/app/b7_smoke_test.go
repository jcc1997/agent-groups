package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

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
