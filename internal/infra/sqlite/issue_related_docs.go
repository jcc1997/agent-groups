package sqlite

import (
	"context"

	"agent-groups/internal/domain/shared"
)

// ----- issue related docs (#73) -----

// ListIssueRelatedDocs returns an issue's linked project-knowledge documents
// ordered deterministically (sort_order, added_at, path).
func (c *conn) ListIssueRelatedDocs(ctx context.Context, issueID string) ([]shared.IssueRelatedDoc, error) {
	rows, err := c.query(ctx,
		`SELECT issue_id, path, title, added_by, added_at, sort_order
		   FROM issue_related_docs
		  WHERE issue_id = ?
		  ORDER BY sort_order, added_at, path`, issueID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.IssueRelatedDoc{}
	for rows.Next() {
		var doc shared.IssueRelatedDoc
		if err := rows.Scan(&doc.IssueID, &doc.Path, &doc.Title, &doc.AddedBy, &doc.AddedAt, &doc.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

// AddIssueRelatedDoc inserts one (issue_id, path) link. It is idempotent: an
// existing row is left untouched and the result reports false.
func (c *conn) AddIssueRelatedDoc(ctx context.Context, doc shared.IssueRelatedDoc) (bool, error) {
	res, err := c.exec(ctx,
		`INSERT INTO issue_related_docs (issue_id, path, title, added_by, added_at, sort_order)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(issue_id, path) DO NOTHING`,
		doc.IssueID, doc.Path, doc.Title, doc.AddedBy, doc.AddedAt, doc.SortOrder)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// RemoveIssueRelatedDoc deletes one (issue_id, path) link. It is idempotent:
// a missing row is a no-op and the result reports false.
func (c *conn) RemoveIssueRelatedDoc(ctx context.Context, issueID, path string) (bool, error) {
	res, err := c.exec(ctx,
		`DELETE FROM issue_related_docs WHERE issue_id = ? AND path = ?`, issueID, path)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
