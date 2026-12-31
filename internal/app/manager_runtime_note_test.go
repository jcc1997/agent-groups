package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

func t4SeedTask(t *testing.T, f *managerFixture, ownerID, title string, status string) shared.Task {
	t.Helper()
	project := t5SeedRequestProject(t, f.ctx, f.env.store, "worker continue note")
	issue := t5SeedRequestIssue(t, f.ctx, f.env.store, project.ID, f.leaderA, "note issue "+title)
	task := shared.Task{
		ID: id.New("task"), IssueID: issue.ID, Title: title, Description: "desc " + title,
		CompletionCriteria: "criteria " + title, Brief: "brief " + title,
		Status: status, OwnerAgentID: ownerID, Branch: "feat/" + title,
		DependsOn: "[]", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	if err := f.env.store.CreateTask(f.ctx, task); err != nil {
		t.Fatalf("seed task %s: %v", title, err)
	}
	got, found, err := f.env.store.GetTask(f.ctx, task.ID)
	if err != nil || !found {
		t.Fatalf("read task %s: found=%v err=%v", task.ID, found, err)
	}
	return got
}

func t4TaskNoteCount(t *testing.T, f *managerFixture, taskID string) int {
	t.Helper()
	var n int
	if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM task_notes WHERE task_id = ?`, taskID).Scan(&n); err != nil {
		t.Fatalf("count task_notes: %v", err)
	}
	return n
}

func TestWorkerContinueNoteRecordsTaskNote(t *testing.T) {
	f := newManagerFixture(t)
	task := t4SeedTask(t, f, f.niumaA, "note task", shared.TaskInProgress)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "模型已修好，请继续 task",
	})
	if serr != nil {
		t.Fatalf("worker_continue: %v", serr)
	}
	if out["continued"] != true || out["status"] != shared.AgentIdle {
		t.Fatalf("worker_continue result = %v", out)
	}
	if out["noteRecorded"] != task.ID {
		t.Fatalf("noteRecorded = %v, want task %s", out["noteRecorded"], task.ID)
	}
	noteID, _ := out["noteId"].(string)
	if noteID == "" {
		t.Fatalf("noteId missing from result: %v", out)
	}
	var text, author string
	if err := f.env.db.QueryRow(`SELECT text, author_id FROM task_notes WHERE id = ?`, noteID).Scan(&text, &author); err != nil {
		t.Fatalf("read task note %s: %v", noteID, err)
	}
	if !strings.Contains(text, "worker_continue note:") || !strings.Contains(text, "模型已修好，请继续 task") {
		t.Fatalf("task note text = %q", text)
	}
	if author != f.leaderA {
		t.Fatalf("task note author = %q, want %q", author, f.leaderA)
	}
	// The continue reminder is still delivered with the note (existing semantics).
	sends := f.env.waitSends(f.niumaA, 1)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "模型已修好，请继续 task") {
		t.Fatalf("continue reminder = %+v", sends)
	}
}

func TestWorkerContinueWithoutNoteWritesNoTaskNote(t *testing.T) {
	f := newManagerFixture(t)
	task := t4SeedTask(t, f, f.niumaA, "no note task", shared.TaskInProgress)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("worker_continue: %v", serr)
	}
	if _, ok := out["noteRecorded"]; ok {
		t.Fatalf("no-note continue should not report noteRecorded: %v", out)
	}
	if got := t4TaskNoteCount(t, f, task.ID); got != 0 {
		t.Fatalf("no-note continue wrote %d task notes", got)
	}
	var audits int
	if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'agent.continue.note'`).Scan(&audits); err != nil {
		t.Fatalf("count agent.continue.note: %v", err)
	}
	if audits != 0 {
		t.Fatalf("no-note continue wrote %d agent.continue.note audits", audits)
	}
}

func TestWorkerContinueNoteFallsBackToBlockedTask(t *testing.T) {
	f := newManagerFixture(t)
	blocked := t4SeedTask(t, f, f.niumaA, "blocked task", shared.TaskBlocked)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "任务卡住了，先看这个",
	})
	if serr != nil {
		t.Fatalf("worker_continue: %v", serr)
	}
	if out["noteRecorded"] != blocked.ID {
		t.Fatalf("noteRecorded = %v, want blocked task %s", out["noteRecorded"], blocked.ID)
	}
	var text string
	if err := f.env.db.QueryRow(`SELECT text FROM task_notes WHERE task_id = ?`, blocked.ID).Scan(&text); err != nil {
		t.Fatalf("read blocked task note: %v", err)
	}
	if !strings.Contains(text, "任务卡住了，先看这个") {
		t.Fatalf("blocked task note text = %q", text)
	}
}

func TestWorkerContinueNoteAuditFallbackWithoutAnyTask(t *testing.T) {
	f := newManagerFixture(t)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "没有 task 也要留痕",
	})
	if serr != nil {
		t.Fatalf("worker_continue: %v", serr)
	}
	if out["noteRecorded"] != "audit" {
		t.Fatalf("noteRecorded = %v, want audit fallback", out["noteRecorded"])
	}
	var detail string
	if err := f.env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'agent.continue.note' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("read agent.continue.note audit: %v", err)
	}
	if !strings.Contains(detail, "没有 task 也要留痕") {
		t.Fatalf("audit fallback detail = %q", detail)
	}
}

func TestWorkerContinueNoteWriteFailureDoesNotBlockContinue(t *testing.T) {
	f := newManagerFixture(t)
	task := t4SeedTask(t, f, f.niumaA, "failing note task", shared.TaskInProgress)
	if _, err := f.env.db.Exec(
		`CREATE TRIGGER fail_task_notes BEFORE INSERT ON task_notes BEGIN SELECT RAISE(ABORT, 'task_notes unavailable'); END`,
	); err != nil {
		t.Fatalf("create failing trigger: %v", err)
	}
	out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "写 note 会失败但继续应成功",
	})
	if serr != nil {
		t.Fatalf("worker_continue must not be blocked by note failure: %v", serr)
	}
	if out["continued"] != true {
		t.Fatalf("worker_continue result = %v", out)
	}
	if _, ok := out["noteRecorded"]; ok {
		t.Fatalf("failed note write should not report noteRecorded: %v", out)
	}
	if got := t4TaskNoteCount(t, f, task.ID); got != 0 {
		t.Fatalf("failing trigger still left %d task notes", got)
	}
	sends := f.env.waitSends(f.niumaA, 1)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "写 note 会失败但继续应成功") {
		t.Fatalf("continue reminder = %+v", sends)
	}
}
