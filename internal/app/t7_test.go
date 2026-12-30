package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

func t7Seqs(msgs []shared.Message) []int64 {
	out := make([]int64, len(msgs))
	for i, m := range msgs {
		out[i] = m.Seq
	}
	return out
}

func t7SeqString(seqs []int64) string {
	parts := make([]string, len(seqs))
	for i, s := range seqs {
		parts[i] = fmt.Sprintf("%d", s)
	}
	return strings.Join(parts, ",")
}

func t7InsertMessages(t *testing.T, e *m7Env, roomID, authorID string, n int) []string {
	t.Helper()
	ids := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("msg_t7_%s_%02d", roomID, i)
		if err := e.store.InsertMessage(e.ctx, shared.Message{
			ID: id, RoomID: roomID, Seq: int64(i), AuthorID: authorID, AuthorKind: shared.RoleLeader,
			Content: shared.TextContent(fmt.Sprintf("m%d", i)), Kind: shared.MessageText, CreatedAt: nowString(),
		}); err != nil {
			t.Fatalf("insert message %d: %v", i, err)
		}
		ids = append(ids, id)
	}
	return ids
}

func TestT7MessagePagePositionWindowsAndBossCursor(t *testing.T) {
	// Unpositioned latest page and unreadFromSeq (Boss cursor initially 0).
	e := newM7Env(t)
	leaderID, roomID := e.createLeader("Leader")
	ctx := e.ctx
	bossScope := rooms.RoomScope(roomID)
	_ = t7InsertMessages(t, e, roomID, leaderID, 10)

	page, err := e.app.ListMessagesPage(ctx, roomID, "", 0, 4)
	if err != nil {
		t.Fatalf("latest page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "7,8,9,10" {
		t.Fatalf("latest page seqs = %s, want 7,8,9,10", got)
	}
	if page.LatestSeq != 10 || page.UnreadFromSeq != 1 {
		t.Fatalf("latest page latest=%d unreadFromSeq=%d, want 10,1", page.LatestSeq, page.UnreadFromSeq)
	}
	if cur, _ := e.store.CursorGet(ctx, shared.BossMemberID, bossScope); cur != 10 {
		t.Fatalf("boss cursor after latest page = %d, want 10", cur)
	}
	page, err = e.app.ListMessagesPage(ctx, roomID, "", 0, 4)
	if err != nil {
		t.Fatalf("second latest page: %v", err)
	}
	if page.UnreadFromSeq != 0 {
		t.Fatalf("unreadFromSeq when fully read = %d, want omitted/0", page.UnreadFromSeq)
	}
	// A new message after the cursor returns cursor+1.
	if err := e.store.InsertMessage(ctx, shared.Message{
		ID: "msg_t7_11", RoomID: roomID, Seq: 11, AuthorID: leaderID, AuthorKind: shared.RoleLeader,
		Content: shared.TextContent("m11"), Kind: shared.MessageText, CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert msg 11: %v", err)
	}
	page, err = e.app.ListMessagesPage(ctx, roomID, "", 0, 4)
	if err != nil {
		t.Fatalf("third latest page: %v", err)
	}
	if page.UnreadFromSeq != 11 {
		t.Fatalf("unreadFromSeq after new message = %d, want 11", page.UnreadFromSeq)
	}

	// Positional windows and monotonic Boss cursor advancement.
	posEnv := newM7Env(t)
	posLeader, posRoom := posEnv.createLeader("Position")
	pctx := posEnv.ctx
	pScope := rooms.RoomScope(posRoom)
	ids := t7InsertMessages(t, posEnv, posRoom, posLeader, 10)
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 1, 3)
	if err != nil {
		t.Fatalf("after page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "2,3,4" {
		t.Fatalf("after seqs = %s, want 2,3,4", got)
	}
	if cur, _ := posEnv.store.CursorGet(pctx, shared.BossMemberID, pScope); cur != 4 {
		t.Fatalf("boss cursor after explicit afterSeq = %d, want 4", cur)
	}
	// beforeSeq: last limit messages strictly before the boundary, ascending;
	// cursor advances only to the max returned seq.
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 3, MessagePageOptions{BeforeSeq: 7})
	if err != nil {
		t.Fatalf("before page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "4,5,6" {
		t.Fatalf("before page seqs = %s, want 4,5,6", got)
	}
	if cur, _ := posEnv.store.CursorGet(pctx, shared.BossMemberID, pScope); cur != 6 {
		t.Fatalf("boss cursor after before page = %d, want 6", cur)
	}
	// Older page below the cursor never moves the cursor backwards.
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 2, MessagePageOptions{BeforeSeq: 6})
	if err != nil {
		t.Fatalf("older before page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "4,5" {
		t.Fatalf("older before seqs = %s, want 4,5", got)
	}
	if cur, _ := posEnv.store.CursorGet(pctx, shared.BossMemberID, pScope); cur != 6 {
		t.Fatalf("boss cursor moved backwards to %d, want 6", cur)
	}
	// aroundSeq near the start fills from the following messages.
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 3, MessagePageOptions{AroundSeq: 2})
	if err != nil {
		t.Fatalf("around page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "1,2,3" {
		t.Fatalf("around 2 seqs = %s, want 1,2,3", got)
	}
	// aroundSeq near the end fills from preceding messages and advances cursor
	// to the max returned (10).
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 3, MessagePageOptions{AroundSeq: 9})
	if err != nil {
		t.Fatalf("around end page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "8,9,10" {
		t.Fatalf("around 9 seqs = %s, want 8,9,10", got)
	}
	if cur, _ := posEnv.store.CursorGet(pctx, shared.BossMemberID, pScope); cur != 10 {
		t.Fatalf("boss cursor after around page = %d, want 10", cur)
	}
	// aroundMessageId resolves the anchor and returns the centred window.
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 3, MessagePageOptions{AroundMessageID: ids[6]})
	if err != nil {
		t.Fatalf("aroundMessageId page: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "6,7,8" {
		t.Fatalf("aroundMessageId seqs = %s, want 6,7,8", got)
	}
	// Missing/cross-room anchor: empty page, no error, no cursor move.
	page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 3, MessagePageOptions{AroundMessageID: "msg_missing"})
	if err != nil {
		t.Fatalf("missing aroundMessageId: %v", err)
	}
	if len(page.Messages) != 0 || page.LatestSeq != 10 {
		t.Fatalf("missing anchor page = %+v, want empty with latestSeq 10", page)
	}
	if cur, _ := posEnv.store.CursorGet(pctx, shared.BossMemberID, pScope); cur != 10 {
		t.Fatalf("missing anchor moved cursor to %d, want 10", cur)
	}
	// Cross-room aroundMessageId is likewise an empty page with no cursor move.
	if _, otherRoom := posEnv.createLeader("Other"); true {
		if err := posEnv.store.InsertMessage(pctx, shared.Message{
			ID: "msg_t7_other", RoomID: otherRoom, Seq: 1, AuthorID: posLeader, AuthorKind: shared.RoleLeader,
			Content: shared.TextContent("other"), Kind: shared.MessageText, CreatedAt: nowString(),
		}); err != nil {
			t.Fatalf("insert other room message: %v", err)
		}
		page, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 0, 3, MessagePageOptions{AroundMessageID: "msg_t7_other"})
		if err != nil || len(page.Messages) != 0 {
			t.Fatalf("cross-room aroundMessageId page = %+v err=%v, want empty", page, err)
		}
		if cur, _ := posEnv.store.CursorGet(pctx, shared.BossMemberID, pScope); cur != 10 {
			t.Fatalf("cross-room anchor moved cursor to %d, want 10", cur)
		}
	}
	// Position parameters are mutually exclusive.
	_, err = posEnv.app.ListMessagesPage(pctx, posRoom, "", 1, 3, MessagePageOptions{BeforeSeq: 5})
	if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("mutually exclusive position error = %v, want BAD_ARG", err)
	}
}

