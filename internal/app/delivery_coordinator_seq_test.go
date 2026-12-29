package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func seqGateRow(id string, seq int64, status string, attempts int) shared.Delivery {
	return shared.Delivery{
		ID:       id,
		AgentID:  "agent-a",
		Seq:      seq,
		Status:   status,
		Attempts: attempts,
	}
}

func TestDeliveryCoordinatorSeqGate(t *testing.T) {
	t.Run("gate decisions", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		if !c.mustStopSeqDrain(replayDeferred) {
			t.Fatal("deferred row did not stop the seq drain")
		}
		if c.mustStopSeqDrain(replayApplied) || c.mustStopSeqDrain(replayFailed) {
			t.Fatal("resolved row (applied/failed) stopped the seq drain")
		}
		if c.canIssueSeq(true) {
			t.Fatal("new seq allowed while older pending rows remain")
		}
		if !c.canIssueSeq(false) {
			t.Fatal("new seq blocked although no older pending rows remain")
		}
	})

	t.Run("old pending blocks new seq and deferred stops the pass", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
		pending := []shared.Delivery{
			seqGateRow("dlv-1", 1, shared.DeliveryPending, 0),
			seqGateRow("dlv-2", 2, shared.DeliveryPending, 0),
			seqGateRow("dlv-3", 3, shared.DeliveryPending, 0),
		}
		// runPass simulates one seq-ordered drain pass over the pending rows
		// using only the coordinator's pure decisions. sendOutcomes maps the
		// seq of a row to what its wire attempt returns.
		runPass := func(sendOutcomes map[int64]replayOutcome) (attempted []int64, remaining bool) {
			kept := pending[:0:0]
			for _, row := range pending {
				d := c.decideReplayRow(row, 0, now)
				var outcome replayOutcome
				switch d.action {
				case deliveryReplayCancelled, deliveryReplayAbandon:
					outcome = replayFailed
				case deliveryReplaySettleApplied:
					outcome = replayApplied
				case deliveryReplaySend:
					attempted = append(attempted, row.Seq)
					outcome = sendOutcomes[row.Seq]
				}
				if c.mustStopSeqDrain(outcome) {
					// Deferred row stays pending and everything after it is not
					// attempted in this pass (seq order).
					kept = append(kept, row)
					kept = append(kept, pending[indexOfSeq(pending, row.Seq)+1:]...)
					pending = kept
					return attempted, true
				}
				// Resolved rows (applied/failed) leave the pending set.
			}
			pending = kept
			return attempted, false
		}

		// Pass 1: seq 1 hits a transport-class failure -> deferred. The pass
		// stops; seq 2 and 3 are not attempted; a new seq cannot be issued.
		attempted, remaining := runPass(map[int64]replayOutcome{1: replayDeferred})
		if len(attempted) != 1 || attempted[0] != 1 {
			t.Fatalf("pass 1 attempted = %v, want [1]", attempted)
		}
		if !remaining || c.canIssueSeq(remaining) {
			t.Fatal("pass 1: remaining=true must block issuing a new seq")
		}
		if len(pending) != 3 {
			t.Fatalf("pass 1 pending = %d rows, want 3", len(pending))
		}

		// Pass 2: seq 1 applies, seq 2 defers -> stop again before seq 3.
		attempted, remaining = runPass(map[int64]replayOutcome{1: replayApplied, 2: replayDeferred})
		if len(attempted) != 2 || attempted[0] != 1 || attempted[1] != 2 {
			t.Fatalf("pass 2 attempted = %v, want [1 2]", attempted)
		}
		if !remaining || c.canIssueSeq(remaining) {
			t.Fatal("pass 2: remaining=true must block issuing a new seq")
		}

		// Pass 3: seq 2 and seq 3 apply in order -> no pending rows left, a
		// new seq may be issued.
		attempted, remaining = runPass(map[int64]replayOutcome{2: replayApplied, 3: replayApplied})
		if len(attempted) != 2 || attempted[0] != 2 || attempted[1] != 3 {
			t.Fatalf("pass 3 attempted = %v, want [2 3]", attempted)
		}
		if remaining || !c.canIssueSeq(remaining) {
			t.Fatal("pass 3: remaining=false must allow issuing a new seq")
		}
		if len(pending) != 0 {
			t.Fatalf("pass 3 pending = %d rows, want 0", len(pending))
		}
	})

	t.Run("lower seq resolved by checkpoint unblocks higher seq", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
		rows := []shared.Delivery{
			seqGateRow("dlv-2", 2, shared.DeliveryDispatched, 0),
			seqGateRow("dlv-3", 3, shared.DeliveryPending, 0),
		}
		var attempted []int64
		lastApplied := int64(2) // node already applied seq 2 (ack lost)
		for _, row := range rows {
			d := c.decideReplayRow(row, lastApplied, now)
			switch d.action {
			case deliveryReplaySettleApplied:
				// resolved without a send
			case deliveryReplaySend:
				attempted = append(attempted, row.Seq)
				if c.mustStopSeqDrain(replayApplied) {
					t.Fatalf("seq %d applied but the gate stopped the pass", row.Seq)
				}
			default:
				t.Fatalf("seq %d unexpected decision %v", row.Seq, d.action)
			}
		}
		if len(attempted) != 1 || attempted[0] != 3 {
			t.Fatalf("attempted = %v, want [3] (seq 2 settled from checkpoint)", attempted)
		}
		if !c.canIssueSeq(false) {
			t.Fatal("new seq blocked after all rows resolved")
		}
	})

	t.Run("cancelled row resolves without blocking higher seq", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
		c.mark("dlv-1", deliveryFailureDeferred.String(), "site changed", now)
		rows := []shared.Delivery{
			seqGateRow("dlv-1", 1, shared.DeliveryPending, 0),
			seqGateRow("dlv-2", 2, shared.DeliveryPending, 0),
		}
		var attempted []int64
		for _, row := range rows {
			d := c.decideReplayRow(row, 0, now)
			outcome := replayFailed
			if d.action == deliveryReplayCancelled {
				// The App consumes the marker (idempotent failed write) and
				// moves on; a cancelled row is resolved, not deferred.
				c.clear(row.ID)
			} else if d.action == deliveryReplaySend {
				attempted = append(attempted, row.Seq)
				outcome = replayApplied
			}
			if c.mustStopSeqDrain(outcome) {
				t.Fatalf("row seq %d unexpectedly stopped the pass", row.Seq)
			}
		}
		if len(attempted) != 1 || attempted[0] != 2 {
			t.Fatalf("attempted = %v, want [2] (cancelled seq 1 did not block)", attempted)
		}
	})
}

