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

// TaskReadPlaybookInfo describes the project Playbook without inlining its
// full text. task_read's default response stays under the task_read inline
// budget so the Brief and completion criteria remain directly readable; agents
// fetch the full Playbook with playbook_read or task_read(includePlaybook=true).
type TaskReadPlaybookInfo struct {
	ProjectID string `json:"projectId"`
	Available bool   `json:"available"`
	Bytes     int    `json:"bytes"`
	Lines     int    `json:"lines"`
	Included  bool   `json:"included"`
	Hint      string `json:"hint"`
}

// TaskReadResult is the task_read payload: task fields stay at the top level
// (backwards compatible with old readers of stale/owner flags) and the
// project, full Playbook (only when includePlaybook=true), Playbook metadata
// and owning issue summary are attached alongside.
type TaskReadResult struct {
	shared.Task
	Project      shared.Project       `json:"project"`
	Playbook     string               `json:"playbook"`
	PlaybookInfo TaskReadPlaybookInfo `json:"playbookInfo"`
	Issue        shared.Issue         `json:"issue"`
	// AnchorNote explains the dispatch anchor: the ready-to-use reply entry
	// when present, or an explicit "no anchor (legacy task), not blocking"
	// note when threadRootId is empty.
	AnchorNote string `json:"anchorNote"`
	// Notes is the additive task_notes projection (oldest first), omitted when
	// the task has no notes.
	Notes []shared.TaskNote `json:"notes,omitempty"`
}

// taskTxBeforeRecheckHook is a test seam invoked at the start of a task
// write transaction, before the fresh task/issue read and permission check.
// Production leaves it nil; tests use it to simulate a concurrent ownership
// transfer so in-transaction re-authorization is exercised deterministically.
var taskTxBeforeRecheckHook func(ctx context.Context, q ports.Queries)

// taskOwnerRejection carries a rejected owner target out of a transaction so
// the rejection audit can be written (outside the rolled-back tx) without
// losing it or leaking any task write.
type taskOwnerRejection struct {
	ownerID string
	owner   shared.Agent
	found   bool
	source  string
	target  string
	taskID  string
	issueID string
}

func (e *taskOwnerRejection) Error() string { return "task owner rejected" }

