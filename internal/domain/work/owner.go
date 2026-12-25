package work

import (
	"fmt"
	"strings"

	"agent-groups/internal/domain/shared"
)

// Issue ownership projection constants (derived on read; never stored).
//
//	none     - owner_agent_id is empty (unowned; CoS may assign a leader).
//	active   - the owner is an existing, non-archived leader.
//	archived - the owner agent exists but has been archived.
//	left     - the owner agent record no longer exists (or is no longer a
//	           leader), e.g. a stale owner left behind by data cleanup.
const (
	OwnerStatusNone     = "none"
	OwnerStatusActive   = "active"
	OwnerStatusLeft     = "left"
	OwnerStatusArchived = "archived"
)

// Ownership operation names (MCP issue_owner actions and audit detail).
const (
	OwnerActionClaim    = "claim"
	OwnerActionTransfer = "transfer"
	OwnerActionRelease  = "release"
	// OwnerActionOverride is the Boss HTTP API override action. It bypasses
	// the in-flight protection and always requires a reason and scope.
	OwnerActionOverride = "override"
)

// Audit actions written for ownership changes. The target is the issue
// id; the detail JSON records from/to/reason/scope/in-flight context.
const (
	AuditIssueClaim    = "issue.claim"
	AuditIssueTransfer = "issue.transfer"
	AuditIssueRelease  = "issue.release"
	AuditIssueOverride = "issue.owner.override"
)

// OwnerAuditActions returns every audit action that changes issue
// ownership. Boss owner-audit reads filter audit_log by these actions.
func OwnerAuditActions() []string {
	return []string{AuditIssueClaim, AuditIssueTransfer, AuditIssueRelease, AuditIssueOverride}
}

// AuditActionFor maps an ownership operation to its audit action.
func AuditActionFor(action string, override bool) string {
	if override {
		return AuditIssueOverride
	}
	switch action {
	case OwnerActionClaim:
		return AuditIssueClaim
	case OwnerActionTransfer:
		return AuditIssueTransfer
	case OwnerActionRelease:
		return AuditIssueRelease
	default:
		return ""
	}
}

// OwnerSnapshot is the derived ownership + in-flight projection of one
// issue. It is computed from the issue's owner id, the owner agent
// row (if any), and the issue's tasks.
//
// InFlight means the issue has explicitly marked work: at least one task
// is in_progress. OwnerRunning only reports that the active owner agent's
// runtime status is running; it is informational (display/audit) and never
// makes InFlight true and never triggers the ownership guard. The ownership
// guard only protects an active other owner's issue while it is in
// flight; unowned and stale (left/archived) issues stay claimable even
// if old in-progress tasks remain.
type OwnerSnapshot struct {
	OwnerStatus       string
	OwnerName         string
	OwnerRunning      bool
	InFlight          bool
	InFlightTaskIDs   []string
	InFlightTaskCount int
}

// DescribeOwner derives the ownership projection for an issue.
func DescribeOwner(ownerID string, owner shared.Agent, ownerFound bool, tasks []shared.Task) OwnerSnapshot {
	snap := OwnerSnapshot{OwnerStatus: OwnerStatusNone}
	if strings.TrimSpace(ownerID) != "" {
		snap.OwnerStatus = OwnerStatusLeft
		if ownerFound {
			snap.OwnerName = owner.Name
			switch {
			case owner.Status == shared.AgentArchived:
				snap.OwnerStatus = OwnerStatusArchived
			case owner.Role == shared.RoleLeader:
				snap.OwnerStatus = OwnerStatusActive
			}
		}
	}
	for _, task := range tasks {
		if task.Status == shared.TaskInProgress {
			snap.InFlightTaskIDs = append(snap.InFlightTaskIDs, task.ID)
		}
	}
	snap.InFlightTaskCount = len(snap.InFlightTaskIDs)
	snap.OwnerRunning = snap.OwnerStatus == OwnerStatusActive && ownerFound && owner.Status == shared.AgentRunning
	snap.InFlight = snap.InFlightTaskCount > 0
	return snap
}

// ApplyOwnerSnapshot fills the derived read-projection fields on r.
func ApplyOwnerSnapshot(r *shared.Issue, snap OwnerSnapshot) {
	r.OwnerStatus = snap.OwnerStatus
	r.OwnerName = snap.OwnerName
	r.OwnerRunning = snap.OwnerRunning
	r.InFlight = snap.InFlight
	r.InFlightTaskIDs = append([]string(nil), snap.InFlightTaskIDs...)
	r.InFlightTaskCount = snap.InFlightTaskCount
}

// OwnerChange describes one requested ownership change and the current
// ownership/in-flight state it is evaluated against.
type OwnerChange struct {
	IssueID           string
	ActorID           string
	ActorRole         string
	Action            string // claim|transfer|release
	CurrentOwnerID    string
	CurrentOwnerName  string
	CurrentOwnerState string // none|active|left|archived
	InFlight          bool
	OwnerRunning      bool // informational only; never a guard trigger
	InFlightTaskIDs   []string
	InFlightTaskCount int
	TargetOwnerID     string // final owner id; "" for release
	Reason            string
	Scope             string
	Override          bool // Boss HTTP override: bypass the in-flight guard
}

// CanOverrideHint returns the actionable Boss-override hint shown when an
// actor is blocked by ownership rules. The override is the Boss HTTP request
// itself: it sets the owner directly and does not issue a bypass token.
func CanOverrideHint(issueID string) string {
	return fmt.Sprintf(
		"Boss can override ownership via POST /api/v1/issues/%s/owner (Boss token) with JSON {\"ownerAgentId\":\"<active leader id, or empty to release>\",\"reason\":\"...\",\"scope\":\"in-flight\"}",
		issueID)
}

