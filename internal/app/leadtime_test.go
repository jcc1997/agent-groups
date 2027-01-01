package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func ltPinNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := leadTimeNow
	leadTimeNow = func() time.Time { return now.UTC() }
	t.Cleanup(func() { leadTimeNow = prev })
}

func ltSeedProject(t *testing.T, env *appEnv, id string) {
	t.Helper()
	if err := env.store.CreateProject(context.Background(), shared.Project{
		ID: id, Name: id, Status: shared.ProjectActive,
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("seed project %s: %v", id, err)
	}
}

func ltSeedIssue(t *testing.T, env *appEnv, iss shared.Issue) {
	t.Helper()
	if err := env.store.CreateIssue(context.Background(), iss); err != nil {
		t.Fatalf("seed issue %s: %v", iss.ID, err)
	}
}

func ltSeedTask(t *testing.T, env *appEnv, task shared.Task) {
	t.Helper()
	if err := env.store.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("seed task %s: %v", task.ID, err)
	}
}

func ltSeedRoom(t *testing.T, env *appEnv, id, kind string) {
	t.Helper()
	if err := env.store.CreateRoom(context.Background(), shared.Room{
		ID: id, Kind: kind, Title: id, Status: shared.RoomOpen, CreatedAt: "2026-12-01T00:00:00Z",
	}, nil); err != nil {
		t.Fatalf("seed room %s: %v", id, err)
	}
}

func ltSeedRequestMessage(t *testing.T, env *appEnv, id, roomID string, seq int64, req shared.RequestContent, createdAt string) {
	t.Helper()
	msg := shared.Message{
		ID: id, RoomID: roomID, Seq: seq,
		AuthorID: "author", AuthorKind: shared.AuthorNiuma,
		Content:   shared.Content{shared.RequestPart(req)},
		Kind:      shared.MessageText,
		Data:      json.RawMessage("{}"),
		Mentions:  json.RawMessage("[]"),
		CreatedAt: createdAt,
	}
	if err := env.store.InsertMessage(context.Background(), msg); err != nil {
		t.Fatalf("seed message %s: %v", id, err)
	}
}

func ltSeedDecision(t *testing.T, env *appEnv, requestMessageID, status string, approve bool, decidedAt string) {
	t.Helper()
	rec := shared.RequestDecisionRecord{
		RequestMessageID: requestMessageID,
		Status:           status,
		Approve:          approve,
		DecidedAt:        decidedAt,
		UpdatedAt:        decidedAt,
	}
	if err := env.store.InsertRequestDecision(context.Background(), rec); err != nil {
		t.Fatalf("seed decision %s: %v", requestMessageID, err)
	}
}

func ltBucket(stat shared.LeadTimeStat, at string) *shared.LeadTimeBucketPoint {
	for i := range stat.Buckets {
		if stat.Buckets[i].At == at {
			return &stat.Buckets[i]
		}
	}
	return nil
}

