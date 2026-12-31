package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// cosNiumaErrorHint waits for the CoS agent.error notice about targetAgentID
// and returns its hint. Filtering by agentId keeps the Leader->CoS notice out
// of the way when both the Leader and the Niuma are in error.
func cosNiumaErrorHint(t *testing.T, env *appEnv, cosID, targetAgentID string) string {
	t.Helper()
	var hint string
	waitUntil(t, "cos agent.error hint for "+targetAgentID, func() bool {
		for _, n := range agentErrorNotices(t, env, cosID) {
			var payload map[string]any
			if err := json.Unmarshal(n.Payload, &payload); err != nil {
				continue
			}
			if payload["agentId"] != targetAgentID {
				continue
			}
			if h, ok := payload["hint"].(string); ok && h != "" {
				hint = h
				return true
			}
		}
		return false
	})
	return hint
}

// TestAgentErrorNoticeHintLeaderStatusBranches pins the Niuma->CoS hint text
// produced by agentErrorNoticeHintLeaderStatus for each Leader state.
func TestAgentErrorNoticeHintLeaderStatusBranches(t *testing.T) {
	base := agentErrorNoticeHint(shared.RoleNiuma, shared.RoleCoS)

	t.Run("leader healthy keeps base wording plus status", func(t *testing.T) {
		hint := agentErrorNoticeHintLeaderStatus("Leader A", shared.AgentIdle, false, "")
		guidanceContainsAll(t, "healthy leader hint", hint,
			[]string{"已通知它的 Leader", "该 Leader 当前正常", "talk-to-leaders", "「Niuma 出错」", "兜底"},
			noticeHintStepToolWords)
		if strings.Contains(hint, "也 error") || strings.Contains(hint, "直接兜底") {
			t.Fatalf("healthy leader hint must not offer a direct fallback: %q", hint)
		}
	})

	t.Run("unknown leader falls back to base", func(t *testing.T) {
		if hint := agentErrorNoticeHintLeaderStatus("", "", false, ""); hint != base {
			t.Fatalf("unknown leader hint = %q, want base %q", hint, base)
		}
	})

	t.Run("leader error prompts direct fallback", func(t *testing.T) {
		hint := agentErrorNoticeHintLeaderStatus("Leader A", shared.AgentError, false, "")
		guidanceContainsAll(t, "leader error hint", hint,
			[]string{"已通知它的 Leader（Leader A）处理", "该 Leader 当前也 error", "请 CoS 直接兜底（agent_continue/worker_continue）", "talk-to-leaders"},
			nil)
		if strings.Contains(hint, "同因") {
			t.Fatalf("leader error hint without a shared cause must not claim one: %q", hint)
		}
	})

	t.Run("leader error with shared cause names it", func(t *testing.T) {
		hint := agentErrorNoticeHintLeaderStatus("Leader A", shared.AgentError, true, "同 provider test-provider、同错误类别 model_unavailable")
		guidanceContainsAll(t, "shared cause hint", hint,
			[]string{"也 error", "同因：同 provider test-provider", "同错误类别 model_unavailable", "请 CoS 直接兜底（agent_continue/worker_continue）"},
			nil)
	})
}

// TestAgentErrorNoticeHintCoSLeaderStatus pins the end-to-end notice payload:
// the CoS hint reflects a healthy Leader vs a Leader that is also in error.
func TestAgentErrorNoticeHintCoSLeaderStatus(t *testing.T) {
	t.Run("healthy leader", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		hint := cosNiumaErrorHint(t, f.env, f.cosID, f.niumaA)
		guidanceContainsAll(t, "cos hint with healthy leader", hint,
			[]string{"已通知它的 Leader", "该 Leader 当前正常", "talk-to-leaders", "「Niuma 出错」", "兜底"},
			noticeHintStepToolWords)
	})

	t.Run("leader also error", func(t *testing.T) {
		f := newManagerFixture(t)
		// Fail the Leader first so the Niuma's CoS hint sees its current state.
		managerInjectError(t, f.env, f.leaderA)
		managerInjectError(t, f.env, f.niumaA)
		hint := cosNiumaErrorHint(t, f.env, f.cosID, f.niumaA)
		guidanceContainsAll(t, "cos hint with errored leader", hint,
			[]string{
				"已通知它的 Leader（Leader A）处理",
				"该 Leader 当前也 error",
				"同因：",
				"同 provider test-provider",
				"同错误类别 model_unavailable",
				"请 CoS 直接兜底（agent_continue/worker_continue）",
			},
			nil)
	})
}
