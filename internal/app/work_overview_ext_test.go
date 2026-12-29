package app

import (
	"encoding/json"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

func workOverviewIssueSummary(t *testing.T, ov shared.WorkOverview, issueID string) shared.WorkOverviewIssue {
	t.Helper()
	for _, project := range ov.Projects {
		for _, issue := range project.Issues {
			if issue.ID == issueID {
				return issue
			}
		}
	}
	t.Fatalf("issue %s not found in work overview projects: %+v", issueID, ov.Projects)
	return shared.WorkOverviewIssue{}
}

func workOverviewAgentByID(t *testing.T, ov shared.WorkOverview, agentID string) shared.WorkOverviewAgent {
	t.Helper()
	for _, ag := range ov.Agents {
		if ag.AgentID == agentID {
			return ag
		}
	}
	t.Fatalf("agent %s not found in work overview agents: %+v", agentID, ov.Agents)
	return shared.WorkOverviewAgent{}
}

func workOverviewHasString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func workOverviewSetAgentStatus(t *testing.T, f *workDecisionEnv, agentID, status, at string) {
	t.Helper()
	if err := f.e.store.UpdateAgentStatus(f.ctx, agentID, status, "sess-"+status, at); err != nil {
		t.Fatalf("set agent %s status %s: %v", agentID, status, err)
	}
}

func TestWorkOverviewIssueStageAndFields(t *testing.T) {
	f := newWorkDecisionEnv(t)
	now := nowString()

	issueA := f.seedIssue(f.p1, f.leader, "Issue A", func(i *shared.Issue) { i.UpdatedAt = "2026-02-01T00:00:00Z" })
	f.seedTask(issueA.ID, f.niuma, "task a1", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskDone
		task.Branch = "feat/a1"
		task.MRURL = "https://example.test/pr/1"
		task.UpdatedAt = "2026-02-03T00:00:00Z"
	})
	f.seedTask(issueA.ID, f.niuma, "task a2", func(task *shared.Task) {
		task.Number = 2
		task.Status = shared.TaskInProgress
		task.Branch = "feat/a2"
		task.MRURL = "https://example.test/pr/2"
		task.UpdatedAt = "2026-02-02T00:00:00Z"
	})

	issueB := f.seedIssue(f.p1, f.leader, "Issue B", func(i *shared.Issue) { i.UpdatedAt = now })
	f.seedTask(issueB.ID, f.niuma, "task b1", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskDone
		task.UpdatedAt = now
	})

	issueC := f.seedIssue(f.p1, f.leader, "Issue C", func(i *shared.Issue) { i.UpdatedAt = now })
	workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "please accept", "issueIds": []string{issueC.ID},
	})

	issueD := f.seedIssue(f.p1, "", "Issue D", func(i *shared.Issue) {
		i.Status = shared.IssueDraft
		i.OwnerAgentID = ""
		i.UpdatedAt = now
	})

	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	if len(ov.Projects) != 1 {
		t.Fatalf("projects = %+v, want p1 only", ov.Projects)
	}
	p1 := ov.Projects[0]
	if p1.Todo != 1 || p1.InProgress != 3 || len(p1.Issues) != 4 {
		t.Fatalf("p1 counts/issues = %+v", p1)
	}

	a := workOverviewIssueSummary(t, ov, issueA.ID)
	if a.Stage != work.StageDeveloping || a.WaitingOn != "" {
		t.Fatalf("issue A stage/waitingOn = %q/%q, want developing/empty", a.Stage, a.WaitingOn)
	}
	if a.LastUpdate != "2026-02-03T00:00:00Z" {
		t.Fatalf("issue A lastUpdate = %q, want newest task timestamp", a.LastUpdate)
	}
	if a.Branch != "feat/a1" || a.MrURL != "https://example.test/pr/1" {
		t.Fatalf("issue A branch/mrUrl = %q/%q, want newest task (a1)", a.Branch, a.MrURL)
	}
	if a.TaskDone != 1 || a.TaskTotal != 2 || a.OwnerName != "Leader" {
		t.Fatalf("issue A legacy fields = %+v", a)
	}
	if a.SHA != "" || a.Evidence != nil || a.PreviewURL != "" || a.Unverified != nil {
		t.Fatalf("issue A unsourced fields should stay empty: %+v", a)
	}

	b := workOverviewIssueSummary(t, ov, issueB.ID)
	if b.Stage != work.StageAwaitingEvidence || b.WaitingOn != "leader" {
		t.Fatalf("issue B stage/waitingOn = %q/%q, want awaiting_evidence/leader", b.Stage, b.WaitingOn)
	}

	c := workOverviewIssueSummary(t, ov, issueC.ID)
	if c.Stage != work.StageAwaitingBoss || c.WaitingOn != "cos" || c.PendingRequest == nil {
		t.Fatalf("issue C stage/waitingOn/pending = %q/%q/%+v", c.Stage, c.WaitingOn, c.PendingRequest)
	}

	d := workOverviewIssueSummary(t, ov, issueD.ID)
	if d.Stage != work.StageDeveloping || d.WaitingOn != "cos" {
		t.Fatalf("issue D stage/waitingOn = %q/%q, want developing/cos (unassigned)", d.Stage, d.WaitingOn)
	}
}

