package hub

import (
	"net/http"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func issueJoinToken(t *testing.T, env *testEnv) string {
	t.Helper()
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token status=%d body=%v", status, body)
	}
	return body["data"].(map[string]any)["token"].(string)
}

func joinBody(token, name string) map[string]any {
	return map[string]any{
		"token": token, "name": name, "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{}},
	}
}

// SEC-7: rapid /api/v1/nodes/join attempts are limited with 429 +
// Retry-After before body decoding; the rejected join token is not consumed
// and the same client can join again after the window passes.
func TestNodeJoinRateLimit(t *testing.T) {
	env := newTestEnv(t)
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	env.hub.joinNow = func() time.Time { return now }
	env.hub.joinRateLimit = 2
	env.hub.joinRateWindow = time.Minute

	tokens := []string{issueJoinToken(t, env), issueJoinToken(t, env), issueJoinToken(t, env)}
	for i := 0; i < 2; i++ {
		status, body := env.do(http.MethodPost, "/api/v1/nodes/join", "", joinBody(tokens[i], "node"))
		if status != http.StatusOK {
			t.Fatalf("join #%d status=%d body=%v", i+1, status, body)
		}
	}
	limitedStatus, limitedBody := env.do(http.MethodPost, "/api/v1/nodes/join", "", joinBody(tokens[2], "node"))
	if limitedStatus != http.StatusTooManyRequests {
		t.Fatalf("3rd join status=%d body=%v, want 429", limitedStatus, limitedBody)
	}
	// env.do does not expose headers; hit the endpoint directly for Retry-After.
	req, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/nodes/join", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("limited join: %v", err)
	}
	retryAfter := resp.Header.Get("Retry-After")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("4th join status=%d, want 429", resp.StatusCode)
	}
	if retryAfter != "60" {
		t.Fatalf("Retry-After = %q, want 60", retryAfter)
	}
	errPayload, _ := limitedBody["error"].(map[string]any)
	if errPayload["code"] != shared.CodeRateLimited {
		t.Fatalf("error code = %v, want %s", errPayload["code"], shared.CodeRateLimited)
	}

	// Window recovers: the third token was never consumed by the 429.
	now = now.Add(61 * time.Second)
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join", "", joinBody(tokens[2], "node"))
	if status != http.StatusOK {
		t.Fatalf("join after recovery status=%d body=%v", status, body)
	}
}

func TestNodeJoinRateLimitPerClientKey(t *testing.T) {
	s := New(Deps{})
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	s.joinNow = func() time.Time { return now }
	s.joinRateLimit = 1
	s.joinRateWindow = time.Minute

	if retry, ok := s.allowNodeJoin("10.0.0.1"); !ok || retry != 0 {
		t.Fatalf("first join allowed = %v retry=%d, want allowed", ok, retry)
	}
	if retry, ok := s.allowNodeJoin("10.0.0.1"); ok || retry != 60 {
		t.Fatalf("second join allowed = %v retry=%d, want blocked retry=60", ok, retry)
	}
	if _, ok := s.allowNodeJoin("10.0.0.2"); !ok {
		t.Fatalf("another client key was throttled")
	}
	now = now.Add(30 * time.Second)
	if retry, ok := s.allowNodeJoin("10.0.0.1"); ok || retry != 30 {
		t.Fatalf("half-window join allowed = %v retry=%d, want blocked retry=30", ok, retry)
	}
	now = now.Add(31 * time.Second)
	if _, ok := s.allowNodeJoin("10.0.0.1"); !ok {
		t.Fatalf("join after window recovery was still blocked")
	}
}

func TestNodeJoinClientKeyStripsPort(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "/api/v1/nodes/join", nil)
	req.RemoteAddr = "203.0.113.9:54321"
	if got := nodeJoinClientKey(req); got != "203.0.113.9" {
		t.Fatalf("client key = %q, want 203.0.113.9", got)
	}
	req.RemoteAddr = "203.0.113.9:1111"
	if nodeJoinClientKey(req) != "203.0.113.9" {
		t.Fatalf("client key changed with source port")
	}
}
