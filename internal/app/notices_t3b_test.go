package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

func t3bInsertMessage(t *testing.T, e *m7Env, roomID string, seq int64, threadRootID, authorID, authorKind string,
	content shared.Content, kind string, mentions []string, createdAt string) shared.Message {
	t.Helper()
	if kind == "" {
		kind = shared.MessageText
	}
	if mentions == nil {
		mentions = []string{}
	}
	if createdAt == "" {
		createdAt = nowString()
	}
	mj, err := json.Marshal(mentions)
	if err != nil {
		t.Fatalf("marshal mentions: %v", err)
	}
	m := shared.Message{
		ID: fmt.Sprintf("msg_t3b_%s_%d", roomID, seq), RoomID: roomID,
		ThreadRootID: threadRootID, Seq: seq,
		AuthorID: authorID, AuthorKind: authorKind,
		Content: content, Kind: kind, Mentions: mj,
		Data: json.RawMessage("{}"), CreatedAt: createdAt,
	}
	if err := e.store.InsertMessage(e.ctx, m); err != nil {
		t.Fatalf("insert message seq %d in %s: %v", seq, roomID, err)
	}
	return m
}

func t3bListNotice(t *testing.T, e *m7Env, agentID string) map[string]any {
	t.Helper()
	out, terr := e.callTool(agentID, "notice_list", map[string]any{})
	if terr != nil {
		t.Fatalf("notice_list %s: %v", agentID, terr)
	}
	return out
}

func t3bNoticeRooms(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["rooms"].([]any)
	if !ok {
		t.Fatalf("notice rooms = %#v, want array", out["rooms"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		res = append(res, item.(map[string]any))
	}
	return res
}

func t3bNoticeSystem(t *testing.T, out map[string]any) []string {
	t.Helper()
	raw, ok := out["system"].([]any)
	if !ok {
		t.Fatalf("notice system = %#v, want array", out["system"])
	}
	res := make([]string, 0, len(raw))
	for _, item := range raw {
		res = append(res, item.(string))
	}
	return res
}

// t3bNoticeToolText renders a notice_list response with the PRD text format so
// tests can compare pull output with the pushed text.
func t3bNoticeToolText(t *testing.T, out map[string]any) string {
	t.Helper()
	rooms := t3bNoticeRooms(t, out)
	system := t3bNoticeSystem(t, out)
	lines := make([]string, 0, len(rooms)+len(system)+2)
	if len(rooms) > 0 {
		lines = append(lines, fmt.Sprintf("unread - %d", len(rooms)))
		for _, r := range rooms {
			lines = append(lines, fmt.Sprintf("- %s (%d): %s", r["name"].(string), int(r["unread"].(float64)), r["latest"].(string)))
		}
	}
	if len(system) > 0 {
		lines = append(lines, fmt.Sprintf("system - %d", len(system)))
		for _, line := range system {
			lines = append(lines, "- "+line)
		}
	}
	return strings.Join(lines, "\n")
}

func t3bNoticePushTexts(e *m7Env, agentID string) []string {
	out := []string{}
	for _, s := range e.rt.sendsFor(agentID) {
		if strings.HasPrefix(s.text, "unread -") || strings.HasPrefix(s.text, "system -") {
			out = append(out, s.text)
		}
	}
	return out
}

func t3bWaitNoticePush(t *testing.T, e *m7Env, agentID string, n int) string {
	t.Helper()
	var pushes []string
	waitUntil(t, fmt.Sprintf("agent %s receives notice push #%d", agentID, n), func() bool {
		pushes = t3bNoticePushTexts(e, agentID)
		return len(pushes) >= n
	})
	return pushes[n-1]
}

func t3bSetIdle(t *testing.T, e *m7Env, agentID string) {
	t.Helper()
	if err := e.store.UpdateAgentStatus(e.ctx, agentID, shared.AgentIdle, "", nowString()); err != nil {
		t.Fatalf("set %s idle: %v", agentID, err)
	}
}

func t3bEmitIdle(t *testing.T, e *m7Env, agentID string) {
	t.Helper()
	e.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentIdle}
}

// TestT3bF8CoSBusyThreeLeaderRoomsNoticeWalkthrough covers the PRD F8 flow:
// CoS busy gets 3 leader-room unreads, one pushed notice after idle, pull
// matches push, reading one room removes it, idle does not repeat, a new
// message in an unread room pushes again even with older unread remaining, and
// room_read clears the rooms.
func TestT3bF8CoSBusyThreeLeaderRoomsNoticeWalkthrough(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	l1, r1 := e.createLeader("小周")
	l2, r2 := e.createLeader("小林")
	l3, r3 := e.createLeader("小陈")
	secID, _ := e.seedCoS()
	if err := e.store.UpdateAgentStatus(e.ctx, secID, shared.AgentRunning, "", nowString()); err != nil {
		t.Fatalf("set CoS busy: %v", err)
	}

	// 小周 sends two messages in a thread (counts both unread); 小林 one; 小陈
	// one long message that must be rune-truncated.
	if _, terr := e.callTool(l1, "room_say", map[string]any{
		"roomId": r1,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"Frame 写好了"}},
			{"kind": "text", "content": []any{"补充一句"}},
		},
	}); terr != nil {
		t.Fatalf("小周 room_say: %v", terr)
	}
	if _, terr := e.callTool(l2, "room_say", map[string]any{
		"roomId": r2, "messages": []map[string]any{{"kind": "text", "content": []any{"存储格式定了吗？"}}},
	}); terr != nil {
		t.Fatalf("小林 room_say: %v", terr)
	}
	if _, terr := e.callTool(l3, "room_say", map[string]any{
		"roomId": r3, "messages": []map[string]any{{"kind": "text", "content": []any{"五家看完三家，明天继续看"}}},
	}); terr != nil {
		t.Fatalf("小陈 room_say: %v", terr)
	}

	// Busy: no notice push interrupts.
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 0 {
		t.Fatalf("busy CoS received notice push: %v", pushes)
	}

	// Becoming idle flushes one unified notice containing all three rooms.
	t3bEmitIdle(t, e, secID)
	push := t3bWaitNoticePush(t, e, secID, 1)
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 1 {
		t.Fatalf("idle CoS notice pushes = %d (%v), want exactly 1", len(pushes), pushes)
	}
	for _, want := range []string{
		"unread - 3",
		"- 小周 (2): 补充一句",
		"- 小林 (1): 存储格式定了吗？",
		"- 小陈 (1): 五家看完三家，明天…",
	} {
		if !strings.Contains(push, want) {
			t.Fatalf("notice push missing %q:\n%s", want, push)
		}
	}
	if strings.Contains(push, "system -") {
		t.Fatalf("room-only notice push unexpectedly has system section:\n%s", push)
	}
	i1 := strings.Index(push, "小周")
	i2 := strings.Index(push, "小林")
	i3 := strings.Index(push, "小陈")
	if !(i1 >= 0 && i1 < i2 && i2 < i3) {
		t.Fatalf("rooms not ordered oldest first (小周 < 小林 < 小陈):\n%s", push)
	}

	// Pull is byte-for-byte the same text as the push.
	out := t3bListNotice(t, e, secID)
	if got := t3bNoticeToolText(t, out); got != stripInstructionRefresh(push) {
		t.Fatalf("notice_list text != push text:\nlist:\n%s\npush:\n%s", got, push)
	}
	rooms := t3bNoticeRooms(t, out)
	if len(rooms) != 3 || rooms[0]["room"] != r1 || rooms[0]["unread"].(float64) != 2 ||
		rooms[0]["name"] != "小周" || rooms[0]["latest"] != "补充一句" {
		t.Fatalf("notice_list rooms = %#v", rooms)
	}

	// Reading one room removes it from the next pull; unread room state stays.
	if _, terr := e.callTool(secID, "room_read", map[string]any{"roomId": r1}); terr != nil {
		t.Fatalf("CoS room_read r1: %v", terr)
	}
	out = t3bListNotice(t, e, secID)
	if got := t3bNoticeRooms(t, out); len(got) != 2 || got[0]["room"] != r2 || got[1]["room"] != r3 {
		t.Fatalf("after reading r1 rooms = %#v", got)
	}

	// Idle again without reading does not repeat the notice.
	t3bEmitIdle(t, e, secID)
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 1 {
		t.Fatalf("idle again repeated notice pushes = %v", pushes)
	}

	// A new message in an unread room pushes again, even though old unread remains.
	if _, terr := e.callTool(l2, "room_say", map[string]any{
		"roomId": r2, "messages": []map[string]any{{"kind": "text", "content": []any{"存储格式补充"}}},
	}); terr != nil {
		t.Fatalf("小林 second room_say: %v", terr)
	}
	push2 := t3bWaitNoticePush(t, e, secID, 2)
	if !strings.Contains(push2, "unread - 2") || !strings.Contains(push2, "- 小林 (2): 存储格式补充") ||
		!strings.Contains(push2, "- 小陈 (1): 五家看完三家，明天…") || strings.Contains(push2, "小周") {
		t.Fatalf("second notice push = \n%s", push2)
	}
	out = t3bListNotice(t, e, secID)
	if got := t3bNoticeToolText(t, out); got != stripInstructionRefresh(push2) {
		t.Fatalf("second notice_list != push:\n%s\n---\n%s", got, push2)
	}

	// Reading all remaining rooms clears them from notice.
	if _, terr := e.callTool(secID, "room_read", map[string]any{"roomId": r2}); terr != nil {
		t.Fatalf("CoS room_read r2: %v", terr)
	}
	if _, terr := e.callTool(secID, "room_read", map[string]any{"roomId": r3}); terr != nil {
		t.Fatalf("CoS room_read r3: %v", terr)
	}
	out = t3bListNotice(t, e, secID)
	if rooms := t3bNoticeRooms(t, out); len(rooms) != 0 {
		t.Fatalf("rooms after reading all = %#v", rooms)
	}
}

