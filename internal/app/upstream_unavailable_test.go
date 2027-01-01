package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func TestClassifyLastErrorKindUpstreamUnavailable(t *testing.T) {
	if got := classifyLastErrorKind("UPSTREAM_UNAVAILABLE"); got != "upstream_unavailable" {
		t.Fatalf("classifyLastErrorKind(UPSTREAM_UNAVAILABLE) = %q, want upstream_unavailable", got)
	}
	if got := classifyLastErrorKind(" upstream_unavailable "); got != "upstream_unavailable" {
		t.Fatalf("classifyLastErrorKind(upstream_unavailable) = %q, want upstream_unavailable", got)
	}
	// Existing #50 / #82 mappings are unchanged.
	if got := classifyLastErrorKind("RATE_LIMITED"); got != "rate_limited" {
		t.Fatalf("classifyLastErrorKind(RATE_LIMITED) = %q, want rate_limited", got)
	}
	if got := classifyLastErrorKind(runtime.CodeRuntimeInitTimeout); got != "init_timeout" {
		t.Fatalf("classifyLastErrorKind(%s) = %q, want init_timeout", runtime.CodeRuntimeInitTimeout, got)
	}
}

// agentUpstreamUnavailableNoticeHint must give CoS and Leader an actionable
// upstream-outage branch (no config+continue loop; back off/switch; impact
// surface lookups), distinct per recipient.
func TestUpstreamUnavailableNoticeHintPerRole(t *testing.T) {
	leaderHint := agentUpstreamUnavailableNoticeHint(shared.RoleNiuma, shared.RoleLeader)
	cosNiumaHint := agentUpstreamUnavailableNoticeHint(shared.RoleNiuma, shared.RoleCoS)
	cosLeaderHint := agentUpstreamUnavailableNoticeHint(shared.RoleLeader, shared.RoleCoS)
	wants := []string{"上游", "503", "不要按「修配置+continue」循环", "退避", "provider/model", "node_list", "error-events"}
	for name, hint := range map[string]string{
		"niuma->leader": leaderHint,
		"niuma->cos":    cosNiumaHint,
		"leader->cos":   cosLeaderHint,
	} {
		for _, want := range wants {
			if !strings.Contains(hint, want) {
				t.Fatalf("%s upstream hint missing %q: %s", name, want, hint)
			}
		}
	}
	if leaderHint == cosNiumaHint || cosNiumaHint == cosLeaderHint || leaderHint == cosLeaderHint {
		t.Fatalf("upstream hints must stay distinct per recipient: %q / %q / %q", leaderHint, cosNiumaHint, cosLeaderHint)
	}
	// Other kinds keep the general management-chain hints.
	if general := agentErrorNoticeHint(shared.RoleNiuma, shared.RoleLeader); strings.Contains(general, "上游") {
		t.Fatalf("general hint unexpectedly mentions upstream: %s", general)
	}
}

// End-to-end: an UPSTREAM_UNAVAILABLE error episode records
// lastErrorKind=upstream_unavailable and sends CoS/Leader notices with the
// upstream hint instead of the generic management-chain hint.
func TestUpstreamUnavailableLastErrorAndNotice(t *testing.T) {
	ctx := context.Background()
	env := newAppEnv(t)
	cosID, _ := env.seedCoS()
	leaderID, _, _ := env.createLeader("周")
	startIdle(t, env, leaderID)
	res, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "小周", Runtime: shared.RuntimeFake, Model: "deepseek-v4.1-flash",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID := res.Agent.ID
	startIdle(t, env, niumaID)

	const detail = "UPSTREAM_UNAVAILABLE: 503 no healthy upstream (upstream_status=503, provider=aip-mlp)"
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: niumaID, Status: shared.AgentError,
		Error: detail, ErrorCode: "UPSTREAM_UNAVAILABLE",
	}
	waitStatus(t, env, niumaID, shared.AgentError)
	waitErrorEventCount(t, env, niumaID, 1)

	got, err := env.app.GetAgentDetail(ctx, niumaID)
	if err != nil {
		t.Fatalf("get agent detail: %v", err)
	}
	if got.Agent.LastErrorKind != "upstream_unavailable" || got.Agent.LastErrorCode != "UPSTREAM_UNAVAILABLE" {
		t.Fatalf("lastError kind/code = %q/%q, want upstream_unavailable/UPSTREAM_UNAVAILABLE",
			got.Agent.LastErrorKind, got.Agent.LastErrorCode)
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
		if payload["kind"] != "upstream_unavailable" || payload["code"] != "UPSTREAM_UNAVAILABLE" {
			t.Fatalf("%s notice kind/code = %v/%v, want upstream_unavailable/UPSTREAM_UNAVAILABLE",
				name, payload["kind"], payload["code"])
		}
		hint, _ := payload["hint"].(string)
		for _, want := range []string{"上游", "不要按「修配置+continue」循环", "退避", "provider/model", "node_list", "error-events"} {
			if !strings.Contains(hint, want) {
				t.Fatalf("%s notice hint missing %q: %s", name, want, hint)
			}
		}
	}
}
