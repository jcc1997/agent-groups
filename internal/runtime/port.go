// Package runtime defines the hub ↔ agent-process boundary (D2 v0.3).
//
// There are only two process types: the hub process and agent processes (dsh
// Host + plugin, or the codex/claude/pi CLIs). Protocol drivers for codex,
// claude and pi run in the hub process (per-agent goroutine, see manager.go);
// the hub only sees this Port and the driver translates the native protocol.
package runtime

import "context"

// Mode is the delivery mode requested by the delivery domain (D1/D2).
type Mode string

const (
	ModeSteer    Mode = "steer"
	ModeFollowup Mode = "followup"
)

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

// Event is one normalized runtime event.
type Event struct {
	Type    EventType
	AgentID string
	TurnID  string
	Text    string
	Status  string
	Error   string
}

// AgentSpec is everything a runtime needs to spawn one agent (mapped from the
// agents domain config).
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
