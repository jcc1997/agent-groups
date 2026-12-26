package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// ProjectCreateInput is the shared create payload for the Boss HTTP API and
// the CoS project_create tool.
type ProjectCreateInput struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	RepoURL       string `json:"repoUrl"`
	DefaultBranch string `json:"defaultBranch"`
	NodeID        string `json:"nodeId"`
	Directory     string `json:"directory"`
}

// ProjectPatchInput is PATCH /api/v1/projects/{id} and the project_update
// tool args. Pointer fields distinguish omitted (unchanged) from an explicit
// empty string (clear).
type ProjectPatchInput struct {
	Name          *string `json:"name"`
	Description   *string `json:"description"`
	RepoURL       *string `json:"repoUrl"`
	DefaultBranch *string `json:"defaultBranch"`
	NodeID        *string `json:"nodeId"`
	Directory     *string `json:"directory"`
	Status        *string `json:"status"`
}

// requireProjectWriter enforces PRD 5.3: project writes are CoS-only via MCP;
// the Boss uses the HTTP control plane.
func (a *App) requireProjectWriter(ctx context.Context, actorID string) *shared.Error {
	if actorID == shared.BossMemberID {
		return nil
	}
	ag, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return internal(err)
	}
	if !found || ag.Role != shared.RoleCoS {
		return shared.Forbidden("project writes are only allowed for the cos (Boss uses HTTP)")
	}
	return nil
}

// validateProjectNode requires a supplied nodeId to exist in the nodes table.
func (a *App) validateProjectNode(ctx context.Context, nodeID string) *shared.Error {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return nil
	}
	if _, found, err := a.store.GetNode(ctx, nodeID); err != nil {
		return internal(err)
	} else if !found {
		return shared.BadArg("nodeId not found: " + nodeID)
	}
	return nil
}

