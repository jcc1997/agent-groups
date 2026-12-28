package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func decodeConfigObject(t *testing.T, raw any) map[string]any {
	t.Helper()
	switch v := raw.(type) {
	case map[string]any:
		return v
	case json.RawMessage:
		var out map[string]any
		if err := json.Unmarshal(v, &out); err != nil {
			t.Fatalf("decode config object: %v", err)
		}
		return out
	case []byte:
		var out map[string]any
		if err := json.Unmarshal(v, &out); err != nil {
			t.Fatalf("decode config object: %v", err)
		}
		return out
	default:
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatalf("marshal config object: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("decode config object: %v", err)
		}
		return out
	}
}

func effectiveConfigMap(t *testing.T, env *m7Env, agentID string) map[string]any {
	t.Helper()
	detail, err := env.app.GetAgentDetail(env.ctx, agentID)
	if err != nil {
		t.Fatalf("get agent detail %s: %v", agentID, err)
	}
	return decodeConfigObject(t, detail.EffectiveConfig)
}

// AG-03: worker_config schema fields projectId and inherit must take real
// effect on the stored config (defaultProjectId / inheritLeaderConfig) and
// the resolved effective config.
func TestWorkerConfigProjectIDAndInheritTakeEffect(t *testing.T) {
	env := newM7Env(t)
	leaderID, _ := env.createLeader("Leader W")
	if _, err := env.app.UpdateAgentConfig(env.ctx, leaderID, []byte(`{"model":"leader-model"}`)); err != nil {
		t.Fatalf("set leader model: %v", err)
	}
	proj, perr := env.createProjectAsBoss(t, map[string]any{"name": "worker-config-proj"})
	if perr != nil {
		t.Fatalf("create project: %v", perr)
	}
	projID := proj["id"].(string)

	spawned, serr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": "Worker W", "prompt": "do the work",
		"config": map[string]any{"model": nil, "inheritLeaderConfig": true},
	})
	if serr != nil {
		t.Fatalf("worker_spawn: %v", serr)
	}
	niumaID := spawned["agent"].(map[string]any)["id"].(string)
	if got := effectiveConfigMap(t, env, niumaID)["model"]; got != "leader-model" {
		t.Fatalf("initial effective model = %v, want inherited leader-model", got)
	}

	out, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "projectId": projID, "inherit": false,
	})
	if serr != nil {
		t.Fatalf("worker_config projectId/inherit: %v", serr)
	}
	cfg := decodeConfigObject(t, out["config"])
	if cfg["defaultProjectId"] != projID {
		t.Fatalf("worker_config config.defaultProjectId = %v, want %s (config=%v)", cfg["defaultProjectId"], projID, cfg)
	}
	if cfg["inheritLeaderConfig"] != false {
		t.Fatalf("worker_config config.inheritLeaderConfig = %v, want false (config=%v)", cfg["inheritLeaderConfig"], cfg)
	}
	for _, legacy := range []string{"projectId", "inherit"} {
		if _, has := cfg[legacy]; has {
			t.Fatalf("worker_config config still stores tool alias %q: %v", legacy, cfg)
		}
	}

	storedRaw, err := env.store.GetAgentConfig(env.ctx, niumaID)
	if err != nil {
		t.Fatalf("read stored config: %v", err)
	}
	stored := decodeConfigObject(t, storedRaw)
	if stored["defaultProjectId"] != projID || stored["inheritLeaderConfig"] != false {
		t.Fatalf("stored config = %v, want defaultProjectId=%s inheritLeaderConfig=false", stored, projID)
	}
	if _, has := stored["projectId"]; has {
		t.Fatalf("stored config kept legacy alias projectId: %v", stored)
	}

	eff := effectiveConfigMap(t, env, niumaID)
	if eff["defaultProjectId"] != projID {
		t.Fatalf("effective defaultProjectId = %v, want %s", eff["defaultProjectId"], projID)
	}
	if eff["model"] == "leader-model" {
		t.Fatalf("effective model still inherits leader after inherit=false: %v", eff["model"])
	}

	// Toggling inherit back on changes the effective model again.
	outOn, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "inherit": true,
	})
	if serr != nil {
		t.Fatalf("worker_config inherit=true: %v", serr)
	}
	if cfgOn := decodeConfigObject(t, outOn["config"]); cfgOn["inheritLeaderConfig"] != true {
		t.Fatalf("config.inheritLeaderConfig after inherit=true = %v, want true", cfgOn["inheritLeaderConfig"])
	}
	if got := effectiveConfigMap(t, env, niumaID)["model"]; got != "leader-model" {
		t.Fatalf("effective model after inherit=true = %v, want inherited leader-model", got)
	}
}

