package work

import (
	"fmt"
	"sort"
	"strings"

	"agent-groups/internal/domain/shared"
)

// Issue lifecycle (CoS 2026-12-29, issue #71).
//
//	draft -> discussing -> ready -> in_progress -> accepted
//	   \         \           \           \
//	    +---------+-----------+-----------+--> cancelled
//
// archived is a cross-cutting flag (Issue.ArchivedAt), not a lifecycle status;
// only accepted/cancelled issues may be archived (see IssueArchivable).
//
// Entry / exit conditions:
//
//	draft        进入：issue_create 的默认态；或把还没聊清的 issue 退回草稿。
//	             退出：开始讨论需求 → discussing；已经清楚 → ready / in_progress；放弃 → cancelled。
//	discussing   进入：需求 / Frame 还在 CoS、Boss、Leader 之间讨论、待定稿。
//	             退出：Frame 定稿 → ready；不做 → cancelled。
//	ready        进入：Frame 定稿，可以排期开工。
//	             退出：Leader 开工 / 有 task 开始 → in_progress；再改需求 → discussing。
//	in_progress  进入：Leader 已开工（有 in_progress/done task，或已开分支 / MR）。
//	             退出：Final Rollup 批准 → accepted；退回修改 → ready / discussing；取消 → cancelled。
//	accepted     进入：只能由 final_rollup 请求卡 + decision 裁决产生（issue_update 不能直接设）。
//	             退出：重开 → ready / in_progress / discussing；取消 → cancelled。
//	cancelled    进入：issue_update 取消；退出：重开 → draft / discussing / ready / in_progress。
//
// 谁确认：每次状态流转都由人 / CoS / Leader 明确确认（issue_update）；系统只建议、不自动翻状态
// （有 task 开工只提示 in_progress，task 全部完成只提示发 Final Rollup）。
// issue_create 默认 draft；issue_update 的 status 枚举是 draft / discussing / ready /
// in_progress / cancelled（accepted 走 Final Rollup）；CoS 可改全部字段，Leader 只能改
// 自己 issue 的 frame（不能改 status），Niuma 不可改。Proposal 批准后新建的 issue 进 draft。
//
// Legacy stored/wire values (see DisplayIssueStatus and the migration below):
//
//	open      旧「open」，迁移时按数据判成 discussing / ready / in_progress；展示按 discussing
//	accepting 旧验收前态 -> in_progress（展示同）
//	rejected  旧验收退回态 -> in_progress（展示同）
//	closed    旧完成态（accepted 同义）-> accepted

// IssueDefaultCreateStatus is the status issue_create gives a new issue when
// no status is provided (CoS 2026-12-29).
const IssueDefaultCreateStatus = shared.IssueDraft

// IssueStatusLifecycle lists the lifecycle states in order (accepted is the
// happy-path terminal state; cancelled is reachable from every live state).
var IssueStatusLifecycle = []string{
	shared.IssueDraft,
	shared.IssueDiscussing,
	shared.IssueReady,
	shared.IssueInProgress,
	shared.IssueAccepted,
}

// IssueStatusLabel returns the Chinese label for a stored or display status;
// legacy values are normalized through DisplayIssueStatus first.
func IssueStatusLabel(status string) string {
	switch DisplayIssueStatus(status) {
	case shared.IssueDraft:
		return "草稿"
	case shared.IssueDiscussing:
		return "需求讨论 / 定稿中"
	case shared.IssueReady:
		return "定稿待做"
	case shared.IssueInProgress:
		return "进行中"
	case shared.IssueAccepted:
		return "已完成"
	case shared.IssueCancelled:
		return "已取消"
	default:
		return status
	}
}

// issueStatusNext lists the issue_update status targets allowed from each
// lifecycle state. accepted is intentionally absent everywhere: it only comes
// from an approved Final Rollup request card + decision.
var issueStatusNext = map[string][]string{
	shared.IssueDraft:      {shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress, shared.IssueCancelled},
	shared.IssueDiscussing: {shared.IssueDraft, shared.IssueReady, shared.IssueInProgress, shared.IssueCancelled},
	shared.IssueReady:      {shared.IssueDraft, shared.IssueDiscussing, shared.IssueInProgress, shared.IssueCancelled},
	shared.IssueInProgress: {shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueCancelled},
	shared.IssueAccepted:   {shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress, shared.IssueCancelled},
	shared.IssueCancelled:  {shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress},
}

