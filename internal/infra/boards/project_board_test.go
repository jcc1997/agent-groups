package boards

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
)

func boardTestPath(dataDir, projectID, rel string) string {
	return filepath.Join(dataDir, "projects", projectID, "knowledge", filepath.FromSlash(rel))
}

func readDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func requireBoardCode(t *testing.T, err error, code string) *shared.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("want %s error, got nil", code)
	}
	se, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("error %T (%v) is not *shared.Error", err, err)
	}
	if se.Code != code {
		t.Fatalf("code = %s, want %s (%+v)", se.Code, code, se)
	}
	return se
}

func TestProjectBoardReadWriteRoundTrip(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	rel := "docs/prd.board.jsonl"

	missing, err := store.ReadProjectBoard(ctx, "proj-a", rel)
	if err != nil {
		t.Fatalf("read missing: %v", err)
	}
	if missing.Exists || missing.Path != rel || missing.Document == nil ||
		len(missing.Nodes()) != 0 || len(missing.BadLines()) != 0 {
		t.Fatalf("missing board = %+v", missing)
	}

	doc, err := store.ApplyProjectBoardOps(ctx, "proj-a", rel, []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "# Title"},
	})
	if err != nil {
		t.Fatalf("create board: %v", err)
	}
	nodes := doc.Nodes()
	if len(nodes) != 1 || nodes[0].Rev != 1 || nodes[0].Type != whiteboard.TypeMarkdown || nodes[0].Text != "# Title" || !whiteboard.ValidNodeID(nodes[0].ID) {
		t.Fatalf("created nodes = %+v", nodes)
	}
	abs := boardTestPath(dataDir, "proj-a", rel)
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read created file %s: %v", abs, err)
	}
	if string(raw) != string(whiteboard.SerializeBoard(doc)) {
		t.Fatalf("file content = %q, want %q", raw, whiteboard.SerializeBoard(doc))
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("created file has no trailing newline: %q", raw)
	}

	file, err := store.ReadProjectBoard(ctx, "proj-a", rel)
	if err != nil {
		t.Fatalf("read created board: %v", err)
	}
	if !file.Exists || file.Path != rel || string(file.Raw) != string(raw) || len(file.Nodes()) != 1 {
		t.Fatalf("read board = %+v", file)
	}
	if file.Nodes()[0] != nodes[0] {
		t.Fatalf("read nodes = %+v, want %+v", file.Nodes(), nodes)
	}

	// Bad lines and unknown types survive later ops untouched, in their slots.
	badLine := `  { "id": "n2b4", "rev": 1, "type": "future", "text": "x" }  `
	garbage := "not-json-at-all"
	withBad := string(raw) + garbage + "\n" + badLine + "\n" + `{"id":"n3c8","rev":1,"type":"link","url":"/l"}` + "\n"
	if err := os.WriteFile(abs, []byte(withBad), 0o600); err != nil {
		t.Fatalf("write bad-line fixture: %v", err)
	}
	file, err = store.ReadProjectBoard(ctx, "proj-a", rel)
	if err != nil {
		t.Fatalf("read board with bad lines: %v", err)
	}
	if len(file.Nodes()) != 2 || len(file.BadLines()) != 2 {
		t.Fatalf("nodes=%d bad=%d, want 2/2", len(file.Nodes()), len(file.BadLines()))
	}
	if file.BadLines()[0].Raw != garbage || file.BadLines()[0].Kind != whiteboard.BadLineInvalidJSON {
		t.Fatalf("bad0 = %+v", file.BadLines()[0])
	}
	if file.BadLines()[1].Raw != badLine || file.BadLines()[1].Kind != whiteboard.BadLineUnknownType || file.BadLines()[1].Type != "future" {
		t.Fatalf("bad1 = %+v", file.BadLines()[1])
	}
	if string(file.Raw) != withBad {
		t.Fatalf("raw not preserved")
	}

	updated, err := store.ApplyProjectBoardOps(ctx, "proj-a", rel, []whiteboard.Op{
		{Op: "update", ID: nodes[0].ID, Rev: 1, Text: "# Changed"},
	})
	if err != nil {
		t.Fatalf("update board with bad lines: %v", err)
	}
	if got := updated.Nodes()[0]; got.Rev != 2 || got.Text != "# Changed" {
		t.Fatalf("updated node = %+v", got)
	}
	disk, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read updated file: %v", err)
	}
	if string(disk) != string(whiteboard.SerializeBoard(updated)) {
		t.Fatalf("disk content mismatch:\n%s\n---\n%s", disk, whiteboard.SerializeBoard(updated))
	}
	after, err := store.ReadProjectBoard(ctx, "proj-a", rel)
	if err != nil {
		t.Fatalf("reread updated board: %v", err)
	}
	if len(after.BadLines()) != 2 || after.BadLines()[0].Raw != garbage || after.BadLines()[1].Raw != badLine {
		t.Fatalf("bad lines lost/changed after apply: %+v", after.BadLines())
	}
	var entryKinds []string
	for _, e := range after.Document.Entries {
		switch {
		case e.Node != nil:
			entryKinds = append(entryKinds, "node:"+e.Node.ID)
		case e.BadLine != nil:
			entryKinds = append(entryKinds, "bad:"+e.BadLine.Raw)
		}
	}
	wantKinds := []string{"node:" + nodes[0].ID, "bad:" + garbage, "bad:" + badLine, "node:n3c8"}
	if fmt.Sprint(entryKinds) != fmt.Sprint(wantKinds) {
		t.Fatalf("entry order after apply = %v, want %v", entryKinds, wantKinds)
	}
}