// TestT3bNoticeOldestFirstOrdering verifies wait order is by the earliest
// unread message time, independent of room creation order.
func TestT3bNoticeOldestFirstOrdering(t *testing.T) {
	e := newM7Env(t)
	cID, cRoom := e.createLeader("小陈")
	bID, bRoom := e.createLeader("小林")
	aID, aRoom := e.createLeader("小周")
	secID, _ := e.seedCoS()

	// Rooms were created C, B, A; messages are stamped A oldest, B middle, C newest.
	t3bInsertMessage(t, e, bRoom, 1, "", bID, shared.AuthorLeader, shared.TextContent("B message"), "", nil, "2026-01-01T00:00:02Z")
	t3bInsertMessage(t, e, cRoom, 1, "", cID, shared.AuthorLeader, shared.TextContent("C message"), "", nil, "2026-01-01T00:00:03Z")
	t3bInsertMessage(t, e, aRoom, 1, "", aID, shared.AuthorLeader, shared.TextContent("A message"), "", nil, "2026-01-01T00:00:01Z")

	out := t3bListNotice(t, e, secID)
	rooms := t3bNoticeRooms(t, out)
	if len(rooms) != 3 || rooms[0]["name"] != "小周" || rooms[1]["name"] != "小林" || rooms[2]["name"] != "小陈" {
		t.Fatalf("oldest-first rooms = %#v", rooms)
	}
}

