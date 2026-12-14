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
		Role:         shared.RoleLeader,
		RoleTemplate: shared.RoleTemplateGeneral,
		Prompt:       "PERSONAL-NOTE",
		Skills:       []Skill{{ID: "platform-model", Title: "平台模型", Content: "SKILL-BODY-TEXT"}},
		MaxNiuma:     3,
	}
	text := FinalInstructions(eff)
	parts := []string{
		PlatformPrompt(shared.RoleLeader),
		RoleTemplatePrompt(shared.RoleTemplateGeneral),
		"个人说明（leader 配置）：PERSONAL-NOTE",
		"Skills（建议性最佳实践）：",
		"### 平台模型\nSKILL-BODY-TEXT",
		RoleGuidance(shared.RoleLeader),
		"硬规则（D2 §8.1）",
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

func TestFinalInstructionsIgnoresLegacyCustomSkills(t *testing.T) {
	eff := Effective{Role: shared.RoleLeader, CustomSkills: []CustomSkill{{Name: "custom-x", Description: "CUSTOM-DESC"}}}
	text := FinalInstructions(eff)
	if strings.Contains(text, "自定义 skill") || strings.Contains(text, "CUSTOM-DESC") {
		t.Fatalf("legacy custom skills must not render:\n%s", text)
	}
}

func TestFinalInstructionsPromptOverrides(t *testing.T) {
	eff := Effective{Role: shared.RoleLeader, RoleTemplate: shared.RoleTemplateDev}
	text := FinalInstructionsWith(eff, PromptOverrides{
		PlatformLeader: "GLOBAL-PLATFORM-TEXT",
		RoleDev:        "GLOBAL-DEV-TEXT",
	})
	for _, want := range []string{"GLOBAL-PLATFORM-TEXT", "GLOBAL-DEV-TEXT"} {
		if !strings.Contains(text, want) {
			t.Fatalf("overridden prompt missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, PlatformPrompt(shared.RoleLeader)) || strings.Contains(text, RoleTemplatePrompt(shared.RoleTemplateDev)) {
		t.Fatalf("built-in layers should be replaced:\n%s", text)
	}
	// Empty overrides keep the built-in layers.
	if plain := FinalInstructions(eff); !strings.Contains(plain, PlatformPrompt(shared.RoleLeader)) {
		t.Fatalf("default prompt changed:\n%s", plain)
	}
}
