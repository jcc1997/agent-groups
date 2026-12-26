package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// ----- helpers -----

// rawAgentConfigForTest returns the persisted raw agent_configs JSON.
func rawAgentConfigForTest(t *testing.T, env *appEnv, agentID string) string {
	t.Helper()
	raw, err := env.store.GetAgentConfig(context.Background(), agentID)
	if err != nil {
		t.Fatalf("get raw config %s: %v", agentID, err)
	}
	return string(raw)
}

// rawSkillsForTest decodes raw persisted config.skills.
func rawSkillsForTest(t *testing.T, env *appEnv, agentID string) []string {
	t.Helper()
	var cfg struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal([]byte(rawAgentConfigForTest(t, env, agentID)), &cfg); err != nil {
		t.Fatalf("decode raw config %s: %v", agentID, err)
	}
	return cfg.Skills
}

func setAgentStatusSessionForTest(t *testing.T, env *appEnv, agentID, status, session string) {
	t.Helper()
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, status, session, nowString()); err != nil {
		t.Fatalf("set agent %s status=%s session=%s: %v", agentID, status, session, err)
	}
}

func startAgentForTest(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	if _, err := env.app.StartAgent(context.Background(), agentID); err != nil {
		t.Fatalf("start agent %s: %v", agentID, err)
	}
}

func spawnCountForTest(env *appEnv, agentID string) int {
	return env.rt.spawnCountFor(agentID)
}

// markAgentBusyForTest moves a freshly started agent into a non-idle status
// without racing its initial runtime ready event: a runtime status event
// queued behind that ready event is processed only after it, so observing
// running proves the ready event was consumed; only then is the final busy
// status written. (Setting running/starting/stalled immediately after
// StartAgent would let a late ready event reset it to idle.)
func markAgentBusyForTest(t *testing.T, env *appEnv, agentID, status, session string) {
	t.Helper()
	env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentRunning}
	waitStatus(t, env, agentID, shared.AgentRunning)
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, status, session, nowString()); err != nil {
		t.Fatalf("mark agent %s busy (%s): %v", agentID, status, err)
	}
}

func latestSpecForTest(t *testing.T, env *appEnv, agentID string) runtime.AgentSpec {
	t.Helper()
	spec, ok := env.rt.spawnSpecFor(agentID)
	if !ok {
		t.Fatalf("agent %s has no recorded spawn spec", agentID)
	}
	return spec
}

func specSkillForTest(t *testing.T, spec runtime.AgentSpec, skillID string) (runtime.Skill, bool) {
	t.Helper()
	for _, sk := range spec.Skills {
		if sk.ID == skillID {
			return sk, true
		}
	}
	return runtime.Skill{}, false
}

func effectiveSkillForTest(t *testing.T, env *appEnv, agentID, skillID string) (agents.Skill, bool) {
	t.Helper()
	eff, _, _, serr := env.app.effectiveConfigFor(context.Background(), env.agent(agentID))
	if serr != nil {
		t.Fatalf("effectiveConfigFor %s: %v", agentID, serr)
	}
	for _, sk := range eff.Skills {
		if sk.ID == skillID {
			return sk, true
		}
	}
	return agents.Skill{}, false
}

type parsedPublishAudit struct {
	actor  string
	detail map[string]any
}

// skillPublishRowsForTest returns all skill.publish audit rows for target, in
// id order.
func skillPublishRowsForTest(t *testing.T, env *appEnv, target string) []parsedPublishAudit {
	t.Helper()
	rows, err := env.db.Query(`SELECT actor_id, detail FROM audit_log WHERE action = 'skill.publish' AND target = ? ORDER BY id`, target)
	if err != nil {
		t.Fatalf("query skill.publish audit: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := []parsedPublishAudit{}
	for rows.Next() {
		var actor, raw string
		if err := rows.Scan(&actor, &raw); err != nil {
			t.Fatalf("scan skill.publish audit: %v", err)
		}
		var detail map[string]any
		if err := json.Unmarshal([]byte(raw), &detail); err != nil {
			t.Fatalf("decode skill.publish detail %q: %v", raw, err)
		}
		out = append(out, parsedPublishAudit{actor: actor, detail: detail})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("skill.publish rows: %v", err)
	}
	return out
}

func latestPublishAuditForTest(t *testing.T, env *appEnv, target string) parsedPublishAudit {
	t.Helper()
	rows := skillPublishRowsForTest(t, env, target)
	if len(rows) == 0 {
		t.Fatalf("no skill.publish audit row for target %q", target)
	}
	return rows[len(rows)-1]
}

func auditCountForTest(t *testing.T, env *appEnv, action, target string) int {
	t.Helper()
	var n int
	var err error
	if target == "" {
		err = env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ?`, action).Scan(&n)
	} else {
		err = env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ? AND target = ?`, action, target).Scan(&n)
	}
	if err != nil {
		t.Fatalf("audit count %s/%s: %v", action, target, err)
	}
	return n
}

// auditListForTest decodes one optional string-array field of the audit detail.
func auditListForTest(t *testing.T, detail map[string]any, key string) []string {
	t.Helper()
	raw, ok := detail[key]
	if !ok || raw == nil {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatalf("audit %q = %#v, want array", key, raw)
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("audit %q item = %#v, want string", key, item)
		}
		out = append(out, s)
	}
	return out
}

func assertAuditSetForTest(t *testing.T, detail map[string]any, key string, want []string) {
	t.Helper()
	got := append([]string(nil), auditListForTest(t, detail, key)...)
	sort.Strings(got)
	sortedWant := append([]string(nil), want...)
	sort.Strings(sortedWant)
	if strings.Join(got, ",") != strings.Join(sortedWant, ",") {
		t.Fatalf("audit %s = %v, want %v", key, got, sortedWant)
	}
}

func requireAuditArrayKeysForTest(t *testing.T, detail map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := detail[key].([]any); !ok {
			t.Fatalf("audit detail missing array %q: %v", key, detail)
		}
	}
}

// ----- tests -----

