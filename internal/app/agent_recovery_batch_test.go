package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// callToolSpill calls a tool as actor and transparently reads the spilled tmp
// JSON when the result exceeds the 1KB inline cap.
func callToolSpill(t *testing.T, env *appEnv, actor, tool string, args any) (map[string]any, *shared.Error) {
	t.Helper()
	out, serr := env.callTool(actor, tool, args)
	if serr != nil {
		return nil, serr
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("%s result is not an object: %T", tool, out)
	}
	if truncated, _ := m["truncated"].(bool); truncated {
		dir, _ := m["tmpDir"].(string)
		file, _ := m["file"].(string)
		if dir == "" || file == "" {
			t.Fatalf("%s truncated without tmp file: %v", tool, m)
		}
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatalf("%s: read spilled result: %v", tool, err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("%s: decode spilled result: %v", tool, err)
		}
		return decoded, nil
	}
	return m, nil
}

func batchResultsOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["results"].([]any)
	if !ok {
		t.Fatalf("result missing results array: %v", out)
	}
	res := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		m, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("results item is not an object: %v", it)
		}
		res = append(res, m)
	}
	return res
}

func batchStringsOf(t *testing.T, out map[string]any, key string) []string {
	t.Helper()
	raw, ok := out[key].([]any)
	if !ok {
		t.Fatalf("result missing %s array: %v", key, out)
	}
	res := make([]string, 0, len(raw))
	for _, it := range raw {
		s, ok := it.(string)
		if !ok {
			t.Fatalf("%s item is not a string: %v", key, it)
		}
		res = append(res, s)
	}
	return res
}

// TestAgentContinueBatchExplicitRecoversAll pins the additive agentIds batch:
// both errored agents recover, results/continued/failed are consistent, ids are
// deduped and each continue is audited.
func TestAgentContinueBatchExplicitRecoversAll(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)
	managerInjectError(t, f.env, f.niumaB)
	beforeAudits := managerAuditCount(t, f.env, "agent.continue")

	out, serr := callToolSpill(t, f.env, f.cosID, "agent_continue", map[string]any{
		"agentIds": []string{f.niumaA, f.niumaA, f.niumaB}, // duplicate must collapse
	})
	if serr != nil {
		t.Fatalf("agent_continue batch: %v", serr)
	}
	results := batchResultsOf(t, out)
	if len(results) != 2 {
		t.Fatalf("results = %v, want 2 (deduped)", results)
	}
	for _, res := range results {
		if ok, _ := res["ok"].(bool); !ok {
			t.Fatalf("batch result not ok: %v", res)
		}
	}
	continued := batchStringsOf(t, out, "continued")
	if len(continued) != 2 || continued[0] != f.niumaA || continued[1] != f.niumaB {
		t.Fatalf("continued = %v, want [%s %s]", continued, f.niumaA, f.niumaB)
	}
	if failed, ok := out["failed"].([]any); !ok || len(failed) != 0 {
		t.Fatalf("failed = %v, want empty array", out["failed"])
	}
	if got := managerAuditCount(t, f.env, "agent.continue"); got != beforeAudits+2 {
		t.Fatalf("agent.continue audits = %d, want %d", got, beforeAudits+2)
	}
	for _, id := range []string{f.niumaA, f.niumaB} {
		if st := f.env.agent(id).Status; st != shared.AgentIdle {
			t.Fatalf("%s status = %q, want idle after batch continue", id, st)
		}
	}
	// The recovered agents no longer count as pending.
	if _, has := out["pendingNiuma"]; has {
		t.Fatalf("pendingNiuma should be absent after recovering all: %v", out["pendingNiuma"])
	}
}

// TestAgentContinueBatchPartialFailure pins that one bad target does not abort
// the rest of the batch and is reported with its error code.
func TestAgentContinueBatchPartialFailure(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)
	// niumaB is active (running): continue is rejected with CONFLICT.
	setAgentBusyForTest(t, f.env, f.niumaB)

	out, serr := callToolSpill(t, f.env, f.cosID, "agent_continue", map[string]any{
		"agentIds": []string{f.niumaA, f.niumaB},
	})
	if serr != nil {
		t.Fatalf("agent_continue partial batch: %v", serr)
	}
	results := batchResultsOf(t, out)
	if len(results) != 2 {
		t.Fatalf("results = %v, want 2", results)
	}
	byID := map[string]map[string]any{}
	for _, res := range results {
		id, _ := res["agentId"].(string)
		byID[id] = res
	}
	if ok, _ := byID[f.niumaA]["ok"].(bool); !ok {
		t.Fatalf("niumaA should succeed: %v", byID[f.niumaA])
	}
	if ok, _ := byID[f.niumaB]["ok"].(bool); ok {
		t.Fatalf("niumaB (running) should fail: %v", byID[f.niumaB])
	}
	if code, _ := byID[f.niumaB]["code"].(string); code != shared.CodeConflict {
		t.Fatalf("niumaB failure code = %q, want CONFLICT", code)
	}
	continued := batchStringsOf(t, out, "continued")
	if len(continued) != 1 || continued[0] != f.niumaA {
		t.Fatalf("continued = %v, want [%s]", continued, f.niumaA)
	}
	failed, ok := out["failed"].([]any)
	if !ok || len(failed) != 1 {
		t.Fatalf("failed = %v, want 1 item", out["failed"])
	}
	if code, _ := failed[0].(map[string]any)["code"].(string); code != shared.CodeConflict {
		t.Fatalf("failed[0].code = %q, want CONFLICT", code)
	}
}

