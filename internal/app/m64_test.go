package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// ----- M6.4 Hub-side helpers -----

func m64Snap(agentID, processState, sessionID string) nodewire.AgentSnapshot {
	return nodewire.AgentSnapshot{
		AgentID:      agentID,
		ProcessState: processState,
		SessionID:    sessionID,
		Status:       shared.AgentIdle,
	}
}

func m64SnapshotFrame(t *testing.T, agents ...nodewire.AgentSnapshot) nodewire.Frame {
	t.Helper()
	payload, err := json.Marshal(nodewire.Snapshot{Agents: agents})
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return nodewire.Frame{Type: nodewire.TypeNodeSnapshot, Payload: payload}
}

func m64CreateLeader(t *testing.T, env *appEnv) (agentID, roomID string) {
	t.Helper()
	res, err := env.app.CreateLeader(context.Background(), shared.CreateAgentInput{
		Name: "Leader A", Runtime: shared.RuntimeFake,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	return res.Agent.ID, res.RoomID
}

func m64WaitDeliveries(t *testing.T, env *appEnv, agentID, status string, min int) []shared.Delivery {
	t.Helper()
	var out []shared.Delivery
	waitUntil(t, "delivery "+status+" for "+agentID, func() bool {
		rows, err := env.store.ListDeliveriesByStatus(context.Background(), status, 100)
		if err != nil {
			return false
		}
		out = out[:0]
		for _, r := range rows {
			if r.AgentID == agentID {
				out = append(out, r)
			}
		}
		return len(out) >= min
	})
	return out
}

// ----- snapshot → Agent API projections -----

func TestM64SnapshotProjectionAndFullReplace(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "node-a", `{"runtimes":[{"id":"fake","version":"in-process"}]}`, nil)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)

	// hello.Agents is a full snapshot: sleeping + session → resumable.
	env.app.HandleNodeHello(node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion,
		Agents:   []nodewire.AgentSnapshot{m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-1")},
	})
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	checks := []struct {
		what string
		got  string
		want string
	}{
		{"agent.processState", detail.Agent.ProcessState, nodewire.ProcessStateSleeping},
		{"agent.sessionState", detail.Agent.SessionState, shared.SessionStateResumable},
		{"agent.nodeStatus", detail.Agent.NodeStatus, shared.NodeOnline},
		{"agent.nodeName", detail.Agent.NodeName, "node-a"},
		{"detail.processState", detail.ProcessState, nodewire.ProcessStateSleeping},
		{"detail.sessionState", detail.SessionState, shared.SessionStateResumable},
		{"detail.nodeStatus", detail.NodeStatus, shared.NodeOnline},
		{"detail.nodeName", detail.NodeName, "node-a"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Fatalf("%s = %q, want %q", c.what, c.got, c.want)
		}
	}

	// The list API decorateAgent projection exposes the same fields.
	list, err := env.app.ListAgentsFiltered(ctx, "", "")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListAgentsFiltered = %d err=%v", len(list), err)
	}
	if list[0].ProcessState != nodewire.ProcessStateSleeping || list[0].SessionState != shared.SessionStateResumable ||
		list[0].NodeStatus != shared.NodeOnline || list[0].NodeName != "node-a" {
		t.Fatalf("list projection = %+v", list[0])
	}

	// node.agent.snapshot frame (full replace): active + new session → live.
	env.app.HandleNodeFrame(node.ID, m64SnapshotFrame(t, m64Snap(agentID, nodewire.ProcessStateActive, "sess-2")))
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != nodewire.ProcessStateActive || detail.Agent.SessionState != shared.SessionStateLive {
		t.Fatalf("after active snapshot: processState=%q sessionState=%q", detail.Agent.ProcessState, detail.Agent.SessionState)
	}

	// stopped + session → resumable (Node restart state).
	env.app.HandleNodeFrame(node.ID, m64SnapshotFrame(t, m64Snap(agentID, nodewire.ProcessStateStopped, "sess-2")))
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != nodewire.ProcessStateStopped || detail.Agent.SessionState != shared.SessionStateResumable {
		t.Fatalf("after stopped snapshot: processState=%q sessionState=%q", detail.Agent.ProcessState, detail.Agent.SessionState)
	}

	// Empty snapshot clears the old per-agent projection (replace-all, not a merge).
	env.app.HandleNodeFrame(node.ID, m64SnapshotFrame(t))
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != "" {
		t.Fatalf("empty snapshot kept stale processState = %q", detail.Agent.ProcessState)
	}
	// DB has no session in this test → missing (old live/resumable values gone).
	if detail.Agent.SessionState != shared.SessionStateMissing {
		t.Fatalf("after empty snapshot sessionState = %q, want missing", detail.Agent.SessionState)
	}
	// A hello without Agents (old Node / fresh connection) also clears this node.
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{m64Snap(agentID, nodewire.ProcessStateActive, "sess-3")}})
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.SessionState != shared.SessionStateLive {
		t.Fatalf("hello replace: sessionState = %q, want live", detail.Agent.SessionState)
	}
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion})
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != "" || detail.Agent.SessionState != shared.SessionStateMissing {
		t.Fatalf("empty hello did not clear projection: processState=%q sessionState=%q", detail.Agent.ProcessState, detail.Agent.SessionState)
	}
}

