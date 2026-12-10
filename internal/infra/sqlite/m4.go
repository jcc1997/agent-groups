package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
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

// ----- images -----

const imageColumns = `id, project_id, tag, dockerfile, context_path, ref, status, error, log_path, created_at, built_at`

func scanImage(row scanner) (shared.Image, error) {
	var img shared.Image
	var ref, errMsg, logPath, builtAt sql.NullString
	err := row.Scan(&img.ID, &img.ProjectID, &img.Tag, &img.Dockerfile, &img.ContextPath, &ref,
		&img.Status, &errMsg, &logPath, &img.CreatedAt, &builtAt)
	if err != nil {
		return img, err
	}
	img.Ref = nullString(ref)
	img.Error = nullString(errMsg)
	img.LogPath = nullString(logPath)
	img.BuiltAt = nullString(builtAt)
	return img, nil
}

func (c *conn) CreateImage(ctx context.Context, img shared.Image) error {
	_, err := c.exec(ctx,
		`INSERT INTO images (id, project_id, tag, dockerfile, context_path, ref, status, error, log_path, created_at, built_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		img.ID, img.ProjectID, img.Tag, img.Dockerfile, img.ContextPath, nullable(img.Ref),
		img.Status, nullable(img.Error), nullable(img.LogPath), img.CreatedAt, nullable(img.BuiltAt))
	return err
}

func (c *conn) GetImage(ctx context.Context, id string) (shared.Image, bool, error) {
	img, err := scanImage(c.queryRow(ctx, `SELECT `+imageColumns+` FROM images WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Image{}, false, nil
	}
	if err != nil {
		return shared.Image{}, false, err
	}
	return img, true, nil
}

