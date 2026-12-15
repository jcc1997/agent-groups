// Package nodewire defines the Hub ↔ Node WebSocket envelope (D8 §8).
package nodewire

import "encoding/json"

// Frame is one JSON message over the node WebSocket.
type Frame struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Frame types (v1).
const (
	// Node → Hub.
	TypeNodeHello     = "node.hello"
	TypeNodeHeartbeat = "node.heartbeat"
	TypeNodeAck       = "node.ack"
	TypeNodeEvent     = "node.agent.event"

	// Hub → Node.
	TypeNodeWelcome  = "node.welcome"
	TypeAgentStart   = "hub.agent.start"
	TypeAgentDeliver = "hub.agent.deliver"
	TypeAgentStop    = "hub.agent.stop"
	TypeAgentCancel  = "hub.agent.cancel"
	TypeNodeRevoked  = "hub.node.revoked"
)

// AgentSnapshot is the node-local view of one agent process/session.
type AgentSnapshot struct {
	AgentID        string `json:"agentId"`
	Status         string `json:"status,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	LastAppliedSeq int64  `json:"lastAppliedSeq,omitempty"`
}

// Hello is sent by the node on every connection (including reconnect).
type Hello struct {
	Version      string          `json:"version,omitempty"`
	Platform     string          `json:"platform,omitempty"`
	Arch         string          `json:"arch,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
	Agents       []AgentSnapshot `json:"agents,omitempty"`
}

// Welcome acknowledges a node connection.
type Welcome struct {
	NodeID string `json:"nodeId"`
}

// Heartbeat keeps the node online over the WebSocket.
type Heartbeat struct {
	Seq int64 `json:"seq,omitempty"`
}

// Ack acknowledges a Hub command or delivery.
type Ack struct {
	CommandID  string `json:"commandId,omitempty"`
	DeliveryID string `json:"deliveryId,omitempty"`
	Seq        int64  `json:"seq,omitempty"`
	Error      string `json:"error,omitempty"`
}

// AgentStart is the Hub → Node command to start/resume an agent process.
type AgentStart struct {
	CommandID string          `json:"commandId"`
	AgentID   string          `json:"agentId"`
	Spec      json.RawMessage `json:"spec,omitempty"`
}

// AgentDeliver is the Hub → Node command to deliver one batch. The node starts
// or resumes the process first when needed.
type AgentDeliver struct {
	CommandID  string `json:"commandId"`
	DeliveryID string `json:"deliveryId"`
	AgentID    string `json:"agentId"`
	Seq        int64  `json:"seq"`
	Text       string `json:"text,omitempty"`
	Mode       string `json:"mode,omitempty"`
}

// AgentStop stops an agent process but keeps its runtime session.
type AgentStop struct {
	CommandID string `json:"commandId"`
	AgentID   string `json:"agentId"`
}
