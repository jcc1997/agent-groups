package app

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

const relayToolOutputCaps = `{"runtimes":[{"id":"fake","version":"in-process"}],"toolOutput":true}`
const relayLegacyCaps = `{"runtimes":[{"id":"fake","version":"in-process"}]}`

// relayHarness drives the Hub-side relay against a fake Node connection. The
// fake "node-local" workspace is a separate temp dir outside the Hub data dir
// so assertions can tell node-local paths from Hub-local tmp fallback paths.
type relayHarness struct {
	env       *appEnv
	node      shared.Node
	conn      *fakeNodeConn
	workspace string

	mu        sync.Mutex
	toolFrame []nodewire.ToolOutputWrite
}

// newRelayHarness creates a node-mode app, registers one fake node with caps,
// and installs a fake Node connection. handleToolOutput, when non-nil, can
// intercept a tool-output frame and return true if it replied itself; when nil
// the fake node writes the payload under its own workspace tmp and acks with
// the node-local tmpDir/file/bytes (the real Node behavior).
func newRelayHarness(t *testing.T, caps string, handleToolOutput func(h *relayHarness, frame nodewire.Frame, p nodewire.ToolOutputWrite) bool) *relayHarness {
	t.Helper()
	env := newNodeModeEnv(t)
	h := &relayHarness{env: env, workspace: t.TempDir(), conn: &fakeNodeConn{}}
	h.conn.onSend = func(frame nodewire.Frame) {
		if frame.Type == nodewire.TypeToolOutputWrite {
			var p nodewire.ToolOutputWrite
			if err := json.Unmarshal(frame.Payload, &p); err == nil {
				h.mu.Lock()
				h.toolFrame = append(h.toolFrame, p)
				h.mu.Unlock()
			}
			if handleToolOutput != nil && handleToolOutput(h, frame, p) {
				return
			}
			h.writeNodeLocalAndAck(frame, p)
			return
		}
		if ack, ok := autoAckNodeReply(frame); ok {
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
	}
	h.node = addTestNode(t, env, "node-relay", caps, h.conn)
	env.app.SetLocalNodeID(h.node.ID)
	return h
}

func (h *relayHarness) writeNodeLocalAndAck(frame nodewire.Frame, p nodewire.ToolOutputWrite) {
	tool := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(p.Tool)
	if tool == "" {
		tool = "tool"
	}
	dir := filepath.Join(h.workspace, p.AgentID, ".agent-groups", "tmp", tool+"-20261218-000000-deadbeef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		panic("fake node mkdir: " + err.Error())
	}
	if err := os.WriteFile(filepath.Join(dir, "output.txt"), []byte(p.Data), 0o600); err != nil {
		panic("fake node write: " + err.Error())
	}
	payload, _ := json.Marshal(nodewire.Ack{
		CommandID: frame.ID, TmpDir: dir, File: "output.txt", Bytes: len(p.Data),
	})
	h.env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
}

func (h *relayHarness) toolFrames() []nodewire.ToolOutputWrite {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]nodewire.ToolOutputWrite(nil), h.toolFrame...)
}

func relayBigData() map[string]any {
	return map[string]any{
		"path":      "big.md",
		"content":   strings.Repeat("大结果内容 line\n", 80),
		"bytes":     3200,
		"lines":     80,
		"truncated": false,
	}
}

