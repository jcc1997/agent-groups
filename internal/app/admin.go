package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

// settingsMu serialises config.toml read-modify-write (single writer hub).
var settingsMu sync.Mutex

// SettingsPath returns the config.toml path for this data dir.
func (a *App) SettingsPath() string { return filepath.Join(a.dataDir, "config.toml") }

// Settings reads the current instance settings from config.toml.
func (a *App) Settings() (config.Config, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	cfg, _, err := config.Load(a.SettingsPath())
	if err != nil {
		return config.Config{}, shared.InternalErr("load settings: " + err.Error())
	}
	return cfg, nil
}

// UpdateSettings applies a JSON merge-patch to config.toml as the boss
// (HTTP PATCH /api/v1/settings).
func (a *App) UpdateSettings(patch json.RawMessage) (config.Config, bool, error) {
	return a.UpdateSettingsBy(context.Background(), shared.BossMemberID, patch)
}

// UpdateSettingsBy applies a JSON merge-patch to config.toml (atomic tmp+rename),
// validates it and reloads it. actorID is the authenticated writer (boss or a
// secretary agent for the settings_update MCP tool); audit actor/delegated_by
// are derived from it. server.host/server.port changes require a hub restart;
// other fields are documented as effective on the next start.
//
// M7 onboarding gate: requesting onboarding.completed=true (or flipping it from
// false to true) without a secretary returns 409 SECRETARY_REQUIRED and writes
// nothing to config.toml (D3 §13.7).
func (a *App) UpdateSettingsBy(ctx context.Context, actorID string, patch json.RawMessage) (config.Config, bool, error) {
	if strings.TrimSpace(actorID) == "" {
		actorID = shared.BossMemberID
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()

	current, _, err := config.Load(a.SettingsPath())
	if err != nil {
		return config.Config{}, false, shared.InternalErr("load settings: " + err.Error())
	}
	currentJSON, err := json.Marshal(current)
	if err != nil {
		return config.Config{}, false, internal(err)
	}
	merged := map[string]any{}
	if err := json.Unmarshal(currentJSON, &merged); err != nil {
		return config.Config{}, false, internal(err)
	}
	var patchObj map[string]any
	if len(patch) == 0 {
		return config.Config{}, false, shared.BadArg("settings patch is required")
	}
	if err := json.Unmarshal(patch, &patchObj); err != nil {
		return config.Config{}, false, shared.BadArg("settings patch must be a JSON object")
	}
	deepMerge(merged, patchObj)
	mergedJSON, err := json.Marshal(merged)
	if err != nil {
		return config.Config{}, false, internal(err)
	}
	next := config.Default()
	if err := json.Unmarshal(mergedJSON, &next); err != nil {
		return config.Config{}, false, shared.BadArg("invalid settings shape: " + err.Error())
	}
	if err := next.Validate(); err != nil {
		return config.Config{}, false, shared.BadArg(err.Error())
	}
	// M7: onboarding cannot complete before the secretary exists. Check before
	// Save so a rejected patch leaves config.toml untouched.
	onboardingRequested := false
	if ob, ok := patchObj["onboarding"].(map[string]any); ok {
		if v, ok := ob["completed"].(bool); ok && v {
			onboardingRequested = true
		}
	}
	if next.Onboarding.Completed && (onboardingRequested || !current.Onboarding.Completed) {
		if _, has, serr := a.store.GetAgentByRole(ctx, shared.RoleSecretary); serr != nil {
			return config.Config{}, false, internal(serr)
		} else if !has {
			return config.Config{}, false, shared.NewError(shared.CodeSecretaryRequired,
				"secretary must be created before onboarding can be completed").
				WithHint("POST /api/v1/secretary first (onboarding step 06), then complete onboarding")
		}
	}
	if err := config.Save(a.SettingsPath(), next); err != nil {
		return config.Config{}, false, shared.InternalErr("save settings: " + err.Error())
	}
	reloaded, _, err := config.Load(a.SettingsPath())
	if err != nil {
		return config.Config{}, false, shared.InternalErr("reload settings: " + err.Error())
	}
	restartRequired := reloaded.Server.Host != current.Server.Host || reloaded.Server.Port != current.Server.Port
	a.auditWith(ctx, a.store, actorID, "settings.update", a.SettingsPath(), "", "", patchObj)
	a.gitTrigger("config", "config.toml")
	return reloaded, restartRequired, nil
}

// deepMerge merges src into dst recursively (objects only; scalars replace).
func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if v == nil {
			delete(dst, k)
			continue
		}
		sv, srcIsMap := v.(map[string]any)
		dv, dstIsMap := dst[k].(map[string]any)
		if srcIsMap && dstIsMap {
			deepMerge(dv, sv)
			continue
		}
		dst[k] = v
	}
}

