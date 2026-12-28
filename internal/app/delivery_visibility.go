package app

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// deliveryFailureHint is the sender-facing recovery hint on delivery.failed
// notices. Recovery follows the management chain: the recipient's manager
// restores/wakes it, or the operator starts it and the sender resends. Only
// tools that actually exist are named; the platform never auto-restarts,
// auto-reassigns, or replays old messages.
const deliveryFailureHint = "消息未丢弃，仍在房间记录中；接收方未送达时由它的管理者恢复/唤醒（Leader 对名下 Niuma 用 worker_start/worker_continue，CoS 对 Leader 用 agent_start/agent_continue），或由操作者在界面启动接收方后由发送方重发（也可把工作改派给其他可运行的 niuma）；接收方恢复后 CoS 可用 delivery_requeue 手动重投；平台不会自动重启或自动改派，也不会自动重放旧消息。"

// Delivery failure visibility (H2 req_20261219T103151_eb8491ec).
//
// When a room delivery row fails terminally (target stopped/error/archived/
// missing, runtime/config error), the failure used to be visible only as a
// failed delivery row + SSE toast. The agent sender (e.g. a leader whose
// office message @Fast-Diana'd a stopped niuma) never learned that the
// message did not arrive. notifyDeliveryFailure records the failure where the
// sender can actually see it:
//   - a durable Notice (kind "delivery.failed") for each agent author of the
//     undelivered messages (other than the target), naming who did not
//     receive (agentId/agentName/agentStatus) and why (error), with a hint to
//     start/wake or reassign and the explicit note that nothing was
//     auto-restarted or auto-reassigned;
//   - one audit row (action "delivery.failed", target = recipient agent id)
//     with senderIds/notifiedSenderIds/noticeIds/roomId/messageIds/agentName/
//     agentStatus/error;
//   - a structured WARN log with the same who/why fields.
//
// It only adds visibility: message rows, delivery rows/cursors, fanout and
// replay semantics are unchanged. Message authors that are not agents (boss
// authored -> SSE delivery.failed toast + audit; system) get no inbox notice.
// If the sender itself is stopped, the notice stays durable pending and is
// delivered on its next start/replay.
func (a *App) notifyDeliveryFailure(ctx context.Context, row shared.Delivery, reason string) {
	ids := parseDeliveryMessageIDs(row.MessageIDs)
	if len(ids) == 0 {
		return
	}
	msgs, missing := a.loadDeliveryMessages(ctx, ids)
	if len(msgs) == 0 {
		return
	}

	targetName := row.AgentID
	targetStatus := "missing"
	if target, found, err := a.store.GetAgent(ctx, row.AgentID); err == nil && found {
		targetName = target.Name
		targetStatus = target.Status
	}

	// Attribute the failure to the agent author(s) of the undelivered
	// messages in first-seen order. No @Name parsing: the recipient is the
	// delivery row's target and the sender is the stored message author.
	senders := make([]shared.Agent, 0, 2)
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.AuthorID == "" || m.AuthorID == row.AgentID || m.AuthorID == shared.BossMemberID || m.AuthorID == shared.AuthorSystem || seen[m.AuthorID] {
			continue
		}
		ag, found, err := a.store.GetAgent(ctx, m.AuthorID)
		if err != nil || !found {
			continue
		}
		if ag.Role != shared.RoleLeader && ag.Role != shared.RoleNiuma && ag.Role != shared.RoleCoS {
			continue
		}
		seen[m.AuthorID] = true
		senders = append(senders, ag)
	}

	messageIDs := make([]string, 0, len(msgs))
	for _, m := range msgs {
		messageIDs = append(messageIDs, m.ID)
	}
	senderIDs := make([]string, 0, len(senders))
	notifiedIDs := make([]string, 0, len(senders))
	noticeIDs := make([]string, 0, len(senders))
	for _, sender := range senders {
		senderIDs = append(senderIDs, sender.ID)
		payload := map[string]any{
			"deliveryId":   row.ID,
			"roomId":       row.RoomID,
			"agentId":      row.AgentID,
			"agentName":    targetName,
			"agentStatus":  targetStatus,
			"error":        reason,
			"messageIds":   messageIDs,
			"message":      targetName + " (" + row.AgentID + ") 未收到消息：" + reason,
			"hint":         deliveryFailureHint,
			"autoRestart":  false,
			"autoReassign": false,
		}
		raw, _ := json.Marshal(payload)
		notice := shared.Notice{
			ID:        id.New("not"),
			AgentID:   sender.ID,
			Kind:      "delivery.failed",
			Payload:   raw,
			Priority:  0,
			Status:    shared.NoticePending,
			CreatedAt: nowString(),
		}
		if err := a.store.InsertNotice(ctx, notice); err != nil {
			a.log.Warn("delivery failure notice insert failed",
				"deliveryId", row.ID, "agentId", row.AgentID, "senderId", sender.ID, "error", err)
			continue
		}
		noticeIDs = append(noticeIDs, notice.ID)
		notifiedIDs = append(notifiedIDs, sender.ID)
		if a.dispatcher != nil {
			a.dispatcher.enqueueNotices(sender.ID)
		}
	}

	actorID := shared.BossMemberID
	if len(senders) > 0 {
		actorID = senders[0].ID
	}
	detail := map[string]any{
		"deliveryId":        row.ID,
		"roomId":            row.RoomID,
		"agentId":           row.AgentID,
		"agentName":         targetName,
		"agentStatus":       targetStatus,
		"error":             reason,
		"messageIds":        messageIDs,
		"senderIds":         senderIDs,
		"notifiedSenderIds": notifiedIDs,
		"noticeIds":         noticeIDs,
		"messagesMissing":   missing,
		"autoRestart":       false,
		"autoReassign":      false,
	}
	if err := a.auditWith(ctx, a.store, actorID, "delivery.failed", row.AgentID, row.RoomID, msgs[0].ID, detail); err != nil {
		a.log.Warn("delivery failure audit write failed", "deliveryId", row.ID, "agentId", row.AgentID, "error", err)
	}
	a.log.Warn("delivery failed: failure visible to sender(s) in notice inbox + audit",
		"deliveryId", row.ID, "roomId", row.RoomID, "agentId", row.AgentID, "agentName", targetName,
		"agentStatus", targetStatus, "error", reason, "senderIds", senderIDs, "noticeIds", noticeIDs,
		"autoRestart", false, "autoReassign", false)
}
