package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// 4-T6: interrupt delivery (steer when a turn is active; cancel + resend when
// steer cannot enter the current turn).
//
// An interrupt delivery is only valid for three authorized paths:
//   - CoS speaking in a leader room (room kind=leader) -> that room's leader,
//     with data.interrupt == true;
//   - Leader speaking in its office/team room (room kind=office) -> a niuma
//     member, with data.interrupt == true;
//   - Boss speaking in the singleton Boss room (CoS Chat) -> the CoS (always,
//     with or without data.interrupt).
//
// Everything else (including arbitrary data.interrupt on other authors, rooms
// or recipients) stays on the default followup path. All decisions are
// re-derived from persisted messages on replay.

const deliveryFollowupRequestSuffix = ":followup"

// interruptSendState survives retries of one sendWithRetry invocation: once a
// steer attempt was rejected and we switched to the followup fallback, later
// retry attempts keep sending that followup (same fallback requestId) instead
// of issuing another steer/cancel against a turn already interrupted. An
// accepted followup (applied=followup) is never re-sent or cancelled: it is
// recorded as delivered immediately.
type interruptSendState struct {
	fallback          bool
	fallbackRequestID string
	replaySteer       bool
}

// deliveryIsInterrupt classifies one delivery batch (or replayed messages) for
// an agent. It uses only persisted message fields and verifies the author/room/
// recipient combination against the store (defensive validation; room_say
// also validates the top-level interrupt flag).
func (a *App) deliveryIsInterrupt(ctx context.Context, agent shared.Agent, msgs []shared.Message) bool {
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		if a.deliveryMessageInterrupt(ctx, agent, m) {
			return true
		}
	}
	return false
}

// deliveryMessageInterrupt reports whether one persisted message authorizes an
// interrupt delivery to agent.
func (a *App) deliveryMessageInterrupt(ctx context.Context, agent shared.Agent, m shared.Message) bool {
	if agent.ID == "" || m.RoomID == "" || m.AuthorID == "" || m.AuthorID == agent.ID {
		return false
	}
	room, found, err := a.store.GetRoom(ctx, m.RoomID)
	if err != nil || !found {
		return false
	}
	if _, member, err := a.store.GetRoomMemberByAgent(ctx, m.RoomID, agent.ID); err != nil || !member {
		return false
	}
	switch {
	case strings.EqualFold(agent.Role, shared.RoleLeader):
		if room.Kind != shared.RoomLeader || !strings.EqualFold(m.AuthorKind, shared.AuthorCoS) {
			return false
		}
		author, ok, err := a.store.GetAgent(ctx, m.AuthorID)
		if err != nil || !ok || !strings.EqualFold(author.Role, shared.RoleCoS) {
			return false
		}
		return messageDataInterrupt(m.Data)
	case strings.EqualFold(agent.Role, shared.RoleNiuma):
		if room.Kind != shared.RoomOffice || !strings.EqualFold(m.AuthorKind, shared.AuthorLeader) {
			return false
		}
		author, ok, err := a.store.GetAgent(ctx, m.AuthorID)
		if err != nil || !ok || !strings.EqualFold(author.Role, shared.RoleLeader) {
			return false
		}
		return messageDataInterrupt(m.Data)
	case strings.EqualFold(agent.Role, shared.RoleCoS):
		if room.Kind != shared.RoomBoss {
			return false
		}
		bossRoom, ok, err := a.store.BossRoom(ctx)
		if err != nil || !ok || bossRoom.ID != m.RoomID {
			return false
		}
		return strings.EqualFold(m.AuthorKind, shared.AuthorBoss) ||
			(m.AuthorKind == "" && m.AuthorID == shared.BossMemberID)
	default:
		return false
	}
}

// deliveryRowIsInterrupt preserves interrupt semantics across replay. A row
// persisted by the interrupt path records requested_mode=steer; messages are
// re-classified for rows without that marker.
func (a *App) deliveryRowIsInterrupt(ctx context.Context, agent shared.Agent, row shared.Delivery, msgs []shared.Message) bool {
	if len(msgs) > 0 {
		// Re-validate the persisted author/room/recipient combination so an
		// unauthorized legacy/hand-built row cannot keep interrupt semantics.
		return a.deliveryIsInterrupt(ctx, agent, msgs)
	}
	return strings.EqualFold(strings.TrimSpace(row.RequestedMode), string(runtime.ModeSteer))
}

