package node

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// newExecutorForTest builds an Executor with the real runtime.Manager (fake
// runtime) and an isolated workspace root + DSH host home.
func newExecutorForTest(t *testing.T) (*Executor, string) {
	t.Helper()
	t.Setenv("AG_DSH_HOST_HOME", t.TempDir())
	t.Setenv("DSH_HOME", t.TempDir())
	root := t.TempDir()
	exec, err := NewExecutor(t.TempDir(), root, "test-version", testLogger())
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}
	t.Cleanup(func() { _ = exec.Close() })
	return exec, root
}

type eventLog struct {
	mu     sync.Mutex
	events []runtime.Event
}

func collectExecutorEvents(e *Executor) *eventLog {
	log := &eventLog{}
	go func() {
		for ev := range e.Events() {
			log.mu.Lock()
			log.events = append(log.events, ev)
			log.mu.Unlock()
		}
	}()
	return log
}

func (l *eventLog) all() []runtime.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]runtime.Event(nil), l.events...)
}

func (l *eventLog) count(pred func(runtime.Event) bool) int {
	n := 0
	for _, ev := range l.all() {
		if pred(ev) {
			n++
		}
	}
	return n
}

func startFrame(cmdID, agentID string, spec nodewire.AgentSpec) nodewire.Frame {
	payload, _ := json.Marshal(nodewire.AgentStart{CommandID: cmdID, AgentID: agentID, Spec: spec})
	return nodewire.Frame{ID: cmdID, Type: nodewire.TypeAgentStart, Payload: payload}
}

func deliverFrame(deliveryID, agentID, text, mode string, seq int64) nodewire.Frame {
	return nodewire.Frame{
		ID:   deliveryID,
		Type: nodewire.TypeAgentDeliver,
		Payload: mustJSON(nodewire.AgentDeliver{
			CommandID: deliveryID, DeliveryID: deliveryID, AgentID: agentID,
			Seq: seq, Text: text, Mode: mode,
		}),
	}
}

func stopFrame(cmdID, agentID string) nodewire.Frame {
	return nodewire.Frame{
		ID: cmdID, Type: nodewire.TypeAgentStop,
		Payload: mustJSON(nodewire.AgentStop{CommandID: cmdID, AgentID: agentID}),
	}
}

func cancelFrame(cmdID, agentID string) nodewire.Frame {
	return nodewire.Frame{
		ID: cmdID, Type: nodewire.TypeAgentCancel,
		Payload: mustJSON(nodewire.AgentCancel{CommandID: cmdID, AgentID: agentID}),
	}
}

func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func replyTo(ch chan nodewire.Ack) ReplyFunc {
	return func(f nodewire.Frame) error {
		var ack nodewire.Ack
		if err := json.Unmarshal(f.Payload, &ack); err != nil {
			return err
		}
		select {
		case ch <- ack:
		default:
		}
		return nil
	}
}

func waitAckCh(t *testing.T, ch <-chan nodewire.Ack, what string) nodewire.Ack {
	t.Helper()
	select {
	case ack := <-ch:
		return ack
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for ack: %s", what)
		return nodewire.Ack{}
	}
}

func dispatchAck(t *testing.T, e *Executor, frame nodewire.Frame) nodewire.Ack {
	t.Helper()
	ch := make(chan nodewire.Ack, 1)
	e.Dispatch(frame, replyTo(ch))
	return waitAckCh(t, ch, frame.Type+" "+frame.ID)
}

// mcpStub is a minimal Hub MCP endpoint used by the fake runtime's room_say.
type mcpStub struct {
	server *httptest.Server

	mu       sync.Mutex
	roomSays []string
}

