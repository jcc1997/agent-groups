package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// WorkOverviewFilter narrows the CoS work overview to one issue and/or one
// agent. Empty fields mean no restriction; both together intersect.
type WorkOverviewFilter struct {
	IssueID string
	AgentID string
}

// workOverviewStaleAfter is the "no update" window after which an in-progress
// issue or task shows up in the attention queue as stale.
const workOverviewStaleAfter = 24 * time.Hour

type overviewAwaitingSortItem struct {
	item    shared.WorkOverviewAwaiting
	tieRoom string
	tieSeq  int64
	tieID   string
}

func overviewAwaitingLess(a, b overviewAwaitingSortItem) bool {
	if a.item.CreatedAt != b.item.CreatedAt {
		return a.item.CreatedAt < b.item.CreatedAt
	}
	if a.item.Kind != b.item.Kind {
		return a.item.Kind < b.item.Kind
	}
	if a.tieRoom != b.tieRoom {
		return a.tieRoom < b.tieRoom
	}
	if a.tieSeq != b.tieSeq {
		return a.tieSeq < b.tieSeq
	}
	if a.tieID != b.tieID {
		return a.tieID < b.tieID
	}
	return a.item.Title < b.item.Title
}

// workOverviewIssueWork is one active-project issue with its tasks and derived
// ownership/pending projection, kept for the agent and attention passes.
type workOverviewIssueWork struct {
	projectID string
	issue     shared.Issue
	tasks     []shared.Task
}

// WorkOverview computes the CoS-only global read model from existing tables:
// active project issue counts + current draft/open issue summaries, all items
// waiting on the CoS (undecided Leader-room Final Rollup/Proposal requests plus
// unassigned draft issues), plus #66 agent/attention/gate projections. It is
// read-only and deterministic.
func (a *App) WorkOverview(ctx context.Context) (shared.WorkOverview, error) {
	return a.WorkOverviewFiltered(ctx, WorkOverviewFilter{})
}

// WorkOverviewFiltered is WorkOverview with optional issue/agent filtering.
// Everything is derived from existing issue/task/request/agent rows; nothing
// is persisted or mutated.
func (a *App) WorkOverviewFiltered(ctx context.Context, filter WorkOverviewFilter) (shared.WorkOverview, error) {
	return a.workOverviewCore(ctx, filter, nil)
}

