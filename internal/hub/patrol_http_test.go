package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// TestPatrolHTTPAuthAndShape covers GET /api/v1/patrol/status: no token 401, a
// non-boss agent token 403, and the Boss read-model shape (same source as the
// CoS-only patrol_status tool).
func TestPatrolHTTPAuthAndShape(t *testing.T) {
	e := newTestEnv(t)
	leaderID, leaderToken, _ := e.createLeader("Leader H", "fake", "")

	if status, _ := e.do(http.MethodGet, "/api/v1/patrol/status", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no-token GET status = %d, want 401", status)
	}
	if status, _ := e.do(http.MethodGet, "/api/v1/patrol/status", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("agent-token GET status = %d, want 403", status)
	}

	ctx := context.Background()
	nowStr := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	if err := e.store.UpsertPatrolState(ctx, shared.PatrolState{
		Key:            work.PatrolKey(work.PatrolRuleReadyUnclaimed, "iss_x"),
		Rule:           work.PatrolRuleReadyUnclaimed,
		SubjectID:      "iss_x",
		TargetAgentID:  leaderID,
		FirstSeenAt:    nowStr,
		LastNotifiedAt: nowStr,
		NotifyCount:    1,
		UpdatedAt:      nowStr,
	}); err != nil {
		t.Fatalf("seed patrol state: %v", err)
	}
	if err := e.store.CreatePatrolRun(ctx, shared.PatrolRun{
		ID:        "prun_http",
		Kind:      "release",
		Name:      "release 1.0",
		Status:    shared.PatrolRunRunning,
		StartedAt: nowStr,
		UpdatedAt: nowStr,
	}); err != nil {
		t.Fatalf("seed patrol run: %v", err)
	}

	status, resp := e.do(http.MethodGet, "/api/v1/patrol/status", e.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss GET status = %d resp=%v", status, resp)
	}
	data, ok := resp["data"].(map[string]any)
	if !ok {
		t.Fatalf("data is not an object: %v", resp)
	}
	for _, key := range []string{
		"enabled", "intervalSeconds", "cooldownSeconds", "quietWindow", "inQuietWindow",
		"thresholds", "lastTickAt", "nextTickAt", "findings", "runs", "watchdogs",
	} {
		if _, ok := data[key]; !ok {
			t.Fatalf("patrol status missing %q: %v", key, data)
		}
	}
	if _, ok := data["enabled"].(bool); !ok {
		t.Fatalf("enabled = %v, want bool", data["enabled"])
	}
	if _, ok := data["intervalSeconds"].(float64); !ok {
		t.Fatalf("intervalSeconds = %v, want number", data["intervalSeconds"])
	}

	thresholds, _ := data["thresholds"].(map[string]any)
	for _, key := range []string{
		"readyAfterSeconds", "taskIdleAfterSeconds", "taskStaleAfterSeconds", "pendingAfterSeconds",
		"agentAfterSeconds", "noticeBacklogCount", "noticeBacklogAfterSeconds", "releaseAfterSeconds",
	} {
		if _, ok := thresholds[key].(float64); !ok {
			t.Fatalf("thresholds.%s = %v, want number", key, thresholds[key])
		}
	}

	findings, _ := data["findings"].([]any)
	if len(findings) != 1 {
		t.Fatalf("findings = %v, want 1", findings)
	}
	finding := findings[0].(map[string]any)
	if finding["rule"] != work.PatrolRuleReadyUnclaimed || finding["targetAgentId"] != leaderID ||
		finding["notifyCount"] != float64(1) {
		t.Fatalf("finding = %v", finding)
	}
	if until, _ := finding["cooldownUntil"].(string); until == "" {
		t.Fatalf("finding cooldownUntil missing: %v", finding)
	}

	runs, _ := data["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs = %v, want 1", runs)
	}
	run := runs[0].(map[string]any)
	if run["id"] != "prun_http" || run["name"] != "release 1.0" || run["status"] != shared.PatrolRunRunning {
		t.Fatalf("run = %v", run)
	}

	watchdogs, ok := data["watchdogs"].(map[string]any)
	if !ok {
		t.Fatalf("watchdogs = %v, want object", data["watchdogs"])
	}
	for _, key := range []string{"total", "active", "paused", "recent"} {
		if _, ok := watchdogs[key]; !ok {
			t.Fatalf("watchdogs missing %q: %v", key, watchdogs)
		}
	}
	if strings.Contains(mustJSON(t, resp), "callbackSecretHash") {
		t.Fatalf("patrol status leaked a watchdog secret hash: %s", mustJSON(t, resp))
	}

	// Disabling patrol flips enabled=false and clears nextTickAt.
	if status, resp := e.do(http.MethodPatch, "/api/v1/settings", e.boss, map[string]any{
		"patrol": map[string]any{"enabled": false},
	}); status != http.StatusOK {
		t.Fatalf("PATCH settings status = %d resp=%v", status, resp)
	}
	status, resp = e.do(http.MethodGet, "/api/v1/patrol/status", e.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss GET after disable status = %d", status)
	}
	data = resp["data"].(map[string]any)
	if data["enabled"] != false {
		t.Fatalf("enabled after disable = %v, want false", data["enabled"])
	}
	if data["nextTickAt"] != "" {
		t.Fatalf("nextTickAt after disable = %v, want empty", data["nextTickAt"])
	}
}
