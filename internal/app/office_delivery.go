package app

import (
	"context"
	"sort"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Office-to-leader delivery guarantee (req_20261218T113304_f38e3aaa).
//
// An office room is a leader's own shared team room: the leader and its niuma
// are its members (boss and secretary are never members). A niuma-authored
// message in that office — including a Handback with mentions=[] — is meant
// for that office's leader. The leader must therefore receive a delivery /
// wakeup even while its current site is elsewhere (leader room, meeting, ...).
//
// This is deliberately a narrow exception to the site gate:
//   - it applies only to messages in kind=office rooms authored by a niuma
//     member of that same room;
//   - it targets only that office's leader member (no site change, no added
//     members, no unrelated members/rooms);
//   - the ordinary site rule still applies to every other member and message;
//   - the recipient is queued once per message (fanout dedupes), so when the
//     leader is already sited in the office it does not double-deliver, and
//     dispatcher coalescing/dedupe/seq/ACK/replay semantics stay unchanged.
//
// The same predicate is used by fanout, flush-site filtering, hello/auto-drain
// replay and stale-row cancellation so a pending office delivery survives the
// leader moving elsewhere or reconnecting.
//
// Unflushed coalescing windows are covered too: on a site change the in-memory
// batch is taken before stale rows are cancelled; only office-leader messages
// are retained and merged with the new room's backlog (order/dedupe preserved)
// while old-site messages are dropped as before.
//
// Archived/stopped leaders still match structurally (membership rows remain);
// the existing terminal-delivery path then fails the row with the agent-status
// reason instead of sending/waking, consistent with ordinary room delivery.

// officeLeaderForNiumaMessage returns the leader of msg's office room iff msg
// was authored by a niuma member of that same open office room. It returns
// ("", false, err) for any other message. The decision is structural (room
// kind + membership + role), never mention- or text-based.
func (a *App) officeLeaderForNiumaMessage(ctx context.Context, q ports.Queries, msg shared.Message) (string, bool, error) {
	if msg.RoomID == "" || msg.AuthorID == "" {
		return "", false, nil
	}
	room, found, err := q.GetRoom(ctx, msg.RoomID)
	if err != nil {
		return "", false, err
	}
	if !found || room.Kind != shared.RoomOffice || room.Status == shared.RoomClosed {
		return "", false, nil
	}
	members, err := q.RoomAgentMembers(ctx, msg.RoomID)
	if err != nil {
		return "", false, err
	}
	authorIsNiuma := false
	leaderID := ""
	for _, m := range members {
		if m.AgentID == msg.AuthorID && m.Role == shared.RoleNiuma {
			authorIsNiuma = true
		}
		if m.Role == shared.RoleLeader && m.AgentID != "" && leaderID == "" {
			leaderID = m.AgentID
		}
	}
	if !authorIsNiuma || leaderID == "" || leaderID == msg.AuthorID {
		return "", false, nil
	}
	// Verify the persisted roles too (membership roles are immutable copies,
	// but guard against stale/hand-seeded rows and keep boss/secretary out).
	author, found, err := q.GetAgent(ctx, msg.AuthorID)
	if err != nil {
		return "", false, err
	}
	if !found || author.Role != shared.RoleNiuma {
		return "", false, nil
	}
	leader, found, err := q.GetAgent(ctx, leaderID)
	if err != nil {
		return "", false, err
	}
	if !found || leader.Role != shared.RoleLeader {
		return "", false, nil
	}
	return leaderID, true, nil
}

// isOfficeLeaderDelivery reports whether msg must be delivered to agentID
// under the office-leader guarantee regardless of agentID's current site.
func (a *App) isOfficeLeaderDelivery(ctx context.Context, q ports.Queries, agentID string, msg shared.Message) (bool, error) {
	if agentID == "" || msg.AuthorID == agentID {
		return false, nil
	}
	leaderID, ok, err := a.officeLeaderForNiumaMessage(ctx, q, msg)
	if err != nil || !ok {
		return false, err
	}
	return leaderID == agentID, nil
}

// deliveryRowOfficeLeader reports whether every message referenced by a
// pending/dispatched row is an office-leader delivery for agentID. Such rows
// stay valid across site changes and reconnect/replay even when row.RoomID is
// not the agent's current site; any row that cannot be verified is not kept.
func (a *App) deliveryRowOfficeLeader(ctx context.Context, agentID string, row shared.Delivery) bool {
	ids := parseDeliveryMessageIDs(row.MessageIDs)
	if len(ids) == 0 {
		return false
	}
	msgs, missing := a.loadDeliveryMessages(ctx, ids)
	if missing || len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		ok, err := a.isOfficeLeaderDelivery(ctx, a.store, agentID, m)
		if err != nil || !ok {
			return false
		}
	}
	return true
}

