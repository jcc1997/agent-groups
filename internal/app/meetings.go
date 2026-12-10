package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/todos"
	"agent-groups/internal/platform/id"
)

func registerMeetingTools() {
	registerTool("meeting_request", "发起会议：创建 meeting 房间 + 会议待办（leader 专用）。", `{
		"type":"object","properties":{
			"title":{"type":"string","description":"会议主题"},
			"requirementId":{"type":"string","description":"关联需求（可选）"}
		},"additionalProperties":false}`, toolMeetingRequest)
	registerTool("meeting_close", "结束会议（leader；boss 也可通过 HTTP /rooms/{id}/close 关闭）。", `{
		"type":"object","properties":{
			"meetingId":{"type":"string"},
			"roomId":{"type":"string"}
		},"additionalProperties":false}`, toolMeetingClose)
}

func toolMeetingRequest(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Title         string `json:"title"`
		RequirementID string `json:"requirementId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("meeting_request is only allowed for leaders")
	}
	if pending, ok, err := a.store.PendingTodo(ctx, agentID); err != nil {
		return nil, internal(err)
	} else if ok {
		return nil, shared.NewError(shared.CodeTodoExists, "leader already has a pending todo").
			WithHint("resolve the current " + pending.Kind + " todo before requesting a meeting")
	}
	if args.RequirementID != "" {
		if _, found, err := a.store.GetRequirement(ctx, args.RequirementID); err != nil {
			return nil, internal(err)
		} else if !found {
			return nil, shared.NotFound("requirement not found")
		}
	}
	title := strings.TrimSpace(args.Title)
	if title == "" {
		title = "会议：" + agent.Name
	}
	now := nowString()
	meetingID := id.New("mtg")
	roomID := id.New("room")
	room := shared.Room{ID: roomID, Kind: shared.RoomMeeting, Title: title, RequirementID: args.RequirementID, Status: shared.RoomOpen, CreatedAt: now}
	meeting := shared.Meeting{ID: meetingID, RoomID: roomID, LeaderID: agentID, RequirementID: args.RequirementID, Title: title, Status: shared.MeetingOpen, CreatedAt: now}
	todo := shared.Todo{
		ID:       id.New("todo"),
		LeaderID: agentID,
		Kind:     shared.TodoMeeting,
		Title:    truncateTitle(title),
		RefID:    roomID,
		Context: todos.BuildContext(todos.CardContext{
			RoomID: roomID, RoomKind: shared.RoomMeeting, CardID: roomID, Kind: shared.TodoMeeting,
			Summary: title, RequirementID: args.RequirementID,
		}),
		Status:    shared.TodoPending,
		CreatedAt: now,
	}
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		members := []shared.RoomMember{
			{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
			{ID: id.New("mbr"), RoomID: roomID, AgentID: agentID, Role: shared.RoleLeader, DisplayName: agent.Name, JoinedAt: now},
		}
		if err := q.CreateRoom(ctx, room, members); err != nil {
			return err
		}
		if err := q.CreateMeeting(ctx, meeting); err != nil {
			return err
		}
		if err := q.InsertTodo(ctx, todo); err != nil {
			return err
		}
		return q.InsertAudit(ctx, agentID, "meeting.request", meetingID,
			jsonString(map[string]any{"roomId": roomID, "title": title}), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	a.publish("room.updated", map[string]any{"room": room})
	a.publish("todo.created", map[string]any{"todo": todo})
	return map[string]any{"meetingId": meetingID, "roomId": roomID, "todoId": todo.ID}, nil
}

func toolMeetingClose(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		MeetingID string `json:"meetingId"`
		RoomID    string `json:"roomId"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("meeting_close is only allowed for leaders")
	}
	roomID := strings.TrimSpace(args.RoomID)
	if roomID == "" && args.MeetingID != "" {
		meeting, found, err := a.store.GetMeeting(ctx, args.MeetingID)
		if err != nil {
			return nil, internal(err)
		}
		if !found {
			return nil, shared.NotFound("meeting not found")
		}
		roomID = meeting.RoomID
	}
	if roomID == "" {
		return nil, shared.BadArg("meetingId or roomId is required")
	}
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("room not found")
	}
	if room.Kind != shared.RoomMeeting {
		return nil, shared.BadArg("room is not a meeting room")
	}
	if room.Status != shared.RoomClosed {
		if err := a.closeMeetingRoom(ctx, room); err != nil {
			return nil, err
		}
	}
	return map[string]any{"roomId": roomID, "closed": true}, nil
}

// closeMeetingRoom closes a meeting room, its meeting row and its pending todo
// (used by meeting_close, boss POST /rooms/{id}/close and cleanup paths).
func (a *App) closeMeetingRoom(ctx context.Context, room shared.Room) error {
	now := nowString()
	var todo shared.Todo
	var hadTodo bool
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		var err error
		todo, hadTodo, err = q.TodoByRef(ctx, room.ID)
		if err != nil {
			return err
		}
		if err := q.CloseRoom(ctx, room.ID, now); err != nil {
			return err
		}
		if err := q.CloseMeetingByRoom(ctx, room.ID, now); err != nil {
			return err
		}
		if _, err := q.CloseTodoByRef(ctx, room.ID, now); err != nil {
			return err
		}
		return q.InsertAudit(ctx, shared.BossMemberID, "room.close", room.ID, jsonString(map[string]any{"kind": room.Kind}), now)
	})
	if err != nil {
		return internal(err)
	}
	room.Status = shared.RoomClosed
	room.ClosedAt = now
	a.publish("room.closed", map[string]any{"room": room})
	if hadTodo {
		todo.Status = shared.TodoDone
		todo.ResolvedAt = now
		a.publish("todo.updated", map[string]any{"todo": todo})
	}
	return nil
}

// Meetings returns meetings visible to a leader (meetingId/roomId resolution).
func (a *App) MeetingByRoom(ctx context.Context, roomID string) (shared.Meeting, bool, error) {
	m, found, err := a.store.GetMeetingByRoom(ctx, roomID)
	if err != nil {
		return shared.Meeting{}, false, internal(err)
	}
	return m, found, nil
}
