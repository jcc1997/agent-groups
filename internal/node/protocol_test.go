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
	"agent-groups/internal/protocol"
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
	start := startFrame("cmd_epoch", "leader-epoch", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "leader-epoch",
			Runtime: "fake",
		},
	})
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
		nodewire.AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID:          "agent-digest",
				Runtime:          "fake",
				FollowupQueueMax: 1,
			},
		}))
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

// TestExecutorHealthDigestCarriesTurnTokenAndRev verifies the additive digest
// fields the Hub reconciler binds auto-cancel to (CODE-07 / RT-15): the digest
// carries the active turn's token and rev, clears the token when the turn
// ends, and gives a new turn a new token; JSON omits them when empty and old
// digests without them decode as no token.
func TestExecutorHealthDigestCarriesTurnTokenAndRev(t *testing.T) {
	stub := newStubBackend()
	exec := newExecutor(stub, filepath.Join(t.TempDir(), "root"), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	const agentID = "agent-digest-token"
	digestOf := func() nodewire.AgentDigest {
		for _, d := range exec.HealthDigest() {
			if d.AgentID == agentID {
				return d
			}
		}
		t.Fatalf("digest for %s missing", agentID)
		return nodewire.AgentDigest{}
	}
	if ack := dispatchAck(t, exec, startFrame("cmd-digest-start", agentID,
		nodewire.AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: agentID,
				Runtime: "fake",
			},
		})); ack.ErrorCode != "" {
		t.Fatalf("start: %+v", ack)
	}
	stub.mu.Lock()
	stub.states[agentID] = runtime.StateRunning
	stub.mu.Unlock()
	if d := digestOf(); d.TurnActive || d.TurnToken != "" {
		t.Fatalf("idle digest = %+v, want inactive without token", d)
	}

	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "turn-1"}
	var rev1 int64
	waitFor(t, 3*time.Second, "digest carries turn-1 token", func() bool {
		d := digestOf()
		if d.TurnActive && d.TurnToken == "turn-1" && d.TurnRev > 0 {
			rev1 = d.TurnRev
			return true
		}
		return false
	})
	raw, err := json.Marshal(digestOf())
	if err != nil {
		t.Fatalf("marshal digest: %v", err)
	}
	if !strings.Contains(string(raw), `"turnToken":"turn-1"`) || !strings.Contains(string(raw), `"turnRev":`) {
		t.Fatalf("digest JSON missing turnToken/turnRev: %s", raw)
	}

	stub.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, TurnID: "turn-1"}
	waitFor(t, 3*time.Second, "digest clears token after turn.finished", func() bool {
		d := digestOf()
		return !d.TurnActive && d.TurnToken == ""
	})
	stub.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID, TurnID: "turn-2"}
	waitFor(t, 3*time.Second, "digest carries new turn-2 token", func() bool {
		d := digestOf()
		return d.TurnActive && d.TurnToken == "turn-2" && d.TurnRev > rev1
	})

	// Old digest JSON without the additive fields decodes as no token/rev.
	var legacy nodewire.AgentDigest
	if err := json.Unmarshal([]byte(`{"agentId":"a1","turnActive":true}`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy digest: %v", err)
	}
	if legacy.TurnToken != "" || legacy.TurnRev != 0 {
		t.Fatalf("legacy digest decoded token=%q rev=%d, want zero", legacy.TurnToken, legacy.TurnRev)
	}
	// Empty additive fields stay omitted for old peers.
	legacyOut, err := json.Marshal(nodewire.AgentDigest{AgentID: "a1"})
	if err != nil || strings.Contains(string(legacyOut), "turnToken") || strings.Contains(string(legacyOut), "turnRev") {
		t.Fatalf("empty digest emitted optional fields: %s err=%v", legacyOut, err)
	}

	// A stale bound cancel (turn-1) is a no-op for turn-2 and never falls back
	// to unconditional Cancel; the matching token cancels turn-2.
	stub.mu.Lock()
	stub.cancelTurnHook = func(_ context.Context, _ string, expected string) (bool, error) {
		return expected == "turn-2", nil
	}
	stub.mu.Unlock()
	cancelFrame := func(cmdID, token string) nodewire.Frame {
		return nodewire.Frame{
			ID: cmdID, Type: nodewire.TypeAgentCancel,
			Payload: mustJSON(nodewire.AgentCancel{CommandID: cmdID, AgentID: agentID, ExpectedTurnToken: token}),
		}
	}
	stale := dispatchAck(t, exec, cancelFrame("cmd-digest-cancel-stale", "turn-1"))
	if stale.ErrorCode != "" || stale.Cancelled == nil || *stale.Cancelled {
		t.Fatalf("stale bound cancel ack = %+v, want success cancelled=false", stale)
	}
	if stale.TurnToken != "turn-2" {
		t.Fatalf("stale bound cancel ack turnToken = %q, want turn-2 preserved", stale.TurnToken)
	}
	if got := stub.unconditionalCancelCount(); got != 0 {
		t.Fatalf("stale bound cancel fell back to unconditional Cancel %d time(s)", got)
	}
	match := dispatchAck(t, exec, cancelFrame("cmd-digest-cancel-match", "turn-2"))
	if match.ErrorCode != "" || match.Cancelled == nil || !*match.Cancelled {
		t.Fatalf("matching bound cancel ack = %+v, want cancelled=true", match)
	}
	if got := stub.unconditionalCancelCount(); got != 0 {
		t.Fatalf("matching bound cancel fell back to unconditional Cancel %d time(s)", got)
	}
}
