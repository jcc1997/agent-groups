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

// WriteKnowledge writes relPath below <data>/projects/<projectId>/knowledge.
func (w *KnowledgeWriter) WriteKnowledge(_ context.Context, projectID, relPath, content string) (string, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", fmt.Errorf("projectId is required")
	}
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("invalid knowledge path %q", relPath)
	}
	root := filepath.Join(w.dataDir, "projects", safeSegment(projectID), "knowledge")
	abs := filepath.Join(root, clean)
	if !strings.HasPrefix(abs+string(filepath.Separator), root+string(filepath.Separator)) {
		return "", fmt.Errorf("knowledge path escapes root")
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return "", fmt.Errorf("create knowledge dir: %w", err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
		return "", fmt.Errorf("write knowledge file: %w", err)
	}
	return abs, nil
}

// knowledgeRoot returns <data>/projects/<projectId>/knowledge.
func (w *KnowledgeWriter) knowledgeRoot(projectID string) (string, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", fmt.Errorf("projectId is required")
	}
	return filepath.Join(w.dataDir, "projects", safeSegment(projectID), "knowledge"), nil
}

// resolveKnowledgePath joins relPath below the knowledge root, rejecting
// absolute paths and traversal.
func (w *KnowledgeWriter) resolveKnowledgePath(projectID, relPath string) (string, error) {
	root, err := w.knowledgeRoot(projectID)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("invalid knowledge path %q", relPath)
	}
	abs := filepath.Join(root, clean)
	if !strings.HasPrefix(abs+string(filepath.Separator), root+string(filepath.Separator)) {
		return "", fmt.Errorf("knowledge path escapes root")
	}
	return abs, nil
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
	return os.Remove(abs)
}

// KnowledgeTree lists markdown files below the knowledge root with metadata.
func (w *KnowledgeWriter) KnowledgeTree(_ context.Context, projectID string) ([]shared.KnowledgeFile, error) {
	root, err := w.knowledgeRoot(projectID)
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
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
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
