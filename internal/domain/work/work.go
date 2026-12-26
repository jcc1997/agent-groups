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

// ValidIssueStatus reports whether status is a valid issue state.
func ValidIssueStatus(status string) bool {
	switch status {
	case shared.IssueDraft, shared.IssueOpen, shared.IssueAccepting,
		shared.IssueAccepted, shared.IssueRejected, shared.IssueClosed,
		shared.IssueCancelled:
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

// StarterPlaybook is the initial six-section Playbook for every project.
func StarterPlaybook() string {
	return `# Playbook

## Track
列出项目的工作轨道，每条写「- 名称：负责什么」。
- 名称：负责什么

## Frame
接任务时如何框定：目标结果、验收边界、约束与未知项。

## Brief
leader 给 niuma 写 Brief 的默认写法：范围、交付物、验收方式与回报证据。

## Handback
niuma 交回 Handback 的默认写法：结果、验证证据、已知限制与未决问题。

## Rollup
向 Boss 汇报 Rollup 的默认写法：按任务逐项列状态与下一步，并列出阻塞和待 Boss 决策项。

## Proposal
团队写 Proposal 的默认写法：背景、建议方案、取舍与风险、需要 Boss 确认的决定。
`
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
	ProjectID   string
	Title       string
	Goal        string
	Acceptance  string
	Constraints string
	Status      string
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

// DisplayIssueStatus maps legacy acceptance-only states onto the four issue
// states shown by new tools/pages: accepting/rejected -> open, closed ->
// accepted. Stored values remain unchanged for legacy acceptance code.
func DisplayIssueStatus(status string) string {
	switch status {
	case shared.IssueAccepting, shared.IssueRejected:
		return shared.IssueOpen
	case shared.IssueClosed:
		return shared.IssueAccepted
	default:
		return status
	}
}

// IssueArchivable reports whether an issue in this stored status may be
// archived: only completed (accepted/legacy closed) or cancelled issues.
func IssueArchivable(status string) bool {
	return status == shared.IssueAccepted || status == shared.IssueClosed || status == shared.IssueCancelled
}

// ValidIssueUpdateStatus reports whether issue_update/PATCH may set status.
// accepted is produced only by Final Rollup/acceptance and is rejected with
// CONFLICT by callers; legacy accepting/rejected/closed are not writable.
func ValidIssueUpdateStatus(status string) bool {
	return status == shared.IssueDraft || status == shared.IssueOpen || status == shared.IssueCancelled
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
	total := len(in.Goal) + len(in.Acceptance) + len(in.Constraints)
	if total > DescriptionMaxLen {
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
