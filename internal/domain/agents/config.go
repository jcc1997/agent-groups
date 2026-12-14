package agents

import (
	"embed"
	"encoding/json"
	"sort"
	"strings"

	"agent-groups/internal/domain/shared"
)

//go:embed skills/*.md
var skillsFS embed.FS

// BuiltinSkills lists the Stage 1 built-in skill ids (17-agent-configuration §3),
// in the fixed order used by the UI/config.
var BuiltinSkills = []string{
	"platform-model",
	"boss-alignment",
	"team-delivery",
	"task-execution",
	"git-workflow",
	"requirement-design",
	"team-roles",
	"review-practice",
}

// Skill is one resolved skill (id/title/content).
type Skill struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content,omitempty"`
}

// CustomSkill is an agent-defined skill (name + description), stage1 17 §3.
type CustomSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Permissions are the agent permission switches (stage1 17 §4). Pointer fields
// distinguish "inherited/absent" from an explicit false.
type Permissions struct {
	AllowCreateNiuma *bool `json:"allowCreateNiuma,omitempty"`
	MaxNiuma         *int  `json:"maxNiuma,omitempty"`
	RequireApproval  *bool `json:"requireApproval,omitempty"`
	WorkspaceAccess  *bool `json:"workspaceAccess,omitempty"`
	ContainerAccess  *bool `json:"containerAccess,omitempty"`
	NetworkAccess    *bool `json:"networkAccess,omitempty"`

	// UI aliases (frontend uses these names; normalized into the canonical fields
	// above on decode and emitted alongside them on read).
	AllowWorkspaceOps      *bool `json:"allowWorkspaceOps,omitempty"`
	AllowContainerOps      *bool `json:"allowContainerOps,omitempty"`
	AllowNetwork           *bool `json:"allowNetwork,omitempty"`
	DangerousNeedsApproval *bool `json:"dangerousNeedsApproval,omitempty"`
}

// Config is the stored per-agent config JSON (agent_configs.config), the single
// config source for leaders and niuma (lead ruling Q9; agent.json keeps token only).
type Config struct {
	Role                string                   `json:"role,omitempty"`
	Runtime             string                   `json:"runtime,omitempty"`
	Model               string                   `json:"model,omitempty"`
	Provider            string                   `json:"provider,omitempty"`
	RoleTemplate        string                   `json:"roleTemplate,omitempty"`
	Prompt              string                   `json:"prompt,omitempty"`
	Skills              []string                 `json:"skills,omitempty"`
	CustomSkills        []CustomSkill            `json:"customSkills,omitempty"`
	Permissions         Permissions              `json:"permissions,omitempty"`
	DefaultProjectID    string                   `json:"defaultProjectId,omitempty"`
	Language            string                   `json:"language,omitempty"`
	InheritLeaderConfig *bool                    `json:"inheritLeaderConfig,omitempty"`
	LeaderID            string                   `json:"leaderId,omitempty"`
	Workspace           *shared.WorkspaceBinding `json:"workspace,omitempty"`
}

// Effective is the resolved config after inheritance
// (platform default → role template → leader → niuma, same-field highest wins).
type Effective struct {
	Role             string
	Runtime          string
	Model            string
	Provider         string
	RoleTemplate     string
	Prompt           string // personal / dynamic notes (already composed for prompt)
	Skills           []Skill
	CustomSkills     []CustomSkill
	Language         string
	DefaultProjectID string
	AllowCreateNiuma bool
	MaxNiuma         int
	RequireApproval  bool
	WorkspaceAccess  bool
	ContainerAccess  bool
	NetworkAccess    bool
	Workspace        *shared.WorkspaceBinding
}

// Decode parses raw config JSON (nil/empty → zero Config).
func Decode(raw json.RawMessage) (Config, *shared.Error) {
	cfg := Config{}
	if len(raw) == 0 || string(raw) == "null" {
		return cfg, nil
	}
	if !json.Valid(raw) {
		return cfg, shared.InternalErr("stored agent config is not valid JSON")
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, shared.BadArg("agent config must be a JSON object: " + err.Error())
	}
	normalizePermissionAliases(&cfg)
	return cfg, nil
}

// normalizePermissionAliases maps the UI permission keys to canonical fields.
func normalizePermissionAliases(cfg *Config) {
	p := &cfg.Permissions
	if p.AllowWorkspaceOps != nil && p.WorkspaceAccess == nil {
		p.WorkspaceAccess = p.AllowWorkspaceOps
	}
	if p.AllowContainerOps != nil && p.ContainerAccess == nil {
		p.ContainerAccess = p.AllowContainerOps
	}
	if p.AllowNetwork != nil && p.NetworkAccess == nil {
		p.NetworkAccess = p.AllowNetwork
	}
	if p.DangerousNeedsApproval != nil && p.RequireApproval == nil {
		p.RequireApproval = p.DangerousNeedsApproval
	}
}