func TestT7MessagePageThreadTimelineAndThreadFilter(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
	a := niuma[0]
	root := sayInOffice(t, e, leader, office, "", []string{a}, "root")
	e.waitSends(a, 1)
	e.waitCaughtUp(a, office)
	reply := sayInOffice(t, e, a, office, messageID(t, root), nil, "reply")
	e.waitCaughtUp(leader, office)
	main := sayInOffice(t, e, leader, office, "", nil, "main")
	_ = reply

	// Room timeline (no threadRootId) contains main messages and thread replies.
	page, err := e.app.ListMessagesPage(e.ctx, office, "", 0, 10)
	if err != nil {
		t.Fatalf("room timeline: %v", err)
	}
	if got := t7SeqString(t7Seqs(page.Messages)); got != "1,2,3" {
		t.Fatalf("room timeline seqs = %s, want 1,2,3", got)
	}
	// Thread filter (root or reply id) returns only that thread's replies.
	for _, target := range []string{messageID(t, root), messageID(t, reply)} {
		page, err = e.app.ListMessagesPage(e.ctx, office, target, 0, 10)
		if err != nil {
			t.Fatalf("thread page %s: %v", target, err)
		}
		if got := t7SeqString(t7Seqs(page.Messages)); got != "2" {
			t.Fatalf("thread page %s seqs = %s, want 2", target, got)
		}
	}
	// Positional window inside a thread and aroundMessageId within a thread.
	page, err = e.app.ListMessagesPage(e.ctx, office, messageID(t, root), 0, 10, MessagePageOptions{BeforeSeq: 3})
	if err != nil || t7SeqString(t7Seqs(page.Messages)) != "2" {
		t.Fatalf("thread before page = %+v err=%v, want seq 2", page.Messages, err)
	}
	page, err = e.app.ListMessagesPage(e.ctx, office, messageID(t, root), 0, 10,
		MessagePageOptions{AroundMessageID: messageID(t, reply)})
	if err != nil || t7SeqString(t7Seqs(page.Messages)) != "2" {
		t.Fatalf("thread aroundMessageId page = %+v err=%v, want seq 2", page.Messages, err)
	}
	_ = main
}