func ltInt64(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestLeadTimeMetricsPercentilesBucketsAndDefaultRange(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ltPinNow(t, now)
	ltSeedProject(t, env, "p1")
	ltSeedProject(t, env, "p2")

	ltSeedIssue(t, env, shared.Issue{ID: "a", ProjectID: "p1", Title: "A", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-02T00:00:00Z", UpdatedAt: "2026-12-02T00:00:10Z", ClosedAt: "2026-12-02T00:00:10Z"}) // 10s
	ltSeedIssue(t, env, shared.Issue{ID: "b", ProjectID: "p1", Title: "B", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-02T01:00:00Z", UpdatedAt: "2026-12-02T01:00:20Z", ClosedAt: "2026-12-02T01:00:20Z"}) // 20s
	ltSeedIssue(t, env, shared.Issue{ID: "c", ProjectID: "p1", Title: "C", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-03T00:00:00Z", UpdatedAt: "2026-12-03T00:00:30Z", ClosedAt: "2026-12-03T00:00:30Z"}) // 30s
	ltSeedIssue(t, env, shared.Issue{ID: "d", ProjectID: "p1", Title: "D", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-04T00:00:00Z", UpdatedAt: "2026-12-04T00:01:40Z", ClosedAt: "2026-12-04T00:01:40Z"}) // 100s
	ltSeedIssue(t, env, shared.Issue{ID: "cancelled", ProjectID: "p1", Title: "X", Status: shared.IssueCancelled,
		CreatedAt: "2026-12-05T00:00:00Z", UpdatedAt: "2026-12-05T01:00:00Z", ClosedAt: "2026-12-05T01:00:00Z"})
	ltSeedIssue(t, env, shared.Issue{ID: "no_closed", ProjectID: "p1", Title: "N", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-06T00:00:00Z", UpdatedAt: "2026-12-06T00:00:00Z"})
	ltSeedIssue(t, env, shared.Issue{ID: "draft", ProjectID: "p1", Title: "Dr", Status: shared.IssueDraft,
		CreatedAt: "2026-12-07T00:00:00Z", UpdatedAt: "2026-12-07T00:00:00Z"})
	ltSeedIssue(t, env, shared.Issue{ID: "other", ProjectID: "p2", Title: "O", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-06T00:00:00Z", UpdatedAt: "2026-12-06T00:00:50Z", ClosedAt: "2026-12-06T00:00:50Z"})

	got, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics: %v", err)
	}
	if got.Range != "30d" || got.Bucket != "day" {
		t.Fatalf("range/bucket = %q/%q, want 30d/day", got.Range, got.Bucket)
	}
	if got.LeadTime.Count != 4 {
		t.Fatalf("leadTime.count = %d, want 4", got.LeadTime.Count)
	}
	// durs [10,20,30,100]: nearest-rank p50 -> rank 2 -> 20; p90 -> rank 4 -> 100.
	if ltInt64(got.LeadTime.P50Seconds) != 20 || ltInt64(got.LeadTime.P90Seconds) != 100 ||
		ltInt64(got.LeadTime.MeanSeconds) != 40 || ltInt64(got.LeadTime.MaxSeconds) != 100 {
		t.Fatalf("leadTime percentiles = %+v, want p50=20 p90=100 mean=40 max=100", got.LeadTime)
	}
	// Timeline runs 2026-12-01 (from day) .. 2026-12-31 = 31 daily buckets.
	if len(got.LeadTime.Buckets) != 31 {
		t.Fatalf("buckets = %d, want 31", len(got.LeadTime.Buckets))
	}
	if b := ltBucket(got.LeadTime, "2026-12-02T00:00:00Z"); b == nil || b.Count != 2 ||
		ltInt64(b.P50Seconds) != 10 || ltInt64(b.P90Seconds) != 20 || ltInt64(b.MeanSeconds) != 15 {
		t.Fatalf("2026-12-02 bucket = %+v, want count=2 p50=10 p90=20 mean=15", b)
	}
	if b := ltBucket(got.LeadTime, "2026-12-03T00:00:00Z"); b == nil || b.Count != 1 || ltInt64(b.P50Seconds) != 30 {
		t.Fatalf("2026-12-03 bucket = %+v, want count=1 p50=30", b)
	}
	if b := ltBucket(got.LeadTime, "2026-12-05T00:00:00Z"); b == nil || b.Count != 0 || b.P50Seconds != nil {
		t.Fatalf("2026-12-05 bucket = %+v, want empty bucket with nil p50", b)
	}
	if got.Basis.IssuesTotal != 7 || got.Basis.AcceptedWithClosedAt != 4 {
		t.Fatalf("basis = %+v, want issuesTotal=7 acceptedWithClosedAt=4", got.Basis)
	}
	if len(got.Slowest) != 4 || got.Slowest[0].Seconds != 100 || got.Slowest[0].Kind != shared.LeadTimeSlowKindLeadTime {
		t.Fatalf("slowest = %+v, want 4 items with 100s leadTime first", got.Slowest)
	}
}

func TestLeadTimeMetricsRangeBoundariesFiltersAndBuckets(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ltPinNow(t, now)
	ltSeedProject(t, env, "p1")
	ltSeedProject(t, env, "p2")

	seed := []shared.Issue{
		{ID: "at_from", ProjectID: "p1", Title: "at from", Status: shared.IssueAccepted,
			CreatedAt: "2026-12-24T00:00:00Z", UpdatedAt: "2026-12-24T12:00:00Z", ClosedAt: "2026-12-24T12:00:00Z"}, // 43200, at from (inclusive)
		{ID: "before_from", ProjectID: "p1", Title: "before", Status: shared.IssueAccepted,
			CreatedAt: "2026-12-23T00:00:00Z", UpdatedAt: "2026-12-24T11:59:59Z", ClosedAt: "2026-12-24T11:59:59Z"}, // before from
		{ID: "at_to", ProjectID: "p1", Title: "at to", Status: shared.IssueAccepted,
			CreatedAt: "2026-12-31T00:00:00Z", UpdatedAt: "2026-12-31T12:00:00Z", ClosedAt: "2026-12-31T12:00:00Z"}, // at to (exclusive)
		{ID: "inside", ProjectID: "p1", Title: "inside", Status: shared.IssueAccepted,
			CreatedAt: "2026-12-30T00:00:00Z", UpdatedAt: "2026-12-30T01:00:00Z", ClosedAt: "2026-12-30T01:00:00Z"}, // 3600
		{ID: "reaccepted", ProjectID: "p1", Title: "reaccepted", Status: shared.IssueAccepted, AcceptanceRound: 2,
			CreatedAt: "2026-12-28T00:00:00Z", UpdatedAt: "2026-12-29T00:00:00Z", ClosedAt: "2026-12-29T00:00:00Z"}, // 86400
		{ID: "old", ProjectID: "p1", Title: "old", Status: shared.IssueAccepted,
			CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:50Z", ClosedAt: "2025-01-01T00:00:50Z"}, // only in all
		{ID: "p2_issue", ProjectID: "p2", Title: "p2", Status: shared.IssueAccepted,
			CreatedAt: "2026-12-29T00:00:00Z", UpdatedAt: "2026-12-29T00:00:10Z", ClosedAt: "2026-12-29T00:00:10Z"}, // filtered out
	}
	for _, iss := range seed {
		ltSeedIssue(t, env, iss)
	}

	got, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1", Range: "7d"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics 7d: %v", err)
	}
	if got.From != "2026-12-24T12:00:00Z" || got.To != "2026-12-31T12:00:00Z" {
		t.Fatalf("window = [%s,%s), want [2026-12-24T12:00:00Z,2026-12-31T12:00:00Z)", got.From, got.To)
	}
	// at_from + inside + reaccepted. durs [3600,43200,86400].
	if got.LeadTime.Count != 3 {
		t.Fatalf("7d count = %d, want 3", got.LeadTime.Count)
	}
	if ltInt64(got.LeadTime.P50Seconds) != 43200 || ltInt64(got.LeadTime.P90Seconds) != 86400 ||
		ltInt64(got.LeadTime.MeanSeconds) != 44400 || ltInt64(got.LeadTime.MaxSeconds) != 86400 {
		t.Fatalf("7d percentiles = %+v, want p50=43200 p90=86400 mean=44400 max=86400", got.LeadTime)
	}
	if len(got.LeadTime.Buckets) != 8 {
		t.Fatalf("7d day buckets = %d, want 8", len(got.LeadTime.Buckets))
	}

	// Weekly buckets align to Monday UTC: 2026-12-21 and 2026-12-28.
	week, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1", Range: "7d", Bucket: "week"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics week: %v", err)
	}
	if len(week.LeadTime.Buckets) != 2 {
		t.Fatalf("week buckets = %d, want 2: %+v", len(week.LeadTime.Buckets), week.LeadTime.Buckets)
	}
	if b := ltBucket(week.LeadTime, "2026-12-21T00:00:00Z"); b == nil || b.Count != 1 {
		t.Fatalf("week 2026-12-21 = %+v, want count=1", b)
	}
	if b := ltBucket(week.LeadTime, "2026-12-28T00:00:00Z"); b == nil || b.Count != 2 {
		t.Fatalf("week 2026-12-28 = %+v, want count=2", b)
	}

	// range=all spans the earliest event and so includes old (and before_from);
	// at_to stays excluded because [from,to) never includes the current instant.
	all, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1", Range: "all"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics all: %v", err)
	}
	if all.LeadTime.Count != 5 {
		t.Fatalf("all count = %d, want 5", all.LeadTime.Count)
	}

	// Invalid filter values are rejected with BAD_ARG.
	for _, f := range []shared.LeadTimeFilter{{Range: "2d"}, {Bucket: "month"}} {
		_, ferr := env.app.LeadTimeMetrics(ctx, f)
		if ferr == nil {
			t.Fatalf("filter %+v: want error", f)
		}
		if e, ok := shared.AsError(ferr); !ok || e.Code != shared.CodeBadArg {
			t.Fatalf("filter %+v error = %v, want BadArg", f, ferr)
		}
	}
}

func TestLeadTimeMetricsStagesFromAudit(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ltPinNow(t, now)
	ltSeedProject(t, env, "p1")

	ltSeedIssue(t, env, shared.Issue{ID: "i1", ProjectID: "p1", Title: "I1", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-20T00:00:00Z", UpdatedAt: "2026-12-21T00:00:00Z", ClosedAt: "2026-12-21T00:00:00Z"})
	ltSeedIssue(t, env, shared.Issue{ID: "i2", ProjectID: "p1", Title: "I2", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-22T00:00:00Z", UpdatedAt: "2026-12-23T00:00:00Z", ClosedAt: "2026-12-23T00:00:00Z"})
	ltSeedIssue(t, env, shared.Issue{ID: "i3", ProjectID: "p1", Title: "I3", Status: shared.IssueAccepted,
		CreatedAt: "2026-12-24T00:00:00Z", UpdatedAt: "2026-12-25T00:00:00Z", ClosedAt: "2026-12-25T00:00:00Z"})

	audits := []shared.AuditEntry{
		{ActorID: "a", Action: "issue.update", Target: "i1", Detail: `{"changes":{"status":{"from":"open","to":"in_progress"}}}`, CreatedAt: "2026-12-20T06:00:00Z"},
		// A later re-entry must not replace the first in_progress time.
		{ActorID: "a", Action: "issue.update", Target: "i1", Detail: `{"changes":{"status":{"from":"accepted","to":"in_progress"}}}`, CreatedAt: "2026-12-20T09:00:00Z"},
		// Created directly in_progress: queue 0.
		{ActorID: "a", Action: "issue.create", Target: "i2", Detail: `{"status":"in_progress"}`, CreatedAt: "2026-12-22T00:00:00Z"},
		// Only non-in_progress transitions for i3 -> both stages missing.
		{ActorID: "a", Action: "issue.update", Target: "i3", Detail: `{"changes":{"status":{"from":"in_progress","to":"accepted"}}}`, CreatedAt: "2026-12-25T00:00:00Z"},
		{ActorID: "a", Action: "issue.update", Target: "i3", Detail: `{"changes":{"title":{"from":"a","to":"b"}}}`, CreatedAt: "2026-12-24T01:00:00Z"},
	}
	for _, e := range audits {
		if err := env.store.InsertAuditEntry(ctx, e); err != nil {
			t.Fatalf("seed audit: %v", err)
		}
	}

	got, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics: %v", err)
	}
	// queue [0, 21600] -> p50=0 (rank 1), p90=21600 (rank 2), mean=10800.
	if got.Stages.Queue.Count != 2 || got.Stages.Queue.Missing != 1 ||
		ltInt64(got.Stages.Queue.P50Seconds) != 0 || ltInt64(got.Stages.Queue.P90Seconds) != 21600 ||
		ltInt64(got.Stages.Queue.MeanSeconds) != 10800 {
		t.Fatalf("stages.queue = %+v, want count=2 missing=1 p50=0 p90=21600 mean=10800", got.Stages.Queue)
	}
	// deliver [64800, 86400] -> p50=64800, p90=86400, mean=75600.
	if got.Stages.Deliver.Count != 2 || got.Stages.Deliver.Missing != 1 ||
		ltInt64(got.Stages.Deliver.P50Seconds) != 64800 || ltInt64(got.Stages.Deliver.P90Seconds) != 86400 ||
		ltInt64(got.Stages.Deliver.MeanSeconds) != 75600 {
		t.Fatalf("stages.deliver = %+v, want count=2 missing=1 p50=64800 p90=86400 mean=75600", got.Stages.Deliver)
	}
	if got.Basis.MissingStages != 2 {
		t.Fatalf("basis.missingStages = %d, want 2", got.Basis.MissingStages)
	}
}

func TestLeadTimeMetricsApprovalsPendingAndSlowest(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ltPinNow(t, now)
	ltSeedProject(t, env, "p1")
	ltSeedProject(t, env, "p2")

	ltSeedIssue(t, env, shared.Issue{ID: "i1", ProjectID: "p1", Title: "I1", Status: shared.IssueDraft,
		CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"})
	ltSeedTask(t, env, shared.Task{ID: "t1", IssueID: "i1", Title: "T1", Status: shared.TaskDone,
		CreatedAt: "2026-12-25T00:00:00Z", UpdatedAt: "2026-12-26T00:00:00Z"}) // done_at -> 86400 cycle
	ltSeedRoom(t, env, "r1", shared.RoomLeader)

	ltSeedRequestMessage(t, env, "m_hb", "r1", 1, shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: "t1"}, "2026-12-27T00:00:00Z")
	ltSeedDecision(t, env, "m_hb", shared.RequestStatusApproved, true, "2026-12-27T06:00:00Z") // 21600
	ltSeedRequestMessage(t, env, "m_fr", "r1", 2, shared.RequestContent{Kind: shared.RequestKindFinalRollup, IssueIDs: []string{"i1"}}, "2026-12-28T00:00:00Z")
	ltSeedDecision(t, env, "m_fr", shared.RequestStatusApproved, true, "2026-12-28T12:00:00Z") // 43200
	ltSeedRequestMessage(t, env, "m_prop", "r1", 3, shared.RequestContent{Kind: shared.RequestKindProposal, ProjectID: "p1"}, "2026-12-29T00:00:00Z")
	ltSeedDecision(t, env, "m_prop", shared.RequestStatusRejected, false, "2026-12-29T01:00:00Z")                                                      // 3600 (rejected still decided)
	ltSeedRequestMessage(t, env, "m_pend_old", "r1", 4, shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: "t1"}, "2026-12-30T00:00:00Z") // pending 129600
	ltSeedRequestMessage(t, env, "m_pend_new", "r1", 5, shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: "t1"}, "2026-12-31T00:00:00Z") // pending 43200
	ltSeedRequestMessage(t, env, "m_withdrawn", "r1", 6, shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: "t1"}, "2026-12-25T00:00:00Z")
	ltSeedDecision(t, env, "m_withdrawn", shared.RequestStatusWithdrawn, false, "2026-12-25T01:00:00Z")

	got, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics: %v", err)
	}
	if got.Approvals.Handback.Count != 1 || ltInt64(got.Approvals.Handback.P50Seconds) != 21600 {
		t.Fatalf("approvals.handback = %+v, want count=1 p50=21600", got.Approvals.Handback)
	}
	if got.Approvals.FinalRollup.Count != 1 || ltInt64(got.Approvals.FinalRollup.P50Seconds) != 43200 {
		t.Fatalf("approvals.finalRollup = %+v, want count=1 p50=43200", got.Approvals.FinalRollup)
	}
	if got.Approvals.Proposal.Count != 1 || ltInt64(got.Approvals.Proposal.P50Seconds) != 3600 {
		t.Fatalf("approvals.proposal = %+v, want count=1 p50=3600", got.Approvals.Proposal)
	}
	if got.Basis.RequestsDecided != 3 {
		t.Fatalf("basis.requestsDecided = %d, want 3 (withdrawn excluded)", got.Basis.RequestsDecided)
	}
	// pendingTop sorted by wait desc: older pending first; withdrawn excluded.
	top := got.Approvals.PendingTop
	if len(top) != 2 || top[0].RequestMessageID != "m_pend_old" || top[0].WaitSeconds != 129600 ||
		top[1].RequestMessageID != "m_pend_new" || top[1].WaitSeconds != 43200 {
		t.Fatalf("pendingTop = %+v, want [m_pend_old 129600, m_pend_new 43200]", top)
	}
	if top[0].Kind != shared.RequestKindHandback || top[0].IssueID != "i1" || top[0].TaskID != "t1" {
		t.Fatalf("pendingTop[0] attribution = %+v, want kind=handback issue=i1 task=t1", top[0])
	}
	if got.TaskCycle.Count != 1 || ltInt64(got.TaskCycle.P50Seconds) != 86400 {
		t.Fatalf("taskCycle = %+v, want count=1 p50=86400", got.TaskCycle)
	}
	// slowest: taskCycle 86400 > approval(final_rollup) 43200 > approval(handback) 21600 > approval(proposal) 3600.
	if len(got.Slowest) != 4 {
		t.Fatalf("slowest = %+v, want 4 items", got.Slowest)
	}
	if got.Slowest[0].Kind != shared.LeadTimeSlowKindTaskCycle || got.Slowest[0].Seconds != 86400 || got.Slowest[0].TaskID != "t1" {
		t.Fatalf("slowest[0] = %+v, want taskCycle 86400 t1", got.Slowest[0])
	}
	if got.Slowest[1].Kind != shared.LeadTimeSlowKindApproval || got.Slowest[1].ApprovalKind != shared.RequestKindFinalRollup ||
		got.Slowest[1].Seconds != 43200 {
		t.Fatalf("slowest[1] = %+v, want approval final_rollup 43200", got.Slowest[1])
	}

	// Top bounds both slowest and pendingTop.
	limited, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1", Top: 1})
	if err != nil {
		t.Fatalf("LeadTimeMetrics top=1: %v", err)
	}
	if len(limited.Slowest) != 1 || limited.Slowest[0].Seconds != 86400 {
		t.Fatalf("top=1 slowest = %+v, want [86400]", limited.Slowest)
	}
	if len(limited.Approvals.PendingTop) != 1 || limited.Approvals.PendingTop[0].RequestMessageID != "m_pend_old" {
		t.Fatalf("top=1 pendingTop = %+v, want [m_pend_old]", limited.Approvals.PendingTop)
	}

	// Project filter excludes requests whose target issue lives in another project.
	empty, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p2"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics p2: %v", err)
	}
	if empty.Approvals.Handback.Count != 0 || len(empty.Approvals.PendingTop) != 0 {
		t.Fatalf("p2 approvals = %+v / pendingTop = %+v, want none", empty.Approvals.Handback, empty.Approvals.PendingTop)
	}
}

func TestLeadTimeMetricsEmptyAndTaskCycleMissing(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ltPinNow(t, now)
	ltSeedProject(t, env, "p1")

	empty, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1", Range: "all"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics empty: %v", err)
	}
	if empty.LeadTime.Count != 0 || empty.LeadTime.P50Seconds != nil || empty.LeadTime.P90Seconds != nil ||
		empty.LeadTime.MeanSeconds != nil || empty.LeadTime.MaxSeconds != nil {
		t.Fatalf("empty leadTime = %+v, want count=0 and nil percentiles", empty.LeadTime)
	}
	if len(empty.LeadTime.Buckets) != 0 || len(empty.Slowest) != 0 || len(empty.Approvals.PendingTop) != 0 {
		t.Fatalf("empty aggregate should have no buckets/slowest/pending: %+v", empty)
	}
	if len(empty.Basis.Notes) == 0 {
		t.Fatalf("basis.notes should explain the methodology")
	}
	if empty.Basis.IssuesTotal != 0 || empty.Basis.TasksTotal != 0 {
		t.Fatalf("empty basis = %+v, want zero totals", empty.Basis)
	}

	ltSeedIssue(t, env, shared.Issue{ID: "i1", ProjectID: "p1", Title: "I1", Status: shared.IssueOpen,
		CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"})
	ltSeedTask(t, env, shared.Task{ID: "t_in", IssueID: "i1", Title: "in", Status: shared.TaskDone,
		CreatedAt: "2026-12-28T00:00:00Z", UpdatedAt: "2026-12-29T00:00:00Z"}) // 86400, in 7d
	ltSeedTask(t, env, shared.Task{ID: "t_missing", IssueID: "i1", Title: "missing", Status: shared.TaskDone,
		CreatedAt: "2026-12-20T00:00:00Z", UpdatedAt: "2026-12-21T00:00:00Z"})
	if _, derr := env.db.Exec(`UPDATE tasks SET done_at = NULL WHERE id = ?`, "t_missing"); derr != nil {
		t.Fatalf("clear done_at: %v", derr)
	}
	ltSeedTask(t, env, shared.Task{ID: "t_open", IssueID: "i1", Title: "open", Status: shared.TaskInProgress,
		CreatedAt: "2026-12-20T00:00:00Z", UpdatedAt: "2026-12-20T00:00:00Z"})
	ltSeedTask(t, env, shared.Task{ID: "t_old", IssueID: "i1", Title: "old", Status: shared.TaskDone,
		CreatedAt: "2026-11-01T00:00:00Z", UpdatedAt: "2026-11-02T00:00:00Z"}) // done outside 7d

	got, err := env.app.LeadTimeMetrics(ctx, shared.LeadTimeFilter{ProjectID: "p1", Range: "7d"})
	if err != nil {
		t.Fatalf("LeadTimeMetrics: %v", err)
	}
	if got.TaskCycle.Count != 1 || ltInt64(got.TaskCycle.P50Seconds) != 86400 || got.TaskCycle.Missing != 1 {
		t.Fatalf("taskCycle = %+v, want count=1 p50=86400 missing=1", got.TaskCycle)
	}
	if got.Basis.TasksTotal != 4 || got.Basis.TasksWithDoneAt != 1 {
		t.Fatalf("basis = %+v, want tasksTotal=4 tasksWithDoneAt=1", got.Basis)
	}
}
