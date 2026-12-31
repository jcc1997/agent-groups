package agents

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"agent-groups/internal/domain/shared"
)

//go:embed skills/*.md
var skillsFS embed.FS

// BuiltinSkillMeta is the single-source metadata for one embedded built-in
// skill. It is parsed from the YAML frontmatter at the top of skills/<id>.md;
// that same file drives BuiltinSkills, the role default lists, the sqlite seed,
// skill_get/skill_reset defaults and GET /api/v1/skills/manifest. There is no
// hard-coded fallback: missing/invalid frontmatter panics at init (tests fail).
type BuiltinSkillMeta struct {
	ID           string   `yaml:"id" json:"id"`
	Title        string   `yaml:"title" json:"title"`
	Description  string   `yaml:"description" json:"description"`
	DefaultRoles []string `yaml:"defaultRoles" json:"defaultRoles"`
	Order        int      `yaml:"order" json:"order"`
}

// BuiltinSkills lists the prompt-v10 built-in skill ids in the fixed UI order
// (CoS 5 → Leader 3 → Niuma 1), derived from the embedded frontmatter `order`.
var BuiltinSkills []string

// Role default skill selections for newly created agents (prompt-v10),
// derived from the embedded frontmatter `defaultRoles`. The persisted
// skills.defaultSelected flags are seeded from DefaultLeaderSkillIDs and remain
// the boss-tunable default for new Leaders.
var (
	DefaultCoSSkillIDs    []string
	DefaultLeaderSkillIDs []string
	DefaultNiumaSkillIDs  []string
)

var (
	builtinSkillMetas  []BuiltinSkillMeta
	builtinSkillBodies map[string]string
	builtinSkillIndex  map[string]BuiltinSkillMeta
)

func init() {
	metas, bodies, err := parseBuiltinSkillsFS(skillsFS)
	if err != nil {
		panic("agents: invalid embedded builtin skill metadata: " + err.Error())
	}
	builtinSkillMetas = metas
	builtinSkillBodies = bodies
	builtinSkillIndex = make(map[string]BuiltinSkillMeta, len(metas))
	for _, m := range metas {
		builtinSkillIndex[m.ID] = m
	}
	BuiltinSkills = builtinSkillIDsFrom(metas)
	DefaultCoSSkillIDs = roleDefaultSkillIDs(metas, shared.RoleCoS)
	DefaultLeaderSkillIDs = roleDefaultSkillIDs(metas, shared.RoleLeader)
	DefaultNiumaSkillIDs = roleDefaultSkillIDs(metas, shared.RoleNiuma)
}

// BuiltinSkillManifest returns the built-in skill metadata sorted by `order`.
func BuiltinSkillManifest() []BuiltinSkillMeta {
	out := make([]BuiltinSkillMeta, len(builtinSkillMetas))
	copy(out, builtinSkillMetas)
	return out
}

// BuiltinSkillMetaByID returns the metadata for one built-in skill id.
func BuiltinSkillMetaByID(id string) (BuiltinSkillMeta, bool) {
	m, ok := builtinSkillIndex[id]
	return m, ok
}

func builtinSkillIDsFrom(metas []BuiltinSkillMeta) []string {
	out := make([]string, 0, len(metas))
	for _, m := range metas {
		out = append(out, m.ID)
	}
	return out
}

func roleDefaultSkillIDs(metas []BuiltinSkillMeta, role string) []string {
	out := []string{}
	for _, m := range metas {
		for _, r := range m.DefaultRoles {
			if strings.TrimSpace(r) == role {
				out = append(out, m.ID)
				break
			}
		}
	}
	return out
}

