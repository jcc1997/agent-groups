package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

func instructionRefreshMarkerCount(s string) int {
	return strings.Count(s, instructionRefreshMarker)
}

func instructionRefreshBlockOf(s string) string {
	i := strings.LastIndex(s, instructionRefreshStart)
	if i < 0 {
		if strings.HasPrefix(s, instructionRefreshMarker) {
			return s
		}
		return ""
	}
	return s[i+2:]
}

func updatePlatformSkillForTest(t *testing.T, env *appEnv, id string, patch SkillPatchInput) shared.Skill {
	t.Helper()
	updated, err := env.app.UpdateRepoSkill(context.Background(), "boss", "boss", id, patch)
	if err != nil {
		t.Fatalf("update platform skill %s: %v", id, err)
	}
	return updated
}

func waitSendCountForTest(t *testing.T, env *appEnv, agentID string, n int) []fakeSend {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sends := env.rt.sendsFor(agentID); len(sends) >= n {
			return sends
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("agent %s sends = %d, want at least %d", agentID, len(env.rt.sendsFor(agentID)), n)
	return nil
}

func deliverSystemDirectForTest(t *testing.T, app *App, agentID, text string) bool {
	t.Helper()
	unlock := app.lockAgentDelivery(agentID)
	defer unlock()
	return app.deliverSystemRowLocked(context.Background(), agentID, text, "")
}

func TestInstructionRefreshTextDigestAndBlock(t *testing.T) {
	eff := agents.Effective{
		Role:   shared.RoleLeader,
		Prompt: "PERSONA-STYLE-1",
		Skills: []agents.Skill{{
			ID: "skill-one", Title: "技能一", Description: "DESC-ONE", Content: "BODY-ONE",
		}},
	}
	r := instructionRefreshOf(eff)
	if r.Digest == "" || len(r.Digest) != 64 {
		t.Fatalf("digest = %q, want sha256 hex", r.Digest)
	}
	for _, want := range []string{
		agents.CommonPrompt(), agents.LeaderPrompt(), "PERSONA-STYLE-1",
		"BODY-ONE", agents.HardRules(), "skill-one", "技能一", "DESC-ONE",
	} {
		if !strings.Contains(r.Text, want) {
			t.Fatalf("refresh text missing %q", want)
		}
	}
	// Pure runtime/model changes are not part of the instruction fingerprint.
	effRuntime := eff
	effRuntime.Runtime = shared.RuntimeCodex
	effRuntime.Model = "other-model"
	if got := instructionRefreshOf(effRuntime); got.Digest != r.Digest || got.Text != r.Text {
		t.Fatalf("runtime/model change altered instruction refresh digest")
	}
	// Description/name/body/persona/selection changes all change the digest.
	changed := []agents.Effective{
		func() agents.Effective { e := eff; e.Prompt = "PERSONA-STYLE-2"; return e }(),
		func() agents.Effective {
			e := eff
			e.Skills = []agents.Skill{{ID: "skill-one", Title: "技能一", Description: "DESC-TWO", Content: "BODY-ONE"}}
			return e
		}(),
		func() agents.Effective {
			e := eff
			e.Skills = []agents.Skill{{ID: "skill-one", Title: "技能一", Description: "DESC-ONE", Content: "BODY-TWO"}}
			return e
		}(),
		func() agents.Effective { e := eff; e.Skills = nil; return e }(),
	}
	for i, c := range changed {
		if got := instructionRefreshOf(c); got.Digest == r.Digest {
			t.Fatalf("change case %d did not change digest", i)
		}
	}
	// Refresh text always includes full skill bodies even for native mode
	// (callers resolve eff and use instructionRefreshOf; SkillMode is not an
	// input), and keeps experience metadata visible.
	if !strings.Contains(r.Text, "BODY-ONE") || !strings.Contains(r.Text, "DESC-ONE") {
		t.Fatalf("refresh text missing native-mode skill body/description")
	}
	// Stable block rendering + stripping.
	block := renderInstructionRefreshBlock(r)
	if !strings.Contains(block, r.Digest) || !strings.Contains(block, "不要因为本段单独回复") {
		t.Fatalf("refresh block = %q", block)
	}
	appended := appendInstructionRefresh("BASE-MESSAGE", r)
	if instructionRefreshMarkerCount(appended) != 1 {
		t.Fatalf("appended marker count = %d, want 1", instructionRefreshMarkerCount(appended))
	}
	if got := stripInstructionRefresh(appended); got != "BASE-MESSAGE" {
		t.Fatalf("stripped = %q, want BASE-MESSAGE", got)
	}
	if got := appendInstructionRefresh(appended, r); got != appended {
		t.Fatalf("re-appending same refresh changed text")
	}
	if strings.Contains(renderInstructionRefreshBlock(r), "Boss") {
		t.Fatalf("leader refresh block leaked Boss: %s", block)
	}
	// CoS role prompt legitimately mentions Boss.
	cos := instructionRefreshOf(agents.Effective{Role: shared.RoleCoS})
	if !strings.Contains(renderInstructionRefreshBlock(cos), "Boss") {
		t.Fatalf("CoS refresh block missing role prompt context")
	}
}

func TestInstructionRefreshPlatformUpdateOnNextDeliveryNoRestart(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("刷新负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["talk-to-leaders"]}`)); err != nil {
		t.Fatalf("assign talk-to-leaders: %v", err)
	}
	startAgentForTest(t, env, leaderID)
	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-refresh")
	spawns := spawnCountForTest(env, leaderID)
	stops := env.rt.stopsFor(leaderID)
	oldSpec := latestSpecForTest(t, env, leaderID)
	if oldSpec.SkillMode != string(agents.SkillModeNative) {
		t.Fatalf("DSH leader SkillMode = %q, want native", oldSpec.SkillMode)
	}
	if oldSpec.InstructionDigest == "" {
		t.Fatalf("spawn spec missing InstructionDigest")
	}

	// Successful Start seeded the digest: the first message after Start does
	// not repeat the full instructions.
	if _, err := env.bossText(roomID, "start 后第一条", ""); err != nil {
		t.Fatalf("boss text after start: %v", err)
	}
	sends := waitSendCountForTest(t, env, leaderID, 1)
	if instructionRefreshMarkerCount(sends[0].text) != 0 {
		t.Fatalf("first delivery after Start unexpectedly refreshed instructions:\n%s", sends[0].text)
	}
	env.waitCaughtUp(leaderID, roomID)

	oldBody := "# 和 Leader 沟通\n\nOLD-REFRESH-LEADER-BODY\n"
	newBody := "# 和 Leader 沟通\n\nNEW-REFRESH-LEADER-BODY\n"
	updated := updatePlatformSkillForTest(t, env, "talk-to-leaders", SkillPatchInput{
		Name:        stringPtrTest("刷新沟通 v2"),
		Description: stringPtrTest("刷新描述 v2"),
		Body:        stringPtrTest(newBody),
	})
	if updated.ID != "talk-to-leaders" || updated.Body != newBody {
		t.Fatalf("updated skill = %+v", updated)
	}
	_ = oldBody
	if got := spawnCountForTest(env, leaderID); got != spawns {
		t.Fatalf("publish reloaded agent: spawn=%d want %d", got, spawns)
	}
	if got := env.rt.stopsFor(leaderID); got != stops {
		t.Fatalf("publish stopped agent: stops=%d want %d", got, stops)
	}
	if got := env.agent(leaderID).Status; got != shared.AgentIdle {
		t.Fatalf("status after publish = %s, want idle", got)
	}
	if got := env.agent(leaderID).SessionID; got != "sess-refresh" {
		t.Fatalf("session after publish = %q, want sess-refresh", got)
	}
	afterSpec := latestSpecForTest(t, env, leaderID)
	if afterSpec.SystemPrompt != oldSpec.SystemPrompt || len(afterSpec.Skills) != len(oldSpec.Skills) ||
		afterSpec.Skills[0].Content != oldSpec.Skills[0].Content {
		t.Fatalf("running spawn spec changed by publish")
	}
	if afterSpec.SessionID != oldSpec.SessionID {
		t.Fatalf("running spawn spec session changed by publish")
	}

	// Audit compatibility + new semantics: no hot reload, no deferred restart
	// wait, live selected agent listed for next-turn refresh.
	row := latestPublishAuditForTest(t, env, "talk-to-leaders")
	requireAuditArrayKeysForTest(t, row.detail, "eligibleAgents", "hotReloaded", "deferred", "nextTurnRefresh")
	assertAuditSetForTest(t, row.detail, "eligibleAgents", []string{leaderID})
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", []string{leaderID})

	// The next real room delivery carries the full latest instructions/skills
	// (including the DSH native skill body/name/description), not a new spawn.
	msg, err := env.bossText(roomID, "更新后下一轮", "")
	if err != nil {
		t.Fatalf("boss text after update: %v", err)
	}
	if _, _, gerr := env.store.GetMessage(ctx, msg.ID); gerr != nil {
		t.Fatalf("stored message lookup: %v", gerr)
	}
	sends = waitSendCountForTest(t, env, leaderID, 2)
	refreshed := sends[1].text
	if instructionRefreshMarkerCount(refreshed) != 1 {
		t.Fatalf("refreshed delivery marker count = %d, want 1", instructionRefreshMarkerCount(refreshed))
	}
	block := instructionRefreshBlockOf(refreshed)
	for _, want := range []string{newBody, "刷新沟通 v2", "刷新描述 v2", agents.HardRules()} {
		if !strings.Contains(block, want) {
			t.Fatalf("refresh block missing %q:\n%s", want, block)
		}
	}
	if strings.Contains(block, "- id: talk-to-leaders\n  name: 刷新沟通 v2\n  description: 刷新描述 v2") == false {
		t.Fatalf("refresh block missing stable skill metadata:\n%s", block)
	}
	// The refreshed text is delivered only to this agent and never written to
	// messages/room state.
	storedMsg, found, gerr := env.store.GetMessage(ctx, msg.ID)
	if gerr != nil || !found {
		t.Fatalf("stored message found=%v err=%v", found, gerr)
	}
	rawMsg, _ := json.Marshal(storedMsg)
	if strings.Contains(string(rawMsg), instructionRefreshMarker) {
		t.Fatalf("refresh block leaked into messages table: %s", rawMsg)
	}
	env.waitCaughtUp(leaderID, roomID)

	// Unchanged version: the next delivery does not append the refresh block.
	if _, err := env.bossText(roomID, "没有更新的一轮", ""); err != nil {
		t.Fatalf("boss text unchanged: %v", err)
	}
	sends = waitSendCountForTest(t, env, leaderID, 3)
	if strings.Contains(sends[2].text, instructionRefreshMarker) {
		t.Fatalf("unchanged delivery re-appended refresh block:\n%s", sends[2].text)
	}
	if got := spawnCountForTest(env, leaderID); got != spawns {
		t.Fatalf("final spawn count = %d, want %d", got, spawns)
	}
}

func TestInstructionRefreshLiveStatusMatrixAndRoomDelivery(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
	ctx := context.Background()
	if _, err := env.app.CreateRepoSkill(ctx, "boss", "platform", SkillWriteInput{
		Slug: "platform-refresh-matrix", Name: "矩阵刷新", Body: "# 矩阵刷新\n\nOLD-MATRIX-BODY\n",
	}); err != nil {
		t.Fatalf("create platform skill: %v", err)
	}
	makeLeader := func(name, status, session string) (string, string) {
		id, _, room := env.createLeader(name)
		if _, err := env.app.UpdateAgentConfig(ctx, id, []byte(`{"skills":["platform-refresh-matrix"]}`)); err != nil {
			t.Fatalf("assign skill to %s: %v", id, err)
		}
		startAgentForTest(t, env, id)
		markAgentBusyForTest(t, env, id, shared.AgentRunning, session)
		if status != shared.AgentRunning {
			setAgentStatusSessionForTest(t, env, id, status, session)
		}
		return id, room
	}
	idle, idleRoom := makeLeader("空闲负责人", shared.AgentIdle, "sess-idle")
	running, runningRoom := makeLeader("运行负责人", shared.AgentRunning, "sess-running")
	starting, startingRoom := makeLeader("启动中负责人", shared.AgentStarting, "sess-starting")
	stalled, stalledRoom := makeLeader("滞留负责人", shared.AgentStalled, "sess-stalled")
	live := []struct {
		id, room, status, session string
	}{
		{idle, idleRoom, shared.AgentIdle, "sess-idle"},
		{running, runningRoom, shared.AgentRunning, "sess-running"},
		{starting, startingRoom, shared.AgentStarting, "sess-starting"},
		{stalled, stalledRoom, shared.AgentStalled, "sess-stalled"},
	}
	spawnBefore := map[string]int{}
	stopBefore := map[string]int{}
	for _, tc := range live {
		spawnBefore[tc.id] = spawnCountForTest(env, tc.id)
		stopBefore[tc.id] = env.rt.stopsFor(tc.id)
	}
	updatePlatformSkillForTest(t, env, "platform-refresh-matrix", SkillPatchInput{
		Body: stringPtrTest("# 矩阵刷新\n\nNEW-MATRIX-BODY\n"),
	})
	row := latestPublishAuditForTest(t, env, "platform-refresh-matrix")
	assertAuditSetForTest(t, row.detail, "hotReloaded", nil)
	assertAuditSetForTest(t, row.detail, "deferred", nil)
	wantIDs := []string{idle, running, starting, stalled}
	assertAuditSetForTest(t, row.detail, "nextTurnRefresh", wantIDs)
	for _, tc := range live {
		if got := spawnCountForTest(env, tc.id); got != spawnBefore[tc.id] {
			t.Fatalf("agent %s (%s) respawned by publish: %d -> %d", tc.id, tc.status, spawnBefore[tc.id], got)
		}
		if got := env.rt.stopsFor(tc.id); got != stopBefore[tc.id] {
			t.Fatalf("agent %s (%s) stopped by publish", tc.id, tc.status)
		}
		if got := env.agent(tc.id).Status; got != tc.status {
			t.Fatalf("agent %s status = %s, want %s", tc.id, got, tc.status)
		}
		if got := env.agent(tc.id).SessionID; got != tc.session {
			t.Fatalf("agent %s session = %q, want %q", tc.id, got, tc.session)
		}
	}
	// Every live status receives the latest instructions on its next room
	// message delivery, without Stop/Start or changing status/session.
	for i, tc := range live {
		if _, err := env.bossText(tc.room, "下一轮 "+tc.status, ""); err != nil {
			t.Fatalf("boss text %s: %v", tc.id, err)
		}
		sends := waitSendCountForTest(t, env, tc.id, 1)
		text := sends[len(sends)-1].text
		if instructionRefreshMarkerCount(text) != 1 || !strings.Contains(text, "NEW-MATRIX-BODY") {
			t.Fatalf("agent %s (%s) next delivery missing refresh/new skill (send #%d):\n%s", tc.id, tc.status, i, text)
		}
		if got := env.agent(tc.id).Status; got != tc.status {
			t.Fatalf("agent %s status changed by delivery = %s", tc.id, got)
		}
	}
}

func TestInstructionRefreshEffectiveChangeCoverage(t *testing.T) {
	setup := func(t *testing.T, skills []string) (*appEnv, string, string) {
		t.Helper()
		env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
		leaderID, _, roomID := env.createLeader("覆盖负责人")
		if len(skills) > 0 {
			raw, _ := json.Marshal(map[string]any{"skills": skills})
			if _, err := env.app.UpdateAgentConfig(context.Background(), leaderID, raw); err != nil {
				t.Fatalf("assign skills: %v", err)
			}
		} else {
			// Explicit empty selection keeps the leader skill-less for this test.
			if _, err := env.app.UpdateAgentConfig(context.Background(), leaderID, []byte(`{"skills":[]}`)); err != nil {
				t.Fatalf("clear skills: %v", err)
			}
		}
		startAgentForTest(t, env, leaderID)
		setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-change")
		return env, leaderID, roomID
	}
	deliverNext := func(t *testing.T, env *appEnv, leaderID, roomID, message string, wantN int) string {
		t.Helper()
		if _, err := env.bossText(roomID, message, ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
		sends := waitSendCountForTest(t, env, leaderID, wantN)
		return sends[wantN-1].text
	}
	assertNoRestart := func(t *testing.T, env *appEnv, leaderID string, spawns, stops int) {
		t.Helper()
		if got := spawnCountForTest(env, leaderID); got != spawns {
			t.Fatalf("spawn = %d, want %d", got, spawns)
		}
		if got := env.rt.stopsFor(leaderID); got != stops {
			t.Fatalf("stops = %d, want %d", got, stops)
		}
		if got := env.agent(leaderID).Status; got != shared.AgentIdle {
			t.Fatalf("status = %s, want idle", got)
		}
		if got := env.agent(leaderID).SessionID; got != "sess-change" {
			t.Fatalf("session = %q, want sess-change", got)
		}
	}

	t.Run("description only", func(t *testing.T) {
		env, leaderID, roomID := setup(t, []string{"write-frame"})
		spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
		updatePlatformSkillForTest(t, env, "write-frame", SkillPatchInput{Description: stringPtrTest("DESC-ONLY-NEW-MARKER")})
		assertNoRestart(t, env, leaderID, spawns, stops)
		text := deliverNext(t, env, leaderID, roomID, "desc only", 1)
		block := instructionRefreshBlockOf(text)
		if instructionRefreshMarkerCount(text) != 1 || !strings.Contains(block, "DESC-ONLY-NEW-MARKER") {
			t.Fatalf("description-only change missing from refresh:\n%s", text)
		}
		assertNoRestart(t, env, leaderID, spawns, stops)
	})

	t.Run("disable then enable", func(t *testing.T) {
		env, leaderID, roomID := setup(t, []string{"write-frame"})
		spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
		// start seeded the selected skill; disable removes it from the refresh.
		updatePlatformSkillForTest(t, env, "write-frame", SkillPatchInput{Enabled: boolPtrTest(false)})
		assertNoRestart(t, env, leaderID, spawns, stops)
		text := deliverNext(t, env, leaderID, roomID, "disabled", 1)
		block := instructionRefreshBlockOf(text)
		if instructionRefreshMarkerCount(text) != 1 || strings.Contains(block, "### 写 Frame") {
			t.Fatalf("disabled skill still in refresh:\n%s", text)
		}
		// Re-enable at the same time as a body edit: the skill returns with the
		// accumulated content on the next delivery.
		updatePlatformSkillForTest(t, env, "write-frame", SkillPatchInput{
			Enabled: boolPtrTest(true), Body: stringPtrTest("# 写 Frame\n\nREENABLED-BODY-MARKER\n"),
		})
		assertNoRestart(t, env, leaderID, spawns, stops)
		text = deliverNext(t, env, leaderID, roomID, "re-enabled", 2)
		if instructionRefreshMarkerCount(text) != 1 || !strings.Contains(text, "REENABLED-BODY-MARKER") {
			t.Fatalf("re-enabled skill missing from refresh:\n%s", text)
		}
		assertNoRestart(t, env, leaderID, spawns, stops)
	})

	t.Run("rename", func(t *testing.T) {
		env, leaderID, roomID := setup(t, []string{"advance-issue"})
		spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
		updatePlatformSkillForTest(t, env, "advance-issue", SkillPatchInput{Slug: stringPtrTest("advance-issue-v2")})
		assertNoRestart(t, env, leaderID, spawns, stops)
		text := deliverNext(t, env, leaderID, roomID, "renamed", 1)
		block := instructionRefreshBlockOf(text)
		if !strings.Contains(block, "- id: advance-issue-v2") || strings.Contains(block, "- id: advance-issue\n") {
			t.Fatalf("renamed skill metadata refresh wrong:\n%s", block)
		}
	})

	t.Run("custom skill body", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
		ctx := context.Background()
		if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", SkillWriteInput{
			Slug: "custom-refresh", Name: "自建刷新", Body: "# 自建刷新\n\nCUSTOM-OLD-BODY\n",
		}); err != nil {
			t.Fatalf("create custom skill: %v", err)
		}
		leaderID, _, roomID := env.createLeader("自建负责人")
		if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["custom-refresh"]}`)); err != nil {
			t.Fatalf("assign custom skill: %v", err)
		}
		startAgentForTest(t, env, leaderID)
		setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-change")
		spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
		if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "custom-refresh", SkillPatchInput{
			Body: stringPtrTest("# 自建刷新\n\nCUSTOM-NEW-BODY\n"),
		}); err != nil {
			t.Fatalf("update custom skill: %v", err)
		}
		text := deliverNext(t, env, leaderID, roomID, "custom body", 1)
		block := instructionRefreshBlockOf(text)
		if !strings.Contains(block, "CUSTOM-NEW-BODY") || strings.Contains(block, "CUSTOM-OLD-BODY") {
			t.Fatalf("custom skill body refresh = \n%s", block)
		}
		assertNoRestart(t, env, leaderID, spawns, stops)
	})

	t.Run("agent selection and persona", func(t *testing.T) {
		env, leaderID, roomID := setup(t, []string{"write-frame"})
		ctx := context.Background()
		spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
		if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["advance-issue"],"prompt":"PERSONA-REFRESH-MARKER"}`)); err != nil {
			t.Fatalf("update selection+persona: %v", err)
		}
		assertNoRestart(t, env, leaderID, spawns, stops)
		text := deliverNext(t, env, leaderID, roomID, "selection persona", 1)
		block := instructionRefreshBlockOf(text)
		for _, want := range []string{"PERSONA-REFRESH-MARKER", "- id: advance-issue"} {
			if !strings.Contains(block, want) {
				t.Fatalf("selection/persona refresh missing %q:\n%s", want, block)
			}
		}
		if strings.Contains(block, "- id: write-frame") {
			t.Fatalf("old selection still in refresh:\n%s", block)
		}
		assertNoRestart(t, env, leaderID, spawns, stops)
	})
}

