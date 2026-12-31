package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// registerWorkTools adds the M3 work-domain tools and project/issue/task
// read/create/update surface (D3 §2.1).
func registerWorkTools() {
	registerTool("project_create", "创建项目（仅 CoS）。位置二选一：repo（repoUrl/defaultBranch）或机器目录（nodeId + directory）。", `{
		"type":"object","properties":{
			"name":{"type":"string"},
			"description":{"type":"string"},
			"repoUrl":{"type":"string"},
			"defaultBranch":{"type":"string"},
			"nodeId":{"type":"string"},
			"directory":{"type":"string"}
		},"required":["name"],"additionalProperties":false}`, toolProjectCreate)
	registerTool("project_read", "读取项目详情（含 issue 列表）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolProjectRead)
	registerTool("project_update", "更新项目（仅 CoS）。空字符串清除位置/描述等字段；status=archived 归档、active 取消归档。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"name":{"type":"string"},
			"description":{"type":"string"},
			"repoUrl":{"type":"string"},
			"defaultBranch":{"type":"string"},
			"nodeId":{"type":"string"},
			"directory":{"type":"string"},
			"status":{"type":"string","enum":["active","archived"]}
		},"required":["projectId"],"additionalProperties":false}`, toolProjectUpdate)
	registerTool("project_list", "列出项目。", `{"type":"object","properties":{},"additionalProperties":false}`, toolProjectList)
	registerTool("work_overview", "全局工作概览（仅 CoS，只读实时计算）：进行中项目的 issue 计数与当前 issue 摘要（阶段 stage：developing|awaiting_gate|gate_passed|awaiting_evidence|awaiting_acceptance|accepted、owner、lastUpdate、waitingOn/阻塞、branch/mrUrl）；等在 CoS 的 Final Rollup/Proposal 请求与未分配 issue；每个 Leader/Niuma 的在手 issue/task 与运行状态；顶部 attention 队列（等待中的 request、stalled/error、超期无更新、idle 但 task in_progress，按 issue/agent 归并去重）；gate 为 #51 占位（当前 null）；pendingHandbacks 为待审批的 pending handback（按 task/issue 归组，含提交者、age、stale>24h）。可用 issueId / agentId 取子集。", `{
		"type":"object","properties":{
			"issueId":{"type":"string","description":"可选：只看该 issue 相关子集（projects[].issues、agents、attention、awaitingCoS）"},
			"agentId":{"type":"string","description":"可选：只看该 Leader/Niuma 相关子集"}
		},"additionalProperties":false}`, toolWorkOverview)
	registerTool("playbook_read", "读取项目 Playbook（任意角色可读）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolPlaybookRead)
	registerTool("playbook_update", "更新项目 Playbook（仅 CoS）。覆盖保存整篇 Markdown。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"content":{"type":"string"}
		},"required":["projectId","content"],"additionalProperties":false}`, toolPlaybookUpdate)
	registerTool("issue_create", "创建 issue（仅 CoS）。默认草稿（draft），默认优先级 medium，自动分配项目内编号；track 必须为空或 Playbook 中已有 Track 名。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string","description":"背景和想要的结果"},
			"frame":{"type":"string"},
			"track":{"type":"string"},
			"priority":{"type":"string","enum":["high","medium","low"]},
			"ownerAgentId":{"type":"string","description":"可选：负责此 issue 的在职 leader agentId；省略时无 leader owner"},
			"waitingOnIssueId":{"type":"string","description":"可选：同项目内等待的 issue id"}
		},"required":["projectId","title"],"additionalProperties":false}`, toolIssueCreate)
	registerTool("issue_list", "列出 issue（任意角色可读）。可按项目/状态/优先级/Track/负责人筛选；默认不含已归档。状态：draft（草稿）、discussing（需求讨论/定稿中）、ready（定稿待做）、in_progress（进行中）、accepted（已完成）、cancelled（已取消）；legacy accepting/rejected 显示为 in_progress、closed 显示为 accepted。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"status":{"type":"string","enum":["draft","discussing","ready","in_progress","accepted","cancelled"]},
			"track":{"type":"string"},
			"ownerAgentId":{"type":"string"},
			"priority":{"type":"string","enum":["high","medium","low"]},
			"includeArchived":{"type":"boolean"}
		},"additionalProperties":false}`, toolIssueList)
	registerTool("issue_read", "读取 issue 详情（含任务、项目摘要、完整 Playbook 与 Tracks）。任意角色可读。", `{
		"type":"object","properties":{"issueId":{"type":"string"}},"required":["issueId"],"additionalProperties":false}`, toolIssueRead)
	registerTool("issue_update", "更新 issue。CoS 可改全部字段（含 owner、状态、归档）；Leader 只能改自己负责 issue 的 frame 且不能带其它字段；Niuma 不可改。状态只能是 draft/discussing/ready/in_progress/cancelled（不能直接设 accepted；完成走 Leader 的 final_rollup 请求卡 + CoS 的 decision 批准，归档仅完成/取消可设 archived=true）。状态流转由人明确确认，系统只建议不自动翻；允许的流转：draft/discussing/ready/in_progress 之间可前进或退回（draft↔discussing↔ready→in_progress），任一活跃态可 cancelled，accepted/cancelled 可重开回 ready/in_progress/discussing。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"frame":{"type":"string"},
			"track":{"type":"string"},
			"priority":{"type":"string","enum":["high","medium","low"]},
			"waitingOnIssueId":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"在职 leader agentId；空字符串释放负责人"},
			"status":{"type":"string","enum":["draft","discussing","ready","in_progress","cancelled"]},
			"archived":{"type":"boolean"}
		},"required":["issueId"],"additionalProperties":false}`, toolIssueUpdate)
	registerTool("issue_owner", "issue 归属管理（仅 CoS）。CoS 可 claim（须指定在职 leader）/transfer/release，不受 in-flight 守卫拦截；目标是 active 且未归档的 leader。Leader/Niuma 不可调用（TOOL_FORBIDDEN）；leader 只能通过 issue_update 改自己负责 issue 的 Frame，其它写入受现有 task/白板 in-flight 守卫保护。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"action":{"type":"string","enum":["claim","transfer","release"]},
			"ownerAgentId":{"type":"string","description":"仅 CoS：claim 必填目标 active leader；transfer 必填目标 active leader；release 省略或空"},
			"reason":{"type":"string","description":"可选：写入审计的原因"}
		},"required":["issueId","action"],"additionalProperties":false}`, toolIssueOwner)
	registerTool("issue_docs_list", "列出 issue 的关联文档（任意角色可读）：返回该 issue 关联的项目知识库文档列表（path/title/addedBy/addedAt/sortOrder），按查看者读权限过滤（无读权限的文档不返回、不泄露标题）。原文档已从项目知识库删除的条目标 missing=true、available=false 且不返回 title（只用 path 标「已失效」）。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"}
		},"required":["issueId"],"additionalProperties":false}`, toolIssueDocsList)
	registerTool("issue_docs_add", "给 issue 关联一个项目知识库文档（CoS 任意 issue；Leader 仅自己负责的 issue；Niuma 不可写）。path 必须是该 issue 所在项目知识库里存在且调用者可读的相对路径；外链/URL、绝对路径、'..'、不存在的路径都拒绝为 BAD_ARG。同 issue+path 幂等（重复添加不报错、added=false）；可选 title（默认用文件名）与 sortOrder；成功写审计 issue.doc.add。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"path":{"type":"string","description":"项目知识库相对路径（如 docs/design.md），必须是已存在的文档；不接受 URL/外链"},
			"title":{"type":"string","description":"可选显示名（≤300）；省略时用文件名"},
			"sortOrder":{"type":"integer","description":"可选排序位置（小的在前）"}
		},"required":["issueId","path"],"additionalProperties":false}`, toolIssueDocsAdd)
	registerTool("issue_docs_remove", "移除 issue 的关联文档（CoS 任意 issue；Leader 仅自己负责的 issue；Niuma 不可写）。按 issueId+path 幂等删除（不存在不报错、removed=false）；成功写审计 issue.doc.remove。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"path":{"type":"string","description":"关联文档的项目知识库相对路径"}
		},"required":["issueId","path"],"additionalProperties":false}`, toolIssueDocsRemove)
	registerTool("task_create", "创建任务（CoS 任意 issue；Leader 只能在自己负责的 issue；Niuma 拒绝）。dependsOn 是同项目任务 id 数组；显式 ownerAgentId 必须是可运行的 Niuma（Leader/CoS 等其他角色拒绝并报 owner must be a niuma）并自动置 in_progress；省略时任务为 backlog、owner 默认为创建者。仍接受旧 description 作为兼容字段。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"title":{"type":"string"},
			"completionCriteria":{"type":"string","description":"怎样算完成"},
			"brief":{"type":"string","description":"Brief（Markdown）"},
			"dependsOn":{"type":"array","items":{"type":"string"},"description":"依赖的同项目任务 id 列表"},
			"ownerAgentId":{"type":"string","description":"可选：可运行 Niuma（starting/idle/running/stalled）；其他角色拒绝；省略时默认为创建者"},
			"branch":{"type":"string"},
			"description":{"type":"string","description":"兼容旧字段"}
		},"required":["issueId","title"],"additionalProperties":false}`, toolTaskCreate)
	registerTool("task_read", "读取任务详情（任意角色可读）：顶层保持任务字段（含 brief、completionCriteria、dependsOnIds 与派工锚点 threadRootId/dispatchMessageId/dispatchRoomId），并附带 project、playbookInfo（Playbook 元信息：projectId/available/bytes/lines/included 与读取提示）与所属 issue 摘要。有锚点时 handbackReplyHint = \"room_say reply_to=<threadRootId>\"，anchorNote 标明这是本 task 的回复入口；无锚点旧 task 的锚点字段与 handbackReplyHint 为空、anchorNote 写明「无派工锚点」且不阻塞（照常可读、照常交 Handback 请求卡）。默认不内联 Playbook（playbook 为空串），整篇用 playbook_read 读取；显式传 includePlaybook=true 时在 playbook 字段返回完整 Playbook（空回退起步稿）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"includePlaybook":{"type":"boolean","description":"可选，默认 false：true 时在 playbook 字段内联完整 Playbook（空回退起步稿）；默认只返回 playbookInfo，整篇用 playbook_read 读取"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskRead)
	registerTool("task_update", "更新任务。CoS 可改任意任务的所有字段（不受旧 in-flight guard 拦截）；Leader 只能改自己负责 issue 下的任务；Niuma 只能改自己负责的任务的 status、branch、mrUrl，带其它字段整单拒绝，且 status 不能设 done/cancelled（done 走 room_say Handback 请求卡由 Leader 批准，cancelled 由 CoS/负责该 issue 的 Leader 设）。dependsOn 为任务 id 数组；变更 ownerAgentId 时目标必须是可运行的 Niuma 或调用者自己（空字符串清空；Leader/CoS 等其他角色拒绝），成功写 task.assign。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"title":{"type":"string"},
			"completionCriteria":{"type":"string","description":"怎样算完成"},
			"brief":{"type":"string","description":"Brief（Markdown）"},
			"dependsOn":{"type":"array","items":{"type":"string"},"description":"依赖的同项目任务 id 列表"},
			"description":{"type":"string","description":"兼容旧字段"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"],"description":"Niuma 不能设 done（用 room_say Handback 请求卡等 Leader 批准）或 cancelled（由 CoS/负责该 issue 的 Leader 设）"},
			"ownerAgentId":{"type":"string"},
			"branch":{"type":"string"},
			"mrUrl":{"type":"string"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskUpdate)
	registerTool("task_list", "列出某个 issue 下的任务（任意角色可读；含 number、completionCriteria、brief、dependsOnIds、派工锚点 threadRootId/dispatchMessageId/dispatchRoomId 与 handbackReplyHint）。有锚点时 handbackReplyHint = \"room_say reply_to=<threadRootId>\"；无锚点旧 task 这些字段为空（不阻塞，照常可读可交 Handback）。", `{
		"type":"object","properties":{"issueId":{"type":"string"}},"required":["issueId"],"additionalProperties":false}`, toolTaskList)
	registerTool("task_assign", "把任务指派给可运行的 niuma（只能 CoS 或负责该 issue 的 Leader；leader 仅自己的 niuma，cos 可指派任意 niuma）或自己/置空；目标 owner 必须是自己或 Niuma（不能指派给 runnable 的 Leader/CoS），且必须可运行（starting/idle/running/stalled），stopped/error/archived/created/missing 显式拒绝并写 task.assign.rejected 审计（不自动启动/改派）；成功指派到可运行目标时任务自动置 in_progress（task.assign 审计记录 fromStatus/toStatus），置空时 in_progress 回 backlog。D3 §2.1 任务组。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"niuma agentId 或调用者自己的 agentId；空字符串/null 表示回收；其他 Leader/CoS 会被拒绝"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskAssign)
	registerTool("task_status", "更新任务状态（CoS、负责该 issue 的 Leader 或任务自己的 Niuma；任务自己的 Niuma 不能设 done（用 room_say Handback 请求卡由 Leader 批准）或 cancelled（由 CoS/负责该 issue 的 Leader 设）；legacy blocked 必须带原因，写入任务备注）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"],"description":"Niuma 不能设 done（用 room_say Handback 请求卡等 Leader 批准）或 cancelled（由 CoS/负责该 issue 的 Leader 设）"},
			"reason":{"type":"string","description":"blocked 或状态变化说明"}
		},"required":["taskId","status"],"additionalProperties":false}`, toolTaskStatus)
	registerTool("task_note", "给任务追加一条备注（CoS、负责该 issue 的 Leader 或任务自己的 Niuma；写 task_notes 表）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"text":{"type":"string"}
		},"required":["taskId","text"],"additionalProperties":false}`, toolTaskNote)
	registerTool("request_withdraw", "提交者撤回自己尚未裁决的 handback 请求（裁决前；已裁决/已撤回/已 superseded 返回 CONFLICT，非作者 FORBIDDEN）。替换 = 重发一张同 task 的 handback 卡，旧卡自动 superseded。", `{
		"type":"object","properties":{
			"requestMessageId":{"type":"string","description":"pending handback 请求的消息 id（见 work_overview.pendingHandbacks 或 room_read）"}
		},"required":["requestMessageId"],"additionalProperties":false}`, toolRequestWithdraw)
}

