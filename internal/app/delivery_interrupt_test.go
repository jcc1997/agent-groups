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
		"roomId": roomID,
		"messages": []map[string]any{{
			"text": text,
			"data": map[string]any{"interrupt": true},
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
		Kind: shared.MessageText, Text: "explicit false", Data: json.RawMessage(`{"interrupt":false}`),
	}); err != nil {
		t.Fatalf("boss explicit false: %v", err)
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

func TestInterruptDeliveryDegradedFollowupCancelPreservesQueuedDelivery(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, leaderRoom := env.createLeader("Leader A")
	cosID, _ := env.seedCoS()
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)

	var calls []fakeSend
	env.rt.setSendHook(func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool) {
		calls = append(calls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
		if mode == runtime.ModeSteer {
			return runtime.ModeFollowup, nil, true // runtime explicitly degraded and accepted as followup
		}
		return "", nil, false
	})

	interruptRoomSay(t, env, cosID, leaderRoom, "steer degraded")

	rows := waitAppliedDeliveries(t, env, leaderID, 1)
	if rows[0].RequestedMode != string(runtime.ModeSteer) || rows[0].AppliedMode != string(runtime.ModeFollowup) {
		t.Fatalf("row = requested %q applied %q, want steer/followup", rows[0].RequestedMode, rows[0].AppliedMode)
	}
	if env.rt.cancelCountFor(leaderID) != 1 {
		t.Fatalf("cancel calls = %d, want 1", env.rt.cancelCountFor(leaderID))
	}
	if len(calls) != 1 || calls[0].mode != runtime.ModeSteer {
		t.Fatalf("send calls = %+v, want only the degraded steer (no duplicate resend)", calls)
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("unexpected followup resend after accepted degraded delivery: %+v", sends)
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
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)

	msg := shared.Message{
		ID: "msg_raw_interrupt", RoomID: leaderRoom, Seq: 1,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorCoS,
		Text: "raw interrupt flag", Kind: shared.MessageText,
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
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-interrupt", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID),
	}})

	if _, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Text: "node interrupt", Data: json.RawMessage(`{"interrupt":true}`),
	}); err != nil {
		t.Fatalf("boss interrupt message: %v", err)
	}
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
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-interrupt-reject", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	setTestAgentStatus(t, env, leaderID, shared.AgentRunning)
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(leaderID, nodewire.ProcessStateActive, "sess-"+leaderID),
	}})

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

	if _, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Text: "node stop and retry", Data: json.RawMessage(`{"interrupt":true}`),
	}); err != nil {
		t.Fatalf("boss interrupt message: %v", err)
	}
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
