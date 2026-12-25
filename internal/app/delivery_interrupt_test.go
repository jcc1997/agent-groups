package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

func setTestAgentStatus(t *testing.T, env *appEnv, agentID, status string) {
	t.Helper()
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, status, "sess-"+agentID, nowString()); err != nil {
		t.Fatalf("set agent %s status %s: %v", agentID, status, err)
	}
}

func waitAppliedDeliveries(t *testing.T, env *appEnv, agentID string, n int) []shared.Delivery {
	t.Helper()
	var out []shared.Delivery
	waitUntil(t, "applied deliveries for "+agentID, func() bool {
		rows := m65RowsOf(env, agentID, shared.DeliveryApplied)
		if len(rows) >= n {
			out = rows
			return true
		}
		return false
	})
	return out
}

func waitPendingDeliveryError(t *testing.T, env *appEnv, agentID, substr string) shared.Delivery {
	t.Helper()
	var found shared.Delivery
	waitUntil(t, "pending delivery error containing "+substr, func() bool {
		rows := m65RowsOf(env, agentID, shared.DeliveryPending)
		for _, r := range rows {
			if strings.Contains(r.LastError, substr) {
				found = r
				return true
			}
		}
		return false
	})
	return found
}

func interruptRoomSay(t *testing.T, env *appEnv, authorID, roomID, text string) {
	t.Helper()
	if _, toolErr := env.callTool(authorID, "room_say", map[string]any{
		"roomId":    roomID,
		"interrupt": true,
		"messages": []map[string]any{{
			"content": []any{text},
		}},
	}); toolErr != nil {
		t.Fatalf("room_say interrupt: %v", toolErr)
	}
}

func TestInterruptDeliveryDataFlagSteersBusyCoSToLeader(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)

	interruptRoomSay(t, env, cosID, leaderRoom, "stop and change direction")

	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeSteer {
		t.Fatalf("interrupt send = %+v, want one mode=steer", sends)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("accepted steer must not cancel, cancels=%d", env.rt.cancelCountFor(leaderID))
	}
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeSteer) {
		t.Fatalf("applied row = requested %q applied %q, want steer/steer", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if !strings.Contains(rows[0].MessageIDs, "msg") {
		t.Fatalf("row message ids = %q", rows[0].MessageIDs)
	}
}

func TestInterruptDeliveryDataFlagSteersBusyLeaderToNiuma(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Leader A")
	created, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "Niuma A", Runtime: shared.RuntimeFake, Prompt: "work",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID, officeRoom := created.Agent.ID, created.RoomID
	setTestAgentStatus(t, env, niumaID, shared.AgentRunning)
	env.rt.setActiveTurn(niumaID, true, true)

	interruptRoomSay(t, env, leaderID, officeRoom, "stop that subtask")

	sends := env.waitSends(niumaID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeSteer {
		t.Fatalf("niuma interrupt send = %+v, want one mode=steer", sends)
	}
	rows := waitAppliedDeliveries(t, env, niumaID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeSteer) {
		t.Fatalf("niuma applied row = requested %q applied %q, want steer/steer", rows[0].RequestedMode, rows[0].AppliedMode)
	}
}

func TestInterruptDeliveryNormalMessageStaysFollowup(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning) // busy but not an interrupt delivery

	if _, err := env.bossText(roomID, "normal message", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeFollowup {
		t.Fatalf("normal send = %+v, want mode=followup", sends)
	}
	if _, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("plain boss message"),
	}); err != nil {
		t.Fatalf("plain boss message: %v", err)
	}
	sends = env.waitSends(leaderID, 2)
	if sends[1].mode != runtime.ModeFollowup {
		t.Fatalf("interrupt=false send = %+v, want mode=followup", sends[1])
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("normal messages must not cancel, cancels=%d", env.rt.cancelCountFor(leaderID))
	}
	for _, row := range waitAppliedDeliveries(t, env, leaderID, 2) {
		if row.RequestedMode != string(runtime.ModeFollowup) || row.AppliedMode != string(runtime.ModeFollowup) {
			t.Fatalf("normal row = requested %q applied %q, want followup/followup", row.RequestedMode, row.AppliedMode)
		}
	}
}

