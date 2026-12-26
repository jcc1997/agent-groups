package work

import (
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestDescribeOwnerProjection(t *testing.T) {
	leader := shared.Agent{ID: "leader-a", Role: shared.RoleLeader, Name: "Alice", Status: shared.AgentIdle}
	leaderRunning := leader
	leaderRunning.Status = shared.AgentRunning
	archived := leader
	archived.Status = shared.AgentArchived
	worker := shared.Agent{ID: "worker-x", Role: shared.RoleNiuma, Name: "X", Status: shared.AgentIdle}
	tasks := []shared.Task{
		{ID: "t1", Status: shared.TaskInProgress},
		{ID: "t2", Status: shared.TaskBlocked},
		{ID: "t3", Status: shared.TaskInProgress},
		{ID: "t4", Status: shared.TaskDone},
	}
	noInProgress := []shared.Task{
		{ID: "t2", Status: shared.TaskBlocked},
		{ID: "t4", Status: shared.TaskDone},
	}

	cases := []struct {
		name       string
		ownerID    string
		owner      shared.Agent
		ownerFound bool
		tasks      []shared.Task
		want       OwnerSnapshot
	}{
		{
			name:  "unowned",
			tasks: noInProgress,
			want:  OwnerSnapshot{OwnerStatus: OwnerStatusNone},
		},
		{
			name:    "active idle with in-progress tasks",
			ownerID: "leader-a", owner: leader, ownerFound: true, tasks: tasks,
			want: OwnerSnapshot{
				OwnerStatus: OwnerStatusActive, OwnerName: "Alice",
				InFlight: true, InFlightTaskIDs: []string{"t1", "t3"}, InFlightTaskCount: 2,
			},
		},
		{
			name:    "active running with in-progress tasks",
			ownerID: "leader-a", owner: leaderRunning, ownerFound: true, tasks: tasks,
			want: OwnerSnapshot{
				OwnerStatus: OwnerStatusActive, OwnerName: "Alice", OwnerRunning: true,
				InFlight: true, InFlightTaskIDs: []string{"t1", "t3"}, InFlightTaskCount: 2,
			},
		},
		{
			// ownerRunning is informational: running without in_progress work is
			// not in flight and does not trigger the ownership guard.
			name:    "active running without in-progress tasks",
			ownerID: "leader-a", owner: leaderRunning, ownerFound: true, tasks: noInProgress,
			want: OwnerSnapshot{
				OwnerStatus: OwnerStatusActive, OwnerName: "Alice",
				OwnerRunning: true,
			},
		},
		{
			name:    "active idle without in-progress tasks",
			ownerID: "leader-a", owner: leader, ownerFound: true, tasks: noInProgress,
			want: OwnerSnapshot{OwnerStatus: OwnerStatusActive, OwnerName: "Alice"},
		},
		{
			name:    "archived owner keeps in-progress evidence",
			ownerID: "leader-a", owner: archived, ownerFound: true, tasks: tasks,
			want: OwnerSnapshot{
				OwnerStatus: OwnerStatusArchived, OwnerName: "Alice",
				InFlight: true, InFlightTaskIDs: []string{"t1", "t3"}, InFlightTaskCount: 2,
			},
		},
		{
			name:    "left owner missing agent record",
			ownerID: "proud-james", ownerFound: false, tasks: tasks,
			want: OwnerSnapshot{
				OwnerStatus: OwnerStatusLeft,
				InFlight:    true, InFlightTaskIDs: []string{"t1", "t3"}, InFlightTaskCount: 2,
			},
		},
		{
			name:    "left owner non-leader agent is not active",
			ownerID: "worker-x", owner: worker, ownerFound: true, tasks: noInProgress,
			want: OwnerSnapshot{OwnerStatus: OwnerStatusLeft, OwnerName: "X"},
		},
		{
			name:  "unowned with in-progress tasks is in flight from the task",
			tasks: tasks,
			want: OwnerSnapshot{
				OwnerStatus: OwnerStatusNone,
				InFlight:    true, InFlightTaskIDs: []string{"t1", "t3"}, InFlightTaskCount: 2,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DescribeOwner(tc.ownerID, tc.owner, tc.ownerFound, tc.tasks)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("DescribeOwner = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestApplyOwnerSnapshot(t *testing.T) {
	var req shared.Issue
	snap := OwnerSnapshot{
		OwnerStatus: OwnerStatusActive, OwnerName: "Alice", OwnerRunning: true,
		InFlight: true, InFlightTaskIDs: []string{"t1"}, InFlightTaskCount: 1,
	}
	ApplyOwnerSnapshot(&req, snap)
	if req.OwnerStatus != OwnerStatusActive || req.OwnerName != "Alice" || !req.OwnerRunning ||
		!req.InFlight || req.InFlightTaskCount != 1 || !reflect.DeepEqual(req.InFlightTaskIDs, []string{"t1"}) {
		t.Fatalf("ApplyOwnerSnapshot = %+v", req)
	}
	// The projection owns a copy of the id slice.
	snap.InFlightTaskIDs[0] = "mutated"
	if req.InFlightTaskIDs[0] != "t1" {
		t.Fatalf("ApplyOwnerSnapshot aliased the task id slice: %v", req.InFlightTaskIDs)
	}
}

func ownerBase() OwnerChange {
	return OwnerChange{
		IssueID:           "iss_owner_1",
		ActorID:           "leader-b",
		ActorRole:         shared.RoleLeader,
		Action:            OwnerActionClaim,
		CurrentOwnerID:    "leader-a",
		CurrentOwnerName:  "Alice",
		CurrentOwnerState: OwnerStatusActive,
		InFlight:          true,
		InFlightTaskIDs:   []string{"task_1"},
		InFlightTaskCount: 1,
		TargetOwnerID:     "leader-b",
	}
}

func requireOwnerErr(t *testing.T, err *shared.Error, code, msgContains, hintContains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want error %s, got nil", code)
	}
	if err.Code != code {
		t.Fatalf("error code = %q, want %q (%v)", err.Code, code, err)
	}
	if msgContains != "" && !strings.Contains(err.Message, msgContains) {
		t.Fatalf("error message = %q, want containing %q", err.Message, msgContains)
	}
	if hintContains != "" && !strings.Contains(err.Hint, hintContains) {
		t.Fatalf("error hint = %q, want containing %q", err.Hint, hintContains)
	}
}

func TestInFlightProtectedErrorDetails(t *testing.T) {
	c := ownerBase()
	c.OwnerRunning = true
	err := InFlightProtectedError(c)
	requireOwnerErr(t, err, shared.CodeForbidden, "in-flight", "Boss")
	if !strings.Contains(err.Message, "Alice (leader-a)") || !strings.Contains(err.Message, "1 in-progress task(s): task_1") {
		t.Fatalf("message lacks owner/in-flight detail: %q", err.Message)
	}
	if strings.Contains(err.Message, "owner agent is currently running") {
		t.Fatalf("message wrongly uses ownerRunning as the in-flight reason: %q", err.Message)
	}
	if !strings.Contains(err.Hint, "/api/v1/issues/iss_owner_1/owner") || !strings.Contains(err.Hint, "scope") {
		t.Fatalf("hint lacks Boss override path/scope: %q", err.Hint)
	}
	details, ok := err.Details.(map[string]any)
	if !ok {
		t.Fatalf("details = %#v", err.Details)
	}
	if details["protected"] != true || details["ownerAgentId"] != "leader-a" || details["inFlight"] != true ||
		details["ownerStatus"] != OwnerStatusActive || details["inFlightTaskCount"] != 1 || details["ownerRunning"] != true {
		t.Fatalf("details = %#v", details)
	}
	override, _ := details["bossOverride"].(map[string]any)
	if override["method"] != "POST" || override["path"] != "/api/v1/issues/iss_owner_1/owner" {
		t.Fatalf("override details = %#v", details["bossOverride"])
	}
}

func TestAuthorizeOwnerChangeCoSOnlyMatrix(t *testing.T) {
	t.Run("leaders are denied all ownership actions in every state", func(t *testing.T) {
		cases := []struct {
			name       string
			ownerID    string
			ownerState string
			inFlight   bool
			action     string
			target     string
		}{
			{"claim self active in-flight other", "leader-a", OwnerStatusActive, true, OwnerActionClaim, "leader-b"},
			{"claim self unowned", "", OwnerStatusNone, false, OwnerActionClaim, "leader-b"},
			{"claim self stale in-flight", "leader-a", OwnerStatusLeft, true, OwnerActionClaim, "leader-b"},
			{"transfer own active in-flight", "leader-b", OwnerStatusActive, true, OwnerActionTransfer, "leader-c"},
			{"release own active in-flight", "leader-b", OwnerStatusActive, true, OwnerActionRelease, ""},
			{"transfer active non-in-flight", "leader-a", OwnerStatusActive, false, OwnerActionTransfer, "leader-c"},
			{"release unowned", "", OwnerStatusNone, false, OwnerActionRelease, ""},
			{"claim other leader", "leader-a", OwnerStatusActive, false, OwnerActionClaim, "leader-c"},
		}
		for _, tc := range cases {
			c := ownerBase()
			c.ActorID, c.ActorRole = "leader-b", shared.RoleLeader
			c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = tc.ownerID, "", tc.ownerState
			c.InFlight = tc.inFlight
			if !tc.inFlight {
				c.InFlightTaskIDs, c.InFlightTaskCount = nil, 0
			}
			c.Action, c.TargetOwnerID = tc.action, tc.target
			err := AuthorizeOwnerChange(c)
			requireOwnerErr(t, err, shared.CodeToolForbidden, "only allowed for the cos", "")
		}
	})
	t.Run("niuma is denied with TOOL_FORBIDDEN", func(t *testing.T) {
		c := ownerBase()
		c.ActorID, c.ActorRole = "worker-1", shared.RoleNiuma
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.InFlight = false
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeToolForbidden, "only allowed for the cos", "")
	})
	t.Run("cos may change ownership in flight, non-in-flight and stale states", func(t *testing.T) {
		cases := []struct {
			name       string
			ownerID    string
			ownerState string
			inFlight   bool
			action     string
			target     string
		}{
			// Old in-flight guard no longer blocks the CoS (PRD 5.3).
			{"claim active in-flight other", "leader-a", OwnerStatusActive, true, OwnerActionClaim, "leader-b"},
			{"transfer active in-flight other", "leader-a", OwnerStatusActive, true, OwnerActionTransfer, "leader-c"},
			{"release active in-flight other", "leader-a", OwnerStatusActive, true, OwnerActionRelease, ""},
			{"claim active non-in-flight", "leader-a", OwnerStatusActive, false, OwnerActionClaim, "leader-c"},
			{"transfer active non-in-flight", "leader-a", OwnerStatusActive, false, OwnerActionTransfer, "leader-c"},
			{"release active non-in-flight", "leader-a", OwnerStatusActive, false, OwnerActionRelease, ""},
			{"claim unowned", "", OwnerStatusNone, false, OwnerActionClaim, "leader-c"},
			{"claim stale in-flight", "leader-a", OwnerStatusLeft, true, OwnerActionClaim, "leader-c"},
			{"transfer stale in-flight", "leader-a", OwnerStatusArchived, true, OwnerActionTransfer, "leader-c"},
			{"release stale in-flight", "leader-a", OwnerStatusArchived, true, OwnerActionRelease, ""},
			{"release unowned no-op", "", OwnerStatusNone, true, OwnerActionRelease, ""},
		}
		for _, tc := range cases {
			c := ownerBase()
			c.ActorID, c.ActorRole = "cos-1", shared.RoleCoS
			c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = tc.ownerID, "", tc.ownerState
			c.InFlight = tc.inFlight
			if !tc.inFlight {
				c.InFlightTaskIDs, c.InFlightTaskCount = nil, 0
			}
			c.Action, c.TargetOwnerID = tc.action, tc.target
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
		}
	})
	t.Run("cos argument validation", func(t *testing.T) {
		c := ownerBase()
		c.ActorID, c.ActorRole = "cos-1", shared.RoleCoS
		c.Action = "steal"
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "action must be claim, transfer, or release", "")

		c = ownerBase()
		c.ActorID, c.ActorRole = "cos-1", shared.RoleCoS
		c.Action = OwnerActionRelease
		c.TargetOwnerID = "leader-b"
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "release takes no ownerAgentId", "")

		c = ownerBase()
		c.ActorID, c.ActorRole = "cos-1", shared.RoleCoS
		c.Action = OwnerActionTransfer
		c.TargetOwnerID = ""
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "ownerAgentId is required for transfer", "")

		c = ownerBase()
		c.ActorID, c.ActorRole = "cos-1", shared.RoleCoS
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.Action = OwnerActionClaim
		c.TargetOwnerID = ""
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "claim requires an owner", "")
	})
	t.Run("Boss override bypasses actor rules and the old guard", func(t *testing.T) {
		c := ownerBase()
		c.ActorID, c.ActorRole = shared.BossMemberID, shared.RoleBoss
		c.Action = OwnerActionTransfer
		c.TargetOwnerID = "leader-c"
		c.Override = true
		if err := AuthorizeOwnerChange(c); err != nil {
			t.Fatalf("Boss override: %v", err)
		}
	})
}