// RotateBossToken revokes the current boss token(s) and issues a new one. The
// raw token is returned once (D3 §3.2 token rotate).
func (a *App) RotateBossToken(ctx context.Context) (shared.BossTokenRotated, error) {
	raw, hash := token.Generate(token.KindBoss)
	now := nowString()
	err := a.store.WithTx(ctx, func(tx ports.Queries) error {
		if err := tx.RevokeBossTokens(ctx, now); err != nil {
			return err
		}
		if err := tx.InsertToken(ctx, id.New("tok"), hash, token.KindBoss, "", now); err != nil {
			return err
		}
		return tx.InsertAudit(ctx, "boss", "token.rotate", "", "{}", now)
	})
	if err != nil {
		return shared.BossTokenRotated{}, internal(err)
	}
	return shared.BossTokenRotated{Token: raw, CreatedAt: now}, nil
}

// knowledgeTree implements the boss read API for projects/<id>/knowledge.
func (a *App) KnowledgeTree(ctx context.Context, projectID string) (shared.KnowledgeTree, error) {
	if _, found, err := a.store.GetProject(ctx, projectID); err != nil {
		return shared.KnowledgeTree{}, internal(err)
	} else if !found {
		return shared.KnowledgeTree{}, mapNotFound("project not found")
	}
	if a.knowledge == nil {
		return shared.KnowledgeTree{}, shared.InternalErr("knowledge store is not configured")
	}
	files, err := a.knowledge.KnowledgeTree(ctx, projectID)
	if err != nil {
		return shared.KnowledgeTree{}, internal(err)
	}
	if files == nil {
		files = []shared.KnowledgeFile{}
	}
	return shared.KnowledgeTree{ProjectID: projectID, Files: files}, nil
}

// KnowledgeFile reads one knowledge file for the boss UI.
func (a *App) KnowledgeFile(ctx context.Context, projectID, relPath string) (map[string]any, error) {
	if _, found, err := a.store.GetProject(ctx, projectID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("project not found")
	}
	if a.knowledge == nil {
		return nil, shared.InternalErr("knowledge store is not configured")
	}
	raw, err := a.knowledge.ReadKnowledge(ctx, projectID, relPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, mapNotFound("knowledge file not found")
		}
		return nil, internal(err)
	}
	return map[string]any{"path": relPath, "content": string(raw), "bytes": len(raw)}, nil
}

// ----- work read APIs (boss UI, M4) -----

// BossProjects implements GET /api/v1/projects.
func (a *App) BossProjects(ctx context.Context) ([]shared.Project, error) {
	list, err := a.store.ListProjects(ctx)
	if err != nil {
		return nil, internal(err)
	}
	return list, nil
}

// BossProjectDetail implements GET /api/v1/projects/{id}.
func (a *App) BossProjectDetail(ctx context.Context, projectID string) (shared.ProjectDetail, error) {
	project, found, err := a.store.GetProject(ctx, projectID)
	if err != nil {
		return shared.ProjectDetail{}, internal(err)
	}
	if !found {
		return shared.ProjectDetail{}, mapNotFound("project not found")
	}
	requirements, err := a.store.ListRequirements(ctx, projectID)
	if err != nil {
		return shared.ProjectDetail{}, internal(err)
	}
	requirements, err = a.decorateRequirements(ctx, a.store, requirements)
	if err != nil {
		return shared.ProjectDetail{}, internal(err)
	}
	return shared.ProjectDetail{Project: project, Requirements: requirements}, nil
}

