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
	// SystemNotices is the additive structured mirror of System (same order):
	// kind/message/hint plus the notice payload's own structured fields
	// (issueId/url/projectId/deliveryId/agentId/...). The legacy string form
	// stays for existing consumers and now carries the hint in its display line.
	SystemNotices []map[string]any `json:"systemNotices"`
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
		Summary: noticeSummary{
			Rooms:         []noticeRoom{},
			System:        []string{},
			SystemNotices: []map[string]any{},
		},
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
		out.Summary.SystemNotices = append(out.Summary.SystemNotices, noticeSystemItem(n))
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
				Name:   a.noticeAuthorNameForAgent(ctx, agent, latest),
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
		if m.BossAuthored || m.AuthorID == shared.BossMemberID || m.AuthorKind == shared.AuthorBoss {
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

// noticeAuthorNameForAgent renders the author label for one notice viewer.
// Only the CoS sees that a CoS-authored message was actually said by Boss;
// Leader/Niuma views never carry the Boss marker or wording and see a
// legacy raw-Boss author as the CoS identity.
func (a *App) noticeAuthorNameForAgent(ctx context.Context, agent shared.Agent, m shared.Message) string {
	name := a.noticeAuthorName(ctx, m)
	if agent.Role == shared.RoleCoS {
		if m.BossAuthored {
			return name + "（Boss 说的）"
		}
		return name
	}
	if m.BossAuthored || m.AuthorID == shared.BossMemberID || m.AuthorKind == shared.AuthorBoss {
		if cos, ok, err := a.cosAgent(ctx); err == nil && ok && strings.TrimSpace(cos.Name) != "" {
			return cos.Name
		}
		return "CoS"
	}
	return name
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

// noticePayloadMap decodes one notice payload object; nil when empty/invalid.
func noticePayloadMap(n shared.Notice) map[string]any {
	if len(n.Payload) == 0 {
		return nil
	}
	var payload map[string]any
	if json.Unmarshal(n.Payload, &payload) != nil {
		return nil
	}
	return payload
}

// noticeSystemBaseLine is the legacy one-line display text for one pending
// notices-table row: payload.message first (delivery.failed/agent.error/work.changed),
// then kind / payload.
func noticeSystemBaseLine(n shared.Notice) string {
	if payload := noticePayloadMap(n); payload != nil {
		if msg, ok := payload["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return noticeOneLine(msg)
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

// noticeSystemContextKeys are the payload identifiers shown in the one-line
// display alongside the message; only keys present in the payload are rendered.
// The complete payload fields stay available in Summary.SystemNotices.
var noticeSystemContextKeys = []string{"issueId", "url", "projectId", "deliveryId", "agentId"}

func noticeSystemContext(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	parts := make([]string, 0, len(noticeSystemContextKeys))
	for _, key := range noticeSystemContextKeys {
		v, ok := payload[key]
		if !ok || v == nil {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "" {
			continue
		}
		parts = append(parts, key+"="+s)
	}
	if len(parts) == 0 {
		return ""
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func noticeSystemHint(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	hint, _ := payload["hint"].(string)
	return noticeOneLine(hint)
}

// noticeSystemLine renders one pending notices-table row as a one-line system
// line: the base message, the payload hint (when present) and the payload's
// context identifiers (when present). Pending payload hints were written per
// notice recipient; keeping them here makes the idle push carry the same text
// that notice_list returns.
func noticeSystemLine(n shared.Notice) string {
	payload := noticePayloadMap(n)
	line := noticeSystemBaseLine(n)
	if hint := noticeSystemHint(payload); hint != "" {
		line += " — " + hint
	}
	if ctx := noticeSystemContext(payload); ctx != "" {
		line += " " + ctx
	}
	return line
}

// noticeSystemItem is the structured mirror of one system line: kind,
// message and hint plus every payload field the producer actually wrote
// (issueId/url/projectId/deliveryId/agentId/...). Payload "kind" (the error
// category on agent.error) is preserved as "errorKind" so it does not collide
// with the notice kind.
func noticeSystemItem(n shared.Notice) map[string]any {
	item := map[string]any{}
	payload := noticePayloadMap(n)
	noticeKind := strings.TrimSpace(n.Kind)
	for k, v := range payload {
		if k == "kind" {
			if ks, _ := v.(string); ks != "" && ks != noticeKind {
				item["errorKind"] = v
			}
			continue
		}
		item[k] = v
	}
	if n.ID != "" {
		item["id"] = n.ID
	}
	if noticeKind != "" {
		item["kind"] = noticeKind
	} else if _, ok := item["kind"]; !ok {
		item["kind"] = ""
	}
	if msg, _ := item["message"].(string); strings.TrimSpace(msg) == "" {
		item["message"] = noticeSystemBaseLine(n)
	}
	if hint, _ := item["hint"].(string); strings.TrimSpace(hint) == "" {
		delete(item, "hint")
	} else {
		item["hint"] = noticeOneLine(hint)
	}
	return item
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

// noticeSnapshot is persisted with the system delivery row carrying a notice
// push. It captures the exact push side effects (per-room notified_seq and
// pending notice ids) plus the rendered text so replay can resend the same
// notice row or settle an applied ack without re-pushing a duplicate.
type noticeSnapshot struct {
	NotifiedSeq map[string]int64 `json:"notifiedSeq,omitempty"`
	NoticeIDs   []string         `json:"noticeIds,omitempty"`
	Text        string           `json:"text"`
}

func snapshotOfBuild(b noticeBuild) noticeSnapshot {
	snap := noticeSnapshot{Text: b.text()}
	if len(b.RoomLatestSeq) > 0 {
		snap.NotifiedSeq = make(map[string]int64, len(b.RoomLatestSeq))
		for roomID, seq := range b.RoomLatestSeq {
			if seq > 0 {
				snap.NotifiedSeq[roomID] = seq
			}
		}
	}
	if len(b.PendingNotices) > 0 {
		snap.NoticeIDs = make([]string, 0, len(b.PendingNotices))
		for _, n := range b.PendingNotices {
			snap.NoticeIDs = append(snap.NoticeIDs, n.ID)
		}
	}
	return snap
}

func encodeNoticeSnapshot(snap noticeSnapshot) string {
	raw, err := json.Marshal(snap)
	if err != nil {
		return ""
	}
	return string(raw)
}

func parseNoticeSnapshot(raw string) (noticeSnapshot, bool) {
	var snap noticeSnapshot
	if strings.TrimSpace(raw) == "" {
		return snap, false
	}
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return noticeSnapshot{}, false
	}
	if strings.TrimSpace(snap.Text) == "" && len(snap.NotifiedSeq) == 0 && len(snap.NoticeIDs) == 0 {
		return noticeSnapshot{}, false
	}
	return snap, true
}

// applyNoticeSnapshot applies the push side effects recorded in the snapshot:
// advance each included room's notified_seq and mark included system notices
// delivered. It is idempotent and must run only after the notice row is known
// to have been applied/sent (or on replay settlement), never on transport
// failure before delivery.
func (a *App) applyNoticeSnapshot(ctx context.Context, agentID string, snap noticeSnapshot) error {
	now := nowString()
	for roomID, seq := range snap.NotifiedSeq {
		if seq <= 0 {
			continue
		}
		if err := a.store.CursorSet(ctx, agentID, noticeScope(roomID), seq, now); err != nil {
			return err
		}
	}
	if len(snap.NoticeIDs) > 0 {
		if err := a.store.MarkNoticesDelivered(ctx, snap.NoticeIDs, now); err != nil {
			return err
		}
	}
	return nil
}

// markNoticeNotified records that the included rooms were notified up to their
// latest visible unread seq and marks included system notices delivered.
func (a *App) markNoticeNotified(ctx context.Context, agentID string, b noticeBuild) error {
	return a.applyNoticeSnapshot(ctx, agentID, snapshotOfBuild(b))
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

// noticeSnapshotSatisfied reports whether all side effects captured in the
// snapshot are already recorded (for example notice_list pulled the same
// notice while a transport-failed notice row was pending). Replaying such a
// row should settle it without pushing the same notice again.
func (a *App) noticeSnapshotSatisfied(ctx context.Context, agentID string, snap noticeSnapshot) bool {
	hasState := false
	for roomID, seq := range snap.NotifiedSeq {
		if seq <= 0 {
			continue
		}
		hasState = true
		cur, err := a.store.CursorGet(ctx, agentID, noticeScope(roomID))
		if err != nil || cur < seq {
			return false
		}
	}
	if len(snap.NoticeIDs) > 0 {
		hasState = true
		pending, err := a.store.PendingNotices(ctx, agentID)
		if err != nil {
			return false
		}
		pendingSet := make(map[string]bool, len(pending))
		for _, n := range pending {
			pendingSet[n.ID] = true
		}
		for _, id := range snap.NoticeIDs {
			if pendingSet[id] {
				return false
			}
		}
	}
	return hasState
}

// hasPendingNoticeSystemRow reports whether agentID has a pending/dispatched
// snapshot-backed notice system row that should be replayed before building a
// fresh notice (preventing duplicate pushes while a transport failure awaits
// replay).
func (a *App) hasPendingNoticeSystemRow(ctx context.Context, agentID string) bool {
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		return false
	}
	for _, row := range rows {
		if row.RoomID == "system" && row.NoticeSnapshot != "" {
			return true
		}
	}
	return false
}

// finishNoticePushLocked runs the unified idle notice push under the per-agent
// delivery lock. Busy agents are skipped without rescheduling: every idle
// transition path calls scheduleNoticeCheck, so there is no per-window scan
// loop while an agent is busy. Once idle, new state is pushed as a snapshot-
// backed system row and its side effects are applied only after send success.
func (a *App) finishNoticePushLocked(ctx context.Context, agentID string) {
	a.pushNoticeIfIdleLocked(ctx, agentID)
}

func (a *App) pushNoticeIfIdleLocked(ctx context.Context, agentID string) {
	if agentID == "" || agentID == shared.BossMemberID {
		return
	}
	// Check idle before any notice build/scan; busy agents are left to the
	// idle transition hook instead of polling every delivery window.
	if agent, found, err := a.store.GetAgent(ctx, agentID); err != nil || !found ||
		agent.Status != shared.AgentIdle || a.hasInflight(agentID) {
		return
	}
	// If an older notice snapshot row is still pending, replay it first: it
	// may apply the snapshot (so a new build must not duplicate it), and if it
	// remains transport-pending the auto-drain/backoff owns the retry. Do not
	// replay unrelated pending room rows here: idle notice checks must not
	// change room delivery retry counts.
	if a.hasPendingNoticeSystemRow(ctx, agentID) {
		// Replay the existing snapshot row and stop here whether it succeeds
		// (snapshot applied) or fails (terminal/abandoned). Never rebuild a new
		// notice row in the same flush after a notice-row attempt, or a terminal
		// error would immediately create another row; external triggers retry.
		a.replayPendingForAgentLocked(ctx, agentID)
		return
	}
	built, err := a.buildNotice(ctx, agentID)
	if err != nil {
		a.log.Warn("build notice failed", "agentId", agentID, "error", err)
		return
	}
	hasNew, err := a.noticeHasNew(ctx, agentID, built)
	if err != nil {
		a.log.Warn("notice notified_seq read failed", "agentId", agentID, "error", err)
		return
	}
	if !hasNew {
		return
	}
	text := built.text()
	if text == "" {
		return
	}
	// Recheck immediately before sending: if a concurrent runtime turn made
	// the agent busy after the build, skip and wait for the next idle hook.
	if agent, found, err := a.store.GetAgent(ctx, agentID); err != nil || !found ||
		agent.Status != shared.AgentIdle || a.hasInflight(agentID) {
		return
	}
	snapshotJSON := encodeNoticeSnapshot(snapshotOfBuild(built))
	if snapshotJSON == "" {
		a.log.Warn("encode notice snapshot failed", "agentId", agentID)
		return
	}
	a.deliverSystemRowLocked(ctx, agentID, text, snapshotJSON)
}
