package adapterutil

// TokenCounts is the shared per-turn / cumulative token counter shape used by
// the adapters. It tracks tokens only; cost is never part of it.
type TokenCounts struct {
	Input      int64
	Output     int64
	Reasoning  int64
	CacheRead  int64
	CacheWrite int64
}

// Add returns the per-field sum of t and other without modifying either.
func (t TokenCounts) Add(other TokenCounts) TokenCounts {
	return TokenCounts{
		Input:      t.Input + other.Input,
		Output:     t.Output + other.Output,
		Reasoning:  t.Reasoning + other.Reasoning,
		CacheRead:  t.CacheRead + other.CacheRead,
		CacheWrite: t.CacheWrite + other.CacheWrite,
	}
}

// IsZero reports whether all five counters are zero.
func (t TokenCounts) IsZero() bool {
	return t.Input == 0 && t.Output == 0 && t.Reasoning == 0 && t.CacheRead == 0 && t.CacheWrite == 0
}

// AsMap renders the shared runtime.Event usage payload shape (cache nested),
// matching the codex / opencode / pi adapters. The key set is fixed to the
// five token counters; no cost or total is ever included.
func (t TokenCounts) AsMap() map[string]any {
	return map[string]any{
		"input":     t.Input,
		"output":    t.Output,
		"reasoning": t.Reasoning,
		"cache": map[string]any{
			"read":  t.CacheRead,
			"write": t.CacheWrite,
		},
	}
}

// Delta subtracts the previous cumulative baseline (prev) from t, the current
// cumulative counter. A counter that went backwards (session reset/rollback)
// uses the current value as its delta; each field is handled independently.
func (t TokenCounts) Delta(prev TokenCounts) TokenCounts {
	sub := func(cur, base int64) int64 {
		if cur >= base {
			return cur - base
		}
		return cur
	}
	return TokenCounts{
		Input:      sub(t.Input, prev.Input),
		Output:     sub(t.Output, prev.Output),
		Reasoning:  sub(t.Reasoning, prev.Reasoning),
		CacheRead:  sub(t.CacheRead, prev.CacheRead),
		CacheWrite: sub(t.CacheWrite, prev.CacheWrite),
	}
}

// ClampNonNegative returns a copy with any negative counter replaced by zero.
func (t TokenCounts) ClampNonNegative() TokenCounts {
	clamp := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	return TokenCounts{
		Input:      clamp(t.Input),
		Output:     clamp(t.Output),
		Reasoning:  clamp(t.Reasoning),
		CacheRead:  clamp(t.CacheRead),
		CacheWrite: clamp(t.CacheWrite),
	}
}
