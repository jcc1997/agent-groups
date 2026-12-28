// Package files implements file-based content storage: knowledge markdown under
// <data>/projects/<projectId>/knowledge (D4 §1/§4).
package files

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// KnowledgeWriter writes knowledge markdown files below the data directory.
type KnowledgeWriter struct {
	dataDir string
}

// NewKnowledgeWriter builds a writer rooted at dataDir.
func NewKnowledgeWriter(dataDir string) *KnowledgeWriter {
	return &KnowledgeWriter{dataDir: dataDir}
}

// WriteKnowledge atomically writes relPath below
// <data>/projects/<projectId>/knowledge (tmp + rename) under the per-file lock.
func (w *KnowledgeWriter) WriteKnowledge(_ context.Context, projectID, relPath, content string) (string, error) {
	root, err := w.checkedKnowledgeRoot(projectID)
	if err != nil {
		return "", err
	}
	abs, err := secureJoin(root, relPath)
	if err != nil {
		return "", err
	}
	unlock := knowledgeFileLocks.lock(abs)
	defer unlock()
	if err := writeDocLocked(root, abs, []byte(content)); err != nil {
		return "", fmt.Errorf("write knowledge file: %w", err)
	}
	return abs, nil
}

// UpdateKnowledge replaces relPath with fn's result applied to the current
// content (nil when missing). The read-modify-write runs under the per-file
// lock and writes atomically, so concurrent appends serialize without lost
// updates or half-written reads.
func (w *KnowledgeWriter) UpdateKnowledge(_ context.Context, projectID, relPath string, fn func(existing []byte) ([]byte, error)) (string, error) {
	root, err := w.checkedKnowledgeRoot(projectID)
	if err != nil {
		return "", err
	}
	abs, err := secureJoin(root, relPath)
	if err != nil {
		return "", err
	}
	unlock := knowledgeFileLocks.lock(abs)
	defer unlock()
	if info, serr := os.Stat(abs); serr == nil && info.IsDir() {
		return "", ErrIsDir
	}
	existing, rerr := os.ReadFile(abs)
	if rerr != nil {
		if !os.IsNotExist(rerr) {
			return "", rerr
		}
		existing = nil
	}
	content, ferr := fn(existing)
	if ferr != nil {
		return "", ferr
	}
	if err := writeDocLocked(root, abs, content); err != nil {
		return "", fmt.Errorf("write knowledge file: %w", err)
	}
	return abs, nil
}

// knowledgeRoot returns <data>/projects/<projectId>/knowledge. projectID must
// already be a canonical safe segment (same validation as DocsStore project
// roots) so inputs like "../p2" cannot normalize into a sibling project.
func (w *KnowledgeWriter) knowledgeRoot(projectID string) (string, error) {
	if !validProjectSegment(projectID) {
		return "", ErrPathInvalid
	}
	return filepath.Join(w.dataDir, "projects", projectID, "knowledge"), nil
}

// checkedKnowledgeRoot returns the knowledge root after the same project
// identity/ancestor containment check as DocsStore project roots.
func (w *KnowledgeWriter) checkedKnowledgeRoot(projectID string) (string, error) {
	root, err := w.knowledgeRoot(projectID)
	if err != nil {
		return "", err
	}
	if err := ensureProjectRootWithinData(w.dataDir, root, projectID); err != nil {
		return "", err
	}
	return root, nil
}

// resolveKnowledgePath joins relPath below the knowledge root, rejecting
// absolute paths, traversal and symlink escapes.
func (w *KnowledgeWriter) resolveKnowledgePath(projectID, relPath string) (string, error) {
	root, err := w.checkedKnowledgeRoot(projectID)
	if err != nil {
		return "", err
	}
	return secureJoin(root, relPath)
}

// ReadKnowledge reads a knowledge markdown file.
func (w *KnowledgeWriter) ReadKnowledge(_ context.Context, projectID, relPath string) ([]byte, error) {
	abs, err := w.resolveKnowledgePath(projectID, relPath)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(abs)
}

// DeleteKnowledge removes a knowledge file.
func (w *KnowledgeWriter) DeleteKnowledge(_ context.Context, projectID, relPath string) error {
	abs, err := w.resolveKnowledgePath(projectID, relPath)
	if err != nil {
		return err
	}
	unlock := knowledgeFileLocks.lock(abs)
	defer unlock()
	return os.Remove(abs)
}

// KnowledgeTree lists ordinary markdown documents (.md/.markdown) and
// whiteboard files (*.board.jsonl, lowercase per whiteboard storage) below
// the knowledge root with metadata. Other files, temp files and symlinks are
// omitted.
func (w *KnowledgeWriter) KnowledgeTree(_ context.Context, projectID string) ([]shared.KnowledgeFile, error) {
	root, err := w.checkedKnowledgeRoot(projectID)
	if err != nil {
		return nil, err
	}
	out := []shared.KnowledgeFile{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || !isKnowledgeTreeFile(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, shared.KnowledgeFile{
			Path:       filepath.ToSlash(rel),
			Bytes:      info.Size(),
			ModifiedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// IsKnowledgeMarkdownPath reports whether name has an ordinary markdown
// document extension (.md/.markdown, case-insensitive).
func IsKnowledgeMarkdownPath(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown")
}

// isKnowledgeTreeFile reports whether a project knowledge file is shown in
// the docs tree: ordinary markdown plus whiteboard files. The board suffix is
// lowercase to match the whiteboard store and isProjectBoardPath.
func isKnowledgeTreeFile(name string) bool {
	return IsKnowledgeMarkdownPath(name) || strings.HasSuffix(name, ".board.jsonl")
}

func safeSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "project"
	}
	return out
}