// TestT3bNoticeRoles covers role scoping:
//   - CoS ignores ordinary team-room messages but shows @CoS and Boss-authored;
//   - Leader in office gets Leader-room CoS notice, while in the Leader room
//     that message is direct-delivered and produces no notice;
//   - Niuma rooms always empty.
func TestT3bNoticeRoles(t *testing.T) {
	t.Run("CoS office qualification", func(t *testing.T) {
		e, _, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
		secID, _ := e.seedCoS()
		now := nowString()
		if err := e.store.AddRoomMember(e.ctx, shared.RoomMember{
			ID: id.New("mbr"), RoomID: office, AgentID: secID, Role: shared.RoleCoS, DisplayName: "Old Humpy", JoinedAt: now,
		}); err != nil {
			t.Fatalf("add CoS to office: %v", err)
		}

		sayInOffice(t, e, niuma[0], office, "", nil, "普通消息")
		if rooms := t3bNoticeRooms(t, t3bListNotice(t, e, secID)); len(rooms) != 0 {
			t.Fatalf("ordinary office message listed for CoS: %#v", rooms)
		}

		sayInOffice(t, e, niuma[0], office, "", []string{secID}, "叫一下 CoS")
		out := t3bListNotice(t, e, secID)
		rooms := t3bNoticeRooms(t, out)
		if len(rooms) != 1 || rooms[0]["room"] != office || rooms[0]["unread"].(float64) != 2 ||
			rooms[0]["latest"] != "叫一下 CoS" || rooms[0]["name"] != "阿牛" {
			t.Fatalf("@CoS office rooms = %#v", rooms)
		}

		// Clear unread, then a Boss-authored office message qualifies by itself.
		if _, terr := e.callTool(secID, "room_read", map[string]any{"roomId": office}); terr != nil {
			t.Fatalf("CoS room_read office: %v", terr)
		}
		if rooms := t3bNoticeRooms(t, t3bListNotice(t, e, secID)); len(rooms) != 0 {
			t.Fatalf("office rooms after read = %#v", rooms)
		}
		t3bInsertMessage(t, e, office, 3, "", shared.BossMemberID, shared.AuthorBoss, shared.TextContent("Boss 发言"), "", nil, "")
		out = t3bListNotice(t, e, secID)
		rooms = t3bNoticeRooms(t, out)
		if len(rooms) != 1 || rooms[0]["room"] != office || rooms[0]["unread"].(float64) != 1 ||
			rooms[0]["latest"] != "Boss 发言" || rooms[0]["name"] != "Boss" {
			t.Fatalf("Boss office rooms = %#v", rooms)
		}
	})

	t.Run("Leader site", func(t *testing.T) {
		e := newM7EnvWindow(t, 20*time.Millisecond)
		leader, leaderRoom := e.createLeader("Leader")
		secID, _ := e.seedCoS()
		office, found, err := e.store.OfficeRoomForLeader(e.ctx, leader)
		if err != nil || !found {
			t.Fatalf("leader office: found=%v err=%v", found, err)
		}

		// Leader in team office: a CoS message in its Leader room becomes a notice.
		if _, err := e.app.RoomEnter(e.ctx, leader, office.ID); err != nil {
			t.Fatalf("leader enter office: %v", err)
		}
		t3bInsertMessage(t, e, leaderRoom, 1, "", secID, shared.AuthorCoS, shared.TextContent("from CoS"), "", nil, "")
		out := t3bListNotice(t, e, leader)
		rooms := t3bNoticeRooms(t, out)
		if len(rooms) != 1 || rooms[0]["room"] != leaderRoom || rooms[0]["unread"].(float64) != 1 ||
			rooms[0]["name"] != "Old Humpy" || rooms[0]["latest"] != "from CoS" {
			t.Fatalf("Leader-in-office rooms = %#v", rooms)
		}

		// Leader in its Leader room: the same kind of CoS message is delivered
		// directly and the current site room produces no notice.
		if _, err := e.app.RoomEnter(e.ctx, leader, leaderRoom); err != nil {
			t.Fatalf("leader enter leader room: %v", err)
		}
		if rooms := t3bNoticeRooms(t, t3bListNotice(t, e, leader)); len(rooms) != 0 {
			t.Fatalf("Leader current-site rooms = %#v, want empty", rooms)
		}
		t3bSetIdle(t, e, leader)
		if _, terr := e.callTool(secID, "room_say", map[string]any{
			"roomId": leaderRoom, "messages": []map[string]any{{"kind": "text", "content": []any{"direct ping"}}},
		}); terr != nil {
			t.Fatalf("CoS room_say leader room: %v", terr)
		}
		waitUntil(t, "leader direct delivery", func() bool {
			for _, s := range e.rt.sendsFor(leader) {
				if strings.Contains(s.text, "room: "+leaderRoom) && strings.Contains(s.text, "direct ping") {
					return true
				}
			}
			return false
		})
		time.Sleep(90 * time.Millisecond)
		if pushes := t3bNoticePushTexts(e, leader); len(pushes) != 0 {
			t.Fatalf("Leader current-site direct delivery produced notice: %v", pushes)
		}

		// Back in office, a new CoS message in the Leader room pushes a notice.
		if _, err := e.app.RoomEnter(e.ctx, leader, office.ID); err != nil {
			t.Fatalf("leader re-enter office: %v", err)
		}
		if _, terr := e.callTool(secID, "room_say", map[string]any{
			"roomId": leaderRoom, "messages": []map[string]any{{"kind": "text", "content": []any{"while away"}}},
		}); terr != nil {
			t.Fatalf("CoS room_say while leader away: %v", terr)
		}
		push := t3bWaitNoticePush(t, e, leader, 1)
		if !strings.Contains(push, "unread - 1") || !strings.Contains(push, "- Old Humpy (1): while away") {
			t.Fatalf("Leader-in-office notice push = \n%s", push)
		}
	})

	t.Run("Niuma rooms empty", func(t *testing.T) {
		e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
		t3bInsertMessage(t, e, office, 1, "", leader, shared.AuthorLeader, shared.TextContent("任务来了"), "", nil, "")
		out := t3bListNotice(t, e, niuma[0])
		if rooms := t3bNoticeRooms(t, out); len(rooms) != 0 {
			t.Fatalf("Niuma rooms = %#v, want empty", rooms)
		}
	})
}

