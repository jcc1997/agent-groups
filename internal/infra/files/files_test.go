package files

import (
	"context"
	"errors"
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

// TestKnowledgeTreeRejectsSymlinkedProjectAncestors pins that tree lookup
// reuses the DocsStore root containment check: symlinked project or projects
// ancestors cannot expose files outside the data directory, while a normal
// project directory is still listed.
func TestKnowledgeTreeRejectsSymlinkedProjectAncestors(t *testing.T) {
	ctx := context.Background()

	dataDir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "knowledge", "secret.md")
	if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
		t.Fatalf("mkdir outside knowledge: %v", err)
	}
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "projects"), 0o700); err != nil {
		t.Fatalf("mkdir projects: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dataDir, "projects", "linked")); err != nil {
		t.Fatalf("symlink project dir: %v", err)
	}
	normalRoot := filepath.Join(dataDir, "projects", "normal", "knowledge")
	if err := os.MkdirAll(normalRoot, 0o700); err != nil {
		t.Fatalf("mkdir normal project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(normalRoot, "guide.md"), []byte("ok"), 0o600); err != nil {
		t.Fatalf("write normal guide: %v", err)
	}

	writer := NewKnowledgeWriter(dataDir)
	tree, err := writer.KnowledgeTree(ctx, "linked")
	if !errors.Is(err, ErrPathEscape) {
		t.Fatalf("symlinked project dir tree err = %v, want ErrPathEscape", err)
	}
	if len(tree) != 0 {
		t.Fatalf("symlinked project dir listed files: %v", tree)
	}
	tree, err = writer.KnowledgeTree(ctx, "normal")
	if err != nil || len(tree) != 1 || tree[0].Path != "guide.md" {
		t.Fatalf("normal project tree = %v err=%v, want guide.md", tree, err)
	}

	dataDir2 := t.TempDir()
	outside2 := t.TempDir()
	secret2 := filepath.Join(outside2, "p", "knowledge", "secret.md")
	if err := os.MkdirAll(filepath.Dir(secret2), 0o700); err != nil {
		t.Fatalf("mkdir outside2 knowledge: %v", err)
	}
	if err := os.WriteFile(secret2, []byte("SECRET"), 0o600); err != nil {
		t.Fatalf("write outside2 secret: %v", err)
	}
	if err := os.Symlink(outside2, filepath.Join(dataDir2, "projects")); err != nil {
		t.Fatalf("symlink projects dir: %v", err)
	}
	tree, err = NewKnowledgeWriter(dataDir2).KnowledgeTree(ctx, "p")
	if !errors.Is(err, ErrPathEscape) {
		t.Fatalf("symlinked projects dir tree err = %v, want ErrPathEscape", err)
	}
	if len(tree) != 0 {
		t.Fatalf("symlinked projects dir listed files: %v", tree)
	}
}
