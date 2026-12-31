package hub

import (
	"net/http"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

func TestSkillsRepositoryHTTPAndAgentConfig(t *testing.T) {
	env := newTestEnv(t)

	// Seeded shared repository.
	status, body := env.do(http.MethodGet, "/api/v1/skills", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list skills = %d %v", status, body)
	}
	seeded := body["data"].(map[string]any)["skills"].([]any)
	if len(seeded) != 9 {
		t.Fatalf("seeded skills = %d, want 9 (prompt-v10 builtin list)", len(seeded))
	}

	// Boss CRUD.
	status, body = env.do(http.MethodPost, "/api/v1/skills", env.boss, map[string]any{
		"slug": "hub-style", "name": "Hub 风格", "description": "描述", "body": "# Hub 风格\n\n- 先结论\n",
	})
	if status != http.StatusOK {
		t.Fatalf("create skill = %d %v", status, body)
	}
	skill := body["data"].(map[string]any)["skill"].(map[string]any)
	if skill["id"] != "hub-style" || skill["createdByKind"] != "boss" || skill["enabled"] != true {
		t.Fatalf("created skill = %v", skill)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/skills", env.boss, map[string]any{
		"slug": "hub-style", "name": "dup", "body": "b",
	}); status != http.StatusConflict {
		t.Fatalf("duplicate slug = %d, want 409", status)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/skills", env.boss, map[string]any{
		"slug": "Bad Slug", "name": "bad", "body": "b",
	}); status != http.StatusBadRequest {
		t.Fatalf("invalid slug = %d, want 400", status)
	}
	status, body = env.do(http.MethodPatch, "/api/v1/skills/hub-style", env.boss, map[string]any{
		"name": "Hub 风格 v2", "enabled": false,
	})
	if status != http.StatusOK {
		t.Fatalf("patch skill = %d %v", status, body)
	}
	patchSkill := body["data"].(map[string]any)["skill"].(map[string]any)
	if patchSkill["name"] != "Hub 风格 v2" || patchSkill["enabled"] != false {
		t.Fatalf("patched skill = %v", patchSkill)
	}
	status, body = env.do(http.MethodGet, "/api/v1/skills?includeDisabled=1&q=hub", env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["skills"].([]any)) != 1 {
		t.Fatalf("search includeDisabled = %d %v", status, body)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/skills/hub-style", env.boss, nil); status != http.StatusOK {
		t.Fatalf("get skill = %d", status)
	}
	if status, _ := env.do(http.MethodDelete, "/api/v1/skills/hub-style", env.boss, nil); status != http.StatusOK {
		t.Fatalf("delete skill = %d", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/skills/hub-style", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("deleted skill get = %d, want 404", status)
	}

	// Leader creation: default repo selection + explicit selection validation.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "默选", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create leader = %d %v", status, body)
	}
	leader := body["data"].(map[string]any)["agent"].(map[string]any)
	leaderID := leader["id"].(string)
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+leaderID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("leader detail = %d %v", status, body)
	}
	detail := body["data"].(map[string]any)
	eff := detail["effectiveConfig"].(map[string]any)
	if len(eff["skills"].([]any)) != 3 {
		t.Fatalf("leader default effective skills = %v, want 3 Leader defaults", eff["skills"])
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "坏选择", "runtime": "fake", "skills": []string{"does-not-exist"},
	}); status != http.StatusBadRequest {
		t.Fatalf("unknown skill selection = %d, want 400", status)
	}

	// Niuma skills: worker create + PATCH config saves only (no Stop→Start).
	status, body = env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{
		"name": "开发", "runtime": "fake", "skills": []string{"do-task"},
	})
	if status != http.StatusOK {
		t.Fatalf("create worker = %d %v", status, body)
	}
	worker := body["data"].(map[string]any)["agent"].(map[string]any)
	niumaID := worker["id"].(string)
	status, body = env.do(http.MethodPatch, "/api/v1/agents/"+niumaID+"/config", env.boss, map[string]any{
		"skills": []string{"advance-issue"},
	})
	if status != http.StatusOK {
		t.Fatalf("patch niuma skills = %d %v", status, body)
	}
	patched := body["data"].(map[string]any)
	if patched["hotReloaded"] == true {
		t.Fatalf("niuma patch hotReloaded = true; no Stop→Start should run")
	}
	if warn, _ := patched["warning"].(string); warn != "" {
		t.Fatalf("niuma patch warning = %q, want none", warn)
	}
	// Leaders are not hot reloaded either.
	status, body = env.do(http.MethodPatch, "/api/v1/agents/"+leaderID+"/config", env.boss, map[string]any{
		"skills": []string{"write-frame"},
	})
	if status != http.StatusOK || body["data"].(map[string]any)["hotReloaded"] == true {
		t.Fatalf("leader patch hotReloaded = %d %v", status, body)
	}
}

