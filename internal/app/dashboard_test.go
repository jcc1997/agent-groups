package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func dashPinNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := dashboardNow
	dashboardNow = func() time.Time { return now.UTC() }
	t.Cleanup(func() { dashboardNow = prev })
}

func dashSeedAgent(t *testing.T, env *appEnv, ag shared.Agent, configJSON string) {
	t.Helper()
	if ag.Runtime == "" {
		ag.Runtime = shared.RuntimeDSH
	}
	if ag.CreatedAt == "" {
		ag.CreatedAt = "2026-12-31T00:00:00Z"
	}
	if ag.UpdatedAt == "" {
		ag.UpdatedAt = ag.CreatedAt
	}
	if configJSON == "" {
		configJSON = "{}"
	}
	if err := env.store.CreateAgent(context.Background(), ag, configJSON); err != nil {
		t.Fatalf("seed agent %s: %v", ag.ID, err)
	}
}

func TestDashboardSummaryCountsAndRoleBreakdown(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	const now = "2026-12-31T00:00:00Z"
	seed := []shared.Agent{
		{ID: "ag_lead_run", Role: shared.RoleLeader, Name: "L1", Status: shared.AgentRunning},
		{ID: "ag_lead_idle", Role: shared.RoleLeader, Name: "L2", Status: shared.AgentIdle},
		{ID: "ag_niuma_starting", Role: shared.RoleNiuma, Name: "N1", Status: shared.AgentStarting},
		{ID: "ag_niuma_error", Role: shared.RoleNiuma, Name: "N2", Status: shared.AgentError},
		{ID: "ag_niuma_stalled", Role: shared.RoleNiuma, Name: "N3", Status: shared.AgentStalled},
		{ID: "ag_niuma_stopped", Role: shared.RoleNiuma, Name: "N4", Status: shared.AgentStopped},
		{ID: "ag_cos_idle", Role: shared.RoleCoS, Name: "Cos", Status: shared.AgentIdle},
		// Persisted running with no active turn is idle, not working.
		{ID: "ag_niuma_running_noturn", Role: shared.RoleNiuma, Name: "N6", Status: shared.AgentRunning},
		// Archived agents (by status or archived_at) are excluded.
		{ID: "ag_archived_status", Role: shared.RoleNiuma, Name: "N5", Status: shared.AgentArchived},
		{ID: "ag_archived_at", Role: shared.RoleLeader, Name: "L3", Status: shared.AgentError, ArchivedAt: now},
	}
	for _, ag := range seed {
		dashSeedAgent(t, env, ag, "{}")
	}
	// Working comes from the in-memory projection only.
	env.app.workingMu.Lock()
	env.app.working["ag_lead_run"] = workingState{RoomID: "room_x", Role: shared.RoleLeader}
	env.app.working["ag_niuma_starting"] = workingState{RoomID: "room_x", Role: shared.RoleNiuma}
	env.app.workingMu.Unlock()

	got, err := env.app.DashboardSummary(ctx)
	if err != nil {
		t.Fatalf("DashboardSummary: %v", err)
	}
	// working = projected turns (lead_run, niuma_starting); idle = idle +
	// stopped + cos idle + persisted-running-without-turn; error = error;
	// stalled = stalled. Archived excluded. Buckets are exclusive.
	if got.Working != 2 || got.Idle != 4 || got.Error != 1 || got.Stalled != 1 || got.Total != 8 {
		t.Fatalf("summary counts = %+v, want working=2 idle=4 error=1 stalled=1 total=8", got)
	}
	if got.Working+got.Idle+got.Error+got.Stalled != got.Total {
		t.Fatalf("buckets do not sum to total: %+v", got)
	}
	byRole := map[string]shared.DashboardRoleCounts{}
	for _, rc := range got.ByRole {
		byRole[rc.Role] = rc
	}
	if l := byRole[shared.RoleLeader]; l.Working != 1 || l.Idle != 1 || l.Error != 0 || l.Stalled != 0 || l.Total != 2 {
		t.Fatalf("leader role counts = %+v", l)
	}
	if n := byRole[shared.RoleNiuma]; n.Working != 1 || n.Idle != 2 || n.Error != 1 || n.Stalled != 1 || n.Total != 5 {
		t.Fatalf("niuma role counts = %+v", n)
	}
	if c := byRole[shared.RoleCoS]; c.Idle != 1 || c.Total != 1 {
		t.Fatalf("cos role counts = %+v", c)
	}
	// Leaders come first in the role order.
	if len(got.ByRole) == 0 || got.ByRole[0].Role != shared.RoleLeader {
		t.Fatalf("byRole order = %+v, want leader first", got.ByRole)
	}
}

