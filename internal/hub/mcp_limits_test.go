package hub

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type mcpHTTPResult struct {
	status int
	header http.Header
	body   map[string]any
}

// mcpDo posts one JSON-RPC request to /mcp. Empty session omits Mcp-Session-Id.
func mcpDo(t *testing.T, baseURL, token, session, method string, params any) mcpHTTPResult {
	t.Helper()
	result, err := mcpDoErr(baseURL, token, session, method, params)
	if err != nil {
		t.Fatalf("mcp %s: %v", method, err)
	}
	return result
}

func mcpDoErr(baseURL, token, session, method string, params any) (mcpHTTPResult, error) {
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return mcpHTTPResult{}, err
	}
	req, err := http.NewRequest(http.MethodPost, baseURL+"/mcp", strings.NewReader(string(raw)))
	if err != nil {
		return mcpHTTPResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return mcpHTTPResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	bodyRaw, err := io.ReadAll(resp.Body)
	if err != nil {
		return mcpHTTPResult{}, err
	}
	var decoded map[string]any
	if len(bodyRaw) > 0 {
		if err := json.Unmarshal(bodyRaw, &decoded); err != nil {
			return mcpHTTPResult{}, fmt.Errorf("decode response %q: %w", bodyRaw, err)
		}
	}
	return mcpHTTPResult{status: resp.StatusCode, header: resp.Header, body: decoded}, nil
}

func mcpInitialize(t *testing.T, baseURL, token string) string {
	t.Helper()
	r := mcpDo(t, baseURL, token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if r.status != http.StatusOK {
		t.Fatalf("initialize status=%d body=%v", r.status, r.body)
	}
	sid := r.header.Get("Mcp-Session-Id")
	if sid == "" {
		t.Fatalf("initialize did not return Mcp-Session-Id")
	}
	return sid
}

func mcpRPCCode(t *testing.T, r mcpHTTPResult) float64 {
	t.Helper()
	errObj, ok := r.body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing JSON-RPC error object in %v", r.body)
	}
	code, ok := errObj["code"].(float64)
	if !ok {
		t.Fatalf("missing JSON-RPC error code in %v", r.body)
	}
	return code
}

