package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
)

// appSkillIDs decodes the effective-config skills ids.
func appSkillIDs(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var payload struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode effective config: %v", err)
	}
	sort.Strings(payload.Skills)
	return payload.Skills
}

func TestSkillRepositoryOwnershipAndAudit(t *testing.T) {
	env := newAppEnv(t)
	leader1, _, _ := env.createLeader("leader-1")
	leader2, _, _ := env.createLeader("leader-2")
	niumaID, _, _ := env.spawnWorker(leader1, map[string]any{"name": "开发"})
	ctx := context.Background()

	// leader creates a repo entry (leader-owned).
	created, toolErr := env.callTool(leader1, "skill_create", map[string]any{
		"slug": "team-coding-style", "name": "团队编码风格", "description": "风格约束",
		"body": "# 团队编码风格\n\n- 小步提交\n", "enabled": true,
	})
	if toolErr != nil {
		t.Fatalf("skill_create: %v", toolErr)
	}
	skill := created.(map[string]any)["skill"].(map[string]any)
	if skill["id"] != "team-coding-style" || skill["createdBy"] != leader1 || skill["createdByKind"] != "leader" || skill["body"] == nil {
		t.Fatalf("created skill = %v", skill)
	}

	// skill_get returns the full entry (latest body) to any leader/cos.
	got, toolErr := env.callToolFull(leader1, "skill_get", map[string]any{"id": "team-coding-style"})
	if toolErr != nil {
		t.Fatalf("leader skill_get: %v", toolErr)
	}
	gotSkill := got.(map[string]any)["skill"].(map[string]any)
	if gotSkill["body"] != "# 团队编码风格\n\n- 小步提交\n" || gotSkill["createdByKind"] != "leader" {
		t.Fatalf("skill_get = %v", gotSkill)
	}
	seeded, toolErr := env.callToolFull(leader1, "skill_get", map[string]any{"id": "chat-requirements"})
	if toolErr != nil || seeded.(map[string]any)["skill"].(map[string]any)["name"] != "聊需求" {
		t.Fatalf("skill_get seeded = %v err=%v", seeded, toolErr)
	}
	if _, toolErr := env.callTool(leader1, "skill_get", map[string]any{"id": "missing-skill"}); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("skill_get unknown: want NOT_FOUND, got %v", toolErr)
	}

	// M9 matrix: any leader may update a leader-created skill (incl. another
	// leader's); platform-fixed rows stay forbidden, and niuma cannot use skill tools.
	if _, toolErr := env.callTool(leader2, "skill_update", map[string]any{"id": "team-coding-style", "description": "由其他 leader 更新"}); toolErr != nil {
		t.Fatalf("other leader skill_update (leader-created) should be allowed: %v", toolErr)
	}
	if got, gerr := env.app.GetSkillRepo(ctx, "team-coding-style"); gerr != nil || got.Description != "由其他 leader 更新" || got.CreatedBy != leader1 || got.CreatedByKind != "leader" {
		t.Fatalf("leader2 update of leader-created skill = %+v err=%v", got, gerr)
	}
	if _, toolErr := env.callTool(leader2, "skill_update", map[string]any{"id": "chat-requirements", "name": "x"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader update platform-fixed skill: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(leader2, "skill_delete", map[string]any{"id": "chat-requirements"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader delete platform-fixed skill: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(niumaID, "skill_list", map[string]any{}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma skill_list: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(niumaID, "skill_create", map[string]any{"slug": "n", "name": "n", "body": "b"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma skill_create: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	if _, toolErr := env.callTool(niumaID, "skill_get", map[string]any{"id": "chat-requirements"}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma skill_get: want TOOL_FORBIDDEN, got %v", toolErr)
	}

	// Tool surface stays at wantToolCount (now 67; no role filtering).
	if got := len(env.app.ToolSpecs()); got != wantToolCount {
		t.Fatalf("production tool count = %d, want %d", got, wantToolCount)
	}

	// Owner can update; disabled entries stay out of enabled-only lists.
	if _, toolErr := env.callTool(leader1, "skill_update", map[string]any{
		"id": "team-coding-style", "name": "团队编码风格 v2", "enabled": false,
	}); toolErr != nil {
		t.Fatalf("owner skill_update: %v", toolErr)
	}
	// skill_list now includes the per-skill "overridden" flag, so a full list
	// can exceed the 1KB inline cap; callToolFull reads the materialized JSON.
	list, toolErr := env.callToolFull(leader1, "skill_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("skill_list: %v", toolErr)
	}
	for _, item := range list.(map[string]any)["skills"].([]any) {
		if item.(map[string]any)["id"] == "team-coding-style" {
			t.Fatalf("disabled skill shown in enabled-only list: %v", item)
		}
	}
	list, _ = env.callToolFull(leader1, "skill_list", map[string]any{"includeDisabled": true})
	foundDisabled := false
	for _, item := range list.(map[string]any)["skills"].([]any) {
		if item.(map[string]any)["id"] == "team-coding-style" && item.(map[string]any)["enabled"] == false {
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("disabled skill missing from includeDisabled list")
	}

	// Boss repository service: create/duplicate/invalid/unknown.
	bossSkill, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "boss-review", Name: "评审规范", Body: "# 评审\n- 先结论\n",
	})
	if err != nil || bossSkill.CreatedByKind != "boss" {
		t.Fatalf("boss create = %+v err=%v", bossSkill, err)
	}
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{Slug: "boss-review", Name: "x", Body: "b"}); err == nil {
		t.Fatalf("duplicate slug must conflict")
	}
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{Slug: "Bad Slug", Name: "x", Body: "b"}); err == nil {
		t.Fatalf("invalid slug must be rejected")
	}
	if _, err := env.app.GetSkillRepo(ctx, "missing-skill"); err == nil {
		t.Fatalf("unknown skill must be NOT_FOUND")
	}
	if err := env.app.DeleteRepoSkill(ctx, "boss", "boss", "boss-review"); err != nil {
		t.Fatalf("boss delete: %v", err)
	}

	// All mutations wrote audit rows.
	for _, action := range []string{"skill.create", "skill.update", "skill.delete"} {
		var count int
		if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ?`, action).Scan(&count); err != nil {
			t.Fatalf("audit query %s: %v", action, err)
		}
		if count == 0 {
			t.Fatalf("audit action %q missing", action)
		}
	}
}

func TestLeaderSkillDefaultsNoInheritanceAndSkipsMissing(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leader1, _, _ := env.createLeader("leader-1")

	// Default selection = repo default_selected entries.
	detail, err := env.app.GetAgentDetail(ctx, leader1)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	var cfg struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(detail.Config, &cfg); err != nil {
		t.Fatalf("decode leader config: %v", err)
	}
	sort.Strings(cfg.Skills)
	wantDefaults := []string{"write-frame", "advance-issue", "lead-niuma"}
	sort.Strings(wantDefaults)
	if strings.Join(cfg.Skills, ",") != strings.Join(wantDefaults, ",") {
		t.Fatalf("leader default skills = %v, want %v", cfg.Skills, wantDefaults)
	}
	if got := appSkillIDs(t, detail.EffectiveConfig); strings.Join(got, ",") != strings.Join(wantDefaults, ",") {
		t.Fatalf("leader effective skills = %v", got)
	}

	// An explicitly empty selection is honored (only omitted skills use defaults).
	empty, cerr := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "explicit-empty", Runtime: shared.RuntimeFake, Model: "m", Provider: "p", Skills: []string{},
	})
	if cerr != nil {
		t.Fatalf("create leader with empty skills: %v", cerr)
	}
	emptyDetail, cerr := env.app.GetAgentDetail(ctx, empty.Agent.ID)
	if cerr != nil {
		t.Fatalf("empty detail: %v", cerr)
	}
	var emptyCfg struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(emptyDetail.Config, &emptyCfg); err != nil {
		t.Fatalf("decode empty config: %v", err)
	}
	if len(emptyCfg.Skills) != 0 {
		t.Fatalf("explicit empty skills = %v, want none", emptyCfg.Skills)
	}

	// Explicit selection replaces defaults; niuma inherits none of them.
	if _, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"runtime":"fake","skills":["lead-niuma"]}`)); err != nil {
		t.Fatalf("patch leader skills: %v", err)
	}
	niumaID, _, _ := env.spawnWorker(leader1, map[string]any{"name": "开发", "skills": []string{"do-task"}})
	if _, err := env.app.StartAgent(ctx, leader1); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	// Prompt injection renders the repo name (Chinese title) as the heading.
	if _, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["chat-requirements","advance-issue"]}`)); err != nil {
		t.Fatalf("patch leader skills for prompt: %v", err)
	}
	if _, err := env.app.StopAgent(ctx, leader1); err != nil {
		t.Fatalf("stop leader: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, leader1); err != nil {
		t.Fatalf("start leader with prompt skills: %v", err)
	}
	leaderSpec := env.rt.spawns[leader1]
	promptText := leaderSpec.SystemPrompt
	for _, want := range []string{"### 聊需求", "### 推进 issue"} {
		if !strings.Contains(promptText, want) {
			t.Fatalf("agent SystemPrompt missing %q:\n%s", want, promptText)
		}
	}
	niumaSpec := env.rt.spawns[niumaID]
	if len(niumaSpec.Skills) != 1 || niumaSpec.Skills[0].ID != "do-task" || niumaSpec.Skills[0].Content == "" {
		t.Fatalf("niuma spec skills = %+v (must not inherit leader)", niumaSpec.Skills)
	}

	// worker_spawn validates enabled repo ids too.
	if _, toolErr := env.callTool(leader1, "worker_spawn", map[string]any{
		"name": "bad-worker", "skills": []string{"missing-skill"},
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("worker_spawn unknown skill: want BAD_ARG, got %v", toolErr)
	}

	// Unknown / disabled selections are rejected.
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "bad", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p", Skills: []string{"no-such-skill"},
	}); err == nil {
		t.Fatalf("unknown skill selection must fail")
	}
	disabled, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "disabled-skill", Name: "禁用", Body: "b", Enabled: boolPtrTest(false),
	})
	if err != nil {
		t.Fatalf("create disabled skill: %v", err)
	}
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "disabled", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p", Skills: []string{disabled.ID},
	}); err == nil {
		t.Fatalf("disabled skill selection must fail")
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["`+disabled.ID+`"]}`)); err == nil {
		t.Fatalf("disabled skill config patch must fail")
	}

	// Deleting a referenced skill is allowed; resolution skips the stale id.
	if err := env.app.DeleteRepoSkill(ctx, "boss", "boss", "lead-niuma"); err != nil {
		t.Fatalf("delete referenced skill: %v", err)
	}
	detail, err = env.app.GetAgentDetail(ctx, leader1)
	if err != nil {
		t.Fatalf("detail after delete: %v", err)
	}
	got := appSkillIDs(t, detail.EffectiveConfig)
	sort.Strings(got)
	if strings.Join(got, ",") != "advance-issue,chat-requirements" {
		t.Fatalf("deleted skill resolution = %v, want remaining advance-issue/chat-requirements", got)
	}
}

