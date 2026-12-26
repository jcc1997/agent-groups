package app

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"

	"agent-groups/internal/domain/shared"
	fileinfra "agent-groups/internal/infra/files"
)

// hub_search is the read-only cross-room chat + knowledge document search tool.
// Chat search reuses room_read visibility (membership / CoS office exception /
// readVisibleForAgent) by scanning visible messages; it never builds a chat
// FTS index and never advances cursors, notices, indexes or audits. Document
// search reuses the project knowledge FTS and the free-document file search.

const (
	hubSearchDefaultLimit = 20
	hubSearchMaxLimit     = 100
	hubSearchSnippetRunes = 160
	hubSearchPageSize     = 500
)

func registerHubSearchTool() {
	registerTool("hub_search", "只读搜索 Hub：搜索有权查看的聊天记录（有权限的所有房间；可用 roomId 限定一个房间）与知识文档（可用 projectId 限定项目；不指定时搜索所有项目的知识库、可读的 boss 根和自己的 agent 根）。不改已读游标、notice、索引或审计。", `{
		"type":"object",
		"properties":{
			"query":{"type":"string","description":"搜索词（大小写不敏感子串；trim 后不能为空）"},
			"scope":{"type":"string","enum":["all","messages","docs"],"description":"搜索范围：all（默认，消息+文档）、messages（仅消息）、docs（仅文档）"},
			"projectId":{"type":"string","description":"只影响文档搜索：只搜索该项目知识库"},
			"roomId":{"type":"string","description":"只影响消息搜索：只搜索该房间（按 room_read 权限校验）"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"messages 与 docs 各自最多返回的条数，默认 20"}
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
	case "all", "messages", "docs":
	default:
		return nil, shared.BadArg("scope must be all|messages|docs")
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

	messages := []hubSearchMessage{}
	docs := []hubSearchDoc{}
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
		docs, err = a.hubSearchDocs(ctx, agent, strings.TrimSpace(args.ProjectID), query, limit)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"query":    query,
		"scope":    scope,
		"messages": messages,
		"docs":     docs,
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

func (a *App) hubSearchDocs(ctx context.Context, agent shared.Agent, projectID, query string, limit int) ([]hubSearchDoc, error) {
	docs := make([]hubSearchDoc, 0)
	if projectID != "" {
		project, err := a.requireProject(ctx, projectID)
		if err != nil {
			return nil, err
		}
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
