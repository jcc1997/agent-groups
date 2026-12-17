package agents

import (
	"embed"
	"encoding/json"
	"strings"
	"sync"

	"agent-groups/internal/domain/shared"
)

// M9 layered prompt model (docs/stage5/prompt-layers-design.md):
//
//	L0 fixed   PlatformIntro → CollaborationWorkflow (product-owned, code/embed)
//	L2 persona Role persona (editable per agent; Template/default/custom/none)
//	L3 skills  selected shared skills (folded in prompt mode; native runtimes materialize)
//	L1 rules   HardRules (execution boundary; injected last)
//
// FinalInstructionsFor composes exactly this order. Fixed layers are always
// injected and cannot be overridden or removed by a persona/template.

//go:embed prompts/platform-intro.md prompts/collaboration-workflow.md personas/*.md personas/manifest.json
var promptFS embed.FS

// PromptVersion identifies the fixed-layer wording/assembly contract (bump when
// PlatformIntro / CollaborationWorkflow / HardRules / assembly changes).
const PromptVersion = "prompt-v6"

// DefaultLeaderTemplateID is the builtin leader persona template used when a
// new leader has neither an explicit prompt nor a chosen persona template.
var DefaultLeaderTemplateID = "leader-design-veteran"

const (
	DefaultSecretaryTemplateID = "secretary-default"
	DefaultNiumaTemplateID     = "niuma-default"
)

// PersonaSeed is one builtin persona template embedded in the binary. The
// store seeds these into persona_templates (builtin=1, created_by=platform).
type PersonaSeed struct {
	ID          string
	Name        string
	Description string
	Body        string
	Role        string
	SortOrder   int
	Builtin     bool
	Default     bool
}

type personaManifestEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Role        string `json:"role"`
	SortOrder   int    `json:"sortOrder"`
	Default     bool   `json:"default"`
}

func promptBody(path string) string {
	raw, err := promptFS.ReadFile(path)
	if err != nil {
		// The files are embedded at build time; a missing file is a programming
		// error and should fail loudly in tests rather than silently degrade.
		panic("agents: embedded prompt asset missing: " + path)
	}
	return strings.TrimSpace(string(raw))
}

var (
	personaSeedsOnce sync.Once
	personaSeeds     []PersonaSeed
)

func loadPersonaSeeds() []PersonaSeed {
	personaSeedsOnce.Do(func() {
		raw, err := promptFS.ReadFile("personas/manifest.json")
		if err != nil {
			panic("agents: embedded personas/manifest.json missing: " + err.Error())
		}
		var entries []personaManifestEntry
		if err := json.Unmarshal(raw, &entries); err != nil {
			panic("agents: invalid embedded personas/manifest.json: " + err.Error())
		}
		seeds := make([]PersonaSeed, 0, len(entries))
		for _, e := range entries {
			role := strings.TrimSpace(e.Role)
			if role == "" {
				role = shared.RoleLeader
			}
			seeds = append(seeds, PersonaSeed{
				ID: e.ID, Name: e.Name, Description: e.Description,
				Body: promptBody("personas/" + e.ID + ".md"), Role: role,
				SortOrder: e.SortOrder, Builtin: true, Default: e.Default,
			})
		}
		personaSeeds = seeds
	})
	return personaSeeds
}

// PersonaSeeds returns the builtin persona templates in manifest order (3
// leader templates followed by the default secretary and niuma personas).
// Callers receive a copy they may modify.
func PersonaSeeds() []PersonaSeed {
	src := loadPersonaSeeds()
	out := make([]PersonaSeed, len(src))
	copy(out, src)
	return out
}

func defaultPersonaForRole(role, fallbackID string) string {
	seeds := loadPersonaSeeds()
	for _, s := range seeds {
		if s.Role == role && s.Default {
			return s.Body
		}
	}
	for _, s := range seeds {
		if s.ID == fallbackID {
			return s.Body
		}
	}
	for _, s := range seeds {
		if s.Role == role {
			return s.Body
		}
	}
	return ""
}

