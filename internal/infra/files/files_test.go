package files

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestKnowledgeTreeListsMarkdownAndBoardFilesOnly(t *testing.T) {
	dir := t.TempDir()
	writer := NewKnowledgeWriter(dir)
	root := filepath.Join(dir, "projects", "proj_tree", "knowledge")
	write := func(rel, content string) string {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
		return abs
	}

	authAbs := write("decisions/auth.md", "# auth\n")
	write("docs/guide.MD", "# guide")
	write("docs/notes.markdown", "markdown")
	write("docs/plan.board.jsonl", `{"id":"n1","rev":1,"type":"markdown","text":"plan"}`+"\n")
	write("docs/UPPER.BOARD.JSONL", `{"id":"n2","rev":1,"type":"markdown","text":"upper"}`+"\n")
	write("docs/readme.txt", "not listed")
	write("docs/data.jsonl", "not listed")
	write("docs/.doc-123.tmp", "temp")
	write("docs/.doc-123.md.tmp", "temp markdown suffix")
	if err := os.Symlink(authAbs, filepath.Join(root, "docs", "link.md")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "docs", "plan.board.jsonl"), filepath.Join(root, "docs", "link.board.jsonl")); err != nil {
		t.Fatalf("symlink board: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "decisions"), filepath.Join(root, "docs", "linked-dir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}

	tree, err := writer.KnowledgeTree(context.Background(), "proj_tree")
	if err != nil {
		t.Fatalf("KnowledgeTree: %v", err)
	}
	got := make([]string, 0, len(tree))
	authFound := false
	for _, file := range tree {
		got = append(got, file.Path)
		if file.Path == "decisions/auth.md" {
			authFound = true
			if file.Bytes != int64(len("# auth\n")) {
				t.Fatalf("auth bytes = %d, want %d", file.Bytes, len("# auth\n"))
			}
			if file.ModifiedAt == "" {
				t.Fatalf("auth modifiedAt empty")
			}
			if _, perr := time.Parse(time.RFC3339, file.ModifiedAt); perr != nil {
				t.Fatalf("auth modifiedAt %q is not RFC3339: %v", file.ModifiedAt, perr)
			}
		}
	}
	want := []string{
		"decisions/auth.md",
		"docs/UPPER.BOARD.JSONL",
		"docs/guide.MD",
		"docs/notes.markdown",
		"docs/plan.board.jsonl",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("KnowledgeTree paths = %v, want %v", got, want)
	}
	if !authFound {
		t.Fatalf("auth.md missing from tree: %v", tree)
	}

	empty, err := writer.KnowledgeTree(context.Background(), "missing_project")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("missing project tree = %v err=%v, want empty non-nil", empty, err)
	}
}
