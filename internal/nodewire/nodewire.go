// Package nodewire defines the Hub ↔ Node WebSocket envelope and wire-safe
// agent payloads (D8 §8, M6.3–M6.4).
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

// ProtocolVersion is the Hub ↔ Node wire protocol version. M6.4 (idle sleep /
// wake / snapshots) is additive: every extension is an omitempty field or a new
// Node→Hub frame type, so the version stays 1 and both old peers keep working
// (an old Hub ignores node.agent.snapshot; an old Node omits processState).
const ProtocolVersion = 1

// MaxFrameBytes bounds one WebSocket frame in either direction. Both the hub
// node connection and the node client must call conn.SetReadLimit(MaxFrameBytes).
const MaxFrameBytes = 4 << 20

// Frame is one JSON message over the node WebSocket.
type Frame struct {
	ID   string `json:"id,omitempty"`
	Type string `json:"type"`
	// Epoch is the Node connection epoch stamped on every Node → Hub frame
	// (additive/omitempty): the node writer fills it and the Hub drops frames
	// whose non-empty Epoch differs from the connection's hello epoch. Old
	// nodes omit it (Hub falls back to the pre-P1 behavior).
	Epoch   string          `json:"epoch,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Frame types (v1).
const (
	// Node → Hub.
	TypeNodeHello     = "node.hello"
	TypeNodeHeartbeat = "node.heartbeat"
	TypeNodeAck       = "node.ack"
	TypeNodeEvent     = "node.agent.event"
	// TypeNodeSnapshot is the full, replace-all agent view (M6.4). It is sent
	// after start/ready, idle sleep, wake, stop and revoke.
	TypeNodeSnapshot = "node.agent.snapshot"
	// TypeNodePong is the Node → Hub reply to node.ping (additive/omitempty
	// protocol extension; same frame ID as the ping, EchoSeq echoes ping.Seq).
	TypeNodePong = "node.pong"

	// Hub → Node.
	TypeNodeWelcome  = "node.welcome"
	TypeAgentStart   = "hub.agent.start"
	TypeAgentDeliver = "hub.agent.deliver"
	TypeAgentStop    = "hub.agent.stop"
	TypeAgentCancel  = "hub.agent.cancel"
	TypeNodeRevoked  = "hub.node.revoked"
	// TypeNodePing is the Hub → Node active probe (additive; Node replies
	// node.pong immediately without touching any agent). Old nodes ignore the
	// unknown frame type, so the Hub must treat a missing pong as a timeout.
	TypeNodePing = "node.ping"
	// TypeNodeUpdate tells the node to download/install a hub-hosted build and
	// re-exec itself (M14), or to roll back to its retained .prev build when
	// Action is NodeUpdateActionRollback (REL-4). Additive: old nodes ignore
	// the unknown frame type (they must be upgraded manually once before
	// hub-driven updates work); an old node receiving a rollback action fails
	// target validation and acks UPDATE_FAILED without changing its binary.
	TypeNodeUpdate = "node.update"
	// TypeToolOutputWrite asks the node to persist one oversized MCP tool
	// result JSON under the owning agent's node-local tmp directory. Additive:
	// protocol version stays 1; old nodes ignore the unknown frame type and
	// never ack it, so the Hub first checks the node's advertised toolOutput
	// capability and always bounds the ack wait.
	TypeToolOutputWrite = "hub.tool.output.write"
	// TypeNodeModelsRefresh asks the node to re-run runtime model discovery
	// (optionally just one runtime) and ack with its refreshed capabilities.
	// Additive: protocol version stays 1; old nodes ignore the unknown frame
	// type and never ack it, so the Hub first checks the node's advertised
	// modelsRefresh capability and always bounds the ack wait.
	TypeNodeModelsRefresh = "hub.node.models.refresh"
)

// Tool-output wire error codes (additive; returned in Ack.ErrorCode and
// surfaced in the failure envelope when the result could not be persisted).
const (
	// CodeToolOutputUnsupported means the target node is an old build that does
	// not advertise node-local tool-output support.
	CodeToolOutputUnsupported = "TOOL_OUTPUT_UNSUPPORTED"
	// CodeToolOutputTooLarge means the serialized result cannot fit one
	// MaxFrameBytes WebSocket frame.
	CodeToolOutputTooLarge = "TOOL_OUTPUT_TOO_LARGE"
	// CodeToolOutputFailed means the node did not confirm a node-local tmp
	// file (write error, invalid ack, or interrupted relay).
	CodeToolOutputFailed = "TOOL_OUTPUT_FAILED"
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

// ProcessState values for AgentSnapshot.ProcessState (M6.4).
//
//   - active:   the Node has (or is spawning/waking) the agent's runtime
//     process; its spec is cached in memory.
//   - sleeping: the idle TTL expired and the Node stopped the process but kept
//     the runtime session and in-memory spec; a hub.agent.deliver auto-wakes
//     the agent (same session) before delivering.
//   - stopped:  explicit hub.agent.stop (or hub.node.revoked StopAll); the
//     session is kept, a deliver does NOT auto-wake (AGENT_NOT_RUNNING), and
//     only hub.agent.start reactivates the agent. After a Node restart the
//     state.json entries have no in-memory spec and are reported as stopped.
const (
	ProcessStateActive   = "active"
	ProcessStateSleeping = "sleeping"
	ProcessStateStopped  = "stopped"
)

// AgentSnapshot is the node-local view of one agent process/session.
type AgentSnapshot struct {
	AgentID        string `json:"agentId"`
	Status         string `json:"status,omitempty"`
	ProcessState   string `json:"processState,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	LastAppliedSeq int64  `json:"lastAppliedSeq,omitempty"`
	// LastAppliedMode/Degraded expose the checkpoint's real applied mode so
	// replay settlement never records an accepted followup as requested steer.
	LastAppliedMode          string `json:"lastAppliedMode,omitempty"`
	LastAppliedDegraded      bool   `json:"lastAppliedDegraded,omitempty"`
	LastAppliedDegradeReason string `json:"lastAppliedDegradeReason,omitempty"`
	// TurnActive is additive: true while the node observes an active turn for
	// this agent. Nil (old nodes / unknown) means "unknown / not busy".
	TurnActive *bool `json:"turnActive,omitempty"`
	// EventSeq is the node-local monotonic event counter at snapshot time
	// (additive; zero on old nodes). Hub uses it to reject stale turnActive
	// updates from older frames after reconnect.
	EventSeq int64 `json:"eventSeq,omitempty"`
	// TurnToken identifies the active turn when TurnActive is true (additive;
	// empty on old nodes / inactive agents). Cancel can bind to it so retries
	// never cancel a newer turn.
	TurnToken string `json:"turnToken,omitempty"`
	// BootID/TurnRev (additive) order snapshot turn/process state within one
	// node process boot. TurnRev increments on every turnActive/TurnToken/
	// processState change; EventSeq is only meaningful within the same BootID.
	BootID  string `json:"bootId,omitempty"`
	TurnRev int64  `json:"turnRev,omitempty"`
}

