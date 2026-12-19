package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// ----- task-truth read projection (derived flags; never persisted) -----

func taskOwnerMap(ctx context.Context, q ports.Queries) (map[string]shared.Agent, error) {
	list, err := q.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]shared.Agent, len(list))
	for _, ag := range list {
		out[ag.ID] = ag
	}
	return out, nil
}

func decorateTaskRecord(reqStatus string, task shared.Task, owners map[string]shared.Agent) shared.Task {
	var (
		owner shared.Agent
		found bool
	)
	if task.OwnerAgentID != "" {
		owner, found = owners[task.OwnerAgentID]
	}
	work.ApplyTaskTruth(&task, work.DescribeTask(reqStatus, task, owner, found))
	return task
}

// decorateTask fills the derived task-truth flags for one task given its
// requirement. Callers that already loaded the tasks' requirement pass it in.
func (a *App) decorateTask(ctx context.Context, q ports.Queries, req shared.Requirement, task shared.Task) (shared.Task, error) {
	owners := map[string]shared.Agent{}
	if task.OwnerAgentID != "" {
		ag, found, err := q.GetAgent(ctx, task.OwnerAgentID)
		if err != nil {
			return shared.Task{}, err
		}
		if found {
			owners[ag.ID] = ag
		}
	}
	return decorateTaskRecord(req.Status, task, owners), nil
}

// decorateTasks fills task-truth flags for a requirement's tasks.
func (a *App) decorateTasks(ctx context.Context, q ports.Queries, req shared.Requirement, tasks []shared.Task) ([]shared.Task, error) {
	if len(tasks) == 0 {
		return tasks, nil
	}
	owners, err := taskOwnerMap(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]shared.Task, len(tasks))
	for i, task := range tasks {
		out[i] = decorateTaskRecord(req.Status, task, owners)
	}
	return out, nil
}

// decorateTaskByID fills task-truth flags for one task, loading its
// requirement status and owner agent when the caller has not loaded them.
func (a *App) decorateTaskByID(ctx context.Context, q ports.Queries, task shared.Task) (shared.Task, error) {
	status := ""
	if req, found, err := q.GetRequirement(ctx, task.RequirementID); err != nil {
		return shared.Task{}, err
	} else if found {
		status = req.Status
	}
	owners := map[string]shared.Agent{}
	if task.OwnerAgentID != "" {
		if ag, found, err := q.GetAgent(ctx, task.OwnerAgentID); err != nil {
			return shared.Task{}, err
		} else if found {
			owners[ag.ID] = ag
		}
	}
	return decorateTaskRecord(status, task, owners), nil
}

// decorateTaskListAcrossRequirements fills task-truth flags for tasks that
// may belong to different requirements (Boss ?assigneeAgentId= list).
func (a *App) decorateTaskListAcrossRequirements(ctx context.Context, q ports.Queries, tasks []shared.Task) ([]shared.Task, error) {
	if len(tasks) == 0 {
		return tasks, nil
	}
	owners, err := taskOwnerMap(ctx, q)
	if err != nil {
		return nil, err
	}
	reqStatus := map[string]string{}
	out := make([]shared.Task, len(tasks))
	for i, task := range tasks {
		status, cached := reqStatus[task.RequirementID]
		if !cached {
			if req, found, rerr := q.GetRequirement(ctx, task.RequirementID); rerr != nil {
				return nil, rerr
			} else if found {
				status = req.Status
			}
			reqStatus[task.RequirementID] = status
		}
		out[i] = decorateTaskRecord(status, task, owners)
	}
	return out, nil
}

// BossFlaggedTasks implements GET /api/v1/tasks/stale: every task carrying a
// task-truth flag worth attention (stale, awaitingAcceptance, or a non-terminal
// unowned task), with the derived flags filled in.
func (a *App) BossFlaggedTasks(ctx context.Context) ([]shared.Task, error) {
	projects, err := a.store.ListProjects(ctx)
	if err != nil {
		return nil, internal(err)
	}
	out := []shared.Task{}
	for _, project := range projects {
		reqs, rerr := a.store.ListRequirements(ctx, project.ID)
		if rerr != nil {
			return nil, internal(rerr)
		}
		for _, req := range reqs {
			tasks, terr := a.store.ListTasks(ctx, req.ID)
			if terr != nil {
				return nil, internal(terr)
			}
			decorated, derr := a.decorateTasks(ctx, a.store, req, tasks)
			if derr != nil {
				return nil, internal(derr)
			}
			for _, task := range decorated {
				if task.Stale || task.AwaitingAcceptance || (task.Unowned && !work.IsTerminalTaskStatus(task.Status)) {
					out = append(out, task)
				}
			}
		}
	}
	return out, nil
}

// ----- explicit audited task reconciliation -----