// Encode serializes a config.
func Encode(cfg Config) json.RawMessage {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

// Validate checks a config patch (role template/skills/permissions/language).
func Validate(cfg Config) *shared.Error {
	if cfg.RoleTemplate != "" && !validRoleTemplate(cfg.RoleTemplate) {
		return shared.BadArg("roleTemplate must be general|dev|qa")
	}
	if cfg.Language != "" && cfg.Language != "zh" && cfg.Language != "en" {
		return shared.BadArg("language must be zh|en")
	}
	if cfg.Permissions.MaxNiuma != nil {
		if *cfg.Permissions.MaxNiuma < 1 || *cfg.Permissions.MaxNiuma > 20 {
			return shared.BadArg("permissions.maxNiuma must be 1..20")
		}
	}
	return nil
}

// validRoleTemplate reports whether the role template id is known.
func validRoleTemplate(t string) bool {
	switch t {
	case shared.RoleTemplateGeneral, shared.RoleTemplateDev, shared.RoleTemplateQA:
		return true
	}
	return false
}

// NormalizeRoleTemplate returns the default ("general") for empty input.
func NormalizeRoleTemplate(t string) string {
	if t == "" {
		return shared.RoleTemplateGeneral
	}
	return t
}

// DefaultLeaderConfig builds the default leader config from creation input.
func DefaultLeaderConfig(in shared.CreateAgentInput) Config {
	cfg := Config{
		Role:         shared.RoleLeader,
		Runtime:      in.Runtime,
		Model:        in.Model,
		Provider:     in.Provider,
		RoleTemplate: NormalizeRoleTemplate(in.RoleTemplate),
		Prompt:       strings.TrimSpace(in.Prompt),
		Skills:       append([]string{}, in.Skills...),
		CustomSkills: append([]CustomSkill{}, toDomainCustomSkills(in.CustomSkills)...),
		Permissions: Permissions{
			RequireApproval:  boolPtr(true),
			WorkspaceAccess:  boolPtr(true),
			ContainerAccess:  boolPtr(true),
			NetworkAccess:    boolPtr(true),
			AllowCreateNiuma: boolPtr(true),
			MaxNiuma:         intPtr(shared.DefaultMaxNiuma),
		},
		DefaultProjectID: in.DefaultProjectID,
		Language:         firstNonEmpty(in.Language, "zh"),
	}
	if in.MaxNiuma != nil {
		cfg.Permissions.MaxNiuma = in.MaxNiuma
	}
	if in.AllowCreateNiuma != nil {
		cfg.Permissions.AllowCreateNiuma = in.AllowCreateNiuma
	}
	if in.InheritLeaderConfig != nil {
		cfg.InheritLeaderConfig = in.InheritLeaderConfig
	}
	// Raw config JSON (if supplied) is the last, explicit override layer.
	if len(in.Config) > 0 {
		var over map[string]any
		if json.Unmarshal(in.Config, &over) == nil {
			merged, _ := MergeConfig(Encode(cfg), in.Config)
			if parsed, derr := Decode(merged); derr == nil {
				cfg = parsed
			}
		}
	}
	return cfg
}

// DefaultNiumaConfig builds a niuma config inheriting the leader config.
func DefaultNiumaConfig(leader Config, in shared.WorkerCreateInput) Config {
	inherit := true
	if in.Inherit != nil {
		inherit = *in.Inherit
	}
	cfg := Config{
		Role:                shared.RoleNiuma,
		Runtime:             firstNonEmpty(in.Runtime, leader.Runtime),
		Model:               firstNonEmpty(in.Model, leader.Model),
		Provider:            firstNonEmpty(in.Provider, leader.Provider),
		RoleTemplate:        NormalizeRoleTemplate(firstNonEmpty(in.RoleTemplate, in.Role, leader.RoleTemplate)),
		Prompt:              strings.TrimSpace(in.Prompt),
		Skills:              append([]string{}, in.Skills...),
		CustomSkills:        toDomainCustomSkills(in.CustomSkills),
		DefaultProjectID:    in.ProjectID,
		Language:            leader.Language,
		InheritLeaderConfig: &inherit,
	}
	if len(in.Config) > 0 {
		merged, _ := MergeConfig(Encode(cfg), in.Config)
		if parsed, derr := Decode(merged); derr == nil {
			cfg = parsed
		}
	}
	return cfg
}

// toDomainCustomSkills maps shared DTOs to the domain skill type.
func toDomainCustomSkills(in []shared.CustomSkill) []CustomSkill {
	out := make([]CustomSkill, 0, len(in))
	for _, cs := range in {
		out = append(out, CustomSkill{Name: cs.Name, Description: cs.Description})
	}
	return out
}

// EffectiveLeader resolves a leader config against platform defaults.
func EffectiveLeader(cfg Config) Effective {
	eff := platformDefaults(shared.RoleLeader)
	applyConfig(&eff, cfg, true)
	if eff.MaxNiuma <= 0 {
		eff.MaxNiuma = shared.DefaultMaxNiuma
	}
	return eff
}

// EffectiveNiuma resolves a niuma config against role template → leader → niuma.
func EffectiveNiuma(leader, niuma Config) Effective {
	eff := platformDefaults(shared.RoleNiuma)
	if niuma.InheritLeaderConfig == nil || *niuma.InheritLeaderConfig {
		// Leader layer applies non-skill fields only: skills never inherit.
		applyConfig(&eff, leader, false)
	}
	applyConfig(&eff, niuma, true)
	// A niuma never creates niuma (layers above already unioned skills/custom).
	eff.AllowCreateNiuma = false
	eff.MaxNiuma = 0
	return eff
}

func platformDefaults(role string) Effective {
	return Effective{
		Role:             role,
		RoleTemplate:     shared.RoleTemplateGeneral,
		Language:         "zh",
		AllowCreateNiuma: role == shared.RoleLeader,
		MaxNiuma:         shared.DefaultMaxNiuma,
		RequireApproval:  true,
		WorkspaceAccess:  true,
		ContainerAccess:  true,
		NetworkAccess:    true,
	}
}

// applyConfig overlays one config layer (same-field highest wins; skills union).
func applyConfig(eff *Effective, cfg Config, withSkills bool) {
	if cfg.Runtime != "" {
		eff.Runtime = cfg.Runtime
	}
	if cfg.Model != "" {
		eff.Model = cfg.Model
	}
	if cfg.Provider != "" {
		eff.Provider = cfg.Provider
	}
	if cfg.RoleTemplate != "" {
		eff.RoleTemplate = cfg.RoleTemplate
	}
	if cfg.Prompt != "" {
		eff.Prompt = cfg.Prompt
	}
	if cfg.Permissions.AllowCreateNiuma != nil && cfg.Role != shared.RoleNiuma {
		eff.AllowCreateNiuma = *cfg.Permissions.AllowCreateNiuma
	}
	if cfg.Permissions.MaxNiuma != nil {
		eff.MaxNiuma = *cfg.Permissions.MaxNiuma
	}
	if cfg.Permissions.RequireApproval != nil {
		eff.RequireApproval = *cfg.Permissions.RequireApproval
	} else if cfg.Permissions.DangerousNeedsApproval != nil {
		eff.RequireApproval = *cfg.Permissions.DangerousNeedsApproval
	}
	if cfg.Permissions.WorkspaceAccess != nil {
		eff.WorkspaceAccess = *cfg.Permissions.WorkspaceAccess
	} else if cfg.Permissions.AllowWorkspaceOps != nil {
		eff.WorkspaceAccess = *cfg.Permissions.AllowWorkspaceOps
	}
	if cfg.Permissions.ContainerAccess != nil {
		eff.ContainerAccess = *cfg.Permissions.ContainerAccess
	} else if cfg.Permissions.AllowContainerOps != nil {
		eff.ContainerAccess = *cfg.Permissions.AllowContainerOps
	}
	if cfg.Permissions.NetworkAccess != nil {
		eff.NetworkAccess = *cfg.Permissions.NetworkAccess
	} else if cfg.Permissions.AllowNetwork != nil {
		eff.NetworkAccess = *cfg.Permissions.AllowNetwork
	}
	if cfg.DefaultProjectID != "" {
		eff.DefaultProjectID = cfg.DefaultProjectID
	}
	if cfg.Language != "" {
		eff.Language = cfg.Language
	}
	if cfg.Workspace != nil {
		eff.Workspace = cfg.Workspace
	}
	if withSkills {
		eff.Skills = unionSkills(eff.Skills, resolveSkills(cfg.Skills))
	}
}

// unionSkills appends skills from src not yet present (stable order).
func unionSkills(dst, src []Skill) []Skill {
	seen := map[string]bool{}
	out := make([]Skill, 0, len(dst)+len(src))
	for _, s := range dst {
		seen[s.ID] = true
		out = append(out, s)
	}
	for _, s := range src {
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out
}

// resolveSkills turns selected ids into unresolved skill entries in selection
// order. Bodies/titles are hydrated from the shared repository by the app layer
// (skills v2); unknown/disabled/deleted ids are skipped during hydration.
func resolveSkills(ids []string) []Skill {
	seen := map[string]bool{}
	out := make([]Skill, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Skill{ID: id})
	}
	return out
}

// SkillContent returns the embedded title/content for a built-in skill.
func SkillContent(id string) (title, content string) {
	raw, err := skillsFS.ReadFile("skills/" + id + ".md")
	if err != nil {
		return id, ""
	}
	text := strings.TrimSpace(string(raw))
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "# ") {
		title = strings.TrimSpace(strings.TrimPrefix(lines[0], "# "))
		text = strings.TrimSpace(strings.Join(lines[1:], "\n"))
	}
	return firstNonEmpty(title, id), text
}

