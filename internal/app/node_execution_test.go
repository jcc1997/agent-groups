package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// TestFakeRuntimeNodeSemanticsDefaults pins the nil-broker (in-process runtime)
// side of the node execution adapter: every method returns the historical
// non-node default without panicking, and the ActiveTurn unknown DB fallback
// behaves exactly as before.
func TestFakeRuntimeNodeSemanticsDefaults(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _ := m64CreateLeader(t, env)
	if env.app.broker != nil {
		t.Fatalf("in-process runtime env has broker != nil")
	}

	if !env.app.pendingDeliveryTargetReady(ctx, agentID) {
		t.Fatalf("pendingDeliveryTargetReady without node broker = false, want true")
	}
	if _, ok := env.app.broker.appliedModeAtSeq(agentID, 1); ok {
		t.Fatalf("appliedModeAtSeq without node broker = hit, want miss")
	}
	if state, active := env.app.nodeProcessStateForReconcile(agentID); state != "not_applicable" || !active {
		t.Fatalf("nodeProcessStateForReconcile = %q, %v; want not_applicable, true", state, active)
	}
	if !env.app.broker.pendingRestartTargetReady("node-missing") {
		t.Fatalf("pendingRestartTargetReady without node broker = false, want true")
	}
	if h := env.app.ChannelHealthForAgent(shared.Agent{ID: agentID}, time.Now().UTC()); h != nil {
		t.Fatalf("ChannelHealthForAgent without node broker = %+v, want nil", h)
	}

	ag, found, err := env.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		t.Fatalf("get agent: found=%v err=%v", found, err)
	}
	env.app.decorateRuntimeProjection(ctx, &ag)
	if ag.ProcessState != "" || ag.SessionState != "" || ag.Health != nil || ag.NodeStatus != "" || ag.NodeName != "" {
		t.Fatalf("decorateRuntimeProjection without node broker changed agent: %+v", ag)
	}

	nodeID, node, err := env.app.broker.resolveCreatePlacement(ctx, "node-x")
	if err != nil || nodeID != "node-x" || node.ID != "" {
		t.Fatalf("resolveCreatePlacement = %q, %+v, %v; want unchanged node-x, zero node, nil", nodeID, node, err)
	}
	if err := env.app.broker.validateCreateRuntimeModel(shared.Node{}, "fake", ""); err != nil {
		t.Fatalf("validateCreateRuntimeModel without broker = %v, want nil", err)
	}
	beforeNodeID := ag.NodeID
	if err := env.app.broker.prepareStartPlacement(ctx, &ag); err != nil {
		t.Fatalf("prepareStartPlacement without broker = %v, want nil", err)
	}
	if ag.NodeID != beforeNodeID {
		t.Fatalf("prepareStartPlacement changed nodeId %q -> %q", beforeNodeID, ag.NodeID)
	}
	if _, _, _, err := env.app.broker.prepareNodeIDUpdate(ctx, ag, ""); err != nil {
		t.Fatalf("prepareNodeIDUpdate empty = %v, want nil", err)
	}
	if _, _, _, err := env.app.broker.prepareNodeIDUpdate(ctx, ag, ag.NodeID); err != nil {
		t.Fatalf("prepareNodeIDUpdate same node = %v, want nil", err)
	}
	if _, _, _, err := env.app.broker.prepareNodeIDUpdate(ctx, ag, "node-other"); err == nil {
		t.Fatalf("prepareNodeIDUpdate different node without broker succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeImmutable || !strings.Contains(se.Message, "in-process runtime") {
		t.Fatalf("prepareNodeIDUpdate error = %v, want NODE_IMMUTABLE in-process runtime", err)
	}
	// Non-node mode skips decoding/validating the prior snapshot even if malformed.
	if err := env.app.broker.validateConfigPlacement(ctx, ag, json.RawMessage("{bad"), agents.Config{},
		"fake", "", "fake", "", "", shared.Node{}, false); err != nil {
		t.Fatalf("validateConfigPlacement without broker = %v, want nil", err)
	}
	if err := env.app.autoWakeAgent(ctx, agentID, "test"); err != nil {
		t.Fatalf("autoWakeAgent without broker = %v, want nil", err)
	}
	if out, err := env.app.runtime.PersistToolOutput(ctx, agentID, "kb_read", "{}"); !errors.Is(err, runtime.ErrUnsupported) || out != (runtime.ToolOutput{}) {
		t.Fatalf("PersistToolOutput fake runtime = %+v, %v; want zero, ErrUnsupported", out, err)
	}

	// Fake runtime unknown ActiveTurn keeps the weak DB running fallback.
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentRunning, "", nowString()); err != nil {
		t.Fatalf("set running: %v", err)
	}
	if busy, confirmed := env.app.deliveryAgentActivity(ctx, agentID); !busy || confirmed {
		t.Fatalf("deliveryAgentActivity fake unknown = %v, %v; want true, false (DB fallback)", busy, confirmed)
	}
	env.rt.setActiveTurn(agentID, true, true)
	if busy, confirmed := env.app.deliveryAgentActivity(ctx, agentID); !busy || !confirmed {
		t.Fatalf("deliveryAgentActivity fake known = %v, %v; want true, true", busy, confirmed)
	}
}

