package app

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
)

// DeliveryCoordinator owns the in-memory delivery coordination state:
//
//   - per-agent delivery serialization locks (live batches, replay and
//     backlog sends for the same agent never overlap; different agents do not
//     block each other);
//   - the bounded site-change / node-revoke cancellation marker table (TTL
//     10 minutes, max 4096 entries, oldest evicted first);
//   - the retry-budget policy (error class, attempts/age limits, requeue
//     anchor);
//   - the in-flight room set (rooms whose delivery envelope is currently
//     being handed to a runtime agent);
//   - the pending-delivery auto-drain scheduling state: pending/kick signal
//     sets and the per-agent retry state (failures, next attempt, in-flight
//     flag, pending recheck/kick, exponential backoff policy).
//
// Persistent delivery rows and wire sends stay in the App/store/replay paths;
// this module is the single owner of the in-memory state and pure policy above
// so it can be unit-tested without SQLite or a runtime.
type deliveryCoordinator struct {
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex

	cancelMu  sync.Mutex
	cancelled map[string]deliveryCancelMarker

	budgetCfg deliveryBudgetConfig

	// inflight tracks rooms whose delivery envelope is currently being handed
	// to the runtime; agents may call room_say during that turn even though the
	// cursor catch-up is persisted right after Send returns.
	inflightMu sync.Mutex
	inflight   map[string]map[string]bool

	// Auto-drain scheduler state. pendingTracked/pendingKicked are signal sets
	// filled by notePendingDelivery/kickPendingDrain and drained by the loop via
	// mergePendingSignals; pendingStates is the per-agent retry state owned by
	// the single auto-drain loop goroutine. pendingMu guards all three.
	pendingMu      sync.Mutex
	pendingTracked map[string]bool
	pendingKicked  map[string]bool
	pendingStates  map[string]*pendingRetryState
	pendingBase    time.Duration
	pendingMax     time.Duration
}

// deliveryCancelMarker records why a row was cancelled by a site change /
// node revoke. It is kept briefly so an in-flight send's late result is still
// recognised as cancelled; entries expire after deliveryCancelMarkerTTL and
// the map is capped at deliveryCancelMarkerMax entries (oldest evicted first).
type deliveryCancelMarker struct {
	at           time.Time
	failureClass string
	reason       string
}

const (
	deliveryCancelMarkerTTL = 10 * time.Minute
	deliveryCancelMarkerMax = 4096
)

// Delivery retry budgets (F2 I1/I4, req_20261220T034101_2ece041d).
//
// A pending/dispatched row is retried by the auto-drain with exponential
// backoff. Without a budget it could stay pending forever (node never comes
// back, runtime keeps rejecting). The budget bounds that: once attempts or age
// cross the class limit the row is dead-lettered (failed + abandoned), which is
// visible and manually requeueable. Transport-class failures get a much longer
// budget than backpressure: a busy runtime usually frees capacity in seconds,
// while a node may legitimately be offline for hours.
const (
	defaultBackpressureMaxAttempts = 20
	defaultBackpressureMaxAge      = 10 * time.Minute
	defaultTransportMaxAttempts    = 60
	defaultTransportMaxAge         = 24 * time.Hour
)

type deliveryRetryClass string

const (
	deliveryRetryBackpressure deliveryRetryClass = "backpressure"
	deliveryRetryTransport    deliveryRetryClass = "transport"
)

// deliveryRetryClassFor classifies a pending row from the code of its last
// error ("CODE: message", shared.Error's format). Unknown errors are treated as
// transport so they get the longer, safer budget.
func deliveryRetryClassFor(lastError string) deliveryRetryClass {
	code := strings.ToUpper(strings.TrimSpace(lastError))
	if i := strings.IndexByte(code, ':'); i >= 0 {
		code = strings.TrimSpace(code[:i])
	}
	switch code {
	case "QUEUE_FULL", "BUSY", "RATE_LIMITED", "TURN_TIMEOUT":
		return deliveryRetryBackpressure
	}
	return deliveryRetryTransport
}

type deliveryBudgetConfig struct {
	backpressureMaxAttempts int
	backpressureMaxAge      time.Duration
	transportMaxAttempts    int
	transportMaxAge         time.Duration

	// pendingRetryBase / pendingRetryMax bound the auto-drain exponential
	// backoff; zero values fall back to the defaults.
	pendingRetryBase time.Duration
	pendingRetryMax  time.Duration
}

