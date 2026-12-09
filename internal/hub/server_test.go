package hub

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

type testEnv struct {
	server *httptest.Server
	boss   string
	agent  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	bossRaw, bossHash := token.Generate(token.KindBoss)
	agentRaw, agentHash := token.Generate(token.KindAgent)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(
		`INSERT INTO access_tokens (id, token_hash, kind, created_at) VALUES (?, ?, ?, ?)`,
		id.New("tok"), bossHash, token.KindBoss, now,
	); err != nil {
		t.Fatalf("insert boss token: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO access_tokens (id, token_hash, kind, agent_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		id.New("tok"), agentHash, token.KindAgent, nil, now,
	); err != nil {
		t.Fatalf("insert agent token: %v", err)
	}

	s := New(Deps{Config: config.Default(), DB: db, DataDir: dir, Version: "test"})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return &testEnv{server: ts, boss: bossRaw, agent: agentRaw}
}

func (e *testEnv) do(t *testing.T, method, path, bearer string, body []byte) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, e.server.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var decoded map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("decode response %q: %v", raw, err)
		}
	}
	return resp, decoded
}

func TestHealthIsPublic(t *testing.T) {
	env := newTestEnv(t)
	resp, body := env.do(t, http.MethodGet, "/api/v1/health", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if body["ok"] != true {
		t.Fatalf("ok = %v, want true", body["ok"])
	}
}

func TestMetaRequiresBossToken(t *testing.T) {
	env := newTestEnv(t)

	resp, _ := env.do(t, http.MethodGet, "/api/v1/meta", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d, want 401", resp.StatusCode)
	}

	resp, _ = env.do(t, http.MethodGet, "/api/v1/meta", env.agent, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("agent token: status = %d, want 403", resp.StatusCode)
	}

	resp, body := env.do(t, http.MethodGet, "/api/v1/meta", env.boss, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("boss token: status = %d, want 200", resp.StatusCode)
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("data missing: %v", body)
	}
	if data["db_schema_version"].(float64) != float64(sqlite.LatestVersion) {
		t.Fatalf("db_schema_version = %v, want %d", data["db_schema_version"], sqlite.LatestVersion)
	}
}

func TestMCPRequiresAgentToken(t *testing.T) {
	env := newTestEnv(t)
	initBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`)

	resp, _ := env.do(t, http.MethodPost, "/mcp", "", initBody)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d, want 401", resp.StatusCode)
	}
	resp, _ = env.do(t, http.MethodPost, "/mcp", env.boss, initBody)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("boss token: status = %d, want 403", resp.StatusCode)
	}
	resp, body := env.do(t, http.MethodPost, "/mcp", env.agent, initBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("agent token: status = %d, want 200", resp.StatusCode)
	}
	result, ok := body["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing: %v", body)
	}
	if result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("protocolVersion = %v", result["protocolVersion"])
	}
	if resp.Header.Get("Mcp-Session-Id") == "" {
		t.Fatalf("missing Mcp-Session-Id header")
	}
}

func TestMCPToolsListEmptyAndCallFails(t *testing.T) {
	env := newTestEnv(t)

	resp, body := env.do(t, http.MethodPost, "/mcp", env.agent, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status = %d", resp.StatusCode)
	}
	result := body["result"].(map[string]any)
	if tools, ok := result["tools"].([]any); !ok || len(tools) != 0 {
		t.Fatalf("tools = %v, want empty array", result["tools"])
	}

	_, body = env.do(t, http.MethodPost, "/mcp", env.agent, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`))
	result = body["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("tools/call isError = %v, want true", result["isError"])
	}
}

func TestMCPUnknownMethodReturnsJSONRPCError(t *testing.T) {
	env := newTestEnv(t)
	_, body := env.do(t, http.MethodPost, "/mcp", env.agent, []byte(`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`))
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("error missing: %v", body)
	}
	if errObj["code"].(float64) != -32601 {
		t.Fatalf("error code = %v, want -32601", errObj["code"])
	}
}