func TestDashboardLeadersProjectFilterAndGlobalFields(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	dashPinNow(t, now)

	// Projects.
	for _, p := range []shared.Project{
		{ID: "p1", Name: "Project One", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"},
		{ID: "p2", Name: "Project Two", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"},
	} {
		if err := env.store.CreateProject(ctx, p); err != nil {
			t.Fatalf("seed project %s: %v", p.ID, err)
		}
	}

	// Node name + agents.
	if err := env.store.CreateNode(ctx, shared.Node{ID: "node1", Name: "node-one", CreatedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatalf("seed node: %v", err)
	}
	// Leader L1 came up at 10:00 (recorded runtime start), so uptime is 7200s at 12:00.
	dashSeedAgent(t, env, shared.Agent{
		ID: "lead1", Role: shared.RoleLeader, Name: "Leader One", Status: shared.AgentIdle,
		Runtime: shared.RuntimeCodex, Model: "model-x", NodeID: "node1",
		UpdatedAt: "2026-12-31T09:55:00Z",
	}, "{}")
	if err := env.store.SetAgentRuntimeStartedAt(ctx, "lead1", "2026-12-31T10:00:00Z"); err != nil {
		t.Fatalf("start lead1 runtime: %v", err)
	}
	dashSeedAgent(t, env, shared.Agent{
		ID: "lead2", Role: shared.RoleLeader, Name: "Leader Two", Status: shared.AgentRunning,
	}, "{}")
	// Niuma under lead1 with different project attributions.
	dashSeedAgent(t, env, shared.Agent{ID: "n1", Role: shared.RoleNiuma, Name: "N1", LeaderID: "lead1", Status: shared.AgentIdle}, `{"defaultProjectId":"p1"}`)
	dashSeedAgent(t, env, shared.Agent{ID: "n2", Role: shared.RoleNiuma, Name: "N2", LeaderID: "lead1", Status: shared.AgentIdle}, `{"defaultProjectId":"p2"}`)
	dashSeedAgent(t, env, shared.Agent{ID: "n3", Role: shared.RoleNiuma, Name: "N3", LeaderID: "lead1", Status: shared.AgentIdle}, `{}`)
	dashSeedAgent(t, env, shared.Agent{ID: "n4", Role: shared.RoleNiuma, Name: "N4", LeaderID: "lead1", Status: shared.AgentArchived, ArchivedAt: "2026-12-20T00:00:00Z"}, `{"defaultProjectId":"p1"}`)
	dashSeedAgent(t, env, shared.Agent{ID: "cos1", Role: shared.RoleCoS, Name: "Cos", Status: shared.AgentIdle}, "{}")

	// Issues (owner=lead1 unless noted), with mixed status/project.
	seedIssue := func(id, project, owner, status, closed string) {
		t.Helper()
		if err := env.store.CreateIssue(ctx, shared.Issue{
			ID: id, ProjectID: project, Title: "Issue " + id, OwnerAgentID: owner,
			Status: status, ClosedAt: closed, CreatedAt: "2026-12-30T00:00:00Z", UpdatedAt: "2026-12-30T00:00:00Z",
		}); err != nil {
			t.Fatalf("seed issue %s: %v", id, err)
		}
	}
	seedIssue("i1", "p1", "lead1", shared.IssueInProgress, "")
	seedIssue("i2", "p2", "lead1", shared.IssueOpen, "")
	seedIssue("i3", "p1", "lead1", shared.IssueAccepted, "2026-12-30T00:00:00Z")
	seedIssue("i4", "p1", "lead1", shared.IssueCancelled, "2026-12-30T00:00:00Z")
	seedIssue("i5", "p2", "lead2", shared.IssueInProgress, "")

	// Leader L1's own cumulative token usage.
	if err := env.store.AddAgentTokenUsage(ctx, "lead1", shared.TokenUsage{Input: 10, Output: 3, Reasoning: 2, CacheRead: 5}, "2026-12-31T11:00:00Z"); err != nil {
		t.Fatalf("seed token usage: %v", err)
	}

	// All projects.
	all, err := env.app.DashboardLeaders(ctx, "")
	if err != nil {
		t.Fatalf("DashboardLeaders all: %v", err)
	}
	if len(all.Leaders) != 2 {
		t.Fatalf("leaders = %+v, want exactly 2 (leaders only, cos/niuma excluded)", all.Leaders)
	}
	byID := map[string]shared.DashboardLeader{}
	for _, l := range all.Leaders {
		byID[l.ID] = l
	}
	l1 := byID["lead1"]
	if l1.CurrentIssueCount != 2 {
		t.Fatalf("lead1 all currentIssueCount = %d, want 2 (i1,i2)", l1.CurrentIssueCount)
	}
	if l1.NiumaCount != 3 {
		t.Fatalf("lead1 all niumaCount = %d, want 3 (n1,n2,n3; archived n4 excluded)", l1.NiumaCount)
	}
	if l1.Runtime != shared.RuntimeCodex || l1.Model != "model-x" || l1.NodeName != "node-one" || l1.Status != shared.AgentIdle {
		t.Fatalf("lead1 global fields = %+v", l1)
	}
	if l1.Token.Total != 15 || l1.Token.Input != 10 || l1.Token.Output != 3 || l1.Token.Reasoning != 2 {
		t.Fatalf("lead1 token = %+v, want total 15 (10+3+2, cache excluded)", l1.Token)
	}
	if l1.UptimeSeconds == nil || *l1.UptimeSeconds != 7200 || l1.Since == nil || *l1.Since != "2026-12-31T10:00:00Z" {
		t.Fatalf("lead1 uptime = %v since=%v, want 7200s since 10:00", l1.UptimeSeconds, l1.Since)
	}
	// Frontend alias fields: statusRaw / issueCount / tokenTotal.
	if l1.StatusRaw != shared.AgentIdle || l1.IssueCount != 2 || l1.TokenTotal != 15 {
		t.Fatalf("lead1 aliases = statusRaw:%q issueCount:%d tokenTotal:%d, want idle/2/15",
			l1.StatusRaw, l1.IssueCount, l1.TokenTotal)
	}
	if byID["lead2"].CurrentIssueCount != 1 {
		t.Fatalf("lead2 all currentIssueCount = %d, want 1 (i5)", byID["lead2"].CurrentIssueCount)
	}
	// lead2 never recorded a runtime start: uptime and since are null, not 0.
	if byID["lead2"].UptimeSeconds != nil || byID["lead2"].Since != nil {
		t.Fatalf("lead2 uptime = %v since=%v, want null without a recorded start", byID["lead2"].UptimeSeconds, byID["lead2"].Since)
	}

	// Project p1: only project-scoped counts narrow; global columns stay.
	p1, err := env.app.DashboardLeaders(ctx, "p1")
	if err != nil {
		t.Fatalf("DashboardLeaders p1: %v", err)
	}
	byID = map[string]shared.DashboardLeader{}
	for _, l := range p1.Leaders {
		byID[l.ID] = l
	}
	l1 = byID["lead1"]
	if l1.CurrentIssueCount != 1 || l1.NiumaCount != 1 {
		t.Fatalf("lead1 p1 counts = issue %d niuma %d, want 1/1", l1.CurrentIssueCount, l1.NiumaCount)
	}
	if l1.Token.Total != 15 || l1.UptimeSeconds == nil || *l1.UptimeSeconds != 7200 || l1.Runtime != shared.RuntimeCodex {
		t.Fatalf("lead1 p1 global fields changed: %+v", l1)
	}
	if byID["lead2"].CurrentIssueCount != 0 {
		t.Fatalf("lead2 p1 currentIssueCount = %d, want 0", byID["lead2"].CurrentIssueCount)
	}

	// Project p2: lead1 sees its p2 issue + p2 niuma.
	p2, err := env.app.DashboardLeaders(ctx, "p2")
	if err != nil {
		t.Fatalf("DashboardLeaders p2: %v", err)
	}
	byID = map[string]shared.DashboardLeader{}
	for _, l := range p2.Leaders {
		byID[l.ID] = l
	}
	if byID["lead1"].CurrentIssueCount != 1 || byID["lead1"].NiumaCount != 1 {
		t.Fatalf("lead1 p2 counts = %+v, want 1/1", byID["lead1"])
	}
	if byID["lead2"].CurrentIssueCount != 1 {
		t.Fatalf("lead2 p2 currentIssueCount = %d, want 1", byID["lead2"].CurrentIssueCount)
	}

	// Unknown project: leaders still listed with zero project-scoped counts.
	unknown, err := env.app.DashboardLeaders(ctx, "p-unknown")
	if err != nil {
		t.Fatalf("DashboardLeaders unknown: %v", err)
	}
	if len(unknown.Leaders) != 2 {
		t.Fatalf("unknown project leaders = %d, want 2", len(unknown.Leaders))
	}
	for _, l := range unknown.Leaders {
		if l.CurrentIssueCount != 0 || l.NiumaCount != 0 {
			t.Fatalf("unknown project counts for %s = %d/%d, want 0/0", l.ID, l.CurrentIssueCount, l.NiumaCount)
		}
	}
}

func dashSeriesValue(points []shared.DashboardSeriesPoint, at string) int64 {
	for _, p := range points {
		if p.At == at {
			return p.Value
		}
	}
	return -1
}

func TestDashboardSeriesBucketingAndProjectFilter(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	dashPinNow(t, now)

	for _, p := range []shared.Project{
		{ID: "p1", Name: "P1", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"},
		{ID: "p2", Name: "P2", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"},
	} {
		if err := env.store.CreateProject(ctx, p); err != nil {
			t.Fatalf("seed project %s: %v", p.ID, err)
		}
	}
	// Agents with project attribution for the token series.
	dashSeedAgent(t, env, shared.Agent{ID: "ag_p1", Role: shared.RoleNiuma, Name: "P1 agent", Status: shared.AgentIdle}, `{"defaultProjectId":"p1"}`)
	dashSeedAgent(t, env, shared.Agent{ID: "ag_p2", Role: shared.RoleNiuma, Name: "P2 agent", Status: shared.AgentIdle}, `{"defaultProjectId":"p2"}`)

	seedIssue := func(id, project, status, closed string) {
		t.Helper()
		if err := env.store.CreateIssue(ctx, shared.Issue{
			ID: id, ProjectID: project, Title: "Issue " + id, OwnerAgentID: "lead1",
			Status: status, ClosedAt: closed,
			CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z",
		}); err != nil {
			t.Fatalf("seed issue %s: %v", id, err)
		}
	}
	// p1 accepted: three in the 09:00 bucket (one at 11:59:59), one in the 12:00 bucket.
	seedIssue("a1", "p1", shared.IssueAccepted, "2026-12-31T09:05:00Z")
	seedIssue("a2", "p1", shared.IssueAccepted, "2026-12-31T09:59:59Z")
	seedIssue("a3", "p1", shared.IssueAccepted, "2026-12-31T11:59:59Z")
	seedIssue("a4", "p1", shared.IssueAccepted, "2026-12-31T12:00:00Z")
	// p2 accepted in the 06:00 bucket.
	seedIssue("a5", "p2", shared.IssueAccepted, "2026-12-31T06:00:00Z")
	// Excluded: cancelled with a closed_at, and open with none.
	seedIssue("a6", "p1", shared.IssueCancelled, "2026-12-31T09:00:00Z")
	seedIssue("a7", "p1", shared.IssueOpen, "")

	seedTask := func(id, issue, status, updated string) {
		t.Helper()
		if err := env.store.CreateTask(ctx, shared.Task{
			ID: id, IssueID: issue, Title: "Task " + id, Status: status,
			OwnerAgentID: "n1", DependsOn: "[]",
			CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: updated,
		}); err != nil {
			t.Fatalf("seed task %s: %v", id, err)
		}
	}
	seedTask("t1", "a1", shared.TaskDone, "2026-12-31T06:30:00Z")       // p1, 06:00
	seedTask("t2", "a1", shared.TaskDone, "2026-12-31T09:00:00Z")       // p1, 09:00
	seedTask("t3", "a5", shared.TaskDone, "2026-12-31T06:00:00Z")       // p2, 06:00
	seedTask("t4", "a1", shared.TaskInProgress, "2026-12-31T09:00:00Z") // excluded

	// An archived agent's usage is excluded from the token series.
	dashSeedAgent(t, env, shared.Agent{ID: "ag_archived_tok", Role: shared.RoleNiuma, Name: "Old", Status: shared.AgentArchived}, `{"defaultProjectId":"p2"}`)
	// Token events: p1 @09:00 = 17, p2 @06:00 = 2. Excluded: the archived
	// agent @06:00 and an event from an agent not in the Hub @06:00.
	for _, ev := range []shared.AgentTokenUsageEvent{
		{AgentID: "ag_p1", At: "2026-12-31T09:00:00Z", Input: 10, Output: 5, Reasoning: 2},
		{AgentID: "ag_p2", At: "2026-12-31T06:00:00Z", Input: 1, Output: 1},
		{AgentID: "ag_ghost", At: "2026-12-31T06:00:00Z", Input: 5},
		{AgentID: "ag_archived_tok", At: "2026-12-31T06:00:00Z", Input: 100},
	} {
		if err := env.store.AddAgentTokenUsageEvent(ctx, ev); err != nil {
			t.Fatalf("seed token event: %v", err)
		}
	}

	all, err := env.app.DashboardSeries(ctx, "24h", "")
	if err != nil {
		t.Fatalf("DashboardSeries 24h all: %v", err)
	}
	if all.Range != "24h" || all.Granularity != "3h" {
		t.Fatalf("series meta = %q/%q", all.Range, all.Granularity)
	}
	// 24h from 12:00 prev-day to 12:00 today inclusive = 9 buckets.
	if len(all.IssueThroughput) != 9 || len(all.TaskThroughput) != 9 || len(all.Token) != 9 {
		t.Fatalf("bucket lengths = %d/%d/%d, want 9 each", len(all.IssueThroughput), len(all.TaskThroughput), len(all.Token))
	}
	if all.From != "2026-12-30T12:00:00Z" || all.To != "2026-12-31T12:00:00Z" {
		t.Fatalf("window = %s..%s", all.From, all.To)
	}
	// Issue throughput: p2@06:00 = 1, p1@09:00 = 3, p1@12:00 = 1.
	if v := dashSeriesValue(all.IssueThroughput, "2026-12-31T06:00:00Z"); v != 1 {
		t.Fatalf("issue 06:00 = %d, want 1", v)
	}
	if v := dashSeriesValue(all.IssueThroughput, "2026-12-31T09:00:00Z"); v != 3 {
		t.Fatalf("issue 09:00 = %d, want 3", v)
	}
	if v := dashSeriesValue(all.IssueThroughput, "2026-12-31T12:00:00Z"); v != 1 {
		t.Fatalf("issue 12:00 = %d, want 1", v)
	}
	// Task throughput: 06:00 = 2 (t1 + t3), 09:00 = 1 (t2).
	if v := dashSeriesValue(all.TaskThroughput, "2026-12-31T06:00:00Z"); v != 2 {
		t.Fatalf("task 06:00 = %d, want 2", v)
	}
	if v := dashSeriesValue(all.TaskThroughput, "2026-12-31T09:00:00Z"); v != 1 {
		t.Fatalf("task 09:00 = %d, want 1", v)
	}
	// Token: 06:00 = 2 (p2 only; archived and unknown agents excluded), 09:00 = 17 (p1).
	if v := dashSeriesValue(all.Token, "2026-12-31T06:00:00Z"); v != 2 {
		t.Fatalf("token 06:00 = %d, want 2", v)
	}
	if v := dashSeriesValue(all.Token, "2026-12-31T09:00:00Z"); v != 17 {
		t.Fatalf("token 09:00 = %d, want 17", v)
	}
	if all.BackfillNote == "" {
		t.Fatalf("expected a token backfill note")
	}
	// Frontend shape: granularitySeconds (3h) + merged points[].{at,issue,task,token}.
	if all.GranularitySeconds != 10800 {
		t.Fatalf("granularitySeconds = %d, want 10800 (3h)", all.GranularitySeconds)
	}
	if len(all.Points) != len(all.IssueThroughput) {
		t.Fatalf("merged points len = %d, want %d", len(all.Points), len(all.IssueThroughput))
	}
	for i, pt := range all.Points {
		if pt.At != all.IssueThroughput[i].At || pt.IssueThroughput != all.IssueThroughput[i].Value ||
			pt.TaskThroughput != all.TaskThroughput[i].Value || pt.Token != all.Token[i].Value {
			t.Fatalf("merged point %d = %+v, does not match the three series", i, pt)
		}
	}
	var merged0900 *shared.DashboardSeriesCombinedPoint
	for i := range all.Points {
		if all.Points[i].At == "2026-12-31T09:00:00Z" {
			merged0900 = &all.Points[i]
		}
	}
	if merged0900 == nil || merged0900.IssueThroughput != 3 || merged0900.TaskThroughput != 1 || merged0900.Token != 17 {
		t.Fatalf("merged 09:00 point = %+v, want issue=3 task=1 token=17", merged0900)
	}

	// Project p1 narrows all three series.
	p1, err := env.app.DashboardSeries(ctx, "24h", "p1")
	if err != nil {
		t.Fatalf("DashboardSeries p1: %v", err)
	}
	if v := dashSeriesValue(p1.IssueThroughput, "2026-12-31T06:00:00Z"); v != 0 {
		t.Fatalf("p1 issue 06:00 = %d, want 0", v)
	}
	if v := dashSeriesValue(p1.IssueThroughput, "2026-12-31T09:00:00Z"); v != 3 {
		t.Fatalf("p1 issue 09:00 = %d, want 3", v)
	}
	if v := dashSeriesValue(p1.TaskThroughput, "2026-12-31T06:00:00Z"); v != 1 {
		t.Fatalf("p1 task 06:00 = %d, want 1", v)
	}
	if v := dashSeriesValue(p1.TaskThroughput, "2026-12-31T09:00:00Z"); v != 1 {
		t.Fatalf("p1 task 09:00 = %d, want 1", v)
	}
	if v := dashSeriesValue(p1.Token, "2026-12-31T06:00:00Z"); v != 0 {
		t.Fatalf("p1 token 06:00 = %d, want 0", v)
	}
	if v := dashSeriesValue(p1.Token, "2026-12-31T09:00:00Z"); v != 17 {
		t.Fatalf("p1 token 09:00 = %d, want 17", v)
	}

	// range=all starts at the earliest data bucket (06:00).
	allRange, err := env.app.DashboardSeries(ctx, "all", "")
	if err != nil {
		t.Fatalf("DashboardSeries all: %v", err)
	}
	if allRange.From != "2026-12-31T06:00:00Z" || allRange.To != "2026-12-31T12:00:00Z" {
		t.Fatalf("all window = %s..%s, want 06:00..12:00", allRange.From, allRange.To)
	}
	if len(allRange.IssueThroughput) != 3 {
		t.Fatalf("all buckets = %d, want 3", len(allRange.IssueThroughput))
	}

	// Invalid range is rejected.
	if _, rerr := env.app.DashboardSeries(ctx, "5m", ""); rerr == nil {
		t.Fatalf("invalid range error = nil, want BAD_ARG")
	} else if se, ok := shared.AsError(rerr); !ok || se.Code != shared.CodeBadArg {
		t.Fatalf("invalid range error = %v, want BAD_ARG", rerr)
	}
}

// seedDashboardPendingScenario builds one final_rollup per project, a
// proposal in p1 and a handback on a p1 task, and returns their message ids.
func seedDashboardPendingScenario(t *testing.T, f *workDecisionEnv, p2 string) (issueA shared.Issue, rollupAID, rollupDID, proposalID, handbackID string) {
	t.Helper()
	issueA = f.seedIssue(f.p1, f.leader, "Issue A", nil)
	taskA := f.seedTask(issueA.ID, f.niuma, "Task A", nil)
	issueD := f.seedIssue(p2, f.leader, "Issue D", nil)

	rollupA := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 A", "issueIds": []string{issueA.ID}, "url": "https://example.com/a",
	})
	rollupD := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "请批 D", "issueIds": []string{issueD.ID},
	})
	proposal := workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindProposal, map[string]any{
		"title": "Proposal P1", "background": "bg", "desiredResult": "dr", "projectId": f.p1,
	})
	handback := workSendRequest(t, f.e, f.niuma, f.office, shared.RequestKindHandback, map[string]any{
		"taskId": taskA.ID, "body": "做完了",
	})
	return issueA, messageID(t, rollupA), messageID(t, rollupD), messageID(t, proposal), messageID(t, handback)
}