func TestInstructionRefreshRoleIsolationAndCoS(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
	ctx := context.Background()
	// Leader with default Leader skills (no Boss text): refresh block must not
	// contain Boss/boss/Secretary.
	leaderID, _, leaderRoom := env.createLeader("隔离负责人")
	startAgentForTest(t, env, leaderID)
	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-leader-iso")
	spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
	updatePlatformSkillForTest(t, env, "write-frame", SkillPatchInput{Body: stringPtrTest("# 写 Frame\n\nISO-LEADER-NEW-BODY\n")})
	if _, err := env.bossText(leaderRoom, "leader next", ""); err != nil {
		t.Fatalf("boss text leader: %v", err)
	}
	sends := waitSendCountForTest(t, env, leaderID, 1)
	leaderBlock := instructionRefreshBlockOf(sends[0].text)
	if !strings.Contains(leaderBlock, "ISO-LEADER-NEW-BODY") {
		t.Fatalf("leader refresh missing updated skill:\n%s", leaderBlock)
	}
	for _, forbidden := range []string{"Boss", "boss", "Secretary"} {
		if strings.Contains(leaderBlock, forbidden) {
			t.Fatalf("leader refresh block leaked %q:\n%s", forbidden, leaderBlock)
		}
	}
	if spawnCountForTest(env, leaderID) != spawns || env.rt.stopsFor(leaderID) != stops {
		t.Fatalf("leader restarted on skill update")
	}

	// Niuma default skill update: refresh must not leak Boss either.
	niumaID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "隔离开发"})
	startAgentForTest(t, env, niumaID)
	setAgentStatusSessionForTest(t, env, niumaID, shared.AgentIdle, "sess-niuma-iso")
	niumaSpawns, niumaStops := spawnCountForTest(env, niumaID), env.rt.stopsFor(niumaID)
	updatePlatformSkillForTest(t, env, "do-task", SkillPatchInput{Body: stringPtrTest("# 做 task\n\nISO-NIUMA-NEW-BODY\n")})
	if ok := deliverSystemDirectForTest(t, env.app, niumaID, "niuma next"); !ok {
		t.Fatalf("niuma system delivery failed")
	}
	niumaSends := env.rt.sendsFor(niumaID)
	if len(niumaSends) == 0 {
		t.Fatalf("niuma got no delivery")
	}
	niumaBlock := instructionRefreshBlockOf(niumaSends[len(niumaSends)-1].text)
	if !strings.Contains(niumaBlock, "ISO-NIUMA-NEW-BODY") {
		t.Fatalf("niuma refresh missing skill:\n%s", niumaBlock)
	}
	for _, forbidden := range []string{"Boss", "boss", "Secretary"} {
		if strings.Contains(niumaBlock, forbidden) {
			t.Fatalf("niuma refresh block leaked %q:\n%s", forbidden, niumaBlock)
		}
	}
	if spawnCountForTest(env, niumaID) != niumaSpawns || env.rt.stopsFor(niumaID) != niumaStops {
		t.Fatalf("niuma restarted on skill update")
	}

	// CoS role default skill update uses the normal CoS refresh (its role
	// prompt legitimately mentions Boss).
	secID, bossRoom := env.seedCoS()
	startAgentForTest(t, env, secID)
	setAgentStatusSessionForTest(t, env, secID, shared.AgentIdle, "sess-cos-iso")
	cosSpawns, cosStops := spawnCountForTest(env, secID), env.rt.stopsFor(secID)
	updatePlatformSkillForTest(t, env, "chat-requirements", SkillPatchInput{Body: stringPtrTest("# 聊需求\n\nISO-COS-NEW-BODY\n")})
	// Replace CoS's seed selection with a selected default that includes the
	// updated skill (seedCoS selects talk-to-leaders by default); set chat-requirements.
	if _, err := env.app.UpdateAgentConfig(ctx, secID, []byte(`{"skills":["chat-requirements"]}`)); err != nil {
		t.Fatalf("assign cos skill: %v", err)
	}
	if _, err := env.bossText(bossRoom, "cos next", ""); err != nil {
		t.Fatalf("boss text cos: %v", err)
	}
	// The CoS is a notice-push candidate for every leader/office room, so an
	// idle notice check can land a first send without the refresh (it runs
	// before the skill/config update settles under load). Wait for the send
	// that actually carries a refreshed instruction block.
	var cosBlock string
	waitUntil(t, "CoS refresh block delivered", func() bool {
		for _, send := range env.rt.sendsFor(secID) {
			if block := instructionRefreshBlockOf(send.text); block != "" {
				cosBlock = block
				return true
			}
		}
		return false
	})
	if !strings.Contains(cosBlock, "ISO-COS-NEW-BODY") || !strings.Contains(cosBlock, "Boss") {
		t.Fatalf("CoS refresh block missing skill or role context:\n%s", cosBlock)
	}
	if spawnCountForTest(env, secID) != cosSpawns || env.rt.stopsFor(secID) != cosStops {
		t.Fatalf("cos restarted on skill update")
	}
}

