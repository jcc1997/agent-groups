package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// fakeHub is a minimal Hub-side WebSocket endpoint for RunWS tests: it reads
// node.hello, sends node.welcome, then records every frame the node sends and
// exposes helpers to send commands and wait for acks/events.
type fakeHub struct {
	t       *testing.T
	srv     *httptest.Server
	welcome nodewire.Welcome

	mu          sync.Mutex
	authHeaders []string
	hellos      []nodewire.Hello
	frames      []nodewire.Frame
	conn        *websocket.Conn

	helloCh   chan nodewire.Hello
	closedCh  chan struct{}
	closeOnce sync.Once
}

func newFakeHub(t *testing.T, welcome *nodewire.Welcome) *fakeHub {
	t.Helper()
	h := &fakeHub{
		t:        t,
		helloCh:  make(chan nodewire.Hello, 4),
		closedCh: make(chan struct{}),
	}
	if welcome != nil {
		h.welcome = *welcome
	} else {
		h.welcome = nodewire.Welcome{NodeID: "node-test", Protocol: nodewire.ProtocolVersion}
	}
	h.srv = httptest.NewServer(http.HandlerFunc(h.handle))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *fakeHub) handle(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.authHeaders = append(h.authHeaders, r.Header.Get("Authorization"))
	h.mu.Unlock()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(nodewire.MaxFrameBytes)
	defer func() {
		h.closeOnce.Do(func() { close(h.closedCh) })
		_ = conn.CloseNow()
	}()

	typ, data, err := conn.Read(context.Background())
	if err != nil || typ != websocket.MessageText {
		return
	}
	var helloFrame nodewire.Frame
	if err := json.Unmarshal(data, &helloFrame); err != nil || helloFrame.Type != nodewire.TypeNodeHello {
		return
	}
	var hello nodewire.Hello
	if err := json.Unmarshal(helloFrame.Payload, &hello); err != nil {
		return
	}
	h.mu.Lock()
	h.hellos = append(h.hellos, hello)
	h.conn = conn
	h.mu.Unlock()
	welcomePayload, _ := json.Marshal(h.welcome)
	if err := conn.Write(context.Background(), websocket.MessageText,
		mustJSON(nodewire.Frame{Type: nodewire.TypeNodeWelcome, Payload: welcomePayload})); err != nil {
		return
	}
	// Only expose the hello after node.welcome is written: callers waitHello
	// and immediately send commands on the same connection, and concurrent
	// writes on one WebSocket connection are not allowed.
	select {
	case h.helloCh <- hello:
	default:
	}
	for {
		typ, data, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var frame nodewire.Frame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		h.mu.Lock()
		h.frames = append(h.frames, frame)
		h.mu.Unlock()
	}
}

func (h *fakeHub) waitHello(t *testing.T) nodewire.Hello {
	t.Helper()
	select {
	case hello := <-h.helloCh:
		return hello
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for node.hello")
		return nodewire.Hello{}
	}
}

func (h *fakeHub) authHeader() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.authHeaders) == 0 {
		return ""
	}
	return h.authHeaders[0]
}

