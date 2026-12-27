// Package runtime defines the hub ↔ agent-process boundary (D2 v0.3).
//
// There are only two process types: the hub process and agent processes (dsh
// Host + plugin, or the codex/claude/pi CLIs). Protocol drivers for codex,
// claude and pi run in the hub process (per-agent goroutine, see manager.go);
// the hub only sees this Port and the driver translates the native protocol.
package runtime

import (
	"context"
	"errors"
)

// State is the lifecycle state of one supervised runtime agent (D2 §2).
// Part of the runtime.Port contract consumed by the control plane.
type State string

const (
	StateSpawning State = "spawning"
	StateReady    State = "ready"
	StateRunning  State = "running"
	StateIdle     State = "idle"
	StateStopping State = "stopping"
	StateStopped  State = "stopped"
	StateCrashed  State = "crashed"
)

// Runtime contract error codes consumed by the control plane (D2 §1.4).
const (
	CodeRuntimeNotFound           = "RUNTIME_NOT_FOUND"
	CodeRuntimeVersionUnsupported = "RUNTIME_VERSION_UNSUPPORTED"
	CodeAuthRequired              = "AUTH_REQUIRED"
	CodeSpawnFailed               = "SPAWN_FAILED"
	CodeReadyTimeout              = "READY_TIMEOUT"
	// CodeModelUnavailable is the unified non-retryable error for an explicit
	// model unavailable failure (unknown model, model not accessible/disabled).
	CodeModelUnavailable = "MODEL_UNAVAILABLE"
)

// CodeOf returns the structured error code of err, or "" when it is not a
// runtime error. Part of the runtime.Port contract consumed by the control plane.
func CodeOf(err error) string {
	var re *Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

// Mode is the delivery mode requested by the delivery domain (D1/D2).
type Mode string

const (
	ModeSteer    Mode = "steer"
	ModeFollowup Mode = "followup"
)

// DeliveryResult is the detailed outcome of one send. Applied is the mode the
// runtime actually applied. Degraded/DegradeReason are additive diagnostics
// reported by adapters (for example an idle steer accepted as followup with
// DegradeReason "agent-idle"); the Hub uses them to distinguish an idle
// degradation that already started a turn from a busy-turn followup queued
// behind an active turn.
type DeliveryResult struct {
	Applied       Mode
	Degraded      bool
	DegradeReason string
	// TurnToken identifies the active turn the node observed while producing
	// this result (additive; empty for in-process/old runtimes).
	TurnToken string
}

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

// Event is one normalized runtime event. Traceparent/SessionID/RuntimeVersion
// are additive fields for D5 turn records (obs-shape §3/§4): app turn records can
// use the trace id and the session/runtime version at turn end without extra
// Manager calls (Manager.SessionID/RuntimeVersion remain the canonical source).
type Event struct {
	Type    EventType
	AgentID string
	TurnID  string
	Text    string
	Status  string
	Error   string

	Traceparent    string // W3C traceparent from the delivery frame (may be empty)
	SessionID      string // runtime session/thread id at event time
	RuntimeVersion string // vendor runtime version at event time

	// Explicit error classification for status=error/stalled events (additive;
	// zero values mean "not recoverable"). ErrorCode is the adapter/supervisor
	// code (TURN_TIMEOUT, TURN_TIMEOUT_ESCALATED, ...), ErrorRetryable mirrors
	// the adapter retryable flag, and ErrorRecoverable is true only when the
	// supervisor explicitly classifies THIS error as eligible for the Hub's
	// narrow error->idle recovery (F2 I3). Consumers must never parse Error
	// text to infer recoverability.
	ErrorCode        string
	ErrorRetryable   bool
	ErrorRecoverable bool
	// EventSeq is the node executor's per-agent monotonic event counter,
	// stamped when the executor observes the event (0 outside node mode).
	// It lets the Hub order turnActive updates against acks/snapshots.
	EventSeq int64
	// TurnToken identifies the active turn observed at event time (additive,
	// node mode; empty outside node mode).
	TurnToken string
	// BootID/TurnRev are additive node-mode ordering metadata.
	BootID  string
	TurnRev int64
	// Usage is the per-turn token usage carried by turn.finished (additive,
	// nil = runtime reported none). It counts tokens only; no cost/money.
	Usage map[string]any
}

// AgentSpec is everything a runtime needs to spawn one agent (mapped from the
// agents domain config).
//
// Stage 4 remediation (B1/B2): the fields below "identity / workspace /
// prompts" are additive and optional; a spec without them keeps the legacy
// behaviour. The application layer resolves the effective configuration
// (inheritance niuma > leader > role template > platform default, prompt layer
// composition, skills union) and passes the resolved result here; the runtime
// layer never resolves inheritance itself.
type AgentSpec struct {
	AgentID        string
	Runtime        string // dsh|codex|claude|pi
	Model          string
	Provider       string
	Cwd            string
	SessionID      string // resume when non-empty
	PermissionMode string
	MCPURL         string // shared HTTP MCP endpoint
	TokenEnv       string // env var name holding the agent token
	Env            map[string]string

	// ----- identity / team (B1) -----
	Role         string // leader|niuma (empty = unspecified; prompt/env only)
	LeaderID     string // niuma's leader
	RoleTemplate string // role template id (leader|dev-niuma|qa-niuma|...)
	ProjectID    string // default project
	MaxNiuma     int    // leader's team limit: prompt text only, not enforced here

	// ----- workspace binding (B2; worktree lifecycle is owned by the app) -----
	// WorktreePath is the resolved project worktree for this agent. When set it
	// must already exist and becomes the runtime working directory; when empty the
	// runtime keeps using Cwd (legacy <data>/agents/<id>/work).
	WorktreePath string
	Branch       string // current task branch (guidance/evidence only)

	// ----- prompts / skills / guidance (B1; resolved by the app) -----
	SystemPrompt string  // final composed system prompt (4 layers + hard rules)
	Skills       []Skill // resolved skills; Content may be empty (id/title only)
	SkillMode    string  // native: materialize for runtime discovery; prompt: folded by app
	Guidance     string  // initial per-task/team guidance, injected as its own section
	// InstructionDigest is the Hub-computed fingerprint of the effective
	// instructions/skills actually injected by this Spawn (additive,
	// non-serialized; adapters do not consume it). The Hub records it after a
	// successful Start so the first delivery does not repeat the refresh block.
	InstructionDigest string `json:"-"`
	// TurnTimeoutMs / FollowupQueueMax optionally override per-runtime defaults.
	TurnTimeoutMs    int
	FollowupQueueMax int
}

// Skill is one resolved skill entry from the agent configuration (Stage1 17 §3:
// built-in skill list + optional custom skill name/description). Content is the
// resolved body text; when empty the runtime only renders the id/title (the
// body copy is a product-copy decision, see spec-clarify Q1).
type Skill struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Content     string `json:"content,omitempty"`
}

// Port is implemented by the runtime manager. Send returns the *applied* mode
// (steer may degrade to followup; the platform must not silently degrade).
type Port interface {
	Spawn(ctx context.Context, spec AgentSpec) error
	Send(ctx context.Context, agentID, text string, mode Mode) (applied Mode, err error)
	Cancel(ctx context.Context, agentID string) error
	Stop(ctx context.Context, agentID string) error
	Events() <-chan Event
}
