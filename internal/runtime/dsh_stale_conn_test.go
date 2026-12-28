package runtime

// Regression tests for global static review RT-01: a replaced DSH plugin
// connection must not tear down the new connection's state, and late frames
// from the old connection must be ignored.

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// newPipeDSHConn builds a dshConn over net.Pipe whose peer drains hub->plugin
// frames so hub writes never block on the synchronous pipe.
func newPipeDSHConn(t *testing.T) (*dshConn, net.Conn) {
	t.Helper()
	server, client := net.Pipe()
	c := newDSHConn(server)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buf := make([]byte, 4096)
		for {
			if _, err := client.Read(buf); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = client.Close()
		c.close()
		select {
		case <-drained:
		case <-time.After(time.Second):
		}
	})
	return c, client
}

// newStaleConnTestSupervisor returns a standalone DSH supervisor plus a
// non-blocking drain of its emitted events.
func newStaleConnTestSupervisor(t *testing.T, agentID string) (*agentSupervisor, *Manager) {
	t.Helper()
	m := newTestManager(t, nil)
	s := newSupervisor(m, specFor("dsh", agentID))
	return s, m
}

func drainManagerEvents(m *Manager) []Event {
	var out []Event
	for {
		select {
		case ev := <-m.events:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func hasStatusEvent(events []Event, status string) bool {
	for _, ev := range events {
		if ev.Type == EventStatus && ev.Status == status {
			return true
		}
	}
	return false
}

func hasEventType(events []Event, typ EventType) bool {
	for _, ev := range events {
		if ev.Type == typ {
			return true
		}
	}
	return false
}

// TestDSHStaleDetachKeepsNewConnectionPending: when a new connection has
// replaced the old one, the old connection's reader exiting must not emit a
// fake disconnected event or fail in-flight requests on the new connection.
func TestDSHStaleDetachKeepsNewConnectionPending(t *testing.T) {
	s, m := newStaleConnTestSupervisor(t, "ag-stale-detach")
	c1, _ := newPipeDSHConn(t)
	c2, _ := newPipeDSHConn(t)

	if drop := s.handleDSHFrame(c1, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-old"}); drop {
		t.Fatalf("first ready frame was dropped")
	}
	drainManagerEvents(m)
	if drop := s.handleDSHFrame(c2, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-new", Resumed: true}); drop {
		t.Fatalf("replacement ready frame was dropped")
	}
	drainManagerEvents(m)
	if s.getConn() != c2 {
		t.Fatalf("new connection is not active after ready handshake")
	}

	// An in-flight deliver/cancel on the new connection.
	rid, ch := s.addPending()
	s.detachConn(c1) // old reader exits after being replaced

	select {
	case rep := <-ch:
		t.Fatalf("stale detach failed new connection pending request: ok=%v err=%v", rep.ok, rep.err)
	default:
	}
	s.mu.Lock()
	_, stillPending := s.pending[rid]
	s.mu.Unlock()
	if !stillPending {
		t.Fatalf("stale detach removed the new connection's pending request from the map")
	}
	if events := drainManagerEvents(m); hasStatusEvent(events, "disconnected") {
		t.Fatalf("stale detach emitted a fake disconnected event: %+v", events)
	}
	if s.getConn() != c2 {
		t.Fatalf("stale detach cleared the new active connection")
	}

	// The new connection's deliver_result still settles the pending request.
	if drop := s.handleDSHFrame(c2, &dshFrame{
		Type: "deliver_result", RequestID: rid, OK: boolPtr(true), AppliedMode: string(ModeFollowup),
	}); drop {
		t.Fatalf("deliver_result on the current connection was dropped")
	}
	select {
	case rep := <-ch:
		if !rep.ok || rep.err != nil {
			t.Fatalf("pending reply = %+v, want ok", rep)
		}
	case <-time.After(time.Second):
		t.Fatalf("current connection deliver_result did not complete the pending request")
	}
}

// TestDSHStaleConnectionLateReadyIgnored: a ready frame from a previously
// attached connection that was already replaced must not re-attach and evict
// the live connection.
func TestDSHStaleConnectionLateReadyIgnored(t *testing.T) {
	s, m := newStaleConnTestSupervisor(t, "ag-stale-ready")
	c1, _ := newPipeDSHConn(t)
	c2, _ := newPipeDSHConn(t)

	if drop := s.handleDSHFrame(c1, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-old"}); drop {
		t.Fatalf("first ready frame was dropped")
	}
	if drop := s.handleDSHFrame(c2, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-new"}); drop {
		t.Fatalf("replacement ready frame was dropped")
	}
	drainManagerEvents(m)

	s.handleDSHFrame(c1, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-stale", Resumed: true})

	if got := s.getConn(); got != c2 {
		t.Fatalf("late ready from stale connection re-attached it (active conn changed)")
	}
	if got := s.currentSessionID(); got != "sess-new" {
		t.Fatalf("late ready from stale connection overwrote session: got %q, want sess-new", got)
	}
	if events := drainManagerEvents(m); hasStatusEvent(events, "ready") || hasStatusEvent(events, "disconnected") {
		t.Fatalf("late ready from stale connection emitted spurious events: %+v", events)
	}
}

// TestDSHStaleConnectionLateFramesIgnored: events and deliver_results from a
// replaced connection must not enter the state machine or complete pending
// requests on the current connection.
func TestDSHStaleConnectionLateFramesIgnored(t *testing.T) {
	s, m := newStaleConnTestSupervisor(t, "ag-stale-frames")
	c1, _ := newPipeDSHConn(t)
	c2, _ := newPipeDSHConn(t)

	if drop := s.handleDSHFrame(c1, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-old"}); drop {
		t.Fatalf("first ready frame was dropped")
	}
	if drop := s.handleDSHFrame(c2, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-new"}); drop {
		t.Fatalf("replacement ready frame was dropped")
	}
	drainManagerEvents(m)

	// Late event from the old connection: must not start a turn / change state.
	s.handleDSHFrame(c1, &dshFrame{Type: "event", Event: "turn.started", Data: map[string]any{"turn": 99}})
	if got := s.currentState(); got != StateIdle {
		t.Fatalf("stale event changed state to %q, want idle", got)
	}
	if events := drainManagerEvents(m); len(events) != 0 {
		t.Fatalf("stale event emitted runtime events: %+v", events)
	}

	// Late deliver_result from the old connection: must not settle the new
	// connection's pending request.
	rid, ch := s.addPending()
	s.handleDSHFrame(c1, &dshFrame{
		Type: "deliver_result", RequestID: rid, OK: boolPtr(true), AppliedMode: string(ModeFollowup),
	})
	select {
	case rep := <-ch:
		t.Fatalf("stale connection completed pending request: %+v", rep)
	default:
	}
	if drop := s.handleDSHFrame(c2, &dshFrame{
		Type: "deliver_result", RequestID: rid, OK: boolPtr(true), AppliedMode: string(ModeFollowup),
	}); drop {
		t.Fatalf("deliver_result on current connection was dropped")
	}
	select {
	case rep := <-ch:
		if !rep.ok || rep.err != nil {
			t.Fatalf("current connection reply = %+v, want ok", rep)
		}
	default:
		t.Fatalf("current connection deliver_result did not complete pending request")
	}
}

// TestDSHNewConnectionReadyReplacesOld pins the normal reconnect semantics: a
// fresh authenticated connection's ready still takes over from the old one.
func TestDSHNewConnectionReadyReplacesOld(t *testing.T) {
	s, m := newStaleConnTestSupervisor(t, "ag-replace")
	c1, _ := newPipeDSHConn(t)
	c2, _ := newPipeDSHConn(t)

	if drop := s.handleDSHFrame(c1, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-1"}); drop {
		t.Fatalf("first ready frame was dropped")
	}
	if s.getConn() != c1 {
		t.Fatalf("first connection did not attach")
	}
	events := drainManagerEvents(m)
	if !hasEventType(events, EventReady) {
		t.Fatalf("first ready emitted no ready event: %+v", events)
	}

	if drop := s.handleDSHFrame(c2, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-2", Resumed: true}); drop {
		t.Fatalf("fresh replacement ready frame was dropped")
	}
	if s.getConn() != c2 {
		t.Fatalf("fresh ready did not replace the active connection")
	}
	if got := s.currentSessionID(); got != "sess-2" {
		t.Fatalf("session after replacement = %q, want sess-2", got)
	}
	events = drainManagerEvents(m)
	if !hasStatusEvent(events, "ready") {
		t.Fatalf("reconnect ready emitted no status=ready event: %+v", events)
	}
	// The replaced connection was closed by the hub.
	c1.mu.Lock()
	closed := c1.closed
	c1.mu.Unlock()
	if !closed {
		t.Fatalf("replaced old connection was not closed")
	}
}

// TestDSHConcurrentFramesOnMultipleConnectionsRace exercises simultaneous
// frames from a stale and the current connection under -race. The stale
// connection's frames must be dropped and per-agent frame state serialized.
func TestDSHConcurrentFramesOnMultipleConnectionsRace(t *testing.T) {
	s, _ := newStaleConnTestSupervisor(t, "ag-stale-race")
	c1, _ := newPipeDSHConn(t)
	c2, _ := newPipeDSHConn(t)
	if drop := s.handleDSHFrame(c1, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-old"}); drop {
		t.Fatalf("first ready frame was dropped")
	}
	if drop := s.handleDSHFrame(c2, &dshFrame{Type: "ready", Protocol: 1, SessionID: "sess-new"}); drop {
		t.Fatalf("replacement ready frame was dropped")
	}

	staleErr := &dshFrame{Type: "event", Event: "error", Data: map[string]any{
		"code": "TURN_TIMEOUT", "message": "stale timeout", "retryable": true,
	}}
	currentErr := &dshFrame{Type: "event", Event: "error", Data: map[string]any{
		"code": "TURN_TIMEOUT", "message": "current timeout", "retryable": true,
	}}
	currentDone := &dshFrame{Type: "event", Event: "turn.finished", Data: map[string]any{
		"turn": 1, "reason": "timeout",
	}}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.handleDSHFrame(c1, staleErr)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.handleDSHFrame(c2, currentErr)
			s.handleDSHFrame(c2, currentDone)
		}
	}()
	wg.Wait()

	// Only the current connection's frames may affect the agent state; the
	// stale connection's events are dropped.
	if got := s.currentState(); got != StateIdle {
		t.Fatalf("state after concurrent frames = %q, want idle", got)
	}
}

// testDSHClient drives one hub-side handleDSHConn over net.Pipe.
type testDSHClient struct {
	conn   net.Conn
	reader *bufio.Reader
}

func startTestDSHConn(t *testing.T, m *Manager) (*testDSHClient, <-chan struct{}) {
	t.Helper()
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.handleDSHConn(server)
	}()
	c := &testDSHClient{conn: client, reader: bufio.NewReader(client)}
	t.Cleanup(func() {
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	})
	return c, done
}

func (c *testDSHClient) send(t *testing.T, frame *dshFrame) {
	t.Helper()
	data, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal %s frame: %v", frame.Type, err)
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.conn.Write(append(data, '\n')); err != nil {
		t.Fatalf("send %s frame: %v", frame.Type, err)
	}
}

func (c *testDSHClient) read(t *testing.T) *dshFrame {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := c.reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var frame dshFrame
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &frame); err != nil {
		t.Fatalf("decode frame %q: %v", line, err)
	}
	return &frame
}

