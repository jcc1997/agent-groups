package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/runtime"
)

// wantToolCount is the production MCP tool surface per B1's contract:
// 52 - 4 (memory) + 6 knowledge_* + 2 meeting tools + 7 agent_* +
// 2 settings_* management tools = 65, plus issue_owner (ownership
// + delivery_requeue (F2 dead-letter recovery) + platform_skills_resync (embedded platform-skill resync)
// + node_list (machine/runtime model discovery) = 71 (notice_read deleted);
// 6-T2 replaced the 9 legacy issue-board tools (board_read + block_* + page_*)
// with board_read + board_edit (-7) = 64; issue 5 adds playbook_read,
// playbook_update, issue_list and work_overview (+4) = 68;
// issue 7 adds page_router (+1) = 69; issue 9 removes 7 legacy meeting/acceptance tools (-7) = 62;
// hub_search adds read-only chat/doc search (+1) = 63;
// token_usage adds cumulative token usage query (+1) = 64;
// manager runtime controls add agent_restart/continue/reset_session (+3) and
// worker_start/restart/continue/reset_session/archive (+5) = 72;
// skill_reset restores an overridden builtin platform skill (+1) = 73;
// issue 60 adds image_upload (+1) = 74;
// #92 P2 adds request_withdraw (submitter withdraws a pending handback, +1) = 75.
// issue 73 adds issue_docs_list/add/remove (+3) = 78;
// task_search adds cross-issue task query (+1) = 79;
// #92 P2b adds pending_requests (CoS unified pending-requests query, +1) = 80.
// #92 P2c adds attention (unified attention query, +1) = 81.
// #99 adds metrics_query (CoS-only dashboard metrics tool, +1) = 82.
// #70 T3 adds watchdog_create/list/update/cancel (+4) = 84.
// issue 54 compact adds agent_compact/worker_compact/agent_request_compact (+3) = 89.
// #128 T2 adds lead_time (CoS-only read-only lead time metrics tool, +1) = 90.
// #148 T3 adds patrol_status/patrol_run_start/patrol_run_end (+3) = 93.
const wantToolCount = 93

// fakeRuntime implements runtime.Port for HTTP/MCP tests.
type fakeRuntime struct {
	mu          sync.Mutex
	spawns      map[string]runtime.AgentSpec
	spawnCounts map[string]int
	sends       []fakeSend
	sendErr     error
	events      chan runtime.Event
}

type fakeSend struct {
	agentID string
	text    string
	mode    runtime.Mode
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{spawns: map[string]runtime.AgentSpec{}, spawnCounts: map[string]int{}, events: make(chan runtime.Event, 64)}
}

func (f *fakeRuntime) Spawn(_ context.Context, spec runtime.AgentSpec) error {
	f.mu.Lock()
	f.spawns[spec.AgentID] = spec
	f.spawnCounts[spec.AgentID]++
	f.mu.Unlock()
	f.events <- runtime.Event{Type: runtime.EventReady, AgentID: spec.AgentID, Status: shared.AgentIdle}
	return nil
}

func (f *fakeRuntime) spawnCountFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spawnCounts[agentID]
}

func (f *fakeRuntime) spawnSpecFor(agentID string) (runtime.AgentSpec, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	spec, ok := f.spawns[agentID]
	return spec, ok
}

func (f *fakeRuntime) Send(_ context.Context, agentID, text string, mode runtime.Mode) (runtime.Mode, error) {
	f.mu.Lock()
	err := f.sendErr
	if err == nil {
		f.sends = append(f.sends, fakeSend{agentID: agentID, text: text, mode: mode})
	}
	f.mu.Unlock()
	if err != nil {
		return "", err
	}
	return mode, nil
}

func (f *fakeRuntime) Cancel(context.Context, string) error { return nil }
func (f *fakeRuntime) Stop(context.Context, string) error   { return nil }
func (f *fakeRuntime) Events() <-chan runtime.Event         { return f.events }

func (f *fakeRuntime) sendsFor(agentID string) []fakeSend {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeSend, 0, len(f.sends))
	for _, s := range f.sends {
		if s.agentID == agentID {
			out = append(out, s)
		}
	}
	return out
}

type testEnv struct {
	t           *testing.T
	server      *httptest.Server
	hub         *Server
	app         *app.App
	store       *sqlite.Store
	rt          *fakeRuntime
	boss        string
	dir         string
	db          *sqlite.DB
	tokenAgents map[string]string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvOpts(t, nil)
}