// SEC-5: repeated initialize for the same agent reuses one session instead of
// growing the session table without bound.
func TestMCPSessionReusedPerAgent(t *testing.T) {
	env := newTestEnv(t)
	env.hub.mcpRatePerSecond = 100000
	_, token, _ := env.createLeader("周", "fake", "")
	_, secondToken, _ := env.createLeader("李", "fake", "")

	sid := mcpInitialize(t, env.server.URL, token)
	for i := 0; i < 50; i++ {
		r := mcpDo(t, env.server.URL, token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18"})
		if r.status != http.StatusOK {
			t.Fatalf("initialize #%d status=%d body=%v", i, r.status, r.body)
		}
		if got := r.header.Get("Mcp-Session-Id"); got != sid {
			t.Fatalf("initialize #%d session=%q, want reused %q", i, got, sid)
		}
	}
	if got := env.hub.mcpSessionCount(); got != 1 {
		t.Fatalf("session count after 51 initializes = %d, want 1", got)
	}

	secondSID := mcpInitialize(t, env.server.URL, secondToken)
	if secondSID == sid {
		t.Fatalf("two agents received the same MCP session id %q", sid)
	}
	if got := env.hub.mcpSessionCount(); got != 2 {
		t.Fatalf("session count with two agents = %d, want 2", got)
	}
}

// Session ids are 128-bit random values, not predictable timestamp ids.
func TestMCPSessionIDUnpredictable(t *testing.T) {
	env := newTestEnv(t)
	env.hub.mcpRatePerSecond = 100000
	_, firstToken, _ := env.createLeader("周", "fake", "")
	_, secondToken, _ := env.createLeader("李", "fake", "")
	first := mcpInitialize(t, env.server.URL, firstToken)
	second := mcpInitialize(t, env.server.URL, secondToken)
	for _, sid := range []string{first, second} {
		if !strings.HasPrefix(sid, "sess_") {
			t.Fatalf("session id %q lacks sess_ prefix", sid)
		}
		raw, err := hex.DecodeString(strings.TrimPrefix(sid, "sess_"))
		if err != nil || len(raw) != 16 {
			t.Fatalf("session id %q is not 128-bit hex (err=%v, bytes=%d)", sid, err, len(raw))
		}
	}
	if first == second {
		t.Fatalf("two agents received identical session id %q", first)
	}
}

// SEC-5: an idle session expires after the TTL. A persistent runtime resuming
// with its old session id is still accepted (re-adopted) when the agent has no
// newer binding; repeated initialize after expiry mints a fresh id.
func TestMCPSessionTTLAndResume(t *testing.T) {
	env := newTestEnv(t)
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	env.hub.mcpNow = func() time.Time { return now }
	env.hub.mcpSessionTTL = 10 * time.Minute
	env.hub.mcpRatePerSecond = 100000
	_, token, _ := env.createLeader("周", "fake", "")

	sid := mcpInitialize(t, env.server.URL, token)
	now = now.Add(11 * time.Minute)
	resumed := mcpDo(t, env.server.URL, token, sid, "tools/list", nil)
	if resumed.status != http.StatusOK {
		t.Fatalf("tools/list after TTL with old session status=%d body=%v", resumed.status, resumed.body)
	}
	if got := env.hub.mcpSessionCount(); got != 1 {
		t.Fatalf("session count after TTL resume = %d, want 1", got)
	}

	now = now.Add(11 * time.Minute)
	fresh := mcpInitialize(t, env.server.URL, token)
	if fresh == sid {
		t.Fatalf("initialize after TTL reuse of expired session id %q", sid)
	}
	if got := env.hub.mcpSessionCount(); got != 1 {
		t.Fatalf("session count after re-initialize = %d, want 1", got)
	}
	// Once a fresh session is active, the expired old id must not be accepted.
	stale := mcpDo(t, env.server.URL, token, sid, "tools/list", nil)
	if stale.status != http.StatusUnauthorized {
		t.Fatalf("stale session after re-initialize status=%d, want 401", stale.status)
	}
}

// SEC-5: the session table is capped globally and evicts least-recently-used
// entries. An evicted agent's next initialize gets a fresh id; a recently used
// agent keeps its id.
func TestMCPSessionGlobalCapEvictsLRU(t *testing.T) {
	env := newTestEnv(t)
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	env.hub.mcpNow = func() time.Time { return now }
	env.hub.mcpSessionMax = 2
	env.hub.mcpRatePerSecond = 100000
	_, tokenA, _ := env.createLeader("周", "fake", "")
	_, tokenB, _ := env.createLeader("李", "fake", "")
	_, tokenC, _ := env.createLeader("王", "fake", "")

	sidA := mcpInitialize(t, env.server.URL, tokenA)
	now = now.Add(time.Second)
	sidB := mcpInitialize(t, env.server.URL, tokenB)
	now = now.Add(time.Second)
	// Touch A so B becomes the least recently used session.
	if r := mcpDo(t, env.server.URL, tokenA, sidA, "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("tools/list A status=%d body=%v", r.status, r.body)
	}
	now = now.Add(time.Second)
	sidC := mcpInitialize(t, env.server.URL, tokenC)
	if got := env.hub.mcpSessionCount(); got != 2 {
		t.Fatalf("session count after cap eviction = %d, want 2", got)
	}
	if r := mcpDo(t, env.server.URL, tokenA, sidA, "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("tools/list A after C init status=%d body=%v", r.status, r.body)
	}
	if againA := mcpInitialize(t, env.server.URL, tokenA); againA != sidA {
		t.Fatalf("initialize A after touch = %q, want still active %q", againA, sidA)
	}
	againC := mcpInitialize(t, env.server.URL, tokenC)
	if againC != sidC {
		t.Fatalf("initialize C = %q, want still active %q", againC, sidC)
	}
	// B was evicted as LRU, so its initialize allocates a new id.
	againB := mcpInitialize(t, env.server.URL, tokenB)
	if againB == sidB {
		t.Fatalf("initialize B reused evicted session id %q", sidB)
	}
	if got := env.hub.mcpSessionCount(); got != 2 {
		t.Fatalf("session count after re-initialize B = %d, want 2", got)
	}
}

func TestMCPSessionValidation(t *testing.T) {
	env := newTestEnv(t)
	env.hub.mcpRatePerSecond = 100000
	_, firstToken, _ := env.createLeader("周", "fake", "")
	_, secondToken, _ := env.createLeader("李", "fake", "")
	sid := mcpInitialize(t, env.server.URL, firstToken)

	// Missing header is tolerated for legacy clients (bearer token is identity).
	if r := mcpDo(t, env.server.URL, firstToken, "", "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("tools/list without session status=%d, want 200", r.status)
	}
	// Unknown session ids are rejected while the agent has an active binding.
	for _, bogus := range []string{"sess_bogus", "bad session id!", strings.Repeat("a", mcpSessionIDMaxLen+1)} {
		r := mcpDo(t, env.server.URL, firstToken, bogus, "tools/list", nil)
		if r.status != http.StatusUnauthorized {
			t.Fatalf("tools/list with bogus session %q status=%d, want 401", bogus, r.status)
		}
	}
	// Another agent's session id is never usable.
	if r := mcpDo(t, env.server.URL, secondToken, sid, "tools/list", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("cross-agent session status=%d, want 401", r.status)
	}
	if r := mcpDo(t, env.server.URL, firstToken, sid, "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("tools/list with own session status=%d, want 200", r.status)
	}
}

// SEC-5: initialize / tools/list / all MCP requests share a per-agent sliding
// window and return HTTP 429 + JSON-RPC error when exceeded; another agent is
// unaffected and the window recovers after one second.
func TestMCPRateLimit(t *testing.T) {
	env := newTestEnv(t)
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	env.hub.mcpNow = func() time.Time { return now }
	env.hub.mcpRatePerSecond = 3
	_, token, _ := env.createLeader("周", "fake", "")
	_, otherToken, _ := env.createLeader("李", "fake", "")

	if r := mcpDo(t, env.server.URL, token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18"}); r.status != http.StatusOK {
		t.Fatalf("initialize status=%d body=%v", r.status, r.body)
	}
	if r := mcpDo(t, env.server.URL, token, "", "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("tools/list #1 status=%d body=%v", r.status, r.body)
	}
	if r := mcpDo(t, env.server.URL, token, "", "tools/call", map[string]any{"name": "whoami", "arguments": map[string]any{}}); r.status != http.StatusOK {
		t.Fatalf("tools/call status=%d body=%v", r.status, r.body)
	}
	limited := mcpDo(t, env.server.URL, token, "", "tools/list", nil)
	if limited.status != http.StatusTooManyRequests {
		t.Fatalf("4th MCP request status=%d, want 429", limited.status)
	}
	if got := limited.header.Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}
	if code := mcpRPCCode(t, limited); code != -32000 {
		t.Fatalf("rate limit JSON-RPC code = %v, want -32000", code)
	}
	if limited.body["jsonrpc"] != "2.0" || limited.body["id"] != nil {
		t.Fatalf("rate limit JSON-RPC envelope = %v", limited.body)
	}
	// Per-agent: another agent is not throttled.
	if r := mcpDo(t, env.server.URL, otherToken, "", "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("other agent tools/list status=%d, want 200", r.status)
	}
	now = now.Add(time.Second)
	if r := mcpDo(t, env.server.URL, token, "", "tools/list", nil); r.status != http.StatusOK {
		t.Fatalf("tools/list after window recovery status=%d, want 200", r.status)
	}
}

