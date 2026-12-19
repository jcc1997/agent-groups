package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// ----- ownership projection -----

// describeRequirementOwner computes the derived ownership/in-flight snapshot
// for one requirement, loading the owner agent (if any) and the tasks through
// q (the store or an open transaction).
func (a *App) describeRequirementOwner(ctx context.Context, q ports.Queries, req shared.Requirement, tasks []shared.Task) (work.OwnerSnapshot, error) {
	var (
		owner shared.Agent
		found bool
	)
	ownerID := strings.TrimSpace(req.OwnerAgentID)
	if ownerID != "" {
		ag, ok, err := q.GetAgent(ctx, ownerID)
		if err != nil {
			return work.OwnerSnapshot{}, err
		}
		owner, found = ag, ok
	}
	return work.DescribeOwner(ownerID, owner, found, tasks), nil
}

// decorateRequirement fills the read projection for one requirement whose
// tasks are already loaded.
func (a *App) decorateRequirement(ctx context.Context, q ports.Queries, req shared.Requirement, tasks []shared.Task) (shared.Requirement, error) {
	snap, err := a.describeRequirementOwner(ctx, q, req, tasks)
	if err != nil {
		return shared.Requirement{}, err
	}
	work.ApplyOwnerSnapshot(&req, snap)
	return req, nil
}

// decorateRequirements fills the ownership + in-flight read projection for a
// list of requirements (Boss list/detail, MCP project/requirement reads).
func (a *App) decorateRequirements(ctx context.Context, q ports.Queries, reqs []shared.Requirement) ([]shared.Requirement, error) {
	if len(reqs) == 0 {
		return reqs, nil
	}
	agents, err := q.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]shared.Agent, len(agents))
	for _, ag := range agents {
		byID[ag.ID] = ag
	}
	out := make([]shared.Requirement, len(reqs))
	for i, req := range reqs {
		tasks, err := q.ListTasks(ctx, req.ID)
		if err != nil {
			return nil, err
		}
		ownerID := strings.TrimSpace(req.OwnerAgentID)
		owner, found := byID[ownerID]
		snap := work.DescribeOwner(ownerID, owner, found && ownerID != "", tasks)
		out[i] = req
		work.ApplyOwnerSnapshot(&out[i], snap)
	}
	return out, nil
}

// decorateStoredRequirement loads the requirement's tasks and fills the
// ownership + in-flight read projection (used by create/update tool results).
func (a *App) decorateStoredRequirement(ctx context.Context, req shared.Requirement) (shared.Requirement, error) {
	tasks, err := a.store.ListTasks(ctx, req.ID)
	if err != nil {
		return shared.Requirement{}, err
	}
	return a.decorateRequirement(ctx, a.store, req, tasks)
}

// ----- in-flight work guard (task/requirement edits) -----

// checkRequirementWorkGuard enforces the in-flight protection for project
// actors (leaders and the secretary) other than the owner: while another
// active leader owns the requirement and it is in flight (at least one
// in_progress task exists), non-owner actors must not change the requirement,
// create/update its tasks or start new work on it. ownerRunning is
// informational only and never triggers this guard. The owner acting on their
// own requirement is always allowed; unowned and stale (left/archived owner)
// requirements are not blocked here; Boss override goes through the Boss HTTP
// owner endpoint instead of these tools.
func (a *App) checkRequirementWorkGuard(ctx context.Context, q ports.Queries, actor shared.Agent, req shared.Requirement, action string) *shared.Error {
	if !work.IsProjectActor(actor.Role) {
		return nil
	}
	ownerID := strings.TrimSpace(req.OwnerAgentID)
	if ownerID == "" || ownerID == actor.ID {
		return nil
	}
	tasks, err := q.ListTasks(ctx, req.ID)
	if err != nil {
		return internal(err)
	}
	snap, err := a.describeRequirementOwner(ctx, q, req, tasks)
	if err != nil {
		return internal(err)
	}
	if snap.OwnerStatus != work.OwnerStatusActive || !snap.InFlight {
		return nil
	}
	return work.InFlightProtectedError(work.OwnerChange{
		RequirementID:     req.ID,
		ActorID:           actor.ID,
		ActorRole:         actor.Role,
		Action:            action,
		CurrentOwnerID:    ownerID,
		CurrentOwnerName:  snap.OwnerName,
		CurrentOwnerState: snap.OwnerStatus,
		InFlight:          snap.InFlight,
		OwnerRunning:      snap.OwnerRunning,
		InFlightTaskIDs:   snap.InFlightTaskIDs,
		InFlightTaskCount: snap.InFlightTaskCount,
	})
}

