package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func TestConfigAuditsAndRollback(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()

	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"prompt":"第一版"}`)); err != nil {
		t.Fatalf("patch 1: %v", err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"prompt":"第二版"}`)); err != nil {
		t.Fatalf("patch 2: %v", err)
	}
	audits, err := env.app.BossConfigAudits(ctx, leaderID, 10)
	if err != nil || len(audits) < 2 {
		t.Fatalf("audits = %+v err=%v", audits, err)
	}
	// find the audit whose After snapshot has 第一版 (rollback target).
	var targetID string
	for _, audit := range audits {
		if strings.Contains(string(audit.After), "第一版") {
			targetID = audit.ID
		}
	}
	if targetID == "" {
		t.Fatalf("audit with first config version not found: %+v", audits)
	}
	if _, err := env.app.BossConfigRollback(ctx, leaderID, targetID, false); err == nil {
		t.Fatalf("rollback without confirm must fail")
	}
	if _, err := env.app.BossConfigRollback(ctx, leaderID, "audit_missing", true); err == nil {
		t.Fatalf("rollback with unknown audit must fail")
	}
	detail, err := env.app.BossConfigRollback(ctx, leaderID, targetID, true)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if !strings.Contains(string(detail.Config), "第一版") {
		t.Fatalf("rolled-back config = %s", detail.Config)
	}
	auditsAfter, _ := env.app.BossConfigAudits(ctx, leaderID, 10)
	if len(auditsAfter) <= len(audits) {
		t.Fatalf("rollback must write a new audit row: %d -> %d", len(audits), len(auditsAfter))
	}
	var rollbackAudit *shared.ConfigAudit
	for i := range auditsAfter {
		audit := auditsAfter[i]
		if audit.ID != targetID && audit.ChangedBy == "boss" && strings.Contains(string(audit.After), "第一版") {
			rollbackAudit = &audit
			break
		}
	}
	if rollbackAudit == nil {
		t.Fatalf("rollback audit row not found: %+v", auditsAfter)
	}
}

func TestKnowledgeIncrementalFTS(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	proj, _ := env.callTool(leaderID, "project_create", map[string]any{"name": "kb"})
	projectID := proj.(map[string]any)["id"].(string)
	if _, toolErr := env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "inc.md",
		"content": "# inc\nunique_fts_token_abc lives here\n",
	}); toolErr != nil {
		t.Fatalf("kb_write: %v", toolErr)
	}
	// No kb_index call: the incremental hook must make the row searchable.
	found, toolErr := env.callTool(leaderID, "kb_search", map[string]any{
		"projectId": projectID, "query": "unique_fts_token_abc",
	})
	if toolErr != nil || len(found.(map[string]any)["hits"].([]any)) != 1 {
		t.Fatalf("incremental search = %v err=%v", found, toolErr)
	}
	if _, toolErr := env.callTool(leaderID, "kb_delete", map[string]any{
		"projectId": projectID, "path": "inc.md",
	}); toolErr != nil {
		t.Fatalf("kb_delete: %v", toolErr)
	}
	after, toolErr := env.callTool(leaderID, "kb_search", map[string]any{
		"projectId": projectID, "query": "unique_fts_token_abc",
	})
	if toolErr != nil || len(after.(map[string]any)["hits"].([]any)) != 0 {
		t.Fatalf("search after delete = %v err=%v", after, toolErr)
	}
	_ = ctx
}

func TestMetricsRuntimeRestartsFromFatalEvents(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	env.rt.events <- runtime.Event{Type: runtime.EventFatal, AgentID: leaderID, Error: "boom"}
	time.Sleep(30 * time.Millisecond)
	env.app.WriteMetricsSnapshot(context.Background())
	raw, err := os.ReadFile(filepath.Join(env.dir, "obs", "metrics.jsonl"))
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	var snapshot map[string]any
	lastLine := strings.Split(strings.TrimSpace(string(raw)), "\n")
	_ = json.Unmarshal([]byte(lastLine[len(lastLine)-1]), &snapshot)
	restarts := snapshot["runtimeRestarts"].(map[string]any)
	if restarts["dsh"].(float64) < 1 {
		t.Fatalf("runtimeRestarts = %v, want dsh>=1 from fatal event", restarts)
	}
}
