package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// TestNodeBrokerAgentRuntimeContract pins the explicit runtime.AgentRuntime
// semantics of the Hub-side nodeBroker: old-node unknown reports, seq passing,
// session/runtimeVersion cache, conditional token-bound cancel and the
// unsupported State / empty CachedDelivery defaults.
func TestNodeBrokerAgentRuntimeContract(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	var nodeID string
	conn.onSend = func(frame nodewire.Frame) {
		var ack nodewire.Ack
		switch frame.Type {
		case nodewire.TypeAgentStart:
			var p nodewire.AgentStart
			if err := json.Unmarshal(frame.Payload, &p); err != nil {
				return
			}
			ack = nodewire.Ack{
				CommandID: frame.ID, SessionID: "sess-start-" + p.AgentID,
				RuntimeVersion: "start-ver-1", ProcessState: nodewire.ProcessStateActive,
			}
		case nodewire.TypeAgentDeliver:
			var p nodewire.AgentDeliver
			if err := json.Unmarshal(frame.Payload, &p); err != nil {
				return
			}
			if p.DeliveryID == "dlv-old-node-steer" {
				// Old node: omits appliedMode/degraded/turnActive/session/version.
				ack = nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID}
			} else {
				ack = nodewire.Ack{
					CommandID: frame.ID, DeliveryID: p.DeliveryID, AppliedMode: p.Mode,
					SessionID: "sess-contract", RuntimeVersion: "ver-contract",
					ProcessState: nodewire.ProcessStateActive,
				}
			}
		case nodewire.TypeAgentCancel:
			ack = nodewire.Ack{CommandID: frame.ID, ProcessState: nodewire.ProcessStateActive}
		default:
			return
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	node := addTestNode(t, env, "node-contract", `{"runtimes":[{"id":"fake"}]}`, conn)
	nodeID = node.ID
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)

	broker := env.app.broker
	if broker == nil {
		t.Fatalf("node mode broker is nil")
	}

	if broker.UnknownActiveTurnFallsBackToDB() {
		t.Fatalf("node broker UnknownActiveTurnFallsBackToDB = true, want false")
	}
	if _, perr := broker.PersistToolOutput(ctx, agentID, "kb_read", "{}"); perr == nil {
		t.Fatalf("PersistToolOutput on a node without toolOutput support succeeded, want error")
	} else if se, ok := shared.AsError(perr); !ok || se.Code != nodewire.CodeToolOutputUnsupported {
		t.Fatalf("PersistToolOutput error = %v, want %s", perr, nodewire.CodeToolOutputUnsupported)
	}

	// No projection yet (old node / no snapshot): observations are unknown or
	// explicitly unsupported; there is no broker-side delivery cache.
	if active, known := broker.ActiveTurn(agentID); active || known {
		t.Fatalf("ActiveTurn before snapshot = %v, %v; want false, false", active, known)
	}
	if active, turnID, known := broker.ActiveTurnInfo(agentID); active || turnID != "" || known {
		t.Fatalf("ActiveTurnInfo before snapshot = %v, %q, %v; want false, \"\", false", active, turnID, known)
	}
	if _, err := broker.State(agentID); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("State error = %v, want ErrUnsupported", err)
	}
	if _, ok := broker.CachedDelivery(agentID, "dlv-contract-seq"); ok {
		t.Fatalf("CachedDelivery = hit, want miss")
	}
	if got := broker.SessionID(agentID); got != "" {
		t.Fatalf("SessionID before ack = %q, want empty", got)
	}
	if got := broker.RuntimeVersion(agentID); got != "" {
		t.Fatalf("RuntimeVersion before ack = %q, want empty", got)
	}

	// SendWithSeqResult carries the Hub seq verbatim in AgentDeliver.
	res, err := broker.SendWithSeqResult(ctx, agentID, "hello", runtime.ModeFollowup, "dlv-contract-seq", 77)
	if err != nil {
		t.Fatalf("SendWithSeqResult: %v", err)
	}
	if res.Applied != runtime.ModeFollowup || res.Degraded {
		t.Fatalf("SendWithSeqResult result = %+v, want followup non-degraded", res)
	}
	delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
	if len(delivers) != 1 {
		t.Fatalf("deliver frames = %d, want 1", len(delivers))
	}
	var deliver nodewire.AgentDeliver
	if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil {
		t.Fatalf("decode deliver: %v", err)
	}
	if deliver.Seq != 77 || deliver.DeliveryID != "dlv-contract-seq" || deliver.AgentID != agentID {
		t.Fatalf("deliver payload = %+v, want seq=77 id=dlv-contract-seq agent=%s", deliver, agentID)
	}
	if got := broker.SessionID(agentID); got != "sess-contract" {
		t.Fatalf("SessionID after ack = %q, want sess-contract", got)
	}
	if got := broker.RuntimeVersion(agentID); got != "ver-contract" {
		t.Fatalf("RuntimeVersion after ack = %q, want ver-contract", got)
	}
	// The ack omitted turnActive (old node): still unknown, never guessed busy.
	if active, known := broker.ActiveTurn(agentID); active || known {
		t.Fatalf("ActiveTurn after old-node ack = %v, %v; want false, false", active, known)
	}
	if active, turnID, known := broker.ActiveTurnInfo(agentID); active || turnID != "" || known {
		t.Fatalf("ActiveTurnInfo after old-node ack = %v, %q, %v; want false, \"\", false", active, turnID, known)
	}

	// Old-node ack omitting appliedMode for a steer request keeps the legacy
	// degraded-to-followup semantics (never guesses steer).
	oldRes, err := broker.SendWithSeqResult(ctx, agentID, "legacy", runtime.ModeSteer, "dlv-old-node-steer", 78)
	if err != nil {
		t.Fatalf("old-node SendWithSeqResult: %v", err)
	}
	if oldRes.Applied != runtime.ModeFollowup || !oldRes.Degraded || oldRes.DegradeReason != "legacy-node-missing-applied-mode" {
		t.Fatalf("old-node result = %+v, want followup/degraded/legacy-node-missing-applied-mode", oldRes)
	}

	// A node snapshot with an explicit turn report makes active state known.
	activeSnap := m64Snap(agentID, nodewire.ProcessStateActive, "sess-contract")
	activeSnap.Status = shared.AgentRunning
	activeSnap.TurnActive = boolPtrFlag(true)
	activeSnap.TurnToken = "turn-tok-1"
	activeSnap.EventSeq = 3
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{activeSnap}})
	if active, known := broker.ActiveTurn(agentID); !active || !known {
		t.Fatalf("ActiveTurn active snapshot = %v, %v; want true, true", active, known)
	}
	if active, turnID, known := broker.ActiveTurnInfo(agentID); !active || turnID != "turn-tok-1" || !known {
		t.Fatalf("ActiveTurnInfo active snapshot = %v, %q, %v; want true, turn-tok-1, true", active, turnID, known)
	}

	// CancelTurn and CancelWithToken both route the expected token on the wire.
	cancelled, err := broker.CancelTurn(ctx, agentID, "turn-tok-1")
	if err != nil || !cancelled {
		t.Fatalf("CancelTurn = %v, %v; want true, nil", cancelled, err)
	}
	if err := broker.CancelWithToken(ctx, agentID, "turn-tok-2"); err != nil {
		t.Fatalf("CancelWithToken = %v", err)
	}
	cancels := conn.framesOfType(nodewire.TypeAgentCancel)
	if len(cancels) != 2 {
		t.Fatalf("cancel frames = %d, want 2", len(cancels))
	}
	var firstCancel, secondCancel nodewire.AgentCancel
	if err := json.Unmarshal(cancels[0].Payload, &firstCancel); err != nil {
		t.Fatalf("decode first cancel: %v", err)
	}
	if err := json.Unmarshal(cancels[1].Payload, &secondCancel); err != nil {
		t.Fatalf("decode second cancel: %v", err)
	}
	if firstCancel.ExpectedTurnToken != "turn-tok-1" || firstCancel.AgentID != agentID {
		t.Fatalf("CancelTurn payload = %+v, want token turn-tok-1", firstCancel)
	}
	if secondCancel.ExpectedTurnToken != "turn-tok-2" || secondCancel.AgentID != agentID {
		t.Fatalf("CancelWithToken payload = %+v, want token turn-tok-2", secondCancel)
	}

	// An empty token is refused before any frame (never an unconditional cancel).
	if err := broker.CancelWithToken(ctx, agentID, "   "); err == nil {
		t.Fatalf("CancelWithToken empty token succeeded, want bad-arg error")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("CancelWithToken empty token error = %v, want %s", err, shared.CodeBadArg)
	}
	if got := len(conn.framesOfType(nodewire.TypeAgentCancel)); got != 2 {
		t.Fatalf("cancel frames after empty token = %d, want 2", got)
	}

	// ForgetSession drops the in-memory session cache; an explicit idle turn
	// report is known (not unknown).
	broker.ForgetSession(agentID)
	if got := broker.SessionID(agentID); got != "" {
		t.Fatalf("SessionID after ForgetSession = %q, want empty", got)
	}
	idleSnap := m64Snap(agentID, nodewire.ProcessStateActive, "sess-contract")
	idleSnap.Status = shared.AgentIdle
	idleSnap.TurnActive = boolPtrFlag(false)
	idleSnap.EventSeq = 4
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{idleSnap}})
	if active, known := broker.ActiveTurn(agentID); active || !known {
		t.Fatalf("ActiveTurn explicit idle = %v, %v; want false, true", active, known)
	}
	if active, turnID, known := broker.ActiveTurnInfo(agentID); active || turnID != "" || !known {
		t.Fatalf("ActiveTurnInfo explicit idle = %v, %q, %v; want false, \"\", true", active, turnID, known)
	}
}

// Compact (#54 C1) is in-process only today: node mode explicitly reports
// ErrUnsupported rather than pretending success (no hub.agent.compact control
// frame yet; documented gap).
func TestNodeBrokerCompactUnsupported(t *testing.T) {
	broker := &nodeBroker{}
	if err := broker.Compact(context.Background(), "ag-anything"); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("nodeBroker.Compact = %v, want ErrUnsupported", err)
	}
}
