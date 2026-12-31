package app

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// Dashboard read-model implementation (issue 99). Everything here is derived
// from existing tables; nothing is persisted or mutated.

const (
	dashboardGranularity       = "3h"
	dashboardBucketSecs        = int64(3 * 3600)
	dashboardDefaultRange      = "7d"
	dashboardExcerptRunes      = 400
	dashboardTokenBackfillNote = "token time series is recorded from schema v104 " +
		"(append-only agent_token_usage_events); earlier cumulative usage stays in " +
		"agent_token_usage and is not backfilled into the chart."
)

// dashboardNow is a test seam for the bucket window / request ages.
var dashboardNow = func() time.Time { return time.Now().UTC() }

func dashboardBucketStart(t time.Time) int64 {
	sec := t.UTC().Unix()
	rem := sec % dashboardBucketSecs
	if rem < 0 {
		rem += dashboardBucketSecs
	}
	return sec - rem
}

func dashboardNormalizeRange(raw string) (string, *shared.Error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return dashboardDefaultRange, nil
	case "24h", "7d", "30d", "all":
		return strings.ToLower(strings.TrimSpace(raw)), nil
	default:
		return "", shared.BadArg("range must be one of 24h|7d|30d|all").
			WithHint("pass range=24h, 7d, 30d or all (omit for 7d)")
	}
}

