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

const issueColumns = `id, project_id, number, title, goal, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, created_at, updated_at, closed_at, archived_at`

func scanIssue(row scanner) (shared.Issue, error) {
	var r shared.Issue
	var closedAt, archivedAt sql.NullString
	err := row.Scan(&r.ID, &r.ProjectID, &r.Number, &r.Title, &r.Goal, &r.OwnerAgentID,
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
			`INSERT INTO issues (id, project_id, number, title, goal, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, created_at, updated_at, closed_at, archived_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.ProjectID, r.Number, r.Title, r.Goal, r.OwnerAgentID,
			r.Status, r.AcceptanceRound, r.Priority, r.Track, r.WaitingOnIssueID, r.Frame,
			r.CreatedAt, r.UpdatedAt, nullable(r.ClosedAt), nullable(r.ArchivedAt))
		return err
	}
	// Per-project number starts at 1; the INSERT..SELECT computes max+1 in
	// the same write statement (paired with the UNIQUE(project_id, number)
	// index) so concurrent creates never share a number.
	_, err := c.exec(ctx,
		`INSERT INTO issues (id, project_id, number, title, goal, owner_agent_id, status, acceptance_round, priority, track, waiting_on_issue_id, frame, created_at, updated_at, closed_at, archived_at)
		 SELECT ?, ?, COALESCE(MAX(number), 0) + 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		   FROM issues WHERE project_id = ?`,
		r.ID, r.ProjectID, r.Title, r.Goal, r.OwnerAgentID,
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

// ListAllIssues returns every issue regardless of project, ordered by project
// then number (dashboard throughput series).
func (c *conn) ListAllIssues(ctx context.Context) ([]shared.Issue, error) {
	rows, err := c.query(ctx, `SELECT `+issueColumns+` FROM issues ORDER BY project_id, number, created_at`)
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
		`UPDATE issues SET title = ?, goal = ?, owner_agent_id = ?, status = ?, acceptance_round = ?, priority = ?, track = ?, waiting_on_issue_id = ?, frame = ?, updated_at = ?, closed_at = ?, archived_at = ? WHERE id = ?`,
		r.Title, r.Goal, r.OwnerAgentID, r.Status, r.AcceptanceRound,
		r.Priority, r.Track, r.WaitingOnIssueID, r.Frame, r.UpdatedAt, nullable(r.ClosedAt), nullable(r.ArchivedAt), r.ID)
	return err
}

// UpdateIssueCAS applies only the mutable columns that differ between
// expected and next, guarded by a compare-and-swap against every mutable
// column of expected. Comparing the old values (rather than only updated_at,
// which is second-granularity RFC3339) detects two writes in the same second.
// It returns (false, nil) when the stored row no longer matches expected.
func (c *conn) UpdateIssueCAS(ctx context.Context, expected, next shared.Issue) (bool, error) {
	if next.ID != expected.ID {
		return false, shared.BadArg("issue id mismatch in conditional update")
	}
	sets := make([]string, 0, 12)
	args := make([]any, 0, 32)
	set := func(column string, changed bool, value any) {
		if !changed {
			return
		}
		sets = append(sets, column+" = ?")
		args = append(args, value)
	}
	set("title", next.Title != expected.Title, next.Title)
	set("goal", next.Goal != expected.Goal, next.Goal)
	set("owner_agent_id", next.OwnerAgentID != expected.OwnerAgentID, next.OwnerAgentID)
	set("status", next.Status != expected.Status, next.Status)
	set("acceptance_round", next.AcceptanceRound != expected.AcceptanceRound, next.AcceptanceRound)
	set("priority", next.Priority != expected.Priority, next.Priority)
	set("track", next.Track != expected.Track, next.Track)
	set("waiting_on_issue_id", next.WaitingOnIssueID != expected.WaitingOnIssueID, next.WaitingOnIssueID)
	set("frame", next.Frame != expected.Frame, next.Frame)
	set("updated_at", next.UpdatedAt != expected.UpdatedAt, next.UpdatedAt)
	set("closed_at", next.ClosedAt != expected.ClosedAt, nullable(next.ClosedAt))
	set("archived_at", next.ArchivedAt != expected.ArchivedAt, nullable(next.ArchivedAt))
	const casWhere = `id = ? AND title = ? AND goal = ? AND owner_agent_id = ? AND status = ?
		    AND acceptance_round = ? AND priority = ? AND track = ? AND waiting_on_issue_id = ?
		    AND frame = ? AND updated_at = ? AND closed_at IS ? AND archived_at IS ?`
	whereArgs := []any{
		expected.ID, expected.Title, expected.Goal, expected.OwnerAgentID, expected.Status,
		expected.AcceptanceRound, expected.Priority, expected.Track, expected.WaitingOnIssueID,
		expected.Frame, expected.UpdatedAt, nullable(expected.ClosedAt), nullable(expected.ArchivedAt),
	}
	if len(sets) == 0 {
		// No-op CAS: verify the stored row still matches expected.
		var one int
		err := c.queryRow(ctx, `SELECT 1 FROM issues WHERE `+casWhere+` LIMIT 1`, whereArgs...).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return true, nil
	}
	args = append(args, whereArgs...)
	res, err := c.exec(ctx,
		`UPDATE issues SET `+strings.Join(sets, ", ")+` WHERE `+casWhere, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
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

const taskColumns = `id, issue_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, thread_root_id, dispatch_message_id, dispatch_room_id, created_at, updated_at, done_at, done_source`

// taskDoneSourceRecorded marks a done_at written by the live status path.
const taskDoneSourceRecorded = "recorded"

func scanTask(row scanner) (shared.Task, error) {
	var t shared.Task
	var owner, threadRoot, dispatchMessage, dispatchRoom, doneAt, doneSource sql.NullString
	err := row.Scan(&t.ID, &t.IssueID, &t.Number, &t.Title, &t.Description, &t.CompletionCriteria, &t.Brief,
		&t.Status, &owner, &t.Branch, &t.MRURL, &t.DependsOn, &threadRoot, &dispatchMessage, &dispatchRoom,
		&t.CreatedAt, &t.UpdatedAt, &doneAt, &doneSource)
	if err != nil {
		return t, err
	}
	t.OwnerAgentID = nullString(owner)
	t.DependsOnIDs = work.ParseDependsOnIDs(t.DependsOn)
	t.ThreadRootID = nullString(threadRoot)
	t.DispatchMessageID = nullString(dispatchMessage)
	t.DispatchRoomID = nullString(dispatchRoom)
	t.DoneAt = nullString(doneAt)
	t.DoneSource = nullString(doneSource)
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
			`INSERT INTO tasks (id, issue_id, project_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, thread_root_id, dispatch_message_id, dispatch_room_id, created_at, updated_at)
			 SELECT ?, i.id, i.project_id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			   FROM issues i WHERE i.id = ?`,
			t.ID, t.Number, t.Title, t.Description, t.CompletionCriteria, t.Brief, t.Status,
			nullable(t.OwnerAgentID), t.Branch, t.MRURL, t.DependsOn,
			nullable(t.ThreadRootID), nullable(t.DispatchMessageID), nullable(t.DispatchRoomID),
			t.CreatedAt, t.UpdatedAt, t.IssueID)
		if err != nil {
			return taskNumberConflictError(err)
		}
		if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
			return shared.NotFound("issue not found")
		}
		return c.stampCreatedDone(ctx, t)
	}
	// Per-project task numbers start at 1. The INSERT..SELECT computes max+1
	// atomically in one write statement while SQLite serializes writes, so
	// concurrent creates never share a project number; explicit numbers
	// continue from max. project_id comes from the owning issue.
	res, err := c.exec(ctx,
		`INSERT INTO tasks (id, issue_id, project_id, number, title, description, completion_criteria, brief, status, owner_agent_id, branch, mr_url, depends_on, thread_root_id, dispatch_message_id, dispatch_room_id, created_at, updated_at)
		 SELECT ?, i.id, i.project_id,
		        COALESCE((SELECT MAX(t.number)
		                    FROM tasks t
		                    JOIN issues ti ON ti.id = t.issue_id
		                   WHERE ti.project_id = i.project_id), 0) + 1,
		        ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		   FROM issues i WHERE i.id = ?`,
		t.ID, t.Title, t.Description, t.CompletionCriteria, t.Brief, t.Status,
		nullable(t.OwnerAgentID), t.Branch, t.MRURL, t.DependsOn,
		nullable(t.ThreadRootID), nullable(t.DispatchMessageID), nullable(t.DispatchRoomID),
		t.CreatedAt, t.UpdatedAt, t.IssueID)
	if err != nil {
		return taskNumberConflictError(err)
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
		return shared.NotFound("issue not found")
	}
	return c.stampCreatedDone(ctx, t)
}

// stampCreatedDone records done_at for a task inserted already done, so the
// authoritative completion time never depends on the create path.
func (c *conn) stampCreatedDone(ctx context.Context, t shared.Task) error {
	if t.Status != shared.TaskDone {
		return nil
	}
	at := t.UpdatedAt
	if at == "" {
		at = t.CreatedAt
	}
	_, err := c.exec(ctx,
		`UPDATE tasks SET done_at = ?, done_source = ? WHERE id = ?`,
		at, taskDoneSourceRecorded, t.ID)
	return err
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

// ListAllTasks returns every task row across all issues (task_search read
// model and the dashboard throughput series). Newest-updated first; task_search
// re-sorts with a stable tie-break and the dashboard does not depend on order.
func (c *conn) ListAllTasks(ctx context.Context) ([]shared.Task, error) {
	rows, err := c.query(ctx, `SELECT `+taskColumns+` FROM tasks ORDER BY updated_at DESC, id`)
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

// ListTaskNotesByTask returns the notes of the given task ids, oldest first.
func (c *conn) ListTaskNotesByTask(ctx context.Context, taskIDs []string) ([]shared.TaskNote, error) {
	out := []shared.TaskNote{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")
	args := make([]any, 0, len(taskIDs))
	for _, id := range taskIDs {
		args = append(args, id)
	}
	rows, err := c.query(ctx,
		`SELECT id, task_id, author_id, text, created_at FROM task_notes
		  WHERE task_id IN (`+ph+`) ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var n shared.TaskNote
		if err := rows.Scan(&n.ID, &n.TaskID, &n.AuthorID, &n.Text, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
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

// taskNotesReadLimit bounds ListTaskNotes so a long note history cannot bloat
// task_read; the most recent notes are kept.
const taskNotesReadLimit = 100

// ListTaskNotes returns one task's notes in chronological order (oldest first),
// keeping the most recent taskNotesReadLimit entries.
func (c *conn) ListTaskNotes(ctx context.Context, taskID string) ([]shared.TaskNote, error) {
	rows, err := c.query(ctx,
		`SELECT id, task_id, author_id, text, created_at FROM (
			SELECT id, task_id, author_id, text, created_at, rowid AS rid
			FROM task_notes WHERE task_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?
		) ORDER BY created_at ASC, rid ASC`,
		taskID, taskNotesReadLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.TaskNote{}
	for rows.Next() {
		var note shared.TaskNote
		if err := rows.Scan(&note.ID, &note.TaskID, &note.AuthorID, &note.Text, &note.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, note)
	}
	return out, rows.Err()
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
	// done_at is the single write point for completion time. Entering done
	// stamps it once (kept on later edits while done); leaving done clears it.
	_, err := c.exec(ctx,
		`UPDATE tasks SET title = ?, description = ?, completion_criteria = ?, brief = ?, status = ?, owner_agent_id = ?, branch = ?, mr_url = ?, depends_on = ?, thread_root_id = ?, dispatch_message_id = ?, dispatch_room_id = ?, updated_at = ?,
		        done_at = CASE WHEN ? = 'done' THEN CASE WHEN status = 'done' THEN done_at ELSE ? END ELSE NULL END,
		        done_source = CASE WHEN ? = 'done' THEN CASE WHEN status = 'done' THEN done_source ELSE '`+taskDoneSourceRecorded+`' END ELSE NULL END
		 WHERE id = ?`,
		t.Title, t.Description, t.CompletionCriteria, t.Brief, t.Status, nullable(t.OwnerAgentID),
		t.Branch, t.MRURL, t.DependsOn,
		nullable(t.ThreadRootID), nullable(t.DispatchMessageID), nullable(t.DispatchRoomID),
		t.UpdatedAt,
		t.Status, t.UpdatedAt,
		t.Status,
		t.ID)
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