// TestT3bSystemNotices covers one-line system extraction, pull/push marking
// delivered, no repeat, and deletion of notice_read.
func TestT3bSystemNotices(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, _ := e.createLeader("Leader")
	if _, err := e.app.StartAgent(e.ctx, leader); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	now := nowString()
	payload, _ := json.Marshal(map[string]any{"message": "Fast Diana 未收到消息：agent is stopped\n第二行"})
	n1 := shared.Notice{ID: id.New("not"), AgentID: leader, Kind: "delivery.failed", Payload: payload,
		Status: shared.NoticePending, CreatedAt: "2026-01-01T00:00:01Z"}
	n2 := shared.Notice{ID: id.New("not"), AgentID: leader, Kind: "agent.error", Payload: []byte(`{"code":"E1"}`),
		Status: shared.NoticePending, CreatedAt: "2026-01-01T00:00:02Z"}
	for _, n := range []shared.Notice{n1, n2} {
		if err := e.store.InsertNotice(e.ctx, n); err != nil {
			t.Fatalf("insert notice: %v", err)
		}
	}

	out := t3bListNotice(t, e, leader)
	system := t3bNoticeSystem(t, out)
	if len(system) != 2 {
		t.Fatalf("system = %v, want 2 lines", system)
	}
	if system[0] != "Fast Diana 未收到消息：agent is stopped 第二行" {
		t.Fatalf("delivery.failed system line = %q", system[0])
	}
	if system[1] != "agent.error" {
		t.Fatalf("agent.error system line = %q", system[1])
	}
	if rooms := t3bNoticeRooms(t, out); len(rooms) != 0 {
		t.Fatalf("system-only notice rooms = %#v, want empty", rooms)
	}
	// Pulling marked both rows delivered; a second pull is empty.
	if pending, err := e.store.PendingNotices(e.ctx, leader); err != nil || len(pending) != 0 {
		t.Fatalf("pending notices after pull = %d err=%v", len(pending), err)
	}
	out = t3bListNotice(t, e, leader)
	if got := t3bNoticeSystem(t, out); len(got) != 0 {
		t.Fatalf("second system pull = %v, want empty", got)
	}

	// Pending system notices push as one-line system section and mark delivered.
	payload3, _ := json.Marshal(map[string]any{"message": "push line"})
	n3 := shared.Notice{ID: id.New("not"), AgentID: leader, Kind: "delivery.failed", Payload: payload3,
		Status: shared.NoticePending, CreatedAt: now}
	if err := e.store.InsertNotice(e.ctx, n3); err != nil {
		t.Fatalf("insert push notice: %v", err)
	}
	e.app.dispatcher.enqueueNotices(leader)
	push := t3bWaitNoticePush(t, e, leader, 1)
	if push != "system - 1\n- push line" {
		t.Fatalf("system push = %q", push)
	}
	if pushes := t3bNoticePushTexts(e, leader); len(pushes) != 1 {
		t.Fatalf("notice pushes = %v", pushes)
	}
	// The push is sent before the notice snapshot is applied; wait for the
	// pending rows to clear so the assertion below is deterministic under load.
	waitUntil(t, "system notice marked delivered after push", func() bool {
		pending, err := e.store.PendingNotices(e.ctx, leader)
		return err == nil && len(pending) == 0
	})
	if pending, err := e.store.PendingNotices(e.ctx, leader); err != nil || len(pending) != 0 {
		t.Fatalf("pending notices after push = %d err=%v", len(pending), err)
	}
	// Idle again does not repeat a delivered system notice.
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leader, Status: shared.AgentIdle}
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, leader); len(pushes) != 1 {
		t.Fatalf("delivered system notice repeated: %v", pushes)
	}

	// notice_read is absent from the tool surface and unknown at call time.
	for _, spec := range e.app.ToolSpecs() {
		if spec.Name == "notice_read" {
			t.Fatalf("notice_read still in ToolSpecs")
		}
	}
	if _, terr := e.callTool(leader, "notice_read", map[string]any{"noticeId": n3.ID}); terr == nil || terr.Code != shared.CodeToolNotFound {
		t.Fatalf("notice_read error = %v, want TOOL_NOT_FOUND", terr)
	}
}

