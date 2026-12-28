package app

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestDeliveryCoordinatorLockSerializesSameAgentOnly(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})

	unlockA := c.lockAgent("agent-a")
	acquired := make(chan struct{})
	go func() {
		unlock := c.lockAgent("agent-a")
		close(acquired)
		unlock()
	}()
	select {
	case <-acquired:
		t.Fatal("second lock for the same agent acquired while first was held")
	case <-time.After(20 * time.Millisecond):
	}

	// A different agent must not block behind agent-a.
	otherDone := make(chan struct{})
	go func() {
		unlock := c.lockAgent("agent-b")
		close(otherDone)
		unlock()
	}()
	select {
	case <-otherDone:
	case <-time.After(time.Second):
		t.Fatal("different agent blocked on another agent's delivery lock")
	}

	unlockA()
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("same agent lock was not released after unlock")
	}
}

func TestDeliveryCoordinatorTryLock(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})

	unlockA, ok := c.tryLockAgent("agent-a")
	if !ok {
		t.Fatal("tryLock on free agent failed")
	}
	if _, ok := c.tryLockAgent("agent-a"); ok {
		t.Fatal("tryLock succeeded while the agent lock was held")
	}
	unlockB, ok := c.tryLockAgent("agent-b")
	if !ok {
		t.Fatal("tryLock on a different agent failed while agent-a was held")
	}
	unlockB()

	unlockA()
	unlockAgain, ok := c.tryLockAgent("agent-a")
	if !ok {
		t.Fatal("tryLock failed after the lock was released")
	}
	unlockAgain()
}

func TestDeliveryCoordinatorCancelMarkerLifecycle(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	c.mark("dlv-1", "deferred", "site changed", t0)
	if c.count() != 1 {
		t.Fatalf("marker count = %d, want 1", c.count())
	}
	if !c.isCancelled("dlv-1", t0.Add(time.Minute)) {
		t.Fatal("fresh marker not reported as cancelled")
	}
	m, ok := c.marker("dlv-1", t0.Add(2*time.Minute))
	if !ok {
		t.Fatal("fresh marker not found")
	}
	if m.failureClass != "deferred" || m.reason != "site changed" {
		t.Fatalf("marker = %+v, want class/reason preserved", m)
	}

	// Consuming (clearing) the marker makes it disappear.
	c.clear("dlv-1")
	if _, ok := c.marker("dlv-1", t0.Add(2*time.Minute)); ok {
		t.Fatal("cleared marker still present")
	}
	if c.count() != 0 {
		t.Fatalf("marker count after clear = %d, want 0", c.count())
	}
	c.clear("missing") // idempotent
}

func TestDeliveryCoordinatorCancelMarkerTTL(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	c.mark("dlv-fresh", "deferred", "site changed", t0)
	c.mark("dlv-old", "deferred", "node revoked", t0.Add(-deliveryCancelMarkerTTL))
	if _, ok := c.marker("dlv-fresh", t0.Add(deliveryCancelMarkerTTL-time.Nanosecond)); !ok {
		t.Fatal("marker expired before TTL")
	}
	if _, ok := c.marker("dlv-old", t0); ok {
		t.Fatal("aged marker still visible at TTL boundary")
	}
	if _, ok := c.marker("dlv-fresh", t0.Add(deliveryCancelMarkerTTL)); ok {
		t.Fatal("marker still alive at TTL boundary")
	}
	if c.count() != 0 {
		t.Fatalf("expired markers not dropped on read: count = %d", c.count())
	}

	// Explicit prune drops everything expired relative to now.
	c.mark("dlv-a", "deferred", "site changed", t0)
	c.mark("dlv-b", "deferred", "site changed", t0.Add(5*time.Minute))
	c.prune(t0.Add(deliveryCancelMarkerTTL + time.Second))
	if c.count() != 1 {
		t.Fatalf("marker count after prune = %d, want 1", c.count())
	}
	if c.isCancelled("dlv-a", t0.Add(5*time.Minute)) {
		t.Fatal("pruned marker still reported as cancelled")
	}
	if !c.isCancelled("dlv-b", t0.Add(5*time.Minute)) {
		t.Fatal("unexpired marker dropped by prune")
	}
}

