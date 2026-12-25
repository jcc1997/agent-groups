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

// ----- cards (derived) -----

// AuthorMessagesByKinds returns card-kind messages authored by authorID, newest
// first, for pending_cards derivation (CR-004: no persisted card state).
func (c *conn) AuthorMessagesByKinds(ctx context.Context, authorID string, kinds []string, limit int) ([]shared.Message, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	ph, args := inPlaceholders(kinds)
	args = append([]any{authorID}, args...)
	args = append(args, limit)
	rows, err := c.query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE author_id = ? AND kind IN (`+ph+`) ORDER BY created_at DESC, seq DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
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

// ----- meetings (M7: creator + participants, global list) -----

const meetingColumns = `id, room_id, title, agenda, created_by, project_id, issue_id, status, created_at, confirmed_at, confirmed_by, closed_at, closed_by, minutes, decisions, unresolved`

func scanMeeting(row scanner) (shared.Meeting, error) {
	var m shared.Meeting
	var roomID, projectID, issueID, confirmedAt, confirmedBy, closedAt, closedBy sql.NullString
	err := row.Scan(&m.ID, &roomID, &m.Title, &m.Agenda, &m.CreatedBy, &projectID, &issueID,
		&m.Status, &m.CreatedAt, &confirmedAt, &confirmedBy, &closedAt, &closedBy, &m.Minutes, &m.Decisions, &m.Unresolved)
	if err != nil {
		return m, err
	}
	m.RoomID = nullString(roomID)
	m.ProjectID = nullString(projectID)
	m.IssueID = nullString(issueID)
	m.ConfirmedAt = nullString(confirmedAt)
	m.ConfirmedBy = nullString(confirmedBy)
	m.ClosedAt = nullString(closedAt)
	m.ClosedBy = nullString(closedBy)
	return m, nil
}

func (c *conn) CreateMeeting(ctx context.Context, m shared.Meeting) error {
	if m.Status == "" {
		m.Status = shared.MeetingRequested
	}
	if m.Decisions == "" {
		m.Decisions = "[]"
	}
	if m.Unresolved == "" {
		m.Unresolved = "[]"
	}
	_, err := c.exec(ctx,
		`INSERT INTO meetings (id, room_id, title, agenda, created_by, project_id, issue_id, status, created_at, confirmed_at, confirmed_by, closed_at, closed_by, minutes, decisions, unresolved)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, nullable(m.RoomID), m.Title, m.Agenda, m.CreatedBy, nullable(m.ProjectID), nullable(m.IssueID),
		m.Status, m.CreatedAt, nullable(m.ConfirmedAt), nullable(m.ConfirmedBy), nullable(m.ClosedAt), nullable(m.ClosedBy),
		m.Minutes, m.Decisions, m.Unresolved)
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
	if strings.TrimSpace(roomID) == "" {
		return shared.Meeting{}, false, nil
	}
	m, err := scanMeeting(c.queryRow(ctx, `SELECT `+meetingColumns+` FROM meetings WHERE room_id = ?`, roomID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Meeting{}, false, nil
	}
	if err != nil {
		return shared.Meeting{}, false, err
	}
	return m, true, nil
}

func (c *conn) ListMeetings(ctx context.Context, statuses []string, projectID string) ([]shared.Meeting, error) {
	q := `SELECT ` + meetingColumns + ` FROM meetings WHERE 1 = 1`
	args := []any{}
	if len(statuses) > 0 {
		ph, a := inPlaceholders(statuses)
		q += ` AND status IN (` + ph + `)`
		args = append(args, a...)
	}
	if projectID != "" {
		q += ` AND project_id = ?`
		args = append(args, projectID)
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT 200`
	rows, err := c.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Meeting{}
	for rows.Next() {
		m, err := scanMeeting(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (c *conn) UpdateMeeting(ctx context.Context, m shared.Meeting) error {
	if m.Decisions == "" {
		m.Decisions = "[]"
	}
	if m.Unresolved == "" {
		m.Unresolved = "[]"
	}
	_, err := c.exec(ctx,
		`UPDATE meetings SET room_id = ?, title = ?, agenda = ?, created_by = ?, project_id = ?, issue_id = ?,
		   status = ?, confirmed_at = ?, confirmed_by = ?, closed_at = ?, closed_by = ?, minutes = ?, decisions = ?, unresolved = ?
		 WHERE id = ?`,
		nullable(m.RoomID), m.Title, m.Agenda, m.CreatedBy, nullable(m.ProjectID), nullable(m.IssueID),
		m.Status, nullable(m.ConfirmedAt), nullable(m.ConfirmedBy), nullable(m.ClosedAt), nullable(m.ClosedBy),
		m.Minutes, m.Decisions, m.Unresolved, m.ID)
	return err
}

func (c *conn) ListMeetingParticipants(ctx context.Context, meetingID string) ([]shared.MeetingParticipant, error) {
	rows, err := c.query(ctx,
		`SELECT meeting_id, member_id, role, pre_meeting_site_id, joined_at FROM meeting_participants
		 WHERE meeting_id = ?
		 ORDER BY CASE role WHEN 'boss' THEN 0 WHEN 'cos' THEN 1 ELSE 2 END, joined_at, member_id`, meetingID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.MeetingParticipant{}
	for rows.Next() {
		var p shared.MeetingParticipant
		var pre sql.NullString
		if err := rows.Scan(&p.MeetingID, &p.AgentID, &p.Role, &pre, &p.JoinedAt); err != nil {
			return nil, err
		}
		p.PreMeetingSiteID = nullString(pre)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (c *conn) AddMeetingParticipants(ctx context.Context, meetingID string, participants []shared.MeetingParticipant) error {
	for _, p := range participants {
		if _, err := c.exec(ctx,
			`INSERT OR IGNORE INTO meeting_participants (meeting_id, member_id, role, pre_meeting_site_id, joined_at) VALUES (?, ?, ?, ?, ?)`,
			meetingID, p.AgentID, p.Role, nullable(p.PreMeetingSiteID), p.JoinedAt); err != nil {
			return err
		}
	}
	return nil
}

func (c *conn) SetMeetingParticipantPreSite(ctx context.Context, meetingID, memberID, preSiteID string) error {
	_, err := c.exec(ctx,
		`UPDATE meeting_participants SET pre_meeting_site_id = ? WHERE meeting_id = ? AND member_id = ?`,
		nullable(preSiteID), meetingID, memberID)
	return err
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
