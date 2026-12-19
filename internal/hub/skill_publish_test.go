package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// TestPlatformSkillUpdateHTTPAutoPublishesToSelectedAgents exercises the boss
// HTTP path end to end: PATCH /api/v1/skills/{platform id} keeps the existing
// {skill} response shape (no breaking API change), hot reloads a live selected
// agent with the new content (session kept, raw config untouched), and writes
// the skill.publish audit row attributed to boss.
func TestPlatformSkillUpdateHTTPAutoPublishesToSelectedAgents(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// A leader (runtime fake) is created with the default platform skills, so
	// its persisted config selects platform-model.
	status, body := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "平台发布负责人", "runtime": shared.RuntimeFake,
	})
	if status != http.StatusOK {
		t.Fatalf("create leader = %d %v", status, body)
	}
	leaderID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/start", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("start leader = %d %v", status, body)
	}
	if got := env.rt.spawnCountFor(leaderID); got != 1 {
		t.Fatalf("initial spawn count = %d, want 1", got)
	}
	// Persist a session id so hot reload preservation is observable over HTTP.
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "sess-hub-publish", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("set session: %v", err)
	}
	rawBefore, err := env.store.GetAgentConfig(ctx, leaderID)
	if err != nil {
		t.Fatalf("read raw config: %v", err)
	}

	newName := "平台模型 v2"
	newBody := "# 平台模型 v2\n\nNEW-HUB-PLATFORM-BODY\n"
	status, body = env.do(http.MethodPatch, "/api/v1/skills/platform-model", env.boss, map[string]any{
		"name": newName, "body": newBody,
	})
	if status != http.StatusOK {
		t.Fatalf("patch platform skill = %d %v", status, body)
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("response data = %#v", body["data"])
	}
	// Existing response shape stays exactly {skill}; no new/changed envelope.
	if len(data) != 1 {
		t.Fatalf("response data keys = %v, want only skill", data)
	}
	skill, ok := data["skill"].(map[string]any)
	if !ok {
		t.Fatalf("response skill = %#v", data["skill"])
	}
	if skill["id"] != "platform-model" || skill["name"] != newName || skill["body"] != newBody {
		t.Fatalf("patched skill = %v", skill)
	}
	if skill["createdByKind"] != "platform" || skill["enabled"] != true {
		t.Fatalf("patched skill metadata = %v", skill)
	}

	// The live selected leader was Stop→Start hot reloaded once; the runtime
	// spec carries the new content and the preserved session id.
	if got := env.rt.spawnCountFor(leaderID); got != 2 {
		t.Fatalf("spawn count after platform skill PATCH = %d, want 2 (initial + hot reload)", got)
	}
	spec, ok := env.rt.spawnSpecFor(leaderID)
	if !ok {
		t.Fatalf("no spawn spec recorded for leader")
	}
	if spec.SessionID != "sess-hub-publish" {
		t.Fatalf("hot reload lost session: spec=%q want sess-hub-publish", spec.SessionID)
	}
	foundSkill := false
	for _, sk := range spec.Skills {
		if sk.ID == "platform-model" {
			foundSkill = true
			if sk.Title != newName || !strings.Contains(sk.Content, "NEW-HUB-PLATFORM-BODY") {
				t.Fatalf("hot-reloaded platform-model spec skill = %+v", sk)
			}
		}
	}
	if !foundSkill {
		t.Fatalf("hot-reloaded spec missing platform-model: %+v", spec.Skills)
	}
	agent, found, err := env.store.GetAgent(ctx, leaderID)
	if err != nil || !found {
		t.Fatalf("get leader after PATCH: found=%v err=%v", found, err)
	}
	if agent.Status != shared.AgentIdle {
		t.Fatalf("leader status after hot reload = %s, want idle", agent.Status)
	}
	if agent.SessionID != "sess-hub-publish" {
		t.Fatalf("persisted session after hot reload = %q", agent.SessionID)
	}
	rawAfter, err := env.store.GetAgentConfig(ctx, leaderID)
	if err != nil {
		t.Fatalf("read raw config after: %v", err)
	}
	if string(rawAfter) != string(rawBefore) {
		t.Fatalf("raw config changed by platform publish:\nbefore=%s\nafter=%s", rawBefore, rawAfter)
	}

	// skill.publish audit: actor boss, target platform-model, detail lists the
	// eligible/hot-reloaded agent and the changed fields.
	var total int
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'skill.publish' AND target = 'platform-model'`).Scan(&total); err != nil {
		t.Fatalf("count skill.publish: %v", err)
	}
	if total != 1 {
		t.Fatalf("skill.publish rows = %d, want 1", total)
	}
	var actor, rawDetail string
	if err := env.db.QueryRow(`SELECT actor_id, detail FROM audit_log WHERE action = 'skill.publish' AND target = 'platform-model' ORDER BY id DESC LIMIT 1`).Scan(&actor, &rawDetail); err != nil {
		t.Fatalf("query skill.publish: %v", err)
	}
	if actor != "boss" {
		t.Fatalf("skill.publish actor = %q, want boss", actor)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(rawDetail), &detail); err != nil {
		t.Fatalf("decode skill.publish detail %q: %v", rawDetail, err)
	}
	if detail["skillId"] != "platform-model" {
		t.Fatalf("skill.publish skillId = %v", detail["skillId"])
	}
	for _, key := range []string{"eligibleAgents", "hotReloaded", "deferred"} {
		arr, ok := detail[key].([]any)
		if !ok {
			t.Fatalf("skill.publish %s = %#v, want array", key, detail[key])
		}
		if key != "deferred" {
			if len(arr) != 1 || arr[0] != leaderID {
				t.Fatalf("skill.publish %s = %v, want [%s]", key, arr, leaderID)
			}
		} else if len(arr) != 0 {
			t.Fatalf("skill.publish deferred = %v, want []", arr)
		}
	}
	changed, ok := detail["changed"].([]any)
	if !ok || len(changed) != 2 {
		t.Fatalf("skill.publish changed = %#v, want [name body]", detail["changed"])
	}
}
