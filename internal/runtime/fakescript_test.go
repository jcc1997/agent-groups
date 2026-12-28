package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// mock MCP server for script tests
// ---------------------------------------------------------------------------

type scriptIdentity struct {
	Role        string
	DisplayName string
}

type scriptToolCall struct {
	Token string
	Name  string
	Args  map[string]any
	At    time.Time
}

type scriptMCP struct {
	mu         sync.Mutex
	identities map[string]scriptIdentity // token -> identity
	handlers   map[string]func(args map[string]any) (any, error)
	calls      []scriptToolCall
	msgSeq     int
}

func newScriptMCP() *scriptMCP {
	return &scriptMCP{
		identities: map[string]scriptIdentity{},
		handlers:   map[string]func(args map[string]any) (any, error){},
	}
}

func (s *scriptMCP) handle(name string, fn func(args map[string]any) (any, error)) {
	s.mu.Lock()
	s.handlers[name] = fn
	s.mu.Unlock()
}

func (s *scriptMCP) callsFor(name string) []scriptToolCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]scriptToolCall, 0, len(s.calls))
	for _, c := range s.calls {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

func (s *scriptMCP) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		token := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var result any = map[string]any{}
		isError := false
		if rpc.Method == "tools/call" {
			payload := s.dispatch(token, rpc.Params.Name, rpc.Params.Arguments, &isError)
			text, _ := json.Marshal(payload)
			result = map[string]any{
				"content":           []any{map[string]any{"type": "text", "text": string(text)}},
				"structuredContent": payload,
				"isError":           isError,
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (s *scriptMCP) dispatch(token, name string, args map[string]any, isError *bool) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	s.mu.Lock()
	s.calls = append(s.calls, scriptToolCall{Token: token, Name: name, Args: args, At: time.Now()})
	ident := s.identities[token]
	handler := s.handlers[name]
	s.mu.Unlock()

	switch name {
	case "whoami":
		if ident.DisplayName == "" && ident.Role == "" {
			*isError = true
			return map[string]any{"ok": false, "error": map[string]any{"code": "UNAUTHORIZED", "message": "unknown token"}}
		}
		return map[string]any{"ok": true, "data": map[string]any{
			"role": ident.Role, "displayName": ident.DisplayName, "currentRoomId": "room-1",
		}}
	case "room_say":
		s.mu.Lock()
		s.msgSeq++
		seq := s.msgSeq
		s.mu.Unlock()
		return map[string]any{"ok": true, "data": map[string]any{
			"messages": []any{map[string]any{"id": fmt.Sprintf("msg-%d", seq), "content": []any{sayText(args)}}},
		}}
	}
	if handler == nil {
		*isError = true
		return map[string]any{"ok": false, "error": map[string]any{"code": "TOOL_NOT_FOUND", "message": "unknown tool: " + name}}
	}
	data, err := handler(args)
	if err != nil {
		return map[string]any{"ok": false, "error": map[string]any{"code": "TOOL_FAILED", "message": err.Error()}}
	}
	return map[string]any{"ok": true, "data": data}
}

func (s *scriptMCP) register(token, role, display string) {
	s.mu.Lock()
	s.identities[token] = scriptIdentity{Role: role, DisplayName: display}
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func writeScript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return path
}

func setScriptEnv(t *testing.T, content, speed string) string {
	t.Helper()
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	t.Setenv("AG_FAKE_SCRIPT_SPEED", speed)
	path := writeScript(t, content)
	t.Setenv("AG_FAKE_SCRIPT", path)
	return path
}

func newScriptManagerAt(t *testing.T, dataDir string) *Manager {
	t.Helper()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}
	m := NewManager(ManagerDeps{
		DataDir:        dataDir,
		Version:        "test",
		Logger:         testLogger(),
		SkipDSHInstall: true,
		ReadyTimeout:   5 * time.Second,
		StopTimeout:    2 * time.Second,
		RequestTimeout: 2 * time.Second,
	})
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return m
}

func spawnScriptAgent(t *testing.T, m *Manager, mcpURL, id string) {
	t.Helper()
	spec := specFor("fake", id)
	spec.MCPURL = mcpURL
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn %s: %v", id, err)
	}
}

func readScriptLogLines(t *testing.T, dataDir string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, fakeScriptLogFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read script log: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		out = append(out, row)
	}
	return out
}

func logErrors(lines []map[string]any) []map[string]any {
	var out []map[string]any
	for _, row := range lines {
		if ok, _ := row["ok"].(bool); !ok {
			out = append(out, row)
		}
	}
	return out
}

