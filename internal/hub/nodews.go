package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

// nodeWSConn is the hub-side app.NodeConnection for one WebSocket.
type nodeWSConn struct {
	c  *websocket.Conn
	mu sync.Mutex
}

func (n *nodeWSConn) Send(ctx context.Context, frame nodewire.Frame) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.c.Write(ctx, websocket.MessageText, raw)
}

func (n *nodeWSConn) Close() { _ = n.c.Close(websocket.StatusNormalClosure, "closed") }

func (n *nodeWSConn) closeNow() { _ = n.c.CloseNow() }

func (s *Server) handleNodeWS(w http.ResponseWriter, r *http.Request) {
	raw := bearerToken(r)
	if raw == "" {
		writeError(w, shared.NewError(shared.CodeUnauthorized, "missing node token"))
		return
	}
	node, err := s.app.NodeFromToken(r.Context(), raw)
	if err != nil {
		writeError(w, err)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // origin is irrelevant for daemon clients; token is the auth boundary
	})
	if err != nil {
		s.log.Warn("node websocket accept failed", "nodeId", node.ID, "error", err)
		return
	}
	conn := &nodeWSConn{c: c}
	c.SetReadLimit(nodewire.MaxFrameBytes)
	defer conn.closeNow()

	readCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	hello, helloFrame, err := readNodeFrame[nodewire.Hello](readCtx, c, nodewire.TypeNodeHello)
	cancel()
	if err != nil {
		_ = c.Close(websocket.StatusPolicyViolation, "node.hello required")
		return
	}
	// P1 connection epoch: prefer the hello frame's epoch stamped by the node
	// writer, falling back to the hello payload (old nodes: both empty).
	connEpoch := strings.TrimSpace(helloFrame.Epoch)
	if connEpoch == "" {
		connEpoch = strings.TrimSpace(hello.Epoch)
	}
	if hello.Protocol != nodewire.ProtocolVersion {
		s.log.Warn("node protocol mismatch", "nodeId", node.ID, "got", hello.Protocol, "want", nodewire.ProtocolVersion)
		payload := s.nodeWelcomePayload(node.ID, nodewire.ProtocolVersion, shared.CodeProtocolMismatch)
		writeCtx, wcancel := context.WithTimeout(r.Context(), 5*time.Second)
		_ = conn.Send(writeCtx, nodewire.Frame{Type: nodewire.TypeNodeWelcome, Payload: payload})
		wcancel()
		_ = c.Close(websocket.StatusPolicyViolation, "protocol mismatch")
		return
	}
	node, err = s.app.NodeConnected(r.Context(), node.ID, hello)
	if err != nil {
		s.log.Warn("node hello failed", "nodeId", node.ID, "error", err)
		_ = c.Close(websocket.StatusPolicyViolation, "hello rejected")
		return
	}
	s.app.RegisterNodeConnection(node.ID, conn)
	defer s.app.UnregisterNodeConnection(node.ID, conn)
	// Bind the in-memory connection evidence to this hello's epoch (resets
	// any previous connection's digest/pong timestamps).
	s.app.RecordNodeConnected(node.ID, connEpoch)
	// Additive lifecycle (old nodes omit it → "" and keep existing behavior).
	s.app.RecordNodeLifecycle(node.ID, hello.Lifecycle)
	s.log.Info("node websocket connected", "nodeId", node.ID, "name", node.Name, "agents", len(hello.Agents), "epoch", connEpoch)
	// Build compatibility is advisory at handshake time: incompatible nodes
	// still connect (so they can be updated), but the hub logs and surfaces it
	// and blocks placing/starting new agents on them.
	if !node.Compatible {
		s.log.Warn("node build outside hub compatibility range; update required",
			"nodeId", node.ID, "nodeVersion", node.Version, "hubVersion", s.version,
			"compatRange", node.CompatRange)
	}

	welcome := s.nodeWelcomePayload(node.ID, nodewire.ProtocolVersion, "")
	writeCtx, wcancel := context.WithTimeout(r.Context(), 5*time.Second)
	_ = conn.Send(writeCtx, nodewire.Frame{Type: nodewire.TypeNodeWelcome, Payload: welcome})
	wcancel()

	// M6.4 + M6.5: the handshake hello carries the node's full replace-all agent
	// snapshot (processState/sessionId/lastAppliedSeq). Apply it + schedule the
	// asynchronous replay only AFTER the welcome frame was written (the node
	// reads welcome before its command read loop); heartbeat frames below only
	// refresh liveness/capabilities and never replay the stale handshake hello.
	s.app.HandleNodeHello(node.ID, hello)

	for {
		typ, data, err := c.Read(r.Context())
		if err != nil {
			if !errors.Is(err, context.Canceled) && websocket.CloseStatus(err) == -1 {
				s.log.Debug("node websocket closed", "nodeId", node.ID, "error", err)
			}
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var frame nodewire.Frame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		// P1 epoch fence: a frame carrying a non-empty epoch that differs from
		// this connection's hello epoch is dropped. Old nodes omit the epoch
		// (frame.Epoch == ""), so they pass and keep the legacy behavior.
		if frame.Epoch != "" && frame.Epoch != connEpoch {
			s.log.Debug("node frame dropped: epoch mismatch",
				"nodeId", node.ID, "type", frame.Type,
				"frameEpoch", frame.Epoch, "connEpoch", connEpoch)
			continue
		}
		switch frame.Type {
		case nodewire.TypeNodeHeartbeat:
			var hb nodewire.Heartbeat
			_ = json.Unmarshal(frame.Payload, &hb)
			if hb.Epoch != "" && hb.Epoch != connEpoch {
				s.log.Debug("node heartbeat dropped: epoch mismatch",
					"nodeId", node.ID, "heartbeatEpoch", hb.Epoch, "connEpoch", connEpoch)
				continue
			}
			// P1: record the full heartbeat (epoch timestamp + optional agent
			// digest) as in-memory connection evidence.
			s.app.RecordNodeHeartbeat(node.ID, hb)
			// Liveness/capability refresh only — NodeConnected does not touch the
			// M6.4 snapshot projection (the handshake hello is stale by now).
			// New nodes publish their latest capabilities (e.g. background model
			// discovery results) on the heartbeat; old nodes omit them, so fall
			// back to the handshake hello capabilities.
			beatHello := hello
			if len(hb.Capabilities) > 0 {
				beatHello.Capabilities = hb.Capabilities
			}
			if _, err := s.app.NodeConnected(r.Context(), node.ID, beatHello); err != nil {
				s.log.Warn("node heartbeat over ws failed", "nodeId", node.ID, "error", err)
			}
		case nodewire.TypeNodeAck, nodewire.TypeNodeEvent, nodewire.TypeNodeSnapshot, nodewire.TypeNodePong:
			// Acks wake the broker's pending command, agent events feed the
			// existing runtime-event consumer, node.agent.snapshot replaces
			// the node's full agent projection (M6.4), and node.pong records
			// the active-probe reply. Routing is non-blocking.
			s.app.HandleNodeFrame(node.ID, frame)
		}
	}
}