func TestDashboardPendingMatches92ShapeAndFiltersByProject(t *testing.T) {
	f := newWorkDecisionEnv(t)
	p2 := f.seedProject("Project Two")
	issueA, rollupAID, rollupDID, proposalID, handbackID := seedDashboardPendingScenario(t, f, p2.ID)

	// All projects: 2 final rollups + 1 proposal + 1 handback, PendingRequest shape.
	all, err := f.e.app.DashboardPending(f.ctx, "")
	if err != nil {
		t.Fatalf("DashboardPending all: %v", err)
	}
	if all.Total != 4 || len(all.Items) != 4 || all.Limit != dashboardPendingLimit {
		t.Fatalf("all pending total=%d len=%d limit=%d, want 4/4/%d", all.Total, len(all.Items), all.Limit, dashboardPendingLimit)
	}
	byID := map[string]shared.PendingRequest{}
	for _, r := range all.Items {
		byID[r.RequestMessageID] = r
	}
	if r := byID[rollupAID]; r.Kind != shared.RequestKindFinalRollup || r.ProjectID != f.p1 ||
		len(r.IssueIDs) != 1 || r.IssueIDs[0] != issueA.ID || r.IssueNumber == 0 ||
		len(r.Targets) != 1 || r.Targets[0].IssueID != issueA.ID {
		t.Fatalf("rollup A row = %+v", r)
	}
	if r := byID[proposalID]; r.Kind != shared.RequestKindProposal || r.Title != "Proposal P1" ||
		r.ProjectID != f.p1 || len(r.ProjectIDs) != 1 || r.ProjectIDs[0] != f.p1 || len(r.Targets) != 0 {
		t.Fatalf("proposal row = %+v", r)
	}
	if r := byID[handbackID]; r.Kind != shared.RequestKindHandback || r.TaskTitle != "Task A" ||
		r.IssueID != issueA.ID || r.ProjectID != f.p1 || len(r.Targets) != 1 {
		t.Fatalf("handback row = %+v", r)
	}
	for _, r := range all.Items {
		if r.Status != shared.RequestStatusPending || r.Link == "" || r.Age == "" || r.CreatedAt == "" {
			t.Fatalf("pending row missing status/link/age/createdAt: %+v", r)
		}
		if wantLink := "/rooms/" + r.RoomID + "#msg-" + r.RequestMessageID; r.Link != wantLink {
			t.Fatalf("pending link = %q, want %q", r.Link, wantLink)
		}
	}

	// Project p1: rollup A + proposal + handback; rollup D belongs to p2 only.
	p1, err := f.e.app.DashboardPending(f.ctx, f.p1)
	if err != nil {
		t.Fatalf("DashboardPending p1: %v", err)
	}
	if p1.Total != 3 || len(p1.Items) != 3 {
		t.Fatalf("p1 pending total=%d, want 3 (rollup A + proposal + handback): %+v", p1.Total, p1.Items)
	}
	seenP1 := map[string]bool{}
	for _, r := range p1.Items {
		seenP1[r.RequestMessageID] = true
	}
	if seenP1[rollupDID] || !seenP1[proposalID] || !seenP1[rollupAID] || !seenP1[handbackID] {
		t.Fatalf("p1 pending set wrong: %+v", p1.Items)
	}
	p2Rows, err := f.e.app.DashboardPending(f.ctx, p2.ID)
	if err != nil {
		t.Fatalf("DashboardPending p2: %v", err)
	}
	if p2Rows.Total != 1 || len(p2Rows.Items) != 1 || p2Rows.Items[0].RequestMessageID != rollupDID {
		t.Fatalf("p2 pending = %+v, want only rollup D", p2Rows.Items)
	}
}

