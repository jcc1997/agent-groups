package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// ----- projects -----

const projectColumns = `id, name, description, status, repo_url, default_branch, node_id, directory, playbook, created_at, updated_at, archived_at`

func scanProject(row scanner) (shared.Project, error) {
	var p shared.Project
	var archivedAt sql.NullString
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Status, &p.RepoURL, &p.DefaultBranch,
		&p.NodeID, &p.Directory, &p.Playbook, &p.CreatedAt, &p.UpdatedAt, &archivedAt)
	if err != nil {
		return p, err
	}
	p.ArchivedAt = nullString(archivedAt)
	return p, nil
}

func (c *conn) CreateProject(ctx context.Context, p shared.Project) error {
	_, err := c.exec(ctx,
		`INSERT INTO projects (id, name, description, status, repo_url, default_branch, node_id, directory, playbook, created_at, updated_at, archived_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Description, p.Status, p.RepoURL, p.DefaultBranch,
		p.NodeID, p.Directory, p.Playbook, p.CreatedAt, p.UpdatedAt, nullable(p.ArchivedAt))
	return err
}

func (c *conn) GetProject(ctx context.Context, id string) (shared.Project, bool, error) {
	p, err := scanProject(c.queryRow(ctx, `SELECT `+projectColumns+` FROM projects WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Project{}, false, nil
	}
	if err != nil {
		return shared.Project{}, false, err
	}
	return p, true, nil
}

