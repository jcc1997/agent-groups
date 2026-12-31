package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"agent-groups/internal/domain/shared"
)

// permissionsSchemaJSON is the shared permissions object schema for
// agent_update and worker_config (camelCase permission keys; partial updates
// merge per key, snake_case keys are rejected with BAD_ARG).
const permissionsSchemaJSON = `{"type":"object","description":"权限开关（camelCase 键名；部分更新只改传入的键，未传的保留；也接受 UI 别名 allowWorkspaceOps/allowNetwork/dangerousNeedsApproval）：allowCreateNiuma、maxNiuma(1..20)、requireApproval、workspaceAccess、networkAccess","properties":{"allowCreateNiuma":{"type":"boolean","description":"是否允许创建 niuma（leader 权限）"},"maxNiuma":{"type":"integer","minimum":1,"maximum":20,"description":"最多同时 niuma 数（leader 权限，1..20）"},"requireApproval":{"type":"boolean"},"workspaceAccess":{"type":"boolean"},"networkAccess":{"type":"boolean"}}}`

// ----- M7 management surface (B3): boss-level agent_* tools, cos only -----
//
// These seven MCP tools mirror the boss HTTP /api/v1/agents control plane. Only
// the global cos may call them (the boss uses HTTP); leaders/niuma keep
// their existing worker_* tools. The handlers reuse the same app use cases as
// the HTTP API and only add: role enforcement, JSON argument shaping, compact
// projections and audit attribution. The actor is the authenticated cos
// id; delegated_by=boss is derived server-side (never trusted from the client).

