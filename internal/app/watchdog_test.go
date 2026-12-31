package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/token"
)

func newWatchdogEnv(t *testing.T) *appEnv {
	t.Helper()
	return newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		// Keep the background scheduler out of the way; tests drive the tick.
		d.WatchdogTickInterval = time.Hour
	})
}

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func seedWatchdog(t *testing.T, env *appEnv, w shared.Watchdog) shared.Watchdog {
	t.Helper()
	if w.Status == "" {
		w.Status = shared.WatchdogActive
	}
	if w.CreatedAt == "" {
		w.CreatedAt = "2026-01-01T00:00:00Z"
	}
	if w.UpdatedAt == "" {
		w.UpdatedAt = w.CreatedAt
	}
	if err := env.store.CreateWatchdog(context.Background(), w); err != nil {
		t.Fatalf("seed watchdog %s: %v", w.ID, err)
	}
	return w
}

func watchdogNotices(t *testing.T, env *appEnv, agentID string) []shared.Notice {
	t.Helper()
	list, err := env.store.ListNotices(context.Background(), agentID, "", 100)
	if err != nil {
		t.Fatalf("ListNotices(%s): %v", agentID, err)
	}
	out := []shared.Notice{}
	for _, n := range list {
		if n.Kind == shared.NoticeKindWatchdogFired {
			out = append(out, n)
		}
	}
	return out
}

func watchdogFireAudits(t *testing.T, env *appEnv, watchdogID string) []shared.AuditEntry {
	t.Helper()
	entries, err := env.store.ListAuditEntriesByTargets(context.Background(), []string{watchdogID}, 100)
	if err != nil {
		t.Fatalf("ListAuditEntriesByTargets(%s): %v", watchdogID, err)
	}
	out := []shared.AuditEntry{}
	for _, e := range entries {
		if e.Action == "watchdog.fire" {
			out = append(out, e)
		}
	}
	return out
}

func getWatchdog(t *testing.T, env *appEnv, id string) shared.Watchdog {
	t.Helper()
	w, ok, err := env.store.GetWatchdog(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("GetWatchdog(%s) ok=%v err=%v", id, ok, err)
	}
	return w
}

func TestWatchdogCreateCallbackSecretAndURL(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()

	res, err := env.app.CreateWatchdog(ctx, WatchdogCreateInput{
		Name: "ci result", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerCallback, Message: "ci finished",
	})
	if err != nil {
		t.Fatalf("CreateWatchdog: %v", err)
	}
	w := res.Watchdog
	if !strings.HasPrefix(res.Secret, "agw_") {
		t.Fatalf("secret = %q, want agw_ prefix", res.Secret)
	}
	if w.CallbackSecretHash != token.Hash(res.Secret) || w.CallbackSecretHash == "" {
		t.Fatalf("stored hash does not match secret")
	}
	wantURL := "/api/v1/watchdogs/" + w.ID + "/callback"
	if w.CallbackURL != wantURL {
		t.Fatalf("callbackUrl = %q, want %q", w.CallbackURL, wantURL)
	}
	if w.NextFireAt != "" {
		t.Fatalf("callback watchdog nextFireAt = %q, want empty", w.NextFireAt)
	}
	if w.Status != shared.WatchdogActive {
		t.Fatalf("status = %q, want active", w.Status)
	}

	// Stored row persists the hash but never the plaintext secret.
	stored := getWatchdog(t, env, w.ID)
	if stored.CallbackSecretHash != token.Hash(res.Secret) {
		t.Fatalf("stored callbackSecretHash mismatch")
	}
	raw, _ := json.Marshal(stored)
	if strings.Contains(string(raw), "callbackSecretHash") || strings.Contains(string(raw), res.Secret) {
		t.Fatalf("secret leaked in stored JSON: %s", raw)
	}

	// List decorates callbackUrl for callback watchdogs.
	list, err := env.app.ListWatchdogs(ctx, "", "cos")
	if err != nil {
		t.Fatalf("ListWatchdogs: %v", err)
	}
	if len(list) != 1 || list[0].CallbackURL != wantURL {
		t.Fatalf("list = %+v, want 1 row with callbackUrl", list)
	}
}

