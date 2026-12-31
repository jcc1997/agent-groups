package app

import (
	"testing"
	"time"
)

func TestDeliveryCoordinatorInflight(t *testing.T) {
	c := newDeliveryCoordinator(deliveryBudgetConfig{})

	// Unknown agent: nothing in flight, clear is a no-op.
	if c.isInflight("ghost", "room-1") {
		t.Fatal("isInflight true for unknown agent")
	}
	if c.hasInflight("ghost") {
		t.Fatal("hasInflight true for unknown agent")
	}
	c.clearInflight("ghost")

	// Single room.
	c.setInflight("agent-a", "room-1")
	if !c.isInflight("agent-a", "room-1") {
		t.Fatal("room-1 not in flight after setInflight")
	}
	if c.isInflight("agent-a", "room-2") {
		t.Fatal("room-2 in flight although only room-1 was set")
	}
	if !c.hasInflight("agent-a") {
		t.Fatal("hasInflight false after setInflight")
	}
	if c.hasInflight("agent-b") || c.isInflight("agent-b", "room-1") {
		t.Fatal("setInflight for agent-a leaked into agent-b")
	}

	// Multiple rooms accumulate on the same agent; empty room ids are ignored.
	c.setInflight("agent-a", "room-2", "", "room-3")
	if !c.isInflight("agent-a", "room-1") || !c.isInflight("agent-a", "room-2") || !c.isInflight("agent-a", "room-3") {
		t.Fatal("multi-room setInflight lost a room")
	}
	c.setInflight("agent-empty", "")
	if c.hasInflight("agent-empty") {
		t.Fatal("empty room id counted as in flight")
	}

	// clearInflight drops every room for the agent only.
	c.setInflight("agent-b", "room-9")
	c.clearInflight("agent-a")
	for _, room := range []string{"room-1", "room-2", "room-3"} {
		if c.isInflight("agent-a", room) {
			t.Fatalf("room %s still in flight after clearInflight", room)
		}
	}
	if c.hasInflight("agent-a") {
		t.Fatal("hasInflight true after clearInflight")
	}
	if !c.isInflight("agent-b", "room-9") || !c.hasInflight("agent-b") {
		t.Fatal("clearInflight for agent-a cleared agent-b")
	}

	// Bare App values lazily create the coordinator and proxy the same calls.
	var a App
	a.setInflight("agent-x", "room-1", "room-2")
	if !a.isInflight("agent-x", "room-1") || !a.hasInflight("agent-x") {
		t.Fatal("App.setInflight proxy did not reach the coordinator")
	}
	a.clearInflight("agent-x")
	if a.isInflight("agent-x", "room-1") || a.hasInflight("agent-x") {
		t.Fatal("App.clearInflight proxy did not reach the coordinator")
	}
}