func mustM64Detail(t *testing.T, env *appEnv, agentID string) shared.AgentDetail {
	t.Helper()
	d, err := env.app.GetAgentDetail(context.Background(), agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	return d
}

func TestM64SessionStateDerivation(t *testing.T) {
	cases := []struct {
		process, session, want string
	}{
		{nodewire.ProcessStateActive, "sess", shared.SessionStateLive},
		{nodewire.ProcessStateSleeping, "sess", shared.SessionStateResumable},
		{nodewire.ProcessStateStopped, "sess", shared.SessionStateResumable},
		{"", "sess", shared.SessionStateResumable},
		{nodewire.ProcessStateActive, "", shared.SessionStateMissing},
		{nodewire.ProcessStateSleeping, "", shared.SessionStateMissing},
		{"", "", shared.SessionStateMissing},
	}
	for _, c := range cases {
		if got := deriveSessionState(c.process, c.session); got != c.want {
			t.Fatalf("deriveSessionState(%q, %q) = %q, want %q", c.process, c.session, got, c.want)
		}
	}
}

func TestM64NodeStatusProjection(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "node-proj", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)

	detail := mustM64Detail(t, env, agentID)
	if detail.Agent.NodeName != "node-proj" || detail.Agent.NodeStatus != shared.NodeOnline {
		t.Fatalf("initial node projection = name:%q status:%q", detail.Agent.NodeName, detail.Agent.NodeStatus)
	}
	// P1-D: decorateNode prefers in-process connection evidence when present.
	// Clear it here so this test keeps pinning the legacy DB TTL fallback.
	env.app.nodeEvidenceMu.Lock()
	delete(env.app.nodeEvidence, node.ID)
	env.app.nodeEvidenceMu.Unlock()
	// recently_lost: last seen > 45s but <= 5min.
	lost := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	if err := env.store.UpdateNodeHeartbeat(ctx, node.ID, "test", "linux", "amd64", `{"runtimes":[{"id":"fake"}]}`, lost); err != nil {
		t.Fatalf("age node last_seen: %v", err)
	}
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.NodeStatus != shared.NodeRecentlyLost {
		t.Fatalf("nodeStatus = %q, want recently_lost", detail.Agent.NodeStatus)
	}
	// offline: last seen > 5min.
	offline := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	_ = env.store.UpdateNodeHeartbeat(ctx, node.ID, "test", "linux", "amd64", `{"runtimes":[{"id":"fake"}]}`, offline)
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.NodeStatus != shared.NodeOffline {
		t.Fatalf("nodeStatus = %q, want offline", detail.Agent.NodeStatus)
	}
	// revoked overrides liveness.
	if _, err := env.store.RevokeNode(ctx, node.ID, nowString()); err != nil {
		t.Fatalf("revoke node: %v", err)
	}
	detail = mustM64Detail(t, env, agentID)
	if detail.Agent.NodeStatus != shared.NodeRevoked {
		t.Fatalf("nodeStatus = %q, want revoked", detail.Agent.NodeStatus)
	}
	if detail.Agent.NodeName != "node-proj" {
		t.Fatalf("nodeName after revoke = %q", detail.Agent.NodeName)
	}
}

