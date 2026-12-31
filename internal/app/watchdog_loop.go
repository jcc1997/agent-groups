package app

import (
	"context"
	"time"
)

// DefaultWatchdogTickInterval is the default scheduler cadence (#70).
const DefaultWatchdogTickInterval = 5 * time.Second

// watchdogLoop runs the watchdog scheduler until ctx is cancelled. It ticks
// every watchdogTickInterval. Only the Hub process schedules watchdogs; the
// claim is CAS-based so repeated ticks never double-fire.
func (a *App) watchdogLoop(ctx context.Context) {
	interval := a.watchdogTickInterval
	if interval <= 0 {
		interval = DefaultWatchdogTickInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := a.runWatchdogTick(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
				a.log.Warn("watchdog tick failed", "error", err)
			}
		}
	}
}
