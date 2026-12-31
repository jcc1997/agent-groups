package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// newNodeModeEnv builds an app env that runs in M6.3 node mode (no injected
// in-process runtime): app.Deps.Runtime stays nil so the hub-side nodeBroker is
// installed. Existing fakeRuntime tests keep their injected mode.
func newNodeModeEnv(t *testing.T) *appEnv {
	t.Helper()
	env := newAppEnvOpts(t, func(d *Deps) { d.Runtime = nil })
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled: nodeExecution=%v broker=%v", env.app.nodeExecution, env.app.broker)
	}
	return env
}

// fakeNodeConn is an in-memory app.NodeConnection used by broker/placement
// tests. onSend runs synchronously after a frame is recorded (typical tests use
// it to feed a node.ack back through App.HandleNodeFrame).
type fakeNodeConn struct {
	mu     sync.Mutex
	frames []nodewire.Frame
	onSend func(frame nodewire.Frame)
	closed bool
}

func (f *fakeNodeConn) Send(_ context.Context, frame nodewire.Frame) error {
	f.mu.Lock()
	f.frames = append(f.frames, frame)
	cb := f.onSend
	f.mu.Unlock()
	if cb != nil {
		cb(frame)
	}
	return nil
}

func (f *fakeNodeConn) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

func (f *fakeNodeConn) framesOfType(typ string) []nodewire.Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]nodewire.Frame, 0, 2)
	for _, frame := range f.frames {
		if frame.Type == typ {
			out = append(out, frame)
		}
	}
	return out
}

func (f *fakeNodeConn) waitFor(t *testing.T, typ string, n int) nodewire.Frame {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if frames := f.framesOfType(typ); len(frames) >= n {
			return frames[n-1]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d frame(s) of type %s (got %d)", n, typ, len(f.framesOfType(typ)))
	return nodewire.Frame{}
}

// autoAckNodeReply builds the standard ack a well-behaved node would send back
// for one hub command. Tests can wrap/replace it to inject errors.
func autoAckNodeReply(frame nodewire.Frame) (nodewire.Ack, bool) {
	switch frame.Type {
	case nodewire.TypeAgentStart:
		var p nodewire.AgentStart
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			return nodewire.Ack{CommandID: frame.ID, ErrorCode: "INVALID_ARGUMENT", Error: err.Error()}, true
		}
		return nodewire.Ack{
			CommandID:      frame.ID,
			SessionID:      "sess-" + p.AgentID,
			RuntimeVersion: "fake-1",
		}, true
	case nodewire.TypeAgentDeliver:
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			return nodewire.Ack{CommandID: frame.ID, ErrorCode: "INVALID_ARGUMENT", Error: err.Error()}, true
		}
		return nodewire.Ack{
			CommandID:   frame.ID,
			DeliveryID:  p.DeliveryID,
			AppliedMode: p.Mode,
		}, true
	case nodewire.TypeAgentStop, nodewire.TypeAgentCancel:
		return nodewire.Ack{CommandID: frame.ID}, true
	default:
		return nodewire.Ack{}, false
	}
}

// addTestNode joins a node, marks it online with the given capabilities and
// registers an auto-acking fake WebSocket connection.
func addTestNode(t *testing.T, env *appEnv, name, capsJSON string, conn *fakeNodeConn) shared.Node {
	t.Helper()
	return addTestNodeWithVersion(t, env, name, "test", capsJSON, conn)
}

// addTestNodeWithVersion is addTestNode with an explicit reported build label
// (used by compatibility/update tests); platform is linux/amd64.
func addTestNodeWithVersion(t *testing.T, env *appEnv, name, versionLabel, capsJSON string, conn *fakeNodeConn) shared.Node {
	t.Helper()
	return addTestNodeOnPlatform(t, env, name, versionLabel, "linux", "amd64", capsJSON, conn)
}

