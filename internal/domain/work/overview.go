package work

import "agent-groups/internal/domain/shared"

// Issue progress stages reported by WorkOverviewIssue.Stage. They are derived
// on read from existing issue/task/request state; the gate-driven stages
// (StageAwaitingGate, StageGatePassed) stay reserved until the #51 gate
// projection is wired (WorkOverview.Gate is nil in the MVP).
const (
	StageDeveloping         = "developing"
	StageAwaitingGate       = "awaiting_gate"
	StageGatePassed         = "gate_passed"
	StageAwaitingEvidence   = "awaiting_evidence"
	StageAwaitingAcceptance = "awaiting_acceptance"
	StageAccepted           = "accepted"
)

// WorkOverview attention item kinds, ordered from most to least urgent by
// AttentionKindRank.
const (
	AttentionAwaitingRequest = "awaiting_request"
	AttentionAgentError      = "agent_error"
	AttentionAgentStalled    = "agent_stalled"
	AttentionIdleInProgress  = "idle_in_progress"
	AttentionTaskStale       = "task_stale"
	AttentionStaleIssue      = "stale_issue"
	AttentionStaleTask       = "stale_task"
)

// AttentionKindRank returns the ordering rank of an attention kind (lower is
// more urgent). Unknown kinds sort last.
func AttentionKindRank(kind string) int {
	switch kind {
	case AttentionAwaitingRequest:
		return 0
	case AttentionAgentError:
		return 1
	case AttentionAgentStalled:
		return 2
	case AttentionIdleInProgress:
		return 3
	case AttentionTaskStale:
		return 4
	case AttentionStaleIssue:
		return 5
	case AttentionStaleTask:
		return 6
	default:
		return 100
	}
}

// DeriveIssueStage derives the coarse progress stage of an issue from its
// stored status, whether an undecided Final Rollup request targets it, and
// its tasks. Only existing state is consulted:
//
//   - accepted                              -> accepted
//   - cancelled (not listed as in progress) -> ""
//   - undecided Final Rollup request         -> awaiting_acceptance
//   - every task terminal with >= 1 done     -> awaiting_evidence
//   - otherwise                              -> developing
//
// awaiting_gate / gate_passed are intentionally unreachable until #51
// supplies gate state; this MVP never fabricates gate progress.
func DeriveIssueStage(issueStatus string, hasPendingFinalRollup bool, tasks []shared.Task) string {
	switch DisplayIssueStatus(issueStatus) {
	case shared.IssueAccepted:
		return StageAccepted
	case shared.IssueCancelled:
		return ""
	}
	if hasPendingFinalRollup {
		return StageAwaitingAcceptance
	}
	if len(tasks) == 0 {
		return StageDeveloping
	}
	anyDone := false
	for _, task := range tasks {
		switch task.Status {
		case shared.TaskDone:
			anyDone = true
		case shared.TaskCancelled:
			// terminal but does not count as delivered work
		default:
			return StageDeveloping
		}
	}
	if anyDone {
		return StageAwaitingEvidence
	}
	return StageDeveloping
}
