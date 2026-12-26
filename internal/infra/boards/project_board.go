package boards

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"agent-groups/internal/domain/whiteboard"
)

// ProjectBoardSuffix is the required file name suffix of project whiteboards.
const ProjectBoardSuffix = ".board.jsonl"

// Project board path errors (mapped by the app layer to its knowledge path
// error codes; errors.Is can distinguish the cases).
var (
	ErrBoardPathInvalid = errors.New("invalid project board path")
	ErrBoardPathEscape  = errors.New("project board path escapes project knowledge root")
	ErrBoardIsDir       = errors.New("project board path is a directory")
	// ErrBoardPathNotDir/ErrBoardPathNotRegular are path-shape failures that
	// wrap ErrBoardPathInvalid so errors.Is(err, ErrBoardPathInvalid) holds
	// while the app layer can give the caller a precise BAD_ARG reason.
	ErrBoardPathNotDir     = fmt.Errorf("%w: path component is not a directory", ErrBoardPathInvalid)
	ErrBoardPathNotRegular = fmt.Errorf("%w: path is not a regular file", ErrBoardPathInvalid)
	// ErrBoardPathIO is a sanitized filesystem failure. It intentionally
	// never includes the absolute data-dir path in its message.
	ErrBoardPathIO = errors.New("project board file operation failed")
)

// wrapBoardPathError maps raw filesystem/path errors to sanitized errors.
// Messages may include cleanRel (the user-visible project-relative path) but
// never the absolute data-dir path. Internal callers may log the raw error
// separately; it must not leak through the returned error.
func wrapBoardPathError(cleanRel string, err error) error {
	switch {
	case errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("%w: %s", ErrBoardPathNotDir, cleanRel)
	case errors.Is(err, syscall.EISDIR):
		return fmt.Errorf("%w: %s", ErrBoardIsDir, cleanRel)
	case errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.EINVAL):
		return fmt.Errorf("%w: %s", ErrBoardPathInvalid, cleanRel)
	}
	return fmt.Errorf("%w: %s: %s", ErrBoardPathIO, cleanRel, boardErrorReason(err))
}

// boardErrorReason extracts a path-free reason from an OS error.
func boardErrorReason(err error) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	case errors.Is(err, syscall.ENOSPC):
		return "no space left on device"
	}
	var pe *os.PathError
	if errors.As(err, &pe) && pe.Err != nil {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) && le.Err != nil {
		return le.Err.Error()
	}
	return "filesystem error"
}

// BoardFile is one project whiteboard read result.
type BoardFile struct {
	ProjectID string
	// Path is the cleaned, slash-separated path relative to
	// projects/<projectId>/knowledge.
	Path   string
	Exists bool
	// Raw is the exact file content (nil when the file does not exist).
	Raw []byte
	// Document is the parsed document; it is non-nil even when the file is
	// missing (empty document).
	Document *whiteboard.Document
}

// Nodes returns valid nodes in document order.
func (f BoardFile) Nodes() []whiteboard.Node { return f.Document.Nodes() }

// BadLines returns preserved bad lines in document order.
func (f BoardFile) BadLines() []whiteboard.BadLine { return f.Document.BadLines() }

// boardLockSet is a per-file mutex table. The table itself is guarded by mu;
// different files get different mutexes so unrelated boards can be written in
// parallel. The zero value is ready to use.
type boardLockSet struct {
	mu     sync.Mutex
	byPath map[string]*sync.Mutex
}

func (s *boardLockSet) mutexFor(key string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byPath == nil {
		s.byPath = map[string]*sync.Mutex{}
	}
	mu := s.byPath[key]
	if mu == nil {
		mu = &sync.Mutex{}
		s.byPath[key] = mu
	}
	return mu
}

func (s *Store) lockProjectBoard(abs string) *sync.Mutex {
	return s.boardLocks.mutexFor(projectBoardLockKey(abs))
}