// workOverviewCore builds the overview. When candidates is non-nil it also
// receives every attention candidate before grouping, so the unified attention
// query can keep the anomalies of a group whose primary kind is
// awaiting_request. The returned overview is the same either way.
func (a *App) workOverviewCore(ctx context.Context, filter WorkOverviewFilter, candidates *[]shared.WorkOverviewAttention) (shared.WorkOverview, error) {
	filterIssueID := strings.TrimSpace(filter.IssueID)
	filterAgentID := strings.TrimSpace(filter.AgentID)
	out := shared.WorkOverview{
		Projects:    []shared.WorkOverviewProject{},
		AwaitingCoS: []shared.WorkOverviewAwaiting{},
		Agents:      []shared.WorkOverviewAgent{},
		Attention:   []shared.WorkOverviewAttention{},
		// Gate stays nil (JSON null) until #51 gate state is wired.
		Gate:             nil,
		PendingHandbacks: []shared.PendingHandback{},
	}
	pending, err := a.requests.PendingSnapshot(ctx, a.store)
	if err != nil {
		return out, internal(err)
	}
	handbackNow := pendingHandbackNow()
	for _, entry := range pending.handback {
		out.PendingHandbacks = append(out.PendingHandbacks, pendingHandbackView(entry, handbackNow))
	}
	projects, err := a.store.ListProjects(ctx)
	if err != nil {
		return out, internal(err)
	}
	// Explicit stable project ordering: created_at, then id for same-second
	// creation ties (ListProjects preserves the same primary order).
	sort.SliceStable(projects, func(i, j int) bool {
		if projects[i].CreatedAt != projects[j].CreatedAt {
			return projects[i].CreatedAt < projects[j].CreatedAt
		}
		return projects[i].ID < projects[j].ID
	})
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		return out, internal(err)
	}
	agentByID := make(map[string]shared.Agent, len(agents))
	for _, ag := range agents {
		agentByID[ag.ID] = ag
	}
	now := time.Now().UTC()

	issueIndex := map[string]workOverviewIssueWork{}
	issueAgents := map[string]map[string]bool{}

	type projectBucket struct {
		project shared.Project
		raw     []shared.Issue
	}
	buckets := make([]projectBucket, 0, len(projects))
	var activeRaw []shared.Issue
	for _, project := range projects {
		if project.Status != shared.ProjectActive {
			continue
		}
		issues, lerr := a.store.ListIssues(ctx, project.ID)
		if lerr != nil {
			return out, internal(lerr)
		}
		bucket := projectBucket{project: project}
		for _, issue := range issues {
			if strings.TrimSpace(issue.ArchivedAt) != "" {
				continue
			}
			displayStatus := work.DisplayIssueStatus(issue.Status)
			if issueStatusIsLive(displayStatus) {
				bucket.raw = append(bucket.raw, issue)
				activeRaw = append(activeRaw, issue)
			}
		}
		buckets = append(buckets, bucket)
	}

	decorated, err := a.decorateIssuesWithPending(ctx, a.store, activeRaw, pending)
	if err != nil {
		return out, internal(err)
	}
	byIssueID := make(map[string]shared.Issue, len(decorated))
	for _, issue := range decorated {
		byIssueID[issue.ID] = issue
	}

	// Re-read issue counts per active project (all statuses, archived counted
	// separately) and build summaries in fixed project creation order.
	for _, bucket := range buckets {
		projectOut := shared.WorkOverviewProject{
			ProjectID: bucket.project.ID,
			Name:      bucket.project.Name,
			Status:    bucket.project.Status,
			Issues:    []shared.WorkOverviewIssue{},
		}
		issues, lerr := a.store.ListIssues(ctx, bucket.project.ID)
		if lerr != nil {
			return out, internal(lerr)
		}
		sorted := append([]shared.Issue(nil), issues...)
		sort.SliceStable(sorted, func(i, j int) bool {
			if sorted[i].Number != sorted[j].Number {
				return sorted[i].Number < sorted[j].Number
			}
			if sorted[i].CreatedAt != sorted[j].CreatedAt {
				return sorted[i].CreatedAt < sorted[j].CreatedAt
			}
			return sorted[i].ID < sorted[j].ID
		})
		for _, issue := range sorted {
			if strings.TrimSpace(issue.ArchivedAt) != "" {
				projectOut.ArchivedIssues++
				continue
			}
			decoratedIssue, ok := byIssueID[issue.ID]
			if !ok {
				decoratedIssue = issue
			}
			// #66: tasks feed the stage/attention/agent projections below.
			tasks, terr := a.store.ListTasks(ctx, issue.ID)
			if terr != nil {
				return out, internal(terr)
			}
			sortTasksForOverview(tasks)
			issueIndex[decoratedIssue.ID] = workOverviewIssueWork{projectID: projectOut.ProjectID, issue: decoratedIssue, tasks: tasks}
			related := map[string]bool{}
			if ownerID := strings.TrimSpace(decoratedIssue.OwnerAgentID); ownerID != "" {
				related[ownerID] = true
			}
			for _, task := range tasks {
				if oid := strings.TrimSpace(task.OwnerAgentID); oid != "" {
					related[oid] = true
				}
			}
			issueAgents[decoratedIssue.ID] = related

			displayStatus := work.DisplayIssueStatus(decoratedIssue.Status)
			switch displayStatus {
			case shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady:
				projectOut.Todo++
			case shared.IssueInProgress:
				projectOut.InProgress++
			case shared.IssueAccepted:
				projectOut.Done++
			case shared.IssueCancelled:
				projectOut.Cancelled++
				continue
			default:
				continue
			}
			if !issueStatusIsLive(displayStatus) {
				continue
			}
			unassignedDraft := strings.TrimSpace(issue.OwnerAgentID) == ""
			if ok {
				unassignedDraft = decoratedIssue.OwnerStatus != work.OwnerStatusActive
			}
			if displayStatus == shared.IssueDraft && unassignedDraft {
				out.AwaitingCoS = append(out.AwaitingCoS, shared.WorkOverviewAwaiting{
					Kind:      "issue_unassigned",
					ProjectID: projectOut.ProjectID,
					IssueID:   issue.ID,
					Number:    issue.Number,
					Title:     issue.Title,
					Status:    shared.IssueDraft,
					CreatedAt: issue.CreatedAt,
				})
			}
			// Issue/agent filters narrow the per-project issue list. Project
			// counts stay project-level facts.
			if filterIssueID != "" && decoratedIssue.ID != filterIssueID {
				continue
			}
			if filterAgentID != "" && !related[filterAgentID] {
				continue
			}
			projectOut.Issues = append(projectOut.Issues, buildWorkOverviewIssue(decoratedIssue, tasks))
		}
		if (filterIssueID != "" || filterAgentID != "") && len(projectOut.Issues) == 0 {
			// With an issue/agent filter, omit projects with no matching issue.
			continue
		}
		out.Projects = append(out.Projects, projectOut)
	}

	// ----- attention queue (merged + deduped, issue- or agent-grouped) -----
	attn := newAttentionBuilder()
	for _, entry := range pending.entries {
		item := shared.WorkOverviewAttention{
			Kind:             work.AttentionAwaitingRequest,
			Kinds:            []string{work.AttentionAwaitingRequest},
			AgentID:          entry.authorID,
			AgentName:        entry.authorName,
			RequestMessageID: entry.messageID,
			RequestKind:      entry.kind,
			RoomID:           entry.roomID,
			IssueIDs:         append([]string(nil), entry.issueIDs...),
			WaitingOn:        "cos",
			Reasons:          []string{entry.kind + " awaiting CoS decision"},
			At:               entry.createdAt,
		}
		if len(entry.issueIDs) > 0 {
			if info, ok := issueIndex[entry.issueIDs[0]]; ok {
				item.IssueID = info.issue.ID
				item.IssueNumber = info.issue.Number
				item.IssueTitle = info.issue.Title
				item.ProjectID = info.projectID
			}
		}
		attn.add(item, entry.authorID)
	}

	issueIDs := make([]string, 0, len(issueIndex))
	for issueID := range issueIndex {
		issueIDs = append(issueIDs, issueID)
	}
	sort.SliceStable(issueIDs, func(i, j int) bool {
		a, b := issueIndex[issueIDs[i]], issueIndex[issueIDs[j]]
		if a.issue.Number != b.issue.Number {
			return a.issue.Number < b.issue.Number
		}
		if a.issue.CreatedAt != b.issue.CreatedAt {
			return a.issue.CreatedAt < b.issue.CreatedAt
		}
		return a.issue.ID < b.issue.ID
	})
	for _, issueID := range issueIDs {
		info := issueIndex[issueID]
		issue := info.issue
		displayStatus := work.DisplayIssueStatus(issue.Status)
		lastUpdate := issueLastUpdate(issue, info.tasks)
		ownerID := strings.TrimSpace(issue.OwnerAgentID)
		owner := agentByID[ownerID]
		stage := work.DeriveIssueStage(issue.Status, issue.PendingRequest != nil, info.tasks)

		// Stale (overdue no update) live issue without a pending request.
		if issueStatusIsLive(displayStatus) && issue.PendingRequest == nil &&
			isOverdue(lastUpdate, now, workOverviewStaleAfter) {
			attn.add(shared.WorkOverviewAttention{
				Kind:        work.AttentionStaleIssue,
				Kinds:       []string{work.AttentionStaleIssue},
				IssueID:     issue.ID,
				IssueNumber: issue.Number,
				IssueTitle:  issue.Title,
				ProjectID:   info.projectID,
				AgentID:     ownerID,
				AgentName:   owner.Name,
				WaitingOn:   issueWaitingOn(issue, issue.OwnerStatus == work.OwnerStatusActive, stage),
				Reasons:     []string{"no update for over 24h"},
				At:          lastUpdate,
			}, ownerID)
		}

		for _, task := range info.tasks {
			if work.IsTerminalTaskStatus(task.Status) {
				continue
			}
			taskOwnerID := strings.TrimSpace(task.OwnerAgentID)
			taskOwner, taskOwnerFound := agentByID[taskOwnerID]
			truth := work.DescribeTask(issue.Status, task, taskOwner, taskOwnerFound && taskOwnerID != "")
			if truth.Stale {
				reasons := truth.StaleReasons
				if len(reasons) == 0 {
					reasons = []string{"task truth stale"}
				}
				attn.add(shared.WorkOverviewAttention{
					Kind:        work.AttentionTaskStale,
					Kinds:       []string{work.AttentionTaskStale},
					IssueID:     issue.ID,
					IssueNumber: issue.Number,
					IssueTitle:  issue.Title,
					ProjectID:   info.projectID,
					AgentID:     taskOwnerID,
					AgentName:   taskOwner.Name,
					TaskID:      task.ID,
					TaskTitle:   task.Title,
					Reasons:     append([]string(nil), reasons...),
					At:          task.UpdatedAt,
				}, taskOwnerID)
			}
			if task.Status == shared.TaskInProgress && taskOwnerFound && taskOwner.Status == shared.AgentIdle {
				attn.add(shared.WorkOverviewAttention{
					Kind:        work.AttentionIdleInProgress,
					Kinds:       []string{work.AttentionIdleInProgress},
					IssueID:     issue.ID,
					IssueNumber: issue.Number,
					IssueTitle:  issue.Title,
					ProjectID:   info.projectID,
					AgentID:     taskOwnerID,
					AgentName:   taskOwner.Name,
					TaskID:      task.ID,
					TaskTitle:   task.Title,
					WaitingOn:   taskOwnerID,
					Reasons:     []string{"agent is idle while task is in_progress"},
					At:          task.UpdatedAt,
				}, taskOwnerID)
			}
			if (task.Status == shared.TaskInProgress || task.Status == shared.TaskBlocked) &&
				isOverdue(task.UpdatedAt, now, workOverviewStaleAfter) {
				attn.add(shared.WorkOverviewAttention{
					Kind:        work.AttentionStaleTask,
					Kinds:       []string{work.AttentionStaleTask},
					IssueID:     issue.ID,
					IssueNumber: issue.Number,
					IssueTitle:  issue.Title,
					ProjectID:   info.projectID,
					AgentID:     taskOwnerID,
					AgentName:   taskOwner.Name,
					TaskID:      task.ID,
					TaskTitle:   task.Title,
					Reasons:     []string{"no update for over 24h"},
					At:          task.UpdatedAt,
				}, taskOwnerID)
			}
		}
	}

	// ----- agent overviews (active Leaders and Niumas) -----
	activeAgents := make([]shared.Agent, 0, len(agents))
	for _, ag := range agents {
		if ag.Status == shared.AgentArchived || strings.TrimSpace(ag.ArchivedAt) != "" {
			continue
		}
		if ag.Role != shared.RoleLeader && ag.Role != shared.RoleNiuma {
			continue
		}
		activeAgents = append(activeAgents, ag)
	}
	sort.SliceStable(activeAgents, func(i, j int) bool {
		if ri, rj := overviewRoleRank(activeAgents[i].Role), overviewRoleRank(activeAgents[j].Role); ri != rj {
			return ri < rj
		}
		if activeAgents[i].Name != activeAgents[j].Name {
			return activeAgents[i].Name < activeAgents[j].Name
		}
		return activeAgents[i].ID < activeAgents[j].ID
	})
	for _, ag := range activeAgents {
		switch ag.Status {
		case shared.AgentError:
			reason := "agent status is error"
			at := ag.UpdatedAt
			if ag.LastErrorAt != "" {
				at = ag.LastErrorAt
			}
			if ag.LastError != "" {
				reason = "agent error: " + ag.LastError
			}
			attn.add(shared.WorkOverviewAttention{
				Kind:      work.AttentionAgentError,
				Kinds:     []string{work.AttentionAgentError},
				AgentID:   ag.ID,
				AgentName: ag.Name,
				WaitingOn: "leader",
				Reasons:   []string{reason},
				At:        at,
			}, ag.ID)
		case shared.AgentStalled:
			attn.add(shared.WorkOverviewAttention{
				Kind:      work.AttentionAgentStalled,
				Kinds:     []string{work.AttentionAgentStalled},
				AgentID:   ag.ID,
				AgentName: ag.Name,
				WaitingOn: "leader",
				Reasons:   []string{"agent status is stalled"},
				At:        ag.UpdatedAt,
			}, ag.ID)
		}

		if filterIssueID != "" && !issueAgents[filterIssueID][ag.ID] {
			continue
		}
		if filterAgentID != "" && ag.ID != filterAgentID {
			continue
		}
		owned, terr := a.store.ListTasksByOwner(ctx, ag.ID)
		if terr != nil {
			return out, internal(terr)
		}
		out.Agents = append(out.Agents, a.buildWorkOverviewAgent(ag, owned, issueIndex))
	}

	// Sorting + filtering of the attention groups.
	if candidates != nil {
		*candidates = append((*candidates)[:0], attn.candidates...)
	}
	out.Attention = attn.finish(filterIssueID, filterAgentID)

	// ----- awaitingCoS (existing shape, narrowed by the same filters) -----
	awaitItems := make([]overviewAwaitingSortItem, 0, len(pending.entries)+len(out.AwaitingCoS))
	for _, entry := range pending.entries {
		item := shared.WorkOverviewAwaiting{
			Kind:             entry.kind,
			RequestMessageID: entry.messageID,
			RoomID:           entry.roomID,
			AuthorID:         entry.authorID,
			AuthorName:       entry.authorName,
			Body:             entry.body,
			IssueIDs:         append([]string(nil), entry.issueIDs...),
			Title:            entry.title,
			CreatedAt:        entry.createdAt,
		}
		awaitItems = append(awaitItems, overviewAwaitingSortItem{
			item: item, tieRoom: entry.roomID, tieSeq: entry.seq, tieID: entry.messageID,
		})
	}
	for _, item := range out.AwaitingCoS {
		tie := fmt.Sprintf("%s|%020d|%s", item.ProjectID, int64(item.Number), item.IssueID)
		awaitItems = append(awaitItems, overviewAwaitingSortItem{
			item: item, tieRoom: item.ProjectID, tieID: tie,
		})
	}
	sort.SliceStable(awaitItems, func(i, j int) bool {
		return overviewAwaitingLess(awaitItems[i], awaitItems[j])
	})
	out.AwaitingCoS = make([]shared.WorkOverviewAwaiting, 0, len(awaitItems))
	for _, item := range awaitItems {
		if filterIssueID != "" && !awaitingMatchesIssue(item.item, filterIssueID) {
			continue
		}
		if filterAgentID != "" && item.item.AuthorID != filterAgentID {
			continue
		}
		out.AwaitingCoS = append(out.AwaitingCoS, item.item)
	}
	return out, nil
}