func waitForScript(t *testing.T, sink *eventSink, timeout time.Duration, pred func(Event) bool) Event {
	t.Helper()
	return sink.waitFor(t, timeout, pred)
}

func waitForFinishedCount(t *testing.T, sink *eventSink, agentID string, n int, timeout time.Duration) []Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var finished []Event
		for _, ev := range sink.all() {
			if ev.AgentID == agentID && ev.Type == EventTurnFinished {
				finished = append(finished, ev)
			}
		}
		if len(finished) >= n {
			return finished
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("agent %s turn.finished count did not reach %d within %s; events: %s", agentID, n, timeout, describeEvents(sink.all()))
	return nil
}

func waitForLog(t *testing.T, dataDir string, timeout time.Duration, pred func([]map[string]any) bool) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		lines := readScriptLogLines(t, dataDir)
		if pred(lines) {
			return lines
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("script log condition not met within %s; lines=%v", timeout, readScriptLogLines(t, dataDir))
	return nil
}

// ---------------------------------------------------------------------------
// parsing
// ---------------------------------------------------------------------------

func TestFakeScriptLoadErrorsCarryLineNumbers(t *testing.T) {
	cases := []struct {
		name     string
		script   string
		line     string
		contains []string
	}{
		{
			name:   "two action keys in one step",
			script: "CoS:\n  - - wait: 1s\n      room_say: hi\n",
			line:   ":3:", contains: []string{"more than one", "room_say"},
		},
		{
			name:   "conditional key rejected",
			script: "CoS:\n  - - if: true\n      room_say: hi\n",
			line:   ":2:", contains: []string{"if", "branch"},
		},
		{
			name:   "bad wait duration",
			script: "CoS:\n  - - wait: soon\n",
			line:   ":2:", contains: []string{"wait", "soon"},
		},
		{
			name:   "tool arguments must be a map",
			script: "CoS:\n  - - room_say: ok\n    - project_create: 记账本\n",
			line:   ":3:", contains: []string{"project_create", "map"},
		},
		{
			name:   "step must be a map",
			script: "CoS:\n  - - hello\n",
			line:   ":2:", contains: []string{"step", "map"},
		},
		{
			name:   "unknown step key with uppercase",
			script: "CoS:\n  - - Room_Say: hi\n",
			line:   ":2:", contains: []string{"Room_Say"},
		},
		{
			name:   "save only",
			script: "CoS:\n  - - save: x\n",
			line:   ":2:", contains: []string{"save"},
		},
		{
			name:   "top level must be a map",
			script: "- room_say: hi\n",
			line:   ":1:", contains: []string{"top level", "map"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeScript(t, tc.script)
			_, err := loadFakeScript(path)
			if err == nil {
				t.Fatalf("loadFakeScript accepted invalid script:\n%s", tc.script)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.line) {
				t.Fatalf("error %q does not carry line %q", msg, tc.line)
			}
			for _, want := range tc.contains {
				if !strings.Contains(msg, want) {
					t.Fatalf("error %q does not mention %q", msg, want)
				}
			}
		})
	}
}

func TestFakeScriptRepoScriptsLoad(t *testing.T) {
	for _, name := range []string{"start.yaml", "p0.yaml"} {
		path := filepath.Join("..", "..", "test", "e2e", "scripts", name)
		script, err := loadFakeScript(path)
		if err != nil {
			t.Fatalf("%s does not load: %v", name, err)
		}
		if len(script.agents) == 0 {
			t.Fatalf("%s has no agents", name)
		}
	}
	p0, err := loadFakeScript(filepath.Join("..", "..", "test", "e2e", "scripts", "p0.yaml"))
	if err != nil {
		t.Fatalf("p0.yaml: %v", err)
	}
	for _, key := range []string{"CoS", "小周", "阿牛"} {
		segs, ok := p0.agents[key]
		if !ok || len(segs) == 0 {
			t.Fatalf("p0.yaml missing segments for %q", key)
		}
	}
	if got := len(p0.agents["CoS"]); got < 4 {
		t.Fatalf("p0.yaml CoS segments = %d, want at least 4 (four acts)", got)
	}
}

// ---------------------------------------------------------------------------
// playing order, waits and queueing
// ---------------------------------------------------------------------------