// Dashboard pending must be exactly PendingRequests (same entries, same order)
// for every project filter, with the clock pinned so age fields match.
func TestDashboardPendingEqualsPendingRequests(t *testing.T) {
	f := newWorkDecisionEnv(t)
	p2 := f.seedProject("Project Two")
	seedDashboardPendingScenario(t, f, p2.ID)

	prev := pendingHandbackNow
	fixed := time.Now().UTC().Add(time.Hour)
	pendingHandbackNow = func() time.Time { return fixed }
	t.Cleanup(func() { pendingHandbackNow = prev })

	for _, pid := range []string{"", f.p1, p2.ID} {
		dash, err := f.e.app.DashboardPending(f.ctx, pid)
		if err != nil {
			t.Fatalf("DashboardPending(%q): %v", pid, err)
		}
		pr, err := f.e.app.PendingRequests(f.ctx, shared.PendingRequestFilter{ProjectID: pid, Limit: dashboardPendingLimit})
		if err != nil {
			t.Fatalf("PendingRequests(%q): %v", pid, err)
		}
		if !reflect.DeepEqual(dash, pr) {
			t.Fatalf("project %q: DashboardPending != PendingRequests\ndash=%+v\npr=%+v", pid, dash, pr)
		}
		if len(dash.Items) == 0 {
			t.Fatalf("project %q: expected pending rows", pid)
		}
	}
}

