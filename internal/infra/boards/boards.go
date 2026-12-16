// Package boards persists whiteboard markdown files below
// <data>/projects/<projectId>/requirements/<requirementId>/board/<pageId>.md
// (M7 D4 §9.1; formerly <data>/boards/<requirementId>/). Content truth is the
// markdown file; there are no DB tables for the whiteboard.
package boards

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
)

// Store reads/writes requirement whiteboard markdown files.
type Store struct {
	dataDir string
}

// New builds a board store rooted at dataDir.
func New(dataDir string) *Store { return &Store{dataDir: dataDir} }

// Root returns <data>/projects/<projectId>/requirements/<requirementId>/board.
func (s *Store) Root(projectID, requirementID string) string {
	return filepath.Join(s.dataDir, "projects", safeSegment(projectID), "requirements", safeSegment(requirementID), "board")
}

// Path returns the markdown truth-source path for a page (relative to dataDir).
func (s *Store) Path(projectID, requirementID, pageID string) string {
	return filepath.ToSlash(filepath.Join("projects", safeSegment(projectID), "requirements", safeSegment(requirementID), "board", pageID+".md"))
}

// ListPages reads every page of a requirement (missing dir → empty list).
func (s *Store) ListPages(_ context.Context, projectID, requirementID string) ([]shared.BoardPage, error) {
	root := s.Root(projectID, requirementID)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []shared.BoardPage{}, nil
		}
		return nil, err
	}
	pages := make([]shared.BoardPage, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		pageID := strings.TrimSuffix(entry.Name(), ".md")
		if !whiteboard.ValidPageID(pageID) {
			continue
		}
		page, err := s.readPageFile(root, projectID, requirementID, pageID)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].ID < pages[j].ID })
	return pages, nil
}

// ReadPage reads one page; found=false when it does not exist.
func (s *Store) ReadPage(_ context.Context, projectID, requirementID, pageID string) (shared.BoardPage, bool, error) {
	if !whiteboard.ValidPageID(pageID) {
		return shared.BoardPage{}, false, fmt.Errorf("invalid page id %q", pageID)
	}
	root := s.Root(projectID, requirementID)
	abs := filepath.Join(root, pageID+".md")
	if _, err := os.Stat(abs); err != nil {
		if os.IsNotExist(err) {
			return shared.BoardPage{}, false, nil
		}
		return shared.BoardPage{}, false, err
	}
	page, err := s.readPageFile(root, projectID, requirementID, pageID)
	if err != nil {
		return shared.BoardPage{}, false, err
	}
	return page, true, nil
}

func (s *Store) readPageFile(root, projectID, requirementID, pageID string) (shared.BoardPage, error) {
	abs := filepath.Join(root, pageID+".md")
	raw, err := os.ReadFile(abs)
	if err != nil {
		return shared.BoardPage{}, err
	}
	page, err := whiteboard.Parse(pageID, raw)
	if err != nil {
		return shared.BoardPage{}, fmt.Errorf("%s: %w", abs, err)
	}
	page.Path = s.Path(projectID, requirementID, pageID)
	if info, err := os.Stat(abs); err == nil {
		page.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339)
	}
	return page, nil
}

// WritePage atomically writes one page (single-process writer, D4 §2.2).
func (s *Store) WritePage(_ context.Context, projectID, requirementID string, page shared.BoardPage) error {
	if !whiteboard.ValidPageID(page.ID) {
		return fmt.Errorf("invalid page id %q", page.ID)
	}
	root := s.Root(projectID, requirementID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	raw := whiteboard.Serialize(page)
	abs := filepath.Join(root, page.ID+".md")
	tmp, err := os.CreateTemp(root, ".page-*.md")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, abs)
}

// DeletePage removes one page file.
func (s *Store) DeletePage(_ context.Context, projectID, requirementID, pageID string) error {
	if !whiteboard.ValidPageID(pageID) {
		return fmt.Errorf("invalid page id %q", pageID)
	}
	return os.Remove(filepath.Join(s.Root(projectID, requirementID), pageID+".md"))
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
		return "requirement"
	}
	return out
}

var _ interface {
	ListPages(ctx context.Context, projectID, requirementID string) ([]shared.BoardPage, error)
} = (*Store)(nil)
