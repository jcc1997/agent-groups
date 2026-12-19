package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// TestPromptPreviewV8LeaderAndSecretary covers the prompt-v8 version bump and
// the new fixed-workflow / skill guidance through the real prompt-preview
// surface (the same assembly as buildAgentSpec): a prompt-mode leader gets six
// folded skills including managing-up, and the secretary's managing-up +
// fixed workflow cover reply-first, room members and requirement_owner.
func TestPromptPreviewV8LeaderAndSecretary(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Preview V8 Leader", Runtime: shared.RuntimeFake, Prompt: "V8-PERSONA",
	})
	if err != nil {
		t.Fatalf("create prompt-mode leader: %v", err)
	}
	preview, err := env.app.PromptPreview(ctx, leader.Agent.ID)
	if err != nil {
		t.Fatalf("PromptPreview(leader): %v", err)
	}
	if preview.PromptVersion != "prompt-v8" || agents.PromptVersion != "prompt-v8" {
		t.Fatalf("leader promptVersion = %q, want prompt-v8 (%q)", preview.PromptVersion, agents.PromptVersion)
	}
	if preview.SkillMode != "prompt" || preview.Layers[1].Text != agents.CollaborationWorkflow() || preview.Layers[1].Source != "fixed" {
		t.Fatalf("leader preview layers/skillMode = %q / %+v", preview.SkillMode, preview.Layers[1])
	}
	leaderSkillIDs := strings.Join(preview.SkillIDs, ",")
	for _, id := range []string{"managing-up", "platform-model", "team-delivery", "task-framing"} {
		if !strings.Contains(","+leaderSkillIDs+",", ","+id+",") {
			t.Fatalf("leader default skills %v missing %q", preview.SkillIDs, id)
		}
	}
	leaderWants := []string{
		"Reply first, then work — for leaders and niuma alike.",
		"as soon as possible first send a short visible `room_say` reply in the current room",
		"a receipt, your own-words restatement of the goal or question",
		"working/thinking indicator",
		"by default a Rollup is **task-by-task status**",
		"`room_members`",
		"`currentRoomMembers`",
		"`requirement_owner`",
		"`requirement_update` cannot change the owner",
		"When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.",
		"Restate in your own words what you think the user's goals are and what problem they're trying to solve.",
		"`/in-your-own-words`",
	}
	for _, want := range leaderWants {
		if !strings.Contains(preview.Text, want) {
			t.Fatalf("leader prompt-preview text missing %q", want)
		}
	}

	// Secretary defaults to managing-up only; the fixed workflow supplies the
	// reply-first / room / owner rules she shares with every role.
	sec, err := env.app.CreateSecretary(ctx, CreateSecretaryInput{Name: "Old Humpy V8", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create secretary: %v", err)
	}
	secPreview, err := env.app.PromptPreview(ctx, sec.Agent.ID)
	if err != nil {
		t.Fatalf("PromptPreview(secretary): %v", err)
	}
	if secPreview.PromptVersion != "prompt-v8" || secPreview.Role != shared.RoleSecretary {
		t.Fatalf("secretary preview header = %q/%q", secPreview.PromptVersion, secPreview.Role)
	}
	if secPreview.SkillMode != "prompt" || len(secPreview.SkillIDs) != 1 || secPreview.SkillIDs[0] != "managing-up" {
		t.Fatalf("secretary skills = %v mode=%q, want [managing-up] prompt", secPreview.SkillIDs, secPreview.SkillMode)
	}
	if secPreview.Layers[1].Text != agents.CollaborationWorkflow() || secPreview.Layers[1].Source != "fixed" {
		t.Fatalf("secretary workflow layer = %+v", secPreview.Layers[1])
	}
	for _, want := range leaderWants {
		if !strings.Contains(secPreview.Text, want) {
			t.Fatalf("secretary prompt-preview text missing %q", want)
		}
	}

	// /meta promptDefaults exposes the v8 fixed layers and version too.
	meta, err := env.app.Meta(ctx)
	if err != nil || meta.PromptDefaults == nil {
		t.Fatalf("Meta promptDefaults: %+v err=%v", meta.PromptDefaults, err)
	}
	pd := meta.PromptDefaults
	if pd.PromptVersion != "prompt-v8" || pd.CollaborationWorkflow != agents.CollaborationWorkflow() {
		t.Fatalf("meta promptDefaults version/workflow = %q/%q", pd.PromptVersion, pd.CollaborationWorkflow)
	}
	for _, want := range []string{"Reply first, then work — for leaders and niuma alike.", "working/thinking indicator", "task-by-task status", "`room_members`", "`requirement_owner`"} {
		if !strings.Contains(pd.CollaborationWorkflow, want) {
			t.Fatalf("meta promptDefaults workflow missing %q", want)
		}
	}
}
