package app

import (
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// TestM7RealtimeOnlyAtSiteBacklogOnReturn: a member sited elsewhere receives
// nothing in real time (the message is backlog); entering the room queues the
// seq > cursor backlog which is then delivered.
func TestM7RealtimeOnlyAtSiteBacklogOnReturn(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader A")
	leaderB, leaderBRoom := e.createLeader("Leader B")

	// Both leaders enter a shared room; B then explicitly returns to its leader room.
	sharedRoom := e.createSharedRoomKind(t, shared.RoomOffice, "Sync", leaderA, leaderB)
	for _, lid := range []string{leaderA, leaderB} {
		if _, err := e.app.RoomEnter(e.ctx, lid, sharedRoom); err != nil {
			t.Fatalf("leader %s room_enter shared room: %v", lid, err)
		}
	}
	if _, err := e.app.RoomEnter(e.ctx, leaderB, leaderBRoom); err != nil {
		t.Fatalf("leader B room_enter leader room: %v", err)
	}
	// No shared-room messages exist yet, so no backlog was queued on enter.
	baseA := len(e.rt.sendsFor(leaderA))
	baseB := len(e.rt.sendsFor(leaderB))

	// Boss posts in the shared room: A (sited there) gets it live; B (sited in
	// its leader room) is not recalled by the message and stays backlog.
	msg := e.bossSend(sharedRoom, "room-only message")
	waitSendsA := e.waitSends(leaderA, baseA+1)
	if len(waitSendsA) < baseA+1 || !strings.Contains(waitSendsA[len(waitSendsA)-1].text, "room-only message") {
		t.Fatalf("leader A did not receive live room message: %+v", waitSendsA)
	}
	time.Sleep(90 * time.Millisecond) // > delivery window
	if got := len(e.rt.sendsFor(leaderB)); got != baseB {
		t.Fatalf("leader B received %d live sends while sited elsewhere, want %d", got, baseB)
	}
	cursor, _ := e.store.CursorGet(e.ctx, leaderB, rooms.RoomScope(sharedRoom))
	if cursor >= msg.Seq {
		t.Fatalf("leader B cursor in shared room advanced to %d while not sited there", cursor)
	}

	// Explicit room_enter re-queues the backlog (seq > cursor) and delivers it.
	before := e.app.Bus().LastID()
	if _, err := e.app.RoomEnter(e.ctx, leaderB, sharedRoom); err != nil {
		t.Fatalf("leader B re-enter shared room: %v", err)
	}
	sends := e.waitSends(leaderB, baseB+1)
	if len(sends) < baseB+1 || !strings.Contains(sends[len(sends)-1].text, "room-only message") {
		t.Fatalf("leader B backlog not delivered:\n%+v", sends)
	}
	e.waitCaughtUp(leaderB, sharedRoom)
	// site.changed emitted for the room_enter.
	if evs := e.eventTypesSince(before); len(evs["site.changed"]) == 0 {
		t.Fatalf("room_enter did not publish site.changed")
	}
}

// TestM7OldPendingBatchDroppedOnSiteChange: a message queued for the old site
// must never be delivered after the site changes, and must not advance the old
// room cursor. The new site's backlog re-delivers it when the agent returns.
func TestM7OldPendingBatchDroppedOnSiteChange(t *testing.T) {
	e := newM7EnvWindow(t, 220*time.Millisecond)
	leaderID, leaderRoom := e.createLeader("Leader A")
	_, officeRoom := e.createNiuma(leaderID, "Niuma A")

	// Leader is sited in its leader room; boss message queues a live delivery
	// (window 220ms, so the batch is still pending).
	msg := e.bossSend(leaderRoom, "queued before move")
	if msgs := e.rt.sendsFor(leaderID); len(msgs) != 0 {
		t.Fatalf("precondition: delivery should still be pending, got %+v", msgs)
	}
	// Site changes to the office before the window flushes: pending old-site
	// batch is dropped.
	if _, err := e.app.RoomEnter(e.ctx, leaderID, officeRoom); err != nil {
		t.Fatalf("room_enter office: %v", err)
	}
	time.Sleep(320 * time.Millisecond)
	if got := e.rt.sendsFor(leaderID); len(got) != 0 {
		t.Fatalf("old-site pending message leaked after site change:\n%+v", got)
	}
	cursor, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(leaderRoom))
	if cursor != 0 {
		t.Fatalf("old-room cursor advanced to %d by dropped batch", cursor)
	}

	// Returning to the leader room re-queues seq > cursor and delivers it.
	if _, err := e.app.RoomEnter(e.ctx, leaderID, leaderRoom); err != nil {
		t.Fatalf("room_enter leader room: %v", err)
	}
	sends := e.waitSends(leaderID, 1)
	if len(sends) == 0 || !strings.Contains(sends[0].text, "queued before move") {
		t.Fatalf("backlog after return not delivered:\n%+v", sends)
	}
	e.waitCaughtUp(leaderID, leaderRoom)
	if cursor2, _ := e.store.CursorGet(e.ctx, leaderID, rooms.RoomScope(leaderRoom)); cursor2 < msg.Seq {
		t.Fatalf("cursor after backlog = %d, want >= %d", cursor2, msg.Seq)
	}
}