// A final_rollup targeting issues in two projects is visible under either
// project filter and shown once when viewing all projects.
func TestDashboardPendingFinalRollupSpanningProjects(t *testing.T) {
	f := newWorkDecisionEnv(t)
	p2 := f.seedProject("Project Two")
	issueA := f.seedIssue(f.p1, f.leader, "Issue A", nil)
	issueD := f.seedIssue(p2.ID, f.leader, "Issue D", nil)
	// final_rollup parts must each be single-project, so the spanning request
	// is one message carrying one part per project.
	rollup := workSendRequestParts(t, f.e, f.leader, f.leaderRoom, []map[string]any{
		workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueA.ID}}),
		workReqPart(shared.RequestKindFinalRollup, map[string]any{"issueIds": []string{issueD.ID}}),
	})
	rollupID := messageID(t, rollup)

	count := func(res shared.PendingRequestsResult) int {
		n := 0
		for _, r := range res.Items {
			if r.RequestMessageID == rollupID {
				n++
				if !r.MultiProject || len(r.ProjectIDs) != 2 || len(r.IssueIDs) != 2 {
					t.Fatalf("spanning rollup row = %+v, want MultiProject with 2 projects", r)
				}
			}
		}
		return n
	}
	for _, pid := range []string{f.p1, p2.ID} {
		res, err := f.e.app.DashboardPending(f.ctx, pid)
		if err != nil {
			t.Fatalf("DashboardPending(%q): %v", pid, err)
		}
		if got := count(res); got != 1 {
			t.Fatalf("project %q: spanning rollup shown %d times, want 1", pid, got)
		}
	}
	all, err := f.e.app.DashboardPending(f.ctx, "")
	if err != nil {
		t.Fatalf("DashboardPending all: %v", err)
	}
	if got := count(all); got != 1 || all.Total != 1 {
		t.Fatalf("all projects: spanning rollup shown %d times (total %d), want once", got, all.Total)
	}
}

