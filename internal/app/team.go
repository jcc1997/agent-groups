package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"syscall"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

func registerWorkerTools() {
	registerTool("worker_spawn", "创建并启动一个 niuma（leader 专用；受 max_niuma 限制）。", `{
		"type":"object","properties":{
			"name":{"type":"string","description":"可选；缺省按生成的 slug 展示名（如 Brave Alice）"},
			"runtime":{"type":"string"},
			"model":{"type":"string","description":"照 node_list 返回的 models 原样填（OpenCode 为 provider/model；Claude 为 sonnet/opus/haiku）"},
			"provider":{"type":"string","description":"可选；OpenCode 在 model 已含 provider/ 前缀时以 model 为准，其它 runtime 原样传"},
			"roleTemplate":{"type":"string","enum":["general","dev","qa"],"description":"可选；角色模板，缺省继承 leader"},
			"projectId":{"type":"string"},
			"nodeId":{"type":"string","description":"执行节点 id；缺省使用 leader 所在 Node"},
			"prompt":{"type":"string","description":"可选；该 niuma 的专属 prompt，缺省回退内置 niuma-default 角色提示词"},
			"skills":{"type":"array","items":{"type":"string"}},
			"inherit":{"type":"boolean","description":"是否继承 leader 配置（默认 true）"},
			"config":{"type":"object","description":"可选：config merge patch（如 permissions；language 仅写入环境变量 AG_AGENT_LANGUAGE 作为提示，不翻译内置提示词、skill、工具描述或错误提示）"}
		},"additionalProperties":false}`, toolWorkerSpawn)
	registerTool("worker_list", "列出该 leader 的 niuma（leader 专用；返回状态/配置/当前任务/房间）。", `{
		"type":"object","properties":{"status":{"type":"string","description":"可选：按生命周期状态过滤（created|starting|idle|running|stalled|stopped|error|archived）；省略列出全部"}},"additionalProperties":false}`, toolWorkerList)
	registerTool("worker_stop", "停止一个 niuma（leader 专用）。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolWorkerStop)
	registerTool("worker_config", "修改一个 niuma 的配置（leader 专用；prompt/skills 等下一次对话生效；model/runtime/provider 改动后用 worker_restart 重启生效；runtime 改变会清空已有 session）。", `{
		"type":"object","properties":{
			"agentId":{"type":"string"},
			"name":{"type":"string","description":"可选；缺省按生成的 slug 展示名（如 Brave Alice）"},
			"runtime":{"type":"string"},
			"model":{"type":"string","description":"照 node_list 返回的 models 原样填（OpenCode 为 provider/model；Claude 为 sonnet/opus/haiku）"},
			"provider":{"type":"string","description":"可选；OpenCode 在 model 已含 provider/ 前缀时以 model 为准，其它 runtime 原样传"},
			"projectId":{"type":"string","description":"所属/默认项目 id；写入 config.defaultProjectId（空字符串/null 清除）"},
			"prompt":{"type":"string"},
			"skills":{"type":"array","items":{"type":"string"}},
			"inherit":{"type":"boolean","description":"是否继承 leader 配置（默认 true）；写入 config.inheritLeaderConfig"},
			"permissions":`+permissionsSchemaJSON+`,
			"config":{"type":"object","description":"可选：额外 config merge-patch（键名同 Agent 配置：defaultProjectId、inheritLeaderConfig、language、model、permissionMode、permissions、personaTemplateId、prompt、provider、roleTemplate、runtime、skills；未知键 BAD_ARG；与扁平字段同用时扁平字段优先）；其中 language 仅写入环境变量 AG_AGENT_LANGUAGE 作为提示，不翻译内置提示词、skill、工具描述或错误提示（均为中文）"}
		},"required":["agentId"],"additionalProperties":false}`, toolWorkerConfig)
	registerTool("worker_start", "启动一个 niuma（leader 专用；只能操作自己名下 Niuma；created/stopped/starting/stalled 走启动，idle/running 幂等返回，error 会重启恢复；archived 拒绝）。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolWorkerStart)
	registerTool("worker_restart", "重启一个 niuma（leader 专用；只能操作自己名下 Niuma；停止后用最新配置/模型重新启动；runtime 不变时保留同一 session，runtime 改变后用新 session；改 model/runtime/provider 后或 error 恢复时用）。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolWorkerRestart)
	registerTool("worker_continue", "让一个 niuma 继续被打断/未完成的工作（leader 专用；只能操作自己名下 Niuma；error/stopped/created 先按最新配置恢复运行，idle 直接发系统继续提示；可带 note 说明修了什么；每次调用都会发送一条新的继续提示；running/starting/stalled 需等待或先 stop/restart；不重放旧消息）。", `{
		"type":"object","properties":{
			"agentId":{"type":"string"},
			"note":{"type":"string","description":"可选：给 Niuma 的说明（如已修改的 model/配置；最多 1000 字）"}
		},"required":["agentId"],"additionalProperties":false}`, toolWorkerContinue)
	registerTool("worker_reset_session", "清空一个 niuma 的持久会话（运行中则 stop→清 session→start；未运行只清 session；leader 专用；只能操作自己名下 Niuma；不删知识/历史）。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolWorkerResetSession)
	registerTool("worker_archive", "归档一个 niuma（leader 专用；只能操作自己名下 Niuma）：停止运行、吊销 token、status=archived、保留历史；归档后不可启动/重启/继续/重置会话；释放 max_niuma 名额。", `{
		"type":"object","properties":{"agentId":{"type":"string"}},"required":["agentId"],"additionalProperties":false}`, toolWorkerArchive)
}

// loadLeaderForActor loads the caller and enforces the leader role.
func (a *App) loadLeaderForActor(ctx context.Context, actorID string) (shared.Agent, agents.Effective, error) {
	actor, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return shared.Agent{}, agents.Effective{}, internal(err)
	}
	if !found {
		return shared.Agent{}, agents.Effective{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	if actor.Role != shared.RoleLeader {
		return shared.Agent{}, agents.Effective{}, shared.ForbiddenTool("worker management tools are leader-only")
	}
	eff, _, _, derr := a.effectiveConfigFor(ctx, actor)
	if derr != nil {
		return shared.Agent{}, agents.Effective{}, derr
	}
	return actor, eff, nil
}

// CreateNiuma creates + starts one niuma for a leader (worker_spawn / boss HTTP).
func (a *App) CreateNiuma(ctx context.Context, leaderID string, in shared.WorkerCreateInput, actorID string) (shared.WorkerCreated, error) {
	leader, found, err := a.store.GetAgent(ctx, leaderID)
	if err != nil {
		return shared.WorkerCreated{}, internal(err)
	}
	if !found || leader.Role != shared.RoleLeader {
		return shared.WorkerCreated{}, shared.NotFound("leader not found")
	}
	leaderEff, leaderCfg, _, derr := a.effectiveConfigFor(ctx, leader)
	if derr != nil {
		return shared.WorkerCreated{}, derr
	}
	if !leaderEff.AllowCreateNiuma {
		return shared.WorkerCreated{}, shared.NewError(shared.CodeToolForbidden, "leader is not allowed to create niuma").
			WithHint("permissions.allowCreateNiuma is false on leader " + agentDisplayName(leader.Name, leader.ID) + " (leaderId=" + leaderID + "): the CoS can enable it with agent_update {\"agentId\":\"" + leaderID + "\",\"permissions\":{\"allowCreateNiuma\":true}}, then retry; leaders should ask the CoS; nothing was created")
	}
	// Fast fail before placement/validation work; the authoritative max_niuma
	// check runs inside the create transaction below together with the insert.
	count, err := a.activeNiumaCount(ctx, leaderID, "")
	if err != nil {
		return shared.WorkerCreated{}, internal(err)
	}
	if count >= leaderEff.MaxNiuma {
		return shared.WorkerCreated{}, maxNiumaReached(leaderEff.MaxNiuma)
	}

	// M6.3 placement: niuma default to the leader's node; an explicit nodeId may
	// place the niuma on another node.
	nodeID := strings.TrimSpace(in.NodeID)
	if nodeID == "" {
		nodeID = leader.NodeID
	}
	var placementNode shared.Node
	if a.nodeExecution {
		node, nerr := a.resolveNodeForCreate(ctx, nodeID)
		if nerr != nil {
			return shared.WorkerCreated{}, nerr
		}
		nodeID = node.ID
		placementNode = node
	}

	// task-30: niuma id is the generated slug; the display name is optional and
	// defaults to its title-cased form.
	niumaID, idErr := a.newAgentID(ctx)
	if idErr != nil {
		return shared.WorkerCreated{}, idErr
	}
	name := agentDisplayName(in.Name, niumaID)
	if len(name) > agents.NameMaxLen {
		return shared.WorkerCreated{}, shared.BadArg("name is too long")
	}
	rt := firstNonEmpty(in.Runtime, leaderEff.Runtime, leader.Runtime)
	if !shared.IsRuntime(rt) {
		return shared.WorkerCreated{}, shared.BadArg("unsupported runtime " + rt)
	}
	prompt := strings.TrimSpace(in.Prompt)
	// M9: an empty niuma prompt is stored empty; effective persona resolution
	// falls back to the built-in default niuma persona (never the leader's).
	roleTemplate := firstNonEmpty(in.RoleTemplate, in.Role, leaderEff.RoleTemplate, shared.RoleTemplateGeneral)
	niumaCfg, cfgErr := agents.DefaultNiumaConfig(leaderCfg, in)
	if cfgErr != nil {
		return shared.WorkerCreated{}, cfgErr
	}
	niumaCfg.Prompt = prompt
	niumaCfg.LeaderID = leaderID
	niumaCfg.Runtime = rt
	niumaCfg.RoleTemplate = roleTemplate
	if in.Model == "" && in.Config == nil {
		niumaCfg.Model = leaderEff.Model
	}
	if a.nodeExecution {
		eff := agents.EffectiveNiuma(leaderCfg, niumaCfg)
		effRuntime := firstNonEmpty(eff.Runtime, rt)
		effModel := firstNonEmpty(eff.Model, niumaCfg.Model)
		if vErr := validateNodeRuntimeModel(placementNode, effRuntime, effModel); vErr != nil {
			return shared.WorkerCreated{}, vErr
		}
	}
	// New niuma default to the enabled niuma role defaults from the repo;
	// skills never inherit from the leader (DefaultNiumaConfig keeps the
	// leader's skills out). An explicit non-empty selection (including one from
	// in.Config) is validated strictly; omitted/blank uses the defaults.
	skillIDs := nonBlankSkillIDs(niumaCfg.Skills)
	var normalizedSkills []string
	var serr *shared.Error
	if len(skillIDs) == 0 {
		normalizedSkills, serr = a.enabledDefaultSkillIDs(ctx, agents.DefaultNiumaSkillIDs)
	} else {
		normalizedSkills, serr = a.validateSkillSelection(ctx, skillIDs)
	}
	if serr != nil {
		return shared.WorkerCreated{}, serr
	}
	niumaCfg.Skills = normalizedSkills
	if verr := agents.Validate(niumaCfg); verr != nil {
		return shared.WorkerCreated{}, verr
	}
	if niumaCfg.DefaultProjectID != "" {
		if _, ok, err := a.store.GetProject(ctx, niumaCfg.DefaultProjectID); err != nil {
			return shared.WorkerCreated{}, internal(err)
		} else if !ok {
			return shared.WorkerCreated{}, shared.NotFound("project not found")
		}
	}

	now := nowString()
	roomID := id.New("room")
	rawToken, hash, gerr := token.Generate(token.KindAgent)
	if gerr != nil {
		return shared.WorkerCreated{}, internal(gerr)
	}
	cfgRaw := agents.Encode(niumaCfg)

	niuma := shared.Agent{
		ID:        niumaID,
		Role:      shared.RoleNiuma,
		Name:      name,
		LeaderID:  leaderID,
		Status:    shared.AgentCreated,
		Runtime:   rt,
		Model:     niumaCfg.Model,
		NodeID:    nodeID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	room := shared.Room{
		ID:        roomID,
		Kind:      shared.RoomOffice,
		Title:     leader.Name + " 的办公室",
		Status:    shared.RoomOpen,
		CreatedAt: now,
	}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: roomID, AgentID: leaderID, Role: shared.RoleLeader, DisplayName: leader.Name, JoinedAt: now},
		{ID: id.New("mbr"), RoomID: roomID, AgentID: niumaID, Role: shared.RoleNiuma, DisplayName: name, JoinedAt: now},
	}
	// M7: one shared office room per leader (all its niuma co-located; boss and
	// cos are never members). Reuse the leader's existing office when
	// there is one, otherwise create it (leader room creation normally already
	// created an empty office for new leaders).
	officeRoomID := ""
	createdOfficeRoom := false
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		// Atomic admission: count the leader's slot-holding niuma and insert
		// the new created niuma in the same immediate transaction. created rows
		// do not hold a slot themselves; the start transition below makes the
		// final atomic claim when several creators race.
		if count, cerr := activeNiumaCountQ(ctx, q, leaderID, ""); cerr != nil {
			return cerr
		} else if count >= leaderEff.MaxNiuma {
			return maxNiumaReached(leaderEff.MaxNiuma)
		}
		if err := q.CreateAgent(ctx, niuma, string(cfgRaw)); err != nil {
			return err
		}
		existing, hasOffice, oerr := q.OfficeRoomForLeader(ctx, leaderID)
		if oerr != nil {
			return oerr
		}
		if hasOffice {
			officeRoomID = existing.ID
			if _, member, merr := q.GetRoomMemberByAgent(ctx, officeRoomID, niumaID); merr != nil {
				return merr
			} else if !member {
				if err := q.AddRoomMember(ctx, shared.RoomMember{
					ID: id.New("mbr"), RoomID: officeRoomID, AgentID: niumaID,
					Role: shared.RoleNiuma, DisplayName: name, JoinedAt: now,
				}); err != nil {
					return err
				}
			}
		} else {
			officeRoomID = roomID
			createdOfficeRoom = true
			if err := q.CreateRoom(ctx, room, members); err != nil {
				return err
			}
		}
		if err := q.ReplaceAgentToken(ctx, niumaID, hash, now); err != nil {
			return err
		}
		// M7 site: a new niuma starts sited in the shared office room.
		if err := q.SetSite(ctx, niumaID, officeRoomID, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.WorkerCreated{}, e
		}
		return shared.WorkerCreated{}, internal(err)
	}
	if err := a.writeAgentFile(niuma, rawToken); err != nil {
		a.rollbackUnstartedNiuma(ctx, niumaID, officeRoomID, createdOfficeRoom)
		a.auditWorkerSpawnFailure(ctx, actorID, niumaID, leaderID, rt, "write_agent_file", err)
		return shared.WorkerCreated{}, internal(err)
	}
	if _, err := a.StartAgent(ctx, niumaID); err != nil {
		// A pre-start rejection (notably max_niuma claimed by a concurrent
		// spawn) leaves the row in status=created: roll back the agent, rows
		// and token file instead of leaving an orphan. A runtime Spawn failure
		// has already moved the row to status=error: that visible, retryable
		// row is kept (it holds no slot) so worker_list/worker_stop can see
		// it, and its id is returned in the error details.
		a.rollbackUnstartedNiuma(ctx, niumaID, officeRoomID, createdOfficeRoom)
		a.auditWorkerSpawnFailure(ctx, actorID, niumaID, leaderID, rt, "start", err)
		if se, ok := shared.AsError(err); ok {
			if cur, found, gerr := a.store.GetAgent(ctx, niumaID); gerr == nil && found && cur.Status != shared.AgentCreated {
				cp := *se
				details := map[string]any{"agentId": niumaID}
				if existing, ok := cp.Details.(map[string]any); ok {
					for k, v := range existing {
						details[k] = v
					}
				}
				cp.Details = details
				err = &cp
			}
		}
		return shared.WorkerCreated{}, err
	}
	// Success audit is written only after the niuma actually started, so a
	// rolled-back creation can never leave a misleading worker.spawn success.
	a.audit(ctx, a.store, actorID, "worker.spawn", niumaID, map[string]any{
		"leaderId": leaderID, "roleTemplate": roleTemplate, "runtime": rt, "nodeId": nodeID, "officeRoomId": officeRoomID,
	})
	started, _, _ := a.store.GetAgent(ctx, niumaID)
	started = a.decorateAgent(ctx, started)
	eff, _, _, _ := a.effectiveConfigFor(ctx, started)
	a.gitTrigger("onboarding", name)
	return shared.WorkerCreated{
		Agent:           started,
		Token:           rawToken,
		RoomID:          officeRoomID,
		Config:          cfgRaw,
		EffectiveConfig: effectiveConfigJSON(shared.RoleNiuma, eff),
	}, nil
}

// rollbackUnstartedNiuma removes a niuma created by a spawn that failed
// before it became runnable (still status=created after a writeAgentFile
// error or a pre-start rejection), together with its config/token/site/room
// membership rows and its agent token file; a newly created office room is
// removed too. A row that raced into another status is left untouched.
func (a *App) rollbackUnstartedNiuma(ctx context.Context, niumaID, officeRoomID string, deleteOfficeRoom bool) {
	unlock := a.lockAgentLifecycle(niumaID)
	defer unlock()
	agent, found, err := a.store.GetAgent(ctx, niumaID)
	if err != nil {
		a.log.Warn("rollback niuma: load failed", "agentId", niumaID, "error", err)
		return
	}
	if !found || agent.Status != shared.AgentCreated {
		return
	}
	removed := false
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		var derr error
		removed, derr = q.DeleteUnstartedNiuma(ctx, niumaID, officeRoomID, deleteOfficeRoom)
		return derr
	})
	if err != nil {
		a.log.Warn("rollback niuma: delete failed", "agentId", niumaID, "error", err)
		return
	}
	if !removed {
		return
	}
	if rerr := os.Remove(a.agentFile(niumaID)); rerr != nil && !os.IsNotExist(rerr) && !errors.Is(rerr, syscall.ENOTDIR) {
		a.log.Warn("rollback niuma: remove agent file failed", "agentId", niumaID, "error", rerr)
	}
}

// auditWorkerSpawnFailure records a failed worker.spawn attempt that had
// already created the agent row (stage write_agent_file or start) without
// leaving a success audit behind.
func (a *App) auditWorkerSpawnFailure(ctx context.Context, actorID, niumaID, leaderID, runtimeName, stage string, cause error) {
	detail := map[string]any{
		"leaderId": leaderID,
		"runtime":  runtimeName,
		"result":   recoveryResultFailed,
		"stage":    stage,
	}
	if se, ok := shared.AsError(cause); ok && se.Code != "" {
		detail["errorCode"] = se.Code
	}
	a.audit(ctx, a.store, actorID, "worker.spawn", niumaID, detail)
}

// niumaHoldsSlot reports whether a niuma in this status holds one of the
// leader's max_niuma slots. The limit caps concurrently running niuma
// processes (boss ruling 2026-12-19): starting/idle/running/stalled hold a
// slot; created (never started or in-flight creation), stopped, error and
// archived do not, so a failed creation or terminated niuma cannot strand the
// quota and a stopped/archived niuma frees a slot for a replacement.
func niumaHoldsSlot(status string) bool {
	switch status {
	case shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
		return true
	}
	return false
}

// activeNiumaCount counts the niuma of one leader that currently hold a
// max_niuma slot. skipAgentID excludes one niuma (the one being started) so a
// restart is judged against the others.
func (a *App) activeNiumaCount(ctx context.Context, leaderID, skipAgentID string) (int, error) {
	return activeNiumaCountQ(ctx, a.store, leaderID, skipAgentID)
}

// activeNiumaCountQ is activeNiumaCount over an explicit query handle (the
// store or an open transaction) so the count can run atomically with a status
// transition or insert.
func activeNiumaCountQ(ctx context.Context, q ports.Queries, leaderID, skipAgentID string) (int, error) {
	children, err := q.AgentsByLeader(ctx, leaderID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, child := range children {
		if child.Role != shared.RoleNiuma || child.ID == skipAgentID {
			continue
		}
		if niumaHoldsSlot(child.Status) {
			count++
		}
	}
	return count, nil
}

// maxNiumaReached is the shared rejection for spawn and restart: the message
// names the limit and the hint gives an actionable path.
func maxNiumaReached(max int) *shared.Error {
	return shared.Conflict("leader has reached max_niuma (" + itoa(max) + ")").
		WithHint("free a slot first: worker_list lists this leader's niuma, then call worker_stop or worker_archive {\"agentId\":\"<niumaId>\"} (stopped/archived niuma no longer count); or have the CoS raise the limit with agent_update {\"agentId\":\"<leaderId>\",\"permissions\":{\"maxNiuma\":<1..20>}} (agent_list shows leaderId; leaders ask the CoS); no new niuma was started")
}

// ListWorkers lists a leader's niuma with projections (MCP + boss HTTP).
func (a *App) ListWorkers(ctx context.Context, leaderID, statusFilter string) ([]shared.WorkerSummary, error) {
	if leaderID == "" {
		return nil, shared.BadArg("leaderId is required")
	}
	if _, found, err := a.store.GetAgent(ctx, leaderID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, shared.NotFound("leader not found")
	}
	children, err := a.store.AgentsByLeader(ctx, leaderID)
	if err != nil {
		return nil, internal(err)
	}
	out := make([]shared.WorkerSummary, 0, len(children))
	for _, child := range children {
		if child.Role != shared.RoleNiuma {
			continue
		}
		if statusFilter != "" && child.Status != statusFilter {
			continue
		}
		decorated := a.decorateAgent(ctx, child)
		cfg, _ := a.store.GetAgentConfig(ctx, child.ID)
		out = append(out, shared.WorkerSummary{
			Agent:            decorated,
			RoomID:           decorated.RoomID,
			Config:           cfg,
			CurrentTaskID:    decorated.CurrentTaskID,
			CurrentTaskTitle: decorated.CurrentTaskTitle,
		})
	}
	return out, nil
}

// WorkerConfigPatch applies a config merge-patch to one niuma (owner-scoped).
func (a *App) WorkerConfigPatch(ctx context.Context, actorID, niumaID string, patch json.RawMessage) (shared.AgentDetail, error) {
	actor, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	if !found {
		return shared.AgentDetail{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	if actor.Role != shared.RoleLeader {
		return shared.AgentDetail{}, shared.ForbiddenTool("worker_config is leader-only")
	}
	unlock := a.lockAgentLifecycle(niumaID)
	defer unlock()
	niuma, found, err := a.store.GetAgent(ctx, niumaID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	if !found || niuma.Role != shared.RoleNiuma {
		return shared.AgentDetail{}, shared.NotFound("niuma not found")
	}
	if niuma.LeaderID != actorID {
		return shared.AgentDetail{}, shared.Forbidden("niuma belongs to another leader")
	}
	var patchObj map[string]json.RawMessage
	if err := json.Unmarshal(patch, &patchObj); err != nil {
		return shared.AgentDetail{}, shared.BadArg("config patch must be a JSON object")
	}
	// name is an agents-row field, not agent config. Extract it and strip it
	// from the config merge patch so it is never persisted as an unknown key.
	rawName, hasName := patchObj["name"]
	delete(patchObj, "name")
	configPatch, merr := json.Marshal(patchObj)
	if merr != nil {
		return shared.AgentDetail{}, internal(merr)
	}
	before, err := a.store.GetAgentConfig(ctx, niumaID)
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	after, cerr := agents.MergeConfig(before, configPatch)
	if cerr != nil {
		return shared.AgentDetail{}, cerr
	}
	merged, derr := agents.Decode(after)
	if derr != nil {
		return shared.AgentDetail{}, derr
	}
	if _, ok := patchObj["skills"]; ok {
		normalized, serr := a.validateSkillSelection(ctx, merged.Skills)
		if serr != nil {
			return shared.AgentDetail{}, serr
		}
		merged.Skills = normalized
		skillsPatch, merr := json.Marshal(map[string]any{"skills": merged.Skills})
		if merr != nil {
			return shared.AgentDetail{}, internal(merr)
		}
		// Merge only the normalized skills selection so unknown legacy fields
		// already stored in the config are not dropped.
		after, cerr = agents.MergeConfig(after, skillsPatch)
		if cerr != nil {
			return shared.AgentDetail{}, cerr
		}
	}
	if verr := agents.Validate(merged); verr != nil {
		return shared.AgentDetail{}, verr
	}
	now := nowString()
	newName := niuma.Name
	if hasName {
		var n string
		if json.Unmarshal(rawName, &n) == nil && strings.TrimSpace(n) != "" {
			newName = strings.TrimSpace(n)
		}
	}
	newRuntime := firstNonEmpty(merged.Runtime, niuma.Runtime)
	newModel := merged.Model
	if !shared.IsRuntime(newRuntime) {
		return shared.AgentDetail{}, shared.BadArg("unsupported runtime " + newRuntime)
	}
	runtimeChanged := newRuntime != niuma.Runtime
	if a.nodeExecution {
		beforeCfg, berr := agents.Decode(before)
		if berr != nil {
			return shared.AgentDetail{}, berr
		}
		oldEffRuntime, oldEffModel, effErr := a.effectiveRuntimeModelForConfig(ctx, niuma, beforeCfg, niuma.Runtime, niuma.Model)
		if effErr != nil {
			return shared.AgentDetail{}, effErr
		}
		effRuntime, effModel, effErr := a.effectiveRuntimeModelForConfig(ctx, niuma, merged, newRuntime, newModel)
		if effErr != nil {
			return shared.AgentDetail{}, effErr
		}
		if oldEffRuntime != effRuntime || oldEffModel != effModel {
			node, nerr := a.resolveNodeForCreate(ctx, niuma.NodeID)
			if nerr != nil {
				return shared.AgentDetail{}, nerr
			}
			if vErr := validateNodeRuntimeModel(node, effRuntime, effModel); vErr != nil {
				return shared.AgentDetail{}, vErr
			}
		}
	}
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if err := q.PutAgentConfig(ctx, niumaID, string(after), actorID, string(before), string(after), now); err != nil {
			return err
		}
		if newRuntime != niuma.Runtime || newModel != niuma.Model || newName != niuma.Name {
			if err := q.UpdateAgentRuntimeModel(ctx, niumaID, newRuntime, newModel, now); err != nil {
				return err
			}
			if newName != niuma.Name {
				if err := q.UpdateAgentName(ctx, niumaID, newName, now); err != nil {
					return err
				}
			}
		}
		// M7: switching runtime invalidates the old runtime session (same rule as
		// UpdateAgentConfigBy / agent_update).
		if runtimeChanged {
			if err := q.SetAgentSession(ctx, niumaID, "", now); err != nil {
				return err
			}
		}
		if room, ok, err := a.teamRoomForAgent(ctx, niumaID); err == nil && ok {
			if err := q.UpdateRoomMemberDisplayName(ctx, room.ID, niumaID, newName); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return shared.AgentDetail{}, internal(err)
	}
	// The in-memory session cache is not covered by the DB transaction: drop it
	// too so a later auto-wake cannot resurrect the old runtime's session.
	if runtimeChanged && a.runtime != nil {
		a.runtime.ForgetSession(niumaID)
	}
	if newRuntime != niuma.Runtime || newModel != niuma.Model {
		a.recordSwitchModelAttempt(ctx, actorID, niuma, niuma.Runtime, niuma.Model, newRuntime, newModel)
	}
	detail, detailErr := a.GetAgentDetail(ctx, niumaID)
	if detailErr != nil {
		return shared.AgentDetail{}, detailErr
	}
	// 8-T3: skill/instruction changes are saved only here; running niuma pick
	// them up on the next delivery refresh, without Stop→Start or interrupting
	// the current turn.
	return detail, nil
}

// WorkerStop stops one niuma owned by the actor (leader).
func (a *App) WorkerStop(ctx context.Context, actorID, niumaID string) (shared.Agent, error) {
	actor, found, err := a.store.GetAgent(ctx, actorID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	if actor.Role != shared.RoleLeader {
		return shared.Agent{}, shared.ForbiddenTool("worker_stop is leader-only")
	}
	niuma, found, err := a.store.GetAgent(ctx, niumaID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found || niuma.Role != shared.RoleNiuma {
		return shared.Agent{}, shared.NotFound("niuma not found")
	}
	if niuma.LeaderID != actorID {
		return shared.Agent{}, shared.Forbidden("niuma belongs to another leader")
	}
	return a.StopAgent(ctx, niumaID)
}

// ----- tool handlers -----

func toolWorkerSpawn(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var in shared.WorkerCreateInput
	if derr := decodeArgsStrict(raw, &in); derr != nil {
		return nil, derr
	}
	actor, _, err := a.loadLeaderForActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	created, cerr := a.CreateNiuma(ctx, actor.ID, in, agentID)
	if cerr != nil {
		return nil, cerr
	}
	// Keep the MCP payload compact (<1KB inline cap): full config is available
	// via worker_list/worker_config; token is returned exactly once.
	return map[string]any{
		"agent":  compactAgent(created.Agent),
		"token":  created.Token,
		"roomId": created.RoomID,
	}, nil
}

// compactLastErrorMaxRunes caps the lastError text in compact MCP projections
// so a long spawn/runtime message never pushes the agent view past the 1KB
// inline budget and hides lastErrorKind/Code/At. 100 runes (at most 300 UTF-8
// bytes for CJK text) keeps a one-worker worker_list payload under 1KB even
// with ellipsis. lastErrorKind/Code/At are never truncated.
const compactLastErrorMaxRunes = 100

func compactLastErrorMessage(msg string) string {
	runes := []rune(msg)
	if len(runes) <= compactLastErrorMaxRunes {
		return msg
	}
	return string(runes[:compactLastErrorMaxRunes]) + "…"
}

// compactAgent strips projection-heavy fields for MCP payloads under 1KB.
func compactAgent(agent shared.Agent) map[string]any {
	out := map[string]any{
		"id": agent.ID, "role": agent.Role, "name": agent.Name, "status": agent.Status,
		"runtime": agent.Runtime, "model": agent.Model, "roomId": agent.RoomID,
	}
	if agent.LeaderID != "" {
		out["leaderId"] = agent.LeaderID
	}
	if agent.NodeID != "" {
		out["nodeId"] = agent.NodeID
	}
	if agent.CurrentRoomID != "" {
		out["currentRoomId"] = agent.CurrentRoomID
	}
	if agent.CurrentTaskID != "" {
		out["currentTaskId"] = agent.CurrentTaskID
		out["currentTaskTitle"] = agent.CurrentTaskTitle
	}
	if agent.LastError != "" {
		out["lastError"] = compactLastErrorMessage(agent.LastError)
	}
	if agent.LastErrorKind != "" {
		out["lastErrorKind"] = agent.LastErrorKind
	}
	if agent.LastErrorCode != "" {
		out["lastErrorCode"] = agent.LastErrorCode
	}
	if agent.LastErrorAt != "" {
		out["lastErrorAt"] = agent.LastErrorAt
	}
	if agent.RestartPending {
		out["restartPending"] = true
	}
	return out
}

func toolWorkerList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Status string `json:"status"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	actor, _, err := a.loadLeaderForActor(ctx, agentID)
	if err != nil {
		return nil, err
	}
	workers, werr := a.ListWorkers(ctx, actor.ID, args.Status)
	if werr != nil {
		return nil, werr
	}
	// Compact list payload (effective config fields only, not full Agent projections).
	items := make([]map[string]any, 0, len(workers))
	for _, w := range workers {
		item := map[string]any{"agent": compactAgent(w.Agent)}
		if w.RoomID != "" {
			item["roomId"] = w.RoomID
		}
		if len(w.Config) > 0 {
			item["config"] = json.RawMessage(w.Config)
		}
		if w.CurrentTaskID != "" {
			item["currentTaskId"] = w.CurrentTaskID
			item["currentTaskTitle"] = w.CurrentTaskTitle
		}
		items = append(items, item)
	}
	return map[string]any{"leaderId": actor.ID, "workers": items}, nil
}

func toolWorkerStop(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if strings.TrimSpace(args.AgentID) == "" {
		return nil, shared.BadArg("agentId is required")
	}
	agent, serr := a.WorkerStop(ctx, agentID, args.AgentID)
	if serr != nil {
		return nil, serr
	}
	agent = a.decorateAgent(ctx, agent)
	return map[string]any{"agent": agent}, nil
}

func toolWorkerConfig(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	// Strict decode against the worker_config schema: unknown top-level keys
	// return BAD_ARG instead of being silently stored/ignored.
	var args struct {
		AgentID     string          `json:"agentId"`
		Name        json.RawMessage `json:"name"`
		Runtime     json.RawMessage `json:"runtime"`
		Model       json.RawMessage `json:"model"`
		Provider    json.RawMessage `json:"provider"`
		ProjectID   json.RawMessage `json:"projectId"`
		Prompt      json.RawMessage `json:"prompt"`
		Skills      json.RawMessage `json:"skills"`
		Inherit     json.RawMessage `json:"inherit"`
		Permissions json.RawMessage `json:"permissions"`
		Config      json.RawMessage `json:"config"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	niumaID := strings.TrimSpace(args.AgentID)
	if niumaID == "" {
		return nil, shared.BadArg("agentId is required")
	}
	patch := map[string]json.RawMessage{}
	// The optional nested config object is a strict config merge-patch; its
	// keys are normalized (including aliases) before flat fields overlay it.
	if len(args.Config) > 0 && strings.TrimSpace(string(args.Config)) != "null" {
		normalized, derr := agents.NormalizeConfigPatch(args.Config)
		if derr != nil {
			return nil, derr
		}
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(normalized, &nested); err != nil {
			return nil, shared.BadArg("config must be a JSON object")
		}
		for k, v := range nested {
			patch[k] = v
		}
	}
	setRaw := func(key string, value json.RawMessage) {
		if len(value) > 0 {
			patch[key] = value
		}
	}
	setRaw("name", args.Name)
	setRaw("runtime", args.Runtime)
	setRaw("model", args.Model)
	setRaw("provider", args.Provider)
	// Schema field names projectId/inherit map onto the stored Config fields
	// defaultProjectId/inheritLeaderConfig (same semantics as worker_spawn).
	setRaw("defaultProjectId", args.ProjectID)
	setRaw("prompt", args.Prompt)
	setRaw("skills", args.Skills)
	setRaw("inheritLeaderConfig", args.Inherit)
	setRaw("permissions", args.Permissions)
	patchRaw, err := json.Marshal(patch)
	if err != nil {
		return nil, shared.InternalErr("encode config patch")
	}
	detail, cerr := a.WorkerConfigPatch(ctx, agentID, niumaID, patchRaw)
	if cerr != nil {
		return nil, cerr
	}
	// Compact MCP payload (<1KB); full detail is available via GET /agents/{id}.
	item := map[string]any{"agent": compactAgent(detail.Agent), "config": json.RawMessage(detail.Config)}
	if detail.RoomID != "" {
		item["roomId"] = detail.RoomID
	}
	if detail.HotReloaded {
		item["hotReloaded"] = true
	}
	if detail.Warning != "" {
		item["warning"] = detail.Warning
	}
	return item, nil
}
