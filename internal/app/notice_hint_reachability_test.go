package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func noticeSystemItems(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["systemNotices"].([]any)
	if !ok {
		t.Fatalf("notice systemNotices = %#v, want array", out["systemNotices"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("notice systemNotices item = %#v, want object", item)
		}
		res = append(res, m)
	}
	return res
}

func noticeSystemLines(t *testing.T, out map[string]any) []string {
	t.Helper()
	raw, ok := out["system"].([]any)
	if !ok {
		t.Fatalf("notice system = %#v, want array", out["system"])
	}
	res := make([]string, 0, len(raw))
	for _, item := range raw {
		line, ok := item.(string)
		if !ok {
			t.Fatalf("notice system item = %#v, want string", item)
		}
		res = append(res, line)
	}
	return res
}

func noticeContainsAll(t *testing.T, what, text string, wants, banned []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing %q:\n%s", what, want, text)
		}
	}
	for _, bad := range banned {
		if strings.Contains(text, bad) {
			t.Fatalf("%s contains banned %q:\n%s", what, bad, text)
		}
	}
}

func waitNoticePushContaining(t *testing.T, env *appEnv, agentID string, wants []string) string {
	t.Helper()
	var got string
	waitUntil(t, "notice push to "+agentID, func() bool {
		for _, s := range env.rt.sendsFor(agentID) {
			if !strings.HasPrefix(s.text, "system -") && !strings.HasPrefix(s.text, "unread -") {
				continue
			}
			ok := true
			for _, want := range wants {
				if !strings.Contains(s.text, want) {
					ok = false
					break
				}
			}
			if ok {
				got = s.text
				return true
			}
		}
		return false
	})
	return got
}

func setAgentBusyForTest(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentRunning, "", nowString()); err != nil {
		t.Fatalf("set %s running: %v", agentID, err)
	}
}

// TestNoticeAgentErrorHintReachableToAgent pins AG-02 for agent.error: the
// per-recipient hint written by sendAgentErrorNotices must reach the agent both
// through notice_list (structured + display line) and through the idle push.
func TestNoticeAgentErrorHintReachableToAgent(t *testing.T) {
	t.Run("notice_list", func(t *testing.T) {
		f := newManagerFixture(t)
		// Keep recipients busy so the idle push does not consume the notices.
		setAgentBusyForTest(t, f.env, f.leaderA)
		setAgentBusyForTest(t, f.env, f.cosID)
		managerInjectError(t, f.env, f.niumaA)
		// The agent.error notices are written asynchronously after the error
		// event lands; wait for both recipients' rows before notice_list.
		waitNoticeKindForRecipient(t, f.env, f.leaderA, "agent.error")
		waitNoticeKindForRecipient(t, f.env, f.cosID, "agent.error")

		leaderRaw, serr := f.env.callTool(f.leaderA, "notice_list", map[string]any{})
		if serr != nil {
			t.Fatalf("leader notice_list: %v", serr)
		}
		leaderOut := leaderRaw.(map[string]any)
		leaderLines := noticeSystemLines(t, leaderOut)
		if len(leaderLines) != 1 {
			t.Fatalf("leader system lines = %v, want 1", leaderLines)
		}
		noticeContainsAll(t, "leader agent.error line", leaderLines[0],
			[]string{"出错了", "模型", "worker_continue", "worker_restart"},
			[]string{"Boss", "switch_model", "agent_retry", "memory_capture"})
		leaderItems := noticeSystemItems(t, leaderOut)
		if len(leaderItems) != 1 {
			t.Fatalf("leader systemNotices = %v, want 1", leaderItems)
		}
		leaderItem := leaderItems[0]
		if leaderItem["kind"] != "agent.error" {
			t.Fatalf("leader item kind = %v, want agent.error", leaderItem["kind"])
		}
		if msg, _ := leaderItem["message"].(string); !strings.Contains(msg, "出错了") {
			t.Fatalf("leader item message = %q", msg)
		}
		leaderHint, _ := leaderItem["hint"].(string)
		noticeContainsAll(t, "leader item hint", leaderHint,
			[]string{"worker_list", "worker_config", "worker_continue", "worker_restart"},
			[]string{"Boss", "switch_model", "agent_retry", "memory_capture"})
		if leaderItem["agentId"] != f.niumaA {
			t.Fatalf("leader item agentId = %v, want %s", leaderItem["agentId"], f.niumaA)
		}
		if leaderItem["errorKind"] != "model_unavailable" {
			t.Fatalf("leader item errorKind = %v, want model_unavailable", leaderItem["errorKind"])
		}

		cosRaw, serr := f.env.callTool(f.cosID, "notice_list", map[string]any{})
		if serr != nil {
			t.Fatalf("cos notice_list: %v", serr)
		}
		cosOut := cosRaw.(map[string]any)
		cosLines := noticeSystemLines(t, cosOut)
		if len(cosLines) != 1 {
			t.Fatalf("cos system lines = %v, want 1", cosLines)
		}
		noticeContainsAll(t, "cos agent.error line", cosLines[0],
			[]string{"出错了", "已通知它的 Leader", "agent_update", "agent_continue"},
			[]string{"Boss", "switch_model", "agent_retry", "memory_capture"})
		cosItems := noticeSystemItems(t, cosOut)
		if len(cosItems) != 1 {
			t.Fatalf("cos systemNotices = %v, want 1", cosItems)
		}
		cosHint, _ := cosItems[0]["hint"].(string)
		noticeContainsAll(t, "cos item hint", cosHint,
			[]string{"已通知它的 Leader", "agent_get", "agent_update", "worker_continue"},
			[]string{"Boss", "switch_model", "agent_retry", "memory_capture"})
	})

	t.Run("idle push", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		push := waitNoticePushContaining(t, f.env, f.leaderA,
			[]string{"system - 1", "出错了", "worker_continue", "worker_restart"})
		noticeContainsAll(t, "leader agent.error push", push,
			[]string{"出错了", "模型", "worker_continue", "worker_restart"},
			[]string{"Boss", "switch_model", "agent_retry", "memory_capture"})

		// The push consumed the notice once and must not repeat on the next idle.
		time.Sleep(120 * time.Millisecond)
		pushes := 0
		for _, s := range f.env.rt.sendsFor(f.leaderA) {
			if strings.HasPrefix(s.text, "system -") {
				pushes++
			}
		}
		if pushes != 1 {
			t.Fatalf("leader agent.error pushes = %d, want 1", pushes)
		}
	})
}