func loadAgentOn(ctx context.Context, q ports.Queries, agentID string) (shared.Agent, *shared.Error) {
	agent, found, err := q.GetAgent(ctx, agentID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	return agent, nil
}

func invokeTaskTxRecheckHook(ctx context.Context, q ports.Queries) {
	if taskTxBeforeRecheckHook != nil {
		taskTxBeforeRecheckHook(ctx, q)
	}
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

// niumaTerminalTaskStatusError rejects a task's own Niuma writing a terminal
// task status directly (AG-12): done is reached only through Leader approval
// of a Handback request, and cancellation is a Leader/CoS call that also
// withdraws pending Handback requests. The hint gives the actionable path.
func niumaTerminalTaskStatusError(status string) *shared.Error {
	if status == shared.TaskDone {
		return shared.BadArg("niuma cannot set a task to done; done is set by Handback approval").
			WithHint(`send a Handback request card with room_say: content [{"type":"request","kind":"handback","taskId":"<your taskId>","body":"<results and evidence>"}]; the task becomes done after the Leader approves it (see do-task skill)`)
	}
	return shared.BadArg("niuma cannot cancel a task; only the CoS or the responsible Leader can").
		WithHint("ask the responsible Leader or CoS to cancel it via room_say in the task thread; to report a blocker use task_status with status=blocked and a reason")
}

// niumaTerminalTaskStatusRejected applies the terminal-status guard to a
// Niuma actor. Leader/CoS roles and internal Handback decisions are untouched.
func niumaTerminalTaskStatusRejected(actor shared.Agent, status string) *shared.Error {
	if actor.Role != shared.RoleNiuma {
		return nil
	}
	if status == shared.TaskDone || status == shared.TaskCancelled {
		return niumaTerminalTaskStatusError(status)
	}
	return nil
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
		if tfound && target.Role != shared.RoleNiuma {
			return nil, taskOwnerRoleError(explicitOwner, target, taskCreateOwnerRoleHint)
		}
		if !tfound || !agents.Runnable(target.Status) {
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
	var (
		created     shared.Task
		dispatchMsg *shared.Message
	)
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
		var explicitTarget shared.Agent
		if explicitOwner != "" {
			target, tfound, aerr := q.GetAgent(ctx, explicitOwner)
			if aerr != nil {
				return aerr
			}
			if tfound && target.Role != shared.RoleNiuma {
				return taskOwnerRoleError(explicitOwner, target, taskCreateOwnerRoleHint)
			}
			if !tfound || !agents.Runnable(target.Status) {
				return taskOwnerRunnableError(explicitOwner, target.Name, target, tfound)
			}
			explicitTarget = target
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
		// Direct assignment (ownerAgentId): anchor the task to a dispatch
		// message in the owner's office room (thread root). No explicit owner
		// (backlog) leaves the anchors empty.
		if explicitOwner != "" {
			msg, derr := a.attachTaskDispatchAnchorTx(ctx, q, agent, explicitTarget, req2, &created, "", false)
			if derr != nil {
				return derr
			}
			if msg != nil {
				dispatchMsg = msg
				if uerr := q.UpdateTask(ctx, created); uerr != nil {
					return uerr
				}
			}
		}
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
	a.publishTaskDispatchMessage(ctx, agentID, dispatchMsg)
	out, decorateErr := a.decorateTask(ctx, a.store, req, created)
	if decorateErr != nil {
		return nil, internal(decorateErr)
	}
	return out, nil
}

// ----- task_read -----

func toolTaskRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID          string `json:"taskId"`
		IncludePlaybook bool   `json:"includePlaybook"`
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
	available := strings.TrimSpace(res.Playbook) != ""
	included := args.IncludePlaybook && available
	info := TaskReadPlaybookInfo{
		ProjectID: res.Project.ID,
		Available: available,
		Bytes:     len(res.Playbook),
		Lines:     countContentLines(res.Playbook),
		Included:  included,
		Hint: "Playbook 未内联（默认）；用 playbook_read 传 projectId=" + res.Project.ID +
			" 读取完整内容，或 task_read 传 includePlaybook=true",
	}
	playbook := ""
	if included {
		playbook = res.Playbook
		info.Hint = "完整 Playbook 已内联在 playbook 字段"
	}
	anchorNote := "无派工锚点（旧 task）：threadRootId 为空，不阻塞；照常可读、可发 Handback 请求卡。"
	if root := strings.TrimSpace(decorated.ThreadRootID); root != "" {
		anchorNote = "派工锚点：用 room_say 的 reply_to=" + root + "（本 task 的 thread）回复与交 Handback。"
	}
	notes, nerr := a.store.ListTaskNotes(ctx, task.ID)
	if nerr != nil {
		return nil, internal(nerr)
	}
	return TaskReadResult{
		Task: decorated, Project: res.Project, Playbook: playbook,
		PlaybookInfo: info, Issue: res.Issue, AnchorNote: anchorNote, Notes: notes,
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
	var (
		req                 shared.Issue
		updated             shared.Task
		touched             bool
		rejection           *taskOwnerRejection
		withdrawnRequestIDs []string
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		invokeTaskTxRecheckHook(ctx, q)
		agent, aerr := loadAgentOn(ctx, q, agentID)
		if aerr != nil {
			return aerr
		}
		task, found, gerr := q.GetTask(ctx, taskID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("task not found")
		}
		issue, reqFound, rerr := q.GetIssue(ctx, task.IssueID)
		if rerr != nil {
			return rerr
		}
		if !reqFound {
			return shared.NotFound("issue not found")
		}
		req = issue
		switch agent.Role {
		case shared.RoleCoS:
			// CoS may edit any task, including on another leader's in-flight
			// issue, and is not blocked by the old guard.
		case shared.RoleLeader:
			if strings.TrimSpace(req.OwnerAgentID) != agent.ID {
				if gerr := a.checkIssueWorkGuard(ctx, q, agent, req, "task_update"); gerr != nil {
					return gerr
				}
				return shared.Forbidden("leaders can only update tasks on issues they own")
			}
		case shared.RoleNiuma:
			if task.OwnerAgentID != agent.ID {
				return shared.Forbidden("niuma can only update their own task")
			}
			// Any forbidden field, even explicit empty/null, rejects the entire
			// call before any write/audit/event.
			for _, field := range []string{"title", "completionCriteria", "brief", "dependsOn", "description", "ownerAgentId"} {
				if present[field] {
					return shared.Forbidden("niuma may only update status, branch, or mrUrl of their own task")
				}
			}
		default:
			return shared.Forbidden("only the cos, the responsible leader, or the task's niuma owner can update this task")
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
			return verr
		}
		if terr := niumaTerminalTaskStatusRejected(agent, statusArg); terr != nil {
			return terr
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
			return verr
		}
		hasDeps := present["dependsOn"]
		var depIDs []string
		if hasDeps {
			if args.DependsOn != nil {
				depIDs = *args.DependsOn
			}
			cleaned, depsErr := validateTaskDependsOn(ctx, q, req.ProjectID, task.ID, depIDs)
			if depsErr != nil {
				return depsErr
			}
			depIDs = cleaned
		}
		if args.OwnerAgentID != nil {
			newOwner := strings.TrimSpace(*args.OwnerAgentID)
			if newOwner != "" {
				target, tfound, gerr := q.GetAgent(ctx, newOwner)
				if gerr != nil {
					return gerr
				}
				if tfound && newOwner != agent.ID && target.Role != shared.RoleNiuma {
					return taskOwnerRoleError(newOwner, target, taskAssignOwnerRoleHint)
				}
				if !tfound || !agents.Runnable(target.Status) {
					rejection = &taskOwnerRejection{
						ownerID: newOwner, owner: target, found: tfound, source: "task_update",
						target: task.ID, taskID: task.ID, issueID: task.IssueID,
					}
					return rejection
				}
			}
		}

		updated = task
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
		touched = args.Title != nil || args.Description != nil || args.CompletionCriteria != nil ||
			args.Brief != nil || hasDeps || args.Status != nil || args.Branch != nil ||
			args.MRURL != nil || args.OwnerAgentID != nil
		if !touched {
			return nil
		}
		updated.UpdatedAt = nowString()
		if uerr := q.UpdateTask(ctx, updated); uerr != nil {
			return uerr
		}
		if updated.Status == shared.TaskCancelled {
			ids, werr := a.requests.WithdrawForScopeTx(ctx, q, nil, []string{updated.ID}, updated.UpdatedAt)
			if werr != nil {
				return werr
			}
			withdrawnRequestIDs = append(withdrawnRequestIDs, ids...)
		}
		if updated.Status == shared.TaskDone || (args.OwnerAgentID != nil && updated.OwnerAgentID != previousOwner) {
			// Closing or reassigning a task supersedes every undecided
			// Handback pointing at it (a done task never shows 待审批, and a
			// reassigned task's old submitter can no longer be approved).
			ids, serr := a.requests.SupersedePendingHandbacksTx(ctx, q, updated.ID, "", updated.UpdatedAt)
			if serr != nil {
				return serr
			}
			withdrawnRequestIDs = append(withdrawnRequestIDs, ids...)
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
		if rejection != nil {
			return nil, a.rejectTaskOwner(ctx, agentID, rejection.target, rejection.taskID, rejection.issueID,
				rejection.ownerID, rejection.owner, rejection.found, rejection.source)
		}
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	if touched {
		a.requests.publishMessageUpdates(ctx, withdrawnRequestIDs...)
		a.publishTaskUpdated(req.ProjectID, updated.IssueID, updated.ID, "update")
	}
	out, decorateErr := a.decorateTask(ctx, a.store, req, updated)
	if decorateErr != nil {
		return nil, internal(decorateErr)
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
	owner := ""
	if args.OwnerAgentID != nil {
		owner = strings.TrimSpace(*args.OwnerAgentID)
	}
	var (
		req         shared.Issue
		task        shared.Task
		rejection   *taskOwnerRejection
		dispatchMsg *shared.Message
		// supersededRequestIDs collects pending Handbacks closed by a
		// reassignment (message.updated is published after commit).
		supersededRequestIDs []string
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		invokeTaskTxRecheckHook(ctx, q)
		actor, aerr := loadAgentOn(ctx, q, agentID)
		if aerr != nil {
			return aerr
		}
		if actor.Role != shared.RoleCoS && actor.Role != shared.RoleLeader {
			return shared.ForbiddenTool("task_assign is only allowed for the cos or the responsible leader")
		}
		loaded, found, gerr := q.GetTask(ctx, taskID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("task not found")
		}
		task = loaded
		issue, reqFound, rerr := q.GetIssue(ctx, task.IssueID)
		if rerr != nil {
			return rerr
		}
		if !reqFound {
			return shared.NotFound("issue not found")
		}
		req = issue
		if perr := a.authorizeTaskIssueMutation(ctx, q, actor, req, "task_assign"); perr != nil {
			return perr
		}
		ownerStatus := ""
		var assignTarget shared.Agent
		if owner != "" {
			target, tfound, gerr := q.GetAgent(ctx, owner)
			if gerr != nil {
				return gerr
			}
			if tfound && owner != agentID && target.Role != shared.RoleNiuma {
				return taskOwnerRoleError(owner, target, taskAssignOwnerRoleHint)
			}
			if tfound && owner != agentID && actor.Role != shared.RoleCoS && target.LeaderID != actor.ID {
				return shared.Forbidden("task owner must be one of this leader's niuma (or the leader themself)")
			}
			if !tfound || !agents.Runnable(target.Status) {
				rejection = &taskOwnerRejection{
					ownerID: owner, owner: target, found: tfound, source: "task_assign",
					target: task.ID, taskID: task.ID, issueID: task.IssueID,
				}
				return rejection
			}
			ownerStatus = target.Status
			assignTarget = target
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
		// Assignment anchors (#85 T2): a Niuma owner needs a dispatch thread.
		// - no anchor yet -> post a dispatch message and write the anchors
		// - re-assigned to a different Niuma -> post a reassign message and
		//   update the anchors (new owner's office room)
		// - same owner with an existing anchor -> no-op (idempotent)
		// - released (owner "") or non-Niuma owner -> no message, anchors kept
		if owner != "" && assignTarget.Role == shared.RoleNiuma {
			reassign := task.ThreadRootID != "" && owner != previousOwner
			if task.ThreadRootID == "" || reassign {
				msg, derr := a.attachTaskDispatchAnchorTx(ctx, q, actor, assignTarget, req, &task, previousOwner, reassign)
				if derr != nil {
					return derr
				}
				dispatchMsg = msg
			}
		}
		if uerr := q.UpdateTask(ctx, task); uerr != nil {
			return uerr
		}
		if task.OwnerAgentID != previousOwner {
			// Reassigning a task supersedes its pending Handback cards: the
			// old submitter is no longer the owner and could never be
			// approved.
			ids, serr := a.requests.SupersedePendingHandbacksTx(ctx, q, task.ID, "", now)
			if serr != nil {
				return serr
			}
			supersededRequestIDs = append(supersededRequestIDs, ids...)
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
		if rejection != nil {
			return nil, a.rejectTaskOwner(ctx, agentID, rejection.target, rejection.taskID, rejection.issueID,
				rejection.ownerID, rejection.owner, rejection.found, rejection.source)
		}
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.requests.publishMessageUpdates(ctx, supersededRequestIDs...)
	a.publishTaskUpdated(req.ProjectID, req.ID, task.ID, "assign")
	a.publishTaskDispatchMessage(ctx, agentID, dispatchMsg)
	out, decorateErr := a.decorateTask(ctx, a.store, req, task)
	if decorateErr != nil {
		return nil, internal(decorateErr)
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
	reason := strings.TrimSpace(args.Reason)
	var (
		req                 shared.Issue
		task                shared.Task
		noteID              string
		withdrawnRequestIDs []string
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		invokeTaskTxRecheckHook(ctx, q)
		actor, aerr := loadAgentOn(ctx, q, agentID)
		if aerr != nil {
			return aerr
		}
		loaded, found, gerr := q.GetTask(ctx, taskID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("task not found")
		}
		task = loaded
		issue, reqFound, rerr := q.GetIssue(ctx, task.IssueID)
		if rerr != nil {
			return rerr
		}
		if !reqFound {
			return shared.NotFound("issue not found")
		}
		req = issue
		if perr := a.authorizeTaskStatusOrNote(ctx, q, actor, req, task, "task_status"); perr != nil {
			return perr
		}
		if terr := niumaTerminalTaskStatusRejected(actor, args.Status); terr != nil {
			return terr
		}
		if args.Status == shared.TaskBlocked && reason == "" {
			return shared.BadArg("blocked tasks require a reason (blocked 必须有原因和下一步)")
		}
		now := nowString()
		fromStatus := task.Status
		task.Status = args.Status
		task.UpdatedAt = now
		if uerr := q.UpdateTask(ctx, task); uerr != nil {
			return uerr
		}
		if task.Status == shared.TaskCancelled {
			ids, werr := a.requests.WithdrawForScopeTx(ctx, q, nil, []string{task.ID}, now)
			if werr != nil {
				return werr
			}
			withdrawnRequestIDs = append(withdrawnRequestIDs, ids...)
		}
		if task.Status == shared.TaskDone {
			// A done task must not keep dangling pending Handback cards: any
			// other undecided Handback for this task becomes superseded.
			ids, serr := a.requests.SupersedePendingHandbacksTx(ctx, q, task.ID, "", now)
			if serr != nil {
				return serr
			}
			withdrawnRequestIDs = append(withdrawnRequestIDs, ids...)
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
	a.requests.publishMessageUpdates(ctx, withdrawnRequestIDs...)
	a.publishTaskUpdated(req.ProjectID, req.ID, task.ID, "status")
	decoratedTask, decorateErr := a.decorateTask(ctx, a.store, req, task)
	if decorateErr != nil {
		return nil, internal(decorateErr)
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
	note := shared.TaskNote{
		ID: id.New("tnote"), TaskID: taskID, AuthorID: agentID,
		Text: strings.TrimSpace(args.Text), CreatedAt: nowString(),
	}
	var req shared.Issue
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		invokeTaskTxRecheckHook(ctx, q)
		actor, aerr := loadAgentOn(ctx, q, agentID)
		if aerr != nil {
			return aerr
		}
		task, found, gerr := q.GetTask(ctx, taskID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("task not found")
		}
		issue, reqFound, rerr := q.GetIssue(ctx, task.IssueID)
		if rerr != nil {
			return rerr
		}
		if !reqFound {
			return shared.NotFound("issue not found")
		}
		req = issue
		if perr := a.authorizeTaskStatusOrNote(ctx, q, actor, req, task, "task_note"); perr != nil {
			return perr
		}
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
	a.publishTaskUpdated(req.ProjectID, req.ID, taskID, "note")
	return note, nil
}
