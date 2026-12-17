package agents

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestValidateDoesNotHardcodeSkillIDs(t *testing.T) {
	// Skills v2: the shared repository validates ids at the app layer, not here.
	cfg := Config{Skills: []string{"not-a-skill"}, RoleTemplate: shared.RoleTemplateGeneral}
	if err := Validate(cfg); err != nil {
		t.Fatalf("domain Validate must not reject repo skill ids: %v", err)
	}
}

func TestSkillContentAndResolution(t *testing.T) {
	for _, id := range BuiltinSkills {
		title, content := SkillContent(id)
		if title == "" || content == "" {
			t.Fatalf("skill %q has empty title/content", id)
		}
		if strings.HasPrefix(content, "# ") {
			t.Fatalf("skill %q content still contains the H1 title: %q", id, content)
		}
	}
	if title, content := SkillContent("missing"); title != "missing" || content != "" {
		t.Fatalf("missing skill = (%q,%q)", title, content)
	}
	resolved := resolveSkills([]string{"git-workflow", "platform-model", "git-workflow", " "})
	if len(resolved) != 2 || resolved[0].ID != "git-workflow" || resolved[1].ID != "platform-model" {
		t.Fatalf("resolveSkills order/dedupe = %+v", resolved)
	}
	if resolved[0].Title != "" || resolved[0].Content != "" {
		t.Fatalf("domain resolveSkills must not embed bodies (app hydrates): %+v", resolved[0])
	}
}

func TestEffectiveNiumaDoesNotInheritSkills(t *testing.T) {
	leader := Config{Skills: []string{"team-delivery"}}
	niuma := Config{Skills: []string{"git-workflow"}}

	eff := EffectiveNiuma(leader, niuma)
	ids := eff.SkillIDs()
	if len(ids) != 1 || ids[0] != "git-workflow" {
		t.Fatalf("niuma skills must be its own selection only, got %v", ids)
	}
	if len(eff.CustomSkills) != 0 {
		t.Fatalf("legacy custom skills must not be rendered/inherited: %+v", eff.CustomSkills)
	}
}

func TestFinalInstructionsLayerOrder(t *testing.T) {
	eff := Effective{
		Role:     shared.RoleLeader,
		Prompt:   "PERSONAL-NOTE",
		Skills:   []Skill{{ID: "platform-model", Title: "平台模型", Content: "SKILL-BODY-TEXT"}},
		MaxNiuma: 3,
	}
	text := FinalInstructions(eff)
	parts := []string{
		PlatformIntro(),
		RoleCommon(shared.RoleLeader),
		"专属 prompt（leader 配置）：PERSONAL-NOTE",
		"Skills（建议性最佳实践，不是硬规则）：",
		"### 平台模型\nSKILL-BODY-TEXT",
		"硬规则（安全边界）",
	}
	last := -1
	for _, part := range parts {
		idx := strings.Index(text, part)
		if idx < 0 {
			t.Fatalf("prompt missing %q:\n%s", part, text)
		}
		if idx <= last {
			t.Fatalf("prompt layer %q out of order:\n%s", part, text)
		}
		last = idx
	}
}

func TestFinalInstructionsNativeSkillsAreNotFolded(t *testing.T) {
	eff := Effective{
		Role:   shared.RoleLeader,
		Skills: []Skill{{ID: "platform-model", Title: "平台模型", Content: "SKILL-BODY-TEXT"}},
	}
	text := FinalInstructionsWith(eff, PromptOverrides{}, SkillModeNative)
	if strings.Contains(text, "SKILL-BODY-TEXT") || strings.Contains(text, "Skills（建议性") {
		t.Fatalf("native mode must not fold skills into prompt:\n%s", text)
	}
}

func TestFinalInstructionsIgnoresLegacyCustomSkills(t *testing.T) {
	eff := Effective{Role: shared.RoleLeader, CustomSkills: []CustomSkill{{Name: "custom-x", Description: "CUSTOM-DESC"}}}
	text := FinalInstructions(eff)
	if strings.Contains(text, "自定义 skill") || strings.Contains(text, "CUSTOM-DESC") {
		t.Fatalf("legacy custom skills must not render:\n%s", text)
	}
}

func TestFinalInstructionsPromptOverrides(t *testing.T) {
	eff := Effective{Role: shared.RoleLeader}
	text := FinalInstructionsWith(eff, PromptOverrides{RoleLeader: "GLOBAL-LEADER-TEXT"}, SkillModePrompt)
	if !strings.Contains(text, "GLOBAL-LEADER-TEXT") {
		t.Fatalf("overridden prompt missing:\n%s", text)
	}
	if strings.Contains(text, RoleCommon(shared.RoleLeader)) {
		t.Fatalf("built-in role layer should be replaced:\n%s", text)
	}
	// Empty overrides keep the built-in layer.
	if plain := FinalInstructions(eff); !strings.Contains(plain, RoleCommon(shared.RoleLeader)) {
		t.Fatalf("default prompt changed:\n%s", plain)
	}
	// A niuma uses the niuma override, not the leader text.
	niuma := FinalInstructionsWith(Effective{Role: shared.RoleNiuma}, PromptOverrides{RoleNiuma: "GLOBAL-NIUMA-TEXT"}, SkillModePrompt)
	if !strings.Contains(niuma, "GLOBAL-NIUMA-TEXT") || strings.Contains(niuma, "GLOBAL-LEADER-TEXT") {
		t.Fatalf("niuma override mismatch:\n%s", niuma)
	}
}

