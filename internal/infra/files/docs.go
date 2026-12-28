package files

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
)

// M7 knowledge free-document errors (mapped by the app layer to
// KNOWLEDGE_PATH_INVALID / NOT_FOUND / BAD_ARG).
var (
	ErrPathInvalid = errors.New("invalid knowledge path")
	ErrPathEscape  = errors.New("knowledge path escapes its root")
	ErrIsDir       = errors.New("knowledge path is a directory")
)

// DocRoot identifies one knowledge free-document root (D3 §13.6):
//   - agent:   knowledge/agents/<AgentID>/
//   - boss:    knowledge/boss/
//   - project: projects/<ProjectID>/knowledge/ (same truth as kb_*)
type DocRoot struct {
	Kind      string // agent|boss|project
	AgentID   string
	ProjectID string
}

// DocHit is one free-document search hit (agent/boss roots: file traversal).
type DocHit struct {
	Path    string `json:"path"`
	Snippet string `json:"snippet,omitempty"`
	Line    int    `json:"line,omitempty"`
}

// DocsStore persists free knowledge markdown documents under the data dir.
// Agent/boss roots are plain directories (no DB index); the project root shares
// projects/<id>/knowledge with kb_*.
type DocsStore struct {
	dataDir string
}

// NewDocsStore builds the free-document store rooted at dataDir.
func NewDocsStore(dataDir string) *DocsStore { return &DocsStore{dataDir: dataDir} }

// RootDir returns the absolute directory backing one root.
func (d *DocsStore) RootDir(root DocRoot) (string, error) {
	switch root.Kind {
	case "agent":
		if !validSegment(root.AgentID) {
			return "", ErrPathInvalid
		}
		return filepath.Join(d.dataDir, "knowledge", "agents", root.AgentID), nil
	case "boss":
		return filepath.Join(d.dataDir, "knowledge", "boss"), nil
	case "project":
		if !validProjectSegment(root.ProjectID) {
			return "", ErrPathInvalid
		}
		// Same root as KnowledgeWriter (project knowledge truth); projectID is
		// already canonical so no normalization can fold it to another project.
		return filepath.Join(d.dataDir, "projects", root.ProjectID, "knowledge"), nil
	default:
		return "", ErrPathInvalid
	}
}

// ensureRootWithinData rejects a root directory that is itself a symlink
// escaping the data directory (defence in depth against symlinked roots).
func (d *DocsStore) ensureRootWithinData(rootDir string) error {
	evalData, err := filepath.EvalSymlinks(d.dataDir)
	if err != nil {
		return nil // data dir missing/unresolvable: nothing to compare against
	}
	probe := rootDir
	for {
		if _, lerr := os.Lstat(probe); lerr == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	evalProbe, err := filepath.EvalSymlinks(probe)
	if err != nil {
		return nil
	}
	if !pathWithin(evalData, evalProbe) {
		return ErrPathEscape
	}
	return nil
}

// ensureProjectRootWithinData validates a project knowledge root by identity,
// not just data-dir containment: <data>/projects/<project>/knowledge must not
// traverse symlinks at projects/, the project directory, or knowledge, and an
// existing root must resolve exactly to
// <evalData>/projects/<segment>/knowledge. Missing roots/empty projects stay
// valid (empty list), but existing ancestor symlinks (including p1 -> p2
// inside the same data dir) return ErrPathEscape. Errors never include the
// absolute data dir path.
func ensureProjectRootWithinData(dataDir, rootDir, projectID string) error {
	if !validProjectSegment(projectID) {
		return ErrPathInvalid
	}
	seg := projectID
	expectedLexical := filepath.Join(filepath.Clean(dataDir), "projects", seg, "knowledge")
	if filepath.Clean(rootDir) != expectedLexical {
		return ErrPathEscape
	}
	cur := filepath.Clean(dataDir)
	for _, part := range []string{"projects", seg, "knowledge"} {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil // missing ancestor/root: empty project tree
			}
			return ErrPathEscape
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return ErrPathEscape
		}
	}
	evalData, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return ErrPathEscape
	}
	evalRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return ErrPathEscape
	}
	expected := filepath.Join(evalData, "projects", seg, "knowledge")
	if filepath.Clean(evalRoot) != filepath.Clean(expected) {
		return ErrPathEscape
	}
	return nil
}

// validProjectSegment reports whether projectID is already a canonical safe
// path segment: non-empty and unchanged by safeSegment (so no empty/dot/dotdot,
// separators, whitespace, control chars, or anything normalization would fold
// into another project directory).
func validProjectSegment(projectID string) bool {
	return projectID != "" && safeSegment(projectID) == projectID
}

func validSegment(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	return !strings.ContainsAny(s, "/\\\x00")
}

