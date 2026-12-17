package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// TestEffectiveConfigRoleLayersSecretaryAndLeader guards the Stage 5 role
// prompt fixes on the M9 layered prompt model: the effective Role follows
// agent.Role (secretary is not injected a leader role layer), fixed L0/首 rules
// are always present, and retired config.toml [prompts] role_* overrides are
// ignored.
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
	// Retired global role overrides: kept parseable in config.toml for one
	// release but must never enter any prompt.
	if _, _, err := e.app.UpdateSettings([]byte(`{"prompts":{"roleSecretary":"LEGACY-SECRETARY-ROLE","roleLeader":"LEGACY-LEADER-ROLE","roleNiuma":"LEGACY-NIUMA-ROLE"}}`)); err != nil {
		t.Fatalf("set legacy prompt overrides: %v", err)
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
		if eff.Prompt != "SECRETARY-PERSONA" || eff.PersonaSource != "custom" {
			t.Fatalf("secretary persona = %q source=%q", eff.Prompt, eff.PersonaSource)
		}
		text := agents.FinalInstructionsFor(eff, agents.SkillModeNative)
		if !strings.Contains(text, "SECRETARY-PERSONA") || !strings.Contains(text, agents.CollaborationWorkflow()) || !strings.HasSuffix(text, agents.HardRules()) {
			t.Fatalf("secretary prompt missing persona/fixed layers:\n%s", text)
		}
		spec, specErr := e.app.buildAgentSpec(ctx, ag)
		if specErr != nil {
			t.Fatalf("buildAgentSpec(secretary): %v", specErr)
		}
		if spec.Role != shared.RoleSecretary || spec.SystemPrompt != text {
			t.Fatalf("secretary spec role=%q or SystemPrompt differs from FinalInstructionsFor", spec.Role)
		}
		if spec.Env["AG_AGENT_GUIDANCE"] != agents.CollaborationWorkflow() {
			t.Fatalf("secretary AG_AGENT_GUIDANCE is not the fixed collaboration workflow")
		}
		for _, legacy := range []string{"LEGACY-SECRETARY-ROLE", "LEGACY-LEADER-ROLE", "LEGACY-NIUMA-ROLE"} {
			if strings.Contains(spec.SystemPrompt, legacy) {
				t.Fatalf("legacy global prompt override %q leaked into secretary prompt", legacy)
			}
		}
		if strings.Contains(spec.SystemPrompt, agents.DefaultLeaderPersona()) {
			t.Fatalf("secretary prompt contains the leader default persona")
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
		if eff.Role != shared.RoleLeader || eff.Prompt != "LEADER-PERSONA" || eff.PersonaSource != "custom" {
			t.Fatalf("leader eff role/prompt/source = %q/%q/%q", eff.Role, eff.Prompt, eff.PersonaSource)
		}
		text := agents.FinalInstructionsFor(eff, agents.SkillModeNative)
		if !strings.Contains(text, "LEADER-PERSONA") || !strings.Contains(text, agents.CollaborationWorkflow()) || !strings.HasSuffix(text, agents.HardRules()) {
			t.Fatalf("leader prompt missing persona/fixed layers:\n%s", text)
		}
		spec, specErr := e.app.buildAgentSpec(ctx, ag)
		if specErr != nil {
			t.Fatalf("buildAgentSpec(leader): %v", specErr)
		}
		if spec.SystemPrompt != text || spec.Env["AG_AGENT_GUIDANCE"] != agents.CollaborationWorkflow() {
			t.Fatalf("leader spec prompt/guidance mismatch")
		}
		for _, legacy := range []string{"LEGACY-SECRETARY-ROLE", "LEGACY-LEADER-ROLE", "LEGACY-NIUMA-ROLE"} {
			if strings.Contains(spec.SystemPrompt, legacy) {
				t.Fatalf("legacy global prompt override %q leaked into leader prompt", legacy)
			}
		}
		if strings.Contains(spec.SystemPrompt, agents.DefaultSecretaryPersona()) {
			t.Fatalf("leader prompt contains the secretary default persona")
		}
	})
}

// TestEffectiveConfigNiumaDefaultPersona guards the app-level niuma path: an
// empty niuma prompt resolves to the built-in default niuma persona (never the
// leader's persona), own prompts still win, and provenance is not inherited.
func TestEffectiveConfigNiumaDefaultPersona(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Niuma Persona Leader")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"prompt":"LEADER-PERSONA"}`)); err != nil {
		t.Fatalf("set leader prompt: %v", err)
	}
	// worker_spawn with no prompt stores an empty prompt (M9 default persona).
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Niuma One"})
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
	if eff.Prompt != agents.DefaultNiumaPersona() {
		t.Fatalf("empty niuma prompt did not resolve to default niuma persona: %q", eff.Prompt)
	}
	if eff.PersonaSource != "default" {
		t.Fatalf("niuma default persona source = %q, want default", eff.PersonaSource)
	}
	if eff.Model != "test-model" || eff.Provider != "test-provider" {
		t.Fatalf("niuma should still inherit leader model/provider, got %q/%q", eff.Model, eff.Provider)
	}
	spec, specErr := env.app.buildAgentSpec(ctx, ag)
	if specErr != nil {
		t.Fatalf("buildAgentSpec(niuma): %v", specErr)
	}
	if strings.Contains(spec.SystemPrompt, "LEADER-PERSONA") || strings.Contains(spec.SystemPrompt, agents.DefaultLeaderPersona()) {
		t.Fatalf("niuma SystemPrompt leaked leader persona:\n%s", spec.SystemPrompt)
	}
	if !strings.Contains(spec.SystemPrompt, agents.DefaultNiumaPersona()) || !strings.Contains(spec.SystemPrompt, agents.CollaborationWorkflow()) {
		t.Fatalf("niuma SystemPrompt missing default persona/workflow:\n%s", spec.SystemPrompt)
	}
	if spec.Env["AG_AGENT_GUIDANCE"] != agents.CollaborationWorkflow() {
		t.Fatalf("niuma AG_AGENT_GUIDANCE mismatch")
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
	if eff.Prompt != "NIUMA-PERSONA" || eff.PersonaSource != "custom" {
		t.Fatalf("niuma own prompt = %q source=%q", eff.Prompt, eff.PersonaSource)
	}
	spec, specErr = env.app.buildAgentSpec(ctx, ag)
	if specErr != nil {
		t.Fatalf("buildAgentSpec(niuma with prompt): %v", specErr)
	}
	if !strings.Contains(spec.SystemPrompt, "角色人格（niuma）：\nNIUMA-PERSONA") || strings.Contains(spec.SystemPrompt, "LEADER-PERSONA") {
		t.Fatalf("niuma own prompt / leader leak in SystemPrompt:\n%s", spec.SystemPrompt)
	}
}
