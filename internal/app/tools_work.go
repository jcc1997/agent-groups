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

// registerWorkTools adds the M3 work-domain tools and project/issue/task
// read/create/update surface (D3 §2.1).
func registerWorkTools() {
	registerTool("project_create", "创建项目（仅 CoS；Boss 走 HTTP）。位置二选一：repo（repoUrl/defaultBranch）或机器目录（nodeId + directory）。", `{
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
	registerTool("project_update", "更新项目（仅 CoS；Boss 走 HTTP）。空字符串清除位置/描述等字段；status=archived 归档、active 取消归档。", `{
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
	registerTool("playbook_read", "读取项目 Playbook（任意角色可读）。", `{
		"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"],"additionalProperties":false}`, toolPlaybookRead)
	registerTool("playbook_update", "更新项目 Playbook（仅 CoS；Boss 走 HTTP）。覆盖保存整篇 Markdown。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"content":{"type":"string"}
		},"required":["projectId","content"],"additionalProperties":false}`, toolPlaybookUpdate)
	registerTool("issue_create", "创建 issue（leader/cos；leader 创建时 owner 为该 leader；cos 创建时默认无 leader owner，可用 ownerAgentId 指定负责 leader）。", `{
		"type":"object","properties":{
			"projectId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"acceptance":{"type":"string"},
			"constraints":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"可选（仅 cos）：负责此 issue 的 leader agentId；省略时无 leader owner，任意 leader 可接手验收"}
		},"required":["projectId","title"],"additionalProperties":false}`, toolIssueCreate)
	registerTool("issue_read", "读取 issue 详情（含任务列表）。", `{
		"type":"object","properties":{"issueId":{"type":"string"}},"required":["issueId"],"additionalProperties":false}`, toolIssueRead)
	registerTool("issue_update", "更新 issue（leader/cos）。不能修改 owner/ownerAgentId；归属变更请用 issue_owner（claim/transfer/release）或 Boss HTTP 覆盖。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"title":{"type":"string"},
			"goal":{"type":"string"},
			"acceptance":{"type":"string"},
			"constraints":{"type":"string"},
			"status":{"type":"string","enum":["draft","open","accepting","accepted","rejected","closed","cancelled"]}
		},"required":["issueId"],"additionalProperties":false}`, toolIssueUpdate)
	registerTool("issue_owner", "issue 归属管理（leader/cos）。inFlight 仅指有 in_progress 任务（ownerRunning 只是运行状态信息，不锁定归属）。未 in-flight（无 in_progress 任务）时，任何 leader/cos 都可以改 owner：leader 可 claim 归自己、transfer 给在职 leader、release 置空；cos 可 claim（须指定在职 leader）/transfer/release；目标是 active 且未归档的 leader。另一 active leader 拥有且 in-flight（有 in_progress 任务）时，非 owner 的 leader/cos 不能 claim/transfer/release（issue_update 与 task_* 也会被守卫拒绝），需 owner 本人或 Boss 通过 POST /api/v1/issues/{id}/owner 显式覆盖（必填 reason/scope，写审计）；无主/旧 owner 且有 in_progress 任务仍可 claim。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"action":{"type":"string","enum":["claim","transfer","release"]},
			"ownerAgentId":{"type":"string","description":"claim：leader 省略/空=自己，cos 必填目标 active leader；transfer：必填目标 active leader；release：省略或空"},
			"reason":{"type":"string","description":"可选：写入审计的原因"}
		},"required":["issueId","action"],"additionalProperties":false}`, toolIssueOwner)
	registerTool("task_create", "创建任务（leader/cos）。", `{
		"type":"object","properties":{
			"issueId":{"type":"string"},
			"title":{"type":"string"},
			"description":{"type":"string"},
			"ownerAgentId":{"type":"string"},
			"branch":{"type":"string"}
		},"required":["issueId","title"],"additionalProperties":false}`, toolTaskCreate)
	registerTool("task_read", "读取任务详情。", `{
		"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"],"additionalProperties":false}`, toolTaskRead)
	registerTool("task_update", "更新任务（leader/cos 或任务 owner）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"title":{"type":"string"},
			"description":{"type":"string"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"]},
			"ownerAgentId":{"type":"string"},
			"branch":{"type":"string"},
			"mrUrl":{"type":"string"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskUpdate)
	registerTool("task_list", "列出某个 issue 下的任务。", `{
		"type":"object","properties":{"issueId":{"type":"string"}},"required":["issueId"],"additionalProperties":false}`, toolTaskList)
	registerTool("task_assign", "把任务指派给可运行的 niuma（leader 仅自己的 niuma；cos 可指派任意 niuma）或自己/置空；目标必须可运行（starting/idle/running/stalled），stopped/error/archived/created/missing 显式拒绝并写 task.assign.rejected 审计（不自动启动/改派）；成功指派到可运行目标时任务自动置 in_progress（task.assign 审计记录 fromStatus/toStatus），置空时 in_progress 回 backlog。D3 §2.1 任务组。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"ownerAgentId":{"type":"string","description":"niuma agentId；空字符串/null 表示回收"}
		},"required":["taskId"],"additionalProperties":false}`, toolTaskAssign)
	registerTool("task_status", "更新任务状态（leader/cos 或任务 owner；blocked 必须带原因，写入任务备注）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"]},
			"reason":{"type":"string","description":"blocked 或状态变化说明"}
		},"required":["taskId","status"],"additionalProperties":false}`, toolTaskStatus)
	registerTool("task_note", "给任务追加一条备注（leader/cos 或任务 owner；写 task_notes 表）。", `{
		"type":"object","properties":{
			"taskId":{"type":"string"},
			"text":{"type":"string"}
		},"required":["taskId","text"],"additionalProperties":false}`, toolTaskNote)
}

// ----- acceptance -----

// acceptanceIssueIDs normalizes the n:1 link input: issueIds wins
// when present, the single issueId is the one-element fallback. Order is
// preserved (the first id is the primary/compat issue), empties and
// duplicates are dropped.
func acceptanceIssueIDs(in shared.AcceptanceSubmitInput) []string {
	raw := in.IssueIDs
	if len(raw) == 0 {
		raw = []string{in.IssueID}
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
// links exactly the same issue set (order-insensitive) and can take
// another round: a still-pending card is updated in place, and a card the Boss
// already rejected is reused for the next submission instead of posting a
// second one. Other terminal states (accepted/withdrawn/superseded) are never
// reused.
func (a *App) updatableAcceptance(ctx context.Context, q ports.Queries, leaderID, roomID string, issueIDs []string) (shared.Acceptance, bool, error) {
	if len(issueIDs) == 0 {
		return shared.Acceptance{}, false, nil
	}
	cards, err := q.ListAcceptancesByIssue(ctx, issueIDs[0])
	if err != nil {
		return shared.Acceptance{}, false, err
	}
	want := make(map[string]bool, len(issueIDs))
	for _, id := range issueIDs {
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
		links := card.AllIssueIDs()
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
// acceptance row in one transaction. One card may cover several issues
// (n:1, req_20261221T070639_b9538eaf): issueIds is the full ordered list
// and issueId stays the primary/first one for compatibility. No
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
	issueIDs := acceptanceIssueIDs(in)
	if len(issueIDs) == 0 {
		return nil, shared.BadArg("issueId is required")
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
		if agent.Role == shared.RoleCoS {
			denied = denied.WithHint("the issue's leader submits acceptance; the cos can relay the boss's decision via room_say kind=decision")
		}
		return nil, denied
	}
	reqs := make([]shared.Issue, 0, len(issueIDs))
	projectID := ""
	maxRound := 0
	for _, issueID := range issueIDs {
		req, found, rerr := a.store.GetIssue(ctx, issueID)
		if rerr != nil {
			return nil, internal(rerr)
		}
		if !found {
			return nil, shared.NotFound("issue not found")
		}
		if work.IssueClosed(req.Status) {
			return nil, shared.Conflict("issue is already closed or accepted")
		}
		if req.OwnerAgentID != "" && req.OwnerAgentID != agentID {
			return nil, shared.Forbidden("issue belongs to another leader")
		}
		if _, ok, perr := a.store.GetProject(ctx, req.ProjectID); perr != nil {
			return nil, internal(perr)
		} else if !ok {
			return nil, shared.NotFound("project not found")
		}
		if projectID == "" {
			projectID = req.ProjectID
		} else if req.ProjectID != projectID {
			return nil, shared.BadArg("issues must belong to the same project")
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
	issueTitles := make([]string, 0, len(reqs))
	for _, req := range reqs {
		issueTitles = append(issueTitles, req.Title)
	}
	card = shared.Message{
		ID:         cardID,
		RoomID:     leaderRoom.ID,
		AuthorID:   agentID,
		AuthorKind: shared.RoleLeader,
		Content:    shared.TextContent(in.Summary),
		Kind:       shared.MessageAcceptance,
		Data: json.RawMessage(jsonString(map[string]any{
			"issueId":     primary.ID,
			"issueIds":    issueIDs,
			"issueTitles": issueTitles,
			"summary":     in.Summary,
			"howVerified": in.HowVerified,
			"evidence":    in.Evidence,
			"knownLimits": in.KnownLimits,
			"branch":      in.Branch,
			"round":       round,
		})),
		Mentions:  json.RawMessage("[]"),
		CreatedAt: now,
	}
	acceptance = shared.Acceptance{
		ID:        cardID,
		IssueID:   primary.ID,
		IssueIDs:  issueIDs,
		LeaderID:  agentID,
		RoomID:    leaderRoom.ID,
		Summary:   in.Summary,
		Branch:    in.Branch,
		Evidence:  string(evidenceJSON),
		Round:     round,
		Status:    shared.AcceptanceSubmitted,
		CreatedAt: now,
	}

	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		// One updatable card: a re-submission for the same issue set
		// rewrites the pending card (content/round) instead of posting a second.
		if existing, found, ferr := a.updatableAcceptance(ctx, q, agentID, leaderRoom.ID, issueIDs); ferr != nil {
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
			if err := q.UpdateMessageContent(ctx, card.ID, card.Content, card.Data); err != nil {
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
			req.Status = shared.IssueAccepting
			req.AcceptanceRound = round
			req.UpdatedAt = now
			if err := q.UpdateIssue(ctx, req); err != nil {
				return err
			}
		}
		detail := map[string]any{
			"issueId": primary.ID, "issueIds": issueIDs,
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
		"acceptanceId": cardID,
		"roomId":       leaderRoom.ID,
		"messageId":    cardID,
		"round":        round,
		"issueId":      primary.ID,
		"issueIds":     issueIDs,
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

// toolAcceptanceSupersede lets the cos mark a pending acceptance as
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
	if agent.Role != shared.RoleCoS {
		denied := shared.ForbiddenTool("acceptance_supersede is only allowed for cos")
		if agent.Role == shared.RoleLeader {
			denied = denied.WithHint("leaders can withdraw their own pending card with acceptance_withdraw; ask boss/cos to supersede")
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
	var args ProjectCreateInput
	if derr := decodeArgs(raw, &args); derr != nil {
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
	p = work.ApplyStarterPlaybook(p)
	issues, err := a.store.ListIssues(ctx, p.ID)
	if err != nil {
		return nil, internal(err)
	}
	issues, err = a.decorateIssues(ctx, a.store, issues)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"project": p, "issues": issues}, nil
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
	if derr := decodeArgs(raw, &args); derr != nil {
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

func toolProjectList(ctx context.Context, a *App, agentID string, _ json.RawMessage) (any, error) {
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
	if derr := decodeArgs(raw, &args); derr != nil {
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
	if derr := decodeArgs(raw, &args); derr != nil {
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
		return nil, shared.ForbiddenTool("issue_create is only allowed for leaders and the cos")
	}
	in := work.IssueInput{ProjectID: args.ProjectID, Title: args.Title, Goal: args.Goal, Acceptance: args.Acceptance, Constraints: args.Constraints}
	if verr := work.ValidateIssueCreate(in); verr != nil {
		return nil, verr
	}
	if _, found, err := a.store.GetProject(ctx, args.ProjectID); err != nil {
		return nil, internal(err)
	} else if !found {
		return nil, shared.NotFound("project not found")
	}
	owner := agentID
	if agent.Role == shared.RoleCoS {
		// D3 §13.5: the cos can create issues but does not submit
		// leader acceptance. ownerAgentId may name the responsible leader;
		// otherwise leave the issue without a leader owner so any leader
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
	r := shared.Issue{
		ID:           id.New("iss"),
		ProjectID:    args.ProjectID,
		Title:        strings.TrimSpace(args.Title),
		Goal:         args.Goal,
		Acceptance:   args.Acceptance,
		Constraints:  args.Constraints,
		OwnerAgentID: owner,
		Status:       shared.IssueOpen,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := a.store.CreateIssue(ctx, r); err != nil {
		return nil, internal(err)
	}
	a.audit(ctx, a.store, agentID, "issue.create", r.ID, map[string]any{"projectId": r.ProjectID})
	// Stage1 16 §9: the platform creates the issue board with the
	// issue (main page placeholder; blocks are added via whiteboard tools).
	if a.boards != nil {
		page := shared.BoardPage{ID: "main", Title: r.Title, Blocks: []shared.BoardBlock{}}
		if err := a.boards.WritePage(ctx, r.ProjectID, r.ID, page); err != nil {
			a.log.Warn("create issue board page failed", "issueId", r.ID, "error", err)
		} else {
			a.gitTrigger("board-write", r.ID+" main")
		}
	}
	a.gitTrigger("issue-create", r.Title)
	decorated, derr := a.decorateStoredIssue(ctx, r)
	if derr != nil {
		return nil, internal(derr)
	}
	return decorated, nil
}

func toolIssueRead(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID string `json:"issueId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if args.IssueID == "" {
		return nil, shared.BadArg("issueId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	r, found, err := a.store.GetIssue(ctx, args.IssueID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("issue not found")
	}
	tasks, err := a.store.ListTasks(ctx, r.ID)
	if err != nil {
		return nil, internal(err)
	}
	r, err = a.decorateIssue(ctx, a.store, r, tasks)
	if err != nil {
		return nil, internal(err)
	}
	tasks, err = a.decorateTasks(ctx, a.store, r, tasks)
	if err != nil {
		return nil, internal(err)
	}
	return map[string]any{"issue": r, "tasks": tasks}, nil
}

