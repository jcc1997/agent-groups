package opencode

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// TestPersistedUsageBaselineLoadsOnlyMatchingSession verifies the persisted
// session-cumulative baseline is restored only for the same session; a fresh
// session starts from zero.
func TestPersistedUsageBaselineLoadsOnlyMatchingSession(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, sessionUsageFile)
	if err := os.WriteFile(path, []byte(`{"sessionId":"ses_old","input":100,"output":50,"reasoning":7,"cacheRead":9,"cacheWrite":3}`), 0o600); err != nil {
		t.Fatalf("write usage state: %v", err)
	}
	fresh := &Adapter{configDir: dir, sessionID: "ses_new"}
	fresh.loadSessionUsage()
	if len(fresh.sessionUsage) != 0 {
		t.Fatalf("fresh session loaded old baseline: %#v", fresh.sessionUsage)
	}

	if err := os.WriteFile(path, []byte(`{"sessionId":"ses_new","input":40,"output":20,"reasoning":2,"cacheRead":4,"cacheWrite":1}`), 0o600); err != nil {
		t.Fatalf("write matching usage state: %v", err)
	}
	fresh.loadSessionUsage()
	want := adapterutil.TokenCounts{Input: 40, Output: 20, Reasoning: 2, CacheRead: 4, CacheWrite: 1}
	if got := fresh.sessionUsage["ses_new"]; got != want {
		t.Fatalf("loaded baseline = %+v, want %+v", got, want)
	}
}

// TestUsageNotCreditedWhileStaleOrCancelBarrier verifies a usage update is
// not credited to the active turn while the stale/cancel barrier is set, but
// still advances the persisted baseline so the next delta starts there.
func TestUsageNotCreditedWhileStaleOrCancelBarrier(t *testing.T) {
	cases := []struct {
		name  string
		block func(*turnState)
	}{
		{"awaiting_execution_start", func(t *turnState) { t.awaitingExecutionStart = true }},
		{"timed_out", func(t *turnState) { t.timedOut = true }},
		{"cancel_requested", func(t *turnState) { t.cancelRequested = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			a := &Adapter{
				sessionID:   "ses_active",
				turnTimeout: time.Hour,
				stopCh:      make(chan struct{}),
				emit:        adapterutil.NewEmitter(io.Discard),
				configDir:   dir,
			}
			defer close(a.stopCh)
			engine := attachUnitTurnEngine(a, nil)
			engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "unit"}, "followup")
			defer engine.StopTurnTimer()
			turn := unitTurnState()
			tc.block(turn)
			a.turn = turn

			a.handleEvent(opencodeEvent{Type: "session.usage.updated", Data: json.RawMessage(
				`{"sessionID":"ses_active","cost":0,"tokens":{"input":50,"output":10,"reasoning":1,"cache":{"read":2,"write":3}}}`)})
			if turn.usageSeen || turn.tokens != (adapterutil.TokenCounts{}) {
				t.Fatalf("blocked usage credited to turn: seen=%v tokens=%+v", turn.usageSeen, turn.tokens)
			}
			wantBase := adapterutil.TokenCounts{Input: 50, Output: 10, Reasoning: 1, CacheRead: 2, CacheWrite: 3}
			if got := a.sessionUsage["ses_active"]; got != wantBase {
				t.Fatalf("baseline after blocked usage = %+v, want %+v", got, wantBase)
			}
			restored := &Adapter{configDir: dir, sessionID: "ses_active"}
			restored.loadSessionUsage()
			if got := restored.sessionUsage["ses_active"]; got != wantBase {
				t.Fatalf("persisted baseline after blocked usage = %+v, want %+v", got, wantBase)
			}

			// Clear the barrier: the next cumulative update credits only its delta.
			turn.awaitingExecutionStart = false
			turn.timedOut = false
			turn.cancelRequested = false
			a.handleEvent(opencodeEvent{Type: "session.usage.updated", Data: json.RawMessage(
				`{"sessionID":"ses_active","cost":0,"tokens":{"input":70,"output":20,"reasoning":1,"cache":{"read":2,"write":3}}}`)})
			if !turn.usageSeen || turn.tokens != (adapterutil.TokenCounts{Input: 20, Output: 10}) {
				t.Fatalf("post-barrier usage = seen:%v tokens:%+v, want 20/10", turn.usageSeen, turn.tokens)
			}
		})
	}
}

// TestParseTokenCountsNestedCachePrecedence verifies top-level cacheRead /
// cache_read fallbacks never overwrite a parsed nested cache.read, while a
// missing nested value still falls back.
func TestParseTokenCountsNestedCachePrecedence(t *testing.T) {
	got, ok := parseTokenCounts(map[string]any{
		"input": float64(1), "output": float64(2), "reasoning": float64(3),
		"cache":       map[string]any{"read": float64(4)},
		"cacheRead":   float64(99),
		"cache_read":  float64(98),
		"cacheWrite":  float64(5),
		"cache_write": float64(97),
	})
	if !ok {
		t.Fatalf("parseTokenCounts ok = false")
	}
	want := adapterutil.TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}
	if got != want {
		t.Fatalf("parseTokenCounts = %+v, want %+v", got, want)
	}

	fallback, ok := parseTokenCounts(map[string]any{
		"input": float64(7), "cacheRead": float64(6), "cache_write": float64(8),
	})
	if !ok {
		t.Fatalf("fallback parseTokenCounts ok = false")
	}
	if want := (adapterutil.TokenCounts{Input: 7, CacheRead: 6, CacheWrite: 8}); fallback != want {
		t.Fatalf("fallback = %+v, want %+v", fallback, want)
	}
}