func TestProjectBoardPathValidation(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)

	cases := []struct {
		name      string
		projectID string
		rel       string
	}{
		{"empty project", "", "prd.board.jsonl"},
		{"blank project", "  ", "prd.board.jsonl"},
		{"project slash", "a/b", "prd.board.jsonl"},
		{"project backslash", `a\b`, "prd.board.jsonl"},
		{"project dotdot", "..", "prd.board.jsonl"},
		{"project dot", ".", "prd.board.jsonl"},
		{"empty path", "proj", ""},
		{"absolute path", "proj", "/tmp/escape.board.jsonl"},
		{"parent traversal", "proj", "../escape.board.jsonl"},
		{"nested traversal", "proj", "docs/../../escape.board.jsonl"},
		{"middle traversal", "proj", "docs/../escape.board.jsonl"},
		{"nul path", "proj", "bad\x00.board.jsonl"},
		{"markdown suffix", "proj", "docs/prd.md"},
		{"bak suffix", "proj", "prd.board.jsonl.bak"},
		{"missing dot suffix", "proj", "board.jsonl"},
		{"trailing slash", "proj", "docs/"},
		{"backslash path", "proj", `docs\prd.board.jsonl`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.ReadProjectBoard(ctx, tc.projectID, tc.rel); !errors.Is(err, ErrBoardPathInvalid) {
				t.Fatalf("read err = %v, want ErrBoardPathInvalid", err)
			}
			_, err := store.ApplyProjectBoardOps(ctx, tc.projectID, tc.rel, []whiteboard.Op{
				{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
			})
			if !errors.Is(err, ErrBoardPathInvalid) {
				t.Fatalf("apply err = %v, want ErrBoardPathInvalid", err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dataDir, "projects")); !os.IsNotExist(err) {
		t.Fatalf("invalid paths created project dirs: %v", err)
	}

	// Existing directories at a .board.jsonl path are rejected and untouched.
	dirRoot := t.TempDir()
	dirStore := New(dirRoot)
	dirAbs := boardTestPath(dirRoot, "proj", "dir.board.jsonl")
	if err := os.MkdirAll(dirAbs, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := dirStore.ReadProjectBoard(ctx, "proj", "dir.board.jsonl"); !errors.Is(err, ErrBoardIsDir) {
		t.Fatalf("read dir err = %v, want ErrBoardIsDir", err)
	}
	if _, err := dirStore.ApplyProjectBoardOps(ctx, "proj", "dir.board.jsonl", []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
	}); !errors.Is(err, ErrBoardIsDir) {
		t.Fatalf("apply dir err = %v, want ErrBoardIsDir", err)
	}
	if info, err := os.Stat(dirAbs); err != nil || !info.IsDir() {
		t.Fatalf("directory target was modified: info=%v err=%v", info, err)
	}
}

func TestProjectBoardSymlinkEscapeRejected(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	root := filepath.Join(dataDir, "projects", "proj-sym", "knowledge")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.board.jsonl")
	secret := `{"id":"n1a0","rev":1,"type":"markdown","text":"outside-secret"}` + "\n"
	if err := os.WriteFile(outsideFile, []byte(secret), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	// File symlink escaping the project knowledge root.
	if err := os.Symlink(outsideFile, filepath.Join(root, "file-link.board.jsonl")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if _, err := store.ReadProjectBoard(ctx, "proj-sym", "file-link.board.jsonl"); !errors.Is(err, ErrBoardPathEscape) {
		t.Fatalf("read file symlink err = %v, want ErrBoardPathEscape", err)
	}
	if _, err := store.ApplyProjectBoardOps(ctx, "proj-sym", "file-link.board.jsonl", []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
	}); !errors.Is(err, ErrBoardPathEscape) {
		t.Fatalf("apply file symlink err = %v, want ErrBoardPathEscape", err)
	}
	if raw, err := os.ReadFile(outsideFile); err != nil || string(raw) != secret {
		t.Fatalf("outside file changed: raw=%q err=%v", raw, err)
	}

	// Directory symlink escaping the root.
	linkDir := filepath.Join(outsideDir, "target")
	if err := os.MkdirAll(linkDir, 0o700); err != nil {
		t.Fatalf("mkdir outside dir: %v", err)
	}
	if err := os.Symlink(linkDir, filepath.Join(root, "external")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	if _, err := store.ReadProjectBoard(ctx, "proj-sym", "external/x.board.jsonl"); !errors.Is(err, ErrBoardPathEscape) {
		t.Fatalf("read dir symlink err = %v, want ErrBoardPathEscape", err)
	}
	if _, err := store.ApplyProjectBoardOps(ctx, "proj-sym", "external/x.board.jsonl", []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
	}); !errors.Is(err, ErrBoardPathEscape) {
		t.Fatalf("apply dir symlink err = %v, want ErrBoardPathEscape", err)
	}
	if _, err := os.Stat(filepath.Join(linkDir, "x.board.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("apply through dir symlink created outside file: %v", err)
	}

	// Project directory itself is a symlink escaping the data dir.
	if err := os.MkdirAll(filepath.Join(dataDir, "projects"), 0o700); err != nil {
		t.Fatalf("mkdir projects: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(dataDir, "projects", "proj-rootlink")); err != nil {
		t.Fatalf("symlink project dir: %v", err)
	}
	if _, err := store.ReadProjectBoard(ctx, "proj-rootlink", "x.board.jsonl"); !errors.Is(err, ErrBoardPathEscape) {
		t.Fatalf("read root symlink err = %v, want ErrBoardPathEscape", err)
	}
	if _, err := store.ApplyProjectBoardOps(ctx, "proj-rootlink", "x.board.jsonl", []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
	}); !errors.Is(err, ErrBoardPathEscape) {
		t.Fatalf("apply root symlink err = %v, want ErrBoardPathEscape", err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "x.board.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("apply through project symlink created outside file: %v", err)
	}
}

func TestProjectBoardApplyErrorsDoNotWriteOrCreate(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	rel := "docs/prd.board.jsonl"

	created, err := store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "keep"},
	})
	if err != nil {
		t.Fatalf("seed board: %v", err)
	}
	id := created.Nodes()[0].ID
	abs := boardTestPath(dataDir, "proj", rel)
	before, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}
	beforeNames := readDirNames(t, filepath.Dir(abs))

	failedBatches := []struct {
		name string
		ops  []whiteboard.Op
		code string
	}{
		{"conflict", []whiteboard.Op{
			{Op: "update", ID: id, Rev: 1, Text: "changed"},
			{Op: "update", ID: id, Rev: 99, Text: "stale"},
		}, shared.CodeConflict},
		{"not found", []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "new"},
			{Op: "move", ID: "n0000"},
		}, shared.CodeNotFound},
		{"bad arg", []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeLink},
		}, shared.CodeBadArg},
		{"unknown op", []whiteboard.Op{{Op: "no-such-op"}}, shared.CodeBadArg},
	}
	for _, tc := range failedBatches {
		t.Run(tc.name, func(t *testing.T) {
			out, err := store.ApplyProjectBoardOps(ctx, "proj", rel, tc.ops)
			requireBoardCode(t, err, tc.code)
			if out != nil {
				t.Fatalf("failed apply returned doc: %+v", out)
			}
			after, err := os.ReadFile(abs)
			if err != nil {
				t.Fatalf("rereread: %v", err)
			}
			if string(after) != string(before) {
				t.Fatalf("failed apply changed file:\n%s\n---\n%s", after, before)
			}
			if names := readDirNames(t, filepath.Dir(abs)); fmt.Sprint(names) != fmt.Sprint(beforeNames) {
				t.Fatalf("failed apply left temp files: %v, want %v", names, beforeNames)
			}
		})
	}

	// Failed ops on a missing file must not create the file or its parent dirs.
	missData := t.TempDir()
	missStore := New(missData)
	failed := []struct {
		name string
		ops  []whiteboard.Op
		code string
	}{
		{"missing node", []whiteboard.Op{{Op: "update", ID: "n0000", Rev: 1, Text: "x"}}, shared.CodeNotFound},
		{"bad content", []whiteboard.Op{{Op: "insert", Type: whiteboard.TypeLink, URL: ""}}, shared.CodeBadArg},
		{"batch rollback", []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
			{Op: "update", ID: "n0000", Rev: 1, Text: "y"},
		}, shared.CodeNotFound},
	}
	for _, tc := range failed {
		if out, err := missStore.ApplyProjectBoardOps(ctx, "proj-miss", "docs/new.board.jsonl", tc.ops); err == nil {
			t.Fatalf("%s: expected error, got doc %+v", tc.name, out)
		}
		if _, err := os.Stat(filepath.Join(missData, "projects", "proj-miss")); !os.IsNotExist(err) {
			t.Fatalf("%s: failed apply created project dirs: %v", tc.name, err)
		}
	}

	// A write failure (parent path blocked by a regular file) leaves no half file.
	blockedData := t.TempDir()
	blockedStore := New(blockedData)
	blockedRoot := filepath.Join(blockedData, "projects", "proj", "knowledge")
	if err := os.MkdirAll(blockedRoot, 0o700); err != nil {
		t.Fatalf("mkdir blocked root: %v", err)
	}
	blocker := filepath.Join(blockedRoot, "docs")
	if err := os.WriteFile(blocker, []byte("blocker"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	if _, err := blockedStore.ApplyProjectBoardOps(ctx, "proj", "docs/prd.board.jsonl", []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "x"},
	}); err == nil {
		t.Fatalf("apply with blocked parent dir succeeded")
	}
	if _, err := os.Stat(filepath.Join(blockedRoot, "docs", "prd.board.jsonl")); err == nil {
		t.Fatalf("failed write created target")
	}
	if raw, err := os.ReadFile(blocker); err != nil || string(raw) != "blocker" {
		t.Fatalf("blocker changed: raw=%q err=%v", raw, err)
	}
	if names := readDirNames(t, blockedRoot); len(names) != 1 || names[0] != "docs" {
		t.Fatalf("failed write left files behind: %v", names)
	}
}

