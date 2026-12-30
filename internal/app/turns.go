package app

import (
	"context"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/obs"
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

	reminderCooldown   = 10 * time.Minute
	reminderText       = "你刚才没有向房间发送可见消息。需要回复请用 room_say；如果确实无需回复，请调用 no_reply(reason)；平台只提醒这一次。"
	unrepliedRetryText = "你上一条收到的消息还没有向房间回复。请用 room_say 回复最后收到的消息；如果确实无需回复，请调用 no_reply(reason)。"
)

type turnState struct {
	visible        bool
	noReply        bool
	active         bool // a turn.started or tool call has marked the current turn
	roomID         string
	last           *shared.LastTurn
	reminded       bool // reminder sent for the current no-reply streak
	lastRemind     time.Time
	manualRetryFor string // lastTurn token manually retried (idempotency)
	startedAt      time.Time
	span           obs.Span
	deliveryIDs    []string
	toolCalls      []toolCallSummary
	usage          map[string]any // per-turn token usage from turn.finished (nil = none)
}

// obsSpanHandle is an optional turn span handle (B5 agent.turn span).
type obsSpanHandle struct {
	end func(attrs map[string]any)
}

// turnStarted resets per-turn flags (called on runtime turn.started).
// Runtime events travel the node wire while MCP tool calls arrive over HTTP,
// so a fast tool call from the new turn can reach the Hub before its
// turn.started event. In that case the tool call already opened the turn
// (active=true); a late turn.started must not wipe its visible/no_reply mark
// or the reply contract would misclassify the turn and send a bogus reminder.
//
// The previous turn.finished may also still be queued when the new turn's tool
// call arrives: consumeTurnFinished clears the mark that decided the previous
// turn and leaves an early mark for the next turn in place. A turn.started
// that finds such a mark must keep it for the same reason.
func (a *App) turnStarted(agentID string) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	if st.active {
		return
	}
	if st.visible || st.noReply {
		st.active = true
		st.startedAt = time.Now().UTC()
		st.usage = nil
		return
	}
	st.visible = false
	st.noReply = false
	st.roomID = ""
	st.startedAt = time.Now().UTC()
	st.usage = nil
	st.active = true
}

// markTurnOpenedLocked opens the current turn if a tool call arrived before
// its turn.started runtime event (clearing previous-turn reply flags).
func markTurnOpenedLocked(st *turnState) {
	if st.active {
		return
	}
	st.visible = false
	st.noReply = false
	st.roomID = ""
	st.startedAt = time.Now().UTC()
	st.usage = nil
	st.active = true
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
	markTurnOpenedLocked(st)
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
	markTurnOpenedLocked(st)
	st.noReply = true
}

// turnOutcome is the reply-contract result consumed from the turn state plus
// the inputs the deferred side effects (turn record, reminder, status event)
// need. Consuming the state is synchronous with the runtime turn.finished
// event; the side effects run after the status projections.
type turnOutcome struct {
	last         *shared.LastTurn
	sendReminder bool
	startedAt    time.Time
	deliveryIDs  []string
	span         obs.Span
	usage        map[string]any
}

// consumeTurnFinished evaluates the reply contract for the finishing turn.
//
// It is called synchronously when the turn.finished runtime event arrives,
// before the slower status/DB projections: otherwise a tool call from the
// NEXT turn (MCP HTTP) can land while this turn is still being processed,
// get folded into this turn's state, and then be wiped by the next
// turn.started, misclassifying that turn as deliveredNoReply plus a bogus
// reminder. Only the mark that decided this turn's outcome is cleared; an
// early mark for the next turn survives for its own turn.started/finished.
func (a *App) consumeTurnFinished(agentID string) turnOutcome {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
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
	// Consume only the mark that decided this turn: an early mark for the next
	// turn stays in place for its own turn.started/turn.finished.
	if st.visible {
		st.visible = false
		st.roomID = ""
	} else if st.noReply {
		st.noReply = false
	}
	st.active = false
	st.manualRetryFor = ""
	startedAt := st.startedAt
	deliveryIDs := append([]string{}, st.deliveryIDs...)
	span := st.span
	st.span = obs.Span{}
	usage := st.usage
	st.usage = nil
	return turnOutcome{
		last:         last,
		sendReminder: sendReminder,
		startedAt:    startedAt,
		deliveryIDs:  deliveryIDs,
		span:         span,
		usage:        usage,
	}
}

