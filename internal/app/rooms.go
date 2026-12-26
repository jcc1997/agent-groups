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

// messageAuthorNameRole resolves the author display name and role carried by
// message projections (room summaries and room_say overlap error details).
func (a *App) messageAuthorNameRole(ctx context.Context, msg shared.Message) (string, string) {
	authorName := msg.AuthorID
	authorRole := msg.AuthorKind
	switch {
	case msg.AuthorKind == shared.AuthorBoss || msg.AuthorID == shared.BossMemberID:
		return "Boss", shared.RoleBoss
	case msg.AuthorKind == shared.AuthorSystem || msg.AuthorID == shared.AuthorSystem:
		return "System", shared.AuthorSystem
	default:
		if ag, ok, gerr := a.store.GetAgent(ctx, msg.AuthorID); gerr == nil && ok {
			authorName, authorRole = ag.Name, ag.Role
		}
	}
	return authorName, authorRole
}

// roomLatestMessageView projects the newest room message (including thread
// replies) for GET /rooms summaries. Text contains only plain text content;
// cards/images contribute nothing.
func (a *App) roomLatestMessageView(ctx context.Context, roomID string) (*shared.RoomLatestMessage, error) {
	msg, found, err := a.store.LatestMessage(ctx, roomID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	authorName, authorRole := a.messageAuthorNameRole(ctx, msg)
	return &shared.RoomLatestMessage{
		ID:           msg.ID,
		Seq:          msg.Seq,
		CreatedAt:    msg.CreatedAt,
		AuthorID:     msg.AuthorID,
		AuthorName:   authorName,
		AuthorRole:   authorRole,
		BossAuthored: msg.BossAuthored,
		Kind:         msg.Kind,
		Text:         msg.Content.PlainText(),
		ThreadRootID: msg.ThreadRootID,
	}, nil
}

// roomSummaryView builds one GET /rooms list row: room, latestSeq, boss unread
// projection, latest message and members (T7 read-only summary fields).
func (a *App) roomSummaryView(ctx context.Context, room shared.Room, includeUnread bool) (shared.RoomSummary, error) {
	seq, err := a.store.LatestSeq(ctx, room.ID, "")
	if err != nil {
		return shared.RoomSummary{}, err
	}
	latest, err := a.roomLatestMessageView(ctx, room.ID)
	if err != nil {
		return shared.RoomSummary{}, err
	}
	members, err := a.store.RoomMembers(ctx, room.ID)
	if err != nil {
		return shared.RoomSummary{}, err
	}
	summary := shared.RoomSummary{Room: room, LatestSeq: seq, LatestMessage: latest, Members: members}
	if includeUnread {
		summary.UnreadCount = a.bossUnreadCount(ctx, room.ID)
	}
	return summary, nil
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
		summary, serr := a.roomSummaryView(ctx, room, false)
		if serr != nil {
			return nil, internal(serr)
		}
		out = append(out, summary)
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
	latest, err := a.roomLatestMessageView(ctx, roomID)
	if err != nil {
		return shared.RoomDetail{}, internal(err)
	}
	detail := shared.RoomDetail{
		RoomSummary: shared.RoomSummary{
			Room: room, LatestSeq: seq, UnreadCount: a.bossUnreadCount(ctx, roomID),
			LatestMessage: latest,
		},
		Members: members,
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

// MessagePageOptions carries the T7 positional message window selectors.
// AfterSeq remains the fourth ListMessages/ListMessagesPage argument.
type MessagePageOptions struct {
	BeforeSeq       int64
	AroundSeq       int64
	AroundMessageID string
}

// ListMessagesPage is ListMessages with an explicit limit. Messages carry the
// derived read-only card projection (CR-004). Without a position it returns
// the newest page; BeforeSeq/AroundSeq/AroundMessageID select a positional
// window (mutually exclusive with each other and an explicit AfterSeq > 0).
func (a *App) ListMessagesPage(ctx context.Context, roomID, threadRootID string, afterSeq int64, limit int, opt ...MessagePageOptions) (shared.MessagePage, error) {
	if _, found, err := a.store.GetRoom(ctx, roomID); err != nil {
		return shared.MessagePage{}, internal(err)
	} else if !found {
		return shared.MessagePage{}, mapNotFound("room not found")
	}
	limit, lerr := rooms.PageBounds(limit)
	if lerr != nil {
		return shared.MessagePage{}, lerr
	}
	var opts MessagePageOptions
	if len(opt) > 0 {
		opts = opt[0]
	}
	aroundID := strings.TrimSpace(opts.AroundMessageID)
	if afterSeq < 0 || opts.BeforeSeq < 0 || opts.AroundSeq < 0 {
		return shared.MessagePage{}, shared.BadArg("message position parameters must be non-negative")
	}
	positions := 0
	if afterSeq > 0 {
		positions++
	}
	if opts.BeforeSeq > 0 {
		positions++
	}
	if opts.AroundSeq > 0 {
		positions++
	}
	if aroundID != "" {
		positions++
	}
	if positions > 1 {
		return shared.MessagePage{}, shared.BadArg("afterSeq, beforeSeq, aroundSeq and aroundMessageId are mutually exclusive")
	}
	positioned := positions > 0
	threadFilter := threadRootID
	threadValid := true
	if threadRootID != "" {
		if root, rerr := a.resolveThreadRoot(ctx, a.store, roomID, threadRootID); rerr == nil {
			threadFilter = root.ID
		} else {
			threadValid = false
		}
	}
	latest, err := a.store.LatestSeq(ctx, roomID, "")
	if err != nil {
		return shared.MessagePage{}, internal(err)
	}
	var msgs []shared.Message
	anchorMissing := false
	if aroundID != "" {
		target, found, gerr := a.store.GetMessage(ctx, aroundID)
		if gerr != nil {
			return shared.MessagePage{}, internal(gerr)
		}
		belongs := found && target.RoomID == roomID
		if belongs && threadRootID != "" {
			belongs = threadValid && (target.ID == threadFilter || target.ThreadRootID == threadFilter)
		}
		if !belongs {
			anchorMissing = true
			msgs = []shared.Message{}
		} else {
			opts.AroundSeq = target.Seq
		}
	}
	switch {
	case anchorMissing:
		// Missing/cross-room anchor: empty page, no cursor advance.
	case opts.AroundSeq > 0:
		msgs, err = a.store.MessagesAround(ctx, roomID, threadFilter, opts.AroundSeq, limit)
	case opts.BeforeSeq > 0:
		msgs, err = a.store.MessagesBefore(ctx, roomID, threadFilter, opts.BeforeSeq, limit)
	case afterSeq > 0:
		msgs, err = a.store.MessagesAfter(ctx, roomID, threadFilter, afterSeq, limit)
	default:
		// Unpositioned load is the newest page (latest limit messages).
		msgs, err = a.store.MessagesBefore(ctx, roomID, threadFilter, latest+1, limit)
	}
	if err != nil {
		return shared.MessagePage{}, internal(err)
	}
	var unreadFromSeq int64
	if !positioned && threadRootID == "" {
		cursor, cerr := a.store.CursorGet(ctx, shared.BossMemberID, rooms.RoomScope(roomID))
		if cerr == nil {
			if unread, uerr := a.store.CountMessagesAfter(ctx, roomID, cursor); uerr == nil && unread > 0 {
				unreadFromSeq = cursor + 1
			}
		}
	}
	if threadRootID == "" {
		switch {
		case positioned:
			// Explicit position: advance monotonically only to the newest
			// message actually returned; reading history never marks later
			// unread messages read.
			if maxSeq := maxMessageSeq(msgs); maxSeq > 0 {
				if cur, cerr := a.store.CursorGet(ctx, shared.BossMemberID, rooms.RoomScope(roomID)); cerr == nil && maxSeq > cur {
					_ = a.store.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), maxSeq, nowString())
				}
			}
		case latest > 0:
			// Boss reading the newest page marks the room read; leader-list
			// unread badges derive from this cursor. Reading never changes site.
			_ = a.store.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), latest, nowString())
		}
	}
	return shared.MessagePage{Messages: a.DecorateMessages(ctx, msgs), LatestSeq: latest, UnreadFromSeq: unreadFromSeq}, nil
}

