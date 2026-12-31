package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/platform/token"
)

// nodeFlowEnv is a real hub HTTP + WebSocket server whose App runs in M6.3
// node mode (no in-process runtime). The test plays a well-behaved ag-node over
// the real /api/v1/nodes/ws endpoint; internal/node is covered separately.
type nodeFlowEnv struct {
	t      *testing.T
	server *httptest.Server
	app    *app.App
	store  *sqlite.Store
	db     *sqlite.DB
	dir    string
	boss   string
}

func newNodeFlowEnv(t *testing.T) *nodeFlowEnv {
	t.Helper()
	dir := t.TempDir()
	if err := config.WriteDefault(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatalf("write default config: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := db.NewStore()

	bossRaw, bossHash, gerr := token.Generate(token.KindBoss)
	if gerr != nil {
		t.Fatalf("generate boss token: %v", gerr)
	}
	if _, err := db.Exec(
		`INSERT INTO access_tokens (id, token_hash, kind, created_at) VALUES (?, ?, ?, ?)`,
		"tok_boss_flow", bossHash, token.KindBoss, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert boss token: %v", err)
	}
	tracer, terr := obs.NewTracer(dir)
	if terr != nil {
		t.Fatalf("tracer: %v", terr)
	}
	// Runtime deliberately omitted: node mode => App installs nodeBroker.
	a := app.New(app.Deps{
		Store:          store,
		DataDir:        dir,
		Version:        "test",
		MCPURL:         "http://127.0.0.1:4517/mcp",
		DeliveryWindow: 20 * time.Millisecond,
		MCPQPS:         10000,
		Knowledge:      files.NewKnowledgeWriter(dir),
		Boards:         boards.New(dir),
		Tracer:         tracer,
	})
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	s := New(Deps{Config: config.Default(), App: a, DataDir: dir, Version: "test", Tracer: tracer})
	ts := httptest.NewServer(s.Handler())

	t.Cleanup(func() {
		ts.Close()
		cancel()
		shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		a.Shutdown(shutdown)
		_ = tracer.Shutdown(shutdown)
		_ = db.Close()
	})
	return &nodeFlowEnv{t: t, server: ts, app: a, store: store, db: db, dir: dir, boss: bossRaw}
}

func (e *nodeFlowEnv) do(method, path, bearer string, body any) (int, map[string]any) {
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
	var out map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out
}

// wsFrameRecorder records hub→node frames read by the fake node reader.
type wsFrameRecorder struct {
	mu     sync.Mutex
	frames []nodewire.Frame
}

func (r *wsFrameRecorder) add(frame nodewire.Frame) {
	r.mu.Lock()
	r.frames = append(r.frames, frame)
	r.mu.Unlock()
}

func (r *wsFrameRecorder) wait(t *testing.T, typ string, n int) nodewire.Frame {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		count := 0
		var found nodewire.Frame
		for _, frame := range r.frames {
			if frame.Type == typ {
				count++
				if count == n {
					found = frame
					break
				}
			}
		}
		r.mu.Unlock()
		if count >= n {
			return found
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d frame(s) of type %s over the node websocket", n, typ)
	return nodewire.Frame{}
}

func waitNodeFlow(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestNodeWebSocketDrivesAgentStartDeliverStop(t *testing.T) {
	env := newNodeFlowEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1) Join a node via the real HTTP API.
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "flow-node", "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "fake", "version": "in-process"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	joined := body["data"].(map[string]any)
	nodeID := joined["node"].(map[string]any)["id"].(string)
	nodeToken := joined["token"].(string)

	// 2) Connect the fake node over the real node WebSocket and complete hello.
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	// Mirror the real node client (internal/node/ws.go): coder/websocket
	// defaults to a 32KB read limit, while prompt-v10's larger assembled agent
	// prompt pushes the agent.start frame past that default.
	conn.SetReadLimit(nodewire.MaxFrameBytes)
	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"fake","version":"in-process"}]}`),
	})
	helloFrame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, helloFrame); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read welcome: typ=%v err=%v", typ, err)
	}
	var welcome nodewire.Frame
	if err := json.Unmarshal(data, &welcome); err != nil || welcome.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("welcome frame = %s err=%v", data, err)
	}
	var wp nodewire.Welcome
	if err := json.Unmarshal(welcome.Payload, &wp); err != nil || wp.Protocol != nodewire.ProtocolVersion || wp.NodeID != nodeID || wp.Error != "" {
		t.Fatalf("welcome payload = %+v err=%v", wp, err)
	}
	env.app.SetLocalNodeID(nodeID)

	// Hello/reconcile barrier: nodews.go writes welcome first and only then
	// calls HandleNodeHello (applySnapshot + reconcileHelloAgents) on the same
	// goroutine, and the frame read loop only starts after that returns. So a
	// heartbeat sent now is processed strictly after the hello is applied:
	// waiting for its evidence is a deterministic barrier. Without it the
	// create+start below can race the reconcile, which sees the freshly
	// created `starting` agent missing from the empty handshake snapshot and
	// marks it `stalled` → start returns 409 CONFLICT.
	hbPayload, _ := json.Marshal(nodewire.Heartbeat{})
	hbFrame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHeartbeat, Payload: hbPayload})
	if err := conn.Write(ctx, websocket.MessageText, hbFrame); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}
	waitNodeFlow(t, "node hello applied (heartbeat evidence recorded)", func() bool {
		return !env.app.NodeEvidence(nodeID).LastHeartbeatAt.IsZero()
	})

	// 3) Fake node reader: records frames and acks start/deliver/stop.
	rec := &wsFrameRecorder{}
	go func() {
		for {
			typ, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var frame nodewire.Frame
			if json.Unmarshal(data, &frame) != nil {
				continue
			}
			rec.add(frame)
			var ack nodewire.Ack
			sendAck := false
			switch frame.Type {
			case nodewire.TypeAgentStart:
				var p nodewire.AgentStart
				_ = json.Unmarshal(frame.Payload, &p)
				ack = nodewire.Ack{CommandID: frame.ID, SessionID: "sess-" + p.AgentID, RuntimeVersion: "fake-1"}
				sendAck = true
			case nodewire.TypeAgentDeliver:
				var p nodewire.AgentDeliver
				_ = json.Unmarshal(frame.Payload, &p)
				ack = nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID, AppliedMode: p.Mode}
				sendAck = true
			case nodewire.TypeAgentStop, nodewire.TypeAgentCancel:
				ack = nodewire.Ack{CommandID: frame.ID}
				sendAck = true
			}
			if sendAck {
				raw, _ := json.Marshal(ack)
				wire, _ := json.Marshal(nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: raw})
				_ = conn.Write(ctx, websocket.MessageText, wire)
			}
		}
	}()

	// 4) Create + start a leader with no nodeId: it lands on the local node.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "周", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create leader = %d %v", status, body)
	}
	created := body["data"].(map[string]any)
	agent := created["agent"].(map[string]any)
	agentID := agent["id"].(string)
	roomID := created["roomId"].(string)
	if agent["nodeId"] != nodeID {
		t.Fatalf("leader nodeId = %v, want local node %s", agent["nodeId"], nodeID)
	}

	status, body = env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("start = %d %v", status, body)
	}
	startFrame := rec.wait(t, nodewire.TypeAgentStart, 1)
	var startPayload nodewire.AgentStart
	if err := json.Unmarshal(startFrame.Payload, &startPayload); err != nil || startPayload.AgentID != agentID {
		t.Fatalf("start payload = %+v err=%v", startPayload, err)
	}
	if strings.Contains(string(startFrame.Payload), `"cwd"`) || strings.Contains(string(startFrame.Payload), `"worktreePath"`) || strings.Contains(string(startFrame.Payload), `"env"`) {
		t.Fatalf("start payload leaked hub-local fields: %s", startFrame.Payload)
	}

	// 5) Boss message -> delivery -> node ack -> delivery applied.
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{"content": []any{"你好，报个到"}})
	if status != http.StatusOK {
		t.Fatalf("post message = %d %v", status, body)
	}
	deliverFrame := rec.wait(t, nodewire.TypeAgentDeliver, 1)
	var deliver nodewire.AgentDeliver
	if err := json.Unmarshal(deliverFrame.Payload, &deliver); err != nil || deliver.AgentID != agentID || deliver.DeliveryID == "" || deliver.CommandID != deliver.DeliveryID {
		t.Fatalf("deliver payload = %+v err=%v", deliver, err)
	}
	waitNodeFlow(t, "delivery applied after node ack", func() bool {
		rows, lerr := env.store.ListDeliveriesByStatus(ctx, "applied", 10)
		return lerr == nil && len(rows) == 1 && rows[0].ID == deliver.DeliveryID
	})

	// 6) node.agent.event over the real WS drives status/session projection.
	sendEvent := func(ev nodewire.AgentEvent) {
		t.Helper()
		payload, _ := json.Marshal(ev)
		frame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeEvent, Payload: payload})
		if werr := conn.Write(ctx, websocket.MessageText, frame); werr != nil {
			t.Fatalf("write node event: %v", werr)
		}
	}
	sendEvent(nodewire.AgentEvent{AgentID: agentID, Type: nodewire.EventReady, SessionID: "sess-ready-1", RuntimeVersion: "fake-1"})
	waitNodeFlow(t, "ready event updates agent session", func() bool {
		a, found, gerr := env.store.GetAgent(ctx, agentID)
		return gerr == nil && found && a.SessionID == "sess-ready-1" && a.Status == shared.AgentIdle
	})
	sendEvent(nodewire.AgentEvent{AgentID: agentID, Type: nodewire.EventTurnStarted, SessionID: "sess-ready-1", RuntimeVersion: "fake-1"})
	waitNodeFlow(t, "turn.started event updates agent status", func() bool {
		a, found, gerr := env.store.GetAgent(ctx, agentID)
		return gerr == nil && found && a.Status == shared.AgentRunning
	})

	// 7) Stop over HTTP waits for the node ack and marks the agent stopped.
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/stop", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("stop = %d %v", status, body)
	}
	rec.wait(t, nodewire.TypeAgentStop, 1)
	agentAfter, found, err := env.store.GetAgent(ctx, agentID)
	if err != nil || !found || agentAfter.Status != shared.AgentStopped {
		t.Fatalf("agent after stop = %+v found=%v err=%v", agentAfter, found, err)
	}
}
