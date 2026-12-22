-- sqlite3 -readonly HUB_DB, bind :project first. No message bodies or credentials.
-- A missing update is a prompt to investigate, never proof of a failed run.
WITH notes AS (
  SELECT task_id, max(julianday(created_at)) AS last_note
  FROM task_notes GROUP BY task_id
), work AS (
  SELECT r.owner_agent_id AS leader, t.owner_agent_id AS worker,
         t.id AS task, t.status AS state, a.status AS agent,
         CAST((julianday('now') - max(julianday(t.updated_at),
              coalesce(notes.last_note, 0))) * 1440 AS INTEGER) AS quiet_minutes
  FROM tasks t JOIN requirements r ON r.id = t.requirement_id
  LEFT JOIN agents a ON a.id = t.owner_agent_id
  LEFT JOIN notes ON notes.task_id = t.id
  WHERE r.project_id = :project AND t.status IN ('in_progress','blocked')
)
SELECT leader, worker, task, state, agent, quiet_minutes FROM work
WHERE state = 'blocked' OR agent IS NULL OR agent IN ('error','stopped','stalled')
   OR quiet_minutes IS NULL OR quiet_minutes >= 30
ORDER BY quiet_minutes DESC, task;