// indexOfSeq returns the index of the pending row with seq in rows.
func indexOfSeq(rows []shared.Delivery, seq int64) int {
	for i, r := range rows {
		if r.Seq == seq {
			return i
		}
	}
	return len(rows) - 1
}

func TestDeliveryCoordinatorAckLossTiming(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 29, 13, 30, 0, 0, time.UTC)
	transportErr := errors.New("NODE_ACK_TIMEOUT: ack timeout")

	t.Run("ack lost with send evidence settles applied", func(t *testing.T) {
		row := seqGateRow("dlv-ack", 5, shared.DeliveryPending, 0)
		// t0: checkpoint has not reached seq 5 yet -> the row must be sent.
		if d := c.decideReplayRow(row, 4, t0); d.action != deliveryReplaySend {
			t.Fatalf("t0 action = %v, want send", d.action)
		}
		// t1: the wire attempt times out (ack lost); the row records the attempt
		// and stays pending; the gate stops any newer seq.
		row.Attempts = 1
		if got := c.classifyDeliverySendOutcome(row.ID, transportErr, false, t0.Add(time.Second)); got != replayDeferred {
			t.Fatalf("t1 outcome = %v, want deferred", got)
		}
		if !c.mustStopSeqDrain(replayDeferred) {
			t.Fatal("t1 deferred outcome did not stop the drain")
		}
		// t2: the node actually applied seq 5 (checkpoint lastApplied=5). The
		// row has send evidence, so it settles applied instead of resending.
		if d := c.decideReplayRow(row, 5, t0.Add(2*time.Second)); d.action != deliveryReplaySettleApplied {
			t.Fatalf("t2 action = %v, want settle applied", d.action)
		}
		// A crash after marking dispatched (no attempts counted) is also send
		// evidence and settles applied.
		dispatched := seqGateRow("dlv-dispatched", 5, shared.DeliveryDispatched, 0)
		if d := c.decideReplayRow(dispatched, 5, t0.Add(3*time.Second)); d.action != deliveryReplaySettleApplied {
			t.Fatalf("dispatched row action = %v, want settle applied", d.action)
		}
	})

	t.Run("ack lost without send evidence abandons", func(t *testing.T) {
		// A requeued/never-attempted row whose seq is already at/below the
		// checkpoint must be dead-lettered, not settled applied nor resent.
		row := seqGateRow("dlv-requeued", 5, shared.DeliveryPending, 0)
		d := c.decideReplayRow(row, 5, t0)
		if d.action != deliveryReplayAbandon {
			t.Fatalf("action = %v, want abandon", d.action)
		}
		if !strings.Contains(d.reason, "seq 5") || !strings.Contains(d.reason, "lastAppliedSeq 5") {
			t.Fatalf("abandon reason missing seq/checkpoint: %q", d.reason)
		}
		// An abandoned row is resolved (not deferred): the seq gate lets the
		// next higher seq proceed.
		if c.mustStopSeqDrain(replayFailed) {
			t.Fatal("abandoned row stopped the drain")
		}
	})
}

