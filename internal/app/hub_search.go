package app

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	fileinfra "agent-groups/internal/infra/files"
)

// hub_search is the read-only search tool across visible chat messages,
// knowledge documents, issues and tasks. Chat search reuses room_read
// visibility (membership / CoS office exception / readVisibleForAgent) by
// scanning visible messages; it never builds a chat FTS index and never
// advances cursors, notices, indexes or audits. Document search reuses the
// project knowledge FTS and the free-document file search. Issue/task search
// scans the same data as issue_list/task_list without role-based widening or
// an extra index: archived issues (and their tasks) stay hidden like the
// default issue_list.

const (
	hubSearchDefaultLimit = 20
	hubSearchMaxLimit     = 100
	hubSearchSnippetRunes = 160
	hubSearchPageSize     = 500
)

func registerHubSearchTool() {
	registerTool("hub_search", "只读搜索 Hub：搜索有权查看的聊天记录（可用 roomId 限定一个房间）、知识文档（可用 projectId 限定项目；不指定时搜索所有项目的知识库、可读的 boss 根和自己的 agent 根）以及 issue 与 task（可用 projectId 限定项目；按关键词匹配 issue 标题/目标/Frame、issue 编号（如 #11 或 11）与 task 标题/描述/验收/Brief；默认不含已归档 issue 及其 task，与 issue_list 默认一致）。不改已读游标、notice、索引或审计。", `{
		"type":"object",
		"properties":{
			"query":{"type":"string","description":"搜索词（大小写不敏感子串；trim 后不能为空；搜索 issue 时纯数字或 #数字 也匹配 issue 编号）"},
			"scope":{"type":"string","enum":["all","messages","docs","issues","tasks"],"description":"搜索范围：all（默认，消息+文档+issue+task）、messages（仅消息）、docs（仅文档）、issues（仅 issue）、tasks（仅 task）"},
			"projectId":{"type":"string","description":"只影响文档、issue 与 task 搜索：只搜索该项目（项目不存在返回 NOT_FOUND）；不影响消息"},
			"roomId":{"type":"string","description":"只影响消息搜索：只搜索该房间（按 room_read 权限校验）"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"messages、docs、issues、tasks 各自最多返回的条数，默认 20"}
		},
		"required":["query"],
		"additionalProperties":false}`, toolHubSearch)
}

type hubSearchMessage struct {
	RoomID       string `json:"roomId"`
	RoomTitle    string `json:"roomTitle"`
	RoomKind     string `json:"roomKind"`
	MessageID    string `json:"messageId"`
	Seq          int64  `json:"seq"`
	ThreadRootID string `json:"threadRootId,omitempty"`
	AuthorID     string `json:"authorId"`
	AuthorName   string `json:"authorName"`
	AuthorRole   string `json:"authorRole"`
	CreatedAt    string `json:"createdAt"`
	Snippet      string `json:"snippet"`
}

type hubSearchDoc struct {
	Source      string `json:"source"`
	ProjectID   string `json:"projectId,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
	Path        string `json:"path"`
	Snippet     string `json:"snippet"`
	Line        int    `json:"line,omitempty"`
}

type hubSearchIssue struct {
	ProjectID    string `json:"projectId"`
	ProjectName  string `json:"projectName"`
	IssueID      string `json:"issueId"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	Priority     string `json:"priority,omitempty"`
	Track        string `json:"track,omitempty"`
	OwnerAgentID string `json:"ownerAgentId,omitempty"`
	Snippet      string `json:"snippet"`
}

