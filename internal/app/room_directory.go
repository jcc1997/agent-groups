package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// roomListDefaultLimit / roomListMaxLimit bound the room_list page size.
const (
	roomListDefaultLimit = 20
	roomListMaxLimit     = 100
	roomListSnippetRunes = 200
)

// registerRoomListTool registers room_list: the read-only room directory for
// CoS/Leader. room_read needs a roomId; room_list is how an agent finds one
// (plus the caller's unread count and the latest message snippet).
func registerRoomListTool() {
	registerTool("room_list", "列出你能读的房间目录（仅 CoS 与 Leader；只读）：id、kind（\"boss\"/\"leader\"/\"office\"）、title、status、关联 issue/project、成员数、最新活动时间、你自己的未读数与最新一条消息摘要（文本截断 200 字）。CoS 可见成员房间 + 所有 office 房间；Leader 仅自己所在的房间（同 room_read 的可见范围）。可按 kind/projectId/query 过滤；默认只列未关闭房间（includeClosed 可含已关闭）；按最新活动倒序；limit 默认 20、最大 100。", `{
		"type":"object",
		"properties":{
			"kind":{"type":"string","enum":["boss","leader","office"],"description":"可选：按房间类型过滤"},
			"projectId":{"type":"string","description":"可选：只看关联到该项目 issue 的房间（房间带 issueId 时）"},
			"query":{"type":"string","description":"可选：按 room id 或 title 子串（大小写不敏感）过滤"},
			"includeClosed":{"type":"boolean","description":"可选：包含已关闭（closed）房间，默认 false"},
			"limit":{"type":"integer","minimum":1,"maximum":100,"description":"可选：最多返回条数（默认 20，最大 100）"}
		},
		"additionalProperties":false}`, toolRoomList)
}

func toolRoomList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Kind          string `json:"kind"`
		ProjectID     string `json:"projectId"`
		Query         string `json:"query"`
		IncludeClosed bool   `json:"includeClosed"`
		Limit         int    `json:"limit"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	switch agent.Role {
	case shared.RoleCoS, shared.RoleLeader:
	default:
		return nil, shared.Forbidden("room_list is only allowed for the cos or leaders").
			WithHint("niuma: room_read without roomId reads your current room; room_members lists its members")
	}
	kind := strings.TrimSpace(args.Kind)
	switch kind {
	case "", shared.RoomBoss, shared.RoomLeader, shared.RoomOffice:
	default:
		return nil, shared.BadArg("kind must be boss|leader|office")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = roomListDefaultLimit
	}
	if limit > roomListMaxLimit {
		limit = roomListMaxLimit
	}
	// Same visibility rule as room_read/hub_search: the caller's member rooms,
	// plus every office room for the CoS (PRD 4.4/4.8).
	visible, verr := a.hubSearchRooms(ctx, agent, "")
	if verr != nil {
		return nil, verr
	}
	projectFilter := strings.TrimSpace(args.ProjectID)
	query := strings.ToLower(strings.TrimSpace(args.Query))
	entries := make([]shared.RoomDirectoryEntry, 0, len(visible))
	for _, room := range visible {
		if kind != "" && room.Kind != kind {
			continue
		}
		if !args.IncludeClosed && room.Status == shared.RoomClosed {
			continue
		}
		entry, eerr := a.roomDirectoryEntry(ctx, agent, room)
		if eerr != nil {
			return nil, eerr
		}
		if projectFilter != "" && entry.ProjectID != projectFilter {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(entry.ID), query) &&
			!strings.Contains(strings.ToLower(entry.Title), query) {
			continue
		}
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].LastActivityAt != entries[j].LastActivityAt {
			return entries[i].LastActivityAt > entries[j].LastActivityAt
		}
		if entries[i].LatestSeq != entries[j].LatestSeq {
			return entries[i].LatestSeq > entries[j].LatestSeq
		}
		return entries[i].ID < entries[j].ID
	})
	total := len(entries)
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return map[string]any{"rooms": entries, "total": total, "limit": limit}, nil
}

// roomDirectoryEntry builds one room_list row. Read-only: it never writes
// cursors, audits or messages; only plain-text snippets are included (no
// tokens, configs or card payloads).
func (a *App) roomDirectoryEntry(ctx context.Context, agent shared.Agent, room shared.Room) (shared.RoomDirectoryEntry, *shared.Error) {
	entry := shared.RoomDirectoryEntry{
		ID:      room.ID,
		Kind:    room.Kind,
		Title:   room.Title,
		Status:  room.Status,
		IssueID: room.IssueID,
	}
	members, err := a.store.RoomMembers(ctx, room.ID)
	if err != nil {
		return entry, internal(err)
	}
	entry.MemberCount = len(members)
	seq, err := a.store.LatestSeq(ctx, room.ID, "")
	if err != nil {
		return entry, internal(err)
	}
	entry.LatestSeq = seq
	if cursor, cerr := a.store.CursorGet(ctx, agent.ID, rooms.RoomScope(room.ID)); cerr == nil {
		if unread, uerr := a.store.CountMessagesAfter(ctx, room.ID, cursor); uerr == nil {
			entry.UnreadCount = unread
		}
	}
	if msg, found, lerr := a.store.LatestMessage(ctx, room.ID); lerr != nil {
		return entry, internal(lerr)
	} else if found {
		name, role := a.messageAuthorNameRole(ctx, msg)
		entry.LastActivityAt = msg.CreatedAt
		entry.LatestMessage = &shared.RoomLatestMessage{
			ID:           msg.ID,
			Seq:          msg.Seq,
			CreatedAt:    msg.CreatedAt,
			AuthorID:     msg.AuthorID,
			AuthorName:   name,
			AuthorRole:   role,
			BossAuthored: msg.BossAuthored,
			Kind:         msg.Kind,
			Text:         truncateRunes(strings.TrimSpace(msg.Content.PlainText()), roomListSnippetRunes),
			ThreadRootID: msg.ThreadRootID,
		}
	}
	if strings.TrimSpace(room.IssueID) != "" {
		issue, found, ierr := a.store.GetIssue(ctx, room.IssueID)
		if ierr != nil {
			return entry, internal(ierr)
		}
		if found {
			entry.ProjectID = issue.ProjectID
			entry.IssueNumber = issue.Number
			entry.IssueTitle = issue.Title
		}
	}
	return entry, nil
}
