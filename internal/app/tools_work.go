package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/todos"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// registerWorkTools adds the M3 work-domain tools and project/requirement/task
// read/create/update surface (D3 §2.1).
func registerWorkTools() {
	registerTool("project_create", "创建项目（leader 专用）。", `{
		"type":"object","properties":{
			"name":{"type":"string"},
			"description":{"type":"string"}
		},"required":["name"],"additionalProperties":false}`, toolProjectCreate)
	registerTool("project_read", "读取项目详情（含需求列表）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolProjectRead)
	registerTool("project_update", "更新项目（leader 专用）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"name":{"type":"string"},
			"description":{"type":"string"},
			"status":{"type":"string","enum":["active","archived"]}
		},"required":["projectId"],"additionalProperties":false}`, toolProjectUpdate)
	registerTool("project_list", "列出项目。", `{"type":"object","properties":{},"additionalProperties":false}`, toolProjectList)
	registerTool("requirement_create", "创建需求（leader 专用；owner 为当前 leader）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"acceptance":{"type":"string"},
			"constraints":{"type":"string"}
		},"required":["projectId","title"],"additionalProperties":false}`, toolRequirementCreate)
	registerTool("requirement_read", "读取需求详情（含任务列表）。", `{
		"type":"object","properties":{"requirementId":{"type":"string"}},"required":["requirementId"],"additionalProperties":false}`, toolRequirementRead)
	registerTool("requirement_update", "更新需求（leader 专用）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"acceptance":{"type":"string"},
			"constraints":{"type":"string"},
			"status":{"type":"string","enum":["draft","open","accepting","accepted","rejected","closed","cancelled"]}
		},"required":["requirementId"],"additionalProperties":false}`, toolRequirementUpdate)
	registerTool("task_create", "创建任务（leader 专用）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"title":{"type":"string"},
			"description":{"type":"string"},
			"ownerAgentId":{"type":"string"},
			"branch":{"type":"string"}
		},"required":["requirementId","title"],"additionalProperties":false}`, toolTaskCreate)
	registerTool("task_read", "读取任务详情。", `{
		"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"],"additionalProperties":false}`, toolTaskRead)
	registerTool("task_update", "更新任务（leader 或任务 owner）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"title":{"type":"string"},
			"description":{"type":"string"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"]},
			"ownerAgentId":{"type":"string"},
			"branch":{"type":"string"},
			"mrUrl":{"type":"string"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskUpdate)
	registerTool("task_list", "列出某个需求下的任务。", `{
		"type":"object","properties":{"requirementId":{"type":"string"}},"required":["requirementId"],"additionalProperties":false}`, toolTaskList)
	registerTool("task_assign", "把任务指派给 leader 自己的 niuma（或自己/置空）；D3 §2.1 任务组。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"niuma agentId；空字符串/null 表示回收"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskAssign)
	registerTool("task_status", "更新任务状态（blocked 必须带原因，写入任务备注）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"]},
			"reason":{"type":"string","description":"blocked 或状态变化说明"}
		},"required":["taskId","status"],"additionalProperties":false}`, toolTaskStatus)
	registerTool("task_note", "给任务追加一条备注（写 task_notes 表）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"text":{"type":"string"}
		},"required":["taskId","text"],"additionalProperties":false}`, toolTaskNote)
}

// ----- acceptance -----

