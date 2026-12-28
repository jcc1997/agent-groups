// Package protocol holds the neutral, v1-compatible agent protocol DTOs
// shared by the runtime port (internal/runtime), the Hub↔Node wire contract
// (internal/nodewire) and the in-process driver config (internal/runtime/
// adapterproto).
//
// These types are the single definition of the fields that are identical
// across all three boundaries. Boundary-local concerns stay in their own
// packages and must never be added here:
//
//   - runtime-only: Cwd, Env, WorktreePath, InstructionDigest;
//   - wire-only (nodewire): Token and the per-agent git identity fields;
//   - adapter-config-only shape: nested MCP/Limits, RuntimeBin/RuntimeArgs.
//
// This package must not import any other internal package: it is a leaf
// shared by both the control plane and the execution plane.
package protocol

// EventType enumerates normalized runtime events. Assistant text is debugging
// only and never becomes a boss-visible message (D2 §8).
type EventType string

const (
	EventReady        EventType = "ready"
	EventTurnStarted  EventType = "turn.started"
	EventTurnText     EventType = "turn.text"
	EventTurnFinished EventType = "turn.finished"
	EventStatus       EventType = "status"
	EventFatal        EventType = "fatal"
)

// Event is one normalized runtime event on every boundary: runtime.Event,
// nodewire.AgentEvent and protocol.Event are the same type. The JSON tags are
// the v1 wire shape (additive fields are omitempty so old peers keep working).
type Event struct {
	AgentID string    `json:"agentId"`
	Type    EventType `json:"type"`
	TurnID  string    `json:"turnId,omitempty"`
	Text    string    `json:"text,omitempty"`
	Status  string    `json:"status,omitempty"`
	Error   string    `json:"error,omitempty"`
	// Traceparent/SessionID/RuntimeVersion are additive fields for D5 turn
	// records (obs-shape §3/§4): turn records can use the trace id and the
	// session/runtime version at turn end without extra Manager calls.
	Traceparent    string `json:"traceparent,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
	// Explicit error classification for status=error/stalled events (additive;
	// zero values mean "not recoverable"). ErrorCode is the adapter/supervisor
	// code (TURN_TIMEOUT, TURN_TIMEOUT_ESCALATED, ...), ErrorRetryable mirrors
	// the adapter retryable flag, and ErrorRecoverable is true only when the
	// supervisor explicitly classifies THIS error as eligible for the Hub's
	// narrow error->idle recovery (F2 I3). Consumers must never parse Error
	// text to infer recoverability.
	ErrorCode        string `json:"errorCode,omitempty"`
	ErrorRetryable   bool   `json:"errorRetryable,omitempty"`
	ErrorRecoverable bool   `json:"errorRecoverable,omitempty"`
	// EventSeq is the node-local monotonic event counter at observe time
	// (0 outside node mode). It lets the Hub order turnActive updates against
	// acks/snapshots.
	EventSeq int64 `json:"eventSeq,omitempty"`
	// TurnToken identifies the active turn observed at event time (additive,
	// node mode; empty outside node mode).
	TurnToken string `json:"turnToken,omitempty"`
	// BootID/TurnRev are additive node-mode ordering metadata.
	BootID  string `json:"bootId,omitempty"`
	TurnRev int64  `json:"turnRev,omitempty"`
	// Usage is the per-turn token usage carried by turn.finished (additive,
	// nil = runtime reported none). It counts tokens only; no cost/money.
	Usage map[string]any `json:"usage,omitempty"`
}

// Skill is one resolved skill entry (Stage1 17 §3: built-in skill list +
// optional custom skill name/description). Content is the resolved body text;
// when empty the runtime only renders the id/title (the body copy is a
// product-copy decision, see spec-clarify Q1).
type Skill struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content,omitempty"`
}

// AgentSpec is the neutral, Hub-composed agent specification shared by
// runtime.AgentSpec, nodewire.AgentSpec and adapterproto.Config. It carries
// only fields that may cross every boundary: it deliberately has no Cwd, Env,
// WorktreePath, InstructionDigest, Token or git identity fields.
//
// The JSON tags are the v1 wire shape (agentId/runtime/model/... with
// additive omitempty fields). Each boundary embeds this struct and adds only
// its local fields; adding a shared field here propagates to all three.
//
// Stage 4 remediation (B1/B2): the identity/workspace/prompt fields are
// additive and optional; a spec without them keeps the legacy behaviour. The
// application layer resolves the effective configuration (inheritance
// niuma > leader > role template > platform default, prompt layer composition,
// skills union) and passes the resolved result here; the runtime layer never
// resolves inheritance itself.
type AgentSpec struct {
	AgentID        string `json:"agentId"`
	Runtime        string `json:"runtime"` // dsh|codex|claude|pi|opencode|fake
	Model          string `json:"model,omitempty"`
	Provider       string `json:"provider,omitempty"`
	SessionID      string `json:"sessionId,omitempty"` // resume when non-empty
	PermissionMode string `json:"permissionMode,omitempty"`
	MCPURL         string `json:"mcpUrl,omitempty"`   // shared HTTP MCP endpoint
	TokenEnv       string `json:"tokenEnv,omitempty"` // env var name holding the agent token

	// ----- identity / team (B1) -----
	Role         string `json:"role,omitempty"`         // leader|niuma (empty = unspecified; prompt/env only)
	LeaderID     string `json:"leaderId,omitempty"`     // niuma's leader
	RoleTemplate string `json:"roleTemplate,omitempty"` // role template id (leader|dev-niuma|qa-niuma|...)
	ProjectID    string `json:"projectId,omitempty"`    // default project
	MaxNiuma     int    `json:"maxNiuma,omitempty"`     // leader's team limit: prompt text only, not enforced here

	// Branch is the current task branch (guidance/evidence only, never a
	// worktree path).
	Branch string `json:"branch,omitempty"`

	// ----- prompts / skills / guidance (B1; resolved by the app) -----
	SystemPrompt string  `json:"systemPrompt,omitempty"` // final composed system prompt (4 layers + hard rules)
	Skills       []Skill `json:"skills,omitempty"`       // resolved skills; Content may be empty (id/title only)
	SkillMode    string  `json:"skillMode,omitempty"`    // native: materialize for runtime discovery; prompt: folded by app
	Guidance     string  `json:"guidance,omitempty"`     // initial per-task/team guidance, injected as its own section

	// TurnTimeoutMs / FollowupQueueMax optionally override per-runtime defaults.
	TurnTimeoutMs    int `json:"turnTimeoutMs,omitempty"`
	FollowupQueueMax int `json:"followupQueueMax,omitempty"`
}
