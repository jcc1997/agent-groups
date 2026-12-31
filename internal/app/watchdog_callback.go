package app

import (
	"context"
	"time"

	"agent-groups/internal/domain/shared"
)

// AuthorizeWatchdogCallback validates a callback request against the stored
// watchdog and its per-watchdog secret hash. It returns NotFound for a missing
// or non-callback watchdog, Unauthorized for a wrong/absent secret, and
// Conflict when the watchdog is not active (paused/cancelled/expired).
func (a *App) AuthorizeWatchdogCallback(ctx context.Context, watchdogID, secret string) (shared.Watchdog, error) {
	w, found, err := a.store.GetWatchdog(ctx, watchdogID)
	if err != nil {
		return shared.Watchdog{}, err
	}
	if !found || w.Trigger != shared.WatchdogTriggerCallback {
		return shared.Watchdog{}, shared.NotFound("watchdog not found")
	}
	if !watchdogSecretMatches(secret, w.CallbackSecretHash) {
		return shared.Watchdog{}, shared.NewError(shared.CodeUnauthorized, "invalid watchdog secret")
	}
	if w.Status != shared.WatchdogActive {
		return shared.Watchdog{}, shared.Conflict("watchdog is not active")
	}
	return w, nil
}

// FireWatchdogCallback claims one callback firing via the CAS store method and
// emits the watchdog.fired notice + audit. A callback watchdog stays active; it
// returns whether this call fired (false when the CAS lost a race or the
// watchdog is no longer active).
func (a *App) FireWatchdogCallback(ctx context.Context, w shared.Watchdog, now time.Time, summary string) (bool, error) {
	now = now.UTC()
	nowStr := now.Format(time.RFC3339)
	won, err := a.store.ClaimDueWatchdog(ctx, w.ID, w.NextFireAt, nowStr, "", shared.WatchdogActive)
	if err != nil {
		return false, err
	}
	if !won {
		return false, nil
	}
	a.emitWatchdogFired(ctx, w, nowStr, w.FireCount+1, summary)
	return true, nil
}
