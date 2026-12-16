package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/nodewire"
)

// ----- M6.6: hello/startup reconcile, ownership, revoke -----

// m66RestartApp simulates a hub process restart on the same data directory: the
// old App is shut down, the SQLite file is reopened and a fresh App is started
// (the old env stays valid for reading the old handle; the returned env points
// at the new App/store/db).
func m66RestartApp(t *testing.T, env *appEnv) *appEnv {
	t.Helper()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
	env.app.Shutdown(stopCtx)
	stopCancel()

	db2, err := sqlite.Open(filepath.Join(env.dir, "hub.db"))
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	store2 := db2.NewStore()
	app2 := New(Deps{
		Store: store2, DataDir: env.dir, Version: "test",
		MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: 20 * time.Millisecond, MCPQPS: 10000,
		Knowledge: files.NewKnowledgeWriter(env.dir), Boards: boards.New(env.dir),
	})
	ctx2, cancel2 := context.WithCancel(context.Background())
	app2.Start(ctx2)
	t.Cleanup(func() {
		cancel2()
		sd, cc := context.WithTimeout(context.Background(), 2*time.Second)
		defer cc()
		app2.Shutdown(sd)
		_ = db2.Close()
	})
	return &appEnv{t: t, app: app2, store: store2, db: db2, dir: env.dir}
}

// TestM66StartupReconcileStalledOnly: on hub startup, unconfirmed
// starting/running agents become stalled (session kept); idle/stopped/error are
// never touched (idle must stay auto-wake-able, F8).
func TestM66StartupReconcileStalledOnly(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "node-startup", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.SetLocalNodeID(node.ID)

	names := []string{"start-a", "run-b", "idle-c", "stopped-d", "error-e", "stalled-f"}
	ids := map[string]string{}
	for _, n := range names {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Startup " + n, Runtime: shared.RuntimeFake})
		if err != nil {
			t.Fatalf("create %s: %v", n, err)
		}
		ids[n] = res.Agent.ID
	}
	statuses := map[string]string{
		"start-a": shared.AgentStarting, "run-b": shared.AgentRunning, "idle-c": shared.AgentIdle,
		"stopped-d": shared.AgentStopped, "error-e": shared.AgentError, "stalled-f": shared.AgentStalled,
	}
	for n, st := range statuses {
		if err := env.store.UpdateAgentStatus(ctx, ids[n], st, "sess-"+n, nowString()); err != nil {
			t.Fatalf("seed %s: %v", n, err)
		}
	}

	env2 := m66RestartApp(t, env)
	assertStatus := func(name, want string) shared.Agent {
		t.Helper()
		ag, found, err := env2.store.GetAgent(ctx, ids[name])
		if err != nil || !found {
			t.Fatalf("get %s: found=%v err=%v", name, found, err)
		}
		if ag.Status != want {
			t.Fatalf("after restart %s status = %q, want %q", name, ag.Status, want)
		}
		if ag.SessionID != "sess-"+name {
			t.Fatalf("after restart %s session = %q, want kept %q", name, ag.SessionID, "sess-"+name)
		}
		return ag
	}
	assertStatus("start-a", shared.AgentStalled)
	assertStatus("run-b", shared.AgentStalled)
	assertStatus("idle-c", shared.AgentIdle)
	assertStatus("stopped-d", shared.AgentStopped)
	assertStatus("error-e", shared.AgentError)
	assertStatus("stalled-f", shared.AgentStalled)

	// Idempotent: a second startup reconcile changes nothing.
	env2.app.reconcileAgentsOnStartup(ctx)
	for n, st := range statuses {
		want := st
		if n == "start-a" || n == "run-b" {
			want = shared.AgentStalled
		}
		ag, _, _ := env2.store.GetAgent(ctx, ids[n])
		if ag.Status != want {
			t.Fatalf("second reconcile %s = %q, want %q", n, ag.Status, want)
		}
	}
}

