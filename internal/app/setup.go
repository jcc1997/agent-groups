package app

import (
	"context"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/names"
)

// SuggestAgentName returns a fresh slug/display-name pair for the first-run
// setup form (GET /api/v1/agents/name-suggestion). It performs no DB writes.
func (a *App) SuggestAgentName(ctx context.Context) (shared.SuggestedName, error) {
	slug, err := a.newAgentID(ctx)
	if err != nil {
		return shared.SuggestedName{}, err
	}
	return shared.SuggestedName{Slug: slug, Name: names.DisplayName(slug)}, nil
}

// CreateBossProject creates the first project from the boss setup flow
// (POST /api/v1/projects): validate → row → audit as boss. M6.3b F11: project
// creation is metadata-only — no repo clone/init/worktree is performed by the
// hub (code source/repo management is a D8 non-goal).
func (a *App) CreateBossProject(ctx context.Context, name, description string) (shared.Project, error) {
	return a.CreateProjectBy(ctx, shared.BossMemberID, ProjectCreateInput{Name: name, Description: description})
}

// createProjectRecord is the shared project-create persistence path for the
// cos MCP tool and the boss HTTP API: write the starter Playbook with the
// project row, then audit and publish project.updated.
//
// M6.3b F11: repoUrl/defaultBranch/nodeId/directory are project metadata only.
// The hub never clones, `git init`s or materializes a repo/worktree/data dir.
func (a *App) createProjectRecord(ctx context.Context, actorID string, project shared.Project) (shared.Project, error) {
	if project.Playbook == "" {
		project.Playbook = work.StarterPlaybook()
	}
	if err := a.store.CreateProject(ctx, project); err != nil {
		return shared.Project{}, internal(err)
	}
	detail := map[string]any{
		"changed":        []string{"name", "description", "status", "repoUrl", "defaultBranch", "nodeId", "directory", "playbook"},
		"name":           project.Name,
		"description":    project.Description,
		"status":         project.Status,
		"repoUrl":        project.RepoURL,
		"defaultBranch":  project.DefaultBranch,
		"nodeId":         project.NodeID,
		"directory":      project.Directory,
		"playbookLength": len([]rune(project.Playbook)),
	}
	a.audit(ctx, a.store, actorID, "project.create", project.ID, detail)
	a.publish("project.updated", map[string]any{"projectId": project.ID, "project": project})
	return project, nil
}