func boolPtrTest(v bool) *bool { return &v }

func TestNiumaSkillsConfigPatchNoHotReloadKeepsSession(t *testing.T) {
	env := newAppEnv(t)
	leader1, _, _ := env.createLeader("leader-1")
	ctx := context.Background()
	niumaID, _, _ := env.spawnWorker(leader1, map[string]any{"name": "开发", "skills": []string{"do-task"}})
	baseSpawns := env.rt.spawnCountFor(niumaID)
	baseStops := env.rt.stopsFor(niumaID)
	oldSpec := env.rt.spawns[niumaID]
	// Simulate an existing runtime session/status that the config patch must
	// preserve without restarting.
	if err := env.store.UpdateAgentStatus(ctx, niumaID, shared.AgentIdle, "sess-hot", nowString()); err != nil {
		t.Fatalf("set session: %v", err)
	}

	updated, toolErr := env.callTool(leader1, "worker_config", map[string]any{
		"agentId": niumaID, "skills": []string{"advance-issue"},
	})
	if toolErr != nil {
		t.Fatalf("worker_config skills: %v", toolErr)
	}
	result := updated.(map[string]any)
	if result["hotReloaded"] == true {
		t.Fatalf("worker_config hotReloaded = true; no Stop→Start should run")
	}
	if got := env.rt.spawnCountFor(niumaID); got != baseSpawns {
		t.Fatalf("spawn count after config patch = %d, want %d (no hot reload)", got, baseSpawns)
	}
	if got := env.rt.stopsFor(niumaID); got != baseStops {
		t.Fatalf("runtime stops after config patch = %d, want %d", got, baseStops)
	}
	spec := env.rt.spawns[niumaID]
	if spec.SkillMode != oldSpec.SkillMode || len(spec.Skills) != len(oldSpec.Skills) ||
		spec.Skills[0].ID != "do-task" || spec.Skills[0].Content != oldSpec.Skills[0].Content {
		t.Fatalf("running spec skills changed without restart: %+v", spec.Skills)
	}
	if got := env.agent(niumaID).Status; got != shared.AgentIdle {
		t.Fatalf("niuma status after config patch = %v", got)
	}
	if got := env.agent(niumaID).SessionID; got != "sess-hot" {
		t.Fatalf("config patch changed session: %q", got)
	}
	if effSk, ok := effectiveSkillForTest(t, env, niumaID, "advance-issue"); !ok || effSk.Content == "" {
		t.Fatalf("effective niuma skill after config patch = %+v ok=%v", effSk, ok)
	}

	// Disabled selection via worker_config is rejected and does not reload.
	disabled, _ := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "off-skill", Name: "禁用", Body: "b", Enabled: boolPtrTest(false),
	})
	if _, toolErr := env.callTool(leader1, "worker_config", map[string]any{
		"agentId": niumaID, "skills": []string{disabled.ID},
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("disabled worker skill: want BAD_ARG, got %v", toolErr)
	}
	if got := env.rt.spawnCountFor(niumaID); got != baseSpawns {
		t.Fatalf("rejected config reloaded niuma (spawns=%d)", got)
	}

	// Leaders accept skills config without any hot reload either.
	detail, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["write-frame"]}`))
	if err != nil {
		t.Fatalf("leader skills patch: %v", err)
	}
	if detail.HotReloaded {
		t.Fatalf("leader must not be hot reloaded")
	}
}

func stringPtrTest(v string) *string { return &v }

func TestSkillSlugRenameUpdatesAgentConfigsAndAudit(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leader1, _, _ := env.createLeader("leader-1")
	leader2, _, _ := env.createLeader("leader-2")
	created, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "old-style", Name: "旧风格", Description: "desc", Body: "# 旧风格\n- body\n",
	})
	if err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "taken-style", Name: "占用", Body: "b",
	}); err != nil {
		t.Fatalf("create taken skill: %v", err)
	}
	niumaID, _, _ := env.spawnWorker(leader1, map[string]any{"name": "开发", "skills": []string{"old-style"}})
	for _, agentID := range []string{leader1, leader2, niumaID} {
		if _, err := env.app.UpdateAgentConfig(ctx, agentID, []byte(`{"skills":["old-style"]}`)); err != nil {
			t.Fatalf("assign skill to %s: %v", agentID, err)
		}
	}

	renamed, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "old-style", SkillPatchInput{
		Slug: stringPtrTest("new-style"), Name: stringPtrTest("新风格"),
	})
	if err != nil {
		t.Fatalf("rename skill: %v", err)
	}
	if renamed.ID != "new-style" || renamed.Name != "新风格" || renamed.Body != created.Body || !renamed.Enabled {
		t.Fatalf("renamed skill = %+v", renamed)
	}
	if _, err := env.app.GetSkillRepo(ctx, "old-style"); err == nil {
		t.Fatalf("old skill id still resolvable")
	}
	if got, err := env.app.GetSkillRepo(ctx, "new-style"); err != nil || got.ID != "new-style" {
		t.Fatalf("new skill id = %+v err=%v", got, err)
	}

	// Every referencing agent config was rewritten in place.
	for _, agentID := range []string{leader1, leader2, niumaID} {
		raw, err := env.store.GetAgentConfig(ctx, agentID)
		if err != nil {
			t.Fatalf("agent config %s: %v", agentID, err)
		}
		var cfg struct {
			Skills []string `json:"skills"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatalf("decode config %s: %v", agentID, err)
		}
		if len(cfg.Skills) != 1 || cfg.Skills[0] != "new-style" {
			t.Fatalf("agent %s skills = %v, want [new-style]", agentID, cfg.Skills)
		}
	}
	// Effective hydrate + prompt-relevant content follow the new id.
	detail, err := env.app.GetAgentDetail(ctx, leader1)
	if err != nil {
		t.Fatalf("leader detail: %v", err)
	}
	if got := appSkillIDs(t, detail.EffectiveConfig); len(got) != 1 || got[0] != "new-style" {
		t.Fatalf("effective skills after rename = %v", got)
	}
	// Config audits were written for the rewritten agents (changed_by=system).
	var configAudits int
	if err := env.db.QueryRow(`SELECT count(*) FROM agent_config_audits WHERE changed_by = 'system' AND after LIKE '%new-style%'`).Scan(&configAudits); err != nil {
		t.Fatalf("config audit query: %v", err)
	}
	if configAudits < 3 {
		t.Fatalf("config audits after rename = %d, want >=3", configAudits)
	}
	// skill.rename + skill.update audit rows (old/new captured).
	var renameDetail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'skill.rename' AND target = 'new-style'`).Scan(&renameDetail); err != nil {
		t.Fatalf("skill.rename audit: %v", err)
	}
	if !strings.Contains(renameDetail, `"oldId":"old-style"`) || !strings.Contains(renameDetail, `"newId":"new-style"`) || !strings.Contains(renameDetail, `"affectedAgents":3`) {
		t.Fatalf("skill.rename detail = %s", renameDetail)
	}
	var updateCount int
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'skill.update' AND target = 'new-style'`).Scan(&updateCount); err != nil || updateCount == 0 {
		t.Fatalf("skill.update audit after rename = %d err=%v", updateCount, err)
	}

	// Duplicate / invalid / empty slugs fail without touching data.
	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "new-style", SkillPatchInput{Slug: stringPtrTest("taken-style")}); err == nil {
		t.Fatalf("duplicate rename must conflict")
	}
	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "new-style", SkillPatchInput{Slug: stringPtrTest("Bad Slug")}); err == nil {
		t.Fatalf("invalid slug must be rejected")
	}
	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "new-style", SkillPatchInput{Slug: stringPtrTest("")}); err == nil {
		t.Fatalf("empty slug must be rejected")
	}
	// Same slug is a normal update (no rename).
	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "new-style", SkillPatchInput{Slug: stringPtrTest("new-style"), Name: stringPtrTest("新风格 v2")}); err != nil {
		t.Fatalf("same-slug update: %v", err)
	}

	// Leader MCP parity: any leader may rename a leader-created skill (incl.
	// another leader's); niuma remains forbidden.
	if _, toolErr := env.callTool(leader1, "skill_create", map[string]any{
		"slug": "leader-old", "name": "Leader 技能", "body": "# leader\n- own\n",
	}); toolErr != nil {
		t.Fatalf("leader skill_create: %v", toolErr)
	}
	updated, toolErr := env.callTool(leader1, "skill_update", map[string]any{
		"id": "leader-old", "slug": "leader-new",
	})
	if toolErr != nil {
		t.Fatalf("leader skill_update rename: %v", toolErr)
	}
	if updated.(map[string]any)["skill"].(map[string]any)["id"] != "leader-new" {
		t.Fatalf("leader rename result = %v", updated)
	}
	if _, toolErr := env.callTool(leader2, "skill_update", map[string]any{
		"id": "leader-new", "slug": "leader-stolen",
	}); toolErr != nil {
		t.Fatalf("other leader rename of leader-created skill should be allowed: %v", toolErr)
	}
	if got, gerr := env.app.GetSkillRepo(ctx, "leader-stolen"); gerr != nil || got.CreatedBy != leader1 || got.CreatedByKind != "leader" {
		t.Fatalf("other leader renamed skill = %+v err=%v", got, gerr)
	}
	if got := latestAuditActor(t, env, "skill.rename", "leader-stolen"); got != leader2 {
		t.Fatalf("leader2 skill.rename audit actor = %q, want %q", got, leader2)
	}
	if _, toolErr := env.callTool(niumaID, "skill_update", map[string]any{
		"id": "new-style", "slug": "niuma-rename",
	}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma skill_update: want TOOL_FORBIDDEN, got %v", toolErr)
	}
}