// CloseRoom implements POST /api/v1/rooms/{id}/close (boss action):
//   - meeting → global meeting close (M7 semantics; B3 owns the full flow);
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
	default:
		return shared.Room{}, shared.BadArg("room kind " + room.Kind + " cannot be closed")
	}
}

// BossSendMessage implements POST /api/v1/rooms/{id}/messages for boss:
// Boss has no site and CoS stays in CoS Chat; text messages recall Leaders
// when posted in a leader room and apply boss mentions; decision messages are
// handled by the decision path (no todo side effects, CR-004).
func (a *App) BossSendMessage(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	kind, verr := rooms.ValidateBossMessage(in)
	if verr != nil {
		return shared.Message{}, verr
	}
	if verr := validateBossMessageViewContext(in); verr != nil {
		return shared.Message{}, verr
	}
	if kind == shared.MessageDecision {
		return a.decideByActor(ctx, bossActor(), roomID, in)
	}
	if contentHasDecisionParts(in.Content) {
		return a.bossRequestDecision(ctx, roomID, in)
	}
	return a.bossText(ctx, roomID, in)
}

// validateBossMessageViewContext validates the optional Boss page context on
// every Boss message kind (text, decision, request-decision) before anything
// is persisted: viewId must be a valid page view id and non-empty viewUrl must
// be a Hub-internal path. Empty fields mean the Boss sent no page context.
func validateBossMessageViewContext(in shared.BossMessageInput) *shared.Error {
	if in.ViewID != "" {
		if verr := ValidatePageViewID(in.ViewID); verr != nil {
			return verr
		}
	}
	if in.ViewURL != "" {
		if verr := ValidatePageRouterURL(in.ViewURL, false); verr != nil {
			return verr
		}
	}
	return nil
}

