package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// attentionDefaultLimit / attentionMaxLimit bound the unified attention page.
const (
	attentionDefaultLimit = 20
	attentionMaxLimit     = 100
)

// registerAttentionTool registers attention: the CoS-only unified attention
// query (class=approval rows come from the PendingRequests read model;
// class=anomaly rows from the work_overview attention kinds).
func registerAttentionTool() {
	registerTool("attention", "统一 attention 查询（仅 CoS，只读）：两类——class=approval（待审批，直接复用 pending_requests 同源同字段：handback/final_rollup/proposal 的 kind/requestMessageId/roomId/title/body/authorId/authorName/projectId/projectIds[]/multiProject/targets[]/issueId/issueNumber/issueTitle/issueIds[]/taskId/taskNumber/taskTitle/createdAt/ageSeconds/age/stale/status/url/link）与 class=anomaly（异常：agent_error / agent_stalled / task_stale / idle_in_progress / stale_issue / stale_task，带 agentId/agentName/reasons/waitingOn/at）。与 Dashboard「当前待审批」同源。按 class（默认 all）/ kind / projectId 过滤；最急/最旧在前；返回 total + limit + items。", `{
		"type":"object",
		"properties":{
			"class":{"type":"string","enum":["approval","anomaly","all"],"description":"可选：approval（待审批）| anomaly（异常）| all（默认）"},
			"kind":{"type":"string","description":"可选：按 kind 过滤（approval: handback|final_rollup|proposal；anomaly: agent_error|agent_stalled|task_stale|idle_in_progress|stale_issue|stale_task）"},
			"projectId":{"type":"string","description":"可选：只看目标属于该项目的条目"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"可选：最多返回条数（默认 20，最大 100）"}
		},
		"additionalProperties":false}`, toolAttention)
}

