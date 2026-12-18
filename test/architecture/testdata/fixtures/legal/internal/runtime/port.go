package runtime

import "context"

type Mode string

const (
	ModeSteer    Mode = "steer"
	ModeFollowup Mode = "followup"
)

type EventType string

const (
	EventReady        EventType = "ready"
	EventTurnStarted  EventType = "turn.started"
	EventTurnText     EventType = "turn.text"
	EventTurnFinished EventType = "turn.finished"
	EventStatus       EventType = "status"
	EventFatal        EventType = "fatal"
)

type Event struct {
	Type    EventType
	AgentID string
}

type AgentSpec struct {
	AgentID string
}

type Skill struct {
	ID string
}

type Port interface {
	Spawn(ctx context.Context, spec AgentSpec) error
	Events() <-chan Event
}
