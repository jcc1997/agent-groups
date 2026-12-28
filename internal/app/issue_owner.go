package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// ----- ownership projection -----

// describeIssueOwner computes the derived ownership/in-flight snapshot
// for one issue, loading the owner agent (if any) and the tasks through
// q (the store or an open transaction).
func (a *App) describeIssueOwner(ctx context.Context, q ports.Queries, req shared.Issue, tasks []shared.Task) (work.OwnerSnapshot, error) {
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

// decorateIssue fills the read projection for one issue whose
// tasks are already loaded.
func (a *App) decorateIssue(ctx context.Context, q ports.Queries, req shared.Issue, tasks []shared.Task) (shared.Issue, error) {
	pending, err := a.requests.PendingSnapshot(ctx, q)
	if err != nil {
		return shared.Issue{}, err
	}
	return a.decorateIssueWithPending(ctx, q, req, tasks, pending)
}

func (a *App) decorateIssueWithPending(ctx context.Context, q ports.Queries, req shared.Issue, tasks []shared.Task, pending pendingRequestSnapshot) (shared.Issue, error) {
	snap, err := a.describeIssueOwner(ctx, q, req, tasks)
	if err != nil {
		return shared.Issue{}, err
	}
	work.ApplyOwnerSnapshot(&req, snap)
	req.TaskTotal, req.TaskDone = issueTaskCounts(tasks)
	applyPendingRequest(&req, pending)
	return req, nil
}

// issueTaskCounts returns taskTotal/taskDone for an issue read model:
// taskTotal counts non-cancelled tasks; taskDone counts tasks with status done.
func issueTaskCounts(tasks []shared.Task) (total, done int) {
	for _, task := range tasks {
		if task.Status == shared.TaskCancelled {
			continue
		}
		total++
		if task.Status == shared.TaskDone {
			done++
		}
	}
	return total, done
}

// decorateIssues fills the ownership + in-flight + pending-request read
// projection for a list of issues (Boss list/detail, MCP project/issue reads).
func (a *App) decorateIssues(ctx context.Context, q ports.Queries, reqs []shared.Issue) ([]shared.Issue, error) {
	if len(reqs) == 0 {
		return reqs, nil
	}
	pending, err := a.requests.PendingSnapshot(ctx, q)
	if err != nil {
		return nil, err
	}
	return a.decorateIssuesWithPending(ctx, q, reqs, pending)
}

func (a *App) decorateIssuesWithPending(ctx context.Context, q ports.Queries, reqs []shared.Issue, pending pendingRequestSnapshot) ([]shared.Issue, error) {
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
	out := make([]shared.Issue, len(reqs))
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
		out[i].TaskTotal, out[i].TaskDone = issueTaskCounts(tasks)
		applyPendingRequest(&out[i], pending)
	}
	return out, nil
}

// decorateStoredIssue loads the issue's tasks and fills the
// ownership + in-flight read projection (used by create/update tool results).
func (a *App) decorateStoredIssue(ctx context.Context, req shared.Issue) (shared.Issue, error) {
	tasks, err := a.store.ListTasks(ctx, req.ID)
	if err != nil {
		return shared.Issue{}, err
	}
	return a.decorateIssue(ctx, a.store, req, tasks)
}

// ----- in-flight work guard (task/issue edits) -----

