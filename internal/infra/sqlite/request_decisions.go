package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"agent-groups/internal/domain/shared"
)

// InsertRequestDecision records the single final decision for a request
// message. The request_message_id primary key raises a UNIQUE constraint error
// when a concurrent writer already decided it.
func (c *conn) InsertRequestDecision(ctx context.Context, d shared.RequestDecisionRecord) error {
	approve := 0
	if d.Approve {
		approve = 1
	}
	isBoss := 0
	if d.DecidedBy.IsBoss {
		isBoss = 1
	}
	_, err := c.exec(ctx,
		`INSERT INTO request_decisions (
			request_message_id, decision_message_id, status, approve,
			decided_by_id, decided_by_name, decided_by_role, decided_by_is_boss,
			decided_at, reason, result_label, result_ref_id, result_url, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.RequestMessageID, d.DecisionMessageID, d.Status, approve,
		d.DecidedBy.ID, d.DecidedBy.Name, d.DecidedBy.Role, isBoss,
		d.DecidedAt, d.Reason, d.Result.Label, d.Result.RefID, d.Result.URL, d.UpdatedAt,
	)
	return err
}

func (c *conn) GetRequestDecision(ctx context.Context, requestMessageID string) (shared.RequestDecisionRecord, bool, error) {
	var (
		d               shared.RequestDecisionRecord
		approve, isBoss int
	)
	err := c.queryRow(ctx,
		`SELECT request_message_id, decision_message_id, status, approve,
		        decided_by_id, decided_by_name, decided_by_role, decided_by_is_boss,
		        decided_at, reason, result_label, result_ref_id, result_url, updated_at
		 FROM request_decisions WHERE request_message_id = ?`, requestMessageID).
		Scan(&d.RequestMessageID, &d.DecisionMessageID, &d.Status, &approve,
			&d.DecidedBy.ID, &d.DecidedBy.Name, &d.DecidedBy.Role, &isBoss,
			&d.DecidedAt, &d.Reason, &d.Result.Label, &d.Result.RefID, &d.Result.URL, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return shared.RequestDecisionRecord{}, false, nil
	}
	if err != nil {
		return shared.RequestDecisionRecord{}, false, err
	}
	d.Approve = approve != 0
	d.DecidedBy.IsBoss = isBoss != 0
	return d, true, nil
}

func (c *conn) UpdateRequestDecisionResult(ctx context.Context, requestMessageID string, result shared.RequestResult, updatedAt string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE request_decisions
		 SET result_label = ?, result_ref_id = ?, result_url = ?, updated_at = ?
		 WHERE request_message_id = ?
		   AND (result_label <> ? OR result_ref_id <> ? OR result_url <> ?)`,
		result.Label, result.RefID, result.URL, updatedAt, requestMessageID,
		result.Label, result.RefID, result.URL)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// UndecidedRequestMessages returns request messages without a final decision
// row. The content LIKE prefilter only narrows rows at the SQL layer; callers
// still inspect decoded content parts.
func (c *conn) UndecidedRequestMessages(ctx context.Context) ([]shared.Message, error) {
	rows, err := c.query(ctx,
		`SELECT `+messageColumns+` FROM messages m
		 WHERE m.content LIKE '%"type":"request"%'
		   AND NOT EXISTS (SELECT 1 FROM request_decisions d WHERE d.request_message_id = m.id)
		 ORDER BY m.room_id, m.seq, m.id`)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// WithdrawRequestDecision marks an undecided request message as withdrawn. A
// missing message, a non-request message, or an already decided/withdrawn row
// is a no-op (changed=false).
func (c *conn) WithdrawRequestDecision(ctx context.Context, requestMessageID, updatedAt string) (bool, error) {
	return c.markUndecidedRequestStatus(ctx, requestMessageID, shared.RequestStatusWithdrawn, updatedAt)
}

// SupersedeRequestDecision marks an undecided request message as superseded
// (replaced by a newer request for the same target, or closed because the
// target task became done / was reassigned). Same no-op rules as
// WithdrawRequestDecision.
func (c *conn) SupersedeRequestDecision(ctx context.Context, requestMessageID, updatedAt string) (bool, error) {
	return c.markUndecidedRequestStatus(ctx, requestMessageID, shared.RequestStatusSuperseded, updatedAt)
}

// markUndecidedRequestStatus inserts a derived decision row (no decider, no
// decision message) for a not-yet-decided request message. It only ever
// fills an absent row (ON CONFLICT DO NOTHING), so an existing decision is
// never overwritten.
func (c *conn) markUndecidedRequestStatus(ctx context.Context, requestMessageID, status, updatedAt string) (bool, error) {
	msg, found, err := c.GetMessage(ctx, requestMessageID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	hasRequest := false
	for _, part := range msg.Content {
		if part.Type == shared.ContentTypeRequest {
			hasRequest = true
			break
		}
	}
	if !hasRequest {
		return false, nil
	}
	res, err := c.exec(ctx,
		`INSERT INTO request_decisions (request_message_id, status, updated_at)
		 SELECT ?, ?, ?
		 WHERE EXISTS (SELECT 1 FROM messages WHERE id = ?)
		 ON CONFLICT(request_message_id) DO NOTHING`,
		requestMessageID, status, updatedAt, requestMessageID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