// Snapshot is the node.agent.snapshot payload: a full, replace-all view of the
// agents known to one Node (not a delta). Agents is always present (empty array
// when the Node knows no agents) and sorted by agentId.
type Snapshot struct {
	Agents []AgentSnapshot `json:"agents"`
}

// Hello is sent by the node on every connection (including reconnect).
type Hello struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version,omitempty"`
	Platform string `json:"platform,omitempty"`
	Arch     string `json:"arch,omitempty"`
	// Epoch identifies this WebSocket connection (additive/omitempty):
	// regenerated by the node on every connect/reconnect; the Hub bounds
	// heartbeat/event/ack/snapshot frames to the connection's hello epoch.
	Epoch string `json:"epoch,omitempty"`
	// BootID identifies one node process run (additive): a changed BootID
	// resets Hub projections and EventSeq ordering.
	BootID       string          `json:"bootId,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
	Agents       []AgentSnapshot `json:"agents,omitempty"`
}

// Welcome acknowledges a node connection. Error is set (e.g. PROTOCOL_MISMATCH)
// when the hub rejects the node after hello; the hub closes the socket after it.
type Welcome struct {
	NodeID   string `json:"nodeId"`
	Protocol int    `json:"protocol"`
	Error    string `json:"error,omitempty"`
	// Build compatibility (additive/omitempty, M14): the hub's own build label
	// and the node build range it accepts. A node outside the range still
	// connects (so it can be updated) and only logs a warning; ProtocolVersion
	// remains the sole hard handshake gate. Older hubs omit these fields.
	HubVersion    string `json:"hubVersion,omitempty"`
	NodeCompatMin string `json:"nodeCompatMin,omitempty"`
	NodeCompatMax string `json:"nodeCompatMax,omitempty"`
}

// Heartbeat keeps the node online over the WebSocket.
//
// P1 additive fields (all omitempty, so old nodes sending {seq} and old hubs
// reading the new payload both keep working): Epoch ties the heartbeat to the
// connection hello epoch, SentAt is the node send time (RFC3339), and Agents
// is the node-local running digest (process/queue/checkpoint/event facts).
type Heartbeat struct {
	Seq    int64         `json:"seq,omitempty"`
	Epoch  string        `json:"epoch,omitempty"`
	SentAt string        `json:"sentAt,omitempty"`
	Agents []AgentDigest `json:"agents,omitempty"`
	// Capabilities carries the node's latest capabilities snapshot (additive,
	// omitempty). New nodes refresh model discovery in the background and
	// publish the result on the next heartbeat; old nodes omit it and the Hub
	// keeps using the handshake hello capabilities.
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
}

// AgentDigest is one agent's node-reported runtime summary carried in
// node.heartbeat (P1). The Node is the sole owner of these facts; the Hub
// keeps them only as in-memory evidence (never persisted).
type AgentDigest struct {
	AgentID        string `json:"agentId"`
	ProcessState   string `json:"processState,omitempty"`
	QueueDepth     int    `json:"queueDepth,omitempty"`
	QueueFull      bool   `json:"queueFull,omitempty"`
	LastAppliedSeq int64  `json:"lastAppliedSeq,omitempty"`
	EventSeq       int64  `json:"eventSeq,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	TurnActive     bool   `json:"turnActive,omitempty"`
	LastEventAt    string `json:"lastEventAt,omitempty"`
	// TurnToken identifies the active turn when TurnActive is true (additive,
	// omitempty; empty on old nodes / inactive agents). The Hub reconciler
	// binds auto-cancel to it (Cancel ExpectedTurnToken) so a stale cancel can
	// never kill a newer turn.
	TurnToken string `json:"turnToken,omitempty"`
	// TurnRev mirrors AgentSnapshot.TurnRev (additive, omitempty): increments
	// on every active-turn/token/process-state change within one node boot.
	TurnRev int64 `json:"turnRev,omitempty"`
}