// ValidateRelPath normalizes a relative document path and rejects empty paths,
// absolute paths, NUL bytes, backslashes and any `..` segment (before Clean,
// so `a/../b` is rejected). Repeated slashes and `.` segments such as `./x`
// are collapsed by Clean so every spelling maps to one canonical key.
func ValidateRelPath(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, '\x00') || strings.ContainsRune(rel, '\\') {
		return "", ErrPathInvalid
	}
	if strings.HasPrefix(rel, "/") {
		return "", ErrPathInvalid
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", ErrPathInvalid
		}
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == ".." || filepath.IsAbs(clean) ||
		strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", ErrPathInvalid
	}
	return clean, nil
}

// fileLockSet is a per-file mutex table shared by KnowledgeWriter and
// DocsStore (both mutate the same projects/<id>/knowledge tree). The table
// itself is guarded by mu; unrelated files can be written in parallel.
type fileLockSet struct {
	mu     sync.Mutex
	byPath map[string]*sync.Mutex
}

func (s *fileLockSet) lock(abs string) func() {
	key := knowledgeFileLockKey(abs)
	s.mu.Lock()
	if s.byPath == nil {
		s.byPath = map[string]*sync.Mutex{}
	}
	mu := s.byPath[key]
	if mu == nil {
		mu = &sync.Mutex{}
		s.byPath[key] = mu
	}
	s.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// knowledgeFileLocks serializes read-modify-write, overwrite and delete for
// one canonical knowledge file path across KnowledgeWriter and DocsStore.
var knowledgeFileLocks fileLockSet

// knowledgeFileLockKey returns a stable key for one target file: symlinks are
// resolved through the deepest existing ancestor, remaining segments are
// appended, and the result is lower-cased (same scheme as project board
// locks) so aliases lock the same mutex.
func knowledgeFileLockKey(abs string) string {
	clean := filepath.Clean(abs)
	if canonical, err := filepath.Abs(clean); err == nil {
		clean = canonical
	}
	probe := clean
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(probe); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return strings.ToLower(filepath.Clean(resolved))
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		tail = append(tail, filepath.Base(probe))
		probe = parent
	}
	return strings.ToLower(clean)
}

// writeDocLocked writes content atomically (tmp + rename) to abs. The caller
// holds the per-file lock. It rejects directories, creates parent dirs and
// re-checks symlink containment after MkdirAll.
func writeDocLocked(rootDir, abs string, content []byte) error {
	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		return ErrIsDir
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return err
	}
	if err := checkSymlinkEscape(rootDir, abs); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".doc-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, abs)
}

func pathWithin(root, abs string) bool {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// checkSymlinkEscape rejects paths whose deepest existing ancestor resolves
// (via symlinks) outside the evaluated root. Nonexistent paths inside a missing
// root cannot escape because no symlink exists there yet.
func checkSymlinkEscape(root, abs string) error {
	probe := abs
	for {
		if _, err := os.Lstat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	rel, err := filepath.Rel(root, probe)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		// deepest existing ancestor is above the (not yet created) root: nothing
		// inside the root exists, so no symlink can escape.
		return nil
	}
	evalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil // root absent
	}
	evalProbe, err := filepath.EvalSymlinks(probe)
	if err != nil {
		return nil
	}
	if !pathWithin(evalRoot, evalProbe) {
		return ErrPathEscape
	}
	return nil
}

// secureJoin joins a relative doc path below root, enforcing traversal + symlink
// containment. Exported for the legacy project KnowledgeWriter.
func secureJoin(root, rel string) (string, error) {
	clean, err := ValidateRelPath(rel)
	if err != nil {
		return "", err
	}
	abs := filepath.Join(root, clean)
	if !pathWithin(root, abs) {
		return "", ErrPathEscape
	}
	if err := checkSymlinkEscape(root, abs); err != nil {
		return "", err
	}
	return abs, nil
}

// ensureRootFor applies the project identity check to project roots and the
// data-dir containment check to agent/boss roots.
func (d *DocsStore) ensureRootFor(root DocRoot, rootDir string) error {
	if root.Kind == "project" {
		return ensureProjectRootWithinData(d.dataDir, rootDir, root.ProjectID)
	}
	return d.ensureRootWithinData(rootDir)
}

func (d *DocsStore) resolve(root DocRoot, rel string) (string, string, error) {
	rootDir, err := d.RootDir(root)
	if err != nil {
		return "", "", err
	}
	if err := d.ensureRootFor(root, rootDir); err != nil {
		return "", "", err
	}
	abs, err := secureJoin(rootDir, rel)
	if err != nil {
		return "", "", err
	}
	return rootDir, abs, nil
}

