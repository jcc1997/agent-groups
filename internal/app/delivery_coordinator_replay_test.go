package app

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestDeliveryCoordinatorReplayDecision(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	newRow := func(id string, seq int64, status string, attempts int) shared.Delivery {
		return shared.Delivery{
			ID:       id,
			AgentID:  "agent-a",
			Seq:      seq,
			Status:   status,
			Attempts: attempts,
		}
	}

	t.Run("ack lost with send attempt settles applied", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		row := newRow("dlv-1", 7, shared.DeliveryPending, 1)
		d := c.decideReplayRow(row, 7, t0)
		if d.action != deliveryReplaySettleApplied {
			t.Fatalf("action = %v, want settle applied", d.action)
		}
		if d.reason != "" {
			t.Fatalf("settle decision carried reason %q", d.reason)
		}
		// lastApplied beyond the row seq also settles (still <= lastApplied).
		if d := c.decideReplayRow(row, 9, t0); d.action != deliveryReplaySettleApplied {
			t.Fatalf("action for seq 7 <= lastApplied 9 = %v, want settle applied", d.action)
		}
	})

	t.Run("dispatched or sent status counts as send evidence", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		for _, status := range []string{shared.DeliveryDispatched, "sent"} {
			row := newRow("dlv-status", 5, status, 0)
			if d := c.decideReplayRow(row, 5, t0); d.action != deliveryReplaySettleApplied {
				t.Fatalf("status %q with no attempts: action = %v, want settle applied", status, d.action)
			}
		}
	})

	t.Run("ack lost without send attempt abandons with original reason", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		row := newRow("dlv-2", 7, shared.DeliveryPending, 0)
		d := c.decideReplayRow(row, 7, t0)
		if d.action != deliveryReplayAbandon {
			t.Fatalf("action = %v, want abandon", d.action)
		}
		want := fmt.Sprintf("requeued/unattempted delivery seq %d <= node lastAppliedSeq %d; refusing false applied without a send attempt (resend as a new message)", 7, 7)
		if d.reason != want {
			t.Fatalf("reason = %q, want %q", d.reason, want)
		}
	})

	t.Run("seq beyond checkpoint sends", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		row := newRow("dlv-3", 8, shared.DeliveryPending, 0)
		if d := c.decideReplayRow(row, 7, t0); d.action != deliveryReplaySend {
			t.Fatalf("action = %v, want send", d.action)
		}
		// A row with no seq (legacy) is never covered by the checkpoint.
		row = newRow("dlv-legacy", 0, shared.DeliveryPending, 2)
		if d := c.decideReplayRow(row, 7, t0); d.action != deliveryReplaySend {
			t.Fatalf("seq 0 action = %v, want send", d.action)
		}
	})

	t.Run("cancellation marker wins over checkpoint and send", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.mark("dlv-4", deliveryFailureDeferred.String(), "site changed", t0)

		// Marker before checkpoint settlement (attempt present, seq <= lastApplied).
		row := newRow("dlv-4", 7, shared.DeliveryDispatched, 2)
		if d := c.decideReplayRow(row, 7, t0.Add(time.Minute)); d.action != deliveryReplayCancelled {
			t.Fatalf("marker + checkpoint: action = %v, want cancelled", d.action)
		}
		// Marker before send (seq > lastApplied).
		row = newRow("dlv-4", 8, shared.DeliveryPending, 0)
		if d := c.decideReplayRow(row, 7, t0.Add(time.Minute)); d.action != deliveryReplayCancelled {
			t.Fatalf("marker + send: action = %v, want cancelled", d.action)
		}
		// An expired marker no longer cancels.
		if d := c.decideReplayRow(row, 7, t0.Add(deliveryCancelMarkerTTL+time.Second)); d.action != deliveryReplaySend {
			t.Fatalf("expired marker: action = %v, want send", d.action)
		}
	})
}

func TestDeliveryCoordinatorSendOutcome(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	terminalErr := errors.New("RUNTIME_UNAVAILABLE: runtime missing")
	transportErr := errors.New("NODE_OFFLINE: node disconnected")

	t.Run("success applies", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		if got := c.classifyDeliverySendOutcome("dlv-1", nil, false, t0); got != replayApplied {
			t.Fatalf("outcome = %v, want applied", got)
		}
	})

	t.Run("errDeliveryCancelled fails", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		if got := c.classifyDeliverySendOutcome("dlv-1", errDeliveryCancelled, false, t0); got != replayFailed {
			t.Fatalf("outcome = %v, want failed", got)
		}
	})

	t.Run("cancellation marker fails even after a successful send", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.mark("dlv-2", deliveryFailureDeferred.String(), "site changed", t0)
		if got := c.classifyDeliverySendOutcome("dlv-2", nil, false, t0.Add(time.Second)); got != replayFailed {
			t.Fatalf("success + marker: outcome = %v, want failed", got)
		}
		// Marker also fails a transport-class result.
		if got := c.classifyDeliverySendOutcome("dlv-2", transportErr, false, t0.Add(time.Second)); got != replayFailed {
			t.Fatalf("transport + marker: outcome = %v, want failed", got)
		}
		// Expired marker no longer affects the outcome.
		if got := c.classifyDeliverySendOutcome("dlv-2", nil, false, t0.Add(deliveryCancelMarkerTTL+time.Second)); got != replayApplied {
			t.Fatalf("success + expired marker: outcome = %v, want applied", got)
		}
	})

	t.Run("terminal error fails", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		if got := c.classifyDeliverySendOutcome("dlv-3", terminalErr, true, t0); got != replayFailed {
			t.Fatalf("outcome = %v, want failed", got)
		}
	})

	t.Run("transport error defers", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		if got := c.classifyDeliverySendOutcome("dlv-4", transportErr, false, t0); got != replayDeferred {
			t.Fatalf("outcome = %v, want deferred", got)
		}
		// terminal=true only means something for a non-nil, non-cancelled error.
		if got := c.classifyDeliverySendOutcome("dlv-4", transportErr, true, t0); got != replayFailed {
			t.Fatalf("transport with terminal=true: outcome = %v, want failed", got)
		}
	})
}
