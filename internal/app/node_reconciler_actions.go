package app

import (
	"context"
	"sync"
	"time"
)

// Reconciler background actions (CODE-07): the reconciliation sweep must never
// block on a single slow node/agent action (node ping send, wake/spawn, or
// cancel ack wait). Each action runs in its own bounded goroutine:
//   - per-target dedupe: at most one in-flight action per key ("node:<id>" or
//     "agent:<id>"), so the same target is never acted on concurrently and a
//     slow action does not pile up duplicates on later ticks;
//   - bounded concurrency: a semaphore caps the total number of in-flight
//     actions; a saturated sweep skips the action and lets the next tick retry;
//   - per-action timeout: the child context bounds the network/command wait;
//   - shutdown: actions derive from the reconciler context (cancelled on
//     Shutdown) and App.Shutdown waits for them after the loop exits.
//
// Duration/concurrency knobs are package vars so tests can shrink them.
var (
	reconcilerActionTimeoutProbe  = nodePingSendTimeout
	reconcilerActionTimeoutCancel = nodeControlAckTimeout + 5*time.Second
	reconcilerActionTimeoutWake   = nodeStartAckTimeout + 10*time.Second

	reconcilerMaxConcurrentActions = 8
)

type reconcilerActionRunner struct {
	mu       sync.Mutex
	inflight map[string]bool
	sem      chan struct{}
	semCap   int
	wg       sync.WaitGroup
}

func newReconcilerActionRunner() *reconcilerActionRunner {
	return &reconcilerActionRunner{inflight: map[string]bool{}}
}

func (r *reconcilerActionRunner) ensureSemLocked() chan struct{} {
	cap := reconcilerMaxConcurrentActions
	if cap <= 0 {
		cap = 1
	}
	if r.sem == nil || r.semCap != cap {
		r.sem = make(chan struct{}, cap)
		r.semCap = cap
	}
	return r.sem
}

// wait blocks until every in-flight action finishes.
func (r *reconcilerActionRunner) wait() {
	r.wg.Wait()
}

func (r *reconcilerActionRunner) inFlight(key string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inflight[key]
}

// launchReconcilerAction starts run asynchronously when key has no in-flight
// action and a concurrency slot is free. beforeStart (optional) runs while the
// slot is already reserved and before the goroutine starts, so callers can
// reserve synchronous bookkeeping (e.g. LastAttempt) without racing another
// tick. It returns false when the action was skipped (deduped or saturated);
// the caller's next reconciliation tick retries.
func (a *App) launchReconcilerAction(parent context.Context, key string, timeout time.Duration, beforeStart func(), run func(context.Context)) bool {
	if a == nil || a.reconcilerActions == nil || run == nil {
		return false
	}
	r := a.reconcilerActions
	r.mu.Lock()
	if r.inflight[key] {
		r.mu.Unlock()
		return false
	}
	sem := r.ensureSemLocked()
	select {
	case sem <- struct{}{}:
	default:
		r.mu.Unlock()
		return false
	}
	r.inflight[key] = true
	if beforeStart != nil {
		beforeStart()
	}
	r.wg.Add(1)
	r.mu.Unlock()

	go func() {
		defer func() {
			r.mu.Lock()
			delete(r.inflight, key)
			r.mu.Unlock()
			<-sem
			r.wg.Done()
		}()
		if parent == nil {
			parent = context.Background()
		}
		actx := parent
		var cancel context.CancelFunc
		if timeout > 0 {
			actx, cancel = context.WithTimeout(parent, timeout)
			defer cancel()
		}
		run(actx)
	}()
	return true
}

// waitReconcilerActions waits for in-flight reconciler actions until ctx is
// done. It reports whether all actions finished. Used by tests and Shutdown.
func (a *App) waitReconcilerActions(ctx context.Context) bool {
	if a == nil || a.reconcilerActions == nil {
		return true
	}
	done := make(chan struct{})
	go func() {
		a.reconcilerActions.wait()
		close(done)
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