func TestFakeScriptPlaysInOrderAndQueuesWakes(t *testing.T) {
	script := "CoS:\n" +
		"  - - wait: 150ms\n" +
		"    - room_say: 第一段\n" +
		"  - - room_say: 第二段\n"
	setScriptEnv(t, script, "1")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := m.Send(ctx, "ag-cos", "第一条送达", ModeFollowup); err != nil {
		t.Fatalf("Send 1: %v", err)
	}
	if d := time.Since(start); d > 80*time.Millisecond {
		t.Fatalf("Send 1 blocked delivery for %s", d)
	}
	if _, err := m.Send(ctx, "ag-cos", "第二条送达", ModeFollowup); err != nil {
		t.Fatalf("Send 2: %v", err)
	}
	finished := waitForFinishedCount(t, sink, "ag-cos", 2, 3*time.Second)
	for _, ev := range finished {
		if ev.Status != "completed" {
			t.Fatalf("turn.finished status = %q, want completed", ev.Status)
		}
	}

	// Event order: started → finished → started → finished (one turn per wake).
	var order []string
	for _, ev := range sink.all() {
		if ev.AgentID != "ag-cos" {
			continue
		}
		if ev.Type == EventTurnStarted || ev.Type == EventTurnFinished {
			order = append(order, string(ev.Type))
		}
	}
	want := []string{"turn.started", "turn.finished", "turn.started", "turn.finished"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("event order = %v, want %v", order, want)
	}

	says := mock.callsFor("room_say")
	if len(says) != 2 {
		t.Fatalf("room_say calls = %d, want 2", len(says))
	}
	texts := []string{sayText(says[0].Args), sayText(says[1].Args)}
	if texts[0] != "第一段" || texts[1] != "第二段" {
		t.Fatalf("room_say order = %v, want [第一段 第二段]", texts)
	}
	if firstDelay := says[0].At.Sub(start); firstDelay < 100*time.Millisecond {
		t.Fatalf("first step ran after %s, want >= 100ms (150ms wait scaled by 1)", firstDelay)
	}

	lines := readScriptLogLines(t, dataDir)
	if errs := logErrors(lines); len(errs) != 0 {
		t.Fatalf("unexpected script log errors: %v", errs)
	}
}

func TestFakeScriptSpeedScalesWait(t *testing.T) {
	if got := scaleFakeScriptWait(2*time.Second, 1); got != 2*time.Second {
		t.Fatalf("speed 1: %s", got)
	}
	if got := scaleFakeScriptWait(2*time.Second, 2); got != time.Second {
		t.Fatalf("speed 2: %s", got)
	}
	if got := scaleFakeScriptWait(2*time.Second, 0); got != 0 {
		t.Fatalf("speed 0: %s", got)
	}

	script := "CoS:\n  - - wait: 2s\n    - room_say: 不等\n  - - wait: 100ms\n    - room_say: 第一段\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := m.Send(ctx, "ag-cos", "速度 0", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 1, 2*time.Second)
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("speed 0 still waited: %s", d)
	}
	if got := len(mock.callsFor("room_say")); got != 1 {
		t.Fatalf("room_say calls = %d, want 1", got)
	}
}