func TestToolResultRelayPersistsToNodeLocalTmp(t *testing.T) {
	h := newRelayHarness(t, relayToolOutputCaps, nil)
	leaderID, _ := m64CreateLeader(t, h.env)
	data := relayBigData()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal data: %v", err)
	}

	got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", data)
	m, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("limitToolResult = %T, want map envelope", got)
	}
	if m["truncated"] != true || m["file"] != "output.txt" {
		t.Fatalf("envelope = %v, want truncated=true file=output.txt", m)
	}
	tmpDir, _ := m["tmpDir"].(string)
	wantPrefix := filepath.Join(h.workspace, leaderID, ".agent-groups", "tmp")
	if !strings.HasPrefix(tmpDir, wantPrefix+string(filepath.Separator)) {
		t.Fatalf("tmpDir = %q, want node-local under %q", tmpDir, wantPrefix)
	}
	if strings.HasPrefix(tmpDir, filepath.Join(h.env.dir, "tmp")) {
		t.Fatalf("tmpDir = %q leaked Hub-local tmp fallback", tmpDir)
	}
	wantLines := countContentLines(data["content"].(string))
	if wantLines != 80 {
		t.Fatalf("test fixture content lines = %d, want 80", wantLines)
	}
	if m["bytes"] != len(raw) || m["lines"] != wantLines || m["tool"] != "kb_read" {
		t.Fatalf("envelope metadata = %v (want bytes=%d lines=%d tool=kb_read)", m, len(raw), wantLines)
	}
	preview, _ := m["preview"].(string)
	if preview == "" || len(preview) > maxPreviewBytes || !utf8.ValidString(preview) || !strings.HasPrefix(string(raw), preview) {
		t.Fatalf("preview = %q (len=%d), want non-empty valid UTF-8 prefix <=%d", preview, len(preview), maxPreviewBytes)
	}
	if _, hasContent := m["content"]; hasContent {
		t.Fatalf("spilled envelope must not include inline content: %v", m)
	}
	hint, _ := m["hint"].(string)
	for _, want := range []string{"output.txt", "read/bash", "节点"} {
		if !strings.Contains(hint, want) {
			t.Fatalf("hint missing %q: %q", want, hint)
		}
	}
	for _, stale := range []string{"Hub 本机", "不可读"} {
		if strings.Contains(hint, stale) {
			t.Fatalf("hint still claims the old Hub-local/unreadable contract: %q", hint)
		}
	}

	// The fake node wrote the complete serialized result to its own workspace.
	file := filepath.Join(tmpDir, "output.txt")
	persisted, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read node-local output: %v", err)
	}
	if string(persisted) != string(raw) {
		t.Fatalf("node-local file = %d bytes, want full serialized result %d bytes", len(persisted), len(raw))
	}
	var decoded map[string]any
	if err := json.Unmarshal(persisted, &decoded); err != nil || decoded["content"] != data["content"] {
		t.Fatalf("node-local JSON does not preserve full content: err=%v content=%v", err, decoded["content"])
	}
	if _, err := os.Stat(filepath.Join(h.env.dir, "tmp")); !os.IsNotExist(err) {
		t.Fatalf("Hub-local fallback tmp dir was created in node mode: err=%v", err)
	}

	frames := h.toolFrames()
	if len(frames) != 1 {
		t.Fatalf("tool output frames = %d, want 1", len(frames))
	}
	f := frames[0]
	if f.CommandID == "" || f.AgentID != leaderID || f.Tool != "kb_read" || f.Data != string(raw) || f.Bytes != len(raw) {
		t.Fatalf("wire frame = %+v, want agent=%s tool=kb_read full data=%d bytes", f, leaderID, len(raw))
	}

	// Small results never relay: they stay inline as before.
	small := map[string]any{"path": "small.md", "content": "small inline", "truncated": false}
	gotSmall := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", small)
	if sm, ok := gotSmall.(map[string]any); !ok || sm["content"] != "small inline" || sm["truncated"] != false {
		t.Fatalf("small result = %v, want inline unchanged", gotSmall)
	}
	if len(h.toolFrames()) != 1 {
		t.Fatalf("small result triggered a relay frame: %v", h.toolFrames())
	}
}

