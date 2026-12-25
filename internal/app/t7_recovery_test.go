package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// 4-T7: disconnect/reconnect, hub restart, model timeout continuation and no
// false-idle checks, plus the two T6 low-risk residuals (explicit degraded=false
// / accepted-followup replay, monotonic turnActive ordering).

func t7SetNodeAck(t *testing.T, env *appEnv, nodeID string, conn *fakeNodeConn, ackFn func(nodewire.Frame) (nodewire.Ack, bool)) {
	t.Helper()
	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {
		ack, ok := ackFn(frame)
		if !ok {
			return
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	conn.mu.Unlock()
}

// t7EchoSessionAck is autoAckNodeReply but echoes an explicit Spec.SessionID
// on agent.start (like a real node resuming the DB session) instead of always
// inventing sess-<agentId>.
func t7EchoSessionAck(frame nodewire.Frame) (nodewire.Ack, bool) {
	ack, ok := autoAckNodeReply(frame)
	if !ok {
		return nodewire.Ack{}, false
	}
	if frame.Type == nodewire.TypeAgentStart {
		var p nodewire.AgentStart
		if json.Unmarshal(frame.Payload, &p) == nil && strings.TrimSpace(p.Spec.SessionID) != "" {
			ack.SessionID = p.Spec.SessionID
		}
	}
	return ack, true
}

func t7DeliverFrameTexts(t *testing.T, conn *fakeNodeConn) []string {
	t.Helper()
	frames := conn.framesOfType(nodewire.TypeAgentDeliver)
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			t.Fatalf("decode deliver frame: %v", err)
		}
		out = append(out, p.Text)
	}
	return out
}

func t7StartSessions(t *testing.T, conn *fakeNodeConn) []string {
	t.Helper()
	frames := conn.framesOfType(nodewire.TypeAgentStart)
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		var p nodewire.AgentStart
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			t.Fatalf("decode start frame: %v", err)
		}
		out = append(out, p.Spec.SessionID)
	}
	return out
}

func t7WaitStatus(t *testing.T, env *appEnv, agentID, want string) {
	t.Helper()
	waitUntil(t, "agent "+agentID+" status="+want, func() bool {
		ag, found, err := env.store.GetAgent(context.Background(), agentID)
		return err == nil && found && ag.Status == want
	})
}

// t7NodeModeEnv builds a node-mode app with pending auto-drain pushed far into
// the future so disconnect/restart tests deterministically drive the replay
// path instead of racing a background retry.
func t7NodeModeEnv(t *testing.T) *appEnv {
	t.Helper()
	env := newAppEnvOpts(t, func(d *Deps) {
		d.Runtime = nil
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 0
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled: nodeExecution=%v broker=%v", env.app.nodeExecution, env.app.broker)
	}
	return env
}

// t7WaitOfflinePendingSettled waits until the in-flight offline delivery
// attempt has failed to pending (NODE_OFFLINE), so reconnect/restart starts
// from a deterministic persisted row instead of racing the first attempt.
func t7WaitOfflinePendingSettled(t *testing.T, env *appEnv, agentID string) shared.Delivery {
	t.Helper()
	var out shared.Delivery
	waitUntil(t, "offline pending settled for "+agentID, func() bool {
		rows := m65RowsOf(env, agentID, shared.DeliveryPending)
		if len(rows) != 1 || !strings.Contains(rows[0].LastError, "NODE_OFFLINE") {
			return false
		}
		out = rows[0]
		return true
	})
	return out
}

// TestT7HelloReconcileStatusMapping exercises the hello reconcile transition
// table, especially that a confirmed running turn keeps/restores DB `running`
// instead of falsely reporting idle while a turn is in progress.
func TestT7HelloReconcileStatusMapping(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-hello-map", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)

	type rc struct {
		name       string
		initial    string
		snapState  string
		inSnapshot bool
		turnActive *bool
		status     string
		want       string
	}
	none := (*bool)(nil)
	yes := boolPtrFlag(true)
	no := boolPtrFlag(false)
	cases := []rc{
		{"running-active-turn", shared.AgentRunning, nodewire.ProcessStateActive, true, yes, "", shared.AgentRunning},
		{"stalled-active-turn", shared.AgentStalled, nodewire.ProcessStateActive, true, yes, "", shared.AgentRunning},
		{"starting-active-turn", shared.AgentStarting, nodewire.ProcessStateActive, true, yes, "", shared.AgentRunning},
		{"stalled-active-explicit-idle", shared.AgentStalled, nodewire.ProcessStateActive, true, no, "", shared.AgentIdle},
		{"running-active-explicit-idle", shared.AgentRunning, nodewire.ProcessStateActive, true, no, "", shared.AgentIdle},
		{"stalled-active-old-no-turn", shared.AgentStalled, nodewire.ProcessStateActive, true, none, "", shared.AgentIdle},
		{"running-active-old-no-turn", shared.AgentRunning, nodewire.ProcessStateActive, true, none, "", shared.AgentRunning},
		{"stalled-active-legacy-status-running", shared.AgentStalled, nodewire.ProcessStateActive, true, none, shared.AgentRunning, shared.AgentRunning},
		{"running-active-legacy-status-running", shared.AgentRunning, nodewire.ProcessStateActive, true, none, shared.AgentRunning, shared.AgentRunning},
		{"running-sleeping", shared.AgentRunning, nodewire.ProcessStateSleeping, true, no, "", shared.AgentStalled},
		{"starting-sleeping", shared.AgentStarting, nodewire.ProcessStateSleeping, true, none, "", shared.AgentStalled},
		{"stalled-sleeping", shared.AgentStalled, nodewire.ProcessStateSleeping, true, none, "", shared.AgentStalled},
		{"running-absent", shared.AgentRunning, "", false, none, "", shared.AgentStalled},
		{"starting-absent", shared.AgentStarting, "", false, none, "", shared.AgentStalled},
		{"stalled-absent", shared.AgentStalled, "", false, none, "", shared.AgentStalled},
		{"idle-active", shared.AgentIdle, nodewire.ProcessStateActive, true, yes, "", shared.AgentRunning},
		{"idle-active-no-process-turn", shared.AgentIdle, "", true, yes, "", shared.AgentRunning},
		{"running-old-status-idle", shared.AgentRunning, nodewire.ProcessStateActive, true, none, shared.AgentIdle, shared.AgentIdle},
		{"running-old-status-idle-no-process", shared.AgentRunning, "", true, none, shared.AgentIdle, shared.AgentIdle},
		{"starting-old-status-idle", shared.AgentStarting, nodewire.ProcessStateActive, true, none, shared.AgentIdle, shared.AgentIdle},
		{"stalled-old-status-idle", shared.AgentStalled, "", true, none, shared.AgentIdle, shared.AgentIdle},
		{"idle-sleeping", shared.AgentIdle, nodewire.ProcessStateSleeping, true, none, "", shared.AgentIdle},
		{"starting-active-no-turn", shared.AgentStarting, nodewire.ProcessStateActive, true, none, "", shared.AgentIdle},
		{"stopped-active-turn", shared.AgentStopped, nodewire.ProcessStateActive, true, yes, "", shared.AgentStopped},
		{"error-active-turn", shared.AgentError, nodewire.ProcessStateActive, true, yes, "", shared.AgentError},
		{"created-active-turn", shared.AgentCreated, nodewire.ProcessStateActive, true, yes, "", shared.AgentCreated},
		{"archived-sleeping", shared.AgentArchived, nodewire.ProcessStateSleeping, true, none, "", shared.AgentArchived},
	}

	ids := map[string]string{}
	sessions := map[string]string{}
	snaps := make([]nodewire.AgentSnapshot, 0, len(cases))
	for _, c := range cases {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "T7 " + c.name, Runtime: shared.RuntimeFake})
		if err != nil {
			t.Fatalf("create %s: %v", c.name, err)
		}
		ids[c.name] = res.Agent.ID
		sessions[c.name] = "sess-t7-" + c.name
		if err := env.store.UpdateAgentStatus(ctx, res.Agent.ID, c.initial, sessions[c.name], nowString()); err != nil {
			t.Fatalf("seed %s: %v", c.name, err)
		}
		if c.inSnapshot {
			snap := nodewire.AgentSnapshot{
				AgentID:      res.Agent.ID,
				ProcessState: c.snapState,
				SessionID:    sessions[c.name],
				Status:       c.status,
				TurnActive:   c.turnActive,
			}
			snaps = append(snaps, snap)
		}
	}

	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: snaps})
	for _, c := range cases {
		ag, found, err := env.store.GetAgent(ctx, ids[c.name])
		if err != nil || !found {
			t.Fatalf("get %s: found=%v err=%v", c.name, found, err)
		}
		if ag.Status != c.want {
			t.Fatalf("hello reconcile %s (%s + process=%q inSnapshot=%v TurnActive=%v status=%q) = %q, want %q",
				c.name, c.initial, c.snapState, c.inSnapshot, c.turnActive, c.status, ag.Status, c.want)
		}
		if ag.SessionID != sessions[c.name] {
			t.Fatalf("hello reconcile %s changed session to %q, want %q", c.name, ag.SessionID, sessions[c.name])
		}
	}
	if frames := conn.framesOfType(nodewire.TypeAgentStart); len(frames) != 0 {
		t.Fatalf("hello reconcile auto-started %d agent(s)", len(frames))
	}
	if frames := conn.framesOfType(nodewire.TypeAgentDeliver); len(frames) != 0 {
		t.Fatalf("hello reconcile delivered to %d agent(s)", len(frames))
	}
}