func TestDeliveryCoordinatorDrain(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	t.Run("tracked creates state with first backoff", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		st, ok := c.pendingState("agent-a")
		if !ok {
			t.Fatal("no state created for tracked agent")
		}
		if st.failures != 1 {
			t.Fatalf("failures = %d, want 1", st.failures)
		}
		want := t0.Add(500 * time.Millisecond)
		if !st.nextAt.Equal(want) {
			t.Fatalf("nextAt = %v, want %v", st.nextAt, want)
		}
		if st.inFlight || st.recheck || st.kickPending {
			t.Fatalf("unexpected flags on fresh state: %+v", st)
		}
		// Signals were consumed: a second merge with no new signals leaves the
		// state as is.
		c.mergePendingSignals(t0.Add(time.Second))
		st2, _ := c.pendingState("agent-a")
		if !st2.nextAt.Equal(want) {
			t.Fatalf("nextAt changed without new signals: %v", st2.nextAt)
		}
	})

	t.Run("tracked while in flight sets recheck", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused a due state")
		}
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0.Add(time.Second))
		st, _ := c.pendingState("agent-a")
		if !st.inFlight || !st.recheck {
			t.Fatalf("inFlight=%v recheck=%v, want true/true", st.inFlight, st.recheck)
		}
		if st.failures != 1 {
			t.Fatalf("failures = %d, want 1", st.failures)
		}
	})

	t.Run("tracked on idle state leaves backoff alone", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		want := t0.Add(500 * time.Millisecond)
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0.Add(100 * time.Millisecond))
		st, _ := c.pendingState("agent-a")
		if st.recheck || !st.nextAt.Equal(want) || st.failures != 1 {
			t.Fatalf("idle tracked signal mutated state: %+v", st)
		}
	})

	t.Run("kick resets backoff when idle", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		c.kickPendingDrain("agent-a")
		c.mergePendingSignals(t0.Add(time.Second))
		st, ok := c.pendingState("agent-a")
		if !ok {
			t.Fatal("kick dropped the state")
		}
		if st.failures != 0 || !st.nextAt.IsZero() {
			t.Fatalf("after kick failures=%d nextAt=%v, want 0 / zero", st.failures, st.nextAt)
		}
		// Kick for an unknown agent creates an immediately due state.
		c.kickPendingDrain("agent-new")
		c.mergePendingSignals(t0.Add(2 * time.Second))
		ns, ok := c.pendingState("agent-new")
		if !ok || ns.failures != 0 || !ns.nextAt.IsZero() {
			t.Fatalf("kick for new agent state = %+v ok=%v", ns, ok)
		}
	})

	t.Run("kick while in flight sets kickPending and recheck", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused a due state")
		}
		c.kickPendingDrain("agent-a")
		c.mergePendingSignals(t0.Add(time.Second))
		st, _ := c.pendingState("agent-a")
		if st.failures != 0 || !st.kickPending || !st.recheck || !st.inFlight {
			t.Fatalf("state = %+v, want failures=0 kickPending/recheck/inFlight true", st)
		}
	})

	t.Run("backoff sequence doubles to the cap", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		want := []time.Duration{
			500 * time.Millisecond,
			time.Second,
			2 * time.Second,
			4 * time.Second,
			8 * time.Second,
			16 * time.Second,
			30 * time.Second,
			30 * time.Second,
			30 * time.Second,
		}
		for i, w := range want {
			if got := c.pendingRetryDelay(i + 1); got != w {
				t.Fatalf("pendingRetryDelay(%d) = %v, want %v", i+1, got, w)
			}
		}
		if got := c.pendingRetryDelay(0); got != 500*time.Millisecond {
			t.Fatalf("pendingRetryDelay(0) = %v, want 500ms", got)
		}
		if got := c.pendingRetryDelay(-3); got != 500*time.Millisecond {
			t.Fatalf("pendingRetryDelay(-3) = %v, want 500ms", got)
		}
	})

	t.Run("backoff config bounds", func(t *testing.T) {
		// max below base clamps to base.
		c := newDeliveryCoordinator(deliveryBudgetConfig{
			pendingRetryBase: 2 * time.Second,
			pendingRetryMax:  time.Second,
		})
		if got := c.pendingRetryDelay(1); got != 2*time.Second {
			t.Fatalf("max<base: delay(1) = %v, want 2s", got)
		}
		if got := c.pendingRetryDelay(5); got != 2*time.Second {
			t.Fatalf("max<base: delay(5) = %v, want 2s", got)
		}
		// Custom base and max.
		c = newDeliveryCoordinator(deliveryBudgetConfig{
			pendingRetryBase: 100 * time.Millisecond,
			pendingRetryMax:  250 * time.Millisecond,
		})
		for i, w := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 250 * time.Millisecond, 250 * time.Millisecond} {
			if got := c.pendingRetryDelay(i + 1); got != w {
				t.Fatalf("custom delay(%d) = %v, want %v", i+1, got, w)
			}
		}
	})

	t.Run("applyDrainResult remaining bumps failures and schedules backoff", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused a due state")
		}
		t1 := t0.Add(2 * time.Second)
		c.applyDrainResult(pendingDrainResult{agentID: "agent-a", remaining: true}, t1)
		st, ok := c.pendingState("agent-a")
		if !ok {
			t.Fatal("remaining=true dropped the state")
		}
		if st.inFlight {
			t.Fatal("inFlight still true after applyDrainResult")
		}
		if st.failures != 2 {
			t.Fatalf("failures = %d, want 2", st.failures)
		}
		if want := t1.Add(time.Second); !st.nextAt.Equal(want) {
			t.Fatalf("nextAt = %v, want %v", st.nextAt, want)
		}
	})

	t.Run("applyDrainResult not remaining without recheck deletes state", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused a due state")
		}
		c.applyDrainResult(pendingDrainResult{agentID: "agent-a", remaining: false}, t0.Add(time.Second))
		if _, ok := c.pendingState("agent-a"); ok {
			t.Fatal("remaining=false without recheck kept the state")
		}
	})

	t.Run("applyDrainResult kick resets and keeps state", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused a due state")
		}
		c.kickPendingDrain("agent-a")
		c.mergePendingSignals(t0.Add(time.Second))
		c.applyDrainResult(pendingDrainResult{agentID: "agent-a", remaining: true}, t0.Add(2*time.Second))
		st, ok := c.pendingState("agent-a")
		if !ok {
			t.Fatal("kick result dropped the state")
		}
		if st.failures != 0 || !st.nextAt.IsZero() || st.inFlight || st.kickPending || st.recheck {
			t.Fatalf("state after kick result = %+v, want reset and kept", st)
		}
	})

	t.Run("applyDrainResult recheck drains immediately", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0)
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused a due state")
		}
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0.Add(time.Second))
		c.applyDrainResult(pendingDrainResult{agentID: "agent-a", remaining: false}, t0.Add(2*time.Second))
		st, ok := c.pendingState("agent-a")
		if !ok {
			t.Fatal("recheck dropped the state")
		}
		if !st.nextAt.IsZero() {
			t.Fatalf("nextAt = %v, want zero for immediate recheck", st.nextAt)
		}
		if st.failures != 1 || st.inFlight || st.recheck {
			t.Fatalf("state after recheck result = %+v", st)
		}
	})

	t.Run("applyDrainResult for unknown agent is a no-op", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.applyDrainResult(pendingDrainResult{agentID: "ghost", remaining: true}, t0)
		if _, ok := c.pendingState("ghost"); ok {
			t.Fatal("applyDrainResult created state for unknown agent")
		}
	})

	t.Run("scheduling helpers drive due and wakeup", func(t *testing.T) {
		c := newDeliveryCoordinator(deliveryBudgetConfig{})
		c.notePendingDelivery("agent-a")
		c.mergePendingSignals(t0) // nextAt = t0+500ms
		if due := c.pendingDrainDue(t0); len(due) != 0 {
			t.Fatalf("agent due before its backoff: %v", due)
		}
		if got := c.nextPendingWakeup(); !got.Equal(t0.Add(500 * time.Millisecond)) {
			t.Fatalf("nextPendingWakeup = %v, want t0+500ms", got)
		}
		due := c.pendingDrainDue(t0.Add(500 * time.Millisecond))
		if len(due) != 1 || due[0] != "agent-a" {
			t.Fatalf("due at backoff = %v, want [agent-a]", due)
		}
		if !c.beginPendingDrain("agent-a", t0.Add(500*time.Millisecond)) {
			t.Fatal("beginPendingDrain refused due state")
		}
		if c.beginPendingDrain("agent-a", t0.Add(time.Second)) {
			t.Fatal("beginPendingDrain allowed a second concurrent drain")
		}
		if !c.nextPendingWakeup().IsZero() || len(c.pendingDrainDue(t0.Add(time.Hour))) != 0 {
			t.Fatal("in-flight state reported as due/waiting")
		}
		c.applyDrainResult(pendingDrainResult{agentID: "agent-a", remaining: true}, t0.Add(time.Second))
		if c.beginPendingDrain("agent-a", t0.Add(1500*time.Millisecond)) {
			t.Fatal("beginPendingDrain ignored the scheduled nextAt")
		}
		// Not-ready target defers with the next backoff step.
		c.deferPendingDrain("agent-a", t0.Add(2*time.Second))
		st, _ := c.pendingState("agent-a")
		if st.failures != 3 || !st.nextAt.Equal(t0.Add(4*time.Second)) {
			t.Fatalf("after defer failures=%d nextAt=%v, want 3 / t0+4s", st.failures, st.nextAt)
		}
		c.dropPendingState("agent-a")
		if _, ok := c.pendingState("agent-a"); ok {
			t.Fatal("dropPendingState kept the state")
		}
	})
}
