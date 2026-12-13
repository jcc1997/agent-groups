package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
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
// (POST /api/v1/projects): validate → ensure repo → row → audit as boss.
func (a *App) CreateBossProject(ctx context.Context, name, description string) (shared.Project, error) {
	if verr := work.ValidateProjectCreate(name); verr != nil {
		return shared.Project{}, verr
	}
	now := nowString()
	project := shared.Project{
		ID:              id.New("proj"),
		Name:            strings.TrimSpace(name),
		Description:     description,
		Status:          shared.ProjectActive,
		ContainerConfig: "{}",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	return a.createProjectRecord(ctx, "boss", project)
}

// createProjectRecord is the shared project-create path for the leader MCP tool
// and the boss setup API: create the git repo first, persist, then audit.
func (a *App) createProjectRecord(ctx context.Context, actorID string, project shared.Project) (shared.Project, error) {
	// Create the base repo first (clone when repo_url set, otherwise git init).
	if err := a.ensureProjectRepo(ctx, project); err != nil {
		return shared.Project{}, shared.NewError(shared.CodeToolFailed, err.Error()).
			WithHint("workspace needs git in PATH; a project cannot be created without its repo")
	}
	if err := a.store.CreateProject(ctx, project); err != nil {
		return shared.Project{}, internal(err)
	}
	a.audit(ctx, a.store, actorID, "project.create", project.ID, map[string]any{"name": project.Name})
	return project, nil
}
