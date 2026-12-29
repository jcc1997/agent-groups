package app

import (
	"context"

	"agent-groups/internal/platform/id"
)

// onboardingKickoffMetaKey is the durable "kickoff already sent/claimed"
// marker in the meta table. It survives Hub restarts and settings toggles, so
// repeated/concurrent completions never send a second CoS kickoff.
const onboardingKickoffMetaKey = "onboarding.kickoff"

// onboardingKickoffText is the bare event trigger delivered once to the CoS
// when onboarding.completed first flips false→true. The conversation/intake
// flow itself lives in the CoS skills (chat-requirements / kickoff-project),
// not in Hub code; no fake Boss/CoS message row is written.
const onboardingKickoffText = "[首次设置完成] 首次设置已经完成。"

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
