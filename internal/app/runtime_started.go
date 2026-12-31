package app

import (
	"context"
	"time"

	nodewire "agent-groups/internal/nodewire"
)

// Runtime start tracking (issue 99, leader uptime). agents.runtime_started_at
// follows the node-reported processState, not the persisted status: the node
// stops idle processes (sleeping) and the Hub does not change status when a
// process sleeps or wakes, so status cannot tell whether the runtime is up.

// runtimeStartAction is what one processState observation does to the stored
// runtime start.
type runtimeStartAction int

const (
	runtimeStartKeep runtimeStartAction = iota
	runtimeStartStamp
	runtimeStartClear
)

// decideRuntimeStart maps one processState observation from a node snapshot
// (or a state change with no command behind it) to a runtime-start action.
// prev is the last state the Hub saw for the agent ("" = unknown: never seen,
// or the projection was reset by a node restart).
//
//   - next=active, prev known non-active (sleeping/stopped): stamp.
//   - next=active, prev active: keep (a duplicate report is not a start).
//   - next=active, prev unknown: keep. A Hub that just restarted must not invent
//     a start time; the stored value, if any, stays.
//   - next=sleeping or stopped: clear.
//   - next unknown: keep.
func decideRuntimeStart(prev, next string) runtimeStartAction {
	switch next {
	case nodewire.ProcessStateActive:
		if prev == nodewire.ProcessStateActive {
			return runtimeStartKeep
		}
		if prev != "" {
			return runtimeStartStamp
		}
		return runtimeStartKeep
	case nodewire.ProcessStateSleeping, nodewire.ProcessStateStopped:
		return runtimeStartClear
	default:
		return runtimeStartKeep
	}
}

// decideCommandRuntimeStart judges an ack against the state the Hub saw when it
// sent the command (sent). A snapshot can reach the Hub before the ack, so the
// state at ack time may already read active; the state at send time is what
// tells whether the command started the process:
//
//   - a start command sent while the process was not active (including unknown)
//     and acked active is a start: stamp.
//   - a command sent to a known sleeping or stopped process and acked active is a
//     wake: stamp.
//   - a start sent while the process was already active is not a start: fall
//     back to the snapshot rule (keeps the existing start).
//
// Unknown send-time state with a non-start command is not a start either.
func decideCommandRuntimeStart(frame, sent, prev, next string) runtimeStartAction {
	if next == nodewire.ProcessStateActive {
		if sent == nodewire.ProcessStateSleeping || sent == nodewire.ProcessStateStopped {
			return runtimeStartStamp
		}
		if frame == nodewire.TypeAgentStart && sent != nodewire.ProcessStateActive {
			return runtimeStartStamp
		}
	}
	return decideRuntimeStart(prev, next)
}

// runtimeStartTransition is one queued change, applied after the broker lock is
// released so the database is never written while the projection is locked.
type runtimeStartTransition struct {
	agentID string
	action  runtimeStartAction
	at      string
}

// queueRuntimeStartLocked records a runtime-start change for later application.
// Caller holds b.mu.
func (b *nodeBroker) queueRuntimeStartLocked(agentID string, action runtimeStartAction) {
	if action == runtimeStartKeep || agentID == "" {
		return
	}
	b.runtimeStarts = append(b.runtimeStarts, runtimeStartTransition{
		agentID: agentID, action: action, at: nowString(),
	})
}

// flushRuntimeStarts applies queued runtime-start changes in order. It must be
// called without b.mu held. flushMu keeps batches applied in queue order even
// when two frames flush concurrently.
func (b *nodeBroker) flushRuntimeStarts() {
	if b == nil || b.app == nil {
		return
	}
	b.flushMu.Lock()
	defer b.flushMu.Unlock()
	b.mu.Lock()
	batch := b.runtimeStarts
	b.runtimeStarts = nil
	b.mu.Unlock()
	for _, tr := range batch {
		b.app.applyRuntimeStart(tr)
	}
}

func (a *App) applyRuntimeStart(tr runtimeStartTransition) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var err error
	switch tr.action {
	case runtimeStartStamp:
		err = a.store.SetAgentRuntimeStartedAt(ctx, tr.agentID, tr.at)
	case runtimeStartClear:
		err = a.store.ClearAgentRuntimeStartedAt(ctx, tr.agentID)
	default:
		return
	}
	if err != nil {
		a.log.Warn("record agent runtime start failed", "agentId", tr.agentID, "error", err)
	}
}

// agentProcessState returns the node-reported processState for one agent, or ""
// when the Hub has no observation (unknown).
func (a *App) agentProcessState(agentID string) string {
	if a == nil {
		return ""
	}
	if p, ok := a.broker.agentProjection(agentID); ok {
		return p.ProcessState
	}
	return ""
}