func TestInterruptDeliveryBossToCoSBusySteersIdleFollowupNoCancel(t *testing.T) {
	t.Run("busy steers and keeps both consecutive messages", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, bossRoom := env.seedCoS()
		setTestAgentStatus(t, env, cosID, shared.AgentRunning)

		if _, err := env.bossText(bossRoom, "first boss stop", ""); err != nil {
			t.Fatalf("boss text 1: %v", err)
		}
		if _, err := env.bossText(bossRoom, "second boss stop", ""); err != nil {
			t.Fatalf("boss text 2: %v", err)
		}
		waitUntil(t, "both boss messages sent once each", func() bool {
			all := strings.Join(sendTexts(env.rt.sendsFor(cosID)), "\n")
			return strings.Count(all, "first boss stop") == 1 && strings.Count(all, "second boss stop") == 1
		})
		sends := env.rt.sendsFor(cosID)
		for _, s := range sends {
			if s.mode != runtime.ModeSteer {
				t.Fatalf("boss->busy cos send = %+v, want mode=steer", s)
			}
		}
		if env.rt.cancelCountFor(cosID) != 0 {
			t.Fatalf("accepted steer must not cancel, cancels=%d", env.rt.cancelCountFor(cosID))
		}
	})

	t.Run("idle uses followup without cancel", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, bossRoom := env.seedCoS()
		setTestAgentStatus(t, env, cosID, shared.AgentIdle)

		if _, err := env.bossText(bossRoom, "hello while idle", ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
		sends := env.waitSends(cosID, 1)
		if len(sends) != 1 || sends[0].mode != runtime.ModeFollowup {
			t.Fatalf("boss->idle cos send = %+v, want mode=followup", sends)
		}
		if env.rt.cancelCountFor(cosID) != 0 {
			t.Fatalf("idle interrupt must not cancel, cancels=%d", env.rt.cancelCountFor(cosID))
		}
		rows := waitAppliedDeliveries(t, env, cosID, 1)
		if rows[0].RequestedMode != string(runtime.ModeFollowup) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
			t.Fatalf("idle row = requested %q applied %q, want followup/followup", rows[0].RequestedMode, rows[0].AppliedMode)
		}
	})
}

func sendTexts(sends []fakeSend) []string {
	out := make([]string, 0, len(sends))
	for _, s := range sends {
		out = append(out, s.text)
	}
	return out
}

func TestInterruptDeliveryBusySteerRejectedCancelsAndResendsFollowup(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.rt.setActiveTurn(leaderID, true, true)

	var calls []fakeSend
	env.rt.setSendHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool) {
		calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
		if mode == runtime.ModeSteer {
			return "", shared.NewError("STEER_REJECTED", "turn/steer rejected"), true
		}
		return "", nil, false // fall through to the default successful followup send
	})

	interruptRoomSay(t, env, cosID, leaderRoom, "stop now")

	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeFollowup || !strings.Contains(sends[0].text, "stop now") {
		t.Fatalf("fallback sends = %+v, want one followup containing text", sends)
	}
	if len(calls) != 2 || calls[0].mode != runtime.ModeSteer || calls[1].mode != runtime.ModeFollowup {
		t.Fatalf("send calls = %+v, want steer then followup", calls)
	}
	if calls[0].requestID == "" || calls[1].requestID == calls[0].requestID {
		t.Fatalf("fallback requestId %q must be new (steer requestId %q)", calls[1].requestID, calls[0].requestID)
	}
	if env.rt.cancelCountFor(leaderID) != 1 {
		t.Fatalf("cancel calls = %d, want 1", env.rt.cancelCountFor(leaderID))
	}
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
}

func TestInterruptDeliveryStartingStatusIsNotBusyWithoutActiveTurn(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentStarting)

	interruptRoomSay(t, env, cosID, leaderRoom, "starting is not busy")

	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeFollowup {
		t.Fatalf("starting agent interrupt send = %+v, want followup", sends)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("starting does not confirm active turn; must not cancel")
	}
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeFollowup) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("starting row = requested %q applied %q, want followup/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
}

func TestInterruptDeliveryIdleDegradedFollowupAcceptedWithoutCancel(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	// Stale busy status: Hub attempts steer, but the runtime reports an idle
	// degradation that already started a followup turn. It must NOT be cancelled.
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)

	var calls []fakeSend
	env.rt.setSendResultHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool) {
		calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
		if mode == runtime.ModeSteer {
			return runtime.DeliveryResult{Applied: runtime.ModeFollowup, Degraded: true, DegradeReason: "agent-idle"}, nil, true
		}
		return runtime.DeliveryResult{}, nil, false
	})

	interruptRoomSay(t, env, cosID, leaderRoom, "idle degrade started turn")

	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("idle degradation must not cancel the newly started turn, cancels=%d", env.rt.cancelCountFor(leaderID))
	}
	if len(calls) != 1 || calls[0].mode != runtime.ModeSteer {
		t.Fatalf("send calls = %+v, want only the degraded steer (no duplicate resend)", calls)
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("unexpected followup resend after idle degradation: %+v", sends)
	}
}

