package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func t7WaitSendCalls(t *testing.T, env *appEnv, agentID string, n int) []fakeSend {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if calls := env.rt.sendCallsFor(agentID); len(calls) >= n {
			return calls
		}
		time.Sleep(5 * time.Millisecond)
	}
	return env.rt.sendCallsFor(agentID)
}

func TestKickoffOnboardingOnceNoFakeBossMessageAndRestartMarker(t *testing.T) {
	env := newAppEnvWindow(t, 20*time.Millisecond)
	ctx := context.Background()
	cosID, _ := env.seedCoS()

	var before int
	if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&before); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	cfg, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
	if err != nil || !cfg.Onboarding.Completed {
		t.Fatalf("complete onboarding = %+v err=%v", cfg.Onboarding, err)
	}
	sends := env.waitSends(cosID, 1)
	if len(sends) != 1 || stripInstructionRefresh(sends[0].text) != onboardingKickoffText {
		t.Fatalf("kickoff sends = %+v, want exactly %q", sends, onboardingKickoffText)
	}
	trigger := stripInstructionRefresh(sends[0].text)
	for _, needle := range []string{"首次设置", "完成"} {
		if !strings.Contains(trigger, needle) {
			t.Fatalf("kickoff text missing %q: %s", needle, trigger)
		}
	}
	// Hub only emits the completion event; the CoS conversation/project-intake
	// flow lives in the chat-requirements / kickoff-project skills (the
	// appended instruction-refresh block is not part of the trigger).
	for _, workflow := range []string{"Track", "Playbook", "打招呼", "方向选项"} {
		if strings.Contains(trigger, workflow) {
			t.Fatalf("kickoff trigger must not hardcode workflow %q: %s", workflow, trigger)
		}
	}
	// The kickoff is a system delivery, never a fake Boss/CoS message row.
	var after int
	if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&after); err != nil || after != before {
		t.Fatalf("messages after kickoff = %d err=%v, want %d (no fake Boss message)", after, err, before)
	}
	var marker string
	if err := env.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, onboardingKickoffMetaKey).Scan(&marker); err != nil || marker == "" {
		t.Fatalf("persistent kickoff marker = %q err=%v", marker, err)
	}

	// Repeated completion PATCH is idempotent.
	if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
		t.Fatalf("repeat complete onboarding: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if sends = env.rt.sendsFor(cosID); len(sends) != 1 {
		t.Fatalf("sends after repeated PATCH = %d, want 1", len(sends))
	}

	// Simulate a Hub restart: toggle config false, build a fresh App over the
	// same data dir/store (fresh dispatcher + page registry), then complete
	// again. The durable meta marker suppresses a second kickoff.
	if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":false}}`)); err != nil {
		t.Fatalf("reopen onboarding: %v", err)
	}
	app2 := New(Deps{
		Store: env.store, Runtime: env.rt, DataDir: env.dir, Version: "test",
		MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: 20 * time.Millisecond, MCPQPS: 100000,
	})
	cfg2, _, err := app2.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
	if err != nil || !cfg2.Onboarding.Completed {
		t.Fatalf("restart complete onboarding = %+v err=%v", cfg2.Onboarding, err)
	}
	time.Sleep(100 * time.Millisecond)
	if sends = env.rt.sendsFor(cosID); len(sends) != 1 {
		t.Fatalf("sends after restart completion = %d, want 1 (durable marker)", len(sends))
	}
	app2.Shutdown(ctx)
}

func TestKickoffOnboardingConcurrentSingleSend(t *testing.T) {
	env := newAppEnvWindow(t, 20*time.Millisecond)
	cosID, _ := env.seedCoS()
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
			if err != nil {
				errs <- err
				return
			}
			if !cfg.Onboarding.Completed {
				errs <- shared.InternalErr("completed not persisted")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent complete onboarding: %v", err)
	}
	_ = env.waitSends(cosID, 1)
	time.Sleep(100 * time.Millisecond)
	sends := env.rt.sendsFor(cosID)
	if len(sends) != 1 || stripInstructionRefresh(sends[0].text) != onboardingKickoffText {
		t.Fatalf("concurrent kickoff sends = %+v, want one", sends)
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("messages after concurrent kickoff = %d err=%v, want 0", count, err)
	}
}

