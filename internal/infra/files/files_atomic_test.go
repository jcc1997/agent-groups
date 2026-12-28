package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestValidateRelPathNormalizesAndRejects(t *testing.T) {
	normalized := map[string]string{
		"note.md":         "note.md",
		"./note.md":       "note.md",
		"dir//x.md":       "dir/x.md",
		"dir/./x.md":      "dir/x.md",
		"nested/./doc.md": "nested/doc.md",
		"./a//b/./c.md":   "a/b/c.md",
		"docs/guide.MD":   "docs/guide.MD",
	}
	for in, want := range normalized {
		got, err := ValidateRelPath(in)
		if err != nil {
			t.Fatalf("ValidateRelPath(%q) err=%v", in, err)
		}
		if got != want {
			t.Fatalf("ValidateRelPath(%q) = %q, want %q", in, got, want)
		}
	}
	invalid := []string{
		"", ".", "..", "../x.md", "dir/sub/../x.md", "a/../b.md", "a/..",
		"/abs.md", `\abs.md`, `..\x.md`, `dir\file.md`, "dir/file\x00.md",
	}
	for _, in := range invalid {
		if got, err := ValidateRelPath(in); !errors.Is(err, ErrPathInvalid) {
			t.Fatalf("ValidateRelPath(%q) = %q err=%v, want ErrPathInvalid", in, got, err)
		}
	}
}

func TestKnowledgeWriterUpdateConcurrentAppendsShareLockAcrossInstances(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// Two distinct writer instances simulate independent store construction in
	// the app layer; the per-file lock must still serialize them.
	writers := []*KnowledgeWriter{NewKnowledgeWriter(dir), NewKnowledgeWriter(dir)}
	const workers = 24
	tokens := make([]string, workers)
	for i := range tokens {
		tokens[i] = fmt.Sprintf("TOKEN-%02d\n", i)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := writers[i%len(writers)]
			rel := "race.md"
			if i%3 == 0 {
				rel = "./race.md"
			}
			_, err := w.UpdateKnowledge(ctx, "proj", rel, func(existing []byte) ([]byte, error) {
				out := make([]byte, 0, len(existing)+len(tokens[i]))
				out = append(out, existing...)
				out = append(out, tokens[i]...)
				return out, nil
			})
			if err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent UpdateKnowledge: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "projects", "proj", "knowledge", "race.md"))
	if err != nil {
		t.Fatalf("read race.md: %v", err)
	}
	content := string(raw)
	wantLen := 0
	for _, token := range tokens {
		if got := strings.Count(content, token); got != 1 {
			t.Fatalf("token %q appears %d times, want 1: %q", token, got, content)
		}
		wantLen += len(token)
	}
	if len(content) != wantLen {
		t.Fatalf("race.md length = %d, want %d: %q", len(content), wantLen, content)
	}
	// No temp files left behind.
	err = filepath.WalkDir(filepath.Join(dir, "projects", "proj", "knowledge"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.Contains(d.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk knowledge root: %v", err)
	}
}

func TestDocsStoreUpdateConcurrentAppendsShareLockAcrossInstances(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	stores := []*DocsStore{NewDocsStore(dir), NewDocsStore(dir)}
	root := DocRoot{Kind: "project", ProjectID: "proj_store"}
	const workers = 24
	tokens := make([]string, workers)
	for i := range tokens {
		tokens[i] = fmt.Sprintf("STORE-%02d\n", i)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			store := stores[i%len(stores)]
			rel := "notes/doc.md"
			if i%2 == 0 {
				rel = "./notes//doc.md"
			}
			err := store.Update(ctx, root, rel, func(existing []byte) ([]byte, error) {
				out := make([]byte, 0, len(existing)+len(tokens[i]))
				out = append(out, existing...)
				out = append(out, tokens[i]...)
				return out, nil
			})
			if err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent DocsStore.Update: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "projects", "proj_store", "knowledge", "notes", "doc.md"))
	if err != nil {
		t.Fatalf("read doc.md: %v", err)
	}
	content := string(raw)
	wantLen := 0
	for _, token := range tokens {
		if got := strings.Count(content, token); got != 1 {
			t.Fatalf("token %q appears %d times, want 1: %q", token, got, content)
		}
		wantLen += len(token)
	}
	if len(content) != wantLen {
		t.Fatalf("doc.md length = %d, want %d", len(content), wantLen)
	}
}

func TestKnowledgeWriterWriteIsAtomicForConcurrentReaders(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w := NewKnowledgeWriter(dir)
	if _, err := w.WriteKnowledge(ctx, "proj", "atomic.md", strings.Repeat("A", 32*1024)); err != nil {
		t.Fatalf("seed atomic.md: %v", err)
	}
	done := make(chan struct{})
	errCh := make(chan error, 4)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for n := 0; ; n++ {
				select {
				case <-done:
					return
				default:
				}
				// Vary the length per write; a non-atomic write could expose a
				// truncated or mixed file to concurrent readers.
				content := strings.Repeat(string(rune('A'+i)), 32*1024+n%7)
				if _, err := w.WriteKnowledge(ctx, "proj", "atomic.md", content); err != nil {
					errCh <- err
					return
				}
			}
		}(i)
	}
	for r := 0; r < 60; r++ {
		raw, err := w.ReadKnowledge(ctx, "proj", "atomic.md")
		if err != nil {
			t.Fatalf("concurrent read: %v", err)
		}
		if len(raw) == 0 {
			t.Fatalf("read empty file during concurrent writes")
		}
		first := raw[0]
		for _, b := range raw {
			if b != first {
				t.Fatalf("reader observed a torn/mixed file: first=%q found=%q len=%d", first, b, len(raw))
			}
		}
	}
	close(done)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent WriteKnowledge: %v", err)
	}
	err := filepath.WalkDir(filepath.Join(dir, "projects", "proj", "knowledge"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.Contains(d.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk knowledge root: %v", err)
	}
}