// DefaultLeaderPersona is the embedded body of DefaultLeaderTemplateID.
func DefaultLeaderPersona() string {
	seeds := loadPersonaSeeds()
	for _, s := range seeds {
		if s.ID == DefaultLeaderTemplateID && s.Role == shared.RoleLeader {
			return s.Body
		}
	}
	return defaultPersonaForRole(shared.RoleLeader, DefaultLeaderTemplateID)
}

// DefaultSecretaryPersona is the embedded default secretary persona.
func DefaultSecretaryPersona() string {
	return defaultPersonaForRole(shared.RoleSecretary, DefaultSecretaryTemplateID)
}

// DefaultNiumaPersona is the embedded default niuma persona.
func DefaultNiumaPersona() string {
	return defaultPersonaForRole(shared.RoleNiuma, DefaultNiumaTemplateID)
}

// PlatformIntro is the fixed L0 product explanation (embedded markdown).
func PlatformIntro() string { return promptBody("prompts/platform-intro.md") }

// CollaborationWorkflow is the fixed L0 collaboration contract shared by every
// role (brief / leader through niuma / secretary duties / leader rollup).
func CollaborationWorkflow() string { return promptBody("prompts/collaboration-workflow.md") }

// HardRules is the fixed L1 execution boundary (tool truth/identity/no_reply).
// It is not persona and is always injected last.
func HardRules() string {
	return "硬规则（安全边界）：assistant text 不会送达 boss/leader；对外可见回复只能用 room_say；本回合无需回复时必须调用 no_reply(reason)。"
}

// SkillMode decides how resolved skills reach the runtime. Native runtimes
// discover materialized files themselves; prompt mode renders the guidance
// block into the final instructions.
type SkillMode string

const (
	SkillModePrompt SkillMode = "prompt"
	SkillModeNative SkillMode = "native"
)

// PromptSections is the per-layer view of one composed system prompt. Text is
// the exact final instruction string passed to the runtime as
// AgentSpec.SystemPrompt.
type PromptSections struct {
	PlatformIntro         string
	CollaborationWorkflow string
	Persona               string
	Skills                string // rendered skills block; empty in native mode or with no skills
	HardRules             string
	Text                  string
}

func renderSkillsBlock(skills []Skill) string {
	var b strings.Builder
	for _, skill := range skills {
		title := strings.TrimSpace(skill.Title)
		if title == "" {
			title = skill.ID
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("### " + title + "\n" + skill.Content)
	}
	return b.String()
}

// ComposePrompt builds the layered prompt sections in the fixed order:
// PlatformIntro → CollaborationWorkflow → Persona → Skills (prompt mode) →
// HardRules. Fixed layers are always present; a persona can never remove them.
func ComposePrompt(eff Effective, mode SkillMode) PromptSections {
	intro := PlatformIntro()
	workflow := CollaborationWorkflow()
	persona := strings.TrimSpace(eff.Prompt)
	skillsBlock := ""
	if mode != SkillModeNative && len(eff.Skills) > 0 {
		skillsBlock = "Skills（建议性最佳实践，不是硬规则）：\n" + renderSkillsBlock(eff.Skills)
	}
	rules := HardRules()

	parts := make([]string, 0, 5)
	parts = append(parts, intro, workflow)
	if persona != "" {
		role := strings.TrimSpace(eff.Role)
		if role == "" {
			role = "agent"
		}
		parts = append(parts, "角色人格（"+role+"）：\n"+persona)
	}
	if skillsBlock != "" {
		parts = append(parts, skillsBlock)
	}
	parts = append(parts, rules)

	return PromptSections{
		PlatformIntro:         intro,
		CollaborationWorkflow: workflow,
		Persona:               persona,
		Skills:                skillsBlock,
		HardRules:             rules,
		Text:                  strings.Join(parts, "\n\n"),
	}
}

// FinalInstructionsFor composes the final runtime instruction text for one
// effective config and skill injection mode. It is the single assembly entry
// point shared by buildAgentSpec and prompt preview.
func FinalInstructionsFor(eff Effective, mode SkillMode) string {
	return ComposePrompt(eff, mode).Text
}

// FinalInstructions is the prompt-mode convenience wrapper (kept for tests and
// callers that do not need native-skill handling).
func FinalInstructions(eff Effective) string {
	return FinalInstructionsFor(eff, SkillModePrompt)
}
