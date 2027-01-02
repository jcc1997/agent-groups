package app

import (
	"context"
	"time"
)

// defaultPatrolInterval is the fallback patrol cadence when the config leaves
// patrol.interval_seconds unset.
const defaultPatrolInterval = 300 * time.Second

// patrolInterval reads the patrol cadence from config.toml, falling back to
// defaultPatrolInterval.
func (a *App) patrolInterval() time.Duration {
	cfg, err := a.Settings()
	if err != nil {
		return defaultPatrolInterval
	}
	if cfg.Patrol.IntervalSeconds <= 0 {
		return defaultPatrolInterval
	}
	return time.Duration(cfg.Patrol.IntervalSeconds) * time.Second
}

// patrolLoop runs the automatic patrol (#148) until ctx is cancelled. The
// interval is re-read from config.toml before every wait so a settings change
// takes effect on the next tick. runPatrolTick re-reads the config itself and
// returns early when patrol is disabled or now is inside the quiet window.
func (a *App) patrolLoop(ctx context.Context) {
	for {
		wait := a.patrolInterval()
		if wait <= 0 {
			wait = defaultPatrolInterval
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if err := a.runPatrolTick(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
				a.log.Warn("patrol tick failed", "error", err)
			}
		}
	}
}