// CreateProjectBy creates a project through the shared Boss/CoS path: location
// validation, starter Playbook, audit and project.updated.
func (a *App) CreateProjectBy(ctx context.Context, actorID string, in ProjectCreateInput) (shared.Project, error) {
	if perr := a.requireProjectWriter(ctx, actorID); perr != nil {
		return shared.Project{}, perr
	}
	in.Name = strings.TrimSpace(in.Name)
	in.RepoURL = strings.TrimSpace(in.RepoURL)
	in.DefaultBranch = strings.TrimSpace(in.DefaultBranch)
	in.NodeID = strings.TrimSpace(in.NodeID)
	in.Directory = strings.TrimSpace(in.Directory)
	if verr := work.ValidateProjectCreate(in.Name); verr != nil {
		return shared.Project{}, verr
	}
	if verr := work.ValidateProjectLocation(in.RepoURL, in.DefaultBranch, in.NodeID, in.Directory); verr != nil {
		return shared.Project{}, verr
	}
	if verr := a.validateProjectNode(ctx, in.NodeID); verr != nil {
		return shared.Project{}, verr
	}
	now := nowString()
	project := shared.Project{
		ID:            id.New("proj"),
		Name:          in.Name,
		Description:   in.Description,
		Status:        shared.ProjectActive,
		RepoURL:       in.RepoURL,
		DefaultBranch: in.DefaultBranch,
		NodeID:        in.NodeID,
		Directory:     in.Directory,
		Playbook:      work.StarterPlaybook(),
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	return a.createProjectRecord(ctx, actorID, project)
}

func auditValueSummary(field, value string) string {
	if field != "description" {
		return value
	}
	return auditPreview(value)
}

func auditStringMeta(value string) map[string]any {
	return map[string]any{
		"length":  len([]rune(value)),
		"preview": auditPreview(value),
	}
}

func auditPreview(value string) string {
	r := []rune(strings.TrimSpace(value))
	const max = 80
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

// UpdateProjectBy applies one project patch through the shared Boss/CoS path.
func (a *App) UpdateProjectBy(ctx context.Context, actorID, projectID string, in ProjectPatchInput) (shared.Project, error) {
	if perr := a.requireProjectWriter(ctx, actorID); perr != nil {
		return shared.Project{}, perr
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return shared.Project{}, shared.BadArg("projectId is required")
	}
	p, found, err := a.store.GetProject(ctx, projectID)
	if err != nil {
		return shared.Project{}, internal(err)
	}
	if !found {
		return shared.Project{}, mapNotFound("project not found")
	}
	old := p
	now := nowString()
	changed := make([]string, 0, 8)
	changes := map[string]any{}
	record := func(field, oldValue, newValue string) {
		changed = append(changed, field)
		changes[field] = map[string]any{
			"from": auditValueSummary(field, oldValue),
			"to":   auditValueSummary(field, newValue),
		}
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if verr := work.ValidateProjectCreate(name); verr != nil {
			return shared.Project{}, verr
		}
		if name != p.Name {
			record("name", p.Name, name)
			p.Name = name
		}
	}
	if in.Description != nil {
		if *in.Description != p.Description {
			record("description", p.Description, *in.Description)
			p.Description = *in.Description
		}
	}
	if in.RepoURL != nil {
		v := strings.TrimSpace(*in.RepoURL)
		if v != p.RepoURL {
			record("repoUrl", p.RepoURL, v)
			p.RepoURL = v
		}
	}
	if in.DefaultBranch != nil {
		v := strings.TrimSpace(*in.DefaultBranch)
		if v != p.DefaultBranch {
			record("defaultBranch", p.DefaultBranch, v)
			p.DefaultBranch = v
		}
	}
	if in.NodeID != nil {
		v := strings.TrimSpace(*in.NodeID)
		if v != p.NodeID {
			record("nodeId", p.NodeID, v)
			p.NodeID = v
		}
	}
	if in.Directory != nil {
		v := strings.TrimSpace(*in.Directory)
		if v != p.Directory {
			record("directory", p.Directory, v)
			p.Directory = v
		}
	}
	if in.Status != nil {
		status := strings.TrimSpace(*in.Status)
		if verr := work.ValidateProjectPatch(true, status); verr != nil {
			return shared.Project{}, verr
		}
		if status != p.Status {
			record("status", p.Status, status)
			p.Status = status
		}
	}
	// Keep archived_at consistent with the resulting status: set when
	// entering archived, clear when becoming active; changing other metadata
	// on an archived project preserves archived_at.
	oldArchivedAt := p.ArchivedAt
	if p.Status == shared.ProjectArchived {
		if p.ArchivedAt == "" {
			p.ArchivedAt = now
		}
	} else {
		p.ArchivedAt = ""
	}
	archivedChanged := p.ArchivedAt != oldArchivedAt
	locationTouched := in.RepoURL != nil || in.DefaultBranch != nil || in.NodeID != nil || in.Directory != nil
	if locationTouched {
		if verr := work.ValidateProjectLocation(p.RepoURL, p.DefaultBranch, p.NodeID, p.Directory); verr != nil {
			return shared.Project{}, verr
		}
		if verr := a.validateProjectNode(ctx, p.NodeID); verr != nil {
			return shared.Project{}, verr
		}
	}
	if len(changed) == 0 && !archivedChanged {
		return work.ApplyStarterPlaybook(p), nil
	}
	p.UpdatedAt = now
	if err := a.store.UpdateProject(ctx, p); err != nil {
		return shared.Project{}, internal(err)
	}
	detail := map[string]any{"changed": changed, "changes": changes}
	a.audit(ctx, a.store, actorID, "project.update", p.ID, detail)
	if actorID == shared.BossMemberID {
		a.notifyProjectChangedToCoS(ctx, old, p, changed)
	}
	out := work.ApplyStarterPlaybook(p)
	a.publish("project.updated", map[string]any{"projectId": p.ID, "project": out})
	return out, nil
}