func newDeliveryCoordinator(cfg deliveryBudgetConfig) *deliveryCoordinator {
	return &deliveryCoordinator{
		locks:          map[string]*sync.Mutex{},
		cancelled:      map[string]deliveryCancelMarker{},
		budgetCfg:      cfg,
		inflight:       map[string]map[string]bool{},
		pendingTracked: map[string]bool{},
		pendingKicked:  map[string]bool{},
		pendingStates:  map[string]*pendingRetryState{},
		pendingBase:    cfg.pendingRetryBase,
		pendingMax:     cfg.pendingRetryMax,
	}
}

// deliveryCoordinator returns the App's coordinator, lazily creating a
// default-configured one for bare App values (unit tests) that did not go
// through New.
func (a *App) deliveryCoordinator() *deliveryCoordinator {
	a.deliveryCoordOnce.Do(func() {
		if a.deliveryCoord == nil {
			a.deliveryCoord = newDeliveryCoordinator(deliveryBudgetConfig{})
		}
	})
	return a.deliveryCoord
}

// ----- per-agent delivery serialization -----

// lockFor returns the per-agent delivery mutex, creating it lazily.
func (c *deliveryCoordinator) lockFor(agentID string) *sync.Mutex {
	c.locksMu.Lock()
	defer c.locksMu.Unlock()
	if c.locks == nil {
		c.locks = map[string]*sync.Mutex{}
	}
	mu := c.locks[agentID]
	if mu == nil {
		mu = &sync.Mutex{}
		c.locks[agentID] = mu
	}
	return mu
}

// lockAgent acquires the per-agent delivery lock and returns its unlock func.
func (c *deliveryCoordinator) lockAgent(agentID string) func() {
	mu := c.lockFor(agentID)
	mu.Lock()
	return mu.Unlock
}

// tryLockAgent acquires the per-agent delivery lock without blocking. It is
// used by best-effort background sweeps that must never wait behind a live
// send.
func (c *deliveryCoordinator) tryLockAgent(agentID string) (func(), bool) {
	mu := c.lockFor(agentID)
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

// ----- site-change / node-revoke cancellation markers -----

// mark records why id was cancelled at now, prunes expired entries first, and
// evicts the oldest entries if the table exceeds its cap.
func (c *deliveryCoordinator) mark(id, failureClass, reason string, now time.Time) {
	c.cancelMu.Lock()
	defer c.cancelMu.Unlock()
	if c.cancelled == nil {
		c.cancelled = map[string]deliveryCancelMarker{}
	}
	c.pruneLocked(now)
	c.cancelled[id] = deliveryCancelMarker{at: now, failureClass: failureClass, reason: reason}
	c.evictLocked()
}

// marker returns the unexpired cancellation marker for id.
func (c *deliveryCoordinator) marker(id string, now time.Time) (deliveryCancelMarker, bool) {
	c.cancelMu.Lock()
	defer c.cancelMu.Unlock()
	m, ok := c.cancelled[id]
	if !ok {
		return deliveryCancelMarker{}, false
	}
	if now.Sub(m.at) >= deliveryCancelMarkerTTL {
		delete(c.cancelled, id)
		return deliveryCancelMarker{}, false
	}
	return m, true
}

func (c *deliveryCoordinator) isCancelled(id string, now time.Time) bool {
	_, ok := c.marker(id, now)
	return ok
}

func (c *deliveryCoordinator) clear(id string) {
	c.cancelMu.Lock()
	delete(c.cancelled, id)
	c.cancelMu.Unlock()
}

// prune drops expired markers (now may be in the future in tests to exercise
// TTL without sleeping).
func (c *deliveryCoordinator) prune(now time.Time) {
	c.cancelMu.Lock()
	c.pruneLocked(now)
	c.cancelMu.Unlock()
}

func (c *deliveryCoordinator) pruneLocked(now time.Time) {
	for id, m := range c.cancelled {
		if now.Sub(m.at) >= deliveryCancelMarkerTTL {
			delete(c.cancelled, id)
		}
	}
}

// evict enforces the marker table cap, dropping the oldest entries first.
func (c *deliveryCoordinator) evict() {
	c.cancelMu.Lock()
	c.evictLocked()
	c.cancelMu.Unlock()
}

func (c *deliveryCoordinator) evictLocked() {
	for len(c.cancelled) > deliveryCancelMarkerMax {
		oldestID := ""
		var oldest time.Time
		for id, m := range c.cancelled {
			if oldestID == "" || m.at.Before(oldest) {
				oldestID, oldest = id, m.at
			}
		}
		if oldestID == "" {
			return
		}
		delete(c.cancelled, oldestID)
	}
}

// count is a diagnostic/test probe for marker table size.
func (c *deliveryCoordinator) count() int {
	c.cancelMu.Lock()
	defer c.cancelMu.Unlock()
	return len(c.cancelled)
}

// ----- retry budget policy -----

// budget returns the effective (maxAttempts, maxAge) for a class.
func (c *deliveryCoordinator) budget(class deliveryRetryClass) (int, time.Duration) {
	if class == deliveryRetryBackpressure {
		attempts, age := c.budgetCfg.backpressureMaxAttempts, c.budgetCfg.backpressureMaxAge
		if attempts <= 0 {
			attempts = defaultBackpressureMaxAttempts
		}
		if age <= 0 {
			age = defaultBackpressureMaxAge
		}
		return attempts, age
	}
	attempts, age := c.budgetCfg.transportMaxAttempts, c.budgetCfg.transportMaxAge
	if attempts <= 0 {
		attempts = defaultTransportMaxAttempts
	}
	if age <= 0 {
		age = defaultTransportMaxAge
	}
	return attempts, age
}

// budgetExhausted reports whether a pending row used up its budget, with a
// human-readable reason for the dead-letter audit.
func (c *deliveryCoordinator) budgetExhausted(row shared.Delivery, now time.Time) (bool, string) {
	class := deliveryRetryClassFor(row.LastError)
	maxAttempts, maxAge := c.budget(class)
	if maxAttempts > 0 && row.Attempts >= maxAttempts {
		return true, fmt.Sprintf("retry budget exhausted: attempts=%d >= %d (class %s, last error %q)",
			row.Attempts, maxAttempts, class, row.LastError)
	}
	if maxAge > 0 {
		if anchor, ok := deliveryBudgetAnchor(row); ok {
			if age := now.Sub(anchor); age >= maxAge {
				return true, fmt.Sprintf("retry budget exhausted: age=%s >= %s (class %s, attempts=%d, last error %q)",
					age.Round(time.Second), maxAge, class, row.Attempts, row.LastError)
			}
		}
	}
	return false, ""
}

// deliveryBudgetAnchor returns the start of the age-based retry budget:
// max(created_at, requeued_at). Manual requeue grants a fresh bounded budget
// while preserving the original created_at; rows never requeued (NULL/empty
// requeued_at) keep using created_at.
func deliveryBudgetAnchor(row shared.Delivery) (time.Time, bool) {
	var anchor time.Time
	if raw := strings.TrimSpace(row.RequeuedAt); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			anchor = t
		}
	}
	if raw := strings.TrimSpace(row.CreatedAt); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			if anchor.IsZero() || t.After(anchor) {
				anchor = t
			}
		}
	}
	return anchor, !anchor.IsZero()
}

