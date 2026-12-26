package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// TestPromptPreviewV10LeaderAndCoS covers prompt-v10 through the real
// prompt-preview surface (same assembly as buildAgentSpec): fixed common prompt
// → role prompt → persona → skills → hard rules, with prompt-v10 metadata and
// layer keys. Old pre-8-T2 skills are still folded here, so the no-Boss
// assertion is scoped to the common+role+persona core until 8-T2 replaces them.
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
		"`room_members`", // pre-8-T2 skill content still folded
	} {
		if !strings.Contains(preview.Text, want) {
			t.Fatalf("leader prompt-preview text missing %q", want)
		}
	}
	// Core (common + role + persona) has no Boss; old skills still mention it
	// until 8-T2 migrates the 7 skill bodies.
	core := agents.CommonPrompt() + "\n\n" + agents.LeaderPrompt() + "\n\n" + "V10-PERSONA"
	if strings.Contains(strings.ToLower(core), "boss") {
		t.Fatalf("leader core prompt (common+role+persona) contains Boss")
	}
	leaderSkillIDs := strings.Join(preview.SkillIDs, ",")
	for _, id := range []string{"managing-up", "platform-model", "team-delivery", "task-framing"} {
		if !strings.Contains(","+leaderSkillIDs+",", ","+id+",") {
			t.Fatalf("leader default skills %v missing %q", preview.SkillIDs, id)
		}
	}

	// CoS defaults to managing-up only and gets the CoS role prompt.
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
	if secPreview.SkillMode != "prompt" || len(secPreview.SkillIDs) != 1 || secPreview.SkillIDs[0] != "managing-up" {
		t.Fatalf("cos skills = %v mode=%q, want [managing-up] prompt", secPreview.SkillIDs, secPreview.SkillMode)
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
	} {
		if !strings.Contains(secPreview.Text, want) {
			t.Fatalf("cos prompt-preview text missing %q", want)
		}
	}
	if strings.Contains(secPreview.Layers[1].Text, "Niuma 找 Leader") || strings.Contains(secPreview.Layers[1].Text, "你对手上的 issue 负责") {
		t.Fatalf("cos role prompt leaked leader/niuma role prompt")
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