// Scenario A: node disconnects mid-turn. DB status stays running, pending
// messages persist, and node.hello with an active running turn restores running
// and delivers the pending message exactly once (no false idle, no duplicates).
func TestT7DisconnectMidTurnKeepsRunningPendingDeliversOnce(t *testing.T) {
	env := t7NodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-disconnect", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	t7SetNodeAck(t, env, node.ID, conn, t7EchoSessionAck)

	leaderID, roomID := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-t7-a", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-t7-a")
	snap.Status = shared.AgentRunning
	snap.TurnActive = boolPtrFlag(true)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})
	sendNodeEvent(t, env, node.ID, nodewire.AgentEvent{AgentID: leaderID, Type: string(runtime.EventTurnStarted), SessionID: "sess-t7-a"})

	// Disconnect while the turn is running.
	env.app.UnregisterNodeConnection(node.ID, conn)
	detail, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("detail after disconnect: %v", err)
	}
	if detail.Agent.Status != shared.AgentRunning {
		t.Fatalf("DB status after disconnect = %q, want running", detail.Agent.Status)
	}
	if detail.Agent.NodeStatus != shared.NodeOffline {
		t.Fatalf("node status after disconnect = %q, want offline", detail.Agent.NodeStatus)
	}

	// Messages sent during the disconnect persist pending, never failed/idle.
	if _, err := env.bossText(roomID, "offline mid-turn message", ""); err != nil {
		t.Fatalf("bossText offline: %v", err)
	}
	pendingRow := t7WaitOfflinePendingSettled(t, env, leaderID)
	if pendingRow.Seq <= 0 {
		t.Fatalf("offline pending row = %+v, want seq", pendingRow)
	}
	pending := []shared.Delivery{pendingRow}
	if got := env.agent(leaderID).Status; got != shared.AgentRunning {
		t.Fatalf("DB status while offline with pending = %q, want running", got)
	}
	if failed := m65RowsOf(env, leaderID, "failed"); len(failed) != 0 {
		t.Fatalf("offline pending failed: %+v", failed)
	}
	if cur, _ := env.store.CursorGet(ctx, leaderID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced while offline: %d", cur)
	}

	// Reconnect + hello: the turn is still running on the node.
	env.app.RegisterNodeConnection(node.ID, conn)
	hi := nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{{
		AgentID: leaderID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-t7-a",
		Status: shared.AgentRunning, TurnActive: boolPtrFlag(true), LastAppliedSeq: 0,
	}}}
	env.app.HandleNodeHello(node.ID, hi)
	applied := waitAppliedDeliveries(t, env, leaderID, 1)
	if len(applied) != 1 || applied[0].ID != pending[0].ID || applied[0].Seq != pending[0].Seq {
		t.Fatalf("applied after reconnect = %+v, want original pending %+v", applied, pending)
	}
	if got := env.agent(leaderID).Status; got != shared.AgentRunning {
		t.Fatalf("DB status after hello with running turn = %q, want running (not idle)", got)
	}
	if ag, _, _ := env.store.GetAgent(ctx, leaderID); ag.SessionID != "sess-t7-a" {
		t.Fatalf("DB session after reconnect = %q, want sess-t7-a", ag.SessionID)
	}
	if starts := t7StartSessions(t, conn); len(starts) != 0 {
		t.Fatalf("active process should not be woken, start sessions = %v", starts)
	}
	delivers := t7DeliverFrameTexts(t, conn)
	if len(delivers) != 1 || !strings.Contains(delivers[0], "offline mid-turn message") {
		t.Fatalf("deliver frames after reconnect = %q, want exactly one message", delivers)
	}
	if cur, _ := env.store.CursorGet(ctx, leaderID, "room:"+roomID); cur <= 0 {
		t.Fatalf("cursor not repaired after applied delivery: %d", cur)
	}

	// A repeated hello (same seq) must not duplicate the delivery or status.
	env.app.HandleNodeHello(node.ID, hi)
	time.Sleep(150 * time.Millisecond)
	if got := len(conn.framesOfType(nodewire.TypeAgentDeliver)); got != 1 {
		t.Fatalf("repeated hello re-sent deliveries: %d, want 1", got)
	}
	if got := env.agent(leaderID).Status; got != shared.AgentRunning {
		t.Fatalf("repeated hello changed status to %q, want running", got)
	}
}

// Scenario A (process gone): reconnect reports sleeping/stopped -> DB enters
// recoverable stalled (never idle), auto-wake resumes the same DB session and
// the pending message is delivered once; DB converges to idle only after an
// explicit runtime ready/idle event.
func TestT7DisconnectProcessGoneStallsAndResumesSameSession(t *testing.T) {
	env := t7NodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-gone", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	t7SetNodeAck(t, env, node.ID, conn, t7EchoSessionAck)

	leaderID, roomID := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-t7-gone", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-t7-gone")
	snap.Status = shared.AgentRunning
	snap.TurnActive = boolPtrFlag(true)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	env.app.UnregisterNodeConnection(node.ID, conn)
	if _, err := env.bossText(roomID, "message while process gone", ""); err != nil {
		t.Fatalf("bossText offline: %v", err)
	}
	pending := t7WaitOfflinePendingSettled(t, env, leaderID)

	env.app.RegisterNodeConnection(node.ID, conn)
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{{
		AgentID: leaderID, ProcessState: nodewire.ProcessStateSleeping, SessionID: "sess-t7-gone",
		TurnActive: boolPtrFlag(false), LastAppliedSeq: 0,
	}}})
	applied := waitAppliedDeliveries(t, env, leaderID, 1)
	if len(applied) != 1 || applied[0].ID != pending.ID {
		t.Fatalf("applied after wake = %+v, want pending row %s", applied, pending.ID)
	}

	if got := env.agent(leaderID).Status; got != shared.AgentStalled {
		t.Fatalf("DB status after hello sleeping + wake replay = %q, want stalled until runtime confirmation", got)
	}
	starts := t7StartSessions(t, conn)
	if len(starts) != 1 || starts[0] != "sess-t7-gone" {
		t.Fatalf("auto-wake start sessions = %v, want [sess-t7-gone]", starts)
	}
	delivers := t7DeliverFrameTexts(t, conn)
	if len(delivers) != 1 || !strings.Contains(delivers[0], "message while process gone") {
		t.Fatalf("deliver frames = %q, want exactly one pending delivery", delivers)
	}
	if ag, _, _ := env.store.GetAgent(ctx, leaderID); ag.SessionID != "sess-t7-gone" {
		t.Fatalf("DB session after wake = %q, want sess-t7-gone", ag.SessionID)
	}

	// Only an explicit runtime confirmation converges the DB status to idle.
	sendNodeEvent(t, env, node.ID, nodewire.AgentEvent{
		AgentID: leaderID, Type: string(runtime.EventReady), SessionID: "sess-t7-gone",
	})
	t7WaitStatus(t, env, leaderID, shared.AgentIdle)
	if ag, _, _ := env.store.GetAgent(ctx, leaderID); ag.SessionID != "sess-t7-gone" {
		t.Fatalf("DB session after ready = %q, want sess-t7-gone", ag.SessionID)
	}

	// Repeated hello must not resend or re-wake.
	time.Sleep(120 * time.Millisecond)
	if got := len(conn.framesOfType(nodewire.TypeAgentDeliver)); got != 1 {
		t.Fatalf("deliver frames after quiescence = %d, want 1", got)
	}
}

