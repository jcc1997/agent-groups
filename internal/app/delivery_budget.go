package app

import (
	"context"
	"time"

	"agent-groups/internal/domain/shared"
)

// Delivery retry budgets (F2 I1/I4, req_20261220T034101_2ece041d).
//
// The budget policy (error classification, defaults, attempts/age checks,
// requeue anchor) lives in deliveryCoordinator (delivery_coordinator.go); the
// App methods below are thin delegates kept for existing callers/tests, and
// this file owns the auto-drain/dead-letter call sites that use the budget.

// deliveryBudget returns the effective (maxAttempts, maxAge) for a class.
func (a *App) deliveryBudget(class deliveryRetryClass) (int, time.Duration) {
	return a.deliveryCoordinator().budget(class)
}

// deliveryBudgetExhausted reports whether a pending row used up its budget,
// with a human-readable reason for the dead-letter audit.
func (a *App) deliveryBudgetExhausted(row shared.Delivery, now time.Time) (bool, string) {
	return a.deliveryCoordinator().budgetExhausted(row, now)
}

// deadLetterExpiredPending dead-letters budget-exhausted rows for agentID
// without sending. It is best-effort: when another goroutine holds the
// per-agent delivery lock it returns immediately (that drain will run the same
// check itself). Used when the node is not reachable, where no drain would run.
func (a *App) deadLetterExpiredPending(ctx context.Context, agentID string) {
	unlock, ok := a.tryLockAgentDelivery(agentID)
	if !ok {
		return
	}
	defer unlock()
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		a.log.Warn("dead-letter sweep: list deliveries failed", "agentId", agentID, "error", err)
		return
	}
	now := time.Now()
	for _, row := range rows {
		if exhausted, reason := a.deliveryBudgetExhausted(row, now); exhausted {
			a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, reason, true)
		}
	}
}

// deadLetterIfBudgetExhausted is called with the per-agent delivery lock held
// before sending row. It resolves the row as a dead-letter instead of sending
// when the budget is gone.
func (a *App) deadLetterIfBudgetExhausted(ctx context.Context, row shared.Delivery) bool {
	exhausted, reason := a.deliveryBudgetExhausted(row, time.Now())
	if !exhausted {
		return false
	}
	a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, reason, true)
	return true
}