func TestWorkerConfigNestedConfigObjectApplies(t *testing.T) {
	env := newM7Env(t)
	leaderID, _ := env.createLeader("Leader Nested")
	projA, perr := env.createProjectAsBoss(t, map[string]any{"name": "nested-a"})
	if perr != nil {
		t.Fatalf("create project A: %v", perr)
	}
	projB, perr := env.createProjectAsBoss(t, map[string]any{"name": "nested-b"})
	if perr != nil {
		t.Fatalf("create project B: %v", perr)
	}
	projAID, projBID := projA["id"].(string), projB["id"].(string)
	spawned, serr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": "Worker Nested", "prompt": "do the work",
	})
	if serr != nil {
		t.Fatalf("worker_spawn: %v", serr)
	}
	niumaID := spawned["agent"].(map[string]any)["id"].(string)

	out, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId":   niumaID,
		"projectId": projAID,
		"config": map[string]any{
			"defaultProjectId": projBID,
			"permissions":      map[string]any{"networkAccess": false},
		},
	})
	if serr != nil {
		t.Fatalf("worker_config nested config: %v", serr)
	}
	cfg := decodeConfigObject(t, out["config"])
	if cfg["defaultProjectId"] != projAID {
		t.Fatalf("flat projectId should win over nested config: %v", cfg)
	}
	perms, _ := cfg["permissions"].(map[string]any)
	if perms["networkAccess"] != false {
		t.Fatalf("nested permissions not applied: %v", cfg)
	}
	if _, has := cfg["config"]; has {
		t.Fatalf("nested config key leaked into stored config: %v", cfg)
	}
}

func schemaPropertiesAt(t *testing.T, tool string, path ...string) map[string]map[string]any {
	t.Helper()
	def, ok := toolRegistry[tool]
	if !ok {
		t.Fatalf("tool %s not registered", tool)
	}
	var raw map[string]any
	if err := json.Unmarshal(def.spec.InputSchema, &raw); err != nil {
		t.Fatalf("%s schema is not JSON: %v", tool, err)
	}
	cur := raw
	for _, key := range path {
		props, ok := cur["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s schema missing properties while walking %v", tool, path)
		}
		next, ok := props[key].(map[string]any)
		if !ok {
			t.Fatalf("%s schema missing property %q while walking %v", tool, key, path)
		}
		cur = next
	}
	if path != nil {
		props, ok := cur["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s schema property %v has no properties: %v", tool, path, cur)
		}
		out := map[string]map[string]any{}
		for k, v := range props {
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("%s property %v.%s is not an object", tool, path, k)
			}
			out[k] = m
		}
		return out
	}
	out := map[string]map[string]any{}
	props, _ := cur["properties"].(map[string]any)
	for k, v := range props {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("%s property %s is not an object", tool, k)
		}
		out[k] = m
	}
	return out
}