// List walks one root (optionally below sub) and returns at most limit regular
// files, sorted by path. Symlinks are skipped. Missing roots/dirs yield an
// empty list.
func (d *DocsStore) List(ctx context.Context, root DocRoot, sub string, limit int) ([]shared.KnowledgeFile, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	out, err := d.ListAll(ctx, root, sub)
	if err != nil {
		return nil, err
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ListAll walks one root (optionally below sub) and returns every regular
// file, sorted by path, without a truncation limit. It is intended for
// operations that must see the complete tree (for example kb_index rebuilds);
// callers that paginate should keep using List.
func (d *DocsStore) ListAll(_ context.Context, root DocRoot, sub string) ([]shared.KnowledgeFile, error) {
	rootDir, err := d.RootDir(root)
	if err != nil {
		return nil, err
	}
	if err := d.ensureRootFor(root, rootDir); err != nil {
		return nil, err
	}
	target := rootDir
	if strings.TrimSpace(sub) != "" {
		target, err = secureJoin(rootDir, sub)
		if err != nil {
			return nil, err
		}
	}
	out := []shared.KnowledgeFile{}
	err = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if path != target && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, ierr := entry.Info()
		if ierr != nil {
			return nil
		}
		rel, rerr := filepath.Rel(rootDir, path)
		if rerr != nil {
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

// Read reads one document (missing → os.ErrNotExist; directories → ErrIsDir).
func (d *DocsStore) Read(_ context.Context, root DocRoot, rel string) ([]byte, error) {
	_, abs, err := d.resolve(root, rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, ErrIsDir
	}
	return os.ReadFile(abs)
}

// Write atomically writes one document (tmp + rename), creating parent dirs.
func (d *DocsStore) Write(_ context.Context, root DocRoot, rel, content string) (string, error) {
	rootDir, abs, err := d.resolve(root, rel)
	if err != nil {
		return "", err
	}
	unlock := knowledgeFileLocks.lock(abs)
	defer unlock()
	if err := writeDocLocked(rootDir, abs, []byte(content)); err != nil {
		return "", err
	}
	return abs, nil
}

// Update atomically replaces one document with the result of fn applied to its
// current content (nil when the file does not exist). The read-modify-write
// runs under the per-file lock so concurrent appends/updates serialize without
// lost updates, and readers never observe a half-written file.
func (d *DocsStore) Update(_ context.Context, root DocRoot, rel string, fn func(existing []byte) ([]byte, error)) error {
	rootDir, abs, err := d.resolve(root, rel)
	if err != nil {
		return err
	}
	unlock := knowledgeFileLocks.lock(abs)
	defer unlock()
	if info, serr := os.Stat(abs); serr == nil && info.IsDir() {
		return ErrIsDir
	}
	existing, rerr := os.ReadFile(abs)
	if rerr != nil {
		if !os.IsNotExist(rerr) {
			return rerr
		}
		existing = nil
	}
	content, ferr := fn(existing)
	if ferr != nil {
		return ferr
	}
	return writeDocLocked(rootDir, abs, content)
}

// Delete removes one document.
func (d *DocsStore) Delete(_ context.Context, root DocRoot, rel string) error {
	_, abs, err := d.resolve(root, rel)
	if err != nil {
		return err
	}
	unlock := knowledgeFileLocks.lock(abs)
	defer unlock()
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return ErrIsDir
	}
	return os.Remove(abs)
}

// Search walks the root and does a case-insensitive substring match. It builds
// no DB index (agent/boss roots; project root search uses kb FTS in the app).
func (d *DocsStore) Search(_ context.Context, root DocRoot, query string, limit int) ([]DocHit, error) {
	rootDir, err := d.RootDir(root)
	if err != nil {
		return nil, err
	}
	if err := d.ensureRootFor(root, rootDir); err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return nil, ErrPathInvalid
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	hits := []DocHit{}
	err = filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if path != rootDir && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || len(hits) >= limit {
			return nil
		}
		info, ierr := entry.Info()
		if ierr != nil || info.Size() > 256*1024 {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		rel, rerr := filepath.Rel(rootDir, path)
		if rerr != nil {
			return nil
		}
		text := string(raw)
		lower := strings.ToLower(text)
		idx := strings.Index(lower, needle)
		if idx < 0 {
			return nil
		}
		line := 1 + strings.Count(text[:idx], "\n")
		hits = append(hits, DocHit{
			Path:    filepath.ToSlash(rel),
			Line:    line,
			Snippet: snippetAround(text, idx, len(needle)),
		})
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return hits, nil
}

func snippetAround(text string, idx, needleLen int) string {
	runes := []rune(text)
	// convert byte index to rune index
	runeIdx := 0
	for i := range text {
		if i >= idx {
			break
		}
		runeIdx++
	}
	endByte := idx + needleLen
	if endByte > len(text) {
		endByte = len(text)
	}
	if idx > len(text) {
		idx = len(text)
	}
	needleRunes := len([]rune(text[idx:endByte]))
	start := runeIdx - 60
	if start < 0 {
		start = 0
	}
	end := runeIdx + needleRunes + 80
	if end > len(runes) {
		end = len(runes)
	}
	snip := strings.TrimSpace(string(runes[start:end]))
	snip = strings.ReplaceAll(snip, "\n", " ")
	return snip
}
