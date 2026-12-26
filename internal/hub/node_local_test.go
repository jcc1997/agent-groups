package hub

import (
	"net/http"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestNodeLocalFlagHTTPProjection(t *testing.T) {
	env := newTestEnv(t)
	now := time.Now().UTC().Format(time.RFC3339)
	local := shared.Node{ID: "node_local_http", Name: "本机", TokenHash: "hash_local_http", CreatedAt: now, LastSeenAt: now}
	remote := shared.Node{ID: "node_remote_http", Name: "远端", TokenHash: "hash_remote_http", CreatedAt: now, LastSeenAt: now}
	for _, n := range []shared.Node{local, remote} {
		if err := env.store.CreateNode(t.Context(), n); err != nil {
			t.Fatalf("CreateNode %s: %v", n.ID, err)
		}
	}
	env.app.SetLocalNodeID(local.ID)

	status, body := env.do(http.MethodGet, "/api/v1/nodes", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /nodes = %d %v", status, body)
	}
	rawList := body["data"].(map[string]any)["nodes"].([]any)
	seen := map[string]map[string]any{}
	for _, item := range rawList {
		n := item.(map[string]any)
		seen[n["id"].(string)] = n
	}
	if seen[local.ID]["local"] != true {
		t.Fatalf("list local node = %v, want local:true", seen[local.ID])
	}
	if _, has := seen[remote.ID]["local"]; has {
		t.Fatalf("list remote node leaked local field: %v", seen[remote.ID])
	}

	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+local.ID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET local node = %d %v", status, body)
	}
	if body["data"].(map[string]any)["node"].(map[string]any)["local"] != true {
		t.Fatalf("single local node = %v", body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/nodes/"+remote.ID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET remote node = %d %v", status, body)
	}
	if _, has := body["data"].(map[string]any)["node"].(map[string]any)["local"]; has {
		t.Fatalf("single remote node leaked local field: %v", body)
	}

	// A newly joined node is not local; join response omits local too.
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": "joined", "platform": "darwin", "arch": "arm64",
	})
	if status != http.StatusOK {
		t.Fatalf("join = %d %v", status, body)
	}
	if _, has := body["data"].(map[string]any)["node"].(map[string]any)["local"]; has {
		t.Fatalf("joined non-local node leaked local field: %v", body)
	}
}
