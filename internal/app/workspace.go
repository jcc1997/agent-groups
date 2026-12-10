package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// ensureProjectRepo makes sure the project base repository exists (B2).
func (a *App) ensureProjectRepo(ctx context.Context, project shared.Project) error {
	if a.workspace == nil {
		return shared.InternalErr("workspace manager is not configured")
	}
	if !a.workspace.Available() {
		return shared.InternalErr("git binary not found in PATH; workspace requires git")
	}
	if _, _, err := a.workspace.EnsureRepo(ctx, project); err != nil {
		return shared.InternalErr("prepare project repo: " + err.Error())
	}
	return nil
}

// persistAgentWorkspace stores the worktree binding in the agent config JSON
// (agent_configs is the single config source, lead ruling Q9).
func (a *App) persistAgentWorkspace(ctx context.Context, agentID string, binding *shared.WorkspaceBinding) error {
	before, err := a.store.GetAgentConfig(ctx, agentID)
	if err != nil {
		return internal(err)
	}
	cfg, derr := agents.Decode(before)
	if derr != nil {
		return derr
	}
	cfg.Workspace = binding
	after := agents.Encode(cfg)
	now := nowString()
	if err := a.store.PutAgentConfig(ctx, agentID, string(after), "system", string(before), string(after), now); err != nil {
		return internal(err)
	}
	return nil
}

// ensureAgentWorkspace ensures the agent worktree for projectID and persists
// the binding. Empty projectID is a no-op.
func (a *App) ensureAgentWorkspace(ctx context.Context, agentID, projectID, baseBranch string) (*shared.WorkspaceBinding, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" || a.workspace == nil {
		return nil, nil
	}
	if !a.workspace.Available() {
		return nil, shared.InternalErr("git binary not found in PATH; workspace requires git")
	}
	project, found, err := a.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("workspace project not found: " + projectID)
	}
	if err := a.ensureProjectRepo(ctx, project); err != nil {
		return nil, err
	}
	if baseBranch == "" {
		baseBranch = strings.TrimSpace(project.DefaultBranch)
	}
	path, _, err := a.workspace.EnsureWorktree(ctx, projectID, agentID, baseBranch)
	if err != nil {
		return nil, shared.InternalErr("create agent worktree: " + err.Error())
	}
	binding := &shared.WorkspaceBinding{ProjectID: projectID, Path: path, Branch: a.workspace.BranchName(agentID)}
	if err := a.persistAgentWorkspace(ctx, agentID, binding); err != nil {
		return nil, err
	}
	return binding, nil
}

// ensureAgentWorkspaceForStart prepares the worktree before Spawn: the agent's
// effective defaultProjectId decides the project (runtime cwd = worktree).
func (a *App) ensureAgentWorkspaceForStart(ctx context.Context, agent shared.Agent) (*shared.WorkspaceBinding, error) {
	eff, selfCfg, _, derr := a.effectiveConfigFor(ctx, agent)
	if derr != nil {
		return nil, derr
	}
	projectID := strings.TrimSpace(eff.DefaultProjectID)
	if projectID == "" {
		return nil, nil
	}
	// Reuse an existing binding for the same project when the worktree is still
	// present; otherwise (re)create it.
	if selfCfg.Workspace != nil && selfCfg.Workspace.ProjectID == projectID && a.workspace != nil &&
		a.workspace.BindingExists(projectID, agent.ID) {
		return selfCfg.Workspace, nil
	}
	return a.ensureAgentWorkspace(ctx, agent.ID, projectID, "")
}

// AgentWorkspace returns the persisted worktree binding for read APIs.
func (a *App) AgentWorkspace(ctx context.Context, agentID string) (*shared.WorkspaceBinding, error) {
	cfg, derr := a.loadAgentConfig(ctx, agentID)
	if derr != nil {
		return nil, derr
	}
	return cfg.Workspace, nil
}

// ensureTaskOwnerWorkspace creates/switches the owner's worktree to the task's
// requirement project (affects the next agent turn/spawn; B2 lead ruling).
func (a *App) ensureTaskOwnerWorkspace(ctx context.Context, ownerAgentID, requirementID string) *shared.WorkspaceBinding {
	if ownerAgentID == "" || a.workspace == nil {
		return nil
	}
	req, found, err := a.store.GetRequirement(ctx, requirementID)
	if err != nil || !found {
		return nil
	}
	binding, werr := a.ensureAgentWorkspace(ctx, ownerAgentID, req.ProjectID, "")
	if werr != nil {
		a.log.Warn("ensure task owner workspace failed", "agentId", ownerAgentID, "projectId", req.ProjectID, "error", werr)
		return nil
	}
	return binding
}

// WorktreeInfoForAgent returns binding path/branch for detail APIs.
func (a *App) worktreeProjection(ctx context.Context, agent shared.Agent) (*shared.WorkspaceBinding, string, string) {
	cfg, derr := a.loadAgentConfig(ctx, agent.ID)
	if derr != nil || cfg.Workspace == nil {
		return nil, "", ""
	}
	if a.workspace != nil && !a.workspace.BindingExists(cfg.Workspace.ProjectID, agent.ID) {
		// Path no longer exists: keep the recorded binding visible but mark path as is.
		return cfg.Workspace, cfg.Workspace.Path, cfg.Workspace.Branch
	}
	return cfg.Workspace, cfg.Workspace.Path, cfg.Workspace.Branch
}

var _ = json.Marshal
