// Package work holds project/issue/task rules (D4 work tables, D1 §3.2
// work: one acceptance path per issue, one owner per task, one leader per
// issue). Storage and transitions across domains are orchestrated by the
// application layer.
package work

import (
	"strings"

	"agent-groups/internal/domain/shared"
)

// Limits for work object text fields.
const (
	TitleMaxLen       = 300
	DescriptionMaxLen = 16384
)

// ValidIssueStatus reports whether status is a valid issue state. It accepts
// the #71 lifecycle (draft/discussing/ready/in_progress/accepted/cancelled)
// plus every legacy stored value (open/accepting/rejected/closed) so old rows
// and wire payloads keep parsing. Write paths use ValidIssueCreateStatus /
// ValidIssueUpdateStatus / ValidateIssueStatusTransition instead.
func ValidIssueStatus(status string) bool {
	switch status {
	case shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady,
		shared.IssueInProgress, shared.IssueAccepted, shared.IssueCancelled,
		shared.IssueOpen, shared.IssueAccepting, shared.IssueRejected, shared.IssueClosed:
		return true
	}
	return false
}

// ValidTaskStatus reports whether status is a valid task state.
func ValidTaskStatus(status string) bool {
	switch status {
	case shared.TaskBacklog, shared.TaskInProgress, shared.TaskBlocked, shared.TaskDone, shared.TaskCancelled:
		return true
	}
	return false
}

// ValidProjectStatus reports whether status is a valid project state.
func ValidProjectStatus(status string) bool {
	return status == shared.ProjectActive || status == shared.ProjectArchived
}

// IssueClosed reports whether an issue no longer accepts changes.
func IssueClosed(status string) bool {
	return status == shared.IssueAccepted || status == shared.IssueClosed || status == shared.IssueCancelled
}

// ValidateProjectCreate validates project creation input.
func ValidateProjectCreate(name string) *shared.Error {
	if strings.TrimSpace(name) == "" {
		return shared.BadArg("name is required")
	}
	if len(name) > TitleMaxLen {
		return shared.BadArg("name is too long")
	}
	return nil
}

// ValidateProjectPatch validates an optional project status patch.
func ValidateProjectPatch(hasStatus bool, status string) *shared.Error {
	if hasStatus && !ValidProjectStatus(status) {
		return shared.BadArg("status must be active or archived")
	}
	return nil
}

// ValidateProjectLocation validates the mutually-exclusive project location
// metadata: a repo (repoUrl or defaultBranch) or a machine directory
// (nodeId + directory together). Empty location is allowed (metadata-only).
func ValidateProjectLocation(repoURL, defaultBranch, nodeID, directory string) *shared.Error {
	hasRepo := strings.TrimSpace(repoURL) != "" || strings.TrimSpace(defaultBranch) != ""
	hasMachine := strings.TrimSpace(nodeID) != "" || strings.TrimSpace(directory) != ""
	if hasRepo && hasMachine {
		return shared.BadArg("project cannot have both repoUrl/defaultBranch and nodeId/directory")
	}
	node := strings.TrimSpace(nodeID)
	dir := strings.TrimSpace(directory)
	if (node == "") != (dir == "") {
		return shared.BadArg("nodeId and directory must be provided together")
	}
	return nil
}

// StarterPlaybook is the initial six-section Playbook for every project
// (PRD 8.7). Track starts unpartitioned: no placeholder Track item is emitted.
func StarterPlaybook() string {
	return `## Track
还没有分。做过两三个 issue、看得出分几条线之后再分。

## Frame
- 怎样算完成：每条能答「是」或「否」，写明用什么证明
- 动哪里，不动哪里
- 拆成哪些 task，谁先谁后

## Brief
- 要什么结果，只改哪里，不能动什么
- 要过哪些检查，交回什么
- 先问再做：发布、删除、花钱、对外发消息

## Handback
- 没做到和没验证的写在最前
- 对着 Brief 逐条写结果，附上打得开的链接

## Rollup
- 有变化就说：做完了什么、卡在哪、接下来做什么
- 请验收时，对着 Frame 逐条写结果和证据

## Proposal
- 背景、几个方案和代价、推荐哪个`
}

