package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// BossDecision implements POST /api/v1/rooms/{id}/messages with content
// decision parts: the stored message is authored by CoS, while the decision
// record/audit identify Boss as the operator (decidedBy.isBoss=true).
func (r *Requests) BossDecision(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	if verr := validateBossMessageViewContext(in); verr != nil {
		return shared.Message{}, verr
	}
	room, found, err := r.app.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, mapNotFound("room not found")
	}
	if room.Status == shared.RoomClosed {
		return shared.Message{}, shared.NewError(shared.CodeRoomClosed, "room is closed")
	}
	if room.Kind != shared.RoomLeader && room.Kind != shared.RoomOffice {
		bossMember, merr := r.app.store.IsBossMember(ctx, roomID)
		if merr != nil {
			return shared.Message{}, internal(merr)
		}
		if !bossMember {
			return shared.Message{}, shared.Forbidden("boss is not a member of this room")
		}
	}
	cos, found, err := r.app.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, shared.NewError(shared.CodeCoSNotCreated, "cos agent is required to record a boss request decision")
	}

	clientMsgID := strings.TrimSpace(in.ClientRequestID)
	scopedID := scopedClientID(shared.BossMemberID, clientMsgID, 0)
	if clientMsgID != "" {
		if existing, derr := r.app.messagesByClientIDs(ctx, []string{scopedID}); derr != nil {
			return shared.Message{}, derr
		} else if len(existing) == 1 {
			existing[0].ClientMsgID = clientMsgID
			return r.app.DecorateMessage(ctx, existing[0]), nil
		}
	}

	batch := rooms.SayBatch{
		RoomID:          roomID,
		ReplyTo:         in.ThreadRootID,
		ThreadRootID:    in.ThreadRootID,
		Messages:        []rooms.SayInput{{Kind: shared.MessageText, Content: in.Content, Data: in.Data, ReplyTo: in.ThreadRootID}},
		Mentions:        in.Mentions,
		ClientRequestID: in.ClientRequestID,
	}
	actor := bossActor()
	plans, perr := r.PrepareSayBatchDecisions(ctx, r.app.store, room, actor, batch)
	if perr != nil {
		if e, ok := shared.AsError(perr); ok {
			return shared.Message{}, e
		}
		return shared.Message{}, internal(perr)
	}
	mentions, merr := r.app.validateBossMentions(ctx, r.app.store, roomID, in.Mentions)
	if merr != nil {
		return shared.Message{}, merr
	}
	if (room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice) && len(mentions) == 0 {
		if leaderID := r.app.roomLeaderID(ctx, roomID); leaderID != "" {
			mentions = append(mentions, leaderID)
		}
	}
	now := nowString()
	var (
		msg           shared.Message
		resolvedRoot  shared.Message
		pendingInvite []pendingThreadInvite
		changes       []SiteChange
	)
	ctx, decisionEvents := withDecisionEventCollector(ctx)
	err = r.app.store.WithTx(ctx, func(q ports.Queries) error {
		if len(plans) > 0 {
			if verr := r.ValidateSayBatchDecisionPlanTx(ctx, q, room, actor, plans); verr != nil {
				return verr
			}
		}
		threadRoot := strings.TrimSpace(in.ThreadRootID)
		if threadRoot == "" && len(plans) > 0 {
			threadRoot = plans[0].autoThreadRootID
		}
		if threadRoot != "" {
			root, rerr := r.app.resolveThreadRoot(ctx, q, roomID, threadRoot)
			if rerr != nil {
				return rerr
			}
			resolvedRoot = root
		}
		seq, serr := q.LatestSeq(ctx, roomID, "")
		if serr != nil {
			return serr
		}
		mentionsJSON, _ := json.Marshal(mentions)
		data, imageIDs, derr := r.app.normalizeMessageData(ctx, q, actor, nil, roomID, rooms.NormalizeData(in.Data))
		if derr != nil {
			return derr
		}
		msg = shared.Message{
			ID:           id.New("msg"),
			RoomID:       roomID,
			ThreadRootID: resolvedRoot.ID,
			Seq:          seq + 1,
			AuthorID:     cos.ID,
			AuthorKind:   shared.AuthorCoS,
			BossAuthored: true,
			ViewID:       in.ViewID,
			ViewURL:      in.ViewURL,
			Content:      in.Content,
			Kind:         shared.MessageText,
			Data:         data,
			Mentions:     mentionsJSON,
			ClientMsgID:  scopedID,
			CreatedAt:    now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		if err := r.app.bindImageReferences(ctx, q, imageIDs, roomID, msg.ID); err != nil {
			return err
		}
		if len(plans) > 0 {
			reason := strings.TrimSpace(msg.Content.PlainText())
			for _, dp := range plans[0].decisions {
				status := shared.RequestStatusRejected
				if dp.dec.Approve {
					status = shared.RequestStatusApproved
				}
				rec := shared.RequestDecisionRecord{
					RequestMessageID:  dp.requestID,
					DecisionMessageID: msg.ID,
					Status:            status,
					Approve:           dp.dec.Approve,
					DecidedBy:         bossRequestActor(),
					DecidedAt:         now,
					Reason:            reason,
					UpdatedAt:         now,
				}
				if ierr := q.InsertRequestDecision(ctx, rec); ierr != nil {
					return ierr
				}
				res, herr := r.InvokeDecisionHandlersTx(ctx, q, dp.reqMsg, dp.dec, msg)
				if herr != nil {
					return herr
				}
				if !requestResultEmpty(res) {
					if _, uerr := q.UpdateRequestDecisionResult(ctx, dp.requestID, requestResultClean(res), now); uerr != nil {
						return uerr
					}
				}
			}
		}
		if resolvedRoot.ID != "" {
			invited, perr := r.app.prepareThreadMessageTx(ctx, q, room, resolvedRoot, msg, mentions, now)
			if perr != nil {
				return perr
			}
			pendingInvite = append(pendingInvite, threadInvitesFor(resolvedRoot, msg, invited)...)
		}
		if err := q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
			return err
		}
		cs, serr := r.app.applySendSiteRulesTx(ctx, q, room, agentActor(cos), msg.ID, mentions)
		if serr != nil {
			return serr
		}
		changes = cs
		sendDetail := map[string]any{
			"roomId": roomID, "messageId": msg.ID, "kind": msg.Kind, "mentions": mentions,
			"authorId": cos.ID, "authorKind": shared.AuthorCoS, "operator": shared.BossMemberID,
			"bossAuthored": true,
		}
		if len(plans) > 0 {
			sendDetail["decisions"] = decisionAuditItems(plans[0].decisions)
		}
		if aerr := r.app.auditWith(ctx, q, shared.BossMemberID, "message.send", msg.ID, roomID, msg.ID, sendDetail); aerr != nil {
			return aerr
		}
		if len(plans) > 0 {
			detail := requestDecisionAuditDetails(roomID, msg.ID, actor, plans[0].decisions)
			detail["authorId"] = cos.ID
			detail["authorRole"] = shared.AuthorCoS
			detail["operator"] = shared.BossMemberID
			detail["operatorRole"] = shared.RoleBoss
			if aerr := r.app.auditWith(ctx, q, shared.BossMemberID, "request.decision", msg.ID, roomID, msg.ID, detail); aerr != nil {
				return aerr
			}
		}
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Message{}, e
		}
		if isUniqueViolation(err) {
			if clientMsgID != "" {
				if existing, derr := r.app.messagesByClientIDs(ctx, []string{scopedID}); derr == nil && len(existing) == 1 {
					existing[0].ClientMsgID = clientMsgID
					return r.app.DecorateMessage(ctx, existing[0]), nil
				}
			}
			return shared.Message{}, shared.Conflict("request has already been decided or duplicate clientRequestId")
		}
		return shared.Message{}, internal(err)
	}
	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	r.app.recordBossMessageViewContext(in)
	msg = r.app.DecorateMessage(ctx, msg)
	r.app.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	r.publishMessageUpdates(ctx, append(requestDecisionIDs(plans), decisionEvents.messageUpdates...)...)
	r.app.publishDecisionEvents(decisionEvents)
	r.app.PublishSiteChanges(ctx, changes)
	// Boss-authored (as CoS): pass no author agent so the CoS remains an unread
	// notice candidate for this message (it must see Boss spoke; not own).
	r.app.enqueueSendBatch(ctx, roomID, "", []shared.Message{msg}, pendingInvite)
	return msg, nil
}