// TestM7FlushSiteGateRechecksBeforeSend: a stale batch handed to deliverChunk
// while the agent is sited elsewhere is dropped at flush time (no Send, no
// cursor advance, no delivery record).
func TestM7FlushSiteGateRechecksBeforeSend(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader A")
	leaderB, leaderBRoom := e.createLeader("Leader B")
	sharedRoom := e.createSharedRoomKind(t, shared.RoomOffice, "Gate", leaderA, leaderB)
	for _, lid := range []string{leaderA, leaderB} {
		if _, err := e.app.RoomEnter(e.ctx, lid, sharedRoom); err != nil {
			t.Fatalf("leader %s room_enter shared room: %v", lid, err)
		}
	}
	// B leaves the shared room before the message is sent.
	if _, err := e.app.RoomEnter(e.ctx, leaderB, leaderBRoom); err != nil {
		t.Fatalf("leader B leave: %v", err)
	}
	msg := e.bossSend(sharedRoom, "stale batch message")
	e.waitSends(leaderA, 2)
	baseB := len(e.rt.sendsFor(leaderB))

	// Force a stale batch (queued as if site were still the shared room) through
	// the flush gate: it must be dropped without Send/cursor advance.
	e.app.deliverChunk(e.ctx, &deliveryBatch{agentID: leaderB, roomID: sharedRoom, messages: []shared.Message{msg}})
	if got := len(e.rt.sendsFor(leaderB)); got != baseB {
		t.Fatalf("stale batch was sent despite site mismatch: %+v", e.rt.sendsFor(leaderB))
	}
	if cursor, _ := e.store.CursorGet(e.ctx, leaderB, rooms.RoomScope(sharedRoom)); cursor >= msg.Seq {
		t.Fatalf("stale flush advanced cursor to %d", cursor)
	}
	// No applied delivery row for B pointing at the shared room.
	rows, _ := e.store.ListDeliveriesByStatus(e.ctx, "applied", 100)
	for _, row := range rows {
		if row.AgentID == leaderB && row.RoomID == sharedRoom {
			t.Fatalf("stale batch recorded as applied delivery: %+v", row)
		}
	}
}

// TestM7CoSDeliveryFixedToCoSChat: CoS is fixed in CoS Chat (boss room) and
// is directly delivered only Boss messages there; Boss messages in Leader
// rooms go to those Leaders, never to the CoS, and never move either site.
func TestM7CoSDeliveryFixedToCoSChat(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, bossRoom := e.seedCoS()

	// Boss posts in leader A's room: leader A receives it live; the CoS is not
	// directly delivered and stays in CoS Chat. Boss has no site.
	e.bossSend(roomA, "hello A")
	waitSendsA := e.waitSends(leaderA, 1)
	if len(waitSendsA) == 0 || !strings.Contains(waitSendsA[0].text, "hello A") {
		t.Fatalf("leader A live delivery missing:\n%+v", waitSendsA)
	}
	time.Sleep(80 * time.Millisecond)
	if sends := e.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("cos was directly delivered an out-of-site leader-room message:\n%+v", sends)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after leader-room boss message = %s, want CoS Chat %s", got, bossRoom)
	}
	if _, has, serr := e.store.GetSite(e.ctx, shared.BossMemberID); serr != nil || has {
		t.Fatalf("boss site row after leader-room send: has=%v err=%v, want none", has, serr)
	}
	if got := e.siteRow(leaderB); got != roomB {
		t.Fatalf("leader B moved unexpectedly to %s", got)
	}

	// Boss message in leader B's room: B receives it live; CoS still gets none.
	e.bossSend(roomB, "hello B")
	waitSendsB := e.waitSends(leaderB, 1)
	if len(waitSendsB) == 0 || !strings.Contains(waitSendsB[0].text, "hello B") {
		t.Fatalf("leader B live delivery missing:\n%+v", waitSendsB)
	}
	time.Sleep(80 * time.Millisecond)
	if sends := e.rt.sendsFor(secID); len(sends) != 0 {
		t.Fatalf("cos was directly delivered an out-of-site leader-room message:\n%+v", sends)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after leader B message = %s, want CoS Chat %s", got, bossRoom)
	}

	// Boss speaks in CoS Chat: the CoS receives that directly.
	e.bossSend(bossRoom, "hello CoS")
	secSends := e.waitSends(secID, 1)
	if len(secSends) == 0 || !strings.Contains(secSends[0].text, "hello CoS") {
		t.Fatalf("cos did not receive Boss message in CoS Chat:\n%+v", secSends)
	}
	if got := e.siteRow(secID); got != bossRoom {
		t.Fatalf("cos site after CoS Chat message = %s, want CoS Chat %s", got, bossRoom)
	}
}

// TestM7RoomEnterRequeuesBacklogWithoutDuplicates: sender site rule + backlog
// must not deliver the same message twice (dispatcher dedupes by message id).
func TestM7RoomEnterRequeuesBacklogWithoutDuplicates(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	// Leader A is at its leader room; boss sends two messages: both live.
	e.bossSend(roomA, "one")
	e.waitCaughtUp(leaderA, roomA)
	e.bossSend(roomA, "two")
	e.waitCaughtUp(leaderA, roomA)
	// Stop delivering by leaving, then re-enter; nothing new should be queued
	// (cursor already caught up) and no duplicates are sent.
	_, officeRoom := e.createNiuma(leaderA, "Niuma A")
	if _, err := e.app.RoomEnter(e.ctx, leaderA, officeRoom); err != nil {
		t.Fatalf("leave to office: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	before := len(e.rt.sendsFor(leaderA))
	if _, err := e.app.RoomEnter(e.ctx, leaderA, roomA); err != nil {
		t.Fatalf("re-enter leader room: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if got := len(e.rt.sendsFor(leaderA)); got != before {
		t.Fatalf("caught-up re-enter re-delivered messages: %d -> %d", before, got)
	}
	// All delivered messages were delivered exactly once per message id.
	for _, m := range e.messagePage(roomA).Messages {
		count := 0
		for _, s := range e.rt.sendsFor(leaderA) {
			if strings.Contains(s.text, m.Content.PlainText()) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("message %q delivered %d times, want once\n%+v", m.Content.PlainText(), count, e.rt.sendsFor(leaderA))
		}
	}
}
