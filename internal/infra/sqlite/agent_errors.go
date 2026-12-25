package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"agent-groups/internal/domain/shared"
)

// SetAgentLastError persists the diagnostic last error on the agents row.
func (c *conn) SetAgentLastError(ctx context.Context, id, message, kind, code, at string) error {
	_, err := c.exec(ctx,
		`UPDATE agents SET last_error = ?, last_error_kind = ?, last_error_code = ?, last_error_at = ? WHERE id = ?`,
		nullable(message), nullable(kind), nullable(code), nullable(at), id)
	return err
}

// ClearAgentLastError clears the persisted diagnostic last error.
func (c *conn) ClearAgentLastError(ctx context.Context, id string) error {
	_, err := c.exec(ctx,
		`UPDATE agents SET last_error = NULL, last_error_kind = NULL, last_error_code = NULL, last_error_at = NULL WHERE id = ?`, id)
	return err
}

// InsertAgentErrorEvent inserts one durable error episode row.
func (c *conn) InsertAgentErrorEvent(ctx context.Context, e shared.AgentErrorEvent) error {
	attempts := e.Attempts
	if attempts <= 0 {
		attempts = 1
	}
	_, err := c.exec(ctx,
		`INSERT INTO agent_error_events
		 (id, agent_id, role, runtime, model, node_id, kind, code, message, at, attempts, recovery_action, recovery_result, recovered_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.AgentID, e.Role, e.Runtime, e.Model, e.NodeID, e.Kind, e.Code, e.Message,
		e.At, attempts, e.RecoveryAction, e.RecoveryResult, nullable(e.RecoveredAt))
	return err
}

const agentErrorEventColumns = `id, agent_id, role, runtime, model, node_id, kind, code, message, at, attempts, recovery_action, recovery_result, recovered_at`

func scanAgentErrorEvent(row scanner) (shared.AgentErrorEvent, error) {
	var e shared.AgentErrorEvent
	var model, nodeID, recoveredAt sql.NullString
	err := row.Scan(&e.ID, &e.AgentID, &e.Role, &e.Runtime, &model, &nodeID, &e.Kind, &e.Code,
		&e.Message, &e.At, &e.Attempts, &e.RecoveryAction, &e.RecoveryResult, &recoveredAt)
	if err != nil {
		return e, err
	}
	e.Model = nullString(model)
	e.NodeID = nullString(nodeID)
	e.RecoveredAt = nullString(recoveredAt)
	return e, nil
}

// GetLatestAgentErrorEvent returns the most recently opened error episode.
func (c *conn) GetLatestAgentErrorEvent(ctx context.Context, agentID string) (shared.AgentErrorEvent, bool, error) {
	e, err := scanAgentErrorEvent(c.queryRow(ctx,
		`SELECT `+agentErrorEventColumns+` FROM agent_error_events WHERE agent_id = ? ORDER BY at DESC, rowid DESC LIMIT 1`, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.AgentErrorEvent{}, false, nil
	}
	if err != nil {
		return shared.AgentErrorEvent{}, false, err
	}
	return e, true, nil
}

// UpdateAgentErrorEvent writes the mutable recovery progress and latest
// target metadata of an episode.
func (c *conn) UpdateAgentErrorEvent(ctx context.Context, e shared.AgentErrorEvent) error {
	_, err := c.exec(ctx,
		`UPDATE agent_error_events SET runtime = ?, model = ?, node_id = ?, at = ?, attempts = ?, recovery_action = ?, recovery_result = ?, recovered_at = ?, message = ?, kind = ?, code = ? WHERE id = ?`,
		e.Runtime, e.Model, e.NodeID, e.At, e.Attempts, e.RecoveryAction, e.RecoveryResult, nullable(e.RecoveredAt), e.Message, e.Kind, e.Code, e.ID)
	return err
}

// ListAgentErrorEvents returns an agent's error episodes newest first.
func (c *conn) ListAgentErrorEvents(ctx context.Context, agentID string, limit int) ([]shared.AgentErrorEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := c.query(ctx,
		`SELECT `+agentErrorEventColumns+` FROM agent_error_events WHERE agent_id = ? ORDER BY at DESC, rowid DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.AgentErrorEvent{}
	for rows.Next() {
		e, err := scanAgentErrorEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
