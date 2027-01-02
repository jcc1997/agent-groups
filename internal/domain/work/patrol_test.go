package work

import (
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestPatrolRuleConstants(t *testing.T) {
	want := map[string]string{
		PatrolRuleReadyUnclaimed:   "ready_unclaimed",
		PatrolRuleTaskIdle:         "task_idle",
		PatrolRuleTaskStale:        "task_stale",
		PatrolRulePendingOverdue:   "pending_overdue",
		PatrolRuleAgentUnrecovered: "agent_unrecovered",
		PatrolRuleNoticeBacklog:    "notice_backlog",
		PatrolRuleReleaseStalled:   "release_stalled",
	}
	for got, expected := range want {
		if got != expected {
			t.Errorf("rule constant = %q, want %q", got, expected)
		}
	}
	if PatrolKey(PatrolRuleTaskIdle, "task_1") != "task_idle:task_1" {
		t.Errorf("PatrolKey = %q", PatrolKey(PatrolRuleTaskIdle, "task_1"))
	}
}

func TestDefaultPatrolThresholds(t *testing.T) {
	d := DefaultPatrolThresholds()
	if d.ReadyAfter != 30*time.Minute || d.TaskIdleAfter != 15*time.Minute || d.TaskStaleAfter != 2*time.Hour ||
		d.PendingAfter != 30*time.Minute || d.AgentAfter != 10*time.Minute || d.NoticeBacklogAfter != 30*time.Minute ||
		d.NoticeBacklogCount != 5 || d.ReleaseAfter != 30*time.Minute {
		t.Fatalf("unexpected defaults: %+v", d)
	}
}

func TestPatrolThresholdsWithDefaults(t *testing.T) {
	got := (PatrolThresholds{}).WithDefaults()
	if got != DefaultPatrolThresholds() {
		t.Fatalf("zero value WithDefaults = %+v, want %+v", got, DefaultPatrolThresholds())
	}
	got = PatrolThresholds{
		ReadyAfter:         10 * time.Minute,
		NoticeBacklogCount: 3,
		TaskStaleAfter:     -time.Minute,
	}.WithDefaults()
	if got.ReadyAfter != 10*time.Minute || got.NoticeBacklogCount != 3 {
		t.Errorf("explicit values not preserved: %+v", got)
	}
	if got.TaskIdleAfter != 15*time.Minute || got.TaskStaleAfter != 2*time.Hour || got.PendingAfter != 30*time.Minute ||
		got.AgentAfter != 10*time.Minute || got.NoticeBacklogAfter != 30*time.Minute || got.ReleaseAfter != 30*time.Minute {
		t.Errorf("unset/negative values not defaulted: %+v", got)
	}
}

func TestPatrolOverdue(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	after := 30 * time.Minute
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }

	cases := []struct {
		name string
		at   string
		want bool
	}{
		{"29m59s ago is not overdue", at(30*time.Minute - time.Second), false},
		{"exactly after is overdue", at(30 * time.Minute), true},
		{"30m01s ago is overdue", at(30*time.Minute + time.Second), true},
		{"in the future is not overdue", at(-time.Minute), false},
		{"empty is false", "", false},
		{"invalid is false", "not-a-time", false},
		{"date only is false", "2026-01-02", false},
	}
	for _, tc := range cases {
		if got := PatrolOverdue(tc.at, now, after); got != tc.want {
			t.Errorf("%s: PatrolOverdue(%q) = %v, want %v", tc.name, tc.at, got, tc.want)
		}
	}
	// Offset timestamps parse as instants regardless of zone formatting.
	if !PatrolOverdue("2026-01-02T19:30:00+08:00", now, 30*time.Minute) {
		t.Error("equivalent zone timestamp should be overdue")
	}
}

func TestPatrolInQuietWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 2, h, m, 0, 0, time.Local) }

	cases := []struct {
		name   string
		now    time.Time
		window string
		want   bool
	}{
		{"inside", at(12, 30), "12:00-13:00", true},
		{"start minute included", at(12, 0), "12:00-13:00", true},
		{"end minute excluded", at(13, 0), "12:00-13:00", false},
		{"one minute before start", at(11, 59), "12:00-13:00", false},
		{"one minute before end", at(12, 59), "12:00-13:00", true},
		{"cross-midnight inside evening", at(23, 30), "23:00-08:00", true},
		{"cross-midnight at start", at(23, 0), "23:00-08:00", true},
		{"cross-midnight inside morning", at(7, 59), "23:00-08:00", true},
		{"cross-midnight at end", at(8, 0), "23:00-08:00", false},
		{"cross-midnight daytime outside", at(12, 0), "23:00-08:00", false},
		{"empty window", at(12, 0), "", false},
		{"wrong shape", at(12, 0), "12:00", false},
		{"extra hyphen", at(12, 0), "12:00-13:00-14:00", false},
		{"non-numeric", at(12, 0), "ab:cd-13:00", false},
		{"single digit hour", at(12, 0), "9:00-13:00", false},
		{"hour out of range", at(12, 0), "24:00-25:00", false},
		{"minute out of range", at(12, 0), "12:60-13:00", false},
		{"start equals end", at(12, 0), "12:00-12:00", false},
		{"wide window inside", at(23, 58), "00:00-23:59", true},
		{"wide window end excluded", at(23, 59), "00:00-23:59", false},
		{"early morning inside narrow window", at(0, 0), "00:00-00:01", true},
		{"early morning end excluded", at(0, 1), "00:00-00:01", false},
	}
	for _, tc := range cases {
		if got := PatrolInQuietWindow(tc.now, tc.window); got != tc.want {
			t.Errorf("%s: PatrolInQuietWindow(%s, %q) = %v, want %v",
				tc.name, tc.now.Format("15:04"), tc.window, got, tc.want)
		}
	}
	// The window is evaluated in now's own Location.
	utc := time.Date(2026, 1, 2, 23, 30, 0, 0, time.UTC)
	if !PatrolInQuietWindow(utc, "23:00-08:00") {
		t.Error("UTC now should match quiet window in its own location")
	}
}