func waitDeliveryFailedNotice(t *testing.T, env *appEnv, recipientID string) shared.Notice {
	t.Helper()
	return waitNoticeKindForRecipient(t, env, recipientID, "delivery.failed")
}

// waitNoticeKindForRecipient waits until recipientID has a persisted notice of
// the given kind, so assertions never race the async producer that writes it.
func waitNoticeKindForRecipient(t *testing.T, env *appEnv, recipientID, kind string) shared.Notice {
	t.Helper()
	var notice shared.Notice
	waitUntil(t, kind+" notice for "+recipientID, func() bool {
		list, err := env.store.ListNotices(context.Background(), recipientID, "", 50)
		if err != nil {
			return false
		}
		for _, n := range list {
			if n.Kind == kind {
				notice = n
				return true
			}
		}
		return false
	})
	return notice
}

func setupStoppedNiumaDeliveryFailure(t *testing.T, keepLeaderBusy bool) (*appEnv, string, string, string) {
	t.Helper()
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
	if keepLeaderBusy {
		setAgentBusyForTest(t, env, leaderID)
	}
	if _, toolErr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId":   officeRoom,
		"messages": []map[string]any{{"content": []any{"@Fast Diana please send the proposal"}}},
	}); toolErr != nil {
		t.Fatalf("room_say: %v", toolErr)
	}
	return env, leaderID, fastID, officeRoom
}

// TestNoticeDeliveryFailedHintReachableToAgent pins AG-02 for delivery.failed:
// the sender must see the recovery hint both via notice_list and via push,
// together with the structured deliveryId/agentId/roomId fields.
func TestNoticeDeliveryFailedHintReachableToAgent(t *testing.T) {
	t.Run("notice_list", func(t *testing.T) {
		env, leaderID, fastID, officeRoom := setupStoppedNiumaDeliveryFailure(t, true)
		notice := waitDeliveryFailedNotice(t, env, leaderID)

		raw, serr := env.callTool(leaderID, "notice_list", map[string]any{})
		if serr != nil {
			t.Fatalf("leader notice_list: %v", serr)
		}
		out := raw.(map[string]any)
		lines := noticeSystemLines(t, out)
		if len(lines) != 1 {
			t.Fatalf("system lines = %v, want 1", lines)
		}
		noticeContainsAll(t, "delivery.failed line", lines[0],
			[]string{"未收到消息", "agent is stopped", "agent_start", "delivery_requeue", "不会自动"},
			[]string{"Boss", "agent_retry", "switch_model", "memory_capture"})
		items := noticeSystemItems(t, out)
		if len(items) != 1 {
			t.Fatalf("systemNotices = %v, want 1", items)
		}
		item := items[0]
		if item["kind"] != "delivery.failed" {
			t.Fatalf("item kind = %v, want delivery.failed", item["kind"])
		}
		if msg, _ := item["message"].(string); !strings.Contains(msg, "未收到消息") {
			t.Fatalf("item message = %q", msg)
		}
		hint, _ := item["hint"].(string)
		noticeContainsAll(t, "delivery.failed item hint", hint,
			[]string{"worker_start", "agent_start", "agent_continue", "delivery_requeue", "不会自动"},
			[]string{"Boss", "agent_retry", "switch_model", "memory_capture"})
		payloadDeliveryID := noticePayloadDeliveryID(t, notice)
		if item["deliveryId"] != payloadDeliveryID {
			t.Fatalf("item deliveryId = %v, want %s", item["deliveryId"], payloadDeliveryID)
		}
		if item["agentId"] != fastID {
			t.Fatalf("item agentId = %v, want %s", item["agentId"], fastID)
		}
		if item["roomId"] != officeRoom {
			t.Fatalf("item roomId = %v, want %s", item["roomId"], officeRoom)
		}
		if item["agentStatus"] != shared.AgentStopped {
			t.Fatalf("item agentStatus = %v, want stopped", item["agentStatus"])
		}
	})

	t.Run("idle push", func(t *testing.T) {
		env, leaderID, _, _ := setupStoppedNiumaDeliveryFailure(t, false)
		push := waitNoticePushContaining(t, env, leaderID,
			[]string{"system - 1", "未收到消息", "agent is stopped", "agent_start", "delivery_requeue"})
		noticeContainsAll(t, "delivery.failed push", push,
			[]string{"未收到消息", "agent is stopped", "agent_start", "delivery_requeue", "不会自动"},
			[]string{"Boss", "agent_retry", "switch_model", "memory_capture"})
	})
}