func overviewRoleRank(role string) int {
	switch role {
	case shared.RoleLeader:
		return 0
	case shared.RoleNiuma:
		return 1
	default:
		return 100
	}
}

func awaitingMatchesIssue(item shared.WorkOverviewAwaiting, issueID string) bool {
	if item.IssueID == issueID {
		return true
	}
	for _, id := range item.IssueIDs {
		if id == issueID {
			return true
		}
	}
	return false
}

// sortTasksForOverview orders tasks deterministically (number, created, id).
func sortTasksForOverview(tasks []shared.Task) {
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].Number != tasks[j].Number {
			return tasks[i].Number < tasks[j].Number
		}
		if tasks[i].CreatedAt != tasks[j].CreatedAt {
			return tasks[i].CreatedAt < tasks[j].CreatedAt
		}
		return tasks[i].ID < tasks[j].ID
	})
}

// buildWorkOverviewIssue fills the derived #66 issue fields.
func buildWorkOverviewIssue(issue shared.Issue, tasks []shared.Task) shared.WorkOverviewIssue {
	stage := work.DeriveIssueStage(issue.Status, issue.PendingRequest != nil, tasks)
	return shared.WorkOverviewIssue{
		ID:               issue.ID,
		Number:           issue.Number,
		Title:            issue.Title,
		Status:           work.DisplayIssueStatus(issue.Status),
		Priority:         issue.Priority,
		OwnerAgentID:     issue.OwnerAgentID,
		OwnerName:        issue.OwnerName,
		WaitingOnIssueID: issue.WaitingOnIssueID,
		TaskDone:         issue.TaskDone,
		TaskTotal:        issue.TaskTotal,
		PendingRequest:   issue.PendingRequest,
		Stage:            stage,
		LastUpdate:       issueLastUpdate(issue, tasks),
		WaitingOn:        issueWaitingOn(issue, issue.OwnerStatus == work.OwnerStatusActive, stage),
		Branch:           latestTaskField(tasks, func(t shared.Task) string { return t.Branch }),
		MrURL:            latestTaskField(tasks, func(t shared.Task) string { return t.MRURL }),
		// SHA/Evidence/PreviewURL/Unverified have no structured source yet in
		// the existing model, so they stay empty instead of being fabricated.
	}
}