func TestInterruptDeliveryBusyQueuedFollowupAcceptedWithoutCancel(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	// Authoritative active turn: the accepted followup is queued behind it.
	env.rt.setActiveTurn(leaderID, true, true)

	var calls []fakeSend
	env.rt.setSendResultHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool) {
		calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
		if mode == runtime.ModeSteer {
			return runtime.DeliveryResult{Applied: runtime.ModeFollowup}, nil, true
		}
		return runtime.DeliveryResult{}, nil, false
	})

	interruptRoomSay(t, env, cosID, leaderRoom, "busy queued followup")

	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("cancel calls = %d, want 0 (accepted followup is delivered, not cancelled)", env.rt.cancelCountFor(leaderID))
	}
	if len(calls) != 1 || calls[0].mode != runtime.ModeSteer {
		t.Fatalf("send calls = %+v, want only the accepted steer (no cancel, no resend)", calls)
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("unexpected followup resend after accepted queued delivery: %+v", sends)
	}
}

func TestInterruptDeliveryAcceptedFollowupIgnoresCancelErrorAndDelivers(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryRetryMax = 2
		d.DeliveryRetryBackoff = 0
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.rt.setActiveTurn(leaderID, true, true)
	env.rt.setCancelErr(shared.NewError("CANCEL_FAILED", "cancel did not complete"))

	var calls []fakeSend
	env.rt.setSendResultHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool) {
		calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
		if mode == runtime.ModeSteer {
			return runtime.DeliveryResult{Applied: runtime.ModeFollowup}, nil, true
		}
		return runtime.DeliveryResult{}, nil, false
	})

	interruptRoomSay(t, env, cosID, leaderRoom, "accepted followup ignores cancel")

	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("applied row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if len(calls) != 1 || calls[0].mode != runtime.ModeSteer {
		t.Fatalf("send calls = %+v, want single accepted steer", calls)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("cancel calls = %d, want 0 for accepted followup", env.rt.cancelCountFor(leaderID))
	}
}

func TestInterruptDeliveryIdleSteerUnsupportedFallsBackFollowup(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning) // stale busy status: driver reports no active turn

	var calls []fakeSend
	env.rt.setSendHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool) {
		calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
		if mode == runtime.ModeSteer {
			return "", shared.NewError("UNSUPPORTED_MODE", "turn/steer requires an active turn"), true
		}
		return "", nil, false
	})

	interruptRoomSay(t, env, cosID, leaderRoom, "codex idle steer")

	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeFollowup {
		t.Fatalf("fallback sends = %+v, want one followup", sends)
	}
	if len(calls) != 2 || calls[0].mode != runtime.ModeSteer || calls[1].mode != runtime.ModeFollowup {
		t.Fatalf("send calls = %+v, want steer(unsupported) then followup", calls)
	}
	if calls[1].requestID == calls[0].requestID {
		t.Fatalf("idle fallback must use a new requestId, both %q", calls[1].requestID)
	}
	if env.rt.cancelCountFor(leaderID) != 0 {
		t.Fatalf("idle steer fallback must not cancel, cancels=%d", env.rt.cancelCountFor(leaderID))
	}
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("applied mode = %q, want followup", rows[0].AppliedMode)
	}
}

func TestInterruptDeliveryCancelFailureKeepsRowPendingWithError(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 0
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.rt.setActiveTurn(leaderID, true, true)

	env.rt.setSendHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool) {
		if mode == runtime.ModeSteer {
			return "", shared.NewError("STEER_REJECTED", "turn/steer rejected"), true
		}
		return "", nil, false
	})
	env.rt.setCancelErr(shared.NewError("CANCEL_FAILED", "cancel did not complete"))

	interruptRoomSay(t, env, cosID, leaderRoom, "stop but cancel fails")

	row := waitPendingDeliveryError(t, env, leaderID, "cancel did not complete")
	if row.AppliedMode != "" {
		t.Fatalf("cancel failure applied mode = %q, want empty", row.AppliedMode)
	}
	if row.RequestedMode != string(runtime.ModeSteer) {
		t.Fatalf("requested mode = %q, want steer", row.RequestedMode)
	}
	if env.rt.cancelCountFor(leaderID) < 1 {
		t.Fatalf("cancel was never attempted")
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("cancel failure must not resend as success, sends=%+v", sends)
	}
}

