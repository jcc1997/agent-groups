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
// every existing live non-archived agent whose raw config selects that skill
// id — across all roles (leader/cos/niuma) — without editing any agent config
// and without Stop/Start or interrupting a current turn (8-T3).
//
// Boundaries (documented in docs/collaboration.md §4):
//   - live agents (idle/running/starting/stalled) are listed in
//     nextTurnRefresh: their next real delivery (room message or system/notice
//     push) appends the latest effective instructions/skills when the
//     delivered version is stale, then records the version after send success.
//     No runtime Stop/Start/reload happens and an in-flight turn is never
//     interrupted.
//   - stopped/error/created agents are never auto-started and are not listed
//     in nextTurnRefresh; their next explicit Start builds a fresh spec from
//     the saved content (and seeds the delivered version).
//   - archived selected agents are skipped.
//   - defaultSelected changes never touch existing agents (initialization-only
//     for new agents);
//   - a brand-new platform skill is not retroactively added to existing agents
//     (CreateRepoSkill never publishes; only explicit selection or new-agent
//     defaults pick it up);
//   - while a skill is disabled it is not hydrated into any agent, so edits
//     made during that window are stored only and take effect on re-enable;
//   - non-platform skills (leader/cos/boss-created) keep their existing
//     behavior: no automatic publish;
//   - config read/decode errors are reported as warnings/failed detail; a
//     failed audit write never fails the already-committed skill update.

// skillPublishFailure records one selected agent whose publish/config read
// failed (kept for result/audit shape compatibility; no runtime reload runs).
type skillPublishFailure struct {
	AgentID string `json:"agentId"`
	Warning string `json:"warning"`
}

// skillPublishAudit is the detail JSON of the skill.publish audit row. Target
// and actor are newSkill.ID and the update actor. All lists are sorted by agent
// id (no duplicates): EligibleAgents are non-archived selected agents;
// HotReloaded stays empty (8-T3 no longer Stop→Starts/restarts agents);
// Deferred stays empty (no longer waiting for restart); NextTurnRefresh lists
// selected non-archived live agents (idle/running/starting/stalled) that will
// receive the latest effective instructions/skills on their next delivery;
// SkippedArchived are selected archived agents that were left untouched;
// Failed carries per-agent config/reload failure detail; Warnings may
// additionally hold selection-scan problems.
type skillPublishAudit struct {
	SkillID         string                `json:"skillId"`
	OldID           string                `json:"oldId,omitempty"`
	Changed         []string              `json:"changed,omitempty"`
	EligibleAgents  []string              `json:"eligibleAgents"`
	HotReloaded     []string              `json:"hotReloaded"`
	Deferred        []string              `json:"deferred"`
	NextTurnRefresh []string              `json:"nextTurnRefresh"`
	SkippedArchived []string              `json:"skippedArchived"`
	Failed          []skillPublishFailure `json:"failed"`
	Warnings        []string              `json:"warnings"`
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

// nextTurnRefreshStatus reports the live lifecycle states that will pick up
// changed effective instructions/skills on their next real delivery without a
// Stop/Start or any interruption of a current turn. stopped/error/created are
// naturally excluded: they use the fresh spec on an explicit Start instead.
func nextTurnRefreshStatus(status string) bool {
	switch status {
	case shared.AgentIdle, shared.AgentRunning, shared.AgentStarting, shared.AgentStalled:
		return true
	default:
		return false
	}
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

// publishPlatformSkillUpdate classifies existing selected agents for a
// committed platform skill update and writes the skill.publish audit row. It
// is a no-op unless newSkill is platform-created and the update changes what
// selected agents receive. It never stops/starts/restarts any agent and never
// returns an error: post-commit scan problems are logged and captured in the
// audit detail so the skill save itself stays successful.
func (a *App) publishPlatformSkillUpdate(ctx context.Context, actorID string, oldSkill, newSkill shared.Skill) skillPublishAudit {
	if newSkill.CreatedByKind != skillKindPlatform {
		return skillPublishAudit{}
	}
	changed, fields := platformSkillChange(oldSkill, newSkill)
	if !changed {
		return skillPublishAudit{}
	}
	detail := skillPublishAudit{
		SkillID:         newSkill.ID,
		Changed:         fields,
		EligibleAgents:  []string{},
		HotReloaded:     []string{},
		Deferred:        []string{},
		NextTurnRefresh: []string{},
		SkippedArchived: []string{},
		Failed:          []skillPublishFailure{},
		Warnings:        []string{},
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
		// ListAgents snapshot may be stale after the config scan.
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
		if nextTurnRefreshStatus(agent.Status) {
			// The next real delivery carries the latest effective
			// instructions/skills; no Stop/Start and no turn interruption.
			detail.NextTurnRefresh = append(detail.NextTurnRefresh, agent.ID)
		}
	}
	sort.Strings(detail.EligibleAgents)
	sort.Strings(detail.NextTurnRefresh)
	sort.Strings(detail.SkippedArchived)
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