// TestM64AckProcessStateUpdatesProjection: a successful deliver ack carrying
// Ack.ProcessState/SessionID updates the in-memory projection immediately.
func TestM64AckProcessStateUpdatesProjection(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-ack", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-old"),
	}})
	// DB idle (allows auto-wake); current snapshot sleeping.
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "", nowString()); err != nil {
		t.Fatalf("set idle: %v", err)
	}

	conn.onSend = func(frame nodewire.Frame) {
		switch frame.Type {
		case nodewire.TypeAgentStart:
			payload, _ := json.Marshal(nodewire.Ack{
				CommandID: frame.ID, SessionID: "sess-old", RuntimeVersion: "fake-1",
				ProcessState: nodewire.ProcessStateActive,
			})
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		case nodewire.TypeAgentDeliver:
			payload, _ := json.Marshal(nodewire.Ack{
				CommandID: frame.ID, DeliveryID: frame.ID, AppliedMode: string(runtime.ModeFollowup),
				SessionID: "sess-ack", RuntimeVersion: "fake-2", ProcessState: nodewire.ProcessStateActive,
			})
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
	}

	if _, err := env.app.sendDelivery(ctx, agentID, "hello ack", "dlv-ack-1"); err != nil {
		t.Fatalf("sendDelivery: %v", err)
	}
	detail := mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != nodewire.ProcessStateActive || detail.Agent.SessionState != shared.SessionStateLive {
		t.Fatalf("ack projection: processState=%q sessionState=%q", detail.Agent.ProcessState, detail.Agent.SessionState)
	}
	// ack.SessionID fed the broker projection (snapshot session replaced).
	if got := env.app.broker.SessionID(agentID); got != "sess-ack" {
		t.Fatalf("broker session after ack = %q, want sess-ack", got)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("pre-wake start frames = %d, want 1", len(starts))
	}
}

// ----- implicit wake on delivery -----

func TestM64AutoWakeOnSnapshotNonActive(t *testing.T) {
	for _, state := range []string{nodewire.ProcessStateSleeping, nodewire.ProcessStateStopped} {
		t.Run(state, func(t *testing.T) {
			env := newNodeModeEnv(t)
			ctx := context.Background()
			conn := &fakeNodeConn{}
			node := addTestNode(t, env, "node-wake", `{"runtimes":[{"id":"fake"}]}`, conn)
			env.app.SetLocalNodeID(node.ID)
			agentID, roomID := m64CreateLeader(t, env)

			// Visible DB status is idle with a session, but the node snapshot says
			// the process is not active (sleeping after idle TTL / stopped after a
			// Node restart). Do NOT call StartAgent: setup mirrors real state.
			if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-db", nowString()); err != nil {
				t.Fatalf("set idle+session: %v", err)
			}
			env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
				m64Snap(agentID, state, "sess-db"),
			}})

			if _, err := env.bossText(roomID, "wake and reply", ""); err != nil {
				t.Fatalf("bossText: %v", err)
			}
			m64WaitDeliveries(t, env, agentID, "applied", 1)

			// Exactly one hub.agent.start with the DB session id, then a deliver.
			starts := conn.framesOfType(nodewire.TypeAgentStart)
			if len(starts) != 1 {
				t.Fatalf("hub.agent.start frames = %d, want 1", len(starts))
			}
			var start nodewire.AgentStart
			if err := json.Unmarshal(starts[0].Payload, &start); err != nil {
				t.Fatalf("decode start: %v", err)
			}
			if start.AgentID != agentID || start.Spec.SessionID != "sess-db" {
				t.Fatalf("auto-wake start = agent:%q session:%q, want %q/sess-db", start.AgentID, start.Spec.SessionID, agentID)
			}
			delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
			if len(delivers) != 1 {
				t.Fatalf("deliver frames = %d, want 1", len(delivers))
			}
			var deliver nodewire.AgentDeliver
			if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil || !strings.Contains(deliver.Text, "wake and reply") {
				t.Fatalf("deliver payload = %+v err=%v", deliver, err)
			}
			// The visible DB status is NOT changed by implicit wake.
			agent, _, _ := env.store.GetAgent(ctx, agentID)
			if agent.Status != shared.AgentIdle {
				t.Fatalf("DB agent status after auto-wake = %q, want idle (not starting/stopped)", agent.Status)
			}
			detail := mustM64Detail(t, env, agentID)
			if detail.Agent.ProcessState != nodewire.ProcessStateActive || detail.Agent.SessionState != shared.SessionStateLive {
				t.Fatalf("after auto-wake projection: processState=%q sessionState=%q", detail.Agent.ProcessState, detail.Agent.SessionState)
			}
		})
	}
}