// BossRequirements implements GET /api/v1/requirements?projectId=.
func (a *App) BossRequirements(ctx context.Context, projectID string) ([]shared.Requirement, error) {
	if projectID == "" {
		return nil, shared.BadArg("projectId is required")
	}
	if _, found, err := a.store.GetProject(ctx, projectID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("project not found")
	}
	list, err := a.store.ListRequirements(ctx, projectID)
	if err != nil {
		return nil, internal(err)
	}
	list, err = a.decorateRequirements(ctx, a.store, list)
	if err != nil {
		return nil, internal(err)
	}
	return list, nil
}

// BossRequirementDetail implements GET /api/v1/requirements/{id}.
func (a *App) BossRequirementDetail(ctx context.Context, requirementID string) (shared.RequirementDetail, error) {
	requirement, found, err := a.store.GetRequirement(ctx, requirementID)
	if err != nil {
		return shared.RequirementDetail{}, internal(err)
	}
	if !found {
		return shared.RequirementDetail{}, mapNotFound("requirement not found")
	}
	tasks, err := a.store.ListTasks(ctx, requirementID)
	if err != nil {
		return shared.RequirementDetail{}, internal(err)
	}
	requirement, err = a.decorateRequirement(ctx, a.store, requirement, tasks)
	if err != nil {
		return shared.RequirementDetail{}, internal(err)
	}
	tasks, err = a.decorateTasks(ctx, a.store, requirement, tasks)
	if err != nil {
		return shared.RequirementDetail{}, internal(err)
	}
	return shared.RequirementDetail{Requirement: requirement, Tasks: tasks}, nil
}

// BossTasks implements GET /api/v1/tasks?requirementId=.
func (a *App) BossTasks(ctx context.Context, requirementID string) ([]shared.Task, error) {
	if requirementID == "" {
		return nil, shared.BadArg("requirementId is required")
	}
	req, found, err := a.store.GetRequirement(ctx, requirementID)
	if err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("requirement not found")
	}
	list, err := a.store.ListTasks(ctx, requirementID)
	if err != nil {
		return nil, internal(err)
	}
	return a.decorateTasks(ctx, a.store, req, list)
}

// BossTask implements GET /api/v1/tasks/{id}.
func (a *App) BossTask(ctx context.Context, taskID string) (shared.Task, error) {
	task, found, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return shared.Task{}, internal(err)
	}
	if !found {
		return shared.Task{}, mapNotFound("task not found")
	}
	decorated, derr := a.decorateTaskByID(ctx, a.store, task)
	if derr != nil {
		return shared.Task{}, internal(derr)
	}
	return decorated, nil
}

// ----- boss team / room visibility / requirement lifecycle (B1/B3 rulings) -----

// BossRooms lists rooms for the boss, excluding agent-only work rooms (lead
// ruling Q3: boss must not see leader↔niuma team rooms).
func (a *App) BossRooms(ctx context.Context, agentID string) ([]shared.RoomSummary, error) {
	var (
		list []shared.Room
		err  error
	)
	if agentID != "" {
		list, err = a.store.ListRoomsByAgent(ctx, agentID)
	} else {
		list, err = a.store.ListRooms(ctx)
	}
	if err != nil {
		return nil, internal(err)
	}
	out := make([]shared.RoomSummary, 0, len(list))
	for _, room := range list {
		if room.Kind == shared.RoomOffice {
			continue
		}
		seq, err := a.store.LatestSeq(ctx, room.ID, "")
		if err != nil {
			return nil, internal(err)
		}
		out = append(out, shared.RoomSummary{Room: room, LatestSeq: seq, UnreadCount: a.bossUnreadCount(ctx, room.ID)})
	}
	return out, nil
}

// RoomVisibleToBoss reports whether the boss may read the room (work rooms are
// agent-only per lead ruling Q3).
func (a *App) RoomVisibleToBoss(ctx context.Context, roomID string) (bool, error) {
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return false, internal(err)
	}
	if !found {
		return false, nil
	}
	return room.Kind != shared.RoomOffice, nil
}