// toolAcceptanceSubmit creates the acceptance room + first acceptance card +
// todo in one transaction (M3, D3 §2.4 acceptance_submit).
func toolAcceptanceSubmit(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var in shared.AcceptanceSubmitInput
	if derr := decodeArgs(raw, &in); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(in.RequirementID) == "" {
		return nil, shared.BadArg("requirementId is required")
	}
	if strings.TrimSpace(in.Summary) == "" {
		return nil, shared.BadArg("summary is required")
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("acceptance_submit is only allowed for leaders")
	}
	req, found, err := a.store.GetRequirement(ctx, in.RequirementID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("requirement not found")
	}
	if work.RequirementClosed(req.Status) {
		return nil, shared.Conflict("requirement is already closed or accepted")
	}
	if req.OwnerAgentID != "" && req.OwnerAgentID != agentID {
		return nil, shared.Forbidden("requirement belongs to another leader")
	}
	if _, ok, err := a.store.GetProject(ctx, req.ProjectID); err != nil {
		return nil, internal(err)
	} else if !ok {
		return nil, shared.NotFound("project not found")
	}
	if pending, ok, err := a.store.PendingTodo(ctx, agentID); err != nil {
		return nil, internal(err)
	} else if ok {
		return nil, shared.NewError(shared.CodeTodoExists, "leader already has a pending todo").
			WithHint("current todo: " + pending.Kind + "; resolve it before submitting acceptance")
	}

	evidenceJSON, _ := json.Marshal(in.Evidence)
	if len(in.Evidence) == 0 {
		evidenceJSON = []byte("[]")
	}

	var (
		room       shared.Room
		card       shared.Message
		todo       shared.Todo
		acceptance shared.Acceptance
	)
	now := nowString()
	roomID := id.New("room")
	cardID := id.New("msg")
	round := req.AcceptanceRound + 1
	room = shared.Room{
		ID:            roomID,
		Kind:          shared.RoomAcceptance,
		Title:         "验收：" + req.Title,
		RequirementID: req.ID,
		Status:        shared.RoomOpen,
		CreatedAt:     now,
	}
	card = shared.Message{
		ID:         cardID,
		RoomID:     roomID,
		Seq:        1,
		AuthorID:   agentID,
		AuthorKind: shared.RoleLeader,
		Text:       in.Summary,
		Kind:       shared.MessageAcceptance,
		Data: json.RawMessage(jsonString(map[string]any{
			"requirementId": req.ID,
			"summary":       in.Summary,
			"howVerified":   in.HowVerified,
			"evidence":      in.Evidence,
			"knownLimits":   in.KnownLimits,
			"branch":        in.Branch,
			"round":         round,
		})),
		Mentions:  json.RawMessage("[]"),
		CreatedAt: now,
	}
	acceptance = shared.Acceptance{
		ID:            cardID,
		RequirementID: req.ID,
		LeaderID:      agentID,
		RoomID:        roomID,
		Summary:       in.Summary,
		Branch:        in.Branch,
		Evidence:      string(evidenceJSON),
		Round:         round,
		Status:        shared.AcceptanceSubmitted,
		CreatedAt:     now,
	}
	todo = shared.Todo{
		ID:       id.New("todo"),
		LeaderID: agentID,
		Kind:     shared.TodoAcceptance,
		Title:    truncateTitle("验收：" + req.Title),
		RefID:    cardID,
		Context: todos.BuildContext(todos.CardContext{
			RoomID:        roomID,
			RoomKind:      shared.RoomAcceptance,
			CardID:        cardID,
			Kind:          shared.MessageAcceptance,
			Summary:       in.Summary,
			Branch:        in.Branch,
			RequirementID: req.ID,
		}),
		Status:    shared.TodoPending,
		CreatedAt: now,
	}

	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		members := []shared.RoomMember{
			{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
			{ID: id.New("mbr"), RoomID: roomID, AgentID: agentID, Role: shared.RoleLeader, DisplayName: agent.Name, JoinedAt: now},
		}
		if err := q.CreateRoom(ctx, room, members); err != nil {
			return err
		}
		if err := q.InsertMessage(ctx, card); err != nil {
			return err
		}
		if err := q.InsertAcceptance(ctx, acceptance); err != nil {
			return err
		}
		if err := q.InsertTodo(ctx, todo); err != nil {
			return err
		}
		req.Status = shared.RequirementAccepting
		req.AcceptanceRound = round
		req.UpdatedAt = now
		if err := q.UpdateRequirement(ctx, req); err != nil {
			return err
		}
		return q.InsertAudit(ctx, agentID, "acceptance.submit", cardID,
			jsonString(map[string]any{"requirementId": req.ID, "roomId": roomID, "round": round}), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}

	a.publish("room.updated", map[string]any{"room": room})
	a.publish("message.created", map[string]any{"roomId": roomID, "message": card})
	a.publish("todo.created", map[string]any{"todo": todo})
	return map[string]any{
		"acceptanceId": cardID,
		"roomId":       roomID,
		"messageId":    cardID,
		"round":        round,
	}, nil
}

func truncateTitle(s string) string {
	if len(s) <= todos.TitleMaxLen {
		return s
	}
	return s[:todos.TitleMaxLen]
}

// ----- project tools -----

func toolProjectCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Name            string          `json:"name"`
		Description     string          `json:"description"`
		RepoURL         string          `json:"repoUrl"`
		DefaultBranch   string          `json:"defaultBranch"`
		ContainerConfig json.RawMessage `json:"containerConfig"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("project_create is only allowed for leaders")
	}
	if verr := work.ValidateProjectCreate(args.Name); verr != nil {
		return nil, verr
	}
	now := nowString()
	p := shared.Project{
		ID:              id.New("proj"),
		Name:            strings.TrimSpace(args.Name),
		Description:     args.Description,
		RepoURL:         strings.TrimSpace(args.RepoURL),
		DefaultBranch:   strings.TrimSpace(args.DefaultBranch),
		Status:          shared.ProjectActive,
		ContainerConfig: "{}",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if len(args.ContainerConfig) > 0 {
		if !json.Valid(args.ContainerConfig) {
			return nil, shared.BadArg("containerConfig must be a JSON object")
		}
		p.ContainerConfig = string(args.ContainerConfig)
	}
	// Create the base repo first (clone when repo_url set, otherwise git init).
	if err := a.ensureProjectRepo(ctx, p); err != nil {
		return nil, shared.NewError(shared.CodeToolFailed, err.Error()).
			WithHint("workspace needs git in PATH; a project cannot be created without its repo")
	}
	if err := a.store.CreateProject(ctx, p); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "project.create", p.ID, map[string]any{"name": p.Name})
	return p, nil
}

func toolProjectRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if args.ProjectID == "" {
		return nil, shared.BadArg("projectId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	p, found, err := a.store.GetProject(ctx, args.ProjectID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("project not found")
	}
	requirements, err := a.store.ListRequirements(ctx, p.ID)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"project": p, "requirements": requirements}, nil
}

func toolProjectUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID   string  `json:"projectId"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("project_update is only allowed for leaders")
	}
	p, found, err := a.store.GetProject(ctx, args.ProjectID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("project not found")
	}
	if args.Name != nil {
		if verr := work.ValidateProjectCreate(*args.Name); verr != nil {
			return nil, verr
		}
		p.Name = *args.Name
	}
	if args.Description != nil {
		p.Description = *args.Description
	}
	if args.Status != nil {
		if verr := work.ValidateProjectPatch(true, *args.Status); verr != nil {
			return nil, verr
		}
		p.Status = *args.Status
	}
	p.UpdatedAt = nowString()
	if err := a.store.UpdateProject(ctx, p); err != nil {
		return nil, internal(err)
	}
	if p.Status == shared.ProjectArchived && a.workspace != nil {
		if err := a.workspace.RemoveProjectWorktrees(ctx, p.ID); err != nil {
			a.log.Warn("remove project worktrees failed", "projectId", p.ID, "error", err)
		}
	}
	return p, nil
}