func TestDSHUsesNativeSkillMode(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("原生技能")
	ctx := context.Background()
	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("start leader: %v", err)
	}
	spec := env.rt.spawns[leaderID]
	if spec.SkillMode != string(agents.SkillModeNative) {
		t.Fatalf("DSH SkillMode = %q, want native", spec.SkillMode)
	}
	if len(spec.Skills) == 0 {
		t.Fatalf("DSH spec skills missing")
	}
	if strings.Contains(spec.SystemPrompt, "### ") {
		t.Fatalf("native skills must not be folded into prompt:\n%s", spec.SystemPrompt)
	}
}

// ----- M9: skill_* for leader + cos, ownership, boss-only defaults -----

func skillFromToolResult(t *testing.T, raw any) map[string]any {
	t.Helper()
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("tool result is not an object: %v", raw)
	}
	skill, ok := m["skill"].(map[string]any)
	if !ok {
		t.Fatalf("tool result missing skill object: %v", raw)
	}
	return skill
}

func skillIDsFromList(t *testing.T, env *appEnv, actorID string, args map[string]any) map[string]map[string]any {
	t.Helper()
	// Many test rows exceed the 1KB inline cap; read the full payload from the
	// materialized tmp output (the list itself is what we assert on).
	raw, toolErr := env.callToolFull(actorID, "skill_list", args)
	if toolErr != nil {
		t.Fatalf("skill_list as %s: %v", actorID, toolErr)
	}
	items, ok := raw.(map[string]any)["skills"].([]any)
	if !ok {
		t.Fatalf("skill_list result missing skills: %v", raw)
	}
	out := map[string]map[string]any{}
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("skill_list item is not an object: %v", item)
		}
		id, _ := entry["id"].(string)
		out[id] = entry
	}
	return out
}

func latestAuditActor(t *testing.T, env *appEnv, action, target string) string {
	t.Helper()
	var actor string
	if err := env.db.QueryRow(`SELECT actor_id FROM audit_log WHERE action = ? AND target = ? ORDER BY id DESC LIMIT 1`, action, target).Scan(&actor); err != nil {
		t.Fatalf("audit query %s/%s: %v", action, target, err)
	}
	return actor
}

func wantSkillForbidden(t *testing.T, env *appEnv, actorID, tool string, args map[string]any, what string) {
	t.Helper()
	if _, toolErr := env.callTool(actorID, tool, args); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("%s: want TOOL_FORBIDDEN, got %v", what, toolErr)
	}
}

