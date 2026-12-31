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
	ID                string `json:"id"`
	Name              string `json:"name"`
	Status            string `json:"status"`
	CurrentIssueCount int    `json:"currentIssueCount"`
	NiumaCount        int    `json:"niumaCount"`
	NodeID            string `json:"nodeId,omitempty"`
	NodeName          string `json:"nodeName,omitempty"`
	Runtime           string `json:"runtime,omitempty"`
	Model             string `json:"model,omitempty"`
	// ProcessState is the node-reported process state (active|sleeping|stopped);
	// empty means the Hub has no observation yet.
	ProcessState string               `json:"processState"`
	Token        DashboardLeaderToken `json:"token"`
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

// DashboardSeries is GET /api/v1/dashboard/series. All three series share the
// same bucket timeline from .. to (inclusive), oldest first.
type DashboardSeries struct {
	Range           string                 `json:"range"`
	Granularity     string                 `json:"granularity"`
	ProjectID       string                 `json:"projectId"`
	From            string                 `json:"from"`
	To              string                 `json:"to"`
	IssueThroughput []DashboardSeriesPoint `json:"issueThroughput"`
	TaskThroughput  []DashboardSeriesPoint `json:"taskThroughput"`
	Token           []DashboardSeriesPoint `json:"token"`
	// BackfillNote explains that token events only exist from schema v104 on.
	BackfillNote string `json:"backfillNote,omitempty"`
	// TaskDoneMissing counts done tasks in the project filter that have no
	// done_at, so they are left out of the task throughput series.
	TaskDoneMissing int `json:"taskDoneMissing"`
	// TokenDataStart is the first recorded token event time, or null when the
	// token series has no data yet.
	TokenDataStart *string `json:"tokenDataStart"`
}

// DashboardPendingRequest is one still-pending request card (Final Rollup /
// Proposal / Handback), reusing the #92 unified pending-request read model.
type DashboardPendingRequest struct {
	Kind           string   `json:"kind"` // final_rollup|proposal|handback
	ID             string   `json:"id"`   // request message id
	RoomID         string   `json:"roomId,omitempty"`
	Title          string   `json:"title,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	AuthorID       string   `json:"authorId,omitempty"`
	AuthorName     string   `json:"authorName,omitempty"`
	TargetIssueIDs []string `json:"targetIssueIds,omitempty"`
	TargetTaskID   string   `json:"targetTaskId,omitempty"`
	IssueID        string   `json:"issueId,omitempty"`
	IssueNumber    int      `json:"issueNumber,omitempty"`
	IssueTitle     string   `json:"issueTitle,omitempty"`
	TaskNumber     int      `json:"taskNumber,omitempty"`
	TaskTitle      string   `json:"taskTitle,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	CreatedAt      string   `json:"createdAt,omitempty"`
	AgeSeconds     int64    `json:"ageSeconds"`
	Age            string   `json:"age"`
	Stale          bool     `json:"stale"`
	URL            string   `json:"url,omitempty"`
	Link           string   `json:"link"`
}

// DashboardPending is GET /api/v1/dashboard/pending.
type DashboardPending struct {
	ProjectID string                    `json:"projectId"`
	Requests  []DashboardPendingRequest `json:"requests"`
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