func toolProjectList(ctx context.Context, a *App, agentID string, _ json.RawMessage) (any, error) {
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	list, err := a.store.ListProjects(ctx)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"projects": list}, nil
}

// ----- requirement tools -----

func toolRequirementCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID   string `json:"projectId"`
		Title       string `json:"title"`
		Goal        string `json:"goal"`
		Acceptance  string `json:"acceptance"`
		Constraints string `json:"constraints"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("requirement_create is only allowed for leaders")
	}
	in := work.RequirementInput{ProjectID: args.ProjectID, Title: args.Title, Goal: args.Goal, Acceptance: args.Acceptance, Constraints: args.Constraints}
	if verr := work.ValidateRequirementCreate(in); verr != nil {
		return nil, verr
	}
	if _, found, err := a.store.GetProject(ctx, args.ProjectID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, shared.NotFound("project not found")
	}
	now := nowString()
	r := shared.Requirement{
		ID:           id.New("req"),
		ProjectID:    args.ProjectID,
		Title:        strings.TrimSpace(args.Title),
		Goal:         args.Goal,
		Acceptance:   args.Acceptance,
		Constraints:  args.Constraints,
		OwnerAgentID: agentID,
		Status:       shared.RequirementOpen,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := a.store.CreateRequirement(ctx, r); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "requirement.create", r.ID, map[string]any{"projectId": r.ProjectID})
	// Stage1 16 §9: the platform creates the requirement board with the
	// requirement (main page placeholder; blocks are added via whiteboard tools).
	if a.boards != nil {
		page := shared.BoardPage{ID: "main", Title: r.Title, Blocks: []shared.BoardBlock{}}
		if err := a.boards.WritePage(ctx, r.ID, page); err != nil {
			a.log.Warn("create requirement board page failed", "requirementId", r.ID, "error", err)
		} else {
			a.gitTrigger("board-write", r.ID+" main")
		}
	}
	a.gitTrigger("requirement-create", r.Title)
	return r, nil
}

func toolRequirementRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if args.RequirementID == "" {
		return nil, shared.BadArg("requirementId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	r, found, err := a.store.GetRequirement(ctx, args.RequirementID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("requirement not found")
	}
	tasks, err := a.store.ListTasks(ctx, r.ID)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"requirement": r, "tasks": tasks}, nil
}

func toolRequirementUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string  `json:"requirementId"`
		Title         *string `json:"title"`
		Goal          *string `json:"goal"`
		Acceptance    *string `json:"acceptance"`
		Constraints   *string `json:"constraints"`
		Status        *string `json:"status"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	r, found, err := a.store.GetRequirement(ctx, args.RequirementID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("requirement not found")
	}
	if !work.CanEdit(agent.Role, agentID, r.OwnerAgentID) {
		return nil, shared.Forbidden("only the owning leader can update this requirement")
	}
	if args.Status != nil {
		if verr := work.ValidateRequirementPatch(true, *args.Status, "", false); verr != nil {
			return nil, verr
		}
		switch *args.Status {
		case shared.RequirementAccepted, shared.RequirementClosed:
			return nil, shared.Conflict("requirement closes only through acceptance (D1 §3.2)").
				WithHint("submit acceptance via acceptance_submit, then boss decides; boss can cancel/reopen via HTTP API")
		}
		r.Status = *args.Status
	}
	if args.Title != nil {
		if verr := work.ValidateRequirementPatch(false, "", *args.Title, true); verr != nil {
			return nil, verr
		}
		r.Title = *args.Title
	}
	if args.Goal != nil {
		r.Goal = *args.Goal
	}
	if args.Acceptance != nil {
		r.Acceptance = *args.Acceptance
	}
	if args.Constraints != nil {
		r.Constraints = *args.Constraints
	}
	r.UpdatedAt = nowString()
	if err := a.store.UpdateRequirement(ctx, r); err != nil {
		return nil, internal(err)
	}
	a.gitTrigger("requirement-update", r.ID)
	return r, nil
}