// BossReconcileRequirementTasks implements POST
// /api/v1/requirements/{id}/tasks/reconcile. It is the explicit audited path
// to clean legacy/stale task rows without silently rewriting history on read:
//   - accepted/closed requirement: open linked tasks converge to done;
//   - cancelled requirement: open linked tasks converge to cancelled;
//   - otherwise: only stale in_progress tasks (unowned or owner not runnable)
//     reset to backlog (nobody is working them; inFlight becomes false).
//
// Every non-dry-run call requires a reason and writes a
// requirement.tasks.reconcile audit row plus one task.status row per changed
// task (detail.auto=true, detail.source="reconcile"). dryRun plans without
// writing. No requirement owner/title/acceptance or task owner/history is
// changed, and no agent is started/reassigned.
func (a *App) BossReconcileRequirementTasks(ctx context.Context, requirementID string, in shared.TaskReconcileInput) (shared.TaskReconcileResult, error) {
	reqID := strings.TrimSpace(requirementID)
	if reqID == "" {
		return shared.TaskReconcileResult{}, shared.BadArg("requirement id is required")
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) > 2000 {
		return shared.TaskReconcileResult{}, shared.BadArg("reason is too long (max 2000)")
	}
	if !in.DryRun && reason == "" {
		return shared.TaskReconcileResult{}, shared.BadArg("reason is required for explicit task reconciliation (audited)").
			WithHint("pass {\"reason\":\"why these tasks are being reconciled\"}; dryRun:true plans without writing")
	}

	now := nowString()
	var (
		req     shared.Requirement
		tasks   []shared.Task
		changes []shared.TaskReconcileChange
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		var (
			found bool
			gerr  error
		)
		req, found, gerr = q.GetRequirement(ctx, reqID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("requirement not found")
		}
		tasks, gerr = q.ListTasks(ctx, reqID)
		if gerr != nil {
			return gerr
		}
		owners := map[string]shared.Agent{}
		getOwner := func(id string) (shared.Agent, bool, error) {
			if id == "" {
				return shared.Agent{}, false, nil
			}
			if ag, ok := owners[id]; ok {
				return ag, true, nil
			}
			ag, ok, oerr := q.GetAgent(ctx, id)
			if oerr != nil {
				return shared.Agent{}, false, oerr
			}
			if ok {
				owners[id] = ag
			}
			return ag, ok, nil
		}
		target := work.ConvergenceTarget(req.Status)
		changes = make([]shared.TaskReconcileChange, 0)
		for i := range tasks {
			task := tasks[i]
			from := task.Status
			if work.IsTerminalTaskStatus(from) {
				continue
			}
			to := ""
			why := ""
			if target != "" {
				to = target
				why = "requirement " + req.Status + ": converge open task to " + target
			} else if from == shared.TaskInProgress {
				owner, ownerFound, oerr := getOwner(task.OwnerAgentID)
				if oerr != nil {
					return oerr
				}
				if work.StaleInProgress(task, owner, ownerFound) {
					to = shared.TaskBacklog
					why = "stale in_progress: no runnable owner, reset to backlog"
				}
			}
			if to == "" || to == from {
				continue
			}
			changes = append(changes, shared.TaskReconcileChange{
				TaskID: task.ID, Title: task.Title, From: from, To: to, Reason: why,
			})
			if in.DryRun {
				continue
			}
			task.Status = to
			task.UpdatedAt = now
			if uerr := q.UpdateTask(ctx, task); uerr != nil {
				return uerr
			}
			if aerr := a.auditWith(ctx, q, shared.BossMemberID, "task.status", task.ID, "", "", map[string]any{
				"status": to, "fromStatus": from, "reason": why, "auto": true, "source": "reconcile",
				"requirementId": req.ID, "requirementStatus": req.Status,
			}); aerr != nil {
				return aerr
			}
			tasks[i] = task
		}
		if in.DryRun {
			return nil
		}
		return a.auditWith(ctx, q, shared.BossMemberID, "requirement.tasks.reconcile", req.ID, "", "", map[string]any{
			"requirementId": req.ID, "requirementStatus": req.Status, "reason": reason,
			"changes": changes, "changedCount": len(changes), "dryRun": false,
			"autoRestart": false, "autoReassign": false,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.TaskReconcileResult{}, e
		}
		return shared.TaskReconcileResult{}, internal(err)
	}
	decoratedReq, derr := a.decorateStoredRequirement(ctx, req)
	if derr != nil {
		return shared.TaskReconcileResult{}, internal(derr)
	}
	decoratedTasks, derr := a.decorateTasks(ctx, a.store, req, tasks)
	if derr != nil {
		return shared.TaskReconcileResult{}, internal(derr)
	}
	return shared.TaskReconcileResult{
		Requirement: decoratedReq,
		Tasks:       decoratedTasks,
		Changed:     changes,
		DryRun:      in.DryRun,
	}, nil
}

// convergeRequirementTasksTx converges open linked tasks to the terminal task
// status implied by req.Status inside an open transaction (acceptance
// approved, requirement cancelled). It writes one task.status audit row per
// changed task (detail.auto=true, detail.source=source) and a summary
// requirement.tasks.converged row when anything changed. Nothing happens for
// non-terminal requirement statuses (e.g. rejection reopens for rework).
func (a *App) convergeRequirementTasksTx(ctx context.Context, q ports.Queries, req shared.Requirement, actorID, source, now string) ([]shared.TaskReconcileChange, error) {
	target := work.ConvergenceTarget(req.Status)
	if target == "" {
		return nil, nil
	}
	tasks, err := q.ListTasks(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	changes := make([]shared.TaskReconcileChange, 0)
	for _, task := range tasks {
		from := task.Status
		if work.IsTerminalTaskStatus(from) {
			continue
		}
		task.Status = target
		task.UpdatedAt = now
		if err := q.UpdateTask(ctx, task); err != nil {
			return nil, err
		}
		why := "requirement " + req.Status + ": converge open task to " + target
		changes = append(changes, shared.TaskReconcileChange{
			TaskID: task.ID, Title: task.Title, From: from, To: target, Reason: why,
		})
		if err := a.auditWith(ctx, q, actorID, "task.status", task.ID, "", "", map[string]any{
			"status": target, "fromStatus": from, "reason": why, "auto": true, "source": source,
			"requirementId": req.ID, "requirementStatus": req.Status,
		}); err != nil {
			return nil, err
		}
	}
	if len(changes) > 0 {
		if err := a.auditWith(ctx, q, actorID, "requirement.tasks.converged", req.ID, "", "", map[string]any{
			"requirementId": req.ID, "requirementStatus": req.Status, "toStatus": target,
			"changes": changes, "changedCount": len(changes), "source": source, "auto": true,
		}); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// ----- runnable task-owner rejection -----

// taskOwnerRunnableError is the explicit error for assigning a task to a
// missing or non-runnable agent. No assignment is stored and no agent is
// started when it is returned.
func taskOwnerRunnableError(ownerID, ownerName string, owner shared.Agent, found bool) *shared.Error {
	if !found || ownerID == "" {
		return &shared.Error{
			Code:    shared.CodeNotFound,
			Message: "task owner agent not found: " + ownerID,
			Hint:    "task was not assigned: start/wake the agent first or assign it to another runnable niuma (idle/running/starting/stalled); no auto-restart or auto-reassign was attempted",
			Details: map[string]any{
				"ownerAgentId": ownerID, "ownerStatus": "missing", "runnable": false,
				"assigned": false, "autoRestart": false, "autoReassign": false,
			},
		}
	}
	msg := "task owner is not runnable: " + ownerName + " (" + ownerID + ") is " + owner.Status
	hint := "task was not assigned: start/wake " + ownerName + " first (Secretary/Boss `agent_start` or UI), then retry task_assign, or assign to another runnable niuma (idle/running/starting/stalled); no auto-restart or auto-reassign was attempted"
	return &shared.Error{
		Code:    shared.CodeConflict,
		Message: msg,
		Hint:    hint,
		Details: map[string]any{
			"ownerAgentId": ownerID, "ownerName": ownerName, "ownerStatus": owner.Status,
			"runnable": false, "assigned": false, "autoRestart": false, "autoReassign": false,
		},
	}
}

// rejectTaskOwner writes the audited rejection + log for a non-runnable task
// owner target and returns the structured error to the caller. target is the
// task id (or requirement id for a rejected task_create). source identifies
// the tool (task_assign/task_update/task_create).
func (a *App) rejectTaskOwner(ctx context.Context, actorID, target, taskID, requirementID, ownerID string, owner shared.Agent, found bool, source string) *shared.Error {
	err := taskOwnerRunnableError(ownerID, owner.Name, owner, found)
	detail := map[string]any{
		"taskId": taskID, "requirementId": requirementID, "ownerAgentId": ownerID,
		"runnable": false, "assigned": false, "reason": err.Message, "errorCode": err.Code,
		"source": source, "autoRestart": false, "autoReassign": false,
	}
	if found {
		detail["ownerName"] = owner.Name
		detail["ownerStatus"] = owner.Status
	} else {
		detail["ownerStatus"] = "missing"
	}
	a.audit(ctx, a.store, actorID, "task.assign.rejected", target, detail)
	a.log.Warn("task assignment rejected: owner not runnable",
		"actorId", actorID, "source", source, "taskId", taskID, "requirementId", requirementID,
		"ownerAgentId", ownerID, "ownerStatus", detail["ownerStatus"], "reason", err.Message)
	return err
}