// ApplyStarterPlaybook returns project with the starter Playbook when its
// stored playbook is empty; it never writes to storage.
func ApplyStarterPlaybook(p shared.Project) shared.Project {
	if strings.TrimSpace(p.Playbook) == "" {
		p.Playbook = StarterPlaybook()
	}
	return p
}

// ApplyStarterPlaybookContent returns content, or the starter draft when
// content is empty; it never writes to storage.
func ApplyStarterPlaybookContent(content string) string {
	if strings.TrimSpace(content) == "" {
		return StarterPlaybook()
	}
	return content
}

// IssueInput is the shared create/update payload for issues.
type IssueInput struct {
	ProjectID string
	Title     string
	Goal      string
	Status    string
}

// ValidIssuePriority reports whether priority is one of high|medium|low.
func ValidIssuePriority(priority string) bool {
	switch priority {
	case shared.IssuePriorityHigh, shared.IssuePriorityMedium, shared.IssuePriorityLow:
		return true
	}
	return false
}

// ValidateIssuePriority validates a normalized issue priority.
func ValidateIssuePriority(priority string) *shared.Error {
	if !ValidIssuePriority(priority) {
		return shared.BadArg("priority must be high, medium, or low")
	}
	return nil
}

// DisplayIssueStatus maps legacy stored statuses onto the #71 issue lifecycle
// shown by tools/pages (stored values stay unchanged for legacy code):
//
//	accepting / rejected -> in_progress (work is still underway; acceptance
//	                        pending or rejected means the work resumes)
//	closed               -> accepted (pre-#71 synonym)
//	open                 -> discussing (unmigrated planning item; the #71 data
//	                        migration splits open by data into
//	                        discussing/ready/in_progress)
//
// The lifecycle statuses draft/discussing/ready/in_progress/accepted/cancelled
// display as themselves. See issue_status.go for the full new/old table.
func DisplayIssueStatus(status string) string {
	switch status {
	case shared.IssueAccepting, shared.IssueRejected:
		return shared.IssueInProgress
	case shared.IssueClosed:
		return shared.IssueAccepted
	case shared.IssueOpen:
		return shared.IssueDiscussing
	default:
		return status
	}
}

// IssueArchivable reports whether an issue in this stored status may be
// archived: only completed (accepted/legacy closed) or cancelled issues.
func IssueArchivable(status string) bool {
	return status == shared.IssueAccepted || status == shared.IssueClosed || status == shared.IssueCancelled
}

// ValidIssueUpdateStatus reports whether issue_update/PATCH may name status as
// a target. accepted is produced only by an approved Final Rollup request and
// is rejected with CONFLICT by callers; legacy accepting/rejected/closed (and
// the retired open) are not writable targets. The allowed from -> to moves are
// defined in issue_status.go (AllowedIssueStatusTransition).
func ValidIssueUpdateStatus(status string) bool {
	switch status {
	case shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady,
		shared.IssueInProgress, shared.IssueCancelled:
		return true
	}
	return false
}

// PlaybookTracks parses the Track names from a project's Playbook
// "## Track" section. Each track is written "- 名称：负责什么" (Chinese or
// ASCII colon); the starter placeholder "名称"/负责什么 example is ignored.
func PlaybookTracks(playbook string) []string {
	lines := strings.Split(playbook, "\n")
	inTrack := false
	tracks := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "## ") {
			heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			if strings.EqualFold(heading, "Track") {
				inTrack = true
				continue
			}
			if inTrack {
				break
			}
			continue
		}
		if !inTrack || line == "" {
			continue
		}
		if !strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "*") {
			continue
		}
		item := strings.TrimSpace(line[1:])
		sep := ""
		sepIdx := -1
		// Chinese colon takes 3 bytes; pick whichever delimiter appears first.
		cn := strings.Index(item, "：")
		ascii := strings.Index(item, ":")
		switch {
		case cn >= 0 && (ascii < 0 || cn < ascii):
			sep, sepIdx = "：", cn
		case ascii >= 0:
			sep, sepIdx = ":", ascii
		}
		if sep == "" || sepIdx <= 0 {
			continue
		}
		name := strings.TrimSpace(item[:sepIdx])
		desc := strings.TrimSpace(item[sepIdx+len(sep):])
		if name == "" || name == "名称" || strings.Contains(name, "负责什么") || strings.Contains(desc, "负责什么") {
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		tracks = append(tracks, name)
	}
	return tracks
}

