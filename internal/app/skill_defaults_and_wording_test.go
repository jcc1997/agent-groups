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

func disableRepoSkillForTest(t *testing.T, env *appEnv, id string) {
	t.Helper()
	if _, err := env.app.UpdateRepoSkill(context.Background(), "boss", "boss", id, SkillPatchInput{Enabled: boolPtrTest(false)}); err != nil {
		t.Fatalf("disable skill %s: %v", id, err)
	}
}

func sortedDefaultIDs(ids []string) []string {
	out := append([]string{}, ids...)
	sort.Strings(out)
	return out
}

// TestCreateCoSDefaultSkillsTolerateDisabledDefaults pins the CoS default
// selection behavior: omitted/blank skills take the enabled subset of
// agents.DefaultCoSSkillIDs from the repository (missing/disabled defaults are
// skipped, all disabled yields 0 skills), while explicit non-empty selections
// are still strictly validated (disabled/unknown -> BAD_ARG, nothing written).
func TestCreateCoSDefaultSkillsTolerateDisabledDefaults(t *testing.T) {
	ctx := context.Background()

	// One default disabled: creation succeeds, keeping the remaining enabled defaults.
	env := newAppEnv(t)
	disableRepoSkillForTest(t, env, "kickoff-project")
	cos, err := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create cos with one disabled default skill: %v", err)
	}
	wantPartial := "chat-requirements,review-frame,show-boss-page,talk-to-leaders"
	if got := strings.Join(configSkillIDs(t, cos.Config), ","); got != wantPartial {
		t.Fatalf("cos config skills with kickoff-project disabled = %v, want %s", got, wantPartial)
	}
	if got := strings.Join(cos.Skills, ","); got != wantPartial {
		t.Fatalf("cos effective skills with kickoff-project disabled = %v, want %s", got, wantPartial)
	}

	// All defaults disabled: creation still succeeds with 0 skills.
	envAll := newAppEnv(t)
	for _, id := range agents.DefaultCoSSkillIDs {
		disableRepoSkillForTest(t, envAll, id)
	}
	emptyCos, err := envAll.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create cos with all default skills disabled: %v", err)
	}
	if got := configSkillIDs(t, emptyCos.Config); len(got) != 0 {
		t.Fatalf("cos config skills with all defaults disabled = %v, want none", got)
	}
	if got := appSkillIDs(t, emptyCos.EffectiveConfig); len(got) != 0 {
		t.Fatalf("cos effective skills with all defaults disabled = %v, want none", got)
	}

	// Explicit empty / whitespace-only skills stay equivalent to omitted -> defaults.
	envBlank := newAppEnv(t)
	blankCos, err := envBlank.app.CreateCoS(ctx, CreateCoSInput{
		Runtime: shared.RuntimeFake, Skills: []string{"   ", ""},
	})
	if err != nil {
		t.Fatalf("create cos with blank-only skills: %v", err)
	}
	wantDefaults := strings.Join(sortedDefaultIDs(agents.DefaultCoSSkillIDs), ",")
	if got := strings.Join(configSkillIDs(t, blankCos.Config), ","); got != wantDefaults {
		t.Fatalf("cos blank-only skills = %v, want defaults %s", got, wantDefaults)
	}

	// Explicit disabled or unknown ids still fail BAD_ARG and write no cos.
	envExplicit := newAppEnv(t)
	disableRepoSkillForTest(t, envExplicit, "chat-requirements")
	for _, selection := range [][]string{{"chat-requirements"}, {"no-such-skill"}} {
		_, cerr := envExplicit.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake, Skills: selection})
		if cerr == nil {
			t.Fatalf("explicit cos skills %v must fail", selection)
		}
		if se, ok := shared.AsError(cerr); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("explicit cos skills %v error = %v, want BAD_ARG", selection, cerr)
		}
	}
	if _, found, gerr := envExplicit.store.GetAgentByRole(ctx, shared.RoleCoS); gerr != nil || found {
		t.Fatalf("rejected explicit cos selection wrote an agent: found=%v err=%v", found, gerr)
	}
}

