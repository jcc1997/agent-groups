package app

import (
	"context"
	"encoding/json"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// NodeConnection is one live WebSocket connection to an ag-node.
type NodeConnection interface {
	Send(ctx context.Context, frame nodewire.Frame) error
	Close()
}

// RegisterNodeConnection makes a node addressable by the Broker. A reconnect
// replaces the previous connection.
func (a *App) RegisterNodeConnection(nodeID string, conn NodeConnection) {
	a.nodeConnsMu.Lock()
	if old := a.nodeConns[nodeID]; old != nil && old != conn {
		old.Close()
	}
	a.nodeConns[nodeID] = conn
	a.nodeConnsMu.Unlock()
}

// UnregisterNodeConnection removes conn only if it is still the active one.
func (a *App) UnregisterNodeConnection(nodeID string, conn NodeConnection) {
	a.nodeConnsMu.Lock()
	defer a.nodeConnsMu.Unlock()
	if a.nodeConns[nodeID] == conn {
		delete(a.nodeConns, nodeID)
	}
}

// SendNodeFrame routes one command/event frame to a connected node.
func (a *App) SendNodeFrame(ctx context.Context, nodeID string, frame nodewire.Frame) error {
	a.nodeConnsMu.RLock()
	conn := a.nodeConns[nodeID]
	a.nodeConnsMu.RUnlock()
	if conn == nil {
		return shared.NewError("NODE_OFFLINE", "node is not connected").WithHint("wait for the node to reconnect")
	}
	return conn.Send(ctx, frame)
}

// NodeConnected refreshes node liveness/capabilities from node.hello.
func (a *App) NodeConnected(ctx context.Context, nodeID string, hello nodewire.Hello) (shared.Node, error) {
	caps := hello.Capabilities
	if len(caps) == 0 {
		caps = json.RawMessage("{}")
	} else if !json.Valid(caps) {
		return shared.Node{}, shared.BadArg("invalid node capabilities")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := a.store.UpdateNodeHeartbeat(ctx, nodeID, hello.Version, hello.Platform, hello.Arch, string(caps), now); err != nil {
		return shared.Node{}, internal(err)
	}
	return a.GetNode(ctx, nodeID)
}

// NodeConnectionCount is used by tests/diagnostics.
func (a *App) NodeConnectionCount() int {
	a.nodeConnsMu.RLock()
	defer a.nodeConnsMu.RUnlock()
	return len(a.nodeConns)
}

// CloseNodeConnection drops any active WebSocket for a revoked node.
func (a *App) CloseNodeConnection(nodeID string) {
	a.nodeConnsMu.Lock()
	conn := a.nodeConns[nodeID]
	delete(a.nodeConns, nodeID)
	a.nodeConnsMu.Unlock()
	if conn != nil {
		conn.Close()
	}
}