func TestProjectBoardConcurrentUpdateSameRevOneWins(t *testing.T) {
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		dataDir := t.TempDir()
		store := New(dataDir)
		rel := fmt.Sprintf("board-%d.board.jsonl", round)
		created, err := store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "start"},
		})
		if err != nil {
			t.Fatalf("round %d seed: %v", round, err)
		}
		id := created.Nodes()[0].ID
		texts := []string{"edited-A", "edited-B"}
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				_, errs[i] = store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
					{Op: "update", ID: id, Rev: 1, Text: texts[i]},
				})
			}(i)
		}
		close(start)
		wg.Wait()

		var successes, conflicts int
		var winnerText string
		var conflictErr error
		for i, err := range errs {
			if err == nil {
				successes++
				winnerText = texts[i]
				continue
			}
			se, ok := shared.AsError(err)
			if !ok || se.Code != shared.CodeConflict {
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
			conflicts++
			conflictErr = err
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("round %d: successes=%d conflicts=%d errs=%v", round, successes, conflicts, errs)
		}
		actual, ok := whiteboard.ConflictActual(conflictErr)
		if !ok {
			t.Fatalf("round %d: conflict missing actual: %v", round, conflictErr)
		}
		if actual.ID != id || actual.Rev != 2 || actual.Type != whiteboard.TypeMarkdown || actual.Text != winnerText {
			t.Fatalf("round %d: conflict actual = %+v, winner text %q", round, actual, winnerText)
		}
		final, err := store.ReadProjectBoard(ctx, "proj", rel)
		if err != nil {
			t.Fatalf("round %d: read final: %v", round, err)
		}
		nodes := final.Nodes()
		if len(nodes) != 1 || nodes[0].ID != id || nodes[0].Rev != 2 || nodes[0].Text != winnerText {
			t.Fatalf("round %d: final nodes = %+v, winner %q", round, nodes, winnerText)
		}
		if string(final.Raw) != string(whiteboard.SerializeBoard(final.Document)) {
			t.Fatalf("round %d: final file corrupt: %q", round, final.Raw)
		}
	}
}