// ----- ownership operations -----

type ownerChangeOptions struct {
	actorID     string
	actorRole   string
	action      string
	targetOwner string
	reason      string
	scope       string
	override    bool
}

// RequirementOwnerBy performs an ownership claim/transfer/release for an
// authenticated agent (MCP requirement_owner).
func (a *App) RequirementOwnerBy(ctx context.Context, actorID, requirementID, action, ownerAgentID, reason string) (shared.RequirementOwnerResult, error) {
	actor, err := loadAgent(ctx, a, actorID)
	if err != nil {
		return shared.RequirementOwnerResult{}, err
	}
	if !work.IsProjectActor(actor.Role) {
		return shared.RequirementOwnerResult{}, shared.ForbiddenTool("requirement_owner is only allowed for leaders and the secretary")
	}
	return a.RequirementOwner(ctx, actor, requirementID, action, ownerAgentID, reason)
}

// RequirementOwner is the agent-facing ownership operation shared by the MCP
// tool and tests. It normalizes claim/transfer/release arguments; permission
// and in-flight protection live in work.AuthorizeOwnerChange.
func (a *App) RequirementOwner(ctx context.Context, actor shared.Agent, requirementID, action, ownerAgentID, reason string) (shared.RequirementOwnerResult, error) {
	if strings.TrimSpace(requirementID) == "" {
		return shared.RequirementOwnerResult{}, shared.BadArg("requirementId is required")
	}
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case work.OwnerActionClaim, work.OwnerActionTransfer, work.OwnerActionRelease:
	default:
		return shared.RequirementOwnerResult{}, shared.BadArg("action must be claim, transfer, or release")
	}
	reason = strings.TrimSpace(reason)
	if verr := work.ValidateOwnerReason(reason); verr != nil {
		return shared.RequirementOwnerResult{}, verr
	}
	target := strings.TrimSpace(ownerAgentID)
	switch action {
	case work.OwnerActionClaim:
		if actor.Role == shared.RoleLeader {
			if target == "" {
				target = actor.ID
			}
			// A leader claiming for another leader is rejected by
			// AuthorizeOwnerChange with an actionable message.
		} else if target == "" {
			return shared.RequirementOwnerResult{}, shared.BadArg("ownerAgentId is required when the secretary claims a requirement (target active leader)")
		}
	case work.OwnerActionTransfer:
		if target == "" {
			return shared.RequirementOwnerResult{}, shared.BadArg("ownerAgentId is required for transfer")
		}
	case work.OwnerActionRelease:
		if target != "" {
			return shared.RequirementOwnerResult{}, shared.BadArg("release takes no ownerAgentId; omit it or pass an empty string")
		}
	}
	return a.applyRequirementOwnerChange(ctx, requirementID, ownerChangeOptions{
		actorID:     actor.ID,
		actorRole:   actor.Role,
		action:      action,
		targetOwner: target,
		reason:      reason,
	})
}

// BossOverrideRequirementOwner implements POST /api/v1/requirements/{id}/owner:
// the authenticated Boss may assign/transfer/release ownership regardless of
// in-flight state, with required reason + scope and a full audit entry. The
// override sets the owner directly; it does not mint a bypass token.
func (a *App) BossOverrideRequirementOwner(ctx context.Context, requirementID string, in shared.RequirementOwnerOverrideInput) (shared.RequirementOwnerResult, error) {
	if strings.TrimSpace(requirementID) == "" {
		return shared.RequirementOwnerResult{}, shared.BadArg("requirement id is required")
	}
	if in.OwnerAgentID == nil {
		return shared.RequirementOwnerResult{}, shared.BadArg("ownerAgentId is required (pass an empty string to release ownership)")
	}
	target := strings.TrimSpace(*in.OwnerAgentID)
	reason := strings.TrimSpace(in.Reason)
	scope := strings.TrimSpace(in.Scope)
	if verr := work.ValidateOwnerOverride(reason, scope); verr != nil {
		return shared.RequirementOwnerResult{}, verr
	}
	return a.applyRequirementOwnerChange(ctx, requirementID, ownerChangeOptions{
		actorID:     shared.BossMemberID,
		actorRole:   shared.RoleBoss,
		action:      work.OwnerActionOverride,
		targetOwner: target,
		reason:      reason,
		scope:       scope,
		override:    true,
	})
}

func ownerResultAction(opt ownerChangeOptions) string {
	if opt.override {
		return work.OwnerActionOverride
	}
	return opt.action
}