// ValidateOwnerOverride enforces the Boss override contract: an explicit
// reason and scope are required for every override.
func ValidateOwnerOverride(reason, scope string) *shared.Error {
	reason = strings.TrimSpace(reason)
	scope = strings.TrimSpace(scope)
	if reason == "" {
		return shared.BadArg("reason is required for a Boss ownership override")
	}
	if scope == "" {
		return shared.BadArg("scope is required for a Boss ownership override (for example \"in-flight\" or \"owner\")")
	}
	if len(reason) > 2000 {
		return shared.BadArg("reason is too long (max 2000)")
	}
	if len(scope) > 200 {
		return shared.BadArg("scope is too long (max 200)")
	}
	return nil
}

// ValidateOwnerReason validates an optional reason on agent ownership changes.
func ValidateOwnerReason(reason string) *shared.Error {
	if len(strings.TrimSpace(reason)) > 2000 {
		return shared.BadArg("reason is too long (max 2000)")
	}
	return nil
}

func ownerLabel(c OwnerChange) string {
	name := strings.TrimSpace(c.CurrentOwnerName)
	id := strings.TrimSpace(c.CurrentOwnerID)
	switch {
	case name != "" && id != "" && name != id:
		return fmt.Sprintf("%s (%s)", name, id)
	case name != "":
		return name
	case id != "":
		return id
	default:
		return "(unknown)"
	}
}

func ownerErrorDetails(c OwnerChange, protected bool) map[string]any {
	return map[string]any{
		"issueId":           c.IssueID,
		"ownerAgentId":      c.CurrentOwnerID,
		"ownerName":         c.CurrentOwnerName,
		"ownerStatus":       c.CurrentOwnerState,
		"inFlight":          c.InFlight,
		"ownerRunning":      c.OwnerRunning,
		"inFlightTaskIds":   c.InFlightTaskIDs,
		"inFlightTaskCount": c.InFlightTaskCount,
		"action":            c.Action,
		"protected":         protected,
		"bossOverride": map[string]any{
			"method":   "POST",
			"path":     "/api/v1/issues/" + c.IssueID + "/owner",
			"required": []string{"ownerAgentId", "reason", "scope"},
		},
	}
}

// InFlightProtectedError is the actionable FORBIDDEN error for a non-owner
// leader changing, taking over or starting work on an issue owned by another
// active leader while it is in flight (it has in_progress task(s)). It names
// the owner and the in-progress work, notes that the CoS ownership path is
// not guard-blocked, and points at the Boss override API. OwnerRunning is
// reported in details for audit only and is not an in-flight reason.
func InFlightProtectedError(c OwnerChange) *shared.Error {
	reasons := make([]string, 0, 2)
	if c.InFlightTaskCount > 0 {
		reasons = append(reasons, fmt.Sprintf("%d in-progress task(s): %s",
			c.InFlightTaskCount, strings.Join(c.InFlightTaskIDs, ", ")))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "in-flight work is active")
	}
	msg := fmt.Sprintf("issue is owned by another active leader and in-flight: %s — %s",
		ownerLabel(c), strings.Join(reasons, "; "))
	hint := fmt.Sprintf(
		"in-flight means at least one in_progress task exists; non-owner leaders cannot change, take over or start work on another active leader's in-flight issue via issue_update or task_* tools (whiteboard writes are not guarded). issue_owner is CoS-only for agents and the CoS may claim/transfer/release regardless of in-flight work. Otherwise ask Boss to override via POST /api/v1/issues/%s/owner with {\"ownerAgentId\":\"<active leader id, or empty to release>\",\"reason\":\"...\",\"scope\":\"in-flight\"} (Boss token)",
		c.IssueID)
	return &shared.Error{
		Code:    shared.CodeForbidden,
		Message: msg,
		Hint:    hint,
		Details: ownerErrorDetails(c, true),
	}
}

// AuthorizeOwnerChange applies the PRD 5.3 ownership permission matrix:
//
//   - The Boss HTTP override bypasses agent permissions/guards; the App
//     layer still validates target owner and requires reason/scope.
//   - Agent ownership changes are CoS-only: leaders and Niuma are denied
//     with TOOL_FORBIDDEN (leaders may only edit their own issue's Frame via
//     issue_update).
//   - The CoS may claim/transfer/release any issue, including an active
//     leader's in-flight issue (no old in-flight guard); target validation
//     (active, non-archived leader) and action argument checks stay in the
//     App/here.
//   - Non-owner leaders remain protected from task/work-tool mutations by
//     checkIssueWorkGuard (InFlightProtectedError).
func AuthorizeOwnerChange(c OwnerChange) *shared.Error {
	if c.Override {
		return nil
	}
	if c.ActorRole != shared.RoleCoS {
		return shared.ForbiddenTool("issue_owner is only allowed for the cos")
	}
	target := strings.TrimSpace(c.TargetOwnerID)
	switch c.Action {
	case OwnerActionClaim:
		if target == "" {
			return shared.BadArg("claim requires an owner; specify the active leader target")
		}
	case OwnerActionTransfer:
		if target == "" {
			return shared.BadArg("ownerAgentId is required for transfer")
		}
	case OwnerActionRelease:
		if target != "" {
			return shared.BadArg("release takes no ownerAgentId; omit it or pass an empty string")
		}
	default:
		return shared.BadArg("action must be claim, transfer, or release")
	}
	return nil
}
