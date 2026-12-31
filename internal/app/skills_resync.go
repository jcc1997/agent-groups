package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Platform skills resync (req_20261219T103151_7a7e3538).
//
// The canonical platform-skill bodies are embedded in the binary
// (internal/domain/agents/skills/*.md). Production used to need a boss token and
// an external script to PATCH drifted live rows. This operation does it inside
// the platform: compare each builtin's live body with the embedded one and,
// only for drifted rows, run the existing platform-skill update+auto-publish
// path (skill.publish semantics: live selected agents get the latest
// instructions/skills on their next delivery — no Stop/Start; stopped ones are
// never auto-started; archived skipped).
//
// It is idempotent: when every body matches, no table is written (not even the
// summary audit). A dry run never writes.

// PlatformSkillsResyncResult is the MCP tool result shape. Deferred is kept for
// compatibility and stays empty (nothing waits for a restart anymore);
// NextTurnRefresh lists sorted live selected agents that will receive the
// updated content on their next delivery.
type PlatformSkillsResyncResult struct {
	DryRun            bool     `json:"dryRun"`
	Checked           int      `json:"checked"`
	Updated           []string `json:"updated"`
	Unchanged         []string `json:"unchanged"`
	SkippedOverridden []string `json:"skippedOverridden"`
	Deferred          []string `json:"deferred"`
	NextTurnRefresh   []string `json:"nextTurnRefresh"`
	Failed            []string `json:"failed"`
	Warnings          []string `json:"warnings"`
}

// ResyncPlatformSkills compares the live platform skills with the embedded
// canonical bodies and updates only drifted rows. dryRun reports what would
// change without writing.
func (a *App) ResyncPlatformSkills(ctx context.Context, actorID string, dryRun bool) (PlatformSkillsResyncResult, error) {
	res := PlatformSkillsResyncResult{
		DryRun:            dryRun,
		Updated:           []string{},
		Unchanged:         []string{},
		SkippedOverridden: []string{},
		Deferred:          []string{},
		NextTurnRefresh:   []string{},
		Failed:            []string{},
		Warnings:          []string{},
	}
	nextTurnRefresh := map[string]bool{}

	for _, id := range agents.BuiltinSkills {
		res.Checked++
		_, canonical := agents.SkillContent(id)
		if strings.TrimSpace(canonical) == "" {
			res.Failed = append(res.Failed, id)
			res.Warnings = append(res.Warnings, id+": embedded canonical body is empty")
			continue
		}
		live, found, err := a.store.GetSkill(ctx, id)
		if err != nil {
			return res, internal(err)
		}
		if !found {
			res.Failed = append(res.Failed, id)
			res.Warnings = append(res.Warnings, id+": missing from the skill repository (resync only updates, never creates)")
			continue
		}
		if live.CreatedByKind != skillKindPlatform {
			res.Failed = append(res.Failed, id)
			res.Warnings = append(res.Warnings, id+": repository row is not platform-owned (createdByKind="+live.CreatedByKind+"), left untouched")
			continue
		}
		if live.PlatformOverridden {
			res.SkippedOverridden = append(res.SkippedOverridden, id)
			res.Warnings = append(res.Warnings, id+": platform skill was overridden; skipped (use skill_reset to restore the embedded default)")
			continue
		}
		if live.Body == canonical {
			res.Unchanged = append(res.Unchanged, id)
			continue
		}
		if dryRun {
			res.Updated = append(res.Updated, id)
			continue
		}
		publish, uerr := a.resyncPlatformSkillBody(ctx, actorID, live, canonical)
		if uerr != nil {
			res.Failed = append(res.Failed, id)
			res.Warnings = append(res.Warnings, id+": "+uerr.Error())
			continue
		}
		res.Updated = append(res.Updated, id)
		for _, agentID := range publish.NextTurnRefresh {
			nextTurnRefresh[agentID] = true
		}
		for _, f := range publish.Failed {
			res.Warnings = append(res.Warnings, id+"/"+f.AgentID+": "+f.Warning)
		}
		res.Warnings = append(res.Warnings, publish.Warnings...)
	}

	for id := range nextTurnRefresh {
		res.NextTurnRefresh = append(res.NextTurnRefresh, id)
	}
	sort.Strings(res.Updated)
	sort.Strings(res.Unchanged)
	sort.Strings(res.SkippedOverridden)
	sort.Strings(res.Deferred)
	sort.Strings(res.NextTurnRefresh)
	sort.Strings(res.Failed)

	if !dryRun && (len(res.Updated) > 0 || len(res.Failed) > 0) {
		a.audit(ctx, a.store, actorID, "skill.resync", "platform-skills", map[string]any{
			"checked": res.Checked, "updated": res.Updated, "unchanged": len(res.Unchanged),
			"skippedOverridden": res.SkippedOverridden,
			"deferred":          res.Deferred, "nextTurnRefresh": res.NextTurnRefresh,
			"failed": res.Failed, "warnings": len(res.Warnings),
		})
	}
	return res, nil
}

// resyncPlatformSkillBody writes the canonical body through the existing
// platform-skill path and returns the auto-publish audit detail so the caller
// can report next-turn-refresh agents.
func (a *App) resyncPlatformSkillBody(ctx context.Context, actorID string, current shared.Skill, body string) (skillPublishAudit, error) {
	now := nowString()
	detail, _ := json.Marshal(map[string]any{
		"name": current.Name, "enabled": current.Enabled, "defaultSelected": current.DefaultSelected,
		"oldId": current.ID, "newId": current.ID, "source": "platform_skills_resync",
		"bodySha256Before": bodySHA256(current.Body), "bodySha256After": bodySHA256(body),
	})
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.UpdateSkill(ctx, current.ID, current.Name, current.Description, body,
			current.DefaultSelected, current.Enabled, current.PlatformOverridden, now); err != nil {
			return err
		}
		return q.InsertAudit(ctx, actorID, "skill.update", current.ID, string(detail), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return skillPublishAudit{}, e
		}
		return skillPublishAudit{}, internal(err)
	}
	updated, found, err := a.store.GetSkill(ctx, current.ID)
	if err != nil {
		return skillPublishAudit{}, internal(err)
	}
	if !found {
		return skillPublishAudit{}, shared.NotFound("skill disappeared after update: " + current.ID)
	}
	return a.publishPlatformSkillUpdate(ctx, actorID, current, updated), nil
}

func bodySHA256(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func toolPlatformSkillsResync(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		DryRun bool `json:"dryRun"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	res, rerr := a.ResyncPlatformSkills(ctx, actor.ID, args.DryRun)
	if rerr != nil {
		return nil, rerr
	}
	return res, nil
}
