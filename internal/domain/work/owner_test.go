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
	var req shared.Requirement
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
		RequirementID:     "req_owner_1",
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

func TestAuthorizeOwnerChangeInFlightGuard(t *testing.T) {
	t.Run("leader denied claim in-flight with owner and reason", func(t *testing.T) {
		c := ownerBase()
		err := AuthorizeOwnerChange(c)
		requireOwnerErr(t, err, shared.CodeForbidden, "in-flight", "Boss")
		if !strings.Contains(err.Message, "Alice (leader-a)") || !strings.Contains(err.Message, "1 in-progress task(s): task_1") {
			t.Fatalf("message lacks owner/in-flight detail: %q", err.Message)
		}
		if !strings.Contains(err.Hint, "/api/v1/requirements/req_owner_1/owner") || !strings.Contains(err.Hint, "scope") {
			t.Fatalf("hint lacks Boss override path/scope: %q", err.Hint)
		}
		details, ok := err.Details.(map[string]any)
		if !ok {
			t.Fatalf("details = %#v", err.Details)
		}
		if details["protected"] != true || details["ownerAgentId"] != "leader-a" || details["inFlight"] != true ||
			details["ownerStatus"] != OwnerStatusActive || details["inFlightTaskCount"] != 1 {
			t.Fatalf("details = %#v", details)
		}
		override, _ := details["bossOverride"].(map[string]any)
		if override["method"] != "POST" || override["path"] != "/api/v1/requirements/req_owner_1/owner" {
			t.Fatalf("override details = %#v", details["bossOverride"])
		}
	})
	t.Run("leader denied transfer and release in-flight", func(t *testing.T) {
		for _, action := range []string{OwnerActionTransfer, OwnerActionRelease} {
			c := ownerBase()
			c.Action = action
			if action == OwnerActionRelease {
				c.TargetOwnerID = ""
			}
			requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeForbidden, "in-flight", "Boss")
		}
	})
	t.Run("owner running alone does not trigger the guard", func(t *testing.T) {
		// ownerRunning is informational only: without in_progress work the
		// requirement is not in flight and any leader/secretary may change it.
		for _, action := range []string{OwnerActionClaim, OwnerActionTransfer, OwnerActionRelease} {
			c := ownerBase()
			c.Action = action
			c.InFlight = false
			c.InFlightTaskIDs, c.InFlightTaskCount = nil, 0
			c.OwnerRunning = true
			switch action {
			case OwnerActionClaim:
				c.TargetOwnerID = c.ActorID
			case OwnerActionTransfer:
				c.TargetOwnerID = "leader-c"
			case OwnerActionRelease:
				c.TargetOwnerID = ""
			}
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("%s with ownerRunning only: %v", action, err)
			}
		}
	})
	t.Run("in-flight error reports ownerRunning only as detail, not as the reason", func(t *testing.T) {
		c := ownerBase()
		c.OwnerRunning = true
		err := AuthorizeOwnerChange(c)
		requireOwnerErr(t, err, shared.CodeForbidden, "in-flight", "Boss")
		if strings.Contains(err.Message, "owner agent is currently running") {
			t.Fatalf("message wrongly uses ownerRunning as the in-flight reason: %q", err.Message)
		}
		if !strings.Contains(err.Message, "1 in-progress task(s): task_1") {
			t.Fatalf("message lacks the in-progress task reason: %q", err.Message)
		}
		details, _ := err.Details.(map[string]any)
		if details["ownerRunning"] != true || details["inFlight"] != true {
			t.Fatalf("details = %#v, want informational ownerRunning and inFlight", details)
		}
	})
	t.Run("secretary is also a non-Boss actor", func(t *testing.T) {
		c := ownerBase()
		c.ActorID, c.ActorRole = "secretary-1", shared.RoleSecretary
		c.Action = OwnerActionRelease
		c.TargetOwnerID = ""
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeForbidden, "in-flight", "Boss")
	})
	t.Run("owner may release or hand over own in-flight requirement", func(t *testing.T) {
		release := ownerBase()
		release.ActorID = "leader-a"
		release.Action = OwnerActionRelease
		release.TargetOwnerID = ""
		if err := AuthorizeOwnerChange(release); err != nil {
			t.Fatalf("owner release own in-flight: %v", err)
		}
		handover := ownerBase()
		handover.ActorID = "leader-a"
		handover.Action = OwnerActionTransfer
		handover.TargetOwnerID = "leader-c"
		if err := AuthorizeOwnerChange(handover); err != nil {
			t.Fatalf("owner transfer own in-flight: %v", err)
		}
	})
	t.Run("Boss override bypasses the guard", func(t *testing.T) {
		c := ownerBase()
		c.Override = true
		c.TargetOwnerID = "leader-c"
		if err := AuthorizeOwnerChange(c); err != nil {
			t.Fatalf("override: %v", err)
		}
	})
}