func (a *App) applyRequirementOwnerChange(ctx context.Context, requirementID string, opt ownerChangeOptions) (shared.RequirementOwnerResult, error) {
	var result shared.RequirementOwnerResult
	now := nowString()
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		req, found, err := q.GetRequirement(ctx, requirementID)
		if err != nil {
			return err
		}
		if !found {
			return shared.NotFound("requirement not found")
		}
		tasks, err := q.ListTasks(ctx, requirementID)
		if err != nil {
			return err
		}
		snap, err := a.describeRequirementOwner(ctx, q, req, tasks)
		if err != nil {
			return err
		}
		prevOwner := strings.TrimSpace(req.OwnerAgentID)
		target := strings.TrimSpace(opt.targetOwner)

		// Any new owner must be an active (existing, non-archived) leader;
		// release is the empty target.
		var (
			targetAgent shared.Agent
			targetFound bool
		)
		if target != "" {
			ag, ok, gerr := q.GetAgent(ctx, target)
			if gerr != nil {
				return gerr
			}
			if !ok {
				return shared.NotFound("owner agent not found")
			}
			if ag.Role != shared.RoleLeader || ag.Status == shared.AgentArchived {
				return shared.BadArg("ownerAgentId must be an active (non-archived) leader")
			}
			targetAgent, targetFound = ag, true
		}

		if aerr := work.AuthorizeOwnerChange(work.OwnerChange{
			RequirementID:     req.ID,
			ActorID:           opt.actorID,
			ActorRole:         opt.actorRole,
			Action:            opt.action,
			CurrentOwnerID:    prevOwner,
			CurrentOwnerName:  snap.OwnerName,
			CurrentOwnerState: snap.OwnerStatus,
			InFlight:          snap.InFlight,
			OwnerRunning:      snap.OwnerRunning,
			InFlightTaskIDs:   snap.InFlightTaskIDs,
			InFlightTaskCount: snap.InFlightTaskCount,
			TargetOwnerID:     target,
			Reason:            opt.reason,
			Scope:             opt.scope,
			Override:          opt.override,
		}); aerr != nil {
			return aerr
		}

		// Idempotent no-op (requested owner is already current): no
		// updated_at write, no audit row and no change to the requirement.
		if target == prevOwner {
			projected := req
			work.ApplyOwnerSnapshot(&projected, snap)
			result = shared.RequirementOwnerResult{
				Requirement:          projected,
				PreviousOwnerAgentID: prevOwner,
				Changed:              false,
				Action:               ownerResultAction(opt),
			}
			return nil
		}

		if err := q.SetRequirementOwner(ctx, req.ID, target, now); err != nil {
			return err
		}
		// Audit: actor_id = who, created_at = when, detail.from/to/reason (+
		// scope, prior owner state, in-flight context and whether it was a
		// Boss override). The target is the requirement id.
		detail := map[string]any{
			"requirementId":     req.ID,
			"from":              prevOwner,
			"to":                target,
			"fromOwnerStatus":   snap.OwnerStatus,
			"reason":            opt.reason,
			"scope":             opt.scope,
			"override":          opt.override,
			"inFlight":          snap.InFlight,
			"ownerRunning":      snap.OwnerRunning,
			"inFlightTaskIds":   snap.InFlightTaskIDs,
			"inFlightTaskCount": snap.InFlightTaskCount,
			"actorRole":         opt.actorRole,
			"action":            opt.action,
		}
		if err := a.auditWith(ctx, q, opt.actorID, work.AuditActionFor(opt.action, opt.override), req.ID, "", "", detail); err != nil {
			return err
		}

		updated := req
		updated.OwnerAgentID = target
		updated.UpdatedAt = now
		work.ApplyOwnerSnapshot(&updated, work.DescribeOwner(target, targetAgent, targetFound, tasks))
		result = shared.RequirementOwnerResult{
			Requirement:          updated,
			PreviousOwnerAgentID: prevOwner,
			Changed:              true,
			Action:               ownerResultAction(opt),
		}
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.RequirementOwnerResult{}, e
		}
		return shared.RequirementOwnerResult{}, internal(err)
	}
	return result, nil
}

// BossRequirementOwnerAudits returns the ownership audit trail for one
// requirement (newest first), backing GET /requirements/{id}/owner/audits.
func (a *App) BossRequirementOwnerAudits(ctx context.Context, requirementID string, limit int) ([]shared.RequirementOwnerAudit, error) {
	if _, found, err := a.store.GetRequirement(ctx, requirementID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("requirement not found")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	list, err := a.store.ListRequirementOwnerAudits(ctx, requirementID, work.OwnerAuditActions(), limit)
	if err != nil {
		return nil, internal(err)
	}
	return list, nil
}