// TestM66HelloReconcileMapping: the hello reconcile transition table, plus
// idempotence on a repeated hello and no implicit wake for missing/idle agents.
func TestM66HelloReconcileMapping(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-reconcile", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)

	type rc struct {
		name       string
		initial    string
		snapState  string
		inSnapshot bool
		want       string
	}
	cases := []rc{
		{"starting-active", shared.AgentStarting, nodewire.ProcessStateActive, true, shared.AgentIdle},
		{"starting-sleeping", shared.AgentStarting, nodewire.ProcessStateSleeping, true, shared.AgentStalled},
		{"starting-absent", shared.AgentStarting, "", false, shared.AgentStalled},
		{"running-active", shared.AgentRunning, nodewire.ProcessStateActive, true, shared.AgentRunning},
		{"running-stopped", shared.AgentRunning, nodewire.ProcessStateStopped, true, shared.AgentStalled},
		{"running-absent", shared.AgentRunning, "", false, shared.AgentStalled},
		{"idle-active", shared.AgentIdle, nodewire.ProcessStateActive, true, shared.AgentIdle},
		{"idle-sleeping", shared.AgentIdle, nodewire.ProcessStateSleeping, true, shared.AgentIdle},
		{"idle-absent", shared.AgentIdle, "", false, shared.AgentIdle},
		{"stalled-active", shared.AgentStalled, nodewire.ProcessStateActive, true, shared.AgentIdle},
		{"stalled-stopped", shared.AgentStalled, nodewire.ProcessStateStopped, true, shared.AgentStalled},
		{"stopped-active", shared.AgentStopped, nodewire.ProcessStateActive, true, shared.AgentStopped},
		{"error-active", shared.AgentError, nodewire.ProcessStateActive, true, shared.AgentError},
		{"created-active", shared.AgentCreated, nodewire.ProcessStateActive, true, shared.AgentCreated},
		{"archived-sleeping", shared.AgentArchived, nodewire.ProcessStateSleeping, true, shared.AgentArchived},
	}

	ids := map[string]string{}
	sessions := map[string]string{}
	snaps := make([]nodewire.AgentSnapshot, 0, len(cases))
	for _, c := range cases {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "RC " + c.name, Runtime: shared.RuntimeFake})
		if err != nil {
			t.Fatalf("create %s: %v", c.name, err)
		}
		ids[c.name] = res.Agent.ID
		sessions[c.name] = "sess-" + c.name
		if err := env.store.UpdateAgentStatus(ctx, res.Agent.ID, c.initial, sessions[c.name], nowString()); err != nil {
			t.Fatalf("seed %s: %v", c.name, err)
		}
		if c.inSnapshot {
			snaps = append(snaps, m64Snap(res.Agent.ID, c.snapState, sessions[c.name]))
		}
	}

	hello := nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: snaps}
	env.app.HandleNodeHello(node.ID, hello)

	for _, c := range cases {
		ag, found, err := env.store.GetAgent(ctx, ids[c.name])
		if err != nil || !found {
			t.Fatalf("get %s: %v", c.name, err)
		}
		if ag.Status != c.want {
			t.Fatalf("reconcile %s (%s + snap=%q present=%v) = %q, want %q",
				c.name, c.initial, c.snapState, c.inSnapshot, ag.Status, c.want)
		}
		if ag.SessionID != sessions[c.name] {
			t.Fatalf("reconcile %s changed DB session to %q, want %q", c.name, ag.SessionID, sessions[c.name])
		}
		p, hasProj := env.app.broker.agentProjection(ids[c.name])
		if c.name == "archived-sleeping" {
			if hasProj {
				t.Fatalf("archived agent entered the projection: %+v", p)
			}
			continue
		}
		if c.inSnapshot {
			if !hasProj || p.ProcessState != c.snapState {
				t.Fatalf("projection %s = %+v (ok=%v), want processState %q", c.name, p, hasProj, c.snapState)
			}
		} else if hasProj {
			t.Fatalf("absent agent %s unexpectedly has a projection: %+v", c.name, p)
		}
	}
	// No auto-start / deliver happened during reconcile.
	if frames := conn.framesOfType(nodewire.TypeAgentStart); len(frames) != 0 {
		t.Fatalf("hello reconcile auto-started %d agent(s)", len(frames))
	}
	if frames := conn.framesOfType(nodewire.TypeAgentDeliver); len(frames) != 0 {
		t.Fatalf("hello reconcile delivered to %d agent(s)", len(frames))
	}

	// Repeated hello is idempotent: statuses/projections/sessions stay put.
	env.app.HandleNodeHello(node.ID, hello)
	for _, c := range cases {
		ag, _, _ := env.store.GetAgent(ctx, ids[c.name])
		if ag.Status != c.want || ag.SessionID != sessions[c.name] {
			t.Fatalf("repeated hello changed %s: status=%q session=%q", c.name, ag.Status, ag.SessionID)
		}
	}
	if frames := conn.framesOfType(nodewire.TypeAgentStart); len(frames) != 0 {
		t.Fatalf("repeated hello auto-started %d agent(s)", len(frames))
	}
}

