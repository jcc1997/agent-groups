package app

import (
	"context"
	"sort"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// Skills v2 platform publish: when a platform-fixed skill (created_by_kind =
// platform) is updated by the boss, the new effective content is pushed to
// every existing non-archived agent whose raw config selects that skill id —
// across all roles (leader/secretary/niuma) — without editing any agent
// config. This file holds the selection scan, audit shape and hot-reload
// orchestration; UpdateRepoSkill calls publishPlatformSkillUpdate only after
// its transaction committed and only for platform rows.
//
// Boundaries (documented in docs/collaboration.md §4):
//   - HARD SAFETY RULE: only an `idle` selected agent is hot reloaded
//     immediately (Stop→Start, session kept). `running`, `starting` and
//     `stalled` agents may have a turn in flight or resuming; publish never
//     stops/starts them and never interrupts active work — they are recorded
//     as deferred and pick the content up on their next explicit Start/
//     restart. So are `stopped`, `error` and `created` (never auto-started).
//     Deferred agents are not retried automatically when they later become
//     idle; there is no background scheduling.
//   - defaultSelected changes never touch existing agents (initialization-only
//     for new agents);
//   - a brand-new platform skill is not retroactively added to existing agents
//     (CreateRepoSkill never publishes; only explicit selection or new-agent
//     defaults pick it up);
//   - while a skill is disabled it is not hydrated into any agent, so edits
//     made during that window are stored only and take effect on re-enable;
//   - non-platform skills (leader/secretary/boss-created) keep their existing
//     behavior: no automatic publish/hot reload;
//   - a failed per-agent hot reload never fails the already-committed skill
//     update: it is recorded as failed/warning in the skill.publish audit row
//     and logged, and the next explicit Start renders the new content.

// skillPublishFailure records one selected idle agent whose hot reload failed.
type skillPublishFailure struct {
	AgentID string `json:"agentId"`
	Warning string `json:"warning"`
}

// skillPublishAudit is the detail JSON of the skill.publish audit row. Target
// and actor are newSkill.ID and the update actor. The lists are sorted by
// agent id (no duplicates): EligibleAgents are non-archived selected agents
// (idle, busy or non-live); HotReloaded are the idle ones reloaded via
// Stop→Start (session kept); Deferred are selected non-archived agents left
// untouched because they were not idle — running/starting/stalled (never
// interrupted or stopped) and stopped/error/created (never auto-started) —
// and will pick up the content on their next explicit Start/restart;
// SkippedArchived are selected archived agents that were left untouched;
// Failed carries the per-agent reload warnings for idle agents whose reload
// failed (next explicit Start uses the saved content). Warnings may
// additionally hold selection-scan problems.
type skillPublishAudit struct {
	SkillID         string                `json:"skillId"`
	OldID           string                `json:"oldId,omitempty"`
	Changed         []string              `json:"changed,omitempty"`
	EligibleAgents  []string              `json:"eligibleAgents"`
	HotReloaded     []string              `json:"hotReloaded"`
	Deferred        []string              `json:"deferred"`
	SkippedArchived []string              `json:"skippedArchived,omitempty"`
	Failed          []skillPublishFailure `json:"failed,omitempty"`
	Warnings        []string              `json:"warnings,omitempty"`
}

// platformSkillEffect is the part of a skill that selected agents actually
// receive through prompt/skill resolution (hydrateEffectiveSkills → AgentSpec
// → prompt artifacts). Disabled skills are skipped by hydration, so they
// project to the zero value (absent). ID participates so a slug rename while
// enabled is an effective change.
type platformSkillEffect struct {
	present     bool
	id          string
	name        string
	description string
	body        string
}

func platformSkillEffectOf(s shared.Skill) platformSkillEffect {
	if !s.Enabled {
		return platformSkillEffect{}
	}
	return platformSkillEffect{present: true, id: s.ID, name: s.Name, description: s.Description, body: s.Body}
}

// platformSkillChange reports whether old→new changes what selected agents
// effectively receive, together with the changed fields (for the audit).
// defaultSelected is deliberately not compared: it only seeds new agents.
// A field edit while the skill stays disabled is stored but not effective, so
// it does not publish (re-enabling publishes the accumulated edits).
func platformSkillChange(oldSkill, newSkill shared.Skill) (bool, []string) {
	fields := make([]string, 0, 5)
	if oldSkill.ID != newSkill.ID {
		fields = append(fields, "id")
	}
	if oldSkill.Name != newSkill.Name {
		fields = append(fields, "name")
	}
	if oldSkill.Description != newSkill.Description {
		fields = append(fields, "description")
	}
	if oldSkill.Body != newSkill.Body {
		fields = append(fields, "body")
	}
	if oldSkill.Enabled != newSkill.Enabled {
		fields = append(fields, "enabled")
	}
	if len(fields) == 0 {
		return false, nil
	}
	return platformSkillEffectOf(oldSkill) != platformSkillEffectOf(newSkill), fields
}

// configHotReloadableStatus reports the live lifecycle states accepted by the
// existing niuma skills-config hot reload (idle/running/starting/stalled).
// Platform-skill auto-publish is stricter and never uses running/starting/
// stalled: it goes through reloadIdleAgentSkills (idle only).
func configHotReloadableStatus(status string) bool {
	switch status {
	case shared.AgentIdle, shared.AgentRunning, shared.AgentStarting, shared.AgentStalled:
		return true
	default:
		return false
	}
}

// reloadAgentSkills attempts the existing skills v2 config hot reload (Stop
// then Start with a fresh spec; the runtime session id is kept) for one live
// agent of any role, using the same live set as before (idle/running/starting/
// stalled). This is what the niuma skills-config hot reload calls; platform
// publish must not use it directly because it must never interrupt busy
// agents — see reloadIdleAgentSkills. It returns (false, "") when the agent is
// not live (caller never auto-starts it), and (false, warning) when Stop or
// Start failed; a failure never fails the caller's already-committed save.
func (a *App) reloadAgentSkills(ctx context.Context, agent shared.Agent) (bool, string) {
	if !configHotReloadableStatus(agent.Status) {
		return false, ""
	}
	if _, err := a.StopAgent(ctx, agent.ID); err != nil {
		return false, "技能已保存，但热更停止失败（下一次启动生效）: " + err.Error()
	}
	if _, err := a.StartAgent(ctx, agent.ID); err != nil {
		return false, "技能已保存，但热更启动失败（下一次启动生效）: " + err.Error()
	}
	return true, ""
}

// reloadIdleAgentSkills is the ONLY reload entry point used by platform-skill
// auto-publish. HARD SAFETY RULE: only an `idle` agent (no in-flight turn) may
// be Stop→Started. running/starting/stalled agents may have active or
// resuming work and are never interrupted here; callers record them as
// deferred instead. The status is re-read from the store immediately before
// the reload so a busy agent is never stopped on a stale snapshot; returns
// (false, "") when the agent is no longer idle.
func (a *App) reloadIdleAgentSkills(ctx context.Context, agent shared.Agent) (bool, string) {
	if agent.Status != shared.AgentIdle {
		return false, ""
	}
	fresh, found, err := a.store.GetAgent(ctx, agent.ID)
	if err != nil || !found || fresh.Status != shared.AgentIdle {
		return false, ""
	}
	return a.reloadAgentSkills(ctx, fresh)
}

// configSelectsAnySkill reports whether the agent's raw persisted config lists
// any of ids. Raw config (not hydrated effective skills) is checked on purpose:
// a selected skill stays in config while disabled, so both enabled true→false
// and false→true are detected.
func configSelectsAnySkill(cfg agents.Config, ids []string) bool {
	for _, selected := range cfg.Skills {
		selected = strings.TrimSpace(selected)
		for _, id := range ids {
			if selected == id {
				return true
			}
		}
	}
	return false
}

// publishPlatformSkillUpdate pushes a committed platform skill update to
// existing selected agents and writes the skill.publish audit row. It is a
// no-op unless newSkill is platform-created and the update changes what
// selected agents receive. It never returns an error: post-commit publish
// problems are logged and captured in the audit detail so the skill save
// itself stays successful.
func (a *App) publishPlatformSkillUpdate(ctx context.Context, actorID string, oldSkill, newSkill shared.Skill) skillPublishAudit {
	if newSkill.CreatedByKind != skillKindPlatform {
		return skillPublishAudit{}
	}
	changed, fields := platformSkillChange(oldSkill, newSkill)
	if !changed {
		return skillPublishAudit{}
	}
	detail := skillPublishAudit{
		SkillID:        newSkill.ID,
		Changed:        fields,
		EligibleAgents: []string{},
		HotReloaded:    []string{},
		Deferred:       []string{},
	}
	if oldSkill.ID != newSkill.ID {
		detail.OldID = oldSkill.ID
	}
	// On rename the transaction rewrote existing config refs old→new; matching
	// both ids also covers a config the rename rewrite skipped.
	matchIDs := []string{newSkill.ID}
	if detail.OldID != "" {
		matchIDs = append(matchIDs, detail.OldID)
	}

	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("skill publish: list agents failed", "skillId", newSkill.ID, "error", err)
		detail.Warnings = append(detail.Warnings, "list agents: "+err.Error())
		a.writeSkillPublishAudit(ctx, actorID, detail)
		return detail
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ID < all[j].ID })

	for _, agent := range all {
		raw, gerr := a.store.GetAgentConfig(ctx, agent.ID)
		if gerr != nil {
			a.log.Warn("skill publish: read agent config failed", "skillId", newSkill.ID, "agentId", agent.ID, "error", gerr)
			detail.Warnings = append(detail.Warnings, "agent "+agent.ID+": read config: "+gerr.Error())
			continue
		}
		cfg, derr := agents.Decode(raw)
		if derr != nil {
			a.log.Warn("skill publish: decode agent config failed", "skillId", newSkill.ID, "agentId", agent.ID, "error", derr)
			detail.Warnings = append(detail.Warnings, "agent "+agent.ID+": decode config: "+derr.Error())
			continue
		}
		if !configSelectsAnySkill(cfg, matchIDs) {
			continue
		}
		if agent.Status == shared.AgentArchived {
			detail.SkippedArchived = append(detail.SkippedArchived, agent.ID)
			continue
		}
		// Re-read each selected agent just before classifying it: the
		// ListAgents snapshot may be stale after the config scan (a message
		// could have started a turn, or the agent could have been archived).
		// Busy agents must never be stopped on a stale status.
		fresh, found, ferr := a.store.GetAgent(ctx, agent.ID)
		if ferr != nil {
			a.log.Warn("skill publish: refresh agent failed", "skillId", newSkill.ID, "agentId", agent.ID, "error", ferr)
			detail.Warnings = append(detail.Warnings, "agent "+agent.ID+": refresh: "+ferr.Error())
			continue
		}
		if !found {
			continue
		}
		if fresh.Status == shared.AgentArchived {
			detail.SkippedArchived = append(detail.SkippedArchived, agent.ID)
			continue
		}
		agent = fresh
		detail.EligibleAgents = append(detail.EligibleAgents, agent.ID)
		if agent.Status != shared.AgentIdle {
			// HARD SAFETY RULE: only idle agents are hot reloaded. Busy agents
			// (running/starting/stalled) are never stopped/restarted and never
			// have an in-flight turn interrupted; stopped/error/created are
			// never auto-started. All are deferred to the next explicit
			// Start/restart, which builds a fresh spec from the DB.
			detail.Deferred = append(detail.Deferred, agent.ID)
			continue
		}
		hot, warning := a.reloadIdleAgentSkills(ctx, agent)
		if hot {
			detail.HotReloaded = append(detail.HotReloaded, agent.ID)
			continue
		}
		if warning == "" {
			// The agent stopped being idle between the fresh read and the
			// last-moment guard: never touch it; defer to its next Start/restart.
			detail.Deferred = append(detail.Deferred, agent.ID)
			continue
		}
		detail.Failed = append(detail.Failed, skillPublishFailure{AgentID: agent.ID, Warning: warning})
		detail.Warnings = append(detail.Warnings, "agent "+agent.ID+": "+warning)
		a.log.Warn("skill publish: agent hot reload failed", "skillId", newSkill.ID, "agentId", agent.ID, "warning", warning)
	}
	a.writeSkillPublishAudit(ctx, actorID, detail)
	return detail
}

// writeSkillPublishAudit persists one skill.publish audit row; an audit write
// failure is logged and never fails the committed skill update.
func (a *App) writeSkillPublishAudit(ctx context.Context, actorID string, detail skillPublishAudit) {
	if err := a.store.InsertAudit(ctx, actorID, "skill.publish", detail.SkillID, jsonString(detail), nowString()); err != nil {
		a.log.Warn("skill publish: audit write failed", "skillId", detail.SkillID, "error", err)
	}
}