func TestProjectBoardConcurrentDifferentNodesBothSucceed(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	rel := "pair.board.jsonl"
	created, err := store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "one"},
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "two"},
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	targets := []struct {
		id   string
		text string
	}{
		{created.Nodes()[0].ID, "one-edited"},
		{created.Nodes()[1].ID, "two-edited"},
	}
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
				{Op: "update", ID: targets[i].id, Rev: 1, Text: targets[i].text},
			})
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("update %d failed: %v", i, err)
		}
	}
	final, err := store.ReadProjectBoard(ctx, "proj", rel)
	if err != nil {
		t.Fatalf("read final: %v", err)
	}
	nodes := final.Nodes()
	if len(nodes) != 2 {
		t.Fatalf("nodes = %+v", nodes)
	}
	for i, want := range targets {
		if nodes[i].ID != want.id || nodes[i].Rev != 2 || nodes[i].Text != want.text {
			t.Fatalf("node %d = %+v, want id=%s text=%s rev 2", i, nodes[i], want.id, want.text)
		}
	}
}

func TestProjectBoardConcurrentInsertsNoLostUpdates(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	rel := "inserts.board.jsonl"
	created, err := store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "anchor"},
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	anchor := created.Nodes()[0].ID

	const n = 16
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
				{Op: "insert", After: anchor, Type: whiteboard.TypeMarkdown, Text: fmt.Sprintf("item-%02d", i)},
			})
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("insert %d failed: %v", i, err)
		}
	}
	final, err := store.ReadProjectBoard(ctx, "proj", rel)
	if err != nil {
		t.Fatalf("read final: %v", err)
	}
	nodes := final.Nodes()
	if len(nodes) != n+1 {
		t.Fatalf("nodes = %d, want %d", len(nodes), n+1)
	}
	ids := map[string]bool{}
	texts := map[string]bool{}
	for _, node := range nodes {
		if !whiteboard.ValidNodeID(node.ID) {
			t.Fatalf("invalid generated id %q", node.ID)
		}
		if ids[node.ID] {
			t.Fatalf("duplicate id %q", node.ID)
		}
		ids[node.ID] = true
		texts[node.Text] = true
		if node.Rev != 1 {
			t.Fatalf("node rev = %d for %+v", node.Rev, node)
		}
	}
	for i := 0; i < n; i++ {
		if !texts[fmt.Sprintf("item-%02d", i)] {
			t.Fatalf("lost insert item-%02d; texts=%v", i, texts)
		}
	}
	if _, ok := final.Document.NodeByID(anchor); !ok {
		t.Fatalf("anchor lost")
	}

	// Concurrent inserts that create a missing file from scratch must also all land.
	freshDir := t.TempDir()
	freshStore := New(freshDir)
	const m = 8
	freshErrs := make([]error, m)
	start2 := make(chan struct{})
	var wg2 sync.WaitGroup
	for i := 0; i < m; i++ {
		wg2.Add(1)
		go func(i int) {
			defer wg2.Done()
			<-start2
			_, freshErrs[i] = freshStore.ApplyProjectBoardOps(ctx, "proj-new", "fresh.board.jsonl", []whiteboard.Op{
				{Op: "insert", Type: whiteboard.TypeMarkdown, Text: fmt.Sprintf("fresh-%02d", i)},
			})
		}(i)
	}
	close(start2)
	wg2.Wait()
	for i, err := range freshErrs {
		if err != nil {
			t.Fatalf("fresh insert %d failed: %v", i, err)
		}
	}
	fresh, err := freshStore.ReadProjectBoard(ctx, "proj-new", "fresh.board.jsonl")
	if err != nil {
		t.Fatalf("read fresh: %v", err)
	}
	if got := len(fresh.Nodes()); got != m {
		t.Fatalf("fresh nodes = %d, want %d", got, m)
	}
	freshTexts := map[string]bool{}
	for _, node := range fresh.Nodes() {
		freshTexts[node.Text] = true
	}
	for i := 0; i < m; i++ {
		if !freshTexts[fmt.Sprintf("fresh-%02d", i)] {
			t.Fatalf("lost fresh insert fresh-%02d", i)
		}
	}
}

