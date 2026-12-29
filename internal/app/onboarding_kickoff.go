package app

import (
	"context"

	"agent-groups/internal/platform/id"
)

// onboardingKickoffMetaKey is the durable "kickoff already sent/claimed"
// marker in the meta table. It survives Hub restarts and settings toggles, so
// repeated/concurrent completions never send a second CoS kickoff.
const onboardingKickoffMetaKey = "onboarding.kickoff"

// OnboardingKickoffText is delivered once to the CoS when onboarding.completed
// first flips false→true. It tells CoS to open the conversation (PRD 4.6 ①)
// without fabricating any Boss/CoS message row.
const onboardingKickoffText = "[首次设置完成] 首次设置已经完成。请你主动在 CoS Chat 里先向 Boss 打招呼，了解 Boss 想做什么；如果 Boss 给了已有项目、仓库或资料，先自己读代码、文档和知识，理清现状，直接提出 Track 分法和 Playbook 初稿给 Boss 确认，不要只列方向选项问 Boss 想先做什么。不要等 Boss 先开口，按 CoS 角色提示词和 skill 开始。"

// enqueueOnboardingKickoff claims the durable marker and, only for the single
// successful claim, queues the system/platform reminder to CoS. It runs after
// config.toml was saved and never waits for runtime delivery; a missing or
// stopped runtime cannot fail or block the settings save. Delivery failure is
// left to the existing delivery failure visibility/retry path.
func (a *App) enqueueOnboardingKickoff(ctx context.Context, cosID string) {
	if cosID == "" || a.dispatcher == nil {
		return
	}
	claimed, err := a.store.ClaimMeta(ctx, onboardingKickoffMetaKey, cosID+"@"+id.New("kick"))
	if err != nil {
		a.log.Warn("onboarding kickoff claim failed", "agentId", cosID, "error", err)
		return
	}
	if !claimed {
		return
	}
	snapshot := encodeNoticeSnapshot(noticeSnapshot{Text: onboardingKickoffText})
	a.dispatcher.enqueueSystemWithSnapshot(cosID, onboardingKickoffText, snapshot)
}