// AG-04: agent_update and worker_config schemas expose the camelCase permission
// switches (including maxNiuma/allowCreateNiuma) under a documented permissions
// object; handler accepts them, deep-merges partial updates and rejects
// snake_case permission keys with BAD_ARG.
func TestPermissionSchemasAndPartialUpdates(t *testing.T) {
	for _, tool := range []string{"agent_update", "worker_config"} {
		raw := string(toolRegistry[tool].spec.InputSchema)
		if strings.Contains(raw, "max_niuma") || strings.Contains(raw, "allow_create_niuma") {
			t.Fatalf("%s schema advertises snake_case permission keys: %s", tool, raw)
		}
		perms := schemaPropertiesAt(t, tool, "permissions")
		for _, key := range []string{"allowCreateNiuma", "maxNiuma", "requireApproval", "workspaceAccess", "networkAccess"} {
			if _, ok := perms[key]; !ok {
				t.Fatalf("%s schema permissions missing camelCase property %q: %v", tool, key, perms)
			}
		}
		if perms["maxNiuma"]["type"] != "integer" {
			t.Fatalf("%s permissions.maxNiuma type = %v, want integer", tool, perms["maxNiuma"]["type"])
		}
		if perms["allowCreateNiuma"]["type"] != "boolean" {
			t.Fatalf("%s permissions.allowCreateNiuma type = %v, want boolean", tool, perms["allowCreateNiuma"]["type"])
		}
	}

	env := newM7Env(t)
	cosID, _ := env.seedCoS()
	leaderID, _ := env.createLeader("Leader Perm")
	spawned, serr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": "Worker Perm", "prompt": "do the work",
	})
	if serr != nil {
		t.Fatalf("worker_spawn: %v", serr)
	}
	niumaID := spawned["agent"].(map[string]any)["id"].(string)

	// agent_update: partial permissions update keeps sibling switches.
	if out, serr := adminToolCall(t, env, cosID, "agent_update", map[string]any{
		"agentId":     leaderID,
		"permissions": map[string]any{"allowCreateNiuma": false, "maxNiuma": 4},
	}); serr != nil {
		t.Fatalf("agent_update set permissions: %v", serr)
	} else if cfg := decodeConfigObject(t, out["config"]); !permissionsContain(cfg["permissions"], map[string]any{
		"allowCreateNiuma": false, "maxNiuma": float64(4),
	}) {
		t.Fatalf("leader permissions after initial set = %v", cfg["permissions"])
	}
	out, serr := adminToolCall(t, env, cosID, "agent_update", map[string]any{
		"agentId":     leaderID,
		"permissions": map[string]any{"maxNiuma": 2},
	})
	if serr != nil {
		t.Fatalf("agent_update partial permissions: %v", serr)
	}
	perms := decodeConfigObject(t, out["config"])["permissions"]
	if !permissionsContain(perms, map[string]any{"allowCreateNiuma": false, "maxNiuma": float64(2)}) {
		t.Fatalf("partial permissions update wiped sibling: %v", perms)
	}
	eff := effectiveConfigMap(t, env, leaderID)
	if !permissionsContain(eff["permissions"], map[string]any{"maxNiuma": float64(2), "allowCreateNiuma": false}) {
		t.Fatalf("effective permissions after partial update = %v, want maxNiuma 2 allowCreateNiuma false", eff["permissions"])
	}
	if _, serr := adminToolCall(t, env, cosID, "agent_update", map[string]any{
		"agentId": leaderID, "permissions": map[string]any{"max_niuma": 3},
	}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_update snake_case permission: want BAD_ARG, got %v", serr)
	}

	// worker_config: flat permissions field deep-merges with stored permissions,
	// and snake_case permission keys are rejected.
	if _, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID,
		"permissions": map[string]any{
			"networkAccess": false, "workspaceAccess": false, "maxNiuma": 3,
		},
	}); serr != nil {
		t.Fatalf("worker_config permissions: %v", serr)
	}
	out, serr = env.callTool(leaderID, "worker_config", map[string]any{
		"agentId":     niumaID,
		"permissions": map[string]any{"networkAccess": true},
	})
	if serr != nil {
		t.Fatalf("worker_config partial permissions: %v", serr)
	}
	cfg := decodeConfigObject(t, out["config"])
	if !permissionsContain(cfg["permissions"], map[string]any{
		"networkAccess": true, "workspaceAccess": false, "maxNiuma": float64(3),
	}) {
		t.Fatalf("worker_config partial permissions wiped siblings: %v", cfg["permissions"])
	}
	if _, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "permissions": map[string]any{"max_niuma": 2},
	}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("worker_config snake_case permission: want BAD_ARG, got %v", serr)
	}
}

