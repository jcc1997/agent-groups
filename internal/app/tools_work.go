package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// registerWorkTools adds the M3 work-domain tools and project/requirement/task
// read/create/update surface (D3 §2.1).
func registerWorkTools() {
	registerTool("project_create", "创建项目（leader/secretary）。", `{
		"type":"object","properties":{
			"name":{"type":"string"},
			"description":{"type":"string"}
		},"required":["name"],"additionalProperties":false}`, toolProjectCreate)
	registerTool("project_read", "读取项目详情（含需求列表）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolProjectRead)
	registerTool("project_update", "更新项目（leader/secretary）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"name":{"type":"string"},
			"description":{"type":"string"},
			"status":{"type":"string","enum":["active","archived"]}
		},"required":["projectId"],"additionalProperties":false}`, toolProjectUpdate)
	registerTool("project_list", "列出项目。", `{"type":"object","properties":{},"additionalProperties":false}`, toolProjectList)
	registerTool("requirement_create", "创建需求（leader/secretary；leader 创建时 owner 为该 leader；secretary 创建时默认无 leader owner，可用 ownerAgentId 指定负责 leader）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"acceptance":{"type":"string"},
			"constraints":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"可选（仅 secretary）：负责此需求的 leader agentId；省略时无 leader owner，任意 leader 可接手验收"}
		},"required":["projectId","title"],"additionalProperties":false}`, toolRequirementCreate)
	registerTool("requirement_read", "读取需求详情（含任务列表）。", `{
		"type":"object","properties":{"requirementId":{"type":"string"}},"required":["requirementId"],"additionalProperties":false}`, toolRequirementRead)
	registerTool("requirement_update", "更新需求（leader/secretary）。不能修改 owner/ownerAgentId；归属变更请用 requirement_owner（claim/transfer/release）或 Boss HTTP 覆盖。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"acceptance":{"type":"string"},
			"constraints":{"type":"string"},
			"status":{"type":"string","enum":["draft","open","accepting","accepted","rejected","closed","cancelled"]}
		},"required":["requirementId"],"additionalProperties":false}`, toolRequirementUpdate)
	registerTool("requirement_owner", "需求归属管理（leader/secretary）。inFlight 仅指有 in_progress 任务（ownerRunning 只是运行状态信息，不锁定归属）。未 in-flight（无 in_progress 任务）时，任何 leader/secretary 都可以改 owner：leader 可 claim 归自己、transfer 给在职 leader、release 置空；secretary 可 claim（须指定在职 leader）/transfer/release；目标是 active 且未归档的 leader。另一 active leader 拥有且 in-flight（有 in_progress 任务）时，非 owner 的 leader/secretary 不能 claim/transfer/release（requirement_update 与 task_* 也会被守卫拒绝），需 owner 本人或 Boss 通过 POST /api/v1/requirements/{id}/owner 显式覆盖（必填 reason/scope，写审计）；无主/旧 owner 且有 in_progress 任务仍可 claim。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"action":{"type":"string","enum":["claim","transfer","release"]},
			"ownerAgentId":{"type":"string","description":"claim：leader 省略/空=自己，secretary 必填目标 active leader；transfer：必填目标 active leader；release：省略或空"},
			"reason":{"type":"string","description":"可选：写入审计的原因"}
		},"required":["requirementId","action"],"additionalProperties":false}`, toolRequirementOwner)
	registerTool("task_create", "创建任务（leader/secretary）。", `{
		"type":"object","properties":{
			"requirementId":{"type":"string"},
			"title":{"type":"string"},
			"description":{"type":"string"},
			"ownerAgentId":{"type":"string"},
			"branch":{"type":"string"}
		},"required":["requirementId","title"],"additionalProperties":false}`, toolTaskCreate)
	registerTool("task_read", "读取任务详情。", `{
		"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"],"additionalProperties":false}`, toolTaskRead)
	registerTool("task_update", "更新任务（leader/secretary 或任务 owner）。", `{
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
	registerTool("task_assign", "把任务指派给可运行的 niuma（leader 仅自己的 niuma；secretary 可指派任意 niuma）或自己/置空；目标必须可运行（starting/idle/running/stalled），stopped/error/archived/created/missing 显式拒绝并写 task.assign.rejected 审计（不自动启动/改派）；成功指派到可运行目标时任务自动置 in_progress（task.assign 审计记录 fromStatus/toStatus），置空时 in_progress 回 backlog。D3 §2.1 任务组。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"niuma agentId；空字符串/null 表示回收"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskAssign)
	registerTool("task_status", "更新任务状态（leader/secretary 或任务 owner；blocked 必须带原因，写入任务备注）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"]},
			"reason":{"type":"string","description":"blocked 或状态变化说明"}
		},"required":["taskId","status"],"additionalProperties":false}`, toolTaskStatus)
	registerTool("task_note", "给任务追加一条备注（leader/secretary 或任务 owner；写 task_notes 表）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"text":{"type":"string"}
		},"required":["taskId","text"],"additionalProperties":false}`, toolTaskNote)
}

// ----- acceptance -----

// acceptanceRequirementIDs normalizes the n:1 link input: requirementIds wins
// when present, the single requirementId is the one-element fallback. Order is
// preserved (the first id is the primary/compat requirement), empties and
// duplicates are dropped.
func acceptanceRequirementIDs(in shared.AcceptanceSubmitInput) []string {
	raw := in.RequirementIDs
	if len(raw) == 0 {
		raw = []string{in.RequirementID}
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		id := strings.TrimSpace(item)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// updatableAcceptance finds the leader's acceptance card in the room that
// links exactly the same requirement set (order-insensitive) and can take
// another round: a still-pending card is updated in place, and a card the Boss
// already rejected is reused for the next submission instead of posting a
// second one. Other terminal states (accepted/withdrawn/superseded) are never
// reused.
func (a *App) updatableAcceptance(ctx context.Context, q ports.Queries, leaderID, roomID string, requirementIDs []string) (shared.Acceptance, bool, error) {
	if len(requirementIDs) == 0 {
		return shared.Acceptance{}, false, nil
	}
	cards, err := q.ListAcceptancesByRequirement(ctx, requirementIDs[0])
	if err != nil {
		return shared.Acceptance{}, false, err
	}
	want := make(map[string]bool, len(requirementIDs))
	for _, id := range requirementIDs {
		want[id] = true
	}
	var best shared.Acceptance
	found := false
	for _, card := range cards {
		if card.Status != shared.AcceptanceSubmitted && card.Status != shared.AcceptanceRejected {
			continue
		}
		if card.LeaderID != leaderID || card.RoomID != roomID {
			continue
		}
		links := card.AllRequirementIDs()
		if len(links) != len(want) {
			continue
		}
		match := true
		for _, id := range links {
			if !want[id] {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		// Newest wins; on equal timestamps (second precision) a pending card
		// beats a rejected one so an open round is never re-created.
		if !found || card.CreatedAt > best.CreatedAt ||
			(card.CreatedAt == best.CreatedAt && card.Status == shared.AcceptanceSubmitted && best.Status == shared.AcceptanceRejected) {
			best = card
			found = true
		}
	}
	return best, found, nil
}

// toolAcceptanceSubmit posts the acceptance card into the leader's own room
// (conversation-first acceptance, req_20261221T070009_cc70193d) and records the
// acceptance row in one transaction. One card may cover several requirements
// (n:1, req_20261221T070639_b9538eaf): requirementIds is the full ordered list
// and requirementId stays the primary/first one for compatibility. No
// acceptance room is created any more: the Boss decides on the card in the
// conversation stream, and /acceptances is only the pending inbox. Legacy
// acceptance rooms stay readable. The leader's own cursor advances past the
// card; acceptance_submit does NOT change any site (CR-004: no todo; the card
// is derived from messages + acceptances).
func toolAcceptanceSubmit(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var in shared.AcceptanceSubmitInput
	if derr := decodeArgs(raw, &in); derr != nil {
		return nil, derr
	}
	requirementIDs := acceptanceRequirementIDs(in)
	if len(requirementIDs) == 0 {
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
		denied := shared.ForbiddenTool("acceptance_submit is only allowed for leaders")
		if agent.Role == shared.RoleSecretary {
			denied = denied.WithHint("the requirement's leader submits acceptance; the secretary can relay the boss's decision via room_say kind=decision")
		}
		return nil, denied
	}
	reqs := make([]shared.Requirement, 0, len(requirementIDs))
	projectID := ""
	maxRound := 0
	for _, requirementID := range requirementIDs {
		req, found, rerr := a.store.GetRequirement(ctx, requirementID)
		if rerr != nil {
			return nil, internal(rerr)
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
		if _, ok, perr := a.store.GetProject(ctx, req.ProjectID); perr != nil {
			return nil, internal(perr)
		} else if !ok {
			return nil, shared.NotFound("project not found")
		}
		if projectID == "" {
			projectID = req.ProjectID
		} else if req.ProjectID != projectID {
			return nil, shared.BadArg("requirements must belong to the same project")
		}
		if req.AcceptanceRound > maxRound {
			maxRound = req.AcceptanceRound
		}
		reqs = append(reqs, req)
	}
	primary := reqs[0]

	evidenceJSON, _ := json.Marshal(in.Evidence)
	if len(in.Evidence) == 0 {
		evidenceJSON = []byte("[]")
	}

	leaderRoom, roomFound, rerr := a.store.LeaderRoomForAgent(ctx, agentID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !roomFound {
		return nil, shared.NotFound("leader room not found")
	}

	var (
		card           shared.Message
		acceptance     shared.Acceptance
		cardUpdated    bool
		reusedRejected bool
	)
	now := nowString()
	cardID := id.New("msg")
	round := maxRound + 1
	requirementTitles := make([]string, 0, len(reqs))
	for _, req := range reqs {
		requirementTitles = append(requirementTitles, req.Title)
	}
	card = shared.Message{
		ID:         cardID,
		RoomID:     leaderRoom.ID,
		AuthorID:   agentID,
		AuthorKind: shared.RoleLeader,
		Text:       in.Summary,
		Kind:       shared.MessageAcceptance,
		Data: json.RawMessage(jsonString(map[string]any{
			"requirementId":     primary.ID,
			"requirementIds":    requirementIDs,
			"requirementTitles": requirementTitles,
			"summary":           in.Summary,
			"howVerified":       in.HowVerified,
			"evidence":          in.Evidence,
			"knownLimits":       in.KnownLimits,
			"branch":            in.Branch,
			"round":             round,
		})),
		Mentions:  json.RawMessage("[]"),
		CreatedAt: now,
	}
	acceptance = shared.Acceptance{
		ID:             cardID,
		RequirementID:  primary.ID,
		RequirementIDs: requirementIDs,
		LeaderID:       agentID,
		RoomID:         leaderRoom.ID,
		Summary:        in.Summary,
		Branch:         in.Branch,
		Evidence:       string(evidenceJSON),
		Round:          round,
		Status:         shared.AcceptanceSubmitted,
		CreatedAt:      now,
	}

	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		// One updatable card: a re-submission for the same requirement set
		// rewrites the pending card (content/round) instead of posting a second.
		if existing, found, ferr := a.updatableAcceptance(ctx, q, agentID, leaderRoom.ID, requirementIDs); ferr != nil {
			return ferr
		} else if found {
			cardUpdated = true
			// A rejected card is reopened for the next round: same message and
			// acceptance id, new content, round and status (submitted, no
			// resolved_at) so the card projection returns to pending.
			reusedRejected = existing.Status == shared.AcceptanceRejected
			cardID = existing.ID
			card.ID = existing.ID
			if stored, ok, gerr := q.GetMessage(ctx, existing.ID); gerr != nil {
				return gerr
			} else if ok {
				card.Seq = stored.Seq
				card.CreatedAt = stored.CreatedAt
			}
			acceptance.ID = existing.ID
			acceptance.CreatedAt = existing.CreatedAt
			acceptance.Status = shared.AcceptanceSubmitted
			acceptance.ResolvedAt = ""
			if err := q.UpdateAcceptanceSubmission(ctx, acceptance); err != nil {
				return err
			}
			if err := q.UpdateMessageContent(ctx, card.ID, card.Text, card.Data); err != nil {
				return err
			}
		} else {
			seq, serr := q.LatestSeq(ctx, leaderRoom.ID, "")
			if serr != nil {
				return serr
			}
			card.Seq = seq + 1
			if err := q.InsertMessage(ctx, card); err != nil {
				return err
			}
			if err := q.CursorSet(ctx, agentID, rooms.RoomScope(leaderRoom.ID), card.Seq, now); err != nil {
				return err
			}
			if err := q.InsertAcceptance(ctx, acceptance); err != nil {
				return err
			}
		}
		for _, req := range reqs {
			req.Status = shared.RequirementAccepting
			req.AcceptanceRound = round
			req.UpdatedAt = now
			if err := q.UpdateRequirement(ctx, req); err != nil {
				return err
			}
		}
		detail := map[string]any{
			"requirementId": primary.ID, "requirementIds": requirementIDs,
			"roomId": leaderRoom.ID, "round": round,
		}
		if cardUpdated {
			detail["updated"] = true
		}
		if reusedRejected {
			detail["reusedRejected"] = true
		}
		return a.auditWith(ctx, q, agentID, "acceptance.submit", cardID, leaderRoom.ID, cardID, detail)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}

	// acceptance_submit does NOT change any site (M7 D3 §13.3). The card lands
	// in the leader room conversation stream; the Boss sees it there (or via
	// the /acceptances inbox). A re-submission updates the existing card.
	if cardUpdated {
		a.PublishCardUpdate(ctx, leaderRoom.ID, cardID)
	} else {
		a.publish("message.created", map[string]any{"roomId": leaderRoom.ID, "message": a.DecorateMessage(ctx, card)})
	}
	return map[string]any{
		"acceptanceId":   cardID,
		"roomId":         leaderRoom.ID,
		"messageId":      cardID,
		"round":          round,
		"requirementId":  primary.ID,
		"requirementIds": requirementIDs,
	}, nil
}

// toolAcceptanceWithdraw lets the submitting leader pull back their own
// pending acceptance card (MCP only; Boss resolves cards via HTTP/UI).
func toolAcceptanceWithdraw(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		AcceptanceID string `json:"acceptanceId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	acceptanceID := strings.TrimSpace(args.AcceptanceID)
	if acceptanceID == "" {
		return nil, shared.BadArg("acceptanceId is required")
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("acceptance_withdraw is only allowed for leaders")
	}
	result, werr := a.WithdrawAcceptance(ctx, agentID, acceptanceID)
	if werr != nil {
		return nil, werr
	}
	return result, nil
}

