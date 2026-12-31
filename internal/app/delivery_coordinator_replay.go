package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agent-groups/internal/domain/shared"
)

// Pure replay/send decisions for pending/dispatched delivery rows. The App
// callers (`processReplayRowLocked`, `replaySystemRowLocked`,
// `deliverSystemRowLocked`, and through processReplayRowLocked the live chunk
// and auto-drain paths) only perform the DB/wire side effects the decision
// calls for.

// deliveryReplayAction is what the coordinator decides to do with one row
// before any send or DB write.
type deliveryReplayAction int

const (
	// deliveryReplaySend: no cancellation marker, checkpoint does not cover the
	// row; proceed to send/replay it.
	deliveryReplaySend deliveryReplayAction = iota
	// deliveryReplaySettleApplied: the node checkpoint already covers the seq
	// and the row carries send-attempt evidence; settle it applied without
	// re-sending.
	deliveryReplaySettleApplied
	// deliveryReplayAbandon: the checkpoint covers the seq but there is no
	// send-attempt evidence; dead-letter the row (reason in the decision).
	deliveryReplayAbandon
	// deliveryReplayCancelled: a site-change/node-revoke cancellation marker
	// exists; the row must be failed without checkpoint settlement or send.
	deliveryReplayCancelled
)

// deliveryReplayDecision is the pure pre-send decision for one row.
type deliveryReplayDecision struct {
	action deliveryReplayAction
	reason string // dead-letter reason when action == deliveryReplayAbandon
}

// deliveryRowHasSendAttempt reports whether a replay row carries evidence that
// the Hub actually attempted to send it (attempts counted after a failed wire
// attempt, or status dispatched/sent left by a pre-send crash / lost ack).
// Only such rows may be settled applied from lastAppliedSeq.
func deliveryRowHasSendAttempt(row shared.Delivery) bool {
	if row.Attempts > 0 {
		return true
	}
	switch row.Status {
	case shared.DeliveryDispatched, "sent":
		return true
	}
	return false
}

// decideReplayRow is the pure pre-send decision for a pending/dispatched row:
//
//   - cancellation marker first (before checkpoint and send): cancelled, so a
//     site change / node revoke always wins;
//   - row.Seq > 0 && row.Seq <= lastApplied: settle applied when the row has
//     send-attempt evidence (ack lost / crash after the node applied it),
//     otherwise abandon (dead-letter) because a requeued/never-attempted row
//     cannot be settled applied and must not be resent behind the node's
//     dedupe window;
//   - otherwise send.
func (c *deliveryCoordinator) decideReplayRow(row shared.Delivery, lastApplied int64, now time.Time) deliveryReplayDecision {
	if c.isCancelled(row.ID, now) {
		return deliveryReplayDecision{action: deliveryReplayCancelled}
	}
	if row.Seq > 0 && row.Seq <= lastApplied {
		if deliveryRowHasSendAttempt(row) {
			return deliveryReplayDecision{action: deliveryReplaySettleApplied}
		}
		return deliveryReplayDecision{
			action: deliveryReplayAbandon,
			reason: fmt.Sprintf("requeued/unattempted delivery seq %d <= node lastAppliedSeq %d; refusing false applied without a send attempt (resend as a new message)", row.Seq, lastApplied),
		}
	}
	return deliveryReplayDecision{action: deliveryReplaySend}
}

// classifyDeliverySendOutcome maps the result of one wire send attempt for
// rowID to a replayOutcome:
//
//   - success, unless a cancellation marker landed meanwhile -> applied;
//   - errDeliveryCancelled or a cancellation marker -> failed;
//   - terminal error -> failed;
//   - anything else (transport-class / backpressure) -> deferred.
//
// terminal is the caller-computed deliveryErrorTerminal classification of
// sendErr; it is ignored for a nil sendErr or errDeliveryCancelled.
func (c *deliveryCoordinator) classifyDeliverySendOutcome(rowID string, sendErr error, terminal bool, now time.Time) replayOutcome {
	if sendErr == nil {
		if c.isCancelled(rowID, now) {
			return replayFailed
		}
		return replayApplied
	}
	if errors.Is(sendErr, errDeliveryCancelled) {
		return replayFailed
	}
	if c.isCancelled(rowID, now) {
		return replayFailed
	}
	if terminal {
		return replayFailed
	}
	return replayDeferred
}

// resolveDeliverySendOutcome classifies the result of one wire send attempt
// for row with the coordinator's pure rule and performs the failure side
// effect the decision calls for: a terminal error is dead-lettered via
// failDeliveryRow, a cancellation marker that landed while the row was in
// flight is consumed (idempotent failed write + marker clear). Callers only
// act on the returned replayOutcome (applied / failed / deferred).
func (a *App) resolveDeliverySendOutcome(ctx context.Context, row shared.Delivery, sendErr error) replayOutcome {
	terminal := sendErr != nil && a.deliveryErrorTerminal(ctx, row.AgentID, sendErr)
	outcome := a.deliveryCoordinator().classifyDeliverySendOutcome(row.ID, sendErr, terminal, time.Now())
	if outcome != replayFailed {
		return outcome
	}
	if errors.Is(sendErr, errDeliveryCancelled) {
		// sendWithRetryInterrupt already consumed the marker and wrote failed.
		return replayFailed
	}
	if terminal {
		a.failDeliveryRow(ctx, row, a.classifyDeliverySendError(ctx, row.AgentID, sendErr), sendErr.Error(), true)
		return replayFailed
	}
	// A cancellation marker landed while the row was being sent/written.
	a.consumeDeliveryCancelled(ctx, row.ID)
	return replayFailed
}
