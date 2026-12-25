package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Unified agent notice (PRD 4.4): one shape is returned by notice_list and
// rendered into the idle push text by the same buildNotice code path.
type noticeRoom struct {
	Room   string `json:"room"`
	Name   string `json:"name"`
	Unread int    `json:"unread"`
	Latest string `json:"latest"`
}

type noticeSummary struct {
	Rooms  []noticeRoom `json:"rooms"`
	System []string     `json:"system"`
}

type noticeBuild struct {
	Summary        noticeSummary
	PendingNotices []shared.Notice
	RoomLatestSeq  map[string]int64 // latest visible unread seq per included room
}

// noticeScope is the per-(agent,room) "notified up to seq" cursor. It is
// intentionally separate from room:<id> read position: only room_read clears
// unread; notice_list and pushes update notified_seq.
func noticeScope(roomID string) string { return "notify:" + roomID }

// buildNotice builds the current unified Notice for agentID: visible unread
// rooms in role scope (ordered by oldest unread message) plus pending system
// notices rendered as one-line strings. Push and notice_list both call it.
func (a *App) buildNotice(ctx context.Context, agentID string) (noticeBuild, error) {
	out := noticeBuild{
		Summary:       noticeSummary{Rooms: []noticeRoom{}, System: []string{}},
		RoomLatestSeq: map[string]int64{},
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return out, err
	}
	if !found {
		return out, nil
	}
	notices, err := a.store.PendingNotices(ctx, agentID)
	if err != nil {
		return out, err
	}
	for _, n := range notices {
		out.PendingNotices = append(out.PendingNotices, n)
		out.Summary.System = append(out.Summary.System, noticeSystemLine(n))
	}

	siteID, _, siteOK, serr := a.resolveSiteRoomID(ctx, a.store, agentID)
	if serr != nil {
		return out, serr
	}
	if !siteOK {
		siteID = ""
	}
	candidates, err := a.noticeCandidateRooms(ctx, agent, siteID)
	if err != nil {
		return out, err
	}
	type rankedRoom struct {
		room        noticeRoom
		earliestSeq int64
		earliestAt  string
		order       int
	}
	ranked := make([]rankedRoom, 0, len(candidates))
	for i, room := range candidates {
		msgs, uerr := a.visibleUnreadMessagesForAgent(ctx, a.store, room, agent)
		if uerr != nil {
			return out, uerr
		}
		if len(msgs) == 0 {
			continue
		}
		if agent.Role == shared.RoleCoS && room.Kind == shared.RoomOffice && !noticeCoSOfficeQualifies(msgs, agent.ID) {
			continue
		}
		latest := msgs[len(msgs)-1]
		ranked = append(ranked, rankedRoom{
			room: noticeRoom{
				Room:   room.ID,
				Name:   a.noticeAuthorName(ctx, latest),
				Unread: len(msgs),
				Latest: noticeLatestText(latest),
			},
			earliestSeq: msgs[0].Seq,
			earliestAt:  msgs[0].CreatedAt,
			order:       i,
		})
		out.RoomLatestSeq[room.ID] = latest.Seq
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].earliestAt != ranked[j].earliestAt {
			return ranked[i].earliestAt < ranked[j].earliestAt
		}
		if ranked[i].earliestSeq != ranked[j].earliestSeq {
			return ranked[i].earliestSeq < ranked[j].earliestSeq
		}
		return ranked[i].order < ranked[j].order
	})
	for _, r := range ranked {
		out.Summary.Rooms = append(out.Summary.Rooms, r.room)
	}
	return out, nil
}

// noticeCandidateRooms applies the PRD role table:
//   - CoS: all Leader rooms, plus team offices (qualified later by @CoS/Boss);
//   - Leader: member Leader rooms other than the current site;
//   - Niuma: none (team office is its site, direct delivery).
func (a *App) noticeCandidateRooms(ctx context.Context, agent shared.Agent, siteID string) ([]shared.Room, error) {
	out := []shared.Room{}
	switch agent.Role {
	case shared.RoleCoS:
		rooms, err := a.store.ListRooms(ctx)
		if err != nil {
			return nil, err
		}
		for _, room := range rooms {
			if room.ID == siteID || room.Status == shared.RoomClosed {
				continue
			}
			if room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice {
				out = append(out, room)
			}
		}
	case shared.RoleLeader:
		rooms, err := a.store.ListRoomsByAgent(ctx, agent.ID)
		if err != nil {
			return nil, err
		}
		for _, room := range rooms {
			if room.ID == siteID || room.Status == shared.RoomClosed {
				continue
			}
			if room.Kind == shared.RoomLeader {
				out = append(out, room)
			}
		}
	}
	return out, nil
}