func permissionsContain(raw any, want map[string]any) bool {
	got, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

func TestWorkerConfigAndAgentUpdateRejectUnknownFields(t *testing.T) {
	env := newM7Env(t)
	cosID, _ := env.seedCoS()
	leaderID, _ := env.createLeader("Leader Unknown")
	spawned, serr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": "Worker Unknown", "prompt": "do the work",
	})
	if serr != nil {
		t.Fatalf("worker_spawn: %v", serr)
	}
	niumaID := spawned["agent"].(map[string]any)["id"].(string)
	beforeRaw, err := env.store.GetAgentConfig(env.ctx, niumaID)
	if err != nil {
		t.Fatalf("read config before: %v", err)
	}
	auditsBefore, err := env.app.BossConfigAudits(env.ctx, niumaID, 100)
	if err != nil {
		t.Fatalf("list audits before: %v", err)
	}

	workerCases := []map[string]any{
		{"agentId": niumaID, "bogus": true},
		{"agentId": niumaID, "projectID": "proj_typo"},
		{"agentId": niumaID, "config": map[string]any{"bogus": true}},
		{"agentId": niumaID, "config": map[string]any{"permissions": map[string]any{"max_niuma": 3}}},
		{"agentId": niumaID, "config": map[string]any{"projectId": "p1", "defaultProjectId": "p2"}},
	}
	for i, args := range workerCases {
		if out, terr := env.callTool(leaderID, "worker_config", args); terr == nil {
			t.Fatalf("worker_config case %d %v: want BAD_ARG, got success %v", i, args, out)
		} else if terr.Code != shared.CodeBadArg {
			t.Fatalf("worker_config case %d %v: want BAD_ARG, got %s (%s)", i, args, terr.Code, terr.Message)
		}
	}

	agentCases := []map[string]any{
		{"agentId": niumaID, "bogus": true},
		{"agentId": niumaID, "projectID": "proj_typo"},
		{"agentId": niumaID, "permissions": map[string]any{"max_niuma": 3}},
		{"agentId": niumaID, "config": map[string]any{"bogus": true}},
	}
	for i, args := range agentCases {
		if out, terr := env.callTool(cosID, "agent_update", args); terr == nil {
			t.Fatalf("agent_update case %d %v: want BAD_ARG, got success %v", i, args, out)
		} else if terr.Code != shared.CodeBadArg {
			t.Fatalf("agent_update case %d %v: want BAD_ARG, got %s (%s)", i, args, terr.Code, terr.Message)
		}
	}

	if _, err := env.app.UpdateAgentConfig(env.ctx, niumaID, []byte(`{"bogus":true}`)); err == nil {
		t.Fatalf("UpdateAgentConfig unknown key: want error")
	} else if sharedErr, ok := shared.AsError(err); !ok || sharedErr.Code != shared.CodeBadArg {
		t.Fatalf("UpdateAgentConfig unknown key = %v, want BAD_ARG", err)
	}

	if _, err := env.app.CreateNiuma(env.ctx, leaderID, shared.WorkerCreateInput{
		Prompt: "x", Config: json.RawMessage(`{"bogus":true}`),
	}, shared.BossMemberID); err == nil {
		t.Fatalf("CreateNiuma unknown config key: want error")
	} else if sharedErr, ok := shared.AsError(err); !ok || sharedErr.Code != shared.CodeBadArg {
		t.Fatalf("CreateNiuma unknown config key = %v, want BAD_ARG", err)
	}
	if _, err := env.app.CreateLeader(env.ctx, shared.CreateAgentInput{
		Name: "Unknown L", Runtime: shared.RuntimeFake, Config: json.RawMessage(`{"bogus":true}`),
	}); err == nil {
		t.Fatalf("CreateLeader unknown config key: want error")
	} else if sharedErr, ok := shared.AsError(err); !ok || sharedErr.Code != shared.CodeBadArg {
		t.Fatalf("CreateLeader unknown config key = %v, want BAD_ARG", err)
	}
	if out, terr := env.callTool(leaderID, "worker_spawn", map[string]any{"prompt": "x", "bogus": true}); terr == nil {
		t.Fatalf("worker_spawn unknown arg: want BAD_ARG, got success %v", out)
	} else if terr.Code != shared.CodeBadArg {
		t.Fatalf("worker_spawn unknown arg: want BAD_ARG, got %s", terr.Code)
	}

	afterRaw, err := env.store.GetAgentConfig(env.ctx, niumaID)
	if err != nil {
		t.Fatalf("read config after: %v", err)
	}
	if string(afterRaw) != string(beforeRaw) {
		t.Fatalf("rejected calls changed stored config:\nbefore=%s\nafter=%s", beforeRaw, afterRaw)
	}
	auditsAfter, err := env.app.BossConfigAudits(env.ctx, niumaID, 100)
	if err != nil {
		t.Fatalf("list audits after: %v", err)
	}
	if len(auditsAfter) != len(auditsBefore) {
		t.Fatalf("rejected calls wrote config audits: %d -> %d", len(auditsBefore), len(auditsAfter))
	}
}

