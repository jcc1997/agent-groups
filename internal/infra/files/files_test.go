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
	for _, file := range tree {
		if file.Path == "docs/UPPER.BOARD.JSONL" {
			t.Fatalf("uppercase board file must not be listed (product decision: lowercase .board.jsonl only): %v", tree)
		}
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

// TestProjectRootIdentityRejectsSiblingSymlink pins project-root identity
// checks: p1 -> p2 inside the same data dir is rejected by tree, writer and
// DocsStore ListAll/Read, while p2, missing and empty projects keep their
// existing behavior.
func TestProjectRootIdentityRejectsSiblingSymlink(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	projectsDir := filepath.Join(dataDir, "projects")
	p2Root := filepath.Join(projectsDir, "p2", "knowledge")
	if err := os.MkdirAll(p2Root, 0o700); err != nil {
		t.Fatalf("mkdir p2 knowledge: %v", err)
	}
	if err := os.WriteFile(filepath.Join(p2Root, "secret.md"), []byte("SIBLING SECRET"), 0o600); err != nil {
		t.Fatalf("write p2 secret: %v", err)
	}
	if err := os.Symlink(filepath.Join(projectsDir, "p2"), filepath.Join(projectsDir, "p1")); err != nil {
		t.Fatalf("symlink p1 -> p2: %v", err)
	}

	writer := NewKnowledgeWriter(dataDir)
	docs := NewDocsStore(dataDir)
	p1Root := DocRoot{Kind: "project", ProjectID: "p1"}
	p2RootDoc := DocRoot{Kind: "project", ProjectID: "p2"}

	tree, err := writer.KnowledgeTree(ctx, "p1")
	if !errors.Is(err, ErrPathEscape) || len(tree) != 0 {
		t.Fatalf("p1->p2 tree = %v err=%v, want ErrPathEscape", tree, err)
	}
	if _, err := writer.ReadKnowledge(ctx, "p1", "secret.md"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("p1->p2 ReadKnowledge err = %v, want ErrPathEscape", err)
	}
	if _, err := writer.WriteKnowledge(ctx, "p1", "new.md", "x"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("p1->p2 WriteKnowledge err = %v, want ErrPathEscape", err)
	}
	if _, err := os.Stat(filepath.Join(p2Root, "new.md")); !os.IsNotExist(err) {
		t.Fatalf("p1->p2 WriteKnowledge wrote into p2: %v", err)
	}
	for _, call := range []struct {
		name string
		fn   func() error
	}{
		{"ListAll", func() error {
			listed, err := docs.ListAll(ctx, p1Root, "")
			if err == nil && len(listed) != 0 {
				return errors.New("listed p2 files: " + listed[0].Path)
			}
			return err
		}},
		{"Read", func() error {
			_, err := docs.Read(ctx, p1Root, "secret.md")
			return err
		}},
	} {
		if err := call.fn(); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("p1->p2 DocsStore %s err = %v, want ErrPathEscape", call.name, err)
		}
	}

	tree, err = writer.KnowledgeTree(ctx, "p2")
	if err != nil || len(tree) != 1 || tree[0].Path != "secret.md" {
		t.Fatalf("p2 normal tree = %v err=%v, want secret.md", tree, err)
	}
	listed, err := docs.ListAll(ctx, p2RootDoc, "")
	if err != nil || len(listed) != 1 || listed[0].Path != "secret.md" {
		t.Fatalf("p2 normal ListAll = %v err=%v, want secret.md", listed, err)
	}

	tree, err = writer.KnowledgeTree(ctx, "missing")
	if err != nil || len(tree) != 0 {
		t.Fatalf("missing project tree = %v err=%v, want empty", tree, err)
	}
	listed, err = docs.ListAll(ctx, DocRoot{Kind: "project", ProjectID: "missing"}, "")
	if err != nil || len(listed) != 0 {
		t.Fatalf("missing project ListAll = %v err=%v, want empty", listed, err)
	}
	if err := os.MkdirAll(filepath.Join(projectsDir, "empty", "knowledge"), 0o700); err != nil {
		t.Fatalf("mkdir empty knowledge: %v", err)
	}
	tree, err = writer.KnowledgeTree(ctx, "empty")
	if err != nil || len(tree) != 0 {
		t.Fatalf("empty project tree = %v err=%v, want empty", tree, err)
	}
	listed, err = docs.ListAll(ctx, DocRoot{Kind: "project", ProjectID: "empty"}, "")
	if err != nil || len(listed) != 0 {
		t.Fatalf("empty project ListAll = %v err=%v, want empty", listed, err)
	}
}

