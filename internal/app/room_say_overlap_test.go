package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

func t4ErrorJSON(t *testing.T, err *shared.Error) map[string]any {
	t.Helper()
	if err == nil {
		t.Fatalf("want structured error, got nil")
	}
	raw, merr := json.Marshal(err)
	if merr != nil {
		t.Fatalf("marshal error: %v", merr)
	}
	var payload map[string]any
	if uerr := json.Unmarshal(raw, &payload); uerr != nil {
		t.Fatalf("decode error JSON %s: %v", raw, uerr)
	}
	return payload
}

func t4DetailMessages(t *testing.T, err *shared.Error) []map[string]any {
	t.Helper()
	if err == nil || err.Code != shared.CodeNotCaughtUp {
		t.Fatalf("error = %v, want NOT_CAUGHT_UP", err)
	}
	payload := t4ErrorJSON(t, err)
	details, ok := payload["details"].(map[string]any)
	if !ok {
		t.Fatalf("error JSON missing details object: %v", payload)
	}
	raw, ok := details["messages"].([]any)
	if !ok {
		t.Fatalf("error details missing messages array: %v", details)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("details.messages item not an object: %#v", item)
		}
		out = append(out, m)
	}
	return out
}

func t4DetailSeqs(t *testing.T, msgs []map[string]any) []int64 {
	t.Helper()
	out := make([]int64, 0, len(msgs))
	for _, m := range msgs {
		seq, ok := m["seq"].(float64)
		if !ok {
			t.Fatalf("detail message missing numeric seq: %#v", m)
		}
		out = append(out, int64(seq))
	}
	return out
}

func t4AssertDetailMessage(t *testing.T, got map[string]any, wantID string, wantSeq int64,
	wantRoomID, wantThreadRootID, wantAuthorID, wantName, wantRole, wantCreatedAt, wantText string) {
	t.Helper()
	wantKeys := map[string]bool{
		"id": true, "seq": true, "roomId": true, "threadRootId": true,
		"authorId": true, "authorName": true, "authorRole": true,
		"createdAt": true, "text": true,
	}
	if len(got) != len(wantKeys) {
		t.Fatalf("detail message keys = %v, want exactly %v", got, wantKeys)
	}
	for k := range wantKeys {
		if _, ok := got[k]; !ok {
			t.Fatalf("detail message missing key %q: %#v", k, got)
		}
	}
	seq, _ := got["seq"].(float64)
	if got["id"] != wantID || int64(seq) != wantSeq || got["roomId"] != wantRoomID ||
		got["threadRootId"] != wantThreadRootID || got["authorId"] != wantAuthorID ||
		got["authorName"] != wantName || got["authorRole"] != wantRole ||
		got["createdAt"] != wantCreatedAt || got["text"] != wantText {
		t.Fatalf("detail message = %#v, want id=%s seq=%d room=%s thread=%q author=%s/%s/%s at=%s text=%q",
			got, wantID, wantSeq, wantRoomID, wantThreadRootID, wantAuthorID, wantName, wantRole, wantCreatedAt, wantText)
	}
}