// messageDataInterrupt reports data.interrupt == true on a stored message.
func messageDataInterrupt(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var data struct {
		Interrupt bool `json:"interrupt"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return false
	}
	return data.Interrupt
}

// deliveryAgentActivity reports (busy, confirmedActive). confirmedActive is
// true only when an authoritative runtime source says an independent turn is
// active right now (in-process Manager.StateRunning or a node-reported
// TurnActive=true). The DB running status is only a weak fallback for runtimes
// that cannot report active turns; DB starting is never treated as busy unless
// the runtime confirms an active turn. Old nodes with no TurnActive report are
// unknown => not busy (followup).
func (a *App) deliveryAgentActivity(ctx context.Context, agentID string) (busy bool, confirmed bool) {
	type activeTurnReporter interface {
		ActiveTurn(agentID string) (active bool, known bool)
	}
	if reporter, ok := a.runtime.(activeTurnReporter); ok {
		if active, known := reporter.ActiveTurn(agentID); known {
			return active, active
		}
	}
	if a.nodeExecution {
		// Node mode without a node-reported TurnActive (old node / no snapshot)
		// is unknown and treated as not busy; never guess from stale DB status.
		return false, false
	}
	if agent, found, err := a.store.GetAgent(ctx, agentID); err == nil && found {
		if agent.Status == shared.AgentRunning {
			return true, false
		}
	}
	return false, false
}

// deliveryAgentBusy reports whether the recipient currently has an active turn
// to steer.
func (a *App) deliveryAgentBusy(ctx context.Context, agentID string) bool {
	busy, _ := a.deliveryAgentActivity(ctx, agentID)
	return busy
}

// deliveryRuntimeState returns the runtime supervisor state when the injected
// port exposes it (the real runtime.Manager does).
func (a *App) deliveryRuntimeState(agentID string) (runtime.State, bool) {
	type stateReporter interface {
		State(agentID string) (runtime.State, error)
	}
	reporter, ok := a.runtime.(stateReporter)
	if !ok {
		return "", false
	}
	state, err := reporter.State(agentID)
	if err != nil {
		return "", false
	}
	return state, true
}

func (a *App) deliveryRuntimeHasActiveTurn(agentID string) (active bool, known bool) {
	state, ok := a.deliveryRuntimeState(agentID)
	if !ok {
		return false, false
	}
	return state == runtime.StateRunning, true
}

// deliveryCachedResult reads a successfully applied cached result when the
// runtime exposes requestId dedupe lookup (runtime.Manager).
func (a *App) deliveryCachedResult(agentID, requestID string) (runtime.DeliveryResult, bool) {
	type cacheReporter interface {
		CachedDelivery(agentID, requestID string) (runtime.DeliveryResult, bool)
	}
	if reporter, ok := a.runtime.(cacheReporter); ok {
		return reporter.CachedDelivery(agentID, strings.TrimSpace(requestID))
	}
	return runtime.DeliveryResult{}, false
}

// deliveryErrorCode extracts a structured shared/runtime error code.
func deliveryErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if se, ok := shared.AsError(err); ok {
		return strings.ToUpper(strings.TrimSpace(se.Code))
	}
	return strings.ToUpper(strings.TrimSpace(runtime.CodeOf(err)))
}

// idleSteerUnsupportedCode reports steer errors that mean there is no active
// turn to steer (Codex idle returns UNSUPPORTED_MODE; a runtime may use
// NO_ACTIVE_TURN). The Hub falls back to followup with a fresh requestId
// instead of treating this as a delivery failure.
func idleSteerUnsupportedCode(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return false
	}
	return code == "UNSUPPORTED_MODE" || code == "NO_ACTIVE_TURN" ||
		strings.Contains(code, "NO_ACTIVE_TURN")
}

// steerRejectedCode reports a busy-turn steer that the driver explicitly
// rejected/failed before applying the message. The Hub then cancels the active
// turn and resends the text as a new followup turn.
func steerRejectedCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "STEER_REJECTED", "STEER_FAILED", "SEND_REJECTED", "DELIVER_FAILED", "UNSUPPORTED":
		return true
	}
	return false
}

func interruptFallbackRequestID(requestID string) string {
	return requestID + deliveryFollowupRequestSuffix
}

// interruptExpectedTurnID returns the runtime/adapter's current active turn
// identity. ok=false means this runtime cannot reliably identify a turn (old
// node, DSH plugin) -> the caller must NOT cancel, only fall back to followup.
func (a *App) interruptExpectedTurnID(agentID string) (string, bool) {
	if a.runtime == nil {
		return "", false
	}
	type turnInfoReporter interface {
		ActiveTurnInfo(agentID string) (active bool, turnID string, known bool)
	}
	r, ok := a.runtime.(turnInfoReporter)
	if !ok {
		return "", false
	}
	active, turnID, known := r.ActiveTurnInfo(agentID)
	turnID = strings.TrimSpace(turnID)
	if !known || !active || turnID == "" {
		return "", false
	}
	return turnID, true
}

// cancelTurnForInterrupt requests a conditional cancel bound to the runtime's
// own active turn identity. It returns (cancelled, canConditionalCancel, err).
// can=false means the runtime cannot provide reliable conditional cancel;
// callers must skip Cancel and deliver followup directly.
func (a *App) cancelTurnForInterrupt(ctx context.Context, agentID string) (bool, bool, error) {
	expected, ok := a.interruptExpectedTurnID(agentID)
	if !ok {
		return false, false, nil
	}
	return a.cancelTurnForInterruptExpected(ctx, agentID, expected)
}

func (a *App) cancelTurnForInterruptExpected(ctx context.Context, agentID, expected string) (bool, bool, error) {
	if strings.TrimSpace(expected) == "" || a.runtime == nil {
		return false, false, nil
	}
	type conditionalCanceller interface {
		CancelTurn(ctx context.Context, agentID, expectedTurnID string) (cancelled bool, err error)
	}
	cc, ok := a.runtime.(conditionalCanceller)
	if !ok {
		return false, false, nil
	}
	cancelled, err := cc.CancelTurn(ctx, agentID, expected)
	if err != nil {
		a.log.Warn("interrupt delivery conditional cancel failed", "agentId", agentID, "turnId", expected, "error", err)
		return false, true, err
	}
	return cancelled, true, nil
}

func normalizeInterruptApplied(applied, expected runtime.Mode) runtime.Mode {
	if applied == "" {
		return expected
	}
	return applied
}

// sendInterruptAttempt runs one outer delivery attempt for an interrupt row.
// It returns the mode actually applied by the runtime:
//   - idle: send followup directly (no steer, no cancel); a steer placement that
//     reports UNSUPPORTED_MODE/no-active-turn falls back to followup once with a
//     fresh requestId;
//   - busy: try steer first; applied=steer succeeds;
//   - applied=followup (idle-degraded OR accepted/queued behind the active
//     turn): the runtime accepted the message, so it is delivered as followup
//     immediately — never Cancel, never resend, never pending special state;
//   - busy steer rejected/unsupported (message NOT accepted): conditionally
//     Cancel the exact active turn via Manager/adapter, then resend as followup
//     with a deterministic fallback requestId. If the runtime cannot reliably
//     identify/cancel the turn, skip Cancel and deliver followup directly;
//   - any cancel error is returned unchanged so the row stays pending and a
//     later retry re-evaluates from the start (the message was never accepted,
//     so re-sending cannot duplicate it).
func (a *App) sendInterruptAttempt(ctx context.Context, agentID, text, requestID string, seq int64, state *interruptSendState) (runtime.Mode, error) {
	if state != nil && state.replaySteer {
		fallbackID := interruptFallbackRequestID(requestID)
		if res, ok := a.deliveryCachedResult(agentID, fallbackID); ok {
			return normalizeInterruptApplied(res.Applied, runtime.ModeFollowup), nil
		}
	}
	if state != nil && state.fallback {
		res, err := a.sendDeliverySeqModeResult(ctx, agentID, text, state.fallbackRequestID, seq, runtime.ModeFollowup)
		if err != nil {
			return "", err
		}
		return normalizeInterruptApplied(res.Applied, runtime.ModeFollowup), nil
	}

	busy, confirmedActive := a.deliveryAgentActivity(ctx, agentID)
	if !busy {
		if state != nil && state.replaySteer {
			if res, ok := a.deliveryCachedResult(agentID, requestID); ok {
				return normalizeInterruptApplied(res.Applied, runtime.ModeSteer), nil
			}
			if res, ok := a.deliveryCachedResult(agentID, interruptFallbackRequestID(requestID)); ok {
				return normalizeInterruptApplied(res.Applied, runtime.ModeFollowup), nil
			}
		}
		followupID := requestID
		if state != nil && state.replaySteer {
			// A steer-requested row replayed while idle must use the same
			// deterministic fallback requestId that a prior fallback used so the
			// runtime requestId cache dedupes it (no second turn).
			followupID = interruptFallbackRequestID(requestID)
		}
		res, err := a.sendDeliverySeqModeResult(ctx, agentID, text, followupID, seq, runtime.ModeFollowup)
		if err != nil {
			return "", err
		}
		return normalizeInterruptApplied(res.Applied, runtime.ModeFollowup), nil
	}

	// Bind any conditional cancel to the turn observed BEFORE the steer
	// attempt: if the turn switches while the rejected steer is returning, the
	// cancel must not target the newer turn.
	expectedTurnID, hasExpectedTurn := a.interruptExpectedTurnID(agentID)
	res, err := a.sendDeliverySeqModeResult(ctx, agentID, text, requestID, seq, runtime.ModeSteer)
	if err == nil {
		applied := normalizeInterruptApplied(res.Applied, runtime.ModeSteer)
		switch applied {
		case runtime.ModeSteer:
			return runtime.ModeSteer, nil
		case runtime.ModeFollowup:
			// The message was accepted by the runtime (either idle-degraded or
			// queued behind the current turn). Treat it as delivered; this
			// interrupt degrades to "seen after the current turn completes".
			return runtime.ModeFollowup, nil
		default:
			return applied, nil
		}
	}

	code := deliveryErrorCode(err)
	if idleSteerUnsupportedCode(code) {
		// UNSUPPORTED_MODE means there is no steerable turn (Codex idle). Only
		// treat it as a busy rejection when the runtime supervisor explicitly
		// reports an active turn; otherwise fall back to followup without
		// issuing a cancel against an idle agent.
		if !confirmedActive {
			active, known := a.deliveryRuntimeHasActiveTurn(agentID)
			if !known || !active {
				return a.interruptFallbackFollowup(ctx, agentID, text, requestID, seq, state)
			}
		}
	}
	if steerRejectedCode(code) || idleSteerUnsupportedCode(code) {
		// Message was NOT accepted. Cancel only the exact turn that rejected
		// the steer; if the runtime cannot reliably identify/cancel it, do not
		// cancel at all and deliver the followup directly.
		if _, canCancel, cerr := a.cancelTurnForInterruptExpected(ctx, agentID, expectedTurnID); cerr != nil {
			return "", cerr
		} else if !canCancel && hasExpectedTurn {
			// hasExpectedTurn is false when the runtime has no reliable turn
			// identity; canCancel=false only if the runtime lacks CancelTurn.
		}
		return a.interruptFallbackFollowup(ctx, agentID, text, requestID, seq, state)
	}
	// Transport/backpressure/unknown errors keep the normal retry/classification
	// semantics unchanged.
	return "", err
}

func (a *App) interruptFallbackFollowup(ctx context.Context, agentID, text, requestID string, seq int64, state *interruptSendState) (runtime.Mode, error) {
	fallbackID := interruptFallbackRequestID(requestID)
	if state != nil {
		state.fallback = true
		state.fallbackRequestID = fallbackID
	}
	res, err := a.sendDeliverySeqModeResult(ctx, agentID, text, fallbackID, seq, runtime.ModeFollowup)
	if err != nil {
		return "", err
	}
	return normalizeInterruptApplied(res.Applied, runtime.ModeFollowup), nil
}