// NodePing is the Hub → Node active probe payload (node.ping). The node replies
// node.pong immediately with the same frame ID and EchoSeq=Seq; it never
// touches an agent.
type NodePing struct {
	Seq    int64  `json:"seq,omitempty"`
	SentAt string `json:"sentAt,omitempty"`
}

// NodePong is the Node → Hub reply to node.ping (node.pong): Seq/EchoSeq echo
// the ping's Seq and SentAt is the node reply time (RFC3339).
type NodePong struct {
	Seq     int64  `json:"seq,omitempty"`
	EchoSeq int64  `json:"echoSeq,omitempty"`
	SentAt  string `json:"sentAt,omitempty"`
}

// Pong is an alias for NodePong (shorthand used by the Hub evidence API).
type Pong = NodePong

// Ack acknowledges a Hub command or delivery. CommandID is always the frame ID
// the hub sent (for deliveries the hub uses the delivery id as command id so
// retries stay idempotent at the node).
type Ack struct {
	CommandID   string `json:"commandId,omitempty"`
	DeliveryID  string `json:"deliveryId,omitempty"`
	Seq         int64  `json:"seq,omitempty"`
	AppliedMode string `json:"appliedMode,omitempty"`
	// Degraded is a pointer so an explicit false from a new node is
	// distinguishable from an old node that omitted the field (nil).
	Degraded      *bool  `json:"degraded,omitempty"`
	DegradeReason string `json:"degradeReason,omitempty"`
	// TurnActive reports whether the node observed an active turn after the
	// command. Nil (old nodes) means unknown. EventSeq is the node-local event
	// counter when the ack was produced (additive; zero on old nodes).
	TurnActive     *bool  `json:"turnActive,omitempty"`
	EventSeq       int64  `json:"eventSeq,omitempty"`
	TurnToken      string `json:"turnToken,omitempty"`
	BootID         string `json:"bootId,omitempty"`
	TurnRev        int64  `json:"turnRev,omitempty"`
	Cancelled      *bool  `json:"cancelled,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
	// ProcessState is the agent's resulting state after a successful command
	// (M6.4): start/deliver → active, stop → stopped, cancel → unchanged.
	ProcessState string `json:"processState,omitempty"`
	// TmpDir/File/Bytes are set on a successful hub.tool.output.write ack
	// (additive): the node-local directory, basename and byte count of the
	// persisted full result JSON (TmpDir/output.txt). Never a Hub-local path.
	TmpDir string `json:"tmpDir,omitempty"`
	File   string `json:"file,omitempty"`
	Bytes  int    `json:"bytes,omitempty"`
	// Capabilities is returned on a successful hub.node.models.refresh ack
	// (additive): the node's refreshed capabilities snapshot, persisted by the
	// Hub before it answers the refresh HTTP request.
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
	ErrorCode    string          `json:"errorCode,omitempty"`
	Error        string          `json:"error,omitempty"`
}

// Skill is one resolved skill entry carried in the wire AgentSpec.
type Skill struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content,omitempty"`
}

