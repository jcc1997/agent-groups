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