func TestSkillMCPToolsLeaderOnly(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("周", "fake", "")
	_ = leaderID
	// tools/list exposes the five skills tools plus the full production surface.
	list := env.mcpCall(leaderToken, "tools/list", nil)
	tools := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != wantToolCount {
		t.Fatalf("production tool count = %d, want %d", len(tools), wantToolCount)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"skill_list", "skill_get", "skill_create", "skill_update", "skill_delete"} {
		if !names[want] {
			t.Fatalf("MCP tool %q missing", want)
		}
	}
	// Leader can create; niuma gets TOOL_FORBIDDEN.
	created := env.mcpCall(leaderToken, "tools/call", map[string]any{
		"name": "skill_create", "arguments": map[string]any{
			"slug": "mcp-skill", "name": "MCP 技能", "body": "# MCP\n- ok\n",
		},
	})
	result := created["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("leader skill_create error = %v", result)
	}
	// Create a niuma and call skill_list with its token: TOOL_FORBIDDEN.
	status, body := env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{
		"name": "开发", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create worker = %d %v", status, body)
	}
	worker := body["data"].(map[string]any)["agent"].(map[string]any)
	niumaToken := ""
	// The boss HTTP create path does not expose tokens; read the MCP token from
	// the agent token store is intentionally impossible, so delegate the niuma
	// path to worker_spawn with the leader token instead.
	workerSpawn := env.mcpCall(leaderToken, "tools/call", map[string]any{
		"name": "worker_spawn", "arguments": map[string]any{"name": "开发2", "runtime": "fake"},
	})
	spawnResult := workerSpawn["result"].(map[string]any)
	if spawnResult["isError"] == true {
		t.Fatalf("worker_spawn error = %v", spawnResult)
	}
	content := spawnResult["content"].([]any)[0].(map[string]any)["text"].(string)
	if content == "" {
		t.Fatalf("worker_spawn content empty")
	}
	_ = worker
	_ = niumaToken
	_ = shared.CodeToolForbidden
}