func TestDeliveryCoordinatorCancelMarkerCapEvictsOldest(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	for i := 0; i < deliveryCancelMarkerMax+64; i++ {
		c.mark(fmt.Sprintf("dlv-cap-%d", i), "deferred", "site changed",
			t0.Add(time.Duration(i)*time.Millisecond))
	}
	if got := c.count(); got != deliveryCancelMarkerMax {
		t.Fatalf("marker count = %d, want cap %d", got, deliveryCancelMarkerMax)
	}
	now := t0.Add(time.Duration(deliveryCancelMarkerMax+63) * time.Millisecond)
	if c.isCancelled("dlv-cap-0", now) {
		t.Fatal("oldest marker was not evicted")
	}
	if c.isCancelled("dlv-cap-63", now) {
		t.Fatal("oldest marker within evicted prefix was not evicted")
	}
	if !c.isCancelled(fmt.Sprintf("dlv-cap-%d", deliveryCancelMarkerMax+63), now) {
		t.Fatal("newest marker was evicted")
	}
	c.evict()
	if got := c.count(); got > deliveryCancelMarkerMax {
		t.Fatalf("marker count after explicit evict = %d > cap %d", got, deliveryCancelMarkerMax)
	}
}

func TestDeliveryCoordinatorCancelMarkerRepeatedMarkRefreshesTime(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	c.mark("dlv-1", "deferred", "first", t0)
	c.mark("dlv-1", "deferred", "second", t0.Add(5*time.Minute))
	if c.count() != 1 {
		t.Fatalf("repeated mark count = %d, want 1", c.count())
	}
	// 7 minutes after the second mark is still inside the 10 minute TTL.
	m, ok := c.marker("dlv-1", t0.Add(12*time.Minute))
	if !ok {
		t.Fatal("refreshed marker expired too early")
	}
	if m.reason != "second" {
		t.Fatalf("marker reason = %q, want second", m.reason)
	}
	if _, ok := c.marker("dlv-1", t0.Add(15*time.Minute)); ok {
		t.Fatal("marker did not expire 10 minutes after the refreshed mark")
	}
}

func TestDeliveryCoordinatorRetryClass(t *testing.T) {
	cases := []struct {
		lastError string
		want      deliveryRetryClass
	}{
		{"QUEUE_FULL: queue is full", deliveryRetryBackpressure},
		{"BUSY: runtime busy", deliveryRetryBackpressure},
		{"RATE_LIMITED: slow down", deliveryRetryBackpressure},
		{"TURN_TIMEOUT: opencode turn did not finish", deliveryRetryBackpressure},
		{"queue_full: lower case", deliveryRetryBackpressure},
		{"  BUSY  ", deliveryRetryBackpressure},
		{"NODE_OFFLINE: node disconnected", deliveryRetryTransport},
		{"NODE_ACK_TIMEOUT: ack timed out", deliveryRetryTransport},
		{"AGENT_NOT_RUNNING: not running", deliveryRetryTransport},
		{"RUNTIME_EXIT: process gone", deliveryRetryTransport},
		{"", deliveryRetryTransport},
		{"plain error", deliveryRetryTransport},
	}
	for _, tc := range cases {
		if got := deliveryRetryClassFor(tc.lastError); got != tc.want {
			t.Errorf("deliveryRetryClassFor(%q) = %q, want %q", tc.lastError, got, tc.want)
		}
	}
}