// Scenario B: hub restarts mid-turn. Startup reconcile turns running/starting
// into stalled (never idle); preserved pending rows + messages replay once when
// the node reconnects with a running turn, restoring running and the same
// session.
func TestT7HubRestartMidTurnPendingReplaysOnceRunning(t *testing.T) {
	env := t7NodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-restart-running", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)

	leaderID, roomID := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-t7-restart", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-t7-restart")
	snap.Status = shared.AgentRunning
	snap.TurnActive = boolPtrFlag(true)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	env.app.UnregisterNodeConnection(node.ID, conn)
	if _, err := env.bossText(roomID, "pending across hub restart", ""); err != nil {
		t.Fatalf("bossText offline: %v", err)
	}
	pending := []shared.Delivery{t7WaitOfflinePendingSettled(t, env, leaderID)}
	pageBefore, err := env.app.ListMessagesPage(ctx, roomID, "", 0, 10)
	if err != nil || len(pageBefore.Messages) != 1 {
		t.Fatalf("messages before restart = %+v err=%v, want one", pageBefore.Messages, err)
	}

	env2 := m66RestartApp(t, env)
	ag, found, err := env2.store.GetAgent(ctx, leaderID)
	if err != nil || !found {
		t.Fatalf("get agent after restart: found=%v err=%v", found, err)
	}
	if ag.Status != shared.AgentStalled {
		t.Fatalf("status after hub restart = %q, want stalled (not idle)", ag.Status)
	}
	if ag.SessionID != "sess-t7-restart" {
		t.Fatalf("session after hub restart = %q, want sess-t7-restart", ag.SessionID)
	}
	if rows := m65RowsOf(env2, leaderID, "pending"); len(rows) != 1 || rows[0].ID != pending[0].ID {
		t.Fatalf("pending rows after restart = %+v, want preserved %+v", rows, pending)
	}
	pageAfter, err := env2.app.ListMessagesPage(ctx, roomID, "", 0, 10)
	if err != nil || len(pageAfter.Messages) != 1 || pageAfter.Messages[0].Content.PlainText() != "pending across hub restart" {
		t.Fatalf("messages after restart = %+v err=%v", pageAfter.Messages, err)
	}

	conn2 := &fakeNodeConn{}
	env2.app.RegisterNodeConnection(node.ID, conn2)
	t7SetNodeAck(t, env2, node.ID, conn2, t7EchoSessionAck)
	hi := nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{{
		AgentID: leaderID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-t7-restart",
		Status: shared.AgentRunning, TurnActive: boolPtrFlag(true), LastAppliedSeq: 0,
	}}}
	env2.app.HandleNodeHello(node.ID, hi)
	waitAppliedDeliveries(t, env2, leaderID, 1)

	if got := env2.agent(leaderID).Status; got != shared.AgentRunning {
		t.Fatalf("status after hello with running turn = %q, want running (not idle)", got)
	}
	if ag, _, _ := env2.store.GetAgent(ctx, leaderID); ag.SessionID != "sess-t7-restart" {
		t.Fatalf("session after reconnect = %q, want sess-t7-restart", ag.SessionID)
	}
	if starts := t7StartSessions(t, conn2); len(starts) != 0 {
		t.Fatalf("running turn should not be woken, start sessions = %v", starts)
	}
	delivers := t7DeliverFrameTexts(t, conn2)
	if len(delivers) != 1 || !strings.Contains(delivers[0], "pending across hub restart") {
		t.Fatalf("deliver frames after restart reconnect = %q, want exactly one", delivers)
	}
	if cur, _ := env2.store.CursorGet(ctx, leaderID, "room:"+roomID); cur <= 0 {
		t.Fatalf("cursor not repaired after restart replay: %d", cur)
	}

	env2.app.HandleNodeHello(node.ID, hi)
	time.Sleep(150 * time.Millisecond)
	if got := len(conn2.framesOfType(nodewire.TypeAgentDeliver)); got != 1 {
		t.Fatalf("repeated hello after restart duplicated delivery: %d", got)
	}
}

// Scenario B (stalled with pending): a hub restarted while the node process is
// gone leaves DB stalled; reconnect hello replay auto-wakes the same DB session
// and delivers the preserved pending row once. Status stays stalled (not idle)
// until the runtime confirms ready.
func TestT7HubRestartStalledPendingAutoWakesSameSession(t *testing.T) {
	env := t7NodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-restart-wake", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)

	leaderID, roomID := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-t7-wake", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	env.app.UnregisterNodeConnection(node.ID, conn)
	if _, err := env.bossText(roomID, "pending while hub down", ""); err != nil {
		t.Fatalf("bossText offline: %v", err)
	}
	t7WaitOfflinePendingSettled(t, env, leaderID)

	env2 := m66RestartApp(t, env)
	if got := env2.agent(leaderID).Status; got != shared.AgentStalled {
		t.Fatalf("status after hub restart = %q, want stalled", got)
	}
	if rows := m65RowsOf(env2, leaderID, "pending"); len(rows) != 1 {
		t.Fatalf("pending rows after restart = %+v, want one", rows)
	}

	conn2 := &fakeNodeConn{}
	env2.app.RegisterNodeConnection(node.ID, conn2)
	t7SetNodeAck(t, env2, node.ID, conn2, t7EchoSessionAck)
	env2.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{{
		AgentID: leaderID, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-t7-wake",
		TurnActive: boolPtrFlag(false), LastAppliedSeq: 0,
	}}})
	waitAppliedDeliveries(t, env2, leaderID, 1)

	if got := env2.agent(leaderID).Status; got != shared.AgentStalled {
		t.Fatalf("status after stalled wake replay = %q, want stalled until runtime confirmation", got)
	}
	starts := t7StartSessions(t, conn2)
	if len(starts) != 1 || starts[0] != "sess-t7-wake" {
		t.Fatalf("auto-wake start sessions after restart = %v, want [sess-t7-wake]", starts)
	}
	delivers := t7DeliverFrameTexts(t, conn2)
	if len(delivers) != 1 || !strings.Contains(delivers[0], "pending while hub down") {
		t.Fatalf("deliver frames after stalled replay = %q, want exactly one", delivers)
	}
	if ag, _, _ := env2.store.GetAgent(ctx, leaderID); ag.SessionID != "sess-t7-wake" {
		t.Fatalf("session after stalled wake = %q, want sess-t7-wake", ag.SessionID)
	}

	sendNodeEvent(t, env2, node.ID, nodewire.AgentEvent{
		AgentID: leaderID, Type: string(runtime.EventReady), SessionID: "sess-t7-wake",
	})
	t7WaitStatus(t, env2, leaderID, shared.AgentIdle)
	time.Sleep(120 * time.Millisecond)
	if got := len(conn2.framesOfType(nodewire.TypeAgentDeliver)); got != 1 {
		t.Fatalf("deliver frames after quiescence = %d, want 1", got)
	}
}