func TestWatchdogCreateValidation(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	base := WatchdogCreateInput{Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a", Message: "m"}

	bad := []WatchdogCreateInput{
		func() WatchdogCreateInput { b := base; b.Trigger = shared.WatchdogTriggerSchedule; return b }(), // no schedule/at
		func() WatchdogCreateInput {
			b := base
			b.Trigger = shared.WatchdogTriggerSchedule
			b.Schedule = "0 9 * * *"
			b.At = "2030-01-01T00:00:00Z"
			return b
		}(), // both
		func() WatchdogCreateInput {
			b := base
			b.Trigger = shared.WatchdogTriggerSchedule
			b.Schedule = "bad cron"
			return b
		}(), // invalid cron
		func() WatchdogCreateInput { b := base; b.Trigger = shared.WatchdogTriggerDeadline; return b }(), // no at/afterSeconds
		func() WatchdogCreateInput {
			b := base
			b.Trigger = shared.WatchdogTriggerDeadline
			b.AfterSeconds = intPtr(0)
			return b
		}(), // non-positive
		func() WatchdogCreateInput {
			b := base
			b.Trigger = shared.WatchdogTriggerCallback
			b.At = "2030-01-01T00:00:00Z"
			return b
		}(), // callback with at
		func() WatchdogCreateInput { b := base; b.Trigger = "bogus"; return b }(), // bad trigger
		func() WatchdogCreateInput {
			b := base
			b.Trigger = shared.WatchdogTriggerSchedule
			b.Schedule = "0 9 * * *"
			b.Message = strings.Repeat("x", WatchdogMessageMaxLen+1)
			return b
		}(), // too long
		func() WatchdogCreateInput {
			b := base
			b.Trigger = shared.WatchdogTriggerSchedule
			b.Schedule = "0 9 * * *"
			b.ExpiresAt = "not-a-time"
			return b
		}(), // bad expiresAt
	}
	for i, in := range bad {
		if _, err := env.app.CreateWatchdog(ctx, in); err == nil {
			t.Errorf("case %d: expected validation error, got nil", i)
		}
	}

	// A schedule watchdog that would never fire (Feb 30) is rejected.
	if _, err := env.app.CreateWatchdog(ctx, WatchdogCreateInput{
		Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a", Trigger: shared.WatchdogTriggerSchedule,
		Schedule: "0 0 30 2 *", Message: "m",
	}); err == nil {
		t.Errorf("expected error for impossible cron schedule")
	}
}

func TestWatchdogUpdatePauseResumeAndRecalc(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()

	created, err := env.app.CreateWatchdog(ctx, WatchdogCreateInput{
		Name: "daily", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "0 9 * * *", Message: "patrol",
	})
	if err != nil {
		t.Fatalf("CreateWatchdog: %v", err)
	}
	id := created.Watchdog.ID
	if created.Watchdog.NextFireAt == "" {
		t.Fatalf("cron watchdog must have a nextFireAt")
	}

	// Pause clears nextFireAt.
	paused, err := env.app.UpdateWatchdog(ctx, WatchdogUpdateInput{ID: id, Status: strPtr(shared.WatchdogPaused)})
	if err != nil {
		t.Fatalf("pause: %v", err)
	}
	if paused.Status != shared.WatchdogPaused || paused.NextFireAt != "" {
		t.Fatalf("paused = %+v, want status paused and empty nextFireAt", paused)
	}

	// Resume recomputes nextFireAt.
	resumed, err := env.app.UpdateWatchdog(ctx, WatchdogUpdateInput{ID: id, Status: strPtr(shared.WatchdogActive)})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if resumed.Status != shared.WatchdogActive || resumed.NextFireAt == "" {
		t.Fatalf("resumed = %+v, want active with nextFireAt", resumed)
	}

	// Message update persists.
	updated, err := env.app.UpdateWatchdog(ctx, WatchdogUpdateInput{ID: id, Message: strPtr("new message")})
	if err != nil {
		t.Fatalf("update message: %v", err)
	}
	if updated.Message != "new message" {
		t.Fatalf("message = %q", updated.Message)
	}

	if _, err := env.app.UpdateWatchdog(ctx, WatchdogUpdateInput{ID: "missing"}); err == nil {
		t.Fatalf("expected NotFound updating a missing watchdog")
	}
	if _, err := env.app.UpdateWatchdog(ctx, WatchdogUpdateInput{ID: id, Status: strPtr("cancelled")}); err == nil {
		t.Fatalf("expected BadArg for disallowed status in update")
	}

	// Cancelled watchdogs cannot be updated.
	if _, err := env.app.CancelWatchdog(ctx, id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := env.app.UpdateWatchdog(ctx, WatchdogUpdateInput{ID: id, Message: strPtr("x")}); err == nil {
		t.Fatalf("expected Conflict updating a cancelled watchdog")
	}
}

func TestWatchdogCancelIdempotent(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	created, err := env.app.CreateWatchdog(ctx, WatchdogCreateInput{
		Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "0 9 * * *", Message: "m",
	})
	if err != nil {
		t.Fatalf("CreateWatchdog: %v", err)
	}
	id := created.Watchdog.ID
	first, err := env.app.CancelWatchdog(ctx, id)
	if err != nil {
		t.Fatalf("first cancel: %v", err)
	}
	if first.Status != shared.WatchdogCancelled || first.NextFireAt != "" {
		t.Fatalf("cancelled = %+v", first)
	}
	second, err := env.app.CancelWatchdog(ctx, id)
	if err != nil {
		t.Fatalf("second cancel (idempotent): %v", err)
	}
	if second.Status != shared.WatchdogCancelled {
		t.Fatalf("second cancel status = %q", second.Status)
	}
	if _, err := env.app.CancelWatchdog(ctx, "missing"); err == nil {
		t.Fatalf("expected NotFound cancelling a missing watchdog")
	}
}

func TestWatchdogTickFiresCronOnceAndAdvances(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-cron", Name: "cron watch", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "tick",
		NextFireAt: "2026-01-01T00:05:00Z",
	})
	now := mustUTCTime(t, "2026-01-01T00:05:00Z")

	if err := env.app.runWatchdogTick(ctx, now); err != nil {
		t.Fatalf("tick: %v", err)
	}
	w := getWatchdog(t, env, "wd-cron")
	if w.FireCount != 1 || w.LastFiredAt != "2026-01-01T00:05:00Z" || w.Status != shared.WatchdogActive {
		t.Fatalf("after fire: %+v", w)
	}
	if w.NextFireAt != "2026-01-01T00:10:00Z" {
		t.Fatalf("nextFireAt = %q, want 2026-01-01T00:10:00Z", w.NextFireAt)
	}

	notices := watchdogNotices(t, env, "leader-a")
	if len(notices) != 1 {
		t.Fatalf("watchdog notices = %d, want 1", len(notices))
	}
	payload := decodePayload(t, notices[0])
	if payload["watchdogId"] != "wd-cron" || payload["trigger"] != "schedule" ||
		payload["fireCount"] != float64(1) || payload["targetId"] != "leader-a" ||
		payload["message"] != "tick" || payload["name"] != "cron watch" ||
		payload["at"] != "2026-01-01T00:05:00Z" {
		t.Fatalf("notice payload = %v", payload)
	}

	audits := watchdogFireAudits(t, env, "wd-cron")
	if len(audits) != 1 {
		t.Fatalf("watchdog.fire audits = %d, want 1", len(audits))
	}
	if audits[0].ActorID != "system" {
		t.Fatalf("audit actor = %q, want system", audits[0].ActorID)
	}
	detail := string(audits[0].Detail)
	for _, want := range []string{`"trigger":"schedule"`, `"fireCount":1`, `"targetAgentId":"leader-a"`} {
		if !strings.Contains(detail, want) {
			t.Fatalf("audit detail %s missing %s", detail, want)
		}
	}

	// Re-running the tick at the same instant (a restart) must not double-fire.
	if err := env.app.runWatchdogTick(ctx, now); err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if got := getWatchdog(t, env, "wd-cron"); got.FireCount != 1 {
		t.Fatalf("fireCount after repeated tick = %d, want 1", got.FireCount)
	}
	if len(watchdogNotices(t, env, "leader-a")) != 1 {
		t.Fatalf("repeat tick wrote a second notice")
	}

	// The next scheduled slot fires the cron watchdog again.
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T00:10:00Z")); err != nil {
		t.Fatalf("next-slot tick: %v", err)
	}
	if got := getWatchdog(t, env, "wd-cron"); got.FireCount != 2 || got.NextFireAt != "2026-01-01T00:15:00Z" {
		t.Fatalf("after next slot: %+v", got)
	}
}

