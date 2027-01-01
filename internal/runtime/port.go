// Package runtime defines the hub ↔ agent-process boundary (D2 v0.3).
//
// There are only two process types: the hub process and agent processes (dsh
// Host + plugin, or the codex/claude/pi CLIs). Protocol drivers for codex,
// claude and pi run in the hub process (per-agent goroutine, see manager.go);
// the hub only sees the Port/AgentRuntime contract and the driver translates
// the native protocol.
package runtime

import (
	"context"
	"errors"
	"time"

	"agent-groups/internal/protocol"
)

// DefaultCompactTimeout bounds how long AgentRuntime.Compact waits for the
// runtime to confirm compaction finished. Compaction runs asynchronously and
// can take minutes (the codex adapter allows 3m), so this is deliberately much
// larger than the delivery/cancel RequestTimeout. In-process and node transports
// both use it.
const DefaultCompactTimeout = 4 * time.Minute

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
	// CodeUpstreamUnavailable is the unified non-retryable error for an
	// unavailable model-provider upstream (HTTP 503 / no healthy upstream /
	// failed upstream connection). The platform never auto-retries it.
	CodeUpstreamUnavailable = "UPSTREAM_UNAVAILABLE"
	// CodeRuntimeInitTimeout marks an adapter process that started but never
	// answered its initialize handshake in time (usually host load / slow
	// startup). Retryable by manager decision; the platform never auto-retries.
	CodeRuntimeInitTimeout = "RUNTIME_INIT_TIMEOUT"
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

// ToolOutput is the confirmed execution-side tmp location of one oversized
// tool result persisted by a node-bound runtime.
type ToolOutput struct {
	TmpDir string
	File   string
	Bytes  int
}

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
// only and never becomes a boss-visible message (D2 §8). The type and its
// constants are the neutral protocol definitions shared with nodewire.
type EventType = protocol.EventType

const (
	EventReady        = protocol.EventReady
	EventTurnStarted  = protocol.EventTurnStarted
	EventTurnText     = protocol.EventTurnText
	EventTurnFinished = protocol.EventTurnFinished
	EventStatus       = protocol.EventStatus
	EventFatal        = protocol.EventFatal
)

// Event is one normalized runtime event (the neutral protocol.Event; the
// nodewire node.agent.event payload is the same type).
type Event = protocol.Event

// AgentSpec is everything a runtime needs to spawn one agent (mapped from the
// agents domain config). It embeds the neutral protocol.AgentSpec shared with
// nodewire and adapterproto, and adds only runtime-local fields: Cwd, Env,
// WorktreePath and InstructionDigest. The local fields are json:"-" so a
// runtime spec can never leak Hub paths or the generic Env map if serialized.
type AgentSpec struct {
	protocol.AgentSpec

	// Cwd is the runtime-local working directory (<data>/agents/<id>/work or
	// the resolved WorktreePath).
	Cwd string `json:"-"`
	// Env carries per-agent environment overrides (agent token, provider
	// credentials, git identity). Never serialized.
	Env map[string]string `json:"-"`

	// WorktreePath is the resolved project worktree for this agent (Hub-local
	// or Node-local; never crosses the wire). When set it must already exist
	// and becomes the runtime working directory; when empty the runtime keeps
	// using Cwd (legacy <data>/agents/<id>/work).
	WorktreePath string `json:"-"`

	// InstructionDigest is the Hub-computed fingerprint of the effective
	// instructions/skills actually injected by this Spawn (additive,
	// non-serialized; adapters do not consume it). The Hub records it after a
	// successful Start so the first delivery does not repeat the refresh block.
	InstructionDigest string `json:"-"`
}

// Skill is one resolved skill entry from the agent configuration (the neutral
// protocol.Skill shared with nodewire and adapterproto).
type Skill = protocol.Skill

// Port is implemented by the runtime manager. Send returns the *applied* mode
// (steer may degrade to followup; the platform must not silently degrade).
type Port interface {
	Spawn(ctx context.Context, spec AgentSpec) error
	Send(ctx context.Context, agentID, text string, mode Mode) (applied Mode, err error)
	Cancel(ctx context.Context, agentID string) error
	Stop(ctx context.Context, agentID string) error
	Events() <-chan Event
}

// ErrUnsupported marks an AgentRuntime capability that an implementation
// cannot provide (for example token-bound cancel on the in-process Manager, or
// supervisor State on the Hub-side node broker). Callers treat it as
// "unsupported/unknown" and take the same fallback path as an old runtime; it
// is never a transport failure and must not be retried as one.
var ErrUnsupported = errors.New("runtime: unsupported capability")

