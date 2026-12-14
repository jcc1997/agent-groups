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
	ID      string `json:"id"`
	Title   string `json:"title"`
	Content string `json:"content,omitempty"`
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

// RoleTemplatePrompt renders the role template layer of the 6-layer prompt (§2).
func RoleTemplatePrompt(template string) string {
	switch template {
	case shared.RoleTemplateDev:
		return "角色模板：开发。你负责实现与自测：先设计后开发，小步提交，交付可运行的代码与证据；遇到越界/风险操作先发审批卡。"
	case shared.RoleTemplateQA:
		return "角色模板：质量验证。你负责验证需求验收口径、复现缺陷、给出证据与风险结论；不修改产品代码之外的越界操作。"
	default:
		return "角色模板：通用管理者。你负责理解目标、拆解任务、协调团队、跟踪风险；只向 boss 递结论、选择与风险，过程细节留在团队内。"
	}
}

// PlatformPrompt is the platform base layer (safe-by-default, not user editable).
func PlatformPrompt(role string) string {
	if role == shared.RoleNiuma {
		return "平台底稿（安全边界）：你是 leader 的 niuma。只执行 leader 分配的任务；对外可见输出必须用 room_say 发到团队房间；不直接联系 boss；越界/危险操作先由 leader 发审批卡；不确定时明确说明。"
	}
	return "平台底稿（安全边界）：你是对 boss 负责的 leader。用平台工具管理房间/需求/任务/团队；对外可见输出必须用 room_say 发到直聊/房间；一次只提一条 boss 待办；需求关闭只能通过验收；越界/危险操作先发审批卡。"
}

// RoleGuidance is the compact operational guidance injected per role.
func RoleGuidance(role string) string {
	if role == shared.RoleNiuma {
		return "团队工作方式：在团队房间接收 leader 的任务与指示；完成后用 room_say 汇报结论+证据；需要澄清时直接在团队房间提问；无需回复本回合时调用 no_reply。"
	}
	return "团队工作方式：用 worker_spawn/worker_list/worker_config/worker_stop 管理 niuma（受 max_niuma 限制）；用 task_create/task_assign 派任务；与 niuma 在团队房间（kind=work）沟通；验收通过后团队自动停止。"
}

// PromptOverrides are instance-wide edits for the platform/role prompt layers.
// Empty values fall back to the built-in text.
type PromptOverrides struct {
	PlatformLeader string
	PlatformNiuma  string
	RoleGeneral    string
	RoleDev        string
	RoleQA         string
}

func (o PromptOverrides) platform(role string) string {
	text := o.PlatformLeader
	if role == shared.RoleNiuma {
		text = o.PlatformNiuma
	}
	if text = strings.TrimSpace(text); text != "" {
		return text
	}
	return PlatformPrompt(role)
}

func (o PromptOverrides) roleTemplate(template string) string {
	text := ""
	switch template {
	case shared.RoleTemplateDev:
		text = o.RoleDev
	case shared.RoleTemplateQA:
		text = o.RoleQA
	default:
		text = o.RoleGeneral
	}
	if text = strings.TrimSpace(text); text != "" {
		return text
	}
	return RoleTemplatePrompt(template)
}

// FinalInstructions composes the 6-layer prompt (D1/D2 §8.1; lead ruling Q1):
// platform base ▸ role template ▸ personal prompt ▸ skills content ▸ delivery
// guidance ▸ hard reply rule. Skills are rendered as guidance text (native skill
// discovery deferred; documented as as-built).
func FinalInstructions(eff Effective) string {
	return FinalInstructionsWith(eff, PromptOverrides{})
}

// FinalInstructionsWith applies instance-wide platform/role overrides before
// composing the same six layers.
func FinalInstructionsWith(eff Effective, overrides PromptOverrides) string {
	var b strings.Builder
	b.WriteString(overrides.platform(eff.Role))
	b.WriteString("\n\n")
	b.WriteString(overrides.roleTemplate(eff.RoleTemplate))
	if strings.TrimSpace(eff.Prompt) != "" {
		b.WriteString("\n\n个人说明（" + eff.Role + " 配置）：")
		b.WriteString(strings.TrimSpace(eff.Prompt))
	}
	if len(eff.Skills) > 0 {
		b.WriteString("\n\nSkills（建议性最佳实践）：")
		for _, s := range eff.Skills {
			b.WriteString("\n### " + s.Title + "\n" + s.Content)
		}
	}
	b.WriteString("\n\n")
	b.WriteString(RoleGuidance(eff.Role))
	b.WriteString("\n\n硬规则（D2 §8.1）：assistant text 不会送达 boss/leader；对外可见回复只能用 room_say；本回合无需回复时必须调用 no_reply(reason)。")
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