// Scenario C (actual supervisor classification): a retryable TURN_TIMEOUT is
// reported as recoverable `stalled` (not terminal error). It preserves the
// timeout diagnostic (kind=timeout), keeps the pending delivery, and resumes on
// the same DB session when the turn finishes; delivery lands exactly once.
func TestT7RetryableTurnTimeoutStalledResumesSameSessionOnce(t *testing.T) {
	env := newBackpressureNodeEnv(t, 5*time.Second, 10*time.Second)
	ctx := context.Background()
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-t7-timeout-stalled")
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentRunning, "sess-t7-out", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	env.app.HandleNodeSnapshot(nodeID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{{
		AgentID: agentID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-t7-out",
		Status: shared.AgentRunning, TurnActive: boolPtrFlag(true),
	}}})

	if _, err := env.bossText(roomID, "work during timeout", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, shared.DeliveryPending, 1)
	if len(pending) != 1 {
		t.Fatalf("pending rows = %+v, want one", pending)
	}
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })

	const timeoutMsg = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: string(runtime.EventStatus), Status: shared.AgentStalled,
		Error: timeoutMsg, SessionID: "sess-t7-out", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true,
	})
	t7WaitStatus(t, env, agentID, shared.AgentStalled)
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("detail after retryable timeout: %v", err)
	}
	if detail.Agent.LastError != timeoutMsg || detail.Agent.LastErrorKind != "timeout" ||
		detail.Agent.LastErrorCode != "TURN_TIMEOUT" {
		t.Fatalf("lastError after retryable timeout = %q/%q/%q, want timeout/TURN_TIMEOUT",
			detail.Agent.LastError, detail.Agent.LastErrorKind, detail.Agent.LastErrorCode)
	}
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 1 || rows[0].ID != pending[0].ID {
		t.Fatalf("pending row lost after recoverable timeout: %+v", rows)
	}
	if rows := m65RowsOf(env, agentID, "failed"); len(rows) != 0 {
		t.Fatalf("recoverable timeout failed delivery: %+v", rows)
	}
	// A recoverable stall is not a terminal error episode / notice.
	if evs := errorEventsFor(t, env, agentID); len(evs) != 0 {
		t.Fatalf("recoverable stalled timeout opened terminal error episode: %+v", evs)
	}

	// Capacity frees when the timed-out turn finishes: the row drains exactly
	// once on the same session and convergence clears lastError.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: string(runtime.EventTurnFinished), Status: "timeout", SessionID: "sess-t7-out",
	})
	waitAppliedDeliveries(t, env, agentID, 1)
	t7WaitStatus(t, env, agentID, shared.AgentIdle)
	if got := env.app.lastErrorFor(agentID); got != "" {
		t.Fatalf("lastError after timeout continuation = %q, want cleared", got)
	}
	if ag, _, _ := env.store.GetAgent(ctx, agentID); ag.SessionID != "sess-t7-out" {
		t.Fatalf("DB session after timeout continuation = %q, want sess-t7-out", ag.SessionID)
	}
	accepted := gate.acceptedPayloads()
	if len(accepted) != 1 || accepted[0].Seq != pending[0].Seq || !strings.Contains(accepted[0].Text, "work during timeout") {
		t.Fatalf("accepted payloads after timeout = %+v, want original row once", accepted)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("timeout continuation restarted process: %d starts", len(starts))
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"resumed after timeout"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after timeout continuation = %v", toolErr)
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(gate.acceptedPayloads()); got != 1 {
		t.Fatalf("duplicate delivery after timeout continuation: accepted=%d", got)
	}
}

// Scenario C (terminal recoverable error path): explicit recoverable
// TURN_TIMEOUT error enters error + timeout lastError + error episode/notice;
// turn.finished auto-reconciles error->idle (same session), and the pending
// delivery drains exactly once without duplicate execution.
func TestT7RecoverableErrorTimeoutAutoRecoveryContinuesSameSessionOnce(t *testing.T) {
	env := newBackpressureNodeEnv(t, 5*time.Second, 10*time.Second)
	ctx := context.Background()
	gate := &queueGate{busy: true}
	agentID, roomID, nodeID, conn := setupBackpressureLeader(t, env, gate, "node-t7-error-recovery")
	cosID, _ := env.seedCoS()
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentRunning, "sess-t7-err", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	env.app.HandleNodeSnapshot(nodeID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{{
		AgentID: agentID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-t7-err",
		Status: shared.AgentRunning, TurnActive: boolPtrFlag(true),
	}}})

	if _, err := env.bossText(roomID, "work during error", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, shared.DeliveryPending, 1)
	if len(pending) != 1 {
		t.Fatalf("pending rows = %+v, want one", pending)
	}
	waitUntil(t, "first deliver attempt", func() bool { return len(gate.attemptSeqs()) >= 1 })

	const timeoutMsg = "TURN_TIMEOUT: opencode turn did not finish within 10m0s"
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: string(runtime.EventStatus), Status: shared.AgentError,
		Error: timeoutMsg, SessionID: "sess-t7-err", ErrorCode: "TURN_TIMEOUT",
		ErrorRetryable: true, ErrorRecoverable: true,
	})
	t7WaitStatus(t, env, agentID, shared.AgentError)
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("detail after error: %v", err)
	}
	if detail.Agent.LastError != timeoutMsg || detail.Agent.LastErrorKind != "timeout" ||
		detail.Agent.LastErrorCode != "TURN_TIMEOUT" {
		t.Fatalf("lastError after error timeout = %q/%q/%q, want timeout/TURN_TIMEOUT",
			detail.Agent.LastError, detail.Agent.LastErrorKind, detail.Agent.LastErrorCode)
	}
	evs := waitErrorEventCount(t, env, agentID, 1)
	if evs[0].Kind != "timeout" || evs[0].Code != "TURN_TIMEOUT" || evs[0].RecoveredAt != "" {
		t.Fatalf("error episode after timeout = %+v, want unresolved timeout", evs[0])
	}
	waitUntil(t, "agent.error notice for CoS", func() bool { return len(agentErrorNotices(t, env, cosID)) == 1 })
	if rows := m65RowsOf(env, agentID, "pending"); len(rows) != 1 || rows[0].ID != pending[0].ID {
		t.Fatalf("pending row lost on error: %+v", rows)
	}

	// Capacity frees; turn.finished is positive evidence -> tryRecoverAgentFromError
	// moves error->idle on the same session and auto-drain applies the row once.
	gate.setBusy(false)
	env.app.markTurnNoReply(agentID)
	sendNodeEvent(t, env, nodeID, nodewire.AgentEvent{
		AgentID: agentID, Type: string(runtime.EventTurnFinished), Status: "timeout", SessionID: "sess-t7-err",
	})
	t7WaitStatus(t, env, agentID, shared.AgentIdle)
	waitAppliedDeliveries(t, env, agentID, 1)

	if got := env.app.lastErrorFor(agentID); got != "" {
		t.Fatalf("lastError after auto recovery = %q, want cleared", got)
	}
	if ag, _, _ := env.store.GetAgent(ctx, agentID); ag.SessionID != "sess-t7-err" {
		t.Fatalf("DB session after auto recovery = %q, want sess-t7-err", ag.SessionID)
	}
	evs = errorEventsFor(t, env, agentID)
	if len(evs) != 1 || evs[0].RecoveryAction != recoveryActionAutoReconcile ||
		evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt == "" || evs[0].Attempts != 2 {
		t.Fatalf("error episode after auto recovery = %+v", evs)
	}
	accepted := gate.acceptedPayloads()
	if len(accepted) != 1 || accepted[0].Seq != pending[0].Seq || !strings.Contains(accepted[0].Text, "work during error") {
		t.Fatalf("accepted payloads after auto recovery = %+v, want original row once", accepted)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("auto recovery restarted process: %d starts", len(starts))
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"resumed after error timeout"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after auto recovery = %v", toolErr)
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(gate.acceptedPayloads()); got != 1 {
		t.Fatalf("duplicate delivery after auto recovery: accepted=%d", got)
	}
}

// Simplified interrupt design: a busy accepted followup (explicit degraded=false)
// is delivered as followup immediately with no Cancel and no resend.
func TestT7NodeModeExplicitNonDegradedFollowupDeliversWithoutCancel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-explicit-false", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	cosID, _ := env.seedCoS()
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-t7-explicit", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-t7-explicit")
	snap.Status = shared.AgentRunning
	snap.TurnActive = boolPtrFlag(true)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	t7SetNodeAck(t, env, node.ID, conn, func(frame nodewire.Frame) (nodewire.Ack, bool) {
		if frame.Type == nodewire.TypeAgentDeliver {
			var d nodewire.AgentDeliver
			if err := json.Unmarshal(frame.Payload, &d); err != nil {
				t.Errorf("decode deliver: %v", err)
				return nodewire.Ack{}, false
			}
			return nodewire.Ack{
				CommandID: frame.ID, DeliveryID: d.DeliveryID,
				AppliedMode: string(runtime.ModeFollowup), Degraded: boolPtrFlag(false),
				TurnActive: boolPtrFlag(true),
			}, true
		}
		return t7EchoSessionAck(frame)
	})

	interruptRoomSay(t, env, cosID, roomID, "busy accepted followup explicit false")
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if cancels := conn.framesOfType(nodewire.TypeAgentCancel); len(cancels) != 0 {
		t.Fatalf("explicit degraded=false busy followup cancel frames = %d, want 0 (accepted followup delivered)", len(cancels))
	}
	if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 1 {
		t.Fatalf("explicit degraded=false followup resend deliver frames = %d, want 1", len(delivers))
	}
}

