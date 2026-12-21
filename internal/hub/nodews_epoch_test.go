package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func joinWSNodeForTest(t *testing.T, env *nodeFlowEnv, name string, hello nodewire.Hello, frameEpoch string) (string, *websocket.Conn) {
	t.Helper()
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": name, "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "fake", "version": "in-process"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	joined := body["data"].(map[string]any)
	nodeID := joined["node"].(map[string]any)["id"].(string)
	nodeToken := joined["token"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	conn.SetReadLimit(nodewire.MaxFrameBytes)

	helloPayload, err := json.Marshal(hello)
	if err != nil {
		t.Fatalf("marshal hello: %v", err)
	}
	helloFrame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Epoch: frameEpoch, Payload: helloPayload})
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
	return nodeID, conn
}

func writeWSFrame(t *testing.T, conn *websocket.Conn, frame nodewire.Frame) {
	t.Helper()
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal frame %s: %v", frame.Type, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write frame %s: %v", frame.Type, err)
	}
}

func waitHubEvidence(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestNodeWebSocketEpochFenceHeartbeatDigestAndPong covers the P1 hub ingress:
// hello epoch is recorded, a matching heartbeat records the digest evidence,
// frames carrying a stale epoch (heartbeat/event/snapshot/pong) are dropped,
// matching frames route normally, and node.pong records probe evidence.
func TestNodeWebSocketEpochFenceHeartbeatDigestAndPong(t *testing.T) {
	env := newNodeFlowEnv(t)
	ctx := context.Background()

	hello := nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Epoch:        "epoch-a",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"fake","version":"in-process"}]}`),
	}
	nodeID, conn := joinWSNodeForTest(t, env, "epoch-node", hello, "epoch-a")
	waitHubEvidence(t, "hello epoch recorded", func() bool {
		ev := env.app.NodeEvidence(nodeID)
		return ev.Connected && ev.Epoch == "epoch-a" && !ev.LastFrameAt.IsZero()
	})
	if got := env.app.NodeEpoch(nodeID); got != "epoch-a" {
		t.Fatalf("NodeEpoch = %q, want epoch-a", got)
	}

	created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Epoch Leader", Runtime: shared.RuntimeFake, NodeID: nodeID,
	})
	if err != nil {
		t.Fatalf("create leader on node: %v", err)
	}
	agentID := created.Agent.ID
	// Move the freshly created leader to idle so the valid ready event can
	// complete its status transition (and persist the projected session id).
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set agent idle: %v", err)
	}

	// Matching-epoch heartbeat with agent digest → evidence recorded.
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodeHeartbeat, Epoch: "epoch-a",
		Payload: epochJSON(t, nodewire.Heartbeat{
			Seq: 1, Epoch: "epoch-a", SentAt: "2026-12-21T03:10:00Z",
			Agents: []nodewire.AgentDigest{{
				AgentID: agentID, ProcessState: nodewire.ProcessStateActive,
				QueueDepth: 1, QueueFull: true, LastAppliedSeq: 4, EventSeq: 5,
				SessionID: "sess-valid", TurnActive: true, LastEventAt: "2026-12-21T03:09:59Z",
			}},
		}),
	})
	waitHubEvidence(t, "heartbeat digest recorded", func() bool {
		ev := env.app.NodeEvidence(nodeID)
		d, ok := ev.Digest[agentID]
		return ev.HasDigest && !ev.LastHeartbeatAt.IsZero() && !ev.LastDigestAt.IsZero() &&
			ok && d.ProcessState == nodewire.ProcessStateActive && d.EventSeq == 5 && d.SessionID == "sess-valid"
	})
	validHB := env.app.NodeEvidence(nodeID)

	// Stale-epoch heartbeat must be dropped: evidence unchanged.
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodeHeartbeat, Epoch: "epoch-old",
		Payload: epochJSON(t, nodewire.Heartbeat{
			Seq: 2, Epoch: "epoch-old", SentAt: "2026-12-21T03:10:01Z",
			Agents: []nodewire.AgentDigest{{
				AgentID: agentID, ProcessState: nodewire.ProcessStateStopped, EventSeq: 99, SessionID: "sess-stale",
			}},
		}),
	})
	// Stale-epoch event must be dropped: no session/status update.
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodeEvent, Epoch: "epoch-old",
		Payload: epochJSON(t, nodewire.AgentEvent{
			AgentID: agentID, Type: nodewire.EventReady, SessionID: "sess-stale", RuntimeVersion: "fake-1",
		}),
	})
	time.Sleep(150 * time.Millisecond)
	afterStale := env.app.NodeEvidence(nodeID)
	if !afterStale.LastHeartbeatAt.Equal(validHB.LastHeartbeatAt) {
		t.Fatalf("stale heartbeat refreshed LastHeartbeatAt: %v -> %v", validHB.LastHeartbeatAt, afterStale.LastHeartbeatAt)
	}
	if d := afterStale.Digest[agentID]; d.ProcessState != nodewire.ProcessStateActive || d.EventSeq != 5 || d.SessionID != "sess-valid" {
		t.Fatalf("stale heartbeat changed digest: %+v", d)
	}
	if ag, found, gerr := env.store.GetAgent(ctx, agentID); gerr != nil || !found || ag.SessionID == "sess-stale" {
		t.Fatalf("stale event was not dropped: agent session=%q found=%v err=%v", ag.SessionID, found, gerr)
	}

	// Matching-epoch event is routed normally (and updates DB session).
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodeEvent, Epoch: "epoch-a",
		Payload: epochJSON(t, nodewire.AgentEvent{
			AgentID: agentID, Type: nodewire.EventReady, SessionID: "sess-valid", RuntimeVersion: "fake-1",
		}),
	})
	waitHubEvidence(t, "matching event routed", func() bool {
		ag, found, gerr := env.store.GetAgent(ctx, agentID)
		return gerr == nil && found && ag.SessionID == "sess-valid"
	})

	// Snapshot epoch fence: matching snapshot projects active; stale is dropped.
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodeSnapshot, Epoch: "epoch-a",
		Payload: epochJSON(t, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{{
			AgentID: agentID, Status: shared.AgentIdle, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-valid",
		}}}),
	})
	waitHubEvidence(t, "matching snapshot applied", func() bool {
		d, derr := env.app.GetAgentDetail(ctx, agentID)
		return derr == nil && d.ProcessState == nodewire.ProcessStateActive
	})
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodeSnapshot, Epoch: "epoch-old",
		Payload: epochJSON(t, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{{
			AgentID: agentID, Status: shared.AgentStopped, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-stale",
		}}}),
	})
	time.Sleep(150 * time.Millisecond)
	if d, derr := env.app.GetAgentDetail(ctx, agentID); derr != nil || d.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("stale snapshot was not dropped: processState=%q err=%v", d.ProcessState, derr)
	}

	// Pong epoch fence + routing: stale pong ignored, matching pong recorded.
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodePong, Epoch: "epoch-old",
		Payload: epochJSON(t, nodewire.NodePong{Seq: 99, EchoSeq: 99, SentAt: "2026-12-21T03:10:05Z"}),
	})
	time.Sleep(100 * time.Millisecond)
	if ev := env.app.NodeEvidence(nodeID); !ev.LastPongAt.IsZero() || ev.LastPongEchoSeq != 0 {
		t.Fatalf("stale pong recorded: %+v", ev)
	}
	writeWSFrame(t, conn, nodewire.Frame{
		Type: nodewire.TypeNodePong, Epoch: "epoch-a",
		Payload: epochJSON(t, nodewire.NodePong{Seq: 7, EchoSeq: 7, SentAt: "2026-12-21T03:10:06Z"}),
	})
	waitHubEvidence(t, "matching pong recorded", func() bool {
		ev := env.app.NodeEvidence(nodeID)
		return !ev.LastPongAt.IsZero() && ev.LastPongSeq == 7 && ev.LastPongEchoSeq == 7
	})
}

// TestNodeWebSocketLegacyNodeNoEpochNoDigest: an old node omits the epoch and
// sends heartbeat {seq} only. Frames pass the epoch fence, the heartbeat
// refreshes liveness/DB LastSeenAt and evidence without fabricating a digest,
// and closing the socket clears evidence.Connected.
func TestNodeWebSocketLegacyNodeNoEpochNoDigest(t *testing.T) {
	env := newNodeFlowEnv(t)
	hello := nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"fake","version":"in-process"}]}`),
	}
	nodeID, conn := joinWSNodeForTest(t, env, "legacy-ws-node", hello, "")
	waitHubEvidence(t, "legacy hello recorded", func() bool {
		ev := env.app.NodeEvidence(nodeID)
		return ev.Connected && ev.Epoch == "" && !ev.LastFrameAt.IsZero()
	})

	// Old heartbeat JSON: {"seq":1} — no epoch/sentAt/agents.
	writeWSFrame(t, conn, nodewire.Frame{
		Type:    nodewire.TypeNodeHeartbeat,
		Payload: json.RawMessage(`{"seq":1}`),
	})
	waitHubEvidence(t, "legacy heartbeat recorded", func() bool {
		return !env.app.NodeEvidence(nodeID).LastHeartbeatAt.IsZero()
	})
	ev := env.app.NodeEvidence(nodeID)
	if !ev.Connected || ev.Epoch != "" || ev.HasDigest || !ev.LastDigestAt.IsZero() || len(ev.Digest) != 0 {
		t.Fatalf("legacy heartbeat evidence = %+v", ev)
	}
	// Existing NodeConnected behavior preserved: DB LastSeenAt refreshed and
	// node still online via the heartbeat.
	node, found, err := env.store.GetNode(context.Background(), nodeID)
	if err != nil || !found || node.LastSeenAt == "" {
		t.Fatalf("legacy heartbeat did not refresh node LastSeenAt: %+v found=%v err=%v", node, found, err)
	}

	_ = conn.Close(websocket.StatusNormalClosure, "done")
	waitHubEvidence(t, "disconnect clears evidence.Connected", func() bool {
		return !env.app.NodeEvidence(nodeID).Connected
	})
}

func epochJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return raw
}