func toolIssueUpdate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	// issue_update must not silently ignore an ownership field: owner
	// changes use issue_owner (claim|transfer|release) or the Boss HTTP
	// override. Reject before any read/write/audit so nothing is mutated.
	if key, ok := issueUpdateOwnerArg(raw); ok {
		return nil, issueUpdateOwnerArgError(key, issueUpdateIssueID(raw))
	}
	var args struct {
		IssueID     string  `json:"issueId"`
		Title       *string `json:"title"`
		Goal        *string `json:"goal"`
		Acceptance  *string `json:"acceptance"`
		Constraints *string `json:"constraints"`
		Status      *string `json:"status"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	r, found, err := a.store.GetIssue(ctx, args.IssueID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("issue not found")
	}
	if !work.CanEdit(agent.Role, agentID, r.OwnerAgentID) {
		return nil, shared.Forbidden("only the issue owner, a leader, or the cos can update this issue")
	}
	if aerr := a.checkIssueWorkGuard(ctx, a.store, agent, r, "issue_update"); aerr != nil {
		return nil, aerr
	}
	if args.Status != nil {
		if verr := work.ValidateIssuePatch(true, *args.Status, "", false); verr != nil {
			return nil, verr
		}
		switch *args.Status {
		case shared.IssueAccepted, shared.IssueClosed:
			return nil, shared.Conflict("issue closes only through acceptance (D1 §3.2)").
				WithHint("submit acceptance via acceptance_submit, then boss decides; boss can cancel/reopen via HTTP API")
		}
		r.Status = *args.Status
	}
	if args.Title != nil {
		if verr := work.ValidateIssuePatch(false, "", *args.Title, true); verr != nil {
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
		if uerr := q.UpdateIssue(ctx, r); uerr != nil {
			return uerr
		}
		_, cerr := a.convergeIssueTasksTx(ctx, q, r, agentID, "issue_update", r.UpdatedAt)
		return cerr
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.gitTrigger("issue-update", r.ID)
	decorated, derr := a.decorateStoredIssue(ctx, r)
	if derr != nil {
		return nil, internal(derr)
	}
	return decorated, nil
}

// issueUpdateOwnerArg reports whether the raw issue_update
// arguments carry an ownership key (ownerAgentId / owner_agent_id, any
// casing). Such an argument used to be silently ignored; it now fails with
// BAD_ARG pointing at issue_owner or the Boss override.
func issueUpdateOwnerArg(raw json.RawMessage) (string, bool) {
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

func issueUpdateIssueID(raw json.RawMessage) string {
	var fields struct {
		IssueID string `json:"issueId"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ""
	}
	return strings.TrimSpace(fields.IssueID)
}