// IssueStatusTransitions returns a copy of the statuses an explicit
// issue_update may move `from` to. Legacy stored values are normalized through
// DisplayIssueStatus first. accepted is never a target.
func IssueStatusTransitions(from string) []string {
	next, ok := issueStatusNext[DisplayIssueStatus(from)]
	if !ok {
		return nil
	}
	out := make([]string, len(next))
	copy(out, next)
	return out
}

// AllowedIssueStatusTransition reports whether issue_update may explicitly move
// from -> to. `from` normalizes through DisplayIssueStatus (so legacy stored
// rows can move on), but `to` must be a writable lifecycle status: legacy or
// unknown targets and accepted (Final Rollup only) are rejected.
func AllowedIssueStatusTransition(from, to string) bool {
	from = DisplayIssueStatus(from)
	if from == "" {
		from = IssueDefaultCreateStatus
	}
	if !ValidIssueStatus(from) || !ValidIssueUpdateStatus(to) {
		return false
	}
	if from == to {
		return true
	}
	for _, candidate := range issueStatusNext[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

// ValidateIssueStatusTransition validates an issue_update status change: the
// target must be a writable lifecycle status reachable from `from`. accepted
// (or legacy closed) is rejected with CONFLICT because it only comes from an
// approved Final Rollup request card + decision; legacy accepting/rejected are
// BAD_ARG.
func ValidateIssueStatusTransition(from, to string) *shared.Error {
	to = strings.TrimSpace(to)
	if to == shared.IssueAccepted || to == shared.IssueClosed {
		return shared.Conflict("issue cannot be completed directly; accepted only comes from an approved Final Rollup request").
			WithHint("the Leader sends a final_rollup request card via room_say and the CoS approves it with a decision; issue_update may set draft, discussing, ready, in_progress, or cancelled")
	}
	if !ValidIssueUpdateStatus(to) {
		return shared.BadArg("status must be draft, discussing, ready, in_progress, or cancelled").
			WithHint("accepted only comes from an approved Final Rollup; legacy accepting/rejected/closed/open are read-only")
	}
	if from == "" {
		from = IssueDefaultCreateStatus
	}
	if !AllowedIssueStatusTransition(from, to) {
		displayFrom := DisplayIssueStatus(from)
		return shared.BadArg("issue status cannot move from " + displayFrom + " to " + to).
			WithHint("allowed from " + displayFrom + ": " + strings.Join(IssueStatusTransitions(from), ", "))
	}
	return nil
}

// ValidIssueCreateStatus reports whether issue_create may set status. An empty
// status means the default draft; draft/discussing/ready/cancelled are allowed.
// accepted and the legacy values are not valid create targets.
func ValidIssueCreateStatus(status string) bool {
	switch status {
	case "", shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueCancelled:
		return true
	}
	return false
}

// ValidateIssueCreateStatus validates the status of issue_create. accepted (or
// legacy closed) is CONFLICT; in_progress and legacy values are BAD_ARG.
func ValidateIssueCreateStatus(status string) *shared.Error {
	status = strings.TrimSpace(status)
	switch {
	case status == "":
		return nil
	case status == shared.IssueAccepted || status == shared.IssueClosed:
		return shared.Conflict("issue cannot be created as accepted; accepted only comes from an approved Final Rollup request").
			WithHint("create it as draft (default), discussing, ready, or cancelled; to complete an issue the Leader sends a final_rollup request card via room_say and the CoS approves it with a decision")
	case status == shared.IssueInProgress:
		return shared.BadArg("in_progress is not a valid issue_create status").
			WithHint("create as draft/discussing/ready and move to in_progress when work actually starts")
	case ValidIssueCreateStatus(status):
		return nil
	default:
		return shared.BadArg("status must be draft, discussing, ready, or cancelled")
	}
}

// IssueStatusMigrationInput is one stored issue row plus the evidence used by
// the #71 legacy status migration (CoS 2026-12-29):
//
//	draft                        -> draft
//	open + in_progress/done task -> in_progress
//	open + started work evidence -> in_progress (task branch or mrUrl set)
//	open + Frame, not started    -> ready
//	open without Frame           -> discussing (planning item)
//	accepting / rejected         -> in_progress
//	closed                       -> accepted
//	lifecycle statuses           -> unchanged
type IssueStatusMigrationInput struct {
	IssueID         string
	Status          string
	HasFrame        bool
	HasStartedTask  bool // any task of the issue is in_progress or done
	HasWorkEvidence bool // any task has branch or mrUrl recorded
}

// IssueStatusMigrationEntry is one line of the migration report: where the
// issue moved (or stayed) and which field decided it.
type IssueStatusMigrationEntry struct {
	IssueID string
	From    string
	To      string
	Reason  string
}

// Changed reports whether the migration rewrites this issue.
func (e IssueStatusMigrationEntry) Changed() bool { return e.From != e.To }

// IssueStatusMigrationReport summarizes how many issues move to each status.
type IssueStatusMigrationReport struct {
	Total     int
	Changed   int
	Unchanged int
	Counts    map[string]int
	Entries   []IssueStatusMigrationEntry
}

// PlanIssueStatusMigration classifies one stored issue status into the #71
// lifecycle from data (tasks + Frame); it never guesses beyond that evidence.
func PlanIssueStatusMigration(in IssueStatusMigrationInput) IssueStatusMigrationEntry {
	entry := IssueStatusMigrationEntry{IssueID: in.IssueID, From: in.Status, To: in.Status}
	switch in.Status {
	case shared.IssueDraft:
		entry.Reason = "draft stays draft"
	case shared.IssueOpen:
		switch {
		case in.HasStartedTask:
			entry.To = shared.IssueInProgress
			entry.Reason = "open with in_progress/done task"
		case in.HasWorkEvidence:
			entry.To = shared.IssueInProgress
			entry.Reason = "open with started work evidence (task branch/mrUrl)"
		case in.HasFrame:
			entry.To = shared.IssueReady
			entry.Reason = "open with Frame, not started"
		default:
			entry.To = shared.IssueDiscussing
			entry.Reason = "open without Frame (planning item)"
		}
	case shared.IssueAccepting, shared.IssueRejected:
		entry.To = shared.IssueInProgress
		entry.Reason = "legacy acceptance state -> in_progress"
	case shared.IssueClosed:
		entry.To = shared.IssueAccepted
		entry.Reason = "legacy closed -> accepted"
	case shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress,
		shared.IssueAccepted, shared.IssueCancelled:
		entry.Reason = "already on the #71 lifecycle"
	default:
		entry.Reason = "unknown status left unchanged"
	}
	return entry
}

// BuildIssueStatusMigrationReport plans every input row and summarizes the
// result: total/changed/unchanged, per-target counts, and one entry per issue.
func BuildIssueStatusMigrationReport(inputs []IssueStatusMigrationInput) IssueStatusMigrationReport {
	report := IssueStatusMigrationReport{
		Counts:  map[string]int{},
		Entries: make([]IssueStatusMigrationEntry, 0, len(inputs)),
	}
	for _, in := range inputs {
		entry := PlanIssueStatusMigration(in)
		report.Entries = append(report.Entries, entry)
		report.Total++
		if entry.Changed() {
			report.Changed++
		} else {
			report.Unchanged++
		}
		report.Counts[entry.To]++
	}
	return report
}

// String renders a deterministic human-readable migration report: a summary,
// per-target counts, then one line per issue with the deciding field.
func (r IssueStatusMigrationReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "issue status migration: total=%d changed=%d unchanged=%d\n", r.Total, r.Changed, r.Unchanged)
	targets := make([]string, 0, len(r.Counts))
	for target := range r.Counts {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	for _, target := range targets {
		fmt.Fprintf(&b, "  %s: %d\n", target, r.Counts[target])
	}
	for _, e := range r.Entries {
		fmt.Fprintf(&b, "  %s: %s -> %s (%s)\n", e.IssueID, e.From, e.To, e.Reason)
	}
	return b.String()
}
