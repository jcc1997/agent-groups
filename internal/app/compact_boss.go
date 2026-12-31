package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// #54 C2b: the Boss -> CoS /compact command.
//
// BossSendMessage treats the exact trimmed text "/compact" as a command instead
// of a chat message: the input is NOT persisted as a message and never enters
// the delivery queue. The command drives the C2a compact intent state machine
// for the CoS (requestCompact(cos, "boss")) and gives visible feedback in the
// room the Boss used (the CoS Chat):
//
//   - an immediate system receipt (started / queued), returned to the HTTP
//     caller and published over the existing message.created SSE;
//   - a completion / failure feedback message (with the failure reason) once
//     the intent reaches done | failed.
//
// Feedback uses ordinary room messages + the existing message.created event
// (no new wire). While a compaction runs, new deliveries for the CoS stay
// pending in seq order (compactBlocksDelivery) and are drained when it ends.

// bossCompactCommandText is the exact Boss command that triggers a CoS
// context compaction.
const bossCompactCommandText = "/compact"

// isBossCompactCommand reports whether a Boss message is the /compact command:
// the entire trimmed input is "/compact" as plain text, with no extra text,
// mentions, thread root or attached data. Anything else ("/compact now",
// "/compactx", ...) stays an ordinary message.
func isBossCompactCommand(in shared.BossMessageInput) bool {
	if in.Kind != "" && in.Kind != shared.MessageText {
		return false
	}
	if len(in.Data) > 0 || len(in.Mentions) > 0 || in.ThreadRootID != "" {
		return false
	}
	if strings.TrimSpace(in.Content.PlainText()) != bossCompactCommandText {
		return false
	}
	// Reject any non-text content part attached to the command text.
	for _, part := range in.Content {
		if part.Type != "" {
			return false
		}
	}
	return true
}

// runBossCompactCommand handles the /compact command for roomID: it resolves
// the CoS, requests the compact intent and posts a visible receipt into the
// room. It returns the receipt message (the HTTP POST response carries it) —
// the /compact input itself is never stored and never delivered.
func (a *App) runBossCompactCommand(ctx context.Context, roomID string) (shared.Message, error) {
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
	cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, shared.Conflict("the CoS agent is not created yet").
			WithHint("create the CoS before using /compact; /compact can only compact the CoS conversation")
	}
	if cos.Status == shared.AgentArchived {
		return shared.Message{}, shared.Conflict("the CoS agent is archived").
			WithHint("restore or recreate the CoS before using /compact")
	}

	// Record the feedback room before starting the intent: a very fast runtime
	// can finish the compaction while this call is still posting the receipt.
	a.rememberCompactFeedbackRoom(cos.ID, roomID)
	intent, rerr := a.requestCompact(ctx, cos.ID, shared.BossMemberID)
	if rerr != nil {
		return shared.Message{}, rerr
	}
	receipt, perr := a.postSystemRoomMessage(ctx, roomID, bossCompactReceiptText(intent.State))
	if perr != nil {
		return shared.Message{}, perr
	}
	a.audit(ctx, a.store, shared.BossMemberID, "agent.compact_command", cos.ID, map[string]any{
		"roomId": roomID, "state": intent.State, "command": bossCompactCommandText,
	})
	return receipt, nil
}

// bossCompactReceiptText is the immediate visible receipt for an accepted
// /compact command. It never claims the compaction already finished.
func bossCompactReceiptText(state string) string {
	switch state {
	case compactStateQueued:
		return "已收到 /compact：CoS 正在忙，压缩已排队（queued），等它下一次空闲（idle）时自动执行；完成后会在这里反馈结果。不会打断当前回合。"
	case compactStateRunning:
		return "已收到 /compact：正在压缩 CoS 的会话上下文（running），完成后会在这里反馈结果。"
	case compactStateDone:
		return "已收到 /compact：CoS 的上下文压缩已完成。"
	case compactStateFailed:
		return "已收到 /compact：已重新登记；压缩完成后会在这里反馈结果。"
	default:
		return "已收到 /compact。"
	}
}

