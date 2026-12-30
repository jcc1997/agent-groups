package app

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
)

// skillSlugRe is the repository entry id format (contract §4).
var skillSlugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// SkillWriteInput is the boss HTTP / leader+cos MCP write shape.
type SkillWriteInput struct {
	Slug            string `json:"slug"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Body            string `json:"body"`
	DefaultSelected *bool  `json:"defaultSelected"`
	Enabled         *bool  `json:"enabled"`
}

// SkillPatchInput is the partial update shape (nil = unchanged).
type SkillPatchInput struct {
	// Slug allows renaming the skill id (PK) from settings; empty/omitted = keep.
	Slug            *string `json:"slug"`
	Name            *string `json:"name"`
	Description     *string `json:"description"`
	Body            *string `json:"body"`
	DefaultSelected *bool   `json:"defaultSelected"`
	Enabled         *bool   `json:"enabled"`
}

func registerSkillTools() {
	registerTool("skill_list", "列出共享技能仓库（leader/cos 可用；可含禁用项；niuma 不可用）。", `{
		"type":"object","properties":{
			"q":{"type":"string"},
			"includeDisabled":{"type":"boolean"}
		},"additionalProperties":false}`, toolSkillList)
	registerTool("skill_get", "读取共享技能仓库中一个条目的完整内容（leader/cos 可用；编辑前先读 body；platform 行额外返回 defaultName/defaultDescription/defaultBody 与 overridden；niuma 不可用）。", `{
		"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`, toolSkillGet)
	registerTool("skill_create", "在共享技能仓库创建一个技能（leader/cos 自建；defaultSelected 仅管理面可设；niuma 不可用）。", `{
		"type":"object","properties":{
			"slug":{"type":"string"},
			"name":{"type":"string"},
			"description":{"type":"string"},
			"body":{"type":"string"},
			"defaultSelected":{"type":"boolean"},
			"enabled":{"type":"boolean"}
		},"required":["slug","name","body"],"additionalProperties":false}`, toolSkillCreate)
	registerTool("skill_update", "更新一个技能（leader/cos 可用：leader 可改任何 leader 创建的技能；cos 可改任何技能，包括内置 platform skill 的 name/description/body（可编辑初始模板，改后标覆盖，id 与 enabled/defaultSelected 仍归管理面）；defaultSelected 仅管理面可设；niuma 不可用）。", `{
		"type":"object","properties":{
			"id":{"type":"string"},
			"slug":{"type":"string","description":"可选：重命名技能 id（slug）；权限同 skill_update：leader 可改任何 leader 创建的技能，cos 可改除 platform 外任何技能（platform skill 的 id 仅管理面可改）"},
			"name":{"type":"string"},
			"description":{"type":"string"},
			"body":{"type":"string"},
			"defaultSelected":{"type":"boolean"},
			"enabled":{"type":"boolean"}
		},"required":["id"],"additionalProperties":false}`, toolSkillUpdate)
	registerTool("skill_delete", "删除一个技能（leader/cos 可用：leader 可删任何 leader 创建的技能；cos 可删 platform（平台固定）外的任何技能；引用方解析时跳过；niuma 不可用）。", `{
		"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`, toolSkillDelete)
	registerTool("skill_reset", "把一个内置 platform skill 恢复为二进制内嵌的默认 name/description/body（仅 cos 可用；清除覆盖标记并写 skill.reset 审计；非 platform 行拒绝）。", `{
		"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`, toolSkillReset)
	registerTool("platform_skills_resync", "把线上 platform skills 同步到二进制内嵌的仓库版本（只更新未被覆盖的漂移项，走既有 skill.publish 自动发布；被用户覆盖过的内置 skill 会跳过并在 skippedOverridden/warnings 里报告；仅 cos 可调用）。dryRun 只报告不写。", `{
		"type":"object","properties":{
			"dryRun":{"type":"boolean","description":"只报告漂移，不写库、不发审计"}
		},"additionalProperties":false}`, toolPlatformSkillsResync)
}

// skillKindPlatform marks platform seeded repository entries (initial
// templates). CoS may edit their name/description/body (marked overridden);
// delete, rename and enabled/defaultSelected stay with management.
const skillKindPlatform = "platform"

// skillUpdateAllowed implements the M9+ permission matrix for skill_update:
//   - boss (HTTP) overrides everything;
//   - cos may update every entry, including platform initial templates (the
//     platform content/management field guard lives in
//     ensurePlatformEditFieldsAllowed);
//   - leader may manage any entry created by a leader (including other
//     leaders' entries), never platform-, cos- or boss-created rows;
//   - anyone else (e.g. niuma) is denied.
func skillUpdateAllowed(actorKind string, current shared.Skill) bool {
	switch actorKind {
	case shared.RoleBoss:
		return true
	case shared.RoleCoS:
		return true
	case shared.RoleLeader:
		return current.CreatedByKind == shared.RoleLeader
	default:
		return false
	}
}

// skillDeleteAllowed keeps platform template rows undeletable by CoS; boss
// still overrides everything.
func skillDeleteAllowed(actorKind string, current shared.Skill) bool {
	switch actorKind {
	case shared.RoleBoss:
		return true
	case shared.RoleCoS:
		return current.CreatedByKind != skillKindPlatform
	case shared.RoleLeader:
		return current.CreatedByKind == shared.RoleLeader
	default:
		return false
	}
}

// ensurePlatformEditFieldsAllowed limits a CoS edit of a platform skill to
// name/description/body: id (slug), enabled and defaultSelected remain
// management-plane fields for platform rows.
func ensurePlatformEditFieldsAllowed(actorKind string, current shared.Skill, in SkillPatchInput) *shared.Error {
	if actorKind == shared.RoleBoss || current.CreatedByKind != skillKindPlatform {
		return nil
	}
	if in.Slug != nil && strings.TrimSpace(*in.Slug) != current.ID {
		return shared.ForbiddenTool("platform skill id cannot be changed by cos (management only)")
	}
	if in.Enabled != nil && *in.Enabled != current.Enabled {
		return shared.ForbiddenTool("enabled of a platform skill can only be changed by management")
	}
	if in.DefaultSelected != nil && *in.DefaultSelected != current.DefaultSelected {
		return shared.ForbiddenTool("defaultSelected of a platform skill can only be changed by management")
	}
	return nil
}

// skillMutationDeniedMessage renders an actionable TOOL_FORBIDDEN reason for
// the current actor role.
func skillMutationDeniedMessage(actorKind string) string {
	switch actorKind {
	case shared.RoleLeader:
		return "leader can only update/delete skills created by a leader (not platform, cos or management-created skills)"
	case shared.RoleCoS:
		return "cos can edit platform skill content but cannot delete platform-fixed skills"
	default:
		return "skill repository tools are available to leader and cos only (niuma is forbidden)"
	}
}

// ensureBossOnlyDefaultSelected rejects defaultSelected=true from non-boss
// actors: the global default selection is a boss policy knob, not an agent one.
// Explicit false stays allowed (an owner may clear the flag on its own skill).
func ensureBossOnlyDefaultSelected(actorKind string, value *bool) *shared.Error {
	if actorKind != shared.RoleBoss && value != nil && *value {
		return shared.ForbiddenTool("defaultSelected can only be set by management")
	}
	return nil
}

// ----- repository service (boss HTTP bypasses ownership) -----

// ListSkillsRepo lists the shared repository.
func (a *App) ListSkillsRepo(ctx context.Context, q string, includeDisabled bool) ([]shared.Skill, error) {
	skills, err := a.store.ListSkills(ctx, q, includeDisabled)
	if err != nil {
		return nil, internal(err)
	}
	return skills, nil
}

// GetSkillRepo returns one repository entry.
func (a *App) GetSkillRepo(ctx context.Context, id string) (shared.Skill, error) {
	skill, found, err := a.store.GetSkill(ctx, id)
	if err != nil {
		return shared.Skill{}, internal(err)
	}
	if !found {
		return shared.Skill{}, mapNotFound("skill not found")
	}
	return skill, nil
}

// CreateRepoSkill creates one repository entry with an audit row.
func (a *App) CreateRepoSkill(ctx context.Context, actorID, actorKind string, in SkillWriteInput) (shared.Skill, error) {
	if err := ensureBossOnlyDefaultSelected(actorKind, in.DefaultSelected); err != nil {
		return shared.Skill{}, err
	}
	slug := strings.TrimSpace(in.Slug)
	if !skillSlugRe.MatchString(slug) {
		return shared.Skill{}, shared.BadArg("slug must match ^[a-z0-9]+(-[a-z0-9]+)*$")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return shared.Skill{}, shared.BadArg("name is required")
	}
	if strings.TrimSpace(in.Body) == "" {
		return shared.Skill{}, shared.BadArg("body is required")
	}
	if _, found, err := a.store.GetSkill(ctx, slug); err != nil {
		return shared.Skill{}, internal(err)
	} else if found {
		return shared.Skill{}, shared.Conflict("skill slug already exists: " + slug)
	}
	defaultSelected, enabled := false, true
	if in.DefaultSelected != nil {
		defaultSelected = *in.DefaultSelected
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := nowString()
	skill := shared.Skill{
		ID: slug, Name: name, Description: in.Description, Body: in.Body,
		CreatedBy: actorID, CreatedByKind: actorKind,
		DefaultSelected: defaultSelected, Enabled: enabled,
		CreatedAt: now, UpdatedAt: now,
	}
	detail, _ := json.Marshal(map[string]any{"name": name, "enabled": enabled, "defaultSelected": defaultSelected})
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.CreateSkill(ctx, skill); err != nil {
			if sqlite.IsUniqueViolation(err) {
				return shared.Conflict("skill slug already exists: " + slug)
			}
			return err
		}
		return q.InsertAudit(ctx, actorID, "skill.create", slug, string(detail), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Skill{}, e
		}
		return shared.Skill{}, internal(err)
	}
	return skill, nil
}

// UpdateRepoSkill applies a partial update with the M9 role permission matrix
// (see skillUpdateAllowed). When Slug changes it renames the PK, rewrites
// every agent config reference and writes both skill.update and skill.rename
// audit rows in one transaction. Only boss may set defaultSelected=true, and
// on platform rows only boss may change id/enabled/defaultSelected. Editing a
// platform row's content marks it overridden (resync then skips it).
// After a platform-created skill update commits with an effective change, the
// new content is published to existing selected agents (see skill_publish.go;
// audited as skill.publish); publish failures never fail the save.
func (a *App) UpdateRepoSkill(ctx context.Context, actorID, actorKind, id string, in SkillPatchInput) (shared.Skill, error) {
	current, found, err := a.store.GetSkill(ctx, id)
	if err != nil {
		return shared.Skill{}, internal(err)
	}
	if !found {
		return shared.Skill{}, mapNotFound("skill not found")
	}
	if !skillUpdateAllowed(actorKind, current) {
		return shared.Skill{}, shared.ForbiddenTool(skillMutationDeniedMessage(actorKind))
	}
	if err := ensurePlatformEditFieldsAllowed(actorKind, current, in); err != nil {
		return shared.Skill{}, err
	}
	if err := ensureBossOnlyDefaultSelected(actorKind, in.DefaultSelected); err != nil {
		return shared.Skill{}, err
	}
	name, description, body := current.Name, current.Description, current.Body
	defaultSelected, enabled := current.DefaultSelected, current.Enabled
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		description = *in.Description
	}
	if in.Body != nil {
		body = *in.Body
	}
	if in.DefaultSelected != nil {
		defaultSelected = *in.DefaultSelected
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if name == "" {
		return shared.Skill{}, shared.BadArg("name is required")
	}
	if strings.TrimSpace(body) == "" {
		return shared.Skill{}, shared.BadArg("body is required")
	}
	overridden := current.PlatformOverridden
	if current.CreatedByKind == skillKindPlatform {
		if name != current.Name || description != current.Description || body != current.Body {
			overridden = true
		}
	} else {
		overridden = false
	}
	newID := id
	renaming := false
	if in.Slug != nil {
		slug := strings.TrimSpace(*in.Slug)
		if slug == "" {
			return shared.Skill{}, shared.BadArg("slug must not be empty")
		}
		if !skillSlugRe.MatchString(slug) {
			return shared.Skill{}, shared.BadArg("slug must match ^[a-z0-9]+(-[a-z0-9]+)*$")
		}
		if slug != id {
			if _, exists, gerr := a.store.GetSkill(ctx, slug); gerr != nil {
				return shared.Skill{}, internal(gerr)
			} else if exists {
				return shared.Skill{}, shared.Conflict("skill slug already exists: " + slug)
			}
			newID = slug
			renaming = true
		}
	}
	now := nowString()
	updateDetail, _ := json.Marshal(map[string]any{
		"name": name, "enabled": enabled, "defaultSelected": defaultSelected,
		"oldId": id, "newId": newID,
		"changedBy": actorID, "actorKind": actorKind, "overridden": overridden,
	})
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if renaming {
			if err := q.RenameSkill(ctx, id, newID, now); err != nil {
				return err
			}
			// Rewrite every agent_configs JSON skills entry oldID -> newID.
			agentsList, lerr := q.ListAgents(ctx)
			if lerr != nil {
				return lerr
			}
			affected := 0
			for _, agent := range agentsList {
				before, cerr := q.GetAgentConfig(ctx, agent.ID)
				if cerr != nil {
					return cerr
				}
				after, changed, rerr := rewriteSkillRefs(before, id, newID)
				if rerr != nil {
					a.log.Warn("rewrite skill ref skipped invalid agent config", "agentId", agent.ID, "error", rerr)
					continue
				}
				if !changed {
					continue
				}
				if err := q.PutAgentConfig(ctx, agent.ID, string(after), "system", string(before), string(after), now); err != nil {
					return err
				}
				affected++
			}
			renameDetail, _ := json.Marshal(map[string]any{
				"oldId": id, "newId": newID, "affectedAgents": affected,
			})
			if err := q.InsertAudit(ctx, actorID, "skill.rename", newID, string(renameDetail), now); err != nil {
				return err
			}
		}
		if err := q.UpdateSkill(ctx, newID, name, description, body, defaultSelected, enabled, overridden, now); err != nil {
			return err
		}
		return q.InsertAudit(ctx, actorID, "skill.update", newID, string(updateDetail), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Skill{}, e
		}
		if sqlite.IsUniqueViolation(err) {
			return shared.Skill{}, shared.Conflict("skill slug already exists: " + newID)
		}
		return shared.Skill{}, internal(err)
	}
	updated, gerr := a.GetSkillRepo(ctx, newID)
	if gerr != nil {
		return shared.Skill{}, gerr
	}
	// Skills v2 platform publish: after a platform-fixed skill update commits,
	// list existing selected agents for next-turn delivery refresh. No
	// Stop/Start/reload runs; the save stays successful even if an audit fails
	// (captured in the skill.publish audit row and logs).
	a.publishPlatformSkillUpdate(ctx, actorID, current, updated)
	return updated, nil
}

