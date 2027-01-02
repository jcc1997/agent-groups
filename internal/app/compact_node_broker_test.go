package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

const compactNodeCaps = `{"runtimes":[{"id":"fake"}],"compact":true}`
const compactLegacyNodeCaps = `{"runtimes":[{"id":"fake"}]}`

func newCompactNodeEnv(t *testing.T, caps string, onCompact func(frame nodewire.Frame) nodewire.Ack) (*appEnv, *fakeNodeConn, string) {
	t.Helper()
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	var nodeID string
	conn.onSend = func(frame nodewire.Frame) {
		var ack nodewire.Ack
		if frame.Type == nodewire.TypeAgentCompact {
			if onCompact != nil {
				ack = onCompact(frame)
			} else {
				ack = nodewire.Ack{CommandID: frame.ID}
			}
		} else {
			auto, ok := autoAckNodeReply(frame)
			if !ok {
				return
			}
			ack = auto
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	node := addTestNode(t, env, "node-compact-"+t.Name(), caps, conn)
	nodeID = node.ID
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)
	return env, conn, agentID
}

// A node without the additive compact capability is refused fast with
// ErrUnsupported and never sent the unknown hub.agent.compact frame.
func TestNodeBrokerCompactLegacyNodeFailsFast(t *testing.T) {
	env, conn, agentID := newCompactNodeEnv(t, compactLegacyNodeCaps, nil)
	err := env.app.broker.Compact(context.Background(), agentID)
	if !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("Compact on legacy node = %v, want ErrUnsupported", err)
	}
	if got := len(conn.framesOfType(nodewire.TypeAgentCompact)); got != 0 {
		t.Fatalf("legacy node received %d compact frames, want 0", got)
	}
}

// A node advertising compact receives hub.agent.compact and a successful ack
// completes Compact.
func TestNodeBrokerCompactSuccess(t *testing.T) {
	env, conn, agentID := newCompactNodeEnv(t, compactNodeCaps, nil)
	if err := env.app.broker.Compact(context.Background(), agentID); err != nil {
		t.Fatalf("Compact = %v, want nil", err)
	}
	frames := conn.framesOfType(nodewire.TypeAgentCompact)
	if len(frames) != 1 {
		t.Fatalf("compact frames = %d, want 1", len(frames))
	}
	var p nodewire.AgentCompact
	if err := json.Unmarshal(frames[0].Payload, &p); err != nil {
		t.Fatalf("decode compact payload: %v", err)
	}
	if p.AgentID != agentID || p.CommandID != frames[0].ID {
		t.Fatalf("compact payload = %+v, want agentId=%s commandId=%s", p, agentID, frames[0].ID)
	}
}

// A node that advertises compact but whose runtime lacks the capability acks
// COMPACT_UNSUPPORTED, which maps back onto runtime.ErrUnsupported.
func TestNodeBrokerCompactMapsUnsupportedAck(t *testing.T) {
	env, _, agentID := newCompactNodeEnv(t, compactNodeCaps, func(frame nodewire.Frame) nodewire.Ack {
		return nodewire.Ack{
			CommandID: frame.ID,
			ErrorCode: nodewire.CodeAgentCompactUnsupported,
			Error:     "runtime does not support compact",
		}
	})
	if err := env.app.broker.Compact(context.Background(), agentID); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("Compact unsupported ack = %v, want ErrUnsupported", err)
	}
}

// A real compaction failure ack propagates its structured error code.
func TestNodeBrokerCompactPropagatesNodeError(t *testing.T) {
	env, _, agentID := newCompactNodeEnv(t, compactNodeCaps, func(frame nodewire.Frame) nodewire.Ack {
		return nodewire.Ack{
			CommandID: frame.ID,
			ErrorCode: runtime.CodeTurnFailed,
			Error:     "codex compact failed",
		}
	})
	err := env.app.broker.Compact(context.Background(), agentID)
	if err == nil {
		t.Fatalf("Compact = nil, want error")
	}
	if se, ok := shared.AsError(err); !ok || se.Code != runtime.CodeTurnFailed {
		t.Fatalf("Compact error = %v, want code %s", err, runtime.CodeTurnFailed)
	}
}

// Compaction is long-running: node mode must wait on the dedicated compact
// timeout, not the short stop/cancel control ack. The Hub budget must also
// cover the node-side bound (wake up to the manager's 90s ReadyTimeout + the
// manager's 4m CompactTimeout) so a node-side failure is acked with its real
// reason instead of timing out at the Hub (#149).
func TestNodeBrokerCompactTimeoutExceedsControlAck(t *testing.T) {
	b := &nodeBroker{}
	got := b.compactTimeout()
	if got < 6*time.Minute || got <= nodeControlAckTimeout {
		t.Fatalf("compactTimeout = %s, want >= 6m (node wake 90s + manager 4m) and > control ack %s", got, nodeControlAckTimeout)
	}
}

// A delayed node ack (e.g. compaction takes seconds) still completes Compact.
func TestNodeBrokerCompactWaitsForDelayedAck(t *testing.T) {
	env, conn, agentID := newCompactNodeEnv(t, compactNodeCaps, nil)
	nodeID := env.app.localNode()
	env.app.broker.compactAckTimeout = 2 * time.Second
	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {
		go func() {
			time.Sleep(60 * time.Millisecond)
			payload, _ := json.Marshal(nodewire.Ack{CommandID: frame.ID})
			env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}()
	}
	conn.mu.Unlock()

	if err := env.app.broker.Compact(context.Background(), agentID); err != nil {
		t.Fatalf("Compact with delayed ack = %v, want nil", err)
	}
}

// The compact timeout seam is the one used by Compact; an unanswered node
// returns NODE_ACK_TIMEOUT quickly instead of waiting on nodeControlAckTimeout.
func TestNodeBrokerCompactUsesCompactAckTimeout(t *testing.T) {
	env, conn, agentID := newCompactNodeEnv(t, compactNodeCaps, nil)
	env.app.broker.compactAckTimeout = 40 * time.Millisecond
	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {}
	conn.mu.Unlock()

	start := time.Now()
	err := env.app.broker.Compact(context.Background(), agentID)
	if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeAckTimeout {
		t.Fatalf("Compact unanswered = %v, want NODE_ACK_TIMEOUT", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Compact waited %s, want the short compact seam (not nodeControlAckTimeout)", elapsed)
	}
}