// Residual T6 #1: legacy node ack omitting degraded synthesizes degraded for an
// applied followup requested as steer; explicit false is preserved by broker.
func TestT7NodeBrokerDegradedExplicitFalseVsLegacyOmitted(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()

	newLeaderOnAck := func(t *testing.T, ackFn func(nodewire.Frame) nodewire.Ack) (string, *fakeNodeConn) {
		t.Helper()
		conn := &fakeNodeConn{}
		var nodeID string
		conn.onSend = func(frame nodewire.Frame) {
			ack := ackFn(frame)
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
		node := addTestNode(t, env, "node-t7-deg-"+t.Name(), `{"runtimes":[{"id":"fake"}]}`, conn)
		nodeID = node.ID
		env.app.SetLocalNodeID(node.ID)
		leaderID, _ := m64CreateLeader(t, env)
		return leaderID, conn
	}

	t.Run("explicit false preserved", func(t *testing.T) {
		leaderID, _ := newLeaderOnAck(t, func(frame nodewire.Frame) nodewire.Ack {
			return nodewire.Ack{CommandID: frame.ID, AppliedMode: "followup", Degraded: boolPtrFlag(false), TurnActive: boolPtrFlag(true)}
		})
		res, err := env.app.broker.SendWithSeqResult(ctx, leaderID, "busy followup", runtime.ModeSteer, "dlv-t7-explicit-false", 1)
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		if res.Applied != runtime.ModeFollowup || res.Degraded {
			t.Fatalf("result = %+v, want followup non-degraded", res)
		}
		if p, ok := env.app.broker.agentProjection(leaderID); !ok || p.TurnActive == nil || !*p.TurnActive {
			t.Fatalf("projection turnActive = %+v, want explicit true", p)
		}
	})

	t.Run("legacy omitted synthesizes degraded", func(t *testing.T) {
		leaderID, _ := newLeaderOnAck(t, func(frame nodewire.Frame) nodewire.Ack {
			return nodewire.Ack{CommandID: frame.ID, AppliedMode: "followup", TurnActive: boolPtrFlag(true)}
		})
		res, err := env.app.broker.SendWithSeqResult(ctx, leaderID, "legacy followup", runtime.ModeSteer, "dlv-t7-legacy-omitted", 1)
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		if res.Applied != runtime.ModeFollowup || !res.Degraded {
			t.Fatalf("result = %+v, want followup degraded synthesized for legacy ack", res)
		}
	})
}

// Simplified interrupt design: an accepted followup (even with a real ack Seq
// advancing lastAppliedSeq) is applied immediately as followup and never enters
// a pending accepted-followup Cancel retry path. Replay at that lastAppliedSeq
// is a plain settled row (no resend, no cancel).
func TestT7AcceptedFollowupWithRealLastAppliedSeqAppliesImmediately(t *testing.T) {
	env := t7NodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-accepted-seq", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	cosID, _ := env.seedCoS()
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-t7-accepted", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-t7-accepted")
	snap.Status = shared.AgentRunning
	snap.TurnActive = boolPtrFlag(true)
	snap.TurnToken = "turn-accepted"
	snap.EventSeq = 1
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	t7SetNodeAck(t, env, node.ID, conn, func(frame nodewire.Frame) (nodewire.Ack, bool) {
		if frame.Type == nodewire.TypeAgentDeliver {
			var d nodewire.AgentDeliver
			if err := json.Unmarshal(frame.Payload, &d); err != nil {
				t.Errorf("decode deliver: %v", err)
			}
			return nodewire.Ack{
				CommandID: frame.ID, DeliveryID: d.DeliveryID, Seq: d.Seq,
				AppliedMode: string(runtime.ModeFollowup), Degraded: boolPtrFlag(false),
				TurnActive: boolPtrFlag(true), TurnToken: "turn-accepted", EventSeq: 1,
			}, true
		}
		return t7EchoSessionAck(frame)
	})

	interruptRoomSay(t, env, cosID, roomID, "accepted followup real seq")
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if cancels := len(conn.framesOfType(nodewire.TypeAgentCancel)); cancels != 0 {
		t.Fatalf("accepted followup cancel frames = %d, want 0", cancels)
	}
	if delivers := len(conn.framesOfType(nodewire.TypeAgentDeliver)); delivers != 1 {
		t.Fatalf("accepted followup deliver frames = %d, want 1", delivers)
	}
}

// Residual T6 #2: a Node ack is applied once; a newer turn event's TurnActive
// is never overwritten by an older/stale ack (EventSeq ordering), even when
// the ack arrives late.
func TestT7NodeBrokerAckTurnActiveOrderingAndSingleApply(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-order", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	sendAck := func(ack nodewire.Ack) {
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: ack.CommandID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	sendEvent := func(typ string, seq int64) {
		payload, _ := json.Marshal(nodewire.AgentEvent{
			AgentID: leaderID, Type: typ, SessionID: "sess-t7-order", EventSeq: seq,
		})
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{Type: nodewire.TypeNodeEvent, Payload: payload})
	}

	// Ack (seq 5, active=true) is processed, then a newer turn.finished (seq 6)
	// arrives before SendWithSeqResult resumes. The old double-apply would
	// overwrite the projection back to active=true.
	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentDeliver {
			return
		}
		var d nodewire.AgentDeliver
		_ = json.Unmarshal(frame.Payload, &d)
		sendAck(nodewire.Ack{
			CommandID: frame.ID, DeliveryID: d.DeliveryID, AppliedMode: d.Mode,
			TurnActive: boolPtrFlag(true), EventSeq: 5,
		})
		sendEvent(string(runtime.EventTurnFinished), 6)
	}
	conn.mu.Unlock()
	if _, err := env.app.broker.SendWithSeqResult(ctx, leaderID, "order test", runtime.ModeFollowup, "dlv-t7-order-1", 1); err != nil {
		t.Fatalf("send order test: %v", err)
	}
	p, ok := env.app.broker.agentProjection(leaderID)
	if !ok || p.TurnActive == nil || *p.TurnActive {
		t.Fatalf("projection after newer turn.finished = %+v, want TurnActive=false (ack double-applied or not ordered)", p)
	}
	if p.TurnSeq != 6 {
		t.Fatalf("projection TurnSeq = %d, want 6", p.TurnSeq)
	}

	// Reverse arrival: newer event (seq 10, inactive) first, then stale ack
	// (seq 9, active=true). The stale ack must not regress the projection.
	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentDeliver {
			return
		}
		var d nodewire.AgentDeliver
		_ = json.Unmarshal(frame.Payload, &d)
		sendEvent(string(runtime.EventTurnFinished), 10)
		sendAck(nodewire.Ack{
			CommandID: frame.ID, DeliveryID: d.DeliveryID, AppliedMode: d.Mode,
			TurnActive: boolPtrFlag(true), EventSeq: 9,
		})
	}
	conn.mu.Unlock()
	if _, err := env.app.broker.SendWithSeqResult(ctx, leaderID, "stale ack", runtime.ModeFollowup, "dlv-t7-order-2", 2); err != nil {
		t.Fatalf("send stale ack test: %v", err)
	}
	p, ok = env.app.broker.agentProjection(leaderID)
	if !ok || p.TurnActive == nil || *p.TurnActive || p.TurnSeq != 10 {
		t.Fatalf("projection after stale ack = %+v, want TurnActive=false TurnSeq=10", p)
	}

	// A newer ack (seq 11, active=true) is accepted.
	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentDeliver {
			return
		}
		var d nodewire.AgentDeliver
		_ = json.Unmarshal(frame.Payload, &d)
		sendAck(nodewire.Ack{
			CommandID: frame.ID, DeliveryID: d.DeliveryID, AppliedMode: d.Mode,
			TurnActive: boolPtrFlag(true), EventSeq: 11,
		})
	}
	conn.mu.Unlock()
	if _, err := env.app.broker.SendWithSeqResult(ctx, leaderID, "newer ack", runtime.ModeFollowup, "dlv-t7-order-3", 3); err != nil {
		t.Fatalf("send newer ack test: %v", err)
	}
	p, ok = env.app.broker.agentProjection(leaderID)
	if !ok || p.TurnActive == nil || !*p.TurnActive || p.TurnSeq != 11 {
		t.Fatalf("projection after newer ack = %+v, want TurnActive=true TurnSeq=11", p)
	}
}