// issueWaitingOn summarizes who an issue is blocked on, if anyone:
// cos (pending decision or unassigned/left owner), issue (waitingOnIssueId),
// leader (development done, needs evidence + Final Rollup), or "".
func issueWaitingOn(issue shared.Issue, ownerActive bool, stage string) string {
	switch {
	case issue.PendingRequest != nil:
		return "cos"
	case strings.TrimSpace(issue.WaitingOnIssueID) != "":
		return "issue"
	case stage == work.StageAwaitingEvidence:
		return "leader"
	case !ownerActive:
		return "cos"
	default:
		return ""
	}
}

// issueLastUpdate returns the newest issue/task updatedAt timestamp.
func issueLastUpdate(issue shared.Issue, tasks []shared.Task) string {
	latest := strings.TrimSpace(issue.UpdatedAt)
	for _, task := range tasks {
		latest = latestTimestamp(latest, task.UpdatedAt)
	}
	return latest
}

// latestTaskField returns get(task) from the newest task (updatedAt, number,
// id) where it is non-empty.
func latestTaskField(tasks []shared.Task, get func(shared.Task) string) string {
	best, bestAt, bestNum, bestID := "", "", 0, ""
	for _, task := range tasks {
		value := strings.TrimSpace(get(task))
		if value == "" {
			continue
		}
		if best != "" && !taskFieldNewer(task, bestAt, bestNum, bestID) {
			continue
		}
		best, bestAt, bestNum, bestID = value, task.UpdatedAt, task.Number, task.ID
	}
	return best
}

