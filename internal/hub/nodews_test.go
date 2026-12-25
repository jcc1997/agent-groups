package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func TestNodeWebSocketHelloAndHeartbeat(t *testing.T) {
	env := newTestEnv(t)

	// Register a node through the HTTP join flow first.
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "ws-node", "version": "0.1",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "dsh"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	nodeID := data["node"].(map[string]any)["id"].(string)
	nodeToken := data["token"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion,
		Version:  "0.1", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"dsh","version":"1"}]}`),
	})
	raw, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, dataRaw, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read welcome: typ=%v err=%v", typ, err)
	}
	var welcome nodewire.Frame
	if err := json.Unmarshal(dataRaw, &welcome); err != nil || welcome.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("welcome frame = %s err=%v", dataRaw, err)
	}
	var welcomePayload nodewire.Welcome
	if err := json.Unmarshal(welcome.Payload, &welcomePayload); err != nil || welcomePayload.Protocol != nodewire.ProtocolVersion || welcomePayload.NodeID != nodeID {
		t.Fatalf("welcome payload = %+v err=%v", welcomePayload, err)
	}

	// The node should now be online and addressable by the Broker.
	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["node"].(map[string]any)["status"] != "online" {
		t.Fatalf("node after hello = %d %v", status, body)
	}
	if got := env.app.NodeConnectionCount(); got != 1 {
		t.Fatalf("connection count = %d, want 1", got)
	}

	// Broker send reaches the socket.
	frame := nodewire.Frame{ID: "cmd-1", Type: nodewire.TypeAgentStop, Payload: json.RawMessage(`{"commandId":"cmd-1","agentId":"a1"}`)}
	_ = env.app.SendNodeFrame(ctx, nodeID, frame)
	_, got, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(got), nodewire.TypeAgentStop) {
		t.Fatalf("broker frame = %s err=%v", got, err)
	}

	_ = conn.Close(websocket.StatusNormalClosure, "done")
	deadline := time.Now().Add(2 * time.Second)
	for env.app.NodeConnectionCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := env.app.NodeConnectionCount(); got != 0 {
		t.Fatalf("connection count after close = %d, want 0", got)
	}
}

func TestNodeWebSocketRejectsProtocolMismatch(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "ws-old-node", "version": "0.1",
		"platform": "linux", "arch": "amd64",
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	nodeToken := data["token"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	raw, _ := json.Marshal(nodewire.Frame{
		Type:    nodewire.TypeNodeHello,
		Payload: json.RawMessage(`{"protocol":999,"version":"0.1","platform":"linux","arch":"amd64"}`),
	})
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, dataRaw, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read reject welcome: typ=%v err=%v", typ, err)
	}
	var frame nodewire.Frame
	if err := json.Unmarshal(dataRaw, &frame); err != nil || frame.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("reject frame = %s err=%v", dataRaw, err)
	}
	var payload nodewire.Welcome
	if err := json.Unmarshal(frame.Payload, &payload); err != nil {
		t.Fatalf("reject payload: %v", err)
	}
	if payload.Error != "PROTOCOL_MISMATCH" || payload.Protocol != nodewire.ProtocolVersion {
		t.Fatalf("reject payload = %+v", payload)
	}
	if got := env.app.NodeConnectionCount(); got != 0 {
		t.Fatalf("connection count after protocol reject = %d, want 0", got)
	}
}

// TestM64NodeWebSocketHelloSnapshotAndHeartbeat verifies the M6.4 hub ingress:
//   - node.hello.Agents is applied as a full snapshot → Agent API projections
//     (processState/sessionState/nodeStatus/nodeName) show up on GET /agents;
//   - node.agent.snapshot frames replace the snapshot;
//   - a 15s node.heartbeat (which reuses the handshake hello for liveness) must
//     NOT replay the stale hello snapshot over the newer snapshot;
//   - an empty snapshot clears the old per-agent projection.
func TestM64NodeWebSocketHelloSnapshotAndHeartbeat(t *testing.T) {
	env := newNodeFlowEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Join a node through the real HTTP API.
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "ws-m64", "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "fake", "version": "in-process"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	joined := body["data"].(map[string]any)
	nodeID := joined["node"].(map[string]any)["id"].(string)
	nodeToken := joined["token"].(string)

	// Mark the node online first (as a heartbeat/hello would) so creation
	// passes the online-node placement check; the WS hello below then carries
	// the agent snapshot this test observes.
	nodeCaps := json.RawMessage(`{"runtimes":[{"id":"fake","version":"in-process"}]}`)
	if _, err := env.app.NodeConnected(ctx, nodeID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: nodeCaps,
	}); err != nil {
		t.Fatalf("mark node online before create: %v", err)
	}
	created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "M64 Leader", Runtime: shared.RuntimeFake, NodeID: nodeID})
	if err != nil {
		t.Fatalf("create leader on node: %v", err)
	}
	agentID := created.Agent.ID

	getAgent := func() map[string]any {
		t.Helper()
		st, b := env.do(http.MethodGet, "/api/v1/agents/"+agentID, env.boss, nil)
		if st != http.StatusOK {
			t.Fatalf("GET agent = %d %v", st, b)
		}
		d := b["data"].(map[string]any)
		return d
	}
	agentFields := func() map[string]any {
		return getAgent()["agent"].(map[string]any)
	}

	// Connect over the real node WebSocket; hello carries a sleeping snapshot.
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"fake","version":"in-process"}]}`),
		Agents: []nodewire.AgentSnapshot{{
			AgentID: agentID, Status: shared.AgentIdle,
			ProcessState: nodewire.ProcessStateSleeping, SessionID: "sess-hello",
		}},
	})
	helloFrame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, helloFrame); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read welcome: typ=%v err=%v", typ, err)
	}
	var welcome nodewire.Frame
	if err := json.Unmarshal(data, &welcome); err != nil || welcome.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("welcome frame = %s err=%v", data, err)
	}

	// hello.Agents → processState sleeping, sessionState resumable, node online.
	waitNodeFlow(t, "hello snapshot projection on GET /agents/{id}", func() bool {
		a := agentFields()
		return a["processState"] == nodewire.ProcessStateSleeping &&
			a["sessionState"] == shared.SessionStateResumable &&
			a["nodeStatus"] == shared.NodeOnline && a["nodeName"] == "ws-m64"
	})
	// AgentDetail mirrors the same four values at the top level.
	top := getAgent()
	if top["processState"] != nodewire.ProcessStateSleeping || top["sessionState"] != shared.SessionStateResumable ||
		top["nodeStatus"] != shared.NodeOnline || top["nodeName"] != "ws-m64" {
		t.Fatalf("detail top-level projections = %v/%v/%v/%v", top["processState"], top["sessionState"], top["nodeStatus"], top["nodeName"])
	}
	// GET /agents list exposes them too.
	status, body = env.do(http.MethodGet, "/api/v1/agents", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET agents = %d %v", status, body)
	}
	foundList := false
	for _, raw := range body["data"].(map[string]any)["agents"].([]any) {
		item := raw.(map[string]any)
		if item["id"] == agentID {
			foundList = true
			if item["processState"] != nodewire.ProcessStateSleeping || item["sessionState"] != shared.SessionStateResumable ||
				item["nodeStatus"] != shared.NodeOnline || item["nodeName"] != "ws-m64" {
				t.Fatalf("GET agents list projection = %v", item)
			}
		}
	}
	if !foundList {
		t.Fatalf("agent %s not in GET /agents", agentID)
	}

	sendWS := func(frame nodewire.Frame) {
		t.Helper()
		raw, _ := json.Marshal(frame)
		if werr := conn.Write(ctx, websocket.MessageText, raw); werr != nil {
			t.Fatalf("write ws frame %s: %v", frame.Type, werr)
		}
	}

	// node.agent.snapshot (full replace) → active + new session → live.
	snapPayload, _ := json.Marshal(nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{{
		AgentID: agentID, Status: shared.AgentIdle,
		ProcessState: nodewire.ProcessStateActive, SessionID: "sess-snap",
	}}})
	sendWS(nodewire.Frame{Type: nodewire.TypeNodeSnapshot, Payload: snapPayload})
	waitNodeFlow(t, "node.agent.snapshot updates projection to active/live", func() bool {
		a := agentFields()
		return a["processState"] == nodewire.ProcessStateActive && a["sessionState"] == shared.SessionStateLive
	})

	// Heartbeat: must only refresh liveness; it must NOT replay the handshake
	// hello (sleeping) over the newer snapshot (active).
	hbPayload, _ := json.Marshal(nodewire.Heartbeat{Seq: 1})
	sendWS(nodewire.Frame{Type: nodewire.TypeNodeHeartbeat, Payload: hbPayload})
	time.Sleep(300 * time.Millisecond)
	a := agentFields()
	if a["processState"] != nodewire.ProcessStateActive || a["sessionState"] != shared.SessionStateLive {
		t.Fatalf("heartbeat replayed stale hello snapshot: processState=%v sessionState=%v", a["processState"], a["sessionState"])
	}
	if a["nodeStatus"] != shared.NodeOnline {
		t.Fatalf("nodeStatus after heartbeat = %v, want online", a["nodeStatus"])
	}

	// Empty snapshot clears the old projection (replace-all, not a merge); the
	// DB has no session id here, so sessionState falls to missing.
	sendWS(nodewire.Frame{Type: nodewire.TypeNodeSnapshot, Payload: json.RawMessage(`{"agents":[]}`)})
	waitNodeFlow(t, "empty node.agent.snapshot clears old projection", func() bool {
		a := agentFields()
		_, hasProcess := a["processState"]
		return !hasProcess && a["sessionState"] == shared.SessionStateMissing
	})
}