// ----- in-flight rooms -----

// setInflight marks rooms as being delivered to agentID right now.
func (c *deliveryCoordinator) setInflight(agentID string, rooms ...string) {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	if c.inflight == nil {
		c.inflight = map[string]map[string]bool{}
	}
	set := c.inflight[agentID]
	if set == nil {
		set = map[string]bool{}
		c.inflight[agentID] = set
	}
	for _, roomID := range rooms {
		if roomID != "" {
			set[roomID] = true
		}
	}
}

// clearInflight forgets every in-flight room for agentID.
func (c *deliveryCoordinator) clearInflight(agentID string) {
	c.inflightMu.Lock()
	delete(c.inflight, agentID)
	c.inflightMu.Unlock()
}

// isInflight reports whether roomID is currently in flight for agentID.
func (c *deliveryCoordinator) isInflight(agentID, roomID string) bool {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	return c.inflight[agentID][roomID]
}

// hasInflight reports whether any room is currently in flight for agentID.
func (c *deliveryCoordinator) hasInflight(agentID string) bool {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	return len(c.inflight[agentID]) > 0
}

// ----- pending-delivery auto-drain scheduling state -----

const (
	defaultPendingRetryBase = 500 * time.Millisecond
	defaultPendingRetryMax  = 30 * time.Second
)

// pendingRetryState is the auto-drain scheduler state for one agent. The
// single auto-drain loop goroutine is the only writer; pendingMu guards it so
// signal enqueueing and tests can touch it safely.
type pendingRetryState struct {
	failures    int
	nextAt      time.Time
	inFlight    bool
	kickPending bool // fresh capacity event arrived while a drain was in flight
	recheck     bool // a pending note arrived while a drain was in flight
}

// pendingDrainResult reports the outcome of one drain goroutine back to the
// auto-drain loop.
type pendingDrainResult struct {
	agentID   string
	remaining bool
}

// notePendingDelivery records that agentID has pending rows to retry after a
// transport-class failure (or new rows persisted behind an older pending one).
// It only sets the signal; the auto-drain loop folds it into the agent state on
// its next pass via mergePendingSignals.
func (c *deliveryCoordinator) notePendingDelivery(agentID string) {
	c.pendingMu.Lock()
	if c.pendingTracked == nil {
		c.pendingTracked = map[string]bool{}
	}
	c.pendingTracked[agentID] = true
	c.pendingMu.Unlock()
}

