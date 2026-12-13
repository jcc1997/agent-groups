package hub

import (
	"net/http"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/names"
)

func TestHTTPAgentsUseSlugIDsAndOptionalNames(t *testing.T) {
	env := newTestEnv(t)

	// POST /agents without name: slug id + derived display name.
	status, body := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("create unnamed leader = %d %v", status, body)
	}
	agent := body["data"].(map[string]any)["agent"].(map[string]any)
	leaderID := agent["id"].(string)
	if !names.ValidSlug(leaderID) {
		t.Fatalf("leader id %q is not a slug", leaderID)
	}
	if agent["name"] != names.DisplayName(leaderID) {
		t.Fatalf("leader name = %v, want %q", agent["name"], names.DisplayName(leaderID))
	}
	// The slug id works as a URL path value.
	if status, _ := env.do(http.MethodGet, "/api/v1/agents/"+leaderID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("GET agent by slug = %d", status)
	}

	// Explicit name preserved.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{"name": "周", "runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("create named leader = %d %v", status, body)
	}
	named := body["data"].(map[string]any)["agent"].(map[string]any)
	if named["name"] != "周" || !names.ValidSlug(named["id"].(string)) {
		t.Fatalf("named leader = %v", named)
	}

	// Multiple unnamed creations never collide.
	seen := map[string]bool{leaderID: true, named["id"].(string): true}
	for i := 0; i < 8; i++ {
		status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{"runtime": "fake"})
		if status != http.StatusOK {
			t.Fatalf("unnamed leader %d = %d", i, status)
		}
		id := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)
		if seen[id] || !names.ValidSlug(id) {
			t.Fatalf("duplicate/invalid generated id %q", id)
		}
		seen[id] = true
	}

	// POST /agents role=niuma without name also uses the generator.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"role": "niuma", "leaderId": leaderID, "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create unnamed niuma = %d %v", status, body)
	}
	niumaAgent := body["data"].(map[string]any)["agent"].(map[string]any)
	niumaID := niumaAgent["id"].(string)
	if !names.ValidSlug(niumaID) || niumaAgent["name"] != names.DisplayName(niumaID) || niumaAgent["leaderId"] != leaderID {
		t.Fatalf("POST /agents niuma without name = %v", niumaAgent)
	}

	// Boss worker create without name also uses the generator.
	status, body = env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("create unnamed worker = %d %v", status, body)
	}
	worker := body["data"].(map[string]any)["agent"].(map[string]any)
	workerID := worker["id"].(string)
	if !names.ValidSlug(workerID) || worker["name"] != names.DisplayName(workerID) {
		t.Fatalf("worker = %v", worker)
	}
	if worker["leaderId"] != leaderID || worker["role"] != shared.RoleNiuma {
		t.Fatalf("worker identity = %v", worker)
	}
}

func TestMCPWorkerSpawnNameOptional(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("周", "fake", "")

	result := env.mcpCall(leaderToken, "tools/call", map[string]any{
		"name": "worker_spawn", "arguments": map[string]any{"runtime": "fake"},
	})
	callResult := result["result"].(map[string]any)
	if callResult["isError"] == true {
		t.Fatalf("worker_spawn without name failed: %v", callResult)
	}
	agents, err := env.app.ListAgentsFiltered(t.Context(), leaderID, shared.RoleNiuma)
	if err != nil || len(agents) != 1 {
		t.Fatalf("niuma list = %+v err=%v", agents, err)
	}
	niuma := agents[0]
	if !names.ValidSlug(niuma.ID) || niuma.Name != names.DisplayName(niuma.ID) {
		t.Fatalf("niuma = %+v", niuma)
	}
}

func TestHTTPCreateLeaderWithExplicitSlug(t *testing.T) {
	env := newTestEnv(t)

	// Client-provided slug is used as the agent id (setup preview parity).
	status, body := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"slug": "setup-preview", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create with slug = %d %v", status, body)
	}
	agent := body["data"].(map[string]any)["agent"].(map[string]any)
	if agent["id"] != "setup-preview" || agent["name"] != "Setup Preview" {
		t.Fatalf("explicit-slug agent = %v", agent)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/agents/setup-preview", env.boss, nil); status != http.StatusOK {
		t.Fatalf("GET explicit-slug agent = %d", status)
	}

	// Duplicate slug -> 409; invalid -> 400.
	if status, resp := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"slug": "setup-preview", "runtime": "fake",
	}); status != http.StatusConflict {
		t.Fatalf("duplicate slug = %d %v, want 409", status, resp)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"slug": "Bad Slug", "runtime": "fake",
	}); status != http.StatusBadRequest {
		t.Fatalf("invalid slug = %d, want 400", status)
	}
	// Explicit name still wins; omitted slug keeps generating.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"slug": "padded-slug", "name": "周", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("named explicit slug = %d %v", status, body)
	}
	named := body["data"].(map[string]any)["agent"].(map[string]any)
	if named["id"] != "padded-slug" || named["name"] != "周" {
		t.Fatalf("named explicit slug agent = %v", named)
	}
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK || !names.ValidSlug(body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)) {
		t.Fatalf("generated slug regression = %d %v", status, body)
	}

	// Setup flow: suggested slug can be submitted verbatim and is preserved.
	status, body = env.do(http.MethodGet, "/api/v1/agents/name-suggestion", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("suggestion = %d", status)
	}
	suggestion := body["data"].(map[string]any)
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"slug": suggestion["slug"], "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create from suggestion = %d %v", status, body)
	}
	created := body["data"].(map[string]any)["agent"].(map[string]any)
	if created["id"] != suggestion["slug"] || created["name"] != suggestion["name"] {
		t.Fatalf("suggestion round-trip = %v vs %v", created, suggestion)
	}
}