func TestDeliveryCoordinatorBudgetExhaustion(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	c := newDeliveryCoordinator(deliveryBudgetConfig{
		backpressureMaxAttempts: 2,
		backpressureMaxAge:      10 * time.Minute,
		transportMaxAttempts:    5,
		transportMaxAge:         time.Hour,
	})
	base := shared.Delivery{CreatedAt: now.Format(time.RFC3339)}

	backpressure := base
	backpressure.LastError = "QUEUE_FULL: full"
	backpressure.Attempts = 1
	if exhausted, reason := c.budgetExhausted(backpressure, now); exhausted {
		t.Fatalf("backpressure at 1 attempt exhausted early: %s", reason)
	}
	backpressure.Attempts = 2
	if exhausted, _ := c.budgetExhausted(backpressure, now); !exhausted {
		t.Fatal("backpressure at attempt limit not exhausted")
	}

	backpressureAge := shared.Delivery{
		LastError: "TURN_TIMEOUT: turn stuck",
		CreatedAt: now.Add(-10 * time.Minute).Format(time.RFC3339),
	}
	if exhausted, _ := c.budgetExhausted(backpressureAge, now); !exhausted {
		t.Fatal("backpressure at age limit not exhausted")
	}
	backpressureAge.CreatedAt = now.Add(-10*time.Minute + time.Second).Format(time.RFC3339)
	if exhausted, reason := c.budgetExhausted(backpressureAge, now); exhausted {
		t.Fatalf("backpressure below age limit exhausted: %s", reason)
	}

	transport := base
	transport.LastError = "NODE_OFFLINE: offline"
	transport.Attempts = 4
	if exhausted, reason := c.budgetExhausted(transport, now); exhausted {
		t.Fatalf("transport at 4 attempts exhausted early: %s", reason)
	}
	transport.Attempts = 5
	if exhausted, _ := c.budgetExhausted(transport, now); !exhausted {
		t.Fatal("transport at attempt limit not exhausted")
	}

	transportOld := shared.Delivery{
		LastError: "NODE_OFFLINE: offline",
		CreatedAt: now.Add(-time.Hour).Format(time.RFC3339),
	}
	if exhausted, _ := c.budgetExhausted(transportOld, now); !exhausted {
		t.Fatal("transport at age limit not exhausted")
	}
	transportOld.CreatedAt = now.Add(-time.Hour + time.Second).Format(time.RFC3339)
	if exhausted, reason := c.budgetExhausted(transportOld, now); exhausted {
		t.Fatalf("transport below age limit exhausted: %s", reason)
	}
}

func TestDeliveryCoordinatorBudgetAnchorUsesMaxOfCreatedAndRequeued(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	c := newDeliveryCoordinator(deliveryBudgetConfig{
		transportMaxAttempts: 100,
		transportMaxAge:      time.Hour,
	})

	// Old created_at + recent requeued_at: the fresh requeue window wins.
	recentRequeue := shared.Delivery{
		LastError:  "NODE_OFFLINE: offline",
		CreatedAt:  now.Add(-2 * time.Hour).Format(time.RFC3339),
		RequeuedAt: now.Add(-30 * time.Minute).Format(time.RFC3339),
	}
	if exhausted, reason := c.budgetExhausted(recentRequeue, now); exhausted {
		t.Fatalf("recently requeued row exhausted: %s", reason)
	}

	// Requeued_at older than created_at (clock skew): max picks created_at.
	olderRequeue := shared.Delivery{
		LastError:  "NODE_OFFLINE: offline",
		CreatedAt:  now.Add(-30 * time.Minute).Format(time.RFC3339),
		RequeuedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
	}
	if exhausted, reason := c.budgetExhausted(olderRequeue, now); exhausted {
		t.Fatalf("anchor did not use max(created_at, requeued_at): %s", reason)
	}

	// A requeue window is still bounded: one hour after requeue it expires.
	staleRequeue := shared.Delivery{
		LastError:  "NODE_OFFLINE: offline",
		CreatedAt:  now.Add(-3 * time.Hour).Format(time.RFC3339),
		RequeuedAt: now.Add(-time.Hour).Format(time.RFC3339),
	}
	if exhausted, _ := c.budgetExhausted(staleRequeue, now); !exhausted {
		t.Fatal("row requeued at the age limit not exhausted")
	}
}

