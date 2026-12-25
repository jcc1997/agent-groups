package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// ReadProjectPlaybook returns a project's Playbook. Legacy rows whose stored
// playbook is empty get the starter draft on read without writing it back.
func (a *App) ReadProjectPlaybook(ctx context.Context, projectID string) (projectIDOut, content, updatedAt string, err error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return "", "", "", shared.BadArg("projectId is required")
	}
	content, updatedAt, found, serr := a.store.GetProjectPlaybook(ctx, projectID)
	if serr != nil {
		return "", "", "", internal(serr)
	}
	if !found {
		return "", "", "", mapNotFound("project not found")
	}
	return projectID, work.ApplyStarterPlaybookContent(content), updatedAt, nil
}

// UpdateProjectPlaybook overwrites a project's Playbook. Only CoS (MCP) or
// Boss (HTTP) may call it; the audit stores lengths/previews rather than the
// full content. Boss updates notify the CoS and publish playbook.updated.
func (a *App) UpdateProjectPlaybook(ctx context.Context, actorID, projectID, content string) (projectIDOut, contentOut, updatedAt string, err error) {
	if perr := a.requireProjectWriter(ctx, actorID); perr != nil {
		return "", "", "", perr
	}
	if content == "" {
		return "", "", "", shared.BadArg("content is required")
	}
	if strings.TrimSpace(content) == "" {
		return "", "", "", shared.BadArg("content must not be empty")
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return "", "", "", shared.BadArg("projectId is required")
	}
	project, found, gerr := a.store.GetProject(ctx, projectID)
	if gerr != nil {
		return "", "", "", internal(gerr)
	}
	if !found {
		return "", "", "", mapNotFound("project not found")
	}
	oldContent, _, pfound, oerr := a.store.GetProjectPlaybook(ctx, projectID)
	if oerr != nil {
		return "", "", "", internal(oerr)
	}
	if !pfound {
		return "", "", "", mapNotFound("project not found")
	}
	now := nowString()
	ok, uerr := a.store.UpdateProjectPlaybook(ctx, projectID, content, now)
	if uerr != nil {
		return "", "", "", internal(uerr)
	}
	if !ok {
		return "", "", "", mapNotFound("project not found")
	}
	a.audit(ctx, a.store, actorID, "playbook.update", projectID, map[string]any{
		"changed": []string{"playbook"},
		"changes": map[string]any{
			"playbook": map[string]any{
				"from": auditStringMeta(oldContent),
				"to":   auditStringMeta(content),
			},
		},
	})
	if actorID == shared.BossMemberID {
		a.notifyProjectChangedToCoS(ctx, project, project, []string{"playbook"})
	}
	a.publish("playbook.updated", map[string]any{
		"projectId": projectID, "updatedAt": now, "content": content,
	})
	return projectID, content, now, nil
}