// PlatformIntro is the first prompt layer: fixed product explanation. It is
// owned by the product, never edited through config.
func PlatformIntro() string {
	return "Agent Groups 是一个自托管、单机的 AI 团队平台。boss 给目标和判断，leader 负责理解目标、拆解任务、协调团队，niuma 负责执行具体任务；平台用直聊、会议、验收房间和需求/任务组织协作。"
}

// RoleCommon is the second prompt layer: the common responsibilities and
// boundaries of a leader or niuma. Global overrides live in config.toml.
func RoleCommon(role string) string {
	if role == shared.RoleNiuma {
		return "你是 leader 的 niuma。只执行 leader 分配的任务；在团队房间接收指示，用 room_say 汇报结论与证据；不直接联系 boss；越界/危险操作先由 leader 发审批卡；不确定时明确说明。"
	}
	return "你是对 boss 负责的 leader。用平台工具管理房间/需求/任务/团队；向 boss 只递结论、选择与风险；一次只提一条 boss 待办；需求关闭只能通过验收；越界/危险操作先发审批卡。"
}

func hardRules() string {
	return "硬规则（安全边界）：assistant text 不会送达 boss/leader；对外可见回复只能用 room_say；本回合无需回复时必须调用 no_reply(reason)。"
}

// PromptOverrides are instance-wide edits for the leader/niuma common-role
// layer. Empty values fall back to the built-in text.
type PromptOverrides struct {
	RoleLeader string
	RoleNiuma  string
}

