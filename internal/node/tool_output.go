package node

// Node-local persistence for oversized MCP tool/knowledge results.
//
// Hub → Node frame (nodewire.TypeToolOutputWrite) carries the complete
// serialized JSON result. The Node writes it atomically to
//
//	<workspaceRoot>/<agentId>/.agent-groups/tmp/<sanitizedTool>-<UTCstamp>-<rand>/output.txt
//
// The directory is created 0700 and the file 0600, all access goes through
// os.Root rooted at the owning agent's workspace directory (no traversal or
// symlink escape), and only agents owned by this Node (Node-side lifecycle
// state or tracked by its runtime manager) are accepted. The reply ack carries
// the node-local tmpDir/file so the Hub can build the tool result envelope.
// Cleanup/retention is unchanged here: existing Hub tmp maintenance covers
// only the Hub-local in-process/legacy fallback directory.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

const (
	toolOutputRunDirAttempts = 5
	// maxToolNameLen keeps the sanitized tool segment in the tmp dir name short.
	maxToolNameLen = 48

	// Bounded Node-local tool-output retention defaults. They mirror the Hub
	// [tmp] policy (7 days / 200 MiB) and add a per-agent run-dir count cap so
	// tiny but numerous results cannot grow without bound. They are pruned by
	// the Node itself on each successful write; the Hub only cleans its own
	// in-process/legacy fallback tmp dir.
	defaultToolTmpRetention = 7 * 24 * time.Hour
	defaultToolTmpMaxBytes  = 200 << 20
	defaultToolTmpMaxDirs   = 512
)

// toolTmpRetentionFromEnv parses AG_NODE_TOOL_TMP_RETENTION_DAYS (default 7;
// 0 disables age-based pruning while size/count bounds remain active).
func toolTmpRetentionFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_TOOL_TMP_RETENTION_DAYS"))
	if raw == "" {
		return defaultToolTmpRetention
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 0 {
		return defaultToolTmpRetention
	}
	return time.Duration(days) * 24 * time.Hour
}

// toolTmpMaxBytesFromEnv parses AG_NODE_TOOL_TMP_MAX_MB (default 200 MiB per
// agent; invalid/non-positive values keep the bounded default).
func toolTmpMaxBytesFromEnv() int64 {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_TOOL_TMP_MAX_MB"))
	if raw == "" {
		return defaultToolTmpMaxBytes
	}
	mb, err := strconv.Atoi(raw)
	if err != nil || mb <= 0 {
		return defaultToolTmpMaxBytes
	}
	return int64(mb) << 20
}

// toolTmpMaxDirsFromEnv parses AG_NODE_TOOL_TMP_MAX_DIRS (default 512 run
// dirs per agent; invalid/non-positive values keep the bounded default).
func toolTmpMaxDirsFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_TOOL_TMP_MAX_DIRS"))
	if raw == "" {
		return defaultToolTmpMaxDirs
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultToolTmpMaxDirs
	}
	return n
}

// handleToolOutput validates ownership/path and persists one tool-output
// frame's complete serialized JSON result in the owning agent's workspace tmp.
// The returned ack carries the node-local directory/file for the Hub's result
// envelope (never a Hub-local path).
func (e *Executor) handleToolOutput(commandID string, p nodewire.ToolOutputWrite) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	fail := func(code, msg string) nodewire.Ack {
		ack.ErrorCode = code
		ack.Error = msg
		return ack
	}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		return fail(shared.CodeBadArg, "invalid agentId")
	}
	if !e.agentOwned(agentID) {
		return fail(shared.CodeToolForbidden, "agent is not owned by this node")
	}
	if len(p.Data) == 0 {
		return fail(shared.CodeBadArg, "tool output data is required")
	}
	if p.Bytes != 0 && p.Bytes != len(p.Data) {
		return fail(shared.CodeBadArg, "tool output bytes do not match data")
	}
	if len(p.Data) > nodewire.MaxFrameBytes {
		return fail(nodewire.CodeToolOutputTooLarge, "tool output exceeds the node frame limit")
	}
	tmpDir, file, err := e.persistToolOutput(agentID, p.Tool, p.Data)
	if err != nil {
		e.log.Warn("tool output persist failed", "agentId", agentID, "commandId", commandID,
			"error", e.sanitizeError(err.Error(), ""))
		return fail(nodewire.CodeToolOutputFailed, e.sanitizeError(err.Error(), ""))
	}
	ack.TmpDir = tmpDir
	ack.File = file
	ack.Bytes = len(p.Data)
	e.log.Debug("tool output persisted to node-local tmp", "agentId", agentID,
		"commandId", commandID, "bytes", len(p.Data))
	return ack
}

