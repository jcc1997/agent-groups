package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// TestBossCompactCommandIsCommandNotMessageOrDelivery pins #54 C2b:
//   - the exact "/compact" (surrounding whitespace allowed) is a command: the
//     input is NOT persisted as a chat message and never enters delivery;
//   - the CoS compact intent starts immediately when the CoS is idle;
//   - a visible system receipt appears in the CoS Chat, and completion
//     feedback follows when compaction finishes.
func TestBossCompactCommandIsCommandNotMessageOrDelivery(t *testing.T) {
	env := newAppEnv(t)
	w := installCompactRuntime(t, env)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	w.compact = func(ctx context.Context, agentID string) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	}

	cosID, bossRoomID := env.seedCoS()
	setCompactTestStatus(t, env, cosID, shared.AgentIdle)

	msg, err := env.bossText(bossRoomID, "  /compact \n", "")
	if err != nil {
		t.Fatalf("BossSendMessage(/compact): %v", err)
	}
	// The response is the visible system receipt, not the /compact input.
	if msg.AuthorKind != shared.AuthorSystem {
		t.Fatalf("receipt authorKind = %q, want system", msg.AuthorKind)
	}
	if intent, ok := env.app.compactStateFor(cosID); !ok || intent.State != compactStateRunning {
		t.Fatalf("compact intent after /compact = %+v (ok=%v), want running", intent, ok)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("runtime Compact was not called for the idle CoS")
	}

	ctx := context.Background()
	msgs, err := env.store.RoomMessagesAfter(ctx, bossRoomID, 0, 100)
	if err != nil {
		t.Fatalf("RoomMessagesAfter: %v", err)
	}
	var systemReceipts int
	for _, m := range msgs {
		if strings.TrimSpace(m.Content.PlainText()) == "/compact" {
			t.Fatalf("the /compact command was persisted as a chat message: %+v", m)
		}
		if m.AuthorKind == shared.AuthorSystem {
			systemReceipts++
		}
	}
	if systemReceipts != 1 {
		t.Fatalf("system receipts in CoS Chat = %d, want 1", systemReceipts)
	}
	// Nothing was queued for delivery to the CoS by the command.
	rows, err := env.store.ListDeliveriesForAgentAfterSeq(ctx, cosID, 0, 100)
	if err != nil {
		t.Fatalf("ListDeliveriesForAgentAfterSeq: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("delivery rows after /compact = %d, want 0: %+v", len(rows), rows)
	}
	if c := managerAuditCount(t, env, "agent.compact_command"); c != 1 {
		t.Fatalf("agent.compact_command audit count = %d, want 1", c)
	}

	// Finishing the compaction posts the completion feedback in the CoS Chat.
	close(release)
	waitCompactState(t, env, cosID, compactStateDone)
	waitUntil(t, "boss compact done feedback", func() bool {
		msgs, rerr := env.store.RoomMessagesAfter(ctx, bossRoomID, 0, 100)
		if rerr != nil {
			return false
		}
		for _, m := range msgs {
			if m.AuthorKind == shared.AuthorSystem && strings.Contains(m.Content.PlainText(), "已完成") {
				return true
			}
		}
		return false
	})
}

// Anything other than the exact command stays an ordinary Boss message.
func TestBossCompactOnlyExactCommand(t *testing.T) {
	env := newAppEnv(t)
	w := installCompactRuntime(t, env)
	w.compact = func(ctx context.Context, agentID string) error { return nil }

	cosID, bossRoomID := env.seedCoS()
	setCompactTestStatus(t, env, cosID, shared.AgentIdle)

	texts := []string{"/compact now", "/compactx", "compact", "/ compact", "/COMPACT"}
	for _, text := range texts {
		if _, err := env.bossText(bossRoomID, text, ""); err != nil {
			t.Fatalf("bossText(%q): %v", text, err)
		}
	}
	if _, ok := env.app.compactStateFor(cosID); ok {
		t.Fatalf("non-exact /compact text created a compact intent")
	}
	msgs, err := env.store.RoomMessagesAfter(context.Background(), bossRoomID, 0, 200)
	if err != nil {
		t.Fatalf("RoomMessagesAfter: %v", err)
	}
	got := map[string]bool{}
	for _, m := range msgs {
		got[strings.TrimSpace(m.Content.PlainText())] = true
	}
	for _, text := range texts {
		if !got[text] {
			t.Fatalf("ordinary message %q was not persisted", text)
		}
	}
}