func TestWorkOverviewAttentionMergeDedupeAndSort(t *testing.T) {
	f := newWorkDecisionEnv(t)
	stale := "2026-01-01T00:00:00Z"
	now := nowString()

	// Idle Niuma with two stale in-progress tasks on the same issue: every
	// signal merges into one issue group with deduped kinds/reasons.
	workOverviewSetAgentStatus(t, f, f.niuma, shared.AgentIdle, now)
	issue1 := f.seedIssue(f.p1, f.leader, "Issue one", func(i *shared.Issue) { i.UpdatedAt = stale })
	f.seedTask(issue1.ID, f.niuma, "task 1", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskInProgress
		task.UpdatedAt = stale
	})
	f.seedTask(issue1.ID, f.niuma, "task 2", func(task *shared.Task) {
		task.Number = 2
		task.Status = shared.TaskInProgress
		task.UpdatedAt = stale
	})

	// Pending Final Rollup request plus a stale blocked task merges into one
	// awaiting_request group for the issue.
	issue2 := f.seedIssue(f.p1, f.leader, "Issue two", func(i *shared.Issue) { i.UpdatedAt = now })
	f.seedTask(issue2.ID, f.niuma, "task 3", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskBlocked
		task.UpdatedAt = stale
	})
	workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "rollup", "issueIds": []string{issue2.ID},
	})

	// In-progress task owned by a stopped Niuma -> task_stale only.
	niuma2, _ := f.e.createNiuma(f.leader, "阿狗")
	workOverviewSetAgentStatus(t, f, niuma2, shared.AgentStopped, now)
	issue3 := f.seedIssue(f.p1, f.leader, "Issue three", func(i *shared.Issue) { i.UpdatedAt = now })
	f.seedTask(issue3.ID, niuma2, "task 4", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskInProgress
		task.UpdatedAt = now
	})

	// Agent-level stalled/error signals.
	errLeader, _ := f.e.createLeader("Err Leader")
	workOverviewSetAgentStatus(t, f, errLeader, shared.AgentError, now)
	stalledLeader, _ := f.e.createLeader("Stalled Leader")
	workOverviewSetAgentStatus(t, f, stalledLeader, shared.AgentStalled, now)

	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	if len(ov.Attention) != 5 {
		t.Fatalf("attention = %+v, want 5 merged groups", ov.Attention)
	}
	wantKinds := []string{
		work.AttentionAwaitingRequest,
		work.AttentionAgentError,
		work.AttentionAgentStalled,
		work.AttentionIdleInProgress,
		work.AttentionTaskStale,
	}
	for i, want := range wantKinds {
		if ov.Attention[i].Kind != want {
			t.Fatalf("attention[%d].kind = %q, want %q (all=%+v)", i, ov.Attention[i].Kind, want, ov.Attention)
		}
	}

	g2 := ov.Attention[0]
	if g2.IssueID != issue2.ID || g2.WaitingOn != "cos" || g2.RequestKind != shared.RequestKindFinalRollup {
		t.Fatalf("issue2 attention = %+v", g2)
	}
	if !reflect.DeepEqual(g2.Kinds, []string{work.AttentionAwaitingRequest, work.AttentionStaleTask}) {
		t.Fatalf("issue2 merged kinds = %v", g2.Kinds)
	}

	if ov.Attention[1].AgentID != errLeader || ov.Attention[1].AgentName != "Err Leader" {
		t.Fatalf("error agent attention = %+v", ov.Attention[1])
	}
	if ov.Attention[2].AgentID != stalledLeader || ov.Attention[2].AgentName != "Stalled Leader" {
		t.Fatalf("stalled agent attention = %+v", ov.Attention[2])
	}

	g1 := ov.Attention[3]
	if g1.IssueID != issue1.ID {
		t.Fatalf("issue1 attention = %+v", g1)
	}
	if !reflect.DeepEqual(g1.Kinds, []string{
		work.AttentionIdleInProgress, work.AttentionStaleIssue, work.AttentionStaleTask,
	}) {
		t.Fatalf("issue1 merged kinds = %v", g1.Kinds)
	}
	// Insertion order: the stale-issue reason is added before the per-task
	// reasons; duplicates from the second task are dropped.
	wantReasons := []string{"no update for over 24h", "agent is idle while task is in_progress"}
	if !reflect.DeepEqual(g1.Reasons, wantReasons) {
		t.Fatalf("issue1 deduped reasons = %v, want %v", g1.Reasons, wantReasons)
	}
	if g1.TaskID != "" && g1.TaskTitle == "" {
		t.Fatalf("issue1 primary task metadata incomplete: %+v", g1)
	}

	g3 := ov.Attention[4]
	if g3.IssueID != issue3.ID || g3.AgentID != niuma2 {
		t.Fatalf("issue3 attention = %+v", g3)
	}
	if !reflect.DeepEqual(g3.Kinds, []string{work.AttentionTaskStale}) ||
		!reflect.DeepEqual(g3.Reasons, []string{work.StaleReasonOwnerNotRunnable}) {
		t.Fatalf("issue3 attention kinds/reasons = %v/%v", g3.Kinds, g3.Reasons)
	}

	// Deterministic: a second read returns the same queue.
	ovAgain, err := f.e.app.WorkOverview(f.ctx)
	if err != nil || !reflect.DeepEqual(ov.Attention, ovAgain.Attention) {
		t.Fatalf("attention not stable:\nfirst=%+v\nsecond=%+v\nerr=%v", ov.Attention, ovAgain.Attention, err)
	}
}