func taskFieldNewer(task shared.Task, at string, number int, id string) bool {
	if c := compareTimestamps(task.UpdatedAt, at); c != 0 {
		return c > 0
	}
	if task.Number != number {
		return task.Number > number
	}
	return task.ID > id
}

func compareTimestamps(a, b string) int {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	ta, ea := time.Parse(time.RFC3339, a)
	tb, eb := time.Parse(time.RFC3339, b)
	if ea == nil && eb == nil {
		switch {
		case ta.Before(tb):
			return -1
		case ta.After(tb):
			return 1
		default:
			return 0
		}
	}
	if a < b {
		return -1
	}
	return 1
}

func latestTimestamp(values ...string) string {
	best := ""
	for _, value := range values {
		if compareTimestamps(value, best) > 0 {
			best = value
		}
	}
	return strings.TrimSpace(best)
}

func earliestTimestamp(values ...string) string {
	best := ""
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if best == "" || compareTimestamps(value, best) < 0 {
			best = value
		}
	}
	return best
}

func isOverdue(timestamp string, now time.Time, after time.Duration) bool {
	timestamp = strings.TrimSpace(timestamp)
	if timestamp == "" {
		return false
	}
	parsed, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return false
	}
	return now.Sub(parsed) > after
}

// buildWorkOverviewAgent derives one agent's in-hand work and activity.
func (a *App) buildWorkOverviewAgent(ag shared.Agent, owned []shared.Task, issueIndex map[string]workOverviewIssueWork) shared.WorkOverviewAgent {
	out := shared.WorkOverviewAgent{
		AgentID:        ag.ID,
		Name:           ag.Name,
		Role:           ag.Role,
		LeaderID:       ag.LeaderID,
		Status:         ag.Status,
		InHandTasks:    []shared.WorkOverviewAgentTask{},
		InHandIssueIDs: []string{},
	}
	issueSet := map[string]bool{}
	latestTaskUpdate := ""
	for _, task := range owned {
		if work.IsTerminalTaskStatus(task.Status) {
			continue
		}
		info, ok := issueIndex[task.IssueID]
		if !ok {
			continue
		}
		out.InHandTasks = append(out.InHandTasks, shared.WorkOverviewAgentTask{
			TaskID:      task.ID,
			TaskNumber:  task.Number,
			Title:       task.Title,
			Status:      task.Status,
			IssueID:     task.IssueID,
			IssueNumber: info.issue.Number,
			IssueTitle:  info.issue.Title,
		})
		issueSet[task.IssueID] = true
		latestTaskUpdate = latestTimestamp(latestTaskUpdate, task.UpdatedAt)
	}
	sort.SliceStable(out.InHandTasks, func(i, j int) bool {
		ri, rj := overviewTaskStatusRank(out.InHandTasks[i].Status), overviewTaskStatusRank(out.InHandTasks[j].Status)
		if ri != rj {
			return ri < rj
		}
		if out.InHandTasks[i].IssueNumber != out.InHandTasks[j].IssueNumber {
			return out.InHandTasks[i].IssueNumber < out.InHandTasks[j].IssueNumber
		}
		if out.InHandTasks[i].TaskNumber != out.InHandTasks[j].TaskNumber {
			return out.InHandTasks[i].TaskNumber < out.InHandTasks[j].TaskNumber
		}
		return out.InHandTasks[i].TaskID < out.InHandTasks[j].TaskID
	})
	// Open issues owned by this agent are in hand even before tasks exist.
	for issueID, info := range issueIndex {
		if strings.TrimSpace(info.issue.OwnerAgentID) != ag.ID {
			continue
		}
		if issueStatusIsLive(work.DisplayIssueStatus(info.issue.Status)) {
			issueSet[issueID] = true
		}
	}
	issueIDs := make([]string, 0, len(issueSet))
	for issueID := range issueSet {
		issueIDs = append(issueIDs, issueID)
	}
	sort.SliceStable(issueIDs, func(i, j int) bool {
		x, y := issueIndex[issueIDs[i]].issue, issueIndex[issueIDs[j]].issue
		if x.Number != y.Number {
			return x.Number < y.Number
		}
		return x.ID < y.ID
	})
	out.InHandIssueIDs = issueIDs
	if len(out.InHandTasks) > 0 && overviewTaskStatusRank(out.InHandTasks[0].Status) <= 1 {
		current := out.InHandTasks[0]
		out.CurrentTaskID = current.TaskID
		out.CurrentTaskTitle = current.Title
		out.CurrentIssueID = current.IssueID
		out.CurrentIssueNum = current.IssueNumber
		out.CurrentIssueTitle = current.IssueTitle
	} else if len(issueIDs) > 0 {
		info := issueIndex[issueIDs[0]]
		out.CurrentIssueID = info.issue.ID
		out.CurrentIssueNum = info.issue.Number
		out.CurrentIssueTitle = info.issue.Title
	}
	if working, _, since := a.workingProjection(ag.ID); working {
		out.WorkingSince = since
	}
	lastTurnAt := ""
	if turn := a.lastTurn(ag.ID); turn != nil {
		lastTurnAt = turn.At
	}
	out.LastActivityAt = latestTimestamp(lastTurnAt, out.WorkingSince, ag.UpdatedAt, latestTaskUpdate)
	out.LastError = ag.LastError
	out.LastErrorAt = ag.LastErrorAt
	if info, ok := a.lastErrorInfoFor(ag.ID); ok {
		out.LastError = info.Message
		out.LastErrorAt = info.At
	}
	return out
}