func TestMetricsQueryPermissionAndDimensions(t *testing.T) {
	f := newWorkDecisionEnv(t)

	// Niuma and Leader are forbidden.
	for _, actor := range []string{f.niuma, f.leader} {
		if _, terr := workCallToolFull(t, f.e, actor, "metrics_query", map[string]any{"metric": "token"}); terr == nil || terr.Code != shared.CodeForbidden {
			t.Fatalf("metrics_query as %s error = %v, want FORBIDDEN", actor, terr)
		}
	}

	// CoS can call it; dimension=project groups by project.
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	dashPinNow(t, now)
	issueA := f.seedIssue(f.p1, f.leader, "Metric Issue A", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = "2026-12-31T09:10:00Z"
	})
	_ = issueA
	out, terr := workCallToolFull(t, f.e, f.cosID, "metrics_query", map[string]any{
		"metric": "issue_throughput", "range": "24h", "dimension": "project",
	})
	if terr != nil {
		t.Fatalf("metrics_query as CoS: %v", terr)
	}
	if out["metric"] != "issue_throughput" || out["dimension"] != "project" || out["range"] != "24h" {
		t.Fatalf("metrics_query meta = %v", out)
	}
	series, ok := out["series"].([]any)
	if !ok || len(series) == 0 {
		t.Fatalf("metrics_query series = %#v", out["series"])
	}

	// dimension=owner groups by owner agent id.
	ownerOut, terr := workCallToolFull(t, f.e, f.cosID, "metrics_query", map[string]any{
		"metric": "issue_throughput", "range": "24h", "dimension": "owner",
	})
	if terr != nil {
		t.Fatalf("metrics_query owner dimension: %v", terr)
	}
	ownerSeries, _ := ownerOut["series"].([]any)
	if len(ownerSeries) != 1 {
		t.Fatalf("owner series = %#v, want one group for %s", ownerOut["series"], f.leader)
	}
	group := ownerSeries[0].(map[string]any)
	if group["key"] != f.leader {
		t.Fatalf("owner series key = %v, want %s", group["key"], f.leader)
	}

	// Unknown metric / granularity rejected with BAD_ARG.
	if _, terr := workCallToolFull(t, f.e, f.cosID, "metrics_query", map[string]any{"metric": "bogus"}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("bogus metric error = %v, want BAD_ARG", terr)
	}
	if _, terr := workCallToolFull(t, f.e, f.cosID, "metrics_query", map[string]any{"metric": "token", "granularity": "1h"}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("bogus granularity error = %v, want BAD_ARG", terr)
	}
}

