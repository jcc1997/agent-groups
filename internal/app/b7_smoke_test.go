package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestDSHStartDefersDefaultsToNode pins M6.3b F11: the Hub no longer validates
// or fills DSH model/provider from its own DSH config. Missing values are
// forwarded as-is; the node executor resolves its own dshconfig.Read() fallback
// and acks RUNTIME_CONFIG_REQUIRED when the node has none either.
func TestDSHStartDefersDefaultsToNode(t *testing.T) {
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
	// An empty DSH provider is no longer rejected by the Hub: the node decides
	// (local default or RUNTIME_CONFIG_REQUIRED ack).
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("dsh start with empty provider must be deferred to the node: %v", err)
	}
	spec := env.rt.spawns[leaderID]
	if spec.Model != "m1" || spec.Provider != "" {
		t.Fatalf("hub changed DSH model/provider: model=%q provider=%q", spec.Model, spec.Provider)
	}

	// Explicit config is still forwarded on a later start.
	if _, err := env.app.StopAgent(ctx, leaderID); err != nil {
		t.Fatalf("stop leader: %v", err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"provider":"pi-ai"}`)); err != nil {
		t.Fatalf("patch provider: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start after provider: %v", err)
	}
	spec = env.rt.spawns[leaderID]
	if spec.Model != "m1" || spec.Provider != "pi-ai" {
		t.Fatalf("spec model/provider = %q/%q", spec.Model, spec.Provider)
	}

	// Empty model for DSH is forwarded empty too (the node fills/validates).
	res2, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "无模型2", Runtime: shared.RuntimeDSH, Provider: "pi-ai"})
	if err != nil {
		t.Fatalf("create leader2: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, res2.Agent.ID); err != nil {
		t.Fatalf("dsh start without model must be deferred to the node: %v", err)
	}
	if spec2 := env.rt.spawns[res2.Agent.ID]; spec2.Model != "" || spec2.Provider != "pi-ai" {
		t.Fatalf("spec2 model/provider = %q/%q", spec2.Model, spec2.Provider)
	}

	// codex/claude/pi/opencode keep CLI defaults: empty model/provider is allowed
	// (opencode resolves its free default inside the adapter).
	for _, runtimeName := range []string{shared.RuntimeCodex, shared.RuntimeClaude, shared.RuntimePi, shared.RuntimeOpencode} {
		res, cerr := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: runtimeName, Runtime: runtimeName})
		if cerr != nil {
			t.Fatalf("create %s leader: %v", runtimeName, cerr)
		}
		if _, cerr := env.app.StartAgent(ctx, res.Agent.ID); cerr != nil {
			t.Fatalf("%s start with empty model must be allowed: %v", runtimeName, cerr)
		}
		if s := env.rt.spawns[res.Agent.ID]; s.Model != "" || s.Provider != "" {
			t.Fatalf("%s spec defaults filled by hub: model=%q provider=%q", runtimeName, s.Model, s.Provider)
		}
	}
}

// TestDSHStartDoesNotUseHubLocalDefaults pins that the Hub host's DSH CLI
// config is only exposed as the /meta.dshDefaults first-run form prefill hint:
// it is never applied as an execution default by StartAgent/buildAgentSpec.
func TestDSHStartDoesNotUseHubLocalDefaults(t *testing.T) {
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
	// The hint is still exposed for first-run form prefill.
	meta, err := env.app.Meta(ctx)
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	if meta.DshDefaults == nil || meta.DshDefaults.Provider != "opencode-go" || meta.DshDefaults.Model != "deepseek-v4.1-flash" {
		t.Fatalf("meta.dshDefaults hint = %+v", meta.DshDefaults)
	}
	result, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "继承默认", Runtime: shared.RuntimeDSH,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, result.Agent.ID); err != nil {
		t.Fatalf("start with empty model/provider: %v", err)
	}
	spec := env.rt.spawns[result.Agent.ID]
	if spec.Provider != "" || spec.Model != "" {
		t.Fatalf("hub applied its local DSH defaults at execution: model=%q provider=%q", spec.Model, spec.Provider)
	}
}