func TestInstructionRefreshRetryReplayAndRestart(t *testing.T) {
	newStaleLeader := func(t *testing.T) (*appEnv, string, string, int, int) {
		t.Helper()
		env := newAppEnvOpts(t, func(d *Deps) {
			d.DeliveryWindow = 20 * time.Millisecond
			d.DeliveryRetryMax = 1
			d.DeliveryPendingRetryBase = time.Hour
			d.DeliveryPendingRetryMax = time.Hour
		})
		ctx := context.Background()
		leaderID, _, roomID := env.createLeader("重放负责人")
		if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["write-frame"]}`)); err != nil {
			t.Fatalf("assign write-frame: %v", err)
		}
		startAgentForTest(t, env, leaderID)
		setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-replay")
		spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
		updatePlatformSkillForTest(t, env, "write-frame", SkillPatchInput{Body: stringPtrTest("# 写 Frame\n\nREPLAY-NEW-BODY\n")})
		return env, leaderID, roomID, spawns, stops
	}
	pendingRowsFor := func(t *testing.T, env *appEnv, agentID string) []shared.Delivery {
		t.Helper()
		rows, err := env.store.ListDeliveriesForReplay(context.Background(), agentID, nil)
		if err != nil {
			t.Fatalf("list replay rows: %v", err)
		}
		return rows
	}
	currentDigestFor := func(t *testing.T, env *appEnv, agentID string) string {
		t.Helper()
		ag := env.agent(agentID)
		refresh, err := env.app.instructionRefreshForAgent(context.Background(), ag)
		if err != nil {
			t.Fatalf("instruction refresh for %s: %v", agentID, err)
		}
		return refresh.Digest
	}

	t.Run("normal transport failure retry retains refresh and records once", func(t *testing.T) {
		env, leaderID, roomID, _, _ := newStaleLeader(t)
		ctx := context.Background()
		digest := currentDigestFor(t, env, leaderID)
		env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
		if _, err := env.bossText(roomID, "retry me", ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
		var row shared.Delivery
		waitUntil(t, "pending delivery after transport failure", func() bool {
			rows := pendingRowsFor(t, env, leaderID)
			if len(rows) == 1 && rows[0].Attempts >= 1 {
				row = rows[0]
				return true
			}
			return false
		})
		if env.app.instructionVersionRecorded(leaderID, digest) {
			t.Fatalf("failed transport attempt recorded delivered instruction version")
		}
		calls := env.rt.sendCallsFor(leaderID)
		if len(calls) == 0 || !strings.Contains(calls[0].text, "REPLAY-NEW-BODY") || instructionRefreshMarkerCount(calls[0].text) != 1 {
			t.Fatalf("failed attempt text missing refresh:\n%+v", calls)
		}
		if len(env.rt.sendsFor(leaderID)) != 0 {
			t.Fatalf("failed attempt recorded as successful send")
		}

		env.rt.setSendErr(nil)
		env.app.replayAgentDeliveries(ctx, leaderID, 0)
		sends := env.rt.sendsFor(leaderID)
		if len(sends) != 1 || !strings.Contains(sends[0].text, "REPLAY-NEW-BODY") ||
			instructionRefreshMarkerCount(sends[0].text) != 1 {
			t.Fatalf("hello replay sends = %+v, want one refreshed envelope", sends)
		}
		if !env.app.instructionVersionRecorded(leaderID, digest) {
			t.Fatalf("successful retry did not record delivered instruction version")
		}
		if got, found, err := env.store.GetDelivery(ctx, row.ID); err != nil || !found || got.Status != shared.DeliveryApplied {
			t.Fatalf("replayed row = %+v found=%v err=%v, want applied", got, found, err)
		}
		// Next unchanged delivery has no refresh block.
		env.waitCaughtUp(leaderID, roomID)
		if _, err := env.bossText(roomID, "after retry", ""); err != nil {
			t.Fatalf("boss text after retry: %v", err)
		}
		sends = waitSendCountForTest(t, env, leaderID, 2)
		if strings.Contains(sends[1].text, instructionRefreshMarker) {
			t.Fatalf("post-success delivery re-appended refresh:\n%s", sends[1].text)
		}
	})

	t.Run("consecutive pending rows do not duplicate refresh on replay", func(t *testing.T) {
		env, leaderID, roomID, _, _ := newStaleLeader(t)
		ctx := context.Background()
		env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
		if _, err := env.bossText(roomID, "first pending", ""); err != nil {
			t.Fatalf("boss text 1: %v", err)
		}
		waitUntil(t, "first pending row attempted", func() bool {
			rows := pendingRowsFor(t, env, leaderID)
			return len(rows) == 1 && rows[0].Attempts >= 1
		})
		if _, err := env.bossText(roomID, "second pending", ""); err != nil {
			t.Fatalf("boss text 2: %v", err)
		}
		waitUntil(t, "two pending rows", func() bool {
			return len(pendingRowsFor(t, env, leaderID)) == 2
		})
		env.rt.setSendErr(nil)
		env.app.replayAgentDeliveries(ctx, leaderID, 0)
		sends := env.rt.sendsFor(leaderID)
		if len(sends) != 2 {
			t.Fatalf("replayed sends = %d, want 2", len(sends))
		}
		if instructionRefreshMarkerCount(sends[0].text) != 1 || !strings.Contains(sends[0].text, "REPLAY-NEW-BODY") {
			t.Fatalf("first replayed row missing refresh:\n%s", sends[0].text)
		}
		if strings.Contains(sends[1].text, instructionRefreshMarker) {
			t.Fatalf("second replayed row duplicated refresh:\n%s", sends[1].text)
		}
	})

	t.Run("ack-lost settle does not fabricate record and next delivery safely resends once", func(t *testing.T) {
		env, leaderID, roomID, _, _ := newStaleLeader(t)
		ctx := context.Background()
		digest := currentDigestFor(t, env, leaderID)
		env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
		if _, err := env.bossText(roomID, "ack lost original", ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
		var row shared.Delivery
		waitUntil(t, "pending attempt for settle", func() bool {
			rows := pendingRowsFor(t, env, leaderID)
			if len(rows) == 1 && rows[0].Attempts >= 1 {
				row = rows[0]
				return true
			}
			return false
		})
		env.rt.setSendErr(nil)
		unlock := env.app.lockAgentDelivery(leaderID)
		outcome := env.app.processReplayRowLocked(ctx, row, row.Seq)
		unlock()
		if outcome != replayApplied {
			t.Fatalf("settle outcome = %v, want replayApplied", outcome)
		}
		if env.app.instructionVersionRecorded(leaderID, digest) {
			t.Fatalf("settleAppliedDelivery fabricated delivered instruction version")
		}
		if got := len(env.rt.sendsFor(leaderID)); got != 0 {
			t.Fatalf("settle sent %d deliveries, want 0", got)
		}
		// The next delivery may safely resend the refresh once, then stop.
		if _, err := env.bossText(roomID, "after settle", ""); err != nil {
			t.Fatalf("boss text after settle: %v", err)
		}
		sends := waitSendCountForTest(t, env, leaderID, 1)
		if instructionRefreshMarkerCount(sends[0].text) != 1 || !strings.Contains(sends[0].text, "REPLAY-NEW-BODY") {
			t.Fatalf("post-settle delivery missing safe refresh resend:\n%s", sends[0].text)
		}
		if !env.app.instructionVersionRecorded(leaderID, digest) {
			t.Fatalf("post-settle successful delivery did not record version")
		}
		env.waitCaughtUp(leaderID, roomID)
		if _, err := env.bossText(roomID, "after settle again", ""); err != nil {
			t.Fatalf("boss text after settle 2: %v", err)
		}
		sends = waitSendCountForTest(t, env, leaderID, 2)
		if strings.Contains(sends[1].text, instructionRefreshMarker) {
			t.Fatalf("delivery after settle resend repeated refresh:\n%s", sends[1].text)
		}
	})

	t.Run("hub restart allows at most one safe refresh resend", func(t *testing.T) {
		env, leaderID, roomID, _, _ := newStaleLeader(t)
		// Deliver once on the original App and record the version.
		if _, err := env.bossText(roomID, "before restart", ""); err != nil {
			t.Fatalf("boss text before restart: %v", err)
		}
		sends := waitSendCountForTest(t, env, leaderID, 1)
		if instructionRefreshMarkerCount(sends[0].text) != 1 {
			t.Fatalf("pre-restart refresh missing")
		}
		env.waitCaughtUp(leaderID, roomID)
		baseSends := len(env.rt.sendsFor(leaderID))

		// A fresh App over the same store has an empty in-memory version map
		// (Hub restart): the next real delivery carries refresh once, then not.
		app2 := New(Deps{
			Store: env.store, Runtime: env.rt, DataDir: env.dir, Version: "test",
			MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: 20 * time.Millisecond,
			Knowledge: env.app.knowledge, Boards: env.app.boards, MCPQPS: 100000,
		})
		if ok := deliverSystemDirectForTest(t, app2, leaderID, "after restart 1"); !ok {
			t.Fatalf("app2 first system delivery failed")
		}
		if ok := deliverSystemDirectForTest(t, app2, leaderID, "after restart 2"); !ok {
			t.Fatalf("app2 second system delivery failed")
		}
		sends = env.rt.sendsFor(leaderID)
		if len(sends) != baseSends+2 {
			t.Fatalf("app2 sends = %d, want %d", len(sends), baseSends+2)
		}
		if instructionRefreshMarkerCount(sends[baseSends].text) != 1 || !strings.Contains(sends[baseSends].text, "REPLAY-NEW-BODY") {
			t.Fatalf("first delivery after restart missing one refresh:\n%s", sends[baseSends].text)
		}
		if strings.Contains(sends[baseSends+1].text, instructionRefreshMarker) {
			t.Fatalf("second delivery after restart repeated refresh:\n%s", sends[baseSends+1].text)
		}
	})

	t.Run("failed Start does not seed; successful Start seeds first message", func(t *testing.T) {
		env := newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = 20 * time.Millisecond })
		ctx := context.Background()
		leaderID, _, roomID := env.createLeader("启动种子负责人")
		env.rt.setSpawnErr(leaderID, errors.New("spawn boom"))
		if _, err := env.app.StartAgent(ctx, leaderID); err == nil {
			t.Fatalf("StartAgent with failing spawn unexpectedly succeeded")
		}
		if got := env.app.deliveredInstructionVersion(leaderID); got != "" {
			t.Fatalf("failed Start seeded instruction version %q", got)
		}
		env.rt.setSpawnErr(leaderID, nil)
		startAgentForTest(t, env, leaderID)
		spec := latestSpecForTest(t, env, leaderID)
		if spec.InstructionDigest == "" {
			t.Fatalf("successful Start spec missing InstructionDigest")
		}
		if got := env.app.deliveredInstructionVersion(leaderID); got != spec.InstructionDigest {
			t.Fatalf("Start seed digest = %q, want spec digest %q", got, spec.InstructionDigest)
		}
		if _, err := env.bossText(roomID, "first after start", ""); err != nil {
			t.Fatalf("boss text: %v", err)
		}
		sends := waitSendCountForTest(t, env, leaderID, 1)
		if strings.Contains(sends[0].text, instructionRefreshMarker) {
			t.Fatalf("first delivery after successful Start repeated instructions:\n%s", sends[0].text)
		}
	})
}

func waitIdleNoticeCheckDrainedForTest(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	waitUntil(t, "initial idle notice check drained", func() bool {
		env.app.dispatcher.mu.Lock()
		n := len(env.app.dispatcher.batches)
		env.app.dispatcher.mu.Unlock()
		if n != 0 {
			return false
		}
		rows, err := env.store.ListDeliveriesForReplay(context.Background(), agentID, nil)
		return err == nil && len(rows) == 0
	})
	time.Sleep(50 * time.Millisecond)
}

func TestInstructionRefreshSystemAndNoticeDelivery(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("通知负责人")
	secID, _ := env.seedCoS()
	startAgentForTest(t, env, secID)
	waitIdleNoticeCheckDrainedForTest(t, env, secID)
	setAgentStatusSessionForTest(t, env, secID, shared.AgentIdle, "sess-notice")
	spawns, stops := spawnCountForTest(env, secID), env.rt.stopsFor(secID)
	updatePlatformSkillForTest(t, env, "talk-to-leaders", SkillPatchInput{Body: stringPtrTest("# 和 Leader 沟通\n\nNOTICE-NEW-BODY\n")})
	if got := spawnCountForTest(env, secID); got != spawns {
		t.Fatalf("notice refresh restarted cos")
	}
	if got := env.rt.stopsFor(secID); got != stops {
		t.Fatalf("notice refresh stopped cos")
	}

	// Raw system reminder delivery carries refresh until recorded.
	if ok := deliverSystemDirectForTest(t, env.app, secID, "system reminder"); !ok {
		t.Fatalf("raw system delivery failed")
	}
	sends := env.rt.sendsFor(secID)
	if len(sends) != 1 || instructionRefreshMarkerCount(sends[0].text) != 1 || !strings.Contains(sends[0].text, "NOTICE-NEW-BODY") {
		t.Fatalf("system delivery missing refresh:\n%+v", sends)
	}
	if ok := deliverSystemDirectForTest(t, env.app, secID, "system reminder 2"); !ok {
		t.Fatalf("second system delivery failed")
	}
	sends = env.rt.sendsFor(secID)
	if len(sends) != 2 || strings.Contains(sends[1].text, instructionRefreshMarker) {
		t.Fatalf("second system delivery repeated refresh:\n%+v", sends)
	}

	// Fresh stale version, then a snapshot-backed notice row: first transport
	// failure persists the refreshed snapshot text; replay strips/recomputes
	// it, preserves side effects, and records only on send success.
	updatePlatformSkillForTest(t, env, "talk-to-leaders", SkillPatchInput{Body: stringPtrTest("# 和 Leader 沟通\n\nNOTICE-REPLAY-BODY\n")})
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_refresh_replay", "system waiting", "room waiting")
	env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env.app.dispatcher.enqueueNotices(secID)
	row := t3bAppWaitPendingSystemRow(t, env, secID)
	baseBefore := len(env.rt.sendsFor(secID))
	if !strings.Contains(row.NoticeSnapshot, instructionRefreshMarker) || !strings.Contains(row.NoticeSnapshot, "NOTICE-REPLAY-BODY") {
		t.Fatalf("pending notice snapshot missing refreshed text: %s", row.NoticeSnapshot)
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 1 {
		t.Fatalf("notice side effects applied on failure: pending=%d err=%v", len(pending), err)
	}
	env.rt.setSendErr(nil)
	unlock := env.app.lockAgentDelivery(secID)
	remaining := env.app.replayPendingForAgentLocked(ctx, secID)
	unlock()
	if remaining {
		t.Fatalf("notice replay still pending")
	}
	sends = env.rt.sendsFor(secID)
	if len(sends) != baseBefore+1 {
		t.Fatalf("notice replay sends = %d, want %d", len(sends)-baseBefore, 1)
	}
	replayed := sends[len(sends)-1].text
	if !strings.HasPrefix(replayed, "unread - 1\n- 通知负责人 (1): room wait…\nsystem - 1\n- system waiting") {
		t.Fatalf("replayed notice base text changed: %q", replayed)
	}
	if instructionRefreshMarkerCount(replayed) != 1 || !strings.Contains(replayed, "NOTICE-REPLAY-BODY") {
		t.Fatalf("replayed notice missing refresh:\n%s", replayed)
	}
	if pending, err := env.store.PendingNotices(ctx, secID); err != nil || len(pending) != 0 {
		t.Fatalf("notice side effects not applied after replay: pending=%d err=%v", len(pending), err)
	}
	if cur, _ := env.store.CursorGet(ctx, secID, noticeScope(roomID)); cur != 1 {
		t.Fatalf("notified seq after replay = %d, want 1", cur)
	}
	if got, found, err := env.store.GetDelivery(ctx, row.ID); err != nil || !found || got.Status != shared.DeliveryApplied {
		t.Fatalf("notice row after replay = %+v found=%v err=%v", got, found, err)
	}
	// A subsequent notice with no instruction change must not repeat refresh.
	// (A new unread message advances the notice state.)
	msg := shared.Message{
		ID: "msg_refresh_second", RoomID: roomID, Seq: 2, AuthorID: leaderID, AuthorKind: shared.AuthorLeader,
		Content: shared.TextContent("next room"), Kind: shared.MessageText,
		Mentions: json.RawMessage("[]"), Data: json.RawMessage("{}"), CreatedAt: nowString(),
	}
	if err := env.store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("insert second message: %v", err)
	}
	payload, _ := json.Marshal(map[string]any{"message": "system second"})
	if err := env.store.InsertNotice(ctx, shared.Notice{
		ID: "not_refresh_second", AgentID: secID, Kind: "delivery.failed", Payload: payload,
		Status: shared.NoticePending, CreatedAt: nowString(),
	}); err != nil {
		t.Fatalf("insert second notice: %v", err)
	}
	env.app.dispatcher.enqueueNotices(secID)
	waitUntil(t, "second notice push", func() bool {
		return len(env.rt.sendsFor(secID)) >= baseBefore+2
	})
	sends = env.rt.sendsFor(secID)
	if strings.Contains(sends[len(sends)-1].text, instructionRefreshMarker) {
		t.Fatalf("unchanged notice delivery repeated refresh:\n%s", sends[len(sends)-1].text)
	}
}

func TestInstructionRefreshNoticeReplayStripsStaleBlockAndSatisfiedDoesNotRecord(t *testing.T) {
	env := t3bNewNoticeDeliveryEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("通知重放负责人")
	secID, _ := env.seedCoS()
	startAgentForTest(t, env, secID)
	waitIdleNoticeCheckDrainedForTest(t, env, secID)
	setAgentStatusSessionForTest(t, env, secID, shared.AgentIdle, "sess-notice-replay")
	// Make the initial snapshot text/persisted row carry an old refresh block.
	updatePlatformSkillForTest(t, env, "talk-to-leaders", SkillPatchInput{Body: stringPtrTest("# 和 Leader 沟通\n\nOLD-BLOCK-BODY\n")})
	t3bAppSeedNoticeUnread(t, env, leaderID, roomID, secID, "not_stale_block", "system waiting", "room waiting")
	oldRefresh := instructionRefreshOf(func() agents.Effective {
		ag := env.agent(secID)
		eff, _, _, err := env.app.effectiveConfigFor(ctx, ag)
		if err != nil {
			t.Fatalf("effectiveConfigFor: %v", err)
		}
		return eff
	}())
	env.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env.app.dispatcher.enqueueNotices(secID)
	row := t3bAppWaitPendingSystemRow(t, env, secID)
	// Simulate a persisted older-version refresh block in the row snapshot
	// (as if the skill changed again before replay).
	snap, ok := parseNoticeSnapshot(row.NoticeSnapshot)
	if !ok {
		t.Fatalf("pending row snapshot invalid: %s", row.NoticeSnapshot)
	}
	snap.Text = appendInstructionRefresh(stripInstructionRefresh(snap.Text), oldRefresh)
	rawSnapshot := encodeNoticeSnapshot(snap)
	if _, err := env.db.Exec(`UPDATE deliveries SET notice_snapshot = ? WHERE id = ?`, rawSnapshot, row.ID); err != nil {
		t.Fatalf("update row snapshot: %v", err)
	}
	// Version changed again meanwhile.
	updatePlatformSkillForTest(t, env, "talk-to-leaders", SkillPatchInput{Body: stringPtrTest("# 和 Leader 沟通\n\nNEWER-BLOCK-BODY\n")})
	env.rt.setSendErr(nil)
	unlock := env.app.lockAgentDelivery(secID)
	remaining := env.app.replayPendingForAgentLocked(ctx, secID)
	unlock()
	if remaining {
		t.Fatalf("replay still pending after stale block refresh")
	}
	sends := env.rt.sendsFor(secID)
	if len(sends) != 1 {
		t.Fatalf("replay sends = %d, want 1", len(sends))
	}
	text := sends[0].text
	if instructionRefreshMarkerCount(text) != 1 || !strings.Contains(text, "NEWER-BLOCK-BODY") || strings.Contains(text, "OLD-BLOCK-BODY") {
		t.Fatalf("replay did not strip/recompute stale refresh:\n%s", text)
	}

	// noticeSnapshotSatisfied skip must not record the current version.
	env2 := t3bNewNoticeDeliveryEnv(t)
	leader2, _, room2 := env2.createLeader("满足负责人")
	sec2, _ := env2.seedCoS()
	startAgentForTest(t, env2, sec2)
	waitIdleNoticeCheckDrainedForTest(t, env2, sec2)
	setAgentStatusSessionForTest(t, env2, sec2, shared.AgentIdle, "sess-satisfied")
	updatePlatformSkillForTest(t, env2, "talk-to-leaders", SkillPatchInput{Body: stringPtrTest("# 和 Leader 沟通\n\nSATISFIED-BODY\n")})
	ag2 := env2.agent(sec2)
	eff2, _, _, derr := env2.app.effectiveConfigFor(ctx, ag2)
	if derr != nil {
		t.Fatalf("effectiveConfigFor 2: %v", derr)
	}
	digest2 := instructionRefreshOf(eff2).Digest
	t3bAppSeedNoticeUnread(t, env2, leader2, room2, sec2, "not_satisfied", "system waiting", "room waiting")
	env2.rt.setSendErr(shared.NewError(shared.CodeNodeOffline, "offline"))
	env2.app.dispatcher.enqueueNotices(sec2)
	pending := t3bAppWaitPendingSystemRow(t, env2, sec2)
	// Mark snapshot side effects already satisfied (as if notice_list pulled them).
	snap2, oksnap := parseNoticeSnapshot(pending.NoticeSnapshot)
	if !oksnap {
		t.Fatalf("pending notice snapshot invalid")
	}
	env2.rt.setSendErr(nil)
	unlock2 := env2.app.lockAgentDelivery(sec2)
	if err := env2.app.applyNoticeSnapshot(ctx, sec2, snap2); err != nil {
		unlock2()
		t.Fatalf("apply notice snapshot: %v", err)
	}
	outcome := env2.app.processReplayRowLocked(ctx, pending, 0)
	unlock2()
	if outcome != replayApplied {
		t.Fatalf("satisfied notice outcome = %v, want replayApplied", outcome)
	}
	if env2.rt.sendsFor(sec2) != nil && len(env2.rt.sendsFor(sec2)) != 0 {
		t.Fatalf("satisfied notice sent duplicate: %+v", env2.rt.sendsFor(sec2))
	}
	if env2.app.instructionVersionRecorded(sec2, digest2) {
		t.Fatalf("noticeSnapshotSatisfied skip recorded instruction version")
	}
}

func TestInstructionRefreshSameBatchSystemAndMessageNoDuplicate(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 250 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("同批负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["write-frame"]}`)); err != nil {
		t.Fatalf("assign write-frame: %v", err)
	}
	startAgentForTest(t, env, leaderID)
	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-batch")
	spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)
	updatePlatformSkillForTest(t, env, "write-frame", SkillPatchInput{Body: stringPtrTest("# 写 Frame\n\nBATCH-NEW-BODY\n")})

	// Queue a system reminder + room message into the same coalescing window:
	// only the first real delivery may carry the refresh block.
	env.app.dispatcher.enqueueSystem(leaderID, "batch system note")
	if _, err := env.bossText(roomID, "batch room message", ""); err != nil {
		t.Fatalf("boss text: %v", err)
	}
	sends := waitSendCountForTest(t, env, leaderID, 2)
	totalMarkers := 0
	sawSystem, sawRoom := false, false
	for _, s := range sends {
		n := instructionRefreshMarkerCount(s.text)
		totalMarkers += n
		if n > 1 {
			t.Fatalf("delivery contains %d refresh blocks:\n%s", n, s.text)
		}
		if strings.Contains(s.text, "batch system note") {
			sawSystem = true
			if n != 1 || !strings.Contains(s.text, "BATCH-NEW-BODY") {
				t.Fatalf("system delivery in same batch missing refresh:\n%s", s.text)
			}
		}
		if strings.Contains(s.text, "batch room message") {
			sawRoom = true
			if n != 0 {
				t.Fatalf("room delivery repeated refresh in same batch:\n%s", s.text)
			}
		}
	}
	if !sawSystem || !sawRoom || totalMarkers != 1 {
		t.Fatalf("same-batch sends sawSystem=%v sawRoom=%v markers=%d, want one total refresh:\n%+v", sawSystem, sawRoom, totalMarkers, sends)
	}
	if spawnCountForTest(env, leaderID) != spawns || env.rt.stopsFor(leaderID) != stops {
		t.Fatalf("same-batch refresh restarted agent")
	}
}

