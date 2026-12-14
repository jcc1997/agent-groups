package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/knowledge"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// ListRooms implements GET /api/v1/rooms (optionally filtered by agentId).
func (a *App) ListRooms(ctx context.Context, agentID string) ([]shared.RoomSummary, error) {
	var (
		list []shared.Room
		err  error
	)
	if agentID != "" {
		list, err = a.store.ListRoomsByAgent(ctx, agentID)
	} else {
		list, err = a.store.ListRooms(ctx)
	}
	if err != nil {
		return nil, internal(err)
	}
	out := make([]shared.RoomSummary, 0, len(list))
	for _, room := range list {
		seq, err := a.store.LatestSeq(ctx, room.ID, "")
		if err != nil {
			return nil, internal(err)
		}
		out = append(out, shared.RoomSummary{Room: room, LatestSeq: seq})
	}
	return out, nil
}

// GetRoom implements GET /api/v1/rooms/{id}.
func (a *App) GetRoom(ctx context.Context, roomID string) (shared.RoomDetail, error) {
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.RoomDetail{}, internal(err)
	}
	if !found {
		return shared.RoomDetail{}, mapNotFound("room not found")
	}
	members, err := a.store.RoomMembers(ctx, roomID)
	if err != nil {
		return shared.RoomDetail{}, internal(err)
	}
	seq, err := a.store.LatestSeq(ctx, roomID, "")
	if err != nil {
		return shared.RoomDetail{}, internal(err)
	}
	detail := shared.RoomDetail{
		RoomSummary: shared.RoomSummary{Room: room, LatestSeq: seq},
		Members:     members,
	}
	if room.Kind == shared.RoomMeeting {
		if meeting, ok, err := a.store.GetMeetingByRoom(ctx, roomID); err != nil {
			return shared.RoomDetail{}, internal(err)
		} else if ok {
			detail.Meeting = &meeting
		}
	}
	return detail, nil
}

// ListMessages implements GET /api/v1/rooms/{id}/messages.
func (a *App) ListMessages(ctx context.Context, roomID, threadRootID string, afterSeq int64) (shared.MessagePage, error) {
	limit, lerr := rooms.PageBounds(0)
	if lerr != nil {
		return shared.MessagePage{}, lerr
	}
	return a.ListMessagesPage(ctx, roomID, threadRootID, afterSeq, limit)
}

// ListMessagesPage is ListMessages with an explicit limit.
func (a *App) ListMessagesPage(ctx context.Context, roomID, threadRootID string, afterSeq int64, limit int) (shared.MessagePage, error) {
	if _, found, err := a.store.GetRoom(ctx, roomID); err != nil {
		return shared.MessagePage{}, internal(err)
	} else if !found {
		return shared.MessagePage{}, mapNotFound("room not found")
	}
	limit, lerr := rooms.PageBounds(limit)
	if lerr != nil {
		return shared.MessagePage{}, lerr
	}
	msgs, err := a.store.MessagesAfter(ctx, roomID, threadRootID, afterSeq, limit)
	if err != nil {
		return shared.MessagePage{}, internal(err)
	}
	latest, err := a.store.LatestSeq(ctx, roomID, "")
	if err != nil {
		return shared.MessagePage{}, internal(err)
	}
	if threadRootID == "" && latest > 0 {
		// Boss reading a room marks it read; leader-list unread badges derive
		// from this cursor.
		_ = a.store.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), latest, nowString())
	}
	return shared.MessagePage{Messages: msgs, LatestSeq: latest}, nil
}

