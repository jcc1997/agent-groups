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
	core := []string{"codex app-server initialize 超时", "不自动重试", "负载"}
	banned := noticeHintStepToolWords

	leaderHint := agentErrorNoticeHint("init_timeout", shared.RoleNiuma, shared.RoleLeader)
	guidanceContainsAll(t, "niuma->leader init_timeout hint", leaderHint,
		append(append([]string{}, core...), "lead-niuma", "「Niuma 出错」"), banned)

	cosNiumaHint := agentErrorNoticeHint("init_timeout", shared.RoleNiuma, shared.RoleCoS)
	guidanceContainsAll(t, "niuma->cos init_timeout hint", cosNiumaHint,
		append(append([]string{}, core...), "已通知它的 Leader", "talk-to-leaders"), banned)

	cosLeaderHint := agentErrorNoticeHint("init_timeout", shared.RoleLeader, shared.RoleCoS)
	guidanceContainsAll(t, "leader->cos init_timeout hint", cosLeaderHint,
		append(append([]string{}, core...), "talk-to-leaders"), banned)

	if leaderHint == agentErrorNoticeHint("", shared.RoleNiuma, shared.RoleLeader) ||
		cosNiumaHint == agentErrorNoticeHint("", shared.RoleNiuma, shared.RoleCoS) ||
		cosLeaderHint == agentErrorNoticeHint("", shared.RoleLeader, shared.RoleCoS) {
		t.Fatalf("init_timeout hints must carry the cause/non-retry facts: leader=%q cosNiuma=%q cosLeader=%q",
			leaderHint, cosNiumaHint, cosLeaderHint)
	}
}