func TestPatrolManagerUsable(t *testing.T) {
	statuses := []struct {
		status string
		want   bool
	}{
		{shared.AgentStarting, true},
		{shared.AgentIdle, true},
		{shared.AgentRunning, true},
		{shared.AgentStalled, false},
		{shared.AgentError, false},
		{shared.AgentStopped, false},
		{shared.AgentCreated, false},
		{shared.AgentArchived, false},
		{"", false},
	}
	for _, tc := range statuses {
		a := shared.Agent{ID: "a", Status: tc.status}
		if got := PatrolManagerUsable(a); got != tc.want {
			t.Errorf("status %q: usable = %v, want %v", tc.status, got, tc.want)
		}
		if tc.want {
			a.ArchivedAt = "2026-01-02T00:00:00Z"
			if PatrolManagerUsable(a) {
				t.Errorf("status %q archived: usable should be false", tc.status)
			}
		}
	}
}

func TestPatrolEscalateRoutingMatrix(t *testing.T) {
	const cosID = "cos-1"
	usableLeader := shared.Agent{ID: "leader-ok", Role: shared.RoleLeader, Status: shared.AgentIdle}
	makeLeader := func(id, status, archivedAt string) shared.Agent {
		return shared.Agent{ID: id, Role: shared.RoleLeader, Status: status, ArchivedAt: archivedAt}
	}
	niuma := shared.Agent{ID: "n-1", Role: shared.RoleNiuma, Status: shared.AgentRunning}
	setLeader := func(a shared.Agent, leaderID string) shared.Agent { a.LeaderID = leaderID; return a }

	cases := []struct {
		name  string
		agent shared.Agent
		byID  map[string]shared.Agent
		want  string
	}{
		{
			name:  "niuma to usable leader",
			agent: setLeader(niuma, "leader-ok"),
			byID:  map[string]shared.Agent{"leader-ok": usableLeader},
			want:  "leader-ok",
		},
		{
			name:  "niuma with missing leader goes to cos",
			agent: setLeader(niuma, "leader-missing"),
			byID:  map[string]shared.Agent{"leader-ok": usableLeader},
			want:  cosID,
		},
		{
			name:  "niuma with empty leader goes to cos",
			agent: niuma,
			byID:  map[string]shared.Agent{"leader-ok": usableLeader},
			want:  cosID,
		},
		{
			name:  "niuma leader error goes to cos",
			agent: setLeader(niuma, "l"),
			byID:  map[string]shared.Agent{"l": makeLeader("l", shared.AgentError, "")},
			want:  cosID,
		},
		{
			name:  "niuma leader stalled goes to cos",
			agent: setLeader(niuma, "l"),
			byID:  map[string]shared.Agent{"l": makeLeader("l", shared.AgentStalled, "")},
			want:  cosID,
		},
		{
			name:  "niuma leader stopped goes to cos",
			agent: setLeader(niuma, "l"),
			byID:  map[string]shared.Agent{"l": makeLeader("l", shared.AgentStopped, "")},
			want:  cosID,
		},
		{
			name:  "niuma leader archived goes to cos",
			agent: setLeader(niuma, "l"),
			byID:  map[string]shared.Agent{"l": makeLeader("l", shared.AgentIdle, "2026-01-01T00:00:00Z")},
			want:  cosID,
		},
		{
			name:  "niuma leader starting is usable",
			agent: setLeader(niuma, "l"),
			byID:  map[string]shared.Agent{"l": makeLeader("l", shared.AgentStarting, "")},
			want:  "l",
		},
		{
			name:  "niuma leader running is usable",
			agent: setLeader(niuma, "l"),
			byID:  map[string]shared.Agent{"l": makeLeader("l", shared.AgentRunning, "")},
			want:  "l",
		},
		{
			name:  "leader goes to cos",
			agent: usableLeader,
			byID:  map[string]shared.Agent{"leader-ok": usableLeader},
			want:  cosID,
		},
		{
			name:  "cos is never reminded",
			agent: shared.Agent{ID: cosID, Role: shared.RoleCoS, Status: shared.AgentRunning},
			byID:  map[string]shared.Agent{"leader-ok": usableLeader},
			want:  "",
		},
		{
			name:  "unknown role is not reminded",
			agent: shared.Agent{ID: "x", Role: "other", Status: shared.AgentRunning},
			byID:  map[string]shared.Agent{},
			want:  "",
		},
	}
	for _, tc := range cases {
		if got := PatrolEscalate(tc.agent, tc.byID, cosID); got != tc.want {
			t.Errorf("%s: PatrolEscalate = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPatrolTaskTarget(t *testing.T) {
	const cosID = "cos-1"
	leader := shared.Agent{ID: "leader-ok", Role: shared.RoleLeader, Status: shared.AgentIdle}
	niuma := shared.Agent{ID: "n-1", Role: shared.RoleNiuma, LeaderID: "leader-ok", Status: shared.AgentRunning}
	byID := map[string]shared.Agent{"leader-ok": leader, "n-1": niuma}

	if got := PatrolTaskTarget(shared.Task{OwnerAgentID: "n-1"}, byID, cosID); got != "leader-ok" {
		t.Errorf("niuma task owner = %q, want leader-ok", got)
	}
	if got := PatrolTaskTarget(shared.Task{OwnerAgentID: ""}, byID, cosID); got != cosID {
		t.Errorf("empty owner = %q, want cos", got)
	}
	if got := PatrolTaskTarget(shared.Task{OwnerAgentID: "ghost"}, byID, cosID); got != cosID {
		t.Errorf("missing owner = %q, want cos", got)
	}
	if got := PatrolTaskTarget(shared.Task{OwnerAgentID: "leader-ok"}, byID, cosID); got != cosID {
		t.Errorf("leader-owned task = %q, want cos", got)
	}
	// A niuma whose leader is unusable falls back to the CoS.
	badLeader := shared.Agent{ID: "leader-bad", Role: shared.RoleLeader, Status: shared.AgentStalled}
	niuma2 := shared.Agent{ID: "n-2", Role: shared.RoleNiuma, LeaderID: "leader-bad", Status: shared.AgentRunning}
	byID2 := map[string]shared.Agent{"leader-bad": badLeader, "n-2": niuma2}
	if got := PatrolTaskTarget(shared.Task{OwnerAgentID: "n-2"}, byID2, cosID); got != cosID {
		t.Errorf("task owned by niuma under stalled leader = %q, want cos", got)
	}
}

func TestPatrolIssueOwnerTarget(t *testing.T) {
	const cosID = "cos-1"
	leader := shared.Agent{ID: "leader-ok", Role: shared.RoleLeader, Status: shared.AgentIdle}
	stalled := shared.Agent{ID: "leader-stalled", Role: shared.RoleLeader, Status: shared.AgentStalled}
	archived := shared.Agent{ID: "leader-archived", Role: shared.RoleLeader, Status: shared.AgentIdle, ArchivedAt: "2026-01-01T00:00:00Z"}
	byID := map[string]shared.Agent{
		"leader-ok":       leader,
		"leader-stalled":  stalled,
		"leader-archived": archived,
	}

	if got := PatrolIssueOwnerTarget(shared.Issue{OwnerAgentID: "leader-ok"}, byID, cosID); got != "leader-ok" {
		t.Errorf("usable owner = %q, want leader-ok", got)
	}
	if got := PatrolIssueOwnerTarget(shared.Issue{OwnerAgentID: ""}, byID, cosID); got != cosID {
		t.Errorf("empty owner = %q, want cos", got)
	}
	if got := PatrolIssueOwnerTarget(shared.Issue{OwnerAgentID: "ghost"}, byID, cosID); got != cosID {
		t.Errorf("missing owner = %q, want cos", got)
	}
	if got := PatrolIssueOwnerTarget(shared.Issue{OwnerAgentID: "leader-stalled"}, byID, cosID); got != cosID {
		t.Errorf("stalled owner = %q, want cos", got)
	}
	if got := PatrolIssueOwnerTarget(shared.Issue{OwnerAgentID: "leader-archived"}, byID, cosID); got != cosID {
		t.Errorf("archived owner = %q, want cos", got)
	}
}

func TestPatrolCooldownActive(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	cooldown := 30 * time.Minute
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }

	cases := []struct {
		name string
		last string
		want bool
	}{
		{"just notified is cooling down", at(0), true},
		{"29m59s ago still cooling down", at(30*time.Minute - time.Second), true},
		{"exactly cooldown is not active", at(30 * time.Minute), false},
		{"31m ago is not active", at(31 * time.Minute), false},
		{"empty is false", "", false},
		{"invalid is false", "yesterday", false},
	}
	for _, tc := range cases {
		if got := PatrolCooldownActive(tc.last, now, cooldown); got != tc.want {
			t.Errorf("%s: PatrolCooldownActive(%q) = %v, want %v", tc.name, tc.last, got, tc.want)
		}
	}
}
