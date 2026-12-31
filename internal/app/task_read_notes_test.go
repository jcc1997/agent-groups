package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func decodeTaskReadNotes(t *testing.T, out any) []shared.TaskNote {
	t.Helper()
	read, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("task_read result = %#v, want object", out)
	}
	rawNotes, ok := read["notes"]
	if !ok || rawNotes == nil {
		return nil
	}
	raw, err := json.Marshal(rawNotes)
	if err != nil {
		t.Fatalf("marshal notes: %v", err)
	}
	var notes []shared.TaskNote
	if err := json.Unmarshal(raw, &notes); err != nil {
		t.Fatalf("decode notes: %v", err)
	}
	return notes
}

func TestTaskReadIncludesTaskNotesInOrder(t *testing.T) {
	f := newT3TaskFixture(t)
	task := f.createTask(f.leaderA, f.issueA, "notes task", nil)
	taskID := task["id"].(string)

	// No notes yet: no error and the additive field is omitted.
	out, serr := f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID})
	if serr != nil {
		t.Fatalf("task_read without notes: %v", serr)
	}
	read, _ := out.(map[string]any)
	if _, ok := read["notes"]; ok {
		t.Fatalf("no-note task_read should omit notes, got %#v", read["notes"])
	}

	// Two notes: chronological order, text and author preserved.
	for i, text := range []string{"first note", "worker_continue note: 继续"} {
		if err := f.env.store.InsertTaskNote(f.ctx, shared.TaskNote{
			ID: fmt.Sprintf("tnote-%d", i), TaskID: taskID, AuthorID: f.leaderA,
			Text: text, CreatedAt: fmt.Sprintf("2026-01-01T00:00:%02dZ", i),
		}); err != nil {
			t.Fatalf("insert task note %d: %v", i, err)
		}
	}
	out, serr = f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID})
	if serr != nil {
		t.Fatalf("task_read with notes: %v", serr)
	}
	notes := decodeTaskReadNotes(t, out)
	if len(notes) != 2 {
		t.Fatalf("task_read notes = %+v, want 2", notes)
	}
	if notes[0].Text != "first note" || notes[1].Text != "worker_continue note: 继续" {
		t.Fatalf("task_read notes order/content = %+v", notes)
	}
	if notes[0].AuthorID != f.leaderA || notes[0].TaskID != taskID {
		t.Fatalf("task_read note metadata = %+v", notes[0])
	}
}

func TestWorkerContinueNoteVisibleInTaskRead(t *testing.T) {
	f := newManagerFixture(t)
	task := t4SeedTask(t, f, f.niumaA, "continue note task", shared.TaskInProgress)
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "继续做 T2",
	}); serr != nil {
		t.Fatalf("worker_continue: %v", serr)
	}
	out, serr := f.env.callTool(f.leaderA, "task_read", map[string]any{"taskId": task.ID})
	if serr != nil {
		t.Fatalf("task_read after worker_continue: %v", serr)
	}
	notes := decodeTaskReadNotes(t, out)
	if len(notes) != 1 || !strings.Contains(notes[0].Text, "worker_continue note: 继续做 T2") {
		t.Fatalf("task_read notes after worker_continue = %+v", notes)
	}
}
