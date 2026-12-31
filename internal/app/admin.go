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
	"agent-groups/internal/domain/work"
	"agent-groups/internal/infra/files"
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
// cos agent for the settings_update MCP tool); audit actor/delegated_by
// are derived from it. server.host/server.port changes require a hub restart;
// other fields are documented as effective on the next start.
//
// M7 onboarding gate: requesting onboarding.completed=true (or flipping it from
// false to true) without a cos returns 409 COS_REQUIRED and writes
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
	// M7: onboarding cannot complete before the cos exists. Check before
	// Save so a rejected patch leaves config.toml untouched.
	onboardingRequested := false
	if ob, ok := patchObj["onboarding"].(map[string]any); ok {
		if v, ok := ob["completed"].(bool); ok && v {
			onboardingRequested = true
		}
	}
	var onboardingCoS shared.Agent
	if next.Onboarding.Completed && (onboardingRequested || !current.Onboarding.Completed) {
		if cos, has, serr := a.store.GetAgentByRole(ctx, shared.RoleCoS); serr != nil {
			return config.Config{}, false, internal(serr)
		} else if !has {
			return config.Config{}, false, shared.NewError(shared.CodeCoSRequired,
				"cos must be created before onboarding can be completed").
				WithHint("POST /api/v1/cos first (onboarding step 06), then complete onboarding")
		} else {
			onboardingCoS = cos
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
	if !current.Onboarding.Completed && reloaded.Onboarding.Completed && onboardingCoS.ID != "" {
		a.enqueueOnboardingKickoff(ctx, onboardingCoS.ID)
	}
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
	raw, hash, gerr := token.Generate(token.KindBoss)
	if gerr != nil {
		return shared.BossTokenRotated{}, internal(gerr)
	}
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
	clean, verr := files.ValidateRelPath(relPath)
	if verr != nil {
		return nil, knowledgePathError(verr, relPath)
	}
	rel := filepath.ToSlash(clean)
	raw, err := a.knowledge.ReadKnowledge(ctx, projectID, rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, mapNotFound("knowledge file not found")
		}
		return nil, internal(err)
	}
	return map[string]any{"path": rel, "content": string(raw), "bytes": len(raw)}, nil
}

// ----- work read APIs (boss UI, M4) -----

// BossProjects implements GET /api/v1/projects.
func (a *App) BossProjects(ctx context.Context) ([]shared.Project, error) {
	list, err := a.store.ListProjects(ctx)
	if err != nil {
		return nil, internal(err)
	}
	for i := range list {
		list[i] = work.ApplyStarterPlaybook(list[i])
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
	project = work.ApplyStarterPlaybook(project)
	issues, err := a.store.ListIssues(ctx, projectID)
	if err != nil {
		return shared.ProjectDetail{}, internal(err)
	}
	issues, err = a.decorateIssues(ctx, a.store, issues)
	if err != nil {
		return shared.ProjectDetail{}, internal(err)
	}
	return shared.ProjectDetail{Project: project, Issues: displayIssuesCopy(issues)}, nil
}

// BossIssues implements GET /api/v1/issues?projectId=.
func (a *App) BossIssues(ctx context.Context, projectID string) ([]shared.Issue, error) {
	if projectID == "" {
		return nil, shared.BadArg("projectId is required")
	}
	if _, found, err := a.store.GetProject(ctx, projectID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("project not found")
	}
	list, err := a.store.ListIssues(ctx, projectID)
	if err != nil {
		return nil, internal(err)
	}
	list, err = a.decorateIssues(ctx, a.store, list)
	if err != nil {
		return nil, internal(err)
	}
	return displayIssuesCopy(list), nil
}

// BossIssueDetail implements GET /api/v1/issues/{id}.
func (a *App) BossIssueDetail(ctx context.Context, issueID string) (shared.IssueDetail, error) {
	res, err := a.ReadIssue(ctx, issueID)
	if err != nil {
		return shared.IssueDetail{}, err
	}
	relatedDocs, derr := a.ListIssueRelatedDocsForViewer(ctx, shared.BossMemberID, issueID)
	if derr != nil {
		return shared.IssueDetail{}, derr
	}
	return shared.IssueDetail{
		Issue:       res.Issue,
		Tasks:       res.Tasks,
		Project:     res.Project,
		Playbook:    res.Playbook,
		Tracks:      res.Tracks,
		RelatedDocs: relatedDocs,
	}, nil
}

// BossCreateIssue implements POST /api/v1/projects/{id}/issues.
func (a *App) BossCreateIssue(ctx context.Context, projectID string, in IssueCreateInput) (shared.Issue, error) {
	in.ProjectID = projectID
	return a.CreateIssueBy(ctx, shared.BossMemberID, in)
}

// BossUpdateIssue implements PATCH /api/v1/issues/{id}.
func (a *App) BossUpdateIssue(ctx context.Context, issueID string, in IssuePatchInput) (shared.Issue, error) {
	return a.UpdateIssueBy(ctx, shared.BossMemberID, issueID, in)
}

// BossTasks implements GET /api/v1/tasks?issueId=.
func (a *App) BossTasks(ctx context.Context, issueID string) ([]shared.Task, error) {
	if issueID == "" {
		return nil, shared.BadArg("issueId is required")
	}
	req, found, err := a.store.GetIssue(ctx, issueID)
	if err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("issue not found")
	}
	list, err := a.store.ListTasks(ctx, issueID)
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

// ----- boss team / room visibility / issue lifecycle (B1/B3 rulings) -----

// BossRooms lists rooms for the boss. T6 opens team rooms (office) to the
// boss: every room kind is listed (agent-filtered queries keep their existing
// agentId filter contract).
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
		summary, serr := a.roomSummaryView(ctx, room, true)
		if serr != nil {
			return nil, internal(serr)
		}
		out = append(out, summary)
	}
	return out, nil
}

