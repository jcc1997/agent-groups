package hub

import (
	"net/http"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestNodeJoinHeartbeatRenameRevoke(t *testing.T) {
	env := newTestEnv(t)

	// Boss issues a one-time join token.
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token status=%d body=%v", status, body)
	}
	data := body["data"].(map[string]any)
	joinToken := data["token"].(string)
	if joinToken == "" {
		t.Fatalf("empty join token")
	}

	// Node joins with its capabilities.
	joinBody := map[string]any{
		"token": joinToken, "name": "mac-test", "version": "0.1.0",
		"platform": "darwin", "arch": "arm64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "dsh", "version": "0.2.2"}}},
	}
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", joinBody)
	if status != http.StatusOK {
		t.Fatalf("join status=%d body=%v", status, body)
	}
	joined := body["data"].(map[string]any)
	node := joined["node"].(map[string]any)
	nodeID := node["id"].(string)
	nodeToken := joined["token"].(string)
	if nodeID == "" || nodeToken == "" || node["status"] != shared.NodeOffline {
		t.Fatalf("joined node=%v token=%q", node, nodeToken)
	}

	// Join token cannot be consumed twice.
	status, _ = env.do(http.MethodPost, "/api/v1/nodes/join", "", joinBody)
	if status != http.StatusUnauthorized {
		t.Fatalf("reuse join token status=%d want 401", status)
	}

	// Heartbeat with the node token marks it online and refreshes capabilities.
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/heartbeat", nodeToken, map[string]any{
		"version": "0.1.1", "platform": "darwin", "arch": "arm64",
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "claude", "version": "2.1.333"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("heartbeat status=%d body=%v", status, body)
	}
	if body["data"].(map[string]any)["node"].(map[string]any)["status"] != shared.NodeOnline {
		t.Fatalf("heartbeat node = %v", body)
	}

	// Wrong node token is rejected.
	status, _ = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/heartbeat", "bad-token", map[string]any{})
	if status != http.StatusUnauthorized {
		t.Fatalf("bad heartbeat token status=%d", status)
	}

	// Rename.
	status, body = env.do(http.MethodPatch, "/api/v1/nodes/"+nodeID, env.boss, map[string]any{"name": "MacBook"})
	if status != http.StatusOK || body["data"].(map[string]any)["node"].(map[string]any)["name"] != "MacBook" {
		t.Fatalf("rename status=%d body=%v", status, body)
	}

	// List contains node and derived status.
	status, body = env.do(http.MethodGet, "/api/v1/nodes", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list status=%d", status)
	}
	nodes := body["data"].(map[string]any)["nodes"].([]any)
	if len(nodes) != 1 || nodes[0].(map[string]any)["status"] != shared.NodeOnline {
		t.Fatalf("nodes = %v", nodes)
	}

	// Revoke: node token stops working, list shows revoked.
	status, _ = env.do(http.MethodDelete, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("revoke status=%d", status)
	}
	status, _ = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/heartbeat", nodeToken, map[string]any{})
	if status != http.StatusUnauthorized {
		t.Fatalf("revoked heartbeat status=%d", status)
	}
	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["node"].(map[string]any)["status"] != shared.NodeRevoked {
		t.Fatalf("revoked node status=%d body=%v", status, body)
	}
}