// TestNodeBrokerNodeSemantics pins the node-mode side of the same adapter
// methods: explicit projection/connection/seq/activity semantics, including
// the old-node unknown ActiveTurn rule (never guessed from stale DB status).
func TestNodeBrokerNodeSemantics(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-semantics", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)

	if !env.app.pendingDeliveryTargetReady(ctx, agentID) {
		t.Fatalf("pendingDeliveryTargetReady connected node = false, want true")
	}
	if !env.app.broker.pendingRestartTargetReady(node.ID) {
		t.Fatalf("pendingRestartTargetReady connected node = false, want true")
	}
	if state, active := env.app.nodeProcessStateForReconcile(agentID); state != "" || active {
		t.Fatalf("nodeProcessStateForReconcile no projection = %q, %v; want \"\", false", state, active)
	}
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentRunning, "sess-sem", nowString()); err != nil {
		t.Fatalf("set running: %v", err)
	}
	// Old node: no TurnActive report => unknown => not busy, never DB fallback.
	if busy, confirmed := env.app.deliveryAgentActivity(ctx, agentID); busy || confirmed {
		t.Fatalf("deliveryAgentActivity node unknown = %v, %v; want false, false", busy, confirmed)
	}

	snap := m64Snap(agentID, nodewire.ProcessStateActive, "sess-sem")
	snap.LastAppliedSeq = 5
	snap.LastAppliedMode = string(runtime.ModeFollowup)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})
	if mode, ok := env.app.broker.appliedModeAtSeq(agentID, 5); !ok || mode != runtime.ModeFollowup {
		t.Fatalf("appliedModeAtSeq(5) = %q, %v; want followup, true", mode, ok)
	}
	if _, ok := env.app.broker.appliedModeAtSeq(agentID, 4); ok {
		t.Fatalf("appliedModeAtSeq(4) = hit, want miss (seq mismatch)")
	}
	if state, active := env.app.nodeProcessStateForReconcile(agentID); state != nodewire.ProcessStateActive || !active {
		t.Fatalf("nodeProcessStateForReconcile active = %q, %v; want active, true", state, active)
	}

	activeSnap := m64Snap(agentID, nodewire.ProcessStateActive, "sess-sem")
	activeSnap.LastAppliedSeq = 5
	activeSnap.TurnActive = boolPtrFlag(true)
	activeSnap.TurnToken = "turn-sem-1"
	activeSnap.EventSeq = 6
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{activeSnap}})
	if busy, confirmed := env.app.deliveryAgentActivity(ctx, agentID); !busy || !confirmed {
		t.Fatalf("deliveryAgentActivity node TurnActive=true = %v, %v; want true, true", busy, confirmed)
	}

	sleepSnap := m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-sem")
	sleepSnap.LastAppliedSeq = 5
	sleepSnap.TurnActive = boolPtrFlag(false)
	sleepSnap.EventSeq = 7
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{sleepSnap}})
	if state, active := env.app.nodeProcessStateForReconcile(agentID); state != nodewire.ProcessStateSleeping || active {
		t.Fatalf("nodeProcessStateForReconcile sleeping = %q, %v; want sleeping, false", state, active)
	}
	if busy, confirmed := env.app.deliveryAgentActivity(ctx, agentID); busy || confirmed {
		t.Fatalf("deliveryAgentActivity node TurnActive=false = %v, %v; want false, false", busy, confirmed)
	}

	if h := env.app.ChannelHealthForAgent(shared.Agent{ID: agentID}, time.Now().UTC()); h == nil {
		t.Fatalf("ChannelHealthForAgent node mode = nil, want projection")
	}

	// Disconnect gates delivery/deferred-restart for non-terminal agents;
	// terminal agents bypass the delivery target gate.
	env.app.UnregisterNodeConnection(node.ID, conn)
	if env.app.pendingDeliveryTargetReady(ctx, agentID) {
		t.Fatalf("pendingDeliveryTargetReady disconnected node = true, want false")
	}
	if env.app.broker.pendingRestartTargetReady(node.ID) {
		t.Fatalf("pendingRestartTargetReady disconnected node = true, want false")
	}
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentStopped, "sess-sem", nowString()); err != nil {
		t.Fatalf("set stopped: %v", err)
	}
	if !env.app.pendingDeliveryTargetReady(ctx, agentID) {
		t.Fatalf("pendingDeliveryTargetReady terminal agent = false, want true (bypass gate)")
	}
}

