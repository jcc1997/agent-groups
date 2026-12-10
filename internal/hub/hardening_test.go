package hub

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestOriginCheckRejectsCrossOrigin(t *testing.T) {
	env := newTestEnv(t)

	doWithOrigin := func(origin string) int {
		req, err := http.NewRequest(http.MethodGet, env.server.URL+"/api/v1/health", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := doWithOrigin(""); got != http.StatusOK {
		t.Fatalf("no origin = %d, want 200", got)
	}
	if got := doWithOrigin("http://127.0.0.1:5173"); got != http.StatusOK {
		t.Fatalf("loopback origin = %d, want 200", got)
	}
	if got := doWithOrigin("https://evil.example.com"); got != http.StatusForbidden {
		t.Fatalf("cross origin = %d, want 403", got)
	}
}

func mcpRaw(t *testing.T, url, token, session, method string, params any) (int, map[string]any) {
	t.Helper()
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		payload["params"] = params
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, url+"/mcp", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	_ = resp.Body.Close()
	var decoded map[string]any
	return resp.StatusCode, decoded
}

func TestMCPHardeningSessions(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, _ := env.createLeader("周", "fake", "")
	_, secondToken, _ := env.createLeader("李", "fake", "")

	// initialize binds a session to the agent.
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18"}})
	req, err := http.NewRequest(http.MethodPost, env.server.URL+"/mcp", strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+leaderToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	_ = resp.Body.Close()
	session := resp.Header.Get("Mcp-Session-Id")
	if session == "" {
		t.Fatalf("initialize did not return Mcp-Session-Id")
	}

	callBody := map[string]any{"name": "whoami", "arguments": map[string]any{}}
	if status, _ := mcpRaw(t, env.server.URL, leaderToken, session, "tools/call", callBody); status != http.StatusOK {
		t.Fatalf("tools/call with valid session = %d, want 200", status)
	}
	if status, _ := mcpRaw(t, env.server.URL, leaderToken, "sess_bogus", "tools/call", callBody); status != http.StatusUnauthorized {
		t.Fatalf("tools/call with bogus session = %d, want 401", status)
	}
	// Another agent's token must not use this session (session binds agentId).
	if status, _ := mcpRaw(t, env.server.URL, secondToken, session, "tools/call", callBody); status != http.StatusUnauthorized {
		t.Fatalf("tools/call with mismatched agent session = %d, want 401", status)
	}
}

func TestSSEResyncOnStaleLastEventID(t *testing.T) {
	env := newTestEnv(t)
	// Overflow the 1024-event replay ring so Last-Event-ID=1 is evicted.
	for i := 0; i < 1030; i++ {
		env.app.Bus().Publish("system.notice", map[string]any{"n": i})
	}
	ctx, cancel := contextWithCancel()
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.server.URL+"/api/v1/events?after=1", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	br := newBufferedReader(resp)
	ev, ok := readSSEFrame(t, br, 2*time.Second)
	if !ok {
		t.Fatalf("no resync frame")
	}
	if ev["type"] != "system.notice" {
		t.Fatalf("first frame type = %v, want system.notice resync", ev["type"])
	}
	data := ev["data"].(map[string]any)
	if data["reason"] != "resync" {
		t.Fatalf("resync data = %v", data)
	}
}

func TestMetaObsBlock(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodGet, "/api/v1/meta", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("meta = %d", status)
	}
	data := body["data"].(map[string]any)
	obsBlock, ok := data["obs"].(map[string]any)
	if !ok {
		t.Fatalf("meta.obs missing: %v", data["obs"])
	}
	if obsBlock["enabled"] != true {
		t.Fatalf("obs.enabled = %v", obsBlock["enabled"])
	}
	logs := obsBlock["logs"].(map[string]any)
	for _, key := range []string{"hub", "adapter_tpl", "dsh_tpl"} {
		if path, _ := logs[key].(string); !strings.HasSuffix(path, ".log") && key != "adapter_tpl" && key != "dsh_tpl" {
			t.Fatalf("obs.logs.%s = %v", key, logs[key])
		}
	}
	if turnsDir, _ := obsBlock["turns_dir"].(string); !strings.HasSuffix(turnsDir, "logs/turns") {
		t.Fatalf("turns_dir = %v", obsBlock["turns_dir"])
	}
	if traces, _ := obsBlock["traces_file"].(string); !strings.HasSuffix(traces, "obs/traces.jsonl") {
		t.Fatalf("traces_file = %v", obsBlock["traces_file"])
	}
}

// helpers isolated to the hardening test keep the shared testenv imports clean.
var _ = io.Discard
var _ = fmt.Sprintf
var _ = shared.CodeForbidden
