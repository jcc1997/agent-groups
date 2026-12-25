package boards

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"agent-groups/internal/domain/whiteboard"
)

// TestProjectBoardPathComponentFileNoAbsLeak pins ENOTDIR (a regular file in
// the middle of the board path) and other path-shape errors as sanitized
// ErrBoardPathInvalid errors without the absolute data-dir path.
func TestProjectBoardPathComponentFileNoAbsLeak(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	root := filepath.Join(dataDir, "projects", "proj", "knowledge")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o700); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	guide := filepath.Join(root, "docs", "guide.md")
	if err := os.WriteFile(guide, []byte("guide body\n"), 0o600); err != nil {
		t.Fatalf("write guide: %v", err)
	}

	for _, rel := range []string{"docs/guide.md/x.board.jsonl", "docs/guide.md/nested/y.board.jsonl"} {
		_, err := store.ReadProjectBoard(ctx, "proj", rel)
		if !errors.Is(err, ErrBoardPathNotDir) || !errors.Is(err, ErrBoardPathInvalid) {
			t.Fatalf("read %s err = %v, want ErrBoardPathNotDir + ErrBoardPathInvalid", rel, err)
		}
		if strings.Contains(err.Error(), dataDir) {
			t.Fatalf("read %s leaked data dir: %v", rel, err)
		}
		if !strings.Contains(err.Error(), rel) || !strings.Contains(err.Error(), "not a directory") {
			t.Fatalf("read %s error = %v, want relative path + reason", rel, err)
		}

		_, err = store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
		})
		if !errors.Is(err, ErrBoardPathNotDir) || !errors.Is(err, ErrBoardPathInvalid) {
			t.Fatalf("apply %s err = %v, want ErrBoardPathNotDir + ErrBoardPathInvalid", rel, err)
		}
		if strings.Contains(err.Error(), dataDir) {
			t.Fatalf("apply %s leaked data dir: %v", rel, err)
		}
		if !strings.Contains(err.Error(), rel) || !strings.Contains(err.Error(), "not a directory") {
			t.Fatalf("apply %s error = %v, want relative path + reason", rel, err)
		}
	}
	if raw, err := os.ReadFile(guide); err != nil || string(raw) != "guide body\n" {
		t.Fatalf("blocked guide changed: raw=%q err=%v", raw, err)
	}

	// A non-regular target (FIFO) is BAD_ARG-class at the app layer and never
	// read/hung; the storage error is ErrBoardPathNotRegular, no data dir.
	fifoRel := "docs/fifo.board.jsonl"
	fifoAbs := filepath.Join(root, "docs", "fifo.board.jsonl")
	if err := syscall.Mkfifo(fifoAbs, 0o600); err == nil {
		_, err := store.ReadProjectBoard(ctx, "proj", fifoRel)
		if !errors.Is(err, ErrBoardPathNotRegular) || !errors.Is(err, ErrBoardPathInvalid) {
			t.Fatalf("fifo read err = %v, want ErrBoardPathNotRegular + ErrBoardPathInvalid", err)
		}
		if strings.Contains(err.Error(), dataDir) || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("fifo read error leaked/incorrect: %v", err)
		}
		_, err = store.ApplyProjectBoardOps(ctx, "proj", fifoRel, []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
		})
		if !errors.Is(err, ErrBoardPathNotRegular) || strings.Contains(err.Error(), dataDir) {
			t.Fatalf("fifo apply err = %v, want sanitized ErrBoardPathNotRegular", err)
		}
	}

	// Symlink loop maps to ErrBoardPathInvalid without leaking the data dir.
	loopRel := "docs/loop.board.jsonl"
	loopAbs := filepath.Join(root, "docs", "loop.board.jsonl")
	if err := os.Symlink("loop.board.jsonl", loopAbs); err != nil {
		t.Fatalf("symlink loop: %v", err)
	}
	_, err := store.ReadProjectBoard(ctx, "proj", loopRel)
	if !errors.Is(err, ErrBoardPathInvalid) {
		t.Fatalf("loop read err = %v, want ErrBoardPathInvalid", err)
	}
	if strings.Contains(err.Error(), dataDir) {
		t.Fatalf("loop read leaked data dir: %v", err)
	}
}