func TestDashboardNiumaProjectFallbackIgnoresInheritSwitch(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	dashSeedAgent(t, env, shared.Agent{ID: "ld_fb", Role: shared.RoleLeader, Name: "Leader", Status: shared.AgentIdle}, `{"defaultProjectId":"p9"}`)
	dashSeedAgent(t, env, shared.Agent{ID: "nm_off", Role: shared.RoleNiuma, Name: "Off", Status: shared.AgentIdle, LeaderID: "ld_fb"}, `{"inheritLeaderConfig":false}`)
	dashSeedAgent(t, env, shared.Agent{ID: "nm_on", Role: shared.RoleNiuma, Name: "On", Status: shared.AgentIdle, LeaderID: "ld_fb"}, `{"inheritLeaderConfig":true}`)
	dashSeedAgent(t, env, shared.Agent{ID: "nm_none", Role: shared.RoleNiuma, Name: "None", Status: shared.AgentIdle, LeaderID: "ld_fb"}, `{}`)
	dashSeedAgent(t, env, shared.Agent{ID: "nm_own", Role: shared.RoleNiuma, Name: "Own", Status: shared.AgentIdle, LeaderID: "ld_fb"}, `{"defaultProjectId":"p1","inheritLeaderConfig":false}`)

	list, err := env.store.ListAgents(ctx)
	if err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	got := env.app.dashboardAgentProjects(ctx, list)
	for id, want := range map[string]string{
		"nm_off":  "p9", // inherit off, no own project: still falls back to the leader
		"nm_on":   "p9",
		"nm_none": "p9",
		"nm_own":  "p1", // own project wins
		"ld_fb":   "p9",
	} {
		if got[id] != want {
			t.Fatalf("project for %s = %q, want %q", id, got[id], want)
		}
	}
}