// noticePayloadDeliveryID decodes the notice payload's deliveryId (test helper).
func noticePayloadDeliveryID(t *testing.T, n shared.Notice) string {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(n.Payload, &payload); err != nil {
		t.Fatalf("decode notice payload: %v", err)
	}
	id, _ := payload["deliveryId"].(string)
	if id == "" {
		t.Fatalf("notice payload missing deliveryId: %s", n.Payload)
	}
	return id
}

// seedIssueWorkChanged drives the real bumpIssueNotice producer so the
// payload carries the actual issueId/url/projectId/number/title/status fields.
func seedIssueWorkChanged(t *testing.T, env *appEnv, recipientID string) (projectID, issueID, url string) {
	t.Helper()
	projectID = "proj_notice_fields"
	issueID = "iss_notice_fields"
	issue := shared.Issue{
		ID: issueID, ProjectID: projectID, Number: 13, Title: "记账本",
		Status: shared.IssueDiscussing,
	}
	env.app.bumpIssueNotice(context.Background(), recipientID, issue, "记账本",
		"Boss 改了 issue #13『记账本』的优先级", []string{"priority"})
	return projectID, issueID, issueDeepLink(projectID, issueID)
}

// TestNoticeWorkChangedStructuredFieldsReachableToAgent pins AG-02 for
// work.changed: issueId/url/projectId must survive into the agent-visible
// notice via notice_list and the idle push, not only the message string.
func TestNoticeWorkChangedStructuredFieldsReachableToAgent(t *testing.T) {
	t.Run("notice_list", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		projectID, issueID, url := seedIssueWorkChanged(t, env, cosID)
		raw, serr := env.callTool(cosID, "notice_list", map[string]any{})
		if serr != nil {
			t.Fatalf("cos notice_list: %v", serr)
		}
		out := raw.(map[string]any)
		lines := noticeSystemLines(t, out)
		if len(lines) != 1 {
			t.Fatalf("system lines = %v, want 1", lines)
		}
		noticeContainsAll(t, "work.changed line", lines[0],
			[]string{"issue #13", issueID, url, projectID}, nil)
		items := noticeSystemItems(t, out)
		if len(items) != 1 {
			t.Fatalf("systemNotices = %v, want 1", items)
		}
		item := items[0]
		if item["kind"] != "work.changed" {
			t.Fatalf("item kind = %v, want work.changed", item["kind"])
		}
		if msg, _ := item["message"].(string); !strings.Contains(msg, "issue #13") {
			t.Fatalf("item message = %q", msg)
		}
		if item["issueId"] != issueID || item["url"] != url || item["projectId"] != projectID {
			t.Fatalf("item structured fields = %v, want issueId=%s url=%s projectId=%s",
				item, issueID, url, projectID)
		}
		if item["number"] != float64(13) || item["title"] != "记账本" || item["status"] != shared.IssueDiscussing {
			t.Fatalf("item issue fields = %v, want number=13 title=记账本 status=discussing", item)
		}
	})

	t.Run("idle push", func(t *testing.T) {
		env := newAppEnv(t)
		cosID, _ := env.seedCoS()
		if err := env.store.UpdateAgentStatus(context.Background(), cosID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("set cos idle: %v", err)
		}
		projectID, issueID, url := seedIssueWorkChanged(t, env, cosID)
		push := waitNoticePushContaining(t, env, cosID,
			[]string{"system - 1", "issue #13", issueID, url, projectID})
		noticeContainsAll(t, "work.changed push", push,
			[]string{"issue #13", issueID, url, projectID}, nil)
	})
}
