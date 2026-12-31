package hub

import (
	"net/http"
	"testing"
)

// TestPendingRequestsEndpoint covers GET /api/v1/pending-requests: boss-only,
// same read model as the CoS pending_requests MCP tool (empty list shape,
// query validation, auth).
func TestPendingRequestsEndpoint(t *testing.T) {
	env := newTestEnv(t)

	status, body := env.do(http.MethodGet, "/api/v1/pending-requests", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("pending-requests status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	if total, _ := data["total"].(float64); total != 0 {
		t.Fatalf("pending-requests total = %v, want 0", data["total"])
	}
	if limit, _ := data["limit"].(float64); limit != 20 {
		t.Fatalf("pending-requests limit = %v, want 20", data["limit"])
	}
	if items, ok := data["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("pending-requests items = %v, want []", data["items"])
	}

	// Filter validation surfaces as BAD_ARG (400).
	if status, _ := env.do(http.MethodGet, "/api/v1/pending-requests?kind=nope", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid kind status = %d, want 400", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/pending-requests?staleOnly=maybe", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid staleOnly status = %d, want 400", status)
	}

	// Boss-only: missing token 401, agent token 403.
	if status, _ := env.do(http.MethodGet, "/api/v1/pending-requests", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no-token status = %d, want 401", status)
	}
	status, created := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "Leader Pending", "runtime": "dsh", "model": "claude-haiku", "provider": "anthropic",
	})
	if status != http.StatusOK {
		t.Fatalf("create leader status = %d body=%v", status, created)
	}
	leaderToken := created["data"].(map[string]any)["token"].(string)
	if status, _ := env.do(http.MethodGet, "/api/v1/pending-requests", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("agent-token status = %d, want 403", status)
	}
}
