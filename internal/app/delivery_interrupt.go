package app

import (
	"context"
	"encoding/json"
	"fmt"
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
// steer attempt was rejected/degraded and we deliberately switched to the
// followup fallback, later retry attempts must keep sending that followup (same
// fallback requestId) instead of issuing another steer/cancel against a turn
// the Hub may already have interrupted. acceptedFollowup covers the case where
// the runtime accepted a followup queued behind an active turn and Cancel
// failed: retries only re-issue Cancel and never resend the accepted message.
type interruptSendState struct {
	fallback          bool
	fallbackRequestID string
	replaySteer       bool
	acceptedFollowup  bool
	// acceptedTurnToken is the turn signature observed when the accepted
	// followup's cancel first failed. Retries cancel only while the turn is
	// unchanged; if it ended or a newer turn started, the followup is already
	// delivered/running and must not be cancelled.
	acceptedTurnToken string
}

// interruptTurnTrack is the in-process event-derived turn epoch appended to
// the runtime active-turn signal for signature comparison.
type interruptTurnTrack struct {
	seq    uint64
	active bool
	token  string
}

func interruptRowAcceptedFollowup(row shared.Delivery) bool {
	return strings.EqualFold(strings.TrimSpace(row.RequestedMode), string(runtime.ModeSteer)) &&
		strings.EqualFold(strings.TrimSpace(row.AppliedMode), string(runtime.ModeFollowup))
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

func (a *App) markInterruptAcceptedFollowup(deliveryID string) {
	a.markInterruptAcceptedFollowupTurn(deliveryID, "")
}

func (a *App) markInterruptAcceptedFollowupTurn(deliveryID, turnToken string) {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return
	}
	a.interruptAcceptedMu.Lock()
	if a.interruptAccepted == nil {
		a.interruptAccepted = map[string]string{}
	}
	a.interruptAccepted[deliveryID] = strings.TrimSpace(turnToken)
	a.interruptAcceptedMu.Unlock()
}

func (a *App) interruptAcceptedFollowupTurn(deliveryID string) (string, bool) {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return "", false
	}
	a.interruptAcceptedMu.Lock()
	defer a.interruptAcceptedMu.Unlock()
	token, ok := a.interruptAccepted[deliveryID]
	return token, ok
}

func (a *App) isInterruptAcceptedFollowup(deliveryID string) bool {
	_, ok := a.interruptAcceptedFollowupTurn(deliveryID)
	return ok
}

func (a *App) clearInterruptAcceptedFollowup(deliveryID string) {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return
	}
	a.interruptAcceptedMu.Lock()
	delete(a.interruptAccepted, deliveryID)
	a.interruptAcceptedMu.Unlock()
}

// trackInterruptTurn updates the app-local turn epoch from normalized runtime
// events (covers in-process runtimes and node-forwarded event frames).
func (a *App) trackInterruptTurn(ev runtime.Event) {
	if ev.AgentID == "" {
		return
	}
	a.turnTrackMu.Lock()
	defer a.turnTrackMu.Unlock()
	if a.turnTracks == nil {
		a.turnTracks = map[string]interruptTurnTrack{}
	}
	ts := a.turnTracks[ev.AgentID]
	switch ev.Type {
	case runtime.EventTurnStarted:
		ts.seq++
		ts.active = true
		ts.token = strings.TrimSpace(ev.TurnToken)
		if ts.token == "" {
			ts.token = strings.TrimSpace(ev.TurnID)
		}
		if ts.token == "" {
			ts.token = fmt.Sprintf("turn-%d", ts.seq)
		}
	case runtime.EventTurnFinished, runtime.EventFatal, runtime.EventReady:
		ts.seq++
		ts.active = false
		ts.token = ""
	case runtime.EventStatus:
		if isWorkingRuntimeStatus(ev.Status) {
			if !ts.active {
				ts.seq++
				ts.active = true
				if strings.TrimSpace(ev.TurnToken) != "" {
					ts.token = strings.TrimSpace(ev.TurnToken)
				} else {
					ts.token = fmt.Sprintf("status-turn-%d", ts.seq)
				}
			}
		} else {
			switch strings.ToLower(strings.TrimSpace(ev.Status)) {
			case shared.AgentIdle, shared.AgentError, shared.AgentStalled, shared.AgentStopped,
				"ready", "offline", "disconnected", "sleeping":
				if ts.active || ts.seq == 0 {
					ts.seq++
					ts.active = false
					ts.token = ""
				}
			}
		}
	}
	a.turnTracks[ev.AgentID] = ts
}

