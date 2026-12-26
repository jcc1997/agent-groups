package app

import (
	"context"
	"sort"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

func sortedSkillIDs(ids []string) string {
	out := append([]string{}, ids...)
	sort.Strings(out)
	return strings.Join(out, ",")
}

// TestPromptPreviewV10LeaderAndCoS covers prompt-v10 through the real
// prompt-preview surface (same assembly as buildAgentSpec): fixed common prompt
// → role prompt → persona → skills → hard rules, with prompt-v10 metadata,
// new role default skills (CoS 5 / Leader 3 / Niuma 1), and the final default
// prompt no-Boss boundary for Leader/Niuma.
func TestPromptPreviewV10LeaderAndCoS(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Preview V10 Leader", Runtime: shared.RuntimeFake, Prompt: "V10-PERSONA",
	})
	if err != nil {
		t.Fatalf("create prompt-mode leader: %v", err)
	}
	preview, err := env.app.PromptPreview(ctx, leader.Agent.ID)
	if err != nil {
		t.Fatalf("PromptPreview(leader): %v", err)
	}
	if preview.PromptVersion != "prompt-v10" || agents.PromptVersion != "prompt-v10" {
		t.Fatalf("leader promptVersion = %q, want prompt-v10 (%q)", preview.PromptVersion, agents.PromptVersion)
	}
	if preview.SkillMode != "prompt" || preview.CommonPrompt != agents.CommonPrompt() || preview.RolePrompt != agents.LeaderPrompt() {
		t.Fatalf("leader preview header common/role/skillMode = %q/%q/%q", preview.CommonPrompt, preview.RolePrompt, preview.SkillMode)
	}
	wantKeys := []string{"commonPrompt", "rolePrompt", "persona", "skills", "hardRules"}
	if len(preview.Layers) != len(wantKeys) {
		t.Fatalf("leader preview layers = %d, want %d", len(preview.Layers), len(wantKeys))
	}
	for i, key := range wantKeys {
		if preview.Layers[i].Key != key {
			t.Fatalf("leader layer[%d].key = %q, want %q", i, preview.Layers[i].Key, key)
		}
	}
	if preview.Layers[0].Text != agents.CommonPrompt() || preview.Layers[0].Source != "fixed" || !preview.Layers[0].Included ||
		preview.Layers[1].Text != agents.LeaderPrompt() || preview.Layers[1].Source != "fixed" || !preview.Layers[1].Included ||
		preview.Layers[2].Text != "V10-PERSONA" || !preview.Layers[2].Included ||
		!preview.Layers[3].Included || preview.Layers[3].Source != "prompt" ||
		preview.Layers[4].Text != agents.HardRules() || preview.Layers[4].Source != "fixed" {
		t.Fatalf("leader preview layers = %+v", preview.Layers)
	}
	for _, want := range []string{
		"别人只看得到你在 `room_say` 里说的话",
		"Niuma 找 Leader，Leader 找 CoS，不越级",
		"task-by-task status",
		"acceptance Rollup",
		"合并、发布、删除、花钱之前，先问上一级",
		"你对手上的 issue 负责",
		"Frame 要等 CoS 说可以再派活",
		"不自己新增 issue，值得做的发 Proposal",
		// New Leader default skills folded into the final prompt.
		"### 写 Frame",
		"先写怎样算完成",
		"### 推进 issue",
		"坏了会影响别人的",
		"### 带 Niuma",
		"一个 task 一份 Brief",
	} {
		if !strings.Contains(preview.Text, want) {
			t.Fatalf("leader prompt-preview text missing %q", want)
		}
	}
	if got := sortedSkillIDs(preview.SkillIDs); got != sortedSkillIDs(agents.DefaultLeaderSkillIDs) {
		t.Fatalf("leader default skills = %v, want %v", preview.SkillIDs, agents.DefaultLeaderSkillIDs)
	}
	if got := preview.Layers[3].Text; !strings.Contains(got, "### 写 Frame") || !strings.Contains(got, "### 推进 issue") || !strings.Contains(got, "### 带 Niuma") {
		t.Fatalf("leader skills layer missing new default skill bodies: %q", got)
	}
	// Full final Leader prompt (common + role + persona + 3 new skills + hard
	// rules) must never name Boss/Secretary.
	lowerLeader := strings.ToLower(preview.Text)
	for _, banned := range []string{"boss", "secretary"} {
		if strings.Contains(lowerLeader, banned) {
			t.Fatalf("full default leader prompt must not contain %q:\n%s", banned, preview.Text)
		}
	}

	// Niuma defaults to its single new skill and also never names Boss.
	niumaID, _, _ := env.spawnWorker(leader.Agent.ID, map[string]any{"name": "Preview V10 Niuma", "runtime": shared.RuntimeFake})
	npreview, err := env.app.PromptPreview(ctx, niumaID)
	if err != nil {
		t.Fatalf("PromptPreview(niuma): %v", err)
	}
	if npreview.PromptVersion != "prompt-v10" || npreview.Role != shared.RoleNiuma || npreview.CommonPrompt != agents.CommonPrompt() || npreview.RolePrompt != agents.NiumaPrompt() {
		t.Fatalf("niuma preview header = %q/%q/%q/%q", npreview.PromptVersion, npreview.Role, npreview.CommonPrompt, npreview.RolePrompt)
	}
	if got := sortedSkillIDs(npreview.SkillIDs); got != sortedSkillIDs(agents.DefaultNiumaSkillIDs) || got != "do-task" {
		t.Fatalf("niuma default skills = %v, want [do-task]", npreview.SkillIDs)
	}
	if npreview.SkillMode != "prompt" || npreview.Layers[1].Text != agents.NiumaPrompt() || npreview.Layers[1].Source != "fixed" {
		t.Fatalf("niuma preview role/skills mode = %q/%+v", npreview.SkillMode, npreview.Layers[:2])
	}
	for _, want := range []string{
		"你把一个 task 做完整",
		"按 Brief 做，不改范围",
		"### 做 task",
		"先写没做到和没验证的",
	} {
		if !strings.Contains(npreview.Text, want) {
			t.Fatalf("niuma prompt-preview text missing %q", want)
		}
	}
	lowerNiuma := strings.ToLower(npreview.Text)
	for _, banned := range []string{"boss", "secretary"} {
		if strings.Contains(lowerNiuma, banned) {
			t.Fatalf("full default niuma prompt must not contain %q:\n%s", banned, npreview.Text)
		}
	}
	if strings.Contains(npreview.Text, agents.LeaderPrompt()) || strings.Contains(npreview.Text, "你对手上的 issue 负责") {
		t.Fatalf("niuma prompt must not contain leader role prompt")
	}

	// CoS defaults to the five new CoS skills and gets the CoS role prompt.
	sec, err := env.app.CreateCoS(ctx, CreateCoSInput{Name: "Old Humpy V10", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create cos: %v", err)
	}
	secPreview, err := env.app.PromptPreview(ctx, sec.Agent.ID)
	if err != nil {
		t.Fatalf("PromptPreview(cos): %v", err)
	}
	if secPreview.PromptVersion != "prompt-v10" || secPreview.Role != shared.RoleCoS {
		t.Fatalf("cos preview header = %q/%q", secPreview.PromptVersion, secPreview.Role)
	}
	if secPreview.CommonPrompt != agents.CommonPrompt() || secPreview.RolePrompt != agents.CoSPrompt() {
		t.Fatalf("cos preview common/role mismatch")
	}
	if secPreview.SkillMode != "prompt" {
		t.Fatalf("cos skillMode = %q, want prompt", secPreview.SkillMode)
	}
	if got := sortedSkillIDs(secPreview.SkillIDs); got != sortedSkillIDs(agents.DefaultCoSSkillIDs) || len(secPreview.SkillIDs) != 5 {
		t.Fatalf("cos default skills = %v, want %v", secPreview.SkillIDs, agents.DefaultCoSSkillIDs)
	}
	if secPreview.Layers[0].Text != agents.CommonPrompt() || secPreview.Layers[1].Text != agents.CoSPrompt() ||
		secPreview.Layers[0].Source != "fixed" || secPreview.Layers[1].Source != "fixed" {
		t.Fatalf("cos fixed layers = %+v", secPreview.Layers[:2])
	}
	for _, want := range []string{
		"别人只看得到你在 `room_say` 里说的话",
		"替 Boss 管所有项目",
		"第一次开工要等 Boss 说「开工」",
		"看一遍 `notice_list` 和 `work_overview`",
		"给 Boss 的话先说结论",
		"### 聊需求",
		"能查到的先自己查，不问 Boss",
		"### 立项开工",
		"### 和 Leader 沟通",
		"### 看 Frame 和验收",
		"### 带 Boss 看页面",
	} {
		if !strings.Contains(secPreview.Text, want) {
			t.Fatalf("cos prompt-preview text missing %q", want)
		}
	}
	if !strings.Contains(secPreview.Text, "Boss") {
		t.Fatalf("cos prompt should keep Boss-facing language")
	}
	if strings.Contains(secPreview.Layers[1].Text, "Niuma 找 Leader") || strings.Contains(secPreview.Layers[1].Text, "你对手上的 issue 负责") {
		t.Fatalf("cos role prompt leaked leader/niuma role prompt")
	}
	if strings.Contains(secPreview.Text, "### 写 Frame") || strings.Contains(secPreview.Text, "### 做 task") {
		t.Fatalf("cos prompt leaked leader/niuma default skill")
	}

	// /meta promptDefaults exposes prompt-v10 fixed layers and legacy aliases.
	meta, err := env.app.Meta(ctx)
	if err != nil || meta.PromptDefaults == nil {
		t.Fatalf("Meta promptDefaults: %+v err=%v", meta.PromptDefaults, err)
	}
	pd := meta.PromptDefaults
	if pd.PromptVersion != "prompt-v10" || pd.CommonPrompt != agents.CommonPrompt() ||
		pd.CoSPrompt != agents.CoSPrompt() || pd.LeaderPrompt != agents.LeaderPrompt() || pd.NiumaPrompt != agents.NiumaPrompt() {
		t.Fatalf("meta promptDefaults version/common/roles mismatch: %+v", pd)
	}
	if pd.PlatformIntro != agents.CommonPrompt() || pd.CollaborationWorkflow != agents.CommonPrompt() {
		t.Fatalf("meta legacy prompt aliases must equal CommonPrompt")
	}
	for _, want := range []string{
		"别人只看得到你在 `room_say` 里说的话",
		"task-by-task status",
	} {
		if !strings.Contains(pd.CommonPrompt, want) {
			t.Fatalf("meta promptDefaults commonPrompt missing %q", want)
		}
	}
}
