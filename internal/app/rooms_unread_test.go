package app

import "testing"

// The boss unread projection on room summaries must reuse the boss read cursor:
// messages from other members count, reading the room clears it, and reading one
// room never touches another room's count.
func TestBossRoomUnreadProjection(t *testing.T) {
	e := newM7Env(t)
	_, leaderRoom := e.createLeader("Leader A")
	secID, bossRoom := e.seedSecretary()

	say := func(roomID, text string) {
		t.Helper()
		if _, serr := e.callTool(secID, "room_say", map[string]any{
			"roomId":   roomID,
			"messages": []map[string]any{{"text": text}},
		}); serr != nil {
			t.Fatalf("secretary say in %s: %v", roomID, serr)
		}
	}
	say(leaderRoom, "one")
	say(leaderRoom, "two")
	say(bossRoom, "boss room ping")

	unread := func() map[string]int {
		t.Helper()
		list, err := e.app.BossRooms(e.ctx, "")
		if err != nil {
			t.Fatalf("boss rooms: %v", err)
		}
		out := map[string]int{}
		for _, summary := range list {
			out[summary.Room.ID] = summary.UnreadCount
		}
		return out
	}

	if got := unread()[leaderRoom]; got != 2 {
		t.Fatalf("leader room unread = %d, want 2", got)
	}
	if got := unread()[bossRoom]; got != 1 {
		t.Fatalf("boss room unread = %d, want 1", got)
	}

	detail, err := e.app.GetRoom(e.ctx, leaderRoom)
	if err != nil {
		t.Fatalf("get room: %v", err)
	}
	if detail.UnreadCount != 2 {
		t.Fatalf("room detail unread = %d, want 2", detail.UnreadCount)
	}

	// Boss reading the room advances the cursor and clears that entry only.
	if _, err := e.app.ListMessagesPage(e.ctx, leaderRoom, "", 0, 100); err != nil {
		t.Fatalf("read messages: %v", err)
	}
	if got := unread()[leaderRoom]; got != 0 {
		t.Fatalf("leader room unread after read = %d, want 0", got)
	}
	if got := unread()[bossRoom]; got != 1 {
		t.Fatalf("boss room unread after reading another room = %d, want 1", got)
	}

	detail, err = e.app.GetRoom(e.ctx, bossRoom)
	if err != nil {
		t.Fatalf("get boss room: %v", err)
	}
	if detail.UnreadCount != 1 {
		t.Fatalf("boss room detail unread = %d, want 1", detail.UnreadCount)
	}
}
