package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// TaskReadResult is the task_read payload: task fields stay at the top level
// (backwards compatible with old readers of stale/owner flags) and the
// project, full Playbook and owning issue summary are attached alongside.
type TaskReadResult struct {
	shared.Task
	Project  shared.Project `json:"project"`
	Playbook string         `json:"playbook"`
	Issue    shared.Issue   `json:"issue"`
}

// authorizeTaskIssueMutation enforces the 5.3 task permission matrix for
// issue-scoped task writes: the CoS may act on any issue (never blocked by
// the old in-flight guard), a leader only on issues they own, and everyone
// else is denied. The old guard error is preserved for a non-owner leader on
// an active, in-flight issue.
func (a *App) authorizeTaskIssueMutation(ctx context.Context, q ports.Queries, actor shared.Agent, req shared.Issue, action string) *shared.Error {
	switch actor.Role {
	case shared.RoleCoS:
		return nil
	case shared.RoleLeader:
		if strings.TrimSpace(req.OwnerAgentID) == actor.ID {
			return nil
		}
		if gerr := a.checkIssueWorkGuard(ctx, q, actor, req, action); gerr != nil {
			return gerr
		}
		return shared.Forbidden("leaders can only modify tasks on issues they own")
	default:
		return shared.Forbidden("only the cos or the responsible leader can modify tasks on this issue")
	}
}

// authorizeTaskStatusOrNote allows the CoS, the leader owning the task's
// issue, or the niuma that owns the task itself.
func (a *App) authorizeTaskStatusOrNote(ctx context.Context, q ports.Queries, actor shared.Agent, req shared.Issue, task shared.Task, action string) *shared.Error {
	switch actor.Role {
	case shared.RoleCoS:
		return nil
	case shared.RoleLeader:
		if strings.TrimSpace(req.OwnerAgentID) == actor.ID {
			return nil
		}
		if gerr := a.checkIssueWorkGuard(ctx, q, actor, req, action); gerr != nil {
			return gerr
		}
		return shared.Forbidden("leaders can only modify tasks on issues they own")
	case shared.RoleNiuma:
		if task.OwnerAgentID == actor.ID {
			return nil
		}
		return shared.Forbidden("only the task owner, the responsible leader, or the cos can " + action + " this task")
	default:
		return shared.Forbidden("only the task owner, the responsible leader, or the cos can " + action + " this task")
	}
}

func taskDependsOnNonNil(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

func sameTaskIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// validateTaskDependsOn checks dependency shape and storage rules: every id
// must name an existing task in the same project, and update cannot depend
// on the task itself. Order is preserved.
func validateTaskDependsOn(ctx context.Context, q ports.Queries, projectID, selfTaskID string, raw []string) ([]string, *shared.Error) {
	ids, verr := work.ValidateTaskDependsOnShape(raw)
	if verr != nil {
		return nil, verr
	}
	for _, depID := range ids {
		if selfTaskID != "" && depID == selfTaskID {
			return nil, shared.BadArg("dependsOn cannot include the task itself")
		}
		dep, found, err := q.GetTask(ctx, depID)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			return nil, shared.BadArg("dependsOn task not found: " + depID)
		}
		depIssue, issueFound, ierr := q.GetIssue(ctx, dep.IssueID)
		if ierr != nil {
			return nil, internal(ierr)
		}
		if !issueFound || depIssue.ProjectID != projectID {
			return nil, shared.BadArg("dependsOn task must belong to the same project: " + depID)
		}
	}
	return ids, nil
}

func (a *App) publishTaskUpdated(projectID, issueID, taskID, action string) {
	a.publish("task.updated", map[string]any{
		"projectId": projectID, "issueId": issueID, "taskId": taskID, "action": action,
	})
}

// ----- task_create -----

func toolTaskCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID            string   `json:"issueId"`
		Title              string   `json:"title"`
		CompletionCriteria string   `json:"completionCriteria"`
		Brief              string   `json:"brief"`
		DependsOn          []string `json:"dependsOn"`
		OwnerAgentID       string   `json:"ownerAgentId"`
		Branch             string   `json:"branch"`
		Description        string   `json:"description"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS && agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("task_create is only allowed for the cos or the responsible leader")
	}
	if verr := work.ValidateTaskCreate(work.TaskInput{
		IssueID: args.IssueID, Title: args.Title, Description: args.Description,
		CompletionCriteria: args.CompletionCriteria, Brief: args.Brief, DependsOnIDs: args.DependsOn,
	}); verr != nil {
		return nil, verr
	}
	issueID := strings.TrimSpace(args.IssueID)
	req, found, gerr := a.store.GetIssue(ctx, issueID)
	if gerr != nil {
		return nil, internal(gerr)
	}
	if !found {
		return nil, shared.NotFound("issue not found")
	}
	// Permission comes before any target-owner rejection audit: an
	// unauthorized leader/niuma must never write side effects.
	if perr := a.authorizeTaskIssueMutation(ctx, a.store, agent, req, "task_create"); perr != nil {
		return nil, perr
	}
	deps, derr := validateTaskDependsOn(ctx, a.store, req.ProjectID, "", args.DependsOn)
	if derr != nil {
		return nil, derr
	}
	explicitOwner := strings.TrimSpace(args.OwnerAgentID)
	if explicitOwner != "" {
		target, tfound, aerr := a.store.GetAgent(ctx, explicitOwner)
		if aerr != nil {
			return nil, internal(aerr)
		}
		if !tfound || target.Role != shared.RoleNiuma || !agents.Runnable(target.Status) {
			return nil, a.rejectTaskOwner(ctx, agentID, issueID, "", issueID, explicitOwner, target, tfound, "task_create")
		}
	}
	now := nowString()
	owner := explicitOwner
	if owner == "" {
		owner = agentID
	}
	status := shared.TaskBacklog
	if explicitOwner != "" {
		status = shared.TaskInProgress
	}
	t := shared.Task{
		ID:                 id.New("task"),
		IssueID:            issueID,
		Title:              strings.TrimSpace(args.Title),
		Description:        args.Description,
		CompletionCriteria: args.CompletionCriteria,
		Brief:              args.Brief,
		Status:             status,
		OwnerAgentID:       owner,
		Branch:             args.Branch,
		MRURL:              "",
		DependsOn:          work.EncodeDependsOnIDs(deps),
		DependsOnIDs:       deps,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	var created shared.Task
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		req2, found, gerr := q.GetIssue(ctx, issueID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("issue not found")
		}
		if perr := a.authorizeTaskIssueMutation(ctx, q, agent, req2, "task_create"); perr != nil {
			return perr
		}
		deps2, derr := validateTaskDependsOn(ctx, q, req2.ProjectID, "", args.DependsOn)
		if derr != nil {
			return derr
		}
		if explicitOwner != "" {
			target, tfound, aerr := q.GetAgent(ctx, explicitOwner)
			if aerr != nil {
				return aerr
			}
			if !tfound || target.Role != shared.RoleNiuma || !agents.Runnable(target.Status) {
				return taskOwnerRunnableError(explicitOwner, target.Name, target, tfound)
			}
		}
		t.DependsOn = work.EncodeDependsOnIDs(deps2)
		t.DependsOnIDs = deps2
		if cerr := q.CreateTask(ctx, t); cerr != nil {
			return cerr
		}
		got, gotFound, gerr := q.GetTask(ctx, t.ID)
		if gerr != nil {
			return gerr
		}
		if !gotFound {
			return shared.NotFound("task not found after create")
		}
		created = got
		detail := map[string]any{
			"taskId":                    created.ID,
			"issueId":                   created.IssueID,
			"projectId":                 req2.ProjectID,
			"number":                    created.Number,
			"title":                     created.Title,
			"ownerAgentId":              created.OwnerAgentID,
			"status":                    created.Status,
			"fromStatus":                shared.TaskBacklog,
			"autoInProgress":            explicitOwner != "",
			"dependsOn":                 taskDependsOnNonNil(created.DependsOnIDs),
			"dependsOnIds":              taskDependsOnNonNil(created.DependsOnIDs),
			"branch":                    created.Branch,
			"descriptionLength":         len([]rune(created.Description)),
			"completionCriteriaLength":  len([]rune(created.CompletionCriteria)),
			"completionCriteriaPreview": auditPreview(created.CompletionCriteria),
			"briefLength":               len([]rune(created.Brief)),
			"briefPreview":              auditPreview(created.Brief),
		}
		return a.auditWith(ctx, q, agentID, "task.create", created.ID, "", "", detail)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.publishTaskUpdated(req.ProjectID, created.IssueID, created.ID, "create")
	out, decorateErr := a.decorateTask(ctx, a.store, req, created)
	if decorateErr != nil {
		return nil, internal(decorateErr)
	}
	return out, nil
}

// ----- task_read -----

func toolTaskRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID string `json:"taskId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" {
		return nil, shared.BadArg("taskId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	task, found, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	res, err := a.ReadIssue(ctx, task.IssueID)
	if err != nil {
		return nil, err
	}
	decorated := shared.Task{}
	for _, candidate := range res.Tasks {
		if candidate.ID == task.ID {
			decorated = candidate
			break
		}
	}
	if decorated.ID == "" {
		var derr error
		decorated, derr = a.decorateTaskByID(ctx, a.store, task)
		if derr != nil {
			return nil, internal(derr)
		}
	}
	return TaskReadResult{
		Task: decorated, Project: res.Project, Playbook: res.Playbook, Issue: res.Issue,
	}, nil
}

// ----- task_update -----

func toolTaskUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID             string    `json:"taskId"`
		Title              *string   `json:"title"`
		CompletionCriteria *string   `json:"completionCriteria"`
		Brief              *string   `json:"brief"`
		DependsOn          *[]string `json:"dependsOn"`
		Description        *string   `json:"description"`
		Status             *string   `json:"status"`
		OwnerAgentID       *string   `json:"ownerAgentId"`
		Branch             *string   `json:"branch"`
		MRURL              *string   `json:"mrUrl"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" {
		return nil, shared.BadArg("taskId is required")
	}
	present := rawArgKeys(raw)
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	task, found, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, task.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	switch agent.Role {
	case shared.RoleCoS:
		// CoS may edit any task, including on another leader's in-flight
		// issue, and is not blocked by the old guard.
	case shared.RoleLeader:
		if strings.TrimSpace(req.OwnerAgentID) != agent.ID {
			if gerr := a.checkIssueWorkGuard(ctx, a.store, agent, req, "task_update"); gerr != nil {
				return nil, gerr
			}
			return nil, shared.Forbidden("leaders can only update tasks on issues they own")
		}
	case shared.RoleNiuma:
		if task.OwnerAgentID != agent.ID {
			return nil, shared.Forbidden("niuma can only update their own task")
		}
		// Any forbidden field, even explicit empty/null, rejects the entire
		// call before any write/audit/event.
		for _, field := range []string{"title", "completionCriteria", "brief", "dependsOn", "description", "ownerAgentId"} {
			if present[field] {
				return nil, shared.Forbidden("niuma may only update status, branch, or mrUrl of their own task")
			}
		}
	default:
		return nil, shared.Forbidden("only the cos, the responsible leader, or the task's niuma owner can update this task")
	}

	// Validate every argument before side effects (including task.assign
	// rejection audits for owner changes).
	statusArg := ""
	if args.Status != nil {
		statusArg = strings.TrimSpace(*args.Status)
	}
	titleArg := ""
	if args.Title != nil {
		titleArg = strings.TrimSpace(*args.Title)
	}
	if verr := work.ValidateTaskPatch(args.Status != nil, statusArg, args.Title != nil, titleArg); verr != nil {
		return nil, verr
	}
	var descCheck, criteriaCheck, briefCheck string
	if args.Description != nil {
		descCheck = *args.Description
	}
	if args.CompletionCriteria != nil {
		criteriaCheck = *args.CompletionCriteria
	}
	if args.Brief != nil {
		briefCheck = *args.Brief
	}
	if verr := work.ValidateTaskFieldLengths(descCheck, criteriaCheck, briefCheck); verr != nil {
		return nil, verr
	}
	hasDeps := present["dependsOn"]
	var depIDs []string
	if hasDeps {
		if args.DependsOn != nil {
			depIDs = *args.DependsOn
		}
		cleaned, derr := validateTaskDependsOn(ctx, a.store, req.ProjectID, task.ID, depIDs)
		if derr != nil {
			return nil, derr
		}
		depIDs = cleaned
	}
	if args.OwnerAgentID != nil {
		newOwner := strings.TrimSpace(*args.OwnerAgentID)
		if newOwner != "" {
			target, tfound, aerr := a.store.GetAgent(ctx, newOwner)
			if aerr != nil {
				return nil, internal(aerr)
			}
			if !tfound || !agents.Runnable(target.Status) {
				return nil, a.rejectTaskOwner(ctx, agentID, task.ID, task.ID, task.IssueID, newOwner, target, tfound, "task_update")
			}
		}
	}

	updated := task
	fromStatus := task.Status
	changed := make([]string, 0, 8)
	changes := map[string]any{}
	record := func(field string, change any) {
		changed = append(changed, field)
		changes[field] = change
	}
	if args.Title != nil && titleArg != updated.Title {
		record("title", map[string]any{"from": updated.Title, "to": titleArg})
		updated.Title = titleArg
	}
	if args.Description != nil && *args.Description != updated.Description {
		record("description", map[string]any{"from": auditStringMeta(updated.Description), "to": auditStringMeta(*args.Description)})
		updated.Description = *args.Description
	}
	if args.CompletionCriteria != nil && *args.CompletionCriteria != updated.CompletionCriteria {
		record("completionCriteria", map[string]any{"from": auditStringMeta(updated.CompletionCriteria), "to": auditStringMeta(*args.CompletionCriteria)})
		updated.CompletionCriteria = *args.CompletionCriteria
	}
	if args.Brief != nil && *args.Brief != updated.Brief {
		record("brief", map[string]any{"from": auditStringMeta(updated.Brief), "to": auditStringMeta(*args.Brief)})
		updated.Brief = *args.Brief
	}
	if hasDeps {
		oldIDs := taskDependsOnNonNil(work.ParseDependsOnIDs(task.DependsOn))
		newIDs := taskDependsOnNonNil(depIDs)
		if !sameTaskIDs(oldIDs, newIDs) {
			record("dependsOn", map[string]any{"from": oldIDs, "to": newIDs})
		}
		updated.DependsOn = work.EncodeDependsOnIDs(depIDs)
		updated.DependsOnIDs = depIDs
	}
	if args.Status != nil && statusArg != updated.Status {
		record("status", map[string]any{"from": updated.Status, "to": statusArg})
		updated.Status = statusArg
	}
	if args.Branch != nil && *args.Branch != updated.Branch {
		record("branch", map[string]any{"from": updated.Branch, "to": *args.Branch})
		updated.Branch = *args.Branch
	}
	if args.MRURL != nil && *args.MRURL != updated.MRURL {
		record("mrUrl", map[string]any{"from": updated.MRURL, "to": *args.MRURL})
		updated.MRURL = *args.MRURL
	}
	previousOwner := task.OwnerAgentID
	if args.OwnerAgentID != nil {
		newOwner := strings.TrimSpace(*args.OwnerAgentID)
		updated.OwnerAgentID = newOwner
		if args.Status == nil {
			if newOwner != "" {
				updated.Status = shared.TaskInProgress
			} else if updated.Status == shared.TaskInProgress {
				updated.Status = shared.TaskBacklog
			}
		}
	}
	touched := args.Title != nil || args.Description != nil || args.CompletionCriteria != nil ||
		args.Brief != nil || hasDeps || args.Status != nil || args.Branch != nil ||
		args.MRURL != nil || args.OwnerAgentID != nil
	if !touched {
		out, derr := a.decorateTask(ctx, a.store, req, updated)
		if derr != nil {
			return nil, internal(derr)
		}
		return out, nil
	}
	updated.UpdatedAt = nowString()
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if uerr := q.UpdateTask(ctx, updated); uerr != nil {
			return uerr
		}
		if len(changed) > 0 {
			detail := map[string]any{
				"taskId":                    updated.ID,
				"issueId":                   updated.IssueID,
				"projectId":                 req.ProjectID,
				"changed":                   changed,
				"changes":                   changes,
				"status":                    updated.Status,
				"ownerAgentId":              updated.OwnerAgentID,
				"dependsOn":                 taskDependsOnNonNil(updated.DependsOnIDs),
				"dependsOnIds":              taskDependsOnNonNil(updated.DependsOnIDs),
				"briefLength":               len([]rune(updated.Brief)),
				"briefPreview":              auditPreview(updated.Brief),
				"completionCriteriaLength":  len([]rune(updated.CompletionCriteria)),
				"completionCriteriaPreview": auditPreview(updated.CompletionCriteria),
			}
			if aerr := a.auditWith(ctx, q, agentID, "task.update", updated.ID, "", "", detail); aerr != nil {
				return aerr
			}
		}
		if args.OwnerAgentID != nil {
			detail := map[string]any{
				"ownerAgentId": updated.OwnerAgentID, "previousOwnerAgentId": previousOwner,
				"fromStatus": fromStatus, "toStatus": updated.Status,
				"autoInProgress": updated.Status == shared.TaskInProgress && fromStatus != shared.TaskInProgress && args.Status == nil && updated.OwnerAgentID != "",
				"autoBacklog":    updated.Status == shared.TaskBacklog && fromStatus == shared.TaskInProgress && updated.OwnerAgentID == "",
				"assigned":       updated.OwnerAgentID != "", "source": "task_update",
				"autoRestart": false, "autoReassign": false,
			}
			if aerr := a.auditWith(ctx, q, agentID, "task.assign", updated.ID, "", "", detail); aerr != nil {
				return aerr
			}
		}
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.publishTaskUpdated(req.ProjectID, updated.IssueID, updated.ID, "update")
	out, derr := a.decorateTask(ctx, a.store, req, updated)
	if derr != nil {
		return nil, internal(derr)
	}
	return out, nil
}

// ----- task_list -----

func toolTaskList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID string `json:"issueId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	issueID := strings.TrimSpace(args.IssueID)
	if issueID == "" {
		return nil, shared.BadArg("issueId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	list, err := a.store.ListTasks(ctx, issueID)
	if err != nil {
		return nil, internal(err)
	}
	req, _, rerr := a.store.GetIssue(ctx, issueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	list, derr := a.decorateTasks(ctx, a.store, req, list)
	if derr != nil {
		return nil, internal(derr)
	}
	return map[string]any{"tasks": list}, nil
}

// ----- task_assign -----

func toolTaskAssign(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID       string  `json:"taskId"`
		OwnerAgentID *string `json:"ownerAgentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" {
		return nil, shared.BadArg("taskId is required")
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if actor.Role != shared.RoleCoS && actor.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("task_assign is only allowed for the cos or the responsible leader")
	}
	task, found, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, task.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	if perr := a.authorizeTaskIssueMutation(ctx, a.store, actor, req, "task_assign"); perr != nil {
		return nil, perr
	}
	owner := ""
	if args.OwnerAgentID != nil {
		owner = strings.TrimSpace(*args.OwnerAgentID)
	}
	ownerStatus := ""
	if owner != "" {
		target, tfound, aerr := a.store.GetAgent(ctx, owner)
		if aerr != nil {
			return nil, internal(aerr)
		}
		if tfound && owner != agentID && actor.Role != shared.RoleCoS &&
			(target.Role != shared.RoleNiuma || target.LeaderID != actor.ID) {
			return nil, shared.Forbidden("task owner must be one of this leader's niuma (or the leader themself)")
		}
		if !tfound || !agents.Runnable(target.Status) {
			return nil, a.rejectTaskOwner(ctx, agentID, task.ID, task.ID, task.IssueID, owner, target, tfound, "task_assign")
		}
		ownerStatus = target.Status
	}
	now := nowString()
	previousOwner := task.OwnerAgentID
	fromStatus := task.Status
	task.OwnerAgentID = owner
	if owner != "" {
		task.Status = shared.TaskInProgress
	} else if task.Status == shared.TaskInProgress {
		task.Status = shared.TaskBacklog
	}
	task.UpdatedAt = now
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if uerr := q.UpdateTask(ctx, task); uerr != nil {
			return uerr
		}
		return a.auditWith(ctx, q, agentID, "task.assign", task.ID, "", "", map[string]any{
			"ownerAgentId": owner, "previousOwnerAgentId": previousOwner, "ownerStatus": ownerStatus,
			"fromStatus": fromStatus, "toStatus": task.Status,
			"autoInProgress": owner != "" && fromStatus != shared.TaskInProgress,
			"autoBacklog":    owner == "" && fromStatus == shared.TaskInProgress,
			"assigned":       owner != "", "runnable": owner != "",
			"autoRestart": false, "autoReassign": false,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.publishTaskUpdated(req.ProjectID, req.ID, task.ID, "assign")
	out, derr := a.decorateTask(ctx, a.store, req, task)
	if derr != nil {
		return nil, internal(derr)
	}
	return out, nil
}

// ----- task_status -----

func toolTaskStatus(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID string `json:"taskId"`
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" || strings.TrimSpace(args.Status) == "" {
		return nil, shared.BadArg("taskId and status are required")
	}
	if !work.ValidTaskStatus(args.Status) {
		return nil, shared.BadArg("invalid task status")
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	task, found, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, task.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	if perr := a.authorizeTaskStatusOrNote(ctx, a.store, actor, req, task, "task_status"); perr != nil {
		return nil, perr
	}
	reason := strings.TrimSpace(args.Reason)
	if args.Status == shared.TaskBlocked && reason == "" {
		return nil, shared.BadArg("blocked tasks require a reason (blocked 必须有原因和下一步)")
	}
	now := nowString()
	fromStatus := task.Status
	var noteID string
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		task.Status = args.Status
		task.UpdatedAt = now
		if uerr := q.UpdateTask(ctx, task); uerr != nil {
			return uerr
		}
		if reason != "" {
			noteID = id.New("tnote")
			text := reason
			if args.Status == shared.TaskBlocked {
				text = "blocked: " + reason
			}
			if ierr := q.InsertTaskNote(ctx, shared.TaskNote{
				ID: noteID, TaskID: task.ID, AuthorID: actor.ID, Text: text, CreatedAt: now,
			}); ierr != nil {
				return ierr
			}
		}
		detail := map[string]any{
			"status": args.Status, "fromStatus": fromStatus, "reason": reason,
			"issueId": req.ID,
		}
		if noteID != "" {
			detail["noteId"] = noteID
		}
		return a.auditWith(ctx, q, agentID, "task.status", task.ID, "", "", detail)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.publishTaskUpdated(req.ProjectID, req.ID, task.ID, "status")
	decoratedTask, derr := a.decorateTask(ctx, a.store, req, task)
	if derr != nil {
		return nil, internal(derr)
	}
	out := map[string]any{"task": decoratedTask}
	if noteID != "" {
		out["noteId"] = noteID
	}
	return out, nil
}

// ----- task_note -----

func toolTaskNote(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID string `json:"taskId"`
		Text   string `json:"text"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" || strings.TrimSpace(args.Text) == "" {
		return nil, shared.BadArg("taskId and text are required")
	}
	if len(args.Text) > work.DescriptionMaxLen {
		return nil, shared.BadArg("note text is too long")
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	task, found, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, task.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	if perr := a.authorizeTaskStatusOrNote(ctx, a.store, actor, req, task, "task_note"); perr != nil {
		return nil, perr
	}
	note := shared.TaskNote{
		ID: id.New("tnote"), TaskID: task.ID, AuthorID: actor.ID,
		Text: strings.TrimSpace(args.Text), CreatedAt: nowString(),
	}
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if ierr := q.InsertTaskNote(ctx, note); ierr != nil {
			return ierr
		}
		return a.auditWith(ctx, q, agentID, "task.note", task.ID, "", "", map[string]any{
			"noteId": note.ID,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.publishTaskUpdated(req.ProjectID, req.ID, task.ID, "note")
	return note, nil
}