// agentOwned reports whether this Node may persist data for agentID: the
// agent has Node-side lifecycle state loaded/started here, or the runtime
// manager already tracks it. Foreign/unknown agents are rejected before any
// path is derived.
func (e *Executor) agentOwned(agentID string) bool {
	e.mu.Lock()
	_, ok := e.agents[agentID]
	e.mu.Unlock()
	if ok {
		return true
	}
	if e.backend == nil {
		return false
	}
	for _, id := range e.backend.Agents() {
		if id == agentID {
			return true
		}
	}
	return false
}

// persistToolOutput atomically writes data to the agent's node-local tmp and
// returns the absolute tmp directory and file basename. Every path operation
// goes through os.Root rooted at the agent workspace: absolute paths, ".." and
// symlinks escaping the workspace are rejected by the OS-level root, and each
// tmp component is additionally required to be a real 0700 directory. The
// finished output.txt is 0600, written via a same-directory temp file + rename
// so a torn write never becomes visible.
func (e *Executor) persistToolOutput(agentID, tool, data string) (string, string, error) {
	if _, err := e.agentDir(agentID); err != nil {
		return "", "", err
	}
	// Root all access at the workspace root first, then open this agent's
	// workspace through it: a symlinked/replaced agent directory that escapes
	// the workspace root is rejected by os.Root, and a static symlink is
	// rejected up front by Lstat.
	wsRoot, err := os.OpenRoot(e.workspaceRoot)
	if err != nil {
		return "", "", fmt.Errorf("open workspace root: %w", err)
	}
	defer wsRoot.Close()
	info, err := wsRoot.Lstat(agentID)
	if err != nil {
		return "", "", fmt.Errorf("stat agent workspace: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", "", errors.New("agent workspace is not a directory")
	}
	root, err := wsRoot.OpenRoot(agentID)
	if err != nil {
		return "", "", fmt.Errorf("open agent workspace: %w", err)
	}
	defer root.Close()

	for _, rel := range []string{".agent-groups", filepath.Join(".agent-groups", "tmp")} {
		if err := ensurePrivateRootDir(root, rel); err != nil {
			return "", "", err
		}
	}

	stamp := time.Now().UTC().Format("20060102-150405")
	prefix := sanitizeToolName(tool) + "-" + stamp + "-"
	for attempt := 0; attempt < toolOutputRunDirAttempts; attempt++ {
		var buf [4]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", "", fmt.Errorf("generate tool output dir: %w", err)
		}
		runName := prefix + hex.EncodeToString(buf[:])
		runRel := filepath.Join(".agent-groups", "tmp", runName)
		if err := root.Mkdir(runRel, 0o700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", "", fmt.Errorf("create tool output dir: %w", err)
		}
		if err := root.Chmod(runRel, 0o700); err != nil {
			_ = root.RemoveAll(runRel)
			return "", "", fmt.Errorf("secure tool output dir: %w", err)
		}
		if err := writeRootFileAtomic(root, runRel, data, 0o600); err != nil {
			_ = root.RemoveAll(runRel)
			return "", "", err
		}
		// Bounded retention: prune older/smaller-limited run dirs under this
		// agent's own tmp root (never other agents or outside the workspace).
		if perr := pruneToolTmp(root, runName, e.toolTmpRetention, e.toolTmpMaxBytes, e.toolTmpMaxDirs); perr != nil {
			e.log.Warn("tool output tmp prune failed", "agentId", agentID,
				"error", e.sanitizeError(perr.Error(), ""))
		}
		return filepath.Join(root.Name(), ".agent-groups", "tmp", runName), "output.txt", nil
	}
	return "", "", errors.New("could not allocate a unique tool output directory")
}