// RoomVisibleToBoss reports whether the boss may read the room. T6 opens
// office (team) rooms to the boss; leader/boss keep their prior visibility
// and unknown rooms stay invisible.
func (a *App) RoomVisibleToBoss(ctx context.Context, roomID string) (bool, error) {
	_, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return false, internal(err)
	}
	return found, nil
}

// BossEventVisible filters SSE events to boss-visible rooms (same
// RoomVisibleToBoss rule as room reads, including team/office rooms since T6);
// events without a roomId pass through.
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
		} else if agent.Role == shared.RoleCoS {
			// M7: the singleton cos is not part of the ordinary Agents
			// list; callers opt in explicitly with ?role=cos.
			continue
		}
		out = append(out, agent)
	}
	return out, nil
}

// BossTasksFiltered supports GET /api/v1/tasks?issueId=&assigneeAgentId=.
func (a *App) BossTasksFiltered(ctx context.Context, issueID, assigneeAgentID string) ([]shared.Task, error) {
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
		if issueID == "" {
			decorated, derr := a.decorateTaskListAcrossIssues(ctx, a.store, tasks)
			if derr != nil {
				return nil, internal(derr)
			}
			return decorated, nil
		}
		filtered := make([]shared.Task, 0, len(tasks))
		for _, task := range tasks {
			if task.IssueID == issueID {
				filtered = append(filtered, task)
			}
		}
		decorated, derr := a.decorateTaskListAcrossIssues(ctx, a.store, filtered)
		if derr != nil {
			return nil, internal(derr)
		}
		return decorated, nil
	case issueID != "":
		return a.BossTasks(ctx, issueID)
	default:
		return nil, shared.BadArg("issueId or assigneeAgentId is required")
	}
}

// BossCancelIssue implements POST /api/v1/issues/{id}/cancel: Boss cancel
// goes through the shared issue update path (audit, task convergence,
// SSE and CoS/leader notice).
func (a *App) BossCancelIssue(ctx context.Context, issueID, reason string) (shared.Issue, error) {
	req, found, err := a.store.GetIssue(ctx, issueID)
	if err != nil {
		return shared.Issue{}, internal(err)
	}
	if !found {
		return shared.Issue{}, mapNotFound("issue not found")
	}
	if req.Status == shared.IssueCancelled {
		decorated, derr := a.decorateStoredIssue(ctx, req)
		if derr != nil {
			return shared.Issue{}, internal(derr)
		}
		return displayIssueCopy(decorated), nil
	}
	status := shared.IssueCancelled
	return a.updateIssueBy(ctx, shared.BossMemberID, issueID, IssuePatchInput{Status: &status}, issueUpdateOptions{
		auditAction: "issue.cancel", publishAction: "cancel", convergeSource: "cancel", cancelReason: reason, notifyBoss: true,
	})
}

