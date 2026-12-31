package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// ----- agents -----

const agentColumns = `id, role, name, leader_id, status, runtime, model, session_id, created_at, updated_at, archived_at, node_id, last_error, last_error_kind, last_error_code, last_error_at, restart_pending, runtime_started_at`

// agentRuntimeStartedClear is the runtime_started_at clause every status writer
// shares. The start time is not derived from status: a status change never
// stamps it (starting->stalled, starting->idle and friends are not proof that
// the process came up). Entering starting/created/stopped/error/archived means
// the process is no longer running, so the stored start is cleared. The
// argument is the new status.
const agentRuntimeStartedClear = `runtime_started_at = CASE WHEN ? IN ('starting', 'created', 'stopped', 'error', 'archived') THEN NULL ELSE runtime_started_at END`

func scanAgent(row scanner) (shared.Agent, error) {
	var a shared.Agent
	var leaderID, model, sessionID, archivedAt, nodeID, lastError, lastErrorKind, lastErrorCode, lastErrorAt, runtimeStartedAt sql.NullString
	var restartPending int
	err := row.Scan(&a.ID, &a.Role, &a.Name, &leaderID, &a.Status, &a.Runtime, &model,
		&sessionID, &a.CreatedAt, &a.UpdatedAt, &archivedAt, &nodeID,
		&lastError, &lastErrorKind, &lastErrorCode, &lastErrorAt, &restartPending, &runtimeStartedAt)
	if err != nil {
		return a, err
	}
	a.RuntimeStartedAt = nullString(runtimeStartedAt)
	a.LeaderID = nullString(leaderID)
	a.Model = nullString(model)
	a.SessionID = nullString(sessionID)
	a.ArchivedAt = nullString(archivedAt)
	a.NodeID = nullString(nodeID)
	a.LastError = nullString(lastError)
	a.LastErrorKind = nullString(lastErrorKind)
	a.LastErrorCode = nullString(lastErrorCode)
	a.LastErrorAt = nullString(lastErrorAt)
	a.RestartPending = restartPending != 0
	return a, nil
}