func TestWatchdogTickSkipsMissedCronSlots(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-skip", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "m",
		NextFireAt: "2026-01-01T00:05:00Z",
	})
	// The tick is late (00:12); it fires once and advances to the next slot
	// after now (00:15), not replaying the missed 00:05/00:10 slots.
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T00:12:00Z")); err != nil {
		t.Fatalf("tick: %v", err)
	}
	got := getWatchdog(t, env, "wd-skip")
	if got.FireCount != 1 || got.NextFireAt != "2026-01-01T00:15:00Z" {
		t.Fatalf("after late tick: %+v", got)
	}
}

func TestWatchdogTickOneShotExpires(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-once", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, At: "2026-01-01T01:00:00Z", Message: "once",
		NextFireAt: "2026-01-01T01:00:00Z",
	})
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T01:00:00Z")); err != nil {
		t.Fatalf("tick: %v", err)
	}
	got := getWatchdog(t, env, "wd-once")
	if got.Status != shared.WatchdogExpired || got.NextFireAt != "" || got.FireCount != 1 {
		t.Fatalf("after one-shot fire: %+v", got)
	}
	if len(watchdogNotices(t, env, "leader-a")) != 1 {
		t.Fatalf("want exactly one notice")
	}
	// A later tick does nothing (expired).
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T02:00:00Z")); err != nil {
		t.Fatalf("later tick: %v", err)
	}
	if got := getWatchdog(t, env, "wd-once"); got.FireCount != 1 {
		t.Fatalf("expired watchdog fired again: %+v", got)
	}
}