func TestEffectiveNiumaDoesNotInheritLeaderPrompt(t *testing.T) {
	leader := Config{
		Role:             shared.RoleLeader,
		Runtime:          shared.RuntimeDSH,
		Model:            "leader-model",
		Provider:         "leader-provider",
		RoleTemplate:     shared.RoleTemplateDev,
		Prompt:           "LEADER-PERSONA",
		DefaultProjectID: "proj-1",
		Language:         "en",
		Permissions: Permissions{
			RequireApproval:  boolPtr(false),
			MaxNiuma:         intPtr(4),
			AllowCreateNiuma: boolPtr(true),
		},
	}

	t.Run("empty niuma prompt stays empty; other leader fields still inherit", func(t *testing.T) {
		eff := EffectiveNiuma(leader, Config{})
		if eff.Prompt != "" {
			t.Fatalf("niuma must not inherit leader.Prompt, got %q", eff.Prompt)
		}
		if eff.Role != shared.RoleNiuma {
			t.Fatalf("niuma effective role = %q, want niuma", eff.Role)
		}
		// Non-prompt inheritance is unchanged.
		if eff.Runtime != shared.RuntimeDSH || eff.Model != "leader-model" || eff.Provider != "leader-provider" {
			t.Fatalf("niuma runtime/model/provider inheritance changed: %+v", eff)
		}
		if eff.RoleTemplate != shared.RoleTemplateDev || eff.DefaultProjectID != "proj-1" || eff.Language != "en" {
			t.Fatalf("niuma template/project/language inheritance changed: %+v", eff)
		}
		if eff.RequireApproval {
			t.Fatalf("niuma should inherit leader RequireApproval=false")
		}
		if eff.AllowCreateNiuma || eff.MaxNiuma != 0 {
			t.Fatalf("niuma must never create niuma: allow=%v max=%d", eff.AllowCreateNiuma, eff.MaxNiuma)
		}
		text := FinalInstructions(eff)
		if strings.Contains(text, "LEADER-PERSONA") {
			t.Fatalf("leader persona leaked into niuma final instructions:\n%s", text)
		}
		if !strings.Contains(text, RoleCommon(shared.RoleNiuma)) {
			t.Fatalf("niuma final instructions missing niuma role layer:\n%s", text)
		}
		if strings.Contains(text, RoleCommon(shared.RoleLeader)) {
			t.Fatalf("leader role layer leaked into niuma final instructions:\n%s", text)
		}
	})

	t.Run("inherit disabled: nothing inherited and prompt stays empty", func(t *testing.T) {
		eff := EffectiveNiuma(leader, Config{InheritLeaderConfig: boolPtr(false)})
		if eff.Prompt != "" {
			t.Fatalf("niuma prompt with inherit=false = %q, want empty", eff.Prompt)
		}
		if eff.Runtime != "" || eff.Model != "" || eff.Provider != "" || eff.DefaultProjectID != "" {
			t.Fatalf("inherit=false leaked leader fields: %+v", eff)
		}
		// Platform defaults still apply (general role template, zh language).
		if eff.RoleTemplate != shared.RoleTemplateGeneral || eff.Language != "zh" {
			t.Fatalf("inherit=false defaults = template %q language %q, want general/zh", eff.RoleTemplate, eff.Language)
		}
		if text := FinalInstructions(eff); strings.Contains(text, "LEADER-PERSONA") || !strings.Contains(text, RoleCommon(shared.RoleNiuma)) {
			t.Fatalf("inherit=false niuma final instructions wrong:\n%s", text)
		}
	})

	t.Run("own niuma prompt still applies and overrides", func(t *testing.T) {
		eff := EffectiveNiuma(leader, Config{Prompt: "NIUMA-PERSONA", Model: "niuma-model"})
		if eff.Prompt != "NIUMA-PERSONA" {
			t.Fatalf("niuma own prompt = %q, want NIUMA-PERSONA", eff.Prompt)
		}
		if eff.Model != "niuma-model" || eff.Provider != "leader-provider" {
			t.Fatalf("niuma own model/leader provider = %q/%q", eff.Model, eff.Provider)
		}
		text := FinalInstructions(eff)
		if !strings.Contains(text, "NIUMA-PERSONA") || strings.Contains(text, "LEADER-PERSONA") {
			t.Fatalf("niuma persona/leader leak in final instructions:\n%s", text)
		}
		if !strings.Contains(text, RoleCommon(shared.RoleNiuma)) {
			t.Fatalf("niuma final instructions missing niuma role layer:\n%s", text)
		}
	})
}