func TestInterruptDeliveryReplayPreservesSteerAndRequestID(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryRetryBackoff = 0
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	ctx := context.Background()
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)

	failedOnce := false
	env.rt.setSendHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool) {
		if !failedOnce && mode == runtime.ModeSteer {
			failedOnce = true
			return "", shared.NewError("QUEUE_FULL", "transient queue full"), true
		}
		return "", nil, false
	})
	interruptRoomSay(t, env, cosID, leaderRoom, "replay interrupt")
	row := waitPendingDeliveryError(t, env, leaderID, "QUEUE_FULL")
	if row.RequestedMode != string(runtime.ModeSteer) {
		t.Fatalf("pending requested mode = %q, want steer", row.RequestedMode)
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("transient steer failure should not record a successful send: %+v", sends)
	}

	unlock := env.app.lockAgentDelivery(leaderID)
	outcome := env.app.processReplayRowLocked(ctx, row, 0)
	unlock()
	if outcome != replayApplied {
		t.Fatalf("replay outcome = %v, want replayApplied", outcome)
	}
	sends := env.rt.sendsFor(leaderID)
	if len(sends) != 1 || sends[0].mode != runtime.ModeSteer || sends[0].requestID != row.ID {
		t.Fatalf("replay send = %+v, want one steer with requestId=%s", sends, row.ID)
	}
	if !strings.Contains(sends[0].text, "replay interrupt") {
		t.Fatalf("replay text = %q", sends[0].text)
	}
	applied := m65RowsOf(env, leaderID, shared.DeliveryApplied)
	if len(applied) != 1 || applied[0].AppliedMode != string(runtime.ModeSteer) || applied[0].RequestedMode != string(runtime.ModeSteer) {
		t.Fatalf("applied rows after replay = %+v", applied)
	}
	// Replaying pending rows again must not send a second turn.
	unlock = env.app.lockAgentDelivery(leaderID)
	remaining := env.app.replayPendingForAgentLocked(ctx, leaderID)
	unlock()
	if remaining {
		t.Fatalf("pending rows remain after replay")
	}
	if got := len(env.rt.sendsFor(leaderID)); got != 1 {
		t.Fatalf("replay sent again: sends=%d, want 1", got)
	}
}

func TestInterruptDeliveryReplayClassifiesFromMessageDataWhenRowSaysFollowup(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = time.Hour
	})
	ctx := context.Background()
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)

	msg := shared.Message{
		ID: "msg_raw_interrupt", RoomID: leaderRoom, Seq: 1,
		AuthorID: cosID, AuthorKind: shared.AuthorCoS,
		Content: shared.TextContent("raw interrupt flag"), Kind: shared.MessageText,
		Data: json.RawMessage(`{"interrupt":true}`), CreatedAt: nowString(),
	}
	if err := env.store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("insert raw message: %v", err)
	}
	ids, _ := json.Marshal([]string{msg.ID})
	row, err := env.store.InsertDeliveryWithSeq(ctx, shared.Delivery{
		ID: "dlv_raw_interrupt", AgentID: leaderID, RoomID: leaderRoom,
		MessageIDs: string(ids), RequestedMode: string(runtime.ModeFollowup),
		Status: shared.DeliveryPending, CreatedAt: nowString(),
	})
	if err != nil {
		t.Fatalf("insert raw delivery: %v", err)
	}
	unlock := env.app.lockAgentDelivery(leaderID)
	outcome := env.app.processReplayRowLocked(ctx, row, 0)
	unlock()
	if outcome != replayApplied {
		t.Fatalf("replay outcome = %v, want replayApplied", outcome)
	}
	sends := env.rt.sendsFor(leaderID)
	if len(sends) != 1 || sends[0].mode != runtime.ModeSteer || sends[0].requestID != "dlv_raw_interrupt" {
		t.Fatalf("replayed raw interrupt send = %+v, want steer with row requestId", sends)
	}
	rowAfter, found, gerr := env.store.GetDelivery(ctx, "dlv_raw_interrupt")
	if gerr != nil || !found || rowAfter.AppliedMode != string(runtime.ModeSteer) || rowAfter.RequestedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row after raw replay = %+v found=%v err=%v", rowAfter, found, gerr)
	}
}

func TestInterruptDeliveryNodeModePassesMode(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-interrupt", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID)
	snap.TurnActive = boolPtrFlag(true)
	snap.TurnToken = "turn-node-reject"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	interruptRoomSay(t, env, cosID, roomID, "node interrupt")
	frame := conn.waitFor(t, nodewire.TypeAgentDeliver, 1)
	var deliver nodewire.AgentDeliver
	if err := json.Unmarshal(frame.Payload, &deliver); err != nil {
		t.Fatalf("decode deliver: %v", err)
	}
	if deliver.Mode != string(runtime.ModeSteer) {
		t.Fatalf("wire deliver mode = %q, want steer", deliver.Mode)
	}
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeSteer) {
		t.Fatalf("node applied row = requested %q applied %q, want steer/steer", rows[0].RequestedMode, rows[0].AppliedMode)
	}

	// A normal message still travels as followup in node mode.
	setTestAgentStatus(t, env, leaderID, shared.AgentIdle)
	if _, err := env.bossText(roomID, "node normal", ""); err != nil {
		t.Fatalf("boss normal message: %v", err)
	}
	frame = conn.waitFor(t, nodewire.TypeAgentDeliver, 2)
	if err := json.Unmarshal(frame.Payload, &deliver); err != nil {
		t.Fatalf("decode normal deliver: %v", err)
	}
	if deliver.Mode != string(runtime.ModeFollowup) {
		t.Fatalf("normal wire deliver mode = %q, want followup", deliver.Mode)
	}
	waitAppliedDeliveries(t, env, leaderID, 2)
}

