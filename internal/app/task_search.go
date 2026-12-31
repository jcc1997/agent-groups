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

const (
	taskSearchDefaultLimit = 50
	taskSearchMaxLimit     = 200
	// taskSearchNoteRunes caps the last-note preview so a long note cannot
	// dominate a list response (task_read returns the full record).
	taskSearchNoteRunes = 200
)

func registerTaskSearchTool() {
	registerTool("task_search", "跨 issue 查询任务（任意角色可读，只读）。一次调用按项目/issue（id 或编号）/负责人/Leader/状态/有无 branch/有无 PR/更新时间/关键字过滤全部 task，按 updatedAt 倒序；limit+offset 分页并返回 total。每条含 task id/number/title/status、issue 编号/标题/状态、项目、owner（id/name）、branch、mrUrl、dependsOnIds、updatedAt、notes 摘要（条数 + 最后一条）；不返回 brief/description 全文（用 task_read）。默认不含已归档 issue 下的任务（includeArchived=true 才含）。",
		`{
		"type":"object",
		"properties":{
			"projectId":{"type":"string","description":"只看该项目下 issue 的任务（项目不存在返回 NOT_FOUND）"},
			"issueId":{"type":"string","description":"只看某个 issue 的任务（issue id；不存在返回 NOT_FOUND）"},
			"issueNumber":{"type":"integer","minimum":1,"description":"只看 issue 编号（如 90）；配合 projectId 精确到一个 issue，省略 projectId 时匹配所有项目的该编号"},
			"ownerAgentId":{"type":"string","description":"只看 owner 是这个 agent 的任务（agent id）"},
			"leaderId":{"type":"string","description":"只看与某 Leader 相关的任务：该 Leader 负责的 issue 下的任务，或 owner 是他名下 Niuma 的任务"},
			"status":{"type":"string","enum":["backlog","in_progress","blocked","done","cancelled"],"description":"只看某个状态"},
			"hasBranch":{"type":"boolean","description":"true=有 branch，false=无 branch"},
			"hasPR":{"type":"boolean","description":"true=有 mrUrl（PR 链接），false=无"},
			"updatedSince":{"type":"string","description":"只返回 updatedAt >= 该时间的任务：RFC3339（如 2026-12-30T00:00:00Z）或 YYYY-MM-DD（按 UTC 当日 00:00）"},
			"query":{"type":"string","description":"关键字（大小写不敏感子串，匹配 title / description / completionCriteria / brief）"},
			"includeArchived":{"type":"boolean","description":"默认 false：不含已归档 issue 下的任务"},
			"limit":{"type":"integer","minimum":1,"maximum":200,"description":"最多返回条数，默认 50"},
			"offset":{"type":"integer","minimum":0,"description":"跳过前 N 条（分页），默认 0"}
		},
		"additionalProperties":false}`, toolTaskSearch)
}

// TaskSearchFilter is the read-only filter for cross-issue task queries.
type TaskSearchFilter struct {
	ProjectID       string
	IssueID         string
	IssueNumber     int
	OwnerAgentID    string
	LeaderID        string
	Status          string
	HasBranch       *bool
	HasPR           *bool
	UpdatedSince    time.Time
	Query           string
	IncludeArchived bool
	Limit           int
	Offset          int
}

