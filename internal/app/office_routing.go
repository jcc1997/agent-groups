package app

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/ports"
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
// room with a role the PRD 4.4 routing table covers (leader or niuma). Other
// authors (boss/cos/system legacy paths) keep the pre-thread site behavior.
func officeRoutableAuthor(roles officeMemberRoles, msg shared.Message) bool {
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
	mentions := mentionsSet(msg.Mentions)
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
		return false, nil
	}
	roles, office, routable, err := a.officeRoomRoutability(ctx, q, msg)
	if err != nil || !office || !routable {
		return err == nil, err
	}
	return a.officeMessageAddressedToRole(ctx, q, roles, agentID, msg)
}

// hasUnreadVisibleAfter reports whether a message the agent should receive
// exists after afterSeq. For an office niuma this ignores other threads'
// messages (so they never block room_say's caught-up gate); leader/other rooms
// compare the global room latest seq.
func (a *App) hasUnreadVisibleAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, afterSeq int64) (bool, error) {
	if room.Kind != shared.RoomOffice || agent.Role != shared.RoleNiuma {
		latest, err := q.LatestSeq(ctx, room.ID, "")
		return latest > afterSeq, err
	}
	roles, err := a.loadOfficeMemberRoles(ctx, q, room.ID)
	if err != nil {
		return false, err
	}
	after := afterSeq
	for {
		msgs, err := q.RoomMessagesAfter(ctx, room.ID, after, 500)
		if err != nil {
			return false, err
		}
		if len(msgs) == 0 {
			return false, nil
		}
		for _, m := range msgs {
			if m.AuthorID == agent.ID {
				continue
			}
			ok, oerr := a.officeMessageAddressedToRole(ctx, q, roles, agent.ID, m)
			if oerr != nil {
				return false, oerr
			}
			if ok {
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

// unreadCountForAgent counts messages after the agent's own room read cursor
// that are meant for it (office niuma: only main addressed + participated
// threads; others: whole room timeline).
func (a *App) unreadCountForAgent(ctx context.Context, q ports.Queries, agentID, roomID string) int {
	cursor, err := q.CursorGet(ctx, agentID, roomScope(roomID))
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
	var roles officeMemberRoles
	officeNiuma := room.Kind == shared.RoomOffice && agent.Role == shared.RoleNiuma
	if officeNiuma {
		roles, err = a.loadOfficeMemberRoles(ctx, q, room.ID)
		if err != nil {
			return 0
		}
	}
	count := 0
	after := cursor
	for {
		msgs, merr := q.RoomMessagesAfter(ctx, room.ID, after, 500)
		if merr != nil || len(msgs) == 0 {
			break
		}
		for _, m := range msgs {
			if m.AuthorID == agentID {
				continue
			}
			if officeNiuma {
				ok, oerr := a.officeMessageAddressedToRole(ctx, q, roles, agentID, m)
				if oerr == nil && ok {
					count++
				}
				continue
			}
			count++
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
// up to limit entries visible to agent under the room_read filter.
func (a *App) visibleMessagesAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, afterSeq int64, limit int) ([]shared.Message, error) {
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
