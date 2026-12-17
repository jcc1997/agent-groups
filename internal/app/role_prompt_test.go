package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// TestEffectiveConfigRoleLayersSecretaryAndLeader guards the Stage 5 bugfix:
// non-niuma effective configs must select the role layer from agent.Role
// (secretary → RoleCommon(secretary)/prompts.roleSecretary; leader unchanged),
// both in FinalInstructionsWith and in the real buildAgentSpec prompt.
func TestEffectiveConfigRoleLayersSecretaryAndLeader(t *testing.T) {
	e := newSecEnv(t)
	ctx := e.ctx

	secRes, err := e.app.CreateSecretary(ctx, CreateSecretaryInput{Runtime: shared.RuntimeDSH, Prompt: "SECRETARY-PERSONA"})
	if err != nil {
		t.Fatalf("create secretary: %v", err)
	}
	leaderRes, err := e.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Role Layer Leader", Runtime: shared.RuntimeDSH, Model: "leader-model", Provider: "leader-provider",
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	if _, err := e.app.UpdateAgentConfig(ctx, leaderRes.Agent.ID, []byte(`{"prompt":"LEADER-PERSONA"}`)); err != nil {
		t.Fatalf("set leader prompt: %v", err)
	}
	// Global role overrides exist in config.toml: each role must pick its own.
	if _, _, err := e.app.UpdateSettings([]byte(`{"prompts":{"roleSecretary":"SECRETARY-GLOBAL-ROLE","roleLeader":"LEADER-GLOBAL-ROLE","roleNiuma":"NIUMA-GLOBAL-ROLE"}}`)); err != nil {
		t.Fatalf("set prompt overrides: %v", err)
	}
	overrides := e.app.promptOverrides()
	if overrides.RoleSecretary != "SECRETARY-GLOBAL-ROLE" || overrides.RoleLeader != "LEADER-GLOBAL-ROLE" || overrides.RoleNiuma != "NIUMA-GLOBAL-ROLE" {
		t.Fatalf("promptOverrides = %+v", overrides)
	}

	t.Run("secretary", func(t *testing.T) {
		ag, found, gerr := e.store.GetAgent(ctx, secRes.Agent.ID)
		if gerr != nil || !found || ag.Role != shared.RoleSecretary {
			t.Fatalf("get secretary: found=%v role=%q err=%v", found, ag.Role, gerr)
		}
		eff, _, _, serr := e.app.effectiveConfigFor(ctx, ag)
		if serr != nil {
			t.Fatalf("effectiveConfigFor(secretary): %v", serr)
		}
		if eff.Role != shared.RoleSecretary {
			t.Fatalf("secretary eff.Role = %q, want secretary", eff.Role)
		}
		if eff.Prompt != "SECRETARY-PERSONA" {
			t.Fatalf("secretary eff.Prompt = %q", eff.Prompt)
		}
		// Built-in layers (no global override): secretary role layer, not leader's.
		plain := agents.FinalInstructionsWith(eff, agents.PromptOverrides{}, agents.SkillModePrompt)
		if !strings.Contains(plain, agents.RoleCommon(shared.RoleSecretary)) {
			t.Fatalf("secretary prompt missing built-in secretary role layer:\n%s", plain)
		}
		if strings.Contains(plain, agents.RoleCommon(shared.RoleLeader)) {
			t.Fatalf("secretary prompt contains leader role layer:\n%s", plain)
		}
		// Global overrides: roleSecretary (not roleLeader) replaces the role layer.
		text := agents.FinalInstructionsWith(eff, overrides, agents.SkillModePrompt)
		if !strings.Contains(text, "SECRETARY-GLOBAL-ROLE") || !strings.Contains(text, "SECRETARY-PERSONA") {
			t.Fatalf("secretary prompt missing secretary override/persona:\n%s", text)
		}
		if strings.Contains(text, "LEADER-GLOBAL-ROLE") || strings.Contains(text, agents.RoleCommon(shared.RoleLeader)) {
			t.Fatalf("secretary prompt contains leader layer/override:\n%s", text)
		}
		// Real spec path (buildAgentSpec → DSH native skills mode, final prompt).
		spec, specErr := e.app.buildAgentSpec(ctx, ag)
		if specErr != nil {
			t.Fatalf("buildAgentSpec(secretary): %v", specErr)
		}
		if spec.Role != shared.RoleSecretary {
			t.Fatalf("secretary spec.Role = %q", spec.Role)
		}
		if !strings.Contains(spec.SystemPrompt, "SECRETARY-GLOBAL-ROLE") || !strings.Contains(spec.SystemPrompt, "SECRETARY-PERSONA") {
			t.Fatalf("secretary SystemPrompt missing role override/persona:\n%s", spec.SystemPrompt)
		}
		if strings.Contains(spec.SystemPrompt, "LEADER-GLOBAL-ROLE") || strings.Contains(spec.SystemPrompt, agents.RoleCommon(shared.RoleLeader)) {
			t.Fatalf("secretary SystemPrompt contains leader layer:\n%s", spec.SystemPrompt)
		}
		if spec.Env["AG_AGENT_GUIDANCE"] != agents.RoleCommon(shared.RoleSecretary) {
			t.Fatalf("secretary AG_AGENT_GUIDANCE = %q, want secretary RoleCommon", spec.Env["AG_AGENT_GUIDANCE"])
		}
	})

	t.Run("leader unchanged", func(t *testing.T) {
		ag, found, gerr := e.store.GetAgent(ctx, leaderRes.Agent.ID)
		if gerr != nil || !found || ag.Role != shared.RoleLeader {
			t.Fatalf("get leader: found=%v role=%q err=%v", found, ag.Role, gerr)
		}
		eff, _, _, serr := e.app.effectiveConfigFor(ctx, ag)
		if serr != nil {
			t.Fatalf("effectiveConfigFor(leader): %v", serr)
		}
		if eff.Role != shared.RoleLeader || eff.Prompt != "LEADER-PERSONA" {
			t.Fatalf("leader eff role/prompt = %q/%q", eff.Role, eff.Prompt)
		}
		plain := agents.FinalInstructionsWith(eff, agents.PromptOverrides{}, agents.SkillModePrompt)
		if !strings.Contains(plain, agents.RoleCommon(shared.RoleLeader)) || strings.Contains(plain, agents.RoleCommon(shared.RoleSecretary)) {
			t.Fatalf("leader built-in role layer wrong:\n%s", plain)
		}
		text := agents.FinalInstructionsWith(eff, overrides, agents.SkillModePrompt)
		if !strings.Contains(text, "LEADER-GLOBAL-ROLE") || !strings.Contains(text, "LEADER-PERSONA") {
			t.Fatalf("leader prompt missing leader override/persona:\n%s", text)
		}
		if strings.Contains(text, "SECRETARY-GLOBAL-ROLE") || strings.Contains(text, agents.RoleCommon(shared.RoleSecretary)) {
			t.Fatalf("leader prompt contains secretary layer/override:\n%s", text)
		}
		spec, specErr := e.app.buildAgentSpec(ctx, ag)
		if specErr != nil {
			t.Fatalf("buildAgentSpec(leader): %v", specErr)
		}
		if !strings.Contains(spec.SystemPrompt, "LEADER-GLOBAL-ROLE") || strings.Contains(spec.SystemPrompt, "SECRETARY-GLOBAL-ROLE") {
			t.Fatalf("leader SystemPrompt role layer wrong:\n%s", spec.SystemPrompt)
		}
		if spec.Env["AG_AGENT_GUIDANCE"] != agents.RoleCommon(shared.RoleLeader) {
			t.Fatalf("leader AG_AGENT_GUIDANCE = %q", spec.Env["AG_AGENT_GUIDANCE"])
		}
	})
}

