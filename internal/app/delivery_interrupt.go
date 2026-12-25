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
// A delivery batch/row is an interrupt delivery when either:
//   - any message carries data.interrupt == true (the room_say interrupt flag),
//   - or the recipient is the CoS and the batch contains a Boss message posted
//     in the singleton Boss room (CoS Chat).
//
// Everything else stays the default followup path. All decisions are
// re-derived from the persisted messages on replay, so a transport retry never
// loses interrupt semantics.

const deliveryFollowupRequestSuffix = ":followup"

// interruptSendState survives retries of one sendWithRetry invocation: once a
// steer attempt was rejected/degraded and we deliberately switched to the
// followup fallback, later retry attempts must keep sending that followup (same
// fallback requestId) instead of issuing another steer/cancel against a turn
// the Hub may already have interrupted.
type interruptSendState struct {
	fallback          bool
	fallbackRequestID string
}

// deliveryIsInterrupt classifies one delivery batch (or replayed messages) for
// an agent. It intentionally uses only persisted message fields:
// Message.Data, Message.RoomID, Message.AuthorKind/AuthorID, and the store's
// BossRoom singleton.
func (a *App) deliveryIsInterrupt(ctx context.Context, agent shared.Agent, msgs []shared.Message) bool {
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		if messageDataInterrupt(m.Data) {
			return true
		}
	}
	if !strings.EqualFold(agent.Role, shared.RoleCoS) {
		return false
	}
	bossRoom, found, err := a.store.BossRoom(ctx)
	if err != nil || !found {
		return false
	}
	for _, m := range msgs {
		if m.RoomID != bossRoom.ID {
			continue
		}
		if strings.EqualFold(m.AuthorKind, shared.AuthorBoss) ||
			(m.AuthorKind == "" && m.AuthorID == shared.BossMemberID) {
			return true
		}
	}
	return false
}

// deliveryRowIsInterrupt preserves interrupt semantics across replay. A row
// persisted by the interrupt path records requested_mode=steer; older or
// externally-built rows are classified again from their message ids.
func (a *App) deliveryRowIsInterrupt(ctx context.Context, agent shared.Agent, row shared.Delivery, msgs []shared.Message) bool {
	if strings.EqualFold(strings.TrimSpace(row.RequestedMode), string(runtime.ModeSteer)) {
		return true
	}
	return a.deliveryIsInterrupt(ctx, agent, msgs)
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

// deliveryAgentBusy reports whether the recipient currently has an active turn
// to steer. The persisted agent status is the baseline (running / starting);
// when the injected runtime can report supervisor state (runtime.Manager), an
// explicitly idle driver overrides a stale running status, and an active driver
// turn overrides a stale idle status.
func (a *App) deliveryAgentBusy(ctx context.Context, agentID string) bool {
	busy := false
	if agent, found, err := a.store.GetAgent(ctx, agentID); err == nil && found {
		switch agent.Status {
		case shared.AgentRunning, shared.AgentStarting:
			busy = true
		}
	}
	if state, ok := a.deliveryRuntimeState(agentID); ok {
		switch state {
		case runtime.StateRunning:
			busy = true
		case runtime.StateIdle, runtime.StateReady:
			busy = false
		}
	}
	return busy
}

// deliveryRuntimeState returns the runtime supervisor state when the injected
// port exposes it (the real runtime.Manager does; node mode and the
// application fake do not).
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
// UNSUPPORTED / NO_ACTIVE_TURN). The Hub falls back to followup with a fresh
// requestId instead of treating this as a delivery failure.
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
//   - busy steer rejected: cancel the active turn, then resend the same text as
//     followup with a fresh requestId;
//   - busy steer accepted as followup (degraded/queued): cancel the current
//     turn so the accepted followup is not stuck behind it, and do not resend
//     because the runtimes that accept a queued steer-fallback preserve that
//     queue across cancel (Claude queue / OpenCode queue / DSH keepInbox);
//   - any cancel error is returned unchanged so the existing retry/failure
//     classification applies and the row is never marked applied.
func (a *App) sendInterruptAttempt(ctx context.Context, agentID, text, requestID string, seq int64, state *interruptSendState) (runtime.Mode, error) {
	if state != nil && state.fallback {
		applied, err := a.sendDeliverySeqMode(ctx, agentID, text, state.fallbackRequestID, seq, runtime.ModeFollowup)
		if err != nil {
			return "", err
		}
		return normalizeInterruptApplied(applied, runtime.ModeFollowup), nil
	}
	if !a.deliveryAgentBusy(ctx, agentID) {
		applied, err := a.sendDeliverySeqMode(ctx, agentID, text, requestID, seq, runtime.ModeFollowup)
		if err != nil {
			return "", err
		}
		return normalizeInterruptApplied(applied, runtime.ModeFollowup), nil
	}

	applied, err := a.sendDeliverySeqMode(ctx, agentID, text, requestID, seq, runtime.ModeSteer)
	if err == nil {
		switch applied {
		case runtime.ModeSteer:
			return runtime.ModeSteer, nil
		case runtime.ModeFollowup:
			// The runtime explicitly degraded steer to an accepted followup.
			// Interrupt the current turn and let the accepted followup run:
			// adapters that queue a degraded steer preserve the queue across
			// cancel, so resending would duplicate the message.
			if cerr := a.cancelForInterrupt(ctx, agentID); cerr != nil {
				return "", cerr
			}
			return runtime.ModeFollowup, nil
		default:
			return normalizeInterruptApplied(applied, runtime.ModeSteer), nil
		}
	}

	code := deliveryErrorCode(err)
	if idleSteerUnsupportedCode(code) {
		// UNSUPPORTED_MODE means there is no steerable turn (Codex idle). Only
		// treat it as a busy rejection if the runtime supervisor explicitly
		// reports an active turn; otherwise fall back to followup without
		// issuing a cancel against an idle agent.
		active, known := a.deliveryRuntimeHasActiveTurn(agentID)
		if !known || !active {
			return a.interruptFallbackFollowup(ctx, agentID, text, requestID, seq, state)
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
	applied, err := a.sendDeliverySeqMode(ctx, agentID, text, fallbackID, seq, runtime.ModeFollowup)
	if err != nil {
		return "", err
	}
	return normalizeInterruptApplied(applied, runtime.ModeFollowup), nil
}

func (a *App) cancelForInterrupt(ctx context.Context, agentID string) error {
	if a.runtime == nil {
		return nil
	}
	if err := a.runtime.Cancel(ctx, agentID); err != nil {
		a.log.Warn("interrupt delivery cancel failed", "agentId", agentID, "error", err)
		return err
	}
	return nil
}
