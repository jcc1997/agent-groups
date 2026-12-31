package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// TestSayGateClassify pins the single room_say gate classification (#87 T1,
// shared with #88 T2): conversation and thread replies are gated; notice cards
// and announce/broadcast messages are not.
func TestSayGateClassify(t *testing.T) {
	cases := []struct {
		name        string
		kind        string
		announce    bool
		threadReply bool
		want        sayGateClass
	}{
		{"plain chat is conversation", shared.MessageText, false, false, sayGateConversation},
		{"empty kind defaults to conversation", "", false, false, sayGateConversation},
		{"thread reply is conversation", shared.MessageText, false, true, sayGateConversation},
		{"notice card is announce", shared.MessageNotice, false, false, sayGateAnnounce},
		{"announce marker is announce", shared.MessageText, true, false, sayGateAnnounce},
		{"announce notice is announce", shared.MessageNotice, true, false, sayGateAnnounce},
		{"thread reply in announce batch stays conversation", shared.MessageText, true, true, sayGateConversation},
		{"notice thread reply stays conversation", shared.MessageNotice, false, true, sayGateConversation},
	}
	for _, tc := range cases {
		if got := sayGateClassOf(tc.kind, tc.announce, tc.threadReply); got != tc.want {
			t.Fatalf("%s: sayGateClassOf(%q, %v, %v) = %v, want %v",
				tc.name, tc.kind, tc.announce, tc.threadReply, got, tc.want)
		}
	}
	if sayGateNeedsCatchUp(sayGateAnnounce) {
		t.Fatalf("sayGateNeedsCatchUp(announce) = true, want false")
	}
	if !sayGateNeedsCatchUp(sayGateConversation) {
		t.Fatalf("sayGateNeedsCatchUp(conversation) = false, want true")
	}

	batchCases := []struct {
		name  string
		batch rooms.SayBatch
		want  sayGateClass
	}{
		{
			name:  "all announce-flagged messages is announce",
			batch: rooms.SayBatch{Announce: true, Messages: []rooms.SayInput{{Kind: shared.MessageText}, {Kind: shared.MessageText}}},
			want:  sayGateAnnounce,
		},
		{
			name:  "notice-only batch is announce",
			batch: rooms.SayBatch{Messages: []rooms.SayInput{{Kind: shared.MessageNotice}}},
			want:  sayGateAnnounce,
		},
		{
			name:  "notice plus plain chat keeps the gate",
			batch: rooms.SayBatch{Messages: []rooms.SayInput{{Kind: shared.MessageNotice}, {Kind: shared.MessageText}}},
			want:  sayGateConversation,
		},
		{
			name: "announce batch with a thread reply keeps the gate",
			batch: rooms.SayBatch{Announce: true, Messages: []rooms.SayInput{
				{Kind: shared.MessageText},
				{Kind: shared.MessageText, ReplyTo: "msg_root"},
			}},
			want: sayGateConversation,
		},
		{
			name:  "empty batch stays conversation",
			batch: rooms.SayBatch{},
			want:  sayGateConversation,
		},
	}
	for _, tc := range batchCases {
		if got := sayBatchGateClass(tc.batch); got != tc.want {
			t.Fatalf("%s: sayBatchGateClass = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestRoomSayGateNoticeSkipsUnreadGate: a notice card does not expect a reply,
// so unread main messages in the leader room must not reject it with
// NOT_CAUGHT_UP.
func TestRoomSayGateNoticeSkipsUnreadGate(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	ctx := e.ctx

	t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "unread main", nil)
	if got := e.app.unreadCountForAgent(ctx, e.store, leader, room); got != 1 {
		t.Fatalf("initial leader unread = %d, want 1", got)
	}

	out, toolErr := e.callTool(leader, "room_say", map[string]any{
		"roomId":   room,
		"messages": []map[string]any{{"kind": shared.MessageNotice, "content": []any{"排期公告"}}},
	})
	if toolErr != nil {
		t.Fatalf("notice room_say with unread = %v, want accepted without NOT_CAUGHT_UP", toolErr)
	}
	sent := officeSentMessages(t, out)
	if len(sent) != 1 || sent[0]["kind"] != shared.MessageNotice {
		t.Fatalf("notice room_say messages = %v, want one notice message", sent)
	}
	if seq := messageSeq(t, sent[0]); seq != 2 {
		t.Fatalf("notice seq = %d, want 2 (unread seq 1 preserved, notice appended)", seq)
	}
}

// TestRoomSayGateAnnounceSkipsUnreadGate: announce:true marks a broadcast-style
// send (e.g. CoS notifying a leader room) and skips the unread gate.
func TestRoomSayGateAnnounceSkipsUnreadGate(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	secID, _ := e.seedCoS()
	ctx := e.ctx

	t3cInsertMessage(t, e, room, 1, "", leader, shared.AuthorLeader, "leader unread", nil)
	if got := e.app.unreadCountForAgent(ctx, e.store, secID, room); got != 1 {
		t.Fatalf("initial CoS unread in leader room = %d, want 1", got)
	}

	out, toolErr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   room,
		"announce": true,
		"messages": []map[string]any{{"content": []any{"恢复排期通知"}}},
	})
	if toolErr != nil {
		t.Fatalf("announce room_say with unread = %v, want accepted without NOT_CAUGHT_UP", toolErr)
	}
	sent := officeSentMessages(t, out)
	if len(sent) != 1 || messageSeq(t, sent[0]) != 2 {
		t.Fatalf("announce room_say messages = %v, want one message at seq 2", sent)
	}
}

// TestRoomSayGateKeepsThreadReplyGate: thread replies keep the unread gate even
// when the batch carries the announce marker.
func TestRoomSayGateKeepsThreadReplyGate(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")

	root := t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "root", nil)
	t3cAssertSeqs(t, "leader reads thread root",
		roomReadSeqs(t, e, leader, map[string]any{"roomId": room, "threadRootId": root.ID}), []int64{1})

	for i, announce := range []bool{false, true} {
		t3cInsertMessage(t, e, room, int64(2+i), root.ID, shared.BossMemberID, shared.AuthorBoss, "new reply", nil)
		args := map[string]any{
			"roomId":   room,
			"reply_to": root.ID,
			"messages": []map[string]any{{"content": []any{"收到"}}},
		}
		if announce {
			args["announce"] = true
		}
		out, toolErr := e.callTool(leader, "room_say", args)
		if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
			t.Fatalf("thread reply (announce=%v) = (%v, %v), want NOT_CAUGHT_UP", announce, out, toolErr)
		}
	}
}