// AgentSpec is the complete, Hub-composed input a Node needs to materialize and
// start one agent. It deliberately has no Cwd, WorktreePath or generic Env map:
//   - the Node chooses its local workspace directory (<workspaceRoot>/<agentId>)
//     and its node-local DSH_HOME/prompt/skills/log directories;
//   - only the agent's own MCP token (Token/TokenEnv) and its git identity
//     (gitAuthor*/gitCommitter*, additive fields) cross the wire;
//   - Hub worktree paths and Hub DSH config never reach the Node.
type AgentSpec struct {
	AgentID           string  `json:"agentId"`
	Runtime           string  `json:"runtime"`
	Model             string  `json:"model,omitempty"`
	Provider          string  `json:"provider,omitempty"`
	SessionID         string  `json:"sessionId,omitempty"`
	PermissionMode    string  `json:"permissionMode,omitempty"`
	MCPURL            string  `json:"mcpUrl,omitempty"`
	TokenEnv          string  `json:"tokenEnv,omitempty"`
	Token             string  `json:"token"`
	GitAuthorName     string  `json:"gitAuthorName,omitempty"`
	GitAuthorEmail    string  `json:"gitAuthorEmail,omitempty"`
	GitCommitterName  string  `json:"gitCommitterName,omitempty"`
	GitCommitterEmail string  `json:"gitCommitterEmail,omitempty"`
	Role              string  `json:"role,omitempty"`
	LeaderID          string  `json:"leaderId,omitempty"`
	RoleTemplate      string  `json:"roleTemplate,omitempty"`
	ProjectID         string  `json:"projectId,omitempty"`
	MaxNiuma          int     `json:"maxNiuma,omitempty"`
	Branch            string  `json:"branch,omitempty"`
	SystemPrompt      string  `json:"systemPrompt,omitempty"`
	Skills            []Skill `json:"skills,omitempty"`
	SkillMode         string  `json:"skillMode,omitempty"`
	Guidance          string  `json:"guidance,omitempty"`
	TurnTimeoutMs     int     `json:"turnTimeoutMs,omitempty"`
	FollowupQueueMax  int     `json:"followupQueueMax,omitempty"`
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

// ToolOutputWrite is the Hub → Node payload for TypeToolOutputWrite: the
// complete serialized JSON result of one tool call, to be persisted at
// <workspaceRoot>/<agentId>/.agent-groups/tmp/<sanitizedTool>-<UTCstamp>-<rand>/output.txt.
// Data is the raw JSON bytes (old D3 semantics); Bytes is the declared length
// so the node can reject a corrupted/torn payload. No Hub-local path, token or
// content excerpt other than the result itself crosses the wire.
type ToolOutputWrite struct {
	CommandID string `json:"commandId"`
	AgentID   string `json:"agentId"`
	Tool      string `json:"tool"`
	Data      string `json:"data"`
	Bytes     int    `json:"bytes,omitempty"`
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
	// ExpectedTurnToken optionally binds the cancel to the turn the Hub
	// observed. The node ignores the cancel (success, no backend.Cancel) when
	// its current active turn token differs, so a retry cannot cancel a newer
	// turn started by a queued followup.
	ExpectedTurnToken string `json:"expectedTurnToken,omitempty"`
}

// ModelsRefresh is the Hub → Node payload for TypeNodeModelsRefresh
// (hub.node.models.refresh). Runtime is optional: empty refreshes every runtime
// that supports model discovery; a non-empty value must be a known runtime id.
type ModelsRefresh struct {
	CommandID string `json:"commandId"`
	Runtime   string `json:"runtime,omitempty"`
}

// NodeRevoked tells a connected node that the Hub revoked it; the node stops
// its agents and must not reconnect.
type NodeRevoked struct {
	Reason string `json:"reason,omitempty"`
}

// Node update actions carried in NodeUpdate.Action (empty means update for
// backward compatibility with existing hub builds).
const (
	NodeUpdateActionUpdate   = "update"
	NodeUpdateActionRollback = "rollback"
)

// NodeUpdate is the Hub → Node payload instructing the node to install a
// hub-hosted build, or to roll back to its local .prev build when Action is
// NodeUpdateActionRollback (REL-4; only CommandID/Action are required then).
// For updates Path is hub-relative (e.g. /api/v1/node-dist/<version>/<platform>)
// and is fetched with the node's own bearer token; SHA256 (lowercase hex) and
// Size bind the download to the manifest entry. CommandID always equals the
// frame ID.
type NodeUpdate struct {
	CommandID string `json:"commandId"`
	Action    string `json:"action,omitempty"`
	Version   string `json:"version,omitempty"`
	Platform  string `json:"platform,omitempty"`
	Path      string `json:"path,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Size      int64  `json:"size,omitempty"`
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
	// Explicit error classification (additive/omitempty; P1 review fix): old
	// nodes omit these and the Hub treats the error as non-recoverable. Never
	// infer recoverability from the human-readable Error text.
	ErrorCode        string `json:"errorCode,omitempty"`
	ErrorRetryable   bool   `json:"errorRetryable,omitempty"`
	ErrorRecoverable bool   `json:"errorRecoverable,omitempty"`
	// EventSeq is the node-local monotonic event counter at observe time
	// (additive/omitempty; old nodes omit it). Used to order turnActive
	// updates against acks/snapshots.
	EventSeq int64 `json:"eventSeq,omitempty"`
	// TurnToken identifies the active turn (additive/omitempty).
	TurnToken string `json:"turnToken,omitempty"`
	BootID    string `json:"bootId,omitempty"`
	TurnRev   int64  `json:"turnRev,omitempty"`
	// Usage is the per-turn token usage on turn.finished (additive/omitempty;
	// old nodes omit it and the Hub treats it as no usage). Tokens only, no cost.
	Usage map[string]any `json:"usage,omitempty"`
}
