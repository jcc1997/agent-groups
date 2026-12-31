package app

import (
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// TestRoomSayGateRetryOnceSameClientRequestId: after NOT_CAUGHT_UP the first
// retry with the same clientRequestId is let through once, even when newer
// unread messages arrived in between (no NOT_CAUGHT_UP loop). The token is
// one-shot: the gate is back for any later send.
func TestRoomSayGateRetryOnceSameClientRequestId(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	ctx := e.ctx

	t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "first overlap", nil)
	args := map[string]any{
		"roomId": room, "clientRequestId": "t2-retry-once",
		"messages": []map[string]any{{"kind": "text", "content": []any{"reply after overlap"}}},
	}
	out, toolErr := e.callTool(leader, "room_say", args)
	if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("overlapped room_say = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
	}
	if !strings.Contains(toolErr.Hint, `clientRequestId "t2-retry-once"`) {
		t.Fatalf("NOT_CAUGHT_UP hint must name the clientRequestId to reuse: %q", toolErr.Hint)
	}

	// A newer unread message arrives before the retry: the old flow would
	// reject again. The same clientRequestId's first retry goes through.
	t3cInsertMessage(t, e, room, 2, "", shared.BossMemberID, shared.AuthorBoss, "newer overlap", nil)
	out, toolErr = e.callTool(leader, "room_say", args)
	if toolErr != nil {
		t.Fatalf("first retry with same clientRequestId = %v, want success despite newer unread", toolErr)
	}
	sent := officeSentMessages(t, out)
	if len(sent) != 1 || messageSeq(t, sent[0]) != 3 {
		t.Fatalf("retry messages = %v, want one message at seq 3", sent)
	}

	// Replay of the stored batch returns the same message without sending again.
	replay, toolErr := e.callTool(leader, "room_say", args)
	if toolErr != nil {
		t.Fatalf("replay after retry = %v, want success", toolErr)
	}
	replayed := officeSentMessages(t, replay)
	if len(replayed) != 1 || messageID(t, replayed[0]) != messageID(t, sent[0]) {
		t.Fatalf("replay messages = %v, want %v", replayed, sent)
	}
	if latest, _ := e.store.LatestSeq(ctx, room, ""); latest != 3 {
		t.Fatalf("latestSeq after replay = %d, want 3 (no duplicate insert)", latest)
	}

	// The retry token was one-shot: a later conversational send is gated again.
	t3cInsertMessage(t, e, room, 4, "", shared.BossMemberID, shared.AuthorBoss, "later overlap", nil)
	out, toolErr = e.callTool(leader, "room_say", map[string]any{
		"roomId": room, "clientRequestId": "t2-after-retry",
		"messages": []map[string]any{{"kind": "text", "content": []any{"another reply"}}},
	})
	if out != nil || toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("send after consumed retry = (%v, %v), want NOT_CAUGHT_UP", out, toolErr)
	}
}

// TestRoomSayGateRetryNeedsClientRequestId: without a clientRequestId there is
// no retry token, so a newer unread message still blocks the resend (gate
// semantics unchanged).
func TestRoomSayGateRetryNeedsClientRequestId(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")

	t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "first overlap", nil)
	args := map[string]any{
		"roomId":   room,
		"messages": []map[string]any{{"kind": "text", "content": []any{"reply"}}},
	}
	if _, toolErr := e.callTool(leader, "room_say", args); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("first overlapped send = %v, want NOT_CAUGHT_UP", toolErr)
	}
	t3cInsertMessage(t, e, room, 2, "", shared.BossMemberID, shared.AuthorBoss, "newer overlap", nil)
	if _, toolErr := e.callTool(leader, "room_say", args); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("retry without clientRequestId = %v, want NOT_CAUGHT_UP", toolErr)
	}
}

func TestSayGateRetryTokenOneShotAndExpiry(t *testing.T) {
	e := newM7Env(t)
	now := time.Now()

	e.app.rememberSayGateRetry("agent-1", "room-1", "key-1", now)
	if !e.app.consumeSayGateRetry("agent-1", "room-1", "key-1", now.Add(time.Second)) {
		t.Fatalf("first consume = false, want true")
	}
	if e.app.consumeSayGateRetry("agent-1", "room-1", "key-1", now.Add(time.Second)) {
		t.Fatalf("second consume = true, want one-shot token already used")
	}

	e.app.rememberSayGateRetry("agent-1", "room-1", "key-2", now)
	if e.app.consumeSayGateRetry("agent-1", "room-2", "key-2", now) {
		t.Fatalf("consume in another room = true, want false")
	}
	if e.app.consumeSayGateRetry("agent-1", "room-1", "other", now) {
		t.Fatalf("consume with another key = true, want false")
	}
	if !e.app.consumeSayGateRetry("agent-1", "room-1", "key-2", now) {
		t.Fatalf("consume key-2 = false, want true")
	}

	e.app.rememberSayGateRetry("agent-1", "room-1", "key-3", now)
	if e.app.consumeSayGateRetry("agent-1", "room-1", "key-3", now.Add(sayGateRetryTTL+time.Second)) {
		t.Fatalf("consume expired token = true, want false")
	}

	e.app.rememberSayGateRetry("agent-1", "room-1", "", now)
	if e.app.consumeSayGateRetry("agent-1", "room-1", "", now) {
		t.Fatalf("consume empty clientRequestId = true, want false")
	}
}

func TestRoomSayNotCaughtUpHintOneStep(t *testing.T) {
	withKey := sayNotCaughtUpHint("room-x", "key-abc")
	for _, want := range []string{
		`roomId "room-x"`,
		`clientRequestId "key-abc"`,
		"reply_to",
		"already marked read",
		"Reply in one step",
		"room_say",
		"room_read",
	} {
		if !strings.Contains(withKey, want) {
			t.Fatalf("hint missing %q: %q", want, withKey)
		}
	}
	if strings.Index(withKey, "room_say") > strings.Index(withKey, "room_read") {
		t.Fatalf("hint must lead with room_say before room_read: %q", withKey)
	}
	for _, bad := range []string{"wait", "restart", "CoS", "cursor", "dead-letter", "envelope", "delivery", "room_enter"} {
		if strings.Contains(withKey, bad) {
			t.Fatalf("hint must not contain %q: %q", bad, withKey)
		}
	}

	noKey := sayNotCaughtUpHint("room-x", "")
	if !strings.Contains(noKey, "Reply in one step") || !strings.Contains(noKey, `roomId "room-x"`) {
		t.Fatalf("hint without clientRequestId is not actionable: %q", noKey)
	}
	if strings.Contains(noKey, "clientRequestId") {
		t.Fatalf("hint without clientRequestId must not mention clientRequestId: %q", noKey)
	}
	if !strings.Contains(noKey, "room_say") || !strings.Contains(noKey, "room_read") {
		t.Fatalf("hint without clientRequestId missing follow-up tools: %q", noKey)
	}
}