func TestWatchdogTickDeadlineAfterSeconds(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-deadline", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerDeadline, AfterSeconds: intPtr(90), Message: "still going?",
		NextFireAt: "2026-01-01T00:01:30Z",
	})
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T00:01:00Z")); err != nil {
		t.Fatalf("early tick: %v", err)
	}
	if got := getWatchdog(t, env, "wd-deadline"); got.FireCount != 0 {
		t.Fatalf("deadline fired before its due time: %+v", got)
	}
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T00:01:30Z")); err != nil {
		t.Fatalf("due tick: %v", err)
	}
	got := getWatchdog(t, env, "wd-deadline")
	if got.FireCount != 1 || got.Status != shared.WatchdogExpired || got.NextFireAt != "" {
		t.Fatalf("after deadline fire: %+v", got)
	}
}

func TestWatchdogTickDoesNotFireInactive(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	due := "2026-01-01T00:05:00Z"
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-paused", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "m",
		Status: shared.WatchdogPaused, NextFireAt: due,
	})
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-cancelled", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "m",
		Status: shared.WatchdogCancelled, NextFireAt: due,
	})
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-callback", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerCallback, Message: "m", Status: shared.WatchdogActive,
	})
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, due)); err != nil {
		t.Fatalf("tick: %v", err)
	}
	for _, id := range []string{"wd-paused", "wd-cancelled", "wd-callback"} {
		if got := getWatchdog(t, env, id); got.FireCount != 0 {
			t.Fatalf("%s fired unexpectedly: %+v", id, got)
		}
	}
	if notices := watchdogNotices(t, env, "leader-a"); len(notices) != 0 {
		t.Fatalf("inactive watchdogs wrote %d notices", len(notices))
	}
}

func TestWatchdogTickExpiresAtDoesNotFire(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	// ExpiresAt equals the due time: the expiry sweep retires it before firing.
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-exp", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "m",
		NextFireAt: "2026-01-01T00:05:00Z", ExpiresAt: "2026-01-01T00:05:00Z",
	})
	// ExpiresAt in the past but the next fire is later: still expiries cleanly.
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-exp2", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "0 1 * * *", Message: "m",
		NextFireAt: "2026-01-01T01:00:00Z", ExpiresAt: "2026-01-01T00:30:00Z",
	})
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T00:30:00Z")); err != nil {
		t.Fatalf("tick: %v", err)
	}
	// wd-exp is not due at 00:30 (next 00:05 is before now) so it gets expired
	// by the sweep too because its expiresAt has passed.
	for _, id := range []string{"wd-exp", "wd-exp2"} {
		got := getWatchdog(t, env, id)
		if got.Status != shared.WatchdogExpired || got.FireCount != 0 || got.NextFireAt != "" {
			t.Fatalf("%s after expiry sweep: %+v", id, got)
		}
	}
	if notices := watchdogNotices(t, env, "leader-a"); len(notices) != 0 {
		t.Fatalf("expired watchdogs wrote %d notices, want 0", len(notices))
	}
}

func TestWatchdogTickWakesTargetViaDelivery(t *testing.T) {
	env := newWatchdogEnv(t)
	ctx := context.Background()
	targetID, _, _ := env.createLeader("Watchdog Target")
	// The idle-notice push only delivers to an idle agent; start it and wait
	// for the fake runtime ready event to settle before ticking.
	if _, err := env.app.StartAgent(ctx, targetID); err != nil {
		t.Fatalf("start target agent: %v", err)
	}
	waitStatus(t, env, targetID, shared.AgentIdle)

	before, err := env.store.ListDeliveriesForAgentAfterSeq(ctx, targetID, 0, 100)
	if err != nil {
		t.Fatalf("list deliveries before: %v", err)
	}
	seedWatchdog(t, env, shared.Watchdog{
		ID: "wd-wake", Name: "n", CreatedBy: "cos", TargetAgentID: targetID,
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "wake up",
		NextFireAt: "2026-01-01T00:05:00Z",
	})
	if err := env.app.runWatchdogTick(ctx, mustUTCTime(t, "2026-01-01T00:05:00Z")); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if len(watchdogNotices(t, env, targetID)) != 1 {
		t.Fatalf("notice not written for target")
	}
	// enqueueNotices schedules a flush; the delivery row proves the wake path.
	waitUntil(t, "watchdog deliery for target", func() bool {
		rows, err := env.store.ListDeliveriesForAgentAfterSeq(ctx, targetID, 0, 100)
		return err == nil && len(rows) > len(before)
	})
}

func decodePayload(t *testing.T, n shared.Notice) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(n.Payload, &m); err != nil {
		t.Fatalf("decode notice payload %q: %v", string(n.Payload), err)
	}
	return m
}

func mustUTCTime(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return ts.UTC()
}
