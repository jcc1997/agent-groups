package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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

// deliveryColumns is shared by every delivery SELECT/scan (M6.5: includes seq).
const deliveryColumns = `id, agent_id, room_id, thread_root_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at, seq, failure_class, requeued_at, notice_snapshot`

// deliveryReplayLimit bounds one ListDeliveriesForReplay page. Callers that
// mark applied rows progress through a larger backlog on the next call.
const deliveryReplayLimit = 1000

// normalizeDeliveryStatus maps the legacy pre-M6.5 status vocabulary
// (schema v1..v7: queued/sent) to the canonical D8 §7.1 set. Any other value
// (including applied/failed) is returned unchanged.
func normalizeDeliveryStatus(status string) string {
	switch status {
	case "queued":
		return shared.DeliveryPending
	case "sent":
		return shared.DeliveryDispatched
	default:
		return status
	}
}

// deliveryStatusVariants expands one canonical or legacy status into both
// spellings so reads stay compatible with rows inserted by pre-M6.5 code
// paths (or raw fixtures) after the v8 migration. Empty input yields nil.
func deliveryStatusVariants(status string) []string {
	switch normalizeDeliveryStatus(status) {
	case shared.DeliveryPending:
		return []string{shared.DeliveryPending, "queued"}
	case shared.DeliveryDispatched:
		return []string{shared.DeliveryDispatched, "sent"}
	case "":
		return nil
	default:
		return []string{status}
	}
}

// deliveryReplayStatuses is the D8 §7.2 replay set: pending + dispatched
// (including their legacy spellings).
func deliveryReplayStatuses() []string {
	return []string{shared.DeliveryPending, "queued", shared.DeliveryDispatched, "sent"}
}

// withWriteTx runs fn inside the caller's transaction, or opens a short
// transaction on the pool-backed conn (NewStore). The DB DSN uses
// _txlock=immediate, so writers are serialized and concurrent seq allocations
// cannot interleave.
func (c *conn) withWriteTx(ctx context.Context, fn func(tx *conn) error) error {
	if c.inTx {
		return fn(c)
	}
	db, ok := c.ex.(*sql.DB)
	if !ok {
		return fmt.Errorf("sqlite: delivery write needs a transaction")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delivery tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&conn{ex: tx, inTx: true}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delivery tx: %w", err)
	}
	return nil
}

// nextDeliverySeq allocates the next per-agent seq inside the current write
// transaction (COALESCE(MAX(seq),0)+1). The unique index (agent_id, seq) is the
// final guard when a caller supplies an explicit seq.
func (c *conn) nextDeliverySeq(ctx context.Context, agentID string) (int64, error) {
	var maxSeq int64
	if err := c.queryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM deliveries WHERE agent_id = ?`, agentID).Scan(&maxSeq); err != nil {
		return 0, fmt.Errorf("allocate delivery seq for %s: %w", agentID, err)
	}
	return maxSeq + 1, nil
}

func scanDelivery(row scanner) (shared.Delivery, error) {
	var d shared.Delivery
	var threadRoot, applied, lastErr, failureClass, requeuedAt, noticeSnapshot sql.NullString
	var degraded int
	err := row.Scan(&d.ID, &d.AgentID, &d.RoomID, &threadRoot, &d.MessageIDs, &d.RequestedMode,
		&applied, &degraded, &d.Status, &d.Attempts, &lastErr, &d.CreatedAt, &d.Seq, &failureClass, &requeuedAt, &noticeSnapshot)
	if err != nil {
		return d, err
	}
	d.ThreadRootID = nullString(threadRoot)
	d.AppliedMode = nullString(applied)
	d.Degraded = degraded != 0
	d.LastError = nullString(lastErr)
	d.FailureClass = nullString(failureClass)
	d.RequeuedAt = nullString(requeuedAt)
	d.NoticeSnapshot = nullString(noticeSnapshot)
	return d, nil
}

func (c *conn) listDeliveries(ctx context.Context, q string, args ...any) ([]shared.Delivery, error) {
	rows, err := c.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Delivery{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (c *conn) insertDelivery(ctx context.Context, d shared.Delivery, explicitSeq bool) (shared.Delivery, error) {
	d.Status = normalizeDeliveryStatus(d.Status)
	var out shared.Delivery
	err := c.withWriteTx(ctx, func(tx *conn) error {
		if !explicitSeq || d.Seq <= 0 {
			seq, err := tx.nextDeliverySeq(ctx, d.AgentID)
			if err != nil {
				return err
			}
			d.Seq = seq
		}
		if _, err := tx.exec(ctx,
			`INSERT INTO deliveries (id, agent_id, room_id, thread_root_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at, seq, failure_class, requeued_at, notice_snapshot)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.ID, d.AgentID, d.RoomID, nullable(d.ThreadRootID), d.MessageIDs, d.RequestedMode,
			nullable(d.AppliedMode), boolInt(d.Degraded), d.Status, d.Attempts, nullable(d.LastError), d.CreatedAt, d.Seq, nullable(d.FailureClass), nullable(d.RequeuedAt), nullable(d.NoticeSnapshot)); err != nil {
			return fmt.Errorf("insert delivery %q: %w", d.ID, err)
		}
		out = d
		return nil
	})
	return out, err
}