// turnFinishedSideEffects applies the record/reminder/status effects of an
// already-consumed turn outcome.
func (a *App) turnFinishedSideEffects(ctx context.Context, agentID string, out turnOutcome) *shared.LastTurn {
	duration := time.Since(out.startedAt)
	if !out.startedAt.IsZero() {
		a.turnRecordEnd(ctx, agentID, out.last, out.deliveryIDs, duration, out.usage)
	}
	if out.span.Valid() {
		endSpan(out.span, map[string]any{
			"outcome":     outcomeAttr(out.last.Status),
			"duration_ms": duration.Milliseconds(),
			"room.id":     out.last.RoomID,
		})
	}
	if out.sendReminder {
		a.dispatcher.enqueueSystem(agentID, reminderText)
		a.audit(ctx, a.store, "system", "turn.no_reply_reminder", agentID, map[string]any{"at": out.last.At})
	}
	if out.last.Status == turnStatusDeliveredNoReply || out.last.Status == turnStatusNoReply {
		if agent, found, err := a.store.GetAgent(ctx, agentID); err == nil && found {
			a.publish("agent.status", map[string]any{"agent": agent, "reason": out.last.Status})
		}
	}
	a.scheduleNoticeCheck(ctx, agentID)
	return out.last
}

// turnFinished consumes the turn state and applies its side effects. Callers
// that can run the status projections in between (the runtime event loop)
// should call consumeTurnFinished first and turnFinishedSideEffects in a defer.
func (a *App) turnFinished(ctx context.Context, agentID string) *shared.LastTurn {
	out := a.consumeTurnFinished(agentID)
	return a.turnFinishedSideEffects(ctx, agentID, out)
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

func (a *App) enqueueSystemReminderWithRollback(agentID, text string, onFailure func()) {
	a.dispatcher.enqueueSystemWithRollback(agentID, text, onFailure)
}

// currentRoomIDForTurn returns the room the agent last acted on (for turn
// finish projection when no visible message was posted: keep its current site).
func (a *App) currentRoomIDForTurn(ctx context.Context, agentID string) string {
	if roomID, _, ok, err := a.resolveSiteRoomID(ctx, a.store, agentID); err == nil && ok {
		return roomID
	}
	return strings.TrimSpace("")
}

// noteDelivery records a delivery id for the current turn record.
func (a *App) noteDelivery(agentID, deliveryID, roomID string) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.deliveryIDs = append(st.deliveryIDs, deliveryID)
	if st.roomID == "" {
		st.roomID = roomID
	}
}

// noteTurnUsage records the per-turn token usage carried by turn.finished.
func (a *App) noteTurnUsage(agentID string, usage map[string]any) {
	if len(usage) == 0 {
		return
	}
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.usage = usage
}

// noteToolCall records one tool-call summary for turn records (obs-shape §4).
func (a *App) noteToolCall(agentID string, summary toolCallSummary) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.toolCalls = append(st.toolCalls, summary)
}

// collectTurnToolCalls returns the current turn's tool call summaries.
func (a *App) collectTurnToolCalls(agentID string) []map[string]any {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil || len(st.toolCalls) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(st.toolCalls))
	for _, tc := range st.toolCalls {
		out = append(out, map[string]any{
			"name": tc.Name, "status": tc.Status, "errorCode": tc.ErrorCode,
			"durationMs": tc.DurationMs, "argsSummary": tc.ArgsShort,
		})
	}
	st.toolCalls = nil
	return out
}

// noteTurnSpan records the agent.turn span handle for the current turn.
func (a *App) noteTurnSpan(agentID string, span obs.Span) {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	st := a.turns[agentID]
	if st == nil {
		st = &turnState{}
		a.turns[agentID] = st
	}
	st.span = span
}

// outcomeAttr maps a turn status to the agent.turn span outcome attribute.
func outcomeAttr(status string) string {
	switch status {
	case turnStatusNoReply:
		return "no_reply"
	case turnStatusDeliveredNoReply:
		return "deliveredNoReply"
	default:
		return "completed"
	}
}
