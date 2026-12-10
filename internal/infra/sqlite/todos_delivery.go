package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"agent-groups/internal/domain/shared"
)

// ----- todos -----

const todoColumns = `id, leader_id, kind, title, ref_id, context, status, created_at, resolved_at`

func scanTodo(row scanner) (shared.Todo, error) {
	var t shared.Todo
	var refID, resolvedAt sql.NullString
	var ctxJSON string
	err := row.Scan(&t.ID, &t.LeaderID, &t.Kind, &t.Title, &refID, &ctxJSON, &t.Status, &t.CreatedAt, &resolvedAt)
	if err != nil {
		return t, err
	}
	t.RefID = nullString(refID)
	t.ResolvedAt = nullString(resolvedAt)
	if ctxJSON == "" {
		ctxJSON = "{}"
	}
	t.Context = json.RawMessage(ctxJSON)
	return t, nil
}

func (c *conn) InsertTodo(ctx context.Context, t shared.Todo) error {
	_, err := c.exec(ctx,
		`INSERT INTO todos (id, leader_id, kind, title, ref_id, context, status, created_at, resolved_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.LeaderID, t.Kind, t.Title, nullable(t.RefID), jsonOrEmpty(t.Context), t.Status, t.CreatedAt, nullable(t.ResolvedAt))
	return err
}

func (c *conn) PendingTodo(ctx context.Context, leaderID string) (shared.Todo, bool, error) {
	t, err := scanTodo(c.queryRow(ctx,
		`SELECT `+todoColumns+` FROM todos WHERE leader_id = ? AND status = ? ORDER BY created_at LIMIT 1`,
		leaderID, shared.TodoPending))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Todo{}, false, nil
	}
	if err != nil {
		return shared.Todo{}, false, err
	}
	return t, true, nil
}

func (c *conn) TodoByRef(ctx context.Context, refID string) (shared.Todo, bool, error) {
	t, err := scanTodo(c.queryRow(ctx, `SELECT `+todoColumns+` FROM todos WHERE ref_id = ? LIMIT 1`, refID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Todo{}, false, nil
	}
	if err != nil {
		return shared.Todo{}, false, err
	}
	return t, true, nil
}

func (c *conn) CloseTodoByRef(ctx context.Context, refID, resolvedAt string) (int64, error) {
	res, err := c.exec(ctx,
		`UPDATE todos SET status = ?, resolved_at = ? WHERE ref_id = ? AND status = ?`,
		shared.TodoDone, resolvedAt, refID, shared.TodoPending)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (c *conn) ListTodos(ctx context.Context, status, leaderID string) ([]shared.Todo, error) {
	q := `SELECT ` + todoColumns + ` FROM todos WHERE 1 = 1`
	args := []any{}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	if leaderID != "" {
		q += ` AND leader_id = ?`
		args = append(args, leaderID)
	}
	q += ` ORDER BY created_at DESC LIMIT 200`
	rows, err := c.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Todo{}
	for rows.Next() {
		t, err := scanTodo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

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