func TestProjectBoardTextExtraction(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	rel := "docs/search.board.jsonl"

	if text, err := store.ProjectBoardText(ctx, "proj", rel); err != nil || text != "" {
		t.Fatalf("missing board text = %q err=%v, want empty/nil", text, err)
	}
	if _, err := store.ProjectBoardText(ctx, "proj", "../escape.board.jsonl"); !errors.Is(err, ErrBoardPathInvalid) {
		t.Fatalf("invalid text path err = %v, want ErrBoardPathInvalid", err)
	}

	abs := boardTestPath(dataDir, "proj", rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	raw := `{"id":"n1a0","rev":1,"type":"markdown","text":"Alpha body"}
{"id":"n2b4","rev":1,"type":"mermaid","text":"flowchart Beta"}
{"id":"n3c8","rev":1,"type":"link","url":"/secret-link"}
{"id":"n4d5","rev":1,"type":"image","url":"/secret-image.png"}
bad-raw-secret
`
	if err := os.WriteFile(abs, []byte(raw), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	text, err := store.ProjectBoardText(ctx, "proj", rel)
	if err != nil {
		t.Fatalf("text: %v", err)
	}
	if text != "Alpha body\nflowchart Beta" {
		t.Fatalf("text = %q, want markdown/mermaid text only", text)
	}
	for _, unwanted := range []string{"/secret-link", "/secret-image.png", "bad-raw-secret", `"id"`, "link"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("text contains %q: %q", unwanted, text)
		}
	}
}

func TestProjectBoardAtomicWriteFailureLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.board.jsonl")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}
	if err := atomicWriteProjectBoard(target, []byte("should-not-land\n")); err == nil {
		t.Fatalf("atomic write over an existing directory succeeded")
	}
	if names := readDirNames(t, dir); len(names) != 1 || names[0] != "target.board.jsonl" {
		t.Fatalf("failed atomic write left temp files: %v", names)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("failed atomic write changed target: info=%v err=%v", info, err)
	}
}