// TestPlatformSkillPublishHotReloadsSelectedIdleAgents covers the happy path:
// a boss update to a seeded platform skill (name/description/body) publishes
// to every idle selected agent across leader/cos/niuma without touching raw
// configs, sessions, running specs, or spawn/stop counts. DSH (native skill)
// and codex (prompt-folded skill) agents both see the new content in their
// effective instructions; the next delivery carries the refresh block. Unselected
// agents are untouched. Busy (running/starting/stalled) agents are covered by
// the no-restart status matrix test.
func TestPlatformSkillPublishHotReloadsSelectedIdleAgents(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	// leader-live: selected talk-to-leaders (explicit config); idle.
	leaderLive, _, _ := env.createLeader("平台发布负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderLive, []byte(`{"skills":["talk-to-leaders"]}`)); err != nil {
		t.Fatalf("assign talk-to-leaders to leader: %v", err)
	}
	startAgentForTest(t, env, leaderLive)

	// leader-other: does not select talk-to-leaders; must stay untouched.
	leaderOther, _, _ := env.createLeader("未选技能负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderOther, []byte(`{"skills":["advance-issue"]}`)); err != nil {
		t.Fatalf("assign advance-issue to leader-other: %v", err)
	}
	startAgentForTest(t, env, leaderOther)

	// cos: seeded config selects talk-to-leaders by default; idle.
	secID, _ := env.seedCoS()
	startAgentForTest(t, env, secID)

	// niuma-selected: explicit talk-to-leaders; idle.
	niumaSelected, _, _ := env.spawnWorker(leaderLive, map[string]any{"name": "开发一", "skills": []string{"talk-to-leaders"}})
	// niuma-other: does not select talk-to-leaders; must stay untouched.
	niumaOther, _, _ := env.spawnWorker(leaderLive, map[string]any{"name": "开发二", "skills": []string{"advance-issue"}})

	// codex leader: prompt-folded skills mode (non-DSH), explicit talk-to-leaders.
	codexRes, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Codex 负责人", Runtime: shared.RuntimeCodex, Model: "codex-model",
		Provider: "codex-provider", Skills: []string{"talk-to-leaders"},
	})
	if err != nil {
		t.Fatalf("create codex leader: %v", err)
	}
	codexLeader := codexRes.Agent.ID
	startAgentForTest(t, env, codexLeader)

	// Existing runtime sessions that every idle hot reload must preserve.
	live := []struct {
		id      string
		session string
	}{
		{leaderLive, "sess-leader-live"},
		{secID, "sess-sec-live"},
		{niumaSelected, "sess-niuma-live"},
		{codexLeader, "sess-codex-live"},
	}
	for _, tc := range live {
		setAgentStatusSessionForTest(t, env, tc.id, shared.AgentIdle, tc.session)
	}
	allAgents := []string{leaderLive, leaderOther, secID, niumaSelected, niumaOther, codexLeader}
	rawBefore := map[string]string{}
	spawnBefore := map[string]int{}
	specBefore := map[string]runtime.AgentSpec{}
	for _, id := range allAgents {
		rawBefore[id] = rawAgentConfigForTest(t, env, id)
		spawnBefore[id] = spawnCountForTest(env, id)
		specBefore[id] = latestSpecForTest(t, env, id)
	}
	beforeOld, err := env.app.GetSkillRepo(ctx, "talk-to-leaders")
	if err != nil {
		t.Fatalf("read talk-to-leaders before update: %v", err)
	}

	newName := "和 Leader 沟通 v2"
	newDesc := "新版沟通描述"
	newBody := "# 和 Leader 沟通 v2\n\nNEW-MANAGING-UP-BODY-MARKER\n\n- 先复述再开工\n"
	updated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "talk-to-leaders", SkillPatchInput{
		Name: stringPtrTest(newName), Description: stringPtrTest(newDesc), Body: stringPtrTest(newBody),
	})
	if err != nil {
		t.Fatalf("update platform skill: %v", err)
	}
	if updated.ID != "talk-to-leaders" || updated.Name != newName || updated.Description != newDesc || updated.Body != newBody {
		t.Fatalf("updated platform skill = %+v", updated)
	}
	if updated.CreatedByKind != skillKindPlatform || !updated.Enabled {
		t.Fatalf("updated platform skill metadata = %+v", updated)
	}

	// 8-T3: no idle selected agent is Stop→Started/reloaded. Running specs,
	// sessions, statuses and spawn/stop counts stay untouched; the next real
	// delivery carries the new effective instructions/skills.
	for _, tc := range live {
		if got, want := spawnCountForTest(env, tc.id), spawnBefore[tc.id]; got != want {
			t.Fatalf("agent %s spawn count = %d, want %d (no restart)", tc.id, got, want)
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("agent %s status after publish = %s, want idle", tc.id, got)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("agent %s persisted session = %q, want %q", tc.id, got, tc.session)
		}
		spec := latestSpecForTest(t, env, tc.id)
		if !reflect.DeepEqual(spec, specBefore[tc.id]) {
			t.Fatalf("agent %s running spawn spec changed without restart", tc.id)
		}
		if len(spec.Skills) != 1 {
			t.Fatalf("agent %s spec skills = %+v, want only talk-to-leaders", tc.id, spec.Skills)
		}
		sk, ok := specSkillForTest(t, spec, "talk-to-leaders")
		if !ok {
			t.Fatalf("agent %s spec missing talk-to-leaders: %+v", tc.id, spec.Skills)
		}
		if sk.Title != beforeOld.Name || sk.Description != beforeOld.Description || sk.Content != beforeOld.Body {
			t.Fatalf("agent %s running spec changed without restart: %+v, want old content", tc.id, sk)
		}
		// Effective config resolution reads the saved repository immediately,
		// so the next-delivery refresh carries the new content.
		effSk, ok := effectiveSkillForTest(t, env, tc.id, "talk-to-leaders")
		if !ok || effSk.Title != newName || effSk.Description != newDesc || effSk.Content != newBody {
			t.Fatalf("agent %s effective skill = %+v ok=%v, want new content", tc.id, effSk, ok)
		}
		// Raw configs and persisted sessions are never edited by a publish.
		if got := rawAgentConfigForTest(t, env, tc.id); got != rawBefore[tc.id] {
			t.Fatalf("agent %s raw config changed by publish:\nbefore=%s\nafter=%s", tc.id, rawBefore[tc.id], got)
		}
		// DSH native mode: skills are materialized as files, never folded into
		// the prompt text; the running spec is unchanged.
		if tc.id != codexLeader {
			if spec.SkillMode != string(agents.SkillModeNative) {
				t.Fatalf("agent %s SkillMode = %q, want native", tc.id, spec.SkillMode)
			}
			if strings.Contains(spec.SystemPrompt, "NEW-MANAGING-UP-BODY-MARKER") || strings.Contains(spec.SystemPrompt, beforeOld.Body) {
				t.Fatalf("agent %s native prompt must not fold skills: %s", tc.id, spec.SystemPrompt)
			}
		}
	}

	// Prompt-folded runtime (codex) running spec still has the old title/body;
	// prompt preview (live effective config) already shows the new content.
	codexSpec := latestSpecForTest(t, env, codexLeader)
	if codexSpec.SkillMode != string(agents.SkillModePrompt) {
		t.Fatalf("codex SkillMode = %q, want prompt", codexSpec.SkillMode)
	}
	if strings.Contains(codexSpec.SystemPrompt, newBody) {
		t.Fatalf("codex running spec changed without restart:\n%s", codexSpec.SystemPrompt)
	}
	if !strings.Contains(codexSpec.SystemPrompt, beforeOld.Body) {
		t.Fatalf("codex running spec missing old skill body:\n%s", codexSpec.SystemPrompt)
	}
	preview, perr := env.app.PromptPreview(ctx, codexLeader)
	if perr != nil {
		t.Fatalf("prompt preview: %v", perr)
	}
	if !strings.Contains(preview.Text, "### "+newName) || !strings.Contains(preview.Text, newBody) {
		t.Fatalf("codex prompt preview missing new content:\n%s", preview.Text)
	}
	// DSH prompt preview lists the selected id and keeps skills out of the text.
	dshPreview, perr := env.app.PromptPreview(ctx, leaderLive)
	if perr != nil {
		t.Fatalf("dsh prompt preview: %v", perr)
	}
	if got := strings.Join(dshPreview.SkillIDs, ","); got != "talk-to-leaders" {
		t.Fatalf("dsh prompt preview skillIds = %q", got)
	}
	if dshPreview.SkillMode != string(agents.SkillModeNative) {
		t.Fatalf("dsh prompt preview skillMode = %q", dshPreview.SkillMode)
	}
	for _, layer := range dshPreview.Layers {
		if layer.Key == "skills" && layer.Included {
			t.Fatalf("dsh native prompt preview must not include folded skills layer: %+v", layer)
		}
	}

	// Unselected agents are untouched: same spawn count, same raw config, same
	// status, and their runtime spec never gains talk-to-leaders.
	for _, id := range []string{leaderOther, niumaOther} {
		if got := spawnCountForTest(env, id); got != spawnBefore[id] {
			t.Fatalf("unselected agent %s spawn count = %d, want %d (no reload)", id, got, spawnBefore[id])
		}
		if got := rawAgentConfigForTest(t, env, id); got != rawBefore[id] {
			t.Fatalf("unselected agent %s raw config changed", id)
		}
		if got := env.agent(id).Status; got != shared.AgentIdle {
			t.Fatalf("unselected agent %s status = %s, want idle", id, got)
		}
		spec := latestSpecForTest(t, env, id)
		if _, ok := specSkillForTest(t, spec, "talk-to-leaders"); ok {
			t.Fatalf("unselected agent %s spec unexpectedly contains talk-to-leaders", id)
		}
	}
	if got := spawnCountForTest(env, leaderOther); got != spawnBefore[leaderOther] {
		t.Fatalf("unselected leader reloaded: spawn count %d", got)
	}

	// Exactly one skill.publish audit row for this update; actor is the update
	// actor, target is the skill id, and the detail records eligible/reloaded
	// agents plus the changed fields.
	if got := auditCountForTest(t, env, "skill.publish", "talk-to-leaders"); got != 1 {
		t.Fatalf("skill.publish rows for talk-to-leaders = %d, want 1", got)
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 1 {
		t.Fatalf("total skill.publish rows = %d, want 1", got)
	}
	if got := auditCountForTest(t, env, "skill.update", "talk-to-leaders"); got != 1 {
		t.Fatalf("skill.update rows for talk-to-leaders = %d, want 1", got)
	}
	row := latestPublishAuditForTest(t, env, "talk-to-leaders")
	if row.actor != "boss" {
		t.Fatalf("skill.publish actor = %q, want boss", row.actor)
	}
	if row.detail["skillId"] != "talk-to-leaders" {
		t.Fatalf("skill.publish skillId = %v", row.detail["skillId"])
	}
	if _, hasOld := row.detail["oldId"]; hasOld {
		t.Fatalf("non-rename publish must not set oldId: %v", row.detail)
	}
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{leaderLive, secID, niumaSelected, codexLeader})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{leaderLive, secID, niumaSelected, codexLeader})
	assertAuditSetForTest(t, row.detail, "changed", []string{"name", "description", "body"})
	if got := auditListForTest(t, row.detail, "failed"); len(got) != 0 {
		t.Fatalf("failed = %v, want none", got)
	}
	if got := auditListForTest(t, row.detail, "warnings"); len(got) != 0 {
		t.Fatalf("warnings = %v, want none", got)
	}
	if got := auditListForTest(t, row.detail, "skippedArchived"); len(got) != 0 {
		t.Fatalf("skippedArchived = %v, want none", got)
	}
}