// CloseRoom implements POST /api/v1/rooms/{id}/close (boss action).
func (a *App) CloseRoom(ctx context.Context, roomID string) (shared.Room, error) {
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Room{}, internal(err)
	}
	if !found {
		return shared.Room{}, mapNotFound("room not found")
	}
	if room.Kind == shared.RoomDirect {
		return shared.Room{}, shared.BadArg("direct rooms cannot be closed")
	}
	if room.Status == shared.RoomClosed {
		return room, nil
	}
	if room.Kind == shared.RoomMeeting {
		if err := a.closeMeetingRoom(ctx, room); err != nil {
			return shared.Room{}, err
		}
		closed, _, err := a.store.GetRoom(ctx, roomID)
		if err != nil {
			return shared.Room{}, internal(err)
		}
		return closed, nil
	}
	if room.Kind == shared.RoomAcceptance {
		// Lead ruling Q11: boss manual close of an acceptance room = reject with
		// note "closed by boss" (keeps acceptance/todo/requirement consistent).
		if acceptance, found, err := a.store.GetAcceptanceByRoom(ctx, roomID); err != nil {
			return shared.Room{}, internal(err)
		} else if found && acceptance.Status == shared.AcceptanceSubmitted {
			decisionData, _ := json.Marshal(shared.DecisionData{
				RefMessageID: acceptance.ID, Decision: shared.DecisionRejected, Note: "closed by boss",
			})
			if _, derr := a.decide(ctx, roomID, shared.BossMessageInput{Kind: shared.MessageDecision, Data: decisionData}); derr != nil {
				return shared.Room{}, derr
			}
			closed, _, err := a.store.GetRoom(ctx, roomID)
			if err != nil {
				return shared.Room{}, internal(err)
			}
			return closed, nil
		}
	}
	now := nowString()
	if err := a.store.CloseRoom(ctx, roomID, now); err != nil {
		return shared.Room{}, internal(err)
	}
	room.Status = shared.RoomClosed
	room.ClosedAt = now
	a.publish("room.closed", map[string]any{"room": room})
	return room, nil
}

// ListTodos implements GET /api/v1/todos.
func (a *App) ListTodos(ctx context.Context, status, leaderID string) ([]shared.Todo, error) {
	list, err := a.store.ListTodos(ctx, status, leaderID)
	if err != nil {
		return nil, internal(err)
	}
	return list, nil
}

// BossSendMessage implements POST /api/v1/rooms/{id}/messages for boss.
func (a *App) BossSendMessage(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	kind, verr := rooms.ValidateBossMessage(in)
	if verr != nil {
		return shared.Message{}, verr
	}
	if kind == shared.MessageDecision {
		return a.decide(ctx, roomID, in)
	}
	return a.bossText(ctx, roomID, in)
}

func (a *App) bossText(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, mapNotFound("room not found")
	}
	if room.Status == shared.RoomClosed {
		return shared.Message{}, shared.NewError(shared.CodeRoomClosed, "room is closed")
	}
	bossMember, err := a.store.IsBossMember(ctx, roomID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !bossMember {
		return shared.Message{}, shared.Forbidden("boss is not a member of this room")
	}

	clientMsgID := strings.TrimSpace(in.ClientRequestID)
	if clientMsgID != "" {
		if existing, err := a.messagesByClientIDs(ctx, []string{scopedClientID(shared.BossMemberID, clientMsgID, 0)}); err != nil {
			return shared.Message{}, err
		} else if len(existing) == 1 {
			existing[0].ClientMsgID = clientMsgID
			return existing[0], nil
		}
	}

	var msg shared.Message
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if in.ThreadRootID != "" {
			root, ok, err := q.GetMessage(ctx, in.ThreadRootID)
			if err != nil {
				return err
			}
			if !ok || root.RoomID != roomID || root.ThreadRootID != "" {
				return shared.BadArg("threadRootId must reference a room-level message in this room")
			}
		}
		seq, err := q.LatestSeq(ctx, roomID, in.ThreadRootID)
		if err != nil {
			return err
		}
		now := nowString()
		msg = shared.Message{
			ID:           id.New("msg"),
			RoomID:       roomID,
			ThreadRootID: in.ThreadRootID,
			Seq:          seq + 1,
			AuthorID:     shared.BossMemberID,
			AuthorKind:   shared.AuthorBoss,
			Text:         in.Text,
			Kind:         shared.MessageText,
			Data:         rooms.NormalizeData(in.Data),
			Mentions:     json.RawMessage("[]"),
			ClientMsgID:  scopedClientID(shared.BossMemberID, clientMsgID, 0),
			CreatedAt:    now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		if in.ThreadRootID == "" {
			if err := q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
				return err
			}
		}
		return q.InsertAudit(ctx, shared.BossMemberID, "message.send", msg.ID,
			jsonString(map[string]any{"roomId": roomID, "kind": msg.Kind}), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Message{}, e
		}
		if isUniqueViolation(err) {
			if existing, derr := a.messagesByClientIDs(ctx, []string{scopedClientID(shared.BossMemberID, clientMsgID, 0)}); derr == nil && len(existing) == 1 {
				existing[0].ClientMsgID = clientMsgID
				return existing[0], nil
			}
			return shared.Message{}, shared.Conflict("duplicate clientRequestId")
		}
		return shared.Message{}, internal(err)
	}

	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	a.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	a.deliverToRoomAgents(ctx, roomID, "" /* exclude none */, msg)
	return msg, nil
}