type hubSearchTask struct {
	ProjectID    string `json:"projectId"`
	ProjectName  string `json:"projectName"`
	IssueID      string `json:"issueId"`
	IssueNumber  int    `json:"issueNumber"`
	TaskID       string `json:"taskId"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	OwnerAgentID string `json:"ownerAgentId,omitempty"`
	Snippet      string `json:"snippet"`
}

func toolHubSearch(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Query     string `json:"query"`
		Scope     string `json:"scope"`
		ProjectID string `json:"projectId"`
		RoomID    string `json:"roomId"`
		Limit     *int   `json:"limit"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return nil, shared.BadArg("query is required")
	}
	scope := strings.TrimSpace(args.Scope)
	if scope == "" {
		scope = "all"
	}
	switch scope {
	case "all", "messages", "docs", "issues", "tasks":
	default:
		return nil, shared.BadArg("scope must be all|messages|docs|issues|tasks")
	}
	limit := hubSearchDefaultLimit
	if args.Limit != nil {
		if *args.Limit < 1 || *args.Limit > hubSearchMaxLimit {
			return nil, shared.BadArg("limit must be between 1 and 100")
		}
		limit = *args.Limit
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}

	// projectId scopes docs, issues and tasks (one validation, one NOT_FOUND
	// semantic); messages ignore it, and roomId only affects messages.
	projectID := strings.TrimSpace(args.ProjectID)
	var scopedProject *shared.Project
	if projectID != "" && scope != "messages" {
		project, perr := a.requireProject(ctx, projectID)
		if perr != nil {
			return nil, perr
		}
		scopedProject = &project
	}

	messages := []hubSearchMessage{}
	docs := []hubSearchDoc{}
	issues := []hubSearchIssue{}
	tasks := []hubSearchTask{}
	if scope == "all" || scope == "messages" {
		roomsList, rerr := a.hubSearchRooms(ctx, agent, strings.TrimSpace(args.RoomID))
		if rerr != nil {
			return nil, rerr
		}
		messages, err = a.hubSearchMessages(ctx, agent, roomsList, query, limit)
		if err != nil {
			return nil, err
		}
	}
	if scope == "all" || scope == "docs" {
		docs, err = a.hubSearchDocs(ctx, agent, scopedProject, query, limit)
		if err != nil {
			return nil, err
		}
	}
	if scope == "all" || scope == "issues" {
		issues, err = a.hubSearchIssues(ctx, scopedProject, query, limit)
		if err != nil {
			return nil, err
		}
	}
	if scope == "all" || scope == "tasks" {
		tasks, err = a.hubSearchTasks(ctx, scopedProject, query, limit)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"query":    query,
		"scope":    scope,
		"messages": messages,
		"docs":     docs,
		"issues":   issues,
		"tasks":    tasks,
	}, nil
}