// TestEffectiveConfigNiumaDoesNotInheritLeaderPrompt guards the app-level path:
// effectiveConfigFor + buildAgentSpec for a niuma with an empty own prompt must
// not carry the leader's persona, while still inheriting other leader fields.
func TestEffectiveConfigNiumaDoesNotInheritLeaderPrompt(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Niuma Prompt Leader")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"prompt":"LEADER-PERSONA"}`)); err != nil {
		t.Fatalf("set leader prompt: %v", err)
	}
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Niuma One"})
	// Clear the niuma's own prompt (worker_spawn fills a compatibility default
	// for empty input): the empty own-prompt case must not fall back to the
	// leader's persona.
	if _, err := env.app.UpdateAgentConfig(ctx, niumaID, []byte(`{"prompt":""}`)); err != nil {
		t.Fatalf("clear niuma prompt: %v", err)
	}

	ag, found, err := env.store.GetAgent(ctx, niumaID)
	if err != nil || !found || ag.Role != shared.RoleNiuma {
		t.Fatalf("get niuma: found=%v role=%q err=%v", found, ag.Role, err)
	}
	eff, _, _, serr := env.app.effectiveConfigFor(ctx, ag)
	if serr != nil {
		t.Fatalf("effectiveConfigFor(niuma): %v", serr)
	}
	if eff.Role != shared.RoleNiuma {
		t.Fatalf("niuma eff.Role = %q", eff.Role)
	}
	if eff.Prompt != "" {
		t.Fatalf("niuma inherited leader prompt: %q", eff.Prompt)
	}
	if eff.Model != "test-model" || eff.Provider != "test-provider" {
		t.Fatalf("niuma should still inherit leader model/provider, got %q/%q", eff.Model, eff.Provider)
	}
	spec, specErr := env.app.buildAgentSpec(ctx, ag)
	if specErr != nil {
		t.Fatalf("buildAgentSpec(niuma): %v", specErr)
	}
	if strings.Contains(spec.SystemPrompt, "LEADER-PERSONA") {
		t.Fatalf("niuma SystemPrompt leaked leader persona:\n%s", spec.SystemPrompt)
	}
	if !strings.Contains(spec.SystemPrompt, agents.RoleCommon(shared.RoleNiuma)) {
		t.Fatalf("niuma SystemPrompt missing niuma role layer:\n%s", spec.SystemPrompt)
	}
	if strings.Contains(spec.SystemPrompt, agents.RoleCommon(shared.RoleLeader)) {
		t.Fatalf("niuma SystemPrompt contains leader role layer:\n%s", spec.SystemPrompt)
	}

	// The niuma's own prompt (set by its leader) still applies.
	if _, err := env.app.UpdateAgentConfig(ctx, niumaID, []byte(`{"prompt":"NIUMA-PERSONA"}`)); err != nil {
		t.Fatalf("set niuma prompt: %v", err)
	}
	ag, _, _ = env.store.GetAgent(ctx, niumaID)
	eff, _, _, serr = env.app.effectiveConfigFor(ctx, ag)
	if serr != nil {
		t.Fatalf("effectiveConfigFor(niuma with prompt): %v", serr)
	}
	if eff.Prompt != "NIUMA-PERSONA" {
		t.Fatalf("niuma own prompt = %q, want NIUMA-PERSONA", eff.Prompt)
	}
	spec, specErr = env.app.buildAgentSpec(ctx, ag)
	if specErr != nil {
		t.Fatalf("buildAgentSpec(niuma with prompt): %v", specErr)
	}
	if !strings.Contains(spec.SystemPrompt, "NIUMA-PERSONA") || strings.Contains(spec.SystemPrompt, "LEADER-PERSONA") {
		t.Fatalf("niuma own prompt / leader leak in SystemPrompt:\n%s", spec.SystemPrompt)
	}
}