// BossEventVisible filters SSE events: workspace team-room events never reach the
// boss stream (lead ruling Q3); events without a roomId pass through.
func (a *App) BossEventVisible(typ string, data json.RawMessage) bool {
	switch typ {
	case "message.created", "message.updated", "room.updated", "room.closed", "delivery.failed", EventAgentWorking:
	default:
		return true
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return true
	}
	roomID, _ := payload["roomId"].(string)
	if roomID == "" {
		if msg, ok := payload["message"].(map[string]any); ok {
			roomID, _ = msg["roomId"].(string)
		}
		if room, ok := payload["room"].(map[string]any); ok {
			roomID, _ = room["id"].(string)
		}
	}
	if roomID == "" || roomID == "system" {
		return true
	}
	visible, err := a.RoomVisibleToBoss(context.Background(), roomID)
	if err != nil {
		return true
	}
	return visible
}

// ListAgentsFiltered supports GET /api/v1/agents?leaderId=&role=.
func (a *App) ListAgentsFiltered(ctx context.Context, leaderID, role string) ([]shared.Agent, error) {
	list, err := a.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]shared.Agent, 0, len(list))
	for _, agent := range list {
		if leaderID != "" && agent.LeaderID != leaderID {
			continue
		}
		if role != "" {
			if agent.Role != role {
				continue
			}
		} else if agent.Role == shared.RoleSecretary {
			// M7: the singleton secretary is not part of the ordinary Agents
			// list; callers opt in explicitly with ?role=secretary.
			continue
		}
		out = append(out, agent)
	}
	return out, nil
}

// BossTasksFiltered supports GET /api/v1/tasks?requirementId=&assigneeAgentId=.
func (a *App) BossTasksFiltered(ctx context.Context, requirementID, assigneeAgentID string) ([]shared.Task, error) {
	switch {
	case assigneeAgentID != "":
		if _, found, err := a.store.GetAgent(ctx, assigneeAgentID); err != nil {
			return nil, internal(err)
		} else if !found {
			return nil, mapNotFound("agent not found")
		}
		tasks, err := a.store.ListTasksByOwner(ctx, assigneeAgentID)
		if err != nil {
			return nil, internal(err)
		}
		if requirementID == "" {
			decorated, derr := a.decorateTaskListAcrossRequirements(ctx, a.store, tasks)
			if derr != nil {
				return nil, internal(derr)
			}
			return decorated, nil
		}
		filtered := make([]shared.Task, 0, len(tasks))
		for _, task := range tasks {
			if task.RequirementID == requirementID {
				filtered = append(filtered, task)
			}
		}
		decorated, derr := a.decorateTaskListAcrossRequirements(ctx, a.store, filtered)
		if derr != nil {
			return nil, internal(derr)
		}
		return decorated, nil
	case requirementID != "":
		return a.BossTasks(ctx, requirementID)
	default:
		return nil, shared.BadArg("requirementId or assigneeAgentId is required")
	}
}

// BossCancelRequirement implements POST /api/v1/requirements/{id}/cancel
// (Stage1 16 §2: boss can cancel; cancelled requirements are read-only).
func (a *App) BossCancelRequirement(ctx context.Context, requirementID, reason string) (shared.Requirement, error) {
	req, found, err := a.store.GetRequirement(ctx, requirementID)
	if err != nil {
		return shared.Requirement{}, internal(err)
	}
	if !found {
		return shared.Requirement{}, mapNotFound("requirement not found")
	}
	if req.Status == shared.RequirementCancelled {
		decorated, derr := a.decorateStoredRequirement(ctx, req)
		if derr != nil {
			return shared.Requirement{}, internal(derr)
		}
		return decorated, nil
	}
	now := nowString()
	req.Status = shared.RequirementCancelled
	req.ClosedAt = now
	req.UpdatedAt = now
	var finalized acceptanceFinalize
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if uerr := q.UpdateRequirement(ctx, req); uerr != nil {
			return uerr
		}
		// Closing/cancelling the requirement converges every still-open linked
		// task to cancelled (no permanent backlog/in_progress after close),
		// audited per task (task.status detail.auto=true/source=cancel).
		if _, cerr := a.convergeRequirementTasksTx(ctx, q, req, shared.BossMemberID, "cancel", now); cerr != nil {
			return cerr
		}
		// A terminal requirement owns no pending acceptance card: resolve each
		// submitted card as superseded in the same transaction (LEAD-08).
		fin, ferr := a.finalizeAcceptancesTx(ctx, q, req, shared.BossMemberID, "requirement cancelled", "requirement.cancel", now)
		if ferr != nil {
			return ferr
		}
		finalized = fin
		return a.auditWith(ctx, q, shared.BossMemberID, "requirement.cancel", req.ID, "", "", map[string]any{"reason": reason})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Requirement{}, e
		}
		return shared.Requirement{}, internal(err)
	}
	a.publishAcceptanceFinalize(ctx, finalized)
	a.gitTrigger("requirement-update", req.ID+" cancelled")
	decorated, derr := a.decorateStoredRequirement(ctx, req)
	if derr != nil {
		return shared.Requirement{}, internal(derr)
	}
	return decorated, nil
}

