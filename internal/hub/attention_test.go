package hub

import (
	"net/http"
	"testing"
)

// TestAttentionEndpoint covers GET /api/v1/attention: boss-only, same read
// model as the CoS attention MCP tool (empty list shape, class filter
// validation, auth).
func TestAttentionEndpoint(t *testing.T) {
	env := newTestEnv(t)

	status, body := env.do(http.MethodGet, "/api/v1/attention", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("attention status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	if total, _ := data["total"].(float64); total != 0 {
		t.Fatalf("attention total = %v, want 0", data["total"])
	}
	if limit, _ := data["limit"].(float64); limit != 20 {
		t.Fatalf("attention limit = %v, want 20", data["limit"])
	}
	if items, ok := data["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("attention items = %v, want []", data["items"])
	}
	for _, class := range []string{"approval", "anomaly", "all"} {
		if status, _ := env.do(http.MethodGet, "/api/v1/attention?class="+class, env.boss, nil); status != http.StatusOK {
			t.Fatalf("class=%s status = %d, want 200", class, status)
		}
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/attention?class=nope", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid class status = %d, want 400", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/attention", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no-token status = %d, want 401", status)
	}
	status, created := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "Leader Attention", "runtime": "dsh", "model": "claude-haiku", "provider": "anthropic",
	})
	if status != http.StatusOK {
		t.Fatalf("create leader status = %d body=%v", status, created)
	}
	leaderToken := created["data"].(map[string]any)["token"].(string)
	if status, _ := env.do(http.MethodGet, "/api/v1/attention", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("agent-token status = %d, want 403", status)
	}
}