// TestRoomSayGateMixedBatchKeepsGate: one notice in a batch must not switch off
// the gate for the chat message next to it; the rejection still marks the
// blocker read so the same batch succeeds next.
func TestRoomSayGateMixedBatchKeepsGate(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")

	t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "unread main", nil)
	args := map[string]any{
		"roomId": room,
		"messages": []map[string]any{
			{"kind": shared.MessageNotice, "content": []any{"公告部分"}},
			{"kind": shared.MessageText, "content": []any{"顺带问一下"}},
		},
	}
	out, toolErr := e.callTool(leader, "room_say", args)
	if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("mixed notice+chat batch = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
	}
	if got := t4DetailSeqs(t, t4DetailMessages(t, toolErr)); len(got) != 1 || got[0] != 1 {
		t.Fatalf("mixed batch blocking seqs = %v, want [1]", got)
	}

	out, toolErr = e.callTool(leader, "room_say", args)
	if toolErr != nil {
		t.Fatalf("mixed batch retry after blocker marked read = %v, want success", toolErr)
	}
	if sent := officeSentMessages(t, out); len(sent) != 2 {
		t.Fatalf("mixed batch sent messages = %d, want 2", len(sent))
	}
}

func TestRoomSayGateAnnounceBoolArg(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	_, toolErr := e.callTool(leader, "room_say", map[string]any{
		"roomId":   room,
		"announce": "yes",
		"messages": []map[string]any{{"content": []any{"公告"}}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "announce must be a boolean") {
		t.Fatalf("announce string arg = %v, want BAD_ARG naming announce", toolErr)
	}
}