func TestM64AutoWakeSkippedForExplicitNonRunnableStatus(t *testing.T) {
	for _, status := range []string{shared.AgentStopped, shared.AgentCreated, shared.AgentError, shared.AgentArchived} {
		t.Run(status, func(t *testing.T) {
			env := newNodeModeEnv(t)
			ctx := context.Background()
			conn := &fakeNodeConn{}
			node := addTestNode(t, env, "node-nowake", `{"runtimes":[{"id":"fake"}]}`, conn)
			env.app.SetLocalNodeID(node.ID)
			agentID, roomID := m64CreateLeader(t, env)

			if err := env.store.UpdateAgentStatus(ctx, agentID, status, "sess-x", nowString()); err != nil {
				t.Fatalf("set status %s: %v", status, err)
			}
			// Snapshot explicitly says sleeping (would be wake-able if DB status allowed).
			env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
				m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-x"),
			}})

			if _, err := env.bossText(roomID, "do not wake me", ""); err != nil {
				t.Fatalf("bossText: %v", err)
			}
			// Give the dispatcher time to flush its window.
			time.Sleep(180 * time.Millisecond)

			if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
				t.Fatalf("status %s was auto-woken: hub.agent.start frames = %d", status, len(starts))
			}
			agent, _, _ := env.store.GetAgent(ctx, agentID)
			if agent.Status != status {
				t.Fatalf("DB status changed from %s to %s", status, agent.Status)
			}
		})
	}
}

func TestM64SnapshotActiveSkipsExtraStart(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-active", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)

	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-a", nowString())
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateActive, "sess-a"),
	}})
	if _, err := env.bossText(roomID, "active already", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "applied", 1)
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("snapshot active must not send an extra hub.agent.start (got %d)", len(starts))
	}
	if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 1 {
		t.Fatalf("deliver frames = %d, want 1", len(delivers))
	}
}

// TestM64AutoWakeOnAgentNotRunningOnce: snapshot unknown, first deliver ack is
// AGENT_NOT_RUNNING while DB status is idle → one implicit hub.agent.start and
// one deliver retry; the delivery then succeeds.
func TestM64AutoWakeOnAgentNotRunningOnce(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-nr", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-nr", nowString())

	var mu sync.Mutex
	started := false
	conn.onSend = func(frame nodewire.Frame) {
		mu.Lock()
		wasStarted := started
		if frame.Type == nodewire.TypeAgentStart {
			started = true
		}
		mu.Unlock()
		var ack nodewire.Ack
		ok := true
		switch frame.Type {
		case nodewire.TypeAgentDeliver:
			if !wasStarted {
				ack = nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeAgentNotRunning, Error: "agent is not running"}
			} else {
				ack, ok = autoAckNodeReply(frame)
			}
		default:
			ack, ok = autoAckNodeReply(frame)
		}
		if !ok {
			return
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}

	if _, err := env.bossText(roomID, "are you there", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "applied", 1)

	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("hub.agent.start frames = %d, want 1", len(starts))
	}
	if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 2 {
		t.Fatalf("deliver frames = %d, want 2 (initial AGENT_NOT_RUNNING + one retry)", len(delivers))
	}
	agent, _, _ := env.store.GetAgent(ctx, agentID)
	if agent.Status != shared.AgentIdle {
		t.Fatalf("DB status after wake = %q, want idle", agent.Status)
	}
}