// InsertDelivery is the legacy insert entry point (pre-M6.5 callers). It stays
// signature/behaviour compatible but now writes seq: an explicit d.Seq > 0 is
// stored as given, Seq 0 allocates the next per-agent seq atomically. Legacy
// queued/sent statuses are normalized to pending/dispatched.
func (c *conn) InsertDelivery(ctx context.Context, d shared.Delivery) error {
	_, err := c.insertDelivery(ctx, d, true)
	return err
}

// InsertDeliveryWithSeq atomically allocates the next per-agent seq
// (COALESCE(MAX(seq),0)+1, ignoring d.Seq), inserts d and returns it with Seq
// set. Empty status defaults to pending; legacy queued/sent are normalized.
// Safe for concurrent callers and for use inside Store.WithTx.
func (c *conn) InsertDeliveryWithSeq(ctx context.Context, d shared.Delivery) (shared.Delivery, error) {
	if d.Status == "" {
		d.Status = shared.DeliveryPending
	}
	return c.insertDelivery(ctx, d, false)
}

// Delivery terminal states: once a row is applied or failed it is immutable
// (only RequeueDelivery moves a failed row back to pending). Conditional
// updates below use `status NOT IN ('applied','failed')` (legacy queued/sent
// are non-terminal) so a late send result cannot overwrite a cancelled row
// with applied, and a cancellation cannot overwrite an already-applied row.
const nonTerminalDeliveryStatuses = `status NOT IN ('applied','failed')`

func (c *conn) UpdateDelivery(ctx context.Context, id, status, appliedMode string, degraded bool, lastError string) error {
	_, err := c.exec(ctx,
		`UPDATE deliveries SET status = ?, applied_mode = CASE WHEN ? = '' THEN applied_mode ELSE ? END, degraded = ?, last_error = ?, attempts = attempts + 1 WHERE id = ? AND `+nonTerminalDeliveryStatuses,
		normalizeDeliveryStatus(status), appliedMode, appliedMode, boolInt(degraded), nullable(lastError), id)
	return err
}

// FinalizeDelivery sets the terminal status without incrementing attempts.
// Terminal rows (applied/failed) are never overwritten.
func (c *conn) FinalizeDelivery(ctx context.Context, id, status, appliedMode, lastError string) error {
	_, err := c.finalizeDeliveryCAS(ctx, id, status, appliedMode, lastError)
	return err
}

// FinalizeDeliveryCAS finalises a non-terminal row and reports whether it
// changed; false means the row was already terminal and left untouched.
func (c *conn) FinalizeDeliveryCAS(ctx context.Context, id, status, appliedMode, lastError string) (bool, error) {
	return c.finalizeDeliveryCAS(ctx, id, status, appliedMode, lastError)
}