// TestCreateNiumaDefaultSkillsTolerateDisabledDoTask mirrors CoS tolerance for
// niuma: an omitted/blank selection takes the enabled subset of
// agents.DefaultNiumaSkillIDs (all disabled -> 0 skills), explicit selections
// (including skills from config JSON) stay strictly validated.
func TestCreateNiumaDefaultSkillsTolerateDisabledDoTask(t *testing.T) {
	ctx := context.Background()

	// do-task disabled: creation succeeds with 0 skills.
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("leader-1")
	disableRepoSkillForTest(t, env, "do-task")
	created, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "空 Niuma", Runtime: shared.RuntimeFake,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma with do-task disabled: %v", err)
	}
	if got := configSkillIDs(t, created.Config); len(got) != 0 {
		t.Fatalf("niuma config skills with do-task disabled = %v, want none", got)
	}
	if got := appSkillIDs(t, created.EffectiveConfig); len(got) != 0 {
		t.Fatalf("niuma effective skills with do-task disabled = %v, want none", got)
	}

	// Whitespace-only skills stay equivalent to omitted -> do-task when enabled.
	envBlank := newAppEnv(t)
	blankLeader, _, _ := envBlank.createLeader("leader-2")
	blankWorker, err := envBlank.app.CreateNiuma(ctx, blankLeader, shared.WorkerCreateInput{
		Name: "空白 Niuma", Runtime: shared.RuntimeFake, Skills: []string{"  "},
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma with blank-only skills: %v", err)
	}
	if got := strings.Join(configSkillIDs(t, blankWorker.Config), ","); got != "do-task" {
		t.Fatalf("niuma blank-only skills = %v, want [do-task]", got)
	}

	// Explicit disabled (direct or via config JSON) and unknown ids fail BAD_ARG
	// and write no niuma.
	envExplicit := newAppEnv(t)
	explicitLeader, _, _ := envExplicit.createLeader("leader-3")
	disableRepoSkillForTest(t, envExplicit, "do-task")
	for _, in := range []shared.WorkerCreateInput{
		{Name: "禁用 Niuma", Runtime: shared.RuntimeFake, Skills: []string{"do-task"}},
		{Name: "配置禁用 Niuma", Runtime: shared.RuntimeFake, Config: json.RawMessage(`{"skills":["do-task"]}`)},
		{Name: "未知 Niuma", Runtime: shared.RuntimeFake, Skills: []string{"no-such-skill"}},
	} {
		if _, cerr := envExplicit.app.CreateNiuma(ctx, explicitLeader, in, shared.BossMemberID); cerr == nil {
			t.Fatalf("explicit niuma %q skills=%v must fail", in.Name, in.Skills)
		} else if se, ok := shared.AsError(cerr); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("explicit niuma %q error = %v, want BAD_ARG", in.Name, cerr)
		}
	}
	children, gerr := envExplicit.store.AgentsByLeader(ctx, explicitLeader)
	if gerr != nil {
		t.Fatalf("list niuma: %v", gerr)
	}
	if len(children) != 0 {
		t.Fatalf("rejected explicit niuma selections wrote rows: %v", children)
	}
}

// TestSkillToolWordingUsesManagementNotBoss pins the skill tool wording after
// removing boss-facing copy from tool descriptions and error messages.
func TestSkillToolWordingUsesManagementNotBoss(t *testing.T) {
	env := newAppEnv(t)
	descriptions := map[string]string{}
	for _, spec := range env.app.ToolSpecs() {
		descriptions[spec.Name] = spec.Description
	}
	for _, name := range []string{"skill_create", "skill_update"} {
		desc := descriptions[name]
		if !strings.Contains(desc, "defaultSelected 仅管理面可设") {
			t.Fatalf("%s description missing management defaultSelected wording: %q", name, desc)
		}
		if strings.Contains(strings.ToLower(desc), "boss") {
			t.Fatalf("%s description still mentions boss: %q", name, desc)
		}
	}

	wantLeaderDenied := "leader can only update/delete skills created by a leader (not platform, cos or management-created skills)"
	if got := skillMutationDeniedMessage(shared.RoleLeader); got != wantLeaderDenied {
		t.Fatalf("leader denied message = %q, want %q", got, wantLeaderDenied)
	}
	if strings.Contains(strings.ToLower(skillMutationDeniedMessage(shared.RoleLeader)), "boss") {
		t.Fatalf("leader denied message still mentions boss: %q", skillMutationDeniedMessage(shared.RoleLeader))
	}

	wantDefaultErr := "defaultSelected can only be set by management"
	derr := ensureBossOnlyDefaultSelected(shared.RoleLeader, boolPtrTest(true))
	if derr == nil || derr.Code != shared.CodeToolForbidden || derr.Message != wantDefaultErr {
		t.Fatalf("ensureBossOnlyDefaultSelected err = %v, want TOOL_FORBIDDEN %q", derr, wantDefaultErr)
	}

	// The same messages surface through the MCP tool handlers.
	leaderID, _, _ := env.createLeader("leader-1")
	if _, toolErr := env.callTool(leaderID, "skill_create", map[string]any{
		"slug": "wording-check", "name": "文案", "body": "b", "defaultSelected": true,
	}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden || toolErr.Message != wantDefaultErr {
		t.Fatalf("leader skill_create defaultSelected=true = %v, want TOOL_FORBIDDEN %q", toolErr, wantDefaultErr)
	}
	if _, toolErr := env.callTool(leaderID, "skill_update", map[string]any{
		"id": "chat-requirements", "name": "改平台技能",
	}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden || toolErr.Message != wantLeaderDenied {
		t.Fatalf("leader skill_update platform = %v, want TOOL_FORBIDDEN %q", toolErr, wantLeaderDenied)
	}
}

// TestListSkillsRepoBuiltinOrder pins the repository list order: the nine
// built-in skills first in agents.BuiltinSkills order (CoS 5 -> Leader 3 ->
// Niuma 1), custom/user rows after them in created_at,id order, with q
// filtering preserving that relative order.
func TestListSkillsRepoBuiltinOrder(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	for _, in := range []SkillWriteInput{
		{Slug: "custom-one", Name: "自建一", Body: "b"},
		{Slug: "custom-two", Name: "自建二", Body: "b"},
	} {
		if _, err := env.app.CreateRepoSkill(ctx, "boss", "boss", in); err != nil {
			t.Fatalf("create custom skill %s: %v", in.Slug, err)
		}
	}
	want := append(append([]string{}, agents.BuiltinSkills...), "custom-one", "custom-two")
	for _, q := range []string{"", "-"} {
		skills, err := env.app.ListSkillsRepo(ctx, q, true)
		if err != nil {
			t.Fatalf("ListSkillsRepo(q=%q): %v", q, err)
		}
		got := make([]string, 0, len(skills))
		for _, skill := range skills {
			got = append(got, skill.ID)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("ListSkillsRepo(q=%q) order = %v, want builtins %v then custom rows", q, got, want)
		}
	}
}