// TestSkillPermissionMatrixAndDefaultSelectedLock covers the boss-corrected M9
// skills permission matrix:
//   - tool surface stays at wantToolCount (67); the five skill_* descriptions name leader/cos,
//     the leader-created vs platform-fixed matrix, niuma's limit and boss-only
//     defaultSelected;
//   - skill_list/get: leader and cos read every enabled entry (platform +
//     others); niuma is TOOL_FORBIDDEN on all five skill tools;
//   - leader may update/delete/rename ANY leader-created entry (incl. another
//     leader's), never platform-, cos- or boss-created entries;
//   - cos may update/delete every non-platform entry (leader-, cos-,
//     boss-created; incl. other agents' rows), never platform-fixed entries;
//   - defaultSelected=true is boss-only (leader/cos → TOOL_FORBIDDEN);
//     boss (HTTP actorKind=boss) overrides all and can set/clear it;
//   - every skill.* audit row carries the acting agent id; rename keeps the
//     agent-config reference rewrite.
func TestSkillPermissionMatrixAndDefaultSelectedLock(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leader1, _, _ := env.createLeader("leader-1")
	leader2, _, _ := env.createLeader("leader-2")
	secID, _ := env.seedCoS()
	niumaID, _, _ := env.spawnWorker(leader1, map[string]any{"name": "开发"})

	// ----- tool surface: still wantToolCount (67); five skill tools stay role-agnostic -----
	specs := env.app.ToolSpecs()
	if len(specs) != wantToolCount {
		t.Fatalf("production tool count = %d, want %d", len(specs), wantToolCount)
	}
	descriptions := map[string]string{}
	for _, spec := range specs {
		if strings.HasPrefix(spec.Name, "skill_") {
			descriptions[spec.Name] = spec.Description
		}
	}
	for _, name := range []string{"skill_list", "skill_get", "skill_create", "skill_update", "skill_delete"} {
		desc, ok := descriptions[name]
		if !ok {
			t.Fatalf("tools/list missing %s", name)
		}
		if !strings.Contains(desc, "leader/cos") || !strings.Contains(desc, "niuma") {
			t.Fatalf("%s description must say leader/cos and the niuma limit, got %q", name, desc)
		}
	}
	if len(descriptions) != 6 {
		t.Fatalf("skill_* tool count = %d, want 6", len(descriptions))
	}
	if resetDesc, ok := descriptions["skill_reset"]; !ok || !strings.Contains(resetDesc, "cos") || !strings.Contains(resetDesc, "platform") {
		t.Fatalf("skill_reset description = %q (present=%v), want cos/platform wording", resetDesc, ok)
	}
	// The corrected matrix is visible in the write tools' descriptions.
	for _, name := range []string{"skill_update", "skill_delete"} {
		desc := descriptions[name]
		if !strings.Contains(desc, "leader 创建") || !strings.Contains(desc, "platform") {
			t.Fatalf("%s description must describe leader-created vs platform-fixed matrix, got %q", name, desc)
		}
	}
	if !strings.Contains(descriptions["skill_update"], "defaultSelected") || !strings.Contains(descriptions["skill_create"], "defaultSelected") {
		t.Fatalf("create/update descriptions must mention boss-only defaultSelected: %q / %q", descriptions["skill_create"], descriptions["skill_update"])
	}

	// ----- create rows owned by different actor kinds -----
	leaderSkill := skillFromToolResult(t, func() any {
		raw, toolErr := env.callTool(leader1, "skill_create", map[string]any{
			"slug": "leader-style", "name": "Leader 自建", "body": "# leader style\n",
		})
		if toolErr != nil {
			t.Fatalf("leader skill_create: %v", toolErr)
		}
		return raw
	}())
	if leaderSkill["createdBy"] != leader1 || leaderSkill["createdByKind"] != "leader" {
		t.Fatalf("leader-created ownership = %v/%v", leaderSkill["createdBy"], leaderSkill["createdByKind"])
	}
	secSkill := skillFromToolResult(t, func() any {
		raw, toolErr := env.callTool(secID, "skill_create", map[string]any{
			"slug": "sec-style", "name": "CoS 自建", "description": "CoS 自建技能", "body": "# cos style\n",
		})
		if toolErr != nil {
			t.Fatalf("cos skill_create: %v", toolErr)
		}
		return raw
	}())
	if secSkill["createdBy"] != secID || secSkill["createdByKind"] != "cos" {
		t.Fatalf("cos-created ownership = %v/%v, want %s/cos", secSkill["createdBy"], secSkill["createdByKind"], secID)
	}
	if secSkill["defaultSelected"] != false || secSkill["enabled"] != true {
		t.Fatalf("cos-created defaults = defaultSelected:%v enabled:%v, want false/true", secSkill["defaultSelected"], secSkill["enabled"])
	}
	if got := latestAuditActor(t, env, "skill.create", "sec-style"); got != secID {
		t.Fatalf("skill.create audit actor = %q, want cos %q", got, secID)
	}
	// Another leader's skill, a boss-created skill, a second cos's row and
	// a disabled boss-created row.
	if _, toolErr := env.callTool(leader2, "skill_create", map[string]any{
		"slug": "leader-other", "name": "其他 Leader 技能", "body": "# other leader\n",
	}); toolErr != nil {
		t.Fatalf("leader2 skill_create: %v", toolErr)
	}
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "boss-created", Name: "老板创建", Description: "boss-created", Body: "b",
	}); err != nil {
		t.Fatalf("boss create skill: %v", err)
	}
	if _, err := env.app.CreateRepoSkill(ctx, "another-cos", "cos", SkillWriteInput{
		Slug: "other-sec-created", Name: "另一 CoS 创建", Body: "b",
	}); err != nil {
		t.Fatalf("other cos create skill: %v", err)
	}
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "sec-hidden", Name: "禁用条目", Body: "b", Enabled: boolPtrTest(false),
	}); err != nil {
		t.Fatalf("boss create disabled skill: %v", err)
	}

	// ----- read: leader + cos can read everything enabled -----
	list := skillIDsFromList(t, env, secID, map[string]any{})
	for _, want := range []string{"chat-requirements", "leader-style", "leader-other", "sec-style", "boss-created", "other-sec-created"} {
		if _, ok := list[want]; !ok {
			t.Fatalf("cos enabled skill_list missing %q: %v", want, list)
		}
	}
	if _, ok := list["sec-hidden"]; ok {
		t.Fatalf("disabled skill shown in cos enabled-only list")
	}
	if _, ok := skillIDsFromList(t, env, secID, map[string]any{"includeDisabled": true})["sec-hidden"]; !ok {
		t.Fatalf("disabled skill missing from cos includeDisabled list")
	}
	listLeader := skillIDsFromList(t, env, leader2, map[string]any{})
	for _, want := range []string{"chat-requirements", "leader-style", "sec-style", "boss-created"} {
		if _, ok := listLeader[want]; !ok {
			t.Fatalf("leader enabled skill_list missing %q: %v", want, listLeader)
		}
	}
	for _, id := range []string{"chat-requirements", "leader-style", "leader-other", "sec-style", "boss-created"} {
		raw, toolErr := env.callToolFull(secID, "skill_get", map[string]any{"id": id})
		if toolErr != nil {
			t.Fatalf("cos skill_get %s: %v", id, toolErr)
		}
		if got := skillFromToolResult(t, raw)["id"]; got != id {
			t.Fatalf("cos skill_get %s returned %v", id, got)
		}
	}

	// ----- niuma: all five skill tools stay TOOL_FORBIDDEN -----
	wantSkillForbidden(t, env, niumaID, "skill_list", map[string]any{}, "niuma skill_list")
	wantSkillForbidden(t, env, niumaID, "skill_get", map[string]any{"id": "chat-requirements"}, "niuma skill_get")
	wantSkillForbidden(t, env, niumaID, "skill_create", map[string]any{"slug": "niuma-skill", "name": "n", "body": "b"}, "niuma skill_create")
	wantSkillForbidden(t, env, niumaID, "skill_update", map[string]any{"id": "leader-style", "name": "hacked"}, "niuma skill_update")
	wantSkillForbidden(t, env, niumaID, "skill_delete", map[string]any{"id": "leader-style"}, "niuma skill_delete")
	if _, err := env.app.GetSkillRepo(ctx, "niuma-skill"); err == nil {
		t.Fatalf("niuma skill_create must not create a row")
	}

	// ----- defaultSelected=true is boss-only (leader + cos) -----
	wantSkillForbidden(t, env, leader1, "skill_create", map[string]any{
		"slug": "leader-default", "name": "Leader 默认", "body": "b", "defaultSelected": true,
	}, "leader skill_create defaultSelected=true")
	wantSkillForbidden(t, env, secID, "skill_create", map[string]any{
		"slug": "cos-default", "name": "CoS 默认", "body": "b", "defaultSelected": true,
	}, "cos skill_create defaultSelected=true")
	if _, err := env.app.GetSkillRepo(ctx, "leader-default"); err == nil {
		t.Fatalf("rejected leader defaultSelected create must not create a row")
	}
	if _, err := env.app.GetSkillRepo(ctx, "cos-default"); err == nil {
		t.Fatalf("rejected cos defaultSelected create must not create a row")
	}
	wantSkillForbidden(t, env, leader1, "skill_update", map[string]any{
		"id": "leader-style", "defaultSelected": true, "name": "should not apply",
	}, "leader skill_update defaultSelected=true")
	wantSkillForbidden(t, env, secID, "skill_update", map[string]any{
		"id": "sec-style", "defaultSelected": true, "name": "should not apply",
	}, "cos skill_update defaultSelected=true")
	if got, _ := env.app.GetSkillRepo(ctx, "leader-style"); got.DefaultSelected || got.Name != "Leader 自建" {
		t.Fatalf("rejected leader update partially applied: %+v", got)
	}
	if got, _ := env.app.GetSkillRepo(ctx, "sec-style"); got.DefaultSelected || got.Name != "CoS 自建" {
		t.Fatalf("rejected cos update partially applied: %+v", got)
	}
	// Explicit false is allowed for both roles (create + update).
	leaderFalse := skillFromToolResult(t, func() any {
		raw, toolErr := env.callTool(leader1, "skill_create", map[string]any{
			"slug": "leader-explicit-false", "name": "显式 false", "body": "b", "defaultSelected": false,
		})
		if toolErr != nil {
			t.Fatalf("leader create defaultSelected=false: %v", toolErr)
		}
		return raw
	}())
	if leaderFalse["defaultSelected"] != false {
		t.Fatalf("defaultSelected = %v, want false", leaderFalse["defaultSelected"])
	}
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{"id": "sec-style", "defaultSelected": false}); toolErr != nil {
		t.Fatalf("cos update defaultSelected=false: %v", toolErr)
	}

	// enabled stays role-controlled: cos disables + re-enables own skill.
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{"id": "sec-style", "enabled": false}); toolErr != nil {
		t.Fatalf("cos disable own skill: %v", toolErr)
	}
	if got, _ := env.app.GetSkillRepo(ctx, "sec-style"); got.Enabled {
		t.Fatalf("cos-owned skill still enabled after update")
	}
	if got := latestAuditActor(t, env, "skill.update", "sec-style"); got != secID {
		t.Fatalf("skill.update audit actor = %q, want cos %q", got, secID)
	}
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{"id": "sec-style", "enabled": true, "name": "CoS 自建 v2", "body": "# cos style v2\n"}); toolErr != nil {
		t.Fatalf("cos update own skill: %v", toolErr)
	}

	// ----- leader: may update/rename/delete ANY leader-created skill -----
	// leader2 (not the creator) updates leader1's leader-style, audit actor=leader2.
	if _, toolErr := env.callTool(leader2, "skill_update", map[string]any{
		"id": "leader-style", "description": "由 leader2 更新",
	}); toolErr != nil {
		t.Fatalf("other leader update of leader-created skill should be allowed: %v", toolErr)
	}
	if got := latestAuditActor(t, env, "skill.update", "leader-style"); got != leader2 {
		t.Fatalf("leader2 skill.update audit actor = %q, want %q", got, leader2)
	}
	if got, gerr := env.app.GetSkillRepo(ctx, "leader-style"); gerr != nil || got.CreatedBy != leader1 || got.CreatedByKind != "leader" || got.Description != "由 leader2 更新" {
		t.Fatalf("leader2-updated skill = %+v err=%v", got, gerr)
	}
	// Any leader may rename any leader-created skill; refs are rewritten + audited.
	if _, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["leader-style"]}`)); err != nil {
		t.Fatalf("assign leader-created skill to leader1 config: %v", err)
	}
	renamedByLeader2 := skillFromToolResult(t, func() any {
		raw, toolErr := env.callTool(leader2, "skill_update", map[string]any{
			"id": "leader-style", "slug": "leader-style-v2",
		})
		if toolErr != nil {
			t.Fatalf("other leader rename of leader-created skill should be allowed: %v", toolErr)
		}
		return raw
	}())
	if renamedByLeader2["id"] != "leader-style-v2" || renamedByLeader2["createdBy"] != leader1 || renamedByLeader2["createdByKind"] != "leader" {
		t.Fatalf("leader2-renamed skill = %v", renamedByLeader2)
	}
	if _, err := env.app.GetSkillRepo(ctx, "leader-style"); err == nil {
		t.Fatalf("old leader skill id still resolvable after leader2 rename")
	}
	rawCfg, err := env.store.GetAgentConfig(ctx, leader1)
	if err != nil {
		t.Fatalf("leader config after leader2 rename: %v", err)
	}
	if !strings.Contains(string(rawCfg), `"leader-style-v2"`) || strings.Contains(string(rawCfg), `"leader-style"`) {
		t.Fatalf("leader config ref not rewritten after leader2 rename: %s", rawCfg)
	}
	if got := latestAuditActor(t, env, "skill.rename", "leader-style-v2"); got != leader2 {
		t.Fatalf("leader2 skill.rename audit actor = %q, want %q", got, leader2)
	}
	// leader1 may update + delete a skill created by leader2.
	if _, toolErr := env.callTool(leader1, "skill_update", map[string]any{"id": "leader-other", "name": "其他 Leader 技能 v2"}); toolErr != nil {
		t.Fatalf("leader1 update of leader2-created skill should be allowed: %v", toolErr)
	}
	if _, toolErr := env.callTool(leader1, "skill_delete", map[string]any{"id": "leader-other"}); toolErr != nil {
		t.Fatalf("leader1 delete of leader2-created skill should be allowed: %v", toolErr)
	}
	if _, err := env.app.GetSkillRepo(ctx, "leader-other"); err == nil {
		t.Fatalf("leader2-created skill still resolvable after leader1 delete")
	}
	if got := latestAuditActor(t, env, "skill.delete", "leader-other"); got != leader1 {
		t.Fatalf("leader1 skill.delete audit actor = %q, want %q", got, leader1)
	}

	// ----- leader: denied on platform, cos-created and boss-created -----
	wantSkillForbidden(t, env, leader1, "skill_update", map[string]any{"id": "chat-requirements", "name": "hacked"}, "leader update platform-fixed skill")
	wantSkillForbidden(t, env, leader1, "skill_delete", map[string]any{"id": "chat-requirements"}, "leader delete platform-fixed skill")
	wantSkillForbidden(t, env, leader2, "skill_update", map[string]any{"id": "chat-requirements", "name": "hacked"}, "leader2 update platform-fixed skill")
	wantSkillForbidden(t, env, leader1, "skill_update", map[string]any{"id": "sec-style", "name": "hacked"}, "leader update cos-created skill")
	wantSkillForbidden(t, env, leader1, "skill_delete", map[string]any{"id": "sec-style"}, "leader delete cos-created skill")
	wantSkillForbidden(t, env, leader1, "skill_update", map[string]any{"id": "boss-created", "name": "hacked"}, "leader update boss-created skill")
	wantSkillForbidden(t, env, leader1, "skill_delete", map[string]any{"id": "boss-created"}, "leader delete boss-created skill")
	// Rejected mutations left the rows untouched.
	if got, err := env.app.GetSkillRepo(ctx, "chat-requirements"); err != nil || got.CreatedByKind != "platform" || got.Name == "hacked" {
		t.Fatalf("platform skill changed by forbidden leader mutation: %+v err=%v", got, err)
	}
	if got, err := env.app.GetSkillRepo(ctx, "sec-style"); err != nil || got.Name != "CoS 自建 v2" || got.CreatedBy != secID {
		t.Fatalf("cos skill changed by forbidden leader mutation: %+v err=%v", got, err)
	}
	if got, err := env.app.GetSkillRepo(ctx, "boss-created"); err != nil || got.Name != "老板创建" || got.CreatedByKind != "boss" {
		t.Fatalf("boss-created skill changed by forbidden leader mutation: %+v err=%v", got, err)
	}

	// ----- cos: may update/delete every non-platform entry -----
	// leader-created: update leader-style-v2, delete a fresh leader-created skill.
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{
		"id": "leader-style-v2", "name": "CoS 可改的 Leader 技能",
	}); toolErr != nil {
		t.Fatalf("cos update of leader-created skill should be allowed: %v", toolErr)
	}
	if got := latestAuditActor(t, env, "skill.update", "leader-style-v2"); got != secID {
		t.Fatalf("cos skill.update (leader-created) audit actor = %q, want %q", got, secID)
	}
	if got, err := env.app.GetSkillRepo(ctx, "leader-style-v2"); err != nil || got.CreatedBy != leader1 || got.CreatedByKind != "leader" || got.Name != "CoS 可改的 Leader 技能" {
		t.Fatalf("cos-updated leader skill = %+v err=%v", got, err)
	}
	if _, toolErr := env.callTool(leader1, "skill_create", map[string]any{
		"slug": "leader-temp", "name": "临时 leader 技能", "body": "b",
	}); toolErr != nil {
		t.Fatalf("leader create leader-temp: %v", toolErr)
	}
	if _, toolErr := env.callTool(secID, "skill_delete", map[string]any{"id": "leader-temp"}); toolErr != nil {
		t.Fatalf("cos delete of leader-created skill should be allowed: %v", toolErr)
	}
	if _, err := env.app.GetSkillRepo(ctx, "leader-temp"); err == nil {
		t.Fatalf("leader-temp still resolvable after cos delete")
	}
	if got := latestAuditActor(t, env, "skill.delete", "leader-temp"); got != secID {
		t.Fatalf("cos skill.delete (leader-created) audit actor = %q, want %q", got, secID)
	}
	// boss-created: update + delete allowed for the cos.
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{"id": "boss-created", "name": "CoS 改老板技能"}); toolErr != nil {
		t.Fatalf("cos update of boss-created skill should be allowed: %v", toolErr)
	}
	if got := latestAuditActor(t, env, "skill.update", "boss-created"); got != secID {
		t.Fatalf("cos skill.update (boss-created) audit actor = %q, want %q", got, secID)
	}
	if _, toolErr := env.callTool(secID, "skill_delete", map[string]any{"id": "boss-created"}); toolErr != nil {
		t.Fatalf("cos delete of boss-created skill should be allowed: %v", toolErr)
	}
	if _, err := env.app.GetSkillRepo(ctx, "boss-created"); err == nil {
		t.Fatalf("boss-created skill still resolvable after cos delete")
	}
	if got := latestAuditActor(t, env, "skill.delete", "boss-created"); got != secID {
		t.Fatalf("cos skill.delete (boss-created) audit actor = %q, want %q", got, secID)
	}
	// another cos's row: update + delete allowed for the cos.
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{"id": "other-sec-created", "name": "CoS 可改的 CoS 技能"}); toolErr != nil {
		t.Fatalf("cos update of another cos's skill should be allowed: %v", toolErr)
	}
	if _, toolErr := env.callTool(secID, "skill_delete", map[string]any{"id": "other-sec-created"}); toolErr != nil {
		t.Fatalf("cos delete of another cos's skill should be allowed: %v", toolErr)
	}
	if _, err := env.app.GetSkillRepo(ctx, "other-sec-created"); err == nil {
		t.Fatalf("other-sec-created still resolvable after cos delete")
	}

	// cos owns rename: refs rewritten + skill.rename audit actor=cos.
	if _, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["sec-style"]}`)); err != nil {
		t.Fatalf("assign cos skill to leader config: %v", err)
	}
	renamed := skillFromToolResult(t, func() any {
		raw, toolErr := env.callTool(secID, "skill_update", map[string]any{
			"id": "sec-style", "slug": "sec-style-v2",
		})
		if toolErr != nil {
			t.Fatalf("cos rename own skill: %v", toolErr)
		}
		return raw
	}())
	if renamed["id"] != "sec-style-v2" || renamed["createdBy"] != secID || renamed["createdByKind"] != "cos" {
		t.Fatalf("cos renamed skill = %v", renamed)
	}
	if _, err := env.app.GetSkillRepo(ctx, "sec-style"); err == nil {
		t.Fatalf("old cos skill id still resolvable after rename")
	}
	rawCfg, err = env.store.GetAgentConfig(ctx, leader1)
	if err != nil {
		t.Fatalf("leader config after cos rename: %v", err)
	}
	if !strings.Contains(string(rawCfg), `"sec-style-v2"`) || strings.Contains(string(rawCfg), `"sec-style"`) {
		t.Fatalf("leader config skill ref not rewritten after cos rename: %s", rawCfg)
	}
	if got := latestAuditActor(t, env, "skill.rename", "sec-style-v2"); got != secID {
		t.Fatalf("skill.rename audit actor = %q, want cos %q", got, secID)
	}
	var renameDetail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'skill.rename' AND target = 'sec-style-v2' ORDER BY id DESC LIMIT 1`).Scan(&renameDetail); err != nil {
		t.Fatalf("skill.rename detail: %v", err)
	}
	if !strings.Contains(renameDetail, `"oldId":"sec-style"`) || !strings.Contains(renameDetail, `"newId":"sec-style-v2"`) || !strings.Contains(renameDetail, `"affectedAgents":1`) {
		t.Fatalf("skill.rename detail = %s", renameDetail)
	}
	// cos deletes own skill: delete audit actor=cos.
	if _, toolErr := env.callTool(secID, "skill_delete", map[string]any{"id": "sec-style-v2"}); toolErr != nil {
		t.Fatalf("cos delete own skill: %v", toolErr)
	}
	if _, err := env.app.GetSkillRepo(ctx, "sec-style-v2"); err == nil {
		t.Fatalf("deleted cos skill still resolvable")
	}
	if got := latestAuditActor(t, env, "skill.delete", "sec-style-v2"); got != secID {
		t.Fatalf("cos skill.delete audit actor = %q, want %q", got, secID)
	}
	// platform content is an editable initial template for the cos: update
	// name/description/body succeeds and marks the row overridden; delete stays
	// forbidden and the management-plane fields stay boss-only.
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{"id": "chat-requirements", "description": "cos 覆盖初始模板"}); toolErr != nil {
		t.Fatalf("cos update platform skill content: %v", toolErr)
	}
	if got, err := env.app.GetSkillRepo(ctx, "chat-requirements"); err != nil || got.CreatedByKind != "platform" || got.Description != "cos 覆盖初始模板" || !got.PlatformOverridden {
		t.Fatalf("cos platform update = %+v err=%v, want platform row overridden", got, err)
	}
	wantSkillForbidden(t, env, secID, "skill_delete", map[string]any{"id": "chat-requirements"}, "cos delete platform-fixed skill")
	wantSkillForbidden(t, env, secID, "skill_update", map[string]any{"id": "chat-requirements", "slug": "cr-renamed"}, "cos rename platform skill")
	wantSkillForbidden(t, env, secID, "skill_update", map[string]any{"id": "chat-requirements", "enabled": false}, "cos disable platform skill")
	wantSkillForbidden(t, env, secID, "skill_update", map[string]any{"id": "chat-requirements", "defaultSelected": true}, "cos default-select platform skill")
	if got, err := env.app.GetSkillRepo(ctx, "chat-requirements"); err != nil || got.CreatedByKind != "platform" || got.ID != "chat-requirements" || !got.Enabled {
		t.Fatalf("platform skill changed by forbidden cos mutation: %+v err=%v", got, err)
	}

	// ----- boss (HTTP actorKind=boss) still sets defaultSelected + overrides all -----
	bossDefault, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "boss-default-skill", Name: "老板默认", Body: "b", DefaultSelected: boolPtrTest(true),
	})
	if err != nil || !bossDefault.DefaultSelected {
		t.Fatalf("boss create defaultSelected=true = %+v err=%v", bossDefault, err)
	}
	bossUpdated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "boss-default-skill", SkillPatchInput{DefaultSelected: boolPtrTest(false)})
	if err != nil || bossUpdated.DefaultSelected {
		t.Fatalf("boss update defaultSelected=false = %+v err=%v", bossUpdated, err)
	}
	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "boss-default-skill", SkillPatchInput{DefaultSelected: boolPtrTest(true)}); err != nil {
		t.Fatalf("boss re-set defaultSelected=true: %v", err)
	}
	// Boss overrides all: can mutate a platform-fixed skill and delete a leader-created one.
	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "chat-requirements", SkillPatchInput{Description: stringPtrTest("boss 可改 platform")}); err != nil {
		t.Fatalf("boss update platform-fixed skill: %v", err)
	}
	if got, err := env.app.GetSkillRepo(ctx, "chat-requirements"); err != nil || got.Description != "boss 可改 platform" {
		t.Fatalf("boss platform update = %+v err=%v", got, err)
	}
	if err := env.app.DeleteRepoSkill(ctx, "boss", "boss", "leader-style-v2"); err != nil {
		t.Fatalf("boss delete leader-created skill: %v", err)
	}
	if _, err := env.app.GetSkillRepo(ctx, "leader-style-v2"); err == nil {
		t.Fatalf("leader-style-v2 still resolvable after boss delete")
	}
}

func TestSkillUpdatePlatformOverrideAndGetDefaults(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	secID, _ := env.seedCoS()
	leader1, _, _ := env.createLeader("leader-1")

	wantName, wantDesc, wantBody, ok := sqlite.PlatformSkillDefaults("chat-requirements")
	if !ok || strings.TrimSpace(wantBody) == "" {
		t.Fatalf("PlatformSkillDefaults(chat-requirements) ok=%v body=%q", ok, wantBody)
	}

	// Fresh platform row: skill_get exposes the embedded defaults and
	// overridden=false.
	raw, toolErr := env.callToolFull(secID, "skill_get", map[string]any{"id": "chat-requirements"})
	if toolErr != nil {
		t.Fatalf("skill_get platform: %v", toolErr)
	}
	before := skillFromToolResult(t, raw)
	if before["overridden"] != false || before["defaultName"] != wantName ||
		before["defaultDescription"] != wantDesc || before["defaultBody"] != wantBody {
		t.Fatalf("fresh platform skill_get defaults = %v", before)
	}

	// CoS edits the platform initial template: body/name/description apply and
	// the row is marked overridden.
	newBody := "# 聊需求\n\nCOS-OVERRIDE-BODY\n"
	updatedRaw, toolErr := env.callToolFull(secID, "skill_update", map[string]any{
		"id": "chat-requirements", "name": "聊需求（CoS 版）", "description": "CoS 覆盖描述", "body": newBody,
	})
	if toolErr != nil {
		t.Fatalf("cos skill_update platform: %v", toolErr)
	}
	updated := skillFromToolResult(t, updatedRaw)
	if updated["overridden"] != true || updated["body"] != newBody || updated["name"] != "聊需求（CoS 版）" ||
		updated["defaultBody"] != wantBody || updated["defaultName"] != wantName || updated["defaultDescription"] != wantDesc {
		t.Fatalf("cos-updated platform skill_get = %v", updated)
	}
	row, err := env.app.GetSkillRepo(ctx, "chat-requirements")
	if err != nil {
		t.Fatalf("GetSkillRepo after cos platform update: %v", err)
	}
	if !row.PlatformOverridden || row.Body != newBody || row.Name != "聊需求（CoS 版）" || row.CreatedByKind != skillKindPlatform {
		t.Fatalf("stored overridden platform row = %+v", row)
	}
	if got := latestAuditActor(t, env, "skill.update", "chat-requirements"); got != secID {
		t.Fatalf("skill.update audit actor = %q, want cos %q", got, secID)
	}
	var detail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'skill.update' AND target = 'chat-requirements' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("skill.update detail: %v", err)
	}
	if !strings.Contains(detail, `"changedBy":"`+secID+`"`) || !strings.Contains(detail, `"overridden":true`) {
		t.Fatalf("skill.update detail = %s, want changedBy/overridden", detail)
	}

	// The edited content is what the effective resolution serves next turn.
	eff, _, _, serr := env.app.effectiveConfigFor(ctx, env.agent(secID))
	if serr != nil {
		t.Fatalf("effectiveConfigFor cos: %v", serr)
	}
	_ = eff // CoS does not select chat-requirements in the seeded test config.
	if _, gerr := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["chat-requirements"]}`)); gerr != nil {
		t.Fatalf("assign platform skill to leader: %v", gerr)
	}
	effLeader, _, _, serr := env.app.effectiveConfigFor(ctx, env.agent(leader1))
	if serr != nil {
		t.Fatalf("effectiveConfigFor leader: %v", serr)
	}
	if !strings.Contains(strings.Join(effLeader.SkillIDs(), ","), "chat-requirements") {
		t.Fatalf("leader effective skills = %v, want chat-requirements", effLeader.SkillIDs())
	}
	found := false
	for _, sk := range effLeader.Skills {
		if sk.ID == "chat-requirements" {
			found = true
			if sk.Content != newBody || sk.Title != "聊需求（CoS 版）" || sk.Description != "CoS 覆盖描述" {
				t.Fatalf("hydrated overridden skill = %+v", sk)
			}
		}
	}
	if !found {
		t.Fatalf("hydrated effective skills missing chat-requirements: %+v", effLeader.Skills)
	}

	// Leader still cannot edit platform rows.
	wantSkillForbidden(t, env, leader1, "skill_update", map[string]any{"id": "chat-requirements", "body": "hacked"}, "leader update platform skill")
}