func (c *conn) finalizeDeliveryCAS(ctx context.Context, id, status, appliedMode, lastError string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE deliveries SET status = ?, applied_mode = CASE WHEN ? = '' THEN applied_mode ELSE ? END, last_error = ? WHERE id = ? AND `+nonTerminalDeliveryStatuses,
		normalizeDeliveryStatus(status), appliedMode, appliedMode, nullable(lastError), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// FinalizeDeliveryFailure finalises a row as failed together with its F2 I1
// failure class (abandoned = dead-letter, deferred = re-offer later). A failed
// row may be re-classified (deferred → abandoned dead-letter), but an applied
// row is terminal and is never overwritten.
func (c *conn) FinalizeDeliveryFailure(ctx context.Context, id, failureClass, lastError string) error {
	_, err := c.exec(ctx,
		`UPDATE deliveries SET status = 'failed', failure_class = ?, last_error = ? WHERE id = ? AND status != 'applied'`,
		nullable(failureClass), nullable(lastError), id)
	return err
}

// FinalizeDeliveryFailureCAS reports whether the failure transitioned an
// active row to failed; false means the row was already terminal (applied or
// failed) and was left untouched. Cancellation callers use this so a row that
// won as applied — or was already failed by another cause — is not rewritten.
func (c *conn) FinalizeDeliveryFailureCAS(ctx context.Context, id, failureClass, lastError string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE deliveries SET status = 'failed', failure_class = ?, last_error = ? WHERE id = ? AND `+nonTerminalDeliveryStatuses,
		nullable(failureClass), nullable(lastError), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GetDelivery returns one delivery row by id.
func (c *conn) GetDelivery(ctx context.Context, id string) (shared.Delivery, bool, error) {
	d, err := scanDelivery(c.queryRow(ctx, `SELECT `+deliveryColumns+` FROM deliveries WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Delivery{}, false, nil
	}
	if err != nil {
		return shared.Delivery{}, false, err
	}
	return d, true, nil
}

// RequeueDelivery moves a failed row back to pending for a manual retry. It
// keeps the id/seq/message_ids (Node requestId dedupe stays valid) and grants a
// fresh retry budget by resetting attempts, failure class and last error.
// Returns false when the row is not failed any more (raced with another actor).
func (c *conn) RequeueDelivery(ctx context.Context, id string) (bool, error) {
	requeuedAt := time.Now().UTC().Format(time.RFC3339)
	res, err := c.exec(ctx,
		`UPDATE deliveries SET status = 'pending', applied_mode = NULL, failure_class = NULL, attempts = 0, last_error = NULL, requeued_at = ?
		 WHERE id = ? AND status = 'failed'`, requeuedAt, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListDeliveriesByStatus returns deliveries for restart recovery (oldest first).
// The status argument may be canonical or legacy (queued/sent); both spellings
// match, so rows written before v8 or by pre-M6.5 call paths are found.
func (c *conn) ListDeliveriesByStatus(ctx context.Context, status string, limit int) ([]shared.Delivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	variants := deliveryStatusVariants(status)
	if len(variants) == 0 {
		return []shared.Delivery{}, nil
	}
	ph, args := inPlaceholders(variants)
	args = append(args, limit)
	return c.listDeliveries(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries WHERE status IN (`+ph+`) ORDER BY created_at, rowid LIMIT ?`, args...)
}

// ListDeliveriesForReplay returns one agent's deliveries ordered by seq ASC
// for D8 §7.2 replay. Empty statuses means pending+dispatched; statuses may be
// canonical or legacy spellings. At most deliveryReplayLimit rows per call.
func (c *conn) ListDeliveriesForReplay(ctx context.Context, agentID string, statuses []string) ([]shared.Delivery, error) {
	variants := make([]string, 0, len(statuses)*2)
	if len(statuses) == 0 {
		variants = deliveryReplayStatuses()
	} else {
		seen := map[string]bool{}
		for _, s := range statuses {
			for _, v := range deliveryStatusVariants(s) {
				if !seen[v] {
					seen[v] = true
					variants = append(variants, v)
				}
			}
		}
		if len(variants) == 0 {
			variants = deliveryReplayStatuses()
		}
	}
	ph, args := inPlaceholders(variants)
	args = append([]any{agentID}, args...)
	args = append(args, deliveryReplayLimit)
	return c.listDeliveries(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries WHERE agent_id = ? AND status IN (`+ph+`) ORDER BY seq ASC, rowid ASC LIMIT ?`, args...)
}

// ListPendingDeliveryAgents returns distinct agents that currently have
// pending/dispatched (or legacy queued/sent) deliveries, sorted by agent id.
// Used by hub-startup replay enumeration.
func (c *conn) ListPendingDeliveryAgents(ctx context.Context) ([]string, error) {
	rows, err := c.query(ctx,
		`SELECT DISTINCT agent_id FROM deliveries WHERE status IN ('pending', 'queued', 'dispatched', 'sent') ORDER BY agent_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListDeliveriesForAgentAfterSeq pages one agent's rows of any status ordered
// by seq ASC. Callers page until a short page to see the whole history.
func (c *conn) ListDeliveriesForAgentAfterSeq(ctx context.Context, agentID string, afterSeq int64, limit int) ([]shared.Delivery, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	return c.listDeliveries(ctx,
		`SELECT `+deliveryColumns+` FROM deliveries WHERE agent_id = ? AND seq > ? ORDER BY seq ASC, rowid ASC LIMIT ?`,
		agentID, afterSeq, limit)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