// parseBuiltinSkillsFS parses skills/*.md frontmatter + bodies into metadata
// sorted by order. Duplicate ids/orders, unknown roles or missing fields are
// errors.
func parseBuiltinSkillsFS(fsys fs.FS) ([]BuiltinSkillMeta, map[string]string, error) {
	paths, err := fs.Glob(fsys, "skills/*.md")
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(paths)
	metas := make([]BuiltinSkillMeta, 0, len(paths))
	bodies := make(map[string]string, len(paths))
	seenID := make(map[string]string, len(paths))
	seenOrder := make(map[int]string, len(paths))
	for _, p := range paths {
		raw, rerr := fs.ReadFile(fsys, p)
		if rerr != nil {
			return nil, nil, rerr
		}
		meta, body, perr := parseBuiltinSkillDoc(string(raw))
		if perr != nil {
			return nil, nil, fmt.Errorf("%s: %w", p, perr)
		}
		wantID := strings.TrimSuffix(path.Base(p), ".md")
		if meta.ID != wantID {
			return nil, nil, fmt.Errorf("%s: frontmatter id %q does not match filename", p, meta.ID)
		}
		if prev, dup := seenID[meta.ID]; dup {
			return nil, nil, fmt.Errorf("%s: duplicate skill id %q (also %s)", p, meta.ID, prev)
		}
		if prev, dup := seenOrder[meta.Order]; dup {
			return nil, nil, fmt.Errorf("%s: duplicate order %d (also %s)", p, meta.Order, prev)
		}
		seenID[meta.ID] = p
		seenOrder[meta.Order] = p
		metas = append(metas, meta)
		bodies[meta.ID] = body
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].Order < metas[j].Order })
	return metas, bodies, nil
}

func parseBuiltinSkillDoc(raw string) (BuiltinSkillMeta, string, error) {
	front, body, ok := splitSkillFrontmatter(raw)
	if !ok {
		return BuiltinSkillMeta{}, "", fmt.Errorf("missing YAML frontmatter")
	}
	var meta BuiltinSkillMeta
	if err := yaml.Unmarshal([]byte(front), &meta); err != nil {
		return BuiltinSkillMeta{}, "", fmt.Errorf("invalid frontmatter: %w", err)
	}
	if err := validateBuiltinSkillMeta(meta); err != nil {
		return BuiltinSkillMeta{}, "", err
	}
	return meta, stripSkillH1(body), nil
}

func validateBuiltinSkillMeta(m BuiltinSkillMeta) error {
	if strings.TrimSpace(m.ID) == "" {
		return fmt.Errorf("frontmatter id is required")
	}
	if strings.TrimSpace(m.Title) == "" {
		return fmt.Errorf("frontmatter title is required for %s", m.ID)
	}
	if strings.TrimSpace(m.Description) == "" {
		return fmt.Errorf("frontmatter description is required for %s", m.ID)
	}
	if m.Order <= 0 {
		return fmt.Errorf("frontmatter order must be positive for %s", m.ID)
	}
	if len(m.DefaultRoles) == 0 {
		return fmt.Errorf("frontmatter defaultRoles is required for %s", m.ID)
	}
	for _, role := range m.DefaultRoles {
		switch strings.TrimSpace(role) {
		case shared.RoleCoS, shared.RoleLeader, shared.RoleNiuma:
		default:
			return fmt.Errorf("frontmatter defaultRoles has unknown role %q for %s", role, m.ID)
		}
	}
	return nil
}

// splitSkillFrontmatter splits a leading YAML `---` block from the markdown
// body; ok is false when the file has no frontmatter.
func splitSkillFrontmatter(raw string) (front, body string, ok bool) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", raw, false
	}
	rest := text[len("---\n"):]
	if strings.HasPrefix(rest, "---\n") {
		return "", rest[len("---\n"):], true
	}
	i := strings.Index(rest, "\n---\n")
	if i < 0 {
		return "", raw, false
	}
	return rest[:i], rest[i+len("\n---\n"):], true
}

// stripSkillH1 removes a leading markdown H1 (the human title) from a skill
// body; it was never part of the rendered SkillContent body.
func stripSkillH1(body string) string {
	text := strings.TrimSpace(body)
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "# ") {
		text = strings.TrimSpace(strings.Join(lines[1:], "\n"))
	}
	return text
}

// CopyDefaultSkillIDs returns a copy of a role default skill list so callers
// cannot mutate the shared definition.
func CopyDefaultSkillIDs(ids []string) []string {
	return append([]string{}, ids...)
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
	NetworkAccess    *bool `json:"networkAccess,omitempty"`

	// UI aliases (frontend uses these names; normalized into the canonical fields
	// above on decode and emitted alongside them on read).
	AllowWorkspaceOps      *bool `json:"allowWorkspaceOps,omitempty"`
	AllowNetwork           *bool `json:"allowNetwork,omitempty"`
	DangerousNeedsApproval *bool `json:"dangerousNeedsApproval,omitempty"`
}

