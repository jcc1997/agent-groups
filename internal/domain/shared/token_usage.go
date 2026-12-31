package shared

// TokenUsage is the cumulative or per-turn token usage shape reported by
// runtimes. It counts tokens only; cost/money is intentionally not tracked.
type TokenUsage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
}

// AgentTokenUsage is one agent's cumulative persisted token usage.
type AgentTokenUsage struct {
	AgentID string `json:"agentId"`
	TokenUsage
	UpdatedAt string `json:"updatedAt"`
}

// AgentTokenUsageEvent is one append-only token usage write (issue 99). It is
// recorded alongside the cumulative agent_token_usage row so the dashboard can
// aggregate token consumption into time buckets. Historical writes before the
// event table existed have no rows here (the series starts from the first
// event and is not backfilled).
type AgentTokenUsageEvent struct {
	ID         int64  `json:"id"`
	AgentID    string `json:"agentId"`
	At         string `json:"at"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	Reasoning  int64  `json:"reasoning"`
	CacheRead  int64  `json:"cacheRead"`
	CacheWrite int64  `json:"cacheWrite"`
}

// Total is input + output + reasoning (the dashboard token consumption
// definition; cache read/write tokens are tracked but excluded).
func (e AgentTokenUsageEvent) Total() int64 {
	return e.Input + e.Output + e.Reasoning
}
