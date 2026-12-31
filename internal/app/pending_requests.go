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
	registerTool("pending_requests", "统一查询「当前待审批」的未裁决且可执行请求（仅 CoS，只读）：覆盖 handback / final_rollup / proposal 三类，非可执行卡不返回（handback 目标 task 已 done/cancelled 或 issue 已取消/归档；final_rollup 目标 issue 已 accepted/cancelled/归档；已裁决/已撤回/已 superseded 的不返回）。字段含 kind、requestMessageId、roomId、title/body 摘要、发起人（authorId/authorName）、目标（targets + issueId/issueNumber/issueTitle/taskId/taskNumber/taskTitle）、projectId/projectIds/multiProject、createdAt、ageSeconds/age、stale（>24h）、status=pending、url/link（/rooms/<roomId>#msg-<messageId>）。与 Dashboard「当前待审批」同源（GET /api/v1/pending-requests）。按 createdAt 升序（最旧在前）；可按 kind / issueId / projectId / authorId / staleOnly 过滤；返回 total + limit + items。", `{
		"type":"object",
		"properties":{
			"kind":{"type":"string","enum":["handback","final_rollup","proposal"],"description":"可选：只查某一类请求"},
			"issueId":{"type":"string","description":"可选：只看目标涉及该 issue 的请求"},
			"projectId":{"type":"string","description":"可选：只看目标 issue/task 属于该项目的请求（final_rollup 任一所选项目 issue 命中即匹配）"},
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
		ProjectID string `json:"projectId"`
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
		ProjectID: args.ProjectID,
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
	projectFilter := strings.TrimSpace(filter.ProjectID)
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
		if projectFilter != "" && !pendingRequestMatchesProject(row, projectFilter) {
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
		// Non-executable cards are not part of the unified "当前待审批" read
		// model: a Handback can only be approved while its task is
		// in_progress/blocked and its issue is open. Legacy rows left on a
		// done/cancelled task (or a cancelled/archived issue, or a missing
		// target) are skipped here; the startup reconcile supersedes them.
		if entry.taskStatus != shared.TaskInProgress && entry.taskStatus != shared.TaskBlocked {
			continue
		}
		issue, found, err := issueOf(entry.issueID)
		if err != nil {
			return nil, err
		}
		if !found || issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
			continue
		}
		row := shared.PendingRequest{
			Kind:             shared.RequestKindHandback,
			RequestMessageID: entry.messageID,
			RoomID:           entry.roomID,
			Title:            entry.taskTitle,
			Body:             truncateRunes(strings.TrimSpace(entry.body), pendingRequestSnippetRunes),
			AuthorID:         entry.authorID,
			AuthorName:       entry.authorName,
			ProjectID:        issue.ProjectID,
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
		if issue.ProjectID != "" {
			row.ProjectIDs = []string{issue.ProjectID}
		}
		if row.Title == "" {
			row.Title = truncateRunes(strings.TrimSpace(entry.body), pendingRequestSnippetRunes)
		}
		applyPendingRequestAge(&row, entry.createdAt, now)
		row.Link = pendingRequestLink(entry.roomID, entry.messageID)
		rows = append(rows, row)
	}
	for _, entry := range mergeFinalRollupParts(snap.entries) {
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
			if entry.projectID != "" {
				row.ProjectID = entry.projectID
				row.ProjectIDs = []string{entry.projectID}
			}
		case shared.RequestKindFinalRollup:
			row.IssueIDs = append([]string(nil), entry.issueIDs...)
			row.Targets = make([]shared.PendingRequestTarget, 0, len(entry.issueIDs))
			executable := len(entry.issueIDs) > 0
			projectSet := map[string]bool{}
			projectIDs := make([]string, 0, len(entry.issueIDs))
			for _, issueID := range entry.issueIDs {
				target := shared.PendingRequestTarget{IssueID: issueID}
				issue, found, err := issueOf(issueID)
				if err != nil {
					return nil, err
				}
				if !found ||
					issue.Status == shared.IssueAccepted || issue.Status == shared.IssueClosed ||
					issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
					// A final_rollup can no longer be approved once any target
					// issue is closed/cancelled/archived (legacy rows).
					executable = false
					continue
				}
				target.IssueNumber = issue.Number
				target.IssueTitle = issue.Title
				if row.ProjectID == "" {
					row.ProjectID = issue.ProjectID
				}
				if issue.ProjectID != "" && !projectSet[issue.ProjectID] {
					projectSet[issue.ProjectID] = true
					projectIDs = append(projectIDs, issue.ProjectID)
				}
				if row.IssueID == "" {
					row.IssueID, row.IssueNumber, row.IssueTitle = issue.ID, issue.Number, issue.Title
				}
				row.Targets = append(row.Targets, target)
			}
			if !executable {
				continue
			}
			row.ProjectIDs = projectIDs
			row.MultiProject = len(projectIDs) > 1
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

// mergeFinalRollupParts folds the final_rollup parts of one request message
// into a single entry so the unified read model shows the message once. A
// message with several final_rollup parts (one per project) is validated as a
// whole before it reaches the snapshot, so every part is approvable here. The
// first part keeps its position; later parts add their issues. Other kinds
// (proposal parts) are kept one entry per part.
func mergeFinalRollupParts(entries []pendingRequestEntry) []pendingRequestEntry {
	out := make([]pendingRequestEntry, 0, len(entries))
	at := map[string]int{}
	for _, entry := range entries {
		if entry.kind == shared.RequestKindFinalRollup {
			if i, ok := at[entry.messageID]; ok {
				out[i].issueIDs = append(append([]string(nil), out[i].issueIDs...), entry.issueIDs...)
				continue
			}
			at[entry.messageID] = len(out)
		}
		out = append(out, entry)
	}
	return out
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

// pendingRequestMatchesProject matches the projectId filter against any target
// issue's project (a final_rollup whose issueIds include an issue of that
// project matches even when it spans several projects).
func pendingRequestMatchesProject(row shared.PendingRequest, projectID string) bool {
	if row.ProjectID == projectID {
		return true
	}
	for _, id := range row.ProjectIDs {
		if id == projectID {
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

// ReconcileStalePendingRequests supersedes undecided requests that can no
// longer be decided ("非可执行卡"): Handbacks whose target task is not
// in_progress/blocked (done/cancelled/missing) or whose issue is
// cancelled/archived, and Final Rollups whose target issue is already
// accepted/closed/cancelled/archived. Proposals are left alone (their approval
// creates an issue; undecided = still executable). It is idempotent: decided,
// withdrawn or already-superseded rows are untouched (ON CONFLICT DO NOTHING).
// Returns the request message ids whose derived state changed.
func (r *Requests) ReconcileStalePendingRequests(ctx context.Context, q ports.Queries, now string) ([]string, error) {
	if now == "" {
		now = nowString()
	}
	msgs, err := q.UndecidedRequestMessages(ctx)
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, msg := range msgs {
		stale := false
		for _, part := range msg.Content {
			if part.Type != shared.ContentTypeRequest || part.Request == nil {
				continue
			}
			req := *part.Request
			switch req.Kind {
			case shared.RequestKindHandback:
				taskID := strings.TrimSpace(req.TaskID)
				task, found, terr := q.GetTask(ctx, taskID)
				if terr != nil {
					return nil, terr
				}
				if !found || (task.Status != shared.TaskInProgress && task.Status != shared.TaskBlocked) {
					stale = true
					break
				}
				issue, ifound, ierr := q.GetIssue(ctx, task.IssueID)
				if ierr != nil {
					return nil, ierr
				}
				if !ifound || issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
					stale = true
					break
				}
			case shared.RequestKindFinalRollup:
				for _, issueID := range req.IssueIDs {
					issue, ifound, ierr := q.GetIssue(ctx, strings.TrimSpace(issueID))
					if ierr != nil {
						return nil, ierr
					}
					if !ifound || issue.Status == shared.IssueAccepted || issue.Status == shared.IssueClosed ||
						issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
						stale = true
					}
				}
			}
			if stale {
				break
			}
		}
		if !stale {
			continue
		}
		did, serr := q.SupersedeRequestDecision(ctx, msg.ID, now)
		if serr != nil {
			return nil, serr
		}
		if did {
			changed = append(changed, msg.ID)
		}
	}
	return changed, nil
}

// reconcileStalePendingRequestsOnStartup runs the one-time cleanup on the hub
// startup path: legacy pending Handbacks on done tasks / closed issues (and old
// Final Rollups on closed issues) mark superseded so they stop being pending.
// Failures never block startup — the unified read model also filters them.
func (a *App) reconcileStalePendingRequestsOnStartup(ctx context.Context) {
	changed, err := a.requests.ReconcileStalePendingRequests(ctx, a.store, nowString())
	if err != nil {
		a.log.Warn("pending request reconcile failed", "error", err)
		return
	}
	if len(changed) == 0 {
		return
	}
	a.log.Info("stale pending requests superseded", "count", len(changed))
	a.audit(ctx, a.store, "system", "request.pending.reconcile", "requests",
		map[string]any{"count": len(changed), "messageIds": changed})
	a.requests.publishMessageUpdates(ctx, changed...)
}