func TestValidateOwnerOverride(t *testing.T) {
	requireOwnerErr(t, ValidateOwnerOverride("", "in-flight"), shared.CodeBadArg, "reason is required", "")
	requireOwnerErr(t, ValidateOwnerOverride("reassign", ""), shared.CodeBadArg, "scope is required", "")
	requireOwnerErr(t, ValidateOwnerOverride(strings.Repeat("x", 2001), "in-flight"), shared.CodeBadArg, "reason is too long", "")
	requireOwnerErr(t, ValidateOwnerOverride("reassign", strings.Repeat("x", 201)), shared.CodeBadArg, "scope is too long", "")
	if err := ValidateOwnerOverride("reassign because owner is stuck", "in-flight"); err != nil {
		t.Fatalf("valid override: %v", err)
	}
}

func TestOwnerAuditActions(t *testing.T) {
	got := OwnerAuditActions()
	want := []string{AuditIssueClaim, AuditIssueTransfer, AuditIssueRelease, AuditIssueOverride}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OwnerAuditActions = %v, want %v", got, want)
	}
	if AuditActionFor(OwnerActionClaim, false) != AuditIssueClaim ||
		AuditActionFor(OwnerActionTransfer, false) != AuditIssueTransfer ||
		AuditActionFor(OwnerActionRelease, false) != AuditIssueRelease ||
		AuditActionFor(OwnerActionRelease, true) != AuditIssueOverride ||
		AuditActionFor("bogus", false) != "" {
		t.Fatalf("AuditActionFor mapping mismatch")
	}
}