func handshakeTestDSHClient(t *testing.T, c *testDSHClient, agentID, token, session string) {
	t.Helper()
	c.send(t, &dshFrame{Type: "hello", Protocol: 1, AgentID: agentID, Token: token})
	hello := c.read(t)
	if hello.Type != "hello_result" || !hello.okValue() {
		t.Fatalf("hello_result = %+v", hello)
	}
	c.send(t, &dshFrame{Type: "ready", Protocol: 1, SessionID: session})
	ready := c.read(t)
	if ready.Type != "ready_result" || !ready.okValue() {
		t.Fatalf("ready_result = %+v", ready)
	}
}

// TestDSHConnHandlerStaleReaderExitKeepsNewConnection exercises the manager's
// handleDSHConn path: after a new plugin connection takes over, the replaced
// connection's handler exits and detaches; that must not emit a fake
// disconnected event or fail requests pending on the new connection.
func TestDSHConnHandlerStaleReaderExitKeepsNewConnection(t *testing.T) {
	m := newTestManager(t, nil)
	const id = "ag-dsh-handler-stale"
	s := newSupervisor(m, specFor("dsh", id))
	m.mu.Lock()
	m.agents[id] = s
	m.mu.Unlock()
	t.Cleanup(func() { s.setState(StateStopped) })

	c1, done1 := startTestDSHConn(t, m)
	handshakeTestDSHClient(t, c1, id, s.token, "sess-old")
	eventually(t, 2*time.Second, func() bool { return s.getConn() != nil })
	first := s.getConn()

	c2, _ := startTestDSHConn(t, m)
	handshakeTestDSHClient(t, c2, id, s.token, "sess-new")
	eventually(t, 2*time.Second, func() bool {
		conn := s.getConn()
		return conn != nil && conn != first
	})
	drainManagerEvents(m)

	rid, ch := s.addPending()
	select {
	case <-done1:
	case <-time.After(2 * time.Second):
		t.Fatalf("old connection handler did not exit after being replaced")
	}
	select {
	case rep := <-ch:
		t.Fatalf("old handler exit failed new connection pending request: %+v", rep)
	default:
	}
	if events := drainManagerEvents(m); hasStatusEvent(events, "disconnected") {
		t.Fatalf("old handler exit emitted a fake disconnected event: %+v", events)
	}
	if got := s.getConn(); got == nil || got == first {
		t.Fatalf("old handler exit disturbed the new active connection")
	}

	c2.send(t, &dshFrame{Type: "deliver_result", RequestID: rid, OK: boolPtr(true), AppliedMode: string(ModeFollowup)})
	select {
	case rep := <-ch:
		if !rep.ok || rep.err != nil {
			t.Fatalf("pending reply = %+v, want ok", rep)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("deliver_result on new connection did not complete pending request")
	}
}