// ValidateIssueTrack validates that track is empty or a Track name parsed
// from the project's Playbook.
func ValidateIssueTrack(playbook, track string) *shared.Error {
	track = strings.TrimSpace(track)
	if track == "" {
		return nil
	}
	for _, name := range PlaybookTracks(playbook) {
		if name == track {
			return nil
		}
	}
	return shared.BadArg("track " + strconvQuote(track) + " is not defined in the project Playbook ## Track section")
}

func strconvQuote(s string) string { return "\"" + strings.ReplaceAll(s, "\"", "\\\"") + "\"" }

// ValidateIssueCreate validates issue creation input.
func ValidateIssueCreate(in IssueInput) *shared.Error {
	if strings.TrimSpace(in.ProjectID) == "" {
		return shared.BadArg("projectId is required")
	}
	if strings.TrimSpace(in.Title) == "" {
		return shared.BadArg("title is required")
	}
	if len(in.Title) > TitleMaxLen {
		return shared.BadArg("title is too long")
	}
	if len(in.Goal) > DescriptionMaxLen {
		return shared.BadArg("issue text is too long")
	}
	return nil
}

// ValidateIssuePatch validates an update patch.
func ValidateIssuePatch(hasStatus bool, status string, title string, hasTitle bool) *shared.Error {
	if hasStatus && !ValidIssueStatus(status) {
		return shared.BadArg("invalid issue status")
	}
	if hasTitle {
		if strings.TrimSpace(title) == "" {
			return shared.BadArg("title must not be empty")
		}
		if len(title) > TitleMaxLen {
			return shared.BadArg("title is too long")
		}
	}
	return nil
}

// TaskInput is the shared create/update payload for tasks.
type TaskInput struct {
	IssueID            string
	Title              string
	Description        string
	CompletionCriteria string
	Brief              string
	DependsOnIDs       []string
	Status             string
	OwnerAgentID       string
	Branch             string
	MRURL              string
}

// ValidateTaskCreate validates task creation input.
func ValidateTaskCreate(in TaskInput) *shared.Error {
	if strings.TrimSpace(in.IssueID) == "" {
		return shared.BadArg("issueId is required")
	}
	if strings.TrimSpace(in.Title) == "" {
		return shared.BadArg("title is required")
	}
	if len(in.Title) > TitleMaxLen {
		return shared.BadArg("title is too long")
	}
	if verr := ValidateTaskFieldLengths(in.Description, in.CompletionCriteria, in.Brief); verr != nil {
		return verr
	}
	if _, verr := ValidateTaskDependsOnShape(in.DependsOnIDs); verr != nil {
		return verr
	}
	return nil
}

// ValidateTaskPatch validates a task update patch.
func ValidateTaskPatch(hasStatus bool, status string, hasTitle bool, title string) *shared.Error {
	if hasStatus && !ValidTaskStatus(status) {
		return shared.BadArg("invalid task status")
	}
	if hasTitle {
		if strings.TrimSpace(title) == "" {
			return shared.BadArg("title must not be empty")
		}
		if len(title) > TitleMaxLen {
			return shared.BadArg("title is too long")
		}
	}
	return nil
}

// CanEdit reports whether the actor may modify a work object owned by ownerID.
//
// D3 §13.5: the cos has boss-level project/issue/task access, so
// leaders and the cos are project actors; niuma only edits objects it
// owns.
func CanEdit(actorRole, actorID, ownerID string) bool {
	return IsProjectActor(actorRole) || actorID == ownerID
}

// IsProjectActor reports whether role may act on project-class objects
// (projects, issues, tasks) without being their owner. D3 §13.5 gives
// the cos boss-level project/issue/task access; niuma keeps its
// existing owner-scoped range.
func IsProjectActor(role string) bool {
	return role == shared.RoleLeader || role == shared.RoleCoS
}