// configFieldAliases maps the tool-facing parameter names (worker_spawn /
// worker_config / agent_create / agent_update schemas) to the stored Config
// JSON field names. Keeping the alias table here is the single place the two
// naming layers meet.
var configFieldAliases = map[string]string{
	"projectId": "defaultProjectId",
	"inherit":   "inheritLeaderConfig",
}

// patchableConfigFields is the closed set of Config JSON keys accepted in a
// config merge patch on write/input paths. role and leaderId are identity
// fields owned by the lifecycle and are never patchable.
var patchableConfigFields = []string{
	"defaultProjectId",
	"inheritLeaderConfig",
	"language",
	"model",
	"permissionMode",
	"permissions",
	"personaTemplateId",
	"prompt",
	"provider",
	"roleTemplate",
	"runtime",
	"skills",
}

var patchableConfigFieldSet = func() map[string]bool {
	set := make(map[string]bool, len(patchableConfigFields))
	for _, f := range patchableConfigFields {
		set[f] = true
	}
	return set
}()

// permissionPatchFields is the closed set of permission switches accepted in
// a config patch. The UI aliases (allowWorkspaceOps, allowNetwork,
// dangerousNeedsApproval) stay accepted and are normalized on decode.
var permissionPatchFields = []string{
	"allowCreateNiuma",
	"allowNetwork",
	"allowWorkspaceOps",
	"dangerousNeedsApproval",
	"maxNiuma",
	"networkAccess",
	"requireApproval",
	"workspaceAccess",
}

var permissionPatchFieldSet = func() map[string]bool {
	set := make(map[string]bool, len(permissionPatchFields))
	for _, f := range permissionPatchFields {
		set[f] = true
	}
	return set
}()

// permissionFieldAliases maps the UI permission aliases to the canonical
// switch names. Config patches are canonicalized on write so a legacy alias
// always takes effect even when the stored config already carries the
// canonical key.
var permissionFieldAliases = map[string]string{
	"allowWorkspaceOps":      "workspaceAccess",
	"allowNetwork":           "networkAccess",
	"dangerousNeedsApproval": "requireApproval",
}