// TestM66OwnershipRejectsForeignFrames: acks/events/snapshots/hello from a node
// that does not own the agent (or for unknown/archived agents) are ignored with
// a warning — no projection, DB, event or pending-command side effects.
func TestM66OwnershipRejectsForeignFrames(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	connA := &fakeNodeConn{}
	connB := &fakeNodeConn{}
	nodeA := addTestNode(t, env, "node-own-a", `{"runtimes":[{"id":"fake"}]}`, connA)
	nodeB := addTestNode(t, env, "node-own-b", `{"runtimes":[{"id":"fake"}]}`, connB)
	env.app.SetLocalNodeID(nodeA.ID)

	resA, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Owner A", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create leader A: %v", err)
	}
	resB, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Owner B", Runtime: shared.RuntimeFake, NodeID: nodeB.ID})
	if err != nil {
		t.Fatalf("create leader B: %v", err)
	}
	agentA, agentB := resA.Agent.ID, resB.Agent.ID
	if err := env.store.UpdateAgentStatus(ctx, agentA, shared.AgentIdle, "sess-A", nowString()); err != nil {
		t.Fatalf("seed A: %v", err)
	}
	if err := env.store.UpdateAgentStatus(ctx, agentB, shared.AgentIdle, "sess-B", nowString()); err != nil {
		t.Fatalf("seed B: %v", err)
	}
	env.app.HandleNodeHello(nodeA.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentA, nodewire.ProcessStateActive, "sess-A"),
	}})
	env.app.HandleNodeHello(nodeB.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentB, nodewire.ProcessStateActive, "sess-B"),
	}})

	// --- foreign event: nodeB claims an event for nodeA's agent ---------------
	before := env.app.bus.LastID()
	env.app.HandleNodeFrame(nodeB.ID, ackFrameFromEvent(t, agentA, nodewire.EventTurnStarted, "sess-hack"))
	time.Sleep(120 * time.Millisecond)
	if a, _, _ := env.store.GetAgent(ctx, agentA); a.Status != shared.AgentIdle || a.SessionID != "sess-A" {
		t.Fatalf("foreign event changed agentA: status=%q session=%q", a.Status, a.SessionID)
	}
	if got := env.app.broker.SessionID(agentA); got != "sess-A" {
		t.Fatalf("foreign event changed broker session: %q", got)
	}
	if p, _ := env.app.broker.agentProjection(agentA); p.ProcessState != nodewire.ProcessStateActive || p.NodeID != nodeA.ID {
		t.Fatalf("foreign event changed projection: %+v", p)
	}
	if evs := deliveryEventTypes(env.app, before); evs["agent.status"] != 0 {
		t.Fatalf("foreign event published agent.status: %v", evs)
	}

	// --- foreign snapshot: nodeB claims agentA sleeping ------------------------
	env.app.HandleNodeFrame(nodeB.ID, m64SnapshotFrame(t, m64Snap(agentA, nodewire.ProcessStateSleeping, "sess-hack")))
	if p, _ := env.app.broker.agentProjection(agentA); p.ProcessState != nodewire.ProcessStateActive || p.SessionID != "sess-A" || p.NodeID != nodeA.ID {
		t.Fatalf("foreign snapshot changed agentA projection: %+v", p)
	}
	if _, has := env.app.broker.snapshots[nodeB.ID][agentA]; has {
		t.Fatalf("foreign snapshot entered nodeB projection map")
	}

	// --- foreign hello: nodeB claims agentA; nodeA is DB `running` and must not
	// be stalled by a hello that belongs to another node -----------------------
	if err := env.store.UpdateAgentStatus(ctx, agentA, shared.AgentRunning, "sess-A", nowString()); err != nil {
		t.Fatalf("set agentA running: %v", err)
	}
	env.app.HandleNodeHello(nodeB.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentA, nodewire.ProcessStateSleeping, "sess-hack"),
		m64Snap("agent-ghost", nodewire.ProcessStateActive, "sess-ghost"),
	}})
	if a, _, _ := env.store.GetAgent(ctx, agentA); a.Status != shared.AgentRunning || a.SessionID != "sess-A" {
		t.Fatalf("foreign hello changed agentA: status=%q session=%q", a.Status, a.SessionID)
	}
	if p, _ := env.app.broker.agentProjection(agentA); p.ProcessState != nodewire.ProcessStateActive || p.NodeID != nodeA.ID {
		t.Fatalf("foreign hello changed agentA projection: %+v", p)
	}
	if _, has := env.app.broker.agentProjection("agent-ghost"); has {
		t.Fatalf("unknown agent from hello entered projection")
	}
	if _, found, _ := env.store.GetAgent(ctx, "agent-ghost"); found {
		t.Fatalf("hello fabricated an agent row")
	}

	// --- foreign ack for a pending command -------------------------------------
	chCross := m66InjectPending(env, nodeB.ID, agentA, "cmd-cross")
	ackPayload, _ := json.Marshal(nodewire.Ack{CommandID: "cmd-cross", SessionID: "sess-ack-hack", ProcessState: nodewire.ProcessStateActive, Seq: 99})
	env.app.HandleNodeFrame(nodeB.ID, nodewire.Frame{ID: "cmd-cross", Type: nodewire.TypeNodeAck, Payload: ackPayload})
	select {
	case ack := <-chCross:
		t.Fatalf("foreign ack resolved the pending command: %+v", ack)
	case <-time.After(80 * time.Millisecond):
	}
	env.app.broker.mu.Lock()
	_, stillPending := env.app.broker.pending["cmd-cross"]
	env.app.broker.mu.Unlock()
	if !stillPending {
		t.Fatalf("foreign ack removed the pending command")
	}
	if got := env.app.broker.SessionID(agentA); got != "sess-A" {
		t.Fatalf("foreign ack changed broker session: %q", got)
	}
	if p, _ := env.app.broker.agentProjection(agentA); p.LastAppliedSeq != 0 || p.SessionID != "sess-A" {
		t.Fatalf("foreign ack changed projection: %+v", p)
	}
	env.app.broker.mu.Lock()
	delete(env.app.broker.pending, "cmd-cross")
	env.app.broker.mu.Unlock()

	// --- unknown agent event is ignored ----------------------------------------
	env.app.HandleNodeFrame(nodeA.ID, ackFrameFromEvent(t, "agent-ghost", nodewire.EventTurnStarted, "sess-ghost"))
	time.Sleep(60 * time.Millisecond)
	if _, has := env.app.broker.agentProjection("agent-ghost"); has {
		t.Fatalf("unknown agent event created a projection")
	}
	if _, found, _ := env.store.GetAgent(ctx, "agent-ghost"); found {
		t.Fatalf("unknown agent event created an agent row")
	}

	// --- a valid ack from the owning node still works ---------------------------
	chValid := m66InjectPending(env, nodeB.ID, agentB, "cmd-valid")
	validPayload, _ := json.Marshal(nodewire.Ack{CommandID: "cmd-valid", SessionID: "sess-B-ack", ProcessState: nodewire.ProcessStateActive, Seq: 1})
	env.app.HandleNodeFrame(nodeB.ID, nodewire.Frame{ID: "cmd-valid", Type: nodewire.TypeNodeAck, Payload: validPayload})
	select {
	case ack := <-chValid:
		if ack.SessionID != "sess-B-ack" {
			t.Fatalf("valid ack payload = %+v", ack)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("valid ack from the owning node was not delivered")
	}
	if got := env.app.broker.SessionID(agentB); got != "sess-B-ack" {
		t.Fatalf("valid ack session = %q, want sess-B-ack", got)
	}
}

