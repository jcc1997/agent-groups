package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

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

// UpdateSettings applies a JSON merge-patch to config.toml (atomic tmp+rename),
// validates it and reloads it. server.host/server.port changes require a hub
// restart; other fields are documented as effective on the next start.
func (a *App) UpdateSettings(patch json.RawMessage) (config.Config, bool, error) {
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
	if err := config.Save(a.SettingsPath(), next); err != nil {
		return config.Config{}, false, shared.InternalErr("save settings: " + err.Error())
	}
	reloaded, _, err := config.Load(a.SettingsPath())
	if err != nil {
		return config.Config{}, false, shared.InternalErr("reload settings: " + err.Error())
	}
	restartRequired := reloaded.Server.Host != current.Server.Host || reloaded.Server.Port != current.Server.Port
	a.audit(context.Background(), a.store, "boss", "settings.update", a.SettingsPath(), patchObj)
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
	return shared.RequirementDetail{Requirement: requirement, Tasks: tasks}, nil
}

// BossTasks implements GET /api/v1/tasks?requirementId=.
func (a *App) BossTasks(ctx context.Context, requirementID string) ([]shared.Task, error) {
	if requirementID == "" {
		return nil, shared.BadArg("requirementId is required")
	}
	if _, found, err := a.store.GetRequirement(ctx, requirementID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("requirement not found")
	}
	list, err := a.store.ListTasks(ctx, requirementID)
	if err != nil {
		return nil, internal(err)
	}
	return list, nil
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
	return task, nil
}
