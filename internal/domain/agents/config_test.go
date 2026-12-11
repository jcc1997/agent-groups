package agents

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestValidateSkillIDs(t *testing.T) {
	if err := ValidateSkillIDs(BuiltinSkills); err != nil {
		t.Fatalf("BuiltinSkills rejected: %v", err)
	}
	if err := ValidateSkillIDs(nil); err != nil {
		t.Fatalf("empty skill list rejected: %v", err)
	}
	err := ValidateSkillIDs([]string{"not-a-skill"})
	if err == nil || err.Code != shared.CodeBadArg || !strings.Contains(err.Message, "not-a-skill") {
		t.Fatalf("unknown id error = %+v", err)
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
	resolved := resolveSkills([]string{"git-workflow", "platform-model"})
	if len(resolved) != 2 || resolved[0].ID != "platform-model" || resolved[1].ID != "git-workflow" {
		t.Fatalf("resolveSkills order = %+v", resolved)
	}
}

func TestEffectiveNiumaUnionsSkills(t *testing.T) {
	leader := Config{
		Skills:       []string{"team-delivery"},
		CustomSkills: []CustomSkill{{Name: "leader-custom", Description: "leader skill"}},
	}
	niuma := Config{Skills: []string{"git-workflow"}}

	eff := EffectiveNiuma(leader, niuma)
	ids := eff.SkillIDs() // sorted
	if len(ids) != 2 || ids[0] != "git-workflow" || ids[1] != "team-delivery" {
		t.Fatalf("niuma skill union = %v", ids)
	}
	if len(eff.CustomSkills) != 1 || eff.CustomSkills[0].Name != "leader-custom" {
		t.Fatalf("niuma custom skills = %+v", eff.CustomSkills)
	}
}

func TestFinalInstructionsLayerOrder(t *testing.T) {
	eff := Effective{
		Role:         shared.RoleLeader,
		RoleTemplate: shared.RoleTemplateGeneral,
		Prompt:       "PERSONAL-NOTE",
		Skills:       []Skill{{ID: "platform-model", Title: "平台模型", Content: "SKILL-BODY-TEXT"}},
		CustomSkills: []CustomSkill{{Name: "custom-x", Description: "CUSTOM-DESC"}},
		MaxNiuma:     3,
	}
	text := FinalInstructions(eff)
	parts := []string{
		PlatformPrompt(shared.RoleLeader),
		RoleTemplatePrompt(shared.RoleTemplateGeneral),
		"个人说明（leader 配置）：PERSONAL-NOTE",
		"Skills（建议性最佳实践）：",
		"### 平台模型\nSKILL-BODY-TEXT",
		"自定义 skill：custom-x — CUSTOM-DESC",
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

func TestFinalInstructionsSkipsEmptyCustomSkill(t *testing.T) {
	eff := Effective{Role: shared.RoleLeader, CustomSkills: []CustomSkill{{Name: "  ", Description: "ignored"}}}
	text := FinalInstructions(eff)
	if strings.Contains(text, "自定义 skill") {
		t.Fatalf("empty custom skill rendered:\n%s", text)
	}
}