func TestWorkOverviewFilters(t *testing.T) {
	f := newWorkDecisionEnv(t)
	now := nowString()
	p2 := f.seedProject("Project Two")
	leader2, _ := f.e.createLeader("Leader Two")

	issue1 := f.seedIssue(f.p1, f.leader, "Issue one", func(i *shared.Issue) { i.UpdatedAt = now })
	task1 := f.seedTask(issue1.ID, f.niuma, "task 1", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskInProgress
		task.UpdatedAt = now
	})
	issue2 := f.seedIssue(p2.ID, leader2, "Issue two", func(i *shared.Issue) { i.UpdatedAt = now })
	f.seedTask(issue2.ID, leader2, "task 2", func(task *shared.Task) {
		task.Number = 1
		task.Status = shared.TaskInProgress
		task.UpdatedAt = now
	})
	workSendRequest(t, f.e, f.leader, f.leaderRoom, shared.RequestKindFinalRollup, map[string]any{
		"body": "rollup", "issueIds": []string{issue1.ID},
	})

	// Filter by issue: one project, one issue, related agents, related request.
	ov, err := f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{IssueID: issue1.ID})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered(issue): %v", err)
	}
	if len(ov.Projects) != 1 || ov.Projects[0].ProjectID != f.p1 {
		t.Fatalf("issue filter projects = %+v", ov.Projects)
	}
	if len(ov.Projects[0].Issues) != 1 || ov.Projects[0].Issues[0].ID != issue1.ID {
		t.Fatalf("issue filter issues = %+v", ov.Projects[0].Issues)
	}
	var gotAgents []string
	for _, ag := range ov.Agents {
		gotAgents = append(gotAgents, ag.AgentID)
	}
	if !workOverviewHasString(gotAgents, f.leader) || !workOverviewHasString(gotAgents, f.niuma) ||
		workOverviewHasString(gotAgents, leader2) || workOverviewHasString(gotAgents, f.cosID) {
		t.Fatalf("issue filter agents = %v, want leader+niuma only", gotAgents)
	}
	if len(ov.AwaitingCoS) != 1 || ov.AwaitingCoS[0].Kind != shared.RequestKindFinalRollup {
		t.Fatalf("issue filter awaitingCoS = %+v", ov.AwaitingCoS)
	}
	for _, item := range ov.Attention {
		if item.IssueID != issue1.ID {
			t.Fatalf("issue filter attention leaked unrelated item: %+v", item)
		}
	}
	if len(ov.Attention) == 0 {
		t.Fatalf("issue filter attention empty, want issue1 group")
	}

	// Filter by agent: only that agent, its issues and its attention.
	ov, err = f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{AgentID: f.niuma})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered(agent): %v", err)
	}
	if len(ov.Agents) != 1 || ov.Agents[0].AgentID != f.niuma {
		t.Fatalf("agent filter agents = %+v", ov.Agents)
	}
	if ov.Agents[0].CurrentTaskID != task1.ID || ov.Agents[0].CurrentIssueID != issue1.ID {
		t.Fatalf("agent filter current work = %+v", ov.Agents[0])
	}
	if len(ov.Projects) != 1 || len(ov.Projects[0].Issues) != 1 || ov.Projects[0].Issues[0].ID != issue1.ID {
		t.Fatalf("agent filter projects = %+v", ov.Projects)
	}
	if len(ov.AwaitingCoS) != 0 {
		t.Fatalf("agent filter awaitingCoS = %+v, want none authored by niuma", ov.AwaitingCoS)
	}
	for _, item := range ov.Attention {
		if item.IssueID != issue1.ID && item.AgentID != f.niuma {
			t.Fatalf("agent filter attention leaked: %+v", item)
		}
	}

	// Leader filter keeps the Final Rollup authored by that leader.
	ov, err = f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{AgentID: f.leader})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered(leader): %v", err)
	}
	if len(ov.AwaitingCoS) != 1 {
		t.Fatalf("leader filter awaitingCoS = %+v", ov.AwaitingCoS)
	}

	// Intersection: issue2 does not involve niuma -> empty subset.
	ov, err = f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{IssueID: issue2.ID, AgentID: f.niuma})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered(both): %v", err)
	}
	if len(ov.Projects) != 0 || len(ov.Agents) != 0 || len(ov.Attention) != 0 || len(ov.AwaitingCoS) != 0 {
		t.Fatalf("intersection filter = projects:%+v agents:%+v attention:%+v awaiting:%+v", ov.Projects, ov.Agents, ov.Attention, ov.AwaitingCoS)
	}

	// Unknown ids yield empty subsets rather than errors.
	ov, err = f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{IssueID: "iss_missing"})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered(missing issue): %v", err)
	}
	if len(ov.Projects) != 0 || len(ov.Agents) != 0 || len(ov.Attention) != 0 || len(ov.AwaitingCoS) != 0 {
		t.Fatalf("missing issue filter = %+v", ov)
	}
	ov, err = f.e.app.WorkOverviewFiltered(f.ctx, WorkOverviewFilter{AgentID: "ag_missing"})
	if err != nil {
		t.Fatalf("WorkOverviewFiltered(missing agent): %v", err)
	}
	if len(ov.Agents) != 0 || len(ov.Projects) != 0 {
		t.Fatalf("missing agent filter = agents:%+v projects:%+v", ov.Agents, ov.Projects)
	}

	// Tool schema passes the optional filters through.
	toolOut, terr := workCallToolFull(t, f.e, f.cosID, "work_overview", map[string]any{"issueId": issue1.ID})
	if terr != nil {
		t.Fatalf("work_overview filtered tool: %v", terr)
	}
	projectsAny, ok := toolOut["projects"].([]any)
	if !ok || len(projectsAny) != 1 {
		t.Fatalf("work_overview filtered projects = %#v", toolOut["projects"])
	}
	if _, has := toolOut["gate"]; !has {
		t.Fatalf("work_overview tool output missing gate placeholder: %#v", toolOut)
	}
	if toolOut["gate"] != nil {
		t.Fatalf("work_overview gate = %#v, want null placeholder", toolOut["gate"])
	}
}