type taskSearchResult struct {
	Tasks  []taskSearchItem `json:"tasks"`
	Total  int              `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

type taskSearchItem struct {
	ID           string          `json:"id"`
	Number       int             `json:"number"`
	Title        string          `json:"title"`
	Status       string          `json:"status"`
	IssueID      string          `json:"issueId"`
	IssueNumber  int             `json:"issueNumber"`
	IssueTitle   string          `json:"issueTitle"`
	IssueStatus  string          `json:"issueStatus"`
	ProjectID    string          `json:"projectId"`
	ProjectName  string          `json:"projectName,omitempty"`
	OwnerAgentID string          `json:"ownerAgentId,omitempty"`
	OwnerName    string          `json:"ownerName,omitempty"`
	Branch       string          `json:"branch,omitempty"`
	MRURL        string          `json:"mrUrl,omitempty"`
	DependsOnIDs []string        `json:"dependsOnIds"`
	UpdatedAt    string          `json:"updatedAt"`
	CreatedAt    string          `json:"createdAt,omitempty"`
	Notes        taskSearchNotes `json:"notes"`
}

type taskSearchNotes struct {
	Count int                   `json:"count"`
	Last  *taskSearchNoteLatest `json:"last,omitempty"`
}

type taskSearchNoteLatest struct {
	Text       string `json:"text"`
	AuthorID   string `json:"authorId,omitempty"`
	AuthorName string `json:"authorName,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

func toolTaskSearch(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID       string `json:"projectId"`
		IssueID         string `json:"issueId"`
		IssueNumber     *int   `json:"issueNumber"`
		OwnerAgentID    string `json:"ownerAgentId"`
		LeaderID        string `json:"leaderId"`
		Status          string `json:"status"`
		HasBranch       *bool  `json:"hasBranch"`
		HasPR           *bool  `json:"hasPR"`
		UpdatedSince    string `json:"updatedSince"`
		Query           string `json:"query"`
		IncludeArchived bool   `json:"includeArchived"`
		Limit           *int   `json:"limit"`
		Offset          *int   `json:"offset"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := loadAgent(ctx, a, agentID); err != nil {
		return nil, err
	}
	filter := TaskSearchFilter{
		ProjectID:       strings.TrimSpace(args.ProjectID),
		IssueID:         strings.TrimSpace(args.IssueID),
		OwnerAgentID:    strings.TrimSpace(args.OwnerAgentID),
		LeaderID:        strings.TrimSpace(args.LeaderID),
		Status:          strings.TrimSpace(args.Status),
		HasBranch:       args.HasBranch,
		HasPR:           args.HasPR,
		Query:           strings.TrimSpace(args.Query),
		IncludeArchived: args.IncludeArchived,
	}
	if args.IssueNumber != nil {
		if *args.IssueNumber < 1 {
			return nil, shared.BadArg("issueNumber must be >= 1")
		}
		filter.IssueNumber = *args.IssueNumber
	}
	if args.Limit != nil {
		filter.Limit = *args.Limit
	}
	if args.Offset != nil {
		filter.Offset = *args.Offset
	}
	since, serr := parseTaskSearchUpdatedSince(args.UpdatedSince)
	if serr != nil {
		return nil, serr
	}
	filter.UpdatedSince = since
	return a.TaskSearch(ctx, filter)
}

func parseTaskSearchUpdatedSince(raw string) (time.Time, *shared.Error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Time{}, shared.BadArg("updatedSince must be RFC3339 (e.g. 2026-12-30T00:00:00Z) or YYYY-MM-DD")
}

// TaskSearch is the cross-issue task read model behind task_search. It reads
// every task and joins issue/project/agent data in memory, then filters,
// sorts (updatedAt desc, then issue, number, id) and pages deterministically.
// Read-only: no cursors, notices, audits or writes.
func (a *App) TaskSearch(ctx context.Context, f TaskSearchFilter) (taskSearchResult, error) {
	out := taskSearchResult{Tasks: []taskSearchItem{}, Limit: taskSearchDefaultLimit}
	status := strings.TrimSpace(f.Status)
	if status != "" && !work.ValidTaskStatus(status) {
		return out, shared.BadArg("status filter must be backlog, in_progress, blocked, done, or cancelled")
	}
	limit := f.Limit
	if limit == 0 {
		limit = taskSearchDefaultLimit
	}
	if limit < 1 || limit > taskSearchMaxLimit {
		return out, shared.BadArg("limit must be between 1 and 200")
	}
	if f.Offset < 0 {
		return out, shared.BadArg("offset must be >= 0")
	}
	out.Limit = limit
	out.Offset = f.Offset

	projects, err := a.store.ListProjects(ctx)
	if err != nil {
		return out, internal(err)
	}
	projectByID := make(map[string]shared.Project, len(projects))
	issuesByID := map[string]shared.Issue{}
	for _, p := range projects {
		projectByID[p.ID] = p
		issues, lerr := a.store.ListIssues(ctx, p.ID)
		if lerr != nil {
			return out, internal(lerr)
		}
		for _, issue := range issues {
			issuesByID[issue.ID] = issue
		}
	}
	if f.ProjectID != "" {
		if _, ok := projectByID[f.ProjectID]; !ok {
			return out, mapNotFound("project not found")
		}
	}
	if f.IssueID != "" {
		if _, ok := issuesByID[f.IssueID]; !ok {
			return out, mapNotFound("issue not found")
		}
	}
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		return out, internal(err)
	}
	agentByID := make(map[string]shared.Agent, len(agents))
	for _, ag := range agents {
		agentByID[ag.ID] = ag
	}
	tasks, err := a.store.ListAllTasks(ctx)
	if err != nil {
		return out, internal(err)
	}

	needle := strings.ToLower(strings.TrimSpace(f.Query))
	matched := make([]shared.Task, 0, len(tasks))
	for _, t := range tasks {
		issue, ok := issuesByID[t.IssueID]
		if !ok {
			continue // orphan row; the issue join is the source of project/archived truth
		}
		if !f.IncludeArchived && strings.TrimSpace(issue.ArchivedAt) != "" {
			continue
		}
		if f.ProjectID != "" && issue.ProjectID != f.ProjectID {
			continue
		}
		if f.IssueID != "" && t.IssueID != f.IssueID {
			continue
		}
		if f.IssueNumber > 0 && issue.Number != f.IssueNumber {
			continue
		}
		if f.OwnerAgentID != "" && t.OwnerAgentID != f.OwnerAgentID {
			continue
		}
		if f.LeaderID != "" {
			ownerLeader := agentByID[t.OwnerAgentID].LeaderID
			if issue.OwnerAgentID != f.LeaderID && ownerLeader != f.LeaderID {
				continue
			}
		}
		if status != "" && t.Status != status {
			continue
		}
		if f.HasBranch != nil && (strings.TrimSpace(t.Branch) != "") != *f.HasBranch {
			continue
		}
		if f.HasPR != nil && (strings.TrimSpace(t.MRURL) != "") != *f.HasPR {
			continue
		}
		if !f.UpdatedSince.IsZero() && !taskUpdatedAtOrAfter(t.UpdatedAt, f.UpdatedSince) {
			continue
		}
		if needle != "" && !taskMatchesQuery(t, needle) {
			continue
		}
		matched = append(matched, t)
	}
	out.Total = len(matched)
	sort.SliceStable(matched, func(i, j int) bool {
		ti, tj := matched[i], matched[j]
		if ti.UpdatedAt != tj.UpdatedAt {
			return ti.UpdatedAt > tj.UpdatedAt
		}
		if ti.IssueID != tj.IssueID {
			return ti.IssueID < tj.IssueID
		}
		if ti.Number != tj.Number {
			return ti.Number < tj.Number
		}
		return ti.ID < tj.ID
	})
	if f.Offset >= len(matched) {
		out.Tasks = []taskSearchItem{}
		return out, nil
	}
	page := matched[f.Offset:]
	if len(page) > limit {
		page = page[:limit]
	}
	noteIDs := make([]string, 0, len(page))
	for _, t := range page {
		noteIDs = append(noteIDs, t.ID)
	}
	notes, err := a.store.ListTaskNotesByTask(ctx, noteIDs)
	if err != nil {
		return out, internal(err)
	}
	notesByTask := map[string]taskSearchNotes{}
	for _, n := range notes {
		summary := notesByTask[n.TaskID]
		summary.Count++
		summary.Last = &taskSearchNoteLatest{
			Text:       taskSearchPreview(n.Text, taskSearchNoteRunes),
			AuthorID:   n.AuthorID,
			AuthorName: agentByID[n.AuthorID].Name,
			CreatedAt:  n.CreatedAt,
		}
		notesByTask[n.TaskID] = summary
	}
	items := make([]taskSearchItem, 0, len(page))
	for _, t := range page {
		issue := issuesByID[t.IssueID]
		project := projectByID[issue.ProjectID]
		deps := t.DependsOnIDs
		if deps == nil {
			deps = []string{}
		}
		summary, ok := notesByTask[t.ID]
		if !ok {
			summary = taskSearchNotes{Count: 0}
		}
		items = append(items, taskSearchItem{
			ID:           t.ID,
			Number:       t.Number,
			Title:        t.Title,
			Status:       t.Status,
			IssueID:      issue.ID,
			IssueNumber:  issue.Number,
			IssueTitle:   issue.Title,
			IssueStatus:  work.DisplayIssueStatus(issue.Status),
			ProjectID:    issue.ProjectID,
			ProjectName:  project.Name,
			OwnerAgentID: t.OwnerAgentID,
			OwnerName:    agentByID[t.OwnerAgentID].Name,
			Branch:       t.Branch,
			MRURL:        t.MRURL,
			DependsOnIDs: append([]string{}, deps...),
			UpdatedAt:    t.UpdatedAt,
			CreatedAt:    t.CreatedAt,
			Notes:        summary,
		})
	}
	out.Tasks = items
	return out, nil
}

func taskMatchesQuery(t shared.Task, loweredNeedle string) bool {
	for _, field := range []string{t.Title, t.Description, t.CompletionCriteria, t.Brief} {
		if strings.Contains(strings.ToLower(field), loweredNeedle) {
			return true
		}
	}
	return false
}

func taskUpdatedAtOrAfter(updatedAt string, since time.Time) bool {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(updatedAt)); err == nil {
		return !t.Before(since)
	}
	return updatedAt >= since.UTC().Format(time.RFC3339)
}

// taskSearchPreview cuts a note to max runes and marks that text was dropped.
func taskSearchPreview(s string, max int) string {
	cut := truncateRunes(s, max)
	if cut != s {
		return cut + "…"
	}
	return s
}