// projectBoardLockKey returns the canonical lock key for one board path.
// Symlinks are resolved through the deepest existing ancestor, then any
// remaining (not yet created) path segments are appended. This makes aliases
// such as knowledge/alias/x.board.jsonl and knowledge/real/x.board.jsonl map
// to the same mutex whether the file or its parent directories exist yet.
// The key is lower-cased so differently-cased paths cannot lock twice on a
// case-insensitive volume (on a case-sensitive volume this only over-serializes
// files whose names differ only by case).
func projectBoardLockKey(abs string) string {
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

// projectBoardRoot returns <data>/projects/<projectId>/knowledge, sharing the
// project knowledge root with kb_* / free documents.
func (s *Store) projectBoardRoot(projectID string) (string, error) {
	if strings.TrimSpace(projectID) == "" || projectID == "." || projectID == ".." ||
		strings.ContainsAny(projectID, "/\\\x00") {
		return "", ErrBoardPathInvalid
	}
	return filepath.Join(s.dataDir, "projects", safeSegment(projectID), "knowledge"), nil
}

// validateProjectBoardRelPath normalizes a relative board path (slash
// separated) and rejects empty, absolute, NUL, backslash and traversal paths,
// as well as any name that does not end in .board.jsonl.
func validateProjectBoardRelPath(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, '\x00') || strings.ContainsRune(rel, '\\') {
		return "", ErrBoardPathInvalid
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) || strings.HasSuffix(rel, "/") {
		return "", ErrBoardPathInvalid
	}
	for _, segment := range strings.Split(rel, "/") {
		if segment == ".." {
			return "", ErrBoardPathInvalid
		}
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || path.IsAbs(clean) || strings.HasPrefix(clean, "../") {
		return "", ErrBoardPathInvalid
	}
	if !strings.HasSuffix(clean, ProjectBoardSuffix) {
		return "", ErrBoardPathInvalid
	}
	return clean, nil
}

func (s *Store) resolveProjectBoard(projectID, relPath string) (rootDir, abs, cleanRel string, err error) {
	rootDir, err = s.projectBoardRoot(projectID)
	if err != nil {
		return "", "", "", err
	}
	cleanRel, err = validateProjectBoardRelPath(relPath)
	if err != nil {
		return "", "", "", err
	}
	if err := boardEnsureRootWithinData(s.dataDir, rootDir); err != nil {
		return "", "", "", err
	}
	abs = filepath.Join(rootDir, filepath.FromSlash(cleanRel))
	if !boardPathWithin(rootDir, abs) {
		return "", "", "", ErrBoardPathEscape
	}
	if err := boardCheckSymlinkEscape(rootDir, abs); err != nil {
		return "", "", "", err
	}
	return rootDir, abs, cleanRel, nil
}

// boardEnsureRootWithinData rejects a root directory that is itself a symlink
// escaping the data directory.
func boardEnsureRootWithinData(dataDir, rootDir string) error {
	evalData, err := filepath.EvalSymlinks(dataDir)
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
	if !boardPathWithin(evalData, evalProbe) {
		return ErrBoardPathEscape
	}
	return nil
}

// boardCheckSymlinkEscape rejects paths whose deepest existing ancestor
// resolves (via symlinks) outside the evaluated root.
func boardCheckSymlinkEscape(root, abs string) error {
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
		// The deepest existing ancestor is above a not-yet-created root: no
		// symlink inside the root can escape yet.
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
	if !boardPathWithin(evalRoot, evalProbe) {
		return ErrBoardPathEscape
	}
	return nil
}

func boardPathWithin(root, abs string) bool {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ReadProjectBoard reads one project board file. A missing file is not an
// error: Exists is false and Document is empty. The read is serialized with
// writes to the same file.
func (s *Store) ReadProjectBoard(ctx context.Context, projectID, relPath string) (BoardFile, error) {
	if err := ctx.Err(); err != nil {
		return BoardFile{}, err
	}
	rootDir, abs, cleanRel, err := s.resolveProjectBoard(projectID, relPath)
	if err != nil {
		return BoardFile{}, err
	}
	mu := s.lockProjectBoard(abs)
	mu.Lock()
	defer mu.Unlock()
	// Re-check containment under the per-file lock in case a symlink was
	// planted between resolution and lock acquisition.
	if err := boardEnsureRootWithinData(s.dataDir, rootDir); err != nil {
		return BoardFile{}, err
	}
	if err := boardCheckSymlinkEscape(rootDir, abs); err != nil {
		return BoardFile{}, err
	}
	return s.readProjectBoardLocked(projectID, cleanRel, abs)
}

func emptyBoardFile(projectID, cleanRel string) BoardFile {
	return BoardFile{
		ProjectID: projectID,
		Path:      cleanRel,
		Exists:    false,
		Document:  whiteboard.ParseBoard(nil),
	}
}

func (s *Store) readProjectBoardLocked(projectID, cleanRel, abs string) (BoardFile, error) {
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, syscall.ENOTDIR) {
			return BoardFile{}, wrapBoardPathError(cleanRel, err)
		}
		if os.IsNotExist(err) {
			return emptyBoardFile(projectID, cleanRel), nil
		}
		return BoardFile{}, wrapBoardPathError(cleanRel, err)
	}
	if info.IsDir() {
		return BoardFile{}, fmt.Errorf("%w: %s", ErrBoardIsDir, cleanRel)
	}
	if !info.Mode().IsRegular() {
		return BoardFile{}, fmt.Errorf("%w: %s", ErrBoardPathNotRegular, cleanRel)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		if errors.Is(err, syscall.ENOTDIR) {
			return BoardFile{}, wrapBoardPathError(cleanRel, err)
		}
		if os.IsNotExist(err) {
			return emptyBoardFile(projectID, cleanRel), nil
		}
		return BoardFile{}, wrapBoardPathError(cleanRel, err)
	}
	return BoardFile{
		ProjectID: projectID,
		Path:      cleanRel,
		Exists:    true,
		Raw:       raw,
		Document:  whiteboard.ParseBoard(raw),
	}, nil
}