// decide applies boss's decision on an approval/acceptance card (D3 §2.5, M2/M3).
func (a *App) decide(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	dd, derr := rooms.ParseDecision(in.Data)
	if derr != nil {
		return shared.Message{}, derr
	}
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, mapNotFound("room not found")
	}
	if room.Status == shared.RoomClosed {
		return shared.Message{}, shared.NewError(shared.CodeRoomClosed, "room is closed")
	}
	bossMember, err := a.store.IsBossMember(ctx, roomID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !bossMember {
		return shared.Message{}, shared.Forbidden("boss is not a member of this room")
	}

	clientMsgID := strings.TrimSpace(in.ClientRequestID)
	if clientMsgID != "" {
		if existing, err := a.messagesByClientIDs(ctx, []string{scopedClientID(shared.BossMemberID, clientMsgID, 0)}); err != nil {
			return shared.Message{}, err
		} else if len(existing) == 1 {
			existing[0].ClientMsgID = clientMsgID
			return existing[0], nil
		}
	}

	now := nowString()
	var (
		msg          shared.Message
		card         shared.Message
		todo         shared.Todo
		acceptance   shared.Acceptance
		requirement  shared.Requirement
		project      shared.Project
		isAcceptance bool
		decidedTodo  shared.Todo
		roomClosed   bool
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		var ok bool
		card, ok, err = q.GetMessage(ctx, dd.RefMessageID)
		if err != nil {
			return err
		}
		if !ok {
			return shared.NotFound("card message not found")
		}
		if card.RoomID != roomID {
			return shared.BadArg("card does not belong to this room")
		}
		if !rooms.Decisionable(card.Kind) {
			return shared.BadArg("decision target must be an approval_request or acceptance card")
		}
		if _, exists, err := q.DecisionForRef(ctx, dd.RefMessageID); err != nil {
			return err
		} else if exists {
			return shared.Conflict("card has already been decided")
		}
		todo, ok, err = q.TodoByRef(ctx, dd.RefMessageID)
		if err != nil {
			return err
		}
		if !ok {
			return shared.Conflict("pending todo for this card is missing")
		}
		if todo.Status != shared.TodoPending {
			return shared.Conflict("todo is already resolved")
		}
		isAcceptance = card.Kind == shared.MessageAcceptance
		if isAcceptance {
			acceptance, ok, err = q.GetAcceptance(ctx, card.ID)
			if err != nil {
				return err
			}
			if !ok {
				return shared.Conflict("acceptance record not found")
			}
			requirement, ok, err = q.GetRequirement(ctx, acceptance.RequirementID)
			if err != nil {
				return err
			}
			if !ok {
				return shared.NotFound("requirement not found")
			}
			project, _, err = q.GetProject(ctx, requirement.ProjectID)
			if err != nil {
				return err
			}
		}

		seq, err := q.LatestSeq(ctx, roomID, "")
		if err != nil {
			return err
		}
		text := strings.TrimSpace(dd.Note)
		if text == "" {
			text = dd.Decision
		}
		msg = shared.Message{
			ID:          id.New("msg"),
			RoomID:      roomID,
			Seq:         seq + 1,
			AuthorID:    shared.BossMemberID,
			AuthorKind:  shared.AuthorBoss,
			Text:        text,
			Kind:        shared.MessageDecision,
			Data:        rooms.NormalizeData(in.Data),
			Mentions:    json.RawMessage("[]"),
			Reference:   dd.RefMessageID,
			ClientMsgID: scopedClientID(shared.BossMemberID, clientMsgID, 0),
			CreatedAt:   now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		if err := q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
			return err
		}
		if _, err := q.CloseTodoByRef(ctx, dd.RefMessageID, now); err != nil {
			return err
		}
		if isAcceptance {
			status := shared.AcceptanceRejected
			reqStatus := shared.RequirementOpen // lead ruling Q11: reject → rework (open)
			if dd.Decision == shared.DecisionApproved {
				status = shared.AcceptanceAccepted
				reqStatus = shared.RequirementAccepted
			}
			if err := q.SetAcceptanceStatus(ctx, acceptance.ID, status, now); err != nil {
				return err
			}
			closedAt := ""
			if reqStatus == shared.RequirementAccepted {
				closedAt = now
			}
			if err := q.SetRequirementStatus(ctx, acceptance.RequirementID, reqStatus, closedAt, now); err != nil {
				return err
			}
			if err := q.CloseRoom(ctx, roomID, now); err != nil {
				return err
			}
			roomClosed = true
		}
		return q.InsertAudit(ctx, shared.BossMemberID, "decision", dd.RefMessageID,
			jsonString(map[string]any{"roomId": roomID, "decision": dd.Decision}), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Message{}, e
		}
		if isUniqueViolation(err) {
			return shared.Message{}, shared.Conflict("card has already been decided")
		}
		return shared.Message{}, internal(err)
	}

	// Post-commit side effects (published/delivered, not part of the DB tx).
	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	a.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	decidedTodo = todo
	decidedTodo.Status = shared.TodoDone
	decidedTodo.ResolvedAt = now
	a.publish("todo.updated", map[string]any{"todo": decidedTodo})

	// One notice per decision for the leader inbox.
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   card.AuthorID,
		Kind:      "approval.resolved",
		Payload:   json.RawMessage("{}"),
		Priority:  0,
		Status:    shared.NoticePending,
		CreatedAt: now,
	}
	noticePayload := map[string]any{
		"roomId":        roomID,
		"cardMessageId": dd.RefMessageID,
		"decision":      dd.Decision,
		"note":          dd.Note,
	}
	if isAcceptance {
		notice.Kind = "acceptance.resolved"
		noticePayload["requirementId"] = acceptance.RequirementID
		noticePayload["acceptanceId"] = acceptance.ID
	}
	notice.Payload = json.RawMessage(jsonString(noticePayload))
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("insert decision notice failed", "error", err)
	} else {
		a.dispatcher.enqueueNotices(card.AuthorID)
	}
	a.deliverToRoomAgents(ctx, roomID, "", msg)

	if roomClosed {
		closed := room
		closed.Status = shared.RoomClosed
		closed.ClosedAt = now
		a.publish("room.closed", map[string]any{"room": closed})
	}

	if isAcceptance {
		a.gitTrigger("acceptance", requirement.ID+" "+dd.Decision)
	}
	if isAcceptance && dd.Decision == shared.DecisionApproved {
		if acceptance.LeaderID != "" {
			a.stopNiuma(ctx, acceptance.LeaderID)
		}
		a.writeAcceptanceKnowledge(ctx, project, requirement, acceptance, dd.Note)
	}
	return msg, nil
}

