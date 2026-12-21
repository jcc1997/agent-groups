package node

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// TestRunWSConnectionEpochHeartbeatPingPong covers the P1 node-side wire
// contract end to end against the fake hub:
//   - each connection gets a fresh epoch in hello.Epoch and every Node→Hub
//     frame (ack/event/snapshot/heartbeat/pong) carries that frame epoch;
//   - an inbound frame carrying a foreign epoch is never echoed back;
//   - node.heartbeat carries epoch + sentAt + the AgentDigest of a started
//     agent (processState/sessionId/eventSeq);
//   - node.ping is answered immediately with node.pong, same frame ID and
//     EchoSeq=ping.Seq.
func TestRunWSConnectionEpochHeartbeatPingPong(t *testing.T) {
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	oldInterval := wsHeartbeatInterval
	wsHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { wsHeartbeatInterval = oldInterval })

	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()

	hello := hub.waitHello(t)
	if len(hello.Epoch) != 32 || strings.Trim(hello.Epoch, "0123456789abcdef") != "" {
		t.Fatalf("hello.Epoch = %q, want 32 hex chars", hello.Epoch)
	}

	// Start one agent; the inbound frame deliberately carries a foreign epoch
	// that must NOT be echoed onto the outbound ack.
	start := startFrame("cmd_epoch", "leader-epoch", nodewire.AgentSpec{AgentID: "leader-epoch", Runtime: "fake"})
	start.Epoch = "inbound-hub-epoch"
	hub.send(t, start)
	ackFrame := hub.waitFrame(t, 5*time.Second, "epoch-stamped start ack", func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeAck {
			return false
		}
		var ack nodewire.Ack
		return json.Unmarshal(f.Payload, &ack) == nil && ack.CommandID == "cmd_epoch"
	})
	if ackFrame.Epoch != hello.Epoch {
		t.Fatalf("ack frame epoch = %q, want connection epoch %q (must not echo inbound %q)",
			ackFrame.Epoch, hello.Epoch, start.Epoch)
	}
	var ack nodewire.Ack
	if err := json.Unmarshal(ackFrame.Payload, &ack); err != nil || ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("start ack = %+v err=%v", ack, err)
	}

	// Wait for the ready event (drives eventSeq) then for a heartbeat that
	// carries the agent digest.
	hub.waitEvent(t, "ready event", func(ev nodewire.AgentEvent) bool {
		return ev.AgentID == "leader-epoch" && ev.Type == nodewire.EventReady
	})
	hbFrame := hub.waitFrame(t, 5*time.Second, "heartbeat with epoch and digest", func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeHeartbeat || f.Epoch != hello.Epoch {
			return false
		}
		var hb nodewire.Heartbeat
		if json.Unmarshal(f.Payload, &hb) != nil || hb.Seq <= 0 || hb.Epoch != hello.Epoch || hb.SentAt == "" {
			return false
		}
		for _, d := range hb.Agents {
			if d.AgentID == "leader-epoch" && d.ProcessState == nodewire.ProcessStateActive &&
				d.EventSeq > 0 && d.SessionID != "" && d.LastEventAt != "" {
				return true
			}
		}
		return false
	})
	var hb nodewire.Heartbeat
	if err := json.Unmarshal(hbFrame.Payload, &hb); err != nil {
		t.Fatalf("decode heartbeat: %v", err)
	}
	if _, err := time.Parse(time.RFC3339Nano, hb.SentAt); err != nil {
		t.Fatalf("heartbeat sentAt = %q: %v", hb.SentAt, err)
	}
	var digest *nodewire.AgentDigest
	for i := range hb.Agents {
		if hb.Agents[i].AgentID == "leader-epoch" {
			digest = &hb.Agents[i]
		}
	}
	if digest == nil {
		t.Fatalf("heartbeat missing leader-epoch digest: %+v", hb.Agents)
	}
	if digest.ProcessState != nodewire.ProcessStateActive || digest.SessionID != ack.SessionID || digest.EventSeq <= 0 {
		t.Fatalf("heartbeat digest = %+v, want active/session=%q/eventSeq>0", *digest, ack.SessionID)
	}

	// node.ping → immediate node.pong with the same frame ID, EchoSeq=ping.Seq
	// and the connection's own epoch (not the inbound ping frame epoch).
	hub.send(t, nodewire.Frame{
		ID: "ping-epoch-1", Type: nodewire.TypeNodePing, Epoch: "hub-ping-epoch",
		Payload: mustJSON(nodewire.NodePing{Seq: 42, SentAt: time.Now().UTC().Format(time.RFC3339Nano)}),
	})
	pongFrame := hub.waitFrame(t, 5*time.Second, "node.pong", func(f nodewire.Frame) bool {
		return f.Type == nodewire.TypeNodePong && f.ID == "ping-epoch-1"
	})
	if pongFrame.Epoch != hello.Epoch {
		t.Fatalf("pong frame epoch = %q, want %q", pongFrame.Epoch, hello.Epoch)
	}
	var pong nodewire.NodePong
	if err := json.Unmarshal(pongFrame.Payload, &pong); err != nil {
		t.Fatalf("decode pong: %v", err)
	}
	if pong.EchoSeq != 42 || pong.Seq != 42 || pong.SentAt == "" {
		t.Fatalf("pong = %+v, want EchoSeq=42 Seq=42 SentAt set", pong)
	}
	if _, err := time.Parse(time.RFC3339Nano, pong.SentAt); err != nil {
		t.Fatalf("pong sentAt = %q: %v", pong.SentAt, err)
	}

	// Every Node→Hub frame recorded on this connection carries the epoch.
	hub.mu.Lock()
	frames := append([]nodewire.Frame(nil), hub.frames...)
	hub.mu.Unlock()
	if len(frames) == 0 {
		t.Fatal("fake hub recorded no frames")
	}
	for _, f := range frames {
		if f.Epoch != hello.Epoch {
			t.Fatalf("outbound frame %s id=%q epoch=%q, want %q", f.Type, f.ID, f.Epoch, hello.Epoch)
		}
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

// TestExecutorHealthDigestTracksEventSeqAndQueue verifies the Executor digest
// used by heartbeats: eventSeq advances per observed event with lastEventAt,
// queueDepth/queueFull reflect the per-agent FIFO against the spec's
// FollowupQueueMax, and turnActive follows turn.started/turn.finished.
func TestExecutorHealthDigestTracksEventSeqAndQueue(t *testing.T) {
	stub := newStubBackend()
	exec := newExecutor(stub, filepath.Join(t.TempDir(), "root"), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	digestOf := func(agentID string) (nodewire.AgentDigest, bool) {
		for _, d := range exec.HealthDigest() {
			if d.AgentID == agentID {
				return d, true
			}
		}
		return nodewire.AgentDigest{}, false
	}

	startAck := dispatchAck(t, exec, startFrame("cmd-start", "agent-digest",
		nodewire.AgentSpec{AgentID: "agent-digest", Runtime: "fake", FollowupQueueMax: 1}))
	if startAck.ErrorCode != "" || startAck.Error != "" {
		t.Fatalf("start ack failed: %+v", startAck)
	}
	d, ok := digestOf("agent-digest")
	if !ok || d.ProcessState != nodewire.ProcessStateActive || d.EventSeq != 0 || d.QueueDepth != 0 || d.QueueFull {
		t.Fatalf("initial digest = %+v ok=%v", d, ok)
	}

	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: "agent-digest"}
	waitFor(t, 3*time.Second, "first observed event in digest", func() bool {
		d, ok := digestOf("agent-digest")
		return ok && d.EventSeq == 1 && d.LastEventAt != "" && d.TurnActive
	})
	stub.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: "agent-digest"}
	waitFor(t, 3*time.Second, "second observed event in digest", func() bool {
		d, ok := digestOf("agent-digest")
		return ok && d.EventSeq == 2 && !d.TurnActive
	})
	d, _ = digestOf("agent-digest")
	if d.SessionID != "sess-agent-digest" {
		t.Fatalf("digest SessionID = %q, want sess-agent-digest", d.SessionID)
	}
	if _, err := time.Parse(time.RFC3339Nano, d.LastEventAt); err != nil {
		t.Fatalf("digest LastEventAt = %q: %v", d.LastEventAt, err)
	}

	// Block the first delivery in the runtime so the second stays queued:
	// depth 1 reaches FollowupQueueMax=1 → queueFull.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	stub.sendHook = func(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
		if text == "blocked" {
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		stub.recordSend(agentID, text, mode, requestID)
		return mode, nil
	}

	ack1 := make(chan nodewire.Ack, 1)
	ack2 := make(chan nodewire.Ack, 1)
	exec.Dispatch(deliverFrame("dlv-q1", "agent-digest", "blocked", "followup", 1), replyTo(ack1))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked delivery never reached the runtime")
	}
	exec.Dispatch(deliverFrame("dlv-q2", "agent-digest", "queued", "followup", 2), replyTo(ack2))

	d, ok = digestOf("agent-digest")
	if !ok || d.QueueDepth != 1 || !d.QueueFull {
		t.Fatalf("digest while one delivery blocked = depth %d full %v (ok=%v), want depth 1 full true", d.QueueDepth, d.QueueFull, ok)
	}
	if d.LastAppliedSeq != 0 {
		t.Fatalf("LastAppliedSeq before ack = %d, want 0", d.LastAppliedSeq)
	}

	close(release)
	a1 := waitAckCh(t, ack1, "queued delivery 1")
	a2 := waitAckCh(t, ack2, "queued delivery 2")
	if a1.ErrorCode != "" || a2.ErrorCode != "" {
		t.Fatalf("delivery acks = %+v / %+v", a1, a2)
	}
	waitFor(t, 3*time.Second, "queue drains after deliveries", func() bool {
		d, ok := digestOf("agent-digest")
		return ok && d.QueueDepth == 0 && !d.QueueFull && d.LastAppliedSeq == 2
	})
}
