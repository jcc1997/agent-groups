package app

import (
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
)

// TestNodeEvidenceLifecycleAndCopy covers the in-memory P1 evidence store:
// connect binds epoch/Connected, heartbeat replaces the digest map and sets
// LastDigestAt, pong records probe evidence, NodeEvidence returns a deep copy
// and disconnect clears Connected while keeping the last epoch.
func TestNodeEvidenceLifecycleAndCopy(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "evidence-node", `{"runtimes":[{"id":"fake"}]}`, conn)

	ev := env.app.NodeEvidence(node.ID)
	if !ev.Connected || ev.LastFrameAt.IsZero() || ev.Epoch != "" {
		t.Fatalf("evidence after RegisterNodeConnection = %+v, want connected with empty epoch", ev)
	}

	env.app.RecordNodeConnected(node.ID, "epoch-1")
	ev = env.app.NodeEvidence(node.ID)
	if !ev.Connected || ev.Epoch != "epoch-1" || ev.LastFrameAt.IsZero() {
		t.Fatalf("evidence after RecordNodeConnected = %+v", ev)
	}
	if ev.HasDigest || len(ev.Digest) != 0 || !ev.LastHeartbeatAt.IsZero() || !ev.LastPongAt.IsZero() {
		t.Fatalf("new connection evidence not reset: %+v", ev)
	}
	if got := env.app.NodeEpoch(node.ID); got != "epoch-1" {
		t.Fatalf("NodeEpoch = %q, want epoch-1", got)
	}

	wantDigest := nodewire.AgentDigest{
		AgentID: "agent-1", ProcessState: nodewire.ProcessStateActive,
		QueueDepth: 3, QueueFull: true, LastAppliedSeq: 17, EventSeq: 23,
		SessionID: "sess-1", TurnActive: true, LastEventAt: "2026-12-21T03:00:00Z",
	}
	env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{
		Seq: 1, Epoch: "epoch-1", SentAt: "2026-12-21T03:00:01Z",
		Agents: []nodewire.AgentDigest{wantDigest},
	})
	ev = env.app.NodeEvidence(node.ID)
	if !ev.Connected || ev.LastHeartbeatAt.IsZero() || ev.LastDigestAt.IsZero() || !ev.HasDigest {
		t.Fatalf("evidence after heartbeat = %+v", ev)
	}
	got, ok := ev.Digest["agent-1"]
	if !ok || got != wantDigest || len(ev.Digest) != 1 {
		t.Fatalf("digest = %+v ok=%v, want %+v", ev.Digest, ok, wantDigest)
	}
	// Snapshot must be a copy: mutating it never touches the store.
	ev.Digest["agent-1"] = nodewire.AgentDigest{AgentID: "evil"}
	ev.Digest["ghost"] = nodewire.AgentDigest{AgentID: "ghost"}
	fresh := env.app.NodeEvidence(node.ID)
	if fresh.Digest["agent-1"] != wantDigest {
		t.Fatalf("snapshot mutation leaked into store: %+v", fresh.Digest)
	}
	if _, exists := fresh.Digest["ghost"]; exists {
		t.Fatalf("snapshot-added ghost leaked into store: %+v", fresh.Digest)
	}

	env.app.RecordNodePong(node.ID, nodewire.NodePong{Seq: 9, EchoSeq: 8, SentAt: "2026-12-21T03:00:02Z"})
	ev = env.app.NodeEvidence(node.ID)
	if ev.LastPongAt.IsZero() || ev.LastPongSeq != 9 || ev.LastPongEchoSeq != 8 || ev.LastPongSentAt != "2026-12-21T03:00:02Z" {
		t.Fatalf("pong evidence = %+v", ev)
	}

	pingAt := time.Date(2026, 12, 21, 3, 0, 3, 0, time.UTC)
	env.app.RecordNodePingSent(node.ID, 12, pingAt)
	ev = env.app.NodeEvidence(node.ID)
	if !ev.LastPingSentAt.Equal(pingAt) || ev.LastPingSeq != 12 {
		t.Fatalf("ping-sent evidence = %+v, want seq=12 at=%v", ev, pingAt)
	}

	env.app.UnregisterNodeConnection(node.ID, conn)
	ev = env.app.NodeEvidence(node.ID)
	if ev.Connected {
		t.Fatalf("evidence Connected still true after UnregisterNodeConnection: %+v", ev)
	}
	if ev.Epoch != "epoch-1" || env.app.NodeEpoch(node.ID) != "epoch-1" {
		t.Fatalf("disconnect lost last epoch: %+v", ev)
	}
}

// TestNodeEvidenceLegacyHeartbeatNoDigest: an old node sends heartbeat {seq}
// without epoch/Agents; the heartbeat still records liveness evidence, no
// digest is fabricated, and HasDigest stays false (legacy fallback).
func TestNodeEvidenceLegacyHeartbeatNoDigest(t *testing.T) {
	env := newNodeModeEnv(t)
	node := addTestNode(t, env, "legacy-node", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.RecordNodeConnected(node.ID, "")

	env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{Seq: 7})
	ev := env.app.NodeEvidence(node.ID)
	if !ev.Connected || ev.LastHeartbeatAt.IsZero() {
		t.Fatalf("legacy heartbeat evidence = %+v, want connected + LastHeartbeatAt", ev)
	}
	if ev.HasDigest || !ev.LastDigestAt.IsZero() || len(ev.Digest) != 0 || ev.Epoch != "" {
		t.Fatalf("legacy heartbeat fabricated digest/epoch: %+v", ev)
	}
}

// TestNodeBrokerPongRouting: the broker HandleFrame TypeNodePong branch decodes
// the payload and records pong evidence; invalid payloads are ignored.
func TestNodeBrokerPongRouting(t *testing.T) {
	env := newNodeModeEnv(t)
	node := addTestNode(t, env, "pong-node", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.RecordNodeConnected(node.ID, "epoch-p")

	payload, err := json.Marshal(nodewire.NodePong{Seq: 5, EchoSeq: 5, SentAt: "2026-12-21T03:00:05Z"})
	if err != nil {
		t.Fatalf("marshal pong: %v", err)
	}
	env.app.HandleNodeFrame(node.ID, nodewire.Frame{Type: nodewire.TypeNodePong, Epoch: "epoch-p", Payload: payload})
	ev := env.app.NodeEvidence(node.ID)
	if ev.LastPongAt.IsZero() || ev.LastPongSeq != 5 || ev.LastPongEchoSeq != 5 {
		t.Fatalf("pong via broker = %+v", ev)
	}
	if ev.LastFrameAt.IsZero() {
		t.Fatalf("pong frame did not refresh LastFrameAt: %+v", ev)
	}

	// Malformed pong payload is ignored without panicking or creating evidence.
	env.app.HandleNodeFrame(node.ID, nodewire.Frame{Type: nodewire.TypeNodePong, Payload: json.RawMessage(`{bad`)})
	if got := env.app.NodeEvidence(node.ID).LastPongSeq; got != 5 {
		t.Fatalf("malformed pong changed LastPongSeq to %d", got)
	}
}