func newTestEnvOpts(t *testing.T, mutate func(*app.Deps)) *testEnv {
	t.Helper()
	dir := t.TempDir()
	if err := config.WriteDefault(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatalf("write default config: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := db.NewStore()

	bossRaw, bossHash, gerr := token.Generate(token.KindBoss)
	if gerr != nil {
		t.Fatalf("generate boss token: %v", gerr)
	}
	if _, err := db.Exec(
		`INSERT INTO access_tokens (id, token_hash, kind, created_at) VALUES (?, ?, ?, ?)`,
		"tok_boss_test", bossHash, token.KindBoss, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert boss token: %v", err)
	}

	rt := newFakeRuntime()
	tracer, terr := obs.NewTracer(dir)
	if terr != nil {
		t.Fatalf("tracer: %v", terr)
	}
	t.Cleanup(func() {
		shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		_ = tracer.Shutdown(shutdown)
	})
	deps := app.Deps{
		Store:          store,
		Runtime:        rt,
		DataDir:        dir,
		Version:        "test",
		MCPURL:         "http://127.0.0.1:4517/mcp",
		DeliveryWindow: 20 * time.Millisecond,
		MCPQPS:         10000,
		ObsEnabled:     true,
		TurnRecords:    true,
		Metrics:        true,
		Knowledge:      files.NewKnowledgeWriter(dir),
		Boards:         boards.New(dir),
		Tracer:         tracer,
	}
	if mutate != nil {
		mutate(&deps)
	}
	a := app.New(deps)
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	t.Cleanup(func() {
		cancel()
		shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		a.Shutdown(shutdown)
	})

	s := New(Deps{Config: config.Default(), App: a, DataDir: dir, Version: "test", Tracer: tracer})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return &testEnv{t: t, server: ts, hub: s, app: a, store: store, rt: rt, boss: bossRaw, dir: dir, db: db, tokenAgents: map[string]string{}}
}

// do performs one JSON request and returns the HTTP status and decoded body.
func (e *testEnv) do(method, path, bearer string, body any) (int, map[string]any) {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("do request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var decoded map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &decoded); err != nil {
			e.t.Fatalf("decode response %q: %v", raw, err)
		}
	}
	return resp.StatusCode, decoded
}

func (e *testEnv) createLeader(name, runtimeName, model string) (agentID, mcpToken, roomID string) {
	e.t.Helper()
	createBody := map[string]any{"name": name, "runtime": runtimeName, "model": model}
	if runtimeName == shared.RuntimeDSH {
		// B7: DSH requires explicit model+provider; tests exercise the fake
		// runtime, so supply deterministic values.
		if model == "" {
			createBody["model"] = "test-model-dsh"
		}
		createBody["provider"] = "test-provider"
	}
	status, body := e.do(http.MethodPost, "/api/v1/agents", e.boss, createBody)
	if status != http.StatusOK {
		e.t.Fatalf("create leader status = %d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	agent := data["agent"].(map[string]any)
	agentID = agent["id"].(string)
	mcpToken = data["token"].(string)
	roomID = data["roomId"].(string)
	if agentID == "" || mcpToken == "" || roomID == "" {
		e.t.Fatalf("incomplete create response: %v", data)
	}
	e.tokenAgents[mcpToken] = agentID
	return agentID, mcpToken, roomID
}

// mcpCall performs one JSON-RPC call on /mcp with the agent token.
func (e *testEnv) mcpCall(token, method string, params any) map[string]any {
	e.t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		body["params"] = params
	}
	status, resp := e.do(http.MethodPost, "/mcp", token, body)
	if status != http.StatusOK {
		e.t.Fatalf("mcp %s status = %d resp=%v", method, status, resp)
	}
	if errObj, ok := resp["error"].(map[string]any); ok {
		e.t.Fatalf("mcp %s rpc error: %v", method, errObj)
	}
	return resp
}

// toolData executes one MCP tool call and returns (data, toolErrorPayload).
func (e *testEnv) toolData(token, tool string, args map[string]any) (any, map[string]any) {
	e.t.Helper()
	resp := e.mcpCall(token, "tools/call", map[string]any{"name": tool, "arguments": args})
	result := resp["result"].(map[string]any)
	content := result["content"].([]any)
	payload := map[string]any{}
	if len(content) > 0 {
		item := content[0].(map[string]any)
		text := item["text"].(string)
		if err := json.Unmarshal([]byte(text), &payload); err != nil {
			e.t.Fatalf("decode tool payload %q: %v", text, err)
		}
	}
	if payload["ok"] == true {
		return payload["data"], nil
	}
	errPayload, _ := payload["error"].(map[string]any)
	return nil, errPayload
}

// toolDataFull runs toolData and, when the MCP result spilled to a tmp file
// (existing 1KB inline cap), loads the complete JSON payload back.
func (e *testEnv) toolDataFull(token, tool string, args map[string]any) (any, map[string]any) {
	e.t.Helper()
	data, errPayload := e.toolData(token, tool, args)
	if errPayload != nil {
		return nil, errPayload
	}
	if m, ok := data.(map[string]any); ok && m["truncated"] == true {
		if dir, _ := m["tmpDir"].(string); dir != "" {
			raw, err := os.ReadFile(filepath.Join(dir, "output.txt"))
			if err == nil {
				var full any
				if json.Unmarshal(raw, &full) == nil {
					return full, nil
				}
			}
		}
	}
	return data, nil
}

// issueCreateLegacy creates an issue for pre-T2 hub fixtures: leader tokens
// used to create issues (with themselves as owner); T2 makes issue_create
// CoS-only, so leader fixtures route through the shared Boss HTTP create
// path with that leader as ownerAgentId. Non-leader calls stay on the tool.
func (e *testEnv) issueCreateLegacy(token string, args map[string]any) (any, map[string]any) {
	e.t.Helper()
	agentID := e.tokenAgents[token]
	if agentID != "" {
		ag, found, err := e.store.GetAgent(context.Background(), agentID)
		if err != nil {
			e.t.Fatalf("get issue_create actor: %v", err)
		}
		if found && ag.Role == shared.RoleLeader {
			copied := make(map[string]any, len(args)+1)
			for k, v := range args {
				copied[k] = v
			}
			if _, ok := copied["ownerAgentId"]; !ok {
				copied["ownerAgentId"] = agentID
			}
			projectID, _ := copied["projectId"].(string)
			status, body := e.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", e.boss, copied)
			if status != http.StatusOK {
				if errPayload, ok := body["error"].(map[string]any); ok {
					return nil, errPayload
				}
				return nil, body
			}
			data, _ := body["data"].(map[string]any)
			return data["issue"], nil
		}
	}
	return e.toolData(token, "issue_create", args)
}

// createProjectAsBoss creates a project through the Boss HTTP API (the
// non-MCP project-create path) and returns (project, errorPayload).
func (e *testEnv) createProjectAsBoss(args map[string]any) (any, map[string]any) {
	e.t.Helper()
	status, body := e.do(http.MethodPost, "/api/v1/projects", e.boss, args)
	if status != http.StatusOK {
		if errPayload, ok := body["error"].(map[string]any); ok {
			return nil, errPayload
		}
		return nil, body
	}
	data, _ := body["data"].(map[string]any)
	return data["project"], nil
}

func (e *testEnv) waitSends(agentID string, n int) []fakeSend {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sends := e.rt.sendsFor(agentID); len(sends) >= n {
			return sends
		}
		time.Sleep(5 * time.Millisecond)
	}
	return e.rt.sendsFor(agentID)
}

// readSSEFrame reads one SSE frame (data line) from the stream.
func contextWithCancel() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}

func newBufferedReader(resp *http.Response) *bufio.Reader { return bufio.NewReader(resp.Body) }

func readSSEFrame(t *testing.T, br *bufio.Reader, timeout time.Duration) (map[string]any, bool) {
	t.Helper()
	type result struct {
		ev  map[string]any
		err error
	}
	ch := make(chan result, 1)
	go func() {
		var data string
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				ch <- result{err: err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, "data: ") {
				data = strings.TrimPrefix(line, "data: ")
				continue
			}
			if line == "" && data != "" {
				var ev map[string]any
				if err := json.Unmarshal([]byte(data), &ev); err != nil {
					ch <- result{err: fmt.Errorf("decode sse data %q: %w", data, err)}
					return
				}
				ch <- result{ev: ev}
				return
			}
		}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("read sse frame: %v", r.err)
		}
		return r.ev, true
	case <-time.After(timeout):
		return nil, false
	}
}