// BossReopenIssue implements POST /api/v1/issues/{id}/reopen: accepted/closed/
// cancelled issues reopen to ready (定稿待做) so they go back into the queue;
// #71: a reopened issue is not "in progress" until work actually restarts.
func (a *App) BossReopenIssue(ctx context.Context, issueID string) (shared.Issue, error) {
	req, found, err := a.store.GetIssue(ctx, issueID)
	if err != nil {
		return shared.Issue{}, internal(err)
	}
	if !found {
		return shared.Issue{}, mapNotFound("issue not found")
	}
	if req.Status != shared.IssueAccepted && req.Status != shared.IssueClosed && req.Status != shared.IssueCancelled {
		return shared.Issue{}, shared.Conflict("only accepted, closed, or cancelled issues can be reopened").
			WithHint("current status: " + req.Status)
	}
	status := shared.IssueReady
	return a.updateIssueBy(ctx, shared.BossMemberID, issueID, IssuePatchInput{Status: &status}, issueUpdateOptions{
		auditAction: "issue.reopen", publishAction: "reopen", convergeSource: "reopen", notifyBoss: true,
	})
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
	// Serialize with explicit lifecycle actions (start/stop/restart/reset)
	// before reading the agent row and session so a concurrent start cannot
	// spawn the old runtime/session while this rollback switches them.
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	if !found {
		return shared.AgentDetail{}, mapNotFound("agent not found")
	}
	before, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	beforeCfg, berr := agents.Decode(before)
	if berr != nil {
		return shared.AgentDetail{}, berr
	}
	newRuntime := firstNonEmpty(cfg.Runtime, agent.Runtime)
	// Same rule as UpdateAgentConfigBy: an empty snapshot model keeps the
	// current agents.model instead of clearing the row.
	newModel := agent.Model
	if cfg.Model != "" {
		newModel = cfg.Model
	}
	// Compare the effective (inherited/default-resolved) runtime and model, not
	// just the config or row fields: leader/CoS resolve through their own config
	// and niuma through the leader config when inheritance is enabled.
	oldEffRuntime, oldEffModel, effErr := a.effectiveRuntimeModelForConfig(ctx, agent, beforeCfg, agent.Runtime, agent.Model)
	if effErr != nil {
		return shared.AgentDetail{}, effErr
	}
	effRuntime, effModel, effErr := a.effectiveRuntimeModelForConfig(ctx, agent, cfg, newRuntime, newModel)
	if effErr != nil {
		return shared.AgentDetail{}, effErr
	}
	runtimeChanged := oldEffRuntime != effRuntime
	effectiveChanged := runtimeChanged || oldEffModel != effModel
	if err := a.broker.validateConfigPlacement(ctx, agent, before, cfg, agent.Runtime, agent.Model,
		newRuntime, newModel, "", shared.Node{}, false); err != nil {
		return shared.AgentDetail{}, err
	}
	now := nowString()
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.PutAgentConfig(ctx, agentID, string(audit.After), "boss", string(before), string(audit.After), now); err != nil {
			return err
		}
		if newRuntime != agent.Runtime || newModel != agent.Model {
			if err := q.UpdateAgentRuntimeModel(ctx, agentID, newRuntime, newModel, now); err != nil {
				return err
			}
		}
		// M7: switching runtime invalidates the old runtime session (same rule
		// as UpdateAgentConfigBy / worker_config).
		if runtimeChanged {
			if err := q.SetAgentSession(ctx, agentID, "", now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	// The in-memory session cache is not covered by the DB transaction: drop it
	// too so a later auto-wake cannot resurrect the old runtime's session id.
	if runtimeChanged && a.runtime != nil {
		a.runtime.ForgetSession(agentID)
	}
	if effectiveChanged {
		a.recordSwitchModelAttempt(ctx, shared.BossMemberID, agent,
			oldEffRuntime, oldEffModel, effRuntime, effModel)
	}
	return a.GetAgentDetail(ctx, agentID)
}
