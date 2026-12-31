package sqlite

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
)

func intPtr(v int) *int { return &v }

func openWatchdogTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "watchdogs.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.NewStore()
}

func TestWatchdogRoundTripAndList(t *testing.T) {
	store := openWatchdogTestStore(t)
	ctx := context.Background()

	cron := shared.Watchdog{
		ID: "wd-cron", Name: "daily patrol", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "0 9 * * *", Message: "daily check",
		Status: shared.WatchdogActive, NextFireAt: "2026-01-01T09:00:00Z",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	deadline := shared.Watchdog{
		ID: "wd-deadline", Name: "task timeout", CreatedBy: "leader-a", TargetAgentID: "leader-b",
		Trigger: shared.WatchdogTriggerDeadline, AfterSeconds: intPtr(1800), Message: "still working?",
		Status: shared.WatchdogActive, NextFireAt: "2026-01-01T00:30:00Z",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	callback := shared.Watchdog{
		ID: "wd-callback", Name: "ci result", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerCallback, Message: "ci finished", Status: shared.WatchdogActive,
		CallbackSecretHash: "hash-abc", CreatedAt: "2026-01-01T00:01:00Z", UpdatedAt: "2026-01-01T00:01:00Z",
	}
	for _, w := range []shared.Watchdog{cron, deadline, callback} {
		if err := store.CreateWatchdog(ctx, w); err != nil {
			t.Fatalf("CreateWatchdog(%s): %v", w.ID, err)
		}
	}

	got, ok, err := store.GetWatchdog(ctx, "wd-deadline")
	if err != nil || !ok {
		t.Fatalf("GetWatchdog = %+v ok=%v err=%v", got, ok, err)
	}
	if got.AfterSeconds == nil || *got.AfterSeconds != 1800 {
		t.Fatalf("AfterSeconds = %v, want 1800", got.AfterSeconds)
	}
	if got.NextFireAt != "2026-01-01T00:30:00Z" || got.Status != shared.WatchdogActive {
		t.Fatalf("unexpected deadline row: %+v", got)
	}
	if _, ok, err := store.GetWatchdog(ctx, "missing"); err != nil || ok {
		t.Fatalf("GetWatchdog(missing) = ok=%v err=%v, want not found", ok, err)
	}

	all, err := store.ListWatchdogs(ctx, "")
	if err != nil {
		t.Fatalf("ListWatchdogs(all): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("ListWatchdogs(all) = %d, want 3", len(all))
	}
	// Ordered by (created_at, id): cron and deadline tie at 00:00, so cron first.
	if all[0].ID != "wd-cron" || all[1].ID != "wd-deadline" || all[2].ID != "wd-callback" {
		t.Fatalf("ListWatchdogs order = %s,%s,%s", all[0].ID, all[1].ID, all[2].ID)
	}

	byTarget, err := store.ListWatchdogs(ctx, "leader-a")
	if err != nil {
		t.Fatalf("ListWatchdogs(target): %v", err)
	}
	if len(byTarget) != 2 {
		t.Fatalf("ListWatchdogs(leader-a) = %d, want 2", len(byTarget))
	}

	// CallbackSecretHash must never serialize; CallbackURL is a read projection.
	gotCB, ok, err := store.GetWatchdog(ctx, "wd-callback")
	if err != nil || !ok {
		t.Fatalf("GetWatchdog(callback) ok=%v err=%v", ok, err)
	}
	if gotCB.CallbackSecretHash != "hash-abc" {
		t.Fatalf("CallbackSecretHash = %q, want stored hash", gotCB.CallbackSecretHash)
	}
	gotCB.CallbackURL = "https://hub.example/api/v1/watchdogs/wd-callback/callback"
	raw, err := json.Marshal(gotCB)
	if err != nil {
		t.Fatalf("marshal watchdog: %v", err)
	}
	if strings.Contains(string(raw), "callbackSecretHash") || strings.Contains(string(raw), "hash-abc") {
		t.Fatalf("callbackSecretHash leaked into JSON: %s", raw)
	}
	if !strings.Contains(string(raw), `"callbackUrl"`) {
		t.Fatalf("callbackUrl missing from JSON: %s", raw)
	}
}

func TestUpdateWatchdog(t *testing.T) {
	store := openWatchdogTestStore(t)
	ctx := context.Background()

	w := shared.Watchdog{
		ID: "wd-upd", Name: "patrol", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "0 9 * * *", Message: "check",
		Status: shared.WatchdogActive, NextFireAt: "2026-01-01T09:00:00Z",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	if err := store.CreateWatchdog(ctx, w); err != nil {
		t.Fatalf("CreateWatchdog: %v", err)
	}
	w.Status = shared.WatchdogPaused
	w.Message = "updated message"
	w.NextFireAt = ""
	w.UpdatedAt = "2026-01-01T00:05:00Z"
	if err := store.UpdateWatchdog(ctx, w); err != nil {
		t.Fatalf("UpdateWatchdog: %v", err)
	}
	got, ok, err := store.GetWatchdog(ctx, "wd-upd")
	if err != nil || !ok {
		t.Fatalf("GetWatchdog ok=%v err=%v", ok, err)
	}
	if got.Status != shared.WatchdogPaused || got.Message != "updated message" || got.NextFireAt != "" {
		t.Fatalf("update not persisted: %+v", got)
	}
	if got.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("CreatedAt changed: %q", got.CreatedAt)
	}
}

func TestClaimDueWatchdogSequential(t *testing.T) {
	store := openWatchdogTestStore(t)
	ctx := context.Background()

	w := shared.Watchdog{
		ID: "wd-due", Name: "due", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "tick",
		Status: shared.WatchdogActive, NextFireAt: "2026-01-01T00:05:00Z",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	if err := store.CreateWatchdog(ctx, w); err != nil {
		t.Fatalf("CreateWatchdog: %v", err)
	}

	// Not due yet.
	if due, err := store.ListDueWatchdogs(ctx, "2026-01-01T00:04:59Z"); err != nil || len(due) != 0 {
		t.Fatalf("ListDueWatchdogs(before) = %d err=%v, want 0", len(due), err)
	}
	// Due exactly at its next_fire_at.
	due, err := store.ListDueWatchdogs(ctx, "2026-01-01T00:05:00Z")
	if err != nil || len(due) != 1 || due[0].ID != "wd-due" {
		t.Fatalf("ListDueWatchdogs(due) = %+v err=%v", due, err)
	}

	// First claim wins and advances next_fire_at.
	won, err := store.ClaimDueWatchdog(ctx, "wd-due", "2026-01-01T00:05:00Z", "2026-01-01T00:05:00Z", "2026-01-01T00:10:00Z", shared.WatchdogActive)
	if err != nil || !won {
		t.Fatalf("first claim won=%v err=%v, want true", won, err)
	}
	// Repeating the same claim (same expected nextFireAt) must lose.
	won, err = store.ClaimDueWatchdog(ctx, "wd-due", "2026-01-01T00:05:00Z", "2026-01-01T00:05:00Z", "2026-01-01T00:10:00Z", shared.WatchdogActive)
	if err != nil || won {
		t.Fatalf("duplicate claim won=%v err=%v, want false", won, err)
	}

	got, _, _ := store.GetWatchdog(ctx, "wd-due")
	if got.FireCount != 1 || got.LastFiredAt != "2026-01-01T00:05:00Z" ||
		got.NextFireAt != "2026-01-01T00:10:00Z" || got.UpdatedAt != "2026-01-01T00:05:00Z" {
		t.Fatalf("after first claim: %+v", got)
	}

	// Claiming with the wrong expected nextFireAt also loses.
	if won, err := store.ClaimDueWatchdog(ctx, "wd-due", "2026-01-01T00:05:00Z", "2026-01-01T00:10:00Z", "", shared.WatchdogExpired); err != nil || won {
		t.Fatalf("wrong-expectation claim won=%v err=%v, want false", won, err)
	}

	// One-shot claim with empty nextFireAt retires the watchdog.
	won, err = store.ClaimDueWatchdog(ctx, "wd-due", "2026-01-01T00:10:00Z", "2026-01-01T00:10:00Z", "", shared.WatchdogExpired)
	if err != nil || !won {
		t.Fatalf("retire claim won=%v err=%v, want true", won, err)
	}
	got, _, _ = store.GetWatchdog(ctx, "wd-due")
	if got.Status != shared.WatchdogExpired || got.NextFireAt != "" || got.FireCount != 2 {
		t.Fatalf("after retire claim: %+v", got)
	}
	if due, err := store.ListDueWatchdogs(ctx, "2026-01-01T00:10:00Z"); err != nil || len(due) != 0 {
		t.Fatalf("ListDueWatchdogs after retire = %d err=%v, want 0", len(due), err)
	}

	// Claiming a non-active watchdog never succeeds.
	if won, err := store.ClaimDueWatchdog(ctx, "wd-due", "", "2026-01-01T00:11:00Z", "", shared.WatchdogExpired); err != nil || won {
		t.Fatalf("claim on expired watchdog won=%v err=%v, want false", won, err)
	}
}

func TestClaimDueWatchdogConcurrent(t *testing.T) {
	store := openWatchdogTestStore(t)
	ctx := context.Background()

	w := shared.Watchdog{
		ID: "wd-race", Name: "race", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "*/5 * * * *", Message: "tick",
		Status: shared.WatchdogActive, NextFireAt: "2026-01-01T00:05:00Z",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	if err := store.CreateWatchdog(ctx, w); err != nil {
		t.Fatalf("CreateWatchdog: %v", err)
	}

	const workers = 6
	start := make(chan struct{})
	wins := make([]bool, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			wins[i], errs[i] = store.ClaimDueWatchdog(ctx, "wd-race",
				"2026-01-01T00:05:00Z", "2026-01-01T00:05:00Z", "2026-01-01T00:10:00Z", shared.WatchdogActive)
		}(i)
	}
	close(start)
	wg.Wait()

	winCount := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d claim error: %v", i, errs[i])
		}
		if wins[i] {
			winCount++
		}
	}
	if winCount != 1 {
		t.Fatalf("concurrent claim winners = %d, want exactly 1", winCount)
	}
	got, _, _ := store.GetWatchdog(ctx, "wd-race")
	if got.FireCount != 1 {
		t.Fatalf("FireCount = %d, want 1", got.FireCount)
	}
}

func TestWatchdogsMigrationV100ToV105(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	pre, err := openWithMigrations(path, nil)
	if err != nil {
		t.Fatalf("open v100: %v", err)
	}
	if v, _ := pre.SchemaVersion(); v != BaseVersion {
		t.Fatalf("pre-migration version = %d, want %d", v, BaseVersion)
	}
	if _, err := pre.Exec(`INSERT INTO meta (key, value) VALUES ('keep', 'me')`); err != nil {
		t.Fatalf("insert meta: %v", err)
	}
	_ = pre.Close()

	up, err := Open(path)
	if err != nil {
		t.Fatalf("Open upgrade: %v", err)
	}
	defer func() { _ = up.Close() }()
	if v, _ := up.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
	if LatestVersion < 105 {
		t.Fatalf("LatestVersion = %d, want >= 105", LatestVersion)
	}
	var value string
	if err := up.QueryRow(`SELECT value FROM meta WHERE key = 'keep'`).Scan(&value); err != nil || value != "me" {
		t.Fatalf("existing row lost: value=%q err=%v", value, err)
	}
	for _, want := range []struct{ kind, name string }{
		{"table", "watchdogs"},
		{"index", "idx_watchdogs_status_next_fire"},
		{"index", "idx_watchdogs_target"},
	} {
		var name string
		if err := up.QueryRow(`SELECT name FROM sqlite_master WHERE type = ? AND name = ?`, want.kind, want.name).Scan(&name); err != nil {
			t.Fatalf("%s %s missing: %v", want.kind, want.name, err)
		}
	}

	// A store opened on the upgraded database can create/read a watchdog.
	store := up.NewStore()
	ctx := context.Background()
	w := shared.Watchdog{
		ID: "wd-after-upgrade", Name: "n", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerCallback, Message: "m", Status: shared.WatchdogActive,
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	if err := store.CreateWatchdog(ctx, w); err != nil {
		t.Fatalf("CreateWatchdog after upgrade: %v", err)
	}
	if _, ok, err := store.GetWatchdog(ctx, "wd-after-upgrade"); err != nil || !ok {
		t.Fatalf("GetWatchdog after upgrade ok=%v err=%v", ok, err)
	}
}