// TestAgentContinueBatchBadArgs pins the BAD_ARG boundaries for the batch form.
func TestAgentContinueBatchBadArgs(t *testing.T) {
	f := newManagerFixture(t)
	many := make([]string, 0, maxBatchAgentIDs+1)
	for i := 0; i <= maxBatchAgentIDs; i++ {
		many = append(many, fmt.Sprintf("agent-%02d", i))
	}
	cases := []struct {
		name string
		args map[string]any
	}{
		{"agentId and agentIds together", map[string]any{"agentId": f.niumaA, "agentIds": []string{f.niumaB}}},
		{"empty agentIds", map[string]any{"agentIds": []string{}}},
		{"too many agentIds", map[string]any{"agentIds": many}},
		{"neither agentId nor agentIds", map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, serr := f.env.callTool(f.cosID, "agent_continue", tc.args); serr == nil || serr.Code != shared.CodeBadArg {
				t.Fatalf("agent_continue %v: want BAD_ARG, got %v", tc.args, serr)
			}
		})
	}
}

// TestAgentRestartBatchResults pins that agent_restart supports agentIds and
// returns per-item results plus audits.
func TestAgentRestartBatchResults(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)
	managerInjectError(t, f.env, f.niumaB)
	beforeAudits := managerAuditCount(t, f.env, "agent.restart")

	out, serr := callToolSpill(t, f.env, f.cosID, "agent_restart", map[string]any{
		"agentIds": []string{f.niumaA, f.niumaB},
	})
	if serr != nil {
		t.Fatalf("agent_restart batch: %v", serr)
	}
	results := batchResultsOf(t, out)
	if len(results) != 2 {
		t.Fatalf("restart results = %v, want 2", results)
	}
	for _, res := range results {
		if ok, _ := res["ok"].(bool); !ok {
			t.Fatalf("restart result not ok: %v", res)
		}
	}
	continued := batchStringsOf(t, out, "continued")
	if len(continued) != 2 {
		t.Fatalf("restart continued = %v, want 2", continued)
	}
	if got := managerAuditCount(t, f.env, "agent.restart"); got != beforeAudits+2 {
		t.Fatalf("agent.restart audits = %d, want %d", got, beforeAudits+2)
	}
}

// TestAgentContinuePendingNiumaHint pins the additive pendingNiuma/hint: a
// Niuma whose Leader is already non-error is listed; when both are in error it
// is not listed yet.
func TestAgentContinuePendingNiumaHint(t *testing.T) {
	t.Run("leader recovered, niuma still error", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.leaderA)
		managerInjectError(t, f.env, f.niumaA)

		// Recover the Leader: its Niuma is still in error and now waits on it.
		out, serr := callToolSpill(t, f.env, f.cosID, "agent_continue", map[string]any{
			"agentId": f.leaderA,
		})
		if serr != nil {
			t.Fatalf("agent_continue leader: %v", serr)
		}
		if st := f.env.agent(f.leaderA).Status; st == shared.AgentError {
			t.Fatalf("leader status = %q, want non-error after continue", st)
		}
		raw, ok := out["pendingNiuma"].([]any)
		if !ok || len(raw) != 1 {
			t.Fatalf("pendingNiuma = %v, want 1 item", out["pendingNiuma"])
		}
		item, _ := raw[0].(map[string]any)
		if item["agentId"] != f.niumaA || item["name"] != "Niuma A" ||
			item["leaderId"] != f.leaderA || item["leaderName"] != "Leader A" {
			t.Fatalf("pendingNiuma item = %v", item)
		}
		hint, _ := out["hint"].(string)
		for _, want := range []string{"仍有 1 个 Niuma", "Niuma A", "worker_continue", "不会自动 continue"} {
			if !strings.Contains(hint, want) {
				t.Fatalf("hint missing %q: %q", want, hint)
			}
		}
	})

	t.Run("leader still error is not listed", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.leaderA)
		managerInjectError(t, f.env, f.niumaA)

		// Touch an unrelated idle agent; leaderA/leaderB + niumaA stay as-is.
		out, serr := callToolSpill(t, f.env, f.cosID, "agent_continue", map[string]any{
			"agentId": f.leaderB,
		})
		if serr != nil {
			t.Fatalf("agent_continue leaderB: %v", serr)
		}
		if _, has := out["pendingNiuma"]; has {
			t.Fatalf("pendingNiuma should be absent while Leader is still error: %v", out["pendingNiuma"])
		}
		if _, has := out["hint"]; has {
			t.Fatalf("hint should be absent when pendingNiuma is empty: %v", out["hint"])
		}
	})
}

// TestAgentContinueSingleNoRegression pins the original single-agent return
// shape (agent/status/continued) is kept.
func TestAgentContinueSingleNoRegression(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)
	out, serr := callToolSpill(t, f.env, f.cosID, "agent_continue", map[string]any{
		"agentId": f.niumaA,
	})
	if serr != nil {
		t.Fatalf("single agent_continue: %v", serr)
	}
	if out["continued"] != true {
		t.Fatalf("single continued = %v, want true", out["continued"])
	}
	if _, ok := out["agent"].(map[string]any); !ok {
		t.Fatalf("single result missing agent object: %v", out)
	}
	if _, has := out["results"]; has {
		t.Fatalf("single result should not carry batch results: %v", out)
	}
}
