package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/knowledge"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// bossUnreadCount mirrors the agent unread projection for one room: messages
// after the boss read cursor. GET messages advances that cursor, so the count
// clears once the boss has read the room. A failed projection stays 0 rather
// than failing the room list (decoration, like agent unreadCount).
func (a *App) bossUnreadCount(ctx context.Context, roomID string) int {
	cursor, err := a.store.CursorGet(ctx, shared.BossMemberID, rooms.RoomScope(roomID))
	if err != nil {
		return 0
	}
	unread, err := a.store.CountMessagesAfter(ctx, roomID, cursor)
	if err != nil {
		return 0
	}
	return unread
}

// markAcceptanceRoomReadTx advances the Boss read cursor to the room's latest
// seq inside an open transaction. Legacy acceptance rooms are never opened
// from the UI (the queue is the only acceptance surface and the old routes
// redirect to the direct Leader room), so every path that closes one must mark
// it read. Otherwise its submitted card message(s) stay after the Boss cursor
// forever and keep the Leader nav unread dot lit. The old room-decision path
// advanced the actor cursor via its new decision message; direct approve,
// reject/supersede/withdraw, secretary decisions and the read-only close have
// no Boss decision message, so they advance the Boss cursor explicitly.
func (a *App) markAcceptanceRoomReadTx(ctx context.Context, q ports.Queries, roomID, now string) error {
	if roomID == "" {
		return nil
	}
	latest, err := q.LatestSeq(ctx, roomID, "")
	if err != nil {
		return err
	}
	if latest <= 0 {
		return nil
	}
	return q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), latest, now)
}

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
		RoomSummary: shared.RoomSummary{Room: room, LatestSeq: seq, UnreadCount: a.bossUnreadCount(ctx, roomID)},
		Members:     members,
	}
	if room.Kind == shared.RoomMeeting {
		if meeting, ok, err := a.store.GetMeetingByRoom(ctx, roomID); err != nil {
			return shared.RoomDetail{}, internal(err)
		} else if ok {
			mp := a.meetingWithParticipants(ctx, meeting)
			detail.Meeting = &mp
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

// ListMessagesPage is ListMessages with an explicit limit. Messages carry the
// derived read-only card projection (CR-004).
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
		// from this cursor. Reading never changes any site.
		_ = a.store.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), latest, nowString())
	}
	return shared.MessagePage{Messages: a.DecorateMessages(ctx, msgs), LatestSeq: latest}, nil
}

// CloseRoom implements POST /api/v1/rooms/{id}/close (boss action):
//   - meeting → global meeting close (M7 semantics; B3 owns the full flow);
//   - acceptance → reject a submitted card, otherwise close + restore sites;
//   - boss / leader / office (persistent) rooms → BAD_ARG.
func (a *App) CloseRoom(ctx context.Context, roomID string) (shared.Room, error) {
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Room{}, internal(err)
	}
	if !found {
		return shared.Room{}, mapNotFound("room not found")
	}
	switch room.Kind {
	case shared.RoomBoss, shared.RoomLeader, shared.RoomOffice:
		return shared.Room{}, shared.BadArg(room.Kind + " rooms cannot be closed")
	case shared.RoomMeeting:
		if room.Status == shared.RoomClosed {
			return room, nil
		}
		if _, err := a.closeMeetingByRoom(ctx, roomID, bossActor()); err != nil {
			return shared.Room{}, err
		}
		closed, _, err := a.store.GetRoom(ctx, roomID)
		if err != nil {
			return shared.Room{}, internal(err)
		}
		return closed, nil
	case shared.RoomAcceptance:
		if room.Status == shared.RoomClosed {
			return room, nil
		}
		// Lead ruling Q11: boss manual close of an acceptance room = reject with
		// note "closed by boss" (keeps acceptance/requirement/site consistent).
		if acceptance, found, err := a.store.GetAcceptanceByRoom(ctx, roomID); err != nil {
			return shared.Room{}, internal(err)
		} else if found && acceptance.Status == shared.AcceptanceSubmitted {
			decisionData, _ := json.Marshal(shared.DecisionData{
				RefMessageID: acceptance.ID, Decision: shared.DecisionRejected, Note: "closed by boss",
			})
			if _, derr := a.decideByActor(ctx, bossActor(), roomID, shared.BossMessageInput{Kind: shared.MessageDecision, Data: decisionData}); derr != nil {
				return shared.Room{}, derr
			}
			closed, _, err := a.store.GetRoom(ctx, roomID)
			if err != nil {
				return shared.Room{}, internal(err)
			}
			return closed, nil
		}
		// No submitted acceptance: close the room read-only and restore sites.
		now := nowString()
		var changes []SiteChange
		err = a.store.WithTx(ctx, func(q ports.Queries) error {
			if err := q.CloseRoom(ctx, roomID, now); err != nil {
				return err
			}
			leaderID := ""
			if acc, ok, aerr := q.GetAcceptanceByRoom(ctx, roomID); aerr == nil && ok {
				leaderID = acc.LeaderID
			}
			cs, rerr := a.rollbackAcceptanceSitesTx(ctx, q, roomID, leaderID, shared.BossMemberID, "")
			if rerr != nil {
				return rerr
			}
			changes = cs
			if merr := a.markAcceptanceRoomReadTx(ctx, q, roomID, now); merr != nil {
				return merr
			}
			return q.InsertAudit(ctx, shared.BossMemberID, "room.close", roomID, jsonString(map[string]any{"kind": room.Kind}), now)
		})
		if err != nil {
			return shared.Room{}, internal(err)
		}
		room.Status = shared.RoomClosed
		room.ClosedAt = now
		a.publish("room.closed", map[string]any{"room": room})
		a.PublishSiteChanges(ctx, changes)
		return room, nil
	default:
		return shared.Room{}, shared.BadArg("room kind " + room.Kind + " cannot be closed")
	}
}

