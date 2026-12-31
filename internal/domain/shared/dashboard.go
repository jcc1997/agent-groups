package shared

// Dashboard read models (issue 99). These are derived, read-only projections;
// nothing here is persisted.

// DashboardRoleCounts is the per-role breakdown of the global agent status
// counts (card tooltip detail).
type DashboardRoleCounts struct {
	Role    string `json:"role"`
	Working int    `json:"working"`
	Idle    int    `json:"idle"`
	Error   int    `json:"error"`
	Stalled int    `json:"stalled"`
	Total   int    `json:"total"`
}

// DashboardSummary is GET /api/v1/dashboard/summary. Counts cover every Hub
// non-archived agent and are global (never follow the project filter). The four
// buckets partition all non-archived agents: working = running/starting,
// error = error, stalled = stalled, idle = everything else.
type DashboardSummary struct {
	Working int                   `json:"working"`
	Idle    int                   `json:"idle"`
	Error   int                   `json:"error"`
	Stalled int                   `json:"stalled"`
	Total   int                   `json:"total"`
	ByRole  []DashboardRoleCounts `json:"byRole"`
}

// DashboardLeaderToken is one leader's own cumulative token usage
// (input + output + reasoning; cache read/write tracked but excluded).
type DashboardLeaderToken struct {
	Input     int64  `json:"input"`
	Output    int64  `json:"output"`
	Reasoning int64  `json:"reasoning"`
	Total     int64  `json:"total"`
	UpdatedAt string `json:"updatedAt"`
}

// DashboardLeader is one Leader row in GET /api/v1/dashboard/leaders. Only the
// current-issue and niuma counts follow the project filter; the rest is global.
type DashboardLeader struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	// StatusRaw mirrors the persisted agent status (same value as Status); it
	// is the field the dashboard frontend reads.
	StatusRaw         string `json:"statusRaw"`
	CurrentIssueCount int    `json:"currentIssueCount"`
	// IssueCount is an alias of CurrentIssueCount for the dashboard frontend.
	IssueCount int    `json:"issueCount"`
	NiumaCount int    `json:"niumaCount"`
	NodeID     string `json:"nodeId,omitempty"`
	NodeName   string `json:"nodeName,omitempty"`
	Runtime    string `json:"runtime,omitempty"`
	Model      string `json:"model,omitempty"`
	// ProcessState is the node-reported process state (active|sleeping|stopped);
	// empty means the Hub has no observation yet.
	ProcessState string               `json:"processState"`
	Token        DashboardLeaderToken `json:"token"`
	// TokenTotal is an alias of Token.Total (input+output+reasoning).
	TokenTotal int64 `json:"tokenTotal"`
	// UptimeSeconds/Since measure how long the leader's runtime has been up,
	// from agents.runtime_started_at. Both are null when no start is recorded
	// (for example agents that predate the column); they are never inferred
	// from updated_at.
	UptimeSeconds *int64  `json:"uptimeSeconds"`
	Since         *string `json:"since"`
}

// DashboardLeaders is GET /api/v1/dashboard/leaders.
type DashboardLeaders struct {
	ProjectID string            `json:"projectId"`
	Leaders   []DashboardLeader `json:"leaders"`
}

// DashboardSeriesPoint is one time bucket (3h granularity, UTC aligned).
type DashboardSeriesPoint struct {
	At    string `json:"at"`
	Value int64  `json:"value"`
}

// DashboardSeriesCombinedPoint is the merged per-bucket point the dashboard
// frontend reads: one entry per 3h bucket with all three metrics.
type DashboardSeriesCombinedPoint struct {
	At              string `json:"at"`
	IssueThroughput int64  `json:"issueThroughput"`
	TaskThroughput  int64  `json:"taskThroughput"`
	Token           int64  `json:"token"`
}