func t4AuditCount(t *testing.T, e *m7Env, action, target string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND target = ?`, action, target).Scan(&n); err != nil {
		t.Fatalf("count audit %s/%s: %v", action, target, err)
	}
	return n
}

func t4AssertNoRoomSideEffects(t *testing.T, e *m7Env, roomID, siteAgent, siteBefore string, beforeEvents, latestBefore int64, auditBefore int) {
	t.Helper()
	if latest, err := e.store.LatestSeq(e.ctx, roomID, ""); err != nil || latest != latestBefore {
		t.Fatalf("rejected room_say changed latestSeq: %d -> %d (err=%v), want unchanged", latestBefore, latest, err)
	}
	if siteAfter := e.siteRow(siteAgent); siteAfter != siteBefore {
		t.Fatalf("rejected room_say changed site: %s -> %s", siteBefore, siteAfter)
	}
	if got := t4AuditCount(t, e, "room.say", roomID); got != auditBefore {
		t.Fatalf("rejected room_say audit rows = %d, want unchanged %d", got, auditBefore)
	}
	events := e.eventTypesSince(beforeEvents)
	for _, typ := range []string{"message.created", "site.changed", "delivery.failed"} {
		if len(events[typ]) != 0 {
			t.Fatalf("rejected room_say published %s: %v", typ, events[typ])
		}
	}
}

// TestT4OverlapMainScopeRejectsBatchAndPreservesOtherThreadUnread covers:
// main-conversation failure on the new message(s), whole-batch rejection with
// no message/site/audit/event side effects, structured details (exact fields,
// author names/roles, seq ASC, no duplicate for a 2-message batch), mark-read
// through main:<room> only, preserving an unread reply in another thread, a
// direct retry without room_read, and clientRequestId replay after retry.
func TestT4OverlapMainScopeRejectsBatchAndPreservesOtherThreadUnread(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	secID, _ := e.seedCoS()
	ctx := e.ctx

	rootA := t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "root A", nil)
	t3cInsertMessage(t, e, room, 2, rootA.ID, shared.BossMemberID, shared.AuthorBoss, "reply A", nil)
	t3cAssertSeqs(t, "leader reads thread A", roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "threadRootId": rootA.ID}), []int64{1, 2})

	rootC := t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "root C", nil)
	t3cAssertSeqs(t, "leader reads thread C root", roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "threadRootId": rootC.ID}), []int64{3})
	t3cInsertMessage(t, e, room, 4, rootC.ID, shared.BossMemberID, shared.AuthorBoss, "reply C stays unread", nil)

	cosMain := t3cInsertMessage(t, e, room, 5, "", secID, shared.AuthorCoS, "cos new one", nil)
	t3cInsertMessage(t, e, room, 6, "", leader, shared.AuthorLeader, "own main", nil)
	bossMain := t3cInsertMessage(t, e, room, 7, "", shared.BossMemberID, shared.AuthorBoss, "boss new two", nil)

	if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 3 {
		t.Fatalf("initial leader unread = %d, want 3 (reply C + two main; own excluded)", got)
	}
	latestBefore := int64(7)
	siteBefore := e.siteRow(leader)
	auditBefore := t4AuditCount(t, e, "room.say", room)
	busBefore := e.app.Bus().LastID()

	batch := map[string]any{
		"roomId": room, "clientRequestId": "t4-main-overlap",
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"reply one"}},
			{"kind": "text", "content": []any{"reply two"}},
		},
	}
	out, toolErr := e.callTool(leader, "room_say", batch)
	if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("overlapped main room_say = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
	}
	details := t4DetailMessages(t, toolErr)
	if got, want := t4DetailSeqs(t, details), []int64{5, 7}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("blocking detail seqs = %v, want %v (no duplicate for 2-message batch, own/thread reply excluded)", got, want)
	}
	t4AssertDetailMessage(t, details[0], cosMain.ID, 5, room, "", secID, "Old Humpy", shared.RoleCoS, cosMain.CreatedAt, "cos new one")
	t4AssertDetailMessage(t, details[1], bossMain.ID, 7, room, "", shared.BossMemberID, "Boss", shared.RoleBoss, bossMain.CreatedAt, "boss new two")
	payload := t4ErrorJSON(t, toolErr)
	if payload["code"] != shared.CodeNotCaughtUp || payload["message"] == "" {
		t.Fatalf("error JSON top-level shape = %v", payload)
	}
	hint, _ := payload["hint"].(string)
	for _, want := range []string{"details.messages", "blocking new message", "already marked read", "room_say", "room_read", "roomId", room, "reply_to"} {
		if !strings.Contains(hint, want) {
			t.Fatalf("NOT_CAUGHT_UP hint missing %q: %q", want, hint)
		}
	}
	for _, bad := range []string{"room_enter", "wait", "restart", "CoS", "cursor", "dead-letter", "envelope", "delivery"} {
		if strings.Contains(hint, bad) {
			t.Fatalf("NOT_CAUGHT_UP hint must not contain %q: %q", bad, hint)
		}
	}

	t4AssertNoRoomSideEffects(t, e, room, leader, siteBefore, busBefore, latestBefore, auditBefore)
	if msgs, err := e.store.RoomMessagesAfter(ctx, room, 0, 100); err != nil || len(msgs) != 7 {
		t.Fatalf("messages after rejected batch = %d err=%v, want 7 unchanged", len(msgs), err)
	}
	if cur := t3cCursor(t, e, leader, rooms.MainScope(room)); cur != 7 {
		t.Fatalf("main cursor after rejection = %d, want 7", cur)
	}
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 0 {
		t.Fatalf("room cursor after rejection = %d, want 0 (must not swallow other thread unread)", cur)
	}
	if cur := t3cCursor(t, e, leader, rooms.ThreadScope(rootC.ID)); cur != 3 {
		t.Fatalf("thread C cursor after rejection = %d, want 3 unchanged", cur)
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 1 {
		t.Fatalf("leader unread after rejection = %d, want 1 (thread C reply preserved)", got)
	}
	roomObj := mustGetRoom(t, e, room)
	leaderAgent := mustGetAgent(t, e, leader)
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, roomObj, leaderAgent, 0); err != nil || !unread {
		t.Fatalf("hasUnreadVisibleAfter after rejection = %v err=%v, want true (thread C reply remains)", unread, err)
	}
	visibleUnread, err := e.app.visibleUnreadMessagesForAgent(ctx, e.store, roomObj, leaderAgent)
	if err != nil || len(visibleUnread) != 1 || visibleUnread[0].Seq != 4 {
		t.Fatalf("unified notice/room_read visible unread after rejection = %v err=%v, want only thread C reply seq 4", visibleUnread, err)
	}
	if got := len(e.rt.sendsFor(leader)); got != 0 {
		t.Fatalf("rejected room_say enqueued %d delivery sends, want 0", got)
	}

	// The rejection already marked the blocking main messages read, so the
	// same batch (still carrying the unconsumed clientRequestId) succeeds
	// directly without calling room_read.
	out, toolErr = e.callTool(leader, "room_say", batch)
	if toolErr != nil {
		t.Fatalf("direct retry after overlap rejection = %v, want success", toolErr)
	}
	sent := officeSentMessages(t, out)
	if len(sent) != 2 || messageSeq(t, sent[0]) != 8 || messageSeq(t, sent[1]) != 9 {
		t.Fatalf("retry messages = %v, want 2 messages at seq 8,9", sent)
	}
	if got := t4AuditCount(t, e, "room.say", room); got != auditBefore+1 {
		t.Fatalf("audit rows after accepted retry = %d, want %d", got, auditBefore+1)
	}
	replay, toolErr := e.callTool(leader, "room_say", batch)
	if toolErr != nil {
		t.Fatalf("clientRequestId replay after retry = %v, want success", toolErr)
	}
	replayed := officeSentMessages(t, replay)
	if len(replayed) != 2 || messageID(t, replayed[0]) != messageID(t, sent[0]) || messageID(t, replayed[1]) != messageID(t, sent[1]) {
		t.Fatalf("replay messages = %v, want same ids as %v", replayed, sent)
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 9 {
		t.Fatalf("latestSeq after replay = %d, want 9 (no duplicate inserts)", latest)
	}
}

// TestT4OverlapThreadScopeAndMixedBatch covers: a thread send is blocked only
// by unread messages in that thread (main and other-thread unread do not
// block); the blocking thread messages are marked read via thread:<root>; and
// a mixed batch targeting main + a thread rejects as one batch, drops
// duplicate blockers (the thread root) and leaves an unrelated thread unread.
func TestT4OverlapThreadScopeAndMixedBatch(t *testing.T) {
	t.Run("thread target ignores main and other thread unread", func(t *testing.T) {
		e := newM7Env(t)
		leader, room := e.createLeader("Leader")
		ctx := e.ctx

		rootA := t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "root A", nil)
		t3cAssertSeqs(t, "read thread A root", roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "threadRootId": rootA.ID}), []int64{1})
		replyA := t3cInsertMessage(t, e, room, 2, rootA.ID, shared.BossMemberID, shared.AuthorBoss, "reply A", nil)
		t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "main unread", nil)
		rootB := t3cInsertMessage(t, e, room, 4, "", shared.BossMemberID, shared.AuthorBoss, "root B", nil)
		t3cInsertMessage(t, e, room, 5, rootB.ID, shared.BossMemberID, shared.AuthorBoss, "reply B", nil)

		if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 4 {
			t.Fatalf("initial unread = %d, want 4 (reply A + main + root B + reply B)", got)
		}
		latestBefore := int64(5)
		siteBefore := e.siteRow(leader)
		auditBefore := t4AuditCount(t, e, "room.say", room)
		busBefore := e.app.Bus().LastID()

		out, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId": room, "reply_to": rootA.ID,
			"messages": []map[string]any{
				{"kind": "text", "content": []any{"thread answer one"}},
				{"kind": "text", "content": []any{"thread answer two"}},
			},
		})
		if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("overlapped thread room_say = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
		}
		details := t4DetailMessages(t, toolErr)
		if got := t4DetailSeqs(t, details); len(got) != 1 || got[0] != 2 {
			t.Fatalf("thread blocker seqs = %v, want [2] (only same-thread reply)", got)
		}
		t4AssertDetailMessage(t, details[0], replyA.ID, 2, room, rootA.ID, shared.BossMemberID, "Boss", shared.RoleBoss, replyA.CreatedAt, "reply A")
		t4AssertNoRoomSideEffects(t, e, room, leader, siteBefore, busBefore, latestBefore, auditBefore)
		if cur := t3cCursor(t, e, leader, rooms.ThreadScope(rootA.ID)); cur != 2 {
			t.Fatalf("thread A cursor after rejection = %d, want 2", cur)
		}
		if cur := t3cCursor(t, e, leader, rooms.MainScope(room)); cur != 0 {
			t.Fatalf("main cursor after thread rejection = %d, want 0 (main unread untouched)", cur)
		}
		if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 0 {
			t.Fatalf("room cursor after thread rejection = %d, want 0", cur)
		}
		if cur := t3cCursor(t, e, leader, rooms.ThreadScope(rootB.ID)); cur != 0 {
			t.Fatalf("thread B cursor after thread A rejection = %d, want 0", cur)
		}
		if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 3 {
			t.Fatalf("unread after thread rejection = %d, want 3 (main + thread B remain)", got)
		}

		// Direct retry succeeds even though main and thread B are still unread.
		retry, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId": room, "reply_to": rootA.ID,
			"messages": []map[string]any{{"kind": "text", "content": []any{"thread answer"}}},
		})
		if toolErr != nil {
			t.Fatalf("thread retry after rejection = %v, want success", toolErr)
		}
		reply := officeSentMessages(t, retry)[0]
		if reply["threadRootId"] != rootA.ID {
			t.Fatalf("retry threadRootId = %v, want %s", reply["threadRootId"], rootA.ID)
		}
	})

	t.Run("mixed main and thread batch unions deduped blockers and keeps other thread unread", func(t *testing.T) {
		e := newM7Env(t)
		leader, room := e.createLeader("Leader")
		ctx := e.ctx

		rootA := t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "root A", nil)
		replyA := t3cInsertMessage(t, e, room, 2, rootA.ID, shared.BossMemberID, shared.AuthorBoss, "reply A", nil)
		mainMsg := t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "main three", nil)
		rootB := t3cInsertMessage(t, e, room, 4, "", shared.BossMemberID, shared.AuthorBoss, "root B", nil)
		t3cInsertMessage(t, e, room, 5, rootB.ID, shared.BossMemberID, shared.AuthorBoss, "reply B", nil)

		if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 5 {
			t.Fatalf("initial unread = %d, want 5", got)
		}
		latestBefore := int64(5)
		siteBefore := e.siteRow(leader)
		auditBefore := t4AuditCount(t, e, "room.say", room)
		busBefore := e.app.Bus().LastID()

		batch := map[string]any{
			"roomId": room,
			"messages": []map[string]any{
				{"kind": "text", "content": []any{"mixed main"}},
				{"kind": "text", "content": []any{"mixed thread A"}, "reply_to": rootA.ID},
			},
		}
		out, toolErr := e.callTool(leader, "room_say", batch)
		if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("mixed batch overlap = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
		}
		details := t4DetailMessages(t, toolErr)
		gotSeqs := t4DetailSeqs(t, details)
		wantSeqs := []int64{1, 2, 3, 4}
		if len(gotSeqs) != len(wantSeqs) {
			t.Fatalf("mixed batch blocker seqs = %v, want %v (root A deduped, thread B excluded)", gotSeqs, wantSeqs)
		}
		for i := range wantSeqs {
			if gotSeqs[i] != wantSeqs[i] {
				t.Fatalf("mixed batch blocker seqs = %v, want %v", gotSeqs, wantSeqs)
			}
		}
		t4AssertDetailMessage(t, details[0], rootA.ID, 1, room, "", shared.BossMemberID, "Boss", shared.RoleBoss, rootA.CreatedAt, "root A")
		t4AssertDetailMessage(t, details[1], replyA.ID, 2, room, rootA.ID, shared.BossMemberID, "Boss", shared.RoleBoss, replyA.CreatedAt, "reply A")
		t4AssertDetailMessage(t, details[2], mainMsg.ID, 3, room, "", shared.BossMemberID, "Boss", shared.RoleBoss, mainMsg.CreatedAt, "main three")
		t4AssertDetailMessage(t, details[3], rootB.ID, 4, room, "", shared.BossMemberID, "Boss", shared.RoleBoss, rootB.CreatedAt, "root B")
		t4AssertNoRoomSideEffects(t, e, room, leader, siteBefore, busBefore, latestBefore, auditBefore)

		if cur := t3cCursor(t, e, leader, rooms.MainScope(room)); cur != 4 {
			t.Fatalf("main cursor after mixed rejection = %d, want 4", cur)
		}
		if cur := t3cCursor(t, e, leader, rooms.ThreadScope(rootA.ID)); cur != 2 {
			t.Fatalf("thread A cursor after mixed rejection = %d, want 2", cur)
		}
		if cur := t3cCursor(t, e, leader, rooms.ThreadScope(rootB.ID)); cur != 0 {
			t.Fatalf("thread B cursor after mixed rejection = %d, want 0 (other thread untouched)", cur)
		}
		if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 0 {
			t.Fatalf("room cursor after mixed rejection = %d, want 0", cur)
		}
		if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 1 {
			t.Fatalf("unread after mixed rejection = %d, want 1 (only thread B reply remains)", got)
		}

		// Retry the same mixed batch directly: both targeted scopes are now
		// read, and the still-unread thread B reply is not a target.
		retry, toolErr := e.callTool(leader, "room_say", batch)
		if toolErr != nil {
			t.Fatalf("mixed batch direct retry = %v, want success", toolErr)
		}
		sent := officeSentMessages(t, retry)
		if len(sent) != 2 || sent[0]["threadRootId"] != nil || sent[1]["threadRootId"] != rootA.ID {
			t.Fatalf("mixed retry messages = %v, want main then thread A reply", sent)
		}
	})

	t.Run("office niuma visibility scopes blockers to addressed main and participated threads", func(t *testing.T) {
		e, leaderID, _, office, niuma := newOfficeWithNiuma(t, "阿牛", "阿花")
		a, b := niuma[0], niuma[1]
		ctx := e.ctx

		rootA := t3cInsertMessage(t, e, office, 1, "", leaderID, shared.AuthorLeader, "root for A", []string{a})
		if _, err := e.store.EnsureThread(ctx, "thr_t4_vis_a", office, rootA.ID, nowString()); err != nil {
			t.Fatalf("ensure thread A: %v", err)
		}
		if err := e.store.AddThreadFollower(ctx, rootA.ID, a); err != nil {
			t.Fatalf("follower A: %v", err)
		}
		t3cInsertMessage(t, e, office, 2, rootA.ID, leaderID, shared.AuthorLeader, "reply for A", nil)
		rootB := t3cInsertMessage(t, e, office, 3, "", leaderID, shared.AuthorLeader, "root for B", []string{b})
		if _, err := e.store.EnsureThread(ctx, "thr_t4_vis_b", office, rootB.ID, nowString()); err != nil {
			t.Fatalf("ensure thread B: %v", err)
		}
		if err := e.store.AddThreadFollower(ctx, rootB.ID, b); err != nil {
			t.Fatalf("follower B: %v", err)
		}
		t3cInsertMessage(t, e, office, 4, rootB.ID, leaderID, shared.AuthorLeader, "reply for B", nil)
		mainA := t3cInsertMessage(t, e, office, 5, "", leaderID, shared.AuthorLeader, "main for A", []string{a})

		if got := e.app.unreadCountForAgent(ctx, e.store, a, office); got != 3 {
			t.Fatalf("Niuma A initial unread = %d, want 3 (root A + reply A + main A; B thread invisible)", got)
		}
		siteBefore := e.siteRow(a)
		latestBefore := int64(5)
		auditBefore := t4AuditCount(t, e, "room.say", office)
		busBefore := e.app.Bus().LastID()

		out, toolErr := e.callTool(a, "room_say", map[string]any{
			"roomId": office, "messages": []map[string]any{{"kind": "text", "content": []any{"niuma main send"}}},
		})
		if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("Niuma main overlap = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
		}
		details := t4DetailMessages(t, toolErr)
		if got := t4DetailSeqs(t, details); len(got) != 2 || got[0] != 1 || got[1] != 5 {
			t.Fatalf("Niuma blockers = %v, want [1 5] (visible main only)", got)
		}
		t4AssertDetailMessage(t, details[0], rootA.ID, 1, office, "", leaderID, "Leader", shared.RoleLeader, rootA.CreatedAt, "root for A")
		t4AssertDetailMessage(t, details[1], mainA.ID, 5, office, "", leaderID, "Leader", shared.RoleLeader, mainA.CreatedAt, "main for A")
		t4AssertNoRoomSideEffects(t, e, office, a, siteBefore, busBefore, latestBefore, auditBefore)
		if cur := t3cCursor(t, e, a, rooms.MainScope(office)); cur != 5 {
			t.Fatalf("Niuma A main cursor = %d, want 5", cur)
		}
		if cur := t3cCursor(t, e, a, rooms.ThreadScope(rootA.ID)); cur != 0 {
			t.Fatalf("Niuma A thread A cursor = %d, want 0 (reply A stays unread)", cur)
		}
		if got := e.app.unreadCountForAgent(ctx, e.store, a, office); got != 1 {
			t.Fatalf("Niuma A unread after rejection = %d, want 1 (visible reply A remains; B invisible)", got)
		}

		// A direct main retry succeeds: only the invisible B thread is unread
		// outside the main scope now.
		retry, toolErr := e.callTool(a, "room_say", map[string]any{
			"roomId": office, "messages": []map[string]any{{"kind": "text", "content": []any{"niuma main retry"}}},
		})
		if toolErr != nil {
			t.Fatalf("Niuma main retry = %v, want success", toolErr)
		}
		if len(officeSentMessages(t, retry)) != 1 {
			t.Fatalf("Niuma retry result = %v, want 1 message", retry)
		}
	})
}

// TestT4ReplayBeforeGateAndBlockedSendDoesNotConsumeClientRequestID covers:
// an accepted batch replays successfully even after newer unread arrives
// (idempotent replay runs before the overlap gate), and a rejected batch
// leaves no message/clientRequestId rows so the same key retries cleanly.
func TestT4ReplayBeforeGateAndBlockedSendDoesNotConsumeClientRequestID(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	ctx := e.ctx

	firstArgs := map[string]any{
		"roomId": room, "clientRequestId": "t4-idem-1",
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"first"}},
			{"kind": "text", "content": []any{"second"}},
		},
	}
	out, toolErr := e.callTool(leader, "room_say", firstArgs)
	if toolErr != nil {
		t.Fatalf("initial room_say = %v", toolErr)
	}
	first := officeSentMessages(t, out)
	if len(first) != 2 || messageSeq(t, first[0]) != 1 || messageSeq(t, first[1]) != 2 {
		t.Fatalf("initial room_say messages = %v, want seq 1,2", first)
	}

	t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "new overlap after success", nil)
	if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 1 {
		t.Fatalf("unread after new boss message = %d, want 1", got)
	}

	// Replay of the earlier accepted batch must return its messages before the
	// gate evaluates the newer unread message; nothing new is marked read.
	replay, toolErr := e.callTool(leader, "room_say", firstArgs)
	if toolErr != nil {
		t.Fatalf("replay before gate = %v, want success", toolErr)
	}
	replayed := officeSentMessages(t, replay)
	if len(replayed) != 2 || messageID(t, replayed[0]) != messageID(t, first[0]) || messageID(t, replayed[1]) != messageID(t, first[1]) {
		t.Fatalf("replay messages = %v, want original %v", replayed, first)
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 3 {
		t.Fatalf("latestSeq after replay = %d, want 3", latest)
	}
	if cur := t3cCursor(t, e, leader, rooms.MainScope(room)); cur != 0 {
		t.Fatalf("main cursor after replay = %d, want 0 (replay must not mark new unread read)", cur)
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 1 {
		t.Fatalf("unread after replay = %d, want 1", got)
	}
	auditBeforeBlock := t4AuditCount(t, e, "room.say", room)

	blockedArgs := map[string]any{
		"roomId": room, "clientRequestId": "t4-idem-2",
		"messages": []map[string]any{
			{"kind": "text", "content": []any{"blocked a"}},
			{"kind": "text", "content": []any{"blocked b"}},
		},
	}
	busBefore := e.app.Bus().LastID()
	out, toolErr = e.callTool(leader, "room_say", blockedArgs)
	if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("blocked room_say = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
	}
	details := t4DetailMessages(t, toolErr)
	if got := t4DetailSeqs(t, details); len(got) != 1 || got[0] != 3 {
		t.Fatalf("blocked details seqs = %v, want [3]", got)
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 3 {
		t.Fatalf("latestSeq after blocked send = %d, want 3", latest)
	}
	if got := t4AuditCount(t, e, "room.say", room); got != auditBeforeBlock {
		t.Fatalf("audit rows after blocked send = %d, want %d", got, auditBeforeBlock)
	}
	if events := e.eventTypesSince(busBefore); len(events["message.created"]) != 0 || len(events["site.changed"]) != 0 {
		t.Fatalf("blocked send events = %v, want none", events)
	}
	blockedIDs := []string{
		scopedClientID(leader, "t4-idem-2", 0),
		scopedClientID(leader, "t4-idem-2", 1),
	}
	if stored, err := e.store.MessagesByClientIDs(ctx, blockedIDs); err != nil || len(stored) != 0 {
		t.Fatalf("blocked send consumed clientRequestId rows: %v err=%v", stored, err)
	}

	// Same key retries successfully because the blocking message was marked
	// read; a second replay returns the stored retry batch once.
	out, toolErr = e.callTool(leader, "room_say", blockedArgs)
	if toolErr != nil {
		t.Fatalf("retry blocked clientRequestId = %v, want success", toolErr)
	}
	retried := officeSentMessages(t, out)
	if len(retried) != 2 || messageSeq(t, retried[0]) != 4 || messageSeq(t, retried[1]) != 5 {
		t.Fatalf("retry messages = %v, want seq 4,5", retried)
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 5 {
		t.Fatalf("latestSeq after retry = %d, want 5", latest)
	}
	auditAfterRetry := t4AuditCount(t, e, "room.say", room)
	if auditAfterRetry != auditBeforeBlock+1 {
		t.Fatalf("audit rows after retry = %d, want %d", auditAfterRetry, auditBeforeBlock+1)
	}
	replay, toolErr = e.callTool(leader, "room_say", blockedArgs)
	if toolErr != nil {
		t.Fatalf("replay retried clientRequestId = %v, want success", toolErr)
	}
	replayed = officeSentMessages(t, replay)
	if len(replayed) != 2 || messageID(t, replayed[0]) != messageID(t, retried[0]) || messageID(t, replayed[1]) != messageID(t, retried[1]) {
		t.Fatalf("replay retried messages = %v, want %v", replayed, retried)
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 5 {
		t.Fatalf("latestSeq after retried replay = %d, want 5", latest)
	}
	if got := t4AuditCount(t, e, "room.say", room); got != auditAfterRetry {
		t.Fatalf("audit rows after retried replay = %d, want %d", got, auditAfterRetry)
	}
	if stored, err := e.store.MessagesByClientIDs(ctx, blockedIDs); err != nil || len(stored) != 2 {
		t.Fatalf("stored retry client messages = %d err=%v, want 2", len(stored), err)
	}
}

// TestT4OverlapMainCursorRecognizedByRoomReadAndNotice confirms main:<room>
// is honored by the unified unread predicates behind room_read and notice:
// after a main rejection marks main messages read, default room_read and
// visibleUnreadMessagesForAgent return only the still-unread thread reply and
// do not swallow it, while a newer main message still becomes unread.
func TestT4OverlapMainCursorRecognizedByRoomReadAndNotice(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	ctx := e.ctx

	rootA := t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "root A", nil)
	t3cAssertSeqs(t, "leader reads root A", roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "threadRootId": rootA.ID}), []int64{1})
	replyA := t3cInsertMessage(t, e, room, 2, rootA.ID, shared.BossMemberID, shared.AuthorBoss, "reply A remains unread", nil)
	mainMsg := t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "new main", nil)

	_, toolErr := e.callTool(leader, "room_say", map[string]any{
		"roomId": room, "messages": []map[string]any{{"kind": "text", "content": []any{"reply"}}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("main overlap error = %v, want NOT_CAUGHT_UP", toolErr)
	}
	details := t4DetailMessages(t, toolErr)
	if got := t4DetailSeqs(t, details); len(got) != 1 || got[0] != 3 {
		t.Fatalf("main overlap blockers = %v, want [3]", got)
	}
	t4AssertDetailMessage(t, details[0], mainMsg.ID, 3, room, "", shared.BossMemberID, "Boss", shared.RoleBoss, mainMsg.CreatedAt, "new main")
	if cur := t3cCursor(t, e, leader, rooms.MainScope(room)); cur != 3 {
		t.Fatalf("main cursor after rejection = %d, want 3", cur)
	}
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 0 {
		t.Fatalf("room cursor after rejection = %d, want 0", cur)
	}

	roomObj := mustGetRoom(t, e, room)
	leaderAgent := mustGetAgent(t, e, leader)
	visibleUnread, err := e.app.visibleUnreadMessagesForAgent(ctx, e.store, roomObj, leaderAgent)
	if err != nil || len(visibleUnread) != 1 || visibleUnread[0].Seq != replyA.Seq {
		t.Fatalf("visibleUnreadMessagesForAgent after rejection = %v err=%v, want only reply A seq %d", visibleUnread, err, replyA.Seq)
	}
	got := roomReadSeqs(t, e, leader, map[string]any{"roomId": room})
	t3cAssertSeqs(t, "default room_read after main overlap rejection", got, []int64{2})
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 2 {
		t.Fatalf("room cursor after default read = %d, want 2", cur)
	}
	if cur := t3cCursor(t, e, leader, rooms.MainScope(room)); cur != 3 {
		t.Fatalf("main cursor after default read = %d, want 3 unchanged", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 0 {
		t.Fatalf("unread after default read = %d, want 0", unread)
	}

	// A newer main message is still unread after the main cursor 3.
	t3cInsertMessage(t, e, room, 4, "", shared.BossMemberID, shared.AuthorBoss, "later main", nil)
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 1 {
		t.Fatalf("unread with later main = %d, want 1", unread)
	}
	got = roomReadSeqs(t, e, leader, map[string]any{"roomId": room})
	t3cAssertSeqs(t, "default room_read returns later main", got, []int64{4})
}
