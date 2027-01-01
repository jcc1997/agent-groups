package hub

import (
	"net/http"
	"testing"
)

func TestLeadTimeHTTPRequiresBossTokenAndValidates(t *testing.T) {
	env := newTestEnv(t)
	_, agentToken, _ := env.createLeader("LT Leader", "fake", "")
	path := "/api/v1/metrics/lead-time"

	// No token -> 401 UNAUTHORIZED.
	if status, body := env.do(http.MethodGet, path, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET %s without token = %d %v, want 401", path, status, body)
	}
	// Agent token -> 403 FORBIDDEN (Boss-only surface).
	if status, body := env.do(http.MethodGet, path, agentToken, nil); status != http.StatusForbidden {
		t.Fatalf("GET %s with agent token = %d %v, want 403", path, status, body)
	}
	// Boss token -> 200 with the standard envelope and metrics payload.
	status, body := env.do(http.MethodGet, path, env.boss, nil)
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("GET %s with boss token = %d %v, want 200 ok", path, status, body)
	}
	data := dataOf(t, body)
	if data["range"] != "30d" || data["bucket"] != "day" {
		t.Fatalf("lead-time meta = %v, want range=30d bucket=day", data)
	}
	for _, key := range []string{"leadTime", "stages", "approvals", "taskCycle", "slowest", "basis"} {
		if _, ok := data[key]; !ok {
			t.Fatalf("lead-time data missing %q: %v", key, data)
		}
	}

	// Invalid range / bucket / top -> 400.
	for _, q := range []string{"?range=2d", "?bucket=month", "?top=abc", "?top=-1"} {
		if status, body := env.do(http.MethodGet, path+q, env.boss, nil); status != http.StatusBadRequest {
			t.Fatalf("GET %s%s = %d %v, want 400", path, q, status, body)
		}
	}
}
