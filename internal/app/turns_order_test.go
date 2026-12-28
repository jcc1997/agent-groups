package app

import "testing"

// A tool call and its turn's turn.started travel different paths (MCP HTTP vs
// node runtime event wire), so a fast room_say/no_reply can reach the Hub
// before turn.started. The late turn.started must not clear the reply mark;
// otherwise turn.finished classifies a replied/no_reply turn as
// deliveredNoReply and enqueues a bogus reminder.
func TestTurnStartedAfterToolMarkPreservesReplyContract(t *testing.T) {
	a := &App{turns: map[string]*turnState{}}

	a.turnStarted("a1")
	a.markTurnNoReply("a1")
	a.turnStarted("a1") // late/duplicate turn.started for the same turn
	st := a.turns["a1"]
	if !st.noReply || st.visible {
		t.Fatalf("late turn.started cleared no_reply mark: %+v", st)
	}

	// Tool call arrives before the turn's first turn.started.
	a.markTurnVisible("a2", "room-1")
	a.turnStarted("a2")
	st2 := a.turns["a2"]
	if !st2.visible || st2.noReply || st2.roomID != "room-1" {
		t.Fatalf("turn.started after room_say cleared visible mark: %+v", st2)
	}
}
