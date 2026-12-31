package sqlite

import (
	"context"
	"fmt"
	"testing"

	"agent-groups/internal/domain/shared"
)

func seedTaskNotesTask(t *testing.T, store *Store, taskID string) {
	t.Helper()
	ctx := context.Background()
	now := "2026-01-01T00:00:00Z"
	seedTaskT3Project(t, store, "proj-notes")
	seedTaskT3Issue(t, store, "proj-notes", "iss-notes")
	if err := store.CreateTask(ctx, shared.Task{
		ID: taskID, IssueID: "iss-notes", Title: "notes task", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create task %s: %v", taskID, err)
	}
}

func TestListTaskNotesEmptyAndChronological(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskNotesTask(t, store, "task-notes")

	empty, err := store.ListTaskNotes(ctx, "task-notes")
	if err != nil {
		t.Fatalf("list empty notes: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty notes = %+v, want none", empty)
	}

	now := "2026-01-01T00:00:00Z"
	for i, text := range []string{"older", "same-time-a", "same-time-b"} {
		if err := store.InsertTaskNote(ctx, shared.TaskNote{
			ID: fmt.Sprintf("tnote-%d", i), TaskID: "task-notes", AuthorID: "leader-1",
			Text: text, CreatedAt: now,
		}); err != nil {
			t.Fatalf("insert note %d: %v", i, err)
		}
	}
	got, err := store.ListTaskNotes(ctx, "task-notes")
	if err != nil {
		t.Fatalf("list notes: %v", err)
	}
	if len(got) != 3 || got[0].Text != "older" || got[1].Text != "same-time-a" || got[2].Text != "same-time-b" {
		t.Fatalf("notes order = %+v", got)
	}
	if got[0].AuthorID != "leader-1" || got[0].TaskID != "task-notes" {
		t.Fatalf("note metadata = %+v", got[0])
	}

	// Another task's notes never leak into this task's list.
	if err := store.CreateTask(ctx, shared.Task{
		ID: "task-other", IssueID: "iss-notes", Title: "other task", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create other task: %v", err)
	}
	if err := store.InsertTaskNote(ctx, shared.TaskNote{
		ID: "tnote-other", TaskID: "task-other", AuthorID: "leader-1", Text: "other", CreatedAt: now,
	}); err != nil {
		t.Fatalf("insert other note: %v", err)
	}
	got, err = store.ListTaskNotes(ctx, "task-notes")
	if err != nil || len(got) != 3 {
		t.Fatalf("notes after other task insert = %+v err=%v, want 3", got, err)
	}
}

func TestListTaskNotesCapsToMostRecent(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskNotesTask(t, store, "task-cap")
	for i := 0; i < taskNotesReadLimit+5; i++ {
		if err := store.InsertTaskNote(ctx, shared.TaskNote{
			ID: fmt.Sprintf("tn-%03d", i), TaskID: "task-cap", AuthorID: "leader-1",
			Text:      fmt.Sprintf("note %03d", i),
			CreatedAt: fmt.Sprintf("2026-01-01T00:00:%03dZ", i),
		}); err != nil {
			t.Fatalf("insert note %d: %v", i, err)
		}
	}
	got, err := store.ListTaskNotes(ctx, "task-cap")
	if err != nil {
		t.Fatalf("list capped notes: %v", err)
	}
	if len(got) != taskNotesReadLimit {
		t.Fatalf("capped notes len = %d, want %d", len(got), taskNotesReadLimit)
	}
	if got[0].Text != "note 005" || got[len(got)-1].Text != "note 104" {
		t.Fatalf("capped window = first %q last %q, want note 005..note 104", got[0].Text, got[len(got)-1].Text)
	}
}
