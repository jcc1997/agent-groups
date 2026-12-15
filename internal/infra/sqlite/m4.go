package sqlite

import (
	"context"
	"database/sql"
	"errors"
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

// ----- boss memories -----

const bossMemoryColumns = `id, project_id, category, text, status, supersedes_id, evidence, importance, updated_by, created_at, updated_at`

func scanBossMemory(row scanner) (shared.BossMemory, error) {
	var m shared.BossMemory
	var supersedes, evidence, updatedBy sql.NullString
	err := row.Scan(&m.ID, &m.ProjectID, &m.Category, &m.Text, &m.Status, &supersedes,
		&evidence, &m.Importance, &updatedBy, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return m, err
	}
	m.SupersedesID = nullString(supersedes)
	m.Evidence = nullString(evidence)
	m.UpdatedBy = nullString(updatedBy)
	return m, nil
}

func (c *conn) InsertBossMemory(ctx context.Context, m shared.BossMemory) error {
	_, err := c.exec(ctx,
		`INSERT INTO boss_memories (id, project_id, category, text, status, supersedes_id, evidence, importance, updated_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ProjectID, m.Category, m.Text, m.Status, nullable(m.SupersedesID), nullable(m.Evidence),
		m.Importance, nullable(m.UpdatedBy), m.CreatedAt, m.UpdatedAt)
	return err
}

func (c *conn) ListBossMemories(ctx context.Context, projectID, status string, limit int) ([]shared.BossMemory, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + bossMemoryColumns + ` FROM boss_memories WHERE project_id = ?`
	args := []any{projectID}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY importance DESC, updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := c.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.BossMemory{}
	for rows.Next() {
		m, err := scanBossMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (c *conn) GetBossMemory(ctx context.Context, id string) (shared.BossMemory, bool, error) {
	m, err := scanBossMemory(c.queryRow(ctx, `SELECT `+bossMemoryColumns+` FROM boss_memories WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.BossMemory{}, false, nil
	}
	if err != nil {
		return shared.BossMemory{}, false, err
	}
	return m, true, nil
}

func (c *conn) UpdateBossMemory(ctx context.Context, m shared.BossMemory) error {
	_, err := c.exec(ctx,
		`UPDATE boss_memories SET category = ?, text = ?, status = ?, supersedes_id = ?, evidence = ?, importance = ?, updated_by = ?, updated_at = ? WHERE id = ?`,
		m.Category, m.Text, m.Status, nullable(m.SupersedesID), nullable(m.Evidence), m.Importance,
		nullable(m.UpdatedBy), m.UpdatedAt, m.ID)
	return err
}

// ----- meetings -----

const meetingColumns = `id, room_id, leader_id, requirement_id, title, status, created_at, closed_at`

func scanMeeting(row scanner) (shared.Meeting, error) {
	var m shared.Meeting
	var requirementID, closedAt sql.NullString
	err := row.Scan(&m.ID, &m.RoomID, &m.LeaderID, &requirementID, &m.Title, &m.Status, &m.CreatedAt, &closedAt)
	if err != nil {
		return m, err
	}
	m.RequirementID = nullString(requirementID)
	m.ClosedAt = nullString(closedAt)
	return m, nil
}

func (c *conn) CreateMeeting(ctx context.Context, m shared.Meeting) error {
	_, err := c.exec(ctx,
		`INSERT INTO meetings (id, room_id, leader_id, requirement_id, title, status, created_at, closed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.RoomID, m.LeaderID, nullable(m.RequirementID), m.Title, m.Status, m.CreatedAt, nullable(m.ClosedAt))
	return err
}

func (c *conn) GetMeeting(ctx context.Context, id string) (shared.Meeting, bool, error) {
	m, err := scanMeeting(c.queryRow(ctx, `SELECT `+meetingColumns+` FROM meetings WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Meeting{}, false, nil
	}
	if err != nil {
		return shared.Meeting{}, false, err
	}
	return m, true, nil
}

func (c *conn) GetMeetingByRoom(ctx context.Context, roomID string) (shared.Meeting, bool, error) {
	m, err := scanMeeting(c.queryRow(ctx, `SELECT `+meetingColumns+` FROM meetings WHERE room_id = ? LIMIT 1`, roomID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Meeting{}, false, nil
	}
	if err != nil {
		return shared.Meeting{}, false, err
	}
	return m, true, nil
}

func (c *conn) CloseMeetingByRoom(ctx context.Context, roomID, closedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE meetings SET status = ?, closed_at = ? WHERE room_id = ?`,
		shared.MeetingClosed, closedAt, roomID)
	return err
}