// TestT3bNotifiedSeqAntiLoop covers separate notified_seq state, no repeat on
// idle, new messages pushing even with old unread, pull suppressing an
// immediate push, and room_read clearing rooms.
func TestT3bNotifiedSeqAntiLoop(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	secID, _ := e.seedCoS()
	if _, err := e.app.StartAgent(e.ctx, secID); err != nil {
		t.Fatalf("start CoS: %v", err)
	}
	say := func(text string) {
		t.Helper()
		if _, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId": leaderRoom, "messages": []map[string]any{{"kind": "text", "content": []any{text}}},
		}); terr != nil {
			t.Fatalf("leader room_say %q: %v", text, terr)
		}
	}

	say("one")
	push := t3bWaitNoticePush(t, e, secID, 1)
	if !strings.Contains(push, "unread - 1") || !strings.Contains(push, "- Leader (1): one") {
		t.Fatalf("first notice push = \n%s", push)
	}
	// The push is sent before the notice snapshot (notified_seq) is applied;
	// wait for the cursor so the assertions below are deterministic under load.
	waitUntil(t, "notified_seq advanced after first notice push", func() bool {
		cur, err := e.store.CursorGet(e.ctx, secID, noticeScope(leaderRoom))
		return err == nil && cur == 1
	})
	// notified_seq is stored separately from room read cursor.
	if cur := t3cCursor(t, e, secID, noticeScope(leaderRoom)); cur != 1 {
		t.Fatalf("notified_seq = %d, want 1", cur)
	}
	if cur := t3cCursor(t, e, secID, "room:"+leaderRoom); cur != 0 {
		t.Fatalf("read cursor after notice push = %d, want 0", cur)
	}

	// Still unread and notified: idling again must not repeat.
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: secID, Status: shared.AgentIdle}
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 1 {
		t.Fatalf("idle repeated notice: %v", pushes)
	}

	// New message pushes again even though old unread remains.
	say("two")
	push2 := t3bWaitNoticePush(t, e, secID, 2)
	if !strings.Contains(push2, "unread - 1") || !strings.Contains(push2, "- Leader (2): two") {
		t.Fatalf("second notice push = \n%s", push2)
	}
	waitUntil(t, "notified_seq advanced after second notice push", func() bool {
		cur, err := e.store.CursorGet(e.ctx, secID, noticeScope(leaderRoom))
		return err == nil && cur == 2
	})
	if cur := t3cCursor(t, e, secID, noticeScope(leaderRoom)); cur != 2 {
		t.Fatalf("notified_seq after second push = %d, want 2", cur)
	}

	// A pulled message updates notified_seq, so idling right after pull does
	// not push it again.
	t3bInsertMessage(t, e, leaderRoom, 3, "", leader, shared.AuthorLeader, shared.TextContent("three"), "", nil, "")
	out := t3bListNotice(t, e, secID)
	rooms := t3bNoticeRooms(t, out)
	if len(rooms) != 1 || rooms[0]["unread"].(float64) != 3 || rooms[0]["latest"] != "three" {
		t.Fatalf("notice_list after direct message = %#v", rooms)
	}
	if cur := t3cCursor(t, e, secID, noticeScope(leaderRoom)); cur != 3 {
		t.Fatalf("notified_seq after pull = %d, want 3", cur)
	}
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: secID, Status: shared.AgentIdle}
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 2 {
		t.Fatalf("pull did not suppress immediate idle push: %v", pushes)
	}

	// Another new message (Boss send in Leader room) pushes again.
	if _, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("four"),
	}); err != nil {
		t.Fatalf("boss send four: %v", err)
	}
	push3 := t3bWaitNoticePush(t, e, secID, 3)
	if !strings.Contains(push3, "unread - 1") || !strings.Contains(push3, "- Old Humpy（Boss 说的） (4): four") {
		t.Fatalf("third notice push = \n%s", push3)
	}

	// room_read clears unread and removes the room; new message pushes with unread 1.
	if _, terr := e.callTool(secID, "room_read", map[string]any{"roomId": leaderRoom}); terr != nil {
		t.Fatalf("CoS room_read: %v", terr)
	}
	if rooms := t3bNoticeRooms(t, t3bListNotice(t, e, secID)); len(rooms) != 0 {
		t.Fatalf("rooms after room_read = %#v", rooms)
	}
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: secID, Status: shared.AgentIdle}
	time.Sleep(90 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 3 {
		t.Fatalf("room_read room pushed while idle: %v", pushes)
	}
	if _, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("five"),
	}); err != nil {
		t.Fatalf("boss send five: %v", err)
	}
	push4 := t3bWaitNoticePush(t, e, secID, 4)
	if !strings.Contains(push4, "unread - 1") || !strings.Contains(push4, "- Old Humpy（Boss 说的） (1): five") {
		t.Fatalf("fourth notice push = \n%s", push4)
	}
}

// TestT3bNoticeLatestTextOnly covers content text extraction, object omission,
// truncation (>10 runes + ellipsis), empty latest, and own-message exclusion.
func TestT3bNoticeLatestTextOnly(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader")
	secID, _ := e.seedCoS()

	// seq 1: long pure text truncated to 10 runes + ellipsis.
	t3bInsertMessage(t, e, leaderRoom, 1, "", leader, shared.AuthorLeader,
		shared.TextContent("一二三四五六七八九十十一"), "", nil, "")
	out := t3bListNotice(t, e, secID)
	rooms := t3bNoticeRooms(t, out)
	if len(rooms) != 1 || rooms[0]["latest"] != "一二三四五六七八九…" || rooms[0]["unread"].(float64) != 1 {
		t.Fatalf("truncated latest = %#v", rooms)
	}

	// seq 2: text plus image object -> only the text part.
	content := shared.Content{shared.TextPart("前面"), shared.ImagePart(shared.ImageContent{URL: "https://example.invalid/a.png"})}
	t3bInsertMessage(t, e, leaderRoom, 2, "", leader, shared.AuthorLeader, content, shared.MessageText, nil, "")
	rooms = t3bNoticeRooms(t, t3bListNotice(t, e, secID))
	if rooms[0]["latest"] != "前面" || rooms[0]["unread"].(float64) != 2 {
		t.Fatalf("text+image latest = %#v", rooms)
	}

	// seq 3: request-only message -> empty latest.
	reqContent := shared.Content{shared.RequestPart(shared.RequestContent{Kind: "handback", Body: "请求正文"})}
	t3bInsertMessage(t, e, leaderRoom, 3, "", leader, shared.AuthorLeader, reqContent, shared.MessageText, nil, "")
	rooms = t3bNoticeRooms(t, t3bListNotice(t, e, secID))
	if rooms[0]["latest"] != "" || rooms[0]["unread"].(float64) != 3 {
		t.Fatalf("request-only latest = %#v", rooms)
	}

	// seq 4: decision object only -> empty; seq 5 image only -> empty.
	t3bInsertMessage(t, e, leaderRoom, 4, "", leader, shared.AuthorLeader,
		shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg_x", Approve: true})}, shared.MessageText, nil, "")
	t3bInsertMessage(t, e, leaderRoom, 5, "", leader, shared.AuthorLeader,
		shared.Content{shared.ImagePart(shared.ImageContent{URL: "https://example.invalid/b.png"})}, shared.MessageText, nil, "")
	rooms = t3bNoticeRooms(t, t3bListNotice(t, e, secID))
	if rooms[0]["latest"] != "" || rooms[0]["unread"].(float64) != 5 {
		t.Fatalf("objects-only latest = %#v", rooms)
	}

	// Own message is not unread and does not become latest.
	t3bInsertMessage(t, e, leaderRoom, 6, "", secID, shared.AuthorCoS, shared.TextContent("自己说的"), "", nil, "")
	rooms = t3bNoticeRooms(t, t3bListNotice(t, e, secID))
	if rooms[0]["latest"] != "" || rooms[0]["unread"].(float64) != 5 {
		t.Fatalf("own message changed latest/unread: %#v", rooms)
	}

	// Exactly 10 runes: no ellipsis; whitespace collapses to one line.
	t3bInsertMessage(t, e, leaderRoom, 7, "", leader, shared.AuthorLeader, shared.TextContent("一二三四五六七八九十"), "", nil, "")
	rooms = t3bNoticeRooms(t, t3bListNotice(t, e, secID))
	if rooms[0]["latest"] != "一二三四五六七八九十" || rooms[0]["unread"].(float64) != 6 {
		t.Fatalf("exact 10 runes latest = %#v", rooms)
	}
	t3bInsertMessage(t, e, leaderRoom, 8, "", leader, shared.AuthorLeader, shared.TextContent("  hello\nworld  "), "", nil, "")
	rooms = t3bNoticeRooms(t, t3bListNotice(t, e, secID))
	if rooms[0]["latest"] != "hello wor…" || rooms[0]["name"] != "Leader" || rooms[0]["room"] != leaderRoom {
		t.Fatalf("collapsed/truncated latest = %#v", rooms)
	}
}

// TestT3bDeliveryAppliedSchedulesIdleNotice: when a delivery applied makes an
// idle agent eligible, completeDeliverySuccess schedules the notice check
// (room message delivery itself does not trigger via enqueueNotices).
func TestT3bDeliveryAppliedSchedulesIdleNotice(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	secID, bossRoom := e.seedCoS()
	beforeReady := e.app.Bus().LastID()
	if _, err := e.app.StartAgent(e.ctx, secID); err != nil {
		t.Fatalf("start CoS: %v", err)
	}
	// Deterministically settle the start path's idle hooks: the queued runtime
	// ready event must be applied and the (empty) notice check it schedules must
	// drain before the direct-insert message below.
	waitRuntimeReadyApplied(t, e.app.Bus(), beforeReady, secID)
	waitIdleNoticeCheckDrained(t, e, secID)

	// Unread in a non-site Leader room, inserted without any room-send trigger:
	// all idle notice checks are drained and a direct insert schedules nothing,
	// so no notice push may happen.
	t3bInsertMessage(t, e, leaderRoom, 1, "", leader, shared.AuthorLeader, shared.TextContent("waiting"), "", nil, "")
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 0 {
		t.Fatalf("direct insert unexpectedly pushed: %v", pushes)
	}

	// A direct boss-room message is delivered to idle CoS in CoS Chat; after
	// that delivery applies, the idle notice check pushes the Leader-room unread.
	if _, err := e.app.BossSendMessage(e.ctx, bossRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("hi"),
	}); err != nil {
		t.Fatalf("boss send boss room: %v", err)
	}
	push := t3bWaitNoticePush(t, e, secID, 1)
	if push != "unread - 1\n- Leader (1): waiting" {
		t.Fatalf("post-delivery notice push = %q", push)
	}
}

