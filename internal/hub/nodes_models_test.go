package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

const hubModelsRefreshCaps = `{"runtimes":[{"id":"opencode","version":"v2.6.1"}],"modelsRefresh":true}`
const hubModelsLegacyCaps = `{"runtimes":[{"id":"opencode","version":"v2.6.1"}]}`

type hubModelsConn struct {
	mu     sync.Mutex
	onSend func(frame nodewire.Frame)
	frames []nodewire.Frame
	closed bool
}

func (c *hubModelsConn) Send(_ context.Context, frame nodewire.Frame) error {
	c.mu.Lock()
	c.frames = append(c.frames, frame)
	cb := c.onSend
	c.mu.Unlock()
	if cb != nil {
		cb(frame)
	}
	return nil
}

func (c *hubModelsConn) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

func joinModelsNode(t *testing.T, env *nodeFlowEnv, name, caps string) string {
	t.Helper()
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": name, "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": json.RawMessage(caps),
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	joined := body["data"].(map[string]any)
	nodeID := joined["node"].(map[string]any)["id"].(string)
	if _, err := env.app.NodeConnected(context.Background(), nodeID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(caps),
	}); err != nil {
		t.Fatalf("mark node online: %v", err)
	}
	return nodeID
}

func hubModelsCaps(status string, models []string, errMsg string) json.RawMessage {
	rt := map[string]any{
		"id":              "opencode",
		"version":         "v2.6.1",
		"models":          models,
		"modelsSource":    "probe",
		"modelsStatus":    status,
		"modelsFetchedAt": "2026-12-24T09:30:00Z",
	}
	if errMsg != "" {
		rt["modelsError"] = errMsg
	}
	raw, _ := json.Marshal(map[string]any{
		"runtimes":      []any{rt},
		"toolOutput":    true,
		"modelsRefresh": true,
	})
	return raw
}

func nodeCapsFromResponse(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data envelope: %v", body)
	}
	node, ok := data["node"].(map[string]any)
	if !ok {
		t.Fatalf("missing data.node: %v", body)
	}
	caps, _ := node["capabilities"].(map[string]any)
	if caps == nil {
		t.Fatalf("missing node.capabilities: %v", node)
	}
	return caps
}

func firstRuntime(t *testing.T, caps map[string]any) map[string]any {
	t.Helper()
	rts, _ := caps["runtimes"].([]any)
	if len(rts) == 0 {
		t.Fatalf("capabilities has no runtimes: %v", caps)
	}
	return rts[0].(map[string]any)
}

// TestNodeModelsRefreshHTTPFailureThenRecovery exercises the real boss HTTP
// endpoint and Hub WS broker path end to end: a refresh whose node probe
// failed returns HTTP 200 with modelsStatus=error persisted, and a retry whose
// probe succeeded returns the recovered capability in the same request.
func TestNodeModelsRefreshHTTPFailureThenRecovery(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID := joinModelsNode(t, env, "models-http", hubModelsRefreshCaps)

	var mu sync.Mutex
	var calls []nodewire.ModelsRefresh
	replies := []nodewire.Ack{
		{Capabilities: hubModelsCaps("error", []string{"opencode-go/hy4-flash"}, "opencode models failed (exit 3)")},
		{Capabilities: hubModelsCaps("ok", []string{"opencode-go/hy4-flash", "opencode-go/deepseek-v4.1-flash"}, "")},
	}
	conn := &hubModelsConn{}
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeNodeModelsRefresh {
			return
		}
		var call nodewire.ModelsRefresh
		_ = json.Unmarshal(frame.Payload, &call)
		mu.Lock()
		calls = append(calls, call)
		reply := replies[0]
		replies = replies[1:]
		mu.Unlock()
		reply.CommandID = frame.ID
		payload, _ := json.Marshal(reply)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	env.app.RegisterNodeConnection(nodeID, conn)
	t.Cleanup(func() { env.app.UnregisterNodeConnection(nodeID, conn) })

	// First refresh: empty body, probe failure inside capabilities.
	status, body := env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/models/refresh", env.boss, nil)
	if status != http.StatusOK || body["ok"] != true {
		t.Fatalf("first refresh = %d %v", status, body)
	}
	rt := firstRuntime(t, nodeCapsFromResponse(t, body))
	if rt["modelsStatus"] != "error" || rt["modelsError"] != "opencode models failed (exit 3)" {
		t.Fatalf("first refresh runtime = %v, want persisted error", rt)
	}
	// Failure result is visible from GET capabilities before returning.
	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+nodeID+"/capabilities", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("capabilities GET = %d %v", status, body)
	}
	caps := body["data"].(map[string]any)["capabilities"].(map[string]any)
	if rt := firstRuntime(t, caps); rt["modelsStatus"] != "error" {
		t.Fatalf("stored capabilities = %v, want error status", rt)
	}

	// Retry with explicit runtime payload: succeeds and recovers.
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/models/refresh", env.boss,
		map[string]any{"runtime": "opencode"})
	if status != http.StatusOK {
		t.Fatalf("retry refresh = %d %v", status, body)
	}
	rt = firstRuntime(t, nodeCapsFromResponse(t, body))
	if rt["modelsStatus"] != "ok" || rt["modelsError"] != nil {
		t.Fatalf("retry refresh runtime = %v, want ok/cleared", rt)
	}
	models, _ := rt["models"].([]any)
	if len(models) != 2 || models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("retry models = %v, want hy4-flash", models)
	}

	// GET /nodes and GET /nodes/{id} reflect the persisted new capabilities.
	status, body = env.do(http.MethodGet, "/api/v1/nodes", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list nodes = %d %v", status, body)
	}
	nodes := body["data"].(map[string]any)["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %v", nodes)
	}
	listCaps := nodes[0].(map[string]any)["capabilities"].(map[string]any)
	if rt := firstRuntime(t, listCaps); rt["modelsStatus"] != "ok" {
		t.Fatalf("list node caps = %v, want ok", rt)
	}
	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+nodeID+"/capabilities", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("capabilities GET after retry = %d %v", status, body)
	}
	caps = body["data"].(map[string]any)["capabilities"].(map[string]any)
	if rt := firstRuntime(t, caps); rt["modelsStatus"] != "ok" {
		t.Fatalf("capabilities after retry = %v, want ok", rt)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("refresh calls = %d, want 2", len(calls))
	}
	if calls[0].Runtime != "" || calls[1].Runtime != "opencode" {
		t.Fatalf("refresh runtime payloads = %q, %q", calls[0].Runtime, calls[1].Runtime)
	}
}