func TestProjectBoardLockKeyCanonicalizesAliases(t *testing.T) {
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "projects", "proj", "knowledge")
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("mkdir real dir: %v", err)
	}
	if err := os.Symlink("real", filepath.Join(root, "alias")); err != nil {
		t.Fatalf("symlink alias dir: %v", err)
	}
	realFile := filepath.Join(realDir, "x.board.jsonl")

	if got, want := projectBoardLockKey(filepath.Join(root, "alias", "x.board.jsonl")), projectBoardLockKey(realFile); got != want {
		t.Fatalf("dir alias key = %q, want real key %q", got, want)
	}
	if got, want := projectBoardLockKey(filepath.Join(root, "alias", "not-yet.board.jsonl")), projectBoardLockKey(filepath.Join(realDir, "not-yet.board.jsonl")); got != want {
		t.Fatalf("missing-file alias key = %q, want real key %q", got, want)
	}
	if got, want := projectBoardLockKey(filepath.Join(realDir, ".", "x.board.jsonl")), projectBoardLockKey(realFile); got != want {
		t.Fatalf("relative spelling key = %q, want %q", got, want)
	}
	if got, want := projectBoardLockKey(filepath.Join(realDir, "X.BOARD.JSONL")), projectBoardLockKey(realFile); got != want {
		t.Fatalf("case-variant key = %q, want %q", got, want)
	}
	if got, want := projectBoardLockKey(filepath.Join(realDir, "y.board.jsonl")), projectBoardLockKey(realFile); got == want {
		t.Fatalf("different files share lock key %q", got)
	}
	if err := os.WriteFile(realFile, []byte("x\n"), 0o600); err != nil {
		t.Fatalf("write real file: %v", err)
	}
	if err := os.Symlink("x.board.jsonl", filepath.Join(realDir, "link.board.jsonl")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if got, want := projectBoardLockKey(filepath.Join(realDir, "link.board.jsonl")), projectBoardLockKey(realFile); got != want {
		t.Fatalf("file symlink key = %q, want %q", got, want)
	}
}

