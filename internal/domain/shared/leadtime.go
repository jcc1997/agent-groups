package shared

// Lead time read models (issue #128 T1). These are derived, read-only
// projections; nothing here is persisted. Percentiles are computed with the
// nearest-rank method (rank = ceil(p/100 * n), 1-based, clamped to [1,n]);
// an empty set has Count 0 and nil percentile pointers.

const (
	LeadTimeRangeDefault = "30d"
	LeadTimeBucketDay    = "day"
	LeadTimeBucketWeek   = "week"
	LeadTimeTopDefault   = 5

	// LeadTimeSlow* label the slowest[] entries.
	LeadTimeSlowKindLeadTime  = "leadTime"
	LeadTimeSlowKindApproval  = "approval"
	LeadTimeSlowKindTaskCycle = "taskCycle"
)

// LeadTimeFilter scopes the lead time aggregate. Range is 7d|30d|all (default
// 30d), Bucket is day|week (default day) and Top bounds slowest/pendingTop
// (default 5).
type LeadTimeFilter struct {
	ProjectID string `json:"projectId,omitempty"`
	Range     string `json:"range,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	Top       int    `json:"top,omitempty"`
}

// LeadTimeBucketPoint is one UTC day/week bucket of accepted-issue lead times.
type LeadTimeBucketPoint struct {
	At          string `json:"at"`
	Count       int    `json:"count"`
	P50Seconds  *int64 `json:"p50Seconds,omitempty"`
	P90Seconds  *int64 `json:"p90Seconds,omitempty"`
	MeanSeconds *int64 `json:"meanSeconds,omitempty"`
}

// LeadTimeStat is an accepted-issue lead time distribution
// (closed_at - created_at, in seconds) plus a bucketed timeline.
type LeadTimeStat struct {
	Count       int                   `json:"count"`
	P50Seconds  *int64                `json:"p50Seconds,omitempty"`
	P90Seconds  *int64                `json:"p90Seconds,omitempty"`
	MeanSeconds *int64                `json:"meanSeconds,omitempty"`
	MaxSeconds  *int64                `json:"maxSeconds,omitempty"`
	Buckets     []LeadTimeBucketPoint `json:"buckets"`
}

// LeadTimeStageStat is one stage distribution with a missing-sample counter.
type LeadTimeStageStat struct {
	Count       int    `json:"count"`
	P50Seconds  *int64 `json:"p50Seconds,omitempty"`
	P90Seconds  *int64 `json:"p90Seconds,omitempty"`
	MeanSeconds *int64 `json:"meanSeconds,omitempty"`
	Missing     int    `json:"missing"`
}

// LeadTimeStages splits the accepted flow into queue (created -> first
// in_progress) and deliver (first in_progress -> accepted).
type LeadTimeStages struct {
	Queue   LeadTimeStageStat `json:"queue"`
	Deliver LeadTimeStageStat `json:"deliver"`
}

// LeadTimeApprovalStat is a decided request approval waiting-time distribution
// (created_at -> request_decisions.decided_at).
type LeadTimeApprovalStat struct {
	Count       int    `json:"count"`
	P50Seconds  *int64 `json:"p50Seconds,omitempty"`
	P90Seconds  *int64 `json:"p90Seconds,omitempty"`
	MeanSeconds *int64 `json:"meanSeconds,omitempty"`
}

// LeadTimePendingApproval is one still-undecided request (now - created_at),
// sorted by WaitSeconds descending and bounded by the filter Top.
type LeadTimePendingApproval struct {
	Kind             string `json:"kind"`
	RequestMessageID string `json:"requestMessageId"`
	RoomID           string `json:"roomId"`
	IssueID          string `json:"issueId,omitempty"`
	IssueNumber      int    `json:"issueNumber,omitempty"`
	IssueTitle       string `json:"issueTitle,omitempty"`
	TaskID           string `json:"taskId,omitempty"`
	CreatedAt        string `json:"createdAt"`
	WaitSeconds      int64  `json:"waitSeconds"`
}

// LeadTimeApprovals groups decided approval waits by request kind plus the
// currently pending requests.
type LeadTimeApprovals struct {
	Handback    LeadTimeApprovalStat      `json:"handback"`
	FinalRollup LeadTimeApprovalStat      `json:"finalRollup"`
	Proposal    LeadTimeApprovalStat      `json:"proposal"`
	PendingTop  []LeadTimePendingApproval `json:"pendingTop"`
}

// LeadTimeTaskCycle is the done-task cycle distribution
// (tasks.done_at - tasks.created_at), with Missing for done tasks that lack a
// usable done_at.
type LeadTimeTaskCycle struct {
	Count       int    `json:"count"`
	P50Seconds  *int64 `json:"p50Seconds,omitempty"`
	P90Seconds  *int64 `json:"p90Seconds,omitempty"`
	MeanSeconds *int64 `json:"meanSeconds,omitempty"`
	Missing     int    `json:"missing"`
}

// LeadTimeSlowItem is one entry in the slowest[] ranking.
type LeadTimeSlowItem struct {
	Kind         string `json:"kind"`
	ApprovalKind string `json:"approvalKind,omitempty"`
	IssueID      string `json:"issueId,omitempty"`
	IssueNumber  int    `json:"issueNumber,omitempty"`
	IssueTitle   string `json:"issueTitle,omitempty"`
	TaskID       string `json:"taskId,omitempty"`
	Seconds      int64  `json:"seconds"`
	At           string `json:"at,omitempty"`
}

// LeadTimeBasis explains the coverage and gaps behind the aggregate.
type LeadTimeBasis struct {
	IssuesTotal          int      `json:"issuesTotal"`
	AcceptedWithClosedAt int      `json:"acceptedWithClosedAt"`
	MissingStages        int      `json:"missingStages"`
	RequestsDecided      int      `json:"requestsDecided"`
	TasksTotal           int      `json:"tasksTotal"`
	TasksWithDoneAt      int      `json:"tasksWithDoneAt"`
	Notes                []string `json:"notes,omitempty"`
}

// LeadTimeMetrics is the read-only lead time aggregate result.
type LeadTimeMetrics struct {
	ProjectID   string             `json:"projectId,omitempty"`
	Range       string             `json:"range"`
	Bucket      string             `json:"bucket"`
	From        string             `json:"from"`
	To          string             `json:"to"`
	GeneratedAt string             `json:"generatedAt"`
	LeadTime    LeadTimeStat       `json:"leadTime"`
	Stages      LeadTimeStages     `json:"stages"`
	Approvals   LeadTimeApprovals  `json:"approvals"`
	TaskCycle   LeadTimeTaskCycle  `json:"taskCycle"`
	Slowest     []LeadTimeSlowItem `json:"slowest"`
	Basis       LeadTimeBasis      `json:"basis"`
}
