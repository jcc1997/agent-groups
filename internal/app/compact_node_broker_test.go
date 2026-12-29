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