// TestM66NodeWebSocketRevokedClosesAndRejects: revoking a node immediately closes
// its live node WebSocket and the old node token can no longer complete the WS
// handshake (401) — the hub-side half of F9.
func TestM66NodeWebSocketRevokedClosesAndRejects(t *testing.T) {
	env := newNodeFlowEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "ws-m66", "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "fake", "version": "in-process"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	joined := body["data"].(map[string]any)
	nodeID := joined["node"].(map[string]any)["id"].(string)
	nodeToken := joined["token"].(string)

	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	dial := func() (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
		})
	}
	conn, _, err := dial()
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"fake","version":"in-process"}]}`),
	})
	helloFrame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, helloFrame); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read welcome: typ=%v err=%v", typ, err)
	}
	var welcome nodewire.Frame
	if err := json.Unmarshal(data, &welcome); err != nil || welcome.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("welcome frame = %s err=%v", data, err)
	}

	// Revoke over HTTP: live WS must be closed and node status becomes revoked.
	status, body = env.do(http.MethodDelete, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("revoke = %d %v", status, body)
	}
	// The hub first tells the connected node hub.node.revoked, then closes the
	// socket: only that frame may still arrive before the read fails.
	readErr := make(chan error, 1)
	go func() {
		for {
			typ, data, rerr := conn.Read(ctx)
			if rerr != nil {
				readErr <- rerr
				return
			}
			if typ == websocket.MessageText {
				var f nodewire.Frame
				if json.Unmarshal(data, &f) == nil && f.Type == nodewire.TypeNodeRevoked {
					continue
				}
				readErr <- fmt.Errorf("unexpected frame after revoke: %s", data)
				return
			}
		}
	}()
	select {
	case rerr := <-readErr:
		if rerr == nil {
			t.Fatalf("revoked node websocket still delivered a frame")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("revoked node websocket was not closed")
	}

	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["node"].(map[string]any)["status"] != shared.NodeRevoked {
		t.Fatalf("node after revoke: status=%d body=%v", status, body)
	}

	// Old token cannot reconnect: the WS handshake is rejected with 401.
	conn2, resp, derr := dial()
	if derr == nil {
		if conn2 != nil {
			_ = conn2.CloseNow()
		}
		t.Fatalf("revoked node token completed the WS handshake")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("revoked node WS handshake status = %d (err=%v), want 401", code, derr)
	}
}