func TestT7RoomSayReplyToAndRoomReadAliases(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
	a := niuma[0]
	root := sayInOffice(t, e, leader, office, "", []string{a}, "root")
	e.waitSends(a, 1)
	e.waitCaughtUp(a, office)

	// reply_to accepts the root id and a legacy threadRootId at the same time:
	// reply_to wins (the valid root is used even when threadRootId is bogus).
	out, terr := e.callTool(a, "room_say", map[string]any{
		"roomId": office, "reply_to": messageID(t, root), "threadRootId": "msg_missing",
		"messages": []map[string]any{{"kind": "text", "content": []any{"first reply"}}},
	})
	if terr != nil {
		t.Fatalf("room_say reply_to root: %v", terr)
	}
	reply := officeSentMessages(t, out)[0]
	if reply["threadRootId"] != messageID(t, root) {
		t.Fatalf("reply_to root threadRootId = %v, want %s", reply["threadRootId"], messageID(t, root))
	}
	// reply_to pointing at a reply resolves to the same thread root.
	out, terr = e.callTool(a, "room_say", map[string]any{
		"roomId": office, "reply_to": messageID(t, reply),
		"messages": []map[string]any{{"kind": "text", "content": []any{"reply to reply"}}},
	})
	if terr != nil {
		t.Fatalf("room_say reply_to reply: %v", terr)
	}
	reply2 := officeSentMessages(t, out)[0]
	if reply2["threadRootId"] != messageID(t, root) {
		t.Fatalf("reply_to reply threadRootId = %v, want %s", reply2["threadRootId"], messageID(t, root))
	}

	// room_read accepts new aliases room/thread; thread accepts a reply id.
	readOut, terr := e.callTool(a, "room_read", map[string]any{"room": office, "thread": messageID(t, reply)})
	if terr != nil {
		t.Fatalf("room_read room/thread aliases: %v", terr)
	}
	readMsgs, _ := readOut["messages"].([]any)
	if len(readMsgs) != 3 {
		t.Fatalf("room_read thread messages = %d, want root + 2 replies", len(readMsgs))
	}
	if first, _ := readMsgs[0].(map[string]any); first["id"] != messageID(t, root) {
		t.Fatalf("room_read thread first = %v, want root %s", first["id"], messageID(t, root))
	}
	// Legacy aliases remain accepted. The leader is an office recipient of
	// niuma-authored messages, so background delivery advances its room cursor
	// while this test runs; the default unread snapshot is therefore timing
	// dependent. Read an explicit history window through the legacy roomId
	// alias so the assertion observes a stable set of messages.
	legacy, terr := e.callTool(leader, "room_read", map[string]any{"roomId": office, "afterSeq": 0})
	if terr != nil {
		t.Fatalf("legacy room_read alias: %v", terr)
	}
	legacyMsgs, _ := legacy["messages"].([]any)
	if len(legacyMsgs) != 3 {
		t.Fatalf("legacy room_read alias messages = %v, want root + 2 replies", legacy)
	}
	if first, _ := legacyMsgs[0].(map[string]any); first["id"] != messageID(t, root) {
		t.Fatalf("legacy room_read alias first = %v, want root %s", first["id"], messageID(t, root))
	}
	if last, _ := legacyMsgs[2].(map[string]any); last["id"] != messageID(t, reply2) {
		t.Fatalf("legacy room_read alias last = %v, want reply %s", last["id"], messageID(t, reply2))
	}
}