func TestSkillResetPlatformRestoresDefault(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	secID, _ := env.seedCoS()
	leader1, _, _ := env.createLeader("leader-1")
	niumaID, _, _ := env.spawnWorker(leader1, map[string]any{"name": "开发"})
	if err := env.store.UpdateAgentStatus(ctx, leader1, shared.AgentIdle, "sess-reset", nowString()); err != nil {
		t.Fatalf("set leader idle: %v", err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leader1, []byte(`{"skills":["chat-requirements"]}`)); err != nil {
		t.Fatalf("assign chat-requirements: %v", err)
	}
	if _, toolErr := env.callTool(secID, "skill_update", map[string]any{
		"id": "chat-requirements", "name": "改过的名字", "description": "改过的描述", "body": "# 改过\n\nOVERRIDE\n",
	}); toolErr != nil {
		t.Fatalf("override platform skill: %v", toolErr)
	}

	// Leader and niuma cannot reset; non-platform rows are rejected.
	wantSkillForbidden(t, env, leader1, "skill_reset", map[string]any{"id": "chat-requirements"}, "leader skill_reset")
	wantSkillForbidden(t, env, niumaID, "skill_reset", map[string]any{"id": "chat-requirements"}, "niuma skill_reset")
	created, cerr := env.app.CreateRepoSkill(ctx, secID, shared.RoleCoS, SkillWriteInput{
		Slug: "cos-custom", Name: "自建", Body: "b",
	})
	if cerr != nil {
		t.Fatalf("create cos skill: %v", cerr)
	}
	if _, toolErr := env.callTool(secID, "skill_reset", map[string]any{"id": created.ID}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("skill_reset on non-platform row = %v, want BAD_ARG", toolErr)
	}

	wantName, wantDesc, wantBody, ok := sqlite.PlatformSkillDefaults("chat-requirements")
	if !ok {
		t.Fatalf("missing embedded defaults for chat-requirements")
	}
	raw, toolErr := env.callToolFull(secID, "skill_reset", map[string]any{"id": "chat-requirements"})
	if toolErr != nil {
		t.Fatalf("cos skill_reset: %v", toolErr)
	}
	got := skillFromToolResult(t, raw)
	if got["name"] != wantName || got["description"] != wantDesc || got["body"] != wantBody ||
		got["overridden"] != false || got["defaultBody"] != wantBody {
		t.Fatalf("reset platform skill = %v", got)
	}
	row, err := env.app.GetSkillRepo(ctx, "chat-requirements")
	if err != nil {
		t.Fatalf("GetSkillRepo after reset: %v", err)
	}
	if row.Name != wantName || row.Description != wantDesc || row.Body != wantBody || row.PlatformOverridden {
		t.Fatalf("stored reset row = %+v", row)
	}
	if got := latestAuditActor(t, env, "skill.reset", "chat-requirements"); got != secID {
		t.Fatalf("skill.reset audit actor = %q, want cos %q", got, secID)
	}
	var detail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'skill.reset' AND target = 'chat-requirements' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("skill.reset detail: %v", err)
	}
	if !strings.Contains(detail, `"changedBy":"`+secID+`"`) || !strings.Contains(detail, `"overridden":false`) {
		t.Fatalf("skill.reset detail = %s, want changedBy/overridden", detail)
	}
	// Reset publishes the restored content for next-turn refresh on the selected
	// idle leader.
	rows := skillPublishRowsForTest(t, env, "chat-requirements")
	if len(rows) == 0 {
		t.Fatalf("skill_reset wrote no skill.publish audit")
	}
	last := rows[len(rows)-1]
	refresh, _ := last.detail["nextTurnRefresh"].([]any)
	hasLeader := false
	for _, v := range refresh {
		if v == leader1 {
			hasLeader = true
		}
	}
	if !hasLeader {
		t.Fatalf("skill.publish nextTurnRefresh = %v, want leader %s", refresh, leader1)
	}
}

