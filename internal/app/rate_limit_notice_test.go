package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func TestClassifyLastErrorKindRateLimited(t *testing.T) {
	if got := classifyLastErrorKind("RATE_LIMITED"); got != "rate_limited" {
		t.Fatalf("classifyLastErrorKind(RATE_LIMITED) = %q, want rate_limited", got)
	}
	if got := classifyLastErrorKind(" rate_limited "); got != "rate_limited" {
		t.Fatalf("classifyLastErrorKind(rate_limited) = %q, want rate_limited", got)
	}
}

// TestRateLimitedLastErrorAndNotice pins the end-to-end app path: a RATE_LIMITED
// runtime error event records lastErrorKind=rate_limited / lastErrorCode=RATE_LIMITED
// with an actionable message, and the agent.error notices to the Leader and CoS
// carry per-recipient hints naming only tools each role can call.
func TestRateLimitedLastErrorAndNotice(t *testing.T) {
	ctx := context.Background()
	env := newAppEnv(t)
	cosID, _ := env.seedCoS()
	leaderID, _, _ := env.createLeader("周")
	startIdle(t, env, leaderID)
	res, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "小周", Runtime: shared.RuntimeFake, Model: "gpt-5-codex",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID := res.Agent.ID
	startIdle(t, env, niumaID)

	const detail = "RATE_LIMITED: rate_limit_error: too many requests — 限流：平台不自动重试，可等待、错峰或换模型"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: niumaID, Status: shared.AgentError,
		Error: detail, ErrorCode: "RATE_LIMITED",
	}
	waitStatus(t, env, niumaID, shared.AgentError)
	waitErrorEventCount(t, env, niumaID, 1)

	got, err := env.app.GetAgentDetail(ctx, niumaID)
	if err != nil {
		t.Fatalf("get agent detail: %v", err)
	}
	if got.Agent.LastErrorKind != "rate_limited" || got.Agent.LastErrorCode != "RATE_LIMITED" {
		t.Fatalf("lastError kind/code = %q/%q, want rate_limited/RATE_LIMITED",
			got.Agent.LastErrorKind, got.Agent.LastErrorCode)
	}
	if !strings.Contains(got.Agent.LastError, "限流") || !strings.Contains(got.Agent.LastError, "不自动重试") {
		t.Fatalf("lastError message = %q, want rate-limit reason + hint", got.Agent.LastError)
	}

	for name, recipient := range map[string]string{"leader": leaderID, "cos": cosID} {
		waitUntil(t, "agent.error notice for "+name, func() bool {
			return len(agentErrorNotices(t, env, recipient)) == 1
		})
		n := agentErrorNotices(t, env, recipient)[0]
		var payload map[string]any
		if err := json.Unmarshal(n.Payload, &payload); err != nil {
			t.Fatalf("%s notice payload: %v", name, err)
		}
		if payload["kind"] != "rate_limited" || payload["code"] != "RATE_LIMITED" {
			t.Fatalf("%s notice kind/code = %v/%v, want rate_limited/RATE_LIMITED", name, payload["kind"], payload["code"])
		}
		msg, _ := payload["message"].(string)
		hint, _ := payload["hint"].(string)
		if !strings.Contains(msg, "限流") || !strings.Contains(msg, "不自动重试") {
			t.Fatalf("%s notice message = %q, want rate-limit reason + hint", name, msg)
		}
		// The hint is the short management-chain + skill reference (recovery
		// steps live in the role prompt/skill); it must be present and must
		// not enumerate tool names.
		guidanceContainsAll(t, name+" notice hint", hint, []string{"skill"}, noticeHintStepToolWords)
	}
}
