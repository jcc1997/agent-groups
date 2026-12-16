// Package nodewire defines the Hub ↔ Node WebSocket envelope and wire-safe
// agent payloads (D8 §8, M6.3).
//
// Design rules:
//   - every frame is {id, type, payload}; payload types below are explicit
//     JSON-tagged DTOs and never carry Hub-local paths (Cwd/WorktreePath),
//     runtime Env maps or node/ boss tokens;
//   - AgentSpec.Token is the raw per-agent MCP token. It travels only over the
//     authenticated node WebSocket and must never be logged or persisted by a
//     frame logger;
//   - ProtocolVersion is negotiated in Hello/Welcome; MaxFrameBytes must be
//     applied with SetReadLimit on both ends (coder/websocket defaults to 32KB,
//     too small for a full SystemPrompt + Skills start payload).
package nodewire

import "encoding/json"

// ProtocolVersion is the Hub ↔ Node wire protocol version (M6.3).
const ProtocolVersion = 1

// MaxFrameBytes bounds one WebSocket frame in either direction. Both the hub
// node connection and the node client must call conn.SetReadLimit(MaxFrameBytes).
const MaxFrameBytes = 4 << 20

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

// AgentEvent type values mirror runtime.EventType strings. They are duplicated
// here as plain strings so nodewire does not depend on internal/runtime.
const (
	EventReady        = "ready"
	EventTurnStarted  = "turn.started"
	EventTurnText     = "turn.text"
	EventTurnFinished = "turn.finished"
	EventStatus       = "status"
	EventFatal        = "fatal"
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
	Protocol     int             `json:"protocol"`
	Version      string          `json:"version,omitempty"`
	Platform     string          `json:"platform,omitempty"`
	Arch         string          `json:"arch,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
	Agents       []AgentSnapshot `json:"agents,omitempty"`
}

// Welcome acknowledges a node connection. Error is set (e.g. PROTOCOL_MISMATCH)
// when the hub rejects the node after hello; the hub closes the socket after it.
type Welcome struct {
	NodeID   string `json:"nodeId"`
	Protocol int    `json:"protocol"`
	Error    string `json:"error,omitempty"`
}

// Heartbeat keeps the node online over the WebSocket.
type Heartbeat struct {
	Seq int64 `json:"seq,omitempty"`
}

// Ack acknowledges a Hub command or delivery. CommandID is always the frame ID
// the hub sent (for deliveries the hub uses the delivery id as command id so
// retries stay idempotent at the node).
type Ack struct {
	CommandID      string `json:"commandId,omitempty"`
	DeliveryID     string `json:"deliveryId,omitempty"`
	Seq            int64  `json:"seq,omitempty"`
	AppliedMode    string `json:"appliedMode,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
	ErrorCode      string `json:"errorCode,omitempty"`
	Error          string `json:"error,omitempty"`
}

// Skill is one resolved skill entry carried in the wire AgentSpec.
type Skill struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content,omitempty"`
}

// AgentSpec is the complete, Hub-composed input a Node needs to materialize and
// start one agent. It deliberately has no Cwd, WorktreePath or Env map:
//   - the Node chooses its local workspace directory (<workspaceRoot>/<agentId>)
//     and its node-local DSH_HOME/prompt/skills/log directories;
//   - only the agent's own MCP token (Token/TokenEnv) crosses the wire;
//   - Hub worktree paths and Hub DSH config never reach the Node.
type AgentSpec struct {
	AgentID          string  `json:"agentId"`
	Runtime          string  `json:"runtime"`
	Model            string  `json:"model,omitempty"`
	Provider         string  `json:"provider,omitempty"`
	SessionID        string  `json:"sessionId,omitempty"`
	PermissionMode   string  `json:"permissionMode,omitempty"`
	MCPURL           string  `json:"mcpUrl,omitempty"`
	TokenEnv         string  `json:"tokenEnv,omitempty"`
	Token            string  `json:"token"`
	Role             string  `json:"role,omitempty"`
	LeaderID         string  `json:"leaderId,omitempty"`
	RoleTemplate     string  `json:"roleTemplate,omitempty"`
	ProjectID        string  `json:"projectId,omitempty"`
	MaxNiuma         int     `json:"maxNiuma,omitempty"`
	Branch           string  `json:"branch,omitempty"`
	SystemPrompt     string  `json:"systemPrompt,omitempty"`
	Skills           []Skill `json:"skills,omitempty"`
	SkillMode        string  `json:"skillMode,omitempty"`
	Guidance         string  `json:"guidance,omitempty"`
	TurnTimeoutMs    int     `json:"turnTimeoutMs,omitempty"`
	FollowupQueueMax int     `json:"followupQueueMax,omitempty"`
}

// AgentStart is the Hub → Node command to start/resume an agent process.
type AgentStart struct {
	CommandID string    `json:"commandId"`
	AgentID   string    `json:"agentId"`
	Spec      AgentSpec `json:"spec"`
}

// AgentDeliver is the Hub → Node command to deliver one batch. In M6.3 Seq is
// always 0 (persistent per-agent seq/replay lands in M6.5).
type AgentDeliver struct {
	CommandID   string `json:"commandId"`
	DeliveryID  string `json:"deliveryId"`
	AgentID     string `json:"agentId"`
	Seq         int64  `json:"seq,omitempty"`
	Text        string `json:"text"`
	Mode        string `json:"mode"`
	Traceparent string `json:"traceparent,omitempty"`
}

// AgentStop stops an agent process but keeps its runtime session.
type AgentStop struct {
	CommandID string `json:"commandId"`
	AgentID   string `json:"agentId"`
}

// AgentCancel cancels the agent's active turn without stopping its runtime.
type AgentCancel struct {
	CommandID string `json:"commandId"`
	AgentID   string `json:"agentId"`
}

// NodeRevoked tells a connected node that the Hub revoked it; the node stops
// its agents and must not reconnect.
type NodeRevoked struct {
	Reason string `json:"reason,omitempty"`
}

// AgentEvent is the node.agent.event payload (normalized runtime event).
type AgentEvent struct {
	AgentID        string `json:"agentId"`
	Type           string `json:"type"`
	TurnID         string `json:"turnId,omitempty"`
	Text           string `json:"text,omitempty"`
	Status         string `json:"status,omitempty"`
	Error          string `json:"error,omitempty"`
	Traceparent    string `json:"traceparent,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
}
