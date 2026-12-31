package sqlite

import (
	"context"
	"database/sql"

	"agent-groups/internal/domain/shared"
)

// watchdogs storage (#70, schema v105).

const watchdogColumns = `id, name, created_by, target_agent_id, trigger_kind, schedule, at_time,
	after_seconds, message, status, expires_at, next_fire_at, last_fired_at, fire_count,
	callback_secret_hash, created_at, updated_at`

func scanWatchdog(scanner interface{ Scan(...any) error }) (shared.Watchdog, error) {
	var w shared.Watchdog
	var afterSeconds sql.NullInt64
	var nextFire sql.NullString
	if err := scanner.Scan(
		&w.ID, &w.Name, &w.CreatedBy, &w.TargetAgentID, &w.Trigger, &w.Schedule, &w.At,
		&afterSeconds, &w.Message, &w.Status, &w.ExpiresAt, &nextFire,
		&w.LastFiredAt, &w.FireCount, &w.CallbackSecretHash, &w.CreatedAt, &w.UpdatedAt,
	); err != nil {
		return shared.Watchdog{}, err
	}
	if afterSeconds.Valid {
		v := int(afterSeconds.Int64)
		w.AfterSeconds = &v
	}
	w.NextFireAt = nullString(nextFire)
	return w, nil
}

func nullableAfterSeconds(v *int) any {
	if v == nil {
		return nil
	}
	return int64(*v)
}

// CreateWatchdog inserts one watchdog row (id is the primary key).
func (c *conn) CreateWatchdog(ctx context.Context, w shared.Watchdog) error {
	_, err := c.exec(ctx,
		`INSERT INTO watchdogs (`+watchdogColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.CreatedBy, w.TargetAgentID, w.Trigger, w.Schedule, w.At,
		nullableAfterSeconds(w.AfterSeconds), w.Message, w.Status, w.ExpiresAt,
		nullable(w.NextFireAt), w.LastFiredAt, w.FireCount, w.CallbackSecretHash,
		w.CreatedAt, w.UpdatedAt)
	return err
}

// GetWatchdog returns one watchdog; ok=false when the id does not exist.
func (c *conn) GetWatchdog(ctx context.Context, id string) (shared.Watchdog, bool, error) {
	w, err := scanWatchdog(c.queryRow(ctx, `SELECT `+watchdogColumns+` FROM watchdogs WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return shared.Watchdog{}, false, nil
		}
		return shared.Watchdog{}, false, err
	}
	return w, true, nil
}

// ListWatchdogs returns watchdogs ordered by (created_at, id). A non-empty
// targetAgentID filters to that target; "" returns every watchdog.
func (c *conn) ListWatchdogs(ctx context.Context, targetAgentID string) ([]shared.Watchdog, error) {
	query := `SELECT ` + watchdogColumns + ` FROM watchdogs`
	args := []any{}
	if targetAgentID != "" {
		query += ` WHERE target_agent_id = ?`
		args = append(args, targetAgentID)
	}
	query += ` ORDER BY created_at, id`
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Watchdog{}
	for rows.Next() {
		w, err := scanWatchdog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// ListDueWatchdogs returns active watchdogs whose next_fire_at is at or before
// now (RFC3339 UTC), ordered by (next_fire_at, id).
func (c *conn) ListDueWatchdogs(ctx context.Context, now string) ([]shared.Watchdog, error) {
	rows, err := c.query(ctx,
		`SELECT `+watchdogColumns+` FROM watchdogs
		  WHERE status = ? AND next_fire_at IS NOT NULL AND next_fire_at <= ?
		  ORDER BY next_fire_at, id`, shared.WatchdogActive, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Watchdog{}
	for rows.Next() {
		w, err := scanWatchdog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// UpdateWatchdog replaces the mutable fields of an existing watchdog row.
func (c *conn) UpdateWatchdog(ctx context.Context, w shared.Watchdog) error {
	_, err := c.exec(ctx,
		`UPDATE watchdogs
		    SET name = ?, created_by = ?, target_agent_id = ?, trigger_kind = ?, schedule = ?,
		        at_time = ?, after_seconds = ?, message = ?, status = ?, expires_at = ?,
		        next_fire_at = ?, last_fired_at = ?, fire_count = ?, callback_secret_hash = ?,
		        updated_at = ?
		  WHERE id = ?`,
		w.Name, w.CreatedBy, w.TargetAgentID, w.Trigger, w.Schedule,
		w.At, nullableAfterSeconds(w.AfterSeconds), w.Message, w.Status, w.ExpiresAt,
		nullable(w.NextFireAt), w.LastFiredAt, w.FireCount, w.CallbackSecretHash,
		w.UpdatedAt, w.ID)
	return err
}

// ClaimDueWatchdog atomically claims one due firing with compare-and-set: the
// UPDATE only applies while the row is still status=active and its next_fire_at
// equals expectedNextFireAt. It advances next_fire_at (empty clears it), sets
// status=newStatus, last_fired_at=now and updated_at=now, and increments
// fire_count. It reports whether this call won; concurrent or repeated claims
// on the same firing return false.
func (c *conn) ClaimDueWatchdog(ctx context.Context, id, expectedNextFireAt, now, nextFireAt, newStatus string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE watchdogs
		    SET status = ?, next_fire_at = ?, last_fired_at = ?, fire_count = fire_count + 1, updated_at = ?
		  WHERE id = ? AND status = ? AND COALESCE(next_fire_at, '') = ?`,
		newStatus, nullable(nextFireAt), now, now,
		id, shared.WatchdogActive, expectedNextFireAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ExpireWatchdog atomically retires an active watchdog whose expiresAt passed:
// compare-and-set on (status=active, next_fire_at=expected) sets status=expired
// and clears next_fire_at without firing or touching fire_count.
func (c *conn) ExpireWatchdog(ctx context.Context, id, expectedNextFireAt, now string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE watchdogs
		    SET status = ?, next_fire_at = NULL, updated_at = ?
		  WHERE id = ? AND status = ? AND COALESCE(next_fire_at, '') = ?`,
		shared.WatchdogExpired, now,
		id, shared.WatchdogActive, expectedNextFireAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