// rewriteSkillRefs replaces one id inside an agent config's skills array while
// preserving every other JSON field (unknown/legacy keys included).
func rewriteSkillRefs(configJSON []byte, oldID, newID string) ([]byte, bool, error) {
	if len(configJSON) == 0 {
		return configJSON, false, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(configJSON, &obj); err != nil {
		return configJSON, false, err
	}
	rawSkills, ok := obj["skills"]
	if !ok {
		return configJSON, false, nil
	}
	var ids []string
	if err := json.Unmarshal(rawSkills, &ids); err != nil {
		return configJSON, false, err
	}
	changed := false
	for i, id := range ids {
		if id == oldID {
			ids[i] = newID
			changed = true
		}
	}
	if !changed {
		return configJSON, false, nil
	}
	replacement, err := json.Marshal(ids)
	if err != nil {
		return configJSON, false, err
	}
	obj["skills"] = replacement
	out, err := json.Marshal(obj)
	if err != nil {
		return configJSON, false, err
	}
	return out, true, nil
}

// DeleteRepoSkill removes one entry (agents keep stale ids and skip them).
// Permission follows the same M9 matrix as UpdateRepoSkill; boss overrides all.
func (a *App) DeleteRepoSkill(ctx context.Context, actorID, actorKind, id string) error {
	current, found, err := a.store.GetSkill(ctx, id)
	if err != nil {
		return internal(err)
	}
	if !found {
		return mapNotFound("skill not found")
	}
	if !skillDeleteAllowed(actorKind, current) {
		return shared.ForbiddenTool(skillMutationDeniedMessage(actorKind))
	}
	now := nowString()
	detail, _ := json.Marshal(map[string]any{"name": current.Name})
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.DeleteSkill(ctx, id); err != nil {
			return err
		}
		return q.InsertAudit(ctx, actorID, "skill.delete", id, string(detail), now)
	})
	if err != nil {
		return internal(err)
	}
	return nil
}