func issueUpdateOwnerArgError(key, issueID string) *shared.Error {
	overridePath := "POST /api/v1/issues/" + issueID + "/owner"
	if issueID == "" {
		overridePath = "POST /api/v1/issues/{id}/owner"
	}
	hint := "use issue_owner with action claim|transfer|release (for leaders/cos; allowed when the issue has no in_progress task), or ask Boss to override via " +
		overridePath + " with {\"ownerAgentId\":\"<active leader id, or empty to release>\",\"reason\":\"...\",\"scope\":\"...\"} (Boss token)"
	return shared.BadArg("issue_update cannot change ownership (" + key + "); owner changes use issue_owner (claim|transfer|release) or the Boss override").
		WithHint(hint)
}

// ----- task tools -----

func toolTaskCreate(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID      string `json:"issueId"`
		Title        string `json:"title"`
		Description  string `json:"description"`
		OwnerAgentID string `json:"ownerAgentId"`
		Branch       string `json:"branch"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if !work.IsProjectActor(agent.Role) {
		return nil, shared.ForbiddenTool("task_create is only allowed for leaders and the cos")
	}
	if verr := work.ValidateTaskCreate(work.TaskInput{IssueID: args.IssueID, Title: args.Title, Description: args.Description}); verr != nil {
		return nil, verr
	}
	explicitOwner := strings.TrimSpace(args.OwnerAgentID)
	if explicitOwner != "" {
		target, tfound, gerr := a.store.GetAgent(ctx, explicitOwner)
		if gerr != nil {
			return nil, internal(gerr)
		}
		if !tfound || !agents.Runnable(target.Status) {
			return nil, a.rejectTaskOwner(ctx, agentID, args.IssueID, "", args.IssueID, explicitOwner, target, tfound, "task_create")
		}
	}
	now := nowString()
	t := shared.Task{
		ID:          id.New("task"),
		IssueID:     args.IssueID,
		Title:       strings.TrimSpace(args.Title),
		Description: args.Description,
		Status:      shared.TaskBacklog,
		Branch:      args.Branch,
		MRURL:       "",
		DependsOn:   "[]",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	// The ownership/in-flight guard runs in the same transaction as the
	// insert: a non-owner project actor cannot start new work on another
	// active leader's in-flight issue. Unowned and stale-owner
	// issues stay open.
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		req, found, gerr := q.GetIssue(ctx, args.IssueID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("issue not found")
		}
		if aerr := a.checkIssueWorkGuard(ctx, q, agent, req, "task_create"); aerr != nil {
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
			"issueId": t.IssueID, "ownerAgentId": t.OwnerAgentID, "status": t.Status,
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
		return nil, shared.Forbidden("only the task owner, a leader, or the cos can update this task")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, t.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	if aerr := a.checkIssueWorkGuard(ctx, a.store, agent, req, "task_update"); aerr != nil {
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
				return nil, a.rejectTaskOwner(ctx, agentID, t.ID, t.ID, t.IssueID, newOwner, target, tfound, "task_update")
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
		IssueID string `json:"issueId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	if args.IssueID == "" {
		return nil, shared.BadArg("issueId is required")
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	list, err := a.store.ListTasks(ctx, args.IssueID)
	if err != nil {
		return nil, internal(err)
	}
	req, _, rerr := a.store.GetIssue(ctx, args.IssueID)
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
		return nil, shared.ForbiddenTool("task_assign is only allowed for leaders and the cos")
	}
	task, found, err := a.store.GetTask(ctx, args.TaskID)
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
	if aerr := a.checkIssueWorkGuard(ctx, a.store, actor, req, "task_assign"); aerr != nil {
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
		if found && owner != agentID && actor.Role != shared.RoleCoS &&
			(target.Role != shared.RoleNiuma || target.LeaderID != actor.ID) {
			return nil, shared.Forbidden("task owner must be one of this leader's niuma (or the leader themself)")
		}
		// Never fake an assignment to a missing or non-runnable agent, and
		// never auto-start/restart it: reject with who/why + hint, leave the
		// task exactly as it was, and record an audited rejection.
		if !found || !agents.Runnable(target.Status) {
			return nil, a.rejectTaskOwner(ctx, agentID, task.ID, task.ID, task.IssueID, owner, target, found, "task_assign")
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
		return nil, shared.Forbidden("only the task owner, a leader, or the cos can update this task")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, task.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	if aerr := a.checkIssueWorkGuard(ctx, a.store, actor, req, "task_status"); aerr != nil {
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
		return nil, shared.Forbidden("only the task owner, a leader, or the cos can note this task")
	}
	req, reqFound, rerr := a.store.GetIssue(ctx, task.IssueID)
	if rerr != nil {
		return nil, internal(rerr)
	}
	if !reqFound {
		return nil, shared.NotFound("issue not found")
	}
	if aerr := a.checkIssueWorkGuard(ctx, a.store, actor, req, "task_note"); aerr != nil {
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