// TestProjectRootRejectsNonDirectoryComponents pins that projects/, the
// project directory and knowledge/ must all be real directories (not regular
// files) so ListAll cannot return "." and Search/Tree cannot read a non-dir.
func TestProjectRootRejectsNonDirectoryComponents(t *testing.T) {
	ctx := context.Background()

	dataDir := t.TempDir()
	knowledgeFile := filepath.Join(dataDir, "projects", "p", "knowledge")
	if err := os.MkdirAll(filepath.Dir(knowledgeFile), 0o700); err != nil {
		t.Fatalf("mkdir project dir: %v", err)
	}
	if err := os.WriteFile(knowledgeFile, []byte("NOT A DIR"), 0o600); err != nil {
		t.Fatalf("write knowledge file: %v", err)
	}
	writer := NewKnowledgeWriter(dataDir)
	docs := NewDocsStore(dataDir)
	root := DocRoot{Kind: "project", ProjectID: "p"}
	if tree, err := writer.KnowledgeTree(ctx, "p"); !errors.Is(err, ErrPathEscape) || len(tree) != 0 {
		t.Fatalf("knowledge file tree = %v err=%v, want ErrPathEscape", tree, err)
	}
	if listed, err := docs.ListAll(ctx, root, ""); !errors.Is(err, ErrPathEscape) || len(listed) != 0 {
		t.Fatalf("knowledge file ListAll = %v err=%v, want ErrPathEscape", listed, err)
	}
	if hits, err := docs.Search(ctx, root, "NOT", 10); !errors.Is(err, ErrPathEscape) || len(hits) != 0 {
		t.Fatalf("knowledge file Search = %v err=%v, want ErrPathEscape", hits, err)
	}

	dataDir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir2, "projects"), []byte("PROJECTS FILE"), 0o600); err != nil {
		t.Fatalf("write projects file: %v", err)
	}
	writer2 := NewKnowledgeWriter(dataDir2)
	docs2 := NewDocsStore(dataDir2)
	if tree, err := writer2.KnowledgeTree(ctx, "p"); !errors.Is(err, ErrPathEscape) || len(tree) != 0 {
		t.Fatalf("projects file tree = %v err=%v, want ErrPathEscape", tree, err)
	}
	if listed, err := docs2.ListAll(ctx, root, ""); !errors.Is(err, ErrPathEscape) || len(listed) != 0 {
		t.Fatalf("projects file ListAll = %v err=%v, want ErrPathEscape", listed, err)
	}

	dataDir3 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir3, "projects"), 0o700); err != nil {
		t.Fatalf("mkdir projects3: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir3, "projects", "p"), []byte("PROJECT FILE"), 0o600); err != nil {
		t.Fatalf("write project file: %v", err)
	}
	writer3 := NewKnowledgeWriter(dataDir3)
	docs3 := NewDocsStore(dataDir3)
	if tree, err := writer3.KnowledgeTree(ctx, "p"); !errors.Is(err, ErrPathEscape) || len(tree) != 0 {
		t.Fatalf("project file tree = %v err=%v, want ErrPathEscape", tree, err)
	}
	if listed, err := docs3.ListAll(ctx, root, ""); !errors.Is(err, ErrPathEscape) || len(listed) != 0 {
		t.Fatalf("project file ListAll = %v err=%v, want ErrPathEscape", listed, err)
	}
}