func (c *conn) ListImages(ctx context.Context, projectID string) ([]shared.Image, error) {
	rows, err := c.query(ctx, `SELECT `+imageColumns+` FROM images WHERE project_id = ? ORDER BY created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Image{}
	for rows.Next() {
		img, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (c *conn) UpdateImageStatus(ctx context.Context, id, status, errMsg, logPath, builtAt string) error {
	_, err := c.exec(ctx,
		`UPDATE images SET status = ?, error = ?, log_path = CASE WHEN ? = '' THEN log_path ELSE ? END, built_at = ? WHERE id = ?`,
		status, nullable(errMsg), logPath, logPath, nullable(builtAt), id)
	return err
}

// ----- containers -----

const containerColumns = `id, project_id, image_id, docker_id, name, mode, ref, status, ports, created_by, created_at, updated_at`

func scanContainer(row scanner) (shared.Container, error) {
	var ct shared.Container
	var name, ref sql.NullString
	var portsJSON string
	err := row.Scan(&ct.ID, &ct.ProjectID, &ct.ImageID, &ct.DockerID, &name, &ct.Mode, &ref, &ct.Status,
		&portsJSON, &ct.CreatedBy, &ct.CreatedAt, &ct.UpdatedAt)
	if err != nil {
		return ct, err
	}
	if portsJSON == "" {
		portsJSON = "[]"
	}
	ct.Ports = json.RawMessage(portsJSON)
	ct.Name = nullString(name)
	ct.Ref = nullString(ref)
	return ct, nil
}

func (c *conn) CreateContainer(ctx context.Context, ct shared.Container) error {
	ports := string(ct.Ports)
	if ports == "" {
		ports = "[]"
	}
	_, err := c.exec(ctx,
		`INSERT INTO containers (id, project_id, image_id, docker_id, name, mode, ref, status, ports, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ct.ID, ct.ProjectID, ct.ImageID, ct.DockerID, nullable(ct.Name), ct.Mode, nullable(ct.Ref), ct.Status,
		ports, ct.CreatedBy, ct.CreatedAt, ct.UpdatedAt)
	return err
}

func (c *conn) GetContainer(ctx context.Context, id string) (shared.Container, bool, error) {
	ct, err := scanContainer(c.queryRow(ctx, `SELECT `+containerColumns+` FROM containers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Container{}, false, nil
	}
	if err != nil {
		return shared.Container{}, false, err
	}
	return ct, true, nil
}

func (c *conn) ListContainers(ctx context.Context, projectID string) ([]shared.Container, error) {
	rows, err := c.query(ctx, `SELECT `+containerColumns+` FROM containers WHERE project_id = ? ORDER BY created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Container{}
	for rows.Next() {
		ct, err := scanContainer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ct)
	}
	return out, rows.Err()
}

func (c *conn) UpdateContainerStatus(ctx context.Context, id, status, updatedAt string) error {
	_, err := c.exec(ctx, `UPDATE containers SET status = ?, updated_at = ? WHERE id = ?`, status, updatedAt, id)
	return err
}

// ----- container execs -----

const execColumns = `id, container_id, agent_id, command, status, exit_code, output_path, error, created_at, finished_at`

func scanExec(row scanner) (shared.ContainerExec, error) {
	var e shared.ContainerExec
	var exitCode sql.NullInt64
	var outputPath, errMsg, finishedAt sql.NullString
	err := row.Scan(&e.ID, &e.ContainerID, &e.AgentID, &e.Command, &e.Status, &exitCode,
		&outputPath, &errMsg, &e.CreatedAt, &finishedAt)
	if err != nil {
		return e, err
	}
	if exitCode.Valid {
		code := int(exitCode.Int64)
		e.ExitCode = &code
	}
	e.OutputPath = nullString(outputPath)
	e.Error = nullString(errMsg)
	e.FinishedAt = nullString(finishedAt)
	return e, nil
}

func (c *conn) CreateContainerExec(ctx context.Context, e shared.ContainerExec) error {
	var exitCode any
	if e.ExitCode != nil {
		exitCode = *e.ExitCode
	}
	_, err := c.exec(ctx,
		`INSERT INTO container_execs (id, container_id, agent_id, command, status, exit_code, output_path, error, created_at, finished_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.ContainerID, e.AgentID, e.Command, e.Status, exitCode, nullable(e.OutputPath),
		nullable(e.Error), e.CreatedAt, nullable(e.FinishedAt))
	return err
}

func (c *conn) GetContainerExec(ctx context.Context, id string) (shared.ContainerExec, bool, error) {
	e, err := scanExec(c.queryRow(ctx, `SELECT `+execColumns+` FROM container_execs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.ContainerExec{}, false, nil
	}
	if err != nil {
		return shared.ContainerExec{}, false, err
	}
	return e, true, nil
}

func (c *conn) UpdateContainerExec(ctx context.Context, id, status string, exitCode *int, outputPath, errMsg, finishedAt string) error {
	var code any
	if exitCode != nil {
		code = *exitCode
	}
	_, err := c.exec(ctx,
		`UPDATE container_execs SET status = ?, exit_code = ?, output_path = CASE WHEN ? = '' THEN output_path ELSE ? END, error = ?, finished_at = ? WHERE id = ?`,
		status, code, outputPath, outputPath, nullable(errMsg), nullable(finishedAt), id)
	return err
}

// RecoverAsyncState marks interrupted async work after a hub restart (D4 §5.7).
func (c *conn) RecoverAsyncState(ctx context.Context, now string) error {
	if _, err := c.exec(ctx,
		`UPDATE images SET status = ?, error = 'hub restarted during build' WHERE status = ?`,
		shared.ImageFailed, shared.ImageBuilding); err != nil {
		return err
	}
	if _, err := c.exec(ctx,
		`UPDATE container_execs SET status = ?, error = 'hub restarted during exec', finished_at = ? WHERE status = ?`,
		shared.ExecUnknown, now, shared.ExecRunning); err != nil {
		return err
	}
	_, err := c.exec(ctx,
		`UPDATE container_execs SET exit_code = exit_code WHERE status = ?`, shared.ExecRunning)
	return err
}

// jsonValid is a small helper used by tests/scan paths needing JSON defaults.
func jsonValid(raw string) bool { return json.Valid([]byte(raw)) }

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