func t7InterruptData(t *testing.T, e *m7Env, raw any) bool {
	t.Helper()
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("message not object: %#v", raw)
	}
	data, _ := m["data"].(map[string]any)
	v, _ := data["interrupt"].(bool)
	return v
}

func TestT7RoomSayInterruptAllowedPairs(t *testing.T) {
	t.Run("CoS in Leader room recalls Leader and marks whole batch", func(t *testing.T) {
		e, leader, leaderRoom, office, _ := newOfficeWithNiuma(t, "阿牛")
		cosID, _ := e.seedCoS()
		if err := e.store.SetSite(e.ctx, leader, office, nowString()); err != nil {
			t.Fatalf("move leader site: %v", err)
		}
		before := e.app.Bus().LastID()
		out, terr := e.callTool(cosID, "room_say", map[string]any{
			"roomId": leaderRoom, "interrupt": true,
			"messages": []map[string]any{
				{"kind": "text", "content": []any{"stop"}, "data": map[string]any{"interrupt": false, "note": "keep"}},
				{"kind": "text", "content": []any{"new direction"}},
			},
		})
		if terr != nil {
			t.Fatalf("CoS interrupt in leader room: %v", terr)
		}
		msgs, _ := out["messages"].([]any)
		if len(msgs) != 2 || !t7InterruptData(t, e, msgs[0]) || !t7InterruptData(t, e, msgs[1]) {
			t.Fatalf("interrupt batch messages = %#v, want both data.interrupt=true", msgs)
		}
		for _, raw := range msgs {
			m := raw.(map[string]any)
			stored, found, err := e.store.GetMessage(e.ctx, m["id"].(string))
			if err != nil || !found {
				t.Fatalf("stored interrupt message %v: found=%v err=%v", m["id"], found, err)
			}
			var data map[string]any
			_ = json.Unmarshal(stored.Data, &data)
			if data["interrupt"] != true {
				t.Fatalf("stored data.interrupt = %v, want true (%s)", data["interrupt"], stored.Data)
			}
			if m["id"] == msgs[0].(map[string]any)["id"] && data["note"] != "keep" {
				t.Fatalf("stored data lost unrelated fields: %s", stored.Data)
			}
		}
		if got := e.siteRoom(leader); got != leaderRoom {
			t.Fatalf("leader site after CoS interrupt = %s, want force recalled %s", got, leaderRoom)
		}
		foundSiteEvent := false
		for _, ev := range e.eventsSince(before) {
			if ev.Type != "site.changed" {
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(ev.Data, &p)
			if p["agentId"] == leader && p["currentRoomId"] == leaderRoom && p["reason"] == SiteReasonForceRecall {
				foundSiteEvent = true
			}
		}
		if !foundSiteEvent {
			t.Fatalf("CoS interrupt did not publish leader force_recall site.changed")
		}
	})

	t.Run("Leader in team room marks whole batch with Niuma site in room", func(t *testing.T) {
		e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
		a := niuma[0]
		out, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId": office, "interrupt": true,
			"messages": []map[string]any{{"kind": "text", "content": []any{"stop and change"}}},
		})
		if terr != nil {
			t.Fatalf("Leader interrupt in team room: %v", terr)
		}
		m := officeSentMessages(t, out)[0]
		if !t7InterruptData(t, e, m) {
			t.Fatalf("leader interrupt message data = %v, want interrupt true", m["data"])
		}
		if got := e.siteRoom(a); got != office {
			t.Fatalf("niuma site after Leader interrupt = %s, want %s", got, office)
		}
	})
}

