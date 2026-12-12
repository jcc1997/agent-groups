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