// checkIssueWorkGuard enforces the in-flight protection for non-owner
// leaders: while another active leader owns the issue and it is in flight
// (at least one in_progress task exists), non-owner leaders must not change
// the issue, create/update its tasks or start new work on it. The CoS is
// exempt under the 5.3 permission matrix (it may edit any issue regardless
// of in-flight work), as is the owner acting on their own issue; ownerRunning
// is informational only and never triggers this guard. Unowned and stale
// (left/archived owner) issues are not blocked here; Boss override goes
// through the Boss HTTP owner endpoint instead of these tools.
func (a *App) checkIssueWorkGuard(ctx context.Context, q ports.Queries, actor shared.Agent, req shared.Issue, action string) *shared.Error {
	if !work.IsProjectActor(actor.Role) {
		return nil
	}
	// 5.3 permission matrix: the CoS may edit any issue (content, priority,
	// owner, status) regardless of in-flight owner protection; that guard
	// only restricts non-owner leaders now.
	if actor.Role == shared.RoleCoS {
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
	snap, err := a.describeIssueOwner(ctx, q, req, tasks)
	if err != nil {
		return internal(err)
	}
	if snap.OwnerStatus != work.OwnerStatusActive || !snap.InFlight {
		return nil
	}
	return work.InFlightProtectedError(work.OwnerChange{
		IssueID:           req.ID,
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

// IssueOwnerBy performs an ownership claim/transfer/release for an
// authenticated agent (MCP issue_owner). PRD 5.3: assigning who an issue is
// given to is CoS-only (Boss uses HTTP override); leaders may only edit their
// own issue's Frame via issue_update.
func (a *App) IssueOwnerBy(ctx context.Context, actorID, issueID, action, ownerAgentID, reason string) (shared.IssueOwnerResult, error) {
	actor, err := loadAgent(ctx, a, actorID)
	if err != nil {
		return shared.IssueOwnerResult{}, err
	}
	if actor.Role != shared.RoleCoS {
		return shared.IssueOwnerResult{}, shared.ForbiddenTool("issue_owner is only allowed for the cos")
	}
	return a.IssueOwner(ctx, actor, issueID, action, ownerAgentID, reason)
}

// IssueOwner is the CoS ownership operation shared by the MCP tool and
// tests. It normalizes claim/transfer/release arguments; the CoS may change
// ownership regardless of in-flight work.
func (a *App) IssueOwner(ctx context.Context, actor shared.Agent, issueID, action, ownerAgentID, reason string) (shared.IssueOwnerResult, error) {
	if actor.Role != shared.RoleCoS {
		return shared.IssueOwnerResult{}, shared.ForbiddenTool("issue_owner is only allowed for the cos")
	}
	if strings.TrimSpace(issueID) == "" {
		return shared.IssueOwnerResult{}, shared.BadArg("issueId is required")
	}
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case work.OwnerActionClaim, work.OwnerActionTransfer, work.OwnerActionRelease:
	default:
		return shared.IssueOwnerResult{}, shared.BadArg("action must be claim, transfer, or release")
	}
	reason = strings.TrimSpace(reason)
	if verr := work.ValidateOwnerReason(reason); verr != nil {
		return shared.IssueOwnerResult{}, verr
	}
	target := strings.TrimSpace(ownerAgentID)
	switch action {
	case work.OwnerActionClaim:
		if target == "" {
			return shared.IssueOwnerResult{}, shared.BadArg("ownerAgentId is required when the cos claims an issue (target active leader)")
		}
	case work.OwnerActionTransfer:
		if target == "" {
			return shared.IssueOwnerResult{}, shared.BadArg("ownerAgentId is required for transfer")
		}
	case work.OwnerActionRelease:
		if target != "" {
			return shared.IssueOwnerResult{}, shared.BadArg("release takes no ownerAgentId; omit it or pass an empty string")
		}
	}
	return a.applyIssueOwnerChange(ctx, issueID, ownerChangeOptions{
		actorID:     actor.ID,
		actorRole:   actor.Role,
		action:      action,
		targetOwner: target,
		reason:      reason,
	})
}

// BossOverrideIssueOwner implements POST /api/v1/issues/{id}/owner:
// the authenticated Boss may assign/transfer/release ownership regardless of
// in-flight state, with required reason + scope and a full audit entry. The
// override sets the owner directly; it does not mint a bypass token.
func (a *App) BossOverrideIssueOwner(ctx context.Context, issueID string, in shared.IssueOwnerOverrideInput) (shared.IssueOwnerResult, error) {
	if strings.TrimSpace(issueID) == "" {
		return shared.IssueOwnerResult{}, shared.BadArg("issue id is required")
	}
	if in.OwnerAgentID == nil {
		return shared.IssueOwnerResult{}, shared.BadArg("ownerAgentId is required (pass an empty string to release ownership)")
	}
	target := strings.TrimSpace(*in.OwnerAgentID)
	reason := strings.TrimSpace(in.Reason)
	scope := strings.TrimSpace(in.Scope)
	if verr := work.ValidateOwnerOverride(reason, scope); verr != nil {
		return shared.IssueOwnerResult{}, verr
	}
	return a.applyIssueOwnerChange(ctx, issueID, ownerChangeOptions{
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

func (a *App) applyIssueOwnerChange(ctx context.Context, issueID string, opt ownerChangeOptions) (shared.IssueOwnerResult, error) {
	var result shared.IssueOwnerResult
	now := nowString()
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		req, found, err := q.GetIssue(ctx, issueID)
		if err != nil {
			return err
		}
		if !found {
			return shared.NotFound("issue not found")
		}
		tasks, err := q.ListTasks(ctx, issueID)
		if err != nil {
			return err
		}
		snap, err := a.describeIssueOwner(ctx, q, req, tasks)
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
			IssueID:           req.ID,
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
		// updated_at write, no audit row and no change to the issue.
		if target == prevOwner {
			projected := req
			work.ApplyOwnerSnapshot(&projected, snap)
			result = shared.IssueOwnerResult{
				Issue:                projected,
				PreviousOwnerAgentID: prevOwner,
				Changed:              false,
				Action:               ownerResultAction(opt),
			}
			return nil
		}

		if err := q.SetIssueOwner(ctx, req.ID, target, now); err != nil {
			return err
		}
		// Audit: actor_id = who, created_at = when, detail.from/to/reason (+
		// scope, prior owner state, in-flight context and whether it was a
		// Boss override). The target is the issue id.
		detail := map[string]any{
			"issueId":           req.ID,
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
		result = shared.IssueOwnerResult{
			Issue:                updated,
			PreviousOwnerAgentID: prevOwner,
			Changed:              true,
			Action:               ownerResultAction(opt),
		}
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.IssueOwnerResult{}, e
		}
		return shared.IssueOwnerResult{}, internal(err)
	}
	if opt.override && result.Changed {
		projectName := ""
		if p, _, perr := issueProjectAndPlaybook(ctx, a.store, result.Issue.ProjectID); perr == nil {
			projectName = p.Name
		}
		a.publish("issue.updated", map[string]any{
			"projectId": result.Issue.ProjectID, "issueId": result.Issue.ID, "action": "owner",
		})
		a.notifyIssueChangedByBoss(ctx, result.Issue, []string{"ownerAgentId"}, projectName, issueUpdateOptions{
			auditAction: "issue.owner.override",
		})
	}
	return result, nil
}

// BossIssueOwnerAudits returns the ownership audit trail for one
// issue (newest first), backing GET /issues/{id}/owner/audits.
func (a *App) BossIssueOwnerAudits(ctx context.Context, issueID string, limit int) ([]shared.IssueOwnerAudit, error) {
	if _, found, err := a.store.GetIssue(ctx, issueID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, mapNotFound("issue not found")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	list, err := a.store.ListIssueOwnerAudits(ctx, issueID, work.OwnerAuditActions(), limit)
	if err != nil {
		return nil, internal(err)
	}
	return list, nil
}
