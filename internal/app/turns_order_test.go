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

// A tool call from the NEXT turn can reach the Hub while the previous turn's
// turn.finished event is still being processed (MCP HTTP vs the runtime event
// channel). The finishing turn must not fold that early mark into its own
// outcome, and the next turn.started must not wipe it — otherwise the next
// turn is misclassified as deliveredNoReply and gets a bogus no-reply reminder
// (issue #80 / p1-f7-three-niuma).
func TestNextTurnToolMarkSurvivesPreviousTurnFinished(t *testing.T) {
	a := &App{turns: map[string]*turnState{}}

	a.turnStarted("a1")           // T1
	a.markTurnVisible("a1", "r1") // T1 room_say
	a.markTurnNoReply("a1")       // early no_reply from T2 before T1 finished
	out1 := a.consumeTurnFinished("a1")
	if out1.last.Status != turnStatusReplied || out1.sendReminder {
		t.Fatalf("T1 outcome = %+v, want replied without reminder", out1)
	}

	a.turnStarted("a1") // T2: must keep the early no_reply mark
	out2 := a.consumeTurnFinished("a1")
	if out2.last.Status != turnStatusNoReply || out2.sendReminder {
		t.Fatalf("T2 outcome = %+v, want no_reply without reminder (early mark preserved)", out2)
	}

	// A clean turn afterwards still classifies as deliveredNoReply + reminder.
	a.turnStarted("a1")
	out3 := a.consumeTurnFinished("a1")
	if out3.last.Status != turnStatusDeliveredNoReply || !out3.sendReminder {
		t.Fatalf("T3 outcome = %+v, want deliveredNoReply with reminder", out3)
	}
}