// kickPendingDrain records that runtime capacity just freed for agentID so the
// auto-drain loop rechecks it promptly and resets its backoff.
func (c *deliveryCoordinator) kickPendingDrain(agentID string) {
	c.pendingMu.Lock()
	if c.pendingKicked == nil {
		c.pendingKicked = map[string]bool{}
	}
	c.pendingKicked[agentID] = true
	c.pendingMu.Unlock()
}

// pendingRetryDelay returns base * 2^(failures-1), bounded to max.
func (c *deliveryCoordinator) pendingRetryDelay(failures int) time.Duration {
	base := c.pendingBase
	if base <= 0 {
		base = defaultPendingRetryBase
	}
	max := c.pendingMax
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

// mergePendingSignals folds the pending/kick signal sets into the per-agent
// states map as of now.
func (c *deliveryCoordinator) mergePendingSignals(now time.Time) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	tracked := c.pendingTracked
	kicked := c.pendingKicked
	c.pendingTracked = map[string]bool{}
	c.pendingKicked = map[string]bool{}
	if len(tracked) == 0 && len(kicked) == 0 {
		return
	}
	if c.pendingStates == nil {
		c.pendingStates = map[string]*pendingRetryState{}
	}
	for id := range tracked {
		st := c.pendingStates[id]
		if st == nil {
			c.pendingStates[id] = &pendingRetryState{failures: 1, nextAt: now.Add(c.pendingRetryDelay(1))}
			continue
		}
		if st.inFlight {
			st.recheck = true
		}
	}
	for id := range kicked {
		st := c.pendingStates[id]
		if st == nil {
			st = &pendingRetryState{}
			c.pendingStates[id] = st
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

// applyDrainResult folds one finished drain outcome into the agent's state as
// of now.
func (c *deliveryCoordinator) applyDrainResult(res pendingDrainResult, now time.Time) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	st := c.pendingStates[res.agentID]
	if st == nil {
		return
	}
	st.inFlight = false
	recheck := st.recheck
	st.recheck = false
	kick := st.kickPending
	st.kickPending = false
	if !res.remaining && !recheck {
		delete(c.pendingStates, res.agentID)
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
	st.nextAt = now.Add(c.pendingRetryDelay(st.failures))
}

// pendingDrainDue lists agents whose state is not in flight and whose retry
// time is due at now (a zero nextAt means immediately due).
func (c *deliveryCoordinator) pendingDrainDue(now time.Time) []string {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	var due []string
	for id, st := range c.pendingStates {
		if st.inFlight {
			continue
		}
		if !st.nextAt.IsZero() && st.nextAt.After(now) {
			continue
		}
		due = append(due, id)
	}
	return due
}

// dropPendingState forgets agentID's scheduler state (no pending rows left).
func (c *deliveryCoordinator) dropPendingState(agentID string) {
	c.pendingMu.Lock()
	delete(c.pendingStates, agentID)
	c.pendingMu.Unlock()
}

// deferPendingDrain reschedules agentID after its target was not ready: bump
// the failure count and back off from now.
func (c *deliveryCoordinator) deferPendingDrain(agentID string, now time.Time) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	st := c.pendingStates[agentID]
	if st == nil {
		return
	}
	st.failures++
	st.nextAt = now.Add(c.pendingRetryDelay(st.failures))
}

// beginPendingDrain marks agentID's state in flight if it is still present and
// due at now.
func (c *deliveryCoordinator) beginPendingDrain(agentID string, now time.Time) bool {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	st := c.pendingStates[agentID]
	if st == nil || st.inFlight {
		return false
	}
	if !st.nextAt.IsZero() && st.nextAt.After(now) {
		return false
	}
	st.inFlight = true
	st.nextAt = time.Time{}
	return true
}

// nextPendingWakeup returns the earliest scheduled retry time among states
// waiting on their timer, or the zero time when none is waiting.
func (c *deliveryCoordinator) nextPendingWakeup() time.Time {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	var earliest time.Time
	for _, st := range c.pendingStates {
		if st.inFlight || st.nextAt.IsZero() {
			continue
		}
		if earliest.IsZero() || st.nextAt.Before(earliest) {
			earliest = st.nextAt
		}
	}
	return earliest
}

// pendingState returns a copy of agentID's scheduler state (test probe).
func (c *deliveryCoordinator) pendingState(agentID string) (pendingRetryState, bool) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	st := c.pendingStates[agentID]
	if st == nil {
		return pendingRetryState{}, false
	}
	return *st, true
}