// TestNodeBrokerSendWithSeqResultOwnsAutoWake verifies the node-only delivery
// semantics moved from the app into the broker's AgentRuntime method: pre-wake
// from a sleeping/stopped snapshot and the single AGENT_NOT_RUNNING retry.
func TestNodeBrokerSendWithSeqResultOwnsAutoWake(t *testing.T) {
	t.Run("pre-wake from snapshot", func(t *testing.T) {
		env := newNodeModeEnv(t)
		ctx := context.Background()
		conn := &fakeNodeConn{}
		var nodeID string
		conn.onSend = func(frame nodewire.Frame) {
			var ack nodewire.Ack
			switch frame.Type {
			case nodewire.TypeAgentStart:
				ack = nodewire.Ack{CommandID: frame.ID, SessionID: "sess-pre", ProcessState: nodewire.ProcessStateActive}
			case nodewire.TypeAgentDeliver:
				var p nodewire.AgentDeliver
				_ = json.Unmarshal(frame.Payload, &p)
				ack = nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID, AppliedMode: p.Mode, ProcessState: nodewire.ProcessStateActive}
			default:
				return
			}
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
		node := addTestNode(t, env, "node-pre-wake", `{"runtimes":[{"id":"fake"}]}`, conn)
		nodeID = node.ID
		env.app.SetLocalNodeID(node.ID)
		agentID, _ := m64CreateLeader(t, env)
		if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-pre", nowString()); err != nil {
			t.Fatalf("set idle: %v", err)
		}
		env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
			m64Snap(agentID, nodewire.ProcessStateSleeping, "sess-pre"),
		}})

		res, err := env.app.runtime.SendWithSeqResult(ctx, agentID, "hello", runtime.ModeFollowup, "dlv-direct-pre", 11)
		if err != nil || res.Applied != runtime.ModeFollowup {
			t.Fatalf("SendWithSeqResult = %+v, %v; want followup, nil", res, err)
		}
		starts := conn.framesOfType(nodewire.TypeAgentStart)
		if len(starts) != 1 {
			t.Fatalf("pre-wake start frames = %d, want 1", len(starts))
		}
		var start nodewire.AgentStart
		if err := json.Unmarshal(starts[0].Payload, &start); err != nil || start.Spec.SessionID != "sess-pre" {
			t.Fatalf("start payload = %+v err=%v, want DB session sess-pre", start, err)
		}
		delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
		if len(delivers) != 1 {
			t.Fatalf("deliver frames = %d, want 1", len(delivers))
		}
		var deliver nodewire.AgentDeliver
		if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil || deliver.DeliveryID != "dlv-direct-pre" || deliver.Seq != 11 {
			t.Fatalf("deliver payload = %+v err=%v, want id dlv-direct-pre seq 11", deliver, err)
		}
	})

	t.Run("agent not running retry once", func(t *testing.T) {
		env := newNodeModeEnv(t)
		ctx := context.Background()
		conn := &fakeNodeConn{}
		var nodeID string
		started := false
		conn.onSend = func(frame nodewire.Frame) {
			var ack nodewire.Ack
			switch frame.Type {
			case nodewire.TypeAgentStart:
				started = true
				ack = nodewire.Ack{CommandID: frame.ID, SessionID: "sess-nr", ProcessState: nodewire.ProcessStateActive}
			case nodewire.TypeAgentDeliver:
				var p nodewire.AgentDeliver
				_ = json.Unmarshal(frame.Payload, &p)
				if !started {
					ack = nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeAgentNotRunning, Error: "agent is not running"}
				} else {
					ack = nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID, AppliedMode: p.Mode, ProcessState: nodewire.ProcessStateActive}
				}
			default:
				return
			}
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
		node := addTestNode(t, env, "node-nr-direct", `{"runtimes":[{"id":"fake"}]}`, conn)
		nodeID = node.ID
		env.app.SetLocalNodeID(node.ID)
		agentID, _ := m64CreateLeader(t, env)
		if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-nr", nowString()); err != nil {
			t.Fatalf("set idle: %v", err)
		}

		res, err := env.app.runtime.SendWithSeqResult(ctx, agentID, "hello", runtime.ModeFollowup, "dlv-direct-nr", 12)
		if err != nil || res.Applied != runtime.ModeFollowup {
			t.Fatalf("SendWithSeqResult = %+v, %v; want followup, nil", res, err)
		}
		if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
			t.Fatalf("auto-wake start frames = %d, want 1", len(starts))
		}
		if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 2 {
			t.Fatalf("deliver frames = %d, want 2 (initial AGENT_NOT_RUNNING + one retry)", len(delivers))
		}
	})
}
