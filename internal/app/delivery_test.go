package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/events"
)

func TestDeliveryBatchLimitSplitsEnvelopes(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		// The window is a debounce that resets on each enqueue: keep it long
		// enough that the three bossText writes coalesce into one batch under
		// load before the batch-limit split is exercised.
		d.DeliveryWindow = time.Second
		d.DeliveryBatchLimit = 2
	})
	agentID, _, roomID := env.createLeader("周")
	for _, text := range []string{"m1", "m2", "m3"} {
		if _, err := env.bossText(roomID, text, ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
	}
	sends := env.waitSends(agentID, 2)
	if len(sends) != 2 {
		t.Fatalf("deliveries = %d, want 2 chunks (batchLimit=2, 3 messages)", len(sends))
	}
	first, second := sends[0].text, sends[1].text
	if strings.Count(first, "[text]") != 2 || !strings.Contains(first, "m1") || !strings.Contains(first, "m2") {
		t.Fatalf("first chunk = %q", first)
	}
	if !strings.Contains(second, "m3") || strings.Contains(second, "m1") {
		t.Fatalf("second chunk = %q", second)
	}
}

func deliveryEventTypes(app *App, after int64) map[string]int {
	out := map[string]int{}
	replay, _, cancel := app.bus.Subscribe(after, 256)
	cancel()
	for _, ev := range replay {
		out[ev.Type]++
	}
	return out
}

func TestDeliveryRetryKeepsPendingAfterAttempts(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 2
		d.DeliveryRetryBackoff = 10 * time.Millisecond
	})
	agentID, _, roomID := env.createLeader("周")
	env.rt.setSendErr(errors.New("runtime send boom"))
	before := env.app.bus.LastID()
	if _, err := env.bossText(roomID, "retry me", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if env.rt.attemptsFor(agentID) >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := env.rt.attemptsFor(agentID); got != 2 {
		t.Fatalf("send attempts = %d, want retry_max(2)", got)
	}
	// M6.5: in-process/transport-class errors keep the row pending (never
	// failed, no delivery.failed event, cursor untouched) for a later replay.
	pending, err := env.store.ListDeliveriesByStatus(context.Background(), "pending", 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending deliveries = %+v err=%v", pending, err)
	}
	row := pending[0]
	if !strings.Contains(row.LastError, "boom") || row.Attempts < 2 || row.Seq <= 0 {
		t.Fatalf("pending delivery = %+v", row)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(context.Background(), "failed", 10); len(failed) != 0 {
		t.Fatalf("transport-class failure must not finalise failed: %+v", failed)
	}
	if sends := env.rt.sendsFor(agentID); len(sends) != 0 {
		t.Fatalf("no successful send expected, got %+v", sends)
	}
	if evs := deliveryEventTypes(env.app, before); evs["delivery.failed"] != 0 {
		t.Fatalf("transport-class failure must not publish delivery.failed: %v", evs)
	}
	if cursor, _ := env.store.CursorGet(context.Background(), agentID, "room:"+roomID); cursor != 0 {
		t.Fatalf("cursor advanced to %d for a pending delivery", cursor)
	}
}

func TestDeliveryRecoveredAfterRestartKeepsPending(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")
	ctx := context.Background()
	// Simulate a hub crash that left one pending and one dispatched row behind
	// (legacy queued/sent spellings are normalized by the v8 store).
	if err := env.store.InsertDelivery(ctx, shared.Delivery{
		ID: "dlv_crash", AgentID: agentID, RoomID: roomID, MessageIDs: `[]`,
		RequestedMode: "followup", Status: "queued", CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert queued delivery: %v", err)
	}
	if err := env.store.InsertDelivery(ctx, shared.Delivery{
		ID: "dlv_dispatched", AgentID: agentID, RoomID: roomID, MessageIDs: `[]`,
		RequestedMode: "followup", Status: "sent", CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert sent delivery: %v", err)
	}
	// M6.5 startup hook: pending/dispatched rows are preserved for node.hello
	// replay — never failed/requeued (the old recovery path marked them failed).
	env.app.recoverQueuedDeliveries(ctx)
	pending, _ := env.store.ListDeliveriesByStatus(ctx, "pending", 10)
	dispatched, _ := env.store.ListDeliveriesByStatus(ctx, "dispatched", 10)
	if len(pending) != 1 || pending[0].ID != "dlv_crash" || pending[0].Seq <= 0 {
		t.Fatalf("pending rows after recoverQueuedDeliveries = %+v", pending)
	}
	if len(dispatched) != 1 || dispatched[0].ID != "dlv_dispatched" {
		t.Fatalf("dispatched rows after recoverQueuedDeliveries = %+v", dispatched)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(ctx, "failed", 10); len(failed) != 0 {
		t.Fatalf("hub startup recovery must not fail pending rows: %+v", failed)
	}
	if sends := env.rt.sendsFor(agentID); len(sends) != 0 {
		t.Fatalf("startup recovery must wait for node.hello, got sends %+v", sends)
	}
	// Both rows are replay candidates in seq order.
	replay, err := env.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil || len(replay) != 2 || replay[0].Seq >= replay[1].Seq {
		t.Fatalf("replay candidates = %+v err=%v", replay, err)
	}
}

var _ = events.Event{}