// Simplified interrupt design: busy steer rejected (message NOT accepted), then
// conditional cancel is bound to the original turn. When the turn already
// switched to T2, the cancel is a no-op (does not kill T2) and the followup is
// resent safely with a deterministic fallback requestId.
func TestT7RejectedSteerConditionalCancelNoopAfterTurnSwitch(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 0
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	leaderID, _, roomID := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.rt.setActiveTurn(leaderID, true, true)

	var modes []runtime.Mode
	var lastFallback string
	env.rt.setSendResultHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool) {
		modes = append(modes, mode)
		if mode == runtime.ModeSteer {
			// Simulate T1 already ending and T2 starting before cancel arrives.
			env.rt.setActiveTurn(agentID, false, true)
			env.rt.setActiveTurn(agentID, true, true)
			return runtime.DeliveryResult{}, shared.NewError("STEER_REJECTED", "turn/steer rejected"), true
		}
		lastFallback = requestID
		return runtime.DeliveryResult{Applied: runtime.ModeFollowup}, nil, true
	})

	interruptRoomSay(t, env, cosID, roomID, "reject then turn switched")
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("applied row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if len(modes) != 2 || modes[0] != runtime.ModeSteer || modes[1] != runtime.ModeFollowup {
		t.Fatalf("send modes = %v, want steer then fallback followup", modes)
	}
	if lastFallback != rows[0].ID+deliveryFollowupRequestSuffix {
		t.Fatalf("fallback requestId = %q, want deterministic suffix", lastFallback)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("cancel calls = %d, want 0 when original turn already switched", env.rt.cancelCountFor(leaderID))
	}
}

// Simplified interrupt design: reject -> cancel fails -> row stays pending; a
// retry starts over from busy steer (message was never accepted so resending
// cannot duplicate) and eventually delivers followup without duplication.
func TestT7RejectedSteerCancelFailureRetriesWithoutDuplicate(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 0
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.rt.setActiveTurn(leaderID, true, true)
	env.rt.setCancelErr(shared.NewError("CANCEL_FAILED", "cancel still failing"))

	steerCalls := 0
	var fallbackTexts []string
	env.rt.setSendResultHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool) {
		if mode == runtime.ModeSteer {
			steerCalls++
			return runtime.DeliveryResult{}, shared.NewError("STEER_REJECTED", "turn/steer rejected"), true
		}
		fallbackTexts = append(fallbackTexts, text)
		return runtime.DeliveryResult{Applied: runtime.ModeFollowup}, nil, true
	})

	interruptRoomSay(t, env, cosID, roomID, "reject cancel fail retry")
	row := waitPendingDeliveryError(t, env, leaderID, "cancel still failing")
	if row.AppliedMode != "" {
		t.Fatalf("pending row applied mode = %q, want empty (message never accepted)", row.AppliedMode)
	}
	if len(fallbackTexts) != 0 {
		t.Fatalf("followup sent despite cancel failure: %v", fallbackTexts)
	}

	env.rt.setCancelErr(nil)
	env.app.replayAgentDeliveries(ctx, leaderID, 0)
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("applied mode = %q, want followup", rows[0].AppliedMode)
	}
	if len(fallbackTexts) != 1 {
		t.Fatalf("followup send count = %d, want exactly 1 (no duplicate)", len(fallbackTexts))
	}
	if steerCalls != 2 {
		t.Fatalf("steer attempts = %d, want 2 (initial + retry re-evaluates from start)", steerCalls)
	}
}

// Review fix #5: hello reconcile reuses unified status side effects: running
// clears lastError and restores the working projection; idle clears both.
func TestT7HelloReconcileClearsLastErrorAndUpdatesWorking(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-reconcile-side-effects", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentStarting, "sess-reconcile", nowString()); err != nil {
		t.Fatalf("seed starting: %v", err)
	}
	env.app.setLastErrorWithCode(leaderID, "old reconcile error", "ERR_OLD")
	if env.app.lastErrorFor(leaderID) == "" {
		t.Fatalf("seed lastError missing")
	}

	running := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-reconcile")
	running.Status = shared.AgentRunning
	running.TurnActive = boolPtrFlag(true)
	running.EventSeq = 1
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{running}})
	// Reconcile directly through the hello path so side effects run.
	env.app.reconcileHelloAgents(ctx, node.ID, []nodewire.AgentSnapshot{running})
	ag, _, _ := env.store.GetAgent(ctx, leaderID)
	if ag.Status != shared.AgentRunning {
		t.Fatalf("reconciled status = %q, want running", ag.Status)
	}
	if got := env.app.lastErrorFor(leaderID); got != "" {
		t.Fatalf("lastError after reconcile running = %q, want cleared", got)
	}
	if working, _, _ := env.app.workingProjection(leaderID); !working {
		t.Fatalf("working projection after reconcile running = false, want restored true")
	}

	// running -> idle via explicit legacy old-node idle status: clear error and
	// clear working, without requiring TurnActive.
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-reconcile", nowString()); err != nil {
		t.Fatalf("reset running: %v", err)
	}
	env.app.setLastErrorWithCode(leaderID, "second error", "ERR_2")
	env.app.agentWorkingStarted(ctx, leaderID, "test")
	idleSnap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-reconcile")
	idleSnap.Status = shared.AgentIdle
	env.app.reconcileHelloAgents(ctx, node.ID, []nodewire.AgentSnapshot{idleSnap})
	ag, _, _ = env.store.GetAgent(ctx, leaderID)
	if ag.Status != shared.AgentIdle {
		t.Fatalf("legacy idle reconcile status = %q, want idle", ag.Status)
	}
	if got := env.app.lastErrorFor(leaderID); got != "" {
		t.Fatalf("lastError after reconcile idle = %q, want cleared", got)
	}
	if working, _, _ := env.app.workingProjection(leaderID); working {
		t.Fatalf("working projection after reconcile idle = true, want cleared")
	}
}

// Review fix #6: a stale node.agent.snapshot with an older EventSeq never
// regresses TurnActive/TurnSeq/TurnToken established by a newer update.
func TestT7NodeBrokerStaleSnapshotDoesNotRegressTurnState(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-stale-snapshot", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	newer := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-stale")
	newer.Status = shared.AgentRunning
	newer.TurnActive = boolPtrFlag(false)
	newer.EventSeq = 10
	newer.TurnToken = ""
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{newer}})

	stale := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-stale")
	stale.Status = shared.AgentRunning
	stale.TurnActive = boolPtrFlag(true)
	stale.EventSeq = 5
	stale.TurnToken = "old-turn"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{stale}})

	p, ok := env.app.broker.agentProjection(leaderID)
	if !ok {
		t.Fatalf("projection missing")
	}
	if p.TurnActive == nil || *p.TurnActive || p.TurnSeq != 10 || p.TurnToken != "" {
		t.Fatalf("projection after stale snapshot = active:%v seq:%d token:%q, want false/10/empty", p.TurnActive, p.TurnSeq, p.TurnToken)
	}
	// Also stale active snapshot cannot overwrite a newer active turn token.
	newerActive := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-stale")
	newerActive.Status = shared.AgentRunning
	newerActive.TurnActive = boolPtrFlag(true)
	newerActive.EventSeq = 20
	newerActive.TurnToken = "turn-new"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{newerActive}})
	staleActive := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-stale")
	staleActive.Status = shared.AgentRunning
	staleActive.TurnActive = boolPtrFlag(true)
	staleActive.EventSeq = 15
	staleActive.TurnToken = "turn-old"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{staleActive}})
	p, _ = env.app.broker.agentProjection(leaderID)
	if p.TurnActive == nil || !*p.TurnActive || p.TurnSeq != 20 || p.TurnToken != "turn-new" {
		t.Fatalf("projection after stale active snapshot = active:%v seq:%d token:%q, want true/20/turn-new", p.TurnActive, p.TurnSeq, p.TurnToken)
	}
}