// BossSendMessage implements POST /api/v1/rooms/{id}/messages for boss:
// text messages move the boss site (and the secretary), recall the leader when
// posted in a leader room, and apply boss mentions; decision messages are
// handled by the decision path (no todo side effects, CR-004).
func (a *App) BossSendMessage(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	kind, verr := rooms.ValidateBossMessage(in)
	if verr != nil {
		return shared.Message{}, verr
	}
	if kind == shared.MessageDecision {
		return a.decideByActor(ctx, bossActor(), roomID, in)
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
	mentions, merr := a.validateBossMentions(ctx, a.store, roomID, in.Mentions)
	if merr != nil {
		return shared.Message{}, merr
	}

	clientMsgID := strings.TrimSpace(in.ClientRequestID)
	if clientMsgID != "" {
		if existing, err := a.messagesByClientIDs(ctx, []string{scopedClientID(shared.BossMemberID, clientMsgID, 0)}); err != nil {
			return shared.Message{}, err
		} else if len(existing) == 1 {
			existing[0].ClientMsgID = clientMsgID
			return a.DecorateMessage(ctx, existing[0]), nil
		}
	}

	var (
		msg     shared.Message
		changes []SiteChange
	)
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
		mentionsJSON, _ := json.Marshal(mentions)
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
			Mentions:     mentionsJSON,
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
		sc, serr := a.applySendSiteRulesTx(ctx, q, room, bossActor(), msg.ID, mentions)
		if serr != nil {
			return serr
		}
		changes = sc
		return q.InsertAudit(ctx, shared.BossMemberID, "message.send", msg.ID,
			jsonString(map[string]any{"roomId": roomID, "kind": msg.Kind, "mentions": mentions}), now)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Message{}, e
		}
		if isUniqueViolation(err) {
			if existing, derr := a.messagesByClientIDs(ctx, []string{scopedClientID(shared.BossMemberID, clientMsgID, 0)}); derr == nil && len(existing) == 1 {
				existing[0].ClientMsgID = clientMsgID
				return a.DecorateMessage(ctx, existing[0]), nil
			}
			return shared.Message{}, shared.Conflict("duplicate clientRequestId")
		}
		return shared.Message{}, internal(err)
	}

	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	msg = a.DecorateMessage(ctx, msg)
	a.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	a.PublishSiteChanges(ctx, changes)
	a.fanoutRoomMessage(ctx, roomID, "", msg)
	return msg, nil
}

// decide is the boss HTTP decision entry point (kept for callers/tests).
func (a *App) decide(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	return a.decideByActor(ctx, bossActor(), roomID, in)
}