func TestWorkOverviewEmptyAndLegacyShape(t *testing.T) {
	f := newWorkDecisionEnv(t)
	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	if ov.Projects == nil || ov.AwaitingCoS == nil || ov.Agents == nil || ov.Attention == nil {
		t.Fatalf("arrays must be non-nil: %+v", ov)
	}
	if ov.Gate != nil {
		t.Fatalf("gate = %+v, want nil placeholder", ov.Gate)
	}
	if len(ov.Attention) != 0 {
		t.Fatalf("empty project attention = %+v, want none", ov.Attention)
	}
	if len(ov.Projects) != 1 || ov.Projects[0].Issues == nil || len(ov.Projects[0].Issues) != 0 {
		t.Fatalf("empty project = %+v", ov.Projects)
	}
	if len(ov.Agents) != 2 {
		t.Fatalf("agents = %+v, want leader+niuma only (cos excluded)", ov.Agents)
	}
	for _, ag := range ov.Agents {
		if ag.Role != shared.RoleLeader && ag.Role != shared.RoleNiuma {
			t.Fatalf("unexpected agent role in overview: %+v", ag)
		}
		if ag.InHandTasks == nil || ag.InHandIssueIDs == nil {
			t.Fatalf("agent arrays must be non-nil: %+v", ag)
		}
	}

	// Legacy issue shape stays intact and gate marshals as explicit null.
	issue := f.seedIssue(f.p1, f.leader, "Legacy issue", nil)
	ov, err = f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview with issue: %v", err)
	}
	raw, err := json.Marshal(ov)
	if err != nil {
		t.Fatalf("marshal overview: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode overview json: %v", err)
	}
	if gate, ok := decoded["gate"]; !ok || gate != nil {
		t.Fatalf("json gate = %#v (present=%v), want explicit null", gate, ok)
	}
	for _, key := range []string{"projects", "awaitingCoS", "agents", "attention"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("json missing %s: %s", key, raw)
		}
	}
	summary := workOverviewIssueSummary(t, ov, issue.ID)
	summaryRaw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal issue summary: %v", err)
	}
	var summaryMap map[string]any
	if err := json.Unmarshal(summaryRaw, &summaryMap); err != nil {
		t.Fatalf("decode issue summary: %v", err)
	}
	for _, key := range []string{
		"id", "number", "title", "status", "priority", "ownerAgentId", "ownerName",
		"waitingOnIssueId", "taskDone", "taskTotal",
	} {
		if _, ok := summaryMap[key]; !ok {
			t.Fatalf("legacy issue summary missing %q: %s", key, summaryRaw)
		}
	}
}
