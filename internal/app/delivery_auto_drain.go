package app

import (
	"context"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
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

const (
	defaultPendingRetryBase  = 500 * time.Millisecond
	defaultPendingRetryMax   = 30 * time.Second
	pendingDrainResultBuffer = 256
)

// pendingRetryState is owned by pendingDeliveryRetryLoop (single goroutine).
type pendingRetryState struct {
	failures    int
	nextAt      time.Time
	inFlight    bool
	kickPending bool // fresh capacity event arrived while a drain was in flight
	recheck     bool // a pending note arrived while a drain was in flight
}

type pendingDrainResult struct {
	agentID   string
	remaining bool
}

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
	if a.pendingStopped {
		a.pendingMu.Unlock()
		return
	}
	if a.pendingKicked == nil {
		a.pendingKicked = map[string]bool{}
	}
	a.pendingKicked[agentID] = true
	a.pendingMu.Unlock()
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
	if a.pendingStopped {
		a.pendingMu.Unlock()
		return
	}
	if a.pendingTracked == nil {
		a.pendingTracked = map[string]bool{}
	}
	a.pendingTracked[agentID] = true
	a.pendingMu.Unlock()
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

// pendingRetryDelay returns base * 2^(failures-1), bounded to max.
func (a *App) pendingRetryDelay(failures int) time.Duration {
	base := a.pendingRetryBase
	if base <= 0 {
		base = defaultPendingRetryBase
	}
	max := a.pendingRetryMax
	if max <= 0 {
		max = defaultPendingRetryMax
	}
	if max < base {
		max = base
	}
	if failures < 1 {
		failures = 1
	}
	d := base
	for i := 1; i < failures; i++ {
		if d >= max || d > max/2 {
			return max
		}
		d *= 2
	}
	if d > max {
		return max
	}
	return d
}

// mergePendingSignals folds the wakeup maps into the loop-owned states map.
func (a *App) mergePendingSignals(states map[string]*pendingRetryState) {
	a.pendingMu.Lock()
	tracked := a.pendingTracked
	kicked := a.pendingKicked
	a.pendingTracked = map[string]bool{}
	a.pendingKicked = map[string]bool{}
	a.pendingMu.Unlock()
	if len(tracked) == 0 && len(kicked) == 0 {
		return
	}
	now := time.Now()
	for id := range tracked {
		st := states[id]
		if st == nil {
			states[id] = &pendingRetryState{failures: 1, nextAt: now.Add(a.pendingRetryDelay(1))}
			continue
		}
		if st.inFlight {
			st.recheck = true
		}
	}
	for id := range kicked {
		st := states[id]
		if st == nil {
			st = &pendingRetryState{}
			states[id] = st
		}
		st.failures = 0
		if st.inFlight {
			st.kickPending = true
			st.recheck = true
		} else {
			st.nextAt = time.Time{}
		}
	}
}

func (a *App) applyDrainResult(states map[string]*pendingRetryState, res pendingDrainResult) {
	st := states[res.agentID]
	if st == nil {
		return
	}
	st.inFlight = false
	recheck := st.recheck
	st.recheck = false
	kick := st.kickPending
	st.kickPending = false
	if !res.remaining && !recheck {
		delete(states, res.agentID)
		return
	}
	if kick {
		st.failures = 0
		st.nextAt = time.Time{}
		return
	}
	if !res.remaining {
		// A new pending row was recorded while the drain was in flight (after
		// it released the per-agent lock); recheck promptly. If there are no
		// rows any more the launch pass drops the state.
		st.nextAt = time.Time{}
		return
	}
	st.failures++
	st.nextAt = time.Now().Add(a.pendingRetryDelay(st.failures))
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

// pendingDeliveryTargetReady gates wire sends: in node mode the agent's node
// must have a live connection. Terminal agents bypass the gate so replay can
// finalise their rows as failed without sending or waking anything.
func (a *App) pendingDeliveryTargetReady(ctx context.Context, agentID string) bool {
	if !a.nodeExecution || a.broker == nil {
		return true
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return true
	}
	switch agent.Status {
	case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
		return true
	}
	if agent.NodeID != "" {
		return a.IsNodeConnected(agent.NodeID)
	}
	node, nerr := a.resolveNodeForAgent(ctx, agent)
	if nerr != nil {
		return false
	}
	return a.IsNodeConnected(node.ID)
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
		if outcome := a.processReplayRowLocked(ctx, row, lastApplied); outcome == replayDeferred {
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
	states := map[string]*pendingRetryState{}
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
		a.mergePendingSignals(states)
		// Apply any completed drains before launching new work.
		for {
			done := false
			select {
			case res := <-results:
				a.applyDrainResult(states, res)
			default:
				done = true
			}
			if done {
				break
			}
		}

		now := time.Now()
		for id, st := range states {
			if st.inFlight {
				continue
			}
			if !st.nextAt.IsZero() && st.nextAt.After(now) {
				continue
			}
			if !a.hasPendingDeliveries(ctx, id) {
				delete(states, id)
				continue
			}
			if !a.pendingDeliveryTargetReady(ctx, id) {
				// No drain will run while the node is unreachable, so enforce
				// the retry budget here (best effort, non-blocking lock).
				a.deadLetterExpiredPending(ctx, id)
				st.failures++
				st.nextAt = now.Add(a.pendingRetryDelay(st.failures))
				continue
			}
			st.inFlight = true
			st.nextAt = time.Time{}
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
		var earliest time.Time
		for _, st := range states {
			if st.inFlight || st.nextAt.IsZero() {
				continue
			}
			if earliest.IsZero() || st.nextAt.Before(earliest) {
				earliest = st.nextAt
			}
		}
		if !earliest.IsZero() {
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
			a.applyDrainResult(states, res)
		case <-timerC:
			// Timer fired: the loop top launches due drains.
		}
	}
}
