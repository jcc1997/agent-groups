package work

import (
	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// Stale task reason codes exposed in Task.StaleReasons (read model only).
const (
	// StaleReasonUnownedInProgress: an in_progress task has no owner, so
	// nobody is actually working on it while the requirement stays in flight.
	StaleReasonUnownedInProgress = "unowned_in_progress"
	// StaleReasonOwnerNotRunnable: the owner is missing, created/not started,
	// stopped, error or archived; the task cannot be worked by that owner.
	StaleReasonOwnerNotRunnable = "owner_not_runnable"
	// StaleReasonBacklogAwaitingAcceptance: the requirement has a submitted
	// acceptance awaiting the Boss decision while this task is still backlog
	// (delivered work not reflected in task state).
	StaleReasonBacklogAwaitingAcceptance = "backlog_awaiting_acceptance"
	// StaleReasonRequirementClosedWithOpenTask: the requirement is already
	// accepted/closed/cancelled but the task is still non-terminal (legacy
	// data awaiting explicit reconciliation).
	StaleReasonRequirementClosedWithOpenTask = "requirement_closed_with_open_task"
)

// TaskTruth is the derived read projection of one task.
type TaskTruth struct {
	OwnerAgentStatus   string
	OwnerRunnable      bool
	Unowned            bool
	AwaitingAcceptance bool
	Stale              bool
	StaleReasons       []string
}

// IsTerminalTaskStatus reports whether a task status is final.
func IsTerminalTaskStatus(status string) bool {
	return status == shared.TaskDone || status == shared.TaskCancelled
}

// ConvergenceTarget returns the terminal task status that linked open tasks
// must converge to when the requirement reaches reqStatus. Non-terminal
// requirement statuses return "" (no automatic convergence).
func ConvergenceTarget(reqStatus string) string {
	switch reqStatus {
	case shared.RequirementAccepted, shared.RequirementClosed:
		return shared.TaskDone
	case shared.RequirementCancelled:
		return shared.TaskCancelled
	}
	return ""
}

// RequirementsTerminal reports whether a requirement status should have no
// open (non-terminal) linked tasks.
func RequirementTerminal(reqStatus string) bool {
	switch reqStatus {
	case shared.RequirementAccepted, shared.RequirementClosed, shared.RequirementCancelled:
		return true
	}
	return false
}

// StaleInProgress reports whether an in_progress task is a stale work marker:
// unowned or owned by an agent that cannot currently run (missing, never
// started, stopped, error, archived). Such tasks are reset to backlog by the
// explicit reconcile path, never silently on read.
func StaleInProgress(task shared.Task, owner shared.Agent, ownerFound bool) bool {
	if task.Status != shared.TaskInProgress {
		return false
	}
	if task.OwnerAgentID == "" {
		return true
	}
	return !ownerFound || !agents.Runnable(owner.Status)
}

// DescribeTask derives the task-truth flags for one task against its
// requirement status and owner agent. It never mutates stored state.
func DescribeTask(reqStatus string, task shared.Task, owner shared.Agent, ownerFound bool) TaskTruth {
	truth := TaskTruth{OwnerAgentStatus: "none", Unowned: task.OwnerAgentID == ""}
	if task.OwnerAgentID != "" {
		if !ownerFound {
			truth.OwnerAgentStatus = "missing"
		} else {
			truth.OwnerAgentStatus = owner.Status
			truth.OwnerRunnable = agents.Runnable(owner.Status)
		}
	}
	reasons := make([]string, 0, 2)
	if task.Status == shared.TaskInProgress {
		switch {
		case truth.Unowned:
			reasons = append(reasons, StaleReasonUnownedInProgress)
		case !truth.OwnerRunnable:
			reasons = append(reasons, StaleReasonOwnerNotRunnable)
		}
	}
	if reqStatus == shared.RequirementAccepting && task.Status == shared.TaskBacklog {
		truth.AwaitingAcceptance = true
		reasons = append(reasons, StaleReasonBacklogAwaitingAcceptance)
	}
	if RequirementTerminal(reqStatus) && !IsTerminalTaskStatus(task.Status) {
		reasons = append(reasons, StaleReasonRequirementClosedWithOpenTask)
	}
	if len(reasons) > 0 {
		truth.Stale = true
		truth.StaleReasons = reasons
	}
	return truth
}

// ApplyTaskTruth fills the derived read-model fields on a task.
func ApplyTaskTruth(task *shared.Task, truth TaskTruth) {
	task.OwnerAgentStatus = truth.OwnerAgentStatus
	task.OwnerRunnable = truth.OwnerRunnable
	task.Unowned = truth.Unowned
	task.AwaitingAcceptance = truth.AwaitingAcceptance
	task.Stale = truth.Stale
	task.StaleReasons = append([]string(nil), truth.StaleReasons...)
}
