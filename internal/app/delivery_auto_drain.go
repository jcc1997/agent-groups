package app

import (
	"context"
	"sync"
	"time"
)

// Pending-delivery auto-drain.
//
// A delivery row that hits a transport-class error (NODE_OFFLINE, ack timeout,
// or runtime backpressure such as QUEUE_FULL while the runtime's follow-up
// queue is full) is kept `pending`. Historically those rows were only retried
// by node.hello replay or when a newer live batch happened to flush, so once
// backpressure cleared (the current turn finished / the queue drained) they
// could stay pending forever while the node stayed connected.
//
// This loop retries an agent's pending/dispatched rows in seq order under the
// same per-agent delivery lock as live batches and hello replay:
//   - a bounded exponential backoff (default 500ms → 30s cap) is scheduled
//     whenever a transport-class failure leaves rows pending;
//   - runtime events that free capacity (turn.finished, ready, status idle)
//     kick an immediate recheck, resetting the backoff;
//   - disconnected nodes are not sent to (the delay backs off instead); hello
//     replay keeps its existing immediate path and remains authoritative;
//   - terminal rows (stopped/error/archived agents, stale site, missing
//     messages) are still finalised `failed` by processReplayRowLocked — this
//     loop never wakes or revives an agent and never sends past an older
//     undeliverable seq.
//
// Crash-recovered pending rows are not auto-enqueued at startup: without a
// live backpressure failure/event they keep waiting for node.hello replay
// (existing M6.5 semantics).

// The pending/kick signal sets and the per-agent retry state (backoff policy,
// in-flight/recheck/kick flags) live in deliveryCoordinator
// (delivery_coordinator.go); this file keeps the loop lifecycle, the pending
// wake channel and the store/broker-facing drain steps.
const pendingDrainResultBuffer = 256

// startPendingDeliveryRetryLoop launches the auto-drain loop on the App
// lifecycle context. It is a no-op unless Start was called (tests that drive
// legacy in-process deliveries without Start keep their old behaviour).
func (a *App) startPendingDeliveryRetryLoop(ctx context.Context) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.pendingDeliveryRetryLoop(ctx)
	}()
}

// kickPendingDrain requests a prompt recheck of agentID's pending rows because
// runtime capacity just freed (turn finished / idle / ready). It resets the
// agent's backoff; if a drain is in flight the recheck runs right after it.
func (a *App) kickPendingDrain(agentID string) {
	if agentID == "" {
		return
	}
	a.pendingMu.Lock()
	stopped := a.pendingStopped
	a.pendingMu.Unlock()
	if stopped {
		return
	}
	a.deliveryCoordinator().kickPendingDrain(agentID)
	a.signalPendingDrainWake()
}

// notePendingDelivery ensures agentID's pending rows are tracked for bounded
// backoff retry after a transport-class failure (or when a new row is persisted
// behind an older pending one). It never bypasses the backoff.
func (a *App) notePendingDelivery(agentID string) {
	if agentID == "" {
		return
	}
	a.pendingMu.Lock()
	stopped := a.pendingStopped
	a.pendingMu.Unlock()
	if stopped {
		return
	}
	a.deliveryCoordinator().notePendingDelivery(agentID)
	a.signalPendingDrainWake()
}

func (a *App) signalPendingDrainWake() {
	a.pendingMu.Lock()
	ch := a.pendingWake
	a.pendingMu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
		// A wake is already queued; the loop merges the shared maps each pass.
	}
}

// hasPendingDeliveries reports whether agentID still has pending/dispatched
// rows in seq order.
func (a *App) hasPendingDeliveries(ctx context.Context, agentID string) bool {
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		a.log.Warn("pending auto-drain: list failed", "agentId", agentID, "error", err)
		return true
	}
	return len(rows) > 0
}

// pendingDeliveryTargetReady gates wire sends: the node broker owns the
// node-connected check (terminal agents bypass it so replay can finalise their
// rows as failed without sending or waking anything); a nil broker
// (in-process runtime) is always ready.
func (a *App) pendingDeliveryTargetReady(ctx context.Context, agentID string) bool {
	return a.broker.deliveryTargetReady(ctx, agentID)
}

// drainPendingForAgent replays agentID's pending/dispatched rows in seq order
// under the per-agent delivery lock and reports whether any row is still
// pending afterwards. Transport-class failures stop the pass so a higher seq
// is never sent before an older one.
func (a *App) drainPendingForAgent(ctx context.Context, agentID string) bool {
	unlock := a.lockAgentDelivery(agentID)
	defer unlock()
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		a.log.Warn("pending auto-drain: list deliveries failed", "agentId", agentID, "error", err)
		return true
	}
	lastApplied := a.lastAppliedSeqFor(agentID)
	for _, row := range rows {
		if ctx.Err() != nil {
			return true
		}
		if a.deadLetterIfBudgetExhausted(ctx, row) {
			continue
		}
		if outcome := a.processReplayRowLocked(ctx, row, lastApplied); a.deliveryCoordinator().mustStopSeqDrain(outcome) {
			return true
		}
	}
	rest, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		return true
	}
	return len(rest) > 0
}

// pendingDeliveryRetryLoop is the single scheduler goroutine. It never blocks
// on a wire send itself: each due agent drains in its own goroutine and reports
// back through results.
func (a *App) pendingDeliveryRetryLoop(ctx context.Context) {
	coord := a.deliveryCoordinator()
	results := make(chan pendingDrainResult, pendingDrainResultBuffer)
	var drainWG sync.WaitGroup
	var timer *time.Timer
	var timerC <-chan time.Time
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			timerC = nil
		}
	}

	for {
		if ctx.Err() != nil {
			stopTimer()
			drainWG.Wait()
			return
		}
		coord.mergePendingSignals(time.Now())
		// Apply any completed drains before launching new work.
		for {
			done := false
			select {
			case res := <-results:
				coord.applyDrainResult(res, time.Now())
			default:
				done = true
			}
			if done {
				break
			}
		}

		now := time.Now()
		for _, id := range coord.pendingDrainDue(now) {
			if !a.hasPendingDeliveries(ctx, id) {
				coord.dropPendingState(id)
				continue
			}
			if !a.pendingDeliveryTargetReady(ctx, id) {
				// No drain will run while the node is unreachable, so enforce
				// the retry budget here (best effort, non-blocking lock).
				a.deadLetterExpiredPending(ctx, id)
				coord.deferPendingDrain(id, now)
				continue
			}
			if !coord.beginPendingDrain(id, now) {
				continue
			}
			drainWG.Add(1)
			go func(agentID string) {
				defer drainWG.Done()
				remaining := true
				if ctx.Err() == nil {
					remaining = a.drainPendingForAgent(ctx, agentID)
				}
				select {
				case results <- pendingDrainResult{agentID: agentID, remaining: remaining}:
				case <-ctx.Done():
				}
			}(id)
		}

		stopTimer()
		if earliest := coord.nextPendingWakeup(); !earliest.IsZero() {
			d := time.Until(earliest)
			if d < 0 {
				d = 0
			}
			timer = time.NewTimer(d)
			timerC = timer.C
		}

		select {
		case <-ctx.Done():
			stopTimer()
			drainWG.Wait()
			return
		case <-a.pendingWake:
			// The loop top merges the pending wakeup maps.
		case res := <-results:
			coord.applyDrainResult(res, time.Now())
		case <-timerC:
			// Timer fired: the loop top launches due drains.
		}
	}
}
