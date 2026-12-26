package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

func configSkillIDs(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var cfg struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("decode agent config skills: %v", err)
	}
	sort.Strings(cfg.Skills)
	return cfg.Skills
}

// TestRoleDefaultSkillSelections pins the prompt-v10 role defaults at creation:
// new Leader gets 3, new Niuma gets 1 (never inherits the Leader's 3), new CoS
// gets 5; explicit selections replace defaults and stay validated.
func TestRoleDefaultSkillSelections(t *testing.T) {
	ctx := context.Background()
	env := newAppEnv(t)

	// ----- Leader: omitted skills -> 3 defaultSelected (leader) skills -----
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "默认 Leader", Runtime: shared.RuntimeFake,
	})
	if err != nil {
		t.Fatalf("create default leader: %v", err)
	}
	detail, err := env.app.GetAgentDetail(ctx, leader.Agent.ID)
	if err != nil {
		t.Fatalf("leader detail: %v", err)
	}
	sortedLeaderDefaults := append([]string{}, agents.DefaultLeaderSkillIDs...)
	sort.Strings(sortedLeaderDefaults)
	wantLeader := strings.Join(sortedLeaderDefaults, ",")
	if wantLeader != "advance-issue,lead-niuma,write-frame" {
		t.Fatalf("DefaultLeaderSkillIDs = %v, want 3 leader skills", agents.DefaultLeaderSkillIDs)
	}
	if got := strings.Join(configSkillIDs(t, detail.Config), ","); got != wantLeader {
		t.Fatalf("leader default config skills = %v, want %s", configSkillIDs(t, detail.Config), wantLeader)
	}
	if got := strings.Join(appSkillIDs(t, detail.EffectiveConfig), ","); got != wantLeader {
		t.Fatalf("leader default effective skills = %v, want %s", got, wantLeader)
	}
	// Explicit non-empty Leader selection replaces defaults.
	explicitLeader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "显式 Leader", Runtime: shared.RuntimeFake, Skills: []string{"do-task"},
	})
	if err != nil {
		t.Fatalf("create explicit leader: %v", err)
	}
	explicitDetail, err := env.app.GetAgentDetail(ctx, explicitLeader.Agent.ID)
	if err != nil {
		t.Fatalf("explicit leader detail: %v", err)
	}
	if got := strings.Join(configSkillIDs(t, explicitDetail.Config), ","); got != "do-task" {
		t.Fatalf("explicit leader skills = %v, want [do-task]", got)
	}

	// ----- Niuma: omitted skills -> 1 Niuma skill, not Leader inheritance -----
	niumaID, _, _ := env.spawnWorker(leader.Agent.ID, map[string]any{
		"name": "默认 Niuma", "runtime": shared.RuntimeFake,
	})
	ndetail, err := env.app.GetAgentDetail(ctx, niumaID)
	if err != nil {
		t.Fatalf("niuma detail: %v", err)
	}
	if got := strings.Join(configSkillIDs(t, ndetail.Config), ","); got != "do-task" {
		t.Fatalf("niuma default config skills = %v, want [do-task] (no leader inheritance)", got)
	}
	if got := strings.Join(appSkillIDs(t, ndetail.EffectiveConfig), ","); got != "do-task" {
		t.Fatalf("niuma default effective skills = %v, want [do-task]", got)
	}
	// Explicit Niuma selection replaces the default and is validated.
	explicitWorker, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Name: "显式 Niuma", Runtime: shared.RuntimeFake, Skills: []string{"write-frame"},
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create explicit niuma: %v", err)
	}
	if got := strings.Join(configSkillIDs(t, explicitWorker.Config), ","); got != "write-frame" {
		t.Fatalf("explicit niuma config skills = %v, want [write-frame]", got)
	}
	if _, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Name: "坏 Niuma", Runtime: shared.RuntimeFake, Skills: []string{"no-such-skill"},
	}, shared.BossMemberID); err == nil {
		t.Fatalf("niuma unknown skill selection must fail")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("niuma unknown skill error = %v, want BAD_ARG", err)
	}
	// Explicit empty array: Niuma still falls back to its one role default
	// (WorkerCreateInput has no SkillsProvided distinction), whereas Leader
	// explicit [] stays empty (covered by TestLeaderSkillDefaults...).
	emptyWorker, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Name: "空 Niuma", Runtime: shared.RuntimeFake, Skills: []string{},
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create empty-skills niuma: %v", err)
	}
	if got := strings.Join(configSkillIDs(t, emptyWorker.Config), ","); got != "do-task" {
		t.Fatalf("empty-skills niuma config skills = %v, want default [do-task]", got)
	}

	// ----- CoS: omitted skills -> 5 CoS skills; explicit replaces + validates -----
	env2 := newAppEnv(t)
	cos, err := env2.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create default cos: %v", err)
	}
	wantCoS := "chat-requirements,kickoff-project,review-frame,show-boss-page,talk-to-leaders"
	if got := strings.Join((&cos).Skills, ","); got != wantCoS {
		t.Fatalf("cos default skills = %v, want %s", cos.Skills, wantCoS)
	}
	env3 := newAppEnv(t)
	explicitCoS, err := env3.app.CreateCoS(ctx, CreateCoSInput{
		Runtime: shared.RuntimeFake, Skills: []string{"write-frame", "do-task"},
	})
	if err != nil {
		t.Fatalf("create explicit cos: %v", err)
	}
	if got := strings.Join(explicitCoS.Skills, ","); got != "do-task,write-frame" {
		t.Fatalf("explicit cos skills = %v, want [do-task write-frame]", explicitCoS.Skills)
	}
	env4 := newAppEnv(t)
	if _, err := env4.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake, Skills: []string{"no-such"}}); err == nil {
		t.Fatalf("cos unknown skill selection must fail")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("cos unknown skill error = %v, want BAD_ARG", err)
	}
}
