package sqlite

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
)

// patrol storage (#148, schema v109).

const patrolStateColumns = `key, rule, subject_id, target_agent_id, first_seen_at,
	last_notified_at, notify_count, updated_at`

func scanPatrolState(scanner interface{ Scan(...any) error }) (shared.PatrolState, error) {
	var s shared.PatrolState
	if err := scanner.Scan(
		&s.Key, &s.Rule, &s.SubjectID, &s.TargetAgentID, &s.FirstSeenAt,
		&s.LastNotifiedAt, &s.NotifyCount, &s.UpdatedAt,
	); err != nil {
		return shared.PatrolState{}, err
	}
	return s, nil
}

// ListPatrolStates returns every patrol state row ordered by key.
func (c *conn) ListPatrolStates(ctx context.Context) ([]shared.PatrolState, error) {
	rows, err := c.query(ctx,
		`SELECT `+patrolStateColumns+` FROM patrol_state ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.PatrolState{}
	for rows.Next() {
		s, err := scanPatrolState(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpsertPatrolState inserts or replaces one patrol state row by key.
func (c *conn) UpsertPatrolState(ctx context.Context, s shared.PatrolState) error {
	_, err := c.exec(ctx,
		`INSERT INTO patrol_state (`+patrolStateColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   rule = excluded.rule,
		   subject_id = excluded.subject_id,
		   target_agent_id = excluded.target_agent_id,
		   first_seen_at = excluded.first_seen_at,
		   last_notified_at = excluded.last_notified_at,
		   notify_count = excluded.notify_count,
		   updated_at = excluded.updated_at`,
		s.Key, s.Rule, s.SubjectID, s.TargetAgentID, s.FirstSeenAt,
		s.LastNotifiedAt, s.NotifyCount, s.UpdatedAt)
	return err
}

// DeletePatrolStates removes the given keys; an empty list is a no-op.
func (c *conn) DeletePatrolStates(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(keys)), ",")
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	_, err := c.exec(ctx, `DELETE FROM patrol_state WHERE key IN (`+placeholders+`)`, args...)
	return err
}

const patrolRunColumns = `id, kind, name, status, note, url, started_at, updated_at, finished_at`

func scanPatrolRun(scanner interface{ Scan(...any) error }) (shared.PatrolRun, error) {
	var r shared.PatrolRun
	if err := scanner.Scan(
		&r.ID, &r.Kind, &r.Name, &r.Status, &r.Note, &r.URL,
		&r.StartedAt, &r.UpdatedAt, &r.FinishedAt,
	); err != nil {
		return shared.PatrolRun{}, err
	}
	return r, nil
}

// CreatePatrolRun inserts one release/verify run (id is the primary key).
func (c *conn) CreatePatrolRun(ctx context.Context, r shared.PatrolRun) error {
	_, err := c.exec(ctx,
		`INSERT INTO patrol_runs (`+patrolRunColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Kind, r.Name, r.Status, r.Note, r.URL, r.StartedAt, r.UpdatedAt, r.FinishedAt)
	return err
}

// GetPatrolRun returns one run; ok=false when the id does not exist.
func (c *conn) GetPatrolRun(ctx context.Context, id string) (shared.PatrolRun, bool, error) {
	r, err := scanPatrolRun(c.queryRow(ctx,
		`SELECT `+patrolRunColumns+` FROM patrol_runs WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return shared.PatrolRun{}, false, nil
		}
		return shared.PatrolRun{}, false, err
	}
	return r, true, nil
}

// UpdatePatrolRun replaces the mutable fields of an existing run row.
func (c *conn) UpdatePatrolRun(ctx context.Context, r shared.PatrolRun) error {
	_, err := c.exec(ctx,
		`UPDATE patrol_runs
		    SET kind = ?, name = ?, status = ?, note = ?, url = ?,
		        started_at = ?, updated_at = ?, finished_at = ?
		  WHERE id = ?`,
		r.Kind, r.Name, r.Status, r.Note, r.URL,
		r.StartedAt, r.UpdatedAt, r.FinishedAt, r.ID)
	return err
}

// ListPatrolRuns returns runs ordered by (started_at DESC, id). A non-empty
// status filters to that status; "" returns every run.
func (c *conn) ListPatrolRuns(ctx context.Context, status string) ([]shared.PatrolRun, error) {
	query := `SELECT ` + patrolRunColumns + ` FROM patrol_runs`
	args := []any{}
	if status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY started_at DESC, id`
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.PatrolRun{}
	for rows.Next() {
		r, err := scanPatrolRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
