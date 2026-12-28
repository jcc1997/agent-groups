package app

import (
	"context"
	"encoding/json"
	"sort"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// Inbox is the single owner of message visibility and delivery routing rules:
// who can read / receive a message, which messages are unread or block a send,
// and the paginated scans that apply those rules.
//
// Rules covered:
//   - site deliverability for non-office rooms;
//   - office routing table (leader/niuma, mentions, thread participants,
//     BossAuthored-as-CoS defaults, and fallback for legacy non-routable authors);
//   - own-message exclusion with the CoS BossAuthored exception;
//   - room, main and thread read cursors plus the caller's resolved floor;
//   - explicit thread read override for office niuma;
//   - inflight gate suppression.
//
// Callers build a Viewer with the context they have and call the queries below.
// They must not combine site, floor, cursor or office rules themselves.
type Inbox struct{}

// Viewer is the caller-supplied visibility context for one agent (and, for
// room queries, one room). Fields not relevant to a query are ignored.
type Viewer struct {
	Agent      shared.Agent
	Room       shared.Room
	Floor      int64 // extra lower bound folded with the room read cursor
	SiteRoomID string
	SiteOK     bool
	Inflight   bool
}

// DeliveryDecision classifies one message for delivery to a Viewer's agent.
type DeliveryDecision int

const (
	// DeliveryAllowed means the message should be delivered to the agent.
	DeliveryAllowed DeliveryDecision = iota
	// DeliverySiteMismatch means a non-office-routed message is not in the
	// agent's current site.
	DeliverySiteMismatch
	// DeliveryOfficeUnaddressed means an office-routed message was authored by a
	// routable office member but is not addressed to this agent.
	DeliveryOfficeUnaddressed
)

// GateScopes names the conversation scopes a room_say batch posts into:
// Main covers the room main timeline (ThreadRootID == ""), Threads covers the
// listed thread roots (root message and replies).
type GateScopes struct {
	Main    bool
	Threads map[string]bool
}

// BlockingUnreadResult is the result of scanning unread visible messages for
// gate scopes. ThreadMaxSeq has an entry for every requested thread root.
type BlockingUnreadResult struct {
	Messages     []shared.Message
	MainMaxSeq   int64
	ThreadMaxSeq map[string]int64
}

const (
	inboxUnreadPageSize = 500
	inboxReadPageSize   = 200
	inboxBacklogPage    = 500
)

// inboxStore is the narrow store surface the visibility rules need; it is
// satisfied by ports.Queries and can be faked in pure in-memory tests.
type inboxStore interface {
	GetRoom(ctx context.Context, id string) (shared.Room, bool, error)
	GetAgent(ctx context.Context, id string) (shared.Agent, bool, error)
	RoomAgentMembers(ctx context.Context, roomID string) ([]shared.RoomMember, error)
	IsThreadFollower(ctx context.Context, rootMessageID, memberID string) (bool, error)
	CursorGet(ctx context.Context, memberID, scope string) (int64, error)
	RoomMessagesAfter(ctx context.Context, roomID string, afterSeq int64, limit int) ([]shared.Message, error)
	MessagesAfter(ctx context.Context, roomID, threadRootID string, afterSeq int64, limit int) ([]shared.Message, error)
}

// officeMemberRoles snapshots the agent members of one office room.
type officeMemberRoles struct {
	leaderID string
	roles    map[string]string
	niuma    map[string]bool
}

func loadOfficeMemberRoles(ctx context.Context, q inboxStore, roomID string) (officeMemberRoles, error) {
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
	if isBossAuthoredMessage(msg) {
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
func officeMessageAddressedToRole(ctx context.Context, q inboxStore, roles officeMemberRoles, agentID string, msg shared.Message) (bool, error) {
	if agentID == "" || agentID == msg.AuthorID {
		return false, nil
	}
	role, member := roles.roles[agentID]
	if !member {
		return false, nil
	}
	mentions := mentionsSet(msg.Mentions)
	if isBossAuthoredMessage(msg) {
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
func officeRoomRoutability(ctx context.Context, q inboxStore, msg shared.Message) (roles officeMemberRoles, office bool, routable bool, err error) {
	room, found, err := q.GetRoom(ctx, msg.RoomID)
	if err != nil || !found || room.Kind != shared.RoomOffice || room.Status == shared.RoomClosed {
		return officeMemberRoles{}, false, false, err
	}
	roles, err = loadOfficeMemberRoles(ctx, q, room.ID)
	if err != nil {
		return officeMemberRoles{}, true, false, err
	}
	return roles, true, officeRoutableAuthor(roles, msg), nil
}

// OfficeRoles returns the agent role snapshot of an office room (used by
// thread participant tracking and request recipient resolution).
func (Inbox) OfficeRoles(ctx context.Context, q inboxStore, roomID string) (officeMemberRoles, error) {
	return loadOfficeMemberRoles(ctx, q, roomID)
}

// OfficeAddressed reports whether msg is an office-routed message addressed to
// agentID (author excluded, any site). Non-routable authors and non-office
// rooms return false.
func (Inbox) OfficeAddressed(ctx context.Context, q inboxStore, agentID string, msg shared.Message) (bool, error) {
	roles, office, routable, err := officeRoomRoutability(ctx, q, msg)
	if err != nil || !office || !routable {
		return false, err
	}
	return officeMessageAddressedToRole(ctx, q, roles, agentID, msg)
}

// OfficeFanout resolves the office-routing recipients for a new message:
// routed reports whether the office routing table applies (the author is
// routable). When routed is true, recipients are the addressed office members
// other than authorAgentID and the message author; members whose addressing
// check fails are skipped (matching the historical per-member fail-open).
func (Inbox) OfficeFanout(ctx context.Context, q inboxStore, roomID, authorAgentID string, msg shared.Message) (recipients []string, routed bool, err error) {
	roles, merr := loadOfficeMemberRoles(ctx, q, roomID)
	if merr != nil {
		return nil, false, merr
	}
	if !officeRoutableAuthor(roles, msg) {
		return nil, false, nil
	}
	out := make([]string, 0, len(roles.roles))
	for memberID := range roles.roles {
		if memberID == "" || memberID == authorAgentID || memberID == msg.AuthorID {
			continue
		}
		addressed, aerr := officeMessageAddressedToRole(ctx, q, roles, memberID, msg)
		if aerr != nil {
			continue
		}
		if addressed {
			out = append(out, memberID)
		}
	}
	return out, true, nil
}

// Delivery classifies msg for delivery to v's agent:
//   - office-routed messages: only when addressed to the agent (any site);
//   - legacy office fallback authors and non-office rooms: the room must be
//     the agent's current site (pre-existing site rule).
func (Inbox) Delivery(ctx context.Context, q inboxStore, v Viewer, msg shared.Message) (DeliveryDecision, error) {
	roles, office, routable, err := officeRoomRoutability(ctx, q, msg)
	if err != nil {
		return DeliverySiteMismatch, err
	}
	if office && routable {
		addressed, aerr := officeMessageAddressedToRole(ctx, q, roles, v.Agent.ID, msg)
		if aerr != nil {
			return DeliverySiteMismatch, aerr
		}
		if addressed {
			return DeliveryAllowed, nil
		}
		return DeliveryOfficeUnaddressed, nil
	}
	if v.SiteOK && msg.RoomID == v.SiteRoomID {
		return DeliveryAllowed, nil
	}
	return DeliverySiteMismatch, nil
}

// CanReadIgnoringSite is the backlog/resolved-walk visibility predicate (no
// site check): office-routed messages are visible only when addressed to
// agentID; everything else stays visible as before.
func (Inbox) CanReadIgnoringSite(ctx context.Context, q inboxStore, agentID string, msg shared.Message) (bool, error) {
	if msg.AuthorID == agentID {
		if !isBossAuthoredMessage(msg) {
			return false, nil
		}
		// Boss-as-CoS messages carry AuthorID=CoS, but the CoS itself still
		// sees them as non-own/visible (Boss spoke, not CoS). Match the
		// own-BossAuthored unread exception.
		ag, found, err := q.GetAgent(ctx, agentID)
		if err != nil {
			return false, err
		}
		return found && ag.Role == shared.RoleCoS, nil
	}
	roles, office, routable, err := officeRoomRoutability(ctx, q, msg)
	if err != nil || !office || !routable {
		return err == nil, err
	}
	return officeMessageAddressedToRole(ctx, q, roles, agentID, msg)
}

// CanRead filters room_read/history/search results: office niuma see main
// messages addressed to them, threads they participate in, and their own
// messages; office leaders/others see the room timeline as before.
func (Inbox) CanRead(ctx context.Context, q inboxStore, v Viewer, msg shared.Message) (bool, error) {
	if v.Room.Kind != shared.RoomOffice {
		return true, nil
	}
	roles, err := loadOfficeMemberRoles(ctx, q, v.Room.ID)
	if err != nil {
		return false, err
	}
	role := roles.roles[v.Agent.ID]
	if role != shared.RoleNiuma {
		return true, nil
	}
	if msg.AuthorID == v.Agent.ID {
		return true, nil
	}
	return officeMessageAddressedToRole(ctx, q, roles, v.Agent.ID, msg)
}

// CanReadThread applies CanRead for an explicitly selected thread. A
// non-participant office niuma may explicitly name a thread and read it
// without becoming a follower (PRD 4.4), so that single denial is overridden;
// every other denial stays hidden.
func (i Inbox) CanReadThread(ctx context.Context, q inboxStore, v Viewer, msg shared.Message) (bool, error) {
	visible, err := i.CanRead(ctx, q, v, msg)
	if err != nil || visible {
		return visible, err
	}
	if v.Room.Kind == shared.RoomOffice && v.Agent.Role == shared.RoleNiuma {
		return true, nil
	}
	return false, nil
}

// agentReadCursors is one agent's unified read position in one room: the room
// cursor (room:<id>), the main-conversation cursor (main:<id>, covering
// messages with ThreadRootID == "") and lazy thread cursors (thread:<rootId>).
// A message is read when its seq is at or before the room cursor; a main
// message is also read at or before the main cursor; a thread message
// (including being that thread's root) is also read at or before its thread
// cursor. Callers still exclude the agent's own messages from unread.
type agentReadCursors struct {
	q            inboxStore
	agentID      string
	roomID       string
	roomCursor   int64
	mainCursor   int64
	threadCursor map[string]int64
}

func loadAgentReadCursors(ctx context.Context, q inboxStore, agentID, roomID string) (*agentReadCursors, error) {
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

// unreadForMessage is the unified unread predicate: floor, own-message
// exclusion (Boss-as-CoS stays visible/unread to CoS), read cursors, and room
// read visibility. Own messages are never unread except BossAuthored messages
// for CoS.
func (i Inbox) unreadForMessage(ctx context.Context, q inboxStore, room shared.Room, agent shared.Agent, msg shared.Message, read *agentReadCursors, floor int64) (bool, error) {
	// Boss-as-CoS messages carry AuthorID=CoS so team members see CoS, but the
	// CoS itself still has to see them as unread/notice-worthy (Boss spoke, not
	// CoS). Only ordinary CoS-authored messages stay excluded as own.
	own := msg.AuthorID == agent.ID && !(isBossAuthoredMessage(msg) && agent.Role == shared.RoleCoS)
	if msg.Seq <= floor || own {
		return false, nil
	}
	if read != nil {
		alreadyRead, err := read.isRead(ctx, msg)
		if err != nil || alreadyRead {
			return false, err
		}
	}
	return i.CanRead(ctx, q, Viewer{Agent: agent, Room: room}, msg)
}

// unreadIgnoringSite is the unified unread predicate for backlog paths that
// ignore the current-site check but keep office visibility via
// CanReadIgnoringSite. Room/thread cursors and own-message exclusion match
// unreadForMessage.
func (i Inbox) unreadIgnoringSite(ctx context.Context, q inboxStore, agentID string, msg shared.Message, read *agentReadCursors, floor int64) (bool, error) {
	if msg.Seq <= floor || (msg.AuthorID == agentID && !isBossAuthoredMessage(msg)) {
		return false, nil
	}
	if read != nil {
		alreadyRead, err := read.isRead(ctx, msg)
		if err != nil || alreadyRead {
			return false, err
		}
	}
	return i.CanReadIgnoringSite(ctx, q, agentID, msg)
}

// Unread returns all visible unread messages of v.Room for v.Agent ordered by
// seq ASC. The scan starts after max(v.Floor, room cursor).
func (i Inbox) Unread(ctx context.Context, q inboxStore, v Viewer) ([]shared.Message, error) {
	read, err := loadAgentReadCursors(ctx, q, v.Agent.ID, v.Room.ID)
	if err != nil {
		return nil, err
	}
	floor := v.Floor
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	out := []shared.Message{}
	after := floor
	for {
		page, err := q.RoomMessagesAfter(ctx, v.Room.ID, after, inboxUnreadPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			unread, uerr := i.unreadForMessage(ctx, q, v.Room, v.Agent, m, read, floor)
			if uerr != nil {
				return nil, uerr
			}
			if unread {
				out = append(out, m)
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < inboxUnreadPageSize {
			break
		}
	}
	return out, nil
}

// UnreadCount returns the number of visible unread messages of v.Room for
// v.Agent. On a mid-scan error it returns the count so far together with the
// error.
func (i Inbox) UnreadCount(ctx context.Context, q inboxStore, v Viewer) (int, error) {
	read, err := loadAgentReadCursors(ctx, q, v.Agent.ID, v.Room.ID)
	if err != nil {
		return 0, err
	}
	floor := v.Floor
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	count := 0
	after := floor
	for {
		page, merr := q.RoomMessagesAfter(ctx, v.Room.ID, after, inboxUnreadPageSize)
		if merr != nil {
			return count, merr
		}
		if len(page) == 0 {
			return count, nil
		}
		for _, m := range page {
			unread, uerr := i.unreadForMessage(ctx, q, v.Room, v.Agent, m, read, floor)
			if uerr != nil {
				return count, uerr
			}
			if unread {
				count++
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < inboxUnreadPageSize {
			return count, nil
		}
	}
}

// HasUnread reports whether v.Agent has an unread visible message in v.Room
// after max(v.Floor, room cursor).
func (i Inbox) HasUnread(ctx context.Context, q inboxStore, v Viewer) (bool, error) {
	read, err := loadAgentReadCursors(ctx, q, v.Agent.ID, v.Room.ID)
	if err != nil {
		return false, err
	}
	floor := v.Floor
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	after := floor
	for {
		page, err := q.RoomMessagesAfter(ctx, v.Room.ID, after, inboxUnreadPageSize)
		if err != nil {
			return false, err
		}
		if len(page) == 0 {
			return false, nil
		}
		for _, m := range page {
			unread, uerr := i.unreadForMessage(ctx, q, v.Room, v.Agent, m, read, floor)
			if uerr != nil {
				return false, uerr
			}
			if unread {
				return true, nil
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < inboxUnreadPageSize {
			return false, nil
		}
	}
}

// UnreadPage returns up to limit visible unread messages of v.Room for v.Agent
// after max(v.Floor, room cursor), paging the room timeline internally.
func (i Inbox) UnreadPage(ctx context.Context, q inboxStore, v Viewer, limit int) ([]shared.Message, error) {
	read, err := loadAgentReadCursors(ctx, q, v.Agent.ID, v.Room.ID)
	if err != nil {
		return nil, err
	}
	floor := v.Floor
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	out := make([]shared.Message, 0, limit)
	after := floor
	for len(out) < limit {
		page, err := q.RoomMessagesAfter(ctx, v.Room.ID, after, inboxReadPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			unread, uerr := i.unreadForMessage(ctx, q, v.Room, v.Agent, m, read, floor)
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
		if len(page) < inboxReadPageSize {
			break
		}
	}
	return out, nil
}

// VisibleHistoryAfter returns up to limit readable messages after afterSeq for
// an explicit afterSeq room_read history view (it deliberately does not apply
// the unread predicate; history may include already-read or own messages).
func (i Inbox) VisibleHistoryAfter(ctx context.Context, q inboxStore, v Viewer, afterSeq int64, limit int) ([]shared.Message, error) {
	out := make([]shared.Message, 0, limit)
	after := afterSeq
	for len(out) < limit {
		page, err := q.RoomMessagesAfter(ctx, v.Room.ID, after, inboxReadPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			ok, oerr := i.CanRead(ctx, q, v, m)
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
		if len(page) < inboxReadPageSize {
			break
		}
	}
	return out, nil
}

// ThreadPage returns the explicitly selected thread's root plus its replies
// in ascending room-global seq after afterSeq (thread-internal afterSeq),
// capped at limit. Callers already verified room membership; the explicit
// thread selection grants a non-participant niuma read access without adding
// it as a thread follower.
func (i Inbox) ThreadPage(ctx context.Context, q inboxStore, v Viewer, root shared.Message, afterSeq int64, limit int) ([]shared.Message, error) {
	out := make([]shared.Message, 0, limit)
	if root.Seq > afterSeq {
		visible, err := i.CanReadThread(ctx, q, v, root)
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
		page, err := q.MessagesAfter(ctx, v.Room.ID, root.ID, after, inboxReadPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			visible, verr := i.CanReadThread(ctx, q, v, m)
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
		if len(page) < inboxReadPageSize {
			break
		}
	}
	return out, nil
}

// BlockingUnread scans the room once and returns the visible unread messages
// blocking the requested gate scopes, ordered by seq ASC and deduped by
// message id, together with the highest blocking seq per scope so the caller
// can mark exactly those messages read:
//   - Main considers main-timeline messages (ThreadRootID == "") and marks via
//     rooms.MainScope;
//   - Threads considers each thread's root plus replies and marks via
//     rooms.ThreadScope. Other threads (and main unread for a thread-only
//     batch) remain untouched.
//
// The floor is max(v.Floor, room cursor), matching the pre-scope gate. When
// v.Inflight is true, no messages block (the gate is suppressed) while scan
// errors are still surfaced as before.
func (i Inbox) BlockingUnread(ctx context.Context, q inboxStore, v Viewer, scopes GateScopes) (BlockingUnreadResult, error) {
	res := BlockingUnreadResult{ThreadMaxSeq: make(map[string]int64, len(scopes.Threads))}
	read, err := loadAgentReadCursors(ctx, q, v.Agent.ID, v.Room.ID)
	if err != nil {
		return res, err
	}
	floor := v.Floor
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	threadTargets := make(map[string]bool, len(scopes.Threads))
	for rootID := range scopes.Threads {
		if rootID != "" {
			threadTargets[rootID] = true
		}
	}
	if !scopes.Main && len(threadTargets) == 0 {
		return res, nil
	}
	res.ThreadMaxSeq = make(map[string]int64, len(threadTargets))

	seenIDs := map[string]bool{}
	after := floor
	for {
		page, err := q.RoomMessagesAfter(ctx, v.Room.ID, after, inboxUnreadPageSize)
		if err != nil {
			return BlockingUnreadResult{}, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			unread, uerr := i.unreadForMessage(ctx, q, v.Room, v.Agent, m, read, floor)
			if uerr != nil {
				return BlockingUnreadResult{}, uerr
			}
			if !unread {
				continue
			}
			matched := false
			if scopes.Main && m.ThreadRootID == "" {
				matched = true
				if m.Seq > res.MainMaxSeq {
					res.MainMaxSeq = m.Seq
				}
			}
			for rootID := range threadTargets {
				if m.ID == rootID || m.ThreadRootID == rootID {
					matched = true
					if m.Seq > res.ThreadMaxSeq[rootID] {
						res.ThreadMaxSeq[rootID] = m.Seq
					}
				}
			}
			if matched && !seenIDs[m.ID] {
				seenIDs[m.ID] = true
				res.Messages = append(res.Messages, m)
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < inboxUnreadPageSize {
			break
		}
	}
	sort.Slice(res.Messages, func(i, j int) bool {
		if res.Messages[i].Seq == res.Messages[j].Seq {
			return res.Messages[i].ID < res.Messages[j].ID
		}
		return res.Messages[i].Seq < res.Messages[j].Seq
	})
	if v.Inflight {
		return BlockingUnreadResult{ThreadMaxSeq: make(map[string]int64)}, nil
	}
	return res, nil
}

// BacklogUnread returns the visible unread messages ignoring the site check
// from the first page after v.Agent's room cursor (matching the room-enter
// catch-up backlog window). Per-message visibility errors are skipped so one
// bad message cannot drop the rest of the backlog.
func (i Inbox) BacklogUnread(ctx context.Context, q inboxStore, v Viewer) ([]shared.Message, error) {
	read, err := loadAgentReadCursors(ctx, q, v.Agent.ID, v.Room.ID)
	if err != nil {
		return nil, err
	}
	msgs, err := q.RoomMessagesAfter(ctx, v.Room.ID, read.roomCursor, inboxBacklogPage)
	if err != nil {
		return nil, err
	}
	kept := make([]shared.Message, 0, len(msgs))
	for _, m := range msgs {
		unread, uerr := i.unreadIgnoringSite(ctx, q, v.Agent.ID, m, read, read.roomCursor)
		if uerr != nil {
			continue
		}
		if unread {
			kept = append(kept, m)
		}
	}
	return kept, nil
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
