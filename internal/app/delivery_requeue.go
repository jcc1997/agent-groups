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
			WithHint("only a terminal failed delivery can be requeued (deliveryId=" + row.ID + ", current status: " + row.Status + ")")
	}
	if row.FailureClass != deliveryFailureAbandoned.String() {
		return shared.Delivery{}, shared.Conflict("delivery is not a dead-letter").
			WithHint("failure class is " + row.FailureClass + "; deferred rows are retried automatically, so delivery_requeue only applies to abandoned deliveries (deliveryId=" + row.ID + ")")
	}
	if row.Seq <= 0 {
		return shared.Delivery{}, shared.Conflict("delivery has no seq").
			WithHint("this legacy delivery has no seq and cannot be requeued; send a new message in roomId=" + row.RoomID + " with room_say instead; nothing was changed")
	}
	agent, found, err := a.store.GetAgent(ctx, row.AgentID)
	if err != nil {
		return shared.Delivery{}, internal(err)
	}
	if !found {
		return shared.Delivery{}, mapNotFound("delivery target agent not found").
			WithHint("check agent_list for the target agent before requeueing; nothing was changed")
	}
	switch agent.Status {
	case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
		if agent.Status == shared.AgentArchived {
			return shared.Delivery{}, shared.Conflict("delivery target agent is " + agent.Status).
				WithHint("target agent " + agentDisplayName(agent.Name, agent.ID) + " (agentId=" + agent.ID + ") is archived and cannot be recovered: send a new message to another runnable agent in roomId=" + row.RoomID + " with room_say instead; nothing was changed")
		}
		return shared.Delivery{}, shared.Conflict("delivery target agent is " + agent.Status).
			WithHint("target agent " + agentDisplayName(agent.Name, agent.ID) + " (agentId=" + agent.ID + ") is " + agent.Status + ": recover it first with agent_continue {\"agentId\":\"" + agent.ID + "\"} or agent_restart {\"agentId\":\"" + agent.ID + "\"}, then retry delivery_requeue {\"deliveryId\":\"" + row.ID + "\"}; nothing was changed")
	}
	// The node checkpoint is the only proof that replaying the original seq will
	// not be deduped into a false "applied". Missing projection is unknown
	// (conservative: refuse), and lastAppliedSeq >= row.Seq means a later seq
	// was already applied on the node.
	proj, hasProjection := a.deliveryRequeueProjection(agent)
	if !hasProjection {
		return shared.Delivery{}, shared.Conflict("node checkpoint is unknown for the delivery target").
			WithHint("target agent " + agentDisplayName(agent.Name, agent.ID) + " (agentId=" + agent.ID + ") has no known node checkpoint yet: call node_list to confirm nodeId=" + agent.NodeID + " is online, then retry delivery_requeue {\"deliveryId\":\"" + row.ID + "\"}; or send a new message in roomId=" + row.RoomID + " with room_say instead; nothing was changed")
	}
	if row.Seq <= proj.LastAppliedSeq {
		return shared.Delivery{}, shared.Conflict(fmt.Sprintf("delivery seq %d is not ahead of the node checkpoint %d", row.Seq, proj.LastAppliedSeq)).
			WithHint(fmt.Sprintf("delivery seq %d was already passed for target agent %s (agentId=%s) on its node (last applied seq %d), so replaying it would not reach the agent; send a new message in roomId=%s with room_say instead; nothing was changed",
				row.Seq, agentDisplayName(agent.Name, agent.ID), agent.ID, proj.LastAppliedSeq, row.RoomID))
	}
	ids := parseDeliveryMessageIDs(row.MessageIDs)
	if len(ids) > 0 {
		msgs, missing := a.loadDeliveryMessages(ctx, ids)
		if missing || len(msgs) == 0 {
			return shared.Delivery{}, shared.Conflict("delivery messages are missing").
				WithHint("the original message rows for delivery " + row.ID + " are missing; send a new message in roomId=" + row.RoomID + " with room_say instead; nothing was changed")
		}
		if row.RoomID != "" && row.RoomID != "system" {
			siteRoomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, row.AgentID)
			if serr != nil {
				return shared.Delivery{}, internal(serr)
			}
			if ok {
				allowed := false
				viewer := Viewer{Agent: shared.Agent{ID: row.AgentID}, SiteRoomID: siteRoomID, SiteOK: true}
				for _, m := range msgs {
					decision, derr := a.inbox.Delivery(ctx, a.store, viewer, m)
					if derr != nil {
						return shared.Delivery{}, internal(derr)
					}
					if decision == DeliveryAllowed {
						allowed = true
						break
					}
				}
				if !allowed {
					siteTitle := ""
					if r, rfound, rerr := a.store.GetRoom(ctx, siteRoomID); rerr == nil && rfound {
						siteTitle = r.Title
					}
					deliveryTitle := ""
					if r, rfound, rerr := a.store.GetRoom(ctx, row.RoomID); rerr == nil && rfound {
						deliveryTitle = r.Title
					}
					if siteRoomID == row.RoomID {
						return shared.Delivery{}, shared.Conflict("delivery message is not addressed to the agent").
							WithHint(deliveryRequeueUnaddressedHint(agent, row.RoomID, deliveryTitle))
					}
					return shared.Delivery{}, shared.Conflict("delivery room is not the agent's current site").
						WithHint(deliveryRequeueSiteHint(agent, siteRoomID, siteTitle, row.RoomID, deliveryTitle, row.ID))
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
			WithHint("another actor changed delivery " + row.ID + ": retry delivery_requeue {\"deliveryId\":\"" + row.ID + "\"}; if it still fails, send a new message in roomId=" + row.RoomID + " with room_say instead")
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

// deliveryRoomLabel renders a room title and id for an action hint.
func deliveryRoomLabel(roomID, title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return "roomId=" + roomID
	}
	return title + " (roomId=" + roomID + ")"
}

// deliveryRequeueSiteHint explains why a requeue was rejected because the
// delivery room is not the target agent's current site and names who can fix
// it. Only CoS calls delivery_requeue and CoS cannot change its site: a Leader
// can call room_enter for itself, while a Niuma is fixed to its team room and
// must be reached with a new message.
func deliveryRequeueSiteHint(agent shared.Agent, siteRoomID, siteTitle, deliveryRoomID, deliveryTitle, deliveryID string) string {
	name := strings.TrimSpace(agent.Name)
	if name == "" {
		name = agent.ID
	}
	site := deliveryRoomLabel(siteRoomID, siteTitle)
	delivery := deliveryRoomLabel(deliveryRoomID, deliveryTitle)
	switch agent.Role {
	case shared.RoleLeader:
		return fmt.Sprintf("delivery_requeue rejected: target agent %s (agentId=%s, leader) is currently at site room %s, but this delivery room is %s. Have %s call room_enter {\"roomId\":\"%s\"} to return to the delivery room, then retry delivery_requeue {\"deliveryId\":\"%s\"}; or send a new message in roomId=%s with room_say instead. nothing was changed",
			name, agent.ID, site, delivery, name, deliveryRoomID, deliveryID, siteRoomID)
	case shared.RoleNiuma:
		return fmt.Sprintf("delivery_requeue rejected: target agent %s (agentId=%s, niuma) is fixed at its team room %s and cannot room_enter; delivery %s belongs to delivery room %s. Send a new message to %s in roomId=%s with room_say instead. nothing was changed",
			name, agent.ID, site, deliveryID, delivery, name, siteRoomID)
	default:
		return fmt.Sprintf("delivery_requeue rejected: target agent %s (agentId=%s) is currently at site room %s, but this delivery room is %s. Send a new message in roomId=%s with room_say instead. nothing was changed",
			name, agent.ID, site, delivery, siteRoomID)
	}
}

// deliveryRequeueUnaddressedHint covers the case where the target already
// sits in the delivery room but the message was not addressed to it (e.g. an
// office main message mentioning another niuma): room_enter cannot help.
func deliveryRequeueUnaddressedHint(agent shared.Agent, roomID, roomTitle string) string {
	name := strings.TrimSpace(agent.Name)
	if name == "" {
		name = agent.ID
	}
	room := deliveryRoomLabel(roomID, roomTitle)
	return fmt.Sprintf("delivery_requeue rejected: target agent %s (agentId=%s) is already in room %s, but this message is not addressed to it. Send a new message to %s in roomId=%s with room_say and mentions:[\"%s\"] (or have its Leader resend it); nothing was changed",
		name, agent.ID, room, name, roomID, agent.ID)
}