func overviewTaskStatusRank(status string) int {
	switch status {
	case shared.TaskInProgress:
		return 0
	case shared.TaskBlocked:
		return 1
	case shared.TaskBacklog:
		return 2
	default:
		return 100
	}
}

// attentionGroup is the internal accumulator for one merged attention item.
type attentionGroup struct {
	item     shared.WorkOverviewAttention
	agentIDs map[string]bool
}

type attentionBuilder struct {
	groups map[string]*attentionGroup
	// candidates keeps every item passed to add, before grouping.
	candidates []shared.WorkOverviewAttention
}

func newAttentionBuilder() *attentionBuilder {
	return &attentionBuilder{groups: map[string]*attentionGroup{}}
}

func attentionGroupKey(item shared.WorkOverviewAttention) string {
	switch {
	case item.IssueID != "":
		return "issue:" + item.IssueID
	case item.AgentID != "":
		return "agent:" + item.AgentID
	default:
		return "request:" + item.RequestMessageID
	}
}

// add merges a candidate into its issue/agent group: kinds and reasons are
// unioned (deduped), the most urgent kind becomes the primary and the oldest
// timestamp is kept so ordering is stable.
func (b *attentionBuilder) add(item shared.WorkOverviewAttention, agentIDs ...string) {
	raw := item
	raw.Kinds = appendUniqueStrings(nil, item.Kinds...)
	if len(raw.Kinds) == 0 {
		raw.Kinds = []string{item.Kind}
	}
	raw.Reasons = appendUniqueStrings(nil, item.Reasons...)
	raw.IssueIDs = appendUniqueStrings(nil, item.IssueIDs...)
	b.candidates = append(b.candidates, raw)
	key := attentionGroupKey(item)
	item.Kinds = appendUniqueStrings(nil, item.Kinds...)
	item.Reasons = appendUniqueStrings(nil, item.Reasons...)
	item.IssueIDs = appendUniqueStrings(nil, item.IssueIDs...)
	if existing, ok := b.groups[key]; ok {
		mergedKinds := appendUniqueStrings(existing.item.Kinds, item.Kinds...)
		mergedReasons := appendUniqueStrings(existing.item.Reasons, item.Reasons...)
		mergedIssueIDs := appendUniqueStrings(existing.item.IssueIDs, item.IssueIDs...)
		for _, id := range agentIDs {
			if id != "" {
				existing.agentIDs[id] = true
			}
		}
		if work.AttentionKindRank(item.Kind) < work.AttentionKindRank(existing.item.Kind) {
			mergedAgents := existing.agentIDs
			copyItem := item
			*existing = attentionGroup{item: copyItem, agentIDs: mergedAgents}
		}
		existing.item.Kinds = mergedKinds
		existing.item.Reasons = mergedReasons
		existing.item.IssueIDs = mergedIssueIDs
		existing.item.At = earliestTimestamp(existing.item.At, item.At)
		return
	}
	group := &attentionGroup{item: item, agentIDs: map[string]bool{}}
	for _, id := range agentIDs {
		if id != "" {
			group.agentIDs[id] = true
		}
	}
	b.groups[key] = group
}