// splitDeliveryMessagesByRoom groups a coalesced batch spanning multiple rooms
// into per-room parts in first-seen room order, preserving each room's message
// order. A delivery row carries one roomID and is validated/cancelled/replayed
// as a room unit; keeping rows single-room means a leader site change cannot
// cancel a valid office-leader message together with a stale old-site message
// from the same coalescing window.
func splitDeliveryMessagesByRoom(msgs []shared.Message) [][]shared.Message {
	if len(msgs) < 2 {
		return [][]shared.Message{msgs}
	}
	order := make([]string, 0, 2)
	byRoom := make(map[string][]shared.Message, 2)
	for _, m := range msgs {
		if _, seen := byRoom[m.RoomID]; !seen {
			order = append(order, m.RoomID)
		}
		byRoom[m.RoomID] = append(byRoom[m.RoomID], m)
	}
	parts := make([][]shared.Message, 0, len(order))
	for _, roomID := range order {
		parts = append(parts, byRoom[roomID])
	}
	return parts
}

// retainedOfficeLeaderMessages filters an unflushed batch removed by a site
// change to the messages that remain deliverable under the office-leader
// guarantee. Stale old-site messages (and the batch's notices/system flags)
// are dropped as before; retained office-leader messages keep their original
// order. On a classification read error the message is kept so the flush-time
// site gate makes the final decision (dropping it if it is not office-leader
// deliverable after all), avoiding silent loss on a transient store error.
func (a *App) retainedOfficeLeaderMessages(ctx context.Context, agentID string, b *deliveryBatch) []shared.Message {
	if b == nil || len(b.messages) == 0 {
		return nil
	}
	kept := make([]shared.Message, 0, len(b.messages))
	for _, m := range b.messages {
		ok, err := a.isOfficeLeaderDelivery(ctx, a.store, agentID, m)
		if err != nil {
			a.log.Warn("office-leader retention check failed; deferring to site gate",
				"agentId", agentID, "messageId", m.ID, "error", err)
			kept = append(kept, m)
			continue
		}
		if ok {
			kept = append(kept, m)
		}
	}
	return kept
}

// queueSiteChangeMessages combines office-leader messages retained from a
// discarded in-memory batch with the new room's backlog. Retained messages
// were queued before the site change, so they stay ahead of newly queued
// backlog from another room (handback followed by a later recall ping). When
// the new room is the retained messages' own room, merge both lists by seq so
// an older unread message cannot land after a newer retained one; duplicate
// message ids are queued once.
//
// Caveat (recorded follow-up): the same-room merge sorts by top-level Seq,
// while replies carry per-thread Seq (and backlog here is top-level only). A
// retained threaded reply can therefore order relative to top-level backlog by
// raw Seq when both are retained; no message is lost or duplicated. Strict
// cross-thread ordering would need a thread-aware key.
func queueSiteChangeMessages(roomID string, retained, backlog []shared.Message) []shared.Message {
	if len(retained) == 0 {
		return backlog
	}
	if len(backlog) == 0 {
		return dedupeSiteChangeMessages(retained)
	}
	sameRoom := true
	for _, m := range retained {
		if m.RoomID != roomID {
			sameRoom = false
			break
		}
	}
	combined := make([]shared.Message, 0, len(retained)+len(backlog))
	combined = append(combined, retained...)
	combined = append(combined, backlog...)
	if sameRoom {
		sort.SliceStable(combined, func(i, j int) bool { return combined[i].Seq < combined[j].Seq })
	}
	return dedupeSiteChangeMessages(combined)
}

func dedupeSiteChangeMessages(msgs []shared.Message) []shared.Message {
	seen := make(map[string]bool, len(msgs))
	out := make([]shared.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.ID != "" && seen[m.ID] {
			continue
		}
		if m.ID != "" {
			seen[m.ID] = true
		}
		out = append(out, m)
	}
	return out
}