func TestDashboardSeriesUsesDoneAtAndReportsGaps(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	dashPinNow(t, now)

	if err := env.store.CreateProject(ctx, shared.Project{ID: "pd", Name: "PD", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := env.store.CreateIssue(ctx, shared.Issue{ID: "id1", ProjectID: "pd", Title: "I", OwnerAgentID: "lead", Status: shared.IssueOpen,
		CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatalf("seed issue: %v", err)
	}
	// done_at (09:20) differs from updated_at (11:00): the bucket must follow done_at.
	if err := env.store.CreateTask(ctx, shared.Task{ID: "td_at", IssueID: "id1", Title: "A", Status: shared.TaskDone, DependsOn: "[]",
		CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-31T11:00:00Z"}); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	// Legacy done task with no done_at: excluded from the series and counted as missing.
	if err := env.store.CreateTask(ctx, shared.Task{ID: "td_gap", IssueID: "id1", Title: "B", Status: shared.TaskDone, DependsOn: "[]",
		CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-31T11:00:00Z"}); err != nil {
		t.Fatalf("seed gap task: %v", err)
	}
	if _, err := env.db.Exec(`UPDATE tasks SET done_at = NULL, done_source = NULL WHERE id = 'td_gap'`); err != nil {
		t.Fatalf("clear done_at: %v", err)
	}
	// Force the done_at of td_at to 09:20 to prove the bucket follows it.
	if _, err := env.db.Exec(`UPDATE tasks SET done_at = '2026-12-31T09:20:00Z' WHERE id = 'td_at'`); err != nil {
		t.Fatalf("set done_at: %v", err)
	}

	empty, err := env.app.DashboardSeries(ctx, "24h", "")
	if err != nil {
		t.Fatalf("DashboardSeries: %v", err)
	}
	if empty.TaskDoneMissing != 1 {
		t.Fatalf("taskDoneMissing = %d, want 1", empty.TaskDoneMissing)
	}
	if empty.TokenDataStart != nil {
		t.Fatalf("tokenDataStart = %v, want nil with no events", *empty.TokenDataStart)
	}
	if v := dashSeriesValue(empty.TaskThroughput, "2026-12-31T09:00:00Z"); v != 1 {
		t.Fatalf("task throughput 09:00 = %d, want 1 (from done_at)", v)
	}
	if v := dashSeriesValue(empty.TaskThroughput, "2026-12-31T12:00:00Z"); v != 0 {
		t.Fatalf("task throughput 12:00 = %d, want 0 (updated_at must not be used)", v)
	}

	// Once a token event exists, tokenDataStart is its time.
	if err := env.store.AddAgentTokenUsageEvent(ctx, shared.AgentTokenUsageEvent{AgentID: "ag_none", At: "2026-12-31T07:15:00Z", Input: 1}); err != nil {
		t.Fatalf("seed token event: %v", err)
	}
	dashSeedAgent(t, env, shared.Agent{ID: "ag_tok", Role: shared.RoleNiuma, Name: "T", Status: shared.AgentIdle}, "{}")
	if err := env.store.AddAgentTokenUsageEvent(ctx, shared.AgentTokenUsageEvent{AgentID: "ag_tok", At: "2026-12-31T07:30:00Z", Input: 1}); err != nil {
		t.Fatalf("seed live token event: %v", err)
	}
	withTok, err := env.app.DashboardSeries(ctx, "24h", "")
	if err != nil {
		t.Fatalf("DashboardSeries with tokens: %v", err)
	}
	// tokenDataStart is the earliest of all events, including ag_none (07:15, not a Hub agent).
	if withTok.TokenDataStart == nil || *withTok.TokenDataStart != "2026-12-31T07:15:00Z" {
		t.Fatalf("tokenDataStart = %v, want 2026-12-31T07:15:00Z", withTok.TokenDataStart)
	}
}

// tokenDataStart records when the Hub started recording token usage, so it must
// not move when an agent is archived or the series is project-filtered.
func TestDashboardTokenDataStartIgnoresArchiveAndProjectFilter(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	dashPinNow(t, now)

	if err := env.store.CreateProject(ctx, shared.Project{ID: "p1", Name: "P1", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	// The archived agent holds the earliest event (05:00) in project p1.
	dashSeedAgent(t, env, shared.Agent{ID: "ag_old", Role: shared.RoleNiuma, Name: "Old", Status: shared.AgentArchived}, `{"defaultProjectId":"p1"}`)
	dashSeedAgent(t, env, shared.Agent{ID: "ag_live", Role: shared.RoleNiuma, Name: "Live", Status: shared.AgentIdle}, `{"defaultProjectId":"p2"}`)
	for _, ev := range []shared.AgentTokenUsageEvent{
		{AgentID: "ag_old", At: "2026-12-31T05:00:00Z", Input: 3},
		{AgentID: "ag_live", At: "2026-12-31T07:30:00Z", Input: 1},
	} {
		if err := env.store.AddAgentTokenUsageEvent(ctx, ev); err != nil {
			t.Fatalf("seed token event: %v", err)
		}
	}

	want := "2026-12-31T05:00:00Z"
	for _, project := range []string{"", "p1", "p2"} {
		got, err := env.app.DashboardSeries(ctx, "24h", project)
		if err != nil {
			t.Fatalf("DashboardSeries project=%q: %v", project, err)
		}
		if got.TokenDataStart == nil || *got.TokenDataStart != want {
			t.Fatalf("project=%q tokenDataStart = %v, want %s", project, got.TokenDataStart, want)
		}
	}
}

// A selected range that starts before the first token event still returns the
// full range of points for every series: the frontend draws its x-axis from
// these points, so token data starting later must not shorten the window.
func TestDashboardSeriesRangeBeforeTokenDataStartKeepsFullPoints(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	dashPinNow(t, now)

	if err := env.store.CreateProject(ctx, shared.Project{ID: "p1", Name: "P1", Status: shared.ProjectActive, CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	dashSeedAgent(t, env, shared.Agent{ID: "ag_live", Role: shared.RoleNiuma, Name: "Live", Status: shared.AgentIdle}, `{"defaultProjectId":"p1"}`)
	if err := env.store.AddAgentTokenUsageEvent(ctx, shared.AgentTokenUsageEvent{AgentID: "ag_live", At: "2026-12-31T06:00:00Z", Input: 2}); err != nil {
		t.Fatalf("seed token event: %v", err)
	}

	got, err := env.app.DashboardSeries(ctx, "24h", "")
	if err != nil {
		t.Fatalf("DashboardSeries 24h: %v", err)
	}
	// 24h back from 12:00 on 12-31 is 12:00 on 12-30; 3h buckets give 9 points.
	const wantLen = 9
	if len(got.Token) != wantLen || len(got.IssueThroughput) != wantLen || len(got.TaskThroughput) != wantLen {
		t.Fatalf("series lengths token=%d issue=%d task=%d, want %d each",
			len(got.Token), len(got.IssueThroughput), len(got.TaskThroughput), wantLen)
	}
	if got.Token[0].At != "2026-12-30T12:00:00Z" || got.Token[wantLen-1].At != "2026-12-31T12:00:00Z" {
		t.Fatalf("token range = %s..%s, want 2026-12-30T12:00:00Z..2026-12-31T12:00:00Z",
			got.Token[0].At, got.Token[wantLen-1].At)
	}
	var sum int64
	for _, p := range got.Token {
		sum += p.Value
		if p.At < "2026-12-31T06:00:00Z" && p.Value != 0 {
			t.Fatalf("token value before data start at %s = %d, want 0", p.At, p.Value)
		}
	}
	if sum != 2 {
		t.Fatalf("token sum = %d, want 2", sum)
	}
	if got.TokenDataStart == nil || *got.TokenDataStart != "2026-12-31T06:00:00Z" {
		t.Fatalf("tokenDataStart = %v, want 2026-12-31T06:00:00Z", got.TokenDataStart)
	}
}