// postBossCompactResult posts the async completion / failure feedback for a
// Boss /compact command into the room the Boss used (normally the CoS Chat),
// as a system message over the existing message.created stream.
func (a *App) postBossCompactResult(ctx context.Context, agent shared.Agent, intent compactIntent) {
	roomID := a.compactFeedbackRoomFor(agent.ID)
	if roomID == "" {
		if bossRoom, ok, err := a.store.BossRoom(ctx); err == nil && ok {
			roomID = bossRoom.ID
		}
	}
	if roomID == "" {
		a.log.Warn("boss compact feedback has no room", "agentId", agent.ID)
		return
	}
	text := bossCompactResultText(agent, intent)
	if _, err := a.postSystemRoomMessage(ctx, roomID, text); err != nil {
		a.log.Warn("boss compact feedback failed", "agentId", agent.ID, "roomId", roomID, "error", err)
	}
}

// bossCompactResultText renders the terminal feedback for a Boss /compact
// command. Failures always include a readable reason and state that nothing
// was changed / retried.
func bossCompactResultText(agent shared.Agent, intent compactIntent) string {
	name := strings.TrimSpace(agent.Name)
	if name == "" {
		name = agent.ID
	}
	if intent.State == compactStateDone {
		return "CoS 上下文压缩已完成（" + name + "）。"
	}
	if intent.Reason == compactFailureUnsupported {
		return "CoS 上下文压缩失败（" + name + "）：当前 runtime 不支持 compact（unsupported）；未改动原 session，不会自动重试。"
	}
	reason := strings.TrimSpace(intent.Reason)
	if reason == "" {
		reason = "未知错误"
	}
	return "CoS 上下文压缩失败（" + name + "）：" + reason + "；原 session 已保留，不会自动重试。"
}

// postSystemRoomMessage inserts one system-authored message into roomID and
// publishes it on the existing message.created SSE stream. It deliberately
// does NOT enqueue any agent delivery: command feedback is for the Boss, not a
// new turn for an agent.
func (a *App) postSystemRoomMessage(ctx context.Context, roomID, text string) (shared.Message, error) {
	roomID = strings.TrimSpace(roomID)
	text = strings.TrimSpace(text)
	if roomID == "" || text == "" {
		return shared.Message{}, shared.BadArg("roomId and text are required")
	}
	msg := shared.Message{
		ID:         id.New("msg"),
		RoomID:     roomID,
		AuthorID:   shared.AuthorSystem,
		AuthorKind: shared.AuthorSystem,
		Content:    shared.TextContent(text),
		Kind:       shared.MessageText,
		CreatedAt:  nowString(),
	}
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		seq, serr := q.LatestSeq(ctx, roomID, "")
		if serr != nil {
			return serr
		}
		msg.Seq = seq + 1
		if ierr := q.InsertMessage(ctx, msg); ierr != nil {
			return ierr
		}
		// Like a Boss-authored room message, the Boss issued/reads this
		// feedback now: advance the Boss cursor so it is not counted unread.
		return q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), msg.Seq, msg.CreatedAt)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Message{}, e
		}
		return shared.Message{}, internal(err)
	}
	msg = a.DecorateMessage(ctx, msg)
	a.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	return msg, nil
}

// rememberCompactFeedbackRoom records the room where the Boss issued /compact
// for agentID so the async completion feedback lands in the same room.
func (a *App) rememberCompactFeedbackRoom(agentID, roomID string) {
	agentID = strings.TrimSpace(agentID)
	roomID = strings.TrimSpace(roomID)
	if agentID == "" || roomID == "" {
		return
	}
	a.compactFeedbackMu.Lock()
	if a.compactFeedbackRooms == nil {
		a.compactFeedbackRooms = map[string]string{}
	}
	a.compactFeedbackRooms[agentID] = roomID
	a.compactFeedbackMu.Unlock()
}

func (a *App) compactFeedbackRoomFor(agentID string) string {
	a.compactFeedbackMu.Lock()
	defer a.compactFeedbackMu.Unlock()
	return a.compactFeedbackRooms[strings.TrimSpace(agentID)]
}