func toolAttention(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("attention is only allowed for the cos").
			WithHint("leaders: task_read / issue_read show pending handbacks on their tasks")
	}
	var args struct {
		Class     string `json:"class"`
		Kind      string `json:"kind"`
		ProjectID string `json:"projectId"`
		Limit     int    `json:"limit"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	return a.Attention(ctx, shared.AttentionFilter{
		Class:     args.Class,
		Kind:      args.Kind,
		ProjectID: args.ProjectID,
		Limit:     args.Limit,
	})
}

// Attention is the single read source for the unified attention query. The
// class=approval rows are the PendingRequests read model (same source, not
// recomputed); class=anomaly rows are the work_overview attention anomaly
// kinds (awaiting_request there is dropped: approvals come from
// PendingRequests). class defaults to all; kind/projectId narrow the result.
func (a *App) Attention(ctx context.Context, filter shared.AttentionFilter) (shared.AttentionResult, error) {
	class := strings.ToLower(strings.TrimSpace(filter.Class))
	switch class {
	case "", "all", shared.AttentionClassApproval, shared.AttentionClassAnomaly:
	default:
		return shared.AttentionResult{}, shared.BadArg("class must be approval|anomaly|all")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = attentionDefaultLimit
	}
	if limit > attentionMaxLimit {
		limit = attentionMaxLimit
	}
	kind := strings.TrimSpace(filter.Kind)
	projectID := strings.TrimSpace(filter.ProjectID)
	wantApproval := class == "" || class == "all" || class == shared.AttentionClassApproval
	wantAnomaly := class == "" || class == "all" || class == shared.AttentionClassAnomaly
	if kind != "" {
		if isApprovalRequestKind(kind) {
			wantAnomaly = false
		} else {
			wantApproval = false
		}
	}

	// Approval rows: PendingRequests already applies kind/project and reports
	// the real total; its page (≤100, oldest first) is kept in its own order.
	var approvals []shared.AttentionItem
	approvalTotal := 0
	if wantApproval {
		pending, perr := a.PendingRequests(ctx, shared.PendingRequestFilter{
			Kind:      kind,
			ProjectID: projectID,
			Limit:     pendingRequestsMaxLimit,
		})
		if perr != nil {
			return shared.AttentionResult{}, perr
		}
		approvalTotal = pending.Total
		for _, p := range pending.Items {
			approvals = append(approvals, attentionItemFromPendingRequest(p))
		}
	}

	// Anomaly rows: regroup the work_overview candidates without the approval
	// ones. A group whose most urgent kind is awaiting_request still keeps its
	// anomaly kinds; its approval is already listed above from PendingRequests.
	var anomalies []shared.AttentionItem
	if wantAnomaly {
		var candidates []shared.WorkOverviewAttention
		if _, oerr := a.workOverviewCore(ctx, WorkOverviewFilter{}, &candidates); oerr != nil {
			return shared.AttentionResult{}, oerr
		}
		groups := newAttentionBuilder()
		for _, c := range candidates {
			if c.Kind == work.AttentionAwaitingRequest {
				continue
			}
			groups.add(c)
		}
		now := pendingHandbackNow()
		var agentProjects map[string]string
		for _, g := range groups.finish("", "") {
			item := attentionItemFromOverviewAttention(g, now)
			// Agent-scoped anomalies with no issue take the agent's project
			// (self defaultProjectId, else the leader's); none means unattributed.
			if item.ProjectID == "" && item.AgentID != "" {
				if agentProjects == nil {
					agentProjects = a.attentionAgentProjects(ctx)
				}
				item.ProjectID = agentProjects[item.AgentID]
			}
			if kind != "" && !attentionItemHasKind(item, kind) {
				continue
			}
			if projectID != "" && !attentionItemMatchesProject(item, projectID) {
				continue
			}
			anomalies = append(anomalies, item)
		}
		sort.SliceStable(anomalies, func(i, j int) bool {
			return attentionItemLess(anomalies[i], anomalies[j])
		})
	}

	total := approvalTotal + len(anomalies)
	items := make([]shared.AttentionItem, 0, len(approvals)+len(anomalies))
	items = append(items, approvals...)
	items = append(items, anomalies...)
	if len(items) > limit {
		items = items[:limit]
	}
	return shared.AttentionResult{Total: total, Limit: limit, Items: items}, nil
}

// attentionAgentProjects maps each agent to its effective default project,
// using the same attribution as the dashboard.
func (a *App) attentionAgentProjects(ctx context.Context) map[string]string {
	list, err := a.store.ListAgents(ctx)
	if err != nil {
		return map[string]string{}
	}
	return a.dashboardAgentProjects(ctx, list)
}

// attentionItemHasKind matches the primary kind or any grouped kind, so a
// secondary anomaly kind in a group can be queried.
func attentionItemHasKind(item shared.AttentionItem, kind string) bool {
	if item.Kind == kind {
		return true
	}
	for _, k := range item.Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

func isApprovalRequestKind(kind string) bool {
	switch kind {
	case shared.RequestKindHandback, shared.RequestKindFinalRollup, shared.RequestKindProposal:
		return true
	}
	return false
}

// attentionItemFromPendingRequest flattens a PendingRequest row into the
// unified attention item (same fields, class=approval).
func attentionItemFromPendingRequest(p shared.PendingRequest) shared.AttentionItem {
	return shared.AttentionItem{
		Class:            shared.AttentionClassApproval,
		Kind:             p.Kind,
		Kinds:            []string{p.Kind},
		Title:            p.Title,
		Body:             p.Body,
		AuthorID:         p.AuthorID,
		AuthorName:       p.AuthorName,
		RoomID:           p.RoomID,
		ProjectID:        p.ProjectID,
		ProjectIDs:       p.ProjectIDs,
		MultiProject:     p.MultiProject,
		Targets:          p.Targets,
		IssueID:          p.IssueID,
		IssueNumber:      p.IssueNumber,
		IssueTitle:       p.IssueTitle,
		IssueIDs:         p.IssueIDs,
		TaskID:           p.TaskID,
		TaskNumber:       p.TaskNumber,
		TaskTitle:        p.TaskTitle,
		RequestMessageID: p.RequestMessageID,
		Status:           p.Status,
		CreatedAt:        p.CreatedAt,
		AgeSeconds:       p.AgeSeconds,
		Age:              p.Age,
		Stale:            p.Stale,
		At:               p.CreatedAt,
		URL:              p.URL,
		Link:             p.Link,
	}
}

// attentionItemFromOverviewAttention converts one work_overview attention
// anomaly into the unified attention item (class=anomaly).
func attentionItemFromOverviewAttention(w shared.WorkOverviewAttention, now time.Time) shared.AttentionItem {
	item := shared.AttentionItem{
		Class:       shared.AttentionClassAnomaly,
		Kind:        w.Kind,
		Kinds:       append([]string(nil), w.Kinds...),
		IssueID:     w.IssueID,
		IssueNumber: w.IssueNumber,
		IssueTitle:  w.IssueTitle,
		IssueIDs:    append([]string(nil), w.IssueIDs...),
		TaskID:      w.TaskID,
		TaskTitle:   w.TaskTitle,
		AgentID:     w.AgentID,
		AgentName:   w.AgentName,
		ProjectID:   w.ProjectID,
		WaitingOn:   w.WaitingOn,
		Reasons:     append([]string(nil), w.Reasons...),
		At:          w.At,
		CreatedAt:   w.At,
	}
	switch {
	case w.TaskTitle != "":
		item.Title = w.TaskTitle
	case w.IssueTitle != "":
		item.Title = w.IssueTitle
	case w.AgentName != "":
		item.Title = w.AgentName
	}
	if item.Reasons == nil {
		item.Reasons = []string{}
	}
	if created, err := time.Parse(time.RFC3339, strings.TrimSpace(w.At)); err == nil {
		secs := int64(now.Sub(created).Seconds())
		if secs < 0 {
			secs = 0
		}
		item.AgeSeconds = secs
		item.Age = pendingHandbackAge(secs)
	}
	return item
}

// attentionItemMatchesProject matches the projectId filter against the
// item's target project (approval rows may span several projects).
func attentionItemMatchesProject(item shared.AttentionItem, projectID string) bool {
	if item.ProjectID == projectID {
		return true
	}
	for _, id := range item.ProjectIDs {
		if id == projectID {
			return true
		}
	}
	return false
}

func attentionClassRank(class string) int {
	if class == shared.AttentionClassApproval {
		return 0
	}
	return 1
}

// attentionItemLess orders approval rows first (oldest first, the same order
// as pending_requests) and anomaly rows by the work_overview urgency rank
// (AttentionKindRank), then oldest first.
func attentionItemLess(a, b shared.AttentionItem) bool {
	if ra, rb := attentionClassRank(a.Class), attentionClassRank(b.Class); ra != rb {
		return ra < rb
	}
	if a.Class == shared.AttentionClassApproval {
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.RequestMessageID != b.RequestMessageID {
			return a.RequestMessageID < b.RequestMessageID
		}
		return a.TaskID < b.TaskID
	}
	if ra, rb := work.AttentionKindRank(a.Kind), work.AttentionKindRank(b.Kind); ra != rb {
		return ra < rb
	}
	if a.At != b.At {
		return a.At < b.At
	}
	if a.IssueID != b.IssueID {
		return a.IssueID < b.IssueID
	}
	if a.AgentID != b.AgentID {
		return a.AgentID < b.AgentID
	}
	return a.TaskID < b.TaskID
}
