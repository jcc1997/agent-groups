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

// IssueInput is the shared create/update payload for issues.
type IssueInput struct {
	ProjectID   string
	Title       string
	Goal        string
	Acceptance  string
	Constraints string
	Status      string
}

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
	IssueID      string
	Title        string
	Description  string
	Status       string
	OwnerAgentID string
	Branch       string
	MRURL        string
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
	if len(in.Description) > DescriptionMaxLen {
		return shared.BadArg("description is too long")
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