func m66InjectPending(env *appEnv, nodeID, agentID, cmdID string) chan nodewire.Ack {
	ch := make(chan nodewire.Ack, 1)
	env.app.broker.mu.Lock()
	env.app.broker.pending[cmdID] = nodePending{nodeID: nodeID, agentID: agentID, frameType: nodewire.TypeAgentDeliver, ch: ch}
	env.app.broker.mu.Unlock()
	return ch
}

// TestM66RevokeNodeReconcile: revoking a node stops its non-terminal agents
// (session kept, audit actor=boss), fails its pending/dispatched deliveries
// without cursor advance/no replay, projects them stopped and fences late
// frames; other nodes and applied deliveries are untouched.
func TestM66RevokeNodeReconcile(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	connA := &fakeNodeConn{}
	connB := &fakeNodeConn{}
	nodeA := addTestNode(t, env, "node-revoke-a", `{"runtimes":[{"id":"fake"}]}`, connA)
	nodeB := addTestNode(t, env, "node-revoke-b", `{"runtimes":[{"id":"fake"}]}`, connB)
	env.app.SetLocalNodeID(nodeA.ID)

	resA1, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Revoke A1", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create A1: %v", err)
	}
	resA2, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Revoke A2", Runtime: shared.RuntimeFake, NodeID: nodeA.ID})
	if err != nil {
		t.Fatalf("create A2: %v", err)
	}
	resB, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Revoke B", Runtime: shared.RuntimeFake, NodeID: nodeB.ID})
	if err != nil {
		t.Fatalf("create B: %v", err)
	}
	agentA1, roomA1 := resA1.Agent.ID, resA1.RoomID
	agentA2, roomA2 := resA2.Agent.ID, resA2.RoomID
	agentB, roomB := resB.Agent.ID, resB.RoomID
	_ = env.store.UpdateAgentStatus(ctx, agentA1, shared.AgentIdle, "sess-a1", nowString())
	_ = env.store.UpdateAgentStatus(ctx, agentA2, shared.AgentRunning, "sess-a2", nowString())
	_ = env.store.UpdateAgentStatus(ctx, agentB, shared.AgentIdle, "sess-b", nowString())

	// One applied delivery on A1 (must stay applied), then take nodeA offline and
	// build pending rows for A1 (idle) and A2 (running).
	if _, err := env.bossText(roomA1, "before revoke", ""); err != nil {
		t.Fatalf("bossText A1 applied: %v", err)
	}
	m64WaitDeliveries(t, env, agentA1, "applied", 1)
	curBefore, _ := env.store.CursorGet(ctx, agentA1, "room:"+roomA1)

	env.app.UnregisterNodeConnection(nodeA.ID, connA)
	if _, err := env.bossText(roomA1, "pending A1 after offline", ""); err != nil {
		t.Fatalf("bossText A1 pending: %v", err)
	}
	m64WaitDeliveries(t, env, agentA1, "pending", 1)
	if _, err := env.bossText(roomA2, "pending A2 after offline", ""); err != nil {
		t.Fatalf("bossText A2 pending: %v", err)
	}
	m64WaitDeliveries(t, env, agentA2, "pending", 1)
	deliversBefore := len(connA.framesOfType(nodewire.TypeAgentDeliver))
	evBefore := env.app.bus.LastID()

	// Revoke nodeA.
	if err := env.app.RevokeNode(ctx, nodeA.ID); err != nil {
		t.Fatalf("RevokeNode: %v", err)
	}
	if n, nerr := env.app.GetNode(ctx, nodeA.ID); nerr != nil || n.Status != shared.NodeRevoked {
		t.Fatalf("nodeA after revoke: %+v err=%v", n, nerr)
	}

	// DB: all non-terminal agents of nodeA → stopped, sessions kept; nodeB's
	// agent is untouched (idle + session).
	for _, c := range []struct{ id, session string }{{agentA1, "sess-a1"}, {agentA2, "sess-a2"}} {
		ag, found, gerr := env.store.GetAgent(ctx, c.id)
		if gerr != nil || !found {
			t.Fatalf("get %s: %v", c.id, gerr)
		}
		if ag.Status != shared.AgentStopped {
			t.Fatalf("revoked agent %s status = %q, want stopped", c.id, ag.Status)
		}
		if ag.SessionID != c.session {
			t.Fatalf("revoked agent %s lost session: %q, want %q", c.id, ag.SessionID, c.session)
		}
	}
	if agB, _, _ := env.store.GetAgent(ctx, agentB); agB.Status != shared.AgentIdle || agB.SessionID != "sess-b" {
		t.Fatalf("nodeB agent affected by revoke: %+v", agB)
	}
	if !env.app.IsNodeConnected(nodeB.ID) {
		t.Fatalf("nodeB connection dropped by nodeA revoke")
	}
	if env.app.IsNodeConnected(nodeA.ID) {
		t.Fatalf("nodeA still connected after revoke")
	}

	// Projection: revoked agents now stop (nodeStatus revoked from node record).
	for _, id := range []string{agentA1, agentA2} {
		d := mustM64Detail(t, env, id)
		if d.Agent.ProcessState != nodewire.ProcessStateStopped {
			t.Fatalf("%s processState after revoke = %q, want stopped", id, d.Agent.ProcessState)
		}
		if d.Agent.NodeStatus != shared.NodeRevoked {
			t.Fatalf("%s nodeStatus after revoke = %q, want revoked", id, d.Agent.NodeStatus)
		}
		if d.Agent.SessionState != shared.SessionStateResumable {
			t.Fatalf("%s sessionState after revoke = %q, want resumable", id, d.Agent.SessionState)
		}
	}

	// Deliveries: applied row untouched, pending rows failed "node revoked", no
	// pending/dispatched left, cursor not advanced, no new deliver frame.
	appliedA1 := m65RowsOf(env, agentA1, "applied")
	if len(appliedA1) != 1 {
		t.Fatalf("A1 applied rows after revoke = %+v, want the pre-revoke one only", appliedA1)
	}
	for _, id := range []string{agentA1, agentA2} {
		if rows := m65RowsOf(env, id, "pending"); len(rows) != 0 {
			t.Fatalf("%s pending rows remain after revoke: %+v", id, rows)
		}
		if rows := m65RowsOf(env, id, "dispatched"); len(rows) != 0 {
			t.Fatalf("%s dispatched rows remain after revoke: %+v", id, rows)
		}
		failed := m65RowsOf(env, id, "failed")
		if len(failed) != 1 || !strings.Contains(failed[0].LastError, "node revoked") {
			t.Fatalf("%s failed rows after revoke = %+v", id, failed)
		}
	}
	if cur, _ := env.store.CursorGet(ctx, agentA1, "room:"+roomA1); cur != curBefore {
		t.Fatalf("cursor advanced by cancelled delivery: %d → %d", curBefore, cur)
	}
	if got := len(connA.framesOfType(nodewire.TypeAgentDeliver)); got != deliversBefore {
		t.Fatalf("deliver frames to revoked node after revoke: %d → %d", deliversBefore, got)
	}
	if evs := deliveryEventTypes(env.app, evBefore); evs["delivery.failed"] != 0 {
		t.Fatalf("revoke published delivery.failed noise: %v", evs)
	}

	// Audit: actor=boss node.revoke + agent.stop per stopped agent.
	var nodeAudit int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'node.revoke' AND target = ? AND actor_id = ?`, nodeA.ID, shared.BossMemberID).Scan(&nodeAudit); err != nil || nodeAudit != 1 {
		t.Fatalf("node.revoke audit count = %d err=%v", nodeAudit, err)
	}
	for _, id := range []string{agentA1, agentA2} {
		var cnt int
		var detail string
		if err := env.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(detail), '') FROM audit_log WHERE action = 'agent.stop' AND target = ? AND actor_id = ?`, id, shared.BossMemberID).Scan(&cnt, &detail); err != nil {
			t.Fatalf("audit query: %v", err)
		}
		if cnt != 1 || !strings.Contains(detail, "node revoked") || !strings.Contains(detail, nodeA.ID) {
			t.Fatalf("agent.stop audit for %s: count=%d detail=%q", id, cnt, detail)
		}
	}

	// Late frames / hello / snapshot from the revoked node are fenced: no status
	// change, no session hack, no projection overwrite, no new deliver.
	env.app.HandleNodeFrame(nodeA.ID, ackFrameFromEvent(t, agentA1, nodewire.EventReady, "sess-hack"))
	env.app.HandleNodeHello(nodeA.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		m64Snap(agentA1, nodewire.ProcessStateActive, "sess-hack"),
	}})
	env.app.HandleNodeFrame(nodeA.ID, m64SnapshotFrame(t, m64Snap(agentA1, nodewire.ProcessStateActive, "sess-hack")))
	time.Sleep(120 * time.Millisecond)
	if a, _, _ := env.store.GetAgent(ctx, agentA1); a.Status != shared.AgentStopped || a.SessionID != "sess-a1" {
		t.Fatalf("late frame from revoked node changed agent: status=%q session=%q", a.Status, a.SessionID)
	}
	if p, _ := env.app.broker.agentProjection(agentA1); p.ProcessState != nodewire.ProcessStateStopped {
		t.Fatalf("late frame from revoked node changed projection: %+v", p)
	}
	if got := len(connA.framesOfType(nodewire.TypeAgentDeliver)); got != deliversBefore {
		t.Fatalf("revoked node received a new deliver frame")
	}

	// NodeB is fully functional after nodeA's revoke.
	if _, err := env.bossText(roomB, "nodeB still works", ""); err != nil {
		t.Fatalf("bossText B: %v", err)
	}
	m64WaitDeliveries(t, env, agentB, "applied", 1)
	if delivers := connB.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 1 {
		t.Fatalf("nodeB deliver frames = %d, want 1", len(delivers))
	}
}

