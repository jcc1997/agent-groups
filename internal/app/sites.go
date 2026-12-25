package app

import (
	"context"
	"sort"
	"strings"

	"agent-groups/internal/domain/ports"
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
// leader → own leader room; niuma → its team office; cos → CoS Chat (the
// unique boss room); boss → none (Boss has no site).
func (a *App) homeRoom(ctx context.Context, q ports.Queries, principalID string) (shared.Room, bool, error) {
	role, _, ok, err := a.principalProfile(ctx, q, principalID)
	if err != nil || !ok {
		return shared.Room{}, false, err
	}
	switch role {
	case shared.RoleBoss:
		return shared.Room{}, false, nil
	case shared.RoleCoS:
		if r, found, err := q.BossRoom(ctx); err != nil {
			return shared.Room{}, false, err
		} else if found {
			return r, true, nil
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
		return shared.Room{}, false, nil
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

// resolveSiteRoomID returns the effective current room of a principal.
// Fixed roles ignore any persisted row: CoS is always in the unique CoS Chat
// (boss room) and Niuma is always in its team office. Boss has no site.
// Leader resolves from its agent_sites row when the room is open, else home.
// Pure read (no writes).
func (a *App) resolveSiteRoomID(ctx context.Context, q ports.Queries, principalID string) (roomID, role string, ok bool, err error) {
	role, _, found, err := a.principalProfile(ctx, q, principalID)
	if err != nil || !found {
		return "", "", false, err
	}
	switch role {
	case shared.RoleBoss:
		return "", role, false, nil
	case shared.RoleCoS:
		room, found, rerr := q.BossRoom(ctx)
		if rerr != nil || !found {
			return "", role, false, rerr
		}
		return room.ID, role, true, nil
	case shared.RoleNiuma:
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

// CurrentSite returns the resolved site projection for an agent principal:
// {agentId, role, displayName, currentRoomId, room, updatedAt}. Boss has no
// site (NOT_FOUND). Fixed roles (CoS / Niuma) ignore and lazily repair any
// stale persisted row to their permanent room.
func (a *App) CurrentSite(ctx context.Context, principalID string) (shared.Site, error) {
	role, name, ok, err := a.principalProfile(ctx, a.store, principalID)
	if err != nil {
		return shared.Site{}, internal(err)
	}
	if !ok {
		return shared.Site{}, shared.NotFound("principal not found")
	}
	if role == shared.RoleBoss {
		return shared.Site{}, shared.NotFound("boss has no site")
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
	if role == shared.RoleCoS || role == shared.RoleNiuma {
		if site, has, serr := a.store.GetSite(ctx, principalID); serr == nil && (!has || site.CurrentRoomID != room.ID) {
			now := nowString()
			if werr := a.store.SetSite(ctx, principalID, room.ID, now); werr == nil {
				updatedAt = now
			} else {
				a.log.Warn("repair fixed site row failed", "agentId", principalID, "role", role, "roomId", room.ID, "error", werr)
			}
		}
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

// ListSites implements GET /api/v1/sites: every agent principal, cos +
// leaders + niuma (archived agents excluded; Boss has no site). Order: cos,
// leaders, niuma.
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
	out := make([]shared.Site, 0, len(sortAgents))
	for _, ag := range sortAgents {
		site, serr := a.CurrentSite(ctx, ag.ID)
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
// only evidence of where the principal was sited). Boss has no site; fixed
// roles resolve to their permanent room instead of trusting a stale row.
func (a *App) rawSiteRoom(ctx context.Context, q ports.Queries, principalID string) string {
	if role, _, found, err := a.principalProfile(ctx, q, principalID); err == nil && found {
		switch role {
		case shared.RoleBoss:
			return ""
		case shared.RoleCoS, shared.RoleNiuma:
			if roomID, _, ok, rerr := a.resolveSiteRoomID(ctx, q, principalID); rerr == nil && ok {
				return roomID
			}
			return ""
		}
	}
	if row, has, err := q.GetSite(ctx, principalID); err == nil && has {
		return row.CurrentRoomID
	}
	return ""
}

// normalizeFixedSites corrects legacy persisted site rows on startup: Boss has
// no site row, CoS is always in CoS Chat, and Niuma is always in its team
// office. Leader sites remain authoritative. Best-effort (logs, never blocks
// startup).
func (a *App) normalizeFixedSites(ctx context.Context) {
	if err := a.store.DeleteSite(ctx, shared.BossMemberID); err != nil {
		a.log.Warn("remove boss site row failed", "error", err)
	}
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("normalize fixed sites: list agents failed", "error", err)
		return
	}
	now := nowString()
	for _, ag := range agents {
		if ag.Role != shared.RoleCoS && ag.Role != shared.RoleNiuma {
			continue
		}
		roomID, _, ok, rerr := a.resolveSiteRoomID(ctx, a.store, ag.ID)
		if rerr != nil || !ok || roomID == "" {
			continue
		}
		row, has, gerr := a.store.GetSite(ctx, ag.ID)
		if gerr == nil && has && row.CurrentRoomID == roomID {
			continue
		}
		if serr := a.store.SetSite(ctx, ag.ID, roomID, now); serr != nil {
			a.log.Warn("normalize fixed site row failed", "agentId", ag.ID, "role", ag.Role, "roomId", roomID, "error", serr)
		}
	}
}

// ApplySiteChangeTx moves one principal's site inside an open transaction and
// writes the audit row. Only Leaders have a movable site: Boss has no site,
// CoS is fixed to CoS Chat, and Niuma is fixed to its team office, so those
// roles are no-ops returning no changes. It returns the changes to publish
// after commit.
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
	if role == shared.RoleBoss || role == shared.RoleCoS || role == shared.RoleNiuma {
		return nil, nil // boss has no site; cos/niuma sites are fixed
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
	case shared.RoleLeader:
		if room.Kind != shared.RoomLeader && room.Kind != shared.RoomOffice && room.Kind != shared.RoomMeeting && room.Kind != shared.RoomAcceptance {
			return nil, shared.BadArg("leader cannot be sited in a " + room.Kind + " room")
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
	a.rollbackSystemReminders(discarded)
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
	read, err := a.loadAgentReadCursors(ctx, a.store, agentID, roomID)
	if err != nil {
		a.log.Warn("backlog cursor read failed", "agentId", agentID, "roomId", roomID, "error", err)
	} else if msgs, err := a.store.RoomMessagesAfter(ctx, roomID, read.roomCursor, 500); err != nil {
		a.log.Warn("backlog read failed", "agentId", agentID, "roomId", roomID, "error", err)
	} else {
		kept := make([]shared.Message, 0, len(msgs))
		for _, m := range msgs {
			if pendingIDs[m.ID] {
				continue
			}
			unread, uerr := a.messageUnreadIgnoringSite(ctx, a.store, agentID, m, read, read.roomCursor)
			if uerr != nil {
				a.log.Warn("backlog unread check failed", "agentId", agentID, "messageId", m.ID, "error", uerr)
				continue
			}
			if !unread {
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
	a.triggerNoticeForRoom(ctx, roomID, authorAgentID)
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
	if len(msgs) > 0 {
		a.triggerNoticeForRoom(ctx, roomID, authorAgentID)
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

// applySendSiteRulesTx applies the site send/recall rules for one
// successfully inserted room message inside the transaction:
//   - only Leader speaks → site becomes the room; Boss has no site, CoS is
//     fixed to CoS Chat and Niuma is fixed to its team office;
//   - boss posting anything in a leader room force-recalls that leader;
//   - boss/cos mentions force-recall member Leaders only (CoS/Niuma sites are
//     fixed and are never pulled out; boss/unknown/non-members ignored).
func (a *App) applySendSiteRulesTx(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, msgID string, mentions []string) ([]SiteChange, error) {
	var changes []SiteChange
	isBoss := actor.Role == shared.RoleBoss
	isCoS := actor.Role == shared.RoleCoS
	if actor.Role != shared.RoleLeader && actor.Role != shared.RoleNiuma && !isBoss && !isCoS {
		return changes, nil
	}
	if actor.Role == shared.RoleLeader {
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
			if !found || targetAgent.Role != shared.RoleLeader {
				continue // fixed sites (cos/niuma) are never force-recalled; unknown ids are text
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

// applyInterruptSiteRulesTx applies the T7 interrupt force-recall: CoS in a
// Leader room pulls that room's Leader(s) to the room using the existing
// force-recall site mechanism. For a Leader in a team room, Niuma sites are
// already fixed there, so the durable data.interrupt marker is the recall
// signal and the fixed-site recall call is a no-op.
func (a *App) applyInterruptSiteRulesTx(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, msgID string) ([]SiteChange, error) {
	var changes []SiteChange
	var targetRole string
	switch {
	case actor.Role == shared.RoleCoS && room.Kind == shared.RoomLeader:
		targetRole = shared.RoleLeader
	case actor.Role == shared.RoleLeader && room.Kind == shared.RoomOffice:
		targetRole = shared.RoleNiuma
	default:
		return changes, nil
	}
	members, err := q.RoomAgentMembers(ctx, room.ID)
	if err != nil {
		return changes, err
	}
	for _, m := range members {
		if m.Role != targetRole || m.AgentID == "" || m.AgentID == actor.ID {
			continue
		}
		cs, cerr := a.ApplySiteChangeTx(ctx, q, m.AgentID, room.ID, SiteReasonForceRecall, actor.ID, msgID)
		if cerr != nil {
			return changes, cerr
		}
		changes = append(changes, cs...)
	}
	return changes, nil
}

// EnterMeetingSitesTx moves every Leader participant to the meeting room
// inside the caller's transaction. Boss has no site, CoS stays in CoS Chat
// and Niuma stays in its team office, so only Leaders move. Caller publishes
// the returned changes.
func (a *App) EnterMeetingSitesTx(ctx context.Context, q ports.Queries, roomID string, participants []shared.MeetingParticipant, actor string) ([]SiteChange, error) {
	var changes []SiteChange
	seen := map[string]bool{}
	for _, p := range participants {
		if p.AgentID == "" || p.AgentID == shared.BossMemberID || seen[p.AgentID] {
			continue
		}
		seen[p.AgentID] = true
		ag, found, err := q.GetAgent(ctx, p.AgentID)
		if err != nil {
			return changes, err
		}
		if !found || ag.Role != shared.RoleLeader {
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
// caller's transaction: only Leader participants whose current site is still
// the meeting room go back to their pre_meeting_site_id (closed/missing pre
// falls back to home). CoS/Niuma never moved, and Boss has no site, so they
// are untouched and emit no site events.
func (a *App) RestoreMeetingSitesTx(ctx context.Context, q ports.Queries, meeting shared.Meeting, participants []shared.MeetingParticipant, actor string) ([]SiteChange, error) {
	var changes []SiteChange
	if meeting.RoomID == "" {
		return changes, nil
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
	for _, p := range participants {
		if p.AgentID == "" || p.AgentID == shared.BossMemberID || p.Role == shared.RoleCoS || p.Role == shared.RoleNiuma {
			continue
		}
		ag, found, err := q.GetAgent(ctx, p.AgentID)
		if err != nil {
			return changes, err
		}
		if !found || ag.Role != shared.RoleLeader {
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

// rollbackAcceptanceSitesTx returns a Leader still sited in a legacy
// acceptance room to that leader's leader room when the acceptance closes.
// Boss has no site, CoS is fixed to CoS Chat and Niuma stays in its office.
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
	if leaderRoomID == "" && leaderID != "" {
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
	// the leader is still sited in the acceptance room.
	if leaderID != "" && leaderID != shared.BossMemberID {
		if a.rawSiteRoom(ctx, q, leaderID) == acceptanceRoomID {
			cs, cerr := a.ApplySiteChangeTx(ctx, q, leaderID, leaderRoomID, SiteReasonAcceptanceClose, actor, sourceMessageID)
			if cerr != nil {
				return changes, cerr
			}
			changes = append(changes, cs...)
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