func (c *conn) CreateAgent(ctx context.Context, a shared.Agent, configJSON string) error {
	if _, err := c.exec(ctx,
		`INSERT INTO agents (id, role, name, leader_id, status, runtime, model, session_id, created_at, updated_at, archived_at, node_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Role, a.Name, nullable(a.LeaderID), a.Status, a.Runtime, nullable(a.Model),
		nullable(a.SessionID), a.CreatedAt, a.UpdatedAt, nullable(a.ArchivedAt), nullable(a.NodeID),
	); err != nil {
		return err
	}
	if configJSON == "" {
		configJSON = "{}"
	}
	_, err := c.exec(ctx,
		`INSERT INTO agent_configs (agent_id, config, version, updated_at) VALUES (?, ?, 1, ?)`,
		a.ID, configJSON, a.UpdatedAt)
	return err
}

// DeleteUnstartedNiuma hard-deletes a niuma that is still in status=created
// together with the rows owned by that just-created agent (config, agent
// tokens, site, room membership). When deleteOfficeRoom is true, the office
// room created alongside the niuma is removed as well. It returns false
// without deleting anything when the agent is missing or has already moved
// past created (for example a concurrent start claimed it). Callers run it
// inside Store.WithTx so the status check and deletes share one immediate
// transaction.
func (c *conn) DeleteUnstartedNiuma(ctx context.Context, agentID, officeRoomID string, deleteOfficeRoom bool) (bool, error) {
	agent, found, err := c.GetAgent(ctx, agentID)
	if err != nil {
		return false, err
	}
	if !found || agent.Role != shared.RoleNiuma || agent.Status != shared.AgentCreated {
		return false, nil
	}
	for _, q := range []string{
		`DELETE FROM agent_configs WHERE agent_id = ?`,
		`DELETE FROM access_tokens WHERE agent_id = ? AND kind = 'agent'`,
		`DELETE FROM agent_sites WHERE agent_id = ?`,
		`DELETE FROM room_members WHERE agent_id = ?`,
		`DELETE FROM agent_config_audits WHERE agent_id = ?`,
		`DELETE FROM agent_error_events WHERE agent_id = ?`,
		`DELETE FROM agent_token_usage WHERE agent_id = ?`,
		`DELETE FROM agent_token_usage_events WHERE agent_id = ?`,
	} {
		if _, err := c.exec(ctx, q, agentID); err != nil {
			return false, err
		}
	}
	res, err := c.exec(ctx,
		`DELETE FROM agents WHERE id = ? AND role = ? AND status = ?`,
		agentID, shared.RoleNiuma, shared.AgentCreated)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	if deleteOfficeRoom && officeRoomID != "" {
		if _, err := c.exec(ctx, `DELETE FROM room_members WHERE room_id = ?`, officeRoomID); err != nil {
			return false, err
		}
		if _, err := c.exec(ctx,
			`DELETE FROM rooms WHERE id = ? AND kind = ?
			   AND NOT EXISTS (SELECT 1 FROM messages WHERE room_id = ?)
			   AND NOT EXISTS (SELECT 1 FROM threads WHERE room_id = ?)
			   AND NOT EXISTS (SELECT 1 FROM agent_sites WHERE current_room_id = ?)`,
			officeRoomID, shared.RoomOffice, officeRoomID, officeRoomID, officeRoomID); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (c *conn) GetAgent(ctx context.Context, id string) (shared.Agent, bool, error) {
	row := c.queryRow(ctx, `SELECT `+agentColumns+` FROM agents WHERE id = ?`, id)
	a, err := scanAgent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Agent{}, false, nil
	}
	if err != nil {
		return shared.Agent{}, false, err
	}
	return a, true, nil
}

// GetAgentByRole returns the first agent with the given role (cos singleton).
func (c *conn) GetAgentByRole(ctx context.Context, role string) (shared.Agent, bool, error) {
	a, err := scanAgent(c.queryRow(ctx, `SELECT `+agentColumns+` FROM agents WHERE role = ? ORDER BY created_at LIMIT 1`, role))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Agent{}, false, nil
	}
	if err != nil {
		return shared.Agent{}, false, err
	}
	return a, true, nil
}

func (c *conn) ListAgents(ctx context.Context) ([]shared.Agent, error) {
	rows, err := c.query(ctx, `SELECT `+agentColumns+` FROM agents ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (c *conn) AgentsByLeader(ctx context.Context, leaderID string) ([]shared.Agent, error) {
	rows, err := c.query(ctx, `SELECT `+agentColumns+` FROM agents WHERE leader_id = ? ORDER BY created_at`, leaderID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (c *conn) UpdateAgentStatus(ctx context.Context, id, status, sessionID, updatedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE agents SET status = ?, session_id = CASE WHEN ? = '' THEN session_id ELSE ? END, updated_at = ?, `+agentRuntimeStartedClear+` WHERE id = ?`,
		status, sessionID, sessionID, updatedAt, status, id)
	return err
}

// SetAgentSession sets (or clears, when sessionID is empty) the persisted
// runtime session id (M7 reset-session).
func (c *conn) SetAgentSession(ctx context.Context, id, sessionID, updatedAt string) error {
	_, err := c.exec(ctx, `UPDATE agents SET session_id = ?, updated_at = ? WHERE id = ?`, nullable(sessionID), updatedAt, id)
	return err
}

// RevokeAgentTokens revokes every active access token bound to agentID.
func (c *conn) RevokeAgentTokens(ctx context.Context, agentID, revokedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE access_tokens SET revoked_at = ? WHERE agent_id = ? AND kind = 'agent' AND revoked_at IS NULL`,
		revokedAt, agentID)
	return err
}

// UpdateAgentName updates the display name on the agents row.
func (c *conn) UpdateAgentName(ctx context.Context, id, name, updatedAt string) error {
	_, err := c.exec(ctx, `UPDATE agents SET name = ?, updated_at = ? WHERE id = ?`, name, updatedAt, id)
	return err
}

// UpdateAgentStatusFrom applies a status change only when the current status is
// one of `from` (atomic guard against late runtime events overwriting a stop).
func (c *conn) UpdateAgentStatusFrom(ctx context.Context, id, status, sessionID, updatedAt string, from []string) (bool, error) {
	if len(from) == 0 {
		return false, nil
	}
	ph, args := inPlaceholders(from)
	query := `UPDATE agents SET status = ?, session_id = CASE WHEN ? = '' THEN session_id ELSE ? END, updated_at = ?, ` + agentRuntimeStartedClear + ` WHERE id = ? AND status IN (` + ph + `)`
	queryArgs := []any{status, sessionID, sessionID, updatedAt, status, id}
	queryArgs = append(queryArgs, args...)
	res, err := c.exec(ctx, query, queryArgs...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetAgentRestartPendingIfActive marks a deferred "restart when idle" intent
// only while the agent is active (starting/running/stalled) and not already
// pending. The conditional UPDATE makes concurrent requests idempotent and
// refuses archived/idle rows atomically.
func (c *conn) SetAgentRestartPendingIfActive(ctx context.Context, id, updatedAt string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE agents SET restart_pending = 1, updated_at = ?
		 WHERE id = ? AND restart_pending = 0 AND status IN (?, ?, ?)`,
		updatedAt, id, shared.AgentStarting, shared.AgentRunning, shared.AgentStalled)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ClearAgentRestartPending clears a pending restart intent; the RowsAffected
// result lets the auto-trigger atomically consume an intent exactly once.
func (c *conn) ClearAgentRestartPending(ctx context.Context, id, updatedAt string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE agents SET restart_pending = 0, updated_at = ? WHERE id = ? AND restart_pending = 1`,
		updatedAt, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (c *conn) UpdateAgentRuntimeModel(ctx context.Context, id, runtime, model, updatedAt string) error {
	_, err := c.exec(ctx, `UPDATE agents SET runtime = ?, model = ?, updated_at = ? WHERE id = ?`,
		runtime, nullable(model), updatedAt, id)
	return err
}

// UpdateAgentNode sets the execution node for an agent (M6.3 placement;
// creation-time or pre-start patch). Callers enforce the immutable-after-start
// rule.
func (c *conn) UpdateAgentNode(ctx context.Context, id, nodeID, updatedAt string) error {
	_, err := c.exec(ctx, `UPDATE agents SET node_id = ?, updated_at = ? WHERE id = ?`,
		nullable(nodeID), updatedAt, id)
	return err
}

func (c *conn) GetAgentConfig(ctx context.Context, agentID string) (json.RawMessage, error) {
	var cfg string
	err := c.queryRow(ctx, `SELECT config FROM agent_configs WHERE agent_id = ?`, agentID).Scan(&cfg)
	if errors.Is(err, sql.ErrNoRows) {
		return json.RawMessage("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(cfg)) {
		cfg = "{}"
	}
	return json.RawMessage(cfg), nil
}

func (c *conn) PutAgentConfig(ctx context.Context, agentID, configJSON, changedBy, before, after, updatedAt string) error {
	if _, err := c.exec(ctx,
		`INSERT INTO agent_configs (agent_id, config, version, updated_at) VALUES (?, ?, 1, ?)
		 ON CONFLICT(agent_id) DO UPDATE SET config = excluded.config, version = agent_configs.version + 1, updated_at = excluded.updated_at`,
		agentID, configJSON, updatedAt); err != nil {
		return err
	}
	_, err := c.exec(ctx,
		`INSERT INTO agent_config_audits (id, agent_id, changed_by, before, after, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id.New("ca"), agentID, changedBy, before, after, updatedAt)
	return err
}

// ListAgentConfigAudits returns config change records newest first (N16).
func (c *conn) ListAgentConfigAudits(ctx context.Context, agentID string, limit int) ([]shared.ConfigAudit, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := c.query(ctx,
		`SELECT id, agent_id, changed_by, before, after, created_at FROM agent_config_audits
		 WHERE agent_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.ConfigAudit{}
	for rows.Next() {
		var audit shared.ConfigAudit
		var before, after string
		var changedBy sql.NullString
		if err := rows.Scan(&audit.ID, &audit.AgentID, &changedBy, &before, &after, &audit.CreatedAt); err != nil {
			return nil, err
		}
		audit.ChangedBy = nullString(changedBy)
		if json.Valid([]byte(before)) {
			audit.Before = json.RawMessage(before)
		}
		if json.Valid([]byte(after)) {
			audit.After = json.RawMessage(after)
		}
		out = append(out, audit)
	}
	return out, rows.Err()
}

// GetAgentConfigAudit loads one config audit row.
func (c *conn) GetAgentConfigAudit(ctx context.Context, id string) (shared.ConfigAudit, bool, error) {
	var audit shared.ConfigAudit
	var before, after string
	var changedBy sql.NullString
	err := c.queryRow(ctx,
		`SELECT id, agent_id, changed_by, before, after, created_at FROM agent_config_audits WHERE id = ?`, id).
		Scan(&audit.ID, &audit.AgentID, &changedBy, &before, &after, &audit.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return shared.ConfigAudit{}, false, nil
	}
	if err != nil {
		return shared.ConfigAudit{}, false, err
	}
	audit.ChangedBy = nullString(changedBy)
	if json.Valid([]byte(before)) {
		audit.Before = json.RawMessage(before)
	}
	if json.Valid([]byte(after)) {
		audit.After = json.RawMessage(after)
	}
	return audit, true, nil
}

func (c *conn) ReplaceAgentToken(ctx context.Context, agentID, tokenHash, createdAt string) error {
	if _, err := c.exec(ctx,
		`UPDATE access_tokens SET revoked_at = ? WHERE agent_id = ? AND kind = ? AND revoked_at IS NULL`,
		createdAt, agentID, "agent"); err != nil {
		return err
	}
	_, err := c.exec(ctx,
		`INSERT INTO access_tokens (id, token_hash, kind, agent_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		id.New("tok"), tokenHash, "agent", agentID, createdAt)
	return err
}

// LookupToken resolves a token hash to its non-revoked identity.
func (c *conn) LookupToken(ctx context.Context, tokenHash string) (ports.TokenInfo, bool, error) {
	var info ports.TokenInfo
	var agentID sql.NullString
	err := c.queryRow(ctx,
		`SELECT kind, agent_id FROM access_tokens WHERE token_hash = ? AND revoked_at IS NULL`, tokenHash).
		Scan(&info.Kind, &agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.TokenInfo{}, false, nil
	}
	if err != nil {
		return ports.TokenInfo{}, false, err
	}
	info.AgentID = nullString(agentID)
	return info, true, nil
}

// LookupTokenAny resolves a token hash even when revoked (for TOKEN_REVOKED).
func (c *conn) LookupTokenAny(ctx context.Context, tokenHash string) (ports.TokenInfo, bool, bool, error) {
	var info ports.TokenInfo
	var agentID sql.NullString
	var revoked sql.NullString
	err := c.queryRow(ctx,
		`SELECT kind, agent_id, revoked_at FROM access_tokens WHERE token_hash = ?`, tokenHash).
		Scan(&info.Kind, &agentID, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.TokenInfo{}, false, false, nil
	}
	if err != nil {
		return ports.TokenInfo{}, false, false, err
	}
	info.AgentID = nullString(agentID)
	return info, revoked.Valid, true, nil
}

// RevokeBossTokens revokes every active boss token.
func (c *conn) RevokeBossTokens(ctx context.Context, revokedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE access_tokens SET revoked_at = ? WHERE kind = ? AND revoked_at IS NULL`,
		revokedAt, "boss")
	return err
}

// InsertToken stores a new hashed access token.
func (c *conn) InsertToken(ctx context.Context, id, tokenHash, kind, agentID, createdAt string) error {
	_, err := c.exec(ctx,
		`INSERT INTO access_tokens (id, token_hash, kind, agent_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, tokenHash, kind, nullable(agentID), createdAt)
	return err
}

// ----- rooms -----

const roomColumns = `id, kind, title, issue_id, status, created_at, closed_at`

func scanRoom(row scanner) (shared.Room, error) {
	var r shared.Room
	var issueID, closedAt sql.NullString
	err := row.Scan(&r.ID, &r.Kind, &r.Title, &issueID, &r.Status, &r.CreatedAt, &closedAt)
	if err != nil {
		return r, err
	}
	r.IssueID = nullString(issueID)
	r.ClosedAt = nullString(closedAt)
	return r, nil
}

func (c *conn) CreateRoom(ctx context.Context, room shared.Room, members []shared.RoomMember) error {
	if _, err := c.exec(ctx,
		`INSERT INTO rooms (id, kind, title, issue_id, status, created_at, closed_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		room.ID, room.Kind, room.Title, nullable(room.IssueID), room.Status, room.CreatedAt, nullable(room.ClosedAt)); err != nil {
		return err
	}
	for _, m := range members {
		if _, err := c.exec(ctx,
			`INSERT INTO room_members (id, room_id, agent_id, role, display_name, joined_at) VALUES (?, ?, ?, ?, ?, ?)`,
			m.ID, m.RoomID, nullable(m.AgentID), m.Role, m.DisplayName, m.JoinedAt); err != nil {
			return err
		}
	}
	return nil
}

func (c *conn) GetRoom(ctx context.Context, id string) (shared.Room, bool, error) {
	r, err := scanRoom(c.queryRow(ctx, `SELECT `+roomColumns+` FROM rooms WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Room{}, false, nil
	}
	if err != nil {
		return shared.Room{}, false, err
	}
	return r, true, nil
}

func (c *conn) ListRooms(ctx context.Context) ([]shared.Room, error) {
	rows, err := c.query(ctx, `SELECT `+roomColumns+` FROM rooms ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	return scanRooms(rows)
}

func (c *conn) ListRoomsByAgent(ctx context.Context, agentID string) ([]shared.Room, error) {
	rows, err := c.query(ctx,
		`SELECT DISTINCT r.id, r.kind, r.title, r.issue_id, r.status, r.created_at, r.closed_at
		 FROM rooms r JOIN room_members m ON m.room_id = r.id
		 WHERE m.agent_id = ? ORDER BY r.created_at`, agentID)
	if err != nil {
		return nil, err
	}
	return scanRooms(rows)
}

func scanRooms(rows *sql.Rows) ([]shared.Room, error) {
	defer func() { _ = rows.Close() }()
	out := []shared.Room{}
	for rows.Next() {
		r, err := scanRoom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const memberColumns = `id, room_id, agent_id, role, display_name, joined_at`

func scanMember(row scanner) (shared.RoomMember, error) {
	var m shared.RoomMember
	var agentID sql.NullString
	err := row.Scan(&m.ID, &m.RoomID, &agentID, &m.Role, &m.DisplayName, &m.JoinedAt)
	if err != nil {
		return m, err
	}
	m.AgentID = nullString(agentID)
	return m, nil
}

func (c *conn) roomMembers(ctx context.Context, query string, args ...any) ([]shared.RoomMember, error) {
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.RoomMember{}
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (c *conn) RoomMembers(ctx context.Context, roomID string) ([]shared.RoomMember, error) {
	return c.roomMembers(ctx, `SELECT `+memberColumns+` FROM room_members WHERE room_id = ? ORDER BY joined_at`, roomID)
}

func (c *conn) RoomAgentMembers(ctx context.Context, roomID string) ([]shared.RoomMember, error) {
	return c.roomMembers(ctx,
		`SELECT `+memberColumns+` FROM room_members WHERE room_id = ? AND agent_id IS NOT NULL AND agent_id <> '' ORDER BY joined_at`, roomID)
}

func (c *conn) GetRoomMemberByAgent(ctx context.Context, roomID, agentID string) (shared.RoomMember, bool, error) {
	m, err := scanMember(c.queryRow(ctx,
		`SELECT `+memberColumns+` FROM room_members WHERE room_id = ? AND agent_id = ? LIMIT 1`, roomID, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.RoomMember{}, false, nil
	}
	if err != nil {
		return shared.RoomMember{}, false, err
	}
	return m, true, nil
}

func (c *conn) IsBossMember(ctx context.Context, roomID string) (bool, error) {
	var n int
	err := c.queryRow(ctx,
		`SELECT COUNT(1) FROM room_members WHERE room_id = ? AND role = ?`, roomID, shared.RoleBoss).Scan(&n)
	return n > 0, err
}

// AddRoomMember appends one room membership row (M7 office sharing / cos backfill).
func (c *conn) AddRoomMember(ctx context.Context, m shared.RoomMember) error {
	_, err := c.exec(ctx,
		`INSERT INTO room_members (id, room_id, agent_id, role, display_name, joined_at) VALUES (?, ?, ?, ?, ?, ?)`,
		m.ID, m.RoomID, nullable(m.AgentID), m.Role, m.DisplayName, m.JoinedAt)
	return err
}

// LeaderRoomForAgent returns the leader's persistent leader room (M7 replacement
// for the as-built direct room).
func (c *conn) LeaderRoomForAgent(ctx context.Context, agentID string) (shared.Room, bool, error) {
	r, err := scanRoom(c.queryRow(ctx,
		`SELECT r.id, r.kind, r.title, r.issue_id, r.status, r.created_at, r.closed_at
		 FROM rooms r JOIN room_members m ON m.room_id = r.id
		 WHERE r.kind = ? AND m.agent_id = ? ORDER BY r.created_at LIMIT 1`, shared.RoomLeader, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Room{}, false, nil
	}
	if err != nil {
		return shared.Room{}, false, err
	}
	return r, true, nil
}

// OfficeRoomForLeader returns the leader's persistent office room (M7 one office
// per leader; niuma share it). The earliest office room wins.
func (c *conn) OfficeRoomForLeader(ctx context.Context, leaderID string) (shared.Room, bool, error) {
	r, err := scanRoom(c.queryRow(ctx,
		`SELECT r.id, r.kind, r.title, r.issue_id, r.status, r.created_at, r.closed_at
		 FROM rooms r JOIN room_members m ON m.room_id = r.id
		 WHERE r.kind = ? AND m.agent_id = ? ORDER BY r.created_at LIMIT 1`, shared.RoomOffice, leaderID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Room{}, false, nil
	}
	if err != nil {
		return shared.Room{}, false, err
	}
	return r, true, nil
}

// BossRoom returns the singleton boss room when it exists (created with the
// cos; migration never creates one).
func (c *conn) BossRoom(ctx context.Context) (shared.Room, bool, error) {
	r, err := scanRoom(c.queryRow(ctx,
		`SELECT `+roomColumns+` FROM rooms WHERE kind = ? ORDER BY created_at LIMIT 1`, shared.RoomBoss))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Room{}, false, nil
	}
	if err != nil {
		return shared.Room{}, false, err
	}
	return r, true, nil
}

func (c *conn) CloseRoom(ctx context.Context, roomID, closedAt string) error {
	_, err := c.exec(ctx, `UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?`, shared.RoomClosed, closedAt, roomID)
	return err
}

// LatestSeq returns the room-global maximum seq across main messages and all
// thread replies (threadRootID is accepted for compatibility and ignored).
func (c *conn) LatestSeq(ctx context.Context, roomID, _ string) (int64, error) {
	var seq int64
	err := c.queryRow(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM messages WHERE room_id = ?`, roomID).Scan(&seq)
	return seq, err
}

func (c *conn) InsertMessage(ctx context.Context, m shared.Message) error {
	content, err := json.Marshal(m.Content)
	if err != nil {
		return err
	}
	bossAuthored := 0
	if m.BossAuthored {
		bossAuthored = 1
	}
	_, err = c.exec(ctx,
		`INSERT INTO messages (id, room_id, thread_root_id, seq, author_id, author_kind, boss_authored, view_id, view_url, content, kind, data, mentions, client_msg_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.RoomID, nullable(m.ThreadRootID), m.Seq, m.AuthorID, m.AuthorKind, bossAuthored, m.ViewID, m.ViewURL,
		string(content), m.Kind, jsonOrEmpty(m.Data), jsonOrEmpty(m.Mentions), nullable(m.ClientMsgID), m.CreatedAt)
	return err
}

// UpdateMessageContent rewrites a message's content/data in place;
// room/thread/seq/author stay untouched.
func (c *conn) UpdateMessageContent(ctx context.Context, id string, content shared.Content, data json.RawMessage) error {
	encoded, err := json.Marshal(content)
	if err != nil {
		return err
	}
	_, err = c.exec(ctx, `UPDATE messages SET content = ?, data = ? WHERE id = ?`, string(encoded), jsonOrEmpty(data), id)
	return err
}

func (c *conn) MessagesByClientIDs(ctx context.Context, ids []string) ([]shared.Message, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ph, args := inPlaceholders(ids)
	rows, err := c.query(ctx, `SELECT `+messageColumns+` FROM messages WHERE client_msg_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// MessagesByIDs loads messages by id (delivery recovery path).
func (c *conn) MessagesByIDs(ctx context.Context, ids []string) ([]shared.Message, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ph, args := inPlaceholders(ids)
	rows, err := c.query(ctx, `SELECT `+messageColumns+` FROM messages WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// messageThreadWhere builds the room/thread predicate shared by message page
// queries. An empty threadRootID means the room timeline (main messages and
// thread replies); a non-empty id restricts to that thread's replies.
func messageThreadWhere(roomID, threadRootID string) (string, []any) {
	if threadRootID == "" {
		return `room_id = ?`, []any{roomID}
	}
	return `room_id = ? AND thread_root_id = ?`, []any{roomID, threadRootID}
}

func (c *conn) MessagesAfter(ctx context.Context, roomID, threadRootID string, afterSeq int64, limit int) ([]shared.Message, error) {
	where, args := messageThreadWhere(roomID, threadRootID)
	args = append(args, afterSeq, limit)
	rows, err := c.query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE `+where+` AND seq > ? ORDER BY seq LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// MessagesBefore returns up to limit messages with seq < beforeSeq in the room
// timeline (or thread), ascending by seq (the newest before the boundary).
func (c *conn) MessagesBefore(ctx context.Context, roomID, threadRootID string, beforeSeq int64, limit int) ([]shared.Message, error) {
	if limit <= 0 {
		return []shared.Message{}, nil
	}
	where, args := messageThreadWhere(roomID, threadRootID)
	args = append(args, beforeSeq, limit)
	rows, err := c.query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE `+where+` AND seq < ? ORDER BY seq DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	out, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// MessagesAround returns up to limit messages centred on aroundSeq in the room
// timeline (or thread), ascending by seq. When aroundSeq is an existing
// message it is included with roughly half the budget before and after; when
// it falls between messages the window fills from the surrounding rows.
func (c *conn) MessagesAround(ctx context.Context, roomID, threadRootID string, aroundSeq int64, limit int) ([]shared.Message, error) {
	if limit <= 0 {
		return []shared.Message{}, nil
	}
	where, args := messageThreadWhere(roomID, threadRootID)
	anchor, err := scanMessage(c.queryRow(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE `+where+` AND seq = ? LIMIT 1`,
		append(append([]any{}, args...), aroundSeq)...))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	hasAnchor := err == nil
	qargs := append(append([]any{}, args...), aroundSeq, limit)
	rows, err := c.query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE `+where+` AND seq < ? ORDER BY seq DESC LIMIT ?`, qargs...)
	if err != nil {
		return nil, err
	}
	beforeRows, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	// beforeRows is descending; reverse so the tail is the nearest before rows.
	for i, j := 0, len(beforeRows)-1; i < j; i, j = i+1, j-1 {
		beforeRows[i], beforeRows[j] = beforeRows[j], beforeRows[i]
	}
	rows, err = c.query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE `+where+` AND seq > ? ORDER BY seq LIMIT ?`, qargs...)
	if err != nil {
		return nil, err
	}
	afterRows, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	beforeLimit, afterLimit := limit/2, limit-limit/2
	if hasAnchor {
		beforeLimit = (limit - 1) / 2
		afterLimit = limit - 1 - beforeLimit
	}
	if len(beforeRows) < beforeLimit {
		afterLimit += beforeLimit - len(beforeRows)
		beforeLimit = len(beforeRows)
	}
	if len(afterRows) < afterLimit {
		beforeLimit += afterLimit - len(afterRows)
		afterLimit = len(afterRows)
	}
	if beforeLimit > len(beforeRows) {
		beforeLimit = len(beforeRows)
	}
	if afterLimit > len(afterRows) {
		afterLimit = len(afterRows)
	}
	before := beforeRows[len(beforeRows)-beforeLimit:]
	after := afterRows[:afterLimit]
	out := make([]shared.Message, 0, len(before)+len(after)+1)
	out = append(out, before...)
	if hasAnchor {
		out = append(out, anchor)
	}
	out = append(out, after...)
	return out, nil
}

// RoomMessagesAfter returns every message in a room (main and thread replies)
// after afterSeq, ordered by the room-global seq.
func (c *conn) RoomMessagesAfter(ctx context.Context, roomID string, afterSeq int64, limit int) ([]shared.Message, error) {
	rows, err := c.query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE room_id = ? AND seq > ? ORDER BY seq LIMIT ?`,
		roomID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// EnsureThread creates the thread row for rootMessageID if absent and returns
// the thread id.
func (c *conn) EnsureThread(ctx context.Context, threadID, roomID, rootMessageID, createdAt string) (string, error) {
	if _, err := c.exec(ctx,
		`INSERT INTO threads (id, room_id, root_message_id, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(root_message_id) DO NOTHING`, threadID, roomID, rootMessageID, createdAt); err != nil {
		return "", err
	}
	var id string
	err := c.queryRow(ctx, `SELECT id FROM threads WHERE root_message_id = ?`, rootMessageID).Scan(&id)
	return id, err
}

// AddThreadFollower records memberID as a participant of the thread rooted at
// rootMessageID (idempotent; unknown root is a no-op).
func (c *conn) AddThreadFollower(ctx context.Context, rootMessageID, memberID string) error {
	_, err := c.exec(ctx,
		`INSERT OR IGNORE INTO thread_followers (thread_id, member_id)
		 SELECT id, ? FROM threads WHERE root_message_id = ?`, memberID, rootMessageID)
	return err
}

// IsThreadFollower reports whether memberID participates in the thread rooted
// at rootMessageID.
func (c *conn) IsThreadFollower(ctx context.Context, rootMessageID, memberID string) (bool, error) {
	var one int
	err := c.queryRow(ctx,
		`SELECT 1 FROM thread_followers f JOIN threads t ON t.id = f.thread_id
		 WHERE t.root_message_id = ? AND f.member_id = ? LIMIT 1`, rootMessageID, memberID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (c *conn) GetMessage(ctx context.Context, id string) (shared.Message, bool, error) {
	m, err := scanMessage(c.queryRow(ctx, `SELECT `+messageColumns+` FROM messages WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Message{}, false, nil
	}
	if err != nil {
		return shared.Message{}, false, err
	}
	return m, true, nil
}

func (c *conn) CursorGet(ctx context.Context, memberID, scope string) (int64, error) {
	var seq int64
	err := c.queryRow(ctx, `SELECT last_seq FROM cursors WHERE member_id = ? AND scope = ?`, memberID, scope).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return seq, err
}

// UpdateRoomMemberDisplayName keeps room_members.display_name in sync with the
// agent display name (team room UI/mention rendering).
func (c *conn) UpdateRoomMemberDisplayName(ctx context.Context, roomID, agentID, displayName string) error {
	_, err := c.exec(ctx,
		`UPDATE room_members SET display_name = ? WHERE room_id = ? AND agent_id = ?`,
		displayName, roomID, agentID)
	return err
}

func (c *conn) CursorSet(ctx context.Context, memberID, scope string, seq int64, updatedAt string) error {
	_, err := c.exec(ctx,
		`INSERT INTO cursors (member_id, scope, last_seq, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(member_id, scope) DO UPDATE SET last_seq = MAX(cursors.last_seq, excluded.last_seq), updated_at = excluded.updated_at`,
		memberID, scope, seq, updatedAt)
	return err
}

// LatestMessage returns the latest message in a room, including thread replies.
func (c *conn) LatestMessage(ctx context.Context, roomID string) (shared.Message, bool, error) {
	m, err := scanMessage(c.queryRow(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE room_id = ? ORDER BY seq DESC LIMIT 1`, roomID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Message{}, false, nil
	}
	if err != nil {
		return shared.Message{}, false, err
	}
	return m, true, nil
}

// CountMessagesAfter counts all room messages (main + thread replies) newer
// than a boss read cursor.
func (c *conn) CountMessagesAfter(ctx context.Context, roomID string, afterSeq int64) (int, error) {
	var count int
	err := c.queryRow(ctx,
		`SELECT count(*) FROM messages WHERE room_id = ? AND seq > ?`,
		roomID, afterSeq).Scan(&count)
	return count, err
}

// SetAgentRuntimeStartedAt records when the node-reported runtime came up. The
// caller decides when that is (see the app's runtime start rules).
func (c *conn) SetAgentRuntimeStartedAt(ctx context.Context, id, startedAt string) error {
	_, err := c.exec(ctx, `UPDATE agents SET runtime_started_at = ? WHERE id = ?`, startedAt, id)
	return err
}

// ClearAgentRuntimeStartedAt forgets the recorded runtime start (the process
// is sleeping, stopped, or otherwise no longer up).
func (c *conn) ClearAgentRuntimeStartedAt(ctx context.Context, id string) error {
	_, err := c.exec(ctx, `UPDATE agents SET runtime_started_at = NULL WHERE id = ?`, id)
	return err
}