// ----- task tools -----

func toolTaskCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
		Title         string `json:"title"`
		Description   string `json:"description"`
		OwnerAgentID  string `json:"ownerAgentId"`
		Branch        string `json:"branch"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("task_create is only allowed for leaders")
	}
	if verr := work.ValidateTaskCreate(work.TaskInput{RequirementID: args.RequirementID, Title: args.Title, Description: args.Description}); verr != nil {
		return nil, verr
	}
	if _, found, err := a.store.GetRequirement(ctx, args.RequirementID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, shared.NotFound("requirement not found")
	}
	owner := args.OwnerAgentID
	if owner == "" {
		owner = agentID
	} else if _, found, err := a.store.GetAgent(ctx, owner); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, shared.NotFound("owner agent not found")
	}
	now := nowString()
	t := shared.Task{
		ID:            id.New("task"),
		RequirementID: args.RequirementID,
		Title:         strings.TrimSpace(args.Title),
		Description:   args.Description,
		Status:        shared.TaskBacklog,
		OwnerAgentID:  owner,
		Branch:        args.Branch,
		MRURL:         "",
		DependsOn:     "[]",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := a.store.CreateTask(ctx, t); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "task.create", t.ID, map[string]any{"requirementId": t.RequirementID})
	return t, nil
}

func toolTaskRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID string `json:"taskId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if args.TaskID == "" {
		return nil, shared.BadArg("taskId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	t, found, err := a.store.GetTask(ctx, args.TaskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	return t, nil
}

func toolTaskUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID       string  `json:"taskId"`
		Title        *string `json:"title"`
		Description  *string `json:"description"`
		Status       *string `json:"status"`
		OwnerAgentID *string `json:"ownerAgentId"`
		Branch       *string `json:"branch"`
		MRURL        *string `json:"mrUrl"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	t, found, err := a.store.GetTask(ctx, args.TaskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	if !work.CanEdit(agent.Role, agentID, t.OwnerAgentID) {
		return nil, shared.Forbidden("only the task owner or a leader can update this task")
	}
	if args.Status != nil {
		if verr := work.ValidateTaskPatch(true, *args.Status, false, ""); verr != nil {
			return nil, verr
		}
		t.Status = *args.Status
	}
	if args.Title != nil {
		if verr := work.ValidateTaskPatch(false, "", true, *args.Title); verr != nil {
			return nil, verr
		}
		t.Title = *args.Title
	}
	if args.Description != nil {
		if len(*args.Description) > work.DescriptionMaxLen {
			return nil, shared.BadArg("description is too long")
		}
		t.Description = *args.Description
	}
	if args.OwnerAgentID != nil {
		if *args.OwnerAgentID != "" {
			if _, found, err := a.store.GetAgent(ctx, *args.OwnerAgentID); err != nil {
				return nil, internal(err)
			} else if !found {
				return nil, shared.NotFound("owner agent not found")
			}
		}
		t.OwnerAgentID = *args.OwnerAgentID
	}
	if args.Branch != nil {
		t.Branch = *args.Branch
	}
	if args.MRURL != nil {
		t.MRURL = *args.MRURL
	}
	t.UpdatedAt = nowString()
	if err := a.store.UpdateTask(ctx, t); err != nil {
		return nil, internal(err)
	}
	return t, nil
}

func toolTaskList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string `json:"requirementId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if args.RequirementID == "" {
		return nil, shared.BadArg("requirementId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	list, err := a.store.ListTasks(ctx, args.RequirementID)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"tasks": list}, nil
}