// A normal runtime/adapter startup flow (initialize with session id →
// notifications/initialized → tools/list → tools/call) stays within defaults.
func TestMCPDefaultLimitsAllowAdapterFlow(t *testing.T) {
	env := newTestEnv(t)
	_, token, _ := env.createLeader("周", "fake", "")
	sid := mcpInitialize(t, env.server.URL, token)

	r := mcpDo(t, env.server.URL, token, sid, "notifications/initialized", nil)
	if r.status != http.StatusAccepted {
		t.Fatalf("notifications/initialized status=%d, want 202 body=%v", r.status, r.body)
	}
	r = mcpDo(t, env.server.URL, token, sid, "tools/list", nil)
	if r.status != http.StatusOK {
		t.Fatalf("tools/list status=%d body=%v", r.status, r.body)
	}
	if _, ok := r.body["result"].(map[string]any); !ok {
		t.Fatalf("tools/list missing result: %v", r.body)
	}
	r = mcpDo(t, env.server.URL, token, sid, "tools/call", map[string]any{
		"name": "whoami", "arguments": map[string]any{},
	})
	if r.status != http.StatusOK {
		t.Fatalf("tools/call status=%d body=%v", r.status, r.body)
	}
}

// SEC-5: global in-flight concurrency cap bound to /mcp handlers.
func TestMCPGlobalInFlightLimit(t *testing.T) {
	env := newTestEnv(t)
	env.hub.mcpRatePerSecond = 100000
	env.hub.mcpMaxInFlight = 1
	_, token, _ := env.createLeader("周", "fake", "")
	if !env.hub.acquireMCPInFlight() {
		t.Fatalf("could not reserve the single in-flight slot")
	}
	held := true
	defer func() {
		if held {
			env.hub.releaseMCPInFlight()
		}
	}()
	r := mcpDo(t, env.server.URL, token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if r.status != http.StatusTooManyRequests {
		t.Fatalf("request while slot busy status=%d, want 429", r.status)
	}
	if code := mcpRPCCode(t, r); code != -32000 {
		t.Fatalf("concurrency 429 JSON-RPC code = %v, want -32000", code)
	}
	env.hub.releaseMCPInFlight()
	held = false
	r = mcpDo(t, env.server.URL, token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if r.status != http.StatusOK {
		t.Fatalf("request after slot release status=%d, want 200", r.status)
	}
}

func TestMCPConcurrentSessionsAndRequestsRace(t *testing.T) {
	env := newTestEnv(t)
	env.hub.mcpRatePerSecond = 100000
	env.hub.mcpSessionMax = 3
	tokens := make([]string, 3)
	for i := range tokens {
		_, tok, _ := env.createLeader(fmt.Sprintf("agent%d", i), "fake", "")
		tokens[i] = tok
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(tokens)*4)
	for _, token := range tokens {
		for worker := 0; worker < 4; worker++ {
			wg.Add(1)
			go func(token string) {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					initRes, err := mcpDoErr(env.server.URL, token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18"})
					if err != nil {
						errCh <- err
						return
					}
					if initRes.status != http.StatusOK {
						errCh <- fmt.Errorf("initialize status=%d", initRes.status)
						return
					}
					sid := initRes.header.Get("Mcp-Session-Id")
					if sid == "" {
						errCh <- fmt.Errorf("initialize missing session id")
						return
					}
					listRes, err := mcpDoErr(env.server.URL, token, sid, "tools/list", nil)
					if err != nil {
						errCh <- err
						return
					}
					if listRes.status != http.StatusOK {
						errCh <- fmt.Errorf("tools/list status=%d", listRes.status)
						return
					}
				}
			}(token)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent MCP request: %v", err)
	}
	if got := env.hub.mcpSessionCount(); got > 3 {
		t.Fatalf("session count after concurrent load = %d, want <= 3", got)
	}
}