// BossReopenRequirement implements POST /api/v1/requirements/{id}/reopen:
// accepted/closed requirements only; starts a new acceptance round.
func (a *App) BossReopenRequirement(ctx context.Context, requirementID string) (shared.Requirement, error) {
	req, found, err := a.store.GetRequirement(ctx, requirementID)
	if err != nil {
		return shared.Requirement{}, internal(err)
	}
	if !found {
		return shared.Requirement{}, mapNotFound("requirement not found")
	}
	if req.Status != shared.RequirementAccepted && req.Status != shared.RequirementClosed {
		return shared.Requirement{}, shared.Conflict("only accepted/closed requirements can be reopened").
			WithHint("current status: " + req.Status)
	}
	now := nowString()
	req.Status = shared.RequirementOpen
	req.ClosedAt = ""
	req.AcceptanceRound++
	req.UpdatedAt = now
	if err := a.store.UpdateRequirement(ctx, req); err != nil {
		return shared.Requirement{}, internal(err)
	}
	a.audit(ctx, a.store, shared.BossMemberID, "requirement.reopen", req.ID,
		map[string]any{"acceptanceRound": req.AcceptanceRound})
	a.gitTrigger("requirement-update", req.ID+" reopened")
	decorated, derr := a.decorateStoredRequirement(ctx, req)
	if derr != nil {
		return shared.Requirement{}, internal(derr)
	}
	return decorated, nil
}

// BossConfigAudits lists agent config change records (N16).
func (a *App) BossConfigAudits(ctx context.Context, agentID string, limit int) ([]shared.ConfigAudit, error) {
	if _, found, err := a.store.GetAgent(ctx, agentID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("agent not found")
	}
	audits, err := a.store.ListAgentConfigAudits(ctx, agentID, limit)
	if err != nil {
		return nil, internal(err)
	}
	return audits, nil
}

// BossConfigRollback restores an agent config to the state recorded in an audit
// row ("after" snapshot) and writes a new audit row for the rollback (N16).
func (a *App) BossConfigRollback(ctx context.Context, agentID, auditID string, confirm bool) (shared.AgentDetail, error) {
	if !confirm {
		return shared.AgentDetail{}, shared.BadArg("confirm:true is required for config rollback")
	}
	audit, found, err := a.store.GetAgentConfigAudit(ctx, auditID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	if !found || audit.AgentID != agentID {
		return shared.AgentDetail{}, mapNotFound("config audit not found for this agent")
	}
	if len(audit.After) == 0 {
		return shared.AgentDetail{}, shared.Conflict("audit has no config snapshot to roll back to")
	}
	cfg, derr := agents.Decode(audit.After)
	if derr != nil {
		return shared.AgentDetail{}, derr
	}
	if verr := agents.Validate(cfg); verr != nil {
		return shared.AgentDetail{}, verr
	}
	agent, _, _ := a.store.GetAgent(ctx, agentID)
	before, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	now := nowString()
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.PutAgentConfig(ctx, agentID, string(audit.After), "boss", string(before), string(audit.After), now); err != nil {
			return err
		}
		newRuntime := firstNonEmpty(cfg.Runtime, agent.Runtime)
		newModel := cfg.Model
		if newRuntime != agent.Runtime || newModel != agent.Model {
			if err := q.UpdateAgentRuntimeModel(ctx, agentID, newRuntime, newModel, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	return a.GetAgentDetail(ctx, agentID)
}
