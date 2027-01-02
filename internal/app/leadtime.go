package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// Lead time read-model implementation (issue #128 T1). Everything here is
// derived from existing tables (issues, tasks, messages, request_decisions,
// audit_log); nothing is persisted or mutated, and no tool/route is registered.

const (
	leadTimeMessageScan = 1000000
	leadTimeAuditLimit  = 200000
)

// leadTimeNow is a test seam for the range window and pending waits.
var leadTimeNow = func() time.Time { return time.Now().UTC() }

func leadTimeNormalizeRange(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return shared.LeadTimeRangeDefault, nil
	case "7d", "30d", "all":
		return strings.ToLower(strings.TrimSpace(raw)), nil
	default:
		return "", shared.BadArg("range must be one of 7d|30d|all").
			WithHint("pass range=7d, 30d or all (omit for 30d)")
	}
}

func leadTimeNormalizeBucket(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", shared.LeadTimeBucketDay:
		return shared.LeadTimeBucketDay, nil
	case shared.LeadTimeBucketWeek:
		return shared.LeadTimeBucketWeek, nil
	default:
		return "", shared.BadArg("bucket must be one of day|week").
			WithHint("pass bucket=day or week (omit for day)")
	}
}

func leadTimeParseTime(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// leadTimePercentile is nearest-rank: rank = ceil(p/100 * n), 1-based.
func leadTimePercentile(sorted []int64, p int) int64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	rank := (p*n + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > n {
		rank = n
	}
	return sorted[rank-1]
}

// leadTimeMean rounds the mean to the nearest second (half up).
func leadTimeMean(sum int64, n int) int64 {
	if n <= 0 {
		return 0
	}
	return (sum + int64(n)/2) / int64(n)
}

func leadTimeStats(durs []int64) (count int, p50, p90, mean *int64) {
	if len(durs) == 0 {
		return 0, nil, nil, nil
	}
	sorted := append([]int64(nil), durs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var sum int64
	for _, d := range sorted {
		sum += d
	}
	p50v := leadTimePercentile(sorted, 50)
	p90v := leadTimePercentile(sorted, 90)
	meanv := leadTimeMean(sum, len(sorted))
	return len(sorted), &p50v, &p90v, &meanv
}

func leadTimeMax(durs []int64) *int64 {
	if len(durs) == 0 {
		return nil
	}
	mx := durs[0]
	for _, d := range durs[1:] {
		if d > mx {
			mx = d
		}
	}
	return &mx
}

// leadTimeBucketStart aligns t to the UTC start of its day or Monday-based week.
func leadTimeBucketStart(t time.Time, bucket string) time.Time {
	u := t.UTC()
	day := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	if bucket == shared.LeadTimeBucketWeek {
		offset := (int(day.Weekday()) + 6) % 7 // Monday=0..Sunday=6
		return day.AddDate(0, 0, -offset)
	}
	return day
}

func leadTimeClampSeconds(d time.Duration) int64 {
	s := int64(d / time.Second)
	if s < 0 {
		return 0
	}
	return s
}

type leadAcceptedSample struct {
	issue   shared.Issue
	created time.Time
	closed  time.Time
	seconds int64
}

type leadTaskSample struct {
	task    shared.Task
	done    time.Time
	seconds int64
}

type leadApprovalCandidate struct {
	kind         string
	messageID    string
	roomID       string
	issueID      string
	issueNumber  int
	issueTitle   string
	taskID       string
	createdAt    time.Time
	createdAtRaw string
	decided      bool
	decidedAt    time.Time
	decidedAtRaw string
	waitSeconds  int64
}

func leadTimeStageStat(durs []int64, missing int) shared.LeadTimeStageStat {
	s := shared.LeadTimeStageStat{Count: len(durs), Missing: missing}
	if len(durs) > 0 {
		_, p50, p90, mean := leadTimeStats(durs)
		s.P50Seconds, s.P90Seconds, s.MeanSeconds = p50, p90, mean
	}
	return s
}

func leadTimeApprovalStat(durs []int64) shared.LeadTimeApprovalStat {
	s := shared.LeadTimeApprovalStat{Count: len(durs)}
	if len(durs) > 0 {
		_, p50, p90, mean := leadTimeStats(durs)
		s.P50Seconds, s.P90Seconds, s.MeanSeconds = p50, p90, mean
	}
	return s
}

func leadTimeDetailStatus(detail string) string {
	var m struct {
		Status string `json:"status"`
	}
	if json.Unmarshal([]byte(detail), &m) != nil {
		return ""
	}
	return strings.TrimSpace(m.Status)
}

func leadTimeDetailChangeTo(detail, field string) string {
	var m map[string]any
	if json.Unmarshal([]byte(detail), &m) != nil {
		return ""
	}
	changes, ok := m["changes"].(map[string]any)
	if !ok {
		return ""
	}
	change, ok := changes[field].(map[string]any)
	if !ok {
		return ""
	}
	to, _ := change["to"].(string)
	return strings.TrimSpace(to)
}

// leadTimeApprovalCandidates scans request messages across all rooms and
// returns one candidate per request part. Decided requests (approved/rejected)
// carry their decided_at wait; pending requests (no decision row, or status
// pending) carry the now-based wait; withdrawn/superseded requests are dropped.
func (a *App) leadTimeApprovalCandidates(ctx context.Context, projectID string, now time.Time, taskByID map[string]shared.Task, issueByID map[string]shared.Issue) ([]leadApprovalCandidate, int, error) {
	out := []leadApprovalCandidate{}
	unattributed := 0
	rooms, err := a.store.ListRooms(ctx)
	if err != nil {
		return nil, 0, err
	}
	type decisionState struct {
		found     bool
		status    string
		decidedAt string
	}
	decisions := map[string]decisionState{}
	for _, room := range rooms {
		msgs, merr := a.store.RoomMessagesAfter(ctx, room.ID, 0, leadTimeMessageScan)
		if merr != nil {
			return nil, 0, merr
		}
		for _, msg := range msgs {
			hasRequest := false
			for _, part := range msg.Content {
				if part.Type == shared.ContentTypeRequest && part.Request != nil {
					hasRequest = true
					break
				}
			}
			if !hasRequest {
				continue
			}
			ds, cached := decisions[msg.ID]
			if !cached {
				rec, found, derr := a.store.GetRequestDecision(ctx, msg.ID)
				if derr != nil {
					return nil, 0, derr
				}
				if found {
					ds = decisionState{found: true, status: rec.Status, decidedAt: rec.DecidedAt}
				}
				decisions[msg.ID] = ds
			}
			created, cok := leadTimeParseTime(msg.CreatedAt)
			if !cok {
				continue
			}
			for _, part := range msg.Content {
				if part.Type != shared.ContentTypeRequest || part.Request == nil {
					continue
				}
				req := part.Request
				if req.Kind != shared.RequestKindHandback && req.Kind != shared.RequestKindFinalRollup && req.Kind != shared.RequestKindProposal {
					continue
				}
				issueID, issueNumber, issueTitle, taskID, attrProject := "", 0, "", "", ""
				switch req.Kind {
				case shared.RequestKindHandback:
					taskID = strings.TrimSpace(req.TaskID)
					if t, found := taskByID[taskID]; found {
						issueID = t.IssueID
					}
					if iss, found := issueByID[issueID]; found {
						issueNumber, issueTitle, attrProject = iss.Number, iss.Title, iss.ProjectID
					}
				case shared.RequestKindFinalRollup:
					for _, id := range req.IssueIDs {
						if iss, found := issueByID[id]; found {
							issueID = iss.ID
							issueNumber, issueTitle, attrProject = iss.Number, iss.Title, iss.ProjectID
							break
						}
					}
				case shared.RequestKindProposal:
					attrProject = strings.TrimSpace(req.ProjectID)
				}
				if projectID != "" {
					if attrProject == "" {
						unattributed++
						continue
					}
					if attrProject != projectID {
						continue
					}
				}
				c := leadApprovalCandidate{
					kind: req.Kind, messageID: msg.ID, roomID: msg.RoomID,
					issueID: issueID, issueNumber: issueNumber, issueTitle: issueTitle, taskID: taskID,
					createdAt: created, createdAtRaw: msg.CreatedAt,
				}
				switch {
				case ds.found && (ds.status == shared.RequestStatusApproved || ds.status == shared.RequestStatusRejected):
					decidedAt, dok := leadTimeParseTime(ds.decidedAt)
					if !dok {
						continue
					}
					c.decided = true
					c.decidedAt = decidedAt
					c.decidedAtRaw = ds.decidedAt
					c.waitSeconds = leadTimeClampSeconds(decidedAt.Sub(created))
				case !ds.found || ds.status == shared.RequestStatusPending:
					c.waitSeconds = leadTimeClampSeconds(now.Sub(created))
				default:
					// withdrawn / superseded: neither decided nor pending.
					continue
				}
				out = append(out, c)
			}
		}
	}
	return out, unattributed, nil
}

// LeadTimeMetrics returns the read-only lead time aggregate for the filter.
func (a *App) LeadTimeMetrics(ctx context.Context, filter shared.LeadTimeFilter) (shared.LeadTimeMetrics, error) {
	rangeKey, err := leadTimeNormalizeRange(filter.Range)
	if err != nil {
		return shared.LeadTimeMetrics{}, err
	}
	bucketKey, err := leadTimeNormalizeBucket(filter.Bucket)
	if err != nil {
		return shared.LeadTimeMetrics{}, err
	}
	top := filter.Top
	if top <= 0 {
		top = shared.LeadTimeTopDefault
	}
	projectID := strings.TrimSpace(filter.ProjectID)
	now := leadTimeNow().UTC()

	out := shared.LeadTimeMetrics{
		ProjectID:   projectID,
		Range:       rangeKey,
		Bucket:      bucketKey,
		GeneratedAt: now.Format(time.RFC3339),
		Slowest:     []shared.LeadTimeSlowItem{},
	}
	out.LeadTime.Buckets = []shared.LeadTimeBucketPoint{}
	out.Approvals.PendingTop = []shared.LeadTimePendingApproval{}

	issues, err := a.store.ListAllIssues(ctx)
	if err != nil {
		return out, internal(err)
	}
	tasks, err := a.store.ListAllTasks(ctx)
	if err != nil {
		return out, internal(err)
	}
	issueByID := make(map[string]shared.Issue, len(issues))
	for _, iss := range issues {
		issueByID[iss.ID] = iss
	}
	taskByID := make(map[string]shared.Task, len(tasks))
	for _, t := range tasks {
		taskByID[t.ID] = t
	}

	// ---- scope + raw samples ----
	issuesTotal := 0
	acceptedAll := make([]leadAcceptedSample, 0)
	for _, iss := range issues {
		if projectID != "" && iss.ProjectID != projectID {
			continue
		}
		issuesTotal++
		if iss.Status != shared.IssueAccepted {
			continue
		}
		closedRaw := strings.TrimSpace(iss.ClosedAt)
		if closedRaw == "" {
			continue
		}
		closed, ok := leadTimeParseTime(closedRaw)
		if !ok {
			continue
		}
		created, ok := leadTimeParseTime(iss.CreatedAt)
		if !ok {
			continue
		}
		acceptedAll = append(acceptedAll, leadAcceptedSample{
			issue:   iss,
			created: created,
			closed:  closed,
			seconds: leadTimeClampSeconds(closed.Sub(created)),
		})
	}

	tasksTotal := 0
	taskMissing := 0
	taskSamplesAll := make([]leadTaskSample, 0)
	for _, t := range tasks {
		// tasks.project_id mirrors the owning issue's project (the shared.Task
		// read model does not carry it), so resolve it through the issue.
		if projectID != "" && issueByID[t.IssueID].ProjectID != projectID {
			continue
		}
		tasksTotal++
		if t.Status != shared.TaskDone {
			continue
		}
		done, ok := leadTimeParseTime(t.DoneAt)
		if !ok {
			taskMissing++
			continue
		}
		created, ok := leadTimeParseTime(t.CreatedAt)
		if !ok {
			taskMissing++
			continue
		}
		taskSamplesAll = append(taskSamplesAll, leadTaskSample{
			task:    t,
			done:    done,
			seconds: leadTimeClampSeconds(done.Sub(created)),
		})
	}

	approvalsAll, unattributed, err := a.leadTimeApprovalCandidates(ctx, projectID, now, taskByID, issueByID)
	if err != nil {
		return out, internal(err)
	}

	// ---- window [from, to) ----
	to := now
	var from time.Time
	switch rangeKey {
	case "7d":
		from = now.Add(-7 * 24 * time.Hour)
	case "30d":
		from = now.Add(-30 * 24 * time.Hour)
	default: // all: span the earliest relevant timestamp
		from = now
		consider := func(t time.Time) {
			if t.Before(from) {
				from = t
			}
		}
		for _, s := range acceptedAll {
			consider(s.closed)
		}
		for _, s := range taskSamplesAll {
			consider(s.done)
		}
		for _, c := range approvalsAll {
			consider(c.createdAt)
			if c.decided {
				consider(c.decidedAt)
			}
		}
	}
	out.From = from.Format(time.RFC3339)
	out.To = to.Format(time.RFC3339)
	inWindow := func(t time.Time) bool {
		return !t.Before(from) && t.Before(to)
	}

	// ---- leadTime ----
	leadDurs := make([]int64, 0, len(acceptedAll))
	leadSamples := make([]leadAcceptedSample, 0, len(acceptedAll))
	for _, s := range acceptedAll {
		if inWindow(s.closed) {
			leadDurs = append(leadDurs, s.seconds)
			leadSamples = append(leadSamples, s)
		}
	}
	leadStat := shared.LeadTimeStat{Count: len(leadDurs), Buckets: []shared.LeadTimeBucketPoint{}}
	if len(leadDurs) > 0 {
		_, p50, p90, mean := leadTimeStats(leadDurs)
		leadStat.P50Seconds, leadStat.P90Seconds, leadStat.MeanSeconds = p50, p90, mean
		leadStat.MaxSeconds = leadTimeMax(leadDurs)
	}
	bucketDur := 24 * time.Hour
	if bucketKey == shared.LeadTimeBucketWeek {
		bucketDur = 7 * 24 * time.Hour
	}
	bucketDurs := map[string][]int64{}
	for _, s := range leadSamples {
		at := leadTimeBucketStart(s.closed, bucketKey).Format(time.RFC3339)
		bucketDurs[at] = append(bucketDurs[at], s.seconds)
	}
	if from.Before(to) {
		for start := leadTimeBucketStart(from, bucketKey); start.Before(to); start = start.Add(bucketDur) {
			at := start.Format(time.RFC3339)
			durs := bucketDurs[at]
			point := shared.LeadTimeBucketPoint{At: at, Count: len(durs)}
			if len(durs) > 0 {
				_, p50, p90, mean := leadTimeStats(durs)
				point.P50Seconds, point.P90Seconds, point.MeanSeconds = p50, p90, mean
			}
			leadStat.Buckets = append(leadStat.Buckets, point)
		}
	}
	out.LeadTime = leadStat

	// ---- stages (audit_log: issue.create / issue.update status changes) ----
	inProgressAt := map[string]time.Time{}
	queueMissing, deliverMissing := 0, 0
	if len(leadSamples) > 0 {
		earliest := leadSamples[0].created
		for _, s := range leadSamples[1:] {
			if s.created.Before(earliest) {
				earliest = s.created
			}
		}
		entries, aerr := a.store.ListAuditEntriesByActions(ctx,
			[]string{"issue.create", "issue.update"},
			earliest.Format(time.RFC3339), to.Format(time.RFC3339), leadTimeAuditLimit)
		if aerr != nil {
			return out, internal(aerr)
		}
		for _, e := range entries {
			t, ok := leadTimeParseTime(e.CreatedAt)
			if !ok {
				continue
			}
			var toStatus string
			switch e.Action {
			case "issue.create":
				toStatus = leadTimeDetailStatus(e.Detail)
			case "issue.update":
				toStatus = leadTimeDetailChangeTo(e.Detail, "status")
			}
			if toStatus != shared.IssueInProgress {
				continue
			}
			if cur, exists := inProgressAt[e.Target]; !exists || t.Before(cur) {
				inProgressAt[e.Target] = t
			}
		}
	}
	queueDurs := make([]int64, 0, len(leadSamples))
	deliverDurs := make([]int64, 0, len(leadSamples))
	for _, s := range leadSamples {
		tin, ok := inProgressAt[s.issue.ID]
		if !ok {
			queueMissing++
			deliverMissing++
			continue
		}
		queueDurs = append(queueDurs, leadTimeClampSeconds(tin.Sub(s.created)))
		deliverDurs = append(deliverDurs, leadTimeClampSeconds(s.closed.Sub(tin)))
	}
	out.Stages.Queue = leadTimeStageStat(queueDurs, queueMissing)
	out.Stages.Deliver = leadTimeStageStat(deliverDurs, deliverMissing)

	// ---- approvals ----
	decidedByKind := map[string][]int64{}
	decidedSamples := make([]leadApprovalCandidate, 0)
	pending := make([]shared.LeadTimePendingApproval, 0)
	for _, c := range approvalsAll {
		if c.decided {
			if !inWindow(c.decidedAt) {
				continue
			}
			decidedByKind[c.kind] = append(decidedByKind[c.kind], c.waitSeconds)
			decidedSamples = append(decidedSamples, c)
			continue
		}
		pending = append(pending, shared.LeadTimePendingApproval{
			Kind:             c.kind,
			RequestMessageID: c.messageID,
			RoomID:           c.roomID,
			IssueID:          c.issueID,
			IssueNumber:      c.issueNumber,
			IssueTitle:       c.issueTitle,
			TaskID:           c.taskID,
			CreatedAt:        c.createdAtRaw,
			WaitSeconds:      c.waitSeconds,
		})
	}
	out.Approvals.Handback = leadTimeApprovalStat(decidedByKind[shared.RequestKindHandback])
	out.Approvals.FinalRollup = leadTimeApprovalStat(decidedByKind[shared.RequestKindFinalRollup])
	out.Approvals.Proposal = leadTimeApprovalStat(decidedByKind[shared.RequestKindProposal])
	sort.SliceStable(pending, func(i, j int) bool {
		if pending[i].WaitSeconds != pending[j].WaitSeconds {
			return pending[i].WaitSeconds > pending[j].WaitSeconds
		}
		if pending[i].CreatedAt != pending[j].CreatedAt {
			return pending[i].CreatedAt < pending[j].CreatedAt
		}
		if pending[i].RequestMessageID != pending[j].RequestMessageID {
			return pending[i].RequestMessageID < pending[j].RequestMessageID
		}
		return pending[i].Kind < pending[j].Kind
	})
	if len(pending) > top {
		pending = pending[:top]
	}
	out.Approvals.PendingTop = pending

	// ---- taskCycle ----
	taskDurs := make([]int64, 0, len(taskSamplesAll))
	taskSamples := make([]leadTaskSample, 0, len(taskSamplesAll))
	for _, s := range taskSamplesAll {
		if inWindow(s.done) {
			taskDurs = append(taskDurs, s.seconds)
			taskSamples = append(taskSamples, s)
		}
	}
	out.TaskCycle = shared.LeadTimeTaskCycle{Count: len(taskDurs), Missing: taskMissing}
	if len(taskDurs) > 0 {
		_, p50, p90, mean := leadTimeStats(taskDurs)
		out.TaskCycle.P50Seconds, out.TaskCycle.P90Seconds, out.TaskCycle.MeanSeconds = p50, p90, mean
	}

	// ---- slowest ----
	slow := make([]shared.LeadTimeSlowItem, 0, len(leadSamples)+len(decidedSamples)+len(taskSamples))
	for _, s := range leadSamples {
		slow = append(slow, shared.LeadTimeSlowItem{
			Kind:        shared.LeadTimeSlowKindLeadTime,
			IssueID:     s.issue.ID,
			IssueNumber: s.issue.Number,
			IssueTitle:  s.issue.Title,
			Seconds:     s.seconds,
			At:          s.issue.ClosedAt,
		})
	}
	for _, c := range decidedSamples {
		slow = append(slow, shared.LeadTimeSlowItem{
			Kind:         shared.LeadTimeSlowKindApproval,
			ApprovalKind: c.kind,
			IssueID:      c.issueID,
			IssueNumber:  c.issueNumber,
			IssueTitle:   c.issueTitle,
			TaskID:       c.taskID,
			Seconds:      c.waitSeconds,
			At:           c.decidedAtRaw,
		})
	}
	for _, s := range taskSamples {
		iss := issueByID[s.task.IssueID]
		slow = append(slow, shared.LeadTimeSlowItem{
			Kind:        shared.LeadTimeSlowKindTaskCycle,
			IssueID:     s.task.IssueID,
			IssueNumber: iss.Number,
			IssueTitle:  iss.Title,
			TaskID:      s.task.ID,
			Seconds:     s.seconds,
			At:          s.task.DoneAt,
		})
	}
	sort.SliceStable(slow, func(i, j int) bool {
		if slow[i].Seconds != slow[j].Seconds {
			return slow[i].Seconds > slow[j].Seconds
		}
		if slow[i].Kind != slow[j].Kind {
			return slow[i].Kind < slow[j].Kind
		}
		if slow[i].IssueID != slow[j].IssueID {
			return slow[i].IssueID < slow[j].IssueID
		}
		if slow[i].TaskID != slow[j].TaskID {
			return slow[i].TaskID < slow[j].TaskID
		}
		return slow[i].At < slow[j].At
	})
	if len(slow) > top {
		slow = slow[:top]
	}
	out.Slowest = slow

	// ---- basis ----
	out.Basis = shared.LeadTimeBasis{
		IssuesTotal:          issuesTotal,
		AcceptedWithClosedAt: out.LeadTime.Count,
		MissingStages:        queueMissing + deliverMissing,
		RequestsDecided:      len(decidedSamples),
		TasksTotal:           tasksTotal,
		TasksWithDoneAt:      out.TaskCycle.Count,
	}
	notes := []string{
		"percentiles are nearest-rank; meanSeconds is rounded to the nearest second",
		"leadTime = accepted issues with closed_at in [from,to): closed_at - created_at (cancelled excluded; acceptance_round>0 uses the latest accepted closed_at)",
		"stages: queue = created_at -> first in_progress, deliver = first in_progress -> closed_at, from audit_log issue.create/issue.update status changes; issues without an in_progress audit count as missing",
		"approvals: decided requests use created_at -> request_decisions.decided_at (decided_at in [from,to)); pendingTop is the current undecided snapshot (not range-filtered), sorted by waitSeconds desc",
		"taskCycle = tasks.done_at - tasks.created_at for done tasks with done_at in [from,to); done tasks without done_at count as missing",
	}
	if unattributed > 0 {
		notes = append(notes, fmt.Sprintf("%d request(s) excluded from the project filter because their target project could not be resolved", unattributed))
	}
	out.Basis.Notes = notes
	return out, nil
}