func addTestNodeOnPlatform(t *testing.T, env *appEnv, name, versionLabel, platform, arch, capsJSON string, conn *fakeNodeConn) shared.Node {
	t.Helper()
	ctx := context.Background()
	rawJoin, _, err := env.app.IssueNodeJoinToken(ctx)
	if err != nil {
		t.Fatalf("issue join token: %v", err)
	}
	joined, err := env.app.JoinNode(ctx, shared.NodeJoinInput{
		Token: rawJoin, Name: name, Version: versionLabel, Platform: platform, Arch: arch,
		Capabilities: json.RawMessage(capsJSON),
	})
	if err != nil {
		t.Fatalf("join node: %v", err)
	}
	node, err := env.app.NodeConnected(ctx, joined.Node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: versionLabel, Platform: platform, Arch: arch,
		Capabilities: json.RawMessage(capsJSON),
	})
	if err != nil {
		t.Fatalf("mark node online: %v", err)
	}
	if node.Status != shared.NodeOnline {
		t.Fatalf("node status = %q, want online", node.Status)
	}
	if conn == nil {
		conn = &fakeNodeConn{}
	}
	if conn.onSend == nil {
		nodeID := node.ID
		conn.onSend = func(frame nodewire.Frame) {
			ack, ok := autoAckNodeReply(frame)
			if !ok {
				return
			}
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
	}
	env.app.RegisterNodeConnection(node.ID, conn)
	t.Cleanup(func() { env.app.UnregisterNodeConnection(node.ID, conn) })
	return node
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	// Shared machines can run at load 20-40; 3s was too tight for async event
	// loops and background git/delivery work to settle (load flakes).
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func ackFrameFromEvent(t *testing.T, agentID string, typ runtime.EventType, sessionID string) nodewire.Frame {
	t.Helper()
	payload, err := json.Marshal(nodewire.AgentEvent{
		AgentID: agentID, Type: typ, SessionID: sessionID, RuntimeVersion: "fake-1",
	})
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	return nodewire.Frame{Type: nodewire.TypeNodeEvent, Payload: payload}
}

func TestNodeBrokerStartDeliverStopAndEvents(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "local-node", `{"runtimes":[{"id":"fake","version":"in-process"}]}`, nil)
	env.app.SetLocalNodeID(node.ID)

	result, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	agentID, roomID := result.Agent.ID, result.RoomID
	if result.Agent.NodeID != node.ID {
		t.Fatalf("leader nodeId = %q, want default local node %q", result.Agent.NodeID, node.ID)
	}

	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	conn, _ := env.app.nodeConns[node.ID].(*fakeNodeConn)
	startFrame := conn.waitFor(t, nodewire.TypeAgentStart, 1)

	// Wire contract: no Hub-local paths / generic Env map; token is present.
	rawStart := string(startFrame.Payload)
	for _, forbidden := range []string{`"cwd"`, `"worktreePath"`, `"env"`, `"worktree"`, env.dir, "AG_AGENT_WORKTREE", "agent.json"} {
		if strings.Contains(rawStart, forbidden) {
			t.Fatalf("hub.agent.start payload leaked %q: %s", forbidden, rawStart)
		}
	}
	var start nodewire.AgentStart
	if err := json.Unmarshal(startFrame.Payload, &start); err != nil {
		t.Fatalf("decode start payload: %v", err)
	}
	if start.AgentID != agentID || start.CommandID != startFrame.ID {
		t.Fatalf("start = %+v frameId=%s", start, startFrame.ID)
	}
	if start.Spec.AgentID != agentID || start.Spec.Runtime != shared.RuntimeFake {
		t.Fatalf("wire spec = %+v", start.Spec)
	}
	if start.Spec.Token == "" || !strings.HasPrefix(start.Spec.Token, "ag") {
		t.Fatalf("wire spec token missing/odd: %q", start.Spec.Token)
	}
	if start.Spec.TokenEnv != "AG_AGENT_TOKEN" {
		t.Fatalf("tokenEnv = %q", start.Spec.TokenEnv)
	}
	if start.Spec.SystemPrompt == "" || start.Spec.MCPURL == "" {
		t.Fatalf("wire spec missing prompt/mcpUrl: %+v", start.Spec)
	}
	// The token in the wire spec must match the hub's persisted raw token.
	rawFile, ferr := os.ReadFile(filepath.Join(env.dir, "agents", agentID+".json"))
	if ferr != nil {
		t.Fatalf("read hub agent token file: %v", ferr)
	}
	var hubToken struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rawFile, &hubToken); err != nil || hubToken.Token == "" {
		t.Fatalf("decode hub token file: %v", err)
	}
	if start.Spec.Token != hubToken.Token {
		t.Fatalf("wire token mismatch with hub token file")
	}
	// The hub must not materialize a per-agent runtime directory; the token
	// file is a flat secrets file under the ignored agents/ dir.
	if _, derr := os.Stat(filepath.Join(env.dir, "agents", agentID)); !os.IsNotExist(derr) {
		t.Fatalf("hub created per-agent runtime dir %s (err=%v)", filepath.Join(env.dir, "agents", agentID), derr)
	}

	// Spawn updated status/session projection from the ack.
	agent, found, _ := env.store.GetAgent(ctx, agentID)
	if !found || agent.Status != shared.AgentIdle {
		t.Fatalf("agent after start = %+v", agent)
	}
	if got := env.app.broker.SessionID(agentID); got != "sess-"+agentID {
		t.Fatalf("broker SessionID = %q", got)
	}
	// A ready event (emitted by the node's runtime manager) carries the session
	// id into the Hub projection via the existing event consumer.
	env.app.HandleNodeFrame(node.ID, ackFrameFromEvent(t, agentID, nodewire.EventReady, "sess-ready-1"))
	waitUntil(t, "agent session from ready event", func() bool {
		a, ok, gerr := env.store.GetAgent(ctx, agentID)
		return gerr == nil && ok && a.SessionID == "sess-ready-1"
	})

	// Delivery: commandId == deliveryId, ack appliedMode feeds delivery status.
	if _, err := env.bossText(roomID, "你好，报个到", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	deliverFrame := conn.waitFor(t, nodewire.TypeAgentDeliver, 1)
	var deliver nodewire.AgentDeliver
	if err := json.Unmarshal(deliverFrame.Payload, &deliver); err != nil {
		t.Fatalf("decode deliver: %v", err)
	}
	if deliver.AgentID != agentID || deliver.Mode != string(runtime.ModeFollowup) {
		t.Fatalf("deliver = %+v", deliver)
	}
	if deliver.CommandID != deliver.DeliveryID || deliverFrame.ID != deliver.DeliveryID {
		t.Fatalf("deliver ids not aligned: frame=%s command=%s delivery=%s", deliverFrame.ID, deliver.CommandID, deliver.DeliveryID)
	}
	if deliver.Seq <= 0 {
		t.Fatalf("M6.5 deliver seq must be the persisted per-agent seq (> 0), got %d", deliver.Seq)
	}
	if !strings.Contains(deliver.Text, "你好，报个到") {
		t.Fatalf("deliver text = %q", deliver.Text)
	}
	var applied []shared.Delivery
	waitUntil(t, "delivery applied", func() bool {
		rows, lerr := env.store.ListDeliveriesByStatus(ctx, "applied", 10)
		if lerr != nil {
			return false
		}
		applied = rows
		return len(rows) > 0
	})
	if applied[0].ID != deliver.DeliveryID || applied[0].AppliedMode != string(runtime.ModeFollowup) || applied[0].Seq != deliver.Seq {
		t.Fatalf("applied delivery = %+v (wire seq=%d)", applied[0], deliver.Seq)
	}

	// Node runtime event -> broker events chan -> consumeRuntimeEvents ->
	// status/session projection (same consumer as in-process Manager).
	env.app.HandleNodeFrame(node.ID, ackFrameFromEvent(t, agentID, nodewire.EventTurnStarted, "sess-evt-1"))
	waitUntil(t, "agent running from turn.started event", func() bool {
		a, ok, gerr := env.store.GetAgent(ctx, agentID)
		return gerr == nil && ok && a.Status == shared.AgentRunning
	})
	agent, _, _ = env.store.GetAgent(ctx, agentID)
	if agent.SessionID != "sess-evt-1" {
		t.Fatalf("agent session after event = %q, want sess-evt-1", agent.SessionID)
	}

	// Stop: hub sends hub.agent.stop, awaits ack, updates status.
	if _, err := env.app.StopAgent(ctx, agentID); err != nil {
		t.Fatalf("stop agent: %v", err)
	}
	stopFrame := conn.waitFor(t, nodewire.TypeAgentStop, 1)
	var stop nodewire.AgentStop
	if err := json.Unmarshal(stopFrame.Payload, &stop); err != nil || stop.AgentID != agentID {
		t.Fatalf("stop payload = %+v err=%v", stop, err)
	}
	agent, _, _ = env.store.GetAgent(ctx, agentID)
	if agent.Status != shared.AgentStopped {
		t.Fatalf("agent status after stop = %q", agent.Status)
	}
}

