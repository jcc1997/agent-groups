package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"agent-groups/internal/domain/shared"
)

const agentTokenUsageColumns = `agent_id, input, output, reasoning, cache_read, cache_write, updated_at`

func nonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

// AddAgentTokenUsage accumulates one turn's token usage into the agent's
// persisted cumulative row (upsert: insert or add each counter). Negative
// counters are clamped to 0.
func (c *conn) AddAgentTokenUsage(ctx context.Context, agentID string, usage shared.TokenUsage, updatedAt string) error {
	usage.Input = nonNegative(usage.Input)
	usage.Output = nonNegative(usage.Output)
	usage.Reasoning = nonNegative(usage.Reasoning)
	usage.CacheRead = nonNegative(usage.CacheRead)
	usage.CacheWrite = nonNegative(usage.CacheWrite)
	_, err := c.exec(ctx,
		`INSERT INTO agent_token_usage (agent_id, input, output, reasoning, cache_read, cache_write, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(agent_id) DO UPDATE SET
		   input = input + excluded.input,
		   output = output + excluded.output,
		   reasoning = reasoning + excluded.reasoning,
		   cache_read = cache_read + excluded.cache_read,
		   cache_write = cache_write + excluded.cache_write,
		   updated_at = excluded.updated_at`,
		agentID, usage.Input, usage.Output, usage.Reasoning, usage.CacheRead, usage.CacheWrite, updatedAt)
	return err
}

func scanAgentTokenUsage(row scanner) (shared.AgentTokenUsage, error) {
	var u shared.AgentTokenUsage
	err := row.Scan(&u.AgentID, &u.Input, &u.Output, &u.Reasoning, &u.CacheRead, &u.CacheWrite, &u.UpdatedAt)
	return u, err
}

// GetAgentTokenUsage returns one agent's cumulative token usage, if recorded.
func (c *conn) GetAgentTokenUsage(ctx context.Context, agentID string) (shared.AgentTokenUsage, bool, error) {
	u, err := scanAgentTokenUsage(c.queryRow(ctx,
		`SELECT `+agentTokenUsageColumns+` FROM agent_token_usage WHERE agent_id = ?`, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.AgentTokenUsage{}, false, nil
	}
	if err != nil {
		return shared.AgentTokenUsage{}, false, err
	}
	return u, true, nil
}

// ListAgentTokenUsage returns every recorded agent's cumulative token usage,
// ordered by agent_id for deterministic output.
func (c *conn) ListAgentTokenUsage(ctx context.Context) ([]shared.AgentTokenUsage, error) {
	rows, err := c.query(ctx,
		`SELECT `+agentTokenUsageColumns+` FROM agent_token_usage ORDER BY agent_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.AgentTokenUsage{}
	for rows.Next() {
		u, err := scanAgentTokenUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