func TestT7RoomSayInterruptInvalidPairsNoSideEffects(t *testing.T) {
	e, leader, leaderRoom, office, niuma := newOfficeWithNiuma(t, "阿牛")
	cosID, bossRoom := e.seedCoS()
	a := niuma[0]
	latest := func(roomID string) int64 {
		seq, err := e.store.LatestSeq(e.ctx, roomID, "")
		if err != nil {
			t.Fatalf("LatestSeq(%s): %v", roomID, err)
		}
		return seq
	}
	sitesBefore := map[string]string{
		leader: e.siteRoom(leader),
		a:      e.siteRoom(a),
		cosID:  e.siteRoom(cosID),
	}
	cases := []struct {
		name, agent, room string
	}{
		{"niuma in team room", a, office},
		{"leader in leader room", leader, leaderRoom},
		{"cos in CoS Chat", cosID, bossRoom},
	}
	for _, tc := range cases {
		beforeSeqs := map[string]int64{leaderRoom: latest(leaderRoom), office: latest(office), bossRoom: latest(bossRoom)}
		_, terr := e.callTool(tc.agent, "room_say", map[string]any{
			"roomId": tc.room, "interrupt": true,
			"messages": []map[string]any{{"kind": "text", "content": []any{"illegal"}}},
		})
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("%s interrupt error = %v, want BAD_ARG", tc.name, terr)
		}
		for roomID, seq := range beforeSeqs {
			if got := latest(roomID); got != seq {
				t.Fatalf("%s interrupt created a message in %s: %d -> %d", tc.name, roomID, seq, got)
			}
		}
		for id, want := range sitesBefore {
			if got := e.siteRoom(id); got != want {
				t.Fatalf("%s interrupt changed site of %s: %s -> %s", tc.name, id, want, got)
			}
		}
	}
}

func TestT7RoomSayAndBossHTTPRejectForgedInterruptData(t *testing.T) {
	e, _, leaderRoom, office, niuma := newOfficeWithNiuma(t, "阿牛")
	cosID, bossRoom := e.seedCoS()
	a := niuma[0]

	// Niuma cannot smuggle data.interrupt into a team-room message without the
	// top-level parameter (and even an explicit false value is rejected).
	for _, data := range []map[string]any{{"interrupt": true}, {"interrupt": false}} {
		before, _ := e.store.LatestSeq(e.ctx, office, "")
		_, terr := e.callTool(a, "room_say", map[string]any{
			"roomId":   office,
			"messages": []map[string]any{{"kind": "text", "content": []any{"forge"}, "data": data}},
		})
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("niuma forged data.interrupt %v error = %v, want BAD_ARG", data, terr)
		}
		if after, _ := e.store.LatestSeq(e.ctx, office, ""); after != before {
			t.Fatalf("forged interrupt created a message: seq %d -> %d", before, after)
		}
	}

	// CoS in a legal room also cannot forge data.interrupt without top-level.
	beforeCos, _ := e.store.LatestSeq(e.ctx, leaderRoom, "")
	_, terr := e.callTool(cosID, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{
			"kind": "text", "content": []any{"forge cos"}, "data": map[string]any{"interrupt": true},
		}},
	})
	if terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("CoS forged data.interrupt error = %v, want BAD_ARG", terr)
	}
	if after, _ := e.store.LatestSeq(e.ctx, leaderRoom, ""); after != beforeCos {
		t.Fatalf("CoS forged interrupt created a message")
	}

	// Top-level interrupt on a legal pair overrides per-message data.interrupt
	// and preserves unrelated fields.
	out, terr := e.callTool(cosID, "room_say", map[string]any{
		"roomId": leaderRoom, "interrupt": true,
		"messages": []map[string]any{{
			"kind": "text", "content": []any{"legal"}, "data": map[string]any{"interrupt": false, "note": "n"},
		}},
	})
	if terr != nil {
		t.Fatalf("legal top-level interrupt with data override: %v", terr)
	}
	m := officeSentMessages(t, out)[0]
	stored, found, gerr := e.store.GetMessage(e.ctx, messageID(t, m))
	if gerr != nil || !found {
		t.Fatalf("stored legal interrupt message: found=%v err=%v", found, gerr)
	}
	var storedData map[string]any
	_ = json.Unmarshal(stored.Data, &storedData)
	if storedData["interrupt"] != true || storedData["note"] != "n" {
		t.Fatalf("stored legal interrupt data = %v, want interrupt=true note=n", storedData)
	}

	// Boss HTTP text and decision payloads cannot smuggle data.interrupt in any
	// room (including non-Boss rooms like the leader room and CoS Chat).
	for _, tc := range []struct {
		name  string
		room  string
		input shared.BossMessageInput
	}{
		{"leader room text", leaderRoom, shared.BossMessageInput{
			Kind: shared.MessageText, Content: shared.TextContent("boss forge"),
			Data: json.RawMessage(`{"interrupt":true}`),
		}},
		{"boss room text", bossRoom, shared.BossMessageInput{
			Kind: shared.MessageText, Content: shared.TextContent("boss forge"),
			Data: json.RawMessage(`{"interrupt":true}`),
		}},
		{"decision", leaderRoom, shared.BossMessageInput{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg_x", Approve: true})},
			Data:    json.RawMessage(`{"interrupt":true}`),
		}},
	} {
		before, _ := e.store.LatestSeq(e.ctx, tc.room, "")
		_, berr := e.app.BossSendMessage(e.ctx, tc.room, tc.input)
		if se, ok := shared.AsError(berr); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("boss %s data.interrupt error = %v, want BAD_ARG", tc.name, berr)
		}
		if after, _ := e.store.LatestSeq(e.ctx, tc.room, ""); after != before {
			t.Fatalf("boss %s data.interrupt created a message: %d -> %d", tc.name, before, after)
		}
	}
}