// Review simplification: node BootID change resets the broker projection
// (old EventSeq 50 -> new boot seq 1 event accepted); an explicit stopped or
// sleeping snapshot always clears TurnActive/TurnToken even with seq/rev zero.
func TestT7NodeBrokerBootIDResetsProjectionAndProcessStateClearsTurn(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-boot-reset", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	old := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-boot")
	old.Status = shared.AgentRunning
	old.TurnActive = boolPtrFlag(true)
	old.EventSeq = 50
	old.BootID = "boot-1"
	old.TurnToken = "turn-old"
	old.TurnRev = 9
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{old}})
	if p, ok := env.app.broker.agentProjection(leaderID); !ok || p.TurnActive == nil || !*p.TurnActive || p.TurnSeq != 50 || p.TurnToken != "turn-old" {
		t.Fatalf("initial projection = %+v ok=%v", p, ok)
	}

	// New node process boot: even a much lower EventSeq event is accepted
	// because EventSeq ordering is scoped to one BootID.
	eventPayload, _ := json.Marshal(nodewire.AgentEvent{
		AgentID: leaderID, Type: string(runtime.EventTurnStarted),
		TurnID: "turn-new", TurnToken: "turn-new",
		EventSeq: 1, TurnRev: 1, BootID: "boot-2", SessionID: "sess-boot",
	})
	env.app.HandleNodeFrame(node.ID, nodewire.Frame{Type: nodewire.TypeNodeEvent, Payload: eventPayload})
	p, ok := env.app.broker.agentProjection(leaderID)
	if !ok || p.BootID != "boot-2" || p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "turn-new" || p.TurnSeq != 1 {
		t.Fatalf("projection after new boot seq1 = %+v ok=%v, want boot-2 active turn-new seq1", p, ok)
	}

	// A hello/snapshot from the new boot with processState=stopped/sleeping
	// clears TurnActive/TurnToken unconditionally, even at TurnRev/EventSeq 0.
	stopped := m64Snap(leaderID, nodewire.ProcessStateSleeping, "sess-boot")
	stopped.Status = shared.AgentIdle
	stopped.TurnActive = boolPtrFlag(true)
	stopped.TurnToken = "turn-stale"
	stopped.EventSeq = 0
	stopped.TurnRev = 2 // genuine newer stopped snapshot (not stale)
	stopped.BootID = "boot-2"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{stopped}})
	p, _ = env.app.broker.agentProjection(leaderID)
	if p.TurnActive == nil || *p.TurnActive || p.TurnToken != "" {
		t.Fatalf("projection after sleeping snapshot = active:%v token:%q, want explicit inactive/empty", p.TurnActive, p.TurnToken)
	}

	// Same boot, stale snapshot with equal EventSeq but older TurnRev must not
	// roll back newer ack state.
	active := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-boot")
	active.Status = shared.AgentRunning
	active.TurnActive = boolPtrFlag(true)
	active.TurnToken = "turn-rev4"
	active.EventSeq = 7
	active.TurnRev = 4
	active.BootID = "boot-2"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{active}})
	stale := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-boot")
	stale.Status = shared.AgentRunning
	stale.TurnActive = boolPtrFlag(false)
	stale.EventSeq = 7
	stale.TurnRev = 3
	stale.BootID = "boot-2"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{stale}})
	p, _ = env.app.broker.agentProjection(leaderID)
	if p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "turn-rev4" || p.TurnRev != 4 {
		t.Fatalf("projection after equal-seq stale snapshot = active:%v token:%q rev:%d, want active turn-rev4 rev4", p.TurnActive, p.TurnToken, p.TurnRev)
	}
}

// Review simplification: explicit stopped/sleeping from hello clears prior
// active turn even when old TurnSeq was non-zero (hello carries TurnRev=0).
func TestT7HelloStoppedSnapshotClearsTurnActive(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-hello-stop", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)
	active := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-stop")
	active.Status = shared.AgentRunning
	active.TurnActive = boolPtrFlag(true)
	active.EventSeq = 30
	active.TurnToken = "turn-old"
	active.TurnRev = 5
	active.BootID = "boot-1"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{active}})

	stopped := m64Snap(leaderID, nodewire.ProcessStateStopped, "sess-stop")
	stopped.Status = shared.AgentIdle
	stopped.TurnActive = boolPtrFlag(true)
	stopped.TurnToken = "turn-old"
	stopped.EventSeq = 0
	stopped.TurnRev = 6 // genuine newer stopped hello snapshot (not stale)
	stopped.BootID = "boot-1"
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, BootID: "boot-1", Agents: []nodewire.AgentSnapshot{stopped}})
	p, ok := env.app.broker.agentProjection(leaderID)
	if !ok || p.TurnActive == nil || *p.TurnActive || p.TurnToken != "" {
		t.Fatalf("projection after hello stopped = %+v ok=%v, want inactive empty token", p, ok)
	}
}

// Review fix: ack/complete lost, Node checkpoint has LastAppliedSeq and real
// LastAppliedMode=followup; replay settlement must use snapshot applied mode
// (and fallback followup for old nodes), never record requested steer.
func TestT7ReplayAckLostUsesSnapshotLastAppliedMode(t *testing.T) {
	env := t7NodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-last-mode", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	cosID, _ := env.seedCoS()
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentRunning, "sess-last-mode", nowString()); err != nil {
		t.Fatalf("seed running: %v", err)
	}
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-last-mode")
	snap.Status = shared.AgentRunning
	snap.LastAppliedSeq = 1
	snap.LastAppliedMode = string(runtime.ModeFollowup)
	snap.BootID = "boot-mode"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	msg := shared.Message{
		ID: "msg_last_mode", RoomID: roomID, Seq: 1,
		AuthorID: cosID, AuthorKind: shared.AuthorCoS,
		Content: shared.TextContent("ack lost followup"), Kind: shared.MessageText,
		Data: json.RawMessage(`{"interrupt":true}`), CreatedAt: nowString(),
	}
	if err := env.store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	ids, _ := json.Marshal([]string{msg.ID})
	row, err := env.store.InsertDeliveryWithSeq(ctx, shared.Delivery{
		ID: "dlv_last_mode", AgentID: leaderID, RoomID: roomID,
		MessageIDs: string(ids), RequestedMode: string(runtime.ModeSteer),
		Status: shared.DeliveryDispatched, Attempts: 1, Seq: 1, CreatedAt: nowString(),
	})
	if err != nil {
		t.Fatalf("insert delivery: %v", err)
	}
	unlock := env.app.lockAgentDelivery(leaderID)
	outcome := env.app.processReplayRowLocked(ctx, row, 1)
	unlock()
	if outcome != replayApplied {
		t.Fatalf("replay outcome = %v, want replayApplied", outcome)
	}
	got, found, err := env.store.GetDelivery(ctx, row.ID)
	if err != nil || !found || got.Status != shared.DeliveryApplied || got.AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("settled row = %+v found=%v err=%v, want applied followup (not steer)", got, found, err)
	}
	if len(conn.framesOfType(nodewire.TypeAgentDeliver)) != 0 || len(conn.framesOfType(nodewire.TypeAgentCancel)) != 0 {
		t.Fatalf("replay sent frames after checkpoint settlement")
	}
}