// DashboardSeries is GET /api/v1/dashboard/series. All three series share the
// same bucket timeline from .. to (inclusive), oldest first.
type DashboardSeries struct {
	Range              string                 `json:"range"`
	Granularity        string                 `json:"granularity"`
	GranularitySeconds int64                  `json:"granularitySeconds"`
	ProjectID          string                 `json:"projectId"`
	From               string                 `json:"from"`
	To                 string                 `json:"to"`
	IssueThroughput    []DashboardSeriesPoint `json:"issueThroughput"`
	TaskThroughput     []DashboardSeriesPoint `json:"taskThroughput"`
	Token              []DashboardSeriesPoint `json:"token"`
	// Points is the merged {at, issueThroughput, taskThroughput, token} view
	// of the same buckets (dashboard frontend shape).
	Points []DashboardSeriesCombinedPoint `json:"points"`
	// BackfillNote explains that token events only exist from schema v104 on.
	BackfillNote string `json:"backfillNote,omitempty"`
	// TaskDoneMissing counts done tasks in the project filter that have no
	// done_at, so they are left out of the task throughput series.
	TaskDoneMissing int `json:"taskDoneMissing"`
	// TokenDataStart is the first recorded token event time, or null when the
	// token series has no data yet.
	TokenDataStart *string `json:"tokenDataStart"`
}

// DashboardPendingTarget is one target of a pending request (an issue, a task,
// or both for a handback). Shape mirrors #92 P2b's PendingRequestTarget.
type DashboardPendingTarget struct {
	IssueID     string `json:"issueId,omitempty"`
	IssueNumber int    `json:"issueNumber,omitempty"`
	IssueTitle  string `json:"issueTitle,omitempty"`
	TaskID      string `json:"taskId,omitempty"`
	TaskNumber  int    `json:"taskNumber,omitempty"`
	TaskTitle   string `json:"taskTitle,omitempty"`
}

// DashboardPendingItem is one "当前待审批" row. It mirrors #92 P2b's unified
// PendingRequest field-for-field (kind / requestMessageId / roomId / title /
// body excerpt / author / targets / project / age / stale / status / link) so
// the dashboard pending endpoint can switch straight to PendingRequests once
// P2b merges (see the adapter point in internal/app/dashboard.go).
type DashboardPendingItem struct {
	Kind             string                   `json:"kind"` // handback|final_rollup|proposal
	RequestMessageID string                   `json:"requestMessageId"`
	RoomID           string                   `json:"roomId"`
	Title            string                   `json:"title,omitempty"`
	Body             string                   `json:"body,omitempty"`
	AuthorID         string                   `json:"authorId,omitempty"`
	AuthorName       string                   `json:"authorName,omitempty"`
	ProjectID        string                   `json:"projectId,omitempty"`
	ProjectIDs       []string                 `json:"projectIds,omitempty"`
	MultiProject     bool                     `json:"multiProject,omitempty"`
	Targets          []DashboardPendingTarget `json:"targets"`
	IssueID          string                   `json:"issueId,omitempty"`
	IssueNumber      int                      `json:"issueNumber,omitempty"`
	IssueTitle       string                   `json:"issueTitle,omitempty"`
	IssueIDs         []string                 `json:"issueIds,omitempty"`
	TaskID           string                   `json:"taskId,omitempty"`
	TaskNumber       int                      `json:"taskNumber,omitempty"`
	TaskTitle        string                   `json:"taskTitle,omitempty"`
	Status           string                   `json:"status"`
	CreatedAt        string                   `json:"createdAt,omitempty"`
	AgeSeconds       int64                    `json:"ageSeconds"`
	Age              string                   `json:"age"`
	Stale            bool                     `json:"stale"`
	URL              string                   `json:"url,omitempty"`
	Link             string                   `json:"link,omitempty"`
}

// DashboardPending is GET /api/v1/dashboard/pending: the same
// {total,limit,items} result shape as #92 P2b's PendingRequestsResult, narrowed
// by the project filter (matches any target issue's project; rows without a
// project only appear under "all projects").
type DashboardPending struct {
	Total int                    `json:"total"`
	Limit int                    `json:"limit"`
	Items []DashboardPendingItem `json:"items"`
}

// MetricsQuerySeries is one dimension group in the metrics_query MCP tool result.
type MetricsQuerySeries struct {
	Key    string                 `json:"key"`
	Label  string                 `json:"label,omitempty"`
	Points []DashboardSeriesPoint `json:"points"`
}

// MetricsQueryResult is the CoS-only metrics_query MCP tool result. It shares
// the dashboard's metric definitions but is decoupled from the page endpoint.
type MetricsQueryResult struct {
	Metric       string               `json:"metric"`
	Range        string               `json:"range"`
	Granularity  string               `json:"granularity"`
	Dimension    string               `json:"dimension"`
	ProjectID    string               `json:"projectId,omitempty"`
	From         string               `json:"from"`
	To           string               `json:"to"`
	Series       []MetricsQuerySeries `json:"series"`
	BackfillNote string               `json:"backfillNote,omitempty"`
}
