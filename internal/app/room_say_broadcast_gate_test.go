package app

import (
	"testing"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// TestBroadcastRoomSayAnnounceSkipsPerRoomUnreadGate: #88 T2 — an announce
// broadcast reuses #87 T1's gate classification, so each room's unrelated
// unread messages do not reject it; a conversation broadcast is still gated
// per room.
func TestBroadcastRoomSayAnnounceSkipsPerRoomUnreadGate(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()
	t3cInsertMessage(t, e, roomA, 1, "", leaderA, shared.AuthorLeader, "unread A", nil)
	t3cInsertMessage(t, e, roomB, 1, "", leaderB, shared.AuthorLeader, "unread B", nil)
	args := func(announce bool) map[string]any {
		body := map[string]any{
			"roomIds":  []string{roomA, roomB},
			"messages": []map[string]any{{"content": []any{"调度公告"}}},
		}
		if announce {
			body["announce"] = true
		}
		return body
	}

	out, toolErr := broadcastCall(t, e, secID, args(true))
	if toolErr != nil {
		t.Fatalf("announce broadcast = %v", toolErr)
	}
	if out["ok"] != true {
		t.Fatalf("announce broadcast ok = %v, want true despite room unread", out["ok"])
	}
	announceResults := broadcastResults(t, out)
	for i, roomID := range []string{roomA, roomB} {
		r := announceResults[i]
		if r["roomId"] != roomID || r["ok"] != true {
			t.Fatalf("announce result[%d] = %v, want ok for %s", i, r, roomID)
		}
		if ids := roomSayResultIDs(t, r); len(ids) != 1 {
			t.Fatalf("announce result[%d] messageIds = %v, want 1 id", i, ids)
		}
		msgs, err := e.store.RoomMessagesAfter(e.ctx, roomID, 0, 100)
		if err != nil || len(msgs) != 2 || msgs[1].Content.PlainText() != "调度公告" {
			t.Fatalf("room %s messages = %d err=%v, want unread + announce (2)", roomID, len(msgs), err)
		}
	}

	// A fresh unread message arrives after the announce send: the conversation
	// broadcast to the same rooms must still be rejected per room.
	t3cInsertMessage(t, e, roomA, 3, "", leaderA, shared.AuthorLeader, "newer unread A", nil)
	t3cInsertMessage(t, e, roomB, 3, "", leaderB, shared.AuthorLeader, "newer unread B", nil)
	out, toolErr = broadcastCall(t, e, secID, args(false))
	if toolErr != nil {
		t.Fatalf("conversation broadcast = %v", toolErr)
	}
	if out["ok"] != false {
		t.Fatalf("conversation broadcast ok = %v, want false with unread rooms", out["ok"])
	}
	for i, r := range broadcastResults(t, out) {
		if r["ok"] != false || resultErrorCode(t, r) != shared.CodeNotCaughtUp {
			t.Fatalf("conversation result[%d] = %v, want NOT_CAUGHT_UP", i, r)
		}
	}
}

// TestBroadcastRoomSayAnnounceToLeadersSkipsUnread: toLeaders + announce also
// skips every leader room's unrelated unread, while a plain toLeaders
// conversation broadcast stays gated.
func TestBroadcastRoomSayAnnounceToLeadersSkipsUnread(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()
	t3cInsertMessage(t, e, roomA, 1, "", leaderA, shared.AuthorLeader, "unread A", nil)
	t3cInsertMessage(t, e, roomB, 1, "", leaderB, shared.AuthorLeader, "unread B", nil)

	announceArgs := map[string]any{
		"toLeaders": true, "announce": true,
		"messages": []map[string]any{{"content": []any{"调度公告"}}},
	}
	out, toolErr := broadcastCall(t, e, secID, announceArgs)
	if toolErr != nil {
		t.Fatalf("toLeaders announce broadcast = %v", toolErr)
	}
	if out["ok"] != true {
		t.Fatalf("toLeaders announce ok = %v, want true", out["ok"])
	}
	if res := broadcastResults(t, out); len(res) != 2 {
		t.Fatalf("toLeaders announce results = %d, want 2", len(res))
	}
	for _, r := range broadcastResults(t, out) {
		if r["ok"] != true {
			t.Fatalf("toLeaders announce result = %v, want ok", r)
		}
	}

	conversationArgs := map[string]any{
		"toLeaders": true,
		"messages":  []map[string]any{{"content": []any{"对话广播"}}},
	}
	out, toolErr = broadcastCall(t, e, secID, conversationArgs)
	if toolErr != nil {
		t.Fatalf("toLeaders conversation broadcast = %v", toolErr)
	}
	if out["ok"] != false {
		t.Fatalf("toLeaders conversation ok = %v, want false (unread remains)", out["ok"])
	}
	for _, r := range broadcastResults(t, out) {
		if r["ok"] != false || resultErrorCode(t, r) != shared.CodeNotCaughtUp {
			t.Fatalf("toLeaders conversation result = %v, want NOT_CAUGHT_UP", r)
		}
	}
}

// TestBroadcastRoomSayNoticeKindSkipsUnreadGate: a notice card is announce
// class by kind, so a leader's notice broadcast is not blocked by unread.
func TestBroadcastRoomSayNoticeKindSkipsUnreadGate(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "boss unread", nil)

	out, toolErr := broadcastCall(t, e, leader, map[string]any{
		"roomIds":  []string{room},
		"messages": []map[string]any{{"kind": shared.MessageNotice, "content": []any{"排期公告"}}},
	})
	if toolErr != nil {
		t.Fatalf("notice broadcast = %v", toolErr)
	}
	if out["ok"] != true {
		t.Fatalf("notice broadcast ok = %v, want true despite unread", out["ok"])
	}
	msgs, err := e.store.RoomMessagesAfter(e.ctx, room, 0, 100)
	if err != nil || len(msgs) != 2 || msgs[1].Kind != shared.MessageNotice {
		t.Fatalf("notice broadcast messages = %d err=%v, want unread + notice (2)", len(msgs), err)
	}

	// A plain text broadcast by the same leader is still gated by fresh unread.
	t3cInsertMessage(t, e, room, 3, "", shared.BossMemberID, shared.AuthorBoss, "newer boss unread", nil)
	out, toolErr = broadcastCall(t, e, leader, map[string]any{
		"roomIds":  []string{room},
		"messages": []map[string]any{{"content": []any{"文本广播"}}},
	})
	if toolErr != nil {
		t.Fatalf("text broadcast = %v", toolErr)
	}
	if res := broadcastResults(t, out); res[0]["ok"] != false || resultErrorCode(t, res[0]) != shared.CodeNotCaughtUp {
		t.Fatalf("text broadcast result = %v, want NOT_CAUGHT_UP", res)
	}
}

