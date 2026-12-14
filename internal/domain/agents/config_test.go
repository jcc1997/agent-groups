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