// A busy CoS queues the compact; the next idle boundary runs it once.
func TestBossCompactBusyCoSQueuesThenRunsAtIdle(t *testing.T) {
	env := newAppEnv(t)
	w := installCompactRuntime(t, env)
	called := make(chan string, 2)
	w.compact = func(ctx context.Context, agentID string) error {
		called <- agentID
		return nil
	}

	cosID, bossRoomID := env.seedCoS()
	setCompactTestStatus(t, env, cosID, shared.AgentRunning)

	receipt, err := env.bossText(bossRoomID, "/compact", "")
	if err != nil {
		t.Fatalf("BossSendMessage(/compact) while busy: %v", err)
	}
	if intent, ok := env.app.compactStateFor(cosID); !ok || intent.State != compactStateQueued {
		t.Fatalf("compact intent while CoS busy = %+v (ok=%v), want queued", intent, ok)
	}
	if !strings.Contains(receipt.Content.PlainText(), "排队") {
		t.Fatalf("queued receipt = %q, want it to mention queuing", receipt.Content.PlainText())
	}
	select {
	case id := <-called:
		t.Fatalf("Compact ran while the CoS was busy: %s", id)
	case <-time.After(100 * time.Millisecond):
	}

	// The CoS finishes its turn -> idle: the queued compact runs.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: cosID, Status: "completed"}
	waitStatus(t, env, cosID, shared.AgentIdle)
	select {
	case id := <-called:
		if id != cosID {
			t.Fatalf("Compact called for %q, want %s", id, cosID)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("queued compact was not triggered at the idle boundary")
	}
	waitCompactState(t, env, cosID, compactStateDone)
}

// A missing or archived CoS gives a readable error + hint and writes nothing.
func TestBossCompactMissingOrArchivedCoS(t *testing.T) {
	t.Run("missing CoS", func(t *testing.T) {
		env := newAppEnv(t)
		ctx := context.Background()
		roomID := id.New("room")
		now := nowString()
		if err := env.store.CreateRoom(ctx, shared.Room{
			ID: roomID, Kind: shared.RoomBoss, Title: "CoS Chat", Status: shared.RoomOpen, CreatedAt: now,
		}, []shared.RoomMember{{ID: id.New("mbr"), RoomID: roomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now}}); err != nil {
			t.Fatalf("create boss room: %v", err)
		}
		_, err := env.bossText(roomID, "/compact", "")
		se, ok := shared.AsError(err)
		if !ok || se.Code != shared.CodeConflict || se.Hint == "" || !strings.Contains(se.Message, "CoS") {
			t.Fatalf("missing CoS error = %v, want CONFLICT with message/hint about the CoS", err)
		}
		msgs, _ := env.store.RoomMessagesAfter(ctx, roomID, 0, 50)
		if len(msgs) != 0 {
			t.Fatalf("missing CoS wrote %d messages, want 0", len(msgs))
		}
	})
	t.Run("archived CoS", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, bossRoomID := env.seedCoS()
		setCompactTestStatus(t, env, cosID, shared.AgentArchived)
		_, err := env.bossText(bossRoomID, "/compact", "")
		se, ok := shared.AsError(err)
		if !ok || se.Code != shared.CodeConflict || se.Hint == "" || !strings.Contains(se.Message, "archived") {
			t.Fatalf("archived CoS error = %v, want CONFLICT with message/hint about the archived CoS", err)
		}
	})
}

// While a compaction runs, new Boss messages stay pending in seq order (never
// lost and never interleaved with compaction); they drain in order when the
// compaction ends.
func TestBossCompactRunningQueuesNewMessagesInOrder(t *testing.T) {
	env := newAppEnv(t)
	w := installCompactRuntime(t, env)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	w.compact = func(ctx context.Context, agentID string) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	}

	cosID, bossRoomID := env.seedCoS()
	setCompactTestStatus(t, env, cosID, shared.AgentIdle)

	if _, err := env.bossText(bossRoomID, "/compact", ""); err != nil {
		t.Fatalf("BossSendMessage(/compact): %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("compact did not start")
	}

	ctx := context.Background()
	// New messages arrive while the CoS is compacting. Send them in separate
	// coalescing windows (wait for the first delivery row to flush) so the
	// back-to-back sends do not collapse into one batch row, then assert both
	// stay pending in seq order (not lost, not reordered).
	if _, err := env.bossText(bossRoomID, "msg-one", ""); err != nil {
		t.Fatalf("bossText(msg-one): %v", err)
	}
	waitUntil(t, "msg-one queued as a pending delivery row", func() bool {
		rows, rerr := env.store.ListDeliveriesForAgentAfterSeq(ctx, cosID, 0, 100)
		return rerr == nil && len(rows) == 1
	})
	if _, err := env.bossText(bossRoomID, "msg-two", ""); err != nil {
		t.Fatalf("bossText(msg-two): %v", err)
	}
	waitUntil(t, "msg-two queued as a second pending delivery row", func() bool {
		rows, rerr := env.store.ListDeliveriesForAgentAfterSeq(ctx, cosID, 0, 100)
		return rerr == nil && len(rows) == 2
	})
	if sends := env.rt.sendsFor(cosID); len(sends) != 0 {
		t.Fatalf("delivered %d batches to the CoS while compaction runs: %+v", len(sends), sends)
	}
	rows, err := env.store.ListDeliveriesForAgentAfterSeq(ctx, cosID, 0, 100)
	if err != nil {
		t.Fatalf("ListDeliveriesForAgentAfterSeq: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("pending delivery rows during compact = %d, want 2", len(rows))
	}
	if rows[0].Seq >= rows[1].Seq {
		t.Fatalf("pending deliveries out of seq order: %d then %d", rows[0].Seq, rows[1].Seq)
	}

	// Compaction ends -> both queued messages are delivered, in order.
	close(release)
	waitCompactState(t, env, cosID, compactStateDone)
	waitUntil(t, "queued deliveries drained", func() bool {
		rows, rerr := env.store.ListDeliveriesForAgentAfterSeq(ctx, cosID, 0, 100)
		if rerr != nil || len(rows) != 2 {
			return false
		}
		for _, r := range rows {
			if r.Status != shared.DeliveryApplied {
				return false
			}
		}
		return true
	})
	sends := env.rt.sendsFor(cosID)
	if len(sends) != 2 {
		t.Fatalf("delivered batches after compact = %d, want 2", len(sends))
	}
	first := strings.Index(sends[0].text, "msg-one")
	second := strings.Index(sends[1].text, "msg-two")
	if first < 0 || second < 0 {
		t.Fatalf("delivered envelopes missing message text: %q / %q", sends[0].text, sends[1].text)
	}
	if strings.Contains(sends[0].text, "msg-two") {
		t.Fatalf("first delivery already carried msg-two (out of order): %q", sends[0].text)
	}
}
