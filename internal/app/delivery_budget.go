package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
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

// deliveryBudget returns the effective (maxAttempts, maxAge) for a class.
func (a *App) deliveryBudget(class deliveryRetryClass) (int, time.Duration) {
	if class == deliveryRetryBackpressure {
		attempts, age := a.backpressureMaxAttempts, a.backpressureMaxAge
		if attempts <= 0 {
			attempts = defaultBackpressureMaxAttempts
		}
		if age <= 0 {
			age = defaultBackpressureMaxAge
		}
		return attempts, age
	}
	attempts, age := a.transportMaxAttempts, a.transportMaxAge
	if attempts <= 0 {
		attempts = defaultTransportMaxAttempts
	}
	if age <= 0 {
		age = defaultTransportMaxAge
	}
	return attempts, age
}

// deliveryBudgetExhausted reports whether a pending row used up its budget,
// with a human-readable reason for the dead-letter audit.
func (a *App) deliveryBudgetExhausted(row shared.Delivery, now time.Time) (bool, string) {
	class := deliveryRetryClassFor(row.LastError)
	maxAttempts, maxAge := a.deliveryBudget(class)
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
	if interruptRowAcceptedFollowup(row) {
		// An accepted followup already sits in the runtime's queue; its
		// Cancel-only retry must not be abandoned as a failed transport send.
		return false
	}
	exhausted, reason := a.deliveryBudgetExhausted(row, time.Now())
	if !exhausted {
		return false
	}
	a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, reason, true)
	return true
}