func newMCPStub(t *testing.T) *mcpStub {
	t.Helper()
	stub := &mcpStub{}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := json.RawMessage(`{}`)
		switch req.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"stub"}}`)
		case "tools/call":
			var call struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &call)
			switch call.Name {
			case "whoami":
				result = json.RawMessage(`{"content":[{"type":"text","text":"{\"directRoomId\":\"room-stub\"}"}]}`)
			case "room_say":
				text, _ := mcpStubRoomSayContent(call.Arguments)
				stub.mu.Lock()
				stub.roomSays = append(stub.roomSays, text)
				stub.mu.Unlock()
				result = json.RawMessage(`{"content":[{"type":"text","text":"{}"}]}`)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

// mcpStubRoomSayContent extracts the text of a room_say call's content array
// (single-message shorthand or the messages[0] form).
func mcpStubRoomSayContent(args map[string]any) (string, bool) {
	content, _ := args["content"].([]any)
	if len(content) == 0 {
		if msgs, _ := args["messages"].([]any); len(msgs) > 0 {
			if first, _ := msgs[0].(map[string]any); first != nil {
				content, _ = first["content"].([]any)
			}
		}
	}
	if len(content) == 0 {
		return "", false
	}
	text, _ := content[0].(string)
	return text, text != ""
}

func (m *mcpStub) says() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.roomSays...)
}

func TestExecutorStartDeliverStopLifecycle(t *testing.T) {
	exec, root := newExecutorForTest(t)
	mcp := newMCPStub(t)
	events := collectExecutorEvents(exec)

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:      "leader-one",
			Runtime:      "fake",
			MCPURL:       mcp.server.URL,
			Role:         "leader",
			SystemPrompt: "test prompt",
			Guidance:     "keep going",
			Branch:       "feature/m6",
			Skills:       []nodewire.Skill{{ID: "s1", Title: "Skill 1", Content: "body"}},
		},
		Token: "agent-token-secret",
	}
	ack := dispatchAck(t, exec, startFrame("cmd_start_1", "leader-one", spec))
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("start ack error: %+v", ack)
	}
	if ack.CommandID != "cmd_start_1" {
		t.Fatalf("start ack CommandID = %q, want cmd_start_1", ack.CommandID)
	}
	if ack.SessionID != "fake-leader-one" {
		t.Fatalf("start ack SessionID = %q, want fake-leader-one", ack.SessionID)
	}

	dir := filepath.Join(root, "leader-one")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("workspace dir %s missing: %v", dir, err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("workspace dir mode = %o, want 700", got)
	}

	waitFor(t, 5*time.Second, "ready event", func() bool {
		return events.count(func(ev runtime.Event) bool {
			return ev.Type == runtime.EventReady && ev.AgentID == "leader-one"
		}) == 1
	})
	ready := events.all()[0]
	if ready.SessionID != "fake-leader-one" {
		t.Fatalf("ready event SessionID = %q, want fake-leader-one", ready.SessionID)
	}

	// Deliver -> fake runtime turn, ack AppliedMode, fake reply via MCP.
	deliver := nodewire.AgentDeliver{
		CommandID: "dlv_1", DeliveryID: "dlv_1", AgentID: "leader-one",
		Text: "hello node", Mode: "followup",
		Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	}
	dack := dispatchAck(t, exec, nodewire.Frame{ID: "dlv_1", Type: nodewire.TypeAgentDeliver, Payload: mustJSON(deliver)})
	if dack.ErrorCode != "" || dack.Error != "" {
		t.Fatalf("deliver ack error: %+v", dack)
	}
	if dack.AppliedMode != "followup" {
		t.Fatalf("deliver ack AppliedMode = %q, want followup", dack.AppliedMode)
	}
	if dack.CommandID != "dlv_1" || dack.DeliveryID != "dlv_1" {
		t.Fatalf("deliver ack ids = %q/%q, want dlv_1", dack.CommandID, dack.DeliveryID)
	}
	waitFor(t, 5*time.Second, "turn.finished event", func() bool {
		return events.count(func(ev runtime.Event) bool {
			return ev.Type == runtime.EventTurnFinished && ev.AgentID == "leader-one"
		}) == 1
	})
	if says := mcp.says(); len(says) != 1 || says[0] != "收到: hello node" {
		t.Fatalf("fake room_say calls = %v, want [收到: hello node]", says)
	}
	var finished runtime.Event
	for _, ev := range events.all() {
		if ev.Type == runtime.EventTurnFinished {
			finished = ev
		}
	}
	if finished.Traceparent != deliver.Traceparent {
		t.Fatalf("turn.finished traceparent = %q, want %q", finished.Traceparent, deliver.Traceparent)
	}

	// Duplicate delivery command id: same ack, no second turn / room_say.
	dup := dispatchAck(t, exec, nodewire.Frame{ID: "dlv_1", Type: nodewire.TypeAgentDeliver, Payload: mustJSON(deliver)})
	if dup.ErrorCode != "" || dup.AppliedMode != "followup" {
		t.Fatalf("duplicate deliver ack = %+v", dup)
	}
	if len(mcp.says()) != 1 {
		t.Fatalf("duplicate delivery executed twice: room_say calls = %v", mcp.says())
	}
	if got := events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventTurnStarted }); got != 1 {
		t.Fatalf("duplicate delivery produced %d turn.started events, want 1", got)
	}

	// Duplicate start command id is idempotent (same session, no new ready).
	dupStart := dispatchAck(t, exec, startFrame("cmd_start_1", "leader-one", spec))
	if dupStart.ErrorCode != "" || dupStart.SessionID != "fake-leader-one" {
		t.Fatalf("duplicate start ack = %+v", dupStart)
	}
	if got := events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventReady }); got != 1 {
		t.Fatalf("duplicate start produced %d ready events, want 1", got)
	}

	// A fresh start command id reuses the alive runtime.
	again := dispatchAck(t, exec, startFrame("cmd_start_2", "leader-one", spec))
	if again.ErrorCode != "" || again.SessionID != "fake-leader-one" {
		t.Fatalf("re-start ack = %+v", again)
	}
	if got := events.count(func(ev runtime.Event) bool { return ev.Type == runtime.EventReady }); got != 1 {
		t.Fatalf("re-start produced %d ready events, want 1", got)
	}

	// Snapshot reports the live agent and its session.
	snaps := exec.Snapshot()
	if len(snaps) != 1 || snaps[0].AgentID != "leader-one" || snaps[0].SessionID != "fake-leader-one" {
		t.Fatalf("snapshot = %+v", snaps)
	}

	// Unknown agent deliver -> AGENT_NOT_RUNNING.
	ghost := dispatchAck(t, exec, deliverFrame("dlv_ghost", "ghost", "hi", "followup", 0))
	if ghost.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("unknown deliver ErrorCode = %q, want %q", ghost.ErrorCode, shared.CodeAgentNotRunning)
	}

	// Stop ack, then delivery is rejected as AGENT_NOT_RUNNING.
	stopAck := dispatchAck(t, exec, stopFrame("cmd_stop_1", "leader-one"))
	if stopAck.ErrorCode != "" || stopAck.Error != "" {
		t.Fatalf("stop ack error: %+v", stopAck)
	}
	afterStop := dispatchAck(t, exec, deliverFrame("dlv_after_stop", "leader-one", "too late", "followup", 0))
	if afterStop.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("deliver after stop ErrorCode = %q, want %q", afterStop.ErrorCode, shared.CodeAgentNotRunning)
	}

	// Cancel on the stopped agent: fake cancel is a no-op, ack succeeds.
	cancelAck := dispatchAck(t, exec, cancelFrame("cmd_cancel_1", "leader-one"))
	if cancelAck.ErrorCode != "" {
		t.Fatalf("cancel ack error: %+v", cancelAck)
	}
}

func TestExecutorStartRejectsUnsafeAgentID(t *testing.T) {
	exec, root := newExecutorForTest(t)
	for i, bad := range []string{"../escape", "a/b", `a\b`, ".hidden", "bad id", ""} {
		cmdID := fmt.Sprintf("cmd_bad_%d", i)
		ack := dispatchAck(t, exec, startFrame(cmdID, bad, nodewire.AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: bad,
				Runtime: "fake",
			},
		}))
		if ack.ErrorCode != shared.CodeBadArg {
			t.Fatalf("agentID %q: ErrorCode = %q, want %q (ack=%+v)", bad, ack.ErrorCode, shared.CodeBadArg, ack)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape")); err == nil {
		t.Fatalf("unsafe agent id escaped the workspace root")
	}
	// Mismatched AgentStart.AgentID and Spec.AgentID is rejected.
	ack := dispatchAck(t, exec, startFrame("cmd_mismatch", "agent-a", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-b",
			Runtime: "fake",
		},
	}))
	if ack.ErrorCode != shared.CodeBadArg {
		t.Fatalf("mismatched ids ErrorCode = %q, want %q", ack.ErrorCode, shared.CodeBadArg)
	}
}

func TestExecutorRejectsMalformedFrames(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	cases := []struct {
		name string
		typ  string
	}{
		{"start", nodewire.TypeAgentStart},
		{"deliver", nodewire.TypeAgentDeliver},
		{"stop", nodewire.TypeAgentStop},
		{"cancel", nodewire.TypeAgentCancel},
	}
	for _, tc := range cases {
		ch := make(chan nodewire.Ack, 1)
		exec.Dispatch(nodewire.Frame{ID: "cmd_bad_json", Type: tc.typ, Payload: []byte("{not json")}, replyTo(ch))
		ack := waitAckCh(t, ch, tc.name)
		if ack.CommandID != "cmd_bad_json" || ack.ErrorCode != shared.CodeBadArg {
			t.Fatalf("%s malformed ack = %+v", tc.name, ack)
		}
	}
	// Unknown frame types are ignored without replying.
	ch := make(chan nodewire.Ack, 1)
	exec.Dispatch(nodewire.Frame{ID: "x", Type: "hub.unknown"}, replyTo(ch))
	select {
	case ack := <-ch:
		t.Fatalf("unknown frame unexpectedly acked: %+v", ack)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestExecutorDeliverValidation(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	// Start a valid agent.
	if ack := dispatchAck(t, exec, startFrame("cmd_start_v", "agent-v", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-v",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	// Empty text and unknown mode are rejected without calling the runtime.
	empty := dispatchAck(t, exec, deliverFrame("dlv_empty", "agent-v", "", "followup", 0))
	if empty.ErrorCode != shared.CodeBadArg {
		t.Fatalf("empty text ErrorCode = %q, want %q", empty.ErrorCode, shared.CodeBadArg)
	}
	badMode := dispatchAck(t, exec, deliverFrame("dlv_badmode", "agent-v", "hi", "interrupt", 0))
	if badMode.ErrorCode != runtime.CodeUnsupportedMode {
		t.Fatalf("bad mode ErrorCode = %q, want %q", badMode.ErrorCode, runtime.CodeUnsupportedMode)
	}
	// Empty mode defaults to followup.
	ok := dispatchAck(t, exec, deliverFrame("dlv_nomode", "agent-v", "hi", "", 0))
	if ok.ErrorCode != "" || ok.AppliedMode != "followup" {
		t.Fatalf("empty mode ack = %+v, want applied followup", ok)
	}
}

func TestExecutorDSHConfigFallback(t *testing.T) {
	exec, root := newExecutorForTest(t)
	token := "dsh-token-secret"

	// No local DSH default -> RUNTIME_CONFIG_REQUIRED before any spawn attempt.
	ack := dispatchAck(t, exec, startFrame("cmd_dsh_missing", "dsh-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "dsh-agent",
			Runtime: "dsh",
		},
		Token: token,
	}))
	if ack.ErrorCode != shared.CodeRuntimeConfigRequired {
		t.Fatalf("missing DSH config ErrorCode = %q, want %q (ack=%+v)", ack.ErrorCode, shared.CodeRuntimeConfigRequired, ack)
	}
	if ack.Error == "" {
		t.Fatalf("missing DSH config ack error is empty")
	}
	if strings.Contains(ack.Error, token) {
		t.Fatalf("ack error leaked the agent token: %q", ack.Error)
	}
	if _, err := os.Stat(filepath.Join(root, "dsh-agent")); err == nil {
		t.Fatalf("workspace should not be created when DSH config is missing")
	}

	// Local DSH default model/provider fills missing fields (helper level: no
	// real dsh spawn is attempted here).
	home := t.TempDir()
	profile := filepath.Join(home, "profiles", "web")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	patch := "- id: agent-default-model\n  config:\n    provider: opencode-go\n    model: deepseek-v4.1-flash\n"
	if err := os.WriteFile(filepath.Join(profile, "cordis.patch.yml"), []byte(patch), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AG_DSH_HOST_HOME", home)
	t.Setenv("AG_DSH_PROFILE", "web")

	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "dsh-agent",
			Runtime: "dsh",
		},
		Token: token,
	}
	rspec, code, err := exec.runtimeSpec(spec)
	if err != nil {
		t.Fatalf("runtimeSpec with local DSH defaults: code=%q err=%v", code, err)
	}
	if code != "" {
		t.Fatalf("runtimeSpec code = %q, want empty", code)
	}
	if rspec.Model != "deepseek-v4.1-flash" || rspec.Provider != "opencode-go" {
		t.Fatalf("DSH fallback not applied: model=%q provider=%q", rspec.Model, rspec.Provider)
	}
	if rspec.WorktreePath != "" {
		t.Fatalf("WorktreePath = %q, want empty", rspec.WorktreePath)
	}
}

func TestExecutorRuntimeSpecExplicitRebuild(t *testing.T) {
	root := t.TempDir()
	exec := newExecutor(nil, root, t.TempDir(), "test-version", testLogger())
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:          "agent-map",
			Runtime:          "fake",
			Model:            "m1",
			Provider:         "p1",
			SessionID:        "sess-prev",
			PermissionMode:   "workspace-write",
			MCPURL:           "http://127.0.0.1:1/mcp",
			TokenEnv:         "MY_AGENT_TOKEN",
			Role:             "niuma",
			LeaderID:         "leader-1",
			RoleTemplate:     "dev-niuma",
			ProjectID:        "proj-1",
			MaxNiuma:         4,
			Branch:           "feat/x",
			SystemPrompt:     "system prompt",
			Skills:           []nodewire.Skill{{ID: "s1", Title: "T", Description: "D", Content: "C"}},
			SkillMode:        "prompt",
			Guidance:         "guidance",
			TurnTimeoutMs:    45000,
			FollowupQueueMax: 7,
		},
		Token: "tok-map",
	}
	rspec, code, err := exec.runtimeSpec(spec)
	if err != nil || code != "" {
		t.Fatalf("runtimeSpec: code=%q err=%v", code, err)
	}
	wantDir := filepath.Join(root, "agent-map")
	if rspec.Cwd != wantDir {
		t.Fatalf("Cwd = %q, want %q", rspec.Cwd, wantDir)
	}
	if rspec.WorktreePath != "" {
		t.Fatalf("WorktreePath = %q, want empty", rspec.WorktreePath)
	}
	if len(rspec.Env) != 1 || rspec.Env["MY_AGENT_TOKEN"] != "tok-map" {
		t.Fatalf("Env = %v, want only MY_AGENT_TOKEN->tok-map", rspec.Env)
	}
	if rspec.TokenEnv != "MY_AGENT_TOKEN" {
		t.Fatalf("TokenEnv = %q", rspec.TokenEnv)
	}
	if rspec.Model != "m1" || rspec.Provider != "p1" || rspec.SessionID != "sess-prev" ||
		rspec.PermissionMode != "workspace-write" || rspec.MCPURL != "http://127.0.0.1:1/mcp" ||
		rspec.Role != "niuma" || rspec.LeaderID != "leader-1" || rspec.RoleTemplate != "dev-niuma" ||
		rspec.ProjectID != "proj-1" || rspec.MaxNiuma != 4 || rspec.Branch != "feat/x" ||
		rspec.SystemPrompt != "system prompt" || rspec.SkillMode != "prompt" ||
		rspec.Guidance != "guidance" || rspec.TurnTimeoutMs != 45000 || rspec.FollowupQueueMax != 7 {
		t.Fatalf("runtime spec field mapping mismatch: %+v", rspec)
	}
	if len(rspec.Skills) != 1 || rspec.Skills[0].ID != "s1" || rspec.Skills[0].Content != "C" {
		t.Fatalf("Skills = %+v", rspec.Skills)
	}
	if info, err := os.Stat(wantDir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("workspace dir = %v, err=%v", info, err)
	}

	// TokenEnv defaults to AG_AGENT_TOKEN.
	spec.TokenEnv = ""
	spec.Token = "tok-default"
	rspec, _, err = exec.runtimeSpec(spec)
	if err != nil {
		t.Fatalf("runtimeSpec default token env: %v", err)
	}
	if rspec.TokenEnv != "AG_AGENT_TOKEN" || rspec.Env["AG_AGENT_TOKEN"] != "tok-default" {
		t.Fatalf("default token env mapping = %q / %v", rspec.TokenEnv, rspec.Env)
	}

	// The wire DTO itself must not grow Hub-local fields.
	raw := string(mustJSON(spec))
	for _, forbidden := range []string{`"cwd"`, `"worktreePath"`, `"env"`} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("nodewire.AgentSpec unexpectedly serializes %s: %s", forbidden, raw)
		}
	}
}

func TestExecutorSanitizesAckError(t *testing.T) {
	root := t.TempDir()
	dataDir := t.TempDir()
	exec := newExecutor(nil, root, dataDir, "test-version", testLogger())
	token := "aga_supersecrettoken"
	msg := fmt.Sprintf("spawn failed: %s/agent-x/bin missing at %s/agents/agent-x; token=%s; bearer aga_othertoken123", root, dataDir, token)
	got := exec.sanitizeError(msg, token)
	for _, leaked := range []string{token, "aga_othertoken123", root, dataDir} {
		if strings.Contains(got, leaked) {
			t.Fatalf("sanitizeError leaked %q: %q", leaked, got)
		}
	}
	if !strings.Contains(got, "<workspace>") || !strings.Contains(got, "<node-data>") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("sanitizeError did not redact as expected: %q", got)
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("sanitizeError kept newlines: %q", got)
	}
}

func TestExecutorSnapshotAndClose(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	if ack := dispatchAck(t, exec, startFrame("cmd_snap", "agent-snap", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-snap",
			Runtime: "fake",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start failed: %+v", ack)
	}
	snaps := exec.Snapshot()
	if len(snaps) != 1 {
		t.Fatalf("snapshot len = %d, want 1", len(snaps))
	}
	if snaps[0].AgentID != "agent-snap" || snaps[0].SessionID != "fake-agent-snap" || snaps[0].Status == "" {
		t.Fatalf("snapshot = %+v", snaps[0])
	}
	if err := exec.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := exec.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	// Dispatch after Close gets a STOPPED ack rather than panicking.
	ch := make(chan nodewire.Ack, 1)
	exec.Dispatch(startFrame("cmd_after_close", "agent-snap2", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-snap2",
			Runtime: "fake",
		},
	}), replyTo(ch))
	ack := waitAckCh(t, ch, "ack after close")
	if ack.ErrorCode != runtime.CodeStopped {
		t.Fatalf("ack after close = %+v, want STOPPED", ack)
	}
}

func TestAckCacheFIFOEviction(t *testing.T) {
	cache := newAckCache(3)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("cmd-%d", i)
		cache.put(id, nodewire.Ack{CommandID: id})
	}
	if _, ok := cache.get("cmd-0"); ok {
		t.Fatalf("oldest ack was not evicted")
	}
	for i := 1; i <= 3; i++ {
		if ack, ok := cache.get(fmt.Sprintf("cmd-%d", i)); !ok || ack.CommandID != fmt.Sprintf("cmd-%d", i) {
			t.Fatalf("cmd-%d not cached", i)
		}
	}
	cache.put("cmd-3", nodewire.Ack{CommandID: "cmd-3", Error: "updated"})
	if ack, _ := cache.get("cmd-3"); ack.Error != "updated" {
		t.Fatalf("cached ack was not updated: %+v", ack)
	}
}

func TestValidateAgentID(t *testing.T) {
	for _, ok := range []string{"a", "leader-1", "unable-significance", "Agent_1.2", strings.Repeat("a", 128)} {
		if err := validateAgentID(ok); err != nil {
			t.Fatalf("validateAgentID(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "../x", "a/b", `a\b`, ".dot", "a b", "a\x00b", strings.Repeat("a", 129)} {
		if err := validateAgentID(bad); err == nil {
			t.Fatalf("validateAgentID(%q) = nil, want error", bad)
		}
	}
}