func TestInstructionRefreshConcurrentSkillUpdateAndDeliveryRace(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.DeliveryWindow = 20 * time.Millisecond
		d.DeliveryRetryMax = 1
		d.DeliveryPendingRetryBase = time.Hour
		d.DeliveryPendingRetryMax = time.Hour
	})
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("并发负责人")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"skills":["write-frame"]}`)); err != nil {
		t.Fatalf("assign write-frame: %v", err)
	}
	startAgentForTest(t, env, leaderID)
	setAgentStatusSessionForTest(t, env, leaderID, shared.AgentIdle, "sess-race")
	spawns, stops := spawnCountForTest(env, leaderID), env.rt.stopsFor(leaderID)

	errCh := make(chan error, 64)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 6; i++ {
			body := fmt.Sprintf("# 写 Frame\n\nCONCURRENT-UPDATE-BODY-%d\n", i)
			if _, err := env.app.UpdateRepoSkill(ctx, "boss", "boss", "write-frame", SkillPatchInput{Body: &body}); err != nil {
				errCh <- fmt.Errorf("update %d: %w", i, err)
				return
			}
		}
	}()
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for j := 0; j < 3; j++ {
				if !deliverSystemDirectForTest(t, env.app, leaderID, fmt.Sprintf("concurrent refresh %d-%d", g, j)) {
					errCh <- fmt.Errorf("delivery %d-%d failed", g, j)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent update/delivery: %v", err)
	}

	sends := env.rt.sendsFor(leaderID)
	if len(sends) != 12 {
		t.Fatalf("concurrent deliveries = %d, want 12", len(sends))
	}
	for i, s := range sends {
		if n := instructionRefreshMarkerCount(s.text); n > 1 {
			t.Fatalf("send %d contains %d refresh blocks:\n%s", i, n, s.text)
		}
	}
	if got := spawnCountForTest(env, leaderID); got != spawns {
		t.Fatalf("concurrent refresh respawned agent: %d -> %d", spawns, got)
	}
	if got := env.rt.stopsFor(leaderID); got != stops {
		t.Fatalf("concurrent refresh stopped agent: %d -> %d", stops, got)
	}
	if got := env.agent(leaderID).Status; got != shared.AgentIdle {
		t.Fatalf("status after concurrent refresh = %s, want idle", got)
	}
	if got := env.agent(leaderID).SessionID; got != "sess-race" {
		t.Fatalf("session after concurrent refresh = %q, want sess-race", got)
	}
}