// nodeWelcomePayload builds node.welcome with this hub's build label and
// declared node compatibility range so the node can warn on an out-of-range
// build. ProtocolVersion alone remains the hard handshake gate.
func (s *Server) nodeWelcomePayload(nodeID string, protocol int, errCode string) []byte {
	payload, _ := json.Marshal(nodewire.Welcome{
		NodeID:        nodeID,
		Protocol:      protocol,
		Error:         errCode,
		HubVersion:    s.version,
		NodeCompatMin: version.NodeCompatMin,
		NodeCompatMax: version.NodeCompatMax,
	})
	return payload
}

func readNodeFrame[T any](ctx context.Context, c *websocket.Conn, want string) (T, nodewire.Frame, error) {
	var zero T
	typ, data, err := c.Read(ctx)
	if err != nil {
		return zero, nodewire.Frame{}, err
	}
	if typ != websocket.MessageText {
		return zero, nodewire.Frame{}, errors.New("node frame must be text")
	}
	var frame nodewire.Frame
	if err := json.Unmarshal(data, &frame); err != nil {
		return zero, nodewire.Frame{}, err
	}
	if frame.Type != want {
		return zero, nodewire.Frame{}, errors.New("unexpected node frame: " + frame.Type)
	}
	var out T
	if err := json.Unmarshal(frame.Payload, &out); err != nil {
		return zero, nodewire.Frame{}, err
	}
	return out, frame, nil
}
