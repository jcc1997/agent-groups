package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- agent_sites (M7 site = currentRoomId; boss has no row) -----

const siteColumns = `agent_id, current_room_id, updated_at`

func scanSite(row scanner) (shared.Site, error) {
	var s shared.Site
	err := row.Scan(&s.AgentID, &s.CurrentRoomID, &s.UpdatedAt)
	return s, err
}

func (c *conn) GetSite(ctx context.Context, agentID string) (shared.Site, bool, error) {
	s, err := scanSite(c.queryRow(ctx, `SELECT `+siteColumns+` FROM agent_sites WHERE agent_id = ?`, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Site{}, false, nil
	}
	if err != nil {
		return shared.Site{}, false, err
	}
	return s, true, nil
}

func (c *conn) SetSite(ctx context.Context, agentID, roomID, updatedAt string) error {
	_, err := c.exec(ctx,
		`INSERT INTO agent_sites (agent_id, current_room_id, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(agent_id) DO UPDATE SET current_room_id = excluded.current_room_id, updated_at = excluded.updated_at`,
		agentID, roomID, updatedAt)
	return err
}

// DeleteSite removes one principal's site row (used for the boss row cleanup:
// boss has no site).
func (c *conn) DeleteSite(ctx context.Context, agentID string) error {
	_, err := c.exec(ctx, `DELETE FROM agent_sites WHERE agent_id = ?`, agentID)
	return err
}

func (c *conn) ListSites(ctx context.Context) ([]shared.Site, error) {
	rows, err := c.query(ctx, `SELECT `+siteColumns+` FROM agent_sites ORDER BY agent_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Site{}
	for rows.Next() {
		s, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ----- audit (M7 delegated_by + source columns) -----

func (c *conn) InsertAuditEntry(ctx context.Context, e shared.AuditEntry) error {
	if e.Detail == "" {
		e.Detail = "{}"
	}
	_, err := c.exec(ctx,
		`INSERT INTO audit_log (actor_id, action, target, detail, trace_id, created_at, delegated_by, source_room_id, source_message_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ActorID, e.Action, nullable(e.Target), e.Detail, nullable(e.TraceID), e.CreatedAt,
		nullable(e.DelegatedBy), nullable(e.SourceRoomID), nullable(e.SourceMessageID))
	return err
}

// CountAuditEntries counts system audit rows for one action + target since a
// timestamp. Used as durable quota state (agent recovery) without a new table.
func (c *conn) CountAuditEntries(ctx context.Context, action, target, since string) (int, error) {
	var n int
	err := c.queryRow(ctx,
		`SELECT count(*) FROM audit_log WHERE actor_id = 'system' AND action = ? AND target = ? AND created_at >= ?`,
		action, target, since).Scan(&n)
	return n, err
}

// ListAuditEntriesByTargets returns audit_log rows whose target is in targets,
// newest first by id (shared by GET /api/v1/issues/{id}/changes).
func (c *conn) ListAuditEntriesByTargets(ctx context.Context, targets []string, limit int) ([]shared.AuditEntry, error) {
	out := []shared.AuditEntry{}
	if len(targets) == 0 {
		return out, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(targets)), ",")
	args := make([]any, 0, len(targets)+1)
	for _, t := range targets {
		args = append(args, t)
	}
	args = append(args, limit)
	rows, err := c.query(ctx,
		`SELECT id, actor_id, action, COALESCE(target, ''), COALESCE(detail, '{}'), COALESCE(trace_id, ''),
		        created_at, COALESCE(delegated_by, ''), COALESCE(source_room_id, ''), COALESCE(source_message_id, '')
		   FROM audit_log
		  WHERE target IN (`+ph+`)
		  ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e shared.AuditEntry
		if err := rows.Scan(&e.ID, &e.ActorID, &e.Action, &e.Target, &e.Detail, &e.TraceID,
			&e.CreatedAt, &e.DelegatedBy, &e.SourceRoomID, &e.SourceMessageID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListAuditEntriesByActions returns audit_log rows whose action is in actions,
// optionally bounded to created_at in [since, until) when non-empty, oldest
// first (id ASC). A read-only aggregate helper (issue lead-time stages).
func (c *conn) ListAuditEntriesByActions(ctx context.Context, actions []string, since, until string, limit int) ([]shared.AuditEntry, error) {
	out := []shared.AuditEntry{}
	if len(actions) == 0 {
		return out, nil
	}
	if limit <= 0 {
		limit = 5000
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(actions)), ",")
	args := make([]any, 0, len(actions)+3)
	for _, a := range actions {
		args = append(args, a)
	}
	query := `SELECT id, actor_id, action, COALESCE(target, ''), COALESCE(detail, '{}'), COALESCE(trace_id, ''),
	                 created_at, COALESCE(delegated_by, ''), COALESCE(source_room_id, ''), COALESCE(source_message_id, '')
	            FROM audit_log
	           WHERE action IN (` + ph + `)`
	if strings.TrimSpace(since) != "" {
		query += ` AND created_at >= ?`
		args = append(args, since)
	}
	if strings.TrimSpace(until) != "" {
		query += ` AND created_at < ?`
		args = append(args, until)
	}
	query += ` ORDER BY id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e shared.AuditEntry
		if err := rows.Scan(&e.ID, &e.ActorID, &e.Action, &e.Target, &e.Detail, &e.TraceID,
			&e.CreatedAt, &e.DelegatedBy, &e.SourceRoomID, &e.SourceMessageID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