// TestPlatformSkillPublishDisableEnableAndDisabledEdits covers enabled
// true→false (selected idle agents reload and lose the skill), body edits and a
// slug rename while disabled (stored + config refs rewritten, but no publish
// until the skill is effective again), and false→true (selected agents reload
// and gain the current content under the current id).
func TestPlatformSkillPublishDisableEnableAndDisabledEdits(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	leaderID, _, _ := env.createLeader("开关负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["talk-to-leaders"]}`)); err != nil {
		t.Fatalf("assign talk-to-leaders: %v", err)
	}
	startAgentForTest(t, env, leaderID)
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开关开发", "skills": []string{"talk-to-leaders"}})

	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-leader-toggle")
	setAgentStatusSessionForTest(t, env, niumaID, shared.AgentIdle, "sess-niuma-toggle")
	leaderSpawns, niumaSpawns := spawnCountForTest(env, leaderID), spawnCountForTest(env, niumaID)
	leaderRaw, niumaRaw := rawAgentConfigForTest(t, env, leaderID), rawAgentConfigForTest(t, env, niumaID)

	// ----- enabled true → false: no Stop/Start; disabled skill absent from
	// live effective config, next delivery refresh gets the new version -----
	disabled, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "talk-to-leaders", SkillPatchInput{Enabled: boolPtrTest(false)})
	if err != nil {
		t.Fatalf("disable platform skill: %v", err)
	}
	if disabled.Enabled {
		t.Fatalf("skill still enabled after disable update")
	}
	for _, tc := range []struct {
		id      string
		spawns  int
		session string
		raw     string
	}{
		{leaderID, leaderSpawns, "sess-leader-toggle", leaderRaw},
		{niumaID, niumaSpawns, "sess-niuma-toggle", niumaRaw},
	} {
		if got := spawnCountForTest(env, tc.id); got != tc.spawns {
			t.Fatalf("disable publish respawned %s: spawn count = %d, want %d", tc.id, got, tc.spawns)
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("disable publish changed %s status to %s", tc.id, got)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("disable publish changed %s session to %q", tc.id, got)
		}
		if _, ok := effectiveSkillForTest(t, env, tc.id, "talk-to-leaders"); ok {
			t.Fatalf("disabled skill still hydrated for %s", tc.id)
		}
		// Raw config still selects the id (only hydration skips disabled rows).
		if got := rawAgentConfigForTest(t, env, tc.id); got != tc.raw {
			t.Fatalf("disable publish changed raw config for %s: %s", tc.id, got)
		}
	}
	disableAudit := latestPublishAuditForTest(t, env, "talk-to-leaders")
	if disableAudit.actor != "boss" {
		t.Fatalf("disable publish actor = %q", disableAudit.actor)
	}
	assertAuditSetForTest(t, disableAudit.detail, "eligibleAgents", []string{leaderID, niumaID})
	assertAuditSetForTest(t, disableAudit.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, disableAudit.detail, "deferred", nil)
	assertAuditSetForTest(t, disableAudit.detail, "nextTurnRefresh", []string{leaderID, niumaID})
	assertAuditSetForTest(t, disableAudit.detail, "changed", []string{"enabled"})
	if got := auditCountForTest(t, env, "skill.publish", "talk-to-leaders"); got != 1 {
		t.Fatalf("skill.publish rows after disable = %d, want 1", got)
	}

	// ----- while disabled: body edit is stored but publishes nothing -----
	edited, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "talk-to-leaders", SkillPatchInput{
		Body: stringPtrTest("# 和 Leader 沟通\n\nDISABLED-EDIT-BODY-MARKER\n"),
	})
	if err != nil {
		t.Fatalf("edit disabled platform skill body: %v", err)
	}
	if !strings.Contains(edited.Body, "DISABLED-EDIT-BODY-MARKER") {
		t.Fatalf("disabled body edit not stored: %q", edited.Body)
	}
	if got := spawnCountForTest(env, leaderID); got != leaderSpawns {
		t.Fatalf("body edit while disabled reloaded leader: spawn=%d want %d", got, leaderSpawns)
	}
	if got := spawnCountForTest(env, niumaID); got != niumaSpawns {
		t.Fatalf("body edit while disabled reloaded niuma: spawn=%d want %d", got, niumaSpawns)
	}
	if got := auditCountForTest(t, env, "skill.publish", "talk-to-leaders"); got != 1 {
		t.Fatalf("body edit while disabled wrote skill.publish: rows=%d", got)
	}

	// ----- while disabled: slug rename rewrites config refs but publishes nothing -----
	renamed, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "talk-to-leaders", SkillPatchInput{Slug: stringPtrTest("talk-to-leaders-v2")})
	if err != nil {
		t.Fatalf("rename disabled platform skill: %v", err)
	}
	if renamed.ID != "talk-to-leaders-v2" || renamed.Enabled {
		t.Fatalf("renamed disabled skill = %+v", renamed)
	}
	for _, id := range []string{leaderID, niumaID} {
		if got := spawnCountForTest(env, id); got != map[string]int{leaderID: leaderSpawns, niumaID: niumaSpawns}[id] {
			t.Fatalf("disabled rename reloaded %s: spawn=%d", id, got)
		}
		if got := strings.Join(rawSkillsForTest(t, env, id), ","); got != "talk-to-leaders-v2" {
			t.Fatalf("disabled rename did not rewrite %s refs: %q", id, got)
		}
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 1 {
		t.Fatalf("disabled rename wrote skill.publish: total=%d", got)
	}
	if got := auditCountForTest(t, env, "skill.rename", "talk-to-leaders-v2"); got != 1 {
		t.Fatalf("disabled rename skill.rename rows = %d, want 1", got)
	}

	// ----- enabled false → true (under the new id): no Stop/Start; live
	// effective config gains the accumulated (disabled-window) body edit for
	// the next delivery refresh -----
	enabled, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "talk-to-leaders-v2", SkillPatchInput{Enabled: boolPtrTest(true)})
	if err != nil {
		t.Fatalf("re-enable platform skill: %v", err)
	}
	if !enabled.Enabled || enabled.ID != "talk-to-leaders-v2" {
		t.Fatalf("re-enabled skill = %+v", enabled)
	}
	for _, tc := range []struct {
		id      string
		spawns  int
		session string
	}{
		{leaderID, leaderSpawns, "sess-leader-toggle"},
		{niumaID, niumaSpawns, "sess-niuma-toggle"},
	} {
		if got := spawnCountForTest(env, tc.id); got != tc.spawns {
			t.Fatalf("enable publish respawned %s: spawn count = %d, want %d", tc.id, got, tc.spawns)
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("enable publish changed %s status to %s", tc.id, got)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("enable publish changed %s session to %q", tc.id, got)
		}
		effSk, ok := effectiveSkillForTest(t, env, tc.id, "talk-to-leaders-v2")
		if !ok || !strings.Contains(effSk.Content, "DISABLED-EDIT-BODY-MARKER") {
			t.Fatalf("re-enabled effective skill %s = %+v ok=%v", tc.id, effSk, ok)
		}
	}
	if got := auditCountForTest(t, env, "skill.publish", "talk-to-leaders-v2"); got != 1 {
		t.Fatalf("skill.publish rows for talk-to-leaders-v2 = %d, want 1", got)
	}
	enableAudit := latestPublishAuditForTest(t, env, "talk-to-leaders-v2")
	if enableAudit.actor != "boss" {
		t.Fatalf("enable publish actor = %q", enableAudit.actor)
	}
	if _, hasOld := enableAudit.detail["oldId"]; hasOld {
		t.Fatalf("enable publish must not set oldId: %v", enableAudit.detail)
	}
	assertAuditSetForTest(t, enableAudit.detail, "eligibleAgents", []string{leaderID, niumaID})
	assertAuditSetForTest(t, enableAudit.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, enableAudit.detail, "deferred", nil)
	assertAuditSetForTest(t, enableAudit.detail, "nextTurnRefresh", []string{leaderID, niumaID})
	assertAuditSetForTest(t, enableAudit.detail, "changed", []string{"enabled"})
}