// Config is the stored per-agent config JSON (agent_configs.config), the single
// config source for leaders and niuma (lead ruling Q9; agent.json keeps token only).
type Config struct {
	Role     string `json:"role,omitempty"`
	Runtime  string `json:"runtime,omitempty"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	// PermissionMode is the runtime tool-permission mode. Every role defaults
	// to danger-full-access at runtime start; an explicit workspace-write or
	// read-only config stays restricted.
	PermissionMode string `json:"permissionMode,omitempty"`
	RoleTemplate   string `json:"roleTemplate,omitempty"`
	Prompt         string `json:"prompt,omitempty"`
	// PersonaTemplateID records which persona template pre-filled Prompt (M9
	// provenance only, copy-on-create; never read back to sync template edits).
	PersonaTemplateID   string        `json:"personaTemplateId,omitempty"`
	Skills              []string      `json:"skills,omitempty"`
	CustomSkills        []CustomSkill `json:"customSkills,omitempty"`
	Permissions         Permissions   `json:"permissions,omitempty"`
	DefaultProjectID    string        `json:"defaultProjectId,omitempty"`
	Language            string        `json:"language,omitempty"`
	InheritLeaderConfig *bool         `json:"inheritLeaderConfig,omitempty"`
	LeaderID            string        `json:"leaderId,omitempty"`
}

// Effective is the resolved config after inheritance
// (platform default → role template → leader → niuma, same-field highest wins).
type Effective struct {
	Role              string
	Runtime           string
	Model             string
	Provider          string
	PermissionMode    string
	RoleTemplate      string
	Prompt            string // role persona (editable); fixed layers are added by compaction
	PersonaTemplateID string // provenance: persona template id or "none"
	PersonaSource     string // effective persona source: custom|template|default|none
	Skills            []Skill
	CustomSkills      []CustomSkill
	Language          string
	DefaultProjectID  string
	AllowCreateNiuma  bool
	MaxNiuma          int
	RequireApproval   bool
	WorkspaceAccess   bool
	NetworkAccess     bool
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
	// Legacy compatibility on read: older worker_config/agent_update calls
	// stored the tool-facing aliases projectId/inherit as unknown keys. Apply
	// them when the canonical field is absent so old persisted rows keep
	// working without rewriting the database.
	var legacy struct {
		ProjectID json.RawMessage `json:"projectId"`
		Inherit   json.RawMessage `json:"inherit"`
	}
	if json.Unmarshal(raw, &legacy) == nil {
		if cfg.DefaultProjectID == "" && len(legacy.ProjectID) > 0 {
			var v string
			if json.Unmarshal(legacy.ProjectID, &v) == nil {
				cfg.DefaultProjectID = v
			}
		}
		if cfg.InheritLeaderConfig == nil && len(legacy.Inherit) > 0 {
			var v bool
			if json.Unmarshal(legacy.Inherit, &v) == nil {
				cfg.InheritLeaderConfig = &v
			}
		}
	}
	normalizePermissionAliases(&cfg)
	return cfg, nil
}

// NormalizeConfigPatch validates a config merge-patch strictly (unknown fields
// and unknown permission switches return BAD_ARG), maps the tool-facing
// aliases projectId/inherit onto the stored Config field names, and returns the
// canonical patch JSON. Write/input paths use this; Decode stays tolerant of
// legacy persisted config JSON.
func NormalizeConfigPatch(patch json.RawMessage) (json.RawMessage, *shared.Error) {
	if len(patch) == 0 || strings.TrimSpace(string(patch)) == "null" {
		return json.RawMessage("{}"), nil
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal(patch, &in); err != nil {
		return nil, shared.BadArg("config patch must be a JSON object")
	}
	out := make(map[string]json.RawMessage, len(in))
	var unknown []string
	for k, v := range in {
		target := k
		if canonical, ok := configFieldAliases[k]; ok {
			if _, both := in[canonical]; both {
				return nil, shared.BadArg("config patch sets both " + k + " and " + canonical + "; use one")
			}
			target = canonical
		}
		if !patchableConfigFieldSet[target] {
			unknown = append(unknown, k)
			continue
		}
		if target == "permissions" {
			normalized, derr := normalizePermissionsPatch(v)
			if derr != nil {
				return nil, derr
			}
			out[target] = normalized
			continue
		}
		out[target] = v
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, shared.BadArg("unknown config field(s): " + strings.Join(unknown, ", ") +
			" (allowed: " + strings.Join(patchableConfigFields, ", ") + ")")
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, shared.InternalErr("encode agent config")
	}
	return raw, nil
}

// normalizePermissionsPatch validates a permissions object strictly (unknown
// keys BAD_ARG), canonicalizes the UI permission aliases and rejects setting
// both an alias and its canonical switch in one patch.
func normalizePermissionsPatch(raw json.RawMessage) (json.RawMessage, *shared.Error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return raw, nil
	}
	var perms map[string]json.RawMessage
	if err := json.Unmarshal(raw, &perms); err != nil {
		return nil, shared.BadArg("permissions must be a JSON object")
	}
	out := make(map[string]json.RawMessage, len(perms))
	var unknown []string
	for k, v := range perms {
		canonical := k
		if target, ok := permissionFieldAliases[k]; ok {
			if _, both := perms[target]; both {
				return nil, shared.BadArg("permissions sets both " + target + " and " + k + "; use " + target)
			}
			canonical = target
			// Keep the UI alias mirror alongside the canonical switch so the
			// stored config stays compatible with clients that read the alias
			// key directly; the canonical key is what effective resolution uses.
			out[k] = v
		}
		if !permissionPatchFieldSet[canonical] {
			unknown = append(unknown, k)
			continue
		}
		out[canonical] = v
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, shared.BadArg("unknown permissions field(s): " + strings.Join(unknown, ", ") +
			" (allowed: " + strings.Join(permissionPatchFields, ", ") + ")")
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, shared.InternalErr("encode permissions patch")
	}
	return encoded, nil
}

// migrateLegacyConfigAliases rewrites persisted legacy alias keys projectId /
// inherit to the canonical Config fields while preserving every other key
// (including unknown fields from older versions).
func migrateLegacyConfigAliases(obj map[string]json.RawMessage) {
	for alias, canonical := range configFieldAliases {
		raw, ok := obj[alias]
		if !ok {
			continue
		}
		if _, has := obj[canonical]; !has && len(raw) > 0 && strings.TrimSpace(string(raw)) != "null" {
			obj[canonical] = raw
		}
		delete(obj, alias)
	}
}

// normalizePermissionAliases maps the UI permission keys to canonical fields.
func normalizePermissionAliases(cfg *Config) {
	p := &cfg.Permissions
	if p.AllowWorkspaceOps != nil && p.WorkspaceAccess == nil {
		p.WorkspaceAccess = p.AllowWorkspaceOps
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
	switch cfg.PermissionMode {
	case "", "workspace-write", "danger-full-access", "read-only":
	default:
		return shared.BadArg("permissionMode must be workspace-write|danger-full-access|read-only")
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
func DefaultLeaderConfig(in shared.CreateAgentInput) (Config, *shared.Error) {
	cfg := Config{
		Role:              shared.RoleLeader,
		Runtime:           in.Runtime,
		Model:             in.Model,
		Provider:          in.Provider,
		RoleTemplate:      NormalizeRoleTemplate(in.RoleTemplate),
		Prompt:            strings.TrimSpace(in.Prompt),
		PersonaTemplateID: strings.TrimSpace(in.PersonaTemplateID),
		Skills:            append([]string{}, in.Skills...),
		CustomSkills:      append([]CustomSkill{}, toDomainCustomSkills(in.CustomSkills)...),
		Permissions: Permissions{
			RequireApproval:  boolPtr(true),
			WorkspaceAccess:  boolPtr(true),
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
	// Raw config JSON (if supplied) is the last, explicit override layer and
	// is validated strictly (unknown fields return BAD_ARG).
	if len(in.Config) > 0 {
		merged, derr := MergeConfig(Encode(cfg), in.Config)
		if derr != nil {
			return Config{}, derr
		}
		parsed, perr := Decode(merged)
		if perr != nil {
			return Config{}, perr
		}
		cfg = parsed
	}
	return cfg, nil
}

// DefaultNiumaConfig builds a niuma config inheriting the leader config.
func DefaultNiumaConfig(leader Config, in shared.WorkerCreateInput) (Config, *shared.Error) {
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
		merged, derr := MergeConfig(Encode(cfg), in.Config)
		if derr != nil {
			return Config{}, derr
		}
		parsed, perr := Decode(merged)
		if perr != nil {
			return Config{}, perr
		}
		cfg = parsed
	}
	return cfg, nil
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
		// The leader's persona Prompt never cascades to a niuma either: a niuma
		// with no prompt of its own keeps Prompt empty so the niuma role layer
		// default persona fallback is used instead of the leader's persona.
		leaderWithoutPrompt := leader
		leaderWithoutPrompt.Prompt = ""
		leaderWithoutPrompt.PersonaTemplateID = ""
		applyConfig(&eff, leaderWithoutPrompt, false)
	}
	applyConfig(&eff, niuma, true)
	// A niuma never creates niuma (layers above already unioned skills/custom).
	eff.AllowCreateNiuma = false
	eff.MaxNiuma = 0
	return eff
}

func platformDefaults(role string) Effective {
	// Runtime startup must default to danger-full-access for every role
	// (CoS, Leader, Niuma): agents need shell, git and tests without manual
	// per-agent configuration. An explicit workspace-write / read-only config
	// remains restricted.
	pm := "danger-full-access"
	return Effective{
		Role:             role,
		RoleTemplate:     shared.RoleTemplateGeneral,
		Language:         "zh",
		PermissionMode:   pm,
		AllowCreateNiuma: role == shared.RoleLeader,
		MaxNiuma:         shared.DefaultMaxNiuma,
		RequireApproval:  true,
		WorkspaceAccess:  true,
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
	if cfg.PermissionMode != "" {
		eff.PermissionMode = cfg.PermissionMode
	}
	if cfg.RoleTemplate != "" {
		eff.RoleTemplate = cfg.RoleTemplate
	}
	if cfg.Prompt != "" {
		eff.Prompt = cfg.Prompt
	}
	if cfg.PersonaTemplateID != "" {
		eff.PersonaTemplateID = cfg.PersonaTemplateID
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

// SkillContent returns the embedded title/content for a built-in skill, both
// derived from the same skills/<id>.md frontmatter + body.
func SkillContent(id string) (title, content string) {
	meta, ok := builtinSkillIndex[id]
	if !ok {
		return id, ""
	}
	return meta.Title, builtinSkillBodies[id]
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