// ResetPlatformSkill restores one builtin platform skill to the embedded
// canonical name/description/body, clears the override marker, writes a
// skill.reset audit row and publishes the restored content to selected agents
// for next-turn refresh. Only platform rows have an embedded default.
func (a *App) ResetPlatformSkill(ctx context.Context, actorID, actorKind, id string) (shared.Skill, error) {
	if actorKind != shared.RoleBoss && actorKind != shared.RoleCoS {
		return shared.Skill{}, shared.ForbiddenTool("skill_reset is only available to the cos")
	}
	current, found, err := a.store.GetSkill(ctx, id)
	if err != nil {
		return shared.Skill{}, internal(err)
	}
	if !found {
		return shared.Skill{}, mapNotFound("skill not found")
	}
	if current.CreatedByKind != skillKindPlatform {
		return shared.Skill{}, shared.BadArg("skill_reset only applies to platform skills")
	}
	name, description, body, ok := sqlite.PlatformSkillDefaults(id)
	if !ok {
		return shared.Skill{}, shared.BadArg("platform skill has no embedded default: " + id)
	}
	now := nowString()
	detail, _ := json.Marshal(map[string]any{
		"changedBy": actorID, "actorKind": actorKind, "overridden": false,
		"wasOverridden": current.PlatformOverridden,
		"oldName":       current.Name, "name": name,
		"bodySha256Before": bodySHA256(current.Body), "bodySha256After": bodySHA256(body),
	})
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.UpdateSkill(ctx, id, name, description, body,
			current.DefaultSelected, current.Enabled, false, now); err != nil {
			return err
		}
		return q.InsertAudit(ctx, actorID, "skill.reset", id, string(detail), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Skill{}, e
		}
		return shared.Skill{}, internal(err)
	}
	updated, gerr := a.GetSkillRepo(ctx, id)
	if gerr != nil {
		return shared.Skill{}, gerr
	}
	a.publishPlatformSkillUpdate(ctx, actorID, current, updated)
	return updated, nil
}