// writeAcceptanceKnowledge records a minimal acceptance memory file (M3).
func (a *App) writeAcceptanceKnowledge(ctx context.Context, project shared.Project, req shared.Requirement, acc shared.Acceptance, note string) {
	if a.knowledge == nil || project.ID == "" || req.ID == "" {
		return
	}
	acc.ResolvedAt = nowString()
	mem := knowledge.RenderAcceptanceMemory(project, req, acc, note)
	if _, err := a.knowledge.WriteKnowledge(ctx, req.ProjectID, mem.Path, mem.Content); err != nil {
		a.log.Warn("write acceptance knowledge failed", "requirementId", req.ID, "error", err)
		return
	}
	a.audit(ctx, a.store, shared.BossMemberID, "knowledge.write", mem.Path,
		map[string]any{"requirementId": req.ID, "projectId": req.ProjectID})
}

// deliverToRoomAgents enqueues one message for every agent member of the room
// except excludeAgentID (empty: nobody excluded).
func (a *App) deliverToRoomAgents(ctx context.Context, roomID, excludeAgentID string, msg shared.Message) {
	members, err := a.store.RoomAgentMembers(ctx, roomID)
	if err != nil {
		a.log.Warn("list room agents failed", "roomId", roomID, "error", err)
		return
	}
	for _, m := range members {
		if m.AgentID == "" || m.AgentID == excludeAgentID {
			continue
		}
		a.dispatcher.enqueue(m.AgentID, []shared.Message{msg}, roomID)
	}
}

// messagesByClientIDs loads previously stored messages for idempotent replay,
// preserving the requested order.
func (a *App) messagesByClientIDs(ctx context.Context, ids []string) ([]shared.Message, error) {
	found, err := a.store.MessagesByClientIDs(ctx, ids)
	if err != nil {
		return nil, internal(err)
	}
	byID := make(map[string]shared.Message, len(found))
	for _, m := range found {
		byID[m.ClientMsgID] = m
	}
	out := make([]shared.Message, 0, len(found))
	for _, id := range ids {
		if m, ok := byID[id]; ok {
			out = append(out, m)
		}
	}
	if len(out) != len(ids) && len(out) > 0 {
		return nil, shared.Conflict("partial batch for this clientRequestId")
	}
	return out, nil
}
