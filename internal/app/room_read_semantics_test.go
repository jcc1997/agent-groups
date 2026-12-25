package app

import (
	"encoding/json"
	"fmt"
	"testing"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// t3cInsertMessage writes a room message directly (no delivery side effects)
// so room_read cursor semantics can be verified deterministically.
func t3cInsertMessage(t *testing.T, e *m7Env, roomID string, seq int64, threadRootID, authorID, authorKind, text string, mentions []string) shared.Message {
	t.Helper()
	if mentions == nil {
		mentions = []string{}
	}
	mj, err := json.Marshal(mentions)
	if err != nil {
		t.Fatalf("marshal mentions: %v", err)
	}
	m := shared.Message{
		ID: fmt.Sprintf("msg_t3c_%d_%s", seq, roomID), RoomID: roomID,
		ThreadRootID: threadRootID, Seq: seq,
		AuthorID: authorID, AuthorKind: authorKind,
		Content: shared.TextContent(text), Kind: shared.MessageText,
		Mentions: mj, Data: json.RawMessage("{}"), CreatedAt: nowString(),
	}
	if err := e.store.InsertMessage(e.ctx, m); err != nil {
		t.Fatalf("insert message seq %d: %v", seq, err)
	}
	return m
}

func t3cCursor(t *testing.T, e *m7Env, agentID, scope string) int64 {
	t.Helper()
	cur, err := e.store.CursorGet(e.ctx, agentID, scope)
	if err != nil {
		t.Fatalf("cursor get %s %s: %v", agentID, scope, err)
	}
	return cur
}

func t3cAssertSeqs(t *testing.T, label string, got, want []int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

// TestT3cRoomReadUnreadPaginationAndHistory covers default room_read returning
// unread only (own messages excluded), cursor advancement after reads, limit
// pagination advancing only to the last returned seq, and explicit afterSeq
// history not regressing/changing the read position unless it returns visible
// messages newer than the cursor.
func TestT3cRoomReadUnreadPaginationAndHistory(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	ctx := e.ctx

	t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "one", nil)
	t3cInsertMessage(t, e, room, 2, "", shared.BossMemberID, shared.AuthorBoss, "two", nil)
	t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "three", nil)
	t3cInsertMessage(t, e, room, 4, "", leader, shared.AuthorLeader, "own message", nil)
	t3cInsertMessage(t, e, room, 5, "", shared.BossMemberID, shared.AuthorBoss, "five", nil)

	if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 4 {
		t.Fatalf("initial unread = %d, want 4 (own seq 4 excluded)", got)
	}

	// Limit 2 returns the first two unread messages and advances only to the
	// last returned seq; the rest stays unread.
	got := roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "limit": 2})
	t3cAssertSeqs(t, "page 1", got, []int64{1, 2})
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 2 {
		t.Fatalf("cursor after page 1 = %d, want 2", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 2 {
		t.Fatalf("unread after page 1 = %d, want 2 (seqs 3,5 remain)", unread)
	}

	// Next default read returns the remaining unread (skipping own seq 4) and
	// advances the cursor to 5. A third call is empty.
	got = roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "limit": 2})
	t3cAssertSeqs(t, "page 2", got, []int64{3, 5})
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 5 {
		t.Fatalf("cursor after page 2 = %d, want 5", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 0 {
		t.Fatalf("unread after page 2 = %d, want 0", unread)
	}
	if got := roomReadSeqs(t, e, leader, map[string]any{"roomId": room}); len(got) != 0 {
		t.Fatalf("caught-up room_read = %v, want empty", got)
	}

	// Explicit afterSeq history returns old/read/own visible messages without
	// changing the cursor or unread state.
	got = roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "afterSeq": 0})
	t3cAssertSeqs(t, "history afterSeq 0", got, []int64{1, 2, 3, 4, 5})
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 5 {
		t.Fatalf("cursor after old history = %d, want 5 (no regression)", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 0 {
		t.Fatalf("unread after old history = %d, want 0", unread)
	}
	got = roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "afterSeq": 3})
	t3cAssertSeqs(t, "history afterSeq 3", got, []int64{4, 5})

	// Explicit afterSeq history that includes a visible message newer than the
	// cursor advances the cursor to that max returned seq.
	t3cInsertMessage(t, e, room, 6, "", shared.BossMemberID, shared.AuthorBoss, "six", nil)
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 1 {
		t.Fatalf("unread after seq 6 = %d, want 1", unread)
	}
	got = roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "afterSeq": 2})
	t3cAssertSeqs(t, "history afterSeq 2 with newer visible", got, []int64{3, 4, 5, 6})
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 6 {
		t.Fatalf("cursor after history with newer visible = %d, want 6", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 0 {
		t.Fatalf("unread after history with newer visible = %d, want 0", unread)
	}

	// An own message after the cursor is neither unread nor returned by
	// default room_read.
	t3cInsertMessage(t, e, room, 7, "", leader, shared.AuthorLeader, "own after cursor", nil)
	if unread := e.app.unreadCountForAgent(ctx, e.store, leader, room); unread != 0 {
		t.Fatalf("unread with own seq 7 = %d, want 0", unread)
	}
	if got := roomReadSeqs(t, e, leader, map[string]any{"roomId": room}); len(got) != 0 {
		t.Fatalf("default room_read with only own seq 7 = %v, want empty", got)
	}
	if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 6 {
		t.Fatalf("cursor after own-only room_read = %d, want 6", cur)
	}
}

// TestT3cThreadReadCursorIsolationAndOfficeNiuma covers thread reads returning
// root + replies, advancing only thread:<rootId>, default room_read skipping
// thread-read messages while keeping other threads/main unread, independent
// thread cursors, non-participant Niuma explicit read without joining, and own
// messages never unread.
func TestT3cThreadReadCursorIsolationAndOfficeNiuma(t *testing.T) {
	e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛", "阿花")
	a, b := niuma[0], niuma[1]
	ctx := e.ctx

	rootA := t3cInsertMessage(t, e, office, 1, "", leader, shared.AuthorLeader, "root A", []string{a})
	if _, err := e.store.EnsureThread(ctx, "thr_t3c_a", office, rootA.ID, nowString()); err != nil {
		t.Fatalf("ensure thread A: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootA.ID, a); err != nil {
		t.Fatalf("follower A: %v", err)
	}
	rootC := t3cInsertMessage(t, e, office, 2, "", leader, shared.AuthorLeader, "root C", []string{a})
	if _, err := e.store.EnsureThread(ctx, "thr_t3c_c", office, rootC.ID, nowString()); err != nil {
		t.Fatalf("ensure thread C: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootC.ID, a); err != nil {
		t.Fatalf("follower C: %v", err)
	}
	t3cInsertMessage(t, e, office, 3, rootA.ID, leader, shared.AuthorLeader, "reply A", nil)
	t3cInsertMessage(t, e, office, 4, rootC.ID, leader, shared.AuthorLeader, "reply C", nil)
	rootB := t3cInsertMessage(t, e, office, 5, "", leader, shared.AuthorLeader, "root B", []string{b})
	if _, err := e.store.EnsureThread(ctx, "thr_t3c_b", office, rootB.ID, nowString()); err != nil {
		t.Fatalf("ensure thread B: %v", err)
	}
	if err := e.store.AddThreadFollower(ctx, rootB.ID, b); err != nil {
		t.Fatalf("follower B: %v", err)
	}
	t3cInsertMessage(t, e, office, 6, rootB.ID, leader, shared.AuthorLeader, "reply B", nil)
	t3cInsertMessage(t, e, office, 7, "", leader, shared.AuthorLeader, "main A", []string{a})
	t3cInsertMessage(t, e, office, 8, "", a, shared.AuthorNiuma, "own A", nil)
	t3cInsertMessage(t, e, office, 9, "", leader, shared.AuthorLeader, "main B", []string{b})

	room := mustGetRoom(t, e, office)
	agentA := mustGetAgent(t, e, a)
	agentB := mustGetAgent(t, e, b)
	if got := e.app.unreadCountForAgent(ctx, e.store, a, office); got != 5 {
		t.Fatalf("A initial unread = %d, want 5 (threads A/C + main A; own excluded)", got)
	}
	if got := e.app.unreadCountForAgent(ctx, e.store, b, office); got != 3 {
		t.Fatalf("B initial unread = %d, want 3 (thread B + main B)", got)
	}

	// A reads thread A: returns root + reply in seq order and advances only
	// thread:<rootA>.
	got := roomReadSeqs(t, e, a, map[string]any{"roomId": office, "threadRootId": rootA.ID})
	t3cAssertSeqs(t, "A thread A read", got, []int64{1, 3})
	if cur := t3cCursor(t, e, a, rooms.ThreadScope(rootA.ID)); cur != 3 {
		t.Fatalf("A thread A cursor = %d, want 3", cur)
	}
	if cur := t3cCursor(t, e, a, rooms.RoomScope(office)); cur != 0 {
		t.Fatalf("A room cursor after thread A read = %d, want 0", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, a, office); unread != 3 {
		t.Fatalf("A unread after thread A read = %d, want 3 (thread C + main A remain)", unread)
	}
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, room, agentA, 0); err != nil || !unread {
		t.Fatalf("A hasUnread after thread A read = %v err=%v, want true", unread, err)
	}

	// Default room_read excludes thread-A messages but still returns thread C
	// and main A; own seq 8 is skipped.
	got = roomReadSeqs(t, e, a, map[string]any{"roomId": office})
	t3cAssertSeqs(t, "A default after thread read", got, []int64{2, 4, 7})
	if cur := t3cCursor(t, e, a, rooms.RoomScope(office)); cur != 7 {
		t.Fatalf("A room cursor after default read = %d, want 7", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, a, office); unread != 0 {
		t.Fatalf("A unread after default read = %d, want 0", unread)
	}
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, room, agentA, 7); err != nil || unread {
		t.Fatalf("A hasUnread after default read = %v err=%v, want false", unread, err)
	}
	if got := roomReadSeqs(t, e, a, map[string]any{"roomId": office}); len(got) != 0 {
		t.Fatalf("A second default room_read = %v, want empty (own seq 8 ignored)", got)
	}

	// Two threads stay independent: reading thread C advances only its cursor
	// and does not move the room cursor or thread A's cursor.
	got = roomReadSeqs(t, e, a, map[string]any{"roomId": office, "threadRootId": rootC.ID})
	t3cAssertSeqs(t, "A thread C read", got, []int64{2, 4})
	if cur := t3cCursor(t, e, a, rooms.ThreadScope(rootC.ID)); cur != 4 {
		t.Fatalf("A thread C cursor = %d, want 4", cur)
	}
	if cur := t3cCursor(t, e, a, rooms.ThreadScope(rootA.ID)); cur != 3 {
		t.Fatalf("A thread A cursor after thread C read = %d, want 3", cur)
	}
	if cur := t3cCursor(t, e, a, rooms.RoomScope(office)); cur != 7 {
		t.Fatalf("A room cursor after thread C read = %d, want 7", cur)
	}

	// B is not a participant of thread A; explicitly reading it returns the
	// whole thread without joining it and without touching B's room cursor.
	if joined, err := e.store.IsThreadFollower(ctx, rootA.ID, b); err != nil || joined {
		t.Fatalf("precondition: B already follows thread A: joined=%v err=%v", joined, err)
	}
	got = roomReadSeqs(t, e, b, map[string]any{"roomId": office, "threadRootId": rootA.ID})
	t3cAssertSeqs(t, "B explicit thread A read", got, []int64{1, 3})
	if joined, err := e.store.IsThreadFollower(ctx, rootA.ID, b); err != nil || joined {
		t.Fatalf("B explicit thread A read joined follower: joined=%v err=%v", joined, err)
	}
	if cur := t3cCursor(t, e, b, rooms.ThreadScope(rootA.ID)); cur != 3 {
		t.Fatalf("B thread A cursor = %d, want 3", cur)
	}
	if cur := t3cCursor(t, e, b, rooms.RoomScope(office)); cur != 0 {
		t.Fatalf("B room cursor after thread A read = %d, want 0", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, b, office); unread != 3 {
		t.Fatalf("B unread after thread A read = %d, want 3 (thread B + main B untouched)", unread)
	}

	// B reads thread B (root + reply), leaving main B as the only unread.
	got = roomReadSeqs(t, e, b, map[string]any{"roomId": office, "threadRootId": rootB.ID})
	t3cAssertSeqs(t, "B thread B read", got, []int64{5, 6})
	if cur := t3cCursor(t, e, b, rooms.ThreadScope(rootB.ID)); cur != 6 {
		t.Fatalf("B thread B cursor = %d, want 6", cur)
	}
	if cur := t3cCursor(t, e, b, rooms.RoomScope(office)); cur != 0 {
		t.Fatalf("B room cursor after thread B read = %d, want 0", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, b, office); unread != 1 {
		t.Fatalf("B unread after thread B read = %d, want 1 (main B remains)", unread)
	}
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, room, agentB, 0); err != nil || !unread {
		t.Fatalf("B hasUnread after thread B read = %v err=%v, want true (main B remains)", unread, err)
	}
	got = roomReadSeqs(t, e, b, map[string]any{"roomId": office})
	t3cAssertSeqs(t, "B default after thread read", got, []int64{9})
	if cur := t3cCursor(t, e, b, rooms.RoomScope(office)); cur != 9 {
		t.Fatalf("B room cursor after default read = %d, want 9", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, b, office); unread != 0 {
		t.Fatalf("B unread after default read = %d, want 0", unread)
	}
}

// TestT3cCoSLeaderRoomReadClearsUnread covers CoS unread in a non-site Leader
// room being cleared by default room_read without moving its fixed site or
// room cursor beyond the returned visible messages.
func TestT3cCoSLeaderRoomReadClearsUnread(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader A")
	secID, bossRoom := e.seedCoS()
	ctx := e.ctx

	t3cInsertMessage(t, e, leaderRoom, 1, "", shared.BossMemberID, shared.AuthorBoss, "boss in leader room", nil)
	t3cInsertMessage(t, e, leaderRoom, 2, "", leader, shared.AuthorLeader, "leader note", nil)
	t3cInsertMessage(t, e, leaderRoom, 3, "", secID, shared.AuthorCoS, "cos own note", nil)

	if got := e.app.unreadCountForAgent(ctx, e.store, secID, leaderRoom); got != 2 {
		t.Fatalf("CoS unread = %d, want 2 (boss + leader; own excluded)", got)
	}
	room := mustGetRoom(t, e, leaderRoom)
	cosAgent := mustGetAgent(t, e, secID)
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, room, cosAgent, 0); err != nil || !unread {
		t.Fatalf("CoS hasUnread before room_read = %v err=%v, want true", unread, err)
	}

	got := roomReadSeqs(t, e, secID, map[string]any{"roomId": leaderRoom})
	t3cAssertSeqs(t, "CoS default room_read", got, []int64{1, 2})
	if cur := t3cCursor(t, e, secID, rooms.RoomScope(leaderRoom)); cur != 2 {
		t.Fatalf("CoS room cursor after room_read = %d, want 2", cur)
	}
	if unread := e.app.unreadCountForAgent(ctx, e.store, secID, leaderRoom); unread != 0 {
		t.Fatalf("CoS unread after room_read = %d, want 0", unread)
	}
	if unread, err := e.app.hasUnreadVisibleAfter(ctx, e.store, room, cosAgent, 2); err != nil || unread {
		t.Fatalf("CoS hasUnread after room_read = %v err=%v, want false", unread, err)
	}
	if got := roomReadSeqs(t, e, secID, map[string]any{"roomId": leaderRoom}); len(got) != 0 {
		t.Fatalf("CoS second room_read = %v, want empty", got)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("CoS site after room_read = %s, want fixed CoS Chat %s", got, bossRoom)
	}
}

// TestT3cRoomSayGateUsesUnifiedReadPosition verifies the room_say caught-up
// gate uses the same read predicate: unread blocks, default room_read clears
// it, own messages are ignored, and a thread read clears thread unread for an
// office Niuma without moving its room cursor.
func TestT3cRoomSayGateUsesUnifiedReadPosition(t *testing.T) {
	t.Run("leader room default room_read clears gate", func(t *testing.T) {
		e := newM7Env(t)
		leader, room := e.createLeader("Leader")
		t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "unread before send", nil)
		t3cInsertMessage(t, e, room, 2, "", leader, shared.AuthorLeader, "own before send", nil)

		_, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId": room, "messages": []map[string]any{{"kind": "text", "content": []any{"reply"}}},
		})
		if toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("room_say with unread = %v, want NOT_CAUGHT_UP", toolErr)
		}
		if got := roomReadSeqs(t, e, leader, map[string]any{"roomId": room}); len(got) != 1 || got[0] != 1 {
			t.Fatalf("room_read = %v, want [1]", got)
		}
		if cur := t3cCursor(t, e, leader, rooms.RoomScope(room)); cur != 1 {
			t.Fatalf("cursor after room_read = %d, want 1", cur)
		}
		// Own seq 2 is newer than the cursor but is not unread and must not
		// block the gate.
		if _, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId": room, "messages": []map[string]any{{"kind": "text", "content": []any{"reply after read"}}},
		}); toolErr != nil {
			t.Fatalf("room_say after room_read (own seq ignored) = %v, want success", toolErr)
		}
	})

	t.Run("office niuma thread read clears gate", func(t *testing.T) {
		e, leader, _, office, niuma := newOfficeWithNiuma(t, "阿牛")
		a := niuma[0]
		root := t3cInsertMessage(t, e, office, 1, "", leader, shared.AuthorLeader, "thread root", []string{a})
		if _, err := e.store.EnsureThread(e.ctx, "thr_t3c_gate", office, root.ID, nowString()); err != nil {
			t.Fatalf("ensure thread: %v", err)
		}
		if err := e.store.AddThreadFollower(e.ctx, root.ID, a); err != nil {
			t.Fatalf("follower: %v", err)
		}
		t3cInsertMessage(t, e, office, 2, root.ID, leader, shared.AuthorLeader, "thread reply", nil)

		if _, toolErr := e.callTool(a, "room_say", map[string]any{
			"roomId": office, "messages": []map[string]any{{"kind": "text", "content": []any{"blocked"}}},
		}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("room_say with unread thread = %v, want NOT_CAUGHT_UP", toolErr)
		}
		if got := roomReadSeqs(t, e, a, map[string]any{"roomId": office, "threadRootId": root.ID}); len(got) != 2 || got[0] != 1 || got[1] != 2 {
			t.Fatalf("thread room_read = %v, want [1 2]", got)
		}
		if cur := t3cCursor(t, e, a, rooms.RoomScope(office)); cur != 0 {
			t.Fatalf("room cursor after thread read = %d, want 0", cur)
		}
		if _, toolErr := e.callTool(a, "room_say", map[string]any{
			"roomId": office, "messages": []map[string]any{{"kind": "text", "content": []any{"allowed"}}},
		}); toolErr != nil {
			t.Fatalf("room_say after thread read = %v, want success", toolErr)
		}
	})
}
