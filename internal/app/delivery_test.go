package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestDeliveryBatchLimitSplitsEnvelopes(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 60 * time.Millisecond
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

func TestDeliveryRetryFailsAfterAttempts(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 2
		d.DeliveryRetryBackoff = 10 * time.Millisecond
	})
	agentID, _, roomID := env.createLeader("周")
	env.rt.setSendErr(errors.New("runtime send boom"))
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
	rows, err := env.store.ListDeliveriesByStatus(context.Background(), "failed", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("failed deliveries = %+v err=%v", rows, err)
	}
	if !strings.Contains(rows[0].LastError, "boom") || rows[0].Attempts < 2 {
		t.Fatalf("failed delivery = %+v", rows[0])
	}
	if sends := env.rt.sendsFor(agentID); len(sends) != 0 {
		t.Fatalf("no successful send expected, got %+v", sends)
	}
}

func TestDeliveryRecoveredAfterRestart(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.bossText(roomID, "queued before crash", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	page, err := env.app.ListMessagesPage(ctx, roomID, "", 0, 10)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("messages = %+v err=%v", page.Messages, err)
	}
	// Simulate a crash right after the delivery row was written but before send.
	if err := env.store.InsertDelivery(ctx, shared.Delivery{
		ID: "dlv_crash", AgentID: agentID, RoomID: roomID, MessageIDs: `["` + page.Messages[0].ID + `"]`,
		RequestedMode: "followup", Status: "queued", CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert queued delivery: %v", err)
	}
	env.app.recoverQueuedDeliveries(ctx)
	sends := env.waitSends(agentID, 1)
	if len(sends) == 0 || !strings.Contains(sends[0].text, "queued before crash") {
		t.Fatalf("recovered delivery = %+v", sends)
	}
	rows, _ := env.store.ListDeliveriesByStatus(ctx, "failed", 10)
	found := false
	for _, row := range rows {
		if row.ID == "dlv_crash" && strings.Contains(row.LastError, "requeued") {
			found = true
		}
	}
	if !found {
		t.Fatalf("recovered row not marked: %+v", rows)
	}
}
