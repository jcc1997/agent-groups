package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
)

// newToolOutputExecutor builds a bare Executor (no runtime manager needed for
// file persistence) and marks the given agents as owned/known to this Node.
func newToolOutputExecutor(t *testing.T, agentIDs ...string) (*Executor, string) {
	t.Helper()
	root := t.TempDir()
	exec := newExecutor(nil, root, t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })
	exec.mu.Lock()
	for _, id := range agentIDs {
		exec.agents[id] = &agentRuntimeState{}
	}
	exec.mu.Unlock()
	return exec, root
}

func toolOutputFrame(agentID, tool, data string, bytesField int) nodewire.Frame {
	return toolOutputFrameID("cmd_tool_output", agentID, tool, data, bytesField)
}

func toolOutputFrameID(cmdID, agentID, tool, data string, bytesField int) nodewire.Frame {
	payload, _ := json.Marshal(nodewire.ToolOutputWrite{
		CommandID: cmdID, AgentID: agentID, Tool: tool, Data: data, Bytes: bytesField,
	})
	return nodewire.Frame{ID: cmdID, Type: nodewire.TypeToolOutputWrite, Payload: payload}
}

func TestExecutorToolOutputWritesNodeLocalTmp(t *testing.T) {
	exec, root := newToolOutputExecutor(t, "agent-kb")
	agentDir := filepath.Join(root, "agent-kb")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent workspace: %v", err)
	}
	data := `{"path":"big.md","content":"` + strings.Repeat("x", 3000) + `","truncated":false}`

	ack := dispatchAck(t, exec, toolOutputFrame("agent-kb", "kb_read", data, len(data)))
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("tool output ack error: %+v", ack)
	}
	tmpRoot := filepath.Join(agentDir, ".agent-groups", "tmp")
	if !strings.HasPrefix(ack.TmpDir, tmpRoot+string(filepath.Separator)) {
		t.Fatalf("tmpDir = %q, want under %q", ack.TmpDir, tmpRoot)
	}
	runName := filepath.Base(ack.TmpDir)
	if !regexp.MustCompile(`^kb_read-\d{8}-\d{6}-[0-9a-f]{8}$`).MatchString(runName) {
		t.Fatalf("tmp dir name = %q, want kb_read-<UTCstamp>-<rand>", runName)
	}
	if ack.File != "output.txt" || ack.Bytes != len(data) {
		t.Fatalf("ack file/bytes = %q/%d, want output.txt/%d", ack.File, ack.Bytes, len(data))
	}
	file := filepath.Join(ack.TmpDir, ack.File)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read persisted output: %v", err)
	}
	if string(raw) != data {
		t.Fatalf("persisted bytes differ from full serialized result (%d vs %d bytes)", len(raw), len(data))
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("output file mode = %v err=%v, want 0600", info.Mode().Perm(), err)
	}
	for _, dir := range []string{filepath.Join(agentDir, ".agent-groups"), tmpRoot, ack.TmpDir} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("tmp dir %s info=%v err=%v, want 0700 directory", dir, info, err)
		}
	}
	// The atomic temp file was renamed into place; only output.txt remains.
	entries, err := os.ReadDir(ack.TmpDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "output.txt" {
		t.Fatalf("run dir entries = %v err=%v, want only output.txt", entries, err)
	}
}