func sayText(args map[string]any) string {
	if content, ok := args["content"].([]any); ok && len(content) > 0 {
		text, _ := content[0].(string)
		return text
	}
	msgs, _ := args["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	if first, ok := msgs[0].(map[string]any); ok {
		if content, ok := first["content"].([]any); ok && len(content) > 0 {
			text, _ := content[0].(string)
			return text
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// variables across agents and value types
// ---------------------------------------------------------------------------

func TestFakeScriptVariablesAcrossAgentsKeepTypes(t *testing.T) {
	script := "小周:\n" +
		"  - - create_thing: { name: 记账本 }\n" +
		"      save: 项目\n" +
		"    - room_say:\n" +
		"        roomId: $项目.id\n" +
		"        messages:\n" +
		"          - kind: text\n" +
		"            content: [\"编号 $项目.id，名字 $项目.name，共 $项目.count 项\"]\n" +
		"    - flag_tool:\n" +
		"        flag: $项目.ok\n" +
		"        count: $项目.count\n" +
		"        whole: $项目\n" +
		"    - room_say: \"项目 $项目.id 好了\"\n" +
		"阿牛:\n" +
		"  - - use_other: { projectId: $项目.id, title: \"看 $项目.name\" }\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-zhou", "leader", "小周")
	mock.register("aga_testtoken_ag-niu", "niuma", "阿牛")
	mock.handle("create_thing", func(args map[string]any) (any, error) {
		return map[string]any{"id": "proj-9", "name": "记账本", "count": 7, "ok": true, "token": "aga_secret_result_token"}, nil
	})
	mock.handle("flag_tool", func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil })
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-zhou")
	spawnScriptAgent(t, m, srv.URL, "ag-niu")

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-zhou", "开工", ModeFollowup); err != nil {
		t.Fatalf("Send zhou: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-zhou", 1, 3*time.Second)

	says := mock.callsFor("room_say")
	if len(says) != 2 {
		t.Fatalf("room_say calls = %d, want 2", len(says))
	}
	if says[0].Args["roomId"] != "proj-9" {
		t.Fatalf("roomId = %#v, want proj-9", says[0].Args["roomId"])
	}
	if got := sayText(says[0].Args); got != "编号 proj-9，名字 记账本，共 7 项" {
		t.Fatalf("embedded reference text = %q", got)
	}
	if got := sayText(says[1].Args); got != "项目 proj-9 好了" {
		t.Fatalf("short scalar text = %q", got)
	}
	flags := mock.callsFor("flag_tool")
	if len(flags) != 1 {
		t.Fatalf("flag_tool calls = %d, want 1", len(flags))
	}
	if v, ok := flags[0].Args["flag"].(bool); !ok || !v {
		t.Fatalf("flag = %#v (%T), want bool true", flags[0].Args["flag"], flags[0].Args["flag"])
	}
	if v, ok := flags[0].Args["count"].(float64); !ok || v != 7 {
		t.Fatalf("count = %#v (%T), want number 7", flags[0].Args["count"], flags[0].Args["count"])
	}
	whole, ok := flags[0].Args["whole"].(map[string]any)
	if !ok || whole["id"] != "proj-9" {
		t.Fatalf("whole = %#v, want data map with id proj-9", flags[0].Args["whole"])
	}

	// Shared saved values: another agent resolves the same $项目.
	if _, err := m.Send(ctx, "ag-niu", "开工", ModeFollowup); err != nil {
		t.Fatalf("Send niu: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-niu", 1, 3*time.Second)
	used := mock.callsFor("use_other")
	if len(used) != 1 || used[0].Args["projectId"] != "proj-9" || used[0].Args["title"] != "看 记账本" {
		t.Fatalf("use_other args = %#v", used)
	}

	// State file keeps saved values but never the token; logs never carry it.
	stateRaw, err := os.ReadFile(filepath.Join(dataDir, fakeScriptStateFile))
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	if strings.Contains(string(stateRaw), "aga_secret_result_token") {
		t.Fatalf("state file leaked token: %s", stateRaw)
	}
	var state map[string]any
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		t.Fatalf("state file is not JSON: %v", err)
	}
	logRaw, _ := os.ReadFile(filepath.Join(dataDir, fakeScriptLogFile))
	if strings.Contains(string(logRaw), "aga_secret_result_token") {
		t.Fatalf("log leaked token: %s", logRaw)
	}
}

func TestFakeScriptSaveCompletesBeforeWokenAgentResolves(t *testing.T) {
	script := "小周:\n" +
		"  - - create_and_wake: {}\n" +
		"      save: 请求\n" +
		"CoS:\n" +
		"  - - use_saved: { id: $请求.messages.0.id }\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-zhou", "leader", "小周")
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	mock.handle("use_saved", func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil })

	handlerEntered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseHandler()

	var m *Manager
	mock.handle("create_and_wake", func(args map[string]any) (any, error) {
		close(handlerEntered)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Wake CoS from inside the tool call, as room_say does in the Hub.
		if _, err := m.Send(ctx, "ag-cos", "wake", ModeFollowup); err != nil {
			return nil, err
		}
		<-release
		return map[string]any{"messages": []any{map[string]any{"id": "req-1"}}}, nil
	})
	srv := mock.server(t)
	m = newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-zhou")
	spawnScriptAgent(t, m, srv.URL, "ag-cos")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-zhou", "开工", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case <-handlerEntered:
	case <-time.After(3 * time.Second):
		t.Fatalf("create_and_wake was not called")
	}
	// CoS's worker logs its wake before resolving step arguments; the save step
	// is still inside create_and_wake here. CoS must stay blocked on $请求 until
	// the save completes, not fail with unknown reference.
	waitForLog(t, dataDir, 2*time.Second, func(lines []map[string]any) bool {
		for _, row := range lines {
			if row["type"] == "wake" && row["agent"] == "CoS" {
				return true
			}
		}
		return false
	})
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		for _, ev := range sink.all() {
			if ev.AgentID == "ag-cos" && ev.Type == EventStatus && ev.Status == "error" {
				t.Fatalf("CoS resolved before pending save completed: %s", ev.Error)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	releaseHandler()

	waitForFinishedCount(t, sink, "ag-zhou", 1, 3*time.Second)
	waitForFinishedCount(t, sink, "ag-cos", 1, 3*time.Second)
	for _, ev := range sink.all() {
		if ev.Type == EventStatus && ev.Status == "error" {
			t.Fatalf("unexpected runtime error: %+v", ev)
		}
	}
	used := mock.callsFor("use_saved")
	if len(used) != 1 || used[0].Args["id"] != "req-1" {
		t.Fatalf("use_saved args = %#v, want id req-1; log=%v", used, readScriptLogLines(t, dataDir))
	}
}

func TestFakeScriptUnknownReferenceFailsStep(t *testing.T) {
	script := "小周:\n" +
		"  - - good_tool: {}\n" +
		"    - bad_tool: { value: $不存在.id }\n" +
		"    - room_say: 不该发\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-zhou", "leader", "小周")
	mock.handle("good_tool", func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil })
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-zhou")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-zhou", "开工", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	ev := waitForScript(t, sink, 3*time.Second, func(ev Event) bool {
		return ev.AgentID == "ag-zhou" && ev.Type == EventStatus && ev.Status == "error"
	})
	if !strings.Contains(ev.Error, "小周 第 1 段第 2 步 bad_tool") || !strings.Contains(ev.Error, "$不存在.id") {
		t.Fatalf("runtime error = %q", ev.Error)
	}
	if got := len(mock.callsFor("bad_tool")); got != 0 {
		t.Fatalf("bad_tool called %d times", got)
	}
	if got := len(mock.callsFor("room_say")); got != 0 {
		t.Fatalf("room_say called %d times after failure", got)
	}
	lines := readScriptLogLines(t, dataDir)
	var failed map[string]any
	for _, row := range lines {
		if row["type"] == "step" && row["ok"] == false {
			failed = row
		}
	}
	if failed == nil {
		t.Fatalf("no failed step line in log: %v", lines)
	}
	if failed["agent"] != "小周" || failed["segment"] != float64(1) || failed["step"] != float64(2) || failed["tool"] != "bad_tool" {
		t.Fatalf("failed step line = %#v", failed)
	}
}