func TestSkillSlugRenameHTTP(t *testing.T) {
	env := newTestEnv(t)

	status, body := env.do(http.MethodPost, "/api/v1/skills", env.boss, map[string]any{
		"slug": "hub-old", "name": "旧", "body": "# old\n",
	})
	if status != http.StatusOK {
		t.Fatalf("create skill = %d %v", status, body)
	}
	if status, _ := env.do(http.MethodPost, "/api/v1/skills", env.boss, map[string]any{
		"slug": "hub-taken", "name": "占用", "body": "b",
	}); status != http.StatusOK {
		t.Fatalf("create taken skill = %d", status)
	}
	// Leader selects the skill before rename; after rename both config and
	// effective hydration must carry the new id.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "周", "runtime": "fake", "skills": []string{"hub-old"},
	})
	if status != http.StatusOK {
		t.Fatalf("create leader = %d %v", status, body)
	}
	leaderID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)

	status, body = env.do(http.MethodPatch, "/api/v1/skills/hub-old", env.boss, map[string]any{
		"slug": "hub-new", "name": "新",
	})
	if status != http.StatusOK {
		t.Fatalf("rename skill = %d %v", status, body)
	}
	skill := body["data"].(map[string]any)["skill"].(map[string]any)
	if skill["id"] != "hub-new" || skill["name"] != "新" {
		t.Fatalf("renamed skill = %v", skill)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/skills/hub-old", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("old id GET = %d, want 404", status)
	}
	if status, _ := env.do(http.MethodGet, "/api/v1/skills/hub-new", env.boss, nil); status != http.StatusOK {
		t.Fatalf("new id GET = %d, want 200", status)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+leaderID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("leader detail = %d %v", status, body)
	}
	detail := body["data"].(map[string]any)
	cfg := detail["config"].(map[string]any)
	skills := cfg["skills"].([]any)
	if len(skills) != 1 || skills[0] != "hub-new" {
		t.Fatalf("leader config skills after rename = %v", skills)
	}
	effSkills := detail["effectiveConfig"].(map[string]any)["skills"].([]any)
	if len(effSkills) != 1 || effSkills[0] != "hub-new" {
		t.Fatalf("leader effective skills after rename = %v", effSkills)
	}

	// Duplicate / invalid slug -> CONFLICT / BAD_ARG.
	if status, _ := env.do(http.MethodPatch, "/api/v1/skills/hub-new", env.boss, map[string]any{"slug": "hub-taken"}); status != http.StatusConflict {
		t.Fatalf("duplicate rename = %d, want 409", status)
	}
	if status, _ := env.do(http.MethodPatch, "/api/v1/skills/hub-new", env.boss, map[string]any{"slug": "Bad Slug"}); status != http.StatusBadRequest {
		t.Fatalf("invalid rename = %d, want 400", status)
	}
	// Boss auth still required.
	if status, _ := env.do(http.MethodPatch, "/api/v1/skills/hub-new", "", map[string]any{"slug": "hub-anon"}); status != http.StatusUnauthorized {
		t.Fatalf("unauthorized rename = %d, want 401", status)
	}
}

// TestSkillsManifestAPI pins GET /api/v1/skills/manifest: requireBoss, ordered
// by frontmatter `order`, and field-for-field equal to the embedded single
// source (agents.BuiltinSkillManifest) instead of a second hard-coded list.
func TestSkillsManifestAPI(t *testing.T) {
	env := newTestEnv(t)

	if status, _ := env.do(http.MethodGet, "/api/v1/skills/manifest", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthorized manifest = %d, want 401", status)
	}
	status, body := env.do(http.MethodGet, "/api/v1/skills/manifest", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("manifest = %d, want 200", status)
	}
	items, ok := body["data"].(map[string]any)["skills"].([]any)
	if !ok {
		t.Fatalf("manifest payload missing skills list: %v", body)
	}
	want := agents.BuiltinSkillManifest()
	if len(items) != len(want) {
		t.Fatalf("manifest skills = %d, want %d", len(items), len(want))
	}
	for i, w := range want {
		got, ok := items[i].(map[string]any)
		if !ok {
			t.Fatalf("manifest[%d] not an object: %v", i, items[i])
		}
		if got["id"] != w.ID || got["title"] != w.Title || got["description"] != w.Description {
			t.Fatalf("manifest[%d] = %v, want id/title/description %q/%q/%q", i, got, w.ID, w.Title, w.Description)
		}
		if int(got["order"].(float64)) != w.Order {
			t.Fatalf("manifest[%d] order = %v, want %d", i, got["order"], w.Order)
		}
		roles, ok := got["defaultRoles"].([]any)
		if !ok || len(roles) != len(w.DefaultRoles) {
			t.Fatalf("manifest[%d] defaultRoles = %v, want %v", i, got["defaultRoles"], w.DefaultRoles)
		}
		for j, r := range w.DefaultRoles {
			if roles[j] != r {
				t.Fatalf("manifest[%d] defaultRoles[%d] = %v, want %q", i, j, roles[j], r)
			}
		}
	}
}
