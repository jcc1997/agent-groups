package app

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// deliveryFailureHint is the sender-facing hint on delivery.failed notices.
// It keeps only the event facts (the message was not dropped; the platform
// does not auto-restart, auto-reassign or replay old messages) plus a short
// skill reference; the recovery steps (tools, permissions, no skipping
// levels) live in the role prompts and skills, not here.
const deliveryFailureHint = "消息未丢弃，仍在房间记录中；平台不会自动重启、改派或重放旧消息。按管理链和你的 skill 处理（Leader 见 lead-niuma，CoS 见 talk-to-leaders；Niuma 找自己的 Leader）。"

// deliveryFailureFields is the additive, sender-facing description of one
// terminal delivery failure (#93 T1), shared by the durable notice, the SSE
// delivery.failed event and the audit row so every surface can link the failed
// message(s) to the failure:
//   - messageId / messageIds: which message(s) did not arrive;
//   - roomId (+ threadRootId when the failed message was a thread reply);
//   - agentId / agentName / agentStatus / role: who did not receive and their
//     current state (stopped/error/archived/missing...);
//   - error / reason + failureClass + hint: why it failed and the actionable
//     next step. autoRestart/autoReassign stay false: the platform never
//     restarts, reassigns or replays on its own.
func deliveryFailureFields(row shared.Delivery, messageIDs []string, targetName, targetStatus, role, reason string) map[string]any {
	if messageIDs == nil {
		messageIDs = []string{}
	}
	first := ""
	if len(messageIDs) > 0 {
		first = messageIDs[0]
	}
	out := map[string]any{
		"deliveryId":   row.ID,
		"messageId":    first,
		"messageIds":   messageIDs,
		"roomId":       row.RoomID,
		"agentId":      row.AgentID,
		"agentName":    targetName,
		"agentStatus":  targetStatus,
		"error":        reason,
		"reason":       reason,
		"hint":         deliveryFailureHint,
		"autoRestart":  false,
		"autoReassign": false,
	}
	if row.ThreadRootID != "" {
		out["threadRootId"] = row.ThreadRootID
	}
	if row.FailureClass != "" {
		out["failureClass"] = row.FailureClass
	}
	if role != "" {
		out["role"] = role
	}
	return out
}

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
//
// It returns the shared failure fields (deliveryFailureFields) so the caller
// can publish the same additive payload on the delivery.failed SSE event
// (#93 T1); the returned map is never nil.
func (a *App) notifyDeliveryFailure(ctx context.Context, row shared.Delivery, reason string) map[string]any {
	ids := parseDeliveryMessageIDs(row.MessageIDs)
	targetName := row.AgentID
	targetStatus := "missing"
	targetRole := ""
	if target, found, err := a.store.GetAgent(ctx, row.AgentID); err == nil && found {
		targetName = target.Name
		targetStatus = target.Status
		targetRole = target.Role
	}
	fields := deliveryFailureFields(row, ids, targetName, targetStatus, targetRole, reason)
	if len(ids) == 0 {
		return fields
	}
	msgs, missing := a.loadDeliveryMessages(ctx, ids)
	if len(msgs) == 0 {
		return fields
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
	fields = deliveryFailureFields(row, messageIDs, targetName, targetStatus, targetRole, reason)
	senderIDs := make([]string, 0, len(senders))
	notifiedIDs := make([]string, 0, len(senders))
	noticeIDs := make([]string, 0, len(senders))
	for _, sender := range senders {
		senderIDs = append(senderIDs, sender.ID)
		payload := make(map[string]any, len(fields)+1)
		for k, v := range fields {
			payload[k] = v
		}
		payload["message"] = targetName + " (" + row.AgentID + ") 未收到消息：" + reason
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
	detail := make(map[string]any, len(fields)+4)
	for k, v := range fields {
		detail[k] = v
	}
	detail["senderIds"] = senderIDs
	detail["notifiedSenderIds"] = notifiedIDs
	detail["noticeIds"] = noticeIDs
	detail["messagesMissing"] = missing
	if err := a.auditWith(ctx, a.store, actorID, "delivery.failed", row.AgentID, row.RoomID, msgs[0].ID, detail); err != nil {
		a.log.Warn("delivery failure audit write failed", "deliveryId", row.ID, "agentId", row.AgentID, "error", err)
	}
	a.log.Warn("delivery failed: failure visible to sender(s) in notice inbox + audit",
		"deliveryId", row.ID, "roomId", row.RoomID, "agentId", row.AgentID, "agentName", targetName,
		"agentStatus", targetStatus, "error", reason, "senderIds", senderIDs, "noticeIds", noticeIDs,
		"autoRestart", false, "autoReassign", false)
	return fields
}