func registerAgentAdminTools() {
	registerTool("agent_list", "列出 agent（leader/niuma；默认排除 cos，可按 role/leaderId/status 过滤），含实时只读状态：status、working/workingRoomId/workingSince、currentRoom、currentTaskId/currentTaskTitle、lastTurn、lastActivityAt、lastMessage 摘要、processState/sessionState/nodeStatus/nodeName。仅 cos 可调用（管理面）。", `{
		"type":"object","properties":{
			"role":{"type":"string","enum":["leader","niuma","cos"],"description":"可选：按角色过滤；省略时默认排除 cos"},
			"leaderId":{"type":"string","description":"可选：只列属于该 leader 的 niuma"},
			"status":{"type":"string","description":"可选：按生命周期状态过滤（created|starting|idle|running|stalled|stopped|error|archived）"}
		},"additionalProperties":false}`, toolAgentList)

	registerTool("agent_get", "读取一个 agent 的详情（身份/状态/配置/生效配置/当前 site/room）。仅 cos 可调用。", `{
		"type":"object","properties":{"agentId":{"type":"string","description":"agent id"}},
		"required":["agentId"],"additionalProperties":false}`, toolAgentGet)

	registerTool("agent_create", "创建 leader 或 niuma（role=leader|niuma，默认 leader；禁止创建 cos）。仅 cos 可调用。返回 agent 与一次性 token；niuma 会立即启动并返回 roomId，leader 创建后需 agent_start。省略 name 时由内部 names 生成器生成 slug 与展示名（如 Brave Alice）；除非明确指定显示名，否则不要传 name，也不要自己编名字。", `{
		"type":"object","properties":{
			"role":{"type":"string","enum":["leader","niuma"],"description":"leader（默认）或 niuma"},
			"name":{"type":"string","description":"可选；除非明确指定显示名，否则省略 name，由内部 names 生成器按 slug 生成展示名（如 Brave Alice），不要自己编名字"},
			"slug":{"type":"string","description":"可选：指定 agent id（仅 leader；^[a-z0-9]+(-[a-z0-9]+)*$）"},
			"runtime":{"type":"string","description":"dsh|codex|claude|pi|opencode|fake（leader 必填；niuma 缺省继承 leader）"},
			"model":{"type":"string","description":"照 node_list 返回的 models 原样填（OpenCode 为 provider/model，如 opencode-go/deepseek-v4.1-flash；Claude 为 sonnet/opus/haiku）"},
			"provider":{"type":"string","description":"可选；OpenCode 在 model 已含 provider/ 前缀时以 model 为准，其它 runtime 原样传"},
			"leaderId":{"type":"string","description":"role=niuma 时必填：所属 leader 的 agentId"},
			"prompt":{"type":"string","description":"角色 system prompt / niuma 专属 prompt（可选；niuma 缺省回退内置 niuma-default 角色提示词）"},
			"skills":{"type":"array","items":{"type":"string"},"description":"技能仓库 id 列表"},
			"projectId":{"type":"string","description":"默认项目（leader）/ 所属项目（niuma）"},
			"defaultProjectId":{"type":"string","description":"projectId 的别名"},
			"roleTemplate":{"type":"string","enum":["general","dev","qa"]},
			"language":{"type":"string","enum":["zh","en"],"description":"可选，zh|en，默认 zh；仅写入环境变量 AG_AGENT_LANGUAGE 作为提示，不翻译内置提示词、skill、工具描述或错误提示（均为中文）"},
			"nodeId":{"type":"string","description":"执行节点 id（可选；先用 node_list 看在线节点及其 runtime/模型。缺省：leader 用 local/CoS 所在节点，niuma 跟随 leader 的节点。可指定别的在线节点把 agent 建在那台机器上；节点须在线、兼容并上报该 runtime/模型）"},
			"maxNiuma":{"type":"integer","minimum":1,"maximum":20,"description":"leader 权限：最多 niuma 数"},
			"allowCreateNiuma":{"type":"boolean","description":"leader 权限：是否允许创建 niuma"},
			"inherit":{"type":"boolean","description":"niuma 是否继承 leader 配置（默认 true）"},
			"inheritLeaderConfig":{"type":"boolean","description":"leader 配置继承标记"},
			"config":{"type":"object","description":"额外 agent 配置 merge patch（permissions/prompts 等）"}
		},"additionalProperties":false}`, toolAgentCreate)

	registerTool("agent_update", "修改 agent 配置（name/runtime/model/provider/prompt/skills/roleTemplate/language/permissions/projectId/inherit/nodeId 等 merge patch；不能改 role；未知配置键返回 BAD_ARG；permissions 为 camelCase 键的对象，按字段深合并，例如 permissions.maxNiuma/permissions.allowCreateNiuma）。仅 cos 可调用。", `{
		"type":"object","properties":{
			"agentId":{"type":"string","description":"要修改的 agentId"},
			"name":{"type":"string"},"runtime":{"type":"string"},"model":{"type":"string","description":"照 node_list 返回的 models 原样填（OpenCode 为 provider/model；Claude 为 sonnet/opus/haiku）"},"provider":{"type":"string","description":"可选；OpenCode 在 model 已含 provider/ 前缀时以 model 为准，其它 runtime 原样传"},
			"prompt":{"type":"string"},"skills":{"type":"array","items":{"type":"string"}},
			"roleTemplate":{"type":"string"},"language":{"type":"string","enum":["zh","en"],"description":"可选，zh|en；仅写入环境变量 AG_AGENT_LANGUAGE 作为提示，不翻译内置提示词、skill、工具描述或错误提示（均为中文）"},"permissionMode":{"type":"string","enum":["workspace-write","danger-full-access","read-only"]},
			"personaTemplateId":{"type":"string"},
			"projectId":{"type":"string","description":"默认/所属项目 id；写入 config.defaultProjectId"},
			"inherit":{"type":"boolean","description":"是否继承 leader 配置；写入 config.inheritLeaderConfig"},
			"defaultProjectId":{"type":"string","description":"projectId 的兼容别名"},
			"inheritLeaderConfig":{"type":"boolean","description":"inherit 的兼容别名"},
			"permissions":`+permissionsSchemaJSON+`,"nodeId":{"type":"string","description":"执行节点 id（仅创建后、启动前可改；启动后可改的只有 runtime/model/provider 等，改 nodeId 返回 NODE_IMMUTABLE，需停掉后在目标节点新建）"},
			"patch":{"type":"object","description":"可选：显式包裹的 config merge-patch（也可直接把字段平铺在参数里；允许键：defaultProjectId、inheritLeaderConfig、language、model、permissionMode、permissions、personaTemplateId、prompt、provider、roleTemplate、runtime、skills）"},
			"config":{"type":"object","description":"可选：显式包裹的 config merge-patch（同 patch；允许键同 patch）"}
		},"required":["agentId"],"additionalProperties":false}`, toolAgentUpdate)

	registerTool("agent_start", "启动一个 agent（幂等；已运行则直接返回）。仅 cos 可调用。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolAgentStart)

	registerTool("agent_stop", "停止一个 agent。仅 cos 可调用。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolAgentStop)

	registerTool("agent_delete", "软归档一个 agent（停止运行时 + 吊销 token + status=archived，保留历史）。不能删除 cos。仅 cos 可调用。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolAgentDelete)

	registerTool("agent_restart", "重启一个 agent（停止后用最新配置/模型重新启动；runtime 不变时保留同一 session，runtime 改变后用新 session；改 model/runtime/provider 后或 error 恢复时用）。支持 agentIds 批量（与 agentId 二选一；逐个执行，部分失败不中断；显式操作，不自动、不重放）。仅 cos 可调用；不能操作 cos；正常管理 Leader 的 runtime，对 Niuma 仅作全局兜底。", `{
		"type":"object","properties":{
			"agentId":{"type":"string","description":"单个 agentId（与 agentIds 二选一）"},
			"agentIds":{"type":"array","items":{"type":"string"},"description":"批量：agentId 列表（与 agentId 二选一；去重后最多 20 个；逐个执行，部分失败不中断）"}
		},"anyOf":[{"required":["agentId"]},{"required":["agentIds"]}],"additionalProperties":false}`, toolAgentRestart)

	registerTool("agent_continue", "让一个 agent 继续被打断/未完成的工作（error/stopped/created 先按最新配置恢复运行，idle 直接发系统继续提示；可带 note 说明管理者修了什么；每次调用都会发送一条新的继续提示；running/starting/stalled 需等待或先 stop/restart；不重放旧消息）。支持 agentIds 批量（与 agentId 二选一；逐个执行，部分失败不中断；显式操作，不自动、不重放）；返回附 pendingNiuma/hint 提示仍在 error 且其 Leader 已恢复的 Niuma。仅 cos 可调用；不能操作 cos；正常优先让 Leader 用 worker_continue 处理 Niuma。", `{
		"type":"object","properties":{
			"agentId":{"type":"string","description":"单个 agentId（与 agentIds 二选一）"},
			"agentIds":{"type":"array","items":{"type":"string"},"description":"批量：agentId 列表（与 agentId 二选一；去重后最多 20 个；逐个执行，部分失败不中断）"},
			"note":{"type":"string","description":"可选：给 Agent 的说明（如已修改的 model/配置；最多 1000 字）"}
		},"anyOf":[{"required":["agentId"]},{"required":["agentIds"]}],"additionalProperties":false}`, toolAgentContinue)

	registerTool("agent_reset_session", "清空一个 agent 的持久会话（运行中则 stop→清 session→start；未运行只清 session）；不删知识/历史。仅 cos 可调用；不能操作 cos。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolAgentResetSession)

	registerTool("delivery_requeue", "手动重投一条 failed 投递行（保留原 id/seq/message_ids，重置重试预算）并交由自动排水发送。仅 cos 可调用；目标 agent 必须可运行、消息存在、房间是当前 site。", `{
		"type":"object","properties":{
			"deliveryId":{"type":"string","description":"要重投的 delivery id"},
			"reason":{"type":"string","description":"可选：重投原因（写入审计）"}
		},"required":["deliveryId"],"additionalProperties":false}`, toolDeliveryRequeue)
}

// loadCoSActor resolves the caller and enforces the cos-only rule
// shared by the agent_* and settings_* management tools.
func loadCoSActor(ctx context.Context, a *App, agentID string) (shared.Agent, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	if agent.Role != shared.RoleCoS {
		return shared.Agent{}, shared.ForbiddenTool("agent_* / settings_* tools are only allowed for the cos").
			WithHint("only the CoS can call agent_* / settings_* tools; leaders manage their own niuma with worker_list/worker_config/worker_spawn/worker_start/worker_restart/worker_continue/worker_archive; ask the CoS to make this change")
	}
	return agent, nil
}

// adminAgentView is the compact agent projection returned by the management
// tools (identity/lifecycle/site/room — never config or token secrets).
func adminAgentView(agent shared.Agent) map[string]any {
	out := compactAgent(agent)
	if agent.CreatedAt != "" {
		out["createdAt"] = agent.CreatedAt
	}
	if agent.UpdatedAt != "" {
		out["updatedAt"] = agent.UpdatedAt
	}
	if agent.ArchivedAt != "" {
		out["archivedAt"] = agent.ArchivedAt
	}
	if agent.UnreadCount != 0 {
		out["unreadCount"] = agent.UnreadCount
	}
	// Realtime read-only projections (never tokens/configs): the in-memory
	// working indicator, the agent's site room, the last turn outcome and the
	// node/runtime state, so agent_list answers "what is it doing right now".
	if agent.Working {
		out["working"] = true
		if agent.WorkingRoomID != "" {
			out["workingRoomId"] = agent.WorkingRoomID
		}
		if agent.WorkingSince != "" {
			out["workingSince"] = agent.WorkingSince
		}
	}
	if agent.CurrentRoom != nil {
		out["currentRoom"] = agent.CurrentRoom
	}
	if agent.LastTurn != nil {
		out["lastTurn"] = agent.LastTurn
	}
	if agent.LastTurn != nil && agent.LastTurn.At != "" {
		out["lastActivityAt"] = agent.LastTurn.At
	} else if agent.UpdatedAt != "" {
		out["lastActivityAt"] = agent.UpdatedAt
	}
	if agent.ProcessState != "" {
		out["processState"] = agent.ProcessState
	}
	if agent.SessionState != "" {
		out["sessionState"] = agent.SessionState
	}
	if agent.NodeStatus != "" {
		out["nodeStatus"] = agent.NodeStatus
	}
	if agent.NodeName != "" {
		out["nodeName"] = agent.NodeName
	}
	if msg := strings.TrimSpace(agent.LastMessage); msg != "" {
		out["lastMessage"] = truncateRunes(msg, roomListSnippetRunes)
	}
	return out
}

func adminSortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func adminAgentDetailView(detail shared.AgentDetail) map[string]any {
	out := map[string]any{
		"agent":         adminAgentView(detail.Agent),
		"roomId":        detail.RoomID,
		"currentRoomId": detail.CurrentRoomID,
	}
	if len(detail.Config) > 0 {
		out["config"] = json.RawMessage(detail.Config)
	}
	if len(detail.EffectiveConfig) > 0 {
		out["effectiveConfig"] = json.RawMessage(detail.EffectiveConfig)
	}
	if detail.CurrentRoom != nil {
		out["currentRoom"] = detail.CurrentRoom
	}
	if len(detail.Inherited) > 0 {
		out["inherited"] = detail.Inherited
	}
	if detail.Workspace != nil {
		out["workspace"] = detail.Workspace
	}
	if detail.Worktree != "" {
		out["worktree"] = detail.Worktree
	}
	if detail.Branch != "" {
		out["branch"] = detail.Branch
	}
	if detail.HotReloaded {
		out["hotReloaded"] = true
	}
	if detail.Warning != "" {
		out["warning"] = detail.Warning
	}
	return out
}

func toolAgentList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	if _, err := loadCoSActor(ctx, a, agentID); err != nil {
		return nil, err
	}
	var args struct {
		Role     string `json:"role"`
		LeaderID string `json:"leaderId"`
		Status   string `json:"status"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	role := strings.TrimSpace(args.Role)
	switch role {
	case "", shared.RoleLeader, shared.RoleNiuma, shared.RoleCoS:
	default:
		return nil, shared.BadArg("role must be leader|niuma|cos")
	}
	list, err := a.ListAgentsFiltered(ctx, strings.TrimSpace(args.LeaderID), role)
	if err != nil {
		return nil, err
	}
	statusFilter := strings.TrimSpace(args.Status)
	items := make([]map[string]any, 0, len(list))
	for _, agent := range list {
		if statusFilter != "" && agent.Status != statusFilter {
			continue
		}
		view := adminAgentView(agent)
		// #98 T2: for currently errored agents, add the read-only recovery
		// context (provider, error age, Leader status, who must act, shared
		// cause) so the CoS sees the affected-agent list in one call.
		a.addAgentErrorRecoveryContext(ctx, agent, view)
		items = append(items, view)
	}
	return map[string]any{"agents": items}, nil
}

func toolAgentGet(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	if _, err := loadCoSActor(ctx, a, agentID); err != nil {
		return nil, err
	}
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	target := strings.TrimSpace(args.AgentID)
	if target == "" {
		return nil, shared.BadArg("agentId is required")
	}
	detail, err := a.GetAgentDetail(ctx, target)
	if err != nil {
		return nil, err
	}
	return adminAgentDetailView(detail), nil
}

func toolAgentCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		Role                string               `json:"role"`
		Name                string               `json:"name"`
		Slug                string               `json:"slug"`
		Runtime             string               `json:"runtime"`
		Model               string               `json:"model"`
		Provider            string               `json:"provider"`
		LeaderID            string               `json:"leaderId"`
		Prompt              string               `json:"prompt"`
		Skills              []string             `json:"skills"`
		CustomSkills        []shared.CustomSkill `json:"customSkills"`
		ProjectID           string               `json:"projectId"`
		DefaultProjectID    string               `json:"defaultProjectId"`
		RoleTemplate        string               `json:"roleTemplate"`
		Language            string               `json:"language"`
		NodeID              string               `json:"nodeId"`
		MaxNiuma            *int                 `json:"maxNiuma"`
		AllowCreateNiuma    *bool                `json:"allowCreateNiuma"`
		Inherit             *bool                `json:"inherit"`
		InheritLeaderConfig *bool                `json:"inheritLeaderConfig"`
		Config              json.RawMessage      `json:"config"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	role := strings.TrimSpace(args.Role)
	if role == "" {
		role = shared.RoleLeader
	}
	projectID := firstNonEmpty(strings.TrimSpace(args.ProjectID), strings.TrimSpace(args.DefaultProjectID))

	switch role {
	case shared.RoleCoS:
		// The cos is a singleton created only through POST /api/v1/cos.
		return nil, shared.NewError(shared.CodeCoSExists,
			"cos is a singleton and cannot be created through agent_create").
			WithHint("agent_create only supports role=leader|niuma; the cos is a singleton, so inspect it with agent_list {\"role\":\"cos\"} or agent_get; creating the first cos is a one-time onboarding step (POST /api/v1/cos, onboarding step 06)")
	case shared.RoleLeader:
		in := shared.CreateAgentInput{
			Name: strings.TrimSpace(args.Name), Slug: strings.TrimSpace(args.Slug),
			Runtime: strings.TrimSpace(args.Runtime), Model: strings.TrimSpace(args.Model),
			Provider: strings.TrimSpace(args.Provider), Role: shared.RoleLeader,
			NodeID: strings.TrimSpace(args.NodeID), RoleTemplate: strings.TrimSpace(args.RoleTemplate),
			Prompt: args.Prompt, Skills: args.Skills, CustomSkills: args.CustomSkills,
			DefaultProjectID: projectID, Language: strings.TrimSpace(args.Language),
			MaxNiuma: args.MaxNiuma, AllowCreateNiuma: args.AllowCreateNiuma,
			InheritLeaderConfig: args.InheritLeaderConfig, Config: args.Config,
		}
		res, cerr := a.CreateLeaderBy(ctx, actor.ID, in)
		if cerr != nil {
			return nil, cerr
		}
		out := map[string]any{
			"agent":  adminAgentView(a.decorateAgent(ctx, res.Agent)),
			"token":  res.Token, // one-time raw agent token (same as POST /api/v1/agents)
			"roomId": res.RoomID,
		}
		if len(res.Config) > 0 {
			out["config"] = json.RawMessage(res.Config)
		}
		if len(res.EffectiveConfig) > 0 {
			out["effectiveConfig"] = json.RawMessage(res.EffectiveConfig)
		}
		return out, nil
	case shared.RoleNiuma:
		leaderID := strings.TrimSpace(args.LeaderID)
		if leaderID == "" {
			return nil, shared.BadArg("leaderId is required when role=niuma")
		}
		inherit := args.Inherit
		if inherit == nil {
			inherit = args.InheritLeaderConfig
		}
		in := shared.WorkerCreateInput{
			Name: strings.TrimSpace(args.Name), Runtime: strings.TrimSpace(args.Runtime),
			Model: strings.TrimSpace(args.Model), Provider: strings.TrimSpace(args.Provider),
			RoleTemplate: strings.TrimSpace(args.RoleTemplate), ProjectID: projectID,
			NodeID: strings.TrimSpace(args.NodeID), Prompt: args.Prompt,
			Skills: args.Skills, CustomSkills: args.CustomSkills,
			Inherit: inherit, Config: args.Config,
		}
		created, cerr := a.CreateNiuma(ctx, leaderID, in, actor.ID)
		if cerr != nil {
			return nil, cerr
		}
		// CreateNiuma records the domain audit (worker.spawn); also record the
		// admin-surface action so every agent_create has a consistent audit row
		// (actor=cos, delegated_by=boss derived server-side).
		_ = a.auditWith(ctx, a.store, actor.ID, "agent.create", created.Agent.ID, "", "", map[string]any{
			"role": shared.RoleNiuma, "leaderId": leaderID, "runtime": created.Agent.Runtime,
			"nodeId": created.Agent.NodeID, "roomId": created.RoomID,
		})
		out := map[string]any{
			"agent":  adminAgentView(created.Agent),
			"token":  created.Token,
			"roomId": created.RoomID,
		}
		if len(created.Config) > 0 {
			out["config"] = json.RawMessage(created.Config)
		}
		if len(created.EffectiveConfig) > 0 {
			out["effectiveConfig"] = json.RawMessage(created.EffectiveConfig)
		}
		return out, nil
	default:
		return nil, shared.BadArg("role must be leader|niuma")
	}
}

func toolAgentUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args map[string]json.RawMessage
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	rawID, ok := args["agentId"]
	if !ok {
		return nil, shared.BadArg("agentId is required")
	}
	var target string
	if uerr := json.Unmarshal(rawID, &target); uerr != nil {
		return nil, shared.BadArg("agentId must be a string")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, shared.BadArg("agentId is required")
	}
	delete(args, "agentId")
	// Tolerate explicit {"patch": {...}} (or {"config": {...}}) wrappers; flat
	// config fields are the primary shape (same as worker_config / HTTP patch).
	for _, wrapper := range []string{"patch", "config"} {
		if rawPatch, has := args[wrapper]; has && len(args) == 1 {
			var inner map[string]json.RawMessage
			if uerr := json.Unmarshal(rawPatch, &inner); uerr != nil {
				return nil, shared.BadArg(wrapper + " must be a JSON object")
			}
			args = inner
			break
		}
	}
	if len(args) == 0 {
		return nil, shared.BadArg("at least one config field is required")
	}
	if _, hasRole := args["role"]; hasRole {
		return nil, shared.BadArg("role cannot be changed via agent_update; create a new agent instead")
	}
	patch, merr := json.Marshal(args)
	if merr != nil {
		return nil, shared.InternalErr("encode config patch")
	}
	detail, cerr := a.UpdateAgentConfigBy(ctx, actor.ID, target, patch)
	if cerr != nil {
		return nil, cerr
	}
	// The config change itself is recorded in agent_config_audits (changedBy=
	// cos); add the audit_log row for the admin-surface action.
	_ = a.auditWith(ctx, a.store, actor.ID, "agent.update", target, "", "", map[string]any{
		"fields": adminSortedKeys(args),
	})
	return adminAgentDetailView(detail), nil
}

func toolAgentStart(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	target := strings.TrimSpace(args.AgentID)
	if target == "" {
		return nil, shared.BadArg("agentId is required")
	}
	agent, serr := a.managerStartAgent(ctx, target)
	if serr != nil {
		return nil, serr
	}
	_ = a.auditWith(ctx, a.store, actor.ID, "agent.start", target, "", "", map[string]any{
		"status": agent.Status, "runtime": agent.Runtime,
	})
	agent = a.decorateAgent(ctx, agent)
	return map[string]any{"agent": adminAgentView(agent), "status": agent.Status}, nil
}

func toolAgentStop(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	target := strings.TrimSpace(args.AgentID)
	if target == "" {
		return nil, shared.BadArg("agentId is required")
	}
	agent, serr := a.StopAgent(ctx, target)
	if serr != nil {
		return nil, serr
	}
	_ = a.auditWith(ctx, a.store, actor.ID, "agent.stop", target, "", "", map[string]any{
		"status": agent.Status, "runtime": agent.Runtime,
	})
	agent = a.decorateAgent(ctx, agent)
	return map[string]any{"agent": adminAgentView(agent), "status": agent.Status}, nil
}

func toolAgentDelete(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	target := strings.TrimSpace(args.AgentID)
	if target == "" {
		return nil, shared.BadArg("agentId is required")
	}
	// DeleteAgent refuses the cos (COS_UNDELETABLE), soft-archives
	// every other agent (stop + revoke token + status=archived) and writes the
	// audit row actor=cos, delegated_by=boss.
	agent, serr := a.DeleteAgent(ctx, actor.ID, target)
	if serr != nil {
		return nil, serr
	}
	agent = a.decorateAgent(ctx, agent)
	return map[string]any{"agent": adminAgentView(agent), "deleted": true}, nil
}

func toolDeliveryRequeue(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	actor, err := loadCoSActor(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	var args struct {
		DeliveryID string `json:"deliveryId"`
		Reason     string `json:"reason"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	row, serr := a.RequeueDelivery(ctx, actor.ID, args.DeliveryID, args.Reason)
	if serr != nil {
		return nil, serr
	}
	return map[string]any{"delivery": row}, nil
}