// ---------------------------------------------------------------------------
// failure reporting
// ---------------------------------------------------------------------------

func TestFakeScriptErrorStopsSegmentAndReports(t *testing.T) {
	script := "小周:\n" +
		"  - - no_such_tool: { x: 1 }\n" +
		"    - room_say: 不该发出去\n" +
		"  - - room_say: 下一段照常\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-zhou", "leader", "小周")
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-zhou")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-zhou", "开工", ModeFollowup); err != nil {
		t.Fatalf("Send 1: %v", err)
	}
	errEv := waitForScript(t, sink, 3*time.Second, func(ev Event) bool {
		return ev.AgentID == "ag-zhou" && ev.Type == EventStatus && ev.Status == "error"
	})
	if errEv.ErrorCode != "FAKE_SCRIPT_FAILED" {
		t.Fatalf("error code = %q, want FAKE_SCRIPT_FAILED", errEv.ErrorCode)
	}
	for _, part := range []string{"小周", "第 1 段", "第 1 步", "no_such_tool", "TOOL_NOT_FOUND"} {
		if !strings.Contains(errEv.Error, part) {
			t.Fatalf("runtime error %q missing %q", errEv.Error, part)
		}
	}
	fin := waitForScript(t, sink, 3*time.Second, func(ev Event) bool {
		return ev.AgentID == "ag-zhou" && ev.Type == EventTurnFinished
	})
	if fin.Status != "error" {
		t.Fatalf("turn.finished status = %q, want error", fin.Status)
	}
	if got := len(mock.callsFor("room_say")); got != 0 {
		t.Fatalf("segment continued after failure: room_say count=%d", got)
	}
	if got := len(mock.callsFor("no_such_tool")); got != 1 {
		t.Fatalf("no_such_tool calls = %d, want 1", got)
	}

	// Next wake plays the next segment normally.
	if _, err := m.Send(ctx, "ag-zhou", "再试", ModeFollowup); err != nil {
		t.Fatalf("Send 2: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-zhou", 2, 3*time.Second)
	says := mock.callsFor("room_say")
	if len(says) != 1 || sayText(says[0].Args) != "下一段照常" {
		t.Fatalf("next segment room_say = %#v", says)
	}

	lines := readScriptLogLines(t, dataDir)
	errs := logErrors(lines)
	if len(errs) != 1 {
		t.Fatalf("log error lines = %d, want 1: %v", len(errs), errs)
	}
	stepLine := errs[0]
	if stepLine["type"] != "step" || stepLine["agent"] != "小周" || stepLine["tool"] != "no_such_tool" {
		t.Fatalf("error line = %#v", stepLine)
	}
	if stepLine["segment"] != float64(1) || stepLine["step"] != float64(1) {
		t.Fatalf("error line numbers = %#v", stepLine)
	}
	if msg, _ := stepLine["error"].(string); !strings.Contains(msg, "TOOL_NOT_FOUND") {
		t.Fatalf("error field = %q", msg)
	}
	if _, ok := stepLine["args"].(map[string]any); !ok {
		t.Fatalf("args field missing/mis-typed: %#v", stepLine["args"])
	}
	if _, ok := stepLine["time"].(string); !ok {
		t.Fatalf("time field missing: %#v", stepLine)
	}
}