// TestM64AgentNotRunningWakesAtMostOnce: if the node keeps answering
// AGENT_NOT_RUNNING after the implicit wake, the Hub retries at most once
// (no wake storm / infinite loop) and the delivery fails with the ack code.
func TestM64AgentNotRunningWakesAtMostOnce(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-bad", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-bad", nowString())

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

	if _, err := env.bossText(roomID, "still there?", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	// M6.5: AGENT_NOT_RUNNING while DB status is still idle/running is a
	// transport-class error → the row stays pending (replay later), not failed.
	// The ack/retry is processed asynchronously: wait for the pending row to
	// carry the transport-class error instead of racing the initial insert.
	var pending []shared.Delivery
	waitUntil(t, "pending delivery with AGENT_NOT_RUNNING", func() bool {
		rows := m65RowsOf(env, agentID, "pending")
		if len(rows) != 1 || !strings.Contains(rows[0].LastError, shared.CodeAgentNotRunning) {
			return false
		}
		pending = rows
		return true
	})
	if len(pending) != 1 || !strings.Contains(pending[0].LastError, shared.CodeAgentNotRunning) {
		t.Fatalf("pending delivery = %+v, want AGENT_NOT_RUNNING last error", pending)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(ctx, "failed", 10); len(failed) != 0 {
		t.Fatalf("transport-class AGENT_NOT_RUNNING must not finalise failed: %+v", failed)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("hub.agent.start frames = %d, want 1 (single wake attempt)", len(starts))
	}
	if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 2 {
		t.Fatalf("deliver frames = %d, want 2 (first + one retry only)", len(delivers))
	}
}

// TestM64ConcurrentDeliveryWakesOnce: two concurrent deliveries for the same
// sleeping agent issue exactly one implicit hub.agent.start.
func TestM64ConcurrentDeliveryWakesOnce(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-conc", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-c", nowString())
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-c"),
	}})

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i, id := range []string{"dlv-conc-a", "dlv-conc-b"} {
		wg.Add(1)
		go func(i int, requestID string) {
			defer wg.Done()
			<-start
			_, err := env.app.sendDelivery(ctx, agentID, "concurrent wake "+requestID, requestID)
			errs <- err
		}(i, id)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent sendDelivery: %v", err)
		}
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("concurrent deliveries sent %d hub.agent.start frames, want exactly 1", len(starts))
	}
	if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 2 {
		t.Fatalf("deliver frames = %d, want 2", len(delivers))
	}
	detail := mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != nodewire.ProcessStateActive || detail.Agent.SessionState != shared.SessionStateLive {
		t.Fatalf("after concurrent wake: processState=%q sessionState=%q", detail.Agent.ProcessState, detail.Agent.SessionState)
	}
}

// TestM64WakeTimeoutMapsToWakeTimeout: a start ack timeout during implicit wake
// is surfaced as WAKE_TIMEOUT (HTTP 504) and does not change DB status.
func TestM64WakeTimeoutMapsToWakeTimeout(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{onSend: func(nodewire.Frame) {}} // accepts frames, never acks
	node := addTestNode(t, env, "node-timeout", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	env.app.broker.startAckTimeout = 40 * time.Millisecond
	agentID, _ := m64CreateLeader(t, env)
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-t", nowString())
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-t"),
	}})

	_, err := env.app.sendDelivery(ctx, agentID, "wake timeout", "dlv-timeout-1")
	if err == nil {
		t.Fatalf("expected WAKE_TIMEOUT")
	}
	se, ok := shared.AsError(err)
	if !ok || se.Code != shared.CodeWakeTimeout {
		t.Fatalf("error = %v, want %s", err, shared.CodeWakeTimeout)
	}
	if got := shared.HTTPStatus(se.Code); got != 504 {
		t.Fatalf("HTTPStatus(WAKE_TIMEOUT) = %d, want 504", got)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("start frames = %d, want 1", len(starts))
	}
	agent, _, _ := env.store.GetAgent(ctx, agentID)
	if agent.Status != shared.AgentIdle {
		t.Fatalf("DB status after wake timeout = %q, want idle", agent.Status)
	}
}