// ----- project tools -----

func toolProjectCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args ProjectCreateInput
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("project_create is only allowed for the cos")
	}
	return a.CreateProjectBy(ctx, agentID, args)
}

func toolProjectRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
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
	p = work.ApplyStarterPlaybook(p)
	issues, err := a.store.ListIssues(ctx, p.ID)
	if err != nil {
		return nil, internal(err)
	}
	issues, err = a.decorateIssues(ctx, a.store, issues)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"project": p, "issues": displayIssuesCopy(issues)}, nil
}

func toolProjectUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID     string  `json:"projectId"`
		Name          *string `json:"name"`
		Description   *string `json:"description"`
		RepoURL       *string `json:"repoUrl"`
		DefaultBranch *string `json:"defaultBranch"`
		NodeID        *string `json:"nodeId"`
		Directory     *string `json:"directory"`
		Status        *string `json:"status"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("project_update is only allowed for the cos")
	}
	return a.UpdateProjectBy(ctx, agentID, args.ProjectID, ProjectPatchInput{
		Name:          args.Name,
		Description:   args.Description,
		RepoURL:       args.RepoURL,
		DefaultBranch: args.DefaultBranch,
		NodeID:        args.NodeID,
		Directory:     args.Directory,
		Status:        args.Status,
	})
}

func toolProjectList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	if derr := decodeArgsStrict(raw, &struct{}{}); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	list, err := a.store.ListProjects(ctx)
	if err != nil {
		return nil, internal(err)
	}
	for i := range list {
		list[i] = work.ApplyStarterPlaybook(list[i])
	}
	return map[string]any{"projects": list}, nil
}

func toolPlaybookRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	projectID, content, updatedAt, err := a.ReadProjectPlaybook(ctx, args.ProjectID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"projectId": projectID, "content": content, "updatedAt": updatedAt}, nil
}

func toolPlaybookUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string  `json:"projectId"`
		Content   *string `json:"content"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("playbook_update is only allowed for the cos")
	}
	if args.Content == nil {
		return nil, shared.BadArg("content is required")
	}
	projectID, content, updatedAt, err := a.UpdateProjectPlaybook(ctx, agentID, args.ProjectID, *args.Content)
	if err != nil {
		return nil, err
	}
	return map[string]any{"projectId": projectID, "content": content, "updatedAt": updatedAt}, nil
}