func dashboardParseTime(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func dashboardAgentArchived(ag shared.Agent) bool {
	return strings.TrimSpace(ag.ArchivedAt) != "" || strings.EqualFold(ag.Status, shared.AgentArchived)
}

// dashboardSummaryBucket partitions one non-archived agent into the four
// mutually exclusive summary buckets, in this order: error → stalled →
// working → idle. Error and stalled come from the persisted status; working
// comes only from the in-memory working projection (the same source the agent
// view uses), so a persisted "running" row with no active turn counts as idle.
func (a *App) dashboardSummaryBucket(ag shared.Agent) string {
	switch strings.ToLower(strings.TrimSpace(ag.Status)) {
	case shared.AgentError, "failed":
		return "error"
	case shared.AgentStalled, "unreplied", "timeout":
		return "stalled"
	}
	if working, _, _ := a.workingProjection(ag.ID); working {
		return "working"
	}
	return "idle"
}

func dashboardRoleRank(role string) int {
	switch role {
	case shared.RoleLeader:
		return 0
	case shared.RoleNiuma:
		return 1
	case shared.RoleCoS:
		return 2
	default:
		return 3
	}
}

// DashboardSummary returns the global (project-independent) agent status
// counts across non-archived Hub agents.
func (a *App) DashboardSummary(ctx context.Context) (shared.DashboardSummary, error) {
	out := shared.DashboardSummary{ByRole: []shared.DashboardRoleCounts{}}
	list, err := a.store.ListAgents(ctx)
	if err != nil {
		return out, internal(err)
	}
	byRole := map[string]*shared.DashboardRoleCounts{}
	for _, ag := range list {
		if dashboardAgentArchived(ag) {
			continue
		}
		bucket := a.dashboardSummaryBucket(ag)
		rc, ok := byRole[ag.Role]
		if !ok {
			rc = &shared.DashboardRoleCounts{Role: ag.Role}
			byRole[ag.Role] = rc
		}
		rc.Total++
		out.Total++
		switch bucket {
		case "working":
			out.Working++
			rc.Working++
		case "error":
			out.Error++
			rc.Error++
		case "stalled":
			out.Stalled++
			rc.Stalled++
		default:
			out.Idle++
			rc.Idle++
		}
	}
	roles := make([]string, 0, len(byRole))
	for role := range byRole {
		roles = append(roles, role)
	}
	sort.SliceStable(roles, func(i, j int) bool {
		ri, rj := dashboardRoleRank(roles[i]), dashboardRoleRank(roles[j])
		if ri != rj {
			return ri < rj
		}
		return roles[i] < roles[j]
	})
	for _, role := range roles {
		out.ByRole = append(out.ByRole, *byRole[role])
	}
	return out, nil
}

// dashboardAgentProjects resolves each agent's effective default project
// attribution (self config → leader config when the niuma inherits). Agents
// with no attribution map to "".
func (a *App) dashboardAgentProjects(ctx context.Context, list []shared.Agent) map[string]string {
	cache := map[string]agents.Config{}
	load := func(id string) (agents.Config, bool) {
		if c, ok := cache[id]; ok {
			return c, true
		}
		raw, err := a.store.GetAgentConfig(ctx, id)
		if err != nil {
			return agents.Config{}, false
		}
		cfg, derr := agents.Decode(raw)
		if derr != nil {
			return agents.Config{}, false
		}
		cache[id] = cfg
		return cfg, true
	}
	out := make(map[string]string, len(list))
	for _, ag := range list {
		self, ok := load(ag.ID)
		if !ok {
			continue
		}
		projectID := strings.TrimSpace(self.DefaultProjectID)
		// A niuma without its own default project falls back to its leader's,
		// regardless of the inherit switch.
		if projectID == "" && ag.Role == shared.RoleNiuma && ag.LeaderID != "" {
			if leaderCfg, lok := load(ag.LeaderID); lok {
				projectID = strings.TrimSpace(leaderCfg.DefaultProjectID)
			}
		}
		out[ag.ID] = projectID
	}
	return out
}

// DashboardLeaders returns one row per non-archived Leader. The current-issue
// and niuma counts follow projectID; status/node/runtime/model/token/uptime are
// global.
func (a *App) DashboardLeaders(ctx context.Context, projectID string) (shared.DashboardLeaders, error) {
	projectID = strings.TrimSpace(projectID)
	out := shared.DashboardLeaders{ProjectID: projectID, Leaders: []shared.DashboardLeader{}}
	agentList, err := a.store.ListAgents(ctx)
	if err != nil {
		return out, internal(err)
	}
	issues, err := a.store.ListAllIssues(ctx)
	if err != nil {
		return out, internal(err)
	}
	projects, err := a.store.ListProjects(ctx)
	if err != nil {
		return out, internal(err)
	}
	nodeNames := map[string]string{}
	if nodes, nerr := a.store.ListNodes(ctx); nerr == nil {
		for _, n := range nodes {
			nodeNames[n.ID] = n.Name
		}
	}
	// An unknown projectId filter yields empty project-scoped counts but still
	// lists the leaders (global columns stay meaningful).
	knownProject := projectID == ""
	for _, p := range projects {
		if p.ID == projectID {
			knownProject = true
			break
		}
	}
	agentProjects := a.dashboardAgentProjects(ctx, agentList)

	issueCounts := map[string]int{}
	for _, iss := range issues {
		if strings.TrimSpace(iss.OwnerAgentID) == "" {
			continue
		}
		if iss.Status == shared.IssueAccepted || iss.Status == shared.IssueCancelled {
			continue
		}
		if strings.TrimSpace(iss.ArchivedAt) != "" {
			continue
		}
		if projectID != "" && iss.ProjectID != projectID {
			continue
		}
		issueCounts[iss.OwnerAgentID]++
	}

	now := dashboardNow()
	for _, ag := range agentList {
		if ag.Role != shared.RoleLeader || dashboardAgentArchived(ag) {
			continue
		}
		row := shared.DashboardLeader{
			ID:           ag.ID,
			Name:         ag.Name,
			Status:       ag.Status,
			NodeID:       ag.NodeID,
			NodeName:     nodeNames[ag.NodeID],
			Runtime:      ag.Runtime,
			Model:        ag.Model,
			ProcessState: a.agentProcessState(ag.ID),
		}
		if knownProject {
			row.CurrentIssueCount = issueCounts[ag.ID]
		}
		for _, w := range agentList {
			if w.Role != shared.RoleNiuma || w.LeaderID != ag.ID || dashboardAgentArchived(w) {
				continue
			}
			if projectID != "" && agentProjects[w.ID] != projectID {
				continue
			}
			row.NiumaCount++
		}
		if usage, ok, uerr := a.store.GetAgentTokenUsage(ctx, ag.ID); uerr == nil {
			if ok {
				row.Token = shared.DashboardLeaderToken{
					Input:     usage.Input,
					Output:    usage.Output,
					Reasoning: usage.Reasoning,
					Total:     usage.Input + usage.Output + usage.Reasoning,
					UpdatedAt: usage.UpdatedAt,
				}
			}
		} else {
			return out, internal(uerr)
		}
		// Uptime counts from the recorded runtime start; with no record it stays
		// null rather than guessing from updated_at.
		if since, ok := dashboardParseTime(ag.RuntimeStartedAt); ok {
			secs := int64(now.Sub(since).Seconds())
			if secs < 0 {
				secs = 0
			}
			row.UptimeSeconds = &secs
			started := ag.RuntimeStartedAt
			row.Since = &started
		}
		out.Leaders = append(out.Leaders, row)
	}
	sort.SliceStable(out.Leaders, func(i, j int) bool {
		if out.Leaders[i].Name != out.Leaders[j].Name {
			return out.Leaders[i].Name < out.Leaders[j].Name
		}
		return out.Leaders[i].ID < out.Leaders[j].ID
	})
	return out, nil
}

// ---- time series ----

type dashboardBucketWindow struct {
	starts []int64
	from   int64
	to     int64
}

func dashboardWindow(rangeKey string, now time.Time, earliest int64) dashboardBucketWindow {
	var fromStart int64
	switch rangeKey {
	case "24h":
		fromStart = dashboardBucketStart(now.Add(-24 * time.Hour))
	case "30d":
		fromStart = dashboardBucketStart(now.Add(-30 * 24 * time.Hour))
	case "all":
		if earliest > 0 {
			fromStart = earliest
		} else {
			fromStart = dashboardBucketStart(now)
		}
	default: // 7d
		fromStart = dashboardBucketStart(now.Add(-7 * 24 * time.Hour))
	}
	toStart := dashboardBucketStart(now)
	if toStart < fromStart {
		toStart = fromStart
	}
	count := int((toStart-fromStart)/dashboardBucketSecs) + 1
	starts := make([]int64, 0, count)
	for i := 0; i < count; i++ {
		starts = append(starts, fromStart+int64(i)*dashboardBucketSecs)
	}
	return dashboardBucketWindow{starts: starts, from: fromStart, to: toStart}
}

func dashboardWindowPoints(window dashboardBucketWindow, values map[int64]int64) []shared.DashboardSeriesPoint {
	points := make([]shared.DashboardSeriesPoint, len(window.starts))
	for i, start := range window.starts {
		points[i] = shared.DashboardSeriesPoint{
			At:    time.Unix(start, 0).UTC().Format(time.RFC3339),
			Value: values[start],
		}
	}
	return points
}

// dashboardGroupKey picks the grouping key for one metric row. An empty
// dimension means "no grouping" (everything folds into one "" group).
func dashboardGroupKey(dimension, projectID, ownerID string) string {
	switch dimension {
	case "owner":
		if strings.TrimSpace(ownerID) == "" {
			return "unassigned"
		}
		return ownerID
	case "project":
		if strings.TrimSpace(projectID) == "" {
			return "unassigned"
		}
		return projectID
	default:
		return ""
	}
}

func dashboardAddPoint(groups map[string]map[int64]int64, key string, bucket, value int64) {
	if groups[key] == nil {
		groups[key] = map[int64]int64{}
	}
	groups[key][bucket] += value
}

func dashboardMinEarliest(current, candidate int64) int64 {
	if candidate <= 0 {
		return current
	}
	if current == 0 || candidate < current {
		return candidate
	}
	return current
}

func dashboardCollectIssueThroughput(issues []shared.Issue, projectFilter, dimension string) (map[string]map[int64]int64, int64) {
	groups := map[string]map[int64]int64{}
	var earliest int64
	for _, iss := range issues {
		if iss.Status != shared.IssueAccepted || strings.TrimSpace(iss.ArchivedAt) != "" {
			continue
		}
		if projectFilter != "" && iss.ProjectID != projectFilter {
			continue
		}
		at, ok := dashboardParseTime(iss.ClosedAt)
		if !ok {
			continue
		}
		bucket := dashboardBucketStart(at)
		earliest = dashboardMinEarliest(earliest, bucket)
		dashboardAddPoint(groups, dashboardGroupKey(dimension, iss.ProjectID, iss.OwnerAgentID), bucket, 1)
	}
	return groups, earliest
}

func dashboardCollectTaskThroughput(tasks []shared.Task, issueProject map[string]string, projectFilter, dimension string) (map[string]map[int64]int64, int64) {
	groups := map[string]map[int64]int64{}
	var earliest int64
	for _, t := range tasks {
		if t.Status != shared.TaskDone {
			continue
		}
		projectID := issueProject[t.IssueID]
		if projectFilter != "" && projectID != projectFilter {
			continue
		}
		// Completion time is the authoritative done_at only; a done task
		// without one is counted by dashboardTaskDoneMissing, never bucketed.
		at, ok := dashboardParseTime(t.DoneAt)
		if !ok {
			continue
		}
		bucket := dashboardBucketStart(at)
		earliest = dashboardMinEarliest(earliest, bucket)
		dashboardAddPoint(groups, dashboardGroupKey(dimension, projectID, t.OwnerAgentID), bucket, 1)
	}
	return groups, earliest
}

// dashboardTaskDoneMissing counts done tasks in the project filter that have
// no done_at, so the page can say how much of task throughput is unknown.
func dashboardTaskDoneMissing(tasks []shared.Task, issueProject map[string]string, projectFilter string) int {
	missing := 0
	for _, t := range tasks {
		if t.Status != shared.TaskDone {
			continue
		}
		if projectFilter != "" && issueProject[t.IssueID] != projectFilter {
			continue
		}
		if _, ok := dashboardParseTime(t.DoneAt); !ok {
			missing++
		}
	}
	return missing
}

// dashboardTokenDataStart is the time of the first recorded token event across
// non-archived agents, or nil when the series has no data yet.
func dashboardTokenDataStart(events []shared.AgentTokenUsageEvent) *string {
	var first time.Time
	for _, ev := range events {
		at, ok := dashboardParseTime(ev.At)
		if !ok {
			continue
		}
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	if first.IsZero() {
		return nil
	}
	s := first.UTC().Format(time.RFC3339)
	return &s
}

func dashboardCollectToken(events []shared.AgentTokenUsageEvent, agentProject map[string]string, projectFilter, dimension string) (map[string]map[int64]int64, int64) {
	groups := map[string]map[int64]int64{}
	var earliest int64
	for _, ev := range events {
		projectID := agentProject[ev.AgentID]
		if projectFilter != "" && projectID != projectFilter {
			continue
		}
		at, ok := dashboardParseTime(ev.At)
		if !ok {
			continue
		}
		bucket := dashboardBucketStart(at)
		earliest = dashboardMinEarliest(earliest, bucket)
		dashboardAddPoint(groups, dashboardGroupKey(dimension, projectID, ev.AgentID), bucket, ev.Total())
	}
	return groups, earliest
}

func dashboardMergeGroups(groups map[string]map[int64]int64) map[int64]int64 {
	out := map[int64]int64{}
	for _, m := range groups {
		for bucket, value := range m {
			out[bucket] += value
		}
	}
	return out
}

func dashboardIssueProjects(issues []shared.Issue) map[string]string {
	out := make(map[string]string, len(issues))
	for _, iss := range issues {
		out[iss.ID] = iss.ProjectID
	}
	return out
}

// dashboardSeriesData loads the raw rows shared by the page series and the
// metrics_query tool.
type dashboardSeriesData struct {
	issues []shared.Issue
	tasks  []shared.Task
	events []shared.AgentTokenUsageEvent
	// tokenStart is the earliest recorded token event across all events, before
	// archived-agent or project filtering: when the Hub started recording.
	tokenStart   *string
	agentList    []shared.Agent
	agentProject map[string]string
}

func (a *App) loadDashboardSeriesData(ctx context.Context) (dashboardSeriesData, error) {
	var data dashboardSeriesData
	var err error
	if data.issues, err = a.store.ListAllIssues(ctx); err != nil {
		return data, internal(err)
	}
	if data.tasks, err = a.store.ListAllTasks(ctx); err != nil {
		return data, internal(err)
	}
	events, err := a.store.ListAgentTokenUsageEvents(ctx, "")
	if err != nil {
		return data, internal(err)
	}
	if data.agentList, err = a.store.ListAgents(ctx); err != nil {
		return data, internal(err)
	}
	// The token series covers only non-archived Hub agents: drop events from
	// archived agents and from agents no longer listed.
	live := make(map[string]bool, len(data.agentList))
	for _, ag := range data.agentList {
		if !dashboardAgentArchived(ag) {
			live[ag.ID] = true
		}
	}
	data.tokenStart = dashboardTokenDataStart(events)
	data.events = make([]shared.AgentTokenUsageEvent, 0, len(events))
	for _, ev := range events {
		if live[ev.AgentID] {
			data.events = append(data.events, ev)
		}
	}
	data.agentProject = a.dashboardAgentProjects(ctx, data.agentList)
	return data, nil
}

// DashboardSeries returns the page's three 3h-bucketed series (issue
// throughput, task throughput, token consumption) for a range and optional
// project filter.
func (a *App) DashboardSeries(ctx context.Context, rangeRaw, projectID string) (shared.DashboardSeries, error) {
	rangeKey, rerr := dashboardNormalizeRange(rangeRaw)
	out := shared.DashboardSeries{
		Range:           rangeKey,
		Granularity:     dashboardGranularity,
		ProjectID:       strings.TrimSpace(projectID),
		IssueThroughput: []shared.DashboardSeriesPoint{},
		TaskThroughput:  []shared.DashboardSeriesPoint{},
		Token:           []shared.DashboardSeriesPoint{},
	}
	if rerr != nil {
		return out, rerr
	}
	projectID = strings.TrimSpace(projectID)
	data, err := a.loadDashboardSeriesData(ctx)
	if err != nil {
		return out, err
	}
	issueGroups, e1 := dashboardCollectIssueThroughput(data.issues, projectID, "")
	taskGroups, e2 := dashboardCollectTaskThroughput(data.tasks, dashboardIssueProjects(data.issues), projectID, "")
	tokenGroups, e3 := dashboardCollectToken(data.events, data.agentProject, projectID, "")
	earliest := dashboardMinEarliest(dashboardMinEarliest(e1, e2), e3)
	window := dashboardWindow(rangeKey, dashboardNow(), earliest)
	out.From = time.Unix(window.from, 0).UTC().Format(time.RFC3339)
	out.To = time.Unix(window.to, 0).UTC().Format(time.RFC3339)
	out.IssueThroughput = dashboardWindowPoints(window, dashboardMergeGroups(issueGroups))
	out.TaskThroughput = dashboardWindowPoints(window, dashboardMergeGroups(taskGroups))
	out.Token = dashboardWindowPoints(window, dashboardMergeGroups(tokenGroups))
	out.TaskDoneMissing = dashboardTaskDoneMissing(data.tasks, dashboardIssueProjects(data.issues), projectID)
	out.TokenDataStart = data.tokenStart
	out.BackfillNote = dashboardTokenBackfillNote
	return out, nil
}

// ---- pending requests (reusing #92 unified read model) ----

func dashboardRequestLink(roomID, messageID string) string {
	roomID = strings.TrimSpace(roomID)
	messageID = strings.TrimSpace(messageID)
	if roomID == "" {
		return ""
	}
	link := "/rooms/" + url.PathEscape(roomID)
	if messageID != "" {
		link += "?thread=" + url.QueryEscape(messageID)
	}
	return link
}

func dashboardExcerpt(body string) string {
	body = strings.TrimSpace(body)
	runes := []rune(body)
	if len(runes) <= dashboardExcerptRunes {
		return body
	}
	return string(runes[:dashboardExcerptRunes]) + "…"
}

func dashboardAge(createdAt string, now time.Time) (int64, string, bool) {
	created, ok := dashboardParseTime(createdAt)
	if !ok {
		return 0, "", false
	}
	secs := int64(now.Sub(created).Seconds())
	if secs < 0 {
		secs = 0
	}
	return secs, pendingHandbackAge(secs), secs > shared.PendingHandbackStaleAfter
}

// DashboardPending returns the currently pending request cards (Final Rollup,
// Proposal, Handback) from #92's unified pending read model, optionally
// filtered by project.
func (a *App) DashboardPending(ctx context.Context, projectID string) (shared.DashboardPending, error) {
	projectID = strings.TrimSpace(projectID)
	out := shared.DashboardPending{ProjectID: projectID, Requests: []shared.DashboardPendingRequest{}}
	snap, err := a.requests.PendingSnapshot(ctx, a.store)
	if err != nil {
		return out, internal(err)
	}
	issues, err := a.store.ListAllIssues(ctx)
	if err != nil {
		return out, internal(err)
	}
	issueByID := make(map[string]shared.Issue, len(issues))
	for _, iss := range issues {
		issueByID[iss.ID] = iss
	}
	now := dashboardNow()

	for _, entry := range snap.entries {
		if projectID != "" && entry.projectID != projectID {
			continue
		}
		row := shared.DashboardPendingRequest{
			Kind:           entry.kind,
			ID:             entry.messageID,
			RoomID:         entry.roomID,
			Summary:        dashboardExcerpt(entry.body),
			AuthorID:       entry.authorID,
			AuthorName:     entry.authorName,
			TargetIssueIDs: append([]string(nil), entry.issueIDs...),
			ProjectID:      entry.projectID,
			CreatedAt:      entry.createdAt,
			URL:            entry.url,
			Link:           dashboardRequestLink(entry.roomID, entry.messageID),
		}
		row.Title = entry.title
		if len(entry.issueIDs) > 0 {
			if iss, ok := issueByID[entry.issueIDs[0]]; ok {
				row.IssueID = iss.ID
				row.IssueNumber = iss.Number
				row.IssueTitle = iss.Title
				if row.Title == "" {
					row.Title = iss.Title
				}
			}
		}
		row.AgeSeconds, row.Age, row.Stale = dashboardAge(entry.createdAt, now)
		out.Requests = append(out.Requests, row)
	}

	for _, hb := range snap.handback {
		if projectID != "" && hb.projectID != projectID {
			continue
		}
		row := shared.DashboardPendingRequest{
			Kind:         shared.RequestKindHandback,
			ID:           hb.messageID,
			RoomID:       hb.roomID,
			Title:        hb.taskTitle,
			Summary:      dashboardExcerpt(hb.body),
			AuthorID:     hb.authorID,
			AuthorName:   hb.authorName,
			TargetTaskID: hb.taskID,
			IssueID:      hb.issueID,
			IssueNumber:  hb.issueNumber,
			IssueTitle:   hb.issueTitle,
			TaskNumber:   hb.taskNumber,
			TaskTitle:    hb.taskTitle,
			ProjectID:    hb.projectID,
			CreatedAt:    hb.createdAt,
			URL:          hb.url,
			Link:         dashboardRequestLink(hb.roomID, hb.messageID),
		}
		if row.Title == "" {
			row.Title = hb.issueTitle
		}
		row.AgeSeconds, row.Age, row.Stale = dashboardAge(hb.createdAt, now)
		out.Requests = append(out.Requests, row)
	}

	sort.SliceStable(out.Requests, func(i, j int) bool {
		a, b := out.Requests[i], out.Requests[j]
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
	return out, nil
}
