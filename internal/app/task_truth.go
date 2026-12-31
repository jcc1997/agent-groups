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
	if len(task.DependsOnIDs) == 0 {
		task.DependsOnIDs = work.ParseDependsOnIDs(task.DependsOn)
	}
	var (
		owner shared.Agent
		found bool
	)
	if task.OwnerAgentID != "" {
		owner, found = owners[task.OwnerAgentID]
	}
	// Dispatch anchor reply pointer (derived; empty for legacy tasks without
	// an anchor — never blocking).
	task.HandbackReplyHint = ""
	if root := strings.TrimSpace(task.ThreadRootID); root != "" {
		task.HandbackReplyHint = "room_say reply_to=" + root
	}
	work.ApplyTaskTruth(&task, work.DescribeTask(reqStatus, task, owner, found))
	return task
}

// decorateTask fills the derived task-truth flags for one task given its
// issue. Callers that already loaded the tasks' issue pass it in.
func (a *App) decorateTask(ctx context.Context, q ports.Queries, req shared.Issue, task shared.Task) (shared.Task, error) {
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
	out := decorateTaskRecord(req.Status, task, owners)
	if err := a.applyPendingHandbackToTask(ctx, q, req, &out); err != nil {
		return shared.Task{}, err
	}
	return out, nil
}

// decorateTasks fills task-truth flags for an issue's tasks.
func (a *App) decorateTasks(ctx context.Context, q ports.Queries, req shared.Issue, tasks []shared.Task) ([]shared.Task, error) {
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
	if err := a.applyPendingHandbacksToTasks(ctx, q, req, out); err != nil {
		return nil, err
	}
	return out, nil
}

// decorateTaskByID fills task-truth flags for one task, loading its
// issue status and owner agent when the caller has not loaded them.
func (a *App) decorateTaskByID(ctx context.Context, q ports.Queries, task shared.Task) (shared.Task, error) {
	var (
		issue shared.Issue
		found bool
	)
	if loaded, ok, err := q.GetIssue(ctx, task.IssueID); err != nil {
		return shared.Task{}, err
	} else if ok {
		issue = loaded
		found = true
	}
	owners := map[string]shared.Agent{}
	if task.OwnerAgentID != "" {
		if ag, found, err := q.GetAgent(ctx, task.OwnerAgentID); err != nil {
			return shared.Task{}, err
		} else if found {
			owners[ag.ID] = ag
		}
	}
	status := ""
	if found {
		status = issue.Status
	}
	out := decorateTaskRecord(status, task, owners)
	if err := a.applyPendingHandbackToTask(ctx, q, issue, &out); err != nil {
		return shared.Task{}, err
	}
	return out, nil
}