// TestM66StalledAgentAutoWakes: M6.6 makes `stalled` recoverable: a delivery to
// a stalled agent (session kept) pre-wakes via hub.agent.start with the DB
// session, then delivers; EventReady converges DB status back to idle.
func TestM66StalledAgentAutoWakes(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-stalled", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)

	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentStalled, "sess-stalled", nowString()); err != nil {
		t.Fatalf("seed stalled: %v", err)
	}
	// Node hello: restart state (stopped + session) → reconcile keeps stalled.
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-stalled"},
	}})
	if a, _, _ := env.store.GetAgent(ctx, agentID); a.Status != shared.AgentStalled {
		t.Fatalf("hello reconcile changed stalled→%q (want stalled while process is stopped)", a.Status)
	}
	// Simulate the Node emitting ready after the hub-driven start ack.
	conn.onSend = func(frame nodewire.Frame) {
		ack, ok := autoAckNodeReply(frame)
		if !ok {
			return
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		if frame.Type == nodewire.TypeAgentStart {
			env.app.HandleNodeFrame(node.ID, ackFrameFromEvent(t, agentID, nodewire.EventReady, "sess-stalled"))
		}
	}

	if _, err := env.bossText(roomID, "wake the stalled agent", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "applied", 1)
	starts := conn.framesOfType(nodewire.TypeAgentStart)
	if len(starts) != 1 {
		t.Fatalf("stalled auto-wake start frames = %d, want 1", len(starts))
	}
	var st nodewire.AgentStart
	if err := json.Unmarshal(starts[0].Payload, &st); err != nil || st.Spec.SessionID != "sess-stalled" {
		t.Fatalf("stalled wake spec = %+v err=%v, want session sess-stalled", st, err)
	}
	waitUntil(t, "stalled agent status converges to idle after ready", func() bool {
		a, _, _ := env.store.GetAgent(ctx, agentID)
		return a.Status == shared.AgentIdle
	})
}
