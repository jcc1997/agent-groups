package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// pendingRequestsDefaultLimit / pendingRequestsMaxLimit bound the unified
// pending_requests page size.
const (
	pendingRequestsDefaultLimit = 20
	pendingRequestsMaxLimit     = 100
	pendingRequestSnippetRunes  = 200
)

// registerPendingRequestsTool registers pending_requests: the CoS-only
// unified "当前待审批" query across all three undecided request kinds.
func registerPendingRequestsTool() {
	registerTool("pending_requests", "统一查询「当前待审批」的未裁决请求（仅 CoS，只读）：覆盖 handback / final_rollup / proposal 三类，字段含 kind、requestMessageId、roomId、title/body 摘要、发起人（authorId/authorName）、目标（targets + issueId/issueNumber/issueTitle/taskId/taskNumber/taskTitle）、createdAt、ageSeconds/age、stale（>24h）、status=pending、url/link（/rooms/<roomId>#msg-<messageId>）。与 Dashboard「当前待审批」同源。按 createdAt 升序（最旧在前）；可按 kind / issueId / authorId / staleOnly 过滤；返回 total + limit + items。", `{
		"type":"object",
		"properties":{
			"kind":{"type":"string","enum":["handback","final_rollup","proposal"],"description":"可选：只查某一类请求"},
			"issueId":{"type":"string","description":"可选：只看目标涉及该 issue 的请求"},
			"authorId":{"type":"string","description":"可选：只看某个发起人的请求"},
			"staleOnly":{"type":"boolean","description":"可选：只看等待超过 24h 的 stale 请求"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"可选：最多返回条数（默认 20，最大 100）"}
		},
		"additionalProperties":false}`, toolPendingRequests)
}

