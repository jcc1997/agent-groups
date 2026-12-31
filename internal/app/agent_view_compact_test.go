package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// seedCompactIntent writes a compact intent directly into the in-memory map
// so view-projection tests stay deterministic (no runtime compaction involved).
func seedCompactIntent(env *appEnv, agentID string, intent compactIntent) {
	env.app.compactMu.Lock()
	env.app.compactIntents[agentID] = intent
	env.app.compactMu.Unlock()
}

// TestAgentViewCompactFieldsProjection pins #54 C4: worker_list / agent_get
// expose the additive compactState/compactAt/compactReason fields, omit them
// when there is no intent, and scrub the failure reason in the view.
func TestAgentViewCompactFieldsProjection(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	cosID, _ := env.seedCoS()
	leaderID, _, _ := env.createLeader("Leader A")
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "Niuma A"})
	waitStatus(t, env, niumaID, shared.AgentIdle)

	// No intent: none of the compact keys appear in the agent JSON.
	before, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	rawBefore, _ := json.Marshal(before.Agent)
	for _, key := range []string{"compactState", "compactAt", "compactReason"} {
		if strings.Contains(string(rawBefore), key) {
			t.Fatalf("agent without a compact intent exposes %q: %s", key, rawBefore)
		}
	}

	// Running intent on the leader: state + at (no reason).
	seedCompactIntent(env, leaderID, compactIntent{
		State:       compactStateRunning,
		RequestedBy: shared.BossMemberID,
		UpdatedAt:   "2026-12-30T01:02:03Z",
	})
	detail, err := env.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	if detail.Agent.CompactState != compactStateRunning || detail.Agent.CompactAt != "2026-12-30T01:02:03Z" {
		t.Fatalf("leader compact projection = state:%q at:%q, want running/2026-12-30T01:02:03Z",
			detail.Agent.CompactState, detail.Agent.CompactAt)
	}
	if detail.Agent.CompactReason != "" {
		t.Fatalf("running compact projection has reason %q, want empty", detail.Agent.CompactReason)
	}
	raw, _ := json.Marshal(detail.Agent)
	if !strings.Contains(string(raw), `"compactState":"running"`) ||
		!strings.Contains(string(raw), `"compactAt":"2026-12-30T01:02:03Z"`) {
		t.Fatalf("agent JSON missing compact fields: %s", raw)
	}
	if strings.Contains(string(raw), `"compactReason"`) {
		t.Fatalf("running compact should not emit compactReason: %s", raw)
	}

	// agent_get (CoS -> Leader) exposes the same additive fields.
	// agent_get's payload can exceed the 1KB inline tool-result cap, which
	// wraps the response in {truncated,...}; callToolFull loads the complete
	// JSON back from the tmp file.
	got, serr := env.callToolFull(cosID, "agent_get", map[string]any{"agentId": leaderID})
	if serr != nil {
		t.Fatalf("agent_get: %v", serr)
	}
	detailMap, _ := got.(map[string]any)
	agentView, _ := detailMap["agent"].(map[string]any)
	if agentView["compactState"] != compactStateRunning ||
		agentView["compactAt"] != "2026-12-30T01:02:03Z" {
		t.Fatalf("agent_get compact fields = state:%v at:%v", agentView["compactState"], agentView["compactAt"])
	}

	// Failed intent with a token-bearing reason: worker_list shows the state
	// and a scrubbed reason.
	seedCompactIntent(env, niumaID, compactIntent{
		State:       compactStateFailed,
		RequestedBy: leaderID,
		Reason:      "boom aga_secret_token_123 while compacting",
		UpdatedAt:   "2026-12-30T01:05:00Z",
	})
	workers, serr := env.callToolFull(leaderID, "worker_list", map[string]any{})
	if serr != nil {
		t.Fatalf("worker_list: %v", serr)
	}
	items, _ := workers.(map[string]any)["workers"].([]any)
	if len(items) != 1 {
		t.Fatalf("worker_list items = %v, want 1", workers)
	}
	item, _ := items[0].(map[string]any)
	wagent, _ := item["agent"].(map[string]any)
	if wagent["compactState"] != compactStateFailed {
		t.Fatalf("worker_list compactState = %v, want failed", wagent["compactState"])
	}
	if wagent["compactAt"] != "2026-12-30T01:05:00Z" {
		t.Fatalf("worker_list compactAt = %v, want 2026-12-30T01:05:00Z", wagent["compactAt"])
	}
	reason, _ := wagent["compactReason"].(string)
	if reason == "" || !strings.Contains(reason, "boom") {
		t.Fatalf("worker_list compactReason = %q, want the boom diagnostic", reason)
	}
	if strings.Contains(reason, "aga_secret_token_123") || !strings.Contains(reason, "***") {
		t.Fatalf("worker_list compactReason not scrubbed: %q", reason)
	}

	// The detail projection scrubs as well.
	ndetail, err := env.app.GetAgentDetail(ctx, niumaID)
	if err != nil {
		t.Fatalf("GetAgentDetail(niuma): %v", err)
	}
	if strings.Contains(ndetail.Agent.CompactReason, "aga_secret_token_123") ||
		!strings.Contains(ndetail.Agent.CompactReason, "***") {
		t.Fatalf("niuma detail compactReason not scrubbed: %q", ndetail.Agent.CompactReason)
	}
}