// ----- issue tools -----

func toolIssueCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args IssueCreateInput
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("issue_create is only allowed for the cos")
	}
	// The tool always creates 待处理 (draft); status is not part of the
	// issue_create schema (only Boss HTTP create may pass status). Reject a
	// direct completed/open status instead of silently honouring it.
	statusArg := strings.TrimSpace(args.Status)
	if statusArg != "" && statusArg != shared.IssueDraft {
		if verr := validateIssueCreateStatus(statusArg); verr != nil {
			return nil, verr
		}
		return nil, shared.BadArg("issue_create always creates draft issues; omit status or pass status=draft")
	}
	args.Status = ""
	return a.CreateIssueBy(ctx, agentID, args)
}

func toolIssueList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID       string `json:"projectId"`
		Status          string `json:"status"`
		Track           string `json:"track"`
		OwnerAgentID    string `json:"ownerAgentId"`
		Priority        string `json:"priority"`
		IncludeArchived bool   `json:"includeArchived"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	issues, err := a.ListIssues(ctx, IssueListFilter{
		ProjectID:       args.ProjectID,
		Status:          args.Status,
		Track:           args.Track,
		OwnerAgentID:    args.OwnerAgentID,
		Priority:        args.Priority,
		IncludeArchived: args.IncludeArchived,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"issues": issues}, nil
}

func toolIssueRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID string `json:"issueId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.IssueID) == "" {
		return nil, shared.BadArg("issueId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	res, err := a.ReadIssue(ctx, args.IssueID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"issue":    res.Issue,
		"tasks":    res.Tasks,
		"project":  res.Project,
		"playbook": res.Playbook,
		"tracks":   res.Tracks,
	}, nil
}

func toolIssueUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID          string  `json:"issueId"`
		Title            *string `json:"title"`
		Goal             *string `json:"goal"`
		Frame            *string `json:"frame"`
		Track            *string `json:"track"`
		Priority         *string `json:"priority"`
		WaitingOnIssueID *string `json:"waitingOnIssueId"`
		OwnerAgentID     *string `json:"ownerAgentId"`
		Status           *string `json:"status"`
		Archived         *bool   `json:"archived"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.IssueID) == "" {
		return nil, shared.BadArg("issueId is required")
	}
	return a.UpdateIssueBy(ctx, agentID, args.IssueID, IssuePatchInput{
		Title:            args.Title,
		Goal:             args.Goal,
		Frame:            args.Frame,
		Track:            args.Track,
		Priority:         args.Priority,
		WaitingOnIssueID: args.WaitingOnIssueID,
		OwnerAgentID:     args.OwnerAgentID,
		Status:           args.Status,
		Archived:         args.Archived,
		present:          rawArgKeys(raw),
	})
}