func (o PromptOverrides) roleCommon(role string) string {
	text := o.RoleLeader
	if role == shared.RoleNiuma {
		text = o.RoleNiuma
	}
	if text = strings.TrimSpace(text); text != "" {
		return text
	}
	return RoleCommon(role)
}

// SkillMode decides how resolved skills reach the runtime. Native runtimes
// discover materialized files themselves; prompt mode renders the legacy
// guidance block into the final instructions.
type SkillMode string

const (
	SkillModePrompt SkillMode = "prompt"
	SkillModeNative SkillMode = "native"
)

// FinalInstructions composes the 4-layer prompt plus fixed hard rules:
// platform intro ▸ role common ▸ personal prompt ▸ skills (prompt mode) ▸ hard
// rules. Native-skill runtimes pass SkillModeNative and receive no skills block.
func FinalInstructions(eff Effective) string {
	return FinalInstructionsWith(eff, PromptOverrides{}, SkillModePrompt)
}

// FinalInstructionsWith applies instance-wide role overrides and the runtime's
// skill injection mode.
func FinalInstructionsWith(eff Effective, overrides PromptOverrides, mode SkillMode) string {
	var b strings.Builder
	b.WriteString(PlatformIntro())
	b.WriteString("\n\n")
	b.WriteString(overrides.roleCommon(eff.Role))
	if strings.TrimSpace(eff.Prompt) != "" {
		b.WriteString("\n\n专属 prompt（" + eff.Role + " 配置）：")
		b.WriteString(strings.TrimSpace(eff.Prompt))
	}
	if mode != SkillModeNative && len(eff.Skills) > 0 {
		b.WriteString("\n\nSkills（建议性最佳实践，不是硬规则）：")
		for _, skill := range eff.Skills {
			b.WriteString("\n### " + skill.Title + "\n" + skill.Content)
		}
	}
	b.WriteString("\n\n")
	b.WriteString(hardRules())
	return b.String()
}

// SkillIDs returns the ids of resolved skills (for AgentSpec.Skills / env).
func (e Effective) SkillIDs() []string {
	ids := make([]string, 0, len(e.Skills))
	for _, s := range e.Skills {
		ids = append(ids, s.ID)
	}
	sort.Strings(ids)
	return ids
}

// firstNonEmpty returns the first non-blank string.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }
