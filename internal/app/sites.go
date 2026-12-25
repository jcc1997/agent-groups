package app

import (
	"context"
	"sort"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// Site change reasons carried by the site.changed SSE event (M7 D3 §13.3).
const (
	SiteReasonSend            = "send"
	SiteReasonForceRecall     = "force_recall"
	SiteReasonMeetingEnter    = "meeting_enter"
	SiteReasonMeetingLeave    = "meeting_leave"
	SiteReasonRoomEnter       = "room_enter"
	SiteReasonAcceptanceClose = "acceptance_close"
)

// SiteChange describes one principal's site move. Callers collect these inside
// a transaction and hand them to PublishSiteChanges after the commit succeeds.
type SiteChange struct {
	AgentID         string
	Role            string
	PreviousRoomID  string
	CurrentRoomID   string
	Reason          string
	Actor           string
	SourceMessageID string
}

// actorInfo identifies the authenticated writer of a use case (boss or agent).
type actorInfo struct {
	ID         string
	Role       string
	AuthorKind string
}

func bossActor() actorInfo {
	return actorInfo{ID: shared.BossMemberID, Role: shared.RoleBoss, AuthorKind: shared.AuthorBoss}
}

func agentActor(agent shared.Agent) actorInfo {
	return actorInfo{ID: agent.ID, Role: agent.Role, AuthorKind: agent.Role}
}

// principalProfile resolves the role/display name of a site principal ('boss'
// or an agent id).
func (a *App) principalProfile(ctx context.Context, q ports.Queries, principalID string) (role, name string, ok bool, err error) {
	if principalID == shared.BossMemberID {
		return shared.RoleBoss, "Boss", true, nil
	}
	agent, found, gerr := q.GetAgent(ctx, principalID)
	if gerr != nil {
		return "", "", false, gerr
	}
	if !found {
		return "", "", false, nil
	}
	return agent.Role, agent.Name, true, nil
}

// homeRoom resolves the persistent home room of a principal:
// leader → own leader room; niuma → office; cos → boss room; boss → boss
// room, or the earliest leader room the boss belongs to on a legacy instance.
func (a *App) homeRoom(ctx context.Context, q ports.Queries, principalID string) (shared.Room, bool, error) {
	role, _, ok, err := a.principalProfile(ctx, q, principalID)
	if err != nil || !ok {
		return shared.Room{}, false, err
	}
	switch role {
	case shared.RoleBoss:
		if r, found, err := q.BossRoom(ctx); err != nil {
			return shared.Room{}, false, err
		} else if found {
			return r, true, nil
		}
		all, err := q.ListRooms(ctx)
		if err != nil {
			return shared.Room{}, false, err
		}
		for _, r := range all {
			if r.Kind != shared.RoomLeader {
				continue
			}
			if member, merr := q.IsBossMember(ctx, r.ID); merr == nil && member {
				return r, true, nil
			}
		}
		return shared.Room{}, false, nil
	case shared.RoleCoS:
		if r, found, err := q.BossRoom(ctx); err != nil {
			return shared.Room{}, false, err
		} else if found {
			return r, true, nil
		}
		// fall back to whichever room the boss is currently in
		if roomID, _, ok, err := a.resolveSiteRoomID(ctx, q, shared.BossMemberID); err != nil {
			return shared.Room{}, false, err
		} else if ok {
			if r, found, err := q.GetRoom(ctx, roomID); err != nil {
				return shared.Room{}, false, err
			} else if found {
				return r, true, nil
			}
		}
		return shared.Room{}, false, nil
	case shared.RoleLeader:
		if r, found, err := q.LeaderRoomForAgent(ctx, principalID); err != nil {
			return shared.Room{}, false, err
		} else if found {
			return r, true, nil
		}
	case shared.RoleNiuma:
		list, err := q.ListRoomsByAgent(ctx, principalID)
		if err != nil {
			return shared.Room{}, false, err
		}
		for _, r := range list {
			if r.Kind == shared.RoomOffice {
				return r, true, nil
			}
		}
		if agent, found, gerr := q.GetAgent(ctx, principalID); gerr != nil {
			return shared.Room{}, false, gerr
		} else if found && agent.LeaderID != "" {
			if r, ok, err := q.OfficeRoomForLeader(ctx, agent.LeaderID); err != nil {
				return shared.Room{}, false, err
			} else if ok {
				return r, true, nil
			}
		}
	}
	// generic fallback: earliest membership (only when it is a persistent room).
	list, err := q.ListRoomsByAgent(ctx, principalID)
	if err != nil {
		return shared.Room{}, false, err
	}
	for _, r := range list {
		if r.Kind != shared.RoomMeeting && r.Kind != shared.RoomAcceptance {
			return r, true, nil
		}
	}
	return shared.Room{}, false, nil
}

// resolveSiteRoomID returns the effective current room of a principal. A valid
// agent_sites row wins; missing/stale/closed rows fall back to the home room.
// CoS always resolves to the boss's current site. Pure read (no writes).
func (a *App) resolveSiteRoomID(ctx context.Context, q ports.Queries, principalID string) (roomID, role string, ok bool, err error) {
	role, _, found, err := a.principalProfile(ctx, q, principalID)
	if err != nil || !found {
		return "", "", false, err
	}
	if role == shared.RoleCoS {
		bossRoom, _, bok, berr := a.resolveSiteRoomID(ctx, q, shared.BossMemberID)
		if berr != nil {
			return "", role, false, berr
		}
		if bok {
			return bossRoom, role, true, nil
		}
		home, hok, herr := a.homeRoom(ctx, q, principalID)
		if herr != nil || !hok {
			return "", role, false, herr
		}
		return home.ID, role, true, nil
	}
	if site, has, serr := q.GetSite(ctx, principalID); serr != nil {
		return "", role, false, serr
	} else if has && site.CurrentRoomID != "" {
		if room, found, rerr := q.GetRoom(ctx, site.CurrentRoomID); rerr == nil && found && room.Status != shared.RoomClosed {
			return room.ID, role, true, nil
		}
	}
	home, hok, herr := a.homeRoom(ctx, q, principalID)
	if herr != nil || !hok {
		return "", role, false, herr
	}
	return home.ID, role, true, nil
}

// CurrentSite returns the resolved site projection for any principal ('boss'
// or an agent id): {agentId, role, displayName, currentRoomId, room, updatedAt}.
func (a *App) CurrentSite(ctx context.Context, principalID string) (shared.Site, error) {
	role, name, ok, err := a.principalProfile(ctx, a.store, principalID)
	if err != nil {
		return shared.Site{}, internal(err)
	}
	if !ok {
		return shared.Site{}, shared.NotFound("principal not found")
	}
	roomID, _, rok, rerr := a.resolveSiteRoomID(ctx, a.store, principalID)
	if rerr != nil {
		return shared.Site{}, internal(rerr)
	}
	if !rok {
		return shared.Site{}, shared.NotFound("site not found")
	}
	room, found, gerr := a.store.GetRoom(ctx, roomID)
	if gerr != nil {
		return shared.Site{}, internal(gerr)
	}
	if !found {
		return shared.Site{}, shared.NotFound("site room not found")
	}
	updatedAt := room.CreatedAt
	if site, has, serr := a.store.GetSite(ctx, principalID); serr == nil && has {
		updatedAt = site.UpdatedAt
	}
	return shared.Site{
		AgentID:       principalID,
		Role:          role,
		DisplayName:   name,
		CurrentRoomID: room.ID,
		Room:          shared.RoomRefOf(room),
		UpdatedAt:     updatedAt,
	}, nil
}

// ListSites implements GET /api/v1/sites: every principal, boss + cos +
// leaders + niuma (archived agents excluded). Order: boss, cos, leaders,
// niuma.
func (a *App) ListSites(ctx context.Context) ([]shared.Site, error) {
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		return nil, internal(err)
	}
	order := map[string]int{shared.RoleCoS: 0, shared.RoleLeader: 1, shared.RoleNiuma: 2}
	sortAgents := make([]shared.Agent, 0, len(agents))
	for _, ag := range agents {
		if ag.Status == shared.AgentArchived {
			continue
		}
		sortAgents = append(sortAgents, ag)
	}
	// stable insertion sort by role order then created_at (list is already sorted by created_at).
	for i := 1; i < len(sortAgents); i++ {
		for j := i; j > 0 && order[sortAgents[j].Role] < order[sortAgents[j-1].Role]; j-- {
			sortAgents[j], sortAgents[j-1] = sortAgents[j-1], sortAgents[j]
		}
	}
	principals := make([]string, 0, len(sortAgents)+1)
	principals = append(principals, shared.BossMemberID)
	for _, ag := range sortAgents {
		principals = append(principals, ag.ID)
	}
	out := make([]shared.Site, 0, len(principals))
	for _, pid := range principals {
		site, serr := a.CurrentSite(ctx, pid)
		if serr != nil {
			if e, ok := shared.AsError(serr); ok && e.Code == shared.CodeNotFound {
				continue
			}
			return nil, serr
		}
		out = append(out, site)
	}
	return out, nil
}

// rawSiteRoom returns the persisted agent_sites.current_room_id without the
// home fallback (used when a room has just been closed and the raw row is the
// only evidence of where the principal was sited).
func (a *App) rawSiteRoom(ctx context.Context, q ports.Queries, principalID string) string {
	if row, has, err := q.GetSite(ctx, principalID); err == nil && has {
		return row.CurrentRoomID
	}
	return ""
}

// ApplySiteChangeTx moves one principal's site inside an open transaction and
// writes the audit row. Boss moves atomically carry the cos along (M7:
// cos site is always equal to boss site). CoS cannot move itself
// (returns no changes). It returns the changes to publish after commit.
func (a *App) ApplySiteChangeTx(ctx context.Context, q ports.Queries, principalID, roomID, reason, actor, sourceMessageID string) ([]SiteChange, error) {
	if actor == "" {
		actor = principalID
	}
	role, _, found, err := a.principalProfile(ctx, q, principalID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("principal not found")
	}
	if role == shared.RoleCoS {
		return nil, nil // cos always follows boss; never an independent site
	}
	room, hasRoom, err := q.GetRoom(ctx, roomID)
	if err != nil {
		return nil, internal(err)
	}
	if !hasRoom {
		return nil, shared.NotFound("room not found")
	}
	if room.Status == shared.RoomClosed {
		return nil, shared.NewError(shared.CodeRoomClosed, "room is closed").WithHint("closed rooms are read-only")
	}
	switch role {
	case shared.RoleBoss:
		if room.Kind != shared.RoomBoss && room.Kind != shared.RoomLeader && room.Kind != shared.RoomMeeting && room.Kind != shared.RoomAcceptance {
			return nil, shared.BadArg("boss cannot be sited in a " + room.Kind + " room")
		}
		member, merr := q.IsBossMember(ctx, room.ID)
		if merr != nil {
			return nil, internal(merr)
		}
		if !member {
			return nil, shared.Forbidden("boss is not a member of this room")
		}
	case shared.RoleLeader:
		if room.Kind != shared.RoomLeader && room.Kind != shared.RoomOffice && room.Kind != shared.RoomMeeting && room.Kind != shared.RoomAcceptance {
			return nil, shared.BadArg("leader cannot be sited in a " + room.Kind + " room")
		}
		if _, member, merr := q.GetRoomMemberByAgent(ctx, room.ID, principalID); merr != nil {
			return nil, internal(merr)
		} else if !member {
			return nil, shared.Forbidden("agent is not a member of this room")
		}
	case shared.RoleNiuma:
		if room.Kind != shared.RoomOffice && room.Kind != shared.RoomMeeting {
			return nil, shared.Forbidden("niuma can only be sited in office or meeting rooms")
		}
		if _, member, merr := q.GetRoomMemberByAgent(ctx, room.ID, principalID); merr != nil {
			return nil, internal(merr)
		} else if !member {
			return nil, shared.Forbidden("agent is not a member of this room")
		}
	default:
		return nil, shared.BadArg("unsupported role " + role)
	}

	prevID, _, _, err := a.resolveSiteRoomID(ctx, q, principalID)
	if err != nil {
		return nil, internal(err)
	}
	if raw := a.rawSiteRoom(ctx, q, principalID); raw != "" && raw != prevID {
		// A raw site row pointing at a room that is no longer a valid site (e.g.
		// an acceptance room closed earlier in this transaction): report/undo
		// from that raw room instead of the home fallback.
		prevID = raw
	}
	// Capture the cos's previous site before a boss move.
	secAgent, hasSec, secErr := q.GetAgentByRole(ctx, shared.RoleCoS)
	if secErr != nil {
		return nil, internal(secErr)
	}
	secPrevID := ""
	if role == shared.RoleBoss && hasSec {
		if raw := a.rawSiteRoom(ctx, q, secAgent.ID); raw != "" {
			secPrevID = raw
		} else {
			secPrevID, _, _, _ = a.resolveSiteRoomID(ctx, q, secAgent.ID)
		}
	}

	var changes []SiteChange
	now := nowString()
	if prevID != room.ID {
		if err := q.SetSite(ctx, principalID, room.ID, now); err != nil {
			return nil, err
		}
		changes = append(changes, SiteChange{
			AgentID: principalID, Role: role, PreviousRoomID: prevID, CurrentRoomID: room.ID,
			Reason: reason, Actor: actor, SourceMessageID: sourceMessageID,
		})
		a.auditWith(ctx, q, actor, "site.change", principalID, room.ID, sourceMessageID, map[string]any{
			"from": prevID, "to": room.ID, "reason": reason, "actor": actor, "role": role,
		})
	}

	if role == shared.RoleBoss && hasSec {
		// Sync the cos row whenever its effective site differs from the
		// boss's new site (covers both normal follow and invariant repair).
		if secPrevID != room.ID {
			if err := q.SetSite(ctx, secAgent.ID, room.ID, now); err != nil {
				return nil, err
			}
			changes = append(changes, SiteChange{
				AgentID: secAgent.ID, Role: shared.RoleCoS, PreviousRoomID: secPrevID, CurrentRoomID: room.ID,
				Reason: reason, Actor: actor, SourceMessageID: sourceMessageID,
			})
			a.auditWith(ctx, q, actor, "site.change", secAgent.ID, room.ID, sourceMessageID, map[string]any{
				"from": secPrevID, "to": room.ID, "reason": reason, "actor": actor, "role": shared.RoleCoS, "follows": shared.BossMemberID,
			})
		} else if row, has, _ := q.GetSite(ctx, secAgent.ID); !has || row.CurrentRoomID != room.ID {
			// Effective site already matched (follows boss) but the row is stale.
			if err := q.SetSite(ctx, secAgent.ID, room.ID, now); err != nil {
				return nil, err
			}
		}
	}
	return changes, nil
}

// PublishSiteChanges emits site.changed events and re-computes delivery for the
// new site (drops pending old-site batches, queues seq > cursor backlog).
func (a *App) PublishSiteChanges(ctx context.Context, changes []SiteChange) {
	for _, c := range changes {
		payload := map[string]any{
			"agentId": c.AgentID, "role": c.Role,
			"previousRoomId": c.PreviousRoomID, "currentRoomId": c.CurrentRoomID,
			"reason": c.Reason,
		}
		if c.Actor != "" {
			payload["actor"] = c.Actor
		}
		if c.SourceMessageID != "" {
			payload["sourceMessageId"] = c.SourceMessageID
		}
		a.publish("site.changed", payload)
	}
	// H3: a working agent's indicator follows its current site; moving into an
	// office room (or out of an active turn) clears it instead of leaving the
	// pill stale in the previous room.
	a.applyWorkingSiteChanges(ctx, changes)
	for _, c := range changes {
		// "boss" is a principal/site row, not an agent: there is no runtime or
		// delivery for it. Only its site.changed event is emitted (above); agent
		// principals (cos/leader/niuma) get their delivery recomputed.
		if c.AgentID == shared.BossMemberID {
			continue
		}
		a.afterSiteChangeDelivery(ctx, c)
	}
}

// afterSiteChangeDelivery re-computes real-time delivery after a site change:
// pending batches for the old site are dropped, valid niuma-authored
// office-leader messages from the unflushed in-memory batch are retained and
// requeued (office guarantee; only stale old-site-room messages are dropped),
// and the backlog of the new room (seq > cursor) is queued. Boss has no
// runtime/delivery and is a no-op.
func (a *App) afterSiteChangeDelivery(ctx context.Context, c SiteChange) {
	if c.AgentID == "" || c.AgentID == shared.BossMemberID || c.CurrentRoomID == "" {
		return
	}
	// Stop and take the unflushed window first so it cannot be flushed stale
	// while the site change is being applied; stale persisted rows are then
	// cancelled, and only valid office-leader messages are salvaged.
	// Concurrency residual (recorded follow-up): a newer message enqueued by
	// another goroutine between takeAgent and the final enqueue may land ahead
	// of retained messages; no message is lost or duplicated, only cross-room
	// ordering can shift.
	discarded := a.dispatcher.takeAgent(c.AgentID)
	// M6.5: pending/dispatched rows for the old site are cancelled (failed
	// "site changed", cursor untouched) before the new site's backlog is queued.
	a.cancelStaleSiteDeliveries(ctx, c.AgentID, c.CurrentRoomID)
	retained := a.retainedOfficeLeaderMessages(ctx, c.AgentID, discarded)
	a.enqueueBacklogWithRetained(ctx, c.AgentID, c.CurrentRoomID, retained)
}

// enqueueBacklog queues top-level messages of roomID with seq > the agent's
// cursor (backlog catch-up after a site change / room_enter / meeting enter or
// leave). It never advances cursors; the delivery flush does that after Send.
func (a *App) enqueueBacklog(ctx context.Context, agentID, roomID string) {
	a.enqueueBacklogWithRetained(ctx, agentID, roomID, nil)
}

// enqueueBacklogWithRetained queues the new room's backlog together with any
// office-leader messages retained from the unflushed pre-site-change batch. The
// two sets are merged/deduped in the same coalesced dispatch so a retained
// handback is neither lost nor sent twice, and stale old-site messages remain
// dropped. It never advances cursors; the delivery flush does that after Send.
func (a *App) enqueueBacklogWithRetained(ctx context.Context, agentID, roomID string, retained []shared.Message) {
	if agentID == "" || agentID == shared.BossMemberID || roomID == "" {
		return // boss is a principal without a runtime/delivery queue
	}
	// M6.5: never queue a backlog message that is already covered by a
	// pending/dispatched delivery row for this agent (avoids duplicate seqs for
	// the same message when replay and backlog overlap).
	pendingIDs := a.pendingDeliveryMessageIDs(ctx, agentID)
	retainedKept := make([]shared.Message, 0, len(retained))
	for _, m := range retained {
		if !pendingIDs[m.ID] {
			retainedKept = append(retainedKept, m)
		}
	}

	var backlog []shared.Message
	cursor, err := a.store.CursorGet(ctx, agentID, rooms.RoomScope(roomID))
	if err != nil {
		a.log.Warn("backlog cursor read failed", "agentId", agentID, "roomId", roomID, "error", err)
	} else if msgs, err := a.store.RoomMessagesAfter(ctx, roomID, cursor, 500); err != nil {
		a.log.Warn("backlog read failed", "agentId", agentID, "roomId", roomID, "error", err)
	} else {
		kept := make([]shared.Message, 0, len(msgs))
		for _, m := range msgs {
			if m.AuthorID == agentID || pendingIDs[m.ID] {
				continue
			}
			visible, verr := a.messageVisibleIgnoringSite(ctx, a.store, agentID, m)
			if verr != nil {
				a.log.Warn("backlog visibility check failed", "agentId", agentID, "messageId", m.ID, "error", verr)
				continue
			}
			if !visible {
				continue
			}
			kept = append(kept, m)
		}
		backlog = kept
	}
	combined := queueSiteChangeMessages(roomID, retainedKept, backlog)
	if len(combined) == 0 {
		return
	}
	a.dispatcher.enqueue(agentID, combined, roomID)
}

// fanoutRoomMessage queues one new message for every agent member currently
// sited in the room (site == room_id), excluding the author. Members sited
// elsewhere keep it as backlog (readable via room_read).
//
// Office exception: an office room is the leader's own shared team room. When
// a niuma member authors a message in its office, that office's leader is also
// queued even if the leader's current site is elsewhere (leader room, meeting,
// ...) — the leader's site is not changed and no other member/room is added.
// If the leader is already sited in the office, it is still queued exactly once.
func (a *App) fanoutRoomMessage(ctx context.Context, roomID, authorAgentID string, msg shared.Message) {
	for _, agentID := range a.fanoutRecipients(ctx, roomID, authorAgentID, msg) {
		a.dispatcher.enqueue(agentID, []shared.Message{msg}, roomID)
	}
}

// fanoutRecipients resolves the agents a new room message should be queued
// for (author excluded), applying office routing and the non-office site rule.
func (a *App) fanoutRecipients(ctx context.Context, roomID, authorAgentID string, msg shared.Message) []string {
	if room, found, rerr := a.store.GetRoom(ctx, roomID); rerr != nil {
		a.log.Warn("load room for fanout failed", "roomId", roomID, "error", rerr)
		return nil
	} else if found && room.Kind == shared.RoomOffice {
		roles, merr := a.loadOfficeMemberRoles(ctx, a.store, roomID)
		if merr != nil {
			a.log.Warn("load office members for fanout failed", "roomId", roomID, "error", merr)
			return nil
		}
		if officeRoutableAuthor(roles, msg) {
			out := make([]string, 0, len(roles.roles))
			for memberID := range roles.roles {
				if memberID == "" || memberID == authorAgentID || memberID == msg.AuthorID {
					continue
				}
				addressed, aerr := a.officeMessageAddressedToRole(ctx, a.store, roles, memberID, msg)
				if aerr != nil {
					a.log.Warn("office fanout routing check failed", "roomId", roomID, "memberId", memberID, "messageId", msg.ID, "error", aerr)
					continue
				}
				if addressed {
					out = append(out, memberID)
				}
			}
			return out
		}
	}
	members, err := a.store.RoomAgentMembers(ctx, roomID)
	if err != nil {
		a.log.Warn("list room agents failed", "roomId", roomID, "error", err)
		return nil
	}
	officeLeaderID := ""
	if leaderID, ok, rerr := a.officeLeaderForNiumaMessage(ctx, a.store, msg); rerr != nil {
		a.log.Warn("resolve office leader for fanout failed", "roomId", roomID, "messageId", msg.ID, "error", rerr)
	} else if ok {
		officeLeaderID = leaderID
	}
	seen := make(map[string]bool, len(members))
	out := make([]string, 0, len(members))
	for _, m := range members {
		if m.AgentID == "" || m.AgentID == authorAgentID || m.AgentID == msg.AuthorID || seen[m.AgentID] {
			continue
		}
		// Office-leader delivery: queued once regardless of the leader's site
		// (covers both sited-in-office and sited-elsewhere without duplication).
		if m.AgentID == officeLeaderID {
			seen[m.AgentID] = true
			out = append(out, m.AgentID)
			continue
		}
		siteRoomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, m.AgentID)
		if serr != nil || !ok || siteRoomID != roomID {
			continue
		}
		seen[m.AgentID] = true
		out = append(out, m.AgentID)
	}
	return out
}

// enqueueSendBatch merges every outbound message from one room_say/boss-send
// (thread invites plus normal fanout) per recipient, sorts each recipient's
// list by room-global seq and enqueues it once, so invite + normal fanout
// cannot interleave or invert order across the coalescing timer. latest_seq in
// the resulting envelope is therefore the batch's maximum seq.
func (a *App) enqueueSendBatch(ctx context.Context, roomID, authorAgentID string, msgs []shared.Message, invites []pendingThreadInvite) {
	byAgent := map[string][]shared.Message{}
	order := make([]string, 0)
	add := func(agentID string, batch ...shared.Message) {
		if agentID == "" {
			return
		}
		if _, ok := byAgent[agentID]; !ok {
			order = append(order, agentID)
		}
		byAgent[agentID] = append(byAgent[agentID], batch...)
	}
	for _, inv := range invites {
		add(inv.agentID, inv.messages...)
	}
	for _, m := range msgs {
		for _, target := range a.fanoutRecipients(ctx, roomID, authorAgentID, m) {
			add(target, m)
		}
	}
	for _, agentID := range order {
		batch := byAgent[agentID]
		sort.SliceStable(batch, func(i, j int) bool { return batch[i].Seq < batch[j].Seq })
		seen := make(map[string]bool, len(batch))
		dedup := make([]shared.Message, 0, len(batch))
		for _, m := range batch {
			if m.ID != "" && seen[m.ID] {
				continue
			}
			if m.ID != "" {
				seen[m.ID] = true
			}
			dedup = append(dedup, m)
		}
		a.dispatcher.enqueue(agentID, dedup, roomID)
	}
}

// normalizeMentions trims, drops empties, dedupes while preserving order.
func normalizeMentions(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// validateBossMentions enforces that boss HTTP mentions are current agent
// members of the room (D3 §13.7: mentions must be room members).
func (a *App) validateBossMentions(ctx context.Context, q ports.Queries, roomID string, in []string) ([]string, *shared.Error) {
	mentions := normalizeMentions(in)
	for _, id := range mentions {
		if id == shared.BossMemberID {
			return nil, shared.BadArg("mentions must be agent ids of current room members")
		}
		if _, found, err := q.GetRoomMemberByAgent(ctx, roomID, id); err != nil {
			return nil, internal(err)
		} else if !found {
			return nil, shared.BadArg("mention " + id + " is not a member of this room")
		}
	}
	return mentions, nil
}

// applySendSiteRulesTx applies the M7 send/recall rules for one successfully
// inserted room message inside the transaction:
//   - the sender's site becomes the room (cos excepted: it follows boss);
//   - boss posting anything in a leader room force-recalls that leader;
//   - boss/cos mentions force-recall member targets (leaders/niuma), never
//     cos/boss and never non-members.
func (a *App) applySendSiteRulesTx(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, msgID string, mentions []string) ([]SiteChange, error) {
	var changes []SiteChange
	isBoss := actor.Role == shared.RoleBoss
	isCoS := actor.Role == shared.RoleCoS
	if actor.Role != shared.RoleLeader && actor.Role != shared.RoleNiuma && !isBoss && !isCoS {
		return changes, nil
	}
	if !isCoS {
		cs, err := a.ApplySiteChangeTx(ctx, q, actor.ID, room.ID, SiteReasonSend, actor.ID, msgID)
		if err != nil {
			return changes, err
		}
		changes = append(changes, cs...)
	}
	if isBoss && room.Kind == shared.RoomLeader {
		members, err := q.RoomAgentMembers(ctx, room.ID)
		if err != nil {
			return changes, err
		}
		for _, m := range members {
			if m.Role != shared.RoleLeader || m.AgentID == "" {
				continue
			}
			cs, err := a.ApplySiteChangeTx(ctx, q, m.AgentID, room.ID, SiteReasonForceRecall, actor.ID, msgID)
			if err != nil {
				return changes, err
			}
			changes = append(changes, cs...)
		}
	}
	if isBoss || isCoS {
		for _, target := range normalizeMentions(mentions) {
			if target == shared.BossMemberID || target == actor.ID {
				continue
			}
			targetAgent, found, err := q.GetAgent(ctx, target)
			if err != nil {
				return changes, err
			}
			if !found || targetAgent.Role == shared.RoleCoS {
				continue // cos site already follows boss; unknown ids are ordinary text
			}
			if _, member, err := q.GetRoomMemberByAgent(ctx, room.ID, target); err != nil {
				return changes, err
			} else if !member {
				continue
			}
			cs, err := a.ApplySiteChangeTx(ctx, q, target, room.ID, SiteReasonForceRecall, actor.ID, msgID)
			if err != nil {
				return changes, err
			}
			changes = append(changes, cs...)
		}
	}
	return changes, nil
}

// EnterMeetingSitesTx moves every meeting participant to the meeting room
// inside the caller's transaction (boss first, cos follows; members
// already in the room produce no change). Caller publishes the returned changes.
func (a *App) EnterMeetingSitesTx(ctx context.Context, q ports.Queries, roomID string, participants []shared.MeetingParticipant, actor string) ([]SiteChange, error) {
	var changes []SiteChange
	seen := map[string]bool{}
	for _, p := range participants {
		if p.AgentID != shared.BossMemberID {
			continue
		}
		cs, err := a.ApplySiteChangeTx(ctx, q, shared.BossMemberID, roomID, SiteReasonMeetingEnter, actor, "")
		if err != nil {
			return changes, err
		}
		changes = append(changes, cs...)
		seen[p.AgentID] = true
	}
	for _, p := range participants {
		if p.AgentID == "" || seen[p.AgentID] || p.Role == shared.RoleCoS || p.AgentID == shared.BossMemberID {
			continue
		}
		if _, found, err := q.GetAgent(ctx, p.AgentID); err != nil {
			return changes, err
		} else if !found {
			continue
		}
		cs, err := a.ApplySiteChangeTx(ctx, q, p.AgentID, roomID, SiteReasonMeetingEnter, actor, "")
		if err != nil {
			return changes, err
		}
		changes = append(changes, cs...)
	}
	return changes, nil
}

// RestoreMeetingSitesTx restores sites after a meeting closes inside the
// caller's transaction: only participants whose current site is still the
// meeting room go back to their pre_meeting_site_id; if that room is closed or
// missing they fall back to their home room. Members already recalled elsewhere
// keep their current site. Boss moves first and carries the cos.
func (a *App) RestoreMeetingSitesTx(ctx context.Context, q ports.Queries, meeting shared.Meeting, participants []shared.MeetingParticipant, actor string) ([]SiteChange, error) {
	var changes []SiteChange
	if meeting.RoomID == "" {
		return changes, nil
	}
	preSite := func(principalID string) string {
		for _, p := range participants {
			if p.AgentID == principalID {
				return p.PreMeetingSiteID
			}
		}
		return ""
	}
	// The meeting room is already closed when this runs, so use the raw
	// agent_sites row to decide "still sited in the meeting room"; resolveSiteRoomID
	// would drop a closed room and fall back to the home room.
	currentRoom := func(principalID string) string {
		if raw := a.rawSiteRoom(ctx, q, principalID); raw != "" {
			return raw
		}
		id, _, ok, err := a.resolveSiteRoomID(ctx, q, principalID)
		if err != nil || !ok {
			return ""
		}
		return id
	}

	bossInMeeting := currentRoom(shared.BossMemberID) == meeting.RoomID
	if bossInMeeting {
		target := a.restoreTarget(ctx, q, shared.BossMemberID, preSite(shared.BossMemberID), meeting.RoomID)
		if target != "" {
			cs, err := a.ApplySiteChangeTx(ctx, q, shared.BossMemberID, target, SiteReasonMeetingLeave, actor, "")
			if err != nil {
				return changes, err
			}
			changes = append(changes, cs...)
		}
	}
	for _, p := range participants {
		if p.AgentID == "" || p.AgentID == shared.BossMemberID || p.Role == shared.RoleCoS {
			continue
		}
		if currentRoom(p.AgentID) != meeting.RoomID {
			continue
		}
		target := a.restoreTarget(ctx, q, p.AgentID, p.PreMeetingSiteID, meeting.RoomID)
		if target == "" {
			continue
		}
		cs, err := a.ApplySiteChangeTx(ctx, q, p.AgentID, target, SiteReasonMeetingLeave, actor, "")
		if err != nil {
			return changes, err
		}
		changes = append(changes, cs...)
	}
	// Invariant repair: if the boss was already recalled elsewhere while the
	// cos row still points at the meeting room, move the cos to the
	// boss's current room.
	if !bossInMeeting {
		if sec, ok, err := q.GetAgentByRole(ctx, shared.RoleCoS); err == nil && ok {
			if row, has, rerr := q.GetSite(ctx, sec.ID); rerr == nil && has && row.CurrentRoomID == meeting.RoomID {
				prevID := row.CurrentRoomID
				target := currentRoom(shared.BossMemberID)
				if target == "" {
					if home, hok, _ := a.homeRoom(ctx, q, sec.ID); hok {
						target = home.ID
					}
				}
				if target != "" && target != prevID {
					if err := q.SetSite(ctx, sec.ID, target, nowString()); err != nil {
						return changes, err
					}
					changes = append(changes, SiteChange{
						AgentID: sec.ID, Role: shared.RoleCoS, PreviousRoomID: prevID, CurrentRoomID: target,
						Reason: SiteReasonMeetingLeave, Actor: actor,
					})
					a.auditWith(ctx, q, actor, "site.change", sec.ID, target, "", map[string]any{
						"from": prevID, "to": target, "reason": SiteReasonMeetingLeave, "actor": actor, "role": shared.RoleCoS, "follows": shared.BossMemberID,
					})
				}
			}
		}
	}
	return changes, nil
}

// restoreTarget resolves where a meeting participant should land on close:
// preMeetingSiteID when that room is still open and not the meeting itself,
// otherwise the role's home room.
func (a *App) restoreTarget(ctx context.Context, q ports.Queries, principalID, preSiteID, meetingRoomID string) string {
	if preSiteID != "" && preSiteID != meetingRoomID {
		if r, found, err := q.GetRoom(ctx, preSiteID); err == nil && found && r.Status != shared.RoomClosed {
			return preSiteID
		}
	}
	home, ok, err := a.homeRoom(ctx, q, principalID)
	if err != nil || !ok {
		return ""
	}
	if home.ID == meetingRoomID {
		return ""
	}
	return home.ID
}

// rollbackAcceptanceSitesTx returns boss / leader still sited in an acceptance
// room to that leader's leader room when the acceptance closes (cos
// follows the boss). Used by the decision and manual-close paths.
func (a *App) rollbackAcceptanceSitesTx(ctx context.Context, q ports.Queries, acceptanceRoomID, leaderID, actor, sourceMessageID string) ([]SiteChange, error) {
	var changes []SiteChange
	if acceptanceRoomID == "" {
		return changes, nil
	}
	leaderRoomID := ""
	if leaderID != "" {
		if room, ok, err := q.LeaderRoomForAgent(ctx, leaderID); err == nil && ok {
			leaderRoomID = room.ID
		}
	}
	if leaderRoomID == "" {
		// fall back to whichever home room the leader resolves to
		if room, ok, err := a.homeRoom(ctx, q, leaderID); err == nil && ok {
			leaderRoomID = room.ID
		}
	}
	if leaderRoomID == "" {
		return changes, nil
	}
	// The acceptance room is already closed when this runs: the raw agent_sites
	// row (not resolveSiteRoomID, which would fall back to home) tells whether
	// the principal is still sited in the acceptance room.
	if a.rawSiteRoom(ctx, q, shared.BossMemberID) == acceptanceRoomID {
		cs, cerr := a.ApplySiteChangeTx(ctx, q, shared.BossMemberID, leaderRoomID, SiteReasonAcceptanceClose, actor, sourceMessageID)
		if cerr != nil {
			return changes, cerr
		}
		changes = append(changes, cs...)
	}
	if leaderID != "" && leaderID != shared.BossMemberID {
		if a.rawSiteRoom(ctx, q, leaderID) == acceptanceRoomID {
			cs, cerr := a.ApplySiteChangeTx(ctx, q, leaderID, leaderRoomID, SiteReasonAcceptanceClose, actor, sourceMessageID)
			if cerr != nil {
				return changes, cerr
			}
			changes = append(changes, cs...)
		}
	}
	// cos sits with the boss; if the boss was not in the acceptance room
	// but the cos row is (drift), move it to the boss's current room.
	if sec, ok, err := q.GetAgentByRole(ctx, shared.RoleCoS); err == nil && ok {
		if row, has, rerr := q.GetSite(ctx, sec.ID); rerr == nil && has && row.CurrentRoomID == acceptanceRoomID {
			target := ""
			if bossRoom, _, bok, berr := a.resolveSiteRoomID(ctx, q, shared.BossMemberID); berr == nil && bok && bossRoom != acceptanceRoomID {
				target = bossRoom
			}
			if target == "" {
				target = leaderRoomID
			}
			if err := q.SetSite(ctx, sec.ID, target, nowString()); err != nil {
				return changes, err
			}
			changes = append(changes, SiteChange{
				AgentID: sec.ID, Role: shared.RoleCoS, PreviousRoomID: acceptanceRoomID, CurrentRoomID: target,
				Reason: SiteReasonAcceptanceClose, Actor: actor, SourceMessageID: sourceMessageID,
			})
			a.auditWith(ctx, q, actor, "site.change", sec.ID, target, sourceMessageID, map[string]any{
				"from": acceptanceRoomID, "to": target, "reason": SiteReasonAcceptanceClose, "actor": actor, "role": shared.RoleCoS, "follows": shared.BossMemberID,
			})
		}
	}
	return changes, nil
}

// cosAgent returns the singleton cos when it exists.
func (a *App) cosAgent(ctx context.Context) (shared.Agent, bool, error) {
	ag, ok, err := a.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil {
		return shared.Agent{}, false, internal(err)
	}
	return ag, ok, nil
}
