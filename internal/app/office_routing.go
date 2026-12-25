package app

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// officeMemberRoles snapshots the agent members of one office room.
type officeMemberRoles struct {
	leaderID string
	roles    map[string]string
	niuma    map[string]bool
}

func (a *App) loadOfficeMemberRoles(ctx context.Context, q ports.Queries, roomID string) (officeMemberRoles, error) {
	members, err := q.RoomAgentMembers(ctx, roomID)
	if err != nil {
		return officeMemberRoles{}, err
	}
	out := officeMemberRoles{roles: map[string]string{}, niuma: map[string]bool{}}
	for _, m := range members {
		if m.AgentID == "" {
			continue
		}
		out.roles[m.AgentID] = m.Role
		if m.Role == shared.RoleLeader && out.leaderID == "" {
			out.leaderID = m.AgentID
		}
		if m.Role == shared.RoleNiuma {
			out.niuma[m.AgentID] = true
		}
	}
	return out, nil
}

func mentionsSet(raw json.RawMessage) map[string]bool {
	if len(raw) == 0 {
		return nil
	}
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil {
		return nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

// officeRoutableAuthor reports whether the author is a member of the office
// room with a role the PRD 4.4 routing table covers (leader or niuma), or the
// message is Boss speaking through the CoS identity (BossAuthored). Other
// authors (boss/cos/system legacy paths) keep the pre-thread site behavior.
func officeRoutableAuthor(roles officeMemberRoles, msg shared.Message) bool {
	if msg.BossAuthored {
		return true
	}
	role, ok := roles.roles[msg.AuthorID]
	return ok && (role == shared.RoleLeader || role == shared.RoleNiuma)
}

// officeMessageAddressedToRole applies the PRD 4.4 table to one office member.
// The author never receives its own message. The leader receives every
// niuma-authored message (main or thread, regardless of site). A niuma
// receives thread replies for threads it participates in, main messages sent
// to it (@ mentioned, or all niuma when the leader mentions nobody), and the
// root message of a thread it participates in (thread context).
func (a *App) officeMessageAddressedToRole(ctx context.Context, q ports.Queries, roles officeMemberRoles, agentID string, msg shared.Message) (bool, error) {
	if agentID == "" || agentID == msg.AuthorID {
		return false, nil
	}
	role, member := roles.roles[agentID]
	if !member {
		return false, nil
	}
	mentions := mentionsSet(msg.Mentions)
	if msg.BossAuthored {
		// Boss speaking as CoS in a team room: no explicit @ defaults to the
		// Leader (stored in mentions), so it reaches only the Leader; explicit
		// mentions reach only those members. Thread replies follow the T2
		// participation rule (Leader + thread followers).
		switch role {
		case shared.RoleLeader:
			if msg.ThreadRootID != "" {
				return true, nil
			}
			return mentions[agentID], nil
		case shared.RoleNiuma:
			if msg.ThreadRootID != "" {
				return q.IsThreadFollower(ctx, msg.ThreadRootID, agentID)
			}
			if follower, err := q.IsThreadFollower(ctx, msg.ID, agentID); err != nil || follower {
				return follower, err
			}
			return mentions[agentID], nil
		}
		return false, nil
	}
	if role == shared.RoleLeader {
		authorRole, ok := roles.roles[msg.AuthorID]
		return ok && authorRole == shared.RoleNiuma, nil
	}
	if role != shared.RoleNiuma {
		return false, nil
	}
	if msg.ThreadRootID != "" {
		return q.IsThreadFollower(ctx, msg.ThreadRootID, agentID)
	}
	// A thread participant sees the root message as thread context, even when
	// the root itself did not @ it (matched by the mid-thread invite flow).
	if follower, err := q.IsThreadFollower(ctx, msg.ID, agentID); err != nil || follower {
		return follower, err
	}
	authorRole, hasAuthor := roles.roles[msg.AuthorID]
	if !hasAuthor {
		return false, nil
	}
	switch authorRole {
	case shared.RoleLeader:
		if len(mentions) == 0 {
			return true, nil // Leader main without @: every niuma
		}
		return mentions[agentID], nil
	case shared.RoleNiuma:
		// Niuma main: only explicitly mentioned niuma (leader is handled above).
		return mentions[agentID], nil
	}
	return false, nil
}

// officeRoomRoutability returns the office member roles and whether msg's
// author is covered by the office routing table.
func (a *App) officeRoomRoutability(ctx context.Context, q ports.Queries, msg shared.Message) (roles officeMemberRoles, office bool, routable bool, err error) {
	room, found, err := q.GetRoom(ctx, msg.RoomID)
	if err != nil || !found || room.Kind != shared.RoomOffice || room.Status == shared.RoomClosed {
		return officeMemberRoles{}, false, false, err
	}
	roles, err = a.loadOfficeMemberRoles(ctx, q, room.ID)
	if err != nil {
		return officeMemberRoles{}, true, false, err
	}
	return roles, true, officeRoutableAuthor(roles, msg), nil
}

// isOfficeMessageDelivery reports whether msg is an office-routed message
// addressed to agentID (author excluded). Used by every delivery gate so the
// only office messages let through are the ones meant for that agent.
func (a *App) isOfficeMessageDelivery(ctx context.Context, q ports.Queries, agentID string, msg shared.Message) (bool, error) {
	roles, office, routable, err := a.officeRoomRoutability(ctx, q, msg)
	if err != nil || !office || !routable {
		return false, err
	}
	return a.officeMessageAddressedToRole(ctx, q, roles, agentID, msg)
}

// messageDeliverableTo enforces the per-agent delivery predicate:
//   - office-routed messages: only when addressed to agentID (any site);
//   - legacy office fallback authors and non-office rooms: the room must be
//     the agent's current site (pre-existing site rule).
func (a *App) messageDeliverableTo(ctx context.Context, q ports.Queries, agentID string, msg shared.Message, siteRoomID string, siteOK bool) (bool, error) {
	roles, office, routable, err := a.officeRoomRoutability(ctx, q, msg)
	if err != nil {
		return false, err
	}
	if office && routable {
		return a.officeMessageAddressedToRole(ctx, q, roles, agentID, msg)
	}
	return siteOK && msg.RoomID == siteRoomID, nil
}

// messageVisibleIgnoringSite is the backlog/resolved-walk visibility predicate
// (no site check): office-routed messages are visible only when addressed to
// agentID; everything else stays visible as before.
func (a *App) messageVisibleIgnoringSite(ctx context.Context, q ports.Queries, agentID string, msg shared.Message) (bool, error) {
	if msg.AuthorID == agentID {
		if !msg.BossAuthored {
			return false, nil
		}
		// Boss-as-CoS messages carry AuthorID=CoS, but the CoS itself still
		// sees them as non-own/visible (Boss spoke, not CoS). Match
		// messageUnreadForAgent's own-BossAuthored exception.
		ag, found, err := q.GetAgent(ctx, agentID)
		if err != nil {
			return false, err
		}
		return found && ag.Role == shared.RoleCoS, nil
	}
	roles, office, routable, err := a.officeRoomRoutability(ctx, q, msg)
	if err != nil || !office || !routable {
		return err == nil, err
	}
	return a.officeMessageAddressedToRole(ctx, q, roles, agentID, msg)
}

// agentReadCursors is one agent's unified read position in one room: the room
// cursor (room:<id>), the main-conversation cursor (main:<id>, covering
// messages with ThreadRootID == "") and lazy thread cursors (thread:<rootId>).
// A message is read when its seq is at or before the room cursor; a main
// message is also read at or before the main cursor; a thread message
// (including being that thread's root) is also read at or before its thread
// cursor. Callers still exclude the agent's own messages from unread.
type agentReadCursors struct {
	q            ports.Queries
	agentID      string
	roomID       string
	roomCursor   int64
	mainCursor   int64
	threadCursor map[string]int64
}

func (a *App) loadAgentReadCursors(ctx context.Context, q ports.Queries, agentID, roomID string) (*agentReadCursors, error) {
	cursor, err := q.CursorGet(ctx, agentID, rooms.RoomScope(roomID))
	if err != nil {
		return nil, err
	}
	mainCursor, err := q.CursorGet(ctx, agentID, rooms.MainScope(roomID))
	if err != nil {
		return nil, err
	}
	return &agentReadCursors{
		q: q, agentID: agentID, roomID: roomID, roomCursor: cursor, mainCursor: mainCursor,
		threadCursor: map[string]int64{},
	}, nil
}

func (r *agentReadCursors) threadCursorFor(ctx context.Context, rootID string) (int64, error) {
	if rootID == "" {
		return 0, nil
	}
	if cursor, ok := r.threadCursor[rootID]; ok {
		return cursor, nil
	}
	cursor, err := r.q.CursorGet(ctx, r.agentID, rooms.ThreadScope(rootID))
	if err != nil {
		return 0, err
	}
	r.threadCursor[rootID] = cursor
	return cursor, nil
}

// isRead applies the unified read predicate: seq <= room cursor; main-timeline
// messages (ThreadRootID == "") also read at seq <= the main cursor; and a
// thread message (reply keyed by ThreadRootID, top-level root keyed by its own
// id) is read at seq <= its thread cursor.
func (r *agentReadCursors) isRead(ctx context.Context, msg shared.Message) (bool, error) {
	if msg.Seq <= r.roomCursor {
		return true, nil
	}
	if msg.ThreadRootID == "" && msg.Seq <= r.mainCursor {
		return true, nil
	}
	rootID := msg.ThreadRootID
	if rootID == "" {
		rootID = msg.ID
	}
	cursor, err := r.threadCursorFor(ctx, rootID)
	if err != nil {
		return false, err
	}
	return msg.Seq <= cursor, nil
}

// messageUnreadForAgent is the unified unread predicate shared by room_read,
// unread counts and the room_say caught-up gate. floor is the caller's
// effective room floor (e.g. max(afterSeq, room cursor) or the resolved
// watermark); own messages are never unread.
func (a *App) messageUnreadForAgent(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, msg shared.Message, read *agentReadCursors, floor int64) (bool, error) {
	// Boss-as-CoS messages carry AuthorID=CoS so team members see CoS, but the
	// CoS itself still has to see them as unread/notice-worthy (Boss spoke, not
	// CoS). Only ordinary CoS-authored messages stay excluded as own.
	own := msg.AuthorID == agent.ID && !(msg.BossAuthored && agent.Role == shared.RoleCoS)
	if msg.Seq <= floor || own {
		return false, nil
	}
	if read != nil {
		alreadyRead, err := read.isRead(ctx, msg)
		if err != nil || alreadyRead {
			return false, err
		}
	}
	return a.readVisibleForAgent(ctx, q, room, agent, msg)
}

// messageUnreadIgnoringSite is the unified unread predicate for backlog
// paths that ignore the current-site check but keep office visibility via
// messageVisibleIgnoringSite. Room/thread cursors and own-message exclusion
// match messageUnreadForAgent.
func (a *App) messageUnreadIgnoringSite(ctx context.Context, q ports.Queries, agentID string, msg shared.Message, read *agentReadCursors, floor int64) (bool, error) {
	if msg.Seq <= floor || (msg.AuthorID == agentID && !msg.BossAuthored) {
		return false, nil
	}
	if read != nil {
		alreadyRead, err := read.isRead(ctx, msg)
		if err != nil || alreadyRead {
			return false, err
		}
	}
	return a.messageVisibleIgnoringSite(ctx, q, agentID, msg)
}

// hasUnreadVisibleAfter reports whether the agent has an unread visible message
// after afterSeq under the unified read predicate. afterSeq is the gate floor
// (for room_say, max(cursor, resolved watermark)); an office niuma only sees
// addressed main messages and threads it participates in through
// readVisibleForAgent, so unrelated threads never block the gate.
func (a *App) hasUnreadVisibleAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, afterSeq int64) (bool, error) {
	read, err := a.loadAgentReadCursors(ctx, q, agent.ID, room.ID)
	if err != nil {
		return false, err
	}
	floor := afterSeq
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	after := floor
	for {
		msgs, err := q.RoomMessagesAfter(ctx, room.ID, after, 500)
		if err != nil {
			return false, err
		}
		if len(msgs) == 0 {
			return false, nil
		}
		for _, m := range msgs {
			unread, uerr := a.messageUnreadForAgent(ctx, q, room, agent, m, read, floor)
			if uerr != nil {
				return false, uerr
			}
			if unread {
				return true, nil
			}
		}
		after = msgs[len(msgs)-1].Seq
		if len(msgs) < 500 {
			return false, nil
		}
	}
}

// readVisibleForAgent filters default room_read results: office niuma see
// main messages addressed to them, threads they participate in, and their own
// messages; office leaders/others see the room timeline as before.
func (a *App) readVisibleForAgent(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, msg shared.Message) (bool, error) {
	if room.Kind != shared.RoomOffice {
		return true, nil
	}
	roles, err := a.loadOfficeMemberRoles(ctx, q, room.ID)
	if err != nil {
		return false, err
	}
	role := roles.roles[agent.ID]
	if role != shared.RoleNiuma {
		return true, nil
	}
	if msg.AuthorID == agent.ID {
		return true, nil
	}
	return a.officeMessageAddressedToRole(ctx, q, roles, agent.ID, msg)
}

// unreadCountForAgent counts unread messages visible to the agent using the
// unified read predicate: room cursor or thread cursor marks a message read,
// own messages are excluded, and office routing keeps unrelated threads and
// unaddressed main messages out of the count.
func (a *App) unreadCountForAgent(ctx context.Context, q ports.Queries, agentID, roomID string) int {
	read, err := a.loadAgentReadCursors(ctx, q, agentID, roomID)
	if err != nil {
		return 0
	}
	room, found, err := q.GetRoom(ctx, roomID)
	if err != nil || !found {
		return 0
	}
	agent, found, err := q.GetAgent(ctx, agentID)
	if err != nil || !found {
		return 0
	}
	count := 0
	after := read.roomCursor
	for {
		msgs, merr := q.RoomMessagesAfter(ctx, room.ID, after, 500)
		if merr != nil || len(msgs) == 0 {
			break
		}
		for _, m := range msgs {
			unread, uerr := a.messageUnreadForAgent(ctx, q, room, agent, m, read, read.roomCursor)
			if uerr != nil {
				return count
			}
			if unread {
				count++
			}
		}
		after = msgs[len(msgs)-1].Seq
		if len(msgs) < 500 {
			break
		}
	}
	return count
}

// roomScope mirrors rooms.RoomScope without importing rooms here.
func roomScope(roomID string) string { return "room:" + roomID }

// visibleMessagesAfter pages room messages (main + thread replies) and returns
// up to limit unread entries visible to agent under the unified read
// predicate (room cursor, thread cursors, own messages, office visibility).
func (a *App) visibleMessagesAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, afterSeq int64, limit int) ([]shared.Message, error) {
	read, err := a.loadAgentReadCursors(ctx, q, agent.ID, room.ID)
	if err != nil {
		return nil, err
	}
	floor := afterSeq
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	out := make([]shared.Message, 0, limit)
	after := floor
	for len(out) < limit {
		page, err := q.RoomMessagesAfter(ctx, room.ID, after, 200)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			unread, uerr := a.messageUnreadForAgent(ctx, q, room, agent, m, read, floor)
			if uerr != nil {
				return nil, uerr
			}
			if unread {
				out = append(out, m)
				if len(out) >= limit {
					return out, nil
				}
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < 200 {
			break
		}
	}
	return out, nil
}

// visibleHistoryMessagesAfter returns visible messages after afterSeq for an
// explicit afterSeq room_read history view. It deliberately does not apply the
// read predicate (history may include already-read or own messages); the
// caller only advances the room cursor monotonically to the max returned seq.
func (a *App) visibleHistoryMessagesAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, afterSeq int64, limit int) ([]shared.Message, error) {
	out := make([]shared.Message, 0, limit)
	after := afterSeq
	for len(out) < limit {
		page, err := q.RoomMessagesAfter(ctx, room.ID, after, 200)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			ok, oerr := a.readVisibleForAgent(ctx, q, room, agent, m)
			if oerr != nil {
				return nil, oerr
			}
			if ok {
				out = append(out, m)
				if len(out) >= limit {
					return out, nil
				}
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < 200 {
			break
		}
	}
	return out, nil
}

// explicitThreadVisibleForAgent applies the normal read visibility check for
// an explicitly selected thread. A non-participant office niuma may explicitly
// name a thread and read it without becoming a follower (PRD 4.4), so that
// single denial is overridden; every other denial stays hidden.
func (a *App) explicitThreadVisibleForAgent(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, msg shared.Message) (bool, error) {
	visible, err := a.readVisibleForAgent(ctx, q, room, agent, msg)
	if err != nil || visible {
		return visible, err
	}
	if room.Kind == shared.RoomOffice && agent.Role == shared.RoleNiuma {
		return true, nil
	}
	return false, nil
}

// threadMessagesAfter returns the explicitly selected thread's root plus its
// replies in ascending room-global seq after afterSeq (thread-internal
// afterSeq), capped at limit. Callers already verified room membership; the
// explicit thread selection grants a non-participant niuma read access without
// adding it as a thread follower.
func (a *App) threadMessagesAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, root shared.Message, afterSeq int64, limit int) ([]shared.Message, error) {
	out := make([]shared.Message, 0, limit)
	if root.Seq > afterSeq {
		visible, err := a.explicitThreadVisibleForAgent(ctx, q, room, agent, root)
		if err != nil {
			return nil, err
		}
		if visible {
			out = append(out, root)
			if len(out) >= limit {
				return out, nil
			}
		}
	}
	after := afterSeq
	for len(out) < limit {
		page, err := q.MessagesAfter(ctx, room.ID, root.ID, after, 200)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			visible, verr := a.explicitThreadVisibleForAgent(ctx, q, room, agent, m)
			if verr != nil {
				return nil, verr
			}
			if !visible {
				continue
			}
			out = append(out, m)
			if len(out) >= limit {
				return out, nil
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < 200 {
			break
		}
	}
	return out, nil
}

// maxMessageSeq returns the largest seq in msgs (0 when empty).
func maxMessageSeq(msgs []shared.Message) int64 {
	var max int64
	for _, m := range msgs {
		if m.Seq > max {
			max = m.Seq
		}
	}
	return max
}