// ProjectBoardApplyResult is the exact before/after snapshot of one successful
// board apply captured while holding the per-file lock. Created reports
// whether the file did not exist before this apply.
type ProjectBoardApplyResult struct {
	Before  BoardFile
	After   *whiteboard.Document
	Created bool
}

// ApplyProjectBoardOps reads the current file, applies the whole batch
// atomically (all ops succeed or nothing changes), and writes the new content
// back atomically. A missing file is created (including parent directories)
// only after the batch validates. Read-modify-write is serialized per file.
func (s *Store) ApplyProjectBoardOps(ctx context.Context, projectID, relPath string, ops []whiteboard.Op) (*whiteboard.Document, error) {
	return s.ApplyProjectBoardOpsWithIDGen(ctx, projectID, relPath, ops, nil)
}

// ApplyProjectBoardOpsWithIDGen is ApplyProjectBoardOps with an injectable
// node-id generator (nil uses whiteboard.NewNodeID).
func (s *Store) ApplyProjectBoardOpsWithIDGen(ctx context.Context, projectID, relPath string, ops []whiteboard.Op, gen whiteboard.IDGen) (*whiteboard.Document, error) {
	res, err := s.ApplyProjectBoardOpsSnapshotWithIDGen(ctx, projectID, relPath, ops, gen)
	if err != nil {
		return nil, err
	}
	return res.After, nil
}

// ApplyProjectBoardOpsSnapshot applies ops under the per-file lock and returns
// the exact before/after documents and created flag from that locked apply.
// Callers that emit side effects (action/changed/audit/SSE/notices) must use
// these snapshots instead of a separate unlocked read.
func (s *Store) ApplyProjectBoardOpsSnapshot(ctx context.Context, projectID, relPath string, ops []whiteboard.Op) (ProjectBoardApplyResult, error) {
	return s.ApplyProjectBoardOpsSnapshotWithIDGen(ctx, projectID, relPath, ops, nil)
}

// ApplyProjectBoardOpsWithPostApply applies ops atomically and invokes
// afterApply with the locked before/after snapshots BEFORE releasing the
// per-file lock. The callback must not re-enter the same board lock; it is the
// serialization point for commit-ordered side effects (FTS sync, audit, SSE,
// Boss notices) so they cannot be reordered across concurrent board writes.
// A failed apply never invokes afterApply.
func (s *Store) ApplyProjectBoardOpsWithPostApply(ctx context.Context, projectID, relPath string, ops []whiteboard.Op, afterApply func(ProjectBoardApplyResult)) (ProjectBoardApplyResult, error) {
	return s.applyProjectBoardOps(ctx, projectID, relPath, ops, nil, afterApply)
}

// ApplyProjectBoardOpsSnapshotWithIDGen is ApplyProjectBoardOpsSnapshot with
// an injectable node-id generator (nil uses whiteboard.NewNodeID).
func (s *Store) ApplyProjectBoardOpsSnapshotWithIDGen(ctx context.Context, projectID, relPath string, ops []whiteboard.Op, gen whiteboard.IDGen) (ProjectBoardApplyResult, error) {
	return s.applyProjectBoardOps(ctx, projectID, relPath, ops, gen, nil)
}