// TestBroadcastRoomSayMixedAnnounceKeepsThreadGate: an announce batch that
// also replies into a thread keeps the thread's unread gate (thread replies
// stay conversation-class under the shared #87 T1 helper).
func TestBroadcastRoomSayMixedAnnounceKeepsThreadGate(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	secID, _ := e.seedCoS()
	root := t3cInsertMessage(t, e, room, 1, "", leader, shared.AuthorLeader, "thread root", nil)
	roomReadSeqs(t, e, secID, map[string]any{"roomId": room, "threadRootId": root.ID})
	t3cInsertMessage(t, e, room, 2, root.ID, leader, shared.AuthorLeader, "thread reply unread", nil)

	out, toolErr := broadcastCall(t, e, secID, map[string]any{
		"roomIds":  []string{room},
		"announce": true,
		"messages": []map[string]any{
			{"content": []any{"公告部分"}},
			{"content": []any{"thread 回复"}, "reply_to": root.ID},
		},
	})
	if toolErr != nil {
		t.Fatalf("mixed announce broadcast = %v", toolErr)
	}
	res := broadcastResults(t, out)
	if len(res) != 1 || res[0]["ok"] != false || resultErrorCode(t, res[0]) != shared.CodeNotCaughtUp {
		t.Fatalf("mixed announce broadcast result = %v, want NOT_CAUGHT_UP for the thread reply", res)
	}
}