// interruptTurnSignature returns a comparable signature of the recipient's
// current turn plus the node turn token (when available). A changed signature
// means the turn that accepted the followup ended or was replaced.
func (a *App) interruptTurnSignature(ctx context.Context, agentID string) (sig, nodeToken string, active, known bool) {
	if a.nodeExecution && a.broker != nil {
		if p, ok := a.broker.agentProjection(agentID); ok {
			if p.TurnActive != nil {
				active = *p.TurnActive
				known = true
			}
			nodeToken = strings.TrimSpace(p.TurnToken)
			sig = fmt.Sprintf("node:active=%t", active)
			if nodeToken != "" {
				sig += ":turn=" + nodeToken
			} else {
				sig += fmt.Sprintf(":seq=%d", p.TurnSeq)
			}
			return sig, nodeToken, active, known
		}
	}
	active, known = a.deliveryRuntimeHasActiveTurn(agentID)
	if !known {
		active, known = a.deliveryAgentActivity(ctx, agentID)
	}
	a.turnTrackMu.Lock()
	ts := a.turnTracks[agentID]
	a.turnTrackMu.Unlock()
	sig = fmt.Sprintf("local:seq=%d:active=%t", ts.seq, active)
	if ts.token != "" {
		sig += ":turn=" + ts.token
	}
	return sig, "", active, known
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
//   - applied=followup with idle degradation metadata (degraded / reason) or
//     without an authoritative active turn: the accepted followup is already
//     running (or unknown/queued), so treat it as delivered and NEVER Cancel;
//   - applied=followup only when the runtime confirms an independent active turn
//     AND did not report idle degradation: the accepted followup is queued behind
//     that turn; Cancel it so the queued followup runs. If Cancel fails, keep the
//     accepted followup and retry only Cancel (never resend);
//   - busy steer rejected: cancel the active turn, then resend the same text as
//     followup with a fresh deterministic requestId;
//   - any cancel error is returned unchanged so the existing retry/failure
//     classification applies and the row is never marked applied.
func (a *App) sendInterruptAttempt(ctx context.Context, agentID, text, requestID string, seq int64, state *interruptSendState) (runtime.Mode, error) {
	if state != nil && state.acceptedFollowup {
		sig, nodeToken, active, _ := a.interruptTurnSignature(ctx, agentID)
		if state.acceptedTurnToken == "" {
			// The original turn identity is unknown (for example after a Hub
			// restart): never issue an unbound cancel that could kill a newer
			// turn. The accepted followup is recorded with its real mode.
			return runtime.ModeFollowup, nil
		}
		if !active || sig != state.acceptedTurnToken {
			// The original turn ended or a queued followup already started a
			// new turn: do not cancel; the delivery is accepted/delivered.
			return runtime.ModeFollowup, nil
		}
		if cerr := a.cancelForInterruptBound(ctx, agentID, nodeToken); cerr != nil {
			return "", cerr
		}
		return runtime.ModeFollowup, nil
	}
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

	res, err := a.sendDeliverySeqModeResult(ctx, agentID, text, requestID, seq, runtime.ModeSteer)
	if err == nil {
		applied := normalizeInterruptApplied(res.Applied, runtime.ModeSteer)
		switch applied {
		case runtime.ModeSteer:
			return runtime.ModeSteer, nil
		case runtime.ModeFollowup:
			idleDegraded := res.Degraded || strings.TrimSpace(res.DegradeReason) != ""
			if !confirmedActive || idleDegraded {
				// The runtime reported an idle degradation (Claude/OpenCode/Pi/
				// DSH when no turn was running) or we could not confirm an
				// independent active turn. The followup either already started
				// a new turn or its queue status is unknown: cancelling could
				// kill the just-started turn, so accept it as delivered.
				return runtime.ModeFollowup, nil
			}
			// Confirmed independent active turn + non-degraded accepted
			// followup means the message is queued behind that turn. Cancel
			// bound to that turn so the queued followup runs; adapters
			// preserve their queue on cancel (Claude/OpenCode local queue, DSH
			// keepInbox), so do not resend.
			sig, nodeToken, _, _ := a.interruptTurnSignature(ctx, agentID)
			if state != nil {
				state.acceptedTurnToken = sig
			}
			if cerr := a.cancelForInterruptBound(ctx, agentID, nodeToken); cerr != nil {
				if state != nil {
					state.acceptedFollowup = true
				}
				a.markInterruptAcceptedFollowupTurn(requestID, sig)
				return "", cerr
			}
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
		if cerr := a.cancelForInterrupt(ctx, agentID); cerr != nil {
			return "", cerr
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

func (a *App) cancelForInterrupt(ctx context.Context, agentID string) error {
	return a.cancelForInterruptBound(ctx, agentID, "")
}

func (a *App) cancelForInterruptBound(ctx context.Context, agentID, expectedTurnToken string) error {
	if a.runtime == nil {
		return nil
	}
	var err error
	if expectedTurnToken != "" {
		if bound, ok := a.runtime.(interface {
			CancelWithToken(context.Context, string, string) error
		}); ok {
			err = bound.CancelWithToken(ctx, agentID, expectedTurnToken)
		} else {
			err = a.runtime.Cancel(ctx, agentID)
		}
	} else {
		err = a.runtime.Cancel(ctx, agentID)
	}
	if err != nil {
		a.log.Warn("interrupt delivery cancel failed", "agentId", agentID, "error", err)
		return err
	}
	return nil
}