func TestInterruptDeliveryNodeModeRejectedSteerCancelsAndResendsFollowup(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-interrupt-reject", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID)
	snap.TurnActive = boolPtrFlag(true)
	snap.TurnToken = "turn-node-reject"
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

	conn.mu.Lock()
	conn.onSend = func(frame nodewire.Frame) {
		var ack nodewire.Ack
		if frame.Type == nodewire.TypeAgentDeliver {
			var deliver nodewire.AgentDeliver
			_ = json.Unmarshal(frame.Payload, &deliver)
			if deliver.Mode == string(runtime.ModeSteer) {
				ack = nodewire.Ack{CommandID: frame.ID, ErrorCode: "STEER_REJECTED", Error: "steer rejected"}
			} else {
				ack = nodewire.Ack{CommandID: frame.ID, DeliveryID: deliver.DeliveryID, AppliedMode: deliver.Mode}
			}
		} else {
			var ok bool
			ack, ok = autoAckNodeReply(frame)
			if !ok {
				return
			}
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	conn.mu.Unlock()

	interruptRoomSay(t, env, cosID, roomID, "node stop and retry")
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("node rejected-steer row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if cancels := conn.framesOfType(nodewire.TypeAgentCancel); len(cancels) != 1 {
		t.Fatalf("node cancel frames = %d, want 1", len(cancels))
	}
	delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
	if len(delivers) != 2 {
		t.Fatalf("node deliver frames = %d, want steer then followup", len(delivers))
	}
	wantModes := []string{string(runtime.ModeSteer), string(runtime.ModeFollowup)}
	for i, frame := range delivers {
		var deliver nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &deliver); err != nil {
			t.Fatalf("decode deliver %d: %v", i, err)
		}
		if deliver.Mode != wantModes[i] || !strings.Contains(deliver.Text, "node stop and retry") {
			t.Fatalf("deliver %d = mode %q text %q, want mode %q", i, deliver.Mode, deliver.Text, wantModes[i])
		}
	}
}

func TestInterruptDeliveryAuthorizationCombinations(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, bossRoom := env.seedCoS()
	created, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "Niuma A", Runtime: shared.RuntimeFake, Prompt: "work",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID, officeRoom := created.Agent.ID, created.RoomID
	// Make CoS a member of the office too so the negative checks exercise
	// role/room-kind validation rather than only membership.
	if err := env.store.AddRoomMember(ctx, shared.RoomMember{
		ID: "mbr_neg_cos_office", RoomID: officeRoom, AgentID: cosID, Role: shared.RoleCoS,
		DisplayName: "CoS", JoinedAt: nowString(),
	}); err != nil {
		t.Fatalf("add cos to office: %v", err)
	}
	leader := env.agent(leaderID)
	cos := env.agent(cosID)
	niuma := env.agent(niumaID)
	mk := func(roomID, authorID, authorKind, data string) shared.Message {
		m := shared.Message{
			ID: "msg_auth", RoomID: roomID, Seq: 1,
			AuthorID: authorID, AuthorKind: authorKind,
			Content: shared.TextContent("auth check"), Kind: shared.MessageText, CreatedAt: nowString(),
		}
		if data != "" {
			m.Data = json.RawMessage(data)
		}
		return m
	}
	flag := `{"interrupt":true}`
	cases := []struct {
		name string
		to   shared.Agent
		msg  shared.Message
		want bool
	}{
		{"cos to leader in leader room with flag", leader, mk(leaderRoom, cosID, shared.AuthorCoS, flag), true},
		{"cos to leader in leader room without flag", leader, mk(leaderRoom, cosID, shared.AuthorCoS, ""), false},
		{"leader to niuma in office with flag", niuma, mk(officeRoom, leaderID, shared.AuthorLeader, flag), true},
		{"leader to niuma in office without flag", niuma, mk(officeRoom, leaderID, shared.AuthorLeader, ""), false},
		{"boss to cos in boss room without flag", cos, mk(bossRoom, shared.BossMemberID, shared.AuthorBoss, ""), true},
		{"forged niuma to leader in office with flag", leader, mk(officeRoom, niumaID, shared.AuthorNiuma, flag), false},
		{"leader to cos in office with flag", cos, mk(officeRoom, leaderID, shared.AuthorLeader, flag), false},
		{"cos to leader in office with flag", leader, mk(officeRoom, cosID, shared.AuthorCoS, flag), false},
		{"boss to cos outside boss room with flag", cos, mk(leaderRoom, shared.BossMemberID, shared.AuthorBoss, flag), false},
		{"boss to leader outside boss room with flag", leader, mk(leaderRoom, shared.BossMemberID, shared.AuthorBoss, flag), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := env.app.deliveryIsInterrupt(ctx, tc.to, []shared.Message{tc.msg})
			if got != tc.want {
				t.Fatalf("deliveryIsInterrupt = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInterruptDeliveryForgedAndNonBossRoomMessagesStayFollowup(t *testing.T) {
	t.Run("niuma forged interrupt to leader", func(t *testing.T) {
		env := newAppEnv(t)
		ctx := context.Background()
		leaderID, _, _ := env.createLeader("Leader A")
		created, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
			Name: "Niuma A", Runtime: shared.RuntimeFake, Prompt: "work",
		}, shared.BossMemberID)
		if err != nil {
			t.Fatalf("create niuma: %v", err)
		}
		setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
		// New room_say rejects interrupt from Niuma in an office room (only
		// Leader -> Niuma is allowed there), and rejects nested data.interrupt.
		if _, toolErr := env.callTool(created.Agent.ID, "room_say", map[string]any{
			"roomId":    created.RoomID,
			"interrupt": true,
			"messages":  []map[string]any{{"content": []any{"forged niuma interrupt"}}},
		}); toolErr == nil {
			t.Fatalf("forged niuma interrupt was accepted, want BAD_ARG")
		}
		if _, toolErr := env.callTool(created.Agent.ID, "room_say", map[string]any{
			"roomId":   created.RoomID,
			"messages": []map[string]any{{"content": []any{"forged niuma data"}, "data": map[string]any{"interrupt": true}}},
		}); toolErr == nil {
			t.Fatalf("forged nested data.interrupt was accepted, want BAD_ARG")
		}
		if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
			t.Fatalf("forged niuma interrupt leaked sends = %+v", sends)
		}
		if env.rt.cancelCountFor(leaderID) != 0 {
			t.Fatalf("forged interrupt must not cancel, cancels=%d", env.rt.cancelCountFor(leaderID))
		}
	})

	t.Run("boss http interrupt data rejected", func(t *testing.T) {
		env := newAppEnv(t)
		ctx := context.Background()
		leaderID, _, leaderRoom := env.createLeader("Leader A")
		setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
		// Boss HTTP messages may not carry data.interrupt (only room_say's
		// top-level interrupt parameter can mark an interrupt).
		if _, err := env.app.BossSendMessage(ctx, leaderRoom, shared.BossMessageInput{
			Kind: shared.MessageText, Content: shared.TextContent("boss flag outside boss room"),
			Data: json.RawMessage(`{"interrupt":true}`),
		}); err == nil {
			t.Fatalf("boss data.interrupt was accepted, want BAD_ARG")
		}
		if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
			t.Fatalf("rejected boss message leaked sends = %+v", sends)
		}
		if env.rt.cancelCountFor(leaderID) != 0 {
			t.Fatalf("rejected boss message must not cancel")
		}
	})
}

func TestInterruptDeliveryNodeModeTurnActiveSemantics(t *testing.T) {
	t.Run("stale busy db with node idle uses followup", func(t *testing.T) {
		env := newNodeModeEnv(t)
		conn := &fakeNodeConn{}
		node := addTestNode(t, env, "node-stale-idle", `{"runtimes":[{"id":"fake"}]}`, conn)
		env.app.SetLocalNodeID(node.ID)
		leaderID, roomID := m64CreateLeader(t, env)
		cosID, _ := env.seedCoS()
		setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
		snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID)
		snap.TurnActive = boolPtrFlag(false)
		env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

		interruptRoomSay(t, env, cosID, roomID, "stale db busy but node idle")
		waitAppliedDeliveries(t, env, leaderID, 1)
		delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
		if len(delivers) != 1 {
			t.Fatalf("deliver frames = %d, want 1", len(delivers))
		}
		var deliver nodewire.AgentDeliver
		if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil {
			t.Fatalf("decode deliver: %v", err)
		}
		if deliver.Mode != string(runtime.ModeFollowup) {
			t.Fatalf("wire mode = %q, want followup for node idle", deliver.Mode)
		}
		if cancels := conn.framesOfType(nodewire.TypeAgentCancel); len(cancels) != 0 {
			t.Fatalf("node idle must not cancel, cancels=%d", len(cancels))
		}
	})

	t.Run("old node without turnActive is unknown and uses followup", func(t *testing.T) {
		env := newNodeModeEnv(t)
		conn := &fakeNodeConn{}
		node := addTestNode(t, env, "node-old-unknown", `{"runtimes":[{"id":"fake"}]}`, conn)
		env.app.SetLocalNodeID(node.ID)
		leaderID, roomID := m64CreateLeader(t, env)
		cosID, _ := env.seedCoS()
		setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
		// Old node snapshot omits TurnActive entirely (nil = unknown).
		env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
			m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID),
		}})

		interruptRoomSay(t, env, cosID, roomID, "old node unknown turn state")
		waitAppliedDeliveries(t, env, leaderID, 1)
		delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
		if len(delivers) != 1 {
			t.Fatalf("deliver frames = %d, want 1", len(delivers))
		}
		var deliver nodewire.AgentDeliver
		if err := json.Unmarshal(delivers[0].Payload, &deliver); err != nil {
			t.Fatalf("decode deliver: %v", err)
		}
		if deliver.Mode != string(runtime.ModeFollowup) {
			t.Fatalf("old node wire mode = %q, want followup (unknown/not busy)", deliver.Mode)
		}
	})

	t.Run("node idle degrade ack does not cancel new turn", func(t *testing.T) {
		env := newNodeModeEnv(t)
		conn := &fakeNodeConn{}
		node := addTestNode(t, env, "node-idle-degrade", `{"runtimes":[{"id":"fake"}]}`, conn)
		env.app.SetLocalNodeID(node.ID)
		leaderID, roomID := m64CreateLeader(t, env)
		cosID, _ := env.seedCoS()
		setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
		snap := m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID)
		snap.TurnActive = boolPtrFlag(true) // stale busy report
		env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{snap}})

		conn.mu.Lock()
		conn.onSend = func(frame nodewire.Frame) {
			var ack nodewire.Ack
			if frame.Type == nodewire.TypeAgentDeliver {
				var deliver nodewire.AgentDeliver
				_ = json.Unmarshal(frame.Payload, &deliver)
				ack = nodewire.Ack{
					CommandID: frame.ID, DeliveryID: deliver.DeliveryID,
					AppliedMode: string(runtime.ModeFollowup), Degraded: boolPtrFlag(true), DegradeReason: "agent-idle",
					TurnActive: boolPtrFlag(true),
				}
			} else {
				var ok bool
				ack, ok = autoAckNodeReply(frame)
				if !ok {
					return
				}
			}
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
		conn.mu.Unlock()

		interruptRoomSay(t, env, cosID, roomID, "node degraded steer")
		rows := waitAppliedDeliveries(t, env, leaderID, 1)
		if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
			t.Fatalf("node degraded row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
		}
		if cancels := conn.framesOfType(nodewire.TypeAgentCancel); len(cancels) != 0 {
			t.Fatalf("node idle degrade must not cancel, cancels=%d", len(cancels))
		}
		if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 1 {
			t.Fatalf("node idle degrade deliver frames = %d, want 1", len(delivers))
		}
	})
}