func TestAuthorizeOwnerChangeActiveNonInFlight(t *testing.T) {
	base := ownerBase()
	base.InFlight = false
	base.InFlightTaskIDs, base.InFlightTaskCount = nil, 0

	t.Run("leader may claim, transfer or release active-other non-in-flight requirement", func(t *testing.T) {
		for _, action := range []string{OwnerActionClaim, OwnerActionTransfer, OwnerActionRelease} {
			c := base
			c.Action = action
			switch action {
			case OwnerActionClaim:
				c.TargetOwnerID = c.ActorID
			case OwnerActionTransfer:
				c.TargetOwnerID = "leader-c"
			case OwnerActionRelease:
				c.TargetOwnerID = ""
			}
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("leader %s active non-in-flight: %v", action, err)
			}
		}
	})

	t.Run("ownerRunning alone keeps active-other requirement not in flight", func(t *testing.T) {
		for _, action := range []string{OwnerActionClaim, OwnerActionTransfer, OwnerActionRelease} {
			c := base
			c.Action = action
			c.OwnerRunning = true
			switch action {
			case OwnerActionClaim:
				c.TargetOwnerID = c.ActorID
			case OwnerActionTransfer:
				c.TargetOwnerID = "leader-c"
			case OwnerActionRelease:
				c.TargetOwnerID = ""
			}
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("leader %s active-other ownerRunning-only: %v", action, err)
			}
		}
	})

	t.Run("secretary may reassign or release active non-in-flight requirement", func(t *testing.T) {
		for _, action := range []string{OwnerActionClaim, OwnerActionTransfer, OwnerActionRelease} {
			c := base
			c.ActorID, c.ActorRole = "secretary-1", shared.RoleSecretary
			c.Action = action
			c.TargetOwnerID = "leader-c"
			if action == OwnerActionRelease {
				c.TargetOwnerID = ""
			}
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("secretary %s active non-in-flight: %v", action, err)
			}
		}
	})
}

func TestAuthorizeOwnerChangeUnownedAndStale(t *testing.T) {
	t.Run("leader claims unowned for self", func(t *testing.T) {
		c := ownerBase()
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.InFlight, c.InFlightTaskIDs, c.InFlightTaskCount = false, nil, 0
		c.TargetOwnerID = "leader-b"
		if err := AuthorizeOwnerChange(c); err != nil {
			t.Fatalf("claim unowned: %v", err)
		}
	})
	t.Run("leader claims stale owner for self even with old in-progress tasks", func(t *testing.T) {
		for _, state := range []string{OwnerStatusLeft, OwnerStatusArchived} {
			c := ownerBase()
			c.CurrentOwnerState = state
			c.InFlight = true
			c.TargetOwnerID = "leader-b"
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("claim stale %s: %v", state, err)
			}
		}
	})
	t.Run("leader cannot claim for another leader", func(t *testing.T) {
		c := ownerBase()
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.InFlight, c.InFlightTaskIDs, c.InFlightTaskCount = false, nil, 0
		c.TargetOwnerID = "leader-c"
		err := AuthorizeOwnerChange(c)
		requireOwnerErr(t, err, shared.CodeForbidden, "leaders can only claim a requirement for themselves", "/api/v1/requirements/req_owner_1/owner")
	})
	t.Run("leader may transfer or release stale/unowned requirement when not in flight", func(t *testing.T) {
		for _, state := range []string{OwnerStatusNone, OwnerStatusLeft, OwnerStatusArchived} {
			for _, action := range []string{OwnerActionTransfer, OwnerActionRelease} {
				if state == OwnerStatusNone && action == OwnerActionRelease {
					// Releasing an already-unowned requirement is an idempotent no-op.
					continue
				}
				c := ownerBase()
				c.CurrentOwnerState = state
				if state == OwnerStatusNone {
					c.CurrentOwnerID, c.CurrentOwnerName = "", ""
				}
				c.InFlight = false
				c.Action = action
				c.TargetOwnerID = "leader-c"
				if action == OwnerActionRelease {
					c.TargetOwnerID = ""
				}
				if err := AuthorizeOwnerChange(c); err != nil {
					t.Fatalf("leader %s %s non-in-flight: %v", state, action, err)
				}
			}
		}
	})
	t.Run("leader cannot transfer or release in-flight stale/unowned as non-owner", func(t *testing.T) {
		for _, state := range []string{OwnerStatusNone, OwnerStatusLeft, OwnerStatusArchived} {
			for _, action := range []string{OwnerActionTransfer, OwnerActionRelease} {
				if state == OwnerStatusNone && action == OwnerActionRelease {
					// Releasing an already-unowned requirement is an idempotent no-op.
					continue
				}
				c := ownerBase()
				c.CurrentOwnerState = state
				if state == OwnerStatusNone {
					c.CurrentOwnerID, c.CurrentOwnerName = "", ""
				}
				c.InFlight = true
				c.Action = action
				c.TargetOwnerID = "leader-c"
				if action == OwnerActionRelease {
					c.TargetOwnerID = ""
				}
				err := AuthorizeOwnerChange(c)
				requireOwnerErr(t, err, shared.CodeForbidden, "only the current owner or the secretary", "claim")
			}
		}
	})
	t.Run("secretary claims unowned or stale requirement for an active leader", func(t *testing.T) {
		for _, state := range []string{OwnerStatusNone, OwnerStatusLeft, OwnerStatusArchived} {
			c := ownerBase()
			c.ActorID, c.ActorRole = "secretary-1", shared.RoleSecretary
			c.CurrentOwnerState = state
			if state == OwnerStatusNone {
				c.CurrentOwnerID, c.CurrentOwnerName = "", ""
			}
			c.TargetOwnerID = "leader-c"
			if err := AuthorizeOwnerChange(c); err != nil {
				t.Fatalf("secretary claim %s: %v", state, err)
			}
		}
	})
	t.Run("secretary may transfer or release in-flight unowned/stale requirement", func(t *testing.T) {
		for _, state := range []string{OwnerStatusNone, OwnerStatusLeft, OwnerStatusArchived} {
			for _, action := range []string{OwnerActionTransfer, OwnerActionRelease} {
				if state == OwnerStatusNone && action == OwnerActionRelease {
					continue
				}
				c := ownerBase()
				c.ActorID, c.ActorRole = "secretary-1", shared.RoleSecretary
				c.CurrentOwnerState = state
				if state == OwnerStatusNone {
					c.CurrentOwnerID, c.CurrentOwnerName = "", ""
				}
				c.InFlight = true
				c.Action = action
				c.TargetOwnerID = "leader-c"
				if action == OwnerActionRelease {
					c.TargetOwnerID = ""
				}
				if err := AuthorizeOwnerChange(c); err != nil {
					t.Fatalf("secretary %s %s in-flight stale: %v", state, action, err)
				}
			}
		}
	})
	t.Run("secretary claim requires a target owner", func(t *testing.T) {
		c := ownerBase()
		c.ActorID, c.ActorRole = "secretary-1", shared.RoleSecretary
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.TargetOwnerID = ""
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "claim requires an owner", "")
	})
}