func (h *fakeHub) send(t *testing.T, frame nodewire.Frame) {
	t.Helper()
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn == nil {
		t.Fatal("fake hub: no node connection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, mustJSON(frame)); err != nil {
		t.Fatalf("fake hub write %s: %v", frame.Type, err)
	}
}

func (h *fakeHub) waitFrame(t *testing.T, timeout time.Duration, what string, pred func(nodewire.Frame) bool) nodewire.Frame {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		h.mu.Lock()
		frames := append([]nodewire.Frame(nil), h.frames...)
		h.mu.Unlock()
		for _, frame := range frames {
			if pred(frame) {
				return frame
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s (saw %d frames): %s", what, len(frames), summarizeFrames(frames))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// summarizeFrames renders a compact per-frame diagnostic for waitFrame
// timeouts: type/id/epoch plus a truncated payload (enough to see event types
// and heartbeat digest fields) without changing any assertion semantics.
func summarizeFrames(frames []nodewire.Frame) string {
	if len(frames) == 0 {
		return "[]"
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range frames {
		if i > 0 {
			b.WriteString(", ")
		}
		payload := string(f.Payload)
		if len(payload) > 500 {
			payload = payload[:500] + "..."
		}
		fmt.Fprintf(&b, "{type:%s id:%s epoch:%s payload:%s}", f.Type, f.ID, f.Epoch, payload)
	}
	b.WriteByte(']')
	return b.String()
}

func (h *fakeHub) waitAck(t *testing.T, commandID string) nodewire.Ack {
	t.Helper()
	frame := h.waitFrame(t, 10*time.Second, "ack "+commandID, func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeAck {
			return false
		}
		var ack nodewire.Ack
		if json.Unmarshal(f.Payload, &ack) != nil {
			return false
		}
		return ack.CommandID == commandID || (ack.CommandID == "" && f.ID == commandID)
	})
	if frame.ID != commandID {
		t.Fatalf("ack frame id = %q, want %q", frame.ID, commandID)
	}
	var ack nodewire.Ack
	if err := json.Unmarshal(frame.Payload, &ack); err != nil {
		t.Fatalf("decode ack %s: %v", commandID, err)
	}
	return ack
}

func (h *fakeHub) waitEvent(t *testing.T, what string, pred func(nodewire.AgentEvent) bool) nodewire.AgentEvent {
	t.Helper()
	var out nodewire.AgentEvent
	h.waitFrame(t, 10*time.Second, what, func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeEvent {
			return false
		}
		var ev nodewire.AgentEvent
		if json.Unmarshal(f.Payload, &ev) != nil {
			return false
		}
		if pred(ev) {
			out = ev
			return true
		}
		return false
	})
	return out
}

func (h *fakeHub) hasAckFor(commandID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, f := range h.frames {
		if f.Type != nodewire.TypeNodeAck {
			continue
		}
		var ack nodewire.Ack
		if json.Unmarshal(f.Payload, &ack) == nil && ack.CommandID == commandID {
			return true
		}
	}
	return false
}

// latestSnapshot returns the newest node.agent.snapshot frame recorded by the
// fake hub (full snapshots are authoritative, so the newest one wins).
func (h *fakeHub) latestSnapshot() (nodewire.Snapshot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := len(h.frames) - 1; i >= 0; i-- {
		if h.frames[i].Type != nodewire.TypeNodeSnapshot {
			continue
		}
		var snap nodewire.Snapshot
		if err := json.Unmarshal(h.frames[i].Payload, &snap); err != nil {
			continue
		}
		return snap, true
	}
	return nodewire.Snapshot{}, false
}

func (h *fakeHub) waitClosed(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-h.closedCh:
	case <-time.After(timeout):
		t.Fatal("timed out waiting for the node websocket to close")
	}
}

func TestRunWSStartDeliverEventsRevoke(t *testing.T) {
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	exec, root := newExecutorForTest(t)
	hub := newFakeHub(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	cfg := Config{HubURL: hub.srv.URL, NodeID: "node-1", Name: "test-node", Token: "node-token"}
	go func() { runErr <- NewClient(hub.srv.URL).RunWS(ctx, cfg, exec) }()

	hello := hub.waitHello(t)
	if hello.Protocol != nodewire.ProtocolVersion {
		t.Fatalf("hello.Protocol = %d, want %d", hello.Protocol, nodewire.ProtocolVersion)
	}
	if hello.Version != Version {
		t.Fatalf("hello.Version = %q, want %q", hello.Version, Version)
	}
	if got := hub.authHeader(); got != "Bearer node-token" {
		t.Fatalf("Authorization header = %q, want Bearer node-token", got)
	}
	var caps struct {
		Runtimes []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		} `json:"runtimes"`
	}
	if err := json.Unmarshal(hello.Capabilities, &caps); err != nil {
		t.Fatalf("hello capabilities invalid: %v (%s)", err, hello.Capabilities)
	}
	fakeOK := false
	for _, rt := range caps.Runtimes {
		if rt.ID == "fake" && rt.Version == "in-process" {
			fakeOK = true
		}
	}
	if !fakeOK {
		t.Fatalf("hello capabilities missing fake runtime: %s", hello.Capabilities)
	}

	// A start payload larger than coder/websocket's default 32KB read limit
	// must pass: Node calls conn.SetReadLimit(nodewire.MaxFrameBytes).
	bigPrompt := strings.Repeat("system-prompt-line\n", 6000) // ~114KB
	spec := nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:      "leader-ws",
			Runtime:      "fake",
			Role:         "leader",
			SystemPrompt: bigPrompt,
		},
	}
	hub.send(t, startFrame("cmd_start_ws", "leader-ws", spec))
	ack := hub.waitAck(t, "cmd_start_ws")
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("start ack error: %+v", ack)
	}
	if ack.SessionID != "fake-leader-ws" {
		t.Fatalf("start ack SessionID = %q, want fake-leader-ws", ack.SessionID)
	}
	if info, err := os.Stat(filepath.Join(root, "leader-ws")); err != nil || !info.IsDir() {
		t.Fatalf("workspace dir not created on node: %v", err)
	}

	ready := hub.waitEvent(t, "ready event", func(ev nodewire.AgentEvent) bool {
		return ev.AgentID == "leader-ws" && ev.Type == nodewire.EventReady
	})
	if ready.SessionID != "fake-leader-ws" {
		t.Fatalf("ready event SessionID = %q, want fake-leader-ws", ready.SessionID)
	}

	deliver := nodewire.AgentDeliver{
		CommandID: "dlv_ws_1", DeliveryID: "dlv_ws_1", AgentID: "leader-ws",
		Text: "ping over ws", Mode: "followup",
		Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	}
	hub.send(t, nodewire.Frame{ID: "dlv_ws_1", Type: nodewire.TypeAgentDeliver, Payload: mustJSON(deliver)})
	dack := hub.waitAck(t, "dlv_ws_1")
	if dack.ErrorCode != "" || dack.Error != "" {
		t.Fatalf("deliver ack error: %+v", dack)
	}
	if dack.AppliedMode != "followup" || dack.DeliveryID != "dlv_ws_1" {
		t.Fatalf("deliver ack = %+v", dack)
	}

	started := hub.waitEvent(t, "turn.started event", func(ev nodewire.AgentEvent) bool {
		return ev.AgentID == "leader-ws" && ev.Type == nodewire.EventTurnStarted
	})
	if started.Traceparent != deliver.Traceparent {
		t.Fatalf("turn.started traceparent = %q, want %q", started.Traceparent, deliver.Traceparent)
	}
	finished := hub.waitEvent(t, "turn.finished event", func(ev nodewire.AgentEvent) bool {
		return ev.AgentID == "leader-ws" && ev.Type == nodewire.EventTurnFinished
	})
	if finished.Traceparent != deliver.Traceparent {
		t.Fatalf("turn.finished traceparent = %q, want %q", finished.Traceparent, deliver.Traceparent)
	}
	if finished.SessionID != "fake-leader-ws" {
		t.Fatalf("turn.finished SessionID = %q, want fake-leader-ws", finished.SessionID)
	}

	// Unknown agent deliver -> AGENT_NOT_RUNNING ack.
	hub.send(t, deliverFrame("dlv_ws_ghost", "ghost", "hi", "followup", 0))
	ghost := hub.waitAck(t, "dlv_ws_ghost")
	if ghost.ErrorCode != shared.CodeAgentNotRunning {
		t.Fatalf("ghost deliver ErrorCode = %q, want %q", ghost.ErrorCode, shared.CodeAgentNotRunning)
	}

	// hub.node.revoked: RunWS stops agents, closes the socket and returns
	// ErrNodeRevoked so cmd stops reconnecting.
	hub.send(t, nodewire.Frame{Type: nodewire.TypeNodeRevoked, Payload: mustJSON(nodewire.NodeRevoked{Reason: "test revoke"})})
	select {
	case err := <-runErr:
		if !errors.Is(err, ErrNodeRevoked) {
			t.Fatalf("RunWS after revoke = %v, want ErrNodeRevoked", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("RunWS did not return after hub.node.revoked")
	}
	hub.waitClosed(t, 5*time.Second)

	state, err := exec.backend.State("leader-ws")
	if err != nil || state != runtime.StateStopped {
		t.Fatalf("agent state after revoke = %q (err=%v), want stopped", state, err)
	}
}

func TestRunWSProtocolMismatch(t *testing.T) {
	cases := []struct {
		name    string
		welcome nodewire.Welcome
	}{
		{"wrong-protocol", nodewire.Welcome{NodeID: "n", Protocol: nodewire.ProtocolVersion + 1}},
		{"welcome-error", nodewire.Welcome{NodeID: "n", Protocol: nodewire.ProtocolVersion, Error: shared.CodeProtocolMismatch}},
		{"missing-protocol", nodewire.Welcome{NodeID: "n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec, _ := newExecutorForTest(t)
			welcome := tc.welcome
			hub := newFakeHub(t, &welcome)
			err := NewClient(hub.srv.URL).RunWS(context.Background(),
				Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok"}, exec)
			if !errors.Is(err, ErrProtocolMismatch) {
				t.Fatalf("RunWS error = %v, want ErrProtocolMismatch", err)
			}
			hub.waitClosed(t, 5*time.Second)
		})
	}
}

func TestRunWSAuthRejected(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("rejected"))
		}))
		exec, _ := newExecutorForTest(t)
		err := NewClient(srv.URL).RunWS(context.Background(),
			Config{HubURL: srv.URL, NodeID: "n", Token: "bad-token"}, exec)
		srv.Close()
		if !errors.Is(err, ErrAuthRejected) {
			t.Fatalf("HTTP %d: RunWS error = %v, want ErrAuthRejected", status, err)
		}
	}
}