func TestNodeBrokerLegacyAckMissingAppliedModeDefaultsFollowup(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	var nodeID string
	conn.onSend = func(frame nodewire.Frame) {
		var ack nodewire.Ack
		if frame.Type == nodewire.TypeAgentDeliver {
			var deliver nodewire.AgentDeliver
			_ = json.Unmarshal(frame.Payload, &deliver)
			// Old node: omits AppliedMode/degraded/turnActive.
			ack = nodewire.Ack{CommandID: frame.ID, DeliveryID: deliver.DeliveryID}
		} else {
			var ok bool
			ack, ok = autoAckNodeReply(frame)
			if !ok {
				return
			}
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	node := addTestNode(t, env, "node-legacy-ack", `{"runtimes":[{"id":"fake"}]}`, conn)
	nodeID = node.ID
	env.app.SetLocalNodeID(nodeID)
	leaderID, _ := m64CreateLeader(t, env)

	applied, err := env.app.broker.SendWithSeq(ctx, leaderID, "legacy steer", runtime.ModeSteer, "dlv-legacy-steer", 0)
	if err != nil {
		t.Fatalf("legacy ack send: %v", err)
	}
	if applied != runtime.ModeFollowup {
		t.Fatalf("legacy ack applied mode = %q, want followup (never guess steer)", applied)
	}
}

func TestInterruptDeliveryReplayUsesDeterministicFallbackRequestID(t *testing.T) {
	t.Run("steer-requested row replayed while idle", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = time.Hour })
		ctx := context.Background()
		leaderID, _, leaderRoom := env.createLeader("Leader A")
		cosID, _ := env.seedCoS()
		setTestAgentStatus(t, env, leaderID, shared.AgentIdle)
		msg := shared.Message{
			ID: "msg_replay_fallback_idle", RoomID: leaderRoom, Seq: 1,
			AuthorID: cosID, AuthorKind: shared.AuthorCoS,
			Content: shared.TextContent("replay steer fallback idle"), Kind: shared.MessageText,
			Data: json.RawMessage(`{"interrupt":true}`), CreatedAt: nowString(),
		}
		if err := env.store.InsertMessage(ctx, msg); err != nil {
			t.Fatalf("insert message: %v", err)
		}
		ids, _ := json.Marshal([]string{msg.ID})
		row, err := env.store.InsertDeliveryWithSeq(ctx, shared.Delivery{
			ID: "dlv_replay_fallback_idle", AgentID: leaderID, RoomID: leaderRoom,
			MessageIDs: string(ids), RequestedMode: string(runtime.ModeSteer),
			Status: shared.DeliveryPending, CreatedAt: nowString(),
		})
		if err != nil {
			t.Fatalf("insert delivery: %v", err)
		}
		unlock := env.app.lockAgentDelivery(leaderID)
		outcome := env.app.processReplayRowLocked(ctx, row, 0)
		unlock()
		if outcome != replayApplied {
			t.Fatalf("replay outcome = %v, want replayApplied", outcome)
		}
		sends := env.rt.sendsFor(leaderID)
		wantID := "dlv_replay_fallback_idle" + deliveryFollowupRequestSuffix
		if len(sends) != 1 || sends[0].mode != runtime.ModeFollowup || sends[0].requestID != wantID {
			t.Fatalf("idle replay send = %+v, want followup with requestId %q", sends, wantID)
		}
		got, found, gerr := env.store.GetDelivery(ctx, "dlv_replay_fallback_idle")
		if gerr != nil || !found || got.AppliedMode != string(runtime.ModeFollowup) || got.RequestedMode != string(runtime.ModeSteer) {
			t.Fatalf("row after idle replay = %+v found=%v err=%v", got, found, gerr)
		}
	})

	t.Run("busy replay after fallback transient failure reuses fallback requestId", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) {
			d.DeliveryWindow = 20 * time.Millisecond
			d.DeliveryRetryMax = 1
			d.DeliveryRetryBackoff = 0
			d.DeliveryPendingRetryBase = time.Hour
			d.DeliveryPendingRetryMax = time.Hour
		})
		ctx := context.Background()
		leaderID, _, leaderRoom := env.createLeader("Leader A")
		cosID, _ := env.seedCoS()
		setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
		env.rt.setActiveTurn(leaderID, true, true)

		replayPhase := false
		var calls []fakeSend
		env.rt.setSendResultHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool) {
			calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
			if mode == runtime.ModeSteer {
				return runtime.DeliveryResult{}, shared.NewError("STEER_REJECTED", "turn/steer rejected"), true
			}
			if !replayPhase {
				return runtime.DeliveryResult{}, shared.NewError("QUEUE_FULL", "transient followup fail"), true
			}
			return runtime.DeliveryResult{Applied: runtime.ModeFollowup}, nil, true
		})

		interruptRoomSay(t, env, cosID, leaderRoom, "busy replay fallback")
		row := waitPendingDeliveryError(t, env, leaderID, "transient followup fail")
		wantFallbackID := row.ID + deliveryFollowupRequestSuffix
		if len(calls) != 2 || calls[0].mode != runtime.ModeSteer || calls[1].mode != runtime.ModeFollowup || calls[1].requestID != wantFallbackID {
			t.Fatalf("initial fallback calls = %+v, want steer then followup %s", calls, wantFallbackID)
		}

		replayPhase = true
		unlock := env.app.lockAgentDelivery(leaderID)
		outcome := env.app.processReplayRowLocked(ctx, row, 0)
		unlock()
		if outcome != replayApplied {
			t.Fatalf("replay outcome = %v, want replayApplied", outcome)
		}
		if len(calls) < 4 {
			t.Fatalf("replay calls = %+v, want steer, cancel/fallback", calls)
		}
		last := calls[len(calls)-1]
		if last.mode != runtime.ModeFollowup || last.requestID != wantFallbackID {
			t.Fatalf("replay fallback call = %+v, want followup with deterministic requestId %s", last, wantFallbackID)
		}
		got, found, gerr := env.store.GetDelivery(ctx, row.ID)
		if gerr != nil || !found || got.AppliedMode != string(runtime.ModeFollowup) || got.RequestedMode != string(runtime.ModeSteer) {
			t.Fatalf("row after replay = %+v found=%v err=%v", got, found, gerr)
		}
	})
}

func TestInterruptDeliveryStartingStatusSteersWhenTurnConfirmedActive(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentStarting)
	env.rt.setActiveTurn(leaderID, true, true)

	interruptRoomSay(t, env, cosID, leaderRoom, "starting with confirmed turn")

	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || sends[0].mode != runtime.ModeSteer {
		t.Fatalf("starting agent with confirmed active turn send = %+v, want steer", sends)
	}
	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeSteer) {
		t.Fatalf("starting confirmed row = requested %q applied %q, want steer/steer", rows[0].RequestedMode, rows[0].AppliedMode)
	}
}