func TestDeliveryCoordinatorOutOfOrderTiming(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	transportErr := errors.New("QUEUE_FULL: queue full")

	// A high seq waits behind an old pending seq: seq 4 is never attempted
	// while seq 3 stays deferred.
	low := seqGateRow("dlv-low", 3, shared.DeliveryPending, 0)
	high := seqGateRow("dlv-high", 4, shared.DeliveryPending, 0)

	// Pass 1: low seq transport-defers -> gate stops before high seq.
	if d := c.decideReplayRow(low, 2, t0); d.action != deliveryReplaySend {
		t.Fatalf("low action = %v, want send", d.action)
	}
	if got := c.classifyDeliverySendOutcome(low.ID, transportErr, false, t0); !c.mustStopSeqDrain(got) {
		t.Fatalf("low transport outcome = %v, want deferred stop", got)
	}
	// The caller stops the pass, reports remaining=true, and the new seq gate
	// refuses to issue (persist without sending) the higher seq.
	if c.canIssueSeq(true) {
		t.Fatal("high seq allowed while the lower seq is deferred")
	}

	// Pass 2: low seq applies; the pass may continue to the high seq.
	if d := c.decideReplayRow(low, 2, t0.Add(time.Second)); d.action != deliveryReplaySend {
		t.Fatalf("pass 2 low action = %v, want send", d.action)
	}
	if got := c.classifyDeliverySendOutcome(low.ID, nil, false, t0.Add(time.Second)); c.mustStopSeqDrain(got) {
		t.Fatalf("applied low outcome = %v, want continue", got)
	}
	if d := c.decideReplayRow(high, 2, t0.Add(time.Second)); d.action != deliveryReplaySend {
		t.Fatalf("high action after low resolved = %v, want send", d.action)
	}
	if got := c.classifyDeliverySendOutcome(high.ID, nil, false, t0.Add(time.Second)); c.mustStopSeqDrain(got) {
		t.Fatalf("applied high outcome = %v, want continue", got)
	}
	// No pending rows remain -> a new seq (5) may be issued.
	if !c.canIssueSeq(false) {
		t.Fatal("new seq blocked after both rows resolved")
	}

	// Out-of-order guard: a high seq whose checkpoint already advanced (ack
	// lost) settles without a send even if the lower seq is still pending.
	// The lower deferred row keeps the gate closed for any newer seq.
	highAckLost := seqGateRow("dlv-high-acklost", 6, shared.DeliveryDispatched, 0)
	if d := c.decideReplayRow(highAckLost, 6, t0.Add(2*time.Second)); d.action != deliveryReplaySettleApplied {
		t.Fatalf("high seq <= checkpoint action = %v, want settle applied", d.action)
	}
}

func TestDeliveryCoordinatorCancelRaceTiming(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 29, 14, 30, 0, 0, time.UTC)
	row := seqGateRow("dlv-race", 9, shared.DeliveryPending, 0)

	// t0: site change marks the row cancelled while its send is in flight.
	c.mark(row.ID, deliveryFailureDeferred.String(), "site changed", t0)

	// t1: the in-flight send returns a late success. The marker wins: the
	// outcome is failed, so the caller never finalises the row applied and the
	// already-written cancelled failure is not overwritten.
	if got := c.classifyDeliverySendOutcome(row.ID, nil, false, t0.Add(time.Second)); got != replayFailed {
		t.Fatalf("late applied with marker: outcome = %v, want failed", got)
	}
	// A replay pass also judges cancelled before both checkpoint settlement and
	// sending (seq <= checkpoint and seq > checkpoint alike).
	if d := c.decideReplayRow(row, 9, t0.Add(time.Second)); d.action != deliveryReplayCancelled {
		t.Fatalf("marker + checkpoint: action = %v, want cancelled", d.action)
	}
	if d := c.decideReplayRow(row, 4, t0.Add(time.Second)); d.action != deliveryReplayCancelled {
		t.Fatalf("marker + send: action = %v, want cancelled", d.action)
	}

	// t2: the marker is consumed (idempotent failed write succeeded + cleared).
	c.clear(row.ID)
	// Without the marker, a later send succeeds normally and a later replay
	// pass sends/settles as usual.
	if got := c.classifyDeliverySendOutcome(row.ID, nil, false, t0.Add(2*time.Second)); got != replayApplied {
		t.Fatalf("after marker consumed: outcome = %v, want applied", got)
	}
	if d := c.decideReplayRow(row, 4, t0.Add(2*time.Second)); d.action != deliveryReplaySend {
		t.Fatalf("after marker consumed: action = %v, want send", d.action)
	}
	if d := c.decideReplayRow(seqGateRow("dlv-clean", 10, shared.DeliveryDispatched, 0), 10, t0.Add(2*time.Second)); d.action != deliveryReplaySettleApplied {
		t.Fatalf("no marker + checkpoint: action = %v, want settle applied", d.action)
	}

	// An expired marker (TTL passed) no longer blocks a late result either.
	c.mark("dlv-stale", deliveryFailureDeferred.String(), "site changed", t0)
	if got := c.classifyDeliverySendOutcome("dlv-stale", nil, false, t0.Add(deliveryCancelMarkerTTL)); got != replayApplied {
		t.Fatalf("expired marker: outcome = %v, want applied", got)
	}
	if d := c.decideReplayRow(seqGateRow("dlv-stale", 11, shared.DeliveryPending, 0), 4, t0.Add(deliveryCancelMarkerTTL)); d.action != deliveryReplaySend {
		t.Fatalf("expired marker: action = %v, want send", d.action)
	}
}