func TestProjectBoardConcurrentAliasPathsShareLock(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := New(dataDir)
	root := filepath.Join(dataDir, "projects", "proj", "knowledge")
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("mkdir real dir: %v", err)
	}
	if err := os.Symlink("real", filepath.Join(root, "alias")); err != nil {
		t.Fatalf("symlink alias dir: %v", err)
	}

	// Concurrent same-rev updates through an in-root symlink alias and its
	// real path must share one lock: exactly one succeeds, the other conflicts.
	for round := 0; round < 3; round++ {
		realRel := fmt.Sprintf("real/review-%d.board.jsonl", round)
		aliasRel := fmt.Sprintf("alias/review-%d.board.jsonl", round)
		created, err := store.ApplyProjectBoardOps(ctx, "proj", realRel, []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "start"},
		})
		if err != nil {
			t.Fatalf("round %d seed: %v", round, err)
		}
		id := created.Nodes()[0].ID
		viaAlias, err := store.ReadProjectBoard(ctx, "proj", aliasRel)
		if err != nil || !viaAlias.Exists || len(viaAlias.Nodes()) != 1 || viaAlias.Nodes()[0].ID != id {
			t.Fatalf("round %d alias read = %+v err=%v", round, viaAlias, err)
		}

		rels := []string{aliasRel, realRel}
		texts := []string{"alias-edit", "real-edit"}
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				_, errs[i] = store.ApplyProjectBoardOps(ctx, "proj", rels[i], []whiteboard.Op{
					{Op: "update", ID: id, Rev: 1, Text: texts[i]},
				})
			}(i)
		}
		close(start)
		wg.Wait()

		var successes, conflicts int
		var winnerText string
		for i, err := range errs {
			if err == nil {
				successes++
				winnerText = texts[i]
				continue
			}
			requireBoardCode(t, err, shared.CodeConflict)
			actual, ok := whiteboard.ConflictActual(err)
			if !ok || actual.ID != id || actual.Rev != 2 {
				t.Fatalf("round %d conflict actual = %+v ok=%v err=%v", round, actual, ok, err)
			}
			conflicts++
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("round %d alias/real update: successes=%d conflicts=%d errs=%v", round, successes, conflicts, errs)
		}
		for _, rel := range rels {
			final, err := store.ReadProjectBoard(ctx, "proj", rel)
			if err != nil {
				t.Fatalf("round %d read %s: %v", round, rel, err)
			}
			nodes := final.Nodes()
			if len(nodes) != 1 || nodes[0].ID != id || nodes[0].Rev != 2 || nodes[0].Text != winnerText {
				t.Fatalf("round %d final via %s = %+v, winner %q", round, rel, nodes, winnerText)
			}
		}
	}

	// Concurrent inserts creating a missing file through alias and real paths
	// must share the lock (including the nonexistent-parent canonicalization)
	// so no insert is lost.
	const n = 6
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			rel := "real/new.board.jsonl"
			if i%2 == 1 {
				rel = "alias/new.board.jsonl"
			}
			_, errs[i] = store.ApplyProjectBoardOps(ctx, "proj", rel, []whiteboard.Op{
				{Op: "insert", Type: whiteboard.TypeMarkdown, Text: fmt.Sprintf("new-%02d", i)},
			})
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("alias/real insert %d failed: %v", i, err)
		}
	}
	for _, rel := range []string{"real/new.board.jsonl", "alias/new.board.jsonl"} {
		final, err := store.ReadProjectBoard(ctx, "proj", rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		nodes := final.Nodes()
		if len(nodes) != n {
			t.Fatalf("via %s nodes = %d, want %d: %+v", rel, len(nodes), n, nodes)
		}
		texts := map[string]bool{}
		ids := map[string]bool{}
		for _, node := range nodes {
			texts[node.Text] = true
			if ids[node.ID] {
				t.Fatalf("duplicate node id %q", node.ID)
			}
			ids[node.ID] = true
		}
		for i := 0; i < n; i++ {
			if !texts[fmt.Sprintf("new-%02d", i)] {
				t.Fatalf("via %s lost insert new-%02d; texts=%v", rel, i, texts)
			}
		}
	}

	// On case-insensitive volumes, paths differing only by case also refer to
	// one physical file and must share the lock.
	probe := filepath.Join(realDir, "CaseProbe.board.jsonl")
	if err := os.WriteFile(probe, []byte("probe"), 0o600); err != nil {
		t.Fatalf("write case probe: %v", err)
	}
	_, caseErr := os.Stat(filepath.Join(realDir, "caseprobe.board.jsonl"))
	_ = os.Remove(probe)
	if caseErr == nil {
		upperRel := "real/CaseX.board.jsonl"
		lowerRel := "real/casex.board.jsonl"
		created, err := store.ApplyProjectBoardOps(ctx, "proj", upperRel, []whiteboard.Op{
			{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "case-start"},
		})
		if err != nil {
			t.Fatalf("case seed: %v", err)
		}
		id := created.Nodes()[0].ID
		texts := []string{"case-upper", "case-lower"}
		rels := []string{upperRel, lowerRel}
		cerrs := make([]error, 2)
		cstart := make(chan struct{})
		var cwg sync.WaitGroup
		for i := 0; i < 2; i++ {
			cwg.Add(1)
			go func(i int) {
				defer cwg.Done()
				<-cstart
				_, cerrs[i] = store.ApplyProjectBoardOps(ctx, "proj", rels[i], []whiteboard.Op{
					{Op: "update", ID: id, Rev: 1, Text: texts[i]},
				})
			}(i)
		}
		close(cstart)
		cwg.Wait()
		var successes, conflicts int
		var winner string
		for i, err := range cerrs {
			if err == nil {
				successes++
				winner = texts[i]
				continue
			}
			requireBoardCode(t, err, shared.CodeConflict)
			conflicts++
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("case variant update: successes=%d conflicts=%d errs=%v", successes, conflicts, cerrs)
		}
		final, err := store.ReadProjectBoard(ctx, "proj", upperRel)
		if err != nil || len(final.Nodes()) != 1 || final.Nodes()[0].Rev != 2 || final.Nodes()[0].Text != winner {
			t.Fatalf("case variant final = %+v err=%v winner=%q", final, err, winner)
		}
	}
}