func TestFakeScriptWakeLogShortensTextAndRedactsArgs(t *testing.T) {
	script := "CoS:\n" +
		"  - - secret_tool: { token: aga_script_arg_token, note: ok }\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	mock.handle("secret_tool", func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil })
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")

	long := strings.Repeat("长", 300) + " aga_wake_secret_token"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-cos", long, ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 1, 2*time.Second)
	lines := waitForLog(t, dataDir, 2*time.Second, func(lines []map[string]any) bool {
		wake, step := false, false
		for _, row := range lines {
			if row["type"] == "wake" {
				wake = true
			}
			if row["type"] == "step" {
				step = true
			}
		}
		return wake && step
	})
	var wake map[string]any
	for _, row := range lines {
		if row["type"] == "wake" {
			wake = row
		}
	}
	text, _ := wake["text"].(string)
	if runes := []rune(text); len(runes) > 121 {
		t.Fatalf("wake text not shortened: %d runes", len(runes))
	}
	if strings.Contains(text, long) {
		t.Fatalf("wake text kept the full received text")
	}
	raw, _ := os.ReadFile(filepath.Join(dataDir, fakeScriptLogFile))
	if strings.Contains(string(raw), "aga_script_arg_token") || strings.Contains(string(raw), "aga_wake_secret_token") {
		t.Fatalf("log leaked a token: %s", raw)
	}
}

// ---------------------------------------------------------------------------
// restart
// ---------------------------------------------------------------------------

func TestFakeScriptRestartContinuesWithoutReplay(t *testing.T) {
	script := "CoS:\n" +
		"  - - slow_tool: { n: 1 }\n" +
		"      save: 第一步\n" +
		"    - wait: 5s\n" +
		"    - room_say: 重放就不该出现\n" +
		"  - - use_saved: { v: $第一步.id, room: $第一步.room }\n" +
		"    - room_say: 第二段\n"
	setScriptEnv(t, script, "1")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	called := make(chan struct{}, 1)
	mock.handle("slow_tool", func(args map[string]any) (any, error) {
		select {
		case called <- struct{}{}:
		default:
		}
		return map[string]any{"id": "saved-42", "room": "room-42"}, nil
	})
	mock.handle("use_saved", func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil })
	srv := mock.server(t)

	m1 := newScriptManagerAt(t, dataDir)
	sink1 := newEventSink(m1)
	spawnScriptAgent(t, m1, srv.URL, "ag-cos")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := m1.Send(ctx, "ag-cos", "第一次", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Fatalf("slow_tool was not called")
	}
	// Wait until the saved value is persisted too, then check the position
	// was already advanced while the segment is still waiting.
	waitForLog(t, dataDir, 2*time.Second, func(lines []map[string]any) bool {
		for _, row := range lines {
			if row["type"] == "step" && row["tool"] == "slow_tool" && row["ok"] == true {
				return true
			}
		}
		return false
	})
	stateRaw, err := os.ReadFile(filepath.Join(dataDir, fakeScriptStateFile))
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	var state struct {
		Positions map[string]int `json:"positions"`
	}
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if state.Positions["CoS"] != 1 {
		t.Fatalf("position after segment start = %d, want 1 (state=%s)", state.Positions["CoS"], stateRaw)
	}
	// Stop while the segment is still sleeping: must return promptly.
	stopStart := time.Now()
	if err := m1.Close(); err != nil {
		t.Fatalf("close manager 1: %v", err)
	}
	if d := time.Since(stopStart); d > time.Second {
		t.Fatalf("manager close blocked %s on script wait", d)
	}

	m2 := newScriptManagerAt(t, dataDir)
	defer m2.Close()
	sink2 := newEventSink(m2)
	spawnScriptAgent(t, m2, srv.URL, "ag-cos")
	if _, err := m2.Send(ctx, "ag-cos", "第二次", ModeFollowup); err != nil {
		t.Fatalf("Send after restart: %v", err)
	}
	waitForFinishedCount(t, sink2, "ag-cos", 1, 3*time.Second)

	if got := len(mock.callsFor("slow_tool")); got != 1 {
		t.Fatalf("slow_tool replayed after restart: calls=%d", got)
	}
	if got := len(mock.callsFor("room_say")); got != 1 || sayText(mock.callsFor("room_say")[0].Args) != "第二段" {
		t.Fatalf("room_say after restart = %#v (want one message 第二段)", mock.callsFor("room_say"))
	}
	used := mock.callsFor("use_saved")
	if len(used) != 1 || used[0].Args["v"] != "saved-42" || used[0].Args["room"] != "room-42" {
		t.Fatalf("saved values did not survive restart: %#v", used)
	}
	stateRaw, _ = os.ReadFile(filepath.Join(dataDir, fakeScriptStateFile))
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		t.Fatalf("decode state 2: %v", err)
	}
	if state.Positions["CoS"] != 2 {
		t.Fatalf("position after restart wake = %d, want 2", state.Positions["CoS"])
	}
	_ = sink1
}

