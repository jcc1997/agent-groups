// Package files implements file-based content storage: knowledge markdown under
// <data>/projects/<projectId>/knowledge (D4 §1/§4).
package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