func TestToolResultRelayFailureNeverReturnsHubLocalPath(t *testing.T) {
	big := relayBigData()
	raw, _ := json.Marshal(big)

	assertFailureEnvelope := func(t *testing.T, got any, wantCode string) map[string]any {
		t.Helper()
		m, ok := got.(map[string]any)
		if !ok {
			t.Fatalf("failure result = %T, want map envelope", got)
		}
		if m["truncated"] != true || m["error"] != wantCode || m["tool"] != "kb_read" || m["bytes"] != len(raw) {
			t.Fatalf("failure envelope = %v, want error=%s bytes=%d", m, wantCode, len(raw))
		}
		if _, hasTmp := m["tmpDir"]; hasTmp {
			t.Fatalf("failure envelope must not include a tmpDir (Hub-local path): %v", m)
		}
		if _, hasFile := m["file"]; hasFile {
			t.Fatalf("failure envelope must not include a file: %v", m)
		}
		if _, hasContent := m["content"]; hasContent {
			t.Fatalf("failure envelope must not include inline content: %v", m)
		}
		preview, _ := m["preview"].(string)
		if preview == "" || len(preview) > maxPreviewBytes || !utf8.ValidString(preview) || !strings.HasPrefix(string(raw), preview) {
			t.Fatalf("failure preview = %q (len=%d), want non-empty valid UTF-8 prefix <=%d", preview, len(preview), maxPreviewBytes)
		}
		hint, _ := m["hint"].(string)
		if !strings.Contains(hint, wantCode) || !strings.Contains(hint, "未能写入") || !strings.Contains(hint, "未返回 Hub 本地路径") {
			t.Fatalf("failure hint is not explicit about non-persistence: %q", hint)
		}
		return m
	}

	t.Run("node offline", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, nil)
		leaderID, _ := m64CreateLeader(t, h.env)
		h.env.app.UnregisterNodeConnection(h.node.ID, h.conn)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, shared.CodeNodeOffline)
		if len(h.toolFrames()) != 0 {
			t.Fatalf("offline node received tool output frames: %v", h.toolFrames())
		}
		if _, err := os.Stat(filepath.Join(h.env.dir, "tmp")); !os.IsNotExist(err) {
			t.Fatalf("offline failure wrote Hub-local fallback tmp: err=%v", err)
		}
	})

	t.Run("node ack timeout is bounded", func(t *testing.T) {
		// Accept the frame but never acknowledge it (silent/old peer behavior).
		h := newRelayHarness(t, relayToolOutputCaps, func(*relayHarness, nodewire.Frame, nodewire.ToolOutputWrite) bool {
			return true
		})
		h.env.app.broker.toolOutputAckTimeout = 70 * time.Millisecond
		leaderID, _ := m64CreateLeader(t, h.env)
		start := time.Now()
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		elapsed := time.Since(start)
		assertFailureEnvelope(t, got, "NODE_ACK_TIMEOUT")
		if elapsed < 50*time.Millisecond || elapsed > 3*time.Second {
			t.Fatalf("bounded relay wait = %s, want ~70ms and well under 3s", elapsed)
		}
		h.env.app.broker.mu.Lock()
		pending := len(h.env.app.broker.pending)
		h.env.app.broker.mu.Unlock()
		if pending != 0 {
			t.Fatalf("timed-out relay left %d pending command(s)", pending)
		}
		if _, err := os.Stat(filepath.Join(h.env.dir, "tmp")); !os.IsNotExist(err) {
			t.Fatalf("timeout failure wrote Hub-local fallback tmp: err=%v", err)
		}
	})

	t.Run("old node lacks toolOutput support", func(t *testing.T) {
		h := newRelayHarness(t, relayLegacyCaps, nil)
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, nodewire.CodeToolOutputUnsupported)
		if len(h.toolFrames()) != 0 {
			t.Fatalf("old node was sent an unsupported tool output frame: %v", h.toolFrames())
		}
		if _, err := os.Stat(filepath.Join(h.env.dir, "tmp")); !os.IsNotExist(err) {
			t.Fatalf("unsupported-node failure wrote Hub-local fallback tmp: err=%v", err)
		}
	})

	t.Run("node ack error", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, func(h *relayHarness, frame nodewire.Frame, _ nodewire.ToolOutputWrite) bool {
			payload, _ := json.Marshal(nodewire.Ack{
				CommandID: frame.ID, ErrorCode: nodewire.CodeToolOutputFailed, Error: "disk full",
			})
			h.env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			return true
		})
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, nodewire.CodeToolOutputFailed)
	})

	t.Run("node ack misses tmp path", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, func(h *relayHarness, frame nodewire.Frame, _ nodewire.ToolOutputWrite) bool {
			payload, _ := json.Marshal(nodewire.Ack{CommandID: frame.ID, Bytes: len(raw)})
			h.env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			return true
		})
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, nodewire.CodeToolOutputFailed)
	})

	t.Run("node ack returns traversal file name", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, func(h *relayHarness, frame nodewire.Frame, p nodewire.ToolOutputWrite) bool {
			payload, _ := json.Marshal(nodewire.Ack{
				CommandID: frame.ID, TmpDir: filepath.Join(h.workspace, p.AgentID, ".agent-groups", "tmp", "run"),
				File: "../escape.txt", Bytes: len(p.Data),
			})
			h.env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			return true
		})
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, nodewire.CodeToolOutputFailed)
	})

	t.Run("node ack returns absolute file name", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, func(h *relayHarness, frame nodewire.Frame, p nodewire.ToolOutputWrite) bool {
			payload, _ := json.Marshal(nodewire.Ack{
				CommandID: frame.ID, TmpDir: filepath.Join(h.workspace, p.AgentID, ".agent-groups", "tmp", "run"),
				File: "/etc/passwd", Bytes: len(p.Data),
			})
			h.env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			return true
		})
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, nodewire.CodeToolOutputFailed)
	})

	t.Run("node ack byte count mismatch", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, func(h *relayHarness, frame nodewire.Frame, p nodewire.ToolOutputWrite) bool {
			d := filepath.Join(h.workspace, p.AgentID, ".agent-groups", "tmp", "run")
			_ = os.MkdirAll(d, 0o700)
			payload, _ := json.Marshal(nodewire.Ack{
				CommandID: frame.ID, TmpDir: d, File: "output.txt", Bytes: len(p.Data) + 1,
			})
			h.env.app.HandleNodeFrame(h.node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			return true
		})
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, nodewire.CodeToolOutputFailed)
	})

	t.Run("node disconnects during relay", func(t *testing.T) {
		h := newRelayHarness(t, relayToolOutputCaps, func(h *relayHarness, _ nodewire.Frame, _ nodewire.ToolOutputWrite) bool {
			// Drop the connection after the command was sent but before any ack.
			h.env.app.UnregisterNodeConnection(h.node.ID, h.conn)
			return true
		})
		leaderID, _ := m64CreateLeader(t, h.env)
		got := h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
		assertFailureEnvelope(t, got, shared.CodeNodeOffline)
		if len(h.toolFrames()) != 1 {
			t.Fatalf("disconnect relay frames = %d, want 1 sent frame", len(h.toolFrames()))
		}
		h.env.app.broker.mu.Lock()
		pending := len(h.env.app.broker.pending)
		h.env.app.broker.mu.Unlock()
		if pending != 0 {
			t.Fatalf("disconnect relay left %d pending command(s)", pending)
		}
		if _, err := os.Stat(filepath.Join(h.env.dir, "tmp")); !os.IsNotExist(err) {
			t.Fatalf("disconnect failure wrote Hub-local fallback tmp: err=%v", err)
		}
	})
}