// toolAcceptanceSupersede lets the secretary mark a pending acceptance as
// superseded (the Boss uses POST /api/v1/acceptances/{id}/supersede).
func toolAcceptanceSupersede(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		AcceptanceID string `json:"acceptanceId"`
		Reason       string `json:"reason"`
		SupersededBy string `json:"supersededBy"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	acceptanceID := strings.TrimSpace(args.AcceptanceID)
	if acceptanceID == "" {
		return nil, shared.BadArg("acceptanceId is required")
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleSecretary {
		denied := shared.ForbiddenTool("acceptance_supersede is only allowed for secretary")
		if agent.Role == shared.RoleLeader {
			denied = denied.WithHint("leaders can withdraw their own pending card with acceptance_withdraw; ask boss/secretary to supersede")
		}
		return nil, denied
	}
	result, serr := a.SupersedeAcceptance(ctx, agentActor(agent), acceptanceID, shared.AcceptanceSupersedeInput{
		Reason: args.Reason, SupersededBy: args.SupersededBy,
	})
	if serr != nil {
		return nil, serr
	}
	return result, nil
}

// ----- project tools -----

func toolProjectCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Name          string `json:"name"`
		Description   string `json:"description"`
		RepoURL       string `json:"repoUrl"`
		DefaultBranch string `json:"defaultBranch"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if !work.IsProjectActor(agent.Role) {
		return nil, shared.ForbiddenTool("project_create is only allowed for leaders and the secretary")
	}
	if verr := work.ValidateProjectCreate(args.Name); verr != nil {
		return nil, verr
	}
	now := nowString()
	p := shared.Project{
		ID:            id.New("proj"),
		Name:          strings.TrimSpace(args.Name),
		Description:   args.Description,
		RepoURL:       strings.TrimSpace(args.RepoURL),
		DefaultBranch: strings.TrimSpace(args.DefaultBranch),
		Status:        shared.ProjectActive,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	return a.createProjectRecord(ctx, agentID, p)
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
	requirements, err = a.decorateRequirements(ctx, a.store, requirements)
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
	if !work.IsProjectActor(agent.Role) {
		return nil, shared.ForbiddenTool("project_update is only allowed for leaders and the secretary")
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
	// M6.3b F11: no worktrees are owned by the hub, so archiving a project is
	// metadata-only (nothing to remove).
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
		ProjectID    string `json:"projectId"`
		Title        string `json:"title"`
		Goal         string `json:"goal"`
		Acceptance   string `json:"acceptance"`
		Constraints  string `json:"constraints"`
		OwnerAgentID string `json:"ownerAgentId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if !work.IsProjectActor(agent.Role) {
		return nil, shared.ForbiddenTool("requirement_create is only allowed for leaders and the secretary")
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
	owner := agentID
	if agent.Role == shared.RoleSecretary {
		// D3 §13.5: the secretary can create requirements but does not submit
		// leader acceptance. ownerAgentId may name the responsible leader;
		// otherwise leave the requirement without a leader owner so any leader
		// can pick it up.
		owner = ""
		if ownerAgentID := strings.TrimSpace(args.OwnerAgentID); ownerAgentID != "" {
			target, found, err := a.store.GetAgent(ctx, ownerAgentID)
			if err != nil {
				return nil, internal(err)
			}
			if !found {
				return nil, shared.NotFound("owner agent not found")
			}
			if target.Role != shared.RoleLeader {
				return nil, shared.BadArg("ownerAgentId must be a leader")
			}
			owner = ownerAgentID
		}
	}
	now := nowString()
	r := shared.Requirement{
		ID:           id.New("req"),
		ProjectID:    args.ProjectID,
		Title:        strings.TrimSpace(args.Title),
		Goal:         args.Goal,
		Acceptance:   args.Acceptance,
		Constraints:  args.Constraints,
		OwnerAgentID: owner,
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
		if err := a.boards.WritePage(ctx, r.ProjectID, r.ID, page); err != nil {
			a.log.Warn("create requirement board page failed", "requirementId", r.ID, "error", err)
		} else {
			a.gitTrigger("board-write", r.ID+" main")
		}
	}
	a.gitTrigger("requirement-create", r.Title)
	decorated, derr := a.decorateStoredRequirement(ctx, r)
	if derr != nil {
		return nil, internal(derr)
	}
	return decorated, nil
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
	r, err = a.decorateRequirement(ctx, a.store, r, tasks)
	if err != nil {
		return nil, internal(err)
	}
	tasks, err = a.decorateTasks(ctx, a.store, r, tasks)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"requirement": r, "tasks": tasks}, nil
}

func toolRequirementUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	// requirement_update must not silently ignore an ownership field: owner
	// changes use requirement_owner (claim|transfer|release) or the Boss HTTP
	// override. Reject before any read/write/audit so nothing is mutated.
	if key, ok := requirementUpdateOwnerArg(raw); ok {
		return nil, requirementUpdateOwnerArgError(key, requirementUpdateRequirementID(raw))
	}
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
		return nil, shared.Forbidden("only the requirement owner, a leader, or the secretary can update this requirement")
	}
	if aerr := a.checkRequirementWorkGuard(ctx, a.store, agent, r, "requirement_update"); aerr != nil {
		return nil, aerr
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
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if uerr := q.UpdateRequirement(ctx, r); uerr != nil {
			return uerr
		}
		_, cerr := a.convergeRequirementTasksTx(ctx, q, r, agentID, "requirement_update", r.UpdatedAt)
		return cerr
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.gitTrigger("requirement-update", r.ID)
	decorated, derr := a.decorateStoredRequirement(ctx, r)
	if derr != nil {
		return nil, internal(derr)
	}
	return decorated, nil
}

// requirementUpdateOwnerArg reports whether the raw requirement_update
// arguments carry an ownership key (ownerAgentId / owner_agent_id, any
// casing). Such an argument used to be silently ignored; it now fails with
// BAD_ARG pointing at requirement_owner or the Boss override.
func requirementUpdateOwnerArg(raw json.RawMessage) (string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", false // decodeArgs reports the malformed JSON
	}
	for key := range fields {
		if strings.EqualFold(strings.ReplaceAll(key, "_", ""), "owneragentid") {
			return key, true
		}
	}
	return "", false
}

func requirementUpdateRequirementID(raw json.RawMessage) string {
	var fields struct {
		RequirementID string `json:"requirementId"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ""
	}
	return strings.TrimSpace(fields.RequirementID)
}

func requirementUpdateOwnerArgError(key, requirementID string) *shared.Error {
	overridePath := "POST /api/v1/requirements/" + requirementID + "/owner"
	if requirementID == "" {
		overridePath = "POST /api/v1/requirements/{id}/owner"
	}
	hint := "use requirement_owner with action claim|transfer|release (for leaders/secretary; allowed when the requirement has no in_progress task), or ask Boss to override via " +
		overridePath + " with {\"ownerAgentId\":\"<active leader id, or empty to release>\",\"reason\":\"...\",\"scope\":\"...\"} (Boss token)"
	return shared.BadArg("requirement_update cannot change ownership (" + key + "); owner changes use requirement_owner (claim|transfer|release) or the Boss override").
		WithHint(hint)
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
	if !work.IsProjectActor(agent.Role) {
		return nil, shared.ForbiddenTool("task_create is only allowed for leaders and the secretary")
	}
	if verr := work.ValidateTaskCreate(work.TaskInput{RequirementID: args.RequirementID, Title: args.Title, Description: args.Description}); verr != nil {
		return nil, verr
	}
	explicitOwner := strings.TrimSpace(args.OwnerAgentID)
	if explicitOwner != "" {
		target, tfound, gerr := a.store.GetAgent(ctx, explicitOwner)
		if gerr != nil {
			return nil, internal(gerr)
		}
		if !tfound || !agents.Runnable(target.Status) {
			return nil, a.rejectTaskOwner(ctx, agentID, args.RequirementID, "", args.RequirementID, explicitOwner, target, tfound, "task_create")
		}
	}
	now := nowString()
	t := shared.Task{
		ID:            id.New("task"),
		RequirementID: args.RequirementID,
		Title:         strings.TrimSpace(args.Title),
		Description:   args.Description,
		Status:        shared.TaskBacklog,
		Branch:        args.Branch,
		MRURL:         "",
		DependsOn:     "[]",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	// The ownership/in-flight guard runs in the same transaction as the
	// insert: a non-owner project actor cannot start new work on another
	// active leader's in-flight requirement. Unowned and stale-owner
	// requirements stay open.
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		req, found, gerr := q.GetRequirement(ctx, args.RequirementID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("requirement not found")
		}
		if aerr := a.checkRequirementWorkGuard(ctx, q, agent, req, "task_create"); aerr != nil {
			return aerr
		}
		owner := explicitOwner
		if owner == "" {
			owner = agentID
		} else if _, ok, oerr := q.GetAgent(ctx, owner); oerr != nil {
			return oerr
		} else if !ok {
			return shared.NotFound("owner agent not found")
		}
		t.OwnerAgentID = owner
		// Explicit ownerAgentId on create is an assignment to a runnable
		// target: the task is work and starts in_progress. The implicit
		// creator-owned default stays backlog (creating a task is not yet
		// working on it).
		if explicitOwner != "" {
			t.Status = shared.TaskInProgress
		}
		if cerr := q.CreateTask(ctx, t); cerr != nil {
			return cerr
		}
		return a.auditWith(ctx, q, agentID, "task.create", t.ID, "", "", map[string]any{
			"requirementId": t.RequirementID, "ownerAgentId": t.OwnerAgentID, "status": t.Status,
			"fromStatus": shared.TaskBacklog, "autoInProgress": explicitOwner != "",
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	out, derr := a.decorateTaskByID(ctx, a.store, t)
	if derr != nil {
		return nil, internal(derr)
	}
	return out, nil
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
	out, derr := a.decorateTaskByID(ctx, a.store, t)
	if derr != nil {
		return nil, internal(derr)
	}
	return out, nil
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
		return nil, shared.Forbidden("only the task owner, a leader, or the secretary can update this task")
	}
	req, reqFound, rerr := a.store.GetRequirement(ctx, t.RequirementID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("requirement not found")
	}
	if aerr := a.checkRequirementWorkGuard(ctx, a.store, agent, req, "task_update"); aerr != nil {
		return nil, aerr
	}
	previousOwner := t.OwnerAgentID
	fromStatus := t.Status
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
		newOwner := strings.TrimSpace(*args.OwnerAgentID)
		if newOwner != "" {
			target, tfound, gerr := a.store.GetAgent(ctx, newOwner)
			if gerr != nil {
				return nil, internal(gerr)
			}
			if !tfound || !agents.Runnable(target.Status) {
				return nil, a.rejectTaskOwner(ctx, agentID, t.ID, t.ID, t.RequirementID, newOwner, target, tfound, "task_update")
			}
		}
		t.OwnerAgentID = newOwner
		if args.Status == nil {
			if newOwner != "" {
				t.Status = shared.TaskInProgress
			} else if t.Status == shared.TaskInProgress {
				t.Status = shared.TaskBacklog
			}
		}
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
	if args.OwnerAgentID != nil {
		a.audit(ctx, a.store, agentID, "task.assign", t.ID, map[string]any{
			"ownerAgentId": t.OwnerAgentID, "previousOwnerAgentId": previousOwner,
			"fromStatus": fromStatus, "toStatus": t.Status,
			"autoInProgress": t.Status == shared.TaskInProgress && fromStatus != shared.TaskInProgress && args.Status == nil && t.OwnerAgentID != "",
			"autoBacklog":    t.Status == shared.TaskBacklog && fromStatus == shared.TaskInProgress && t.OwnerAgentID == "",
			"assigned":       t.OwnerAgentID != "", "source": "task_update",
			"autoRestart": false, "autoReassign": false,
		})
	}
	out, derr := a.decorateTask(ctx, a.store, req, t)
	if derr != nil {
		return nil, internal(derr)
	}
	return out, nil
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
	req, _, rerr := a.store.GetRequirement(ctx, args.RequirementID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	list, derr := a.decorateTasks(ctx, a.store, req, list)
	if derr != nil {
		return nil, internal(derr)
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
	if !work.IsProjectActor(actor.Role) {
		return nil, shared.ForbiddenTool("task_assign is only allowed for leaders and the secretary")
	}
	task, found, err := a.store.GetTask(ctx, args.TaskID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("task not found")
	}
	req, reqFound, rerr := a.store.GetRequirement(ctx, task.RequirementID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("requirement not found")
	}
	if aerr := a.checkRequirementWorkGuard(ctx, a.store, actor, req, "task_assign"); aerr != nil {
		return nil, aerr
	}
	owner := ""
	if args.OwnerAgentID != nil {
		owner = strings.TrimSpace(*args.OwnerAgentID)
	}
	now := nowString()
	previousOwner := task.OwnerAgentID
	fromStatus := task.Status
	ownerStatus := ""
	if owner != "" {
		target, found, err := a.store.GetAgent(ctx, owner)
		if err != nil {
			return nil, internal(err)
		}
		if found && owner != agentID && actor.Role != shared.RoleSecretary &&
			(target.Role != shared.RoleNiuma || target.LeaderID != actor.ID) {
			return nil, shared.Forbidden("task owner must be one of this leader's niuma (or the leader themself)")
		}
		// Never fake an assignment to a missing or non-runnable agent, and
		// never auto-start/restart it: reject with who/why + hint, leave the
		// task exactly as it was, and record an audited rejection.
		if !found || !agents.Runnable(target.Status) {
			return nil, a.rejectTaskOwner(ctx, agentID, task.ID, task.ID, task.RequirementID, owner, target, found, "task_assign")
		}
		ownerStatus = target.Status
	}
	task.OwnerAgentID = owner
	// Assignment to a runnable target is explicit work: the task moves to
	// in_progress (never stays backlog after assignment). Clearing the owner
	// means nobody is working: an in_progress marker resets to backlog.
	if owner != "" {
		task.Status = shared.TaskInProgress
	} else if task.Status == shared.TaskInProgress {
		task.Status = shared.TaskBacklog
	}
	task.UpdatedAt = now
	if err := a.store.UpdateTask(ctx, task); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "task.assign", task.ID, map[string]any{
		"ownerAgentId": owner, "previousOwnerAgentId": previousOwner, "ownerStatus": ownerStatus,
		"fromStatus": fromStatus, "toStatus": task.Status,
		"autoInProgress": owner != "" && fromStatus != shared.TaskInProgress,
		"autoBacklog":    owner == "" && fromStatus == shared.TaskInProgress,
		"assigned":       owner != "", "runnable": owner != "",
		"autoRestart": false, "autoReassign": false,
	})
	out, derr := a.decorateTask(ctx, a.store, req, task)
	if derr != nil {
		return nil, internal(derr)
	}
	return out, nil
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
		return nil, shared.Forbidden("only the task owner, a leader, or the secretary can update this task")
	}
	req, reqFound, rerr := a.store.GetRequirement(ctx, task.RequirementID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("requirement not found")
	}
	if aerr := a.checkRequirementWorkGuard(ctx, a.store, actor, req, "task_status"); aerr != nil {
		return nil, aerr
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
		return nil, shared.Forbidden("only the task owner, a leader, or the secretary can note this task")
	}
	req, reqFound, rerr := a.store.GetRequirement(ctx, task.RequirementID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("requirement not found")
	}
	if aerr := a.checkRequirementWorkGuard(ctx, a.store, actor, req, "task_note"); aerr != nil {
		return nil, aerr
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