func TestExecutorToolOutputSanitizesToolName(t *testing.T) {
	exec, root := newToolOutputExecutor(t, "agent-tool")
	agentDir := filepath.Join(root, "agent-tool")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent workspace: %v", err)
	}
	data := `{"ok":true}`
	ack := dispatchAck(t, exec, toolOutputFrame("agent-tool", "../../evil; tool name", data, len(data)))
	if ack.ErrorCode != "" {
		t.Fatalf("sanitized tool output ack error: %+v", ack)
	}
	runName := filepath.Base(ack.TmpDir)
	if strings.ContainsAny(runName, `/\`) || strings.Contains(runName, "..") {
		t.Fatalf("tool name leaked into tmp dir name: %q", runName)
	}
	if !strings.HasPrefix(runName, "evil__tool_name-") {
		t.Fatalf("tmp dir name = %q, want sanitized evil__tool_name prefix", runName)
	}
	wantRoot := filepath.Join(agentDir, ".agent-groups", "tmp")
	if !strings.HasPrefix(ack.TmpDir, wantRoot+string(filepath.Separator)) {
		t.Fatalf("tmpDir = %q, want under %q", ack.TmpDir, wantRoot)
	}
	// Empty tool names fall back to "tool" and never produce an empty/dot dir.
	ack2 := dispatchAck(t, exec, toolOutputFrameID("cmd_empty_tool_name", "agent-tool", "", data, len(data)))
	if ack2.ErrorCode != "" || !strings.HasPrefix(filepath.Base(ack2.TmpDir), "tool-") {
		t.Fatalf("empty tool name ack = %+v, want tool-<stamp>-<rand>", ack2)
	}
}

func TestExecutorToolOutputRejectsUnownedUnsafeAndMalformed(t *testing.T) {
	exec, root := newToolOutputExecutor(t, "owner")
	if err := os.MkdirAll(filepath.Join(root, "owner"), 0o700); err != nil {
		t.Fatalf("mkdir owner workspace: %v", err)
	}

	// Unknown/foreign agent: rejected before any path is derived.
	foreign := dispatchAck(t, exec, toolOutputFrame("ghost", "kb_read", `{"x":1}`, 0))
	if foreign.ErrorCode != shared.CodeToolForbidden {
		t.Fatalf("foreign agent ack = %+v, want %s", foreign, shared.CodeToolForbidden)
	}
	if _, err := os.Stat(filepath.Join(root, "ghost")); !os.IsNotExist(err) {
		t.Fatalf("foreign agent workspace was created/accessed: err=%v", err)
	}

	// Path traversal in agentId is rejected before ownership/queueing.
	traversal := dispatchAck(t, exec, toolOutputFrame("../escape", "kb_read", `{"x":1}`, 0))
	if traversal.ErrorCode != shared.CodeBadArg {
		t.Fatalf("traversal agent ack = %+v, want %s", traversal, shared.CodeBadArg)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape")); !os.IsNotExist(err) {
		t.Fatalf("traversal agent escaped the workspace root: err=%v", err)
	}

	// Empty data / byte mismatch are rejected for an owned agent.
	empty := dispatchAck(t, exec, toolOutputFrame("owner", "kb_read", "", 0))
	if empty.ErrorCode != shared.CodeBadArg {
		t.Fatalf("empty data ack = %+v, want %s", empty, shared.CodeBadArg)
	}
	mismatch := dispatchAck(t, exec, toolOutputFrame("owner", "kb_read", `{"x":1}`, 99))
	if mismatch.ErrorCode != shared.CodeBadArg {
		t.Fatalf("bytes mismatch ack = %+v, want %s", mismatch, shared.CodeBadArg)
	}

	// Malformed payload is acknowledged immediately without touching disk.
	ch := make(chan nodewire.Ack, 1)
	exec.Dispatch(nodewire.Frame{ID: "cmd_bad_tool_output", Type: nodewire.TypeToolOutputWrite, Payload: []byte("{not json")}, replyTo(ch))
	bad := waitAckCh(t, ch, "malformed tool.output.write")
	if bad.ErrorCode != shared.CodeBadArg || bad.TmpDir != "" || bad.File != "" {
		t.Fatalf("malformed ack = %+v, want BAD_ARG without tmp path", bad)
	}

	// None of the rejected requests created tmp files for the owner.
	if _, err := os.Stat(filepath.Join(root, "owner", ".agent-groups")); !os.IsNotExist(err) {
		t.Fatalf("rejected requests created owner tmp dir: err=%v", err)
	}
}

func TestExecutorToolOutputRejectsSymlinkEscape(t *testing.T) {
	data := `{"ok":true}`

	t.Run("agent workspace symlink", func(t *testing.T) {
		exec, root := newToolOutputExecutor(t, "agent-link")
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(root, "agent-link")); err != nil {
			t.Fatalf("symlink workspace: %v", err)
		}
		ack := dispatchAck(t, exec, toolOutputFrame("agent-link", "kb_read", data, len(data)))
		if ack.ErrorCode == "" || ack.TmpDir != "" || ack.File != "" {
			t.Fatalf("symlinked workspace ack = %+v, want failure without tmp path", ack)
		}
		assertEmptyDir(t, outside)
	})

	t.Run(".agent-groups symlink", func(t *testing.T) {
		exec, root := newToolOutputExecutor(t, "agent-ag")
		agentDir := filepath.Join(root, "agent-ag")
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			t.Fatalf("mkdir agent workspace: %v", err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(agentDir, ".agent-groups")); err != nil {
			t.Fatalf("symlink .agent-groups: %v", err)
		}
		ack := dispatchAck(t, exec, toolOutputFrame("agent-ag", "kb_read", data, len(data)))
		if ack.ErrorCode != nodewire.CodeToolOutputFailed || ack.TmpDir != "" {
			t.Fatalf("symlinked .agent-groups ack = %+v, want %s without tmp path", ack, nodewire.CodeToolOutputFailed)
		}
		assertEmptyDir(t, outside)
	})

	t.Run("tmp symlink", func(t *testing.T) {
		exec, root := newToolOutputExecutor(t, "agent-tmp")
		agentDir := filepath.Join(root, "agent-tmp")
		agDir := filepath.Join(agentDir, ".agent-groups")
		if err := os.MkdirAll(agDir, 0o700); err != nil {
			t.Fatalf("mkdir .agent-groups: %v", err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(agDir, "tmp")); err != nil {
			t.Fatalf("symlink tmp: %v", err)
		}
		ack := dispatchAck(t, exec, toolOutputFrame("agent-tmp", "kb_read", data, len(data)))
		if ack.ErrorCode != nodewire.CodeToolOutputFailed || ack.TmpDir != "" {
			t.Fatalf("symlinked tmp ack = %+v, want %s without tmp path", ack, nodewire.CodeToolOutputFailed)
		}
		assertEmptyDir(t, outside)
	})
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("symlink escape wrote outside the workspace: %v", entries)
	}
}

func TestCapabilitiesAdvertisesToolOutput(t *testing.T) {
	var caps struct {
		Runtimes   []json.RawMessage `json:"runtimes"`
		ToolOutput bool              `json:"toolOutput"`
	}
	if err := json.Unmarshal(Capabilities(context.Background()), &caps); err != nil {
		t.Fatalf("capabilities JSON invalid: %v", err)
	}
	if !caps.ToolOutput {
		t.Fatalf("node capabilities do not advertise toolOutput: %+v", caps)
	}
}

// writeRetentionRun creates one existing tool-output run dir under an agent's
// tmp root with a chosen file content and age (both file and dir mtimes).
func writeRetentionRun(t *testing.T, agentDir, name, content string, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(agentDir, ".agent-groups", "tmp", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir run %s: %v", name, err)
	}
	file := filepath.Join(dir, "output.txt")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatalf("write run %s: %v", name, err)
	}
	ts := time.Now().Add(-age)
	if err := os.Chtimes(file, ts, ts); err != nil {
		t.Fatalf("chtimes file %s: %v", name, err)
	}
	if err := os.Chtimes(dir, ts, ts); err != nil {
		t.Fatalf("chtimes dir %s: %v", name, err)
	}
	return dir
}

func TestToolTmpRetentionAgeSizeCount(t *testing.T) {
	t.Run("age", func(t *testing.T) {
		exec, root := newToolOutputExecutor(t, "agent-age")
		agentDir := filepath.Join(root, "agent-age")
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			t.Fatalf("mkdir agent: %v", err)
		}
		exec.toolTmpRetention = 7 * 24 * time.Hour
		oldDir := writeRetentionRun(t, agentDir, "kb_read-old", "old", 8*24*time.Hour)
		recentDir := writeRetentionRun(t, agentDir, "kb_read-recent", "recent", 1*time.Hour)
		data := `{"ok":true}`
		ack := dispatchAck(t, exec, toolOutputFrame("agent-age", "kb_read", data, len(data)))
		if ack.ErrorCode != "" {
			t.Fatalf("write ack error: %+v", ack)
		}
		if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
			t.Fatalf("expired run dir was not pruned: err=%v", err)
		}
		if _, err := os.Stat(recentDir); err != nil {
			t.Fatalf("recent run dir was pruned: %v", err)
		}
		if _, err := os.Stat(ack.TmpDir); err != nil {
			t.Fatalf("current run dir missing after prune: %v", err)
		}
		entries, _ := os.ReadDir(filepath.Join(agentDir, ".agent-groups", "tmp"))
		if len(entries) != 2 {
			t.Fatalf("remaining run dirs = %d, want 2 (recent + current)", len(entries))
		}
	})

	t.Run("size cap evicts oldest", func(t *testing.T) {
		exec, root := newToolOutputExecutor(t, "agent-size")
		agentDir := filepath.Join(root, "agent-size")
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			t.Fatalf("mkdir agent: %v", err)
		}
		oldA := writeRetentionRun(t, agentDir, "a-oldest", strings.Repeat("a", 80), 3*time.Hour)
		oldB := writeRetentionRun(t, agentDir, "b-older", strings.Repeat("b", 80), 2*time.Hour)
		data := strings.Repeat("n", 20)
		exec.toolTmpMaxBytes = int64(len(data) + 80 + 50) // current 20 + oldB 80 <= 150; oldA pushes to 180
		exec.toolTmpRetention = 30 * 24 * time.Hour
		ack := dispatchAck(t, exec, toolOutputFrame("agent-size", "room_read", data, len(data)))
		if ack.ErrorCode != "" {
			t.Fatalf("write ack error: %+v", ack)
		}
		if _, err := os.Stat(oldA); !os.IsNotExist(err) {
			t.Fatalf("oldest run dir not evicted by size cap: err=%v", err)
		}
		if _, err := os.Stat(oldB); err != nil {
			t.Fatalf("newer retained run dir was evicted: %v", err)
		}
		if _, err := os.Stat(ack.TmpDir); err != nil {
			t.Fatalf("current run dir missing after size prune: %v", err)
		}
		var total int64
		entries, _ := os.ReadDir(filepath.Join(agentDir, ".agent-groups", "tmp"))
		for _, ent := range entries {
			size, _, err := rootTreeStatsForTest(filepath.Join(agentDir, ".agent-groups", "tmp"), ent.Name())
			if err != nil {
				t.Fatalf("stat retained entry: %v", err)
			}
			total += size
		}
		if total > exec.toolTmpMaxBytes || len(entries) != 2 {
			t.Fatalf("retained size=%d entries=%d, want <=%d and 2", total, len(entries), exec.toolTmpMaxBytes)
		}
	})

	t.Run("run count cap evicts oldest", func(t *testing.T) {
		exec, root := newToolOutputExecutor(t, "agent-count")
		agentDir := filepath.Join(root, "agent-count")
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			t.Fatalf("mkdir agent: %v", err)
		}
		oldA := writeRetentionRun(t, agentDir, "a-oldest", "a", 3*time.Hour)
		oldB := writeRetentionRun(t, agentDir, "b-older", "b", 2*time.Hour)
		oldC := writeRetentionRun(t, agentDir, "c-old", "c", 1*time.Hour)
		exec.toolTmpMaxDirs = 2
		exec.toolTmpRetention = 30 * 24 * time.Hour
		data := `{"ok":true}`
		ack := dispatchAck(t, exec, toolOutputFrame("agent-count", "kb_read", data, len(data)))
		if ack.ErrorCode != "" {
			t.Fatalf("write ack error: %+v", ack)
		}
		for _, gone := range []string{oldA, oldB} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatalf("old run dir %s not evicted by count cap: err=%v", gone, err)
			}
		}
		for _, kept := range []string{oldC, ack.TmpDir} {
			if _, err := os.Stat(kept); err != nil {
				t.Fatalf("retained run dir %s missing: %v", kept, err)
			}
		}
		entries, _ := os.ReadDir(filepath.Join(agentDir, ".agent-groups", "tmp"))
		if len(entries) != 2 {
			t.Fatalf("remaining run dirs = %d, want 2", len(entries))
		}
	})
}

func rootTreeStatsForTest(tmpDir, name string) (int64, time.Time, error) {
	var total int64
	var newest time.Time
	err := filepath.WalkDir(filepath.Join(tmpDir, name), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		total += info.Size()
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return total, newest, err
}

func TestToolTmpRetentionScopedAndSymlinkSafe(t *testing.T) {
	exec, root := newToolOutputExecutor(t, "agent-scope")
	agentDir := filepath.Join(root, "agent-scope")
	otherDir := filepath.Join(root, "agent-other")
	for _, d := range []string{agentDir, otherDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	// Same-agent old run: eligible. Other agent's old run and a non-tmp file in
	// the same workspace: must never be touched by this agent's prune.
	ownOld := writeRetentionRun(t, agentDir, "own-old", "old", 10*24*time.Hour)
	otherOld := writeRetentionRun(t, otherDir, "other-old", "other", 10*24*time.Hour)
	readme := filepath.Join(agentDir, "README.md")
	if err := os.WriteFile(readme, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	oldTime := time.Now().Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(readme, oldTime, oldTime)

	// A symlink placed inside this agent's tmp pointing at an outside directory
	// must be removed as a link (or ignored), never followed/deleted through.
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("keep-outside"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}
	tmproot := filepath.Join(agentDir, ".agent-groups", "tmp")
	evil := filepath.Join(tmproot, "evil-link")
	if err := os.Symlink(outside, evil); err != nil {
		t.Fatalf("symlink outside dir: %v", err)
	}

	exec.toolTmpRetention = 7 * 24 * time.Hour
	exec.toolTmpMaxDirs = 1 // current result only; every other tmp entry is evicted
	data := `{"ok":true}`
	ack := dispatchAck(t, exec, toolOutputFrame("agent-scope", "kb_read", data, len(data)))
	if ack.ErrorCode != "" {
		t.Fatalf("write ack error: %+v", ack)
	}
	if _, err := os.Lstat(ownOld); !os.IsNotExist(err) {
		t.Fatalf("own expired run dir not pruned: err=%v", err)
	}
	if _, err := os.Lstat(evil); !os.IsNotExist(err) {
		t.Fatalf("symlink entry not pruned as a link: err=%v", err)
	}
	if _, err := os.Stat(otherOld); err != nil {
		t.Fatalf("other agent's tmp run was touched by this agent's prune: %v", err)
	}
	if body, err := os.ReadFile(readme); err != nil || string(body) != "keep" {
		t.Fatalf("non-tmp workspace file was touched: body=%q err=%v", body, err)
	}
	if body, err := os.ReadFile(secret); err != nil || string(body) != "keep-outside" {
		t.Fatalf("symlink target outside workspace was followed/deleted: body=%q err=%v", body, err)
	}
	if _, err := os.Stat(ack.TmpDir); err != nil {
		t.Fatalf("current run dir missing: %v", err)
	}
	entries, _ := os.ReadDir(tmproot)
	if len(entries) != 1 || entries[0].Name() != filepath.Base(ack.TmpDir) {
		t.Fatalf("remaining tmp entries = %v, want only current run dir", entries)
	}
}

func TestToolTmpRetentionEnvParsing(t *testing.T) {
	t.Setenv("AG_NODE_TOOL_TMP_RETENTION_DAYS", "")
	t.Setenv("AG_NODE_TOOL_TMP_MAX_MB", "")
	t.Setenv("AG_NODE_TOOL_TMP_MAX_DIRS", "")
	if toolTmpRetentionFromEnv() != defaultToolTmpRetention ||
		toolTmpMaxBytesFromEnv() != defaultToolTmpMaxBytes ||
		toolTmpMaxDirsFromEnv() != defaultToolTmpMaxDirs {
		t.Fatalf("empty env should keep bounded defaults")
	}
	t.Setenv("AG_NODE_TOOL_TMP_RETENTION_DAYS", "3")
	t.Setenv("AG_NODE_TOOL_TMP_MAX_MB", "5")
	t.Setenv("AG_NODE_TOOL_TMP_MAX_DIRS", "7")
	if toolTmpRetentionFromEnv() != 72*time.Hour || toolTmpMaxBytesFromEnv() != 5<<20 || toolTmpMaxDirsFromEnv() != 7 {
		t.Fatalf("valid env overrides = %s/%d/%d", toolTmpRetentionFromEnv(), toolTmpMaxBytesFromEnv(), toolTmpMaxDirsFromEnv())
	}
	t.Setenv("AG_NODE_TOOL_TMP_RETENTION_DAYS", "0")
	if toolTmpRetentionFromEnv() != 0 {
		t.Fatalf("retention 0 should disable age pruning, got %s", toolTmpRetentionFromEnv())
	}
	// Invalid/non-positive values must not disable the size/count bounds.
	t.Setenv("AG_NODE_TOOL_TMP_RETENTION_DAYS", "bad")
	t.Setenv("AG_NODE_TOOL_TMP_MAX_MB", "0")
	t.Setenv("AG_NODE_TOOL_TMP_MAX_DIRS", "-1")
	if toolTmpRetentionFromEnv() != defaultToolTmpRetention ||
		toolTmpMaxBytesFromEnv() != defaultToolTmpMaxBytes ||
		toolTmpMaxDirsFromEnv() != defaultToolTmpMaxDirs {
		t.Fatalf("invalid env should fall back to bounded defaults")
	}
}

// TestExecutorToolOutputNotBlockedByAgentQueue reproduces the deadlock where a
// synchronous agent turn (a blocking deliver job on the per-agent FIFO worker)
// triggers a tool-output write and waits for its ack: the write must be
// acknowledged promptly (well under the Hub's 10s node timeout) while the
// blocking job is still running, and only then can the job finish.
func TestExecutorToolOutputNotBlockedByAgentQueue(t *testing.T) {
	exec, root := newToolOutputExecutor(t, "agent-busy")
	agentDir := filepath.Join(root, "agent-busy")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent workspace: %v", err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	blockedAck := make(chan nodewire.Ack, 1)
	exec.enqueue("agent-busy", "cmd_blocking_turn", replyTo(blockedAck), func(ctx context.Context) nodewire.Ack {
		close(started)
		<-release
		return nodewire.Ack{CommandID: "cmd_blocking_turn"}
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("blocking agent job did not start")
	}

	data := `{"path":"big.md","content":"` + strings.Repeat("y", 3000) + `","truncated":false}`
	ch := make(chan nodewire.Ack, 1)
	begin := time.Now()
	exec.Dispatch(toolOutputFrame("agent-busy", "kb_read", data, len(data)), replyTo(ch))
	var ack nodewire.Ack
	select {
	case ack = <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("tool.output.write ack blocked behind the agent queue job (waited 2s)")
	}
	elapsed := time.Since(begin)
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("tool output ack error: %+v", ack)
	}
	if ack.Bytes != len(data) || ack.File != "output.txt" ||
		!strings.HasPrefix(ack.TmpDir, filepath.Join(agentDir, ".agent-groups", "tmp")+string(filepath.Separator)) {
		t.Fatalf("tool output ack = %+v, want tmpDir under agent tmp with output.txt/%d bytes", ack, len(data))
	}
	raw, err := os.ReadFile(filepath.Join(ack.TmpDir, ack.File))
	if err != nil || string(raw) != data {
		t.Fatalf("persisted output mismatch: %d bytes err=%v, want %d bytes", len(raw), err, len(data))
	}
	// The blocking job must still be running when the tool output completed.
	select {
	case early := <-blockedAck:
		t.Fatalf("blocking agent job finished before the tool output was acknowledged: %+v", early)
	default:
	}
	if elapsed > 2*time.Second {
		t.Fatalf("tool output ack took %s, want prompt ack while the agent job is blocked", elapsed)
	}

	unblock()
	select {
	case ack := <-blockedAck:
		if ack.ErrorCode != "" || ack.Error != "" {
			t.Fatalf("blocking job ack error: %+v", ack)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocking agent job did not finish after release")
	}
}

// TestExecutorToolOutputConcurrentWrites checks that parallel tool-output
// writes (each with its own prune pass) serialize cleanly: every ack succeeds
// and every persisted file is intact and still present after pruning.
func TestExecutorToolOutputConcurrentWrites(t *testing.T) {
	exec, root := newToolOutputExecutor(t, "agent-parallel")
	agentDir := filepath.Join(root, "agent-parallel")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent workspace: %v", err)
	}
	const n = 8
	acks := make([]nodewire.Ack, n)
	chans := make([]chan nodewire.Ack, n)
	for i := 0; i < n; i++ {
		i := i
		chans[i] = make(chan nodewire.Ack, 1)
		data := `{"idx":` + strconv.Itoa(i) + `,"content":"` + strings.Repeat("z", 1024+i) + `"}`
		frame := toolOutputFrameID("cmd_parallel_"+strconv.Itoa(i), "agent-parallel", "kb_read", data, len(data))
		go func() {
			exec.Dispatch(frame, replyTo(chans[i]))
		}()
	}
	for i := 0; i < n; i++ {
		select {
		case acks[i] = <-chans[i]:
		case <-time.After(10 * time.Second):
			t.Fatalf("concurrent tool output ack %d timed out", i)
		}
	}
	for i, ack := range acks {
		if ack.ErrorCode != "" || ack.Error != "" {
			t.Fatalf("concurrent ack %d error: %+v", i, ack)
		}
		want := `{"idx":` + strconv.Itoa(i) + `,"content":"` + strings.Repeat("z", 1024+i) + `"}`
		raw, err := os.ReadFile(filepath.Join(ack.TmpDir, ack.File))
		if err != nil || string(raw) != want {
			t.Fatalf("concurrent file %d mismatch: %d bytes err=%v, want %d bytes", i, len(raw), err, len(want))
		}
	}
	entries, err := os.ReadDir(filepath.Join(agentDir, ".agent-groups", "tmp"))
	if err != nil || len(entries) < n {
		t.Fatalf("tmp run dirs = %d err=%v, want at least %d", len(entries), err, n)
	}
}

// TestRunWSToolOutputWriteReachesExecutor routes a tool-output frame through
// the real RunWS read loop (nodewire.TypeToolOutputWrite must be dispatched,
// not ignored) and checks the node-local ack/file. A foreign agent frame over
// the same socket is answered with a forbidden ack and writes nothing.
func TestRunWSToolOutputWriteReachesExecutor(t *testing.T) {
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	exec, root := newExecutorForTest(t)
	hub := newFakeHub(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	cfg := Config{HubURL: hub.srv.URL, NodeID: "node-out", Name: "test-node", Token: "node-token"}
	go func() { runErr <- NewClient(hub.srv.URL).RunWS(ctx, cfg, exec) }()
	hub.waitHello(t)

	hub.send(t, startFrame("cmd_start_out", "agent-out", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-out",
			Runtime: "fake",
		},
	}))
	if ack := hub.waitAck(t, "cmd_start_out"); ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("start over ws failed: %+v", ack)
	}

	data := `{"path":"big.md","content":"` + strings.Repeat("over-ws-content ", 80) + `","truncated":false}`
	payload, _ := json.Marshal(nodewire.ToolOutputWrite{
		CommandID: "cmd_out_ws", AgentID: "agent-out", Tool: "kb_read", Data: data, Bytes: len(data),
	})
	hub.send(t, nodewire.Frame{ID: "cmd_out_ws", Type: nodewire.TypeToolOutputWrite, Payload: payload})
	outAck := hub.waitAck(t, "cmd_out_ws")
	if outAck.ErrorCode != "" || outAck.Error != "" {
		t.Fatalf("tool output over ws ack error: %+v", outAck)
	}
	wantRoot := filepath.Join(root, "agent-out", ".agent-groups", "tmp")
	if !strings.HasPrefix(outAck.TmpDir, wantRoot+string(filepath.Separator)) ||
		outAck.File != "output.txt" || outAck.Bytes != len(data) {
		t.Fatalf("tool output over ws ack = %+v, want %s/output.txt bytes=%d", outAck, wantRoot, len(data))
	}
	persisted, err := os.ReadFile(filepath.Join(outAck.TmpDir, "output.txt"))
	if err != nil || string(persisted) != data {
		t.Fatalf("tool output over ws file = %d bytes err=%v, want full %d-byte JSON", len(persisted), err, len(data))
	}

	foreignPayload, _ := json.Marshal(nodewire.ToolOutputWrite{
		CommandID: "cmd_out_foreign", AgentID: "ghost", Tool: "kb_read", Data: data, Bytes: len(data),
	})
	hub.send(t, nodewire.Frame{ID: "cmd_out_foreign", Type: nodewire.TypeToolOutputWrite, Payload: foreignPayload})
	foreignAck := hub.waitAck(t, "cmd_out_foreign")
	if foreignAck.ErrorCode != shared.CodeToolForbidden || foreignAck.TmpDir != "" || foreignAck.File != "" {
		t.Fatalf("foreign tool output over ws ack = %+v, want %s without tmp path", foreignAck, shared.CodeToolForbidden)
	}
	if _, err := os.Stat(filepath.Join(root, "ghost")); !os.IsNotExist(err) {
		t.Fatalf("foreign tool output over ws created/accessed a workspace: err=%v", err)
	}

	cancel()
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}
