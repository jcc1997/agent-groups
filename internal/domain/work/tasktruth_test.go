package work

import (
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestDescribeTaskFlags(t *testing.T) {
	if !agentsRunnableForTest() {
		t.Fatal("sanity: idle agent must be runnable")
	}
	owner := shared.Agent{ID: "w1", Role: shared.RoleNiuma, Status: shared.AgentStopped, Name: "Fast Diana"}
	// Unowned in_progress: stale + unowned, no owner status.
	truth := DescribeTask(shared.RequirementOpen, shared.Task{Status: shared.TaskInProgress, OwnerAgentID: ""}, shared.Agent{}, false)
	if !truth.Unowned || truth.OwnerRunnable || truth.OwnerAgentStatus != "none" || !truth.Stale || !reflect.DeepEqual(truth.StaleReasons, []string{StaleReasonUnownedInProgress}) {
		t.Fatalf("unowned in_progress truth = %+v", truth)
	}
	// Stopped owner in_progress: stale owner_not_runnable.
	truth = DescribeTask(shared.RequirementOpen, shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "w1"}, owner, true)
	if truth.Unowned || truth.OwnerRunnable || truth.OwnerAgentStatus != shared.AgentStopped || !truth.Stale || !reflect.DeepEqual(truth.StaleReasons, []string{StaleReasonOwnerNotRunnable}) {
		t.Fatalf("stopped owner in_progress truth = %+v", truth)
	}
	// Missing owner in_progress.
	truth = DescribeTask(shared.RequirementOpen, shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "ghost"}, shared.Agent{}, false)
	if truth.OwnerAgentStatus != "missing" || truth.OwnerRunnable || !truth.Stale || !reflect.DeepEqual(truth.StaleReasons, []string{StaleReasonOwnerNotRunnable}) {
		t.Fatalf("missing owner truth = %+v", truth)
	}
	// Runnable idle owner in_progress is healthy work.
	owner.Status = shared.AgentIdle
	truth = DescribeTask(shared.RequirementOpen, shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "w1"}, owner, true)
	if !truth.OwnerRunnable || truth.Stale || len(truth.StaleReasons) != 0 {
		t.Fatalf("healthy in_progress truth = %+v", truth)
	}
	// Backlog under accepting requirement: delivered work awaiting acceptance.
	truth = DescribeTask(shared.RequirementAccepting, shared.Task{Status: shared.TaskBacklog, OwnerAgentID: "w1"}, owner, true)
	if !truth.AwaitingAcceptance || !truth.Stale || !reflect.DeepEqual(truth.StaleReasons, []string{StaleReasonBacklogAwaitingAcceptance}) {
		t.Fatalf("backlog accepting truth = %+v", truth)
	}
	// Backlog under open requirement is a normal unassigned pool task.
	truth = DescribeTask(shared.RequirementOpen, shared.Task{Status: shared.TaskBacklog, OwnerAgentID: ""}, shared.Agent{}, false)
	if !truth.Unowned || truth.Stale || truth.AwaitingAcceptance || len(truth.StaleReasons) != 0 {
		t.Fatalf("open backlog truth = %+v", truth)
	}
	// Terminal requirement with an open task (legacy data).
	for _, reqStatus := range []string{shared.RequirementAccepted, shared.RequirementClosed, shared.RequirementCancelled} {
		truth = DescribeTask(reqStatus, shared.Task{Status: shared.TaskBacklog, OwnerAgentID: ""}, shared.Agent{}, false)
		if !truth.Stale || !reflect.DeepEqual(truth.StaleReasons, []string{StaleReasonRequirementClosedWithOpenTask}) {
			t.Fatalf("%s backlog truth = %+v", reqStatus, truth)
		}
	}
	// Terminal task statuses are never stale for requirement closure.
	for _, taskStatus := range []string{shared.TaskDone, shared.TaskCancelled} {
		truth = DescribeTask(shared.RequirementAccepted, shared.Task{Status: taskStatus, OwnerAgentID: ""}, shared.Agent{}, false)
		if truth.Stale || len(truth.StaleReasons) != 0 || truth.AwaitingAcceptance {
			t.Fatalf("%s under accepted truth = %+v", taskStatus, truth)
		}
	}
	// in_progress under a terminal requirement reports both reasons in order.
	stoppedOwner := owner
	stoppedOwner.Status = shared.AgentStopped
	truth = DescribeTask(shared.RequirementCancelled, shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "w1"}, stoppedOwner, true)
	if !truth.Stale || !reflect.DeepEqual(truth.StaleReasons, []string{StaleReasonOwnerNotRunnable, StaleReasonRequirementClosedWithOpenTask}) {
		t.Fatalf("cancelled with stopped-owner in_progress truth = %+v", truth)
	}
}

func TestConvergenceTargetAndStaleInProgress(t *testing.T) {
	cases := map[string]string{
		shared.RequirementAccepted:  shared.TaskDone,
		shared.RequirementClosed:    shared.TaskDone,
		shared.RequirementCancelled: shared.TaskCancelled,
		shared.RequirementOpen:      "",
		shared.RequirementAccepting: "",
		shared.RequirementDraft:     "",
		shared.RequirementRejected:  "",
	}
	for reqStatus, want := range cases {
		if got := ConvergenceTarget(reqStatus); got != want {
			t.Fatalf("ConvergenceTarget(%s) = %q, want %q", reqStatus, got, want)
		}
		if got := RequirementTerminal(reqStatus); got != (want != "") {
			t.Fatalf("RequirementTerminal(%s) = %v, want %v", reqStatus, got, want != "")
		}
	}
	stopped := shared.Agent{Status: shared.AgentStopped}
	idle := shared.Agent{Status: shared.AgentIdle}
	if !StaleInProgress(shared.Task{Status: shared.TaskInProgress}, shared.Agent{}, false) {
		t.Fatal("unowned in_progress must be stale")
	}
	if !StaleInProgress(shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "w"}, stopped, true) {
		t.Fatal("stopped-owner in_progress must be stale")
	}
	if !StaleInProgress(shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "ghost"}, shared.Agent{}, false) {
		t.Fatal("missing-owner in_progress must be stale")
	}
	if StaleInProgress(shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "w"}, idle, true) {
		t.Fatal("idle-owner in_progress is healthy")
	}
	if StaleInProgress(shared.Task{Status: shared.TaskBacklog, OwnerAgentID: "w"}, stopped, true) {
		t.Fatal("backlog is not a stale in_progress task")
	}
}

func agentsRunnableForTest() bool {
	// Avoid importing agents into this test's public API check; DescribeTask
	// uses agents.Runnable indirectly, and domain agents tests pin it.
	return DescribeTask(shared.RequirementOpen, shared.Task{Status: shared.TaskInProgress, OwnerAgentID: "w"}, shared.Agent{Status: shared.AgentIdle}, true).OwnerRunnable
}