// waitIdleNoticeCheckDrained waits until the notice check batch scheduled by an
// idle/ready hook has been enqueued and flushed, replacing sleeps that merely
// hoped the coalescing window had elapsed.
func waitIdleNoticeCheckDrained(t *testing.T, e *m7Env, agentID string) {
	t.Helper()
	waitUntil(t, "idle notice check enqueued for "+agentID, func() bool {
		d := e.app.dispatcher
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.batches[agentID] != nil
	})
	waitUntil(t, "idle notice check drained for "+agentID, func() bool {
		d := e.app.dispatcher
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.batches[agentID] == nil && d.activeFlushes == 0
	})
}

// ----- snapshot-backed notice delivery tests (review follow-up) -----

func t3bNewNoticeDeliveryEnv(t *testing.T) *appEnv {
	t.Helper()
	return newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
}

func t3bAppSeedNoticeUnread(t *testing.T, env *appEnv, leaderID, roomID, cosID, noticeID, message, roomText string) {
	t.Helper()
	ctx := context.Background()
	if err := env.store.UpdateAgentStatus(ctx, cosID, shared.AgentIdle, "", nowString()); err != nil {
		t.Fatalf("set CoS idle: %v", err)
	}
	msg := shared.Message{
		ID: "msg_t3b_app_" + noticeID, RoomID: roomID, Seq: 1,
		AuthorID: leaderID, AuthorKind: shared.AuthorLeader,
		Content: shared.TextContent(roomText), Kind: shared.MessageText,
		Mentions: json.RawMessage("[]"), Data: json.RawMessage("{}"), CreatedAt: nowString(),
	}
	if err := env.store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("insert room message: %v", err)
	}
	payload, _ := json.Marshal(map[string]any{"message": message})
	if err := env.store.InsertNotice(ctx, shared.Notice{
		ID: noticeID, AgentID: cosID, Kind: "delivery.failed", Payload: payload,
		Status: shared.NoticePending, CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert notice: %v", err)
	}
}

func t3bAppWaitPendingSystemRow(t *testing.T, env *appEnv, agentID string) shared.Delivery {
	t.Helper()
	ctx := context.Background()
	var found shared.Delivery
	waitUntil(t, "pending system notice row with snapshot", func() bool {
		rows, err := env.store.ListDeliveriesForReplay(ctx, agentID, nil)
		if err != nil {
			return false
		}
		for _, row := range rows {
			if row.RoomID == "system" && row.NoticeSnapshot != "" && row.Attempts > 0 {
				found = row
				return true
			}
		}
		return false
	})
	return found
}