func TestNodeModelsRefreshHTTPErrors(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID := joinModelsNode(t, env, "models-err", hubModelsRefreshCaps)

	// Unauthorized.
	if status, _ := env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/models/refresh", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no token status = %d, want 401", status)
	}

	// Invalid JSON body -> 400 BAD_ARG.
	req, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/nodes/"+nodeID+"/models/refresh",
		bytes.NewReader([]byte("{bad-json")))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), `"BAD_ARG"`) {
		t.Fatalf("invalid JSON = %d %s, want 400 BAD_ARG", resp.StatusCode, raw)
	}

	// Invalid runtime -> 400 BAD_ARG (validated before sending any frame).
	status, body := env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/models/refresh", env.boss,
		map[string]any{"runtime": "bogus"})
	if status != http.StatusBadRequest {
		t.Fatalf("bad runtime = %d %v, want 400", status, body)
	}
	if errObj := body["error"].(map[string]any); errObj["code"] != shared.CodeBadArg {
		t.Fatalf("bad runtime error = %v", errObj)
	}

	// Offline: modelsRefresh advertised but no live connection -> 503 retryable.
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/models/refresh", env.boss, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("offline refresh = %d %v, want 503", status, body)
	}
	if errObj := body["error"].(map[string]any); errObj["code"] != shared.CodeNodeOffline || errObj["retryable"] != true {
		t.Fatalf("offline error = %v, want NODE_OFFLINE retryable", errObj)
	}

	// Missing node -> 404.
	status, body = env.do(http.MethodPost, "/api/v1/nodes/node_missing/models/refresh", env.boss, nil)
	if status != http.StatusNotFound {
		t.Fatalf("missing node = %d %v, want 404", status, body)
	}

	// Old node without modelsRefresh -> 409 MODELS_REFRESH_UNSUPPORTED.
	legacyID := joinModelsNode(t, env, "models-legacy", hubModelsLegacyCaps)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+legacyID+"/models/refresh", env.boss, nil)
	if status != http.StatusConflict {
		t.Fatalf("legacy refresh = %d %v, want 409", status, body)
	}
	if errObj := body["error"].(map[string]any); errObj["code"] != shared.CodeModelsRefreshUnsupported {
		t.Fatalf("legacy error = %v, want MODELS_REFRESH_UNSUPPORTED", errObj)
	}

	// Revoked node -> 409 CONFLICT.
	revokedID := joinModelsNode(t, env, "models-revoked", hubModelsRefreshCaps)
	status, body = env.do(http.MethodDelete, "/api/v1/nodes/"+revokedID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("revoke = %d %v", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+revokedID+"/models/refresh", env.boss, nil)
	if status != http.StatusConflict {
		t.Fatalf("revoked refresh = %d %v, want 409", status, body)
	}
	if errObj := body["error"].(map[string]any); errObj["code"] != shared.CodeConflict {
		t.Fatalf("revoked error = %v, want CONFLICT", errObj)
	}
}

// TestNodeWebSocketHeartbeatPublishesCapabilities verifies the heartbeat
// capability carriage: the hub persists refreshed models from node.heartbeat
// so /api/v1/nodes and /capabilities converge without an explicit refresh.
func TestNodeWebSocketHeartbeatPublishesCapabilities(t *testing.T) {
	env := newNodeFlowEnv(t)
	hello := nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Epoch:        "epoch-models",
		Capabilities: json.RawMessage(hubModelsRefreshCaps),
	}
	nodeID, conn := joinWSNodeForTest(t, env, "models-hb", hello, "epoch-models")

	hbCaps := hubModelsCaps("ok", []string{"opencode-go/hy4-flash"}, "")
	payload, err := json.Marshal(nodewire.Heartbeat{
		Seq: 1, Epoch: "epoch-models", Capabilities: hbCaps,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeWSFrame(t, conn, nodewire.Frame{Type: nodewire.TypeNodeHeartbeat, Epoch: "epoch-models", Payload: payload})

	waitHubEvidence(t, "heartbeat capabilities visible via /api/v1/nodes", func() bool {
		status, body := env.do(http.MethodGet, "/api/v1/nodes/"+nodeID+"/capabilities", env.boss, nil)
		if status != http.StatusOK {
			return false
		}
		caps, _ := body["data"].(map[string]any)["capabilities"].(map[string]any)
		if caps == nil {
			return false
		}
		rts, _ := caps["runtimes"].([]any)
		if len(rts) == 0 {
			return false
		}
		rt := rts[0].(map[string]any)
		models, _ := rt["models"].([]any)
		return rt["modelsStatus"] == "ok" && len(models) == 1 && models[0] == "opencode-go/hy4-flash"
	})
}