// ---------------------------------------------------------------------------
// cancel / stop
// ---------------------------------------------------------------------------

func TestFakeScriptCancelAndStopAbortPromptly(t *testing.T) {
	script := "CoS:\n" +
		"  - - wait: 10s\n" +
		"    - room_say: 取消后不该发\n" +
		"  - - room_say: 取消后的下一段\n" +
		"  - - wait: 10s\n" +
		"    - room_say: 停止后不该发\n"
	setScriptEnv(t, script, "1")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := m.Send(ctx, "ag-cos", "开始", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitForScript(t, sink, 2*time.Second, func(ev Event) bool {
		return ev.AgentID == "ag-cos" && ev.Type == EventTurnStarted
	})
	// Give the worker time to enter the wait.
	waitForLog(t, dataDir, 2*time.Second, func(lines []map[string]any) bool {
		for _, row := range lines {
			if row["type"] == "wake" && row["segment"] == float64(1) {
				return true
			}
		}
		return false
	})
	cancelStart := time.Now()
	if err := m.Cancel(ctx, "ag-cos"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if d := time.Since(cancelStart); d > 200*time.Millisecond {
		t.Fatalf("Cancel blocked for %s", d)
	}
	fin := waitForScript(t, sink, time.Second, func(ev Event) bool {
		return ev.AgentID == "ag-cos" && ev.Type == EventTurnFinished
	})
	if fin.Status != "cancelled" {
		t.Fatalf("cancelled turn.finished status = %q, want cancelled", fin.Status)
	}
	if got := len(mock.callsFor("room_say")); got != 0 {
		t.Fatalf("cancelled segment still called room_say (%d)", got)
	}

	// The cancelled segment is not replayed; next wake plays the next segment.
	if _, err := m.Send(ctx, "ag-cos", "继续", ModeFollowup); err != nil {
		t.Fatalf("Send after cancel: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 2, 2*time.Second)
	says := mock.callsFor("room_say")
	if len(says) != 1 || sayText(says[0].Args) != "取消后的下一段" {
		t.Fatalf("room_say after cancel = %#v", says)
	}

	// Third segment sleeps 10s: Stop must abort promptly and not send.
	if _, err := m.Send(ctx, "ag-cos", "停下", ModeFollowup); err != nil {
		t.Fatalf("Send 3: %v", err)
	}
	waitForLog(t, dataDir, 2*time.Second, func(lines []map[string]any) bool {
		for _, row := range lines {
			if row["type"] == "wake" && row["segment"] == float64(3) {
				return true
			}
		}
		return false
	})
	stopStart := time.Now()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer stopCancel()
	if err := m.Stop(stopCtx, "ag-cos"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if d := time.Since(stopStart); d > time.Second {
		t.Fatalf("Stop blocked for %s", d)
	}
	time.Sleep(100 * time.Millisecond)
	if got := len(mock.callsFor("room_say")); got != 1 {
		t.Fatalf("stopped segment still called room_say: count=%d", got)
	}
}

// ---------------------------------------------------------------------------
// silent finish, unknown agent, no script
// ---------------------------------------------------------------------------

func TestFakeScriptFinishesSilentlyWhenNoSegmentOrUnknownAgent(t *testing.T) {
	script := "CoS:\n  - - room_say: 只有一段\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	mock.register("aga_testtoken_ag-niu", "niuma", "阿牛")
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")
	spawnScriptAgent(t, m, srv.URL, "ag-niu")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	if _, err := m.Send(ctx, "ag-cos", "第一次", ModeFollowup); err != nil {
		t.Fatalf("Send CoS 1: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 1, 2*time.Second)
	if _, err := m.Send(ctx, "ag-cos", "第二次", ModeFollowup); err != nil {
		t.Fatalf("Send CoS 2: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 2, 2*time.Second)
	if _, err := m.Send(ctx, "ag-niu", "第一次", ModeFollowup); err != nil {
		t.Fatalf("Send niu: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-niu", 1, 2*time.Second)

	for _, ev := range sink.all() {
		if ev.Type == EventStatus && ev.Status == "error" {
			t.Fatalf("silent finish produced runtime error: %+v", ev)
		}
	}
	lines := waitForLog(t, dataDir, 2*time.Second, func(lines []map[string]any) bool {
		notes := map[string]bool{}
		for _, row := range lines {
			if note, _ := row["note"].(string); note != "" {
				notes[note] = true
			}
		}
		return notes["no_segment"] && notes["agent_not_in_script"]
	})
	if errs := logErrors(lines); len(errs) != 0 {
		t.Fatalf("silent finishes logged errors: %v", errs)
	}
	if got := len(mock.callsFor("room_say")); got != 1 {
		t.Fatalf("room_say calls = %d, want 1", got)
	}
}

func TestFakeScriptIgnoredWithoutE2EFlag(t *testing.T) {
	script := "CoS:\n  - - room_say: 剧本不该演\n"
	path := writeScript(t, script)
	t.Setenv("AG_FAKE_SCRIPT", path)
	t.Setenv("AG_FAKE_SCRIPT_SPEED", "0")
	t.Setenv("AG_E2E_FAKE_RUNTIME", "")
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	srv := mock.server(t)
	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-cos", "你好", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 1, 2*time.Second)
	says := mock.callsFor("room_say")
	if len(says) != 1 || !strings.HasPrefix(sayText(says[0].Args), "收到: ") {
		t.Fatalf("old fake reply = %#v, want 收到: …", says)
	}
	if _, err := os.Stat(filepath.Join(dataDir, fakeScriptLogFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("script log created although script was disabled: %v", err)
	}
}

func TestFakeScriptExpandsTruncatedToolResult(t *testing.T) {
	script := "CoS:\n" +
		"  - - big_tool: {}\n" +
		"      save: 大结果\n" +
		"    - use_saved: { v: $大结果.agent.id, room: $大结果.roomId }\n"
	setScriptEnv(t, script, "0")
	dataDir := t.TempDir()
	mock := newScriptMCP()
	mock.register("aga_testtoken_ag-cos", "cos", "CoS")
	outDir := t.TempDir()
	fullBody := `{"agent":{"id":"ag-from-file"},"roomId":"room-from-file"}`
	if err := os.WriteFile(filepath.Join(outDir, "output.txt"), []byte(fullBody), 0o600); err != nil {
		t.Fatalf("write full output: %v", err)
	}
	mock.handle("big_tool", func(args map[string]any) (any, error) {
		return map[string]any{
			"truncated": true, "bytes": len(fullBody), "lines": 1, "preview": `{"agent":`,
			"tmpDir": outDir, "file": "output.txt", "hint": "truncated",
		}, nil
	})
	mock.handle("use_saved", func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil })
	srv := mock.server(t)

	m := newScriptManagerAt(t, dataDir)
	defer m.Close()
	sink := newEventSink(m)
	spawnScriptAgent(t, m, srv.URL, "ag-cos")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := m.Send(ctx, "ag-cos", "跑一下", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitForFinishedCount(t, sink, "ag-cos", 1, 2*time.Second)
	used := mock.callsFor("use_saved")
	if len(used) != 1 || used[0].Args["v"] != "ag-from-file" || used[0].Args["room"] != "room-from-file" {
		t.Fatalf("saved truncated result = %#v, want fields from output.txt; log=%v", used, readScriptLogLines(t, dataDir))
	}
}