// noticeCoSOfficeQualifies reports whether a team-room unread set should
// surface to the CoS: only @CoS or Boss-authored messages qualify.
func noticeCoSOfficeQualifies(msgs []shared.Message, cosID string) bool {
	for _, m := range msgs {
		if m.AuthorID == shared.BossMemberID || m.AuthorKind == shared.AuthorBoss {
			return true
		}
		if mentionsSet(m.Mentions)[cosID] {
			return true
		}
	}
	return false
}

// visibleUnreadMessagesForAgent returns visible unread messages for one room
// under the T3c unified read predicate (room/thread cursors, own excluded,
// readVisibleForAgent office routing), ordered by seq ASC.
func (a *App) visibleUnreadMessagesForAgent(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent) ([]shared.Message, error) {
	read, err := a.loadAgentReadCursors(ctx, q, agent.ID, room.ID)
	if err != nil {
		return nil, err
	}
	out := []shared.Message{}
	after := read.roomCursor
	for {
		page, err := q.RoomMessagesAfter(ctx, room.ID, after, 500)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			unread, uerr := a.messageUnreadForAgent(ctx, q, room, agent, m, read, read.roomCursor)
			if uerr != nil {
				return nil, uerr
			}
			if unread {
				out = append(out, m)
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < 500 {
			break
		}
	}
	return out, nil
}

func (a *App) noticeAuthorName(ctx context.Context, m shared.Message) string {
	if m.AuthorID == shared.BossMemberID || m.AuthorKind == shared.AuthorBoss {
		return "Boss"
	}
	if m.AuthorID != "" {
		if ag, found, err := a.store.GetAgent(ctx, m.AuthorID); err == nil && found && strings.TrimSpace(ag.Name) != "" {
			return ag.Name
		}
	}
	return m.AuthorID
}

// noticeLatestText extracts only text content (never card/request/image/
// decision payloads), collapses to one line, and keeps the preview within 10
// runes: when longer than 10 runes it keeps the first 9 plus an ellipsis.
func noticeLatestText(m shared.Message) string {
	// Only text content parts count; card/image/request/decision objects are
	// ignored by PlainText, and a message without text yields "".
	text := strings.Join(strings.Fields(m.Content.PlainText()), " ")
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= 10 {
		return text
	}
	return string(runes[:9]) + "…"
}

// noticeSystemLine renders one pending notices-table row as a one-sentence
// system line: payload.message first (delivery.failed), then kind / payload.
func noticeSystemLine(n shared.Notice) string {
	if len(n.Payload) > 0 {
		var payload map[string]any
		if json.Unmarshal(n.Payload, &payload) == nil {
			if msg, ok := payload["message"].(string); ok && strings.TrimSpace(msg) != "" {
				return noticeOneLine(msg)
			}
		}
	}
	if kind := strings.TrimSpace(n.Kind); kind != "" {
		return noticeOneLine(kind)
	}
	if raw := strings.TrimSpace(string(n.Payload)); raw != "" {
		return noticeOneLine(raw)
	}
	return "notice"
}

func noticeOneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// renderNoticeSummary renders the same unified Notice shape into the PRD push
// text: unread section only when rooms exist, system section only when system
// lines exist.
func renderNoticeSummary(s noticeSummary) string {
	lines := make([]string, 0, len(s.Rooms)+len(s.System)+2)
	if len(s.Rooms) > 0 {
		lines = append(lines, fmt.Sprintf("unread - %d", len(s.Rooms)))
		for _, r := range s.Rooms {
			lines = append(lines, fmt.Sprintf("- %s (%d): %s", r.Name, r.Unread, r.Latest))
		}
	}
	if len(s.System) > 0 {
		lines = append(lines, fmt.Sprintf("system - %d", len(s.System)))
		for _, line := range s.System {
			lines = append(lines, "- "+line)
		}
	}
	return strings.Join(lines, "\n")
}

func (b noticeBuild) text() string { return renderNoticeSummary(b.Summary) }

// markNoticeNotified records that the included rooms were notified up to their
// latest visible unread seq and marks included system notices delivered.
func (a *App) markNoticeNotified(ctx context.Context, agentID string, b noticeBuild) error {
	now := nowString()
	for roomID, seq := range b.RoomLatestSeq {
		if seq <= 0 {
			continue
		}
		if err := a.store.CursorSet(ctx, agentID, noticeScope(roomID), seq, now); err != nil {
			return err
		}
	}
	if len(b.PendingNotices) > 0 {
		ids := make([]string, 0, len(b.PendingNotices))
		for _, n := range b.PendingNotices {
			ids = append(ids, n.ID)
		}
		if err := a.store.MarkNoticesDelivered(ctx, ids, now); err != nil {
			return err
		}
	}
	return nil
}

// noticeHasNew reports whether there is an unnotified room update (latest
// visible unread seq > notified_seq) or any pending system notice.
func (a *App) noticeHasNew(ctx context.Context, agentID string, b noticeBuild) (bool, error) {
	if len(b.PendingNotices) > 0 {
		return true, nil
	}
	for roomID, seq := range b.RoomLatestSeq {
		notified, err := a.store.CursorGet(ctx, agentID, noticeScope(roomID))
		if err != nil {
			return false, err
		}
		if seq > notified {
			return true, nil
		}
	}
	return false, nil
}

// triggerNoticeForRoom asks candidate agents (CoS plus room agent members) to
// evaluate a notice push after a new room message. It never sends directly;
// the dispatcher checks idle and unnotified state at flush time.
func (a *App) triggerNoticeForRoom(ctx context.Context, roomID, authorAgentID string) {
	if a.dispatcher == nil || roomID == "" {
		return
	}
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil || !found {
		return
	}
	if room.Kind != shared.RoomLeader && room.Kind != shared.RoomOffice {
		return
	}
	candidates := map[string]bool{}
	if sec, ok, serr := a.store.GetAgentByRole(ctx, shared.RoleCoS); serr == nil && ok {
		candidates[sec.ID] = true
	}
	if members, merr := a.store.RoomAgentMembers(ctx, roomID); merr == nil {
		for _, m := range members {
			if m.AgentID != "" {
				candidates[m.AgentID] = true
			}
		}
	}
	for agentID := range candidates {
		if agentID == "" || agentID == authorAgentID || agentID == shared.BossMemberID {
			continue
		}
		a.dispatcher.enqueueNotices(agentID)
	}
}

// scheduleNoticeCheck requests an idle-newness recheck on an agent state
// transition into idle (turn finished, delivery applied, start, recovery).
func (a *App) scheduleNoticeCheck(ctx context.Context, agentID string) {
	if a.dispatcher == nil || agentID == "" || agentID == shared.BossMemberID {
		return
	}
	if agent, found, err := a.store.GetAgent(ctx, agentID); err == nil && found && agent.Status == shared.AgentIdle {
		a.dispatcher.enqueueNotices(agentID)
	}
}

// finishNoticePushLocked runs the unified idle notice push under the per-agent
// delivery lock. When the agent is busy, unsent unnotified state is left
// intact and the dispatcher retries on the next window; once idle, new state
// is pushed as a system row and then marked notified/delivered.
func (a *App) finishNoticePushLocked(ctx context.Context, agentID string) {
	if a.pushNoticeIfIdleLocked(ctx, agentID) && a.dispatcher != nil {
		a.dispatcher.enqueueNotices(agentID)
	}
}

func (a *App) pushNoticeIfIdleLocked(ctx context.Context, agentID string) bool {
	if agentID == "" || agentID == shared.BossMemberID {
		return false
	}
	built, err := a.buildNotice(ctx, agentID)
	if err != nil {
		a.log.Warn("build notice failed", "agentId", agentID, "error", err)
		return false
	}
	hasNew, err := a.noticeHasNew(ctx, agentID, built)
	if err != nil {
		a.log.Warn("notice notified_seq read failed", "agentId", agentID, "error", err)
		return false
	}
	if !hasNew {
		return false
	}
	text := built.text()
	if text == "" {
		return false
	}
	busyRetry := func(agent shared.Agent) bool {
		if a.hasInflight(agentID) {
			return agent.Status != shared.AgentStopped && agent.Status != shared.AgentError && agent.Status != shared.AgentArchived && agent.Status != shared.AgentCreated
		}
		switch agent.Status {
		case shared.AgentStarting, shared.AgentRunning, shared.AgentStalled:
			return true
		}
		return false
	}
	agent, found, gerr := a.store.GetAgent(ctx, agentID)
	if gerr != nil || !found {
		return false
	}
	if agent.Status != shared.AgentIdle || a.hasInflight(agentID) {
		return busyRetry(agent)
	}
	// Recheck immediately before sending: if a concurrent runtime turn made the
	// agent busy after the build, skip and wait for the next idle transition.
	agent, found, gerr = a.store.GetAgent(ctx, agentID)
	if gerr != nil || !found {
		return false
	}
	if agent.Status != shared.AgentIdle || a.hasInflight(agentID) {
		return busyRetry(agent)
	}
	if !a.deliverRawSystemLocked(ctx, agentID, text) {
		return false
	}
	if err := a.markNoticeNotified(ctx, agentID, built); err != nil {
		a.log.Warn("mark notice notified failed", "agentId", agentID, "error", err)
	}
	return false
}