func toolPendingRequests(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("pending_requests is only allowed for the cos").
			WithHint("leaders: task_read / issue_read show pending handbacks on their tasks")
	}
	var args struct {
		Kind      string `json:"kind"`
		IssueID   string `json:"issueId"`
		AuthorID  string `json:"authorId"`
		StaleOnly bool   `json:"staleOnly"`
		Limit     int    `json:"limit"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	return a.PendingRequests(ctx, shared.PendingRequestFilter{
		Kind:      args.Kind,
		IssueID:   args.IssueID,
		AuthorID:  args.AuthorID,
		StaleOnly: args.StaleOnly,
		Limit:     args.Limit,
	})
}

// PendingRequests is the single read source for "当前待审批 / requests
// pending": the pending_requests MCP tool and GET /api/v1/pending-requests
// (Dashboard #99) both call it. Read-only; derived from the same in-process
// pending-request snapshot as work_overview.
func (a *App) PendingRequests(ctx context.Context, filter shared.PendingRequestFilter) (shared.PendingRequestsResult, error) {
	res, err := a.requests.PendingRequests(ctx, a.store, filter)
	if err != nil {
		if _, ok := shared.AsError(err); ok {
			return shared.PendingRequestsResult{}, err
		}
		return shared.PendingRequestsResult{}, internal(err)
	}
	return res, nil
}

func (r *Requests) PendingRequests(ctx context.Context, q ports.Queries, filter shared.PendingRequestFilter) (shared.PendingRequestsResult, error) {
	kind := strings.ToLower(strings.TrimSpace(filter.Kind))
	switch kind {
	case "", shared.RequestKindHandback, shared.RequestKindFinalRollup, shared.RequestKindProposal:
	default:
		return shared.PendingRequestsResult{}, shared.BadArg("kind must be handback|final_rollup|proposal")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = pendingRequestsDefaultLimit
	}
	if limit > pendingRequestsMaxLimit {
		limit = pendingRequestsMaxLimit
	}
	snap, err := r.PendingSnapshot(ctx, q)
	if err != nil {
		return shared.PendingRequestsResult{}, err
	}
	rows, err := r.pendingRequestRows(ctx, q, snap, pendingHandbackNow())
	if err != nil {
		return shared.PendingRequestsResult{}, err
	}
	issueFilter := strings.TrimSpace(filter.IssueID)
	authorFilter := strings.TrimSpace(filter.AuthorID)
	filtered := make([]shared.PendingRequest, 0, len(rows))
	for _, row := range rows {
		if kind != "" && row.Kind != kind {
			continue
		}
		if authorFilter != "" && row.AuthorID != authorFilter {
			continue
		}
		if issueFilter != "" && !pendingRequestMatchesIssue(row, issueFilter) {
			continue
		}
		if filter.StaleOnly && !row.Stale {
			continue
		}
		filtered = append(filtered, row)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.RoomID != b.RoomID {
			return a.RoomID < b.RoomID
		}
		if a.RequestMessageID != b.RequestMessageID {
			return a.RequestMessageID < b.RequestMessageID
		}
		return a.TaskID < b.TaskID
	})
	total := len(filtered)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	if filtered == nil {
		filtered = []shared.PendingRequest{}
	}
	return shared.PendingRequestsResult{Total: total, Limit: limit, Items: filtered}, nil
}

// pendingRequestRows projects the pending snapshot (leader-room final_rollup/
// proposal + office-room handbacks) into the unified PendingRequest rows.
func (r *Requests) pendingRequestRows(ctx context.Context, q ports.Queries, snap pendingRequestSnapshot, now time.Time) ([]shared.PendingRequest, error) {
	issueCache := map[string]shared.Issue{}
	issueOf := func(issueID string) (shared.Issue, bool, error) {
		issueID = strings.TrimSpace(issueID)
		if issueID == "" {
			return shared.Issue{}, false, nil
		}
		if cached, ok := issueCache[issueID]; ok {
			return cached, true, nil
		}
		issue, found, err := q.GetIssue(ctx, issueID)
		if err != nil {
			return shared.Issue{}, false, err
		}
		if found {
			issueCache[issueID] = issue
		}
		return issue, found, nil
	}
	rows := make([]shared.PendingRequest, 0, len(snap.handback)+len(snap.entries))
	for _, entry := range snap.handback {
		row := shared.PendingRequest{
			Kind:             shared.RequestKindHandback,
			RequestMessageID: entry.messageID,
			RoomID:           entry.roomID,
			Title:            entry.taskTitle,
			Body:             truncateRunes(strings.TrimSpace(entry.body), pendingRequestSnippetRunes),
			AuthorID:         entry.authorID,
			AuthorName:       entry.authorName,
			IssueID:          entry.issueID,
			IssueNumber:      entry.issueNumber,
			IssueTitle:       entry.issueTitle,
			TaskID:           entry.taskID,
			TaskNumber:       entry.taskNumber,
			TaskTitle:        entry.taskTitle,
			Targets: []shared.PendingRequestTarget{{
				IssueID: entry.issueID, IssueNumber: entry.issueNumber, IssueTitle: entry.issueTitle,
				TaskID: entry.taskID, TaskNumber: entry.taskNumber, TaskTitle: entry.taskTitle,
			}},
			Status:    shared.RequestStatusPending,
			CreatedAt: entry.createdAt,
			URL:       entry.url,
		}
		if row.Title == "" {
			row.Title = truncateRunes(strings.TrimSpace(entry.body), pendingRequestSnippetRunes)
		}
		if issue, found, err := issueOf(entry.issueID); err != nil {
			return nil, err
		} else if found {
			row.ProjectID = issue.ProjectID
		}
		applyPendingRequestAge(&row, entry.createdAt, now)
		row.Link = pendingRequestLink(entry.roomID, entry.messageID)
		rows = append(rows, row)
	}
	for _, entry := range snap.entries {
		row := shared.PendingRequest{
			Kind:             entry.kind,
			RequestMessageID: entry.messageID,
			RoomID:           entry.roomID,
			Body:             truncateRunes(strings.TrimSpace(entry.body), pendingRequestSnippetRunes),
			AuthorID:         entry.authorID,
			AuthorName:       entry.authorName,
			Targets:          []shared.PendingRequestTarget{},
			Status:           shared.RequestStatusPending,
			CreatedAt:        entry.createdAt,
		}
		switch entry.kind {
		case shared.RequestKindProposal:
			row.Title = entry.title
		case shared.RequestKindFinalRollup:
			row.IssueIDs = append([]string(nil), entry.issueIDs...)
			row.Targets = make([]shared.PendingRequestTarget, 0, len(entry.issueIDs))
			for _, issueID := range entry.issueIDs {
				target := shared.PendingRequestTarget{IssueID: issueID}
				issue, found, err := issueOf(issueID)
				if err != nil {
					return nil, err
				}
				if found {
					target.IssueNumber = issue.Number
					target.IssueTitle = issue.Title
					if row.ProjectID == "" {
						row.ProjectID = issue.ProjectID
					}
					if row.IssueID == "" {
						row.IssueID, row.IssueNumber, row.IssueTitle = issue.ID, issue.Number, issue.Title
					}
				}
				row.Targets = append(row.Targets, target)
			}
			row.Title = row.IssueTitle
		}
		if row.Title == "" {
			row.Title = truncateRunes(strings.TrimSpace(entry.body), pendingRequestSnippetRunes)
		}
		applyPendingRequestAge(&row, entry.createdAt, now)
		row.Link = pendingRequestLink(entry.roomID, entry.messageID)
		rows = append(rows, row)
	}
	return rows, nil
}

// applyPendingRequestAge fills AgeSeconds/Age/Stale on one pending row from its
// createdAt against the read time (stale 阈值为 PendingHandbackStaleAfter).
func applyPendingRequestAge(row *shared.PendingRequest, createdAt string, now time.Time) {
	created, err := time.Parse(time.RFC3339, strings.TrimSpace(createdAt))
	if err != nil {
		return
	}
	secs := int64(now.Sub(created).Seconds())
	if secs < 0 {
		secs = 0
	}
	row.AgeSeconds = secs
	row.Age = pendingHandbackAge(secs)
	row.Stale = secs > shared.PendingHandbackStaleAfter
}

func pendingRequestMatchesIssue(row shared.PendingRequest, issueID string) bool {
	if row.IssueID == issueID {
		return true
	}
	for _, target := range row.Targets {
		if target.IssueID == issueID {
			return true
		}
	}
	for _, id := range row.IssueIDs {
		if id == issueID {
			return true
		}
	}
	return false
}

// pendingRequestLink is the in-app deep link back to the request card.
func pendingRequestLink(roomID, messageID string) string {
	roomID = strings.TrimSpace(roomID)
	messageID = strings.TrimSpace(messageID)
	if roomID == "" || messageID == "" {
		return ""
	}
	return "/rooms/" + roomID + "#msg-" + messageID
}