// TestPlatformSkillPublishRenameRewritesRefsAndReloads covers a slug rename of
// an enabled platform skill: existing config refs old→new are rewritten by the
// existing rename logic, live selected agents get the new id/content on their
// next delivery (no Stop→Start), while stopped/error/created selected agents
// are not auto-started and archived selected agents stay skipped; unrelated
// agents stay untouched.
func TestPlatformSkillPublishRenameRewritesRefsAndReloads(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-ops", Name: "平台运维", Description: "运维约定",
		Body: "# 平台运维\n\nOLD-OPS-BODY\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}

	leaderLive, _, _ := env.createLeader("运维负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderLive, []byte(`{"skills":["platform-ops"]}`)); err != nil {
		t.Fatalf("assign platform-ops to leader: %v", err)
	}
	startAgentForTest(t, env, leaderLive)
	setAgentStatusSessionForTest(t, env, leaderLive, shared.AgentIdle, "sess-leader-rename")

	niumaLive, _, _ := env.spawnWorker(leaderLive, map[string]any{"name": "运维开发", "skills": []string{"platform-ops"}})
	setAgentStatusSessionForTest(t, env, niumaLive, shared.AgentIdle, "sess-niuma-rename")

	// Unselected idle agent: must not reload and its refs must stay as-is.
	leaderOther, _, _ := env.createLeader("无关负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderOther, []byte(`{"skills":["advance-issue"]}`)); err != nil {
		t.Fatalf("assign advance-issue: %v", err)
	}
	startAgentForTest(t, env, leaderOther)

	// Stopped selected agent: refs rewritten, deferred (never auto-started).
	niumaStopped, _, _ := env.spawnWorker(leaderLive, map[string]any{"name": "运维待命", "skills": []string{"platform-ops"}})
	setAgentStatusSessionForTest(t, env, niumaStopped, shared.AgentIdle, "sess-niuma-stopped")
	if _, err := env.app.StopAgent(ctx, niumaStopped); err != nil {
		t.Fatalf("stop selected niuma: %v", err)
	}

	// Archived selected agent: refs rewritten, skipped (not restarted).
	niumaArchived, _, _ := env.spawnWorker(leaderLive, map[string]any{"name": "运维归档", "skills": []string{"platform-ops"}})
	if _, err := env.app.DeleteAgent(ctx, "boss", niumaArchived); err != nil {
		t.Fatalf("archive selected niuma: %v", err)
	}

	allAgents := []string{leaderLive, niumaLive, leaderOther, niumaStopped, niumaArchived}
	rawBefore := map[string]string{}
	spawnBefore := map[string]int{}
	for _, id := range allAgents {
		rawBefore[id] = rawAgentConfigForTest(t, env, id)
		spawnBefore[id] = spawnCountForTest(env, id)
	}

	renamed, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-ops", SkillPatchInput{
		Slug: stringPtrTest("platform-ops-v2"),
		Body: stringPtrTest("# 平台运维\n\nNEW-OPS-BODY\n"),
	})
	if err != nil {
		t.Fatalf("rename platform skill: %v", err)
	}
	if renamed.ID != "platform-ops-v2" || !strings.Contains(renamed.Body, "NEW-OPS-BODY") {
		t.Fatalf("renamed platform skill = %+v", renamed)
	}
	if _, err := env.app.GetSkillRepo(ctx, "platform-ops"); err == nil {
		t.Fatalf("old platform skill id still resolvable")
	}

	// Ref rewrite happened in the rename transaction for every referencing
	// agent (live, stopped, archived) and only for referencing agents.
	for _, id := range []string{leaderLive, niumaLive, niumaStopped, niumaArchived} {
		if got := strings.Join(rawSkillsForTest(t, env, id), ","); got != "platform-ops-v2" {
			t.Fatalf("agent %s raw skills after rename = %q, want [platform-ops-v2]", id, got)
		}
	}
	if got := rawAgentConfigForTest(t, env, leaderOther); got != rawBefore[leaderOther] {
		t.Fatalf("unrelated agent raw config changed by rename: %s", got)
	}

	// Live selected agents (idle): no Stop→Start/reload; session, status,
	// spawn count and running spec stay untouched. Effective resolution picks
	// up the renamed id/new content for the next delivery refresh.
	for _, tc := range []struct {
		id      string
		session string
	}{
		{leaderLive, "sess-leader-rename"},
		{niumaLive, "sess-niuma-rename"},
	} {
		if got := spawnCountForTest(env, tc.id); got != spawnBefore[tc.id] {
			t.Fatalf("live rename respawned %s: spawn=%d want %d", tc.id, got, spawnBefore[tc.id])
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("agent %s status after rename = %s, want idle", tc.id, got)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("rename changed %s session = %q, want %q", tc.id, got, tc.session)
		}
		if effSk, ok := effectiveSkillForTest(t, env, tc.id, "platform-ops-v2"); !ok || !strings.Contains(effSk.Content, "NEW-OPS-BODY") {
			t.Fatalf("agent %s effective renamed skill = %+v ok=%v", tc.id, effSk, ok)
		}
	}

	// Unrelated agent untouched.
	if got := spawnCountForTest(env, leaderOther); got != spawnBefore[leaderOther] {
		t.Fatalf("unrelated agent reloaded by rename: spawn=%d want %d", got, spawnBefore[leaderOther])
	}
	if got := env.agent(leaderOther).Status; got != shared.AgentIdle {
		t.Fatalf("unrelated agent status = %s", got)
	}

	// Stopped selected agent: not auto-started by publish; next Start gets new content.
	if got := spawnCountForTest(env, niumaStopped); got != spawnBefore[niumaStopped] {
		t.Fatalf("stopped agent auto-started by rename: spawn=%d want %d", got, spawnBefore[niumaStopped])
	}
	if got := env.agent(niumaStopped).Status; got != shared.AgentStopped {
		t.Fatalf("stopped agent status changed by rename: %s", got)
	}
	startAgentForTest(t, env, niumaStopped)
	if got := spawnCountForTest(env, niumaStopped); got != spawnBefore[niumaStopped]+1 {
		t.Fatalf("stopped agent next Start spawn = %d, want %d", got, spawnBefore[niumaStopped]+1)
	}
	stoppedSpec := latestSpecForTest(t, env, niumaStopped)
	if sk, ok := specSkillForTest(t, stoppedSpec, "platform-ops-v2"); !ok || !strings.Contains(sk.Content, "NEW-OPS-BODY") {
		t.Fatalf("stopped agent next Start skill = %+v ok=%v", sk, ok)
	}

	// Archived selected agent: skipped, never restarted, refs rewritten but content stale until (if ever) restored.
	if got := spawnCountForTest(env, niumaArchived); got != spawnBefore[niumaArchived] {
		t.Fatalf("archived agent reloaded by rename: spawn=%d want %d", got, spawnBefore[niumaArchived])
	}
	if got := env.agent(niumaArchived).Status; got != shared.AgentArchived {
		t.Fatalf("archived agent status changed by rename: %s", got)
	}
	if _, err := env.app.StartAgent(ctx, niumaArchived); err == nil {
		t.Fatalf("archived agent StartAgent must stay conflict")
	}

	// Audit: skill.rename + skill.update + skill.publish (new id target, oldId recorded).
	if got := auditCountForTest(t, env, "skill.rename", "platform-ops-v2"); got != 1 {
		t.Fatalf("skill.rename rows = %d, want 1", got)
	}
	var renameDetail string
	if err := env.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'skill.rename' AND target = 'platform-ops-v2'`).Scan(&renameDetail); err != nil {
		t.Fatalf("skill.rename detail: %v", err)
	}
	if !strings.Contains(renameDetail, `"oldId":"platform-ops"`) || !strings.Contains(renameDetail, `"newId":"platform-ops-v2"`) || !strings.Contains(renameDetail, `"affectedAgents":4`) {
		t.Fatalf("skill.rename detail = %s", renameDetail)
	}
	if got := auditCountForTest(t, env, "skill.publish", "platform-ops-v2"); got != 1 {
		t.Fatalf("skill.publish rows for new id = %d, want 1", got)
	}
	if got := auditCountForTest(t, env, "skill.publish", "platform-ops"); got != 0 {
		t.Fatalf("skill.publish rows for old id = %d, want 0", got)
	}
	row := latestPublishAuditForTest(t, env, "platform-ops-v2")
	if row.actor != "boss" {
		t.Fatalf("skill.publish actor = %q", row.actor)
	}
	if row.detail["skillId"] != "platform-ops-v2" || row.detail["oldId"] != "platform-ops" {
		t.Fatalf("rename publish skillId/oldId = %v/%v", row.detail["skillId"], row.detail["oldId"])
	}
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{leaderLive, niumaLive, niumaStopped})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{leaderLive, niumaLive})
	assertAuditSetForTest(t, row.detail, "skippedArchived", []string{niumaArchived})
	assertAuditSetForTest(t, row.detail, "changed", []string{"id", "body"})
	if got := auditListForTest(t, row.detail, "failed"); len(got) != 0 {
		t.Fatalf("failed = %v", got)
	}
	if got := auditListForTest(t, row.detail, "warnings"); len(got) != 0 {
		t.Fatalf("warnings = %v", got)
	}
}

// TestPlatformSkillPublishOnlyReloadsIdleAndDefersBusyNonLiveArchivedAgents
// pins the 8-T3 status matrix: publish NEVER Stop→Starts any agent. Idle and
// busy (running/starting/stalled) selected agents keep the same status/spawn
// count/session/running spec and are listed in nextTurnRefresh; they get the
// new instructions on their next delivery. stopped/error/created selected
// agents are not auto-started (next explicit Start picks up the new content).
// Archived selected agents are skipped.
func TestPlatformSkillPublishOnlyReloadsIdleAndDefersBusyNonLiveArchivedAgents(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-deploy", Name: "平台发布", Body: "# 平台发布\n\nOLD-DEPLOY-BODY\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}
	// helper: create a leader selecting platform-deploy.
	newSelectedLeader := func(name string) string {
		id, _, _ := env.createLeader(name)
		if _, err := env.app.UpdateAgentConfig(ctx, id, []byte(`{"skills":["platform-deploy"]}`)); err != nil {
			t.Fatalf("assign platform-deploy to %s: %v", id, err)
		}
		return id
	}

	liveIdle := newSelectedLeader("空闲负责人")
	startAgentForTest(t, env, liveIdle)
	setAgentStatusSessionForTest(t, env, liveIdle, shared.AgentIdle, "sess-idle")

	liveRunning := newSelectedLeader("运行负责人")
	startAgentForTest(t, env, liveRunning)
	markAgentBusyForTest(t, env, liveRunning, shared.AgentRunning, "sess-running")

	busyStarting := newSelectedLeader("启动中负责人")
	startAgentForTest(t, env, busyStarting)
	markAgentBusyForTest(t, env, busyStarting, shared.AgentStarting, "sess-starting")

	busyStalled := newSelectedLeader("滞留负责人")
	startAgentForTest(t, env, busyStalled)
	markAgentBusyForTest(t, env, busyStalled, shared.AgentStalled, "sess-stalled")

	stopped := newSelectedLeader("停止负责人")
	startAgentForTest(t, env, stopped)
	setAgentStatusSessionForTest(t, env, stopped, shared.AgentIdle, "sess-stopped")
	if _, err := env.app.StopAgent(ctx, stopped); err != nil {
		t.Fatalf("stop selected leader: %v", err)
	}

	errored := newSelectedLeader("错误负责人")
	startAgentForTest(t, env, errored)
	setAgentStatusSessionForTest(t, env, errored, shared.AgentError, "sess-errored")

	created := newSelectedLeader("未启动负责人") // never started; status stays created

	archived := newSelectedLeader("归档负责人")
	startAgentForTest(t, env, archived)
	if _, err := env.app.DeleteAgent(ctx, "boss", archived); err != nil {
		t.Fatalf("archive selected leader: %v", err)
	}

	unaffected, _, _ := env.createLeader("未选负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, unaffected, []byte(`{"skills":["advance-issue"]}`)); err != nil {
		t.Fatalf("assign advance-issue: %v", err)
	}
	startAgentForTest(t, env, unaffected)

	allAgents := []string{liveIdle, liveRunning, busyStarting, busyStalled, stopped, errored, created, archived, unaffected}
	rawBefore := map[string]string{}
	spawnBefore := map[string]int{}
	stopBefore := map[string]int{}
	for _, id := range allAgents {
		rawBefore[id] = rawAgentConfigForTest(t, env, id)
		spawnBefore[id] = spawnCountForTest(env, id)
		stopBefore[id] = env.rt.stopsFor(id)
	}
	if got := env.agent(created).Status; got != shared.AgentCreated {
		t.Fatalf("created agent status = %s", got)
	}

	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-deploy", SkillPatchInput{
		Body: stringPtrTest("# 平台发布\n\nNEW-DEPLOY-BODY\n"),
	}); err != nil {
		t.Fatalf("update platform skill: %v", err)
	}

	// 8-T3: publish never Stop→Starts any agent, idle included. The idle
	// selected agent keeps its process/session/status and running spec; the
	// next delivery refresh will carry the new content.
	if got := spawnCountForTest(env, liveIdle); got != spawnBefore[liveIdle] {
		t.Fatalf("idle agent respawned by publish: %d -> %d", spawnBefore[liveIdle], got)
	}
	if got := env.rt.stopsFor(liveIdle); got != stopBefore[liveIdle] {
		t.Fatalf("idle agent stopped by publish: %d -> %d", stopBefore[liveIdle], got)
	}
	if got := env.agent(liveIdle).Status; got != shared.AgentIdle {
		t.Fatalf("idle agent status after publish = %s, want idle", got)
	}
	if got := env.agent(liveIdle).SessionID; got != "sess-idle" {
		t.Fatalf("idle agent session after publish = %q, want sess-idle", got)
	}
	idleSpec := latestSpecForTest(t, env, liveIdle)
	if sk, ok := specSkillForTest(t, idleSpec, "platform-deploy"); !ok || !strings.Contains(sk.Content, "OLD-DEPLOY-BODY") {
		t.Fatalf("idle agent running spec skill changed without restart: %+v ok=%v", sk, ok)
	}

	// Busy agents (running/starting/stalled) are likewise never stopped,
	// reloaded, interrupted or auto-started: no Stop call, no spawn, same
	// status/session/running spec; stopped/error/created are not auto-started
	// and archived is skipped.
	nonIdle := []struct {
		id      string
		status  string
		session string
		specOld bool
	}{
		{liveRunning, shared.AgentRunning, "sess-running", true},
		{busyStarting, shared.AgentStarting, "sess-starting", true},
		{busyStalled, shared.AgentStalled, "sess-stalled", true},
		{stopped, shared.AgentStopped, "sess-stopped", true},
		{errored, shared.AgentError, "sess-errored", true},
		{created, shared.AgentCreated, "", false},
		{archived, shared.AgentArchived, "", true},
	}
	for _, tc := range nonIdle {
		if got := spawnCountForTest(env, tc.id); got != spawnBefore[tc.id] {
			cur := env.agent(tc.id)
			t.Fatalf("non-idle agent %s (%s role=%s status=%s, want status=%s) spawn = %d, want %d (never reloaded/auto-started)", tc.id, cur.Name, cur.Role, cur.Status, tc.status, got, spawnBefore[tc.id])
		}
		if got := env.rt.stopsFor(tc.id); got != stopBefore[tc.id] {
			t.Fatalf("non-idle agent %s runtime stops = %d, want %d (never stopped/interrupted)", tc.id, got, stopBefore[tc.id])
		}
		if got := env.agent(tc.id).Status; got != tc.status {
			t.Fatalf("non-idle agent %s status = %s, want %s (untouched)", tc.id, got, tc.status)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("non-idle agent %s session = %q, want %q (untouched)", tc.id, got, tc.session)
		}
		if got := rawAgentConfigForTest(t, env, tc.id); got != rawBefore[tc.id] {
			t.Fatalf("non-idle agent %s raw config changed by publish", tc.id)
		}
		if tc.specOld {
			oldSk, ok := specSkillForTest(t, latestSpecForTest(t, env, tc.id), "platform-deploy")
			if !ok || strings.Contains(oldSk.Content, "NEW-DEPLOY-BODY") || !strings.Contains(oldSk.Content, "OLD-DEPLOY-BODY") {
				t.Fatalf("non-idle agent %s running spec changed without restart: %+v ok=%v", tc.id, oldSk, ok)
			}
		}
	}
	// Unselected idle agent is untouched too.
	if got := spawnCountForTest(env, unaffected); got != spawnBefore[unaffected] {
		t.Fatalf("unaffected agent spawn = %d, want %d", got, spawnBefore[unaffected])
	}
	if got := env.rt.stopsFor(unaffected); got != stopBefore[unaffected] {
		t.Fatalf("unaffected agent runtime stops = %d, want %d", got, stopBefore[unaffected])
	}
	if got := env.agent(unaffected).Status; got != shared.AgentIdle {
		t.Fatalf("unaffected agent status = %s", got)
	}
	if got := rawAgentConfigForTest(t, env, unaffected); got != rawBefore[unaffected] {
		t.Fatalf("unaffected agent raw config changed by publish")
	}
	if _, has := specSkillForTest(t, latestSpecForTest(t, env, unaffected), "platform-deploy"); has {
		t.Fatalf("unaffected agent spec unexpectedly contains platform-deploy")
	}

	row := latestPublishAuditForTest(t, env, "platform-deploy")
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{liveIdle, liveRunning, busyStarting, busyStalled, stopped, errored, created})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{liveIdle, liveRunning, busyStarting, busyStalled})
	assertAuditSetForTest(t, row.detail, "skippedArchived", []string{archived})
	assertAuditSetForTest(t, row.detail, "changed", []string{"body"})
	if got := auditListForTest(t, row.detail, "failed"); len(got) != 0 {
		t.Fatalf("failed = %v", got)
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 1 {
		t.Fatalf("total skill.publish rows = %d, want 1", got)
	}

	// Busy agents were not restarted or interrupted; an explicit restart still
	// builds a fresh spec with the new content and keeps the session.
	for _, tc := range []struct {
		id      string
		session string
	}{
		{liveRunning, "sess-running"},
		{busyStarting, "sess-starting"},
		{busyStalled, "sess-stalled"},
	} {
		before := spawnCountForTest(env, tc.id)
		if _, err := env.app.RestartAgent(ctx, "boss", tc.id); err != nil {
			t.Fatalf("explicit restart of deferred busy agent %s: %v", tc.id, err)
		}
		if got := spawnCountForTest(env, tc.id); got != before+1 {
			t.Fatalf("deferred busy agent %s restart spawn = %d, want %d", tc.id, got, before+1)
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("deferred busy agent %s status after restart = %s, want idle", tc.id, got)
		}
		spec := latestSpecForTest(t, env, tc.id)
		if spec.SessionID != tc.session {
			t.Fatalf("deferred busy agent %s restart lost session: %q want %q", tc.id, spec.SessionID, tc.session)
		}
		if sk, ok := specSkillForTest(t, spec, "platform-deploy"); !ok || !strings.Contains(sk.Content, "NEW-DEPLOY-BODY") {
			t.Fatalf("deferred busy agent %s restart skill = %+v ok=%v", tc.id, sk, ok)
		}
	}

	// stopped/error/created pick up the new content on their next explicit
	// Start; no publish row is added by Restart/Start.
	for _, tc := range []struct {
		id      string
		session string
	}{
		{stopped, "sess-stopped"},
		{errored, "sess-errored"},
		{created, ""},
	} {
		before := spawnCountForTest(env, tc.id)
		startAgentForTest(t, env, tc.id)
		if got := spawnCountForTest(env, tc.id); got != before+1 {
			t.Fatalf("deferred agent %s next Start spawn = %d, want %d", tc.id, got, before+1)
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("deferred agent %s status after Start = %s, want idle", tc.id, got)
		}
		spec := latestSpecForTest(t, env, tc.id)
		if tc.session != "" && spec.SessionID != tc.session {
			t.Fatalf("deferred agent %s next Start lost session: %q want %q", tc.id, spec.SessionID, tc.session)
		}
		if sk, ok := specSkillForTest(t, spec, "platform-deploy"); !ok || !strings.Contains(sk.Content, "NEW-DEPLOY-BODY") {
			t.Fatalf("deferred agent %s next Start skill = %+v ok=%v", tc.id, sk, ok)
		}
	}

	// Archived stays skipped: neither Start nor restart resurrects it.
	archivedSpawns := spawnCountForTest(env, archived)
	if _, err := env.app.StartAgent(ctx, archived); err == nil {
		t.Fatalf("archived agent StartAgent must stay conflict")
	}
	if _, err := env.app.RestartAgent(ctx, "boss", archived); err == nil {
		t.Fatalf("archived agent RestartAgent must stay conflict")
	}
	if got := spawnCountForTest(env, archived); got != archivedSpawns {
		t.Fatalf("archived agent spawned after Start/restart attempts: %d want %d", got, archivedSpawns)
	}
	if got := env.agent(archived).Status; got != shared.AgentArchived {
		t.Fatalf("archived agent status changed: %s", got)
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 1 {
		t.Fatalf("explicit restarts/Starts wrote extra skill.publish rows: total=%d", got)
	}
}

// TestPlatformSkillPublishNeverReloadsAndNextStartUsesSavedContent verifies
// an update with a failing Spawn hook still succeeds and never stops/starts
// any selected agent; both live agents are listed for next-turn refresh, and
// an explicit later restart builds a fresh spec with the saved content.
func TestPlatformSkillPublishNeverReloadsAndNextStartUsesSavedContent(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-resilient", Name: "平台韧性", Body: "# 平台韧性\n\nOLD-RESILIENT-BODY\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}
	healthy, _, _ := env.createLeader("健康负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, healthy, []byte(`{"skills":["platform-resilient"]}`)); err != nil {
		t.Fatalf("assign resilient to healthy: %v", err)
	}
	startAgentForTest(t, env, healthy)
	setAgentStatusSessionForTest(t, env, healthy, shared.AgentIdle, "sess-healthy")

	broken, _, _ := env.createLeader("故障负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, broken, []byte(`{"skills":["platform-resilient"]}`)); err != nil {
		t.Fatalf("assign resilient to broken: %v", err)
	}
	startAgentForTest(t, env, broken)
	setAgentStatusSessionForTest(t, env, broken, shared.AgentIdle, "sess-broken")
	healthyRaw, brokenRaw := rawAgentConfigForTest(t, env, healthy), rawAgentConfigForTest(t, env, broken)
	healthySpec, brokenSpec := latestSpecForTest(t, env, healthy), latestSpecForTest(t, env, broken)
	healthySpawns, brokenSpawns := spawnCountForTest(env, healthy), spawnCountForTest(env, broken)
	healthyStops, brokenStops := env.rt.stopsFor(healthy), env.rt.stopsFor(broken)

	// Spawns would fail if publish mistakenly tried to reload/start anyone.
	env.rt.setSpawnErr(healthy, errors.New("spawn boom"))
	env.rt.setSpawnErr(broken, errors.New("spawn boom"))

	updated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-resilient", SkillPatchInput{
		Body: stringPtrTest("# 平台韧性\n\nNEW-RESILIENT-BODY\n"),
	})
	if err != nil {
		t.Fatalf("platform skill update must succeed: %v", err)
	}
	if !strings.Contains(updated.Body, "NEW-RESILIENT-BODY") {
		t.Fatalf("updated skill body = %q", updated.Body)
	}
	stored, err := env.app.GetSkillRepo(ctx, "platform-resilient")
	if err != nil || !strings.Contains(stored.Body, "NEW-RESILIENT-BODY") {
		t.Fatalf("skill save not persisted: %+v err=%v", stored, err)
	}

	for _, tc := range []struct {
		id, session, raw string
		spawns, stops    int
		spec             runtime.AgentSpec
	}{
		{healthy, "sess-healthy", healthyRaw, healthySpawns, healthyStops, healthySpec},
		{broken, "sess-broken", brokenRaw, brokenSpawns, brokenStops, brokenSpec},
	} {
		if got := spawnCountForTest(env, tc.id); got != tc.spawns {
			t.Fatalf("publish respawned %s despite failing Spawn hook: %d -> %d", tc.id, tc.spawns, got)
		}
		if got := env.rt.stopsFor(tc.id); got != tc.stops {
			t.Fatalf("publish stopped %s: %d -> %d", tc.id, tc.stops, got)
		}
		if got := env.agent(tc.id).Status; got != shared.AgentIdle {
			t.Fatalf("agent %s status after publish = %s, want idle", tc.id, got)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("agent %s session after publish = %q, want %q", tc.id, got, tc.session)
		}
		if got := rawAgentConfigForTest(t, env, tc.id); got != tc.raw {
			t.Fatalf("agent %s raw config changed by publish: %s", tc.id, got)
		}
		if got := latestSpecForTest(t, env, tc.id); !reflect.DeepEqual(got, tc.spec) {
			t.Fatalf("agent %s running spec changed by publish", tc.id)
		}
		if effSk, ok := effectiveSkillForTest(t, env, tc.id, "platform-resilient"); !ok || !strings.Contains(effSk.Content, "NEW-RESILIENT-BODY") {
			t.Fatalf("agent %s effective skill = %+v ok=%v, want saved new body", tc.id, effSk, ok)
		}
	}

	row := latestPublishAuditForTest(t, env, "platform-resilient")
	if row.actor != "boss" || row.detail["skillId"] != "platform-resilient" {
		t.Fatalf("skill.publish actor/skillId = %q/%v", row.actor, row.detail["skillId"])
	}
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{healthy, broken})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{healthy, broken})
	assertAuditSetForTest(t, row.detail, "changed", []string{"body"})
	if got := auditListForTest(t, row.detail, "failed"); len(got) != 0 {
		t.Fatalf("failed = %v, want none (no reload attempted)", got)
	}
	if got := auditListForTest(t, row.detail, "warnings"); len(got) != 0 {
		t.Fatalf("warnings = %v, want none", got)
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 1 {
		t.Fatalf("total skill.publish rows = %d, want 1", got)
	}

	// Once the runtime can spawn again, an explicit restart builds a fresh
	// spec with the saved content and keeps the session: the save was never
	// lost/rolled back and no publish-time failure was involved.
	env.rt.setSpawnErr(broken, nil)
	if _, err := env.app.RestartAgent(ctx, "boss", broken); err != nil {
		t.Fatalf("explicit restart of broken agent: %v", err)
	}
	if got := spawnCountForTest(env, broken); got != brokenSpawns+1 {
		t.Fatalf("broken agent explicit restart spawn = %d, want %d", got, brokenSpawns+1)
	}
	recovered := latestSpecForTest(t, env, broken)
	if recovered.SessionID != "sess-broken" {
		t.Fatalf("broken agent explicit restart session = %q, want sess-broken", recovered.SessionID)
	}
	if sk, ok := specSkillForTest(t, recovered, "platform-resilient"); !ok || !strings.Contains(sk.Content, "NEW-RESILIENT-BODY") {
		t.Fatalf("broken agent explicit restart skill = %+v ok=%v", sk, ok)
	}
	if got := env.agent(broken).Status; got != shared.AgentIdle {
		t.Fatalf("broken agent status after restart = %s, want idle", got)
	}
}

// TestNiumaConfigPatchNoRestartNextDeliveryRefreshes pins the 8-T3 niuma
// worker_config semantics: saving a skills change never Stop→Starts the niuma
// (nor returns hotReloaded), and the next real delivery refresh carries the
// latest effective instructions/skills.
func TestNiumaConfigPatchNoRestartNextDeliveryRefreshes(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
	leaderID, _, _ := env.createLeader("配置热更负责人")
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "运行中开发", "skills": []string{"do-task"}})
	startAgentForTest(t, env, niumaID)
	markAgentBusyForTest(t, env, niumaID, shared.AgentRunning, "sess-niuma-config")
	base := spawnCountForTest(env, niumaID)
	stops := env.rt.stopsFor(niumaID)
	oldSpec := latestSpecForTest(t, env, niumaID)

	updated, toolErr := env.callTool(leaderID, "worker_config", map[string]any{
		"agentId": niumaID, "skills": []string{"advance-issue"},
	})
	if toolErr != nil {
		t.Fatalf("worker_config on running niuma: %v", toolErr)
	}
	result := updated.(map[string]any)
	if result["hotReloaded"] == true {
		t.Fatalf("worker_config hotReloaded = true; no Stop→Start should run")
	}
	if warn, _ := result["warning"].(string); warn != "" {
		t.Fatalf("worker_config warning = %q, want none", warn)
	}
	if got := spawnCountForTest(env, niumaID); got != base {
		t.Fatalf("worker_config respawned niuma: spawn=%d want %d", got, base)
	}
	if got := env.rt.stopsFor(niumaID); got != stops {
		t.Fatalf("worker_config stopped niuma: stops=%d want %d", got, stops)
	}
	if got := env.agent(niumaID).Status; got != shared.AgentRunning {
		t.Fatalf("niuma status after worker_config = %s, want running", got)
	}
	if got := env.agent(niumaID).SessionID; got != "sess-niuma-config" {
		t.Fatalf("worker_config changed session = %q", got)
	}
	if got := latestSpecForTest(t, env, niumaID); !reflect.DeepEqual(got, oldSpec) {
		t.Fatalf("worker_config changed running spec without restart")
	}
	if sk, ok := specSkillForTest(t, oldSpec, "do-task"); !ok || sk.Content == "" {
		t.Fatalf("running spec lost original do-task skill: %+v ok=%v", sk, ok)
	}
	if effSk, ok := effectiveSkillForTest(t, env, niumaID, "advance-issue"); !ok || effSk.Content == "" {
		t.Fatalf("effective niuma skill after config = %+v ok=%v", effSk, ok)
	}
	if _, old := effectiveSkillForTest(t, env, niumaID, "do-task"); old {
		t.Fatalf("old do-task skill still effective after selection change")
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
		t.Fatalf("worker_config wrote skill.publish rows: %d", got)
	}

	// The next real delivery carries the updated selection/instructions.
	if ok := deliverSystemDirectForTest(t, env.app, niumaID, "niuma next turn"); !ok {
		t.Fatalf("niuma system delivery failed")
	}
	sends := env.rt.sendsFor(niumaID)
	if len(sends) != 1 || instructionRefreshMarkerCount(sends[0].text) != 1 {
		t.Fatalf("niuma next delivery missing one refresh: %+v", sends)
	}
	block := instructionRefreshBlockOf(sends[0].text)
	if !strings.Contains(block, "- id: advance-issue") || strings.Contains(block, "- id: do-task") {
		t.Fatalf("niuma refresh did not reflect new skill selection:\n%s", block)
	}
	if got := spawnCountForTest(env, niumaID); got != base {
		t.Fatalf("delivery refresh respawned niuma: spawn=%d want %d", got, base)
	}
}

// TestPlatformSkillPublishAuditWithNoSelectedAgents records a skill.publish
// audit row (with empty agent lists) for an effective platform skill update
// even when no existing agent selects it.
func TestPlatformSkillPublishAuditWithNoSelectedAgents(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-unused", Name: "未选平台技能", Body: "# 未选\n\nOLD\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}
	// Unrelated live agent must stay untouched.
	leaderID, _, _ := env.createLeader("未选负责人")
	startAgentForTest(t, env, leaderID)
	base := spawnCountForTest(env, leaderID)
	rawBefore := rawAgentConfigForTest(t, env, leaderID)

	if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-unused", SkillPatchInput{Body: stringPtrTest("# 未选\n\nNEW\n")}); err != nil {
		t.Fatalf("update unused platform skill: %v", err)
	}
	if got := spawnCountForTest(env, leaderID); got != base {
		t.Fatalf("unrelated agent reloaded: spawn=%d want %d", got, base)
	}
	if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
		t.Fatalf("unrelated agent raw config changed")
	}
	row := latestPublishAuditForTest(t, env, "platform-unused")
	if row.actor != "boss" || row.detail["skillId"] != "platform-unused" {
		t.Fatalf("skill.publish actor/skillId = %q/%v", row.actor, row.detail["skillId"])
	}
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred")
	for _, key := range []string{"eligibleAgents", "hotReloaded", "deferred"} {
		if got := auditListForTest(t, row.detail, key); len(got) != 0 {
			t.Fatalf("audit %s = %v, want empty array", key, got)
		}
	}
	assertAuditSetForTest(t, row.detail, "changed", []string{"body"})
}

// TestPlatformSkillPublishDescriptionOnlyReloads pins the choice that a
// description-only edit is treated as prompt/effective relevant (the
// description is part of the resolved refresh metadata and the DSH native
// SKILL.md frontmatter): live selected agents get it on the next delivery
// refresh without Stop→Start.
func TestPlatformSkillPublishDescriptionOnlyReloads(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-desc", Name: "描述技能", Description: "旧描述",
		Body: "# 描述技能\n\nDESC-UNCHANGED-BODY\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}
	leaderID, _, _ := env.createLeader("描述负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["platform-desc"]}`)); err != nil {
		t.Fatalf("assign platform-desc: %v", err)
	}
	startAgentForTest(t, env, leaderID)
	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-desc")
	base := spawnCountForTest(env, leaderID)
	rawBefore := rawAgentConfigForTest(t, env, leaderID)

	updated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-desc", SkillPatchInput{Description: stringPtrTest("新描述")})
	if err != nil {
		t.Fatalf("description-only platform update: %v", err)
	}
	if updated.Name != "描述技能" || updated.Description != "新描述" || !strings.Contains(updated.Body, "DESC-UNCHANGED-BODY") {
		t.Fatalf("description-only updated skill = %+v", updated)
	}
	if got := spawnCountForTest(env, leaderID); got != base {
		t.Fatalf("description-only update respawned agent: spawn=%d want %d", got, base)
	}
	if got := env.agent(leaderID).Status; got != shared.AgentIdle {
		t.Fatalf("status after description-only update = %s, want idle", got)
	}
	if got := env.agent(leaderID).SessionID; got != "sess-desc" {
		t.Fatalf("description-only update changed session = %q", got)
	}
	spec := latestSpecForTest(t, env, leaderID)
	if sk, ok := specSkillForTest(t, spec, "platform-desc"); !ok || sk.Description != "旧描述" {
		t.Fatalf("description-only running spec changed without restart: %+v ok=%v", sk, ok)
	}
	if effSk, ok := effectiveSkillForTest(t, env, leaderID, "platform-desc"); !ok || effSk.Description != "新描述" {
		t.Fatalf("description-only effective skill = %+v ok=%v", effSk, ok)
	}
	if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
		t.Fatalf("description-only publish changed raw config")
	}
	row := latestPublishAuditForTest(t, env, "platform-desc")
	if row.actor != "boss" || row.detail["skillId"] != "platform-desc" {
		t.Fatalf("description-only publish actor/skillId = %q/%v", row.actor, row.detail["skillId"])
	}
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{leaderID})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{leaderID})
	assertAuditSetForTest(t, row.detail, "changed", []string{"description"})
}