// TestSayBatchGateClassDecisionStaysConversation: decision messages land in
// the request's thread (auto-root), so they are conversation-class even when
// the batch carries the announce marker.
func TestSayBatchGateClassDecisionStaysConversation(t *testing.T) {
	batch := rooms.SayBatch{
		Announce: true,
		Messages: []rooms.SayInput{{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg_req", Approve: true})},
		}},
	}
	if got := sayBatchGateClass(batch); got != sayGateConversation {
		t.Fatalf("sayBatchGateClass(announce+decision) = %v, want conversation", got)
	}
	announceOnly := rooms.SayBatch{
		Announce: true,
		Messages: []rooms.SayInput{{Kind: shared.MessageText, Content: shared.TextContent("公告")}},
	}
	if got := sayBatchGateClass(announceOnly); got != sayGateAnnounce {
		t.Fatalf("sayBatchGateClass(announce) = %v, want announce", got)
	}
}

// TestBroadcastRoomSayAnnounceIdempotentReplay: the same clientRequestId
// replays an announce broadcast's per-room message ids without sending again,
// and a new room added to the same key only sends that room.
func TestBroadcastRoomSayAnnounceIdempotentReplay(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	_, roomB := e.createLeader("Leader B")
	_, roomC := e.createLeader("Leader C")
	secID, _ := e.seedCoS()
	t3cInsertMessage(t, e, roomA, 1, "", leaderA, shared.AuthorLeader, "unread A", nil)

	args := map[string]any{
		"roomIds": []string{roomA, roomB}, "announce": true, "clientRequestId": "bc-announce-1",
		"messages": []map[string]any{{"content": []any{"同文公告"}}},
	}
	out1, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("announce broadcast = %v", toolErr)
	}
	first := broadcastResults(t, out1)
	if len(first) != 2 || first[0]["ok"] != true || first[1]["ok"] != true {
		t.Fatalf("announce broadcast results = %v, want both ok", first)
	}
	out2, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("announce broadcast replay = %v", toolErr)
	}
	second := broadcastResults(t, out2)
	for i := range first {
		a := roomSayResultIDs(t, first[i])
		b := roomSayResultIDs(t, second[i])
		if len(a) != 1 || len(b) != 1 || a[0] != b[0] {
			t.Fatalf("announce replay ids[%d] = %v, want %v (no duplicate send)", i, b, a)
		}
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomA, 0, 100); len(msgs) != 2 {
		t.Fatalf("roomA messages after replay = %d, want 2 (unread + announce)", len(msgs))
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomB, 0, 100); len(msgs) != 1 {
		t.Fatalf("roomB messages after replay = %d, want 1 (announce once)", len(msgs))
	}

	// Extending the same key to a new room only sends the new room; the
	// already-sent rooms replay their original ids.
	args["roomIds"] = []string{roomA, roomB, roomC}
	out3, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("announce broadcast extended = %v", toolErr)
	}
	third := broadcastResults(t, out3)
	if len(third) != 3 {
		t.Fatalf("extended announce results = %d, want 3", len(third))
	}
	if ids := roomSayResultIDs(t, third[2]); len(ids) != 1 {
		t.Fatalf("new room result ids = %v, want 1", ids)
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomC, 0, 100); len(msgs) != 1 {
		t.Fatalf("roomC messages = %d, want 1 (only the new room sent)", len(msgs))
	}
	for i := 0; i < 2; i++ {
		a := roomSayResultIDs(t, first[i])
		b := roomSayResultIDs(t, third[i])
		if a[0] != b[0] {
			t.Fatalf("extended announce replay ids[%d] = %v, want %v", i, b, a)
		}
	}
}
