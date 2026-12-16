package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/nodewire"
)

func TestNodeWebSocketHelloAndHeartbeat(t *testing.T) {
	env := newTestEnv(t)

	// Register a node through the HTTP join flow first.
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "ws-node", "version": "0.1",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "dsh"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	nodeID := data["node"].(map[string]any)["id"].(string)
	nodeToken := data["token"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion,
		Version:  "0.1", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"dsh","version":"1"}]}`),
	})
	raw, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, dataRaw, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read welcome: typ=%v err=%v", typ, err)
	}
	var welcome nodewire.Frame
	if err := json.Unmarshal(dataRaw, &welcome); err != nil || welcome.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("welcome frame = %s err=%v", dataRaw, err)
	}
	var welcomePayload nodewire.Welcome
	if err := json.Unmarshal(welcome.Payload, &welcomePayload); err != nil || welcomePayload.Protocol != nodewire.ProtocolVersion || welcomePayload.NodeID != nodeID {
		t.Fatalf("welcome payload = %+v err=%v", welcomePayload, err)
	}

	// The node should now be online and addressable by the Broker.
	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["node"].(map[string]any)["status"] != "online" {
		t.Fatalf("node after hello = %d %v", status, body)
	}
	if got := env.app.NodeConnectionCount(); got != 1 {
		t.Fatalf("connection count = %d, want 1", got)
	}

	// Broker send reaches the socket.
	frame := nodewire.Frame{ID: "cmd-1", Type: nodewire.TypeAgentStop, Payload: json.RawMessage(`{"commandId":"cmd-1","agentId":"a1"}`)}
	_ = env.app.SendNodeFrame(ctx, nodeID, frame)
	_, got, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(got), nodewire.TypeAgentStop) {
		t.Fatalf("broker frame = %s err=%v", got, err)
	}

	_ = conn.Close(websocket.StatusNormalClosure, "done")
	deadline := time.Now().Add(2 * time.Second)
	for env.app.NodeConnectionCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := env.app.NodeConnectionCount(); got != 0 {
		t.Fatalf("connection count after close = %d, want 0", got)
	}
}

func TestNodeWebSocketRejectsProtocolMismatch(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "ws-old-node", "version": "0.1",
		"platform": "linux", "arch": "amd64",
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	nodeToken := data["token"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	raw, _ := json.Marshal(nodewire.Frame{
		Type:    nodewire.TypeNodeHello,
		Payload: json.RawMessage(`{"protocol":999,"version":"0.1","platform":"linux","arch":"amd64"}`),
	})
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, dataRaw, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read reject welcome: typ=%v err=%v", typ, err)
	}
	var frame nodewire.Frame
	if err := json.Unmarshal(dataRaw, &frame); err != nil || frame.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("reject frame = %s err=%v", dataRaw, err)
	}
	var payload nodewire.Welcome
	if err := json.Unmarshal(frame.Payload, &payload); err != nil {
		t.Fatalf("reject payload: %v", err)
	}
	if payload.Error != "PROTOCOL_MISMATCH" || payload.Protocol != nodewire.ProtocolVersion {
		t.Fatalf("reject payload = %+v", payload)
	}
	if got := env.app.NodeConnectionCount(); got != 0 {
		t.Fatalf("connection count after protocol reject = %d, want 0", got)
	}
}
