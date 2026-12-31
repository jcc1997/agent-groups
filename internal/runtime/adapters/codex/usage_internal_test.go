package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agent-groups/internal/runtime/adapters/adapterutil"
)

// TestCodexUsageBaselineLoadsOnlyMatchingThread verifies the persisted
// thread-cumulative baseline is restored only for the same thread; a fresh
// thread starts from zero.
func TestCodexUsageBaselineLoadsOnlyMatchingThread(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, codexUsageBaselineFile)
	if err := os.WriteFile(path, []byte(`{"threadId":"thread-old","input":100,"output":50,"reasoning":7,"cacheRead":9,"cacheWrite":3}`), 0o600); err != nil {
		t.Fatalf("write usage state: %v", err)
	}
	fresh := &Adapter{agentDir: dir, threadID: "thread-new"}
	fresh.loadUsageBaseline()
	if fresh.usageBaseline != (adapterutil.TokenCounts{}) {
		t.Fatalf("fresh thread loaded old baseline: %+v", fresh.usageBaseline)
	}

	if err := os.WriteFile(path, []byte(`{"threadId":"thread-new","input":40,"output":20,"reasoning":2,"cacheRead":4,"cacheWrite":1}`), 0o600); err != nil {
		t.Fatalf("write matching usage state: %v", err)
	}
	fresh.loadUsageBaseline()
	want := adapterutil.TokenCounts{Input: 40, Output: 20, Reasoning: 2, CacheRead: 4, CacheWrite: 1}
	if fresh.usageBaseline != want {
		t.Fatalf("loaded baseline = %+v, want %+v", fresh.usageBaseline, want)
	}
}

// TestCodexTokenUsageBreakdownCounts pins the Codex TokenUsageBreakdown
// mapping: OpenAI inputTokens includes cachedInputTokens, while the shared
// shape keeps input exclusive of cache.read; negatives clamp to zero.
func TestCodexTokenUsageBreakdownCounts(t *testing.T) {
	b := codexTokenUsageBreakdown{
		InputTokens: 100, CachedInputTokens: 20,
		OutputTokens: 30, ReasoningOutputTokens: 5,
	}
	if got := b.counts(); got != (adapterutil.TokenCounts{Input: 80, Output: 30, Reasoning: 5, CacheRead: 20}) {
		t.Fatalf("breakdown counts = %+v, want input 80 output 30 reasoning 5 cacheRead 20", got)
	}
	if got := (codexTokenUsageBreakdown{CachedInputTokens: 50}).counts(); got.Input != 0 || got.CacheRead != 50 {
		t.Fatalf("cached-only breakdown = %+v, want input 0 cacheRead 50", got)
	}
	if got := (codexTokenUsageBreakdown{InputTokens: -5, OutputTokens: -1, ReasoningOutputTokens: -2, CachedInputTokens: -3}).counts(); got != (adapterutil.TokenCounts{}) {
		t.Fatalf("negative breakdown = %+v, want zero counts", got)
	}
}

// TestCodexOnTokenUsageUpdatedFiltersThreadAndStaleTurn verifies notifications
// from another thread are ignored entirely, a stale turn's notification still
// advances the baseline without being credited, and the active turn receives
// the delta (never reading tokenUsage.last).
func TestCodexOnTokenUsageUpdatedFiltersThreadAndStaleTurn(t *testing.T) {
	a := &Adapter{threadID: "thread-1", usageBaselineThread: "thread-1"}
	a.turns = newTestTurnEngine(a)
	startActiveTurn(a.turns, "req-2", "turn-2")

	a.onTokenUsageUpdated(json.RawMessage(`{"threadId":"thread-2","turnId":"turn-2","tokenUsage":{"total":{"inputTokens":100,"outputTokens":10}}}`))
	if a.usageSeen || a.usageBaseline != (adapterutil.TokenCounts{}) || a.turnUsage != (adapterutil.TokenCounts{}) {
		t.Fatalf("other thread notification mutated state: seen=%v baseline=%+v turn=%+v", a.usageSeen, a.usageBaseline, a.turnUsage)
	}

	a.onTokenUsageUpdated(json.RawMessage(`{"threadId":"thread-1","turnId":"turn-1","tokenUsage":{"total":{"inputTokens":50,"outputTokens":10}}}`))
	if a.usageSeen || a.turnUsage != (adapterutil.TokenCounts{}) {
		t.Fatalf("stale turn notification credited active turn: seen=%v turn=%+v", a.usageSeen, a.turnUsage)
	}
	if a.usageBaseline != (adapterutil.TokenCounts{Input: 50, Output: 10}) {
		t.Fatalf("baseline after stale notification = %+v, want input 50 output 10", a.usageBaseline)
	}

	a.onTokenUsageUpdated(json.RawMessage(`{"threadId":"thread-1","turnId":"turn-2","tokenUsage":{"total":{"inputTokens":80,"cachedInputTokens":10,"outputTokens":20,"reasoningOutputTokens":3},"last":{"inputTokens":999}}}`))
	want := adapterutil.TokenCounts{Input: 20, Output: 10, Reasoning: 3, CacheRead: 10}
	if !a.usageSeen || a.turnUsage != want {
		t.Fatalf("active turn usage = %+v (seen=%v), want %+v", a.turnUsage, a.usageSeen, want)
	}
}
