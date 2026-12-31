package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// waitDeliveryFailedEvent returns the first delivery.failed event after the
// given bus id, decoded as a generic map.
func waitDeliveryFailedEvent(t *testing.T, env *appEnv, after int64) map[string]any {
	t.Helper()
	var payload map[string]any
	waitUntil(t, "delivery.failed event", func() bool {
		replay, _, cancel := env.app.bus.Subscribe(after, 256)
		cancel()
		for _, ev := range replay {
			if ev.Type != "delivery.failed" {
				continue
			}
			var data map[string]any
			if err := json.Unmarshal(ev.Data, &data); err != nil {
				continue
			}
			payload = data
			return true
		}
		return false
	})
	return payload
}

func deliveryFailedAuditDetail(t *testing.T, env *appEnv, target string) (string, map[string]any) {
	t.Helper()
	var (
		actor  string
		detail string
	)
	if err := env.db.QueryRow(
		`SELECT actor_id, detail FROM audit_log WHERE action = 'delivery.failed' AND target = ? ORDER BY id DESC LIMIT 1`,
		target,
	).Scan(&actor, &detail); err != nil {
		t.Fatalf("delivery.failed audit row: %v", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(detail), &out); err != nil {
		t.Fatalf("decode delivery.failed audit detail: %v", err)
	}
	return actor, out
}

// TestDeliveryFailedEventLinksMessageAndRecipientState (#93 T1): the SSE
// delivery.failed event carries the messageId<->failure link, roomId, the
// recipient's current state, the reason, the failure class and the actionable
// hint — alongside the durable notice and audit row for the agent sender.
func TestDeliveryFailedEventLinksMessageAndRecipientState(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Sunny Hana")
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	fastID, _, officeRoom := env.spawnWorker(leaderID, map[string]any{"name": "Fast Diana"})
	if _, err := env.app.StopAgent(ctx, fastID); err != nil {
		t.Fatalf("stop Fast Diana: %v", err)
	}

	before := env.app.bus.LastID()
	out, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId":   officeRoom,
		"messages": []map[string]any{{"content": []any{"@Fast Diana please send the proposal"}}},
	})
	if toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	msgID, _ := officeSentMessages(t, truthMap(t, out))[0]["id"].(string)
	if msgID == "" {
		t.Fatalf("sent message id missing")
	}

	ev := waitDeliveryFailedEvent(t, env, before)
	if ev["messageId"] != msgID {
		t.Fatalf("event messageId = %v, want %s", ev["messageId"], msgID)
	}
	if ids, _ := ev["messageIds"].([]any); len(ids) != 1 || ids[0] != msgID {
		t.Fatalf("event messageIds = %#v, want [%s]", ev["messageIds"], msgID)
	}
	if ev["roomId"] != officeRoom || ev["agentId"] != fastID || ev["agentName"] != "Fast Diana" {
		t.Fatalf("event who/where = room:%v agent:%v name:%v", ev["roomId"], ev["agentId"], ev["agentName"])
	}
	if ev["agentStatus"] != shared.AgentStopped {
		t.Fatalf("event agentStatus = %v, want %s", ev["agentStatus"], shared.AgentStopped)
	}
	if ev["role"] != shared.RoleNiuma {
		t.Fatalf("event role = %v, want %s", ev["role"], shared.RoleNiuma)
	}
	errText, _ := ev["error"].(string)
	if !strings.Contains(errText, "agent is stopped") {
		t.Fatalf("event error = %q, want agent is stopped", errText)
	}
	if ev["reason"] != errText {
		t.Fatalf("event reason = %v, want same as error %q", ev["reason"], errText)
	}
	if ev["failureClass"] != deliveryFailureDeferred.String() {
		t.Fatalf("event failureClass = %v, want %s", ev["failureClass"], deliveryFailureDeferred.String())
	}
	hint, _ := ev["hint"].(string)
	if hint != deliveryFailureHint || !strings.Contains(hint, "未丢弃") || !strings.Contains(hint, "不会自动") {
		t.Fatalf("event hint = %q, want the actionable deliveryFailureHint", hint)
	}
	if ev["autoRestart"] != false || ev["autoReassign"] != false {
		t.Fatalf("event autoRestart/autoReassign = %v/%v, want false", ev["autoRestart"], ev["autoReassign"])
	}
	if id, _ := ev["deliveryId"].(string); id == "" {
		t.Fatalf("event deliveryId missing: %v", ev)
	}
	if ev["messages"] != float64(1) {
		t.Fatalf("event messages = %v, want 1", ev["messages"])
	}

	// The durable notice for the agent sender carries the same additive fields.
	var notice shared.Notice
	waitUntil(t, "leader delivery.failed notice", func() bool {
		list, err := env.store.ListNotices(ctx, leaderID, "", 20)
		if err != nil {
			return false
		}
		for _, n := range list {
			if n.Kind == "delivery.failed" {
				notice = n
				return true
			}
		}
		return false
	})
	np := map[string]any{}
	if err := json.Unmarshal(notice.Payload, &np); err != nil {
		t.Fatalf("notice payload: %v", err)
	}
	if np["messageId"] != msgID || np["reason"] != errText || np["hint"] != deliveryFailureHint || np["failureClass"] != ev["failureClass"] {
		t.Fatalf("notice payload missing additive failure fields: %#v", np)
	}
	// The audit row carries the same link for later re-checking.
	actor, ad := deliveryFailedAuditDetail(t, env, fastID)
	if actor != leaderID {
		t.Fatalf("audit actor = %q, want leader %s", actor, leaderID)
	}
	if ad["messageId"] != msgID || ad["roomId"] != officeRoom || ad["agentStatus"] != shared.AgentStopped ||
		ad["reason"] != errText || ad["hint"] != deliveryFailureHint {
		t.Fatalf("audit detail missing additive failure fields: %#v", ad)
	}
}