func TestT7RoomSummaryLatestMessageAndMembers(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := e.createLeader("Leader")
	ctx := e.ctx

	summaries, err := e.app.ListRooms(ctx, "")
	if err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	var emptySummary *shared.RoomSummary
	for i := range summaries {
		if summaries[i].Room.ID == leaderRoom {
			emptySummary = &summaries[i]
		}
	}
	if emptySummary == nil {
		t.Fatalf("ListRooms missing leader room %s", leaderRoom)
	}
	if emptySummary.LatestMessage != nil {
		t.Fatalf("empty room latestMessage = %+v, want nil", emptySummary.LatestMessage)
	}
	if len(emptySummary.Members) != 2 {
		t.Fatalf("leader room members = %+v, want boss+leader", emptySummary.Members)
	}

	// Latest message text contains only text parts (link/image/card objects do
	// not leak into text); Boss author metadata is projected.
	msg, err := e.app.BossSendMessage(ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText,
		Content: shared.Content{
			shared.TextPart("看图"),
			shared.LinkPart("https://example.com/x"),
		},
	})
	if err != nil {
		t.Fatalf("BossSendMessage: %v", err)
	}
	summaries, err = e.app.ListRooms(ctx, "")
	if err != nil {
		t.Fatalf("ListRooms after message: %v", err)
	}
	var leaderSummary *shared.RoomSummary
	for i := range summaries {
		if summaries[i].Room.ID == leaderRoom {
			leaderSummary = &summaries[i]
		}
	}
	if leaderSummary == nil || leaderSummary.LatestMessage == nil {
		t.Fatalf("leader summary latestMessage missing: %+v", leaderSummary)
	}
	lm := leaderSummary.LatestMessage
	if lm.ID != msg.ID || lm.Seq != msg.Seq || lm.Text != "看图" || lm.Kind != shared.MessageText ||
		lm.AuthorID != shared.BossMemberID || lm.AuthorName != "Boss" || lm.AuthorRole != shared.RoleBoss || lm.ThreadRootID != "" {
		t.Fatalf("leader latestMessage = %+v", lm)
	}

	// Team room: latest thread reply is projected with threadRootId and the
	// team room members include Leader + Niuma.
	niumaID, office := e.createNiuma(leaderID, "阿牛")
	rootOut, terr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId":   office,
		"messages": []map[string]any{{"kind": "text", "content": []any{"root"}}},
	})
	if terr != nil {
		t.Fatalf("leader root in office: %v", terr)
	}
	root := officeSentMessages(t, rootOut)[0]
	out, terr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId": office, "reply_to": messageID(t, root),
		"messages": []map[string]any{{"kind": "text", "content": []any{"回复内容"}}},
	})
	if terr != nil {
		t.Fatalf("leader reply in office: %v", terr)
	}
	reply := officeSentMessages(t, out)[0]

	summaries, err = e.app.ListRooms(ctx, "")
	if err != nil {
		t.Fatalf("ListRooms with office: %v", err)
	}
	var officeSummary *shared.RoomSummary
	for i := range summaries {
		if summaries[i].Room.ID == office {
			officeSummary = &summaries[i]
		}
	}
	if officeSummary == nil || officeSummary.LatestMessage == nil {
		t.Fatalf("office summary latestMessage missing: %+v", officeSummary)
	}
	om := officeSummary.LatestMessage
	if om.ID != messageID(t, reply) || om.ThreadRootID != messageID(t, root) || om.Text != "回复内容" ||
		om.AuthorID != leaderID || om.AuthorName != "Leader" || om.AuthorRole != shared.RoleLeader {
		t.Fatalf("office latestMessage = %+v", om)
	}
	roles := map[string]string{}
	for _, m := range officeSummary.Members {
		roles[m.AgentID] = m.Role
	}
	if roles[leaderID] != shared.RoleLeader || roles[niumaID] != shared.RoleNiuma {
		t.Fatalf("office members = %+v, want leader+niuma", officeSummary.Members)
	}
}