func TestToolResultRelayRejectsOversizedFrame(t *testing.T) {
	h := newRelayHarness(t, relayToolOutputCaps, nil)
	leaderID, _ := m64CreateLeader(t, h.env)
	// A serialized result larger than one WebSocket frame cannot be relayed.
	huge := strings.Repeat("x", nodewire.MaxFrameBytes)
	got := h.env.app.limitToolResult(context.Background(), leaderID, "room_read", huge)
	m, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("oversized result = %T, want map envelope", got)
	}
	if m["truncated"] != true || m["error"] != nodewire.CodeToolOutputTooLarge {
		t.Fatalf("oversized envelope = %v, want error=%s", m, nodewire.CodeToolOutputTooLarge)
	}
	if _, hasTmp := m["tmpDir"]; hasTmp {
		t.Fatalf("oversized result must not return tmpDir: %v", m)
	}
	if preview, _ := m["preview"].(string); preview == "" || len(preview) > maxPreviewBytes || !utf8.ValidString(preview) {
		t.Fatalf("oversized preview = %q", preview)
	}
	if len(h.toolFrames()) != 0 {
		t.Fatalf("oversized result was sent as a frame: %d frames", len(h.toolFrames()))
	}
	if _, err := os.Stat(filepath.Join(h.env.dir, "tmp")); !os.IsNotExist(err) {
		t.Fatalf("oversized failure wrote Hub-local fallback tmp: err=%v", err)
	}
}

// TestToolResultRelayStructuredLogs verifies the Hub log lines operators use
// for troubleshooting: WARN "tool output relay failed" on a failed relay and
// DEBUG "tool output relayed to node-local tmp" on success, with metadata but
// never the result content.
func TestToolResultRelayStructuredLogs(t *testing.T) {
	big := relayBigData()

	// Failure path: node offline.
	h := newRelayHarness(t, relayToolOutputCaps, nil)
	leaderID, _ := m64CreateLeader(t, h.env)
	h.env.app.UnregisterNodeConnection(h.node.ID, h.conn)
	var failLog bytes.Buffer
	h.env.app.log = slog.New(slog.NewTextHandler(&failLog, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.env.app.limitToolResult(context.Background(), leaderID, "kb_read", big)
	failText := failLog.String()
	for _, want := range []string{"level=WARN", "msg=\"tool output relay failed\"", "agentId=" + leaderID, "tool=kb_read", "error=NODE_OFFLINE", "detail="} {
		if !strings.Contains(failText, want) {
			t.Fatalf("failure log missing %q: %s", want, failText)
		}
	}
	if strings.Contains(failText, "大结果内容") {
		t.Fatalf("failure log leaked tool result content: %s", failText)
	}

	// Success path.
	h2 := newRelayHarness(t, relayToolOutputCaps, nil)
	leader2, _ := m64CreateLeader(t, h2.env)
	var okLog bytes.Buffer
	h2.env.app.log = slog.New(slog.NewTextHandler(&okLog, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h2.env.app.limitToolResult(context.Background(), leader2, "kb_read", big)
	okText := okLog.String()
	for _, want := range []string{"level=DEBUG", "msg=\"tool output relayed to node-local tmp\"", "agentId=" + leader2, "tool=kb_read", "bytes=", "lines=80"} {
		if !strings.Contains(okText, want) {
			t.Fatalf("success log missing %q: %s", want, okText)
		}
	}
	if strings.Contains(okText, "大结果内容") {
		t.Fatalf("success log leaked tool result content: %s", okText)
	}
}