func TestDeliveryCoordinatorBudgetDefaults(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for _, cfg := range []deliveryBudgetConfig{
		{},
		{
			backpressureMaxAttempts: -1,
			backpressureMaxAge:      -time.Second,
			transportMaxAttempts:    -1,
			transportMaxAge:         -time.Second,
		},
	} {
		c := newDeliveryCoordinator(cfg)
		attempts, age := c.budget(deliveryRetryBackpressure)
		if attempts != defaultBackpressureMaxAttempts || age != defaultBackpressureMaxAge {
			t.Fatalf("backpressure defaults = (%d, %s), want (%d, %s)",
				attempts, age, defaultBackpressureMaxAttempts, defaultBackpressureMaxAge)
		}
		attempts, age = c.budget(deliveryRetryTransport)
		if attempts != defaultTransportMaxAttempts || age != defaultTransportMaxAge {
			t.Fatalf("transport defaults = (%d, %s), want (%d, %s)",
				attempts, age, defaultTransportMaxAttempts, defaultTransportMaxAge)
		}

		bpAttempts := shared.Delivery{
			LastError: "QUEUE_FULL: full",
			Attempts:  defaultBackpressureMaxAttempts - 1,
			CreatedAt: now.Format(time.RFC3339),
		}
		if exhausted, reason := c.budgetExhausted(bpAttempts, now); exhausted {
			t.Fatalf("default backpressure attempts exhausted early: %s", reason)
		}
		bpAttempts.Attempts = defaultBackpressureMaxAttempts
		if exhausted, _ := c.budgetExhausted(bpAttempts, now); !exhausted {
			t.Fatal("default backpressure attempt limit not exhausted")
		}
		bpAge := shared.Delivery{
			LastError: "BUSY: busy",
			CreatedAt: now.Add(-defaultBackpressureMaxAge).Format(time.RFC3339),
		}
		if exhausted, _ := c.budgetExhausted(bpAge, now); !exhausted {
			t.Fatal("default backpressure age limit not exhausted")
		}
		trAttempts := shared.Delivery{
			LastError: "NODE_OFFLINE: offline",
			Attempts:  defaultTransportMaxAttempts - 1,
			CreatedAt: now.Format(time.RFC3339),
		}
		if exhausted, reason := c.budgetExhausted(trAttempts, now); exhausted {
			t.Fatalf("default transport attempts exhausted early: %s", reason)
		}
		trAttempts.Attempts = defaultTransportMaxAttempts
		if exhausted, _ := c.budgetExhausted(trAttempts, now); !exhausted {
			t.Fatal("default transport attempt limit not exhausted")
		}
		trAge := shared.Delivery{
			LastError: "NODE_OFFLINE: offline",
			CreatedAt: now.Add(-defaultTransportMaxAge).Format(time.RFC3339),
		}
		if exhausted, _ := c.budgetExhausted(trAge, now); !exhausted {
			t.Fatal("default transport age limit not exhausted")
		}
	}
}

func TestDeliveryCoordinatorConcurrentAccess(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				id := fmt.Sprintf("dlv-%d", i%16)
				now := time.Now()
				c.mark(id, "deferred", "race", now)
				c.marker(id, now)
				c.isCancelled(id, now)
				c.count()
				c.evict()
				if i%3 == 0 {
					c.prune(now.Add(deliveryCancelMarkerTTL + time.Second))
				}
				if i%5 == 0 {
					c.clear(id)
				}
				if unlock, ok := c.tryLockAgent(fmt.Sprintf("agent-%d", g%4)); ok {
					unlock()
				}
			}
		}(g)
	}

	// Same-agent lock acquisitions must remain mutually exclusive.
	var active int32
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				unlock := c.lockAgent("shared-agent")
				if cur := atomic.AddInt32(&active, 1); cur > 1 {
					t.Errorf("same-agent lock allowed %d concurrent holders", cur)
				}
				runtime.Gosched()
				atomic.AddInt32(&active, -1)
				unlock()
			}
		}()
	}
	wg.Wait()
}
