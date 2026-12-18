// Package work holds project/requirement/task rules (D4 work tables, D1 §3.2
// work: one acceptance path per requirement, one owner per task, one leader per
// requirement). Storage and transitions across domains are orchestrated by the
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

// ValidRequirementStatus reports whether status is a valid requirement state.
func ValidRequirementStatus(status string) bool {
	switch status {
	case shared.RequirementDraft, shared.RequirementOpen, shared.RequirementAccepting,
		shared.RequirementAccepted, shared.RequirementRejected, shared.RequirementClosed,
		shared.RequirementCancelled:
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

// RequirementClosed reports whether a requirement no longer accepts changes.
func RequirementClosed(status string) bool {
	return status == shared.RequirementAccepted || status == shared.RequirementClosed || status == shared.RequirementCancelled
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

// RequirementInput is the shared create/update payload for requirements.
type RequirementInput struct {
	ProjectID   string
	Title       string
	Goal        string
	Acceptance  string
	Constraints string
	Status      string
}

// ValidateRequirementCreate validates requirement creation input.
func ValidateRequirementCreate(in RequirementInput) *shared.Error {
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
		return shared.BadArg("requirement text is too long")
	}
	return nil
}

// ValidateRequirementPatch validates an update patch.
func ValidateRequirementPatch(hasStatus bool, status string, title string, hasTitle bool) *shared.Error {
	if hasStatus && !ValidRequirementStatus(status) {
		return shared.BadArg("invalid requirement status")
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
	RequirementID string
	Title         string
	Description   string
	Status        string
	OwnerAgentID  string
	Branch        string
	MRURL         string
}

// ValidateTaskCreate validates task creation input.
func ValidateTaskCreate(in TaskInput) *shared.Error {
	if strings.TrimSpace(in.RequirementID) == "" {
		return shared.BadArg("requirementId is required")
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
// D3 §13.5: the secretary has boss-level project/requirement/task access, so
// leaders and the secretary are project actors; niuma only edits objects it
// owns.
func CanEdit(actorRole, actorID, ownerID string) bool {
	return IsProjectActor(actorRole) || actorID == ownerID
}

// IsProjectActor reports whether role may act on project-class objects
// (projects, requirements, tasks) without being their owner. D3 §13.5 gives
// the secretary boss-level project/requirement/task access; niuma keeps its
// existing owner-scoped range.
func IsProjectActor(role string) bool {
	return role == shared.RoleLeader || role == shared.RoleSecretary
}