func TestRunWSContextCancel(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()
	hub.waitHello(t)
	// Let RunWS consume node.welcome and enter its read loop.
	time.Sleep(100 * time.Millisecond)

	start := time.Now()
	cancel()
	select {
	case err := <-runErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWS after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunWS did not return after context cancel")
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("RunWS shutdown took %s", elapsed)
	}
	hub.waitClosed(t, 5*time.Second)
}

// TestRunWSDoesNotBlockReadLoopOnSlowSpawn proves a blocked Spawn for one
// agent neither stalls the WebSocket read loop nor other agents' commands.
func TestRunWSDoesNotBlockReadLoopOnSlowSpawn(t *testing.T) {
	stub := newStubBackend()
	spawnStarted := make(chan struct{}, 1)
	spawnRelease := make(chan struct{})
	stub.spawnHook = func(ctx context.Context, spec runtime.AgentSpec) error {
		if spec.AgentID == "slow-agent" {
			spawnStarted <- struct{}{}
			select {
			case <-spawnRelease:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()
	hub.waitHello(t)

	hub.send(t, startFrame("cmd_slow", "slow-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "slow-agent",
			Runtime: "fake",
		},
	}))
	select {
	case <-spawnStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("slow agent Spawn never started")
	}

	// Spawn is blocked, yet the read loop must accept and process the next
	// command for a different agent promptly.
	hub.send(t, startFrame("cmd_fast", "fast-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "fast-agent",
			Runtime: "fake",
		},
	}))
	fast := hub.waitAck(t, "cmd_fast")
	if fast.ErrorCode != "" || fast.SessionID != "sess-fast-agent" {
		t.Fatalf("fast agent ack = %+v", fast)
	}
	if fast.RuntimeVersion != "stub-runtime-1" {
		t.Fatalf("fast agent RuntimeVersion = %q, want stub-runtime-1", fast.RuntimeVersion)
	}

	// Deliveries for the fast agent also succeed while slow Spawn is blocked.
	hub.send(t, deliverFrame("dlv_fast_1", "fast-agent", "hello fast", "followup", 0))
	dack := hub.waitAck(t, "dlv_fast_1")
	if dack.ErrorCode != "" || dack.AppliedMode != "followup" {
		t.Fatalf("fast deliver ack = %+v", dack)
	}
	if hub.hasAckFor("cmd_slow") {
		t.Fatal("slow start acked while its Spawn was still blocked")
	}

	close(spawnRelease)
	slow := hub.waitAck(t, "cmd_slow")
	if slow.ErrorCode != "" || slow.SessionID != "sess-slow-agent" {
		t.Fatalf("slow agent ack = %+v", slow)
	}

	cancel()
	select {
	case err := <-runErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWS after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}

// TestRunWSDecodesAckMatchesFrameID checks the wire rule: ack payload CommandID
// equals the received frame.ID and Ack frame.ID.
func TestRunWSDecodesAckMatchesFrameID(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()
	hub.waitHello(t)

	// Frame id differs from payload commandId: the ack CommandID must be the
	// frame id (per wire contract), and the payload commandId is preserved in
	// the done cache only as a fallback.
	payload := mustJSON(nodewire.AgentStop{CommandID: "inner-cmd", AgentID: "nobody"})
	hub.send(t, nodewire.Frame{ID: "frame-id-1", Type: nodewire.TypeAgentStop, Payload: payload})
	ack := hub.waitAck(t, "frame-id-1")
	if ack.ErrorCode != "" {
		t.Fatalf("stop unknown agent ack error = %+v", ack)
	}

	cancel()
	<-runErr
}