// TestProjectIDStrictValidationRejectsNormalizedSibling pins raw project ID
// validation across KnowledgeWriter and DocsStore: inputs that safeSegment
// would rewrite (including "../p2") are rejected without touching p2, while a
// normal project ID keeps working.
func TestProjectIDStrictValidationRejectsNormalizedSibling(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	p2Root := filepath.Join(dataDir, "projects", "p2", "knowledge")
	if err := os.MkdirAll(p2Root, 0o700); err != nil {
		t.Fatalf("mkdir p2 knowledge: %v", err)
	}
	secretAbs := filepath.Join(p2Root, "secret.md")
	if err := os.WriteFile(secretAbs, []byte("SIBLING SECRET"), 0o600); err != nil {
		t.Fatalf("write p2 secret: %v", err)
	}
	writer := NewKnowledgeWriter(dataDir)
	docs := NewDocsStore(dataDir)

	invalid := []string{
		"../p2", "..", ".", "a/b", `a\b`, " p2", "p2 ", "p2\t", "p2\n",
		"p2\x00", "p2\x01", "p.2", "p@2", "-p2", "p2-", "", "   ", "/p2",
	}
	for _, projectID := range invalid {
		root := DocRoot{Kind: "project", ProjectID: projectID}
		check := func(label string, err error) {
			t.Helper()
			if !errors.Is(err, ErrPathInvalid) {
				t.Fatalf("projectID %q %s err = %v, want ErrPathInvalid", projectID, label, err)
			}
		}
		_, err := writer.KnowledgeTree(ctx, projectID)
		check("KnowledgeTree", err)
		_, err = writer.ReadKnowledge(ctx, projectID, "secret.md")
		check("ReadKnowledge", err)
		_, err = writer.WriteKnowledge(ctx, projectID, "new.md", "x")
		check("WriteKnowledge", err)
		check("DeleteKnowledge", writer.DeleteKnowledge(ctx, projectID, "secret.md"))
		_, err = docs.RootDir(root)
		check("RootDir", err)
		_, err = docs.ListAll(ctx, root, "")
		check("ListAll", err)
		_, err = docs.Read(ctx, root, "secret.md")
		check("Read", err)
		_, err = docs.Write(ctx, root, "new.md", "x")
		check("Write", err)
		check("Delete", docs.Delete(ctx, root, "secret.md"))
		_, err = docs.Search(ctx, root, "SIBLING", 10)
		check("Search", err)
	}
	if raw, err := os.ReadFile(secretAbs); err != nil || string(raw) != "SIBLING SECRET" {
		t.Fatalf("p2 secret changed by invalid project IDs: raw=%q err=%v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(p2Root, "new.md")); !os.IsNotExist(err) {
		t.Fatalf("invalid project ID wrote new.md into p2: %v", err)
	}

	const normal = "proj_abc123"
	if _, err := writer.WriteKnowledge(ctx, normal, "notes/a.md", "NORMAL"); err != nil {
		t.Fatalf("normal project WriteKnowledge: %v", err)
	}
	tree, err := writer.KnowledgeTree(ctx, normal)
	if err != nil || len(tree) != 1 || tree[0].Path != "notes/a.md" {
		t.Fatalf("normal project tree = %v err=%v, want notes/a.md", tree, err)
	}
	rootNormal := DocRoot{Kind: "project", ProjectID: normal}
	rootDir, err := docs.RootDir(rootNormal)
	if err != nil || rootDir != filepath.Join(dataDir, "projects", normal, "knowledge") {
		t.Fatalf("normal RootDir = %q err=%v", rootDir, err)
	}
	listed, err := docs.ListAll(ctx, rootNormal, "")
	if err != nil || len(listed) != 1 || listed[0].Path != "notes/a.md" {
		t.Fatalf("normal ListAll = %v err=%v, want notes/a.md", listed, err)
	}
}