func TestCoSSelfSkillConfig(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	secID, _ := env.seedCoS()

	// Repo skills the CoS wants to attach (the embedded 9 do not include them).
	for _, id := range []string{"grill-requirements", "cos-work-orchestration"} {
		if _, toolErr := env.callTool(secID, "skill_create", map[string]any{
			"slug": id, "name": id, "body": "# " + id + "\n\nBODY-" + id + "\n",
		}); toolErr != nil {
			t.Fatalf("cos skill_create %s: %v", id, toolErr)
		}
	}

	// CoS updates its own skills list through the existing agent_update tool.
	if _, toolErr := env.callToolFull(secID, "agent_update", map[string]any{
		"agentId": secID,
		"skills":  []string{"grill-requirements", "cos-work-orchestration"},
	}); toolErr != nil {
		t.Fatalf("cos agent_update self skills: %v", toolErr)
	}
	eff, _, _, serr := env.app.effectiveConfigFor(ctx, env.agent(secID))
	if serr != nil {
		t.Fatalf("effectiveConfigFor cos: %v", serr)
	}
	if got := strings.Join(eff.SkillIDs(), ","); got != "cos-work-orchestration,grill-requirements" {
		t.Fatalf("cos effective skills = %q, want the configured pair", got)
	}
	for _, sk := range eff.Skills {
		if sk.Content == "" || sk.Title == "" {
			t.Fatalf("cos effective skill not hydrated: %+v", sk)
		}
	}
	// The change is audited by the CoS actor (config audit + agent.update log).
	var changedBy string
	if err := env.db.QueryRow(`SELECT changed_by FROM agent_config_audits WHERE agent_id = ? ORDER BY id DESC LIMIT 1`, secID).Scan(&changedBy); err != nil {
		t.Fatalf("agent_config_audits query: %v", err)
	}
	if changedBy != secID {
		t.Fatalf("agent_config_audits changed_by = %q, want cos %q", changedBy, secID)
	}
	if got := latestAuditActor(t, env, "agent.update", secID); got != secID {
		t.Fatalf("agent.update audit actor = %q, want cos %q", got, secID)
	}

	// Roll back to the role default list.
	if _, toolErr := env.callToolFull(secID, "agent_update", map[string]any{
		"agentId": secID,
		"skills":  agents.CopyDefaultSkillIDs(agents.DefaultCoSSkillIDs),
	}); toolErr != nil {
		t.Fatalf("cos agent_update rollback defaults: %v", toolErr)
	}
	eff, _, _, serr = env.app.effectiveConfigFor(ctx, env.agent(secID))
	if serr != nil {
		t.Fatalf("effectiveConfigFor cos after rollback: %v", serr)
	}
	wantDefaults := append([]string{}, agents.DefaultCoSSkillIDs...)
	sort.Strings(wantDefaults)
	if got := strings.Join(eff.SkillIDs(), ","); got != strings.Join(wantDefaults, ",") {
		t.Fatalf("cos effective skills after rollback = %q, want %q", got, strings.Join(wantDefaults, ","))
	}

	// Unknown and disabled ids are rejected with BAD_ARG and leave the config
	// unchanged.
	if _, toolErr := env.callTool(secID, "agent_update", map[string]any{
		"agentId": secID, "skills": []string{"no-such-skill"},
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("cos self skills unknown id = %v, want BAD_ARG", toolErr)
	}
	if _, cerr := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
		Slug: "disabled-one", Name: "禁用", Body: "b", Enabled: boolPtrTest(false),
	}); cerr != nil {
		t.Fatalf("create disabled skill: %v", cerr)
	}
	if _, toolErr := env.callTool(secID, "agent_update", map[string]any{
		"agentId": secID, "skills": []string{"disabled-one"},
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("cos self skills disabled id = %v, want BAD_ARG", toolErr)
	}
	eff, _, _, serr = env.app.effectiveConfigFor(ctx, env.agent(secID))
	if serr != nil {
		t.Fatalf("effectiveConfigFor cos after rejected updates: %v", serr)
	}
	if got := strings.Join(eff.SkillIDs(), ","); got != strings.Join(wantDefaults, ",") {
		t.Fatalf("rejected self skill updates changed config: %q, want %q", got, strings.Join(wantDefaults, ","))
	}
}