// TestBossAuthoredDeliveryFailureHasPersistentRecord (#93 T1): a Boss/human
// sender gets no inbox notice, but the failure stays re-checkable through the
// additive delivery.failed event payload and a durable audit row (actor=boss)
// that links the failed message to the recipient state/reason/hint.
func TestBossAuthoredDeliveryFailureHasPersistentRecord(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	targetID, _, roomID := env.createLeader("Boss Target")
	if err := env.store.UpdateAgentStatus(ctx, targetID, shared.AgentStopped, "", nowString()); err != nil {
		t.Fatalf("set target stopped: %v", err)
	}
	spawnBefore := env.rt.spawnCountFor(targetID)

	before := env.app.bus.LastID()
	msg, err := env.bossText(roomID, "boss message to a stopped leader", "")
	if err != nil {
		t.Fatalf("bossText: %v", err)
	}

	ev := waitDeliveryFailedEvent(t, env, before)
	if ev["messageId"] != msg.ID {
		t.Fatalf("event messageId = %v, want %s", ev["messageId"], msg.ID)
	}
	if ev["roomId"] != roomID || ev["agentId"] != targetID || ev["agentStatus"] != shared.AgentStopped {
		t.Fatalf("event where/who = room:%v agent:%v status:%v", ev["roomId"], ev["agentId"], ev["agentStatus"])
	}
	errText, _ := ev["error"].(string)
	if !strings.Contains(errText, "agent is stopped") || ev["reason"] != errText {
		t.Fatalf("event reason = %v / %q, want agent is stopped", ev["reason"], errText)
	}
	if ev["hint"] != deliveryFailureHint || ev["autoRestart"] != false || ev["autoReassign"] != false {
		t.Fatalf("event hint/flags = %v / %v / %v", ev["hint"], ev["autoRestart"], ev["autoReassign"])
	}

	// The durable audit row is the Boss/human sender's persistent record
	// (actor=boss, target=recipient), carrying messageId/roomId/status/reason/hint.
	actor, ad := deliveryFailedAuditDetail(t, env, targetID)
	if actor != shared.BossMemberID {
		t.Fatalf("audit actor = %q, want boss", actor)
	}
	if ad["messageId"] != msg.ID || ad["roomId"] != roomID || ad["agentStatus"] != shared.AgentStopped ||
		ad["error"] != errText || ad["reason"] != errText || ad["hint"] != deliveryFailureHint ||
		ad["autoRestart"] != false || ad["autoReassign"] != false {
		t.Fatalf("boss delivery.failed audit detail = %#v", ad)
	}
	if raw, _ := ad["senderIds"].([]any); len(raw) != 0 {
		t.Fatalf("boss-authored audit senderIds = %#v, want empty (no agent sender)", raw)
	}

	// Nothing auto-restarted or replayed the message.
	if got := env.rt.spawnCountFor(targetID); got != spawnBefore {
		t.Fatalf("stopped target was auto-restarted: spawn count %d -> %d", spawnBefore, got)
	}
	agentAfter, _, _ := env.store.GetAgent(ctx, targetID)
	if agentAfter.Status != shared.AgentStopped {
		t.Fatalf("target status changed by failure: %s", agentAfter.Status)
	}
}

// TestDeliveryFailedSystemNoticeEventCarriesStatusAndHint (#93 T1): the
// system-notice push failure event (roomId "system", no message id) also
// carries the recipient state, reason, hint and no-auto-restart flags.
func TestDeliveryFailedSystemNoticeEventCarriesStatusAndHint(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	targetID, _, _ := env.createLeader("System Target")
	if err := env.store.UpdateAgentStatus(ctx, targetID, shared.AgentStopped, "", nowString()); err != nil {
		t.Fatalf("set target stopped: %v", err)
	}

	before := env.app.bus.LastID()
	if ok := env.app.deliverSystemRowLocked(ctx, targetID, "system notice text", ""); ok {
		t.Fatalf("deliverSystemRowLocked to a stopped agent = true, want false")
	}
	ev := waitDeliveryFailedEvent(t, env, before)
	if ev["agentId"] != targetID || ev["agentStatus"] != shared.AgentStopped || ev["roomId"] != "system" {
		t.Fatalf("system event who/where = agent:%v status:%v room:%v", ev["agentId"], ev["agentStatus"], ev["roomId"])
	}
	if ev["hint"] != deliveryFailureHint || ev["autoRestart"] != false || ev["autoReassign"] != false {
		t.Fatalf("system event hint/flags = %v / %v / %v", ev["hint"], ev["autoRestart"], ev["autoReassign"])
	}
	errText, _ := ev["error"].(string)
	if !strings.Contains(errText, "agent is stopped") || ev["reason"] != errText {
		t.Fatalf("system event error/reason = %v / %q", ev["reason"], errText)
	}
}
