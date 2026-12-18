package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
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

	hub.send(t, startFrame("cmd_start_out", "agent-out", nodewire.AgentSpec{AgentID: "agent-out", Runtime: "fake"}))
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