// finish sorts groups (kind urgency, then group key) and applies filters.
func (b *attentionBuilder) finish(filterIssueID, filterAgentID string) []shared.WorkOverviewAttention {
	keys := make([]string, 0, len(b.groups))
	for key := range b.groups {
		keys = append(keys, key)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		gi, gj := b.groups[keys[i]].item, b.groups[keys[j]].item
		ri, rj := work.AttentionKindRank(gi.Kind), work.AttentionKindRank(gj.Kind)
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	out := make([]shared.WorkOverviewAttention, 0, len(keys))
	for _, key := range keys {
		group := b.groups[key]
		sort.SliceStable(group.item.Kinds, func(i, j int) bool {
			return work.AttentionKindRank(group.item.Kinds[i]) < work.AttentionKindRank(group.item.Kinds[j])
		})
		if filterIssueID != "" && !attentionMatchesIssue(group.item, filterIssueID) {
			continue
		}
		if filterAgentID != "" && !group.agentIDs[filterAgentID] {
			continue
		}
		out = append(out, group.item)
	}
	return out
}

func attentionMatchesIssue(item shared.WorkOverviewAttention, issueID string) bool {
	if item.IssueID == issueID {
		return true
	}
	for _, id := range item.IssueIDs {
		if id == issueID {
			return true
		}
	}
	return false
}

func appendUniqueStrings(dst []string, values ...string) []string {
	for _, value := range values {
		if value == "" {
			continue
		}
		found := false
		for _, existing := range dst {
			if existing == value {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, value)
		}
	}
	return dst
}

func toolWorkOverview(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID string `json:"issueId"`
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("work_overview is only allowed for the cos")
	}
	overview, err := a.WorkOverviewFiltered(ctx, WorkOverviewFilter{IssueID: args.IssueID, AgentID: args.AgentID})
	if err != nil {
		return nil, err
	}
	return overview, nil
}