// Review fix: a stale snapshot is discarded wholesale (no status/session/
// applied-seq writes, no forced stopped clear, no TurnRev bump), so a newer
// active frame after a delayed stale stopped snapshot still wins.
func TestT7StaleSnapshotWholeDiscardAndLegacyConvergence(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-whole-stale", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	newer := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-new")
	newer.Status = shared.AgentRunning
	newer.SessionID = "sess-new"
	newer.LastAppliedSeq = 3
	newer.LastAppliedMode = string(runtime.ModeFollowup)
	newer.TurnActive = boolPtrFlag(true)
	newer.TurnToken = "turn-new"
	newer.EventSeq = 7
	newer.TurnRev = 5
	newer.BootID = "boot-stale"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{newer}})

	stale := m64Snap(leaderID, nodewire.ProcessStateSleeping, "sess-old")
	stale.Status = shared.AgentIdle
	stale.LastAppliedSeq = 0
	stale.TurnActive = boolPtrFlag(false)
	stale.TurnToken = ""
	stale.EventSeq = 5
	stale.TurnRev = 2
	stale.BootID = "boot-stale"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{stale}})

	p, _ := env.app.broker.agentProjection(leaderID)
	if p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "turn-new" || p.TurnRev != 5 ||
		p.ProcessState != nodewire.ProcessStateActive || p.SessionID != "sess-new" ||
		p.LastAppliedSeq != 3 || p.LastAppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("projection after stale snapshot = %+v, want all fields preserved from newer frame", p)
	}
	after := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-new")
	after.Status = shared.AgentRunning
	after.LastAppliedSeq = 3
	after.LastAppliedMode = string(runtime.ModeFollowup)
	after.TurnActive = boolPtrFlag(true)
	after.TurnToken = "turn-next"
	after.EventSeq = 8
	after.TurnRev = 6
	after.BootID = "boot-stale"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{after}})
	p, _ = env.app.broker.agentProjection(leaderID)
	if p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "turn-next" || p.TurnRev != 6 {
		t.Fatalf("projection after newer active = %+v, want active turn-next rev6", p)
	}

	// Legacy: no TurnRev/EventSeq frames converge stop/sleeping -> active.
	legacyID, _ := m64CreateLeader(t, env)
	legacyActive := m64Snap(legacyID, nodewire.ProcessStateActive, "sess-legacy")
	legacyActive.Status = shared.AgentRunning
	legacyActive.TurnActive = boolPtrFlag(true)
	legacyActive.TurnToken = "legacy-t1"
	legacyActive.EventSeq = 10
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{legacyActive}})
	legacyStop := m64Snap(legacyID, nodewire.ProcessStateSleeping, "sess-legacy")
	legacyStop.Status = shared.AgentIdle
	legacyStop.TurnActive = boolPtrFlag(false)
	legacyStop.EventSeq = 0
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{legacyStop}})
	p, _ = env.app.broker.agentProjection(legacyID)
	if p.TurnActive == nil || *p.TurnActive || p.TurnToken != "" {
		t.Fatalf("legacy sleep projection = %+v, want inactive", p)
	}
	legacyWake := m64Snap(legacyID, nodewire.ProcessStateActive, "sess-legacy")
	legacyWake.Status = shared.AgentRunning
	legacyWake.TurnActive = boolPtrFlag(true)
	legacyWake.TurnToken = "legacy-t2"
	legacyWake.EventSeq = 0
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{legacyWake}})
	p, _ = env.app.broker.agentProjection(legacyID)
	if p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "legacy-t2" {
		t.Fatalf("legacy wake projection = %+v, want active legacy-t2", p)
	}

	// Legacy projection (BootID="") upgraded to a new non-empty BootID resets
	// and accepts new low EventSeq frame.
	upgradeID, _ := m64CreateLeader(t, env)
	oldUpgrade := m64Snap(upgradeID, nodewire.ProcessStateActive, "sess-up")
	oldUpgrade.Status = shared.AgentRunning
	oldUpgrade.TurnActive = boolPtrFlag(true)
	oldUpgrade.TurnToken = "old-turn"
	oldUpgrade.EventSeq = 50
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{oldUpgrade}})
	newBoot := m64Snap(upgradeID, nodewire.ProcessStateActive, "sess-up")
	newBoot.Status = shared.AgentRunning
	newBoot.TurnActive = boolPtrFlag(false)
	newBoot.EventSeq = 1
	newBoot.TurnRev = 1
	newBoot.BootID = "boot-upgrade"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{newBoot}})
	p, _ = env.app.broker.agentProjection(upgradeID)
	if p.BootID != "boot-upgrade" || p.TurnActive == nil || *p.TurnActive || p.TurnRev != 1 {
		t.Fatalf("upgrade projection = %+v, want boot-upgrade inactive rev1", p)
	}
	_ = ctx
}

// Stale snapshot with equal TurnRev but older EventSeq or LastAppliedSeq must
// be discarded wholesale (no rollback of LastAppliedSeq/LastAppliedMode/etc).
func TestT7EqualTurnRevOlderSnapshotDiscarded(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-equal-rev", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	newer := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-new")
	newer.Status = shared.AgentRunning
	newer.LastAppliedSeq = 4
	newer.LastAppliedMode = string(runtime.ModeFollowup)
	newer.LastAppliedDegraded = true
	newer.LastAppliedDegradeReason = "agent-idle"
	newer.TurnActive = boolPtrFlag(true)
	newer.TurnToken = "turn-new"
	newer.EventSeq = 7
	newer.TurnRev = 5
	newer.BootID = "boot-eq"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{newer}})

	// Same TurnRev, older EventSeq and older LastAppliedSeq.
	oldSeq := newer
	oldSeq.SessionID = "sess-old-seq"
	oldSeq.Status = shared.AgentIdle
	oldSeq.LastAppliedSeq = 3
	oldSeq.LastAppliedMode = string(runtime.ModeSteer)
	oldSeq.LastAppliedDegraded = false
	oldSeq.LastAppliedDegradeReason = ""
	oldSeq.TurnActive = boolPtrFlag(false)
	oldSeq.TurnToken = ""
	oldSeq.EventSeq = 6
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{oldSeq}})

	// Same TurnRev and EventSeq, older LastAppliedSeq (deliver ack does not
	// increment TurnRev).
	oldApplied := newer
	oldApplied.SessionID = "sess-old-applied"
	oldApplied.LastAppliedSeq = 3
	oldApplied.LastAppliedMode = string(runtime.ModeSteer)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{oldApplied}})

	p, _ := env.app.broker.agentProjection(leaderID)
	if p.SessionID != "sess-new" || p.Status != shared.AgentRunning || p.LastAppliedSeq != 4 ||
		p.LastAppliedMode != string(runtime.ModeFollowup) || !p.LastAppliedDegraded || p.LastAppliedDegradeReason != "agent-idle" ||
		p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "turn-new" {
		t.Fatalf("projection after equal-TurnRev stale snapshots = %+v, want newer fields preserved", p)
	}
}

// New boot -> old node fallback (non-empty BootID -> empty) resets the node
// projection so legacy hello/snapshot/events converge active/stop again.
func TestT7BootIDDowngradeToLegacyResetsAndConverges(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-t7-boot-downgrade", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	newBoot := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-dg")
	newBoot.Status = shared.AgentRunning
	newBoot.TurnActive = boolPtrFlag(true)
	newBoot.TurnToken = "turn-boot"
	newBoot.EventSeq = 50
	newBoot.TurnRev = 9
	newBoot.BootID = "boot-new"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{newBoot}})

	// Old node connects (events/frames have no BootID): must reset and apply.
	legacyStop := m64Snap(leaderID, nodewire.ProcessStateSleeping, "sess-dg")
	legacyStop.Status = shared.AgentIdle
	legacyStop.TurnActive = boolPtrFlag(false)
	legacyStop.EventSeq = 0
	legacyStop.BootID = ""
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{legacyStop}})
	p, _ := env.app.broker.agentProjection(leaderID)
	if p.BootID != "" || p.TurnActive == nil || *p.TurnActive || p.TurnToken != "" {
		t.Fatalf("projection after boot->legacy stop = %+v, want legacy inactive", p)
	}

	// Legacy event (no BootID/EventSeq/TurnRev) converges active again.
	evPayload, _ := json.Marshal(nodewire.AgentEvent{
		AgentID: leaderID, Type: string(runtime.EventTurnStarted),
		TurnID: "legacy-turn", TurnToken: "legacy-turn", SessionID: "sess-dg",
	})
	env.app.HandleNodeFrame(node.ID, nodewire.Frame{Type: nodewire.TypeNodeEvent, Payload: evPayload})
	p, _ = env.app.broker.agentProjection(leaderID)
	if p.TurnActive == nil || !*p.TurnActive || p.TurnToken != "legacy-turn" {
		t.Fatalf("projection after legacy event = %+v, want active legacy-turn", p)
	}
}