// TestPlatformSkillPublishFailedDBUpdateTriggersNothing forces the skills
// UPDATE statement to abort inside the transaction: UpdateRepoSkill returns an
// error, the transaction rolls back, and no hot reload / skill.publish audit
// happens. A subsequent successful update publishes normally.
func TestPlatformSkillPublishFailedDBUpdateTriggersNothing(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-failtx", Name: "事务失败技能", Body: "# 事务失败技能\n\nOLD-FAILTX-BODY\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}
	leaderID, _, _ := env.createLeader("事务负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["platform-failtx"]}`)); err != nil {
		t.Fatalf("assign platform-failtx: %v", err)
	}
	startAgentForTest(t, env, leaderID)
	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-failtx")
	base := spawnCountForTest(env, leaderID)
	rawBefore := rawAgentConfigForTest(t, env, leaderID)

	if _, err := env.db.Exec(`CREATE TRIGGER fail_platform_skill_update BEFORE UPDATE ON skills BEGIN SELECT RAISE(ABORT, 'forced skill update failure'); END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	_, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-failtx", SkillPatchInput{Body: stringPtrTest("# 事务失败技能\n\nNEW-FAILTX-BODY\n")})
	if _, derr := env.db.Exec(`DROP TRIGGER fail_platform_skill_update`); derr != nil {
		t.Fatalf("drop failure trigger: %v", derr)
	}
	if err == nil {
		t.Fatalf("UpdateRepoSkill unexpectedly succeeded with failing DB trigger")
	}
	// Nothing was published, reloaded, audited or persisted by the failed update.
	if got := spawnCountForTest(env, leaderID); got != base {
		t.Fatalf("failed DB update reloaded agent: spawn=%d want %d", got, base)
	}
	if got := env.agent(leaderID).Status; got != shared.AgentIdle {
		t.Fatalf("failed DB update changed status: %s", got)
	}
	if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
		t.Fatalf("failed DB update changed raw config")
	}
	stored, gerr := env.app.GetSkillRepo(ctx, "platform-failtx")
	if gerr != nil || !strings.Contains(stored.Body, "OLD-FAILTX-BODY") || strings.Contains(stored.Body, "NEW-FAILTX-BODY") {
		t.Fatalf("failed DB update was persisted: %+v err=%v", stored, gerr)
	}
	if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
		t.Fatalf("failed DB update wrote skill.publish rows: %d", got)
	}
	if got := auditCountForTest(t, env, "skill.update", "platform-failtx"); got != 0 {
		t.Fatalf("failed DB update left skill.update audit rows (rollback expected): %d", got)
	}
	if spec := latestSpecForTest(t, env, leaderID); true {
		if sk, ok := specSkillForTest(t, spec, "platform-failtx"); !ok || !strings.Contains(sk.Content, "OLD-FAILTX-BODY") {
			t.Fatalf("failed DB update changed running spec: %+v ok=%v", sk, ok)
		}
	}

	// After the failure is cleared, the same update succeeds and publishes.
	updated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-failtx", SkillPatchInput{Body: stringPtrTest("# 事务失败技能\n\nNEW-FAILTX-BODY\n")})
	if err != nil {
		t.Fatalf("retry platform update: %v", err)
	}
	if !strings.Contains(updated.Body, "NEW-FAILTX-BODY") {
		t.Fatalf("retry updated skill = %+v", updated)
	}
	if got := spawnCountForTest(env, leaderID); got != base {
		t.Fatalf("retry publish respawned agent: spawn=%d want %d", got, base)
	}
	spec := latestSpecForTest(t, env, leaderID)
	if got := env.agent(leaderID).SessionID; got != "sess-failtx" {
		t.Fatalf("retry publish changed session = %q", got)
	}
	if sk, ok := specSkillForTest(t, spec, "platform-failtx"); !ok || !strings.Contains(sk.Content, "OLD-FAILTX-BODY") {
		t.Fatalf("retry publish changed running spec without restart: %+v ok=%v", sk, ok)
	}
	if effSk, ok := effectiveSkillForTest(t, env, leaderID, "platform-failtx"); !ok || !strings.Contains(effSk.Content, "NEW-FAILTX-BODY") {
		t.Fatalf("retry publish effective skill = %+v ok=%v", effSk, ok)
	}
	if got := auditCountForTest(t, env, "skill.publish", "platform-failtx"); got != 1 {
		t.Fatalf("retry skill.publish rows = %d, want 1", got)
	}
	row := latestPublishAuditForTest(t, env, "platform-failtx")
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{leaderID})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{leaderID})
	assertAuditSetForTest(t, row.detail, "changed", []string{"body"})
}

// TestPlatformSkillPublishBoundaries covers the non-publish cases: a
// defaultSelected-only change and brand-new platform skills never rewrite or
// reload existing agents; a no-op platform update publishes nothing; and
// non-platform skills (leader/cos/boss-created) keep their existing
// behavior (no auto publish/reload, rename ref rewrite unchanged).
func TestPlatformSkillPublishBoundaries(t *testing.T) {
	ctx := context.Background()

	t.Run("defaultSelected only affects new agents", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("默认项负责人")
		startAgentForTest(t, env, leaderID)
		base := spawnCountForTest(env, leaderID)
		rawBefore := rawAgentConfigForTest(t, env, leaderID)
		if !strings.Contains(strings.Join(rawSkillsForTest(t, env, leaderID), ","), "write-frame") {
			t.Fatalf("seeded leader missing default write-frame: %v", rawSkillsForTest(t, env, leaderID))
		}
		updated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "write-frame", SkillPatchInput{DefaultSelected: boolPtrTest(false)})
		if err != nil {
			t.Fatalf("clear write-frame defaultSelected: %v", err)
		}
		if updated.DefaultSelected {
			t.Fatalf("write-frame defaultSelected still true")
		}
		if got := spawnCountForTest(env, leaderID); got != base {
			t.Fatalf("defaultSelected-only change reloaded existing agent: spawn=%d want %d", got, base)
		}
		if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
			t.Fatalf("defaultSelected-only change rewrote existing agent config")
		}
		if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
			t.Fatalf("defaultSelected-only change wrote skill.publish rows: %d", got)
		}
		if got := auditCountForTest(t, env, "skill.update", "write-frame"); got != 1 {
			t.Fatalf("skill.update rows = %d, want 1", got)
		}
		if _, ok := effectiveSkillForTest(t, env, leaderID, "write-frame"); !ok {
			t.Fatalf("existing leader lost already-selected write-frame")
		}
		// New agents no longer get write-frame by default.
		newLeader, _, _ := env.createLeader("新默认负责人")
		for _, id := range rawSkillsForTest(t, env, newLeader) {
			if id == "write-frame" {
				t.Fatalf("new leader got write-frame after defaultSelected=false: %v", rawSkillsForTest(t, env, newLeader))
			}
		}
	})

	t.Run("brand-new platform skill is not retroactive", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("既有负责人")
		startAgentForTest(t, env, leaderID)
		base := spawnCountForTest(env, leaderID)
		rawBefore := rawAgentConfigForTest(t, env, leaderID)

		created, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
			Slug: "platform-brand-new", Name: "全新平台技能", Description: "新技能", Body: "# 全新\n\nBRAND-NEW-BODY\n",
		})
		if err != nil {
			t.Fatalf("create platform skill: %v", err)
		}
		if created.CreatedByKind != skillKindPlatform || created.DefaultSelected {
			t.Fatalf("created platform skill = %+v", created)
		}
		// Creating a platform skill never publishes to existing agents.
		if got := spawnCountForTest(env, leaderID); got != base {
			t.Fatalf("new platform skill reloaded existing agent: spawn=%d want %d", got, base)
		}
		if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
			t.Fatalf("new platform skill rewrote existing agent config")
		}
		if _, ok := effectiveSkillForTest(t, env, leaderID, "platform-brand-new"); ok {
			t.Fatalf("existing agent retroactively received brand-new platform skill")
		}
		if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
			t.Fatalf("creating platform skill wrote skill.publish rows: %d", got)
		}

		// A leader created after the new skill (still defaultSelected=false)
		// does not get it either; later selecting it as a default only affects
		// agents created after that.
		midLeader, _, _ := env.createLeader("中间负责人")
		for _, id := range rawSkillsForTest(t, env, midLeader) {
			if id == "platform-brand-new" {
				t.Fatalf("mid leader got non-default brand-new skill: %v", rawSkillsForTest(t, env, midLeader))
			}
		}
		if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "platform-brand-new", SkillPatchInput{DefaultSelected: boolPtrTest(true)}); err != nil {
			t.Fatalf("set brand-new defaultSelected: %v", err)
		}
		if got := spawnCountForTest(env, leaderID); got != base {
			t.Fatalf("defaultSelected=true on new platform skill reloaded existing agent: spawn=%d", got)
		}
		if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
			t.Fatalf("defaultSelected=true on new platform skill rewrote existing config")
		}
		if _, ok := effectiveSkillForTest(t, env, leaderID, "platform-brand-new"); ok {
			t.Fatalf("existing agent retroactively received brand-new default skill")
		}
		if _, ok := effectiveSkillForTest(t, env, midLeader, "platform-brand-new"); ok {
			t.Fatalf("earlier agent retroactively received brand-new default skill")
		}
		if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
			t.Fatalf("defaultSelected on new skill wrote skill.publish rows: %d", got)
		}
		afterLeader, _, _ := env.createLeader("之后负责人")
		found := false
		for _, id := range rawSkillsForTest(t, env, afterLeader) {
			if id == "platform-brand-new" {
				found = true
			}
		}
		if !found {
			t.Fatalf("new leader after defaultSelected=true missing platform-brand-new: %v", rawSkillsForTest(t, env, afterLeader))
		}
	})

	t.Run("no-op platform update publishes nothing", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("无变化负责人")
		if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["talk-to-leaders"]}`)); err != nil {
			t.Fatalf("assign talk-to-leaders: %v", err)
		}
		startAgentForTest(t, env, leaderID)
		base := spawnCountForTest(env, leaderID)
		rawBefore := rawAgentConfigForTest(t, env, leaderID)
		cur, err := env.app.GetSkillRepo(ctx, "talk-to-leaders")
		if err != nil {
			t.Fatalf("read skill: %v", err)
		}
		updated, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "talk-to-leaders", SkillPatchInput{
			Slug: stringPtrTest(cur.ID), Name: stringPtrTest(cur.Name), Description: stringPtrTest(cur.Description),
			Body: stringPtrTest(cur.Body), DefaultSelected: boolPtrTest(cur.DefaultSelected), Enabled: boolPtrTest(cur.Enabled),
		})
		if err != nil {
			t.Fatalf("no-op platform update: %v", err)
		}
		if updated.Name != cur.Name || updated.Body != cur.Body || updated.Enabled != cur.Enabled {
			t.Fatalf("no-op update changed skill: %+v", updated)
		}
		if got := spawnCountForTest(env, leaderID); got != base {
			t.Fatalf("no-op platform update reloaded agent: spawn=%d want %d", got, base)
		}
		if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
			t.Fatalf("no-op platform update changed raw config")
		}
		if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
			t.Fatalf("no-op platform update wrote skill.publish rows: %d", got)
		}
		if got := auditCountForTest(t, env, "skill.rename", ""); got != 0 {
			t.Fatalf("same-slug update wrote skill.rename rows: %d", got)
		}
		if got := auditCountForTest(t, env, "skill.update", "talk-to-leaders"); got != 1 {
			t.Fatalf("no-op update skill.update rows = %d, want 1 (existing audit behavior)", got)
		}
	})

	t.Run("non-platform kinds keep existing behavior", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			creatorKind string
			slug        string
		}{
			{"leader-created", shared.RoleLeader, "leader-owned-skill"},
			{"cos-created", shared.RoleCoS, "cos-owned-skill"},
			{"boss-created", shared.RoleBoss, "boss-owned-skill"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := newAppEnv(t)
				leaderID, _, _ := env.createLeader("自建技能负责人")
				actorID := "boss"
				if tc.creatorKind == shared.RoleLeader {
					actorID = leaderID
				} else if tc.creatorKind == shared.RoleCoS {
					actorID = "sec-creator"
				}
				if _, err := env.app.CreateRepoSkill(ctx, actorID, tc.creatorKind, SkillWriteInput{
					Slug: tc.slug, Name: "自建技能", Body: "# 自建技能\n\nOLD-NONPLATFORM-BODY\n",
				}); err != nil {
					t.Fatalf("create non-platform skill: %v", err)
				}
				if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["`+tc.slug+`"]}`)); err != nil {
					t.Fatalf("assign non-platform skill: %v", err)
				}
				startAgentForTest(t, env, leaderID)
				setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-"+tc.slug)
				base := spawnCountForTest(env, leaderID)
				rawBefore := rawAgentConfigForTest(t, env, leaderID)
				oldSpec := latestSpecForTest(t, env, leaderID)
				oldSk, ok := specSkillForTest(t, oldSpec, tc.slug)
				if !ok || strings.Contains(oldSk.Content, "NEW-NONPLATFORM-BODY") {
					t.Fatalf("initial non-platform spec skill = %+v ok=%v", oldSk, ok)
				}

				// Update: content is stored, but no auto publish/hot reload.
				updated, err := env.app.UpdateRepoSkill(ctx, actorID, tc.creatorKind, tc.slug, SkillPatchInput{
					Name: stringPtrTest("自建技能 v2"), Body: stringPtrTest("# 自建技能 v2\n\nNEW-NONPLATFORM-BODY\n"),
				})
				if err != nil {
					t.Fatalf("update non-platform skill: %v", err)
				}
				if updated.CreatedByKind != tc.creatorKind || !strings.Contains(updated.Body, "NEW-NONPLATFORM-BODY") {
					t.Fatalf("updated non-platform skill = %+v", updated)
				}
				if got := spawnCountForTest(env, leaderID); got != base {
					t.Fatalf("non-platform update reloaded live agent: spawn=%d want %d", got, base)
				}
				if got := env.agent(leaderID).Status; got != shared.AgentIdle {
					t.Fatalf("non-platform update changed status: %s", got)
				}
				if got := rawAgentConfigForTest(t, env, leaderID); got != rawBefore {
					t.Fatalf("non-platform update changed raw config")
				}
				if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
					t.Fatalf("non-platform update wrote skill.publish rows: %d", got)
				}
				if got := auditCountForTest(t, env, "skill.update", tc.slug); got != 1 {
					t.Fatalf("non-platform skill.update rows = %d, want 1", got)
				}
				// Existing behavior: the running spec is stale until the next
				// explicit restart; effective hydration already sees the new row.
				stale := latestSpecForTest(t, env, leaderID)
				if sk, _ := specSkillForTest(t, stale, tc.slug); strings.Contains(sk.Content, "NEW-NONPLATFORM-BODY") {
					t.Fatalf("running non-platform spec unexpectedly refreshed without restart: %+v", sk)
				}
				if effSk, ok := effectiveSkillForTest(t, env, leaderID, tc.slug); !ok || !strings.Contains(effSk.Content, "NEW-NONPLATFORM-BODY") {
					t.Fatalf("effective non-platform skill = %+v ok=%v", effSk, ok)
				}
				// Next explicit Stop→Start picks up the new content.
				if _, err := env.app.StopAgent(ctx, leaderID); err != nil {
					t.Fatalf("stop leader: %v", err)
				}
				startAgentForTest(t, env, leaderID)
				if got := spawnCountForTest(env, leaderID); got != base+1 {
					t.Fatalf("explicit restart spawn = %d, want %d", got, base+1)
				}
				restarted := latestSpecForTest(t, env, leaderID)
				if restarted.SessionID != "sess-"+tc.slug {
					t.Fatalf("explicit restart lost session: %q", restarted.SessionID)
				}
				if sk, ok := specSkillForTest(t, restarted, tc.slug); !ok || !strings.Contains(sk.Content, "NEW-NONPLATFORM-BODY") {
					t.Fatalf("restarted non-platform spec skill = %+v ok=%v", sk, ok)
				}

				// Rename keeps the existing ref rewrite, still with no auto reload
				// and no skill.publish audit.
				renamed, err := env.app.UpdateRepoSkill(ctx, actorID, tc.creatorKind, tc.slug, SkillPatchInput{Slug: stringPtrTest(tc.slug + "-renamed")})
				if err != nil {
					t.Fatalf("rename non-platform skill: %v", err)
				}
				if renamed.ID != tc.slug+"-renamed" {
					t.Fatalf("renamed non-platform skill = %+v", renamed)
				}
				if got := spawnCountForTest(env, leaderID); got != base+1 {
					t.Fatalf("non-platform rename reloaded agent: spawn=%d want %d", got, base+1)
				}
				if got := strings.Join(rawSkillsForTest(t, env, leaderID), ","); got != tc.slug+"-renamed" {
					t.Fatalf("non-platform rename raw skills = %q, want [%s-renamed]", got, tc.slug)
				}
				if got := auditCountForTest(t, env, "skill.publish", ""); got != 0 {
					t.Fatalf("non-platform rename wrote skill.publish rows: %d", got)
				}
				if got := auditCountForTest(t, env, "skill.rename", tc.slug+"-renamed"); got != 1 {
					t.Fatalf("non-platform skill.rename rows = %d, want 1", got)
				}
			})
		}
	})
}
