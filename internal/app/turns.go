package app

import (
	"context"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// Turn-end reply contract (D2 §8.1, lead ruling): a runtime turn must either
// produce a boss/leader-visible outbound message (room_say) or explicitly call
// no_reply. Otherwise the platform sends one reminder (non-room system
// delivery), then marks the agent deliveredNoReply (SSE agent.status reason) and
// stops reminding for that no-reply streak. Manual retry = boss resends.

const (
	turnStatusReplied          = "replied"
	turnStatusNoReply          = "no_reply"
	turnStatusDeliveredNoReply = "deliveredNoReply"

	reminderCooldown = 10 * time.Minute
	reminderText     = "你刚才没有向房间发送可见消息。需要回复请用 room_say；如果确实无需回复，请调用 no_reply(reason)；平台只提醒这一次。"
)

type turnState struct {
	visible    bool
	noReply    bool
	roomID     string
	last       *shared.LastTurn
	reminded   bool // reminder sent for the current no-reply streak
	lastRemind time.Time
}

// turnStarted resets per-turn flags (called on runtime turn.started).
func (a *App) turnStarted(agentID string) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.visible = false
	st.noReply = false
	st.roomID = ""
}

// markTurnVisible records a visible outbound message in the current turn.
func (a *App) markTurnVisible(agentID, roomID string) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.visible = true
	st.roomID = roomID
}

// markTurnNoReply records an explicit no_reply in the current turn.
func (a *App) markTurnNoReply(agentID string) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.noReply = true
}

// turnFinished evaluates the reply contract and returns the projected outcome.
func (a *App) turnFinished(ctx context.Context, agentID string) *shared.LastTurn {
	a.turnsMu.Lock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	now := time.Now()
	status := turnStatusDeliveredNoReply
	if st.visible {
		status = turnStatusReplied
	} else if st.noReply {
		status = turnStatusNoReply
	}
	last := &shared.LastTurn{Status: status, RoomID: st.roomID, At: now.UTC().Format(time.RFC3339)}
	st.last = last
	sendReminder := false
	if !st.visible && !st.noReply {
		if !st.reminded && (st.lastRemind.IsZero() || now.Sub(st.lastRemind) > reminderCooldown) {
			sendReminder = true
			st.reminded = true
			st.lastRemind = now
		}
	} else {
		st.reminded = false
	}
	a.turnsMu.Unlock()

	if sendReminder {
		a.dispatcher.enqueueSystem(agentID, reminderText)
		a.audit(ctx, a.store, "system", "turn.no_reply_reminder", agentID, map[string]any{"at": last.At})
	}
	if status == turnStatusDeliveredNoReply || status == turnStatusNoReply {
		if agent, found, err := a.store.GetAgent(ctx, agentID); err == nil && found {
			a.publish("agent.status", map[string]any{"agent": agent, "reason": status})
		}
	}
	return last
}

// lastTurn returns the last turn projection (nil when no turn yet).
func (a *App) lastTurn(agentID string) *shared.LastTurn {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil || st.last == nil {
		return nil
	}
	copied := *st.last
	return &copied
}

// enqueueSystemReminder is exposed for tests/runtime hooks.
func (a *App) enqueueSystemReminder(agentID, text string) {
	a.dispatcher.enqueueSystem(agentID, text)
}

// currentRoomIDForTurn returns the room the agent last acted on (for turn
// finish projection when no visible message was posted: keep active room).
func (a *App) currentRoomIDForTurn(ctx context.Context, agentID string) string {
	if roomID := a.activeRoomID(ctx, agentID); roomID != "" {
		return roomID
	}
	return strings.TrimSpace("")
}