// ----- selection / hydration / next-turn refresh -----

// nonBlankSkillIDs trims ids and drops blank entries. An empty result means
// the caller omitted the selection (explicit [] / whitespace counts as omitted
// for CoS and Niuma, so they fall back to their role defaults).
func nonBlankSkillIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// enabledDefaultSkillIDs returns the role default ids that still exist and are
// enabled in the repository, preserving the role-default order. Missing or
// disabled defaults are skipped; all disabled/missing yields an empty slice
// (same tolerance as Leader default selection).
func (a *App) enabledDefaultSkillIDs(ctx context.Context, ids []string) ([]string, *shared.Error) {
	out := make([]string, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := a.store.SkillsByIDs(ctx, ids)
	if err != nil {
		return nil, internal(err)
	}
	byID := map[string]shared.Skill{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, id := range ids {
		if row, ok := byID[id]; ok && row.Enabled {
			out = append(out, id)
		}
	}
	return out, nil
}

// validateSkillSelection verifies requested ids exist and are enabled.
func (a *App) validateSkillSelection(ctx context.Context, ids []string) ([]string, *shared.Error) {
	seen := map[string]bool{}
	normalized := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		normalized = append(normalized, id)
	}
	if len(normalized) == 0 {
		return nil, nil
	}
	rows, err := a.store.SkillsByIDs(ctx, normalized)
	if err != nil {
		return nil, internal(err)
	}
	byID := map[string]shared.Skill{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, id := range normalized {
		row, ok := byID[id]
		if !ok {
			return nil, shared.BadArg("unknown skill id " + id)
		}
		if !row.Enabled {
			return nil, shared.BadArg("skill is disabled: " + id)
		}
	}
	return normalized, nil
}

// defaultSkillSelection returns the enabled repo entries marked defaultSelected.
func (a *App) defaultSkillSelection(ctx context.Context) ([]string, error) {
	rows, err := a.store.ListSkills(ctx, "", false)
	if err != nil {
		return nil, internal(err)
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.DefaultSelected {
			out = append(out, row.ID)
		}
	}
	return out, nil
}

// hydrateEffectiveSkills fills titles/bodies from the shared repo, skipping
// ids that were deleted/disabled after selection (skills v2).
func (a *App) hydrateEffectiveSkills(ctx context.Context, eff *agents.Effective) *shared.Error {
	ids := eff.SkillIDs()
	if len(ids) == 0 {
		eff.Skills = nil
		return nil
	}
	rows, err := a.store.SkillsByIDs(ctx, ids)
	if err != nil {
		return internal(err)
	}
	byID := map[string]shared.Skill{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	hydrated := make([]agents.Skill, 0, len(ids))
	for _, id := range ids {
		row, ok := byID[id]
		if !ok || !row.Enabled {
			continue
		}
		hydrated = append(hydrated, agents.Skill{ID: row.ID, Title: row.Name, Description: row.Description, Content: row.Body})
	}
	eff.Skills = hydrated
	return nil
}

// ----- MCP tool handlers -----

// loadSkillActor resolves the MCP skill-tool actor: leader or cos may
// manage the shared repository; niuma is forbidden. tools/list itself is never
// role-filtered — authorization happens here at call time.
func loadSkillActor(ctx context.Context, a *App, actorID string) (shared.Agent, error) {
	actor, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	switch actor.Role {
	case shared.RoleLeader, shared.RoleCoS:
		return actor, nil
	default:
		return shared.Agent{}, shared.ForbiddenTool("skill repository tools are available to leader and cos only (niuma is forbidden)")
	}
}

func compactSkill(skill shared.Skill, includeBody bool) map[string]any {
	out := map[string]any{
		"id": skill.ID, "name": skill.Name, "description": skill.Description,
		"createdBy": skill.CreatedBy, "createdByKind": skill.CreatedByKind,
		"defaultSelected": skill.DefaultSelected, "enabled": skill.Enabled,
		"overridden": skill.PlatformOverridden,
		"createdAt":  skill.CreatedAt, "updatedAt": skill.UpdatedAt,
	}
	if skill.CreatedByKind == skillKindPlatform {
		if dn, dd, db, ok := sqlite.PlatformSkillDefaults(skill.ID); ok {
			out["defaultName"] = dn
			out["defaultDescription"] = dd
			out["defaultBody"] = db
		}
	}
	if includeBody {
		out["body"] = skill.Body
	}
	return out
}

// compactSkillList keeps skill_list under the 1KB MCP inline cap: ids/names and
// flags only (descriptions/bodies are available from create/update responses and
// the boss HTTP API).
func compactSkillList(skill shared.Skill) map[string]any {
	return map[string]any{
		"id": skill.ID, "name": skill.Name,
		"enabled": skill.Enabled, "defaultSelected": skill.DefaultSelected,
		"overridden": skill.PlatformOverridden,
	}
}

func toolSkillList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Q               string `json:"q"`
		IncludeDisabled bool   `json:"includeDisabled"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadSkillActor(ctx, a, agentID); err != nil {
		return nil, err
	}
	skills, err := a.ListSkillsRepo(ctx, args.Q, args.IncludeDisabled)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(skills))
	for _, skill := range skills {
		items = append(items, compactSkillList(skill))
	}
	return map[string]any{"skills": items}, nil
}

func toolSkillGet(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ID string `json:"id"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadSkillActor(ctx, a, agentID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.ID) == "" {
		return nil, shared.BadArg("id is required")
	}
	skill, err := a.GetSkillRepo(ctx, args.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"skill": compactSkill(skill, true)}, nil
}

func toolSkillCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var in SkillWriteInput
	if derr := decodeArgs(raw, &in); derr != nil {
		return nil, derr
	}
	actor, err := loadSkillActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	skill, cerr := a.CreateRepoSkill(ctx, actor.ID, actor.Role, in)
	if cerr != nil {
		return nil, cerr
	}
	return map[string]any{"skill": compactSkill(skill, true)}, nil
}

func toolSkillUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		SkillPatchInput
		ID string `json:"id"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := loadSkillActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.ID) == "" {
		return nil, shared.BadArg("id is required")
	}
	skill, cerr := a.UpdateRepoSkill(ctx, actor.ID, actor.Role, args.ID, args.SkillPatchInput)
	if cerr != nil {
		return nil, cerr
	}
	return map[string]any{"skill": compactSkill(skill, true)}, nil
}

func toolSkillDelete(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ID string `json:"id"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := loadSkillActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.ID) == "" {
		return nil, shared.BadArg("id is required")
	}
	if derr := a.DeleteRepoSkill(ctx, actor.ID, actor.Role, args.ID); derr != nil {
		return nil, derr
	}
	return map[string]any{"ok": true}, nil
}

func toolSkillReset(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ID string `json:"id"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := loadSkillActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if actor.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("skill_reset is only available to the cos")
	}
	if strings.TrimSpace(args.ID) == "" {
		return nil, shared.BadArg("id is required")
	}
	skill, rerr := a.ResetPlatformSkill(ctx, actor.ID, actor.Role, args.ID)
	if rerr != nil {
		return nil, rerr
	}
	return map[string]any{"skill": compactSkill(skill, true)}, nil
}
