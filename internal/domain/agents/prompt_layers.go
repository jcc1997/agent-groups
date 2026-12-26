package agents

import (
	"embed"
	"encoding/json"
	"strings"
	"sync"

	"agent-groups/internal/domain/shared"
)

// M9/prompt-v10 layered prompt model (docs/collaboration.md):
//
//	L0 fixed   CommonPrompt → RolePrompt (product-owned, code/embed)
//	L2 persona Role persona style (editable per agent; template/default/custom/none)
//	L3 skills  selected shared skills (folded in prompt mode; native runtimes materialize)
//	L1 rules   HardRules (execution boundary; injected last)
//
// FinalInstructionsFor composes exactly this order. CommonPrompt, RolePrompt
// and HardRules are fixed layers: always injected and never removable or
// overridable by a persona/template. A persona only contributes style.

//go:embed prompts/common.md prompts/cos.md prompts/leader.md prompts/niuma.md personas/*.md personas/manifest.json
var promptFS embed.FS

// PromptVersion identifies the fixed-layer wording/assembly contract (bump when
// CommonPrompt / RolePrompt / HardRules / assembly changes).
const PromptVersion = "prompt-v10"

// DefaultLeaderTemplateID is the builtin leader persona template used when a
// new leader has neither an explicit prompt nor a chosen persona template.
var DefaultLeaderTemplateID = "leader-design-veteran"

const (
	DefaultCoSTemplateID   = "cos-default"
	DefaultNiumaTemplateID = "niuma-default"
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
// leader templates followed by the default cos and niuma personas).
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

// DefaultCoSPersona is the embedded default cos persona.
func DefaultCoSPersona() string {
	return defaultPersonaForRole(shared.RoleCoS, DefaultCoSTemplateID)
}

// DefaultNiumaPersona is the embedded default niuma persona.
func DefaultNiumaPersona() string {
	return defaultPersonaForRole(shared.RoleNiuma, DefaultNiumaTemplateID)
}

// CommonPrompt is the fixed shared prompt (platform boundaries, collaboration
// contract, six-term glossary) injected for every role.
func CommonPrompt() string { return promptBody("prompts/common.md") }

// CoSPrompt is the fixed CoS role prompt.
func CoSPrompt() string { return promptBody("prompts/cos.md") }

// LeaderPrompt is the fixed Leader role prompt.
func LeaderPrompt() string { return promptBody("prompts/leader.md") }

// NiumaPrompt is the fixed Niuma role prompt.
func NiumaPrompt() string { return promptBody("prompts/niuma.md") }

// RolePrompt returns the fixed role prompt injected for role. Unknown or empty
// roles have no role prompt (CommonPrompt/HardRules still apply).
func RolePrompt(role string) string {
	switch strings.TrimSpace(role) {
	case shared.RoleCoS:
		return CoSPrompt()
	case shared.RoleLeader:
		return LeaderPrompt()
	case shared.RoleNiuma:
		return NiumaPrompt()
	default:
		return ""
	}
}

// HardRules is the fixed L1 execution boundary (tool truth/identity/no_reply).
// It is not persona and is always injected last.
func HardRules() string {
	return "硬规则（安全边界）：assistant text 不会送达其他成员；对外可见回复只能用 room_say；本回合无需回复时必须调用 no_reply(reason)。"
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
	CommonPrompt string
	RolePrompt   string
	Persona      string
	Skills       string // rendered skills block; empty in native mode or with no skills
	HardRules    string
	Text         string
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
// CommonPrompt → RolePrompt → Persona → Skills (prompt mode) → HardRules.
// CommonPrompt, RolePrompt and HardRules are always present; a persona can
// never remove or override them.
func ComposePrompt(eff Effective, mode SkillMode) PromptSections {
	common := CommonPrompt()
	rolePrompt := RolePrompt(eff.Role)
	persona := strings.TrimSpace(eff.Prompt)
	skillsBlock := ""
	if mode != SkillModeNative && len(eff.Skills) > 0 {
		skillsBlock = "Skills（建议性最佳实践，不是硬规则）：\n" + renderSkillsBlock(eff.Skills)
	}
	rules := HardRules()

	parts := make([]string, 0, 6)
	parts = append(parts, common)
	if rolePrompt != "" {
		parts = append(parts, rolePrompt)
	}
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
		CommonPrompt: common,
		RolePrompt:   rolePrompt,
		Persona:      persona,
		Skills:       skillsBlock,
		HardRules:    rules,
		Text:         strings.Join(parts, "\n\n"),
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