// hubSearchRooms resolves the chat rooms a search may scan (room_read rules):
// an explicit roomId is checked for existence and membership (CoS may read
// office rooms); otherwise the caller's member rooms plus, for CoS, every
// office room, deduped by room id.
func (a *App) hubSearchRooms(ctx context.Context, agent shared.Agent, roomID string) ([]shared.Room, *shared.Error) {
	if roomID != "" {
		room, rerr := a.resolveRoom(ctx, agent, roomID)
		if rerr != nil {
			return nil, rerr
		}
		if !(agent.Role == shared.RoleCoS && room.Kind == shared.RoomOffice) {
			if merr := a.requireMember(ctx, room.ID, agent.ID); merr != nil {
				return nil, merr
			}
		}
		return []shared.Room{room}, nil
	}
	list, err := a.store.ListRoomsByAgent(ctx, agent.ID)
	if err != nil {
		return nil, internal(err)
	}
	out := make([]shared.Room, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, room := range list {
		if seen[room.ID] {
			continue
		}
		seen[room.ID] = true
		out = append(out, room)
	}
	if agent.Role == shared.RoleCoS {
		all, lerr := a.store.ListRooms(ctx)
		if lerr != nil {
			return nil, internal(lerr)
		}
		for _, room := range all {
			if room.Kind != shared.RoomOffice || seen[room.ID] {
				continue
			}
			seen[room.ID] = true
			out = append(out, room)
		}
	}
	return out, nil
}

func (a *App) hubSearchMessages(ctx context.Context, agent shared.Agent, roomsList []shared.Room, query string, limit int) ([]hubSearchMessage, error) {
	hits := make([]hubSearchMessage, 0)
	for _, room := range roomsList {
		roomHits, err := a.hubSearchRoomMessages(ctx, agent, room, query, limit)
		if err != nil {
			return nil, internal(err)
		}
		hits = append(hits, roomHits...)
		if len(hits) >= limit {
			sortHubSearchMessages(hits)
			hits = hits[:limit]
		}
	}
	sortHubSearchMessages(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (a *App) hubSearchRoomMessages(ctx context.Context, agent shared.Agent, room shared.Room, query string, limit int) ([]hubSearchMessage, error) {
	out := make([]hubSearchMessage, 0)
	after := int64(0)
	for {
		page, err := a.store.RoomMessagesAfter(ctx, room.ID, after, hubSearchPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, msg := range page {
			visible, verr := a.readVisibleForAgent(ctx, a.store, room, agent, msg)
			if verr != nil {
				return nil, verr
			}
			if !visible {
				continue
			}
			text := hubSearchMessageText(msg)
			idx, qlen, ok := hubSearchFindFold(text, query)
			if !ok {
				continue
			}
			authorName, authorRole := a.messageAuthorNameRole(ctx, msg)
			out = append(out, hubSearchMessage{
				RoomID:       room.ID,
				RoomTitle:    room.Title,
				RoomKind:     room.Kind,
				MessageID:    msg.ID,
				Seq:          msg.Seq,
				ThreadRootID: msg.ThreadRootID,
				AuthorID:     msg.AuthorID,
				AuthorName:   authorName,
				AuthorRole:   authorRole,
				CreatedAt:    msg.CreatedAt,
				Snippet:      hubSearchSnippet(text, idx, qlen),
			})
		}
		after = page[len(page)-1].Seq
		if len(page) < hubSearchPageSize {
			break
		}
	}
	sortHubSearchMessages(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// hubSearchMessageText is the searchable text of a message: plain text parts
// plus request-card text (body/title/background/desiredResult). Image/link
// URLs, viewId/viewUrl, bossAuthored and raw JSON are deliberately excluded.
func hubSearchMessageText(msg shared.Message) string {
	var b strings.Builder
	b.WriteString(msg.Content.PlainText())
	for _, part := range msg.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil {
			continue
		}
		for _, s := range []string{part.Request.Body, part.Request.Title, part.Request.Background, part.Request.DesiredResult} {
			if strings.TrimSpace(s) == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(s)
		}
	}
	return b.String()
}

func sortHubSearchMessages(msgs []hubSearchMessage) {
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].CreatedAt != msgs[j].CreatedAt {
			return msgs[i].CreatedAt > msgs[j].CreatedAt
		}
		if msgs[i].Seq != msgs[j].Seq {
			return msgs[i].Seq > msgs[j].Seq
		}
		return msgs[i].MessageID > msgs[j].MessageID
	})
}

// hubSearchFindFold finds query inside text case-insensitively on rune
// boundaries and returns the rune offset and rune length of the match.
func hubSearchFindFold(text, query string) (int, int, bool) {
	q := []rune(query)
	for i := range q {
		q[i] = unicode.ToLower(q[i])
	}
	if len(q) == 0 {
		return 0, 0, false
	}
	t := []rune(text)
	if len(q) > len(t) {
		return 0, 0, false
	}
	for i := 0; i+len(q) <= len(t); i++ {
		matched := true
		for j := range q {
			if unicode.ToLower(t[i+j]) != q[j] {
				matched = false
				break
			}
		}
		if matched {
			return i, len(q), true
		}
	}
	return 0, 0, false
}

// hubSearchSnippet returns at most ~160 runes around the match without
// splitting a rune; the whole matched query is kept even if longer.
func hubSearchSnippet(text string, matchIdx, matchLen int) string {
	runes := []rune(text)
	if len(runes) <= hubSearchSnippetRunes {
		return string(runes)
	}
	window := hubSearchSnippetRunes
	if matchLen > window {
		window = matchLen
	}
	if len(runes) <= window {
		return string(runes)
	}
	start := matchIdx - (window-matchLen)/2
	if start < 0 {
		start = 0
	}
	if start+window > len(runes) {
		start = len(runes) - window
	}
	return string(runes[start : start+window])
}

func (a *App) hubSearchDocs(ctx context.Context, agent shared.Agent, scopedProject *shared.Project, query string, limit int) ([]hubSearchDoc, error) {
	docs := make([]hubSearchDoc, 0)
	if scopedProject != nil {
		project := *scopedProject
		hits, kerr := a.store.KBSearch(ctx, project.ID, query, limit)
		if kerr != nil {
			return nil, internal(kerr)
		}
		for _, hit := range hits {
			docs = append(docs, hubSearchDoc{
				Source: "project", ProjectID: project.ID, ProjectName: project.Name,
				Path: hit.Path, Snippet: hit.Snippet,
			})
		}
		if len(docs) > limit {
			docs = docs[:limit]
		}
		return docs, nil
	}

	projects, err := a.store.ListProjects(ctx)
	if err != nil {
		return nil, internal(err)
	}
	for _, project := range projects {
		hits, kerr := a.store.KBSearch(ctx, project.ID, query, limit)
		if kerr != nil {
			return nil, internal(kerr)
		}
		for _, hit := range hits {
			docs = append(docs, hubSearchDoc{
				Source: "project", ProjectID: project.ID, ProjectName: project.Name,
				Path: hit.Path, Snippet: hit.Snippet,
			})
		}
	}
	// Boss root is readable by Leader and CoS only; Niuma skips it silently.
	if agent.Role == shared.RoleLeader || agent.Role == shared.RoleCoS {
		hits, serr := a.hubSearchFreeDocs(ctx, fileinfra.DocRoot{Kind: "boss"}, query, limit)
		if serr != nil {
			return nil, serr
		}
		for _, hit := range hits {
			docs = append(docs, hubSearchDoc{Source: "boss", Path: hit.Path, Snippet: hit.Snippet, Line: hit.Line})
		}
	}
	// Only the caller's own agent root, never another agent's.
	hits, serr := a.hubSearchFreeDocs(ctx, fileinfra.DocRoot{Kind: "agent", AgentID: agent.ID}, query, limit)
	if serr != nil {
		return nil, serr
	}
	for _, hit := range hits {
		docs = append(docs, hubSearchDoc{Source: "agent", Path: hit.Path, Snippet: hit.Snippet, Line: hit.Line})
	}
	if len(docs) > limit {
		docs = docs[:limit]
	}
	return docs, nil
}

// hubSearchIssues searches issues visible to issue_list (any role, all
// projects) with the same default archive rule: archived issues are excluded.
// Text matches are case-insensitive over title/goal/frame; a query that is all
// digits (optionally prefixed with '#') also matches the project issue number.
func (a *App) hubSearchIssues(ctx context.Context, scopedProject *shared.Project, query string, limit int) ([]hubSearchIssue, error) {
	projects := make([]shared.Project, 0, 1)
	if scopedProject != nil {
		projects = append(projects, *scopedProject)
	} else {
		all, err := a.store.ListProjects(ctx)
		if err != nil {
			return nil, internal(err)
		}
		projects = all
	}
	out := make([]hubSearchIssue, 0)
	for _, project := range projects {
		issuesList, err := a.store.ListIssues(ctx, project.ID)
		if err != nil {
			return nil, internal(err)
		}
		for _, issue := range issuesList {
			if issue.ArchivedAt != "" {
				continue
			}
			text := hubSearchIssueText(issue)
			idx, qlen, ok := hubSearchFindFold(text, query)
			snippet := ""
			if ok {
				snippet = hubSearchSnippet(text, idx, qlen)
			} else if hubSearchIssueNumberMatch(query, issue.Number) {
				snippet = hubSearchSnippet(issue.Title, 0, 0)
			} else {
				continue
			}
			out = append(out, hubSearchIssue{
				ProjectID:    issue.ProjectID,
				ProjectName:  project.Name,
				IssueID:      issue.ID,
				Number:       issue.Number,
				Title:        issue.Title,
				Status:       work.DisplayIssueStatus(issue.Status),
				Priority:     issue.Priority,
				Track:        issue.Track,
				OwnerAgentID: issue.OwnerAgentID,
				Snippet:      snippet,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ProjectID != out[j].ProjectID {
			return out[i].ProjectID < out[j].ProjectID
		}
		if out[i].Number != out[j].Number {
			return out[i].Number < out[j].Number
		}
		return out[i].IssueID < out[j].IssueID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func hubSearchIssueText(issue shared.Issue) string {
	return joinHubSearchText(issue.Title, issue.Goal, issue.Frame)
}

func hubSearchIssueNumberMatch(query string, number int) bool {
	if number <= 0 {
		return false
	}
	q := strings.TrimSpace(query)
	q = strings.TrimPrefix(q, "#")
	q = strings.TrimSpace(q)
	if q == "" {
		return false
	}
	for _, r := range q {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(q)
	return err == nil && n == number
}

// hubSearchTasks searches tasks visible to task_list (any role) across
// non-archived issues; tasks under archived issues are hidden with their
// issue, matching the default issue_list. Matches title, description,
// completionCriteria and brief case-insensitively.
func (a *App) hubSearchTasks(ctx context.Context, scopedProject *shared.Project, query string, limit int) ([]hubSearchTask, error) {
	projects := make([]shared.Project, 0, 1)
	if scopedProject != nil {
		projects = append(projects, *scopedProject)
	} else {
		all, err := a.store.ListProjects(ctx)
		if err != nil {
			return nil, internal(err)
		}
		projects = all
	}
	out := make([]hubSearchTask, 0)
	for _, project := range projects {
		issuesList, err := a.store.ListIssues(ctx, project.ID)
		if err != nil {
			return nil, internal(err)
		}
		for _, issue := range issuesList {
			if issue.ArchivedAt != "" {
				continue
			}
			tasksList, lerr := a.store.ListTasks(ctx, issue.ID)
			if lerr != nil {
				return nil, internal(lerr)
			}
			for _, task := range tasksList {
				text := hubSearchTaskText(task)
				idx, qlen, ok := hubSearchFindFold(text, query)
				if !ok {
					continue
				}
				out = append(out, hubSearchTask{
					ProjectID:    project.ID,
					ProjectName:  project.Name,
					IssueID:      issue.ID,
					IssueNumber:  issue.Number,
					TaskID:       task.ID,
					Number:       task.Number,
					Title:        task.Title,
					Status:       task.Status,
					OwnerAgentID: task.OwnerAgentID,
					Snippet:      hubSearchSnippet(text, idx, qlen),
				})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ProjectID != out[j].ProjectID {
			return out[i].ProjectID < out[j].ProjectID
		}
		if out[i].IssueNumber != out[j].IssueNumber {
			return out[i].IssueNumber < out[j].IssueNumber
		}
		if out[i].Number != out[j].Number {
			return out[i].Number < out[j].Number
		}
		return out[i].TaskID < out[j].TaskID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func hubSearchTaskText(task shared.Task) string {
	return joinHubSearchText(task.Title, task.Description, task.CompletionCriteria, task.Brief)
}

func joinHubSearchText(parts ...string) string {
	var b strings.Builder
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(part)
	}
	return b.String()
}

func (a *App) hubSearchFreeDocs(ctx context.Context, root fileinfra.DocRoot, query string, limit int) ([]fileinfra.DocHit, error) {
	hits, err := a.docsStore().Search(ctx, root, query, limit)
	if err != nil {
		if errors.Is(err, fileinfra.ErrPathInvalid) {
			return nil, knowledgePathError(err, "")
		}
		return nil, internal(err)
	}
	return hits, nil
}
