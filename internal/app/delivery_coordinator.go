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
//     anchor).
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
}

func newDeliveryCoordinator(cfg deliveryBudgetConfig) *deliveryCoordinator {
	return &deliveryCoordinator{
		locks:     map[string]*sync.Mutex{},
		cancelled: map[string]deliveryCancelMarker{},
		budgetCfg: cfg,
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
