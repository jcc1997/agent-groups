package app

import (
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func TestClassifyLastErrorKindInitTimeout(t *testing.T) {
	if got := classifyLastErrorKind(runtime.CodeRuntimeInitTimeout); got != "init_timeout" {
		t.Fatalf("classifyLastErrorKind(%q) = %q, want init_timeout", runtime.CodeRuntimeInitTimeout, got)
	}
	if got := classifyLastErrorKind(" runtime_init_timeout "); got != "init_timeout" {
		t.Fatalf("classifyLastErrorKind(lowercase init timeout) = %q, want init_timeout", got)
	}
}

func TestAgentErrorNoticeHintInitTimeoutByRecipientRole(t *testing.T) {
	banned := []string{"switch_model", "agent_retry", "memory_capture", "Boss"}
	core := []string{"codex app-server initialize 超时", "不自动重试", "负载"}

	leaderHint := agentErrorNoticeHint("init_timeout", shared.RoleNiuma, shared.RoleLeader)
	guidanceContainsAll(t, "niuma->leader init_timeout hint", leaderHint,
		append(core, "worker_continue", "worker_restart", "CoS"),
		append(banned, "agent_update", "agent_continue", "agent_start"))

	cosNiumaHint := agentErrorNoticeHint("init_timeout", shared.RoleNiuma, shared.RoleCoS)
	guidanceContainsAll(t, "niuma->cos init_timeout hint", cosNiumaHint,
		append(core, "已通知它的 Leader", "agent_get", "agent_continue"),
		append(banned, "请 CoS 用 worker"))

	cosLeaderHint := agentErrorNoticeHint("init_timeout", shared.RoleLeader, shared.RoleCoS)
	guidanceContainsAll(t, "leader->cos init_timeout hint", cosLeaderHint,
		append(core, "agent_get", "lastError", "agent_continue", "agent_restart"),
		append(banned, "worker_"))
}