func (s *Store) applyProjectBoardOps(ctx context.Context, projectID, relPath string, ops []whiteboard.Op, gen whiteboard.IDGen, afterApply func(ProjectBoardApplyResult)) (ProjectBoardApplyResult, error) {
	if err := ctx.Err(); err != nil {
		return ProjectBoardApplyResult{}, err
	}
	rootDir, abs, cleanRel, err := s.resolveProjectBoard(projectID, relPath)
	if err != nil {
		return ProjectBoardApplyResult{}, err
	}
	mu := s.lockProjectBoard(abs)
	mu.Lock()
	defer mu.Unlock()

	if err := boardEnsureRootWithinData(s.dataDir, rootDir); err != nil {
		return ProjectBoardApplyResult{}, err
	}
	if err := boardCheckSymlinkEscape(rootDir, abs); err != nil {
		return ProjectBoardApplyResult{}, err
	}
	current, err := s.readProjectBoardLocked(projectID, cleanRel, abs)
	if err != nil {
		return ProjectBoardApplyResult{}, err
	}
	result := ProjectBoardApplyResult{Before: current, Created: !current.Exists}
	if len(ops) == 0 {
		result.After = current.Document.Clone()
		return result, nil
	}
	next, err := whiteboard.ApplyOpsWithIDGen(current.Document, ops, gen)
	if err != nil {
		// Validation/conflict failure: do not create parent dirs or the file.
		return ProjectBoardApplyResult{}, err
	}
	raw := whiteboard.SerializeBoard(next)

	if info, statErr := os.Stat(abs); statErr == nil {
		if info.IsDir() {
			return ProjectBoardApplyResult{}, fmt.Errorf("%w: %s", ErrBoardIsDir, cleanRel)
		}
		if !info.Mode().IsRegular() {
			return ProjectBoardApplyResult{}, fmt.Errorf("%w: %s", ErrBoardPathNotRegular, cleanRel)
		}
	} else if !os.IsNotExist(statErr) {
		return ProjectBoardApplyResult{}, wrapBoardPathError(cleanRel, statErr)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return ProjectBoardApplyResult{}, wrapBoardPathError(cleanRel, err)
	}
	// Re-validate after MkdirAll (guard against a symlink planted at a newly
	// created path component).
	if err := boardEnsureRootWithinData(s.dataDir, rootDir); err != nil {
		return ProjectBoardApplyResult{}, err
	}
	if err := boardCheckSymlinkEscape(rootDir, abs); err != nil {
		return ProjectBoardApplyResult{}, err
	}
	if err := atomicWriteProjectBoardIn(cleanRel, abs, raw); err != nil {
		return ProjectBoardApplyResult{}, err
	}
	result.After = next
	if afterApply != nil {
		afterApply(result)
	}
	return result, nil
}

// ProjectBoardText returns the searchable text (markdown/mermaid node text) of
// one project board. A missing file yields "" and no error.
func (s *Store) ProjectBoardText(ctx context.Context, projectID, relPath string) (string, error) {
	file, err := s.ReadProjectBoard(ctx, projectID, relPath)
	if err != nil {
		return "", err
	}
	return whiteboard.ExtractText(file.Document), nil
}

// atomicWriteProjectBoard writes raw to a temp file in the same directory,
// fsyncs it, and renames it over abs. On failure the temp file is removed and
// any existing target is untouched.
func atomicWriteProjectBoard(abs string, raw []byte) error {
	return atomicWriteProjectBoardIn(filepath.Base(abs), abs, raw)
}

// atomicWriteProjectBoardIn is atomicWriteProjectBoard with a user-visible
// relative path in sanitized errors (cleanRel) instead of the absolute path.
func atomicWriteProjectBoardIn(cleanRel, abs string, raw []byte) error {
	dir := filepath.Dir(abs)
	tmp, err := os.CreateTemp(dir, ".board-*.tmp")
	if err != nil {
		return wrapBoardPathError(cleanRel, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return wrapBoardPathError(cleanRel, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return wrapBoardPathError(cleanRel, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return wrapBoardPathError(cleanRel, err)
	}
	if err := tmp.Close(); err != nil {
		return wrapBoardPathError(cleanRel, err)
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return wrapBoardPathError(cleanRel, err)
	}
	if dirFile, derr := os.Open(dir); derr == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