// decideByActor applies a decision on an approval/acceptance card (D3 §2.5,
// M2/M3, M7 secretary): actor is boss (HTTP) or the secretary (MCP room_say
// kind=decision; authorKind=secretary, audit delegated_by=boss). There is no
// todo dependency: card state is derived from the decision message and the
// acceptance row. Multiple unresolved cards in one room are allowed.
func (a *App) decideByActor(ctx context.Context, actor actorInfo, roomID string, in shared.BossMessageInput) (shared.Message, error) {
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
	if actor.Role == shared.RoleBoss {
		bossMember, err := a.store.IsBossMember(ctx, roomID)
		if err != nil {
			return shared.Message{}, internal(err)
		}
		if !bossMember {
			return shared.Message{}, shared.Forbidden("boss is not a member of this room")
		}
	} else if actor.Role == shared.RoleSecretary {
		if merr := a.requireMember(ctx, roomID, actor.ID); merr != nil {
			return shared.Message{}, merr
		}
	} else {
		return shared.Message{}, shared.Forbidden("decision messages can only be sent by boss or secretary")
	}

	clientMsgID := strings.TrimSpace(in.ClientRequestID)
	if clientMsgID != "" {
		if existing, err := a.messagesByClientIDs(ctx, []string{scopedClientID(actor.ID, clientMsgID, 0)}); err != nil {
			return shared.Message{}, err
		} else if len(existing) == 1 {
			existing[0].ClientMsgID = clientMsgID
			return a.DecorateMessage(ctx, existing[0]), nil
		}
	}

	now := nowString()
	var (
		msg          shared.Message
		card         shared.Message
		acceptance   shared.Acceptance
		requirement  shared.Requirement
		project      shared.Project
		isAcceptance bool
		roomClosed   bool
		leaderID     string
		changes      []SiteChange
		terminalErr  *shared.Error
		terminalFin  acceptanceFinalize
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
		isAcceptance = card.Kind == shared.MessageAcceptance
		if isAcceptance {
			acceptance, ok, err = q.GetAcceptance(ctx, card.ID)
			if err != nil {
				return err
			}
			if !ok {
				return shared.Conflict("acceptance record not found")
			}
			if acceptance.Status != shared.AcceptanceSubmitted {
				return shared.Conflict("acceptance is already " + acceptance.Status)
			}
			if dd.Decision == shared.DecisionRejected && strings.TrimSpace(dd.Note) == "" {
				return shared.BadArg("rejection reason is required")
			}
			leaderID = acceptance.LeaderID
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
			// LEAD-08: the legacy room approve path applies the same terminal
			// guard as the direct approve: a terminal requirement is never
			// resurrected to accepted and its closedAt is never rewritten. The
			// leftover card is resolved as superseded in this transaction.
			if dd.Decision == shared.DecisionApproved && work.RequirementClosed(requirement.Status) {
				finalCard, closedRoom, rb, ferr := a.finalizeAcceptanceTx(ctx, q, acceptance, requirement, actor.ID,
					"requirement is already "+requirement.Status, "acceptance.room-approve", now)
				if ferr != nil {
					return ferr
				}
				terminalFin.acceptances = append(terminalFin.acceptances, finalCard)
				if closedRoom != nil {
					terminalFin.rooms = append(terminalFin.rooms, *closedRoom)
				}
				terminalFin.changes = append(terminalFin.changes, rb...)
				terminalErr = shared.Conflict("requirement is already closed or accepted").
					WithHint("the acceptance card was superseded; a terminal requirement cannot be approved")
				return nil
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
			AuthorID:    actor.ID,
			AuthorKind:  actor.AuthorKind,
			Text:        text,
			Kind:        shared.MessageDecision,
			Data:        rooms.NormalizeData(in.Data),
			Mentions:    json.RawMessage("[]"),
			Reference:   dd.RefMessageID,
			ClientMsgID: scopedClientID(actor.ID, clientMsgID, 0),
			CreatedAt:   now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		if err := q.CursorSet(ctx, actor.ID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
			return err
		}
		// Sender-site rules run while the room is still open; acceptance close
		// then restores boss/leader to the leader room in the same transaction.
		sendChanges, serr := a.applySendSiteRulesTx(ctx, q, room, actor, msg.ID, nil)
		if serr != nil {
			return serr
		}
		changes = append(changes, sendChanges...)

		if isAcceptance {
			status := shared.AcceptanceRejected
			reqStatus := shared.RequirementOpen // lead ruling Q11: reject → rework (open)
			closedAt := ""
			if dd.Decision == shared.DecisionApproved {
				status = shared.AcceptanceAccepted
				reqStatus = shared.RequirementAccepted
				closedAt = now
			} else {
				// Reject → continue; if another submitted card on the same
				// requirement remains pending, keep the requirement accepting
				// instead of opening it underneath that card (duplicate case).
				peers, perr := q.ListAcceptancesByRequirement(ctx, acceptance.RequirementID)
				if perr != nil {
					return perr
				}
				otherSubmitted := 0
				for _, p := range peers {
					if p.ID != acceptance.ID && p.Status == shared.AcceptanceSubmitted {
						otherSubmitted++
					}
				}
				reqStatus, closedAt, _ = acceptanceNextRequirementStatus(requirement, shared.AcceptanceRejected, otherSubmitted, now)
			}
			if err := q.SetAcceptanceStatus(ctx, acceptance.ID, status, now); err != nil {
				return err
			}
			if err := q.SetRequirementStatus(ctx, acceptance.RequirementID, reqStatus, closedAt, now); err != nil {
				return err
			}
			// Acceptance approval/close converges still-open linked tasks
			// (accepted -> done; rejection reopens for rework and leaves
			// tasks untouched). Audited per changed task as task.status
			// (detail.auto=true, detail.source="acceptance").
			convReq := requirement
			convReq.Status = reqStatus
			convReq.ClosedAt = closedAt
			convReq.UpdatedAt = now
			if _, cerr := a.convergeRequirementTasksTx(ctx, q, convReq, actor.ID, "acceptance", now); cerr != nil {
				return cerr
			}
			// Legacy acceptance rooms close on decision; a conversation-first
			// acceptance card lives in the leader room, which must stay open
			// (no close, no site rollback, no unread reset there).
			if room.Kind == shared.RoomAcceptance {
				if err := q.CloseRoom(ctx, roomID, now); err != nil {
					return err
				}
				// Acceptance rooms are legacy-only; closing one must also mark it
				// read for the Boss (secretary decisions included).
				if err := a.markAcceptanceRoomReadTx(ctx, q, roomID, now); err != nil {
					return err
				}
				roomClosed = true
				rb, rerr := a.rollbackAcceptanceSitesTx(ctx, q, roomID, leaderID, actor.ID, msg.ID)
				if rerr != nil {
					return rerr
				}
				changes = append(changes, rb...)
			}
		}
		auditDetail := map[string]any{
			"roomId": roomID, "decision": dd.Decision, "cardKind": card.Kind, "refMessageId": dd.RefMessageID,
		}
		// Acceptance decisions carry the requirement/round/reason so the audit
		// trail is queryable and comparable with withdraw/supersede outcomes.
		if isAcceptance {
			auditDetail["acceptanceId"] = acceptance.ID
			auditDetail["requirementId"] = acceptance.RequirementID
			auditDetail["round"] = acceptance.Round
			auditDetail["reason"] = strings.TrimSpace(dd.Note)
		}
		return a.auditWith(ctx, q, actor.ID, "decision", dd.RefMessageID, roomID, dd.RefMessageID, auditDetail)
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
	if terminalErr != nil {
		a.publishAcceptanceFinalize(ctx, terminalFin)
		return shared.Message{}, terminalErr
	}

	// Post-commit side effects (published/delivered, not part of the DB tx).
	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	authorAgentID := ""
	if actor.Role == shared.RoleSecretary {
		authorAgentID = actor.ID
	}
	a.publish("message.created", map[string]any{"roomId": roomID, "message": a.DecorateMessage(ctx, msg)})
	// The card message row is not mutated; re-derive its card and emit
	// message.updated so clients refresh the card status.
	a.PublishCardUpdate(ctx, roomID, dd.RefMessageID)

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
	a.PublishSiteChanges(ctx, changes)
	a.fanoutRoomMessage(ctx, roomID, authorAgentID, msg)

	if roomClosed {
		closed := room
		closed.Status = shared.RoomClosed
		closed.ClosedAt = now
		a.publish("room.closed", map[string]any{"room": closed})
	}

	if isAcceptance {
		a.gitTrigger("acceptance", requirement.ID+" "+dd.Decision)
	}
	if isAcceptance {
		if dd.Decision == shared.DecisionApproved {
			if acceptance.LeaderID != "" {
				a.stopNiuma(ctx, acceptance.LeaderID)
			}
			a.writeAcceptanceKnowledge(ctx, project, requirement, acceptance, dd.Note)
		}
		// The decision message itself is the card's result source (status from
		// the acceptance row, note/reason from the decision), so the card in
		// the conversation stream updates in place - no second card.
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