// decorateTaskListAcrossIssues fills task-truth flags for tasks that
// may belong to different issues (Boss ?assigneeAgentId= list).
func (a *App) decorateTaskListAcrossIssues(ctx context.Context, q ports.Queries, tasks []shared.Task) ([]shared.Task, error) {
	if len(tasks) == 0 {
		return tasks, nil
	}
	owners, err := taskOwnerMap(ctx, q)
	if err != nil {
		return nil, err
	}
	issues := map[string]shared.Issue{}
	out := make([]shared.Task, len(tasks))
	for i, task := range tasks {
		req, cached := issues[task.IssueID]
		if !cached {
			if loaded, found, rerr := q.GetIssue(ctx, task.IssueID); rerr != nil {
				return nil, rerr
			} else if found {
				req = loaded
			}
			issues[task.IssueID] = req
		}
		out[i] = decorateTaskRecord(req.Status, task, owners)
		if err := a.applyPendingHandbackToTask(ctx, q, req, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// applyPendingHandbackToTask fills Task.PendingHandback for one task using the
// issue context; applyPendingHandbacksToTasks does the same for a batch with a
// single pending snapshot read.
func (a *App) applyPendingHandbackToTask(ctx context.Context, q ports.Queries, req shared.Issue, task *shared.Task) error {
	snap, err := a.requests.PendingSnapshot(ctx, q)
	if err != nil {
		return err
	}
	applyPendingHandback(task, snap, req.Status, req.ArchivedAt)
	return nil
}

func (a *App) applyPendingHandbacksToTasks(ctx context.Context, q ports.Queries, req shared.Issue, tasks []shared.Task) error {
	snap, err := a.requests.PendingSnapshot(ctx, q)
	if err != nil {
		return err
	}
	for i := range tasks {
		applyPendingHandback(&tasks[i], snap, req.Status, req.ArchivedAt)
	}
	return nil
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
		reqs, rerr := a.store.ListIssues(ctx, project.ID)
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

// BossReconcileIssueTasks implements POST
// /api/v1/issues/{id}/tasks/reconcile. It is the explicit audited path
// to clean legacy/stale task rows without silently rewriting history on read:
//   - accepted/closed issue: open linked tasks converge to done;
//   - cancelled issue: open linked tasks converge to cancelled;
//   - otherwise: only stale in_progress tasks (unowned or owner not runnable)
//     reset to backlog (nobody is working them; inFlight becomes false).
//
// Every non-dry-run call requires a reason and writes a
// issue.tasks.reconcile audit row plus one task.status row per changed
// task (detail.auto=true, detail.source="reconcile"). dryRun plans without
// writing. No issue owner/title/acceptance or task owner/history is
// changed, and no agent is started/reassigned.
func (a *App) BossReconcileIssueTasks(ctx context.Context, issueID string, in shared.TaskReconcileInput) (shared.TaskReconcileResult, error) {
	reqID := strings.TrimSpace(issueID)
	if reqID == "" {
		return shared.TaskReconcileResult{}, shared.BadArg("issue id is required")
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
		req                 shared.Issue
		tasks               []shared.Task
		changes             []shared.TaskReconcileChange
		withdrawnRequestIDs []string
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		var (
			found bool
			gerr  error
		)
		req, found, gerr = q.GetIssue(ctx, reqID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("issue not found")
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
		cancelledTaskIDs := make([]string, 0)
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
				why = "issue " + req.Status + ": converge open task to " + target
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
				"issueId": req.ID, "issueStatus": req.Status,
			}); aerr != nil {
				return aerr
			}
			if to == shared.TaskCancelled {
				cancelledTaskIDs = append(cancelledTaskIDs, task.ID)
			}
			tasks[i] = task
		}
		if in.DryRun {
			return nil
		}
		var scopeIssueIDs []string
		if req.Status == shared.IssueCancelled || strings.TrimSpace(req.ArchivedAt) != "" {
			scopeIssueIDs = []string{req.ID}
		}
		if len(scopeIssueIDs) > 0 || len(cancelledTaskIDs) > 0 {
			ids, werr := a.requests.WithdrawForScopeTx(ctx, q, scopeIssueIDs, cancelledTaskIDs, now)
			if werr != nil {
				return werr
			}
			withdrawnRequestIDs = append(withdrawnRequestIDs, ids...)
		}
		return a.auditWith(ctx, q, shared.BossMemberID, "issue.tasks.reconcile", req.ID, "", "", map[string]any{
			"issueId": req.ID, "issueStatus": req.Status, "reason": reason,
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
	a.requests.publishMessageUpdates(ctx, withdrawnRequestIDs...)
	decoratedReq, derr := a.decorateStoredIssue(ctx, req)
	if derr != nil {
		return shared.TaskReconcileResult{}, internal(derr)
	}
	decoratedTasks, derr := a.decorateTasks(ctx, a.store, req, tasks)
	if derr != nil {
		return shared.TaskReconcileResult{}, internal(derr)
	}
	return shared.TaskReconcileResult{
		Issue:   decoratedReq,
		Tasks:   decoratedTasks,
		Changed: changes,
		DryRun:  in.DryRun,
	}, nil
}

// convergeIssueTasksTx converges open linked tasks to the terminal task
// status implied by req.Status inside an open transaction (acceptance
// approved, issue cancelled). It writes one task.status audit row per
// changed task (detail.auto=true, detail.source=source) and a summary
// issue.tasks.converged row when anything changed. Nothing happens for
// non-terminal issue statuses (e.g. rejection reopens for rework).
func (a *App) convergeIssueTasksTx(ctx context.Context, q ports.Queries, req shared.Issue, actorID, source, now string) ([]shared.TaskReconcileChange, error) {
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
		why := "issue " + req.Status + ": converge open task to " + target
		changes = append(changes, shared.TaskReconcileChange{
			TaskID: task.ID, Title: task.Title, From: from, To: target, Reason: why,
		})
		if err := a.auditWith(ctx, q, actorID, "task.status", task.ID, "", "", map[string]any{
			"status": target, "fromStatus": from, "reason": why, "auto": true, "source": source,
			"issueId": req.ID, "issueStatus": req.Status,
		}); err != nil {
			return nil, err
		}
	}
	if len(changes) > 0 {
		if err := a.auditWith(ctx, q, actorID, "issue.tasks.converged", req.ID, "", "", map[string]any{
			"issueId": req.ID, "issueStatus": req.Status, "toStatus": target,
			"changes": changes, "changedCount": len(changes), "source": source, "auto": true,
		}); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

// ----- runnable task-owner rejection -----

const (
	taskCreateOwnerRoleHint = "task was not assigned: task_create ownerAgentId must be a runnable niuma (starting/idle/running/stalled); omit ownerAgentId to create a backlog task owned by the creator; no auto-restart or auto-reassign was attempted"
	taskAssignOwnerRoleHint = "task was not assigned: task owner must be a niuma or the caller themself; pick a runnable niuma agentId, pass your own agentId, or clear ownerAgentId with an empty string; no auto-restart or auto-reassign was attempted"
)

// taskOwnerRoleError is the explicit error for naming a leader or cos as task
// owner. Tasks can only be owned by a niuma (or the caller itself via
// task_assign/task_update, which is checked before calling this helper), or
// stay unassigned.
func taskOwnerRoleError(ownerID string, owner shared.Agent, hint string) *shared.Error {
	return &shared.Error{
		Code:    shared.CodeForbidden,
		Message: "task owner must be a niuma: " + owner.Name + " (" + ownerID + ") is " + owner.Role,
		Hint:    hint,
		Details: map[string]any{
			"ownerAgentId": ownerID, "ownerName": owner.Name, "ownerRole": owner.Role,
			"assigned": false, "autoRestart": false, "autoReassign": false,
		},
	}
}

// taskOwnerRunnableError is the explicit error for assigning a task to a
// missing or non-runnable agent. No assignment is stored and no agent is
// started when it is returned.
func taskOwnerRunnableError(ownerID, ownerName string, owner shared.Agent, found bool) *shared.Error {
	if !found || ownerID == "" {
		return &shared.Error{
			Code:    shared.CodeNotFound,
			Message: "task owner agent not found: " + ownerID,
			Hint:    "task was not assigned: no agent exists with this id; use a real runnable niuma agentId (starting/idle/running/stalled) or assign it to another runnable niuma; no auto-restart or auto-reassign was attempted",
			Details: map[string]any{
				"ownerAgentId": ownerID, "ownerStatus": "missing", "runnable": false,
				"assigned": false, "autoRestart": false, "autoReassign": false,
			},
		}
	}
	msg := "task owner is not runnable: " + ownerName + " (" + ownerID + ") is " + owner.Status
	hint := "task was not assigned: start/wake " + ownerName + " first (CoS `agent_start` or the owner's Leader `worker_start`), then retry task_assign, or assign to another runnable niuma (idle/running/starting/stalled); no auto-restart or auto-reassign was attempted"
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
// task id (or issue id for a rejected task_create). source identifies
// the tool (task_assign/task_update/task_create).
func (a *App) rejectTaskOwner(ctx context.Context, actorID, target, taskID, issueID, ownerID string, owner shared.Agent, found bool, source string) *shared.Error {
	err := taskOwnerRunnableError(ownerID, owner.Name, owner, found)
	detail := map[string]any{
		"taskId": taskID, "issueId": issueID, "ownerAgentId": ownerID,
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
		"actorId", actorID, "source", source, "taskId", taskID, "issueId", issueID,
		"ownerAgentId", ownerID, "ownerStatus", detail["ownerStatus"], "reason", err.Message)
	return err
}