func t7KickoffRows(t *testing.T, env *appEnv, agentID string) []shared.Delivery {
	t.Helper()
	ctx := context.Background()
	out := []shared.Delivery{}
	for _, status := range []string{
		shared.DeliveryPending, shared.DeliveryDispatched, shared.DeliveryApplied, shared.DeliveryFailed,
	} {
		rows, err := env.store.ListDeliveriesByStatus(ctx, status, 100)
		if err != nil {
			t.Fatalf("list deliveries %s: %v", status, err)
		}
		for _, row := range rows {
			if row.AgentID == agentID && row.RoomID == "system" {
				out = append(out, row)
			}
		}
	}
	return out
}

func t7AssertKickoffRow(t *testing.T, env *appEnv, cosID, wantStatus string) shared.Delivery {
	t.Helper()
	rows := t7KickoffRows(t, env, cosID)
	if len(rows) != 1 {
		t.Fatalf("kickoff system delivery rows = %d (%+v), want 1", len(rows), rows)
	}
	row := rows[0]
	if row.Status != wantStatus {
		t.Fatalf("kickoff row status = %q, want %q (row=%+v)", row.Status, wantStatus, row)
	}
	if row.NoticeSnapshot == "" {
		t.Fatalf("kickoff row has no noticeSnapshot: %+v", row)
	}
	snap, ok := parseNoticeSnapshot(row.NoticeSnapshot)
	if !ok || stripInstructionRefresh(snap.Text) != onboardingKickoffText {
		t.Fatalf("kickoff snapshot = %+v ok=%v, want text %q", snap, ok, onboardingKickoffText)
	}
	return row
}