func (c *conn) ListProjects(ctx context.Context) ([]shared.Project, error) {
	rows, err := c.query(ctx, `SELECT `+projectColumns+` FROM projects ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (c *conn) UpdateProject(ctx context.Context, p shared.Project) error {
	_, err := c.exec(ctx,
		`UPDATE projects SET name = ?, description = ?, status = ?, repo_url = ?, default_branch = ?, node_id = ?, directory = ?, playbook = ?, updated_at = ?, archived_at = ? WHERE id = ?`,
		p.Name, p.Description, p.Status, p.RepoURL, p.DefaultBranch, p.NodeID, p.Directory, p.Playbook,
		p.UpdatedAt, nullable(p.ArchivedAt), p.ID)
	return err
}

func (c *conn) GetProjectPlaybook(ctx context.Context, projectID string) (content, updatedAt string, found bool, err error) {
	row := c.queryRow(ctx, `SELECT playbook, updated_at FROM projects WHERE id = ?`, projectID)
	err = row.Scan(&content, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return content, updatedAt, true, nil
}

func (c *conn) UpdateProjectPlaybook(ctx context.Context, projectID, content, updatedAt string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE projects SET playbook = ?, updated_at = ? WHERE id = ?`,
		content, updatedAt, projectID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ----- issues -----

const issueColumns = `id, project_id, number, title, goal, acceptance, constraints, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, created_at, updated_at, closed_at, archived_at`

func scanIssue(row scanner) (shared.Issue, error) {
	var r shared.Issue
	var closedAt, archivedAt sql.NullString
	err := row.Scan(&r.ID, &r.ProjectID, &r.Number, &r.Title, &r.Goal, &r.Acceptance, &r.Constraints, &r.OwnerAgentID,
		&r.Status, &r.AcceptanceRound, &r.Priority, &r.Track, &r.WaitingOnIssueID, &r.Frame,
		&r.CreatedAt, &r.UpdatedAt, &closedAt, &archivedAt)
	if err != nil {
		return r, err
	}
	r.ClosedAt = nullString(closedAt)
	r.ArchivedAt = nullString(archivedAt)
	return r, nil
}

func (c *conn) CreateIssue(ctx context.Context, r shared.Issue) error {
	if r.Priority == "" {
		r.Priority = shared.IssuePriorityMedium
	}
	if r.Status == "" {
		r.Status = shared.IssueDraft
	}
	if r.Number > 0 {
		_, err := c.exec(ctx,
			`INSERT INTO issues (id, project_id, number, title, goal, acceptance, constraints, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, created_at, updated_at, closed_at, archived_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.ProjectID, r.Number, r.Title, r.Goal, r.Acceptance, r.Constraints, r.OwnerAgentID,
			r.Status, r.AcceptanceRound, r.Priority, r.Track, r.WaitingOnIssueID, r.Frame,
			r.CreatedAt, r.UpdatedAt, nullable(r.ClosedAt), nullable(r.ArchivedAt))
		return err
	}
	// Per-project number starts at 1; the INSERT..SELECT computes max+1 in
	// the same write statement (paired with the UNIQUE(project_id, number)
	// index) so concurrent creates never share a number.
	_, err := c.exec(ctx,
		`INSERT INTO issues (id, project_id, number, title, goal, acceptance, constraints, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, created_at, updated_at, closed_at, archived_at)
		 SELECT ?, ?, COALESCE(MAX(number), 0) + 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		   FROM issues WHERE project_id = ?`,
		r.ID, r.ProjectID, r.Title, r.Goal, r.Acceptance, r.Constraints, r.OwnerAgentID,
		r.Status, r.AcceptanceRound, r.Priority, r.Track, r.WaitingOnIssueID, r.Frame,
		r.CreatedAt, r.UpdatedAt, nullable(r.ClosedAt), nullable(r.ArchivedAt), r.ProjectID)
	return err
}

func (c *conn) GetIssue(ctx context.Context, id string) (shared.Issue, bool, error) {
	r, err := scanIssue(c.queryRow(ctx, `SELECT `+issueColumns+` FROM issues WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Issue{}, false, nil
	}
	if err != nil {
		return shared.Issue{}, false, err
	}
	return r, true, nil
}

func (c *conn) ListIssues(ctx context.Context, projectID string) ([]shared.Issue, error) {
	rows, err := c.query(ctx, `SELECT `+issueColumns+` FROM issues WHERE project_id = ? ORDER BY number, created_at`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Issue{}
	for rows.Next() {
		r, err := scanIssue(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (c *conn) UpdateIssue(ctx context.Context, r shared.Issue) error {
	_, err := c.exec(ctx,
		`UPDATE issues SET title = ?, goal = ?, acceptance = ?, constraints = ?, owner_agent_id = ?, status = ?, acceptance_round = ?, priority = ?, track = ?, waiting_on_issue_id = ?, frame = ?, updated_at = ?, closed_at = ?, archived_at = ? WHERE id = ?`,
		r.Title, r.Goal, r.Acceptance, r.Constraints, r.OwnerAgentID, r.Status, r.AcceptanceRound,
		r.Priority, r.Track, r.WaitingOnIssueID, r.Frame, r.UpdatedAt, nullable(r.ClosedAt), nullable(r.ArchivedAt), r.ID)
	return err
}

func (c *conn) SetIssueStatus(ctx context.Context, id, status, closedAt, updatedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE issues SET status = ?, closed_at = ?, updated_at = ? WHERE id = ?`,
		status, nullable(closedAt), updatedAt, id)
	return err
}

// SetIssueOwner changes only the ownership columns, preserving the
// issue row, its tasks, history and evidence.
func (c *conn) SetIssueOwner(ctx context.Context, id, ownerAgentID, updatedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE issues SET owner_agent_id = ?, updated_at = ? WHERE id = ?`,
		ownerAgentID, updatedAt, id)
	return err
}

// ----- tasks -----

const taskColumns = `id, issue_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, created_at, updated_at`

func scanTask(row scanner) (shared.Task, error) {
	var t shared.Task
	var owner sql.NullString
	err := row.Scan(&t.ID, &t.IssueID, &t.Number, &t.Title, &t.Description, &t.CompletionCriteria, &t.Brief,
		&t.Status, &owner, &t.Branch, &t.MRURL, &t.DependsOn, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return t, err
	}
	t.OwnerAgentID = nullString(owner)
	t.DependsOnIDs = work.ParseDependsOnIDs(t.DependsOn)
	return t, nil
}

func taskNumberConflictError(err error) error {
	if err == nil {
		return nil
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "unique constraint failed") &&
		(strings.Contains(lower, "tasks.project_id") || strings.Contains(lower, "idx_tasks_project_number")) {
		return shared.Conflict("task number already exists in this project").
			WithHint("task numbers are unique per project; omit number to auto-assign the next available number")
	}
	return err
}

func (c *conn) CreateTask(ctx context.Context, t shared.Task) error {
	if t.Status == "" {
		t.Status = shared.TaskBacklog
	}
	if t.DependsOn == "" {
		if len(t.DependsOnIDs) > 0 {
			t.DependsOn = work.EncodeDependsOnIDs(t.DependsOnIDs)
		} else {
			t.DependsOn = "[]"
		}
	}
	if t.Number > 0 {
		res, err := c.exec(ctx,
			`INSERT INTO tasks (id, issue_id, project_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, created_at, updated_at)
			 SELECT ?, i.id, i.project_id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			   FROM issues i WHERE i.id = ?`,
			t.ID, t.Number, t.Title, t.Description, t.CompletionCriteria, t.Brief, t.Status,
			nullable(t.OwnerAgentID), t.Branch, t.MRURL, t.DependsOn, t.CreatedAt, t.UpdatedAt, t.IssueID)
		if err != nil {
			return taskNumberConflictError(err)
		}
		if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
			return shared.NotFound("issue not found")
		}
		return nil
	}
	// Per-project task numbers start at 1. The INSERT..SELECT computes max+1
	// atomically in one write statement while SQLite serializes writes, so
	// concurrent creates never share a project number; explicit numbers
	// continue from max. project_id comes from the owning issue.
	res, err := c.exec(ctx,
		`INSERT INTO tasks (id, issue_id, project_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, created_at, updated_at)
		 SELECT ?, i.id, i.project_id,
		        COALESCE((SELECT MAX(t.number)
		                    FROM tasks t
		                    JOIN issues ti ON ti.id = t.issue_id
		                   WHERE ti.project_id = i.project_id), 0) + 1,
		        ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		   FROM issues i WHERE i.id = ?`,
		t.ID, t.Title, t.Description, t.CompletionCriteria, t.Brief, t.Status,
		nullable(t.OwnerAgentID), t.Branch, t.MRURL, t.DependsOn, t.CreatedAt, t.UpdatedAt, t.IssueID)
	if err != nil {
		return taskNumberConflictError(err)
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
		return shared.NotFound("issue not found")
	}
	return nil
}

func (c *conn) GetTask(ctx context.Context, id string) (shared.Task, bool, error) {
	t, err := scanTask(c.queryRow(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Task{}, false, nil
	}
	if err != nil {
		return shared.Task{}, false, err
	}
	return t, true, nil
}

func (c *conn) ListTasks(ctx context.Context, issueID string) ([]shared.Task, error) {
	rows, err := c.query(ctx, `SELECT `+taskColumns+` FROM tasks WHERE issue_id = ? ORDER BY number, created_at`, issueID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListTasksByOwner returns every task owned by an agent (current task lookup).
func (c *conn) ListTasksByOwner(ctx context.Context, agentID string) ([]shared.Task, error) {
	rows, err := c.query(ctx,
		`SELECT `+taskColumns+` FROM tasks WHERE owner_agent_id = ? ORDER BY updated_at DESC`, agentID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// InsertTaskNote writes one task note (D4 task_notes).
func (c *conn) InsertTaskNote(ctx context.Context, note shared.TaskNote) error {
	_, err := c.exec(ctx,
		`INSERT INTO task_notes (id, task_id, author_id, text, created_at) VALUES (?, ?, ?, ?, ?)`,
		note.ID, note.TaskID, note.AuthorID, note.Text, note.CreatedAt)
	return err
}

func (c *conn) UpdateTask(ctx context.Context, t shared.Task) error {
	// issue_id/project_id are immutable here: a task stays under its issue
	// (and therefore project) even if the caller mutates a stale struct.
	if t.DependsOn == "" {
		if len(t.DependsOnIDs) > 0 {
			t.DependsOn = work.EncodeDependsOnIDs(t.DependsOnIDs)
		} else {
			t.DependsOn = "[]"
		}
	}
	_, err := c.exec(ctx,
		`UPDATE tasks SET title = ?, description = ?, completion_criteria = ?, brief = ?, status = ?, owner_agent_id = ?, branch = ?, mr_url = ?, depends_on = ?, updated_at = ? WHERE id = ?`,
		t.Title, t.Description, t.CompletionCriteria, t.Brief, t.Status, nullable(t.OwnerAgentID),
		t.Branch, t.MRURL, t.DependsOn, t.UpdatedAt, t.ID)
	return err
}

// ----- acceptances -----

const acceptanceColumns = `id, issue_id, leader_id, room_id, summary, branch, evidence, round, status, created_at, resolved_at, issue_ids`

func scanAcceptance(row scanner) (shared.Acceptance, error) {
	var a shared.Acceptance
	var roomID, resolvedAt sql.NullString
	var issueIDs string
	err := row.Scan(&a.ID, &a.IssueID, &a.LeaderID, &roomID, &a.Summary, &a.Branch, &a.Evidence,
		&a.Round, &a.Status, &a.CreatedAt, &resolvedAt, &issueIDs)
	if err != nil {
		return a, err
	}
	a.RoomID = nullString(roomID)
	a.ResolvedAt = nullString(resolvedAt)
	if issueIDs != "" && issueIDs != "[]" {
		_ = json.Unmarshal([]byte(issueIDs), &a.IssueIDs)
	}
	return a, nil
}

func (c *conn) InsertAcceptance(ctx context.Context, a shared.Acceptance) error {
	if a.Evidence == "" {
		a.Evidence = "[]"
	}
	issueIDs := "[]"
	if list := a.AllIssueIDs(); len(list) > 1 {
		if raw, err := json.Marshal(list); err == nil {
			issueIDs = string(raw)
		}
	}
	_, err := c.exec(ctx,
		`INSERT INTO acceptances (id, issue_id, leader_id, room_id, summary, branch, evidence, round, status, created_at, resolved_at, issue_ids)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.IssueID, a.LeaderID, nullable(a.RoomID), a.Summary, a.Branch, a.Evidence,
		a.Round, a.Status, a.CreatedAt, nullable(a.ResolvedAt), issueIDs)
	return err
}

func (c *conn) GetAcceptance(ctx context.Context, id string) (shared.Acceptance, bool, error) {
	a, err := scanAcceptance(c.queryRow(ctx, `SELECT `+acceptanceColumns+` FROM acceptances WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Acceptance{}, false, nil
	}
	if err != nil {
		return shared.Acceptance{}, false, err
	}
	return a, true, nil
}

// GetAcceptanceByRoom finds the acceptance record created for a room.
func (c *conn) GetAcceptanceByRoom(ctx context.Context, roomID string) (shared.Acceptance, bool, error) {
	a, err := scanAcceptance(c.queryRow(ctx,
		`SELECT `+acceptanceColumns+` FROM acceptances WHERE room_id = ? ORDER BY created_at DESC LIMIT 1`, roomID))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Acceptance{}, false, nil
	}
	if err != nil {
		return shared.Acceptance{}, false, err
	}
	return a, true, nil
}

func (c *conn) ListAcceptances(ctx context.Context) ([]shared.Acceptance, error) {
	rows, err := c.query(ctx, `SELECT `+acceptanceColumns+` FROM acceptances ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Acceptance{}
	for rows.Next() {
		a, err := scanAcceptance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (c *conn) ListAcceptancesByIssue(ctx context.Context, issueID string) ([]shared.Acceptance, error) {
	// n:1 links live in the JSON issue_ids column; the table is small, so
	// filter in Go instead of relying on JSON string matching.
	all, err := c.ListAcceptances(ctx)
	if err != nil {
		return nil, err
	}
	out := []shared.Acceptance{}
	for _, a := range all {
		for _, id := range a.AllIssueIDs() {
			if id == issueID {
				out = append(out, a)
				break
			}
		}
	}
	return out, nil
}

// UpdateAcceptanceSubmission rewrites the mutable submission fields of an
// acceptance card reused for a new round (n:1 links, round, summary, branch,
// evidence) and reopens it: status returns to submitted and the previous
// resolution timestamp is cleared.
func (c *conn) UpdateAcceptanceSubmission(ctx context.Context, a shared.Acceptance) error {
	issueIDs := "[]"
	if list := a.AllIssueIDs(); len(list) > 1 {
		if raw, err := json.Marshal(list); err == nil {
			issueIDs = string(raw)
		}
	}
	_, err := c.exec(ctx,
		`UPDATE acceptances SET issue_id = ?, issue_ids = ?, summary = ?, branch = ?, evidence = ?, round = ?, status = ?, resolved_at = ?
		 WHERE id = ?`,
		a.IssueID, issueIDs, a.Summary, a.Branch, a.Evidence, a.Round, a.Status, nullable(a.ResolvedAt), a.ID)
	return err
}

func (c *conn) SetAcceptanceStatus(ctx context.Context, id, status, resolvedAt string) error {
	_, err := c.exec(ctx, `UPDATE acceptances SET status = ?, resolved_at = ? WHERE id = ?`,
		status, nullable(resolvedAt), id)
	return err
}

// ----- audit -----

func (c *conn) InsertAudit(ctx context.Context, actorID, action, target, detail, createdAt string) error {
	if detail == "" {
		detail = "{}"
	} else if !json.Valid([]byte(detail)) {
		detail = "{}"
	}
	_, err := c.exec(ctx,
		`INSERT INTO audit_log (actor_id, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?)`,
		actorID, action, nullable(target), detail, createdAt)
	return err
}

// ListIssueOwnerAudits returns ownership audit rows for one issue,
// newest first. actions is the allowlist of ownership audit action names.
func (c *conn) ListIssueOwnerAudits(ctx context.Context, target string, actions []string, limit int) ([]shared.IssueOwnerAudit, error) {
	out := []shared.IssueOwnerAudit{}
	if len(actions) == 0 {
		return out, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(actions)), ",")
	args := make([]any, 0, len(actions)+2)
	args = append(args, target)
	for _, action := range actions {
		args = append(args, action)
	}
	args = append(args, limit)
	rows, err := c.query(ctx,
		`SELECT id, actor_id, action, COALESCE(target, ''), detail, created_at, COALESCE(delegated_by, '')
		   FROM audit_log
		  WHERE target = ? AND action IN (`+placeholders+`)
		  ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			audit  shared.IssueOwnerAudit
			detail string
		)
		if err := rows.Scan(&audit.ID, &audit.ActorID, &audit.Action, &audit.Target, &detail, &audit.CreatedAt, &audit.DelegatedBy); err != nil {
			return nil, err
		}
		if detail != "" && json.Valid([]byte(detail)) {
			audit.Detail = json.RawMessage(detail)
		} else {
			audit.Detail = json.RawMessage("{}")
		}
		out = append(out, audit)
	}
	return out, rows.Err()
}

// ListAcceptanceAudits returns audit_log rows whose target is an acceptance
// card id, restricted to the outcome lifecycle actions, newest first.
func (c *conn) ListAcceptanceAudits(ctx context.Context, acceptanceID string, limit int) ([]shared.AcceptanceAudit, error) {
	out := []shared.AcceptanceAudit{}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := c.query(ctx,
		`SELECT id, actor_id, action, COALESCE(target, ''), detail, created_at,
		        COALESCE(delegated_by, ''), COALESCE(source_room_id, ''), COALESCE(source_message_id, '')
		   FROM audit_log
		  WHERE target = ? AND action IN ('acceptance.submit', 'decision', 'acceptance.withdraw', 'acceptance.supersede')
		  ORDER BY id DESC LIMIT ?`, acceptanceID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			audit  shared.AcceptanceAudit
			detail string
		)
		if err := rows.Scan(&audit.ID, &audit.ActorID, &audit.Action, &audit.Target, &detail, &audit.CreatedAt,
			&audit.DelegatedBy, &audit.RoomID, &audit.SourceMessageID); err != nil {
			return nil, err
		}
		if detail != "" && json.Valid([]byte(detail)) {
			audit.Detail = json.RawMessage(detail)
		} else {
			audit.Detail = json.RawMessage("{}")
		}
		out = append(out, audit)
	}
	return out, rows.Err()
}
