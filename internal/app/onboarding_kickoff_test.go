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
	if len(sends) != 1 || sends[0].text != onboardingKickoffText {
		t.Fatalf("kickoff sends = %+v, want exactly %q", sends, onboardingKickoffText)
	}
	for _, needle := range []string{"首次设置", "先开口", "Boss", "想做什么"} {
		if !strings.Contains(sends[0].text, needle) {
			t.Fatalf("kickoff text missing %q: %s", needle, sends[0].text)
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
	if len(sends) != 1 || sends[0].text != onboardingKickoffText {
		t.Fatalf("concurrent kickoff sends = %+v, want one", sends)
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("messages after concurrent kickoff = %d err=%v, want 0", count, err)
	}
}

func TestKickoffOnboardingFailureDoesNotBlockSettingsOrRepeat(t *testing.T) {
	t.Run("runtime send failure", func(t *testing.T) {
		env := newAppEnvWindow(t, 20*time.Millisecond)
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
		calls := t7WaitSendCalls(t, env, cosID, 1)
		if len(calls) != 1 || calls[0].text != onboardingKickoffText {
			t.Fatalf("kickoff send calls = %+v, want one attempt", calls)
		}
		// Settings persist and repeated completion returns success without a
		// second kickoff attempt.
		if cfg, _ := env.app.Settings(); !cfg.Onboarding.Completed {
			t.Fatalf("config onboarding.completed not persisted after failed kickoff")
		}
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion after failed kickoff: %v", err)
		}
		time.Sleep(80 * time.Millisecond)
		if calls = env.rt.sendCallsFor(cosID); len(calls) != 1 {
			t.Fatalf("kickoff attempts after repeat = %d, want 1", len(calls))
		}
	})

	t.Run("stopped cos", func(t *testing.T) {
		env := newAppEnvWindow(t, 20*time.Millisecond)
		cosID, _ := env.seedCoS()
		if err := env.store.UpdateAgentStatus(context.Background(), cosID, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("stop cos: %v", err)
		}
		cfg, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`))
		if err != nil || !cfg.Onboarding.Completed {
			t.Fatalf("complete onboarding with stopped cos = %+v err=%v", cfg.Onboarding, err)
		}
		time.Sleep(80 * time.Millisecond)
		if sends := env.rt.sendsFor(cosID); len(sends) != 0 {
			t.Fatalf("stopped cos received kickoff send: %+v", sends)
		}
		if _, _, err := env.app.UpdateSettings([]byte(`{"onboarding":{"completed":true}}`)); err != nil {
			t.Fatalf("repeat completion with stopped cos: %v", err)
		}
		var count int
		if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("messages with stopped cos = %d err=%v", count, err)
		}
	})
}