func TestAgentUpdateProjectIDAndInheritAliasesTakeEffect(t *testing.T) {
	env := newM7Env(t)
	cosID, _ := env.seedCoS()
	leaderID, _ := env.createLeader("Leader AU")
	if _, err := env.app.UpdateAgentConfig(env.ctx, leaderID, []byte(`{"model":"leader-model"}`)); err != nil {
		t.Fatalf("set leader model: %v", err)
	}
	proj, perr := env.createProjectAsBoss(t, map[string]any{"name": "agent-update-proj"})
	if perr != nil {
		t.Fatalf("create project: %v", perr)
	}
	projID := proj["id"].(string)
	spawned, serr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": "Worker AU", "prompt": "do the work",
		"config": map[string]any{"model": nil, "inheritLeaderConfig": true},
	})
	if serr != nil {
		t.Fatalf("worker_spawn: %v", serr)
	}
	niumaID := spawned["agent"].(map[string]any)["id"].(string)

	out, serr := adminToolCall(t, env, cosID, "agent_update", map[string]any{
		"agentId": niumaID, "projectId": projID, "inherit": false,
	})
	if serr != nil {
		t.Fatalf("agent_update projectId/inherit: %v", serr)
	}
	cfg := decodeConfigObject(t, out["config"])
	if cfg["defaultProjectId"] != projID || cfg["inheritLeaderConfig"] != false {
		t.Fatalf("agent_update config = %v, want defaultProjectId=%s inheritLeaderConfig=false", cfg, projID)
	}
	for _, legacy := range []string{"projectId", "inherit"} {
		if _, has := cfg[legacy]; has {
			t.Fatalf("agent_update config stored tool alias %q: %v", legacy, cfg)
		}
	}
	eff := effectiveConfigMap(t, env, niumaID)
	if eff["defaultProjectId"] != projID {
		t.Fatalf("agent_update effective defaultProjectId = %v, want %s", eff["defaultProjectId"], projID)
	}
	if eff["model"] == "leader-model" {
		t.Fatalf("agent_update inherit=false still inherits leader model: %v", eff["model"])
	}
}

func TestLegacyPersistedWorkerConfigAliasesCompatible(t *testing.T) {
	env := newM7Env(t)
	leaderID, _ := env.createLeader("Leader Legacy")
	if _, err := env.app.UpdateAgentConfig(env.ctx, leaderID, []byte(`{"model":"leader-model"}`)); err != nil {
		t.Fatalf("set leader model: %v", err)
	}
	proj, perr := env.createProjectAsBoss(t, map[string]any{"name": "legacy-proj"})
	if perr != nil {
		t.Fatalf("create project: %v", perr)
	}
	projID := proj["id"].(string)
	spawned, serr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": "Worker Legacy", "prompt": "do the work",
		"config": map[string]any{"model": nil},
	})
	if serr != nil {
		t.Fatalf("worker_spawn: %v", serr)
	}
	niumaID := spawned["agent"].(map[string]any)["id"].(string)

	legacy := `{"role":"niuma","runtime":"dsh","model":"","projectId":"` + projID +
		`","inherit":false,"futureField":{"keep":true},"permissions":{}}`
	if err := env.store.PutAgentConfig(env.ctx, niumaID, legacy, "legacy", legacy, legacy, nowString()); err != nil {
		t.Fatalf("seed legacy config: %v", err)
	}

	// Read path stays tolerant and applies legacy aliases without losing fields.
	detail, err := env.app.GetAgentDetail(env.ctx, niumaID)
	if err != nil {
		t.Fatalf("read legacy config detail: %v", err)
	}
	eff := decodeConfigObject(t, detail.EffectiveConfig)
	if eff["defaultProjectId"] != projID {
		t.Fatalf("legacy projectId alias not effective: %v", eff)
	}
	if eff["model"] == "leader-model" {
		t.Fatalf("legacy inherit=false alias not effective: %v", eff)
	}

	// Writing an unrelated field migrates aliases to canonical names while
	// preserving unknown legacy fields.
	out, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "prompt": "updated legacy",
	})
	if serr != nil {
		t.Fatalf("worker_config on legacy config: %v", serr)
	}
	cfg := decodeConfigObject(t, out["config"])
	if cfg["defaultProjectId"] != projID || cfg["inheritLeaderConfig"] != false {
		t.Fatalf("legacy config after update = %v, want canonical aliases preserved", cfg)
	}
	for _, legacyKey := range []string{"projectId", "inherit"} {
		if _, has := cfg[legacyKey]; has {
			t.Fatalf("legacy config still has alias %q after update: %v", legacyKey, cfg)
		}
	}
	if _, has := cfg["futureField"]; !has {
		t.Fatalf("unknown legacy field dropped on update: %v", cfg)
	}
	if cfg["prompt"] != "updated legacy" {
		t.Fatalf("prompt update = %v", cfg["prompt"])
	}

	// A skills-only update also preserves unknown legacy fields.
	outSkills, serr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "skills": []string{"do-task"},
	})
	if serr != nil {
		t.Fatalf("worker_config skills on legacy config: %v", serr)
	}
	cfgSkills := decodeConfigObject(t, outSkills["config"])
	if _, has := cfgSkills["futureField"]; !has {
		t.Fatalf("unknown legacy field dropped on skills update: %v", cfgSkills)
	}
	if cfgSkills["defaultProjectId"] != projID || cfgSkills["inheritLeaderConfig"] != false {
		t.Fatalf("aliases lost on skills update: %v", cfgSkills)
	}
}