// AgentRuntime is the explicit execution-plane contract the Hub application
// depends on. Port stays the minimal process-control surface (spawn, plain
// send, cancel, stop, events); AgentRuntime adds the delivery, observation and
// conditional-cancel capabilities that used to be discovered with anonymous
// interface assertions spread across the app layer.
//
// Every implementation (in-process Manager, Hub-side nodeBroker, and the
// legacy-Port adapter) follows the same unknown/unsupported semantics:
//
//   - SendWithSeqResult: seq is the Hub's per-agent delivery sequence. Runtimes
//     without a node-side seq checkpoint (in-process Manager, legacy Port)
//     accept and ignore it. Delivery idempotency is keyed by requestID. On a
//     successful call an empty Applied is filled with the requested mode, so
//     callers never have to normalize it.
//   - ActiveTurn: known=false means the runtime cannot report active-turn state
//     (old node, no runtime, legacy Port). Callers treat it as unknown and keep
//     their existing fallback. known=true with active=false is an explicit idle
//     report.
//   - ActiveTurnInfo: known=false means the runtime has no reliable turn
//     identity (old node, DSH plugin, legacy Port); callers must not issue a
//     conditional cancel and fall back to followup. known=true with active=false
//     or an empty turnID is also not cancellable.
//   - UnknownActiveTurnFallsBackToDB: capability query for callers treating
//     ActiveTurn known=false as unknown. true preserves the historical weak
//     Hub DB status=running fallback (in-process Manager, legacy Port); false
//     means unknown is final "not busy" (nodeBroker, old node without
//     TurnActive) and must never be guessed from stale DB status.
//   - State: reports the in-process supervisor lifecycle state. Returns a
//     not-found error for an unknown agent and ErrUnsupported when the runtime
//     has no supervisor state to report this way (nodeBroker). Any error means
//     "unknown" to callers.
//   - CachedDelivery: ok=false when the runtime keeps no requestID dedupe cache
//     (nodeBroker, legacy Port) or when no successfully applied result is
//     cached for requestID.
//   - PersistToolOutput: stores an oversized tool result on the execution side
//     and returns its confirmed tmp location. ErrUnsupported means the runtime
//     has no execution-side tmp (in-process Manager, legacy Port): callers
//     keep the legacy Hub-local fallback. Any other error is a real relay
//     failure and must not fall back to a Hub-local path.
//   - CancelTurn: conditionally cancels the exact active turn. cancelled=false
//     with err=nil is a mismatch/already-ended turn no-op. ErrUnsupported means
//     the runtime cannot reliably cancel a specific turn; callers skip the
//     cancel and fall back without treating it as a failure.
//   - CancelWithToken: token-bound cancel. ErrUnsupported means the runtime
//     cannot bind a cancel to a turn token; callers must refuse the action and
//     never fall back to an unconditional Cancel.
//   - Compact: triggers one context compaction for the agent's current session
//     and returns nil only after the runtime confirms it finished. ErrUnsupported
//     means the runtime cannot compact its session (it must never pretend
//     success or fall back to reset_session); an unknown agent is a not-found
//     error, and no session / not running / adapter failure is an explicit error.
//   - SessionID / RuntimeVersion: "" means unknown/unsupported.
//   - ForgetSession: drops any in-memory session cache; a no-op when the
//     implementation keeps none.
type AgentRuntime interface {
	Port

	SendWithSeqResult(ctx context.Context, agentID, text string, mode Mode, requestID string, seq int64) (DeliveryResult, error)
	ActiveTurn(agentID string) (active bool, known bool)
	ActiveTurnInfo(agentID string) (active bool, turnID string, known bool)
	UnknownActiveTurnFallsBackToDB() bool
	State(agentID string) (State, error)
	CachedDelivery(agentID, requestID string) (DeliveryResult, bool)
	PersistToolOutput(ctx context.Context, agentID, tool, data string) (ToolOutput, error)
	CancelTurn(ctx context.Context, agentID, expectedTurnID string) (cancelled bool, err error)
	CancelWithToken(ctx context.Context, agentID, expectedTurnToken string) error
	Compact(ctx context.Context, agentID string) error
	SessionID(agentID string) string
	RuntimeVersion(agentID string) string
	ForgetSession(agentID string)
}

// AsAgentRuntime returns port as an AgentRuntime. Implementations that already
// satisfy AgentRuntime (Manager, nodeBroker) are returned unchanged. A runtime
// that only implements the legacy Port is wrapped in an adapter that preserves
// the historical fallback semantics: SendWithSeqResult falls back through the
// legacy send extensions to Port.Send, observations return unknown/unsupported
// (including UnknownActiveTurnFallsBackToDB=true and PersistToolOutput
// ErrUnsupported), and conditional/token cancels report ErrUnsupported. A nil
// port stays nil.
func AsAgentRuntime(port Port) AgentRuntime {
	if port == nil {
		return nil
	}
	if rt, ok := port.(AgentRuntime); ok {
		return rt
	}
	return &portAgentRuntime{port: port}
}