// recordBossMessageViewContext applies the page-router T2 integration after a
// new Boss message commits: the message's window becomes the last-spoken
// target and its URL is the window's latest known Hub URL. Idempotent replays
// return earlier without calling this.
func (a *App) recordBossMessageViewContext(in shared.BossMessageInput) {
	if in.ViewID == "" {
		return
	}
	a.RecordSpoken(in.ViewID)
	if in.ViewURL != "" {
		a.RecordViewURL(in.ViewID, in.ViewURL)
	}
}

// roomLeaderID returns the first Leader member of a room (for defaulting Boss
// messages in Leader/team rooms to @Leader).
func (a *App) roomLeaderID(ctx context.Context, roomID string) string {
	members, err := a.store.RoomAgentMembers(ctx, roomID)
	if err != nil {
		return ""
	}
	for _, m := range members {
		if m.Role == shared.RoleLeader && m.AgentID != "" {
			return m.AgentID
		}
	}
	return ""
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

	// T6: in Leader and team (office) rooms Boss speaks through the CoS
	// identity, recording the durable boss_authored marker. Other rooms keep
	// the legacy Boss identity (CoS Chat still shows Boss as Boss). If the CoS
	// has not been created yet, fall back to the legacy Boss identity and
	// membership rules (Boss is not an office member, so office non-members
	// stay forbidden and no legacy Boss message reaches office Niuma).
	asCoS := room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice
	var (
		coAuthor *shared.Agent
		authorID = shared.BossMemberID
		authKind = shared.AuthorBoss
	)
	if asCoS {
		if sec, ok, gerr := a.store.GetAgentByRole(ctx, shared.RoleCoS); gerr != nil {
			return shared.Message{}, internal(gerr)
		} else if ok {
			coAuthor = &sec
			authorID, authKind = sec.ID, shared.AuthorCoS
		}
	}
	if coAuthor == nil {
		// CoS is absent (or the room is not a Leader/office room): fall back
		// to the pre-T6 legacy Boss rules, including the membership check.
		bossMember, merr := a.store.IsBossMember(ctx, roomID)
		if merr != nil {
			return shared.Message{}, internal(merr)
		}
		if !bossMember {
			return shared.Message{}, shared.Forbidden("boss is not a member of this room")
		}
	}

	mentions, merr := a.validateBossMentions(ctx, a.store, roomID, in.Mentions)
	if merr != nil {
		return shared.Message{}, merr
	}
	// Boss-as-CoS in a Leader/team room with no explicit @ defaults to the
	// room's Leader (stored in mentions so CoS mention rules and delivery both
	// apply; explicit mentions are honored verbatim).
	if coAuthor != nil && len(mentions) == 0 {
		if leaderID := a.roomLeaderID(ctx, roomID); leaderID != "" {
			mentions = append(mentions, leaderID)
		}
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
		msg           shared.Message
		resolvedRoot  shared.Message
		pendingInvite []pendingThreadInvite
		changes       []SiteChange
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if in.ThreadRootID != "" {
			root, rerr := a.resolveThreadRoot(ctx, q, roomID, in.ThreadRootID)
			if rerr != nil {
				return rerr
			}
			resolvedRoot = root
		}
		seq, err := q.LatestSeq(ctx, roomID, "")
		if err != nil {
			return err
		}
		now := nowString()
		mentionsJSON, _ := json.Marshal(mentions)
		data, imageIDs, derr := a.normalizeMessageData(ctx, q, bossActor(), nil, rooms.NormalizeData(in.Data))
		if derr != nil {
			return derr
		}
		msg = shared.Message{
			ID:           id.New("msg"),
			RoomID:       roomID,
			ThreadRootID: resolvedRoot.ID,
			Seq:          seq + 1,
			AuthorID:     authorID,
			AuthorKind:   authKind,
			BossAuthored: coAuthor != nil,
			ViewID:       in.ViewID,
			ViewURL:      in.ViewURL,
			Content:      in.Content,
			Kind:         shared.MessageText,
			Data:         data,
			Mentions:     mentionsJSON,
			ClientMsgID:  scopedClientID(shared.BossMemberID, clientMsgID, 0),
			CreatedAt:    now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		if err := a.bindImageReferences(ctx, q, imageIDs, roomID, msg.ID); err != nil {
			return err
		}
		if resolvedRoot.ID != "" {
			invited, perr := a.prepareThreadMessageTx(ctx, q, room, resolvedRoot, msg, mentions, now)
			if perr != nil {
				return perr
			}
			pendingInvite = append(pendingInvite, threadInvitesFor(resolvedRoot, msg, invited)...)
		}
		if err := q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
			return err
		}
		siteActor := bossActor()
		if coAuthor != nil {
			// CoS fixed site: never move CoS; Leader/Niuma follow their rules.
			siteActor = actorInfo{ID: coAuthor.ID, Role: shared.RoleCoS, AuthorKind: shared.AuthorCoS}
		}
		sc, serr := a.applySendSiteRulesTx(ctx, q, room, siteActor, msg.ID, mentions)
		if serr != nil {
			return serr
		}
		changes = sc
		detail := map[string]any{
			"roomId": roomID, "messageId": msg.ID, "kind": msg.Kind, "mentions": mentions,
			"authorId": msg.AuthorID, "authorKind": msg.AuthorKind,
		}
		if msg.BossAuthored {
			detail["bossAuthored"] = true
		}
		return q.InsertAudit(ctx, shared.BossMemberID, "message.send", msg.ID, jsonString(detail), now)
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
	a.recordBossMessageViewContext(in)
	msg = a.DecorateMessage(ctx, msg)
	a.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	a.PublishSiteChanges(ctx, changes)
	a.enqueueSendBatch(ctx, roomID, "", []shared.Message{msg}, pendingInvite)
	return msg, nil
}

// decide is the boss HTTP decision entry point (kept for callers/tests).
func (a *App) decide(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	return a.decideByActor(ctx, bossActor(), roomID, in)
}

// decideByActor applies a decision on an approval card (D3 §2.5, M2/M7
// cos): actor is boss (HTTP) or the cos (MCP room_say kind=decision;
// authorKind=cos, audit delegated_by=boss). There is no todo dependency:
// card state is derived from the decision message. Multiple unresolved
// cards in one room are allowed.
func (a *App) decideByActor(ctx context.Context, actor actorInfo, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	if verr := validateBossMessageViewContext(in); verr != nil {
		return shared.Message{}, verr
	}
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
	// T6: Boss speaking in a Leader/office room through the existing CoS
	// identity (matching bossText). Without a CoS, keep the legacy Boss
	// identity/membership rules below.
	effectiveActor := actor
	bossAsCoS := false
	if actor.Role == shared.RoleBoss && (room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice) {
		if sec, ok, gerr := a.store.GetAgentByRole(ctx, shared.RoleCoS); gerr != nil {
			return shared.Message{}, internal(gerr)
		} else if ok {
			effectiveActor = actorInfo{ID: sec.ID, Role: shared.RoleCoS, AuthorKind: shared.AuthorCoS}
			bossAsCoS = true
		}
	}
	if actor.Role == shared.RoleBoss {
		if !bossAsCoS {
			bossMember, err := a.store.IsBossMember(ctx, roomID)
			if err != nil {
				return shared.Message{}, internal(err)
			}
			if !bossMember {
				return shared.Message{}, shared.Forbidden("boss is not a member of this room")
			}
		}
	} else if actor.Role == shared.RoleCoS {
		if merr := a.requireMember(ctx, roomID, actor.ID); merr != nil {
			return shared.Message{}, merr
		}
	} else {
		return shared.Message{}, shared.Forbidden("decision messages can only be sent by boss or cos")
	}

	// Boss-as-CoS decisions follow bossText mention semantics: validate
	// explicit mentions and default to the team Leader when none are given.
	var mentions []string
	if bossAsCoS {
		parsed, merr := a.validateBossMentions(ctx, a.store, roomID, in.Mentions)
		if merr != nil {
			return shared.Message{}, merr
		}
		mentions = parsed
		if len(mentions) == 0 {
			if leaderID := a.roomLeaderID(ctx, roomID); leaderID != "" {
				mentions = append(mentions, leaderID)
			}
		}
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
		msg     shared.Message
		card    shared.Message
		changes []SiteChange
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
			return shared.BadArg("decision target must be an approval_request card")
		}
		if _, exists, err := q.DecisionForRef(ctx, dd.RefMessageID); err != nil {
			return err
		} else if exists {
			return shared.Conflict("card has already been decided")
		}
		seq, serr := q.LatestSeq(ctx, roomID, "")
		if serr != nil {
			return serr
		}
		text := strings.TrimSpace(dd.Note)
		if text == "" {
			text = dd.Decision
		}
		mentionsJSON := json.RawMessage("[]")
		if bossAsCoS && len(mentions) > 0 {
			if rawMentions, merr := json.Marshal(mentions); merr == nil {
				mentionsJSON = rawMentions
			}
		}
		msg = shared.Message{
			ID:           id.New("msg"),
			RoomID:       roomID,
			Seq:          seq + 1,
			AuthorID:     effectiveActor.ID,
			AuthorKind:   effectiveActor.AuthorKind,
			BossAuthored: bossAsCoS,
			ViewID:       in.ViewID,
			ViewURL:      in.ViewURL,
			Content:      shared.TextContent(text),
			Kind:         shared.MessageDecision,
			Data:         rooms.NormalizeData(in.Data),
			Mentions:     mentionsJSON,
			Reference:    dd.RefMessageID,
			ClientMsgID:  scopedClientID(actor.ID, clientMsgID, 0),
			CreatedAt:    now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		// CoS is fixed to CoS Chat and is not directly delivered in a non-site
		// room; deciding there must not swallow earlier unread by advancing
		// its room cursor. Boss decisions keep advancing the Boss cursor.
		skipCursor := false
		if actor.Role == shared.RoleCoS {
			siteID, _, siteOK, serr := a.resolveSiteRoomID(ctx, q, actor.ID)
			if serr != nil {
				return serr
			}
			skipCursor = siteOK && siteID != roomID
		}
		if !skipCursor {
			if err := q.CursorSet(ctx, actor.ID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
				return err
			}
		}
		sendChanges, serr := a.applySendSiteRulesTx(ctx, q, room, effectiveActor, msg.ID, mentions)
		if serr != nil {
			return serr
		}
		changes = append(changes, sendChanges...)
		auditDetail := map[string]any{
			"roomId": roomID, "decision": dd.Decision, "cardKind": card.Kind, "refMessageId": dd.RefMessageID,
		}
		if bossAsCoS {
			// Audit actor stays Boss (the actual operator); the stored decision
			// identity is CoS. The marker is Boss-only visibility like bossText.
			auditDetail["bossAuthored"] = true
			auditDetail["decidedBy"] = effectiveActor.ID
			auditDetail["messageId"] = msg.ID
			auditDetail["authorId"] = msg.AuthorID
			auditDetail["authorKind"] = msg.AuthorKind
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
	a.recordBossMessageViewContext(in)

	// Post-commit side effects (published/delivered, not part of the DB tx).
	authorAgentID := ""
	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	if actor.Role == shared.RoleCoS {
		authorAgentID = actor.ID
	}
	a.publish("message.created", map[string]any{"roomId": roomID, "message": a.DecorateMessage(ctx, msg)})
	// Re-derive the card and emit message.updated so clients refresh it.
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
	notice.Payload = json.RawMessage(jsonString(noticePayload))
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("insert decision notice failed", "error", err)
	} else {
		a.dispatcher.enqueueNotices(card.AuthorID)
	}
	a.PublishSiteChanges(ctx, changes)
	a.fanoutRoomMessage(ctx, roomID, authorAgentID, msg)
	return msg, nil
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
