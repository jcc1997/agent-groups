package sqlite

import (
	"context"

	"agent-groups/internal/domain/shared"
)

const agentTokenUsageEventColumns = `id, agent_id, at, input, output, reasoning, cache_read, cache_write`

// AddAgentTokenUsageEvent appends one token usage write to the time-series log
// (issue 99). Negative counters are clamped to 0, mirroring the cumulative
// AddAgentTokenUsage upsert.
func (c *conn) AddAgentTokenUsageEvent(ctx context.Context, ev shared.AgentTokenUsageEvent) error {
	_, err := c.exec(ctx,
		`INSERT INTO agent_token_usage_events (agent_id, at, input, output, reasoning, cache_read, cache_write)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ev.AgentID,
		ev.At,
		nonNegative(ev.Input), nonNegative(ev.Output), nonNegative(ev.Reasoning),
		nonNegative(ev.CacheRead), nonNegative(ev.CacheWrite),
	)
	return err
}

// ListAgentTokenUsageEvents returns the token usage events at or after `since`
// (an empty since returns everything), ordered by at then id for deterministic
// aggregation.
func (c *conn) ListAgentTokenUsageEvents(ctx context.Context, since string) ([]shared.AgentTokenUsageEvent, error) {
	query := `SELECT ` + agentTokenUsageEventColumns + ` FROM agent_token_usage_events`
	args := []any{}
	if since != "" {
		query += ` WHERE at >= ?`
		args = append(args, since)
	}
	query += ` ORDER BY at, id`
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.AgentTokenUsageEvent{}
	for rows.Next() {
		var ev shared.AgentTokenUsageEvent
		if err := rows.Scan(
			&ev.ID, &ev.AgentID, &ev.At,
			&ev.Input, &ev.Output, &ev.Reasoning, &ev.CacheRead, &ev.CacheWrite,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
