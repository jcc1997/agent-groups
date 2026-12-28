package app

import (
	"context"
	"fmt"
	"strings"

	"agent-groups/internal/domain/shared"
)

// RequeueDelivery manually re-queues one failed delivery row (F2 I1/I4,
// req_20261220T034101_2ece041d). It keeps the original row id, seq and
// message_ids, so Node requestId dedupe and the per-agent ordering stay valid;
// only the retry budget is renewed (attempts/failure class/last error reset,
// requeued_at starts a fresh age window).
//
// It refuses to requeue when the node checkpoint (lastAppliedSeq) is unknown or
// already at/above the row's seq: replaying that seq would be deduped by the
// Node and falsely settled applied without the original message ever being
// delivered. In that case the dead-letter row is left untouched and the caller
// is told to resend a new message.
//
// Every precondition is checked before the single atomic UPDATE, so a rejected
// requeue has no side effects: no status, delivery, cursor, notice or audit
// change.
func (a *App) RequeueDelivery(ctx context.Context, actorID, deliveryID, reason string) (shared.Delivery, error) {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return shared.Delivery{}, shared.BadArg("deliveryId is required")
	}
	row, found, err := a.store.GetDelivery(ctx, deliveryID)
	if err != nil {
		return shared.Delivery{}, internal(err)
	}
	if !found {
		return shared.Delivery{}, mapNotFound("delivery not found")
	}
	if row.Status != shared.DeliveryFailed {
		return shared.Delivery{}, shared.Conflict("delivery is not failed").
			WithHint("only a terminal failed delivery can be requeued (current status: " + row.Status + ")")
	}
	if row.FailureClass != deliveryFailureAbandoned.String() {
		return shared.Delivery{}, shared.Conflict("delivery is not a dead-letter").
			WithHint("failure class is " + row.FailureClass + "; deferred rows are re-offered by backlog automatically")
	}
	if row.Seq <= 0 {
		return shared.Delivery{}, shared.Conflict("delivery has no seq").
			WithHint("legacy seq-less rows cannot be requeued safely; resend the message instead")
	}
	agent, found, err := a.store.GetAgent(ctx, row.AgentID)
	if err != nil {
		return shared.Delivery{}, internal(err)
	}
	if !found {
		return shared.Delivery{}, mapNotFound("delivery target agent not found")
	}
	switch agent.Status {
	case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
		return shared.Delivery{}, shared.Conflict("delivery target agent is " + agent.Status).
			WithHint("start or recover the agent first; requeue only while it is runnable")
	}
	// The node checkpoint is the only proof that replaying the original seq will
	// not be deduped into a false "applied". Missing projection is unknown
	// (conservative: refuse), and lastAppliedSeq >= row.Seq means a later seq
	// was already applied on the node.
	proj, hasProjection := a.deliveryRequeueProjection(agent)
	if !hasProjection {
		return shared.Delivery{}, shared.Conflict("node checkpoint is unknown for the delivery target").
			WithHint("wait for the node snapshot/projection before requeuing, or send a new message instead; nothing was changed")
	}
	if row.Seq <= proj.LastAppliedSeq {
		return shared.Delivery{}, shared.Conflict(fmt.Sprintf("delivery seq %d is not ahead of the node checkpoint %d", row.Seq, proj.LastAppliedSeq)).
			WithHint("replaying the original seq would be deduped by the node and falsely marked applied; send a new message instead")
	}
	ids := parseDeliveryMessageIDs(row.MessageIDs)
	if len(ids) > 0 {
		msgs, missing := a.loadDeliveryMessages(ctx, ids)
		if missing || len(msgs) == 0 {
			return shared.Delivery{}, shared.Conflict("delivery messages are missing").
				WithHint("the envelope cannot be rebuilt; nothing was changed")
		}
		if row.RoomID != "" && row.RoomID != "system" {
			siteRoomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, row.AgentID)
			if serr != nil {
				return shared.Delivery{}, internal(serr)
			}
			if ok {
				allowed := false
				for _, m := range msgs {
					deliverable, derr := a.messageDeliverableTo(ctx, a.store, row.AgentID, m, siteRoomID, true)
					if derr != nil {
						return shared.Delivery{}, internal(derr)
					}
					if deliverable {
						allowed = true
						break
					}
				}
				if !allowed {
					return shared.Delivery{}, shared.Conflict("delivery room is not the agent's current site").
						WithHint("enter the delivery room first; nothing was changed")
				}
			}
		}
	}

	updated, err := a.store.RequeueDelivery(ctx, row.ID)
	if err != nil {
		return shared.Delivery{}, internal(err)
	}
	if !updated {
		return shared.Delivery{}, shared.Conflict("delivery is no longer failed").
			WithHint("another actor changed it; re-read the row before retrying")
	}
	// A manual requeue revives the row, so any cancellation marker for it is
	// consumed and must not make replay skip the requeued delivery.
	a.clearDeliveryCancelled(row.ID)
	fresh, found, err := a.store.GetDelivery(ctx, row.ID)
	if err != nil || !found {
		fresh = row
		fresh.Status = shared.DeliveryPending
		fresh.FailureClass = ""
		fresh.LastError = ""
		fresh.Attempts = 0
		fresh.RequeuedAt = nowString()
	}
	a.audit(ctx, a.store, actorID, "delivery.requeued_manual", row.AgentID, map[string]any{
		"deliveryId":           row.ID,
		"seq":                  row.Seq,
		"roomId":               row.RoomID,
		"messageIds":           ids,
		"previousStatus":       row.Status,
		"previousFailureClass": row.FailureClass,
		"previousLastError":    row.LastError,
		"reason":               strings.TrimSpace(reason),
	})
	a.notePendingDelivery(row.AgentID)
	a.kickPendingDrain(row.AgentID)
	return fresh, nil
}

// deliveryRequeueProjection returns the target agent's node checkpoint
// projection. A projection for a different node (agent moved) is treated as
// unknown so requeue fails closed.
func (a *App) deliveryRequeueProjection(agent shared.Agent) (nodeAgentProjection, bool) {
	if a.broker == nil {
		return nodeAgentProjection{}, false
	}
	proj, ok := a.broker.agentProjection(agent.ID)
	if !ok {
		return nodeAgentProjection{}, false
	}
	if proj.NodeID != "" && agent.NodeID != "" && proj.NodeID != agent.NodeID {
		return nodeAgentProjection{}, false
	}
	return proj, true
}