func TestAuthorizeOwnerChangeNoOpsAndValidation(t *testing.T) {
	t.Run("idempotent no-ops", func(t *testing.T) {
		// Releasing an already-unowned requirement is a no-op for any actor.
		c := ownerBase()
		c.ActorID = "leader-b"
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.Action = OwnerActionRelease
		c.TargetOwnerID = ""
		c.InFlight = false
		if err := AuthorizeOwnerChange(c); err != nil {
			t.Fatalf("release unowned no-op: %v", err)
		}
		// Claiming with the target already current (secretary) is a no-op.
		c = ownerBase()
		c.ActorID, c.ActorRole = "secretary-1", shared.RoleSecretary
		c.TargetOwnerID = "leader-a"
		if err := AuthorizeOwnerChange(c); err != nil {
			t.Fatalf("secretary claim current no-op: %v", err)
		}
	})
	t.Run("argument validation", func(t *testing.T) {
		c := ownerBase()
		c.Action = "steal"
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "action must be claim, transfer, or release", "")

		c = ownerBase()
		c.Action = OwnerActionRelease
		c.TargetOwnerID = "leader-b"
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "release takes no ownerAgentId", "")

		c = ownerBase()
		c.Action = OwnerActionTransfer
		c.TargetOwnerID = ""
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeBadArg, "ownerAgentId is required for transfer", "")
	})
	t.Run("niuma is not a project actor", func(t *testing.T) {
		c := ownerBase()
		c.ActorID, c.ActorRole = "worker-1", shared.RoleNiuma
		c.CurrentOwnerID, c.CurrentOwnerName, c.CurrentOwnerState = "", "", OwnerStatusNone
		c.InFlight = false
		requireOwnerErr(t, AuthorizeOwnerChange(c), shared.CodeToolForbidden, "leaders and the secretary", "")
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
	want := []string{AuditRequirementClaim, AuditRequirementTransfer, AuditRequirementRelease, AuditRequirementOverride}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OwnerAuditActions = %v, want %v", got, want)
	}
	if AuditActionFor(OwnerActionClaim, false) != AuditRequirementClaim ||
		AuditActionFor(OwnerActionTransfer, false) != AuditRequirementTransfer ||
		AuditActionFor(OwnerActionRelease, false) != AuditRequirementRelease ||
		AuditActionFor(OwnerActionRelease, true) != AuditRequirementOverride ||
		AuditActionFor("bogus", false) != "" {
		t.Fatalf("AuditActionFor mapping mismatch")
	}
}
