package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"agent-groups/internal/domain/shared"
)

// ----- notices -----

const noticeColumns = `id, agent_id, kind, payload, priority, status, created_at, delivered_at`

func scanNotice(row scanner) (shared.Notice, error) {
	var n shared.Notice
	var payload string
	var deliveredAt sql.NullString
	err := row.Scan(&n.ID, &n.AgentID, &n.Kind, &payload, &n.Priority, &n.Status, &n.CreatedAt, &deliveredAt)
	if err != nil {
		return n, err
	}
	if payload == "" {
		payload = "{}"
	}
	n.Payload = json.RawMessage(payload)
	n.DeliveredAt = nullString(deliveredAt)
	return n, nil
}

func (c *conn) InsertNotice(ctx context.Context, n shared.Notice) error {
	_, err := c.exec(ctx,
		`INSERT INTO notices (id, agent_id, kind, payload, priority, status, created_at, delivered_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.AgentID, n.Kind, jsonOrEmpty(n.Payload), n.Priority, n.Status, n.CreatedAt, nullable(n.DeliveredAt))
	return err
}

func (c *conn) ListNotices(ctx context.Context, agentID, status string, limit int) ([]shared.Notice, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + noticeColumns + ` FROM notices WHERE agent_id = ?`
	args := []any{agentID}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY priority DESC, created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := c.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Notice{}
	for rows.Next() {
		n, err := scanNotice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (c *conn) PendingNotices(ctx context.Context, agentID string) ([]shared.Notice, error) {
	rows, err := c.query(ctx,
		`SELECT `+noticeColumns+` FROM notices WHERE agent_id = ? AND status = ? ORDER BY priority DESC, created_at LIMIT 50`,
		agentID, shared.NoticePending)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Notice{}
	for rows.Next() {
		n, err := scanNotice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (c *conn) MarkNoticesDelivered(ctx context.Context, ids []string, deliveredAt string) error {
	if len(ids) == 0 {
		return nil
	}
	ph, args := inPlaceholders(ids)
	args = append([]any{shared.NoticeDelivered, deliveredAt}, args...)
	_, err := c.exec(ctx,
		`UPDATE notices SET status = ?, delivered_at = ? WHERE id IN (`+ph+`)`, args...)
	return err
}

// ----- deliveries -----

func (c *conn) InsertDelivery(ctx context.Context, d shared.Delivery) error {
	_, err := c.exec(ctx,
		`INSERT INTO deliveries (id, agent_id, room_id, thread_root_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.AgentID, d.RoomID, nullable(d.ThreadRootID), d.MessageIDs, d.RequestedMode,
		nullable(d.AppliedMode), boolInt(d.Degraded), d.Status, d.Attempts, nullable(d.LastError), d.CreatedAt)
	return err
}

func (c *conn) UpdateDelivery(ctx context.Context, id, status, appliedMode string, degraded bool, lastError string) error {
	_, err := c.exec(ctx,
		`UPDATE deliveries SET status = ?, applied_mode = CASE WHEN ? = '' THEN applied_mode ELSE ? END, degraded = ?, last_error = ?, attempts = attempts + 1 WHERE id = ?`,
		status, appliedMode, appliedMode, boolInt(degraded), nullable(lastError), id)
	return err
}

// FinalizeDelivery sets the terminal status without incrementing attempts.
func (c *conn) FinalizeDelivery(ctx context.Context, id, status, appliedMode, lastError string) error {
	_, err := c.exec(ctx,
		`UPDATE deliveries SET status = ?, applied_mode = CASE WHEN ? = '' THEN applied_mode ELSE ? END, last_error = ? WHERE id = ?`,
		status, appliedMode, appliedMode, nullable(lastError), id)
	return err
}

// ListDeliveriesByStatus returns deliveries for restart recovery (oldest first).
func (c *conn) ListDeliveriesByStatus(ctx context.Context, status string, limit int) ([]shared.Delivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := c.query(ctx,
		`SELECT id, agent_id, room_id, thread_root_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at
		 FROM deliveries WHERE status = ? ORDER BY created_at LIMIT ?`, status, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Delivery{}
	for rows.Next() {
		var d shared.Delivery
		var threadRoot, applied, lastErr sql.NullString
		var degraded int
		err := rows.Scan(&d.ID, &d.AgentID, &d.RoomID, &threadRoot, &d.MessageIDs, &d.RequestedMode,
			&applied, &degraded, &d.Status, &d.Attempts, &lastErr, &d.CreatedAt)
		if err != nil {
			return nil, err
		}
		d.ThreadRootID = nullString(threadRoot)
		d.AppliedMode = nullString(applied)
		d.Degraded = degraded != 0
		d.LastError = nullString(lastErr)
		out = append(out, d)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
