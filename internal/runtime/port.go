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

	"agent-groups/internal/protocol"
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