func TestKickoffOnboardingFailureDoesNotBlockSettingsOrRepeat(t *testing.T) {
	t.Run("runtime transport failure stays pending and explicit replay applies once", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) {
			d.DeliveryWindow = 20 * time.Millisecond
			d.DeliveryPendingRetryBase = time.Hour
			d.DeliveryPendingRetryMax = time.Hour
		})
		ctx := context.Background()
		cosID, _ := env.seedCoS()
		env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		started := time.Now()
		cfg, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
		if err != nil || !cfg.Onboarding.Completed {
			t.Fatalf("complete onboarding during runtime failure = %+v err=%v", cfg.Onboarding, err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("settings save blocked on delivery for %v", elapsed)
		}
		// Wait deterministically for the failed kickoff attempt to settle: the
		// send call happened and the replayable delivery row is back to pending.
		// The row transiently flips pending->dispatched->pending around the send
		// attempt, so a status-by-status read taken mid-flip can miss it.
		waitUntil(t, "kickoff failed attempt leaves pending delivery row", func() bool {
			if len(env.rt.sendCallsFor(cosID)) < 1 {
				return false
			}
			rows := t7KickoffRows(t, env, cosID)
			return len(rows) == 1 && rows[0].Status == shared.DeliveryPending
		})
		calls := env.rt.sendCallsFor(cosID)
		if len(calls) != 1 || stripInstructionRefresh(calls[0].text) != onboardingKickoffText {
			t.Fatalf("kickoff send calls = %+v, want one attempt", calls)
		}
		row := t7AssertKickoffRow(t, env, cosID, shared.DeliveryPending)
		if row.Seq <= 0 || row.Attempts < 1 {
			t.Fatalf("pending kickoff row missing seq/attempt evidence: %+v", row)
		}
		if cfg, _ := env.app.Settings(); !cfg.Onboarding.Completed {
			t.Fatalf("config onboarding.completed not persisted after failed kickoff")
		}
		// Repeated completion does not claim the marker again or add a row.
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion after failed kickoff: %v", err)
		}
		time.Sleep(80 * time.Millisecond)
		if calls = env.rt.sendCallsFor(cosID); len(calls) != 1 {
			t.Fatalf("kickoff attempts after repeat = %d, want 1", len(calls))
		}
		if got := t7KickoffRows(t, env, cosID); len(got) != 1 || got[0].ID != row.ID || got[0].Seq != row.Seq {
			t.Fatalf("kickoff rows after repeat = %+v, want same pending row %s/%d", got, row.ID, row.Seq)
		}

		// Runtime recovers and CoS is idle: explicit replay resends the same row
		// and seq, finalizes applied, and delivers kickoff exactly once.
		if err := env.store.UpdateAgentStatus(ctx, cosID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("set cos idle before replay: %v", err)
		}
		env.rt.setSendErr(nil)
		unlock := env.app.lockAgentDelivery(cosID)
		remaining := env.app.replayPendingForAgentLocked(ctx, cosID)
		unlock()
		if remaining {
			t.Fatalf("kickoff replay still reports pending rows")
		}
		applied := t7AssertKickoffRow(t, env, cosID, shared.DeliveryApplied)
		if applied.ID != row.ID || applied.Seq != row.Seq {
			t.Fatalf("replayed kickoff row = %s/%d, want same row/seq %s/%d", applied.ID, applied.Seq, row.ID, row.Seq)
		}
		// One failed wire attempt plus one successful replay attempt.
		if calls = env.rt.sendCallsFor(cosID); len(calls) != 2 {
			t.Fatalf("kickoff send attempts after replay = %d, want 2 (fail+success)", len(calls))
		}
		sends := env.rt.sendsFor(cosID)
		if len(sends) != 1 || stripInstructionRefresh(sends[0].text) != onboardingKickoffText {
			t.Fatalf("kickoff successful sends = %+v, want exactly one", sends)
		}
		var count int
		if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("messages after kickoff replay = %d err=%v, want 0", count, err)
		}
		// Replay again and repeat PATCH after applied: no second kickoff.
		unlock = env.app.lockAgentDelivery(cosID)
		remaining = env.app.replayPendingForAgentLocked(ctx, cosID)
		unlock()
		if remaining {
			t.Fatalf("applied kickoff row still reported pending")
		}
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion after kickoff applied: %v", err)
		}
		time.Sleep(60 * time.Millisecond)
		if sends = env.rt.sendsFor(cosID); len(sends) != 1 {
			t.Fatalf("kickoff sends after replay+PATCH = %d, want 1", len(sends))
		}
		if got := t7KickoffRows(t, env, cosID); len(got) != 1 || got[0].ID != row.ID || got[0].Status != shared.DeliveryApplied {
			t.Fatalf("kickoff rows after replay+PATCH = %+v, want single applied row", got)
		}
	})

	t.Run("transport failure auto-drain retries same row once", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) {
			d.DeliveryWindow = 20 * time.Millisecond
			d.DeliveryPendingRetryBase = 20 * time.Millisecond
			d.DeliveryPendingRetryMax = 80 * time.Millisecond
		})
		ctx := context.Background()
		cosID, _ := env.seedCoS()
		if err := env.store.UpdateAgentStatus(ctx, cosID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("set cos idle: %v", err)
		}
		env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("complete onboarding during transport failure: %v", err)
		}
		// Wait deterministically for the first failed kickoff attempt to settle:
		// the send call happened and the replayable delivery row is back to
		// pending. The row transiently flips pending->dispatched->pending around
		// the send attempt, so a status-by-status read taken mid-flip can miss it.
		waitUntil(t, "kickoff delivery row pending after failed send attempt", func() bool {
			if len(env.rt.sendCallsFor(cosID)) < 1 {
				return false
			}
			rows := t7KickoffRows(t, env, cosID)
			return len(rows) == 1 && rows[0].Status == shared.DeliveryPending
		})
		row := t7AssertKickoffRow(t, env, cosID, shared.DeliveryPending)

		env.rt.setSendErr(nil)
		waitUntil(t, "auto-drain kickoff success", func() bool {
			sends := env.rt.sendsFor(cosID)
			return len(sends) == 1 && stripInstructionRefresh(sends[0].text) == onboardingKickoffText
		})
		waitUntil(t, "kickoff row applied after auto-drain", func() bool {
			got, found, err := env.store.GetDelivery(ctx, row.ID)
			return err == nil && found && got.Status == shared.DeliveryApplied && got.Seq == row.Seq
		})
		time.Sleep(120 * time.Millisecond)
		if sends := env.rt.sendsFor(cosID); len(sends) != 1 {
			t.Fatalf("auto-drain repeated kickoff sends = %+v, want one", sends)
		}
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion after auto-drain: %v", err)
		}
		time.Sleep(60 * time.Millisecond)
		if sends := env.rt.sendsFor(cosID); len(sends) != 1 {
			t.Fatalf("repeat PATCH after auto-drain sent kickoff again: %+v", sends)
		}
		got := t7AssertKickoffRow(t, env, cosID, shared.DeliveryApplied)
		if got.ID != row.ID || got.Seq != row.Seq {
			t.Fatalf("auto-drain row = %s/%d, want same %s/%d", got.ID, got.Seq, row.ID, row.Seq)
		}
	})

	t.Run("terminal failure is failed and delivery.failed is visible", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) {
			d.DeliveryWindow = 20 * time.Millisecond
			d.DeliveryPendingRetryBase = time.Hour
			d.DeliveryPendingRetryMax = time.Hour
		})
		cosID, _ := env.seedCoS()
		env.rt.setSendErr(shared.NewError(shared.CodeRuntimeUnavailable, "runtime unavailable"))
		before := env.app.Bus().LastID()
		started := time.Now()
		cfg, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
		if err != nil || !cfg.Onboarding.Completed {
			t.Fatalf("complete onboarding during terminal failure = %+v err=%v", cfg.Onboarding, err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("settings save blocked on terminal delivery failure for %v", elapsed)
		}
		waitUntil(t, "terminal kickoff row failed", func() bool {
			return len(t7KickoffRows(t, env, cosID)) == 1 && t7KickoffRows(t, env, cosID)[0].Status == shared.DeliveryFailed
		})
		waitUntil(t, "terminal kickoff delivery.failed event", func() bool {
			return deliveryEventTypes(env.app, before)["delivery.failed"] > 0
		})
		row := t7AssertKickoffRow(t, env, cosID, shared.DeliveryFailed)
		if row.ID == "" || row.Seq <= 0 {
			t.Fatalf("failed kickoff row missing identity: %+v", row)
		}
		if sends := env.rt.sendsFor(cosID); len(sends) != 0 {
			t.Fatalf("terminal failure sent kickoff: %+v", sends)
		}
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion after terminal failure: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
		if calls := env.rt.sendCallsFor(cosID); len(calls) != 1 {
			t.Fatalf("terminal failure attempts after repeat = %d, want 1", len(calls))
		}
		if got := t7KickoffRows(t, env, cosID); len(got) != 1 || got[0].ID != row.ID || got[0].Status != shared.DeliveryFailed {
			t.Fatalf("terminal failure rows after repeat = %+v, want same failed row", got)
		}
	})

	t.Run("stopped cos does not block and delivery.failed event is visible", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) {
			d.DeliveryWindow = 20 * time.Millisecond
			d.DeliveryPendingRetryBase = time.Hour
			d.DeliveryPendingRetryMax = time.Hour
		})
		cosID, _ := env.seedCoS()
		if err := env.store.UpdateAgentStatus(context.Background(), cosID, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("stop cos: %v", err)
		}
		before := env.app.Bus().LastID()
		started := time.Now()
		cfg, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
		if err != nil || !cfg.Onboarding.Completed {
			t.Fatalf("complete onboarding with stopped cos = %+v err=%v", cfg.Onboarding, err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("settings save blocked with stopped cos for %v", elapsed)
		}
		waitUntil(t, "stopped cos kickoff delivery.failed event", func() bool {
			return deliveryEventTypes(env.app, before)["delivery.failed"] > 0
		})
		time.Sleep(60 * time.Millisecond)
		if sends := env.rt.sendsFor(cosID); len(sends) != 0 {
			t.Fatalf("stopped cos received kickoff send: %+v", sends)
		}
		if calls := env.rt.sendCallsFor(cosID); len(calls) != 0 {
			t.Fatalf("stopped cos kickoff attempts = %+v, want 0", calls)
		}
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion with stopped cos: %v", err)
		}
		time.Sleep(60 * time.Millisecond)
		if calls := env.rt.sendCallsFor(cosID); len(calls) != 0 {
			t.Fatalf("repeated PATCH with stopped cos attempted send: %+v", calls)
		}
		var count int
		if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("messages with stopped cos = %d err=%v, want 0", count, err)
		}
	})
}