// pruneToolTmp enforces the Node-local tool-output retention policy inside one
// agent's .agent-groups/tmp root. It is strictly path-scoped: all reads/removes
// go through the already-open agent workspace os.Root and its tmp sub-root, so
// nothing outside that tree can be touched; symlink entries are never followed
// (RemoveAll removes the link itself). The just-written keepRun directory is
// never removed by this pass; oldest other entries are evicted first until the
// age, total-byte and run-count bounds hold (a single newest result larger than
// the byte cap is retained until the next write evicts it as oldest).
func pruneToolTmp(root *os.Root, keepRun string, retention time.Duration, maxBytes int64, maxDirs int) error {
	if maxBytes <= 0 {
		maxBytes = defaultToolTmpMaxBytes
	}
	if maxDirs <= 0 {
		maxDirs = defaultToolTmpMaxDirs
	}
	tmpRoot, err := root.OpenRoot(filepath.Join(".agent-groups", "tmp"))
	if err != nil {
		return fmt.Errorf("open tmp root: %w", err)
	}
	defer tmpRoot.Close()
	dir, err := tmpRoot.Open(".")
	if err != nil {
		return fmt.Errorf("open tmp root dir: %w", err)
	}
	entries, derr := dir.ReadDir(-1)
	_ = dir.Close()
	if derr != nil {
		return fmt.Errorf("read tmp root: %w", derr)
	}

	type runEntry struct {
		name   string
		size   int64
		newest time.Time
	}
	now := time.Now()
	cutoff := now
	if retention > 0 {
		cutoff = now.Add(-retention)
	}
	remaining := make([]runEntry, 0, len(entries)+1)
	for _, ent := range entries {
		name := ent.Name()
		if name == keepRun || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			continue
		}
		size, newest, err := rootTreeStats(tmpRoot, name)
		if err != nil {
			// Entry vanished or races with the agent; the next write retries.
			continue
		}
		if retention > 0 && newest.Before(cutoff) {
			_ = tmpRoot.RemoveAll(name)
			continue
		}
		remaining = append(remaining, runEntry{name: name, size: size, newest: newest})
	}
	// Account the just-written result in the size/count budget, but never
	// evict it in the same pass.
	curSize, _, _ := rootTreeStats(tmpRoot, keepRun)
	total := curSize
	count := 1
	for _, c := range remaining {
		total += c.size
		count++
	}
	sort.Slice(remaining, func(i, j int) bool {
		if !remaining[i].newest.Equal(remaining[j].newest) {
			return remaining[i].newest.Before(remaining[j].newest)
		}
		return remaining[i].name < remaining[j].name
	})
	for i := 0; i < len(remaining) && (count > maxDirs || total > maxBytes); i++ {
		c := remaining[i]
		if err := tmpRoot.RemoveAll(c.name); err == nil {
			count--
			total -= c.size
		}
	}
	return nil
}

// rootTreeStats returns the total size and latest modification time inside rel
// (relative to root) without following symlinks: Lstat is used for every
// component so a link's target outside the root is never traversed, read or
// counted.
func rootTreeStats(root *os.Root, rel string) (int64, time.Time, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return 0, time.Time{}, err
	}
	newest := info.ModTime()
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, newest, nil
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() {
			return info.Size(), newest, nil
		}
		return 0, newest, nil
	}
	f, err := root.Open(rel)
	if err != nil {
		return 0, newest, err
	}
	entries, derr := f.ReadDir(-1)
	_ = f.Close()
	if derr != nil {
		return 0, newest, derr
	}
	var total int64
	for _, ent := range entries {
		size, mtime, err := rootTreeStats(root, filepath.Join(rel, ent.Name()))
		if err != nil {
			continue
		}
		total += size
		if mtime.After(newest) {
			newest = mtime
		}
	}
	return total, newest, nil
}

// ensurePrivateRootDir creates name (relative to root) if needed, then makes
// sure it is a real directory (never a symlink) with mode 0700.
func ensurePrivateRootDir(root *os.Root, name string) error {
	if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create %s: %w", name, err)
	}
	info, err := root.Lstat(name)
	if err != nil {
		return fmt.Errorf("stat %s: %w", name, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s must not be a symlink", name)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", name)
	}
	if err := root.Chmod(name, 0o700); err != nil {
		return fmt.Errorf("secure %s: %w", name, err)
	}
	return nil
}

// writeRootFileAtomic writes output.txt inside the fresh run dir through a
// same-dir temp file (O_EXCL, 0600), fsyncs, then renames it into place.
func writeRootFileAtomic(root *os.Root, runRel, data string, mode fs.FileMode) error {
	tmpRel := filepath.Join(runRel, ".output.txt.tmp")
	finalRel := filepath.Join(runRel, "output.txt")
	f, err := root.OpenFile(tmpRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create tool output temp file: %w", err)
	}
	written, werr := f.Write([]byte(data))
	if werr == nil && written != len(data) {
		werr = errors.New("short write")
	}
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = root.Remove(tmpRel)
		return fmt.Errorf("write tool output: %w", werr)
	}
	if err := root.Chmod(tmpRel, mode); err != nil {
		_ = root.Remove(tmpRel)
		return fmt.Errorf("secure tool output: %w", err)
	}
	if err := root.Rename(tmpRel, finalRel); err != nil {
		_ = root.Remove(tmpRel)
		return fmt.Errorf("commit tool output: %w", err)
	}
	return nil
}

// sanitizeToolName turns an arbitrary tool name into one safe directory-name
// segment: ASCII letters/digits/_/- only, trimmed of leading/trailing dashes
// and underscores, capped at maxToolNameLen, with a "tool" fallback. It never
// contains a path separator or dot, so traversal/dot names are impossible.
func sanitizeToolName(tool string) string {
	tool = strings.TrimSpace(tool)
	var b strings.Builder
	for _, r := range tool {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := strings.Trim(b.String(), "_-")
	if len(name) > maxToolNameLen {
		name = strings.TrimRight(name[:maxToolNameLen], "_-")
	}
	if name == "" {
		return "tool"
	}
	return name
}