// ----- task_assign / task_status / task_note (D3 §2.1 任务组, B3) -----

func toolTaskAssign(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID       string  `json:"taskId"`
		OwnerAgentID *string `json:"ownerAgentId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.TaskID) == "" {
		return nil, shared.BadArg("taskId is required")
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if actor.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("task_assign is leader-only")
	}
	task, found, err := a.store.GetTask(ctx, args.TaskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	owner := ""
	if args.OwnerAgentID != nil {
		owner = strings.TrimSpace(*args.OwnerAgentID)
	}
	if owner != "" && owner != agentID {
		target, found, err := a.store.GetAgent(ctx, owner)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			return nil, shared.NotFound("owner agent not found")
		}
		if target.Role != shared.RoleNiuma || target.LeaderID != agentID {
			return nil, shared.Forbidden("task owner must be one of this leader's niuma (or the leader themself)")
		}
	}
	now := nowString()
	task.OwnerAgentID = owner
	task.UpdatedAt = now
	if err := a.store.UpdateTask(ctx, task); err != nil {
		return nil, internal(err)
	}
	a.ensureTaskOwnerWorkspace(ctx, owner, task.RequirementID)
	a.audit(ctx, a.store, agentID, "task.assign", task.ID, map[string]any{"ownerAgentId": owner})
	return task, nil
}

func toolTaskStatus(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID string `json:"taskId"`
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.TaskID) == "" || strings.TrimSpace(args.Status) == "" {
		return nil, shared.BadArg("taskId and status are required")
	}
	if !work.ValidTaskStatus(args.Status) {
		return nil, shared.BadArg("invalid task status")
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	task, found, err := a.store.GetTask(ctx, args.TaskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	if !work.CanEdit(actor.Role, actor.ID, task.OwnerAgentID) {
		return nil, shared.Forbidden("only the task owner or a leader can update this task")
	}
	reason := strings.TrimSpace(args.Reason)
	if args.Status == shared.TaskBlocked && reason == "" {
		return nil, shared.BadArg("blocked tasks require a reason (blocked 必须有原因和下一步)")
	}
	now := nowString()
	var noteID string
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		task.Status = args.Status
		task.UpdatedAt = now
		if err := q.UpdateTask(ctx, task); err != nil {
			return err
		}
		if reason != "" {
			noteID = id.New("tnote")
			text := reason
			if args.Status == shared.TaskBlocked {
				text = "blocked: " + reason
			}
			if err := q.InsertTaskNote(ctx, shared.TaskNote{
				ID: noteID, TaskID: task.ID, AuthorID: actor.ID, Text: text, CreatedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "task.status", task.ID, map[string]any{"status": args.Status, "reason": reason})
	out := map[string]any{"task": task}
	if noteID != "" {
		out["noteId"] = noteID
	}
	return out, nil
}

func toolTaskNote(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		TaskID string `json:"taskId"`
		Text   string `json:"text"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.TaskID) == "" || strings.TrimSpace(args.Text) == "" {
		return nil, shared.BadArg("taskId and text are required")
	}
	if len(args.Text) > work.DescriptionMaxLen {
		return nil, shared.BadArg("note text is too long")
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	task, found, err := a.store.GetTask(ctx, args.TaskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	if !work.CanEdit(actor.Role, actor.ID, task.OwnerAgentID) {
		return nil, shared.Forbidden("only the task owner or a leader can note this task")
	}
	note := shared.TaskNote{
		ID: id.New("tnote"), TaskID: task.ID, AuthorID: actor.ID,
		Text: strings.TrimSpace(args.Text), CreatedAt: nowString(),
	}
	if err := a.store.InsertTaskNote(ctx, note); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "task.note", task.ID, map[string]any{"noteId": note.ID})
	return note, nil
}
