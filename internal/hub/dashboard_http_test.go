package hub

import (
	"net/http"
	"testing"
)

func TestDashboardHTTPRequiresBossTokenAndReturnsData(t *testing.T) {
	env := newTestEnv(t)
	_, agentToken, _ := env.createLeader("Dash Leader", "fake", "")

	paths := []string{
		"/api/v1/dashboard/summary",
		"/api/v1/dashboard/leaders",
		"/api/v1/dashboard/series",
		"/api/v1/dashboard/pending",
	}

	for _, path := range paths {
		// No token -> 401 UNAUTHORIZED.
		if status, body := env.do(http.MethodGet, path, "", nil); status != http.StatusUnauthorized {
			t.Fatalf("GET %s without token = %d %v, want 401", path, status, body)
		}
		// Agent token -> 403 FORBIDDEN (Boss-only surface).
		if status, body := env.do(http.MethodGet, path, agentToken, nil); status != http.StatusForbidden {
			t.Fatalf("GET %s with agent token = %d %v, want 403", path, status, body)
		}
		// Boss token -> 200 with the standard envelope.
		status, body := env.do(http.MethodGet, path, env.boss, nil)
		if status != http.StatusOK || body["ok"] != true {
			t.Fatalf("GET %s with boss token = %d %v, want 200 ok", path, status, body)
		}
		if _, ok := body["data"].(map[string]any); !ok {
			t.Fatalf("GET %s data = %v, want object", path, body["data"])
		}
	}

	// The series endpoint exposes the three series arrays and rejects a bad range.
	status, body := env.do(http.MethodGet, "/api/v1/dashboard/series?range=24h", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("series 24h = %d %v", status, body)
	}
	data := dataOf(t, body)
	for _, key := range []string{"issueThroughput", "taskThroughput", "token"} {
		if _, ok := data[key].([]any); !ok {
			t.Fatalf("series data[%q] = %#v, want array", key, data[key])
		}
	}
	if data["granularity"] != "3h" || data["range"] != "24h" {
		t.Fatalf("series meta = %v", data)
	}

	if status, body := env.do(http.MethodGet, "/api/v1/dashboard/series?range=bogus", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("series bogus range = %d %v, want 400", status, body)
	}
}