func TestNodeBrokerDeliverAckErrorKeepsPending(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "local-node", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	// Replace the auto ack with one that always rejects deliveries.
	conn.onSend = func(frame nodewire.Frame) {
		ack, ok := autoAckNodeReply(frame)
		if !ok {
			return
		}
		if frame.Type == nodewire.TypeAgentDeliver {
			ack = nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeAgentNotRunning, Error: "agent is not running"}
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, created.Agent.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := env.bossText(created.RoomID, "在吗", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	conn.waitFor(t, nodewire.TypeAgentDeliver, 1)
	// M6.5: AGENT_NOT_RUNNING is a transport-class error while the DB status is
	// still idle/running → the row stays pending (never failed, no cursor
	// advance, no delivery.failed event) and is left for hello replay.
	var pending []shared.Delivery
	waitUntil(t, "delivery pending after retryable AGENT_NOT_RUNNING ack", func() bool {
		rows, lerr := env.store.ListDeliveriesByStatus(ctx, "pending", 10)
		if lerr == nil {
			pending = rows
		}
		return len(rows) > 0 && rows[0].LastError != ""
	})
	if !strings.Contains(pending[0].LastError, shared.CodeAgentNotRunning) {
		t.Fatalf("pending delivery last error = %q, want AGENT_NOT_RUNNING", pending[0].LastError)
	}
	if pending[0].Attempts < 1 {
		t.Fatalf("pending delivery attempts = %d, want >= 1", pending[0].Attempts)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(ctx, "failed", 10); len(failed) != 0 {
		t.Fatalf("transport-class AGENT_NOT_RUNNING must not fail the delivery: %+v", failed)
	}
	// The agent cursor in the room must not advance on a pending delivery.
	if cursor, _ := env.store.CursorGet(ctx, created.Agent.ID, "room:"+created.RoomID); cursor != 0 {
		t.Fatalf("cursor advanced to %d for a pending delivery", cursor)
	}
}

func TestNodeBrokerFailsPendingOnDisconnect(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "local-node", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	// The node accepts the frame but never acks: only the disconnect should
	// release the waiter.
	conn.onSend = nil
	created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	started := make(chan error, 1)
	go func() {
		_, serr := env.app.StartAgent(ctx, created.Agent.ID)
		started <- serr
	}()
	conn.waitFor(t, nodewire.TypeAgentStart, 1)
	env.app.UnregisterNodeConnection(node.ID, conn)
	select {
	case serr := <-started:
		if serr == nil {
			t.Fatalf("start should fail when the node connection drops")
		}
		e, ok := shared.AsError(serr)
		if !ok || e.Code != shared.CodeNodeOffline {
			t.Fatalf("start error = %v, want %s", serr, shared.CodeNodeOffline)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("pending start did not fail promptly on disconnect")
	}
	agent, _, _ := env.store.GetAgent(ctx, created.Agent.ID)
	if agent.Status == shared.AgentIdle {
		t.Fatalf("agent must not be idle after failed start: %+v", agent)
	}
}

func TestNodeRevokedFrameStopsNodeBeforeClose(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "local-node", `{"runtimes":[{"id":"fake"}]}`, conn)
	if err := env.app.RevokeNode(ctx, node.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	revoked := conn.waitFor(t, nodewire.TypeNodeRevoked, 1)
	var payload nodewire.NodeRevoked
	if err := json.Unmarshal(revoked.Payload, &payload); err != nil || payload.Reason == "" {
		t.Fatalf("revoked payload = %+v err=%v", payload, err)
	}
	conn.mu.Lock()
	closed := conn.closed
	conn.mu.Unlock()
	if !closed {
		t.Fatalf("node connection should be closed after revoke")
	}
	if env.app.IsNodeConnected(node.ID) {
		t.Fatalf("revoked node should not be registered")
	}
}