func TestT3bNoticeTransportFailureReplayResendsSnapshot(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader")
	secID, _ := env.seedCoS()
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_t3b_transport", "system waiting", "room waiting")

	env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env.app.dispatcher.enqueueNotices(secID)
	row := t3bAppWaitPendingSystemRow(t, env, secID)

	// Transport failure: row stays pending with its snapshot; side effects are
	// NOT applied yet and the notice remains pending.
	if row.Status != shared.DeliveryPending {
		t.Fatalf("row status after transport failure = %q, want pending", row.Status)
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 1 {
		t.Fatalf("pending notices after transport failure = %d err=%v, want 1", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 0 {
		t.Fatalf("notified_seq after transport failure = %d, want 0", cur)
	}
	if sends := env.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("sends after transport failure = %+v", sends)
	}

	// Replay resends the exact snapshot text (same row/seq) and applies the
	// snapshot only after success: no lost notice.
	env.rt.setSendErr(nil)
	unlock := env.app.lockAgentDelivery(secID)
	remaining := env.app.replayPendingForAgentLocked(ctx, secID)
	unlock()
	if remaining {
		t.Fatalf("replay still reports pending rows after recovery")
	}
	wantText := "unread - 1\n- Leader (1): room wait…\nsystem - 1\n- system waiting"
	sends := env.rt.sendsFor(secID)
	if len(sends) != 1 || stripInstructionRefresh(sends[0].text) != wantText ||
		instructionRefreshMarkerCount(sends[0].text) != 1 {
		t.Fatalf("recovered notice sends = %+v, want exactly %q + one instruction refresh", sends, wantText)
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 0 {
		t.Fatalf("pending notices after replay = %d err=%v, want 0", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 1 {
		t.Fatalf("notified_seq after replay = %d, want 1", cur)
	}
	got, found, err := env.store.GetDelivery(ctx, row.ID)
	if err != nil || !found || got.Status != shared.DeliveryApplied {
		t.Fatalf("replayed row = %+v found=%v err=%v, want applied", got, found, err)
	}
}

func t3bAppSystemDeliveryRows(t *testing.T, env *appEnv, agentID string) []shared.Delivery {
	t.Helper()
	ctx := context.Background()
	out := []shared.Delivery{}
	for _, status := range []string{shared.DeliveryPending, shared.DeliveryDispatched, shared.DeliveryApplied, shared.DeliveryFailed} {
		rows, err := env.store.ListDeliveriesByStatus(ctx, status, 100)
		if err != nil {
			t.Fatalf("list deliveries %s: %v", status, err)
		}
		for _, row := range rows {
			if row.AgentID == agentID && row.RoomID == "system" {
				out = append(out, row)
			}
		}
	}
	return out
}

func TestT3bNoticeAbandonedWaitsForExternalTrigger(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader")
	secID, _ := env.seedCoS()
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_t3b_abandon", "system abandoned", "room abandoned")

	env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env.app.dispatcher.enqueueNotices(secID)
	row := t3bAppWaitPendingSystemRow(t, env, secID)

	// Simulate the pending row being abandoned without ever applying: it must
	// NOT immediately rebuild a fresh notice row in a 1Hz loop. The notice
	// state stays unnotified until an external trigger arrives.
	unlock := env.app.lockAgentDelivery(secID)
	env.app.failDeliveryRow(ctx, row, deliveryFailureAbandoned, "transport budget exhausted", false)
	unlock()
	env.rt.setSendErr(nil)
	time.Sleep(140 * time.Millisecond)
	if sends := env.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("abandoned notice row rescheduled without external trigger: %+v", sends)
	}
	rows := t3bAppSystemDeliveryRows(t, env, secID)
	if len(rows) != 1 || rows[0].Status != shared.DeliveryFailed || rows[0].NoticeSnapshot == "" {
		t.Fatalf("system rows after abandoned quiet window = %+v, want single failed snapshot row", rows)
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 1 {
		t.Fatalf("pending notices after abandon = %d err=%v, want 1", len(pending), err)
	}

	// An external idle trigger retries and succeeds now that transport is back.
	env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: secID, Status: shared.AgentIdle}
	wantText := "unread - 1\n- Leader (1): room aban…\nsystem - 1\n- system abandoned"
	waitUntil(t, "notice push after external trigger", func() bool {
		matched := false
		for _, s := range env.rt.sendsFor(secID) {
			if stripInstructionRefresh(s.text) == wantText {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
		pending, err := env.store.PendingNotices(ctx, secID)
		cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID))
		return err == nil && len(pending) == 0 && cur == 1
	})
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 0 {
		t.Fatalf("pending notices after external push = %d err=%v, want 0", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 1 {
		t.Fatalf("notified_seq after external push = %d, want 1", cur)
	}
}

func TestT3bNoticeTerminalErrorAttemptsOncePerExternalTrigger(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader")
	secID, _ := env.seedCoS()
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_t3b_terminal", "system terminal", "room terminal")

	// Idle + terminal send error: exactly one attempt in the first window, then
	// no new snapshot row every window.
	env.rt.setSendErr(shared.NewError(shared.CodeRuntimeUnavailable, "runtime unavailable"))
	env.app.dispatcher.enqueueNotices(secID)
	waitUntil(t, "first terminal notice failure", func() bool {
		return env.rt.attemptsFor(secID) == 1 && len(t3bAppSystemDeliveryRows(t, env, secID)) == 1
	})
	time.Sleep(160 * time.Millisecond)
	rows := t3bAppSystemDeliveryRows(t, env, secID)
	if len(rows) != 1 || rows[0].Status != shared.DeliveryFailed {
		t.Fatalf("terminal failure looped: system rows = %+v, want 1 failed row", rows)
	}
	if attempts := env.rt.attemptsFor(secID); attempts != 1 {
		t.Fatalf("terminal failure attempts = %d, want 1", attempts)
	}
	if sends := env.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("terminal failure sends = %+v, want none", sends)
	}
	if env.app.dispatcher.pendingCount() != 0 {
		t.Fatalf("terminal failure left notice batches queued")
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 1 {
		t.Fatalf("pending notices after terminal failure = %d err=%v, want 1", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 0 {
		t.Fatalf("notified_seq after terminal failure = %d, want 0", cur)
	}

	// External trigger retries once; if the error persists it still makes
	// exactly one new attempt (no loop).
	env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: secID, Status: shared.AgentIdle}
	waitUntil(t, "second terminal attempt after external trigger", func() bool {
		return env.rt.attemptsFor(secID) == 2 && len(t3bAppSystemDeliveryRows(t, env, secID)) == 2
	})
	time.Sleep(140 * time.Millisecond)
	if attempts := env.rt.attemptsFor(secID); attempts != 2 {
		t.Fatalf("terminal failure looped after external trigger: attempts = %d, want 2", attempts)
	}

	// Runtime recovers; another external trigger pushes successfully.
	env.rt.setSendErr(nil)
	env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: secID, Status: shared.AgentIdle}
	wantText := "unread - 1\n- Leader (1): room term…\nsystem - 1\n- system terminal"
	waitUntil(t, "notice push after terminal recovery", func() bool {
		matched := false
		for _, s := range env.rt.sendsFor(secID) {
			if stripInstructionRefresh(s.text) == wantText {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
		pending, err := env.store.PendingNotices(ctx, secID)
		cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID))
		return err == nil && len(pending) == 0 && cur == 1
	})
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 0 {
		t.Fatalf("pending notices after recovery = %d err=%v, want 0", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 1 {
		t.Fatalf("notified_seq after recovery = %d, want 1", cur)
	}
}

func TestT3bNoticeAckLossSettleAppliesSnapshotWithoutRepush(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader")
	secID, _ := env.seedCoS()
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_t3b_ackloss", "system acklost", "room acklost")

	env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env.app.dispatcher.enqueueNotices(secID)
	row := t3bAppWaitPendingSystemRow(t, env, secID)
	env.rt.setSendErr(nil)

	// Node reports the row already applied (ack lost): replay settles it from
	// lastAppliedSeq without sending; the snapshot marks the notice/room as
	// notified/delivered so a subsequent idle check does not re-push it.
	unlock := env.app.lockAgentDelivery(secID)
	outcome := env.app.processReplayRowLocked(ctx, row, row.Seq)
	unlock()
	if outcome != replayApplied {
		t.Fatalf("ack-loss replay outcome = %v, want replayApplied", outcome)
	}
	if sends := env.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("ack-loss settle re-sent notice: %+v", sends)
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 0 {
		t.Fatalf("pending notices after settle = %d err=%v, want 0", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 1 {
		t.Fatalf("notified_seq after settle = %d, want 1", cur)
	}
	got, found, err := env.store.GetDelivery(ctx, row.ID)
	if err != nil || !found || got.Status != shared.DeliveryApplied {
		t.Fatalf("settled row = %+v found=%v err=%v, want applied", got, found, err)
	}

	// Subsequent idle checks/builds see no new state and must not push again.
	unlock = env.app.lockAgentDelivery(secID)
	env.app.pushNoticeIfIdleLocked(ctx, secID)
	unlock()
	time.Sleep(60 * time.Millisecond)
	if sends := env.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("notice re-pushed after ack-loss settle: %+v", sends)
	}
}

func TestT3bBusyNoticeCheckDoesNotRequeue(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	secID, _ := e.seedCoS()
	if err := e.store.UpdateAgentStatus(e.ctx, secID, shared.AgentRunning, "", nowString()); err != nil {
		t.Fatalf("set CoS busy: %v", err)
	}
	t3bInsertMessage(t, e, leaderRoom, 1, "", leader, shared.AuthorLeader, shared.TextContent("busy unread"), "", nil, "")
	e.app.dispatcher.enqueueNotices(secID)
	time.Sleep(90 * time.Millisecond)

	// A busy agent must clear the notice marker instead of re-enqueueing a
	// retry every window; the idle transition hook is the only retry point.
	e.app.dispatcher.mu.Lock()
	batches := len(e.app.dispatcher.batches)
	e.app.dispatcher.mu.Unlock()
	if batches != 0 {
		t.Fatalf("busy notice check left %d queued batches, want 0", batches)
	}
	if sends := t3bNoticePushTexts(e, secID); len(sends) != 0 {
		t.Fatalf("busy notice check pushed: %v", sends)
	}

	// The idle transition still triggers the push exactly once.
	e.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: secID, Status: shared.AgentIdle}
	push := t3bWaitNoticePush(t, e, secID, 1)
	if stripInstructionRefresh(push) != "unread - 1\n- Leader (1): busy unre…" {
		t.Fatalf("idle-triggered push = %q", push)
	}
	time.Sleep(70 * time.Millisecond)
	if pushes := t3bNoticePushTexts(e, secID); len(pushes) != 1 {
		t.Fatalf("idle push repeated: %v", pushes)
	}
}

func TestT3bNoticePullBeforeReplaySuppressesDuplicate(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader")
	secID, _ := env.seedCoS()
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_t3b_pulled", "system pulled", "room pulled")

	env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env.app.dispatcher.enqueueNotices(secID)
	row := t3bAppWaitPendingSystemRow(t, env, secID)

	// The agent pulls the same notice while the failed push row is pending:
	// notified_seq and delivered status are recorded by the pull.
	out, terr := env.callTool(secID, "notice_list", map[string]any{})
	if terr != nil {
		t.Fatalf("notice_list: %v", terr)
	}
	if system := out.(map[string]any)["system"].([]any); len(system) != 1 {
		t.Fatalf("pulled system = %v, want 1 line", system)
	}

	// Replaying the pending row after recovery must not push the same notice
	// again; it settles applied because the snapshot is already satisfied.
	env.rt.setSendErr(nil)
	unlock := env.app.lockAgentDelivery(secID)
	remaining := env.app.replayPendingForAgentLocked(ctx, secID)
	unlock()
	if remaining {
		t.Fatalf("pending notice row not settled after pull")
	}
	time.Sleep(60 * time.Millisecond)
	if sends := env.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("notice re-pushed after pull: %+v", sends)
	}
	got, found, err := env.store.GetDelivery(ctx, row.ID)
	if err != nil || !found || got.Status != shared.DeliveryApplied {
		t.Fatalf("pulled notice row = %+v found=%v err=%v, want applied", got, found, err)
	}
}
