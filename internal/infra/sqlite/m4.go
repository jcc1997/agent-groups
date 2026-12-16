package sqlite

import (
	"context"
	"fmt"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- knowledge FTS (derived index, D4 §2.4) -----

func (c *conn) KBIndexReplace(ctx context.Context, projectID string, docs []shared.KBDoc) error {
	if _, err := c.exec(ctx, `DELETE FROM kb_fts WHERE project_id = ?`, projectID); err != nil {
		return err
	}
	for _, doc := range docs {
		if _, err := c.exec(ctx, `INSERT INTO kb_fts(text, path, project_id) VALUES (?, ?, ?)`,
			doc.Text, doc.Path, projectID); err != nil {
			return err
		}
	}
	return nil
}

// KBIndexUpsert refreshes the FTS row for one knowledge file (X7 incremental).
func (c *conn) KBIndexUpsert(ctx context.Context, projectID, path, text string) error {
	if _, err := c.exec(ctx, `DELETE FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, path); err != nil {
		return err
	}
	_, err := c.exec(ctx, `INSERT INTO kb_fts(text, path, project_id) VALUES (?, ?, ?)`, text, path, projectID)
	return err
}

// KBIndexDelete removes the FTS row for one deleted knowledge file.
func (c *conn) KBIndexDelete(ctx context.Context, projectID, path string) error {
	_, err := c.exec(ctx, `DELETE FROM kb_fts WHERE project_id = ? AND path = ?`, projectID, path)
	return err
}

func (c *conn) KBSearch(ctx context.Context, projectID, query string, limit int) ([]shared.KBSearchHit, error) {
	query = strings.TrimSpace(query)
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	out := []shared.KBSearchHit{}
	if query == "" {
		return out, nil
	}
	runes := []rune(query)
	if len(runes) < 3 {
		// Trigram tokenizer cannot match 1-2 char queries: LIKE fallback.
		rows, err := c.query(ctx,
			`SELECT path, substr(text, 1, 200) FROM kb_fts WHERE project_id = ? AND text LIKE ? LIMIT ?`,
			projectID, "%"+query+"%", limit)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var hit shared.KBSearchHit
			if err := rows.Scan(&hit.Path, &hit.Snippet); err != nil {
				return nil, err
			}
			out = append(out, hit)
		}
		return out, rows.Err()
	}
	match := `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
	rows, err := c.query(ctx,
		`SELECT path, snippet(kb_fts, 0, '[', ']', '…', 12) FROM kb_fts WHERE kb_fts MATCH ? AND project_id = ? ORDER BY rank LIMIT ?`,
		match, projectID, limit)
	if err != nil {
		return nil, fmt.Errorf("kb match: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hit shared.KBSearchHit
		if err := rows.Scan(&hit.Path, &hit.Snippet); err != nil {
			return nil, err
		}
		out = append(out, hit)
	}
	return out, rows.Err()
}
