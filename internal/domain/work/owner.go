package work

import (
	"fmt"
	"strings"

	"agent-groups/internal/domain/shared"
)

// Requirement ownership projection constants (derived on read; never stored).
//
//	none     - owner_agent_id is empty (unowned; any leader may claim).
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

// Ownership operation names (MCP requirement_owner actions and audit detail).
const (
	OwnerActionClaim    = "claim"
	OwnerActionTransfer = "transfer"
	OwnerActionRelease  = "release"
	// OwnerActionOverride is the Boss HTTP API override action. It bypasses
	// the in-flight protection and always requires a reason and scope.
	OwnerActionOverride = "override"
)

// Audit actions written for ownership changes. The target is the requirement
// id; the detail JSON records from/to/reason/scope/in-flight context.
const (
	AuditRequirementClaim    = "requirement.claim"
	AuditRequirementTransfer = "requirement.transfer"
	AuditRequirementRelease  = "requirement.release"
	AuditRequirementOverride = "requirement.owner.override"
)

// OwnerAuditActions returns every audit action that changes requirement
// ownership. Boss owner-audit reads filter audit_log by these actions.
func OwnerAuditActions() []string {
	return []string{AuditRequirementClaim, AuditRequirementTransfer, AuditRequirementRelease, AuditRequirementOverride}
}

// AuditActionFor maps an ownership operation to its audit action.
func AuditActionFor(action string, override bool) string {
	if override {
		return AuditRequirementOverride
	}
	switch action {
	case OwnerActionClaim:
		return AuditRequirementClaim
	case OwnerActionTransfer:
		return AuditRequirementTransfer
	case OwnerActionRelease:
		return AuditRequirementRelease
	default:
		return ""
	}
}

// OwnerSnapshot is the derived ownership + in-flight projection of one
// requirement. It is computed from the requirement's owner id, the owner agent
// row (if any), and the requirement's tasks.
//
// InFlight means the requirement has explicitly marked work: at least one task
// is in_progress. OwnerRunning only reports that the active owner agent's
// runtime status is running; it is informational (display/audit) and never
// makes InFlight true and never triggers the ownership guard. The ownership
// guard only protects an active other owner's requirement while it is in
// flight; unowned and stale (left/archived) requirements stay claimable even
// if old in-progress tasks remain.
type OwnerSnapshot struct {
	OwnerStatus       string
	OwnerName         string
	OwnerRunning      bool
	InFlight          bool
	InFlightTaskIDs   []string
	InFlightTaskCount int
}

// DescribeOwner derives the ownership projection for a requirement.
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
func ApplyOwnerSnapshot(r *shared.Requirement, snap OwnerSnapshot) {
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
	RequirementID     string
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
func CanOverrideHint(requirementID string) string {
	return fmt.Sprintf(
		"Boss can override ownership via POST /api/v1/requirements/%s/owner (Boss token) with JSON {\"ownerAgentId\":\"<active leader id, or empty to release>\",\"reason\":\"...\",\"scope\":\"in-flight\"}",
		requirementID)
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
		"requirementId":     c.RequirementID,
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
			"path":     "/api/v1/requirements/" + c.RequirementID + "/owner",
			"required": []string{"ownerAgentId", "reason", "scope"},
		},
	}
}

// InFlightProtectedError is the actionable FORBIDDEN error for changing,
// claiming, taking over or starting work on a requirement owned by another
// active leader while it is in flight (it has in_progress task(s)). It names
// the owner and the in-progress work and points non-Boss actors at the Boss
// override API. OwnerRunning is reported in details for audit only and is not
// an in-flight reason.
func InFlightProtectedError(c OwnerChange) *shared.Error {
	reasons := make([]string, 0, 2)
	if c.InFlightTaskCount > 0 {
		reasons = append(reasons, fmt.Sprintf("%d in-progress task(s): %s",
			c.InFlightTaskCount, strings.Join(c.InFlightTaskIDs, ", ")))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "in-flight work is active")
	}
	msg := fmt.Sprintf("requirement is owned by another active leader and in-flight: %s — %s",
		ownerLabel(c), strings.Join(reasons, "; "))
	hint := fmt.Sprintf(
		"in-flight means at least one in_progress task exists; non-Boss actors cannot claim, change, take over or start work on another active leader's in-flight requirement via requirement_owner, requirement_update or task_* tools (whiteboard writes are not guarded). When no in_progress task exists, any leader or secretary may change ownership via requirement_owner (claim|transfer|release). Otherwise ask the owner to transfer/release it, or ask Boss to override via POST /api/v1/requirements/%s/owner with {\"ownerAgentId\":\"<active leader id, or empty to release>\",\"reason\":\"...\",\"scope\":\"in-flight\"} (Boss token)",
		c.RequirementID)
	return &shared.Error{
		Code:    shared.CodeForbidden,
		Message: msg,
		Hint:    hint,
		Details: ownerErrorDetails(c, true),
	}
}

func staleNonOwnerError(c OwnerChange) *shared.Error {
	var msg, hint string
	if c.Action == OwnerActionRelease {
		msg = "only the current owner or the secretary can release this requirement"
		hint = "leaders can claim an unowned or stale (left/archived) requirement for themselves first; or ask the secretary to release it"
	} else {
		msg = "only the current owner or the secretary can transfer this requirement"
		hint = "leaders can claim an unowned or stale (left/archived) requirement for themselves first, then transfer it; or ask the secretary to reassign it"
	}
	return &shared.Error{
		Code:    shared.CodeForbidden,
		Message: msg,
		Hint:    hint,
		Details: ownerErrorDetails(c, false),
	}
}

// AuthorizeOwnerChange applies the ownership lifecycle permission matrix:
//
//   - The Boss override bypasses the in-flight guard (the App layer still
//     validates target owner and requires reason/scope separately).
//   - "In flight" means the requirement has explicitly marked work: at least
//     one in_progress task. ownerRunning is informational only and never a
//     guard trigger.
//   - Not in flight: any leader or secretary (project actor) may change
//     ownership of the requirement regardless of the current owner state
//     (active-other, unowned, left or archived). Leaders may claim only for
//     themselves; target validation (active, non-archived leader) is done by
//     the App layer.
//   - In flight + another active leader owns the requirement: no non-Boss
//     actor (leader or secretary) may claim/transfer/release it. The current
//     owner acting on their own requirement stays allowed.
//   - In flight + unowned/stale owner: there is no active owner to protect,
//     so the stale/unowned safeguard is preserved — a leader may claim for
//     themselves; the secretary may claim/transfer/release.
//   - Idempotent no-op (requested owner == current owner) is allowed for any
//     actor before the protection checks (the App writes no updated_at/audit).
func AuthorizeOwnerChange(c OwnerChange) *shared.Error {
	if c.Override {
		return nil
	}
	target := strings.TrimSpace(c.TargetOwnerID)
	switch c.Action {
	case OwnerActionClaim:
		if target == "" {
			return shared.BadArg("claim requires an owner; specify the active leader or omit ownerAgentId for a leader claiming for themselves")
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
	if c.ActorRole != shared.RoleLeader && c.ActorRole != shared.RoleSecretary {
		return shared.ForbiddenTool("requirement_owner is only allowed for leaders and the secretary")
	}
	// A leader always claims for themselves; handing an unowned/stale
	// requirement to another leader is a secretary/Boss operation (or claim
	// first, then transfer).
	if c.Action == OwnerActionClaim && c.ActorRole == shared.RoleLeader && target != c.ActorID {
		return shared.Forbidden("leaders can only claim a requirement for themselves").
			WithHint("ask the target leader to claim it, or ask the secretary/Boss to reassign it via POST /api/v1/requirements/" + c.RequirementID + "/owner")
	}
	current := strings.TrimSpace(c.CurrentOwnerID)
	// No-op: the requested owner is already the current owner (including
	// releasing an already-unowned requirement). No state change and no audit.
	if target == current {
		return nil
	}
	// The current owner may release or hand over their own requirement even
	// while in flight; the protection exists for *another* active owner.
	if current != "" && c.ActorID == current {
		return nil
	}
	// Another active leader owns the requirement and it has in-progress work:
	// no non-Boss actor may change its ownership.
	if c.CurrentOwnerState == OwnerStatusActive && c.InFlight {
		return InFlightProtectedError(c)
	}
	// Not in flight: any leader or secretary may claim/transfer/release,
	// including an active-other, unowned or stale owner. Leader claim remains
	// self-only (validated above); the App validates the target owner.
	if !c.InFlight {
		return nil
	}
	// In flight but unowned or stale (left/archived) owner: there is no active
	// leader to protect. Preserve the existing safeguard: a leader may claim
	// it for themselves (even with in-progress tasks); the secretary may also
	// claim/transfer/release. A non-owner leader still cannot transfer or
	// release stale work without claiming first.
	if c.ActorRole == shared.RoleSecretary {
		return nil
	}
	switch c.Action {
	case OwnerActionClaim:
		return nil
	case OwnerActionTransfer:
		return staleNonOwnerError(c)
	case OwnerActionRelease:
		return staleNonOwnerError(c)
	}
	return shared.BadArg("invalid ownership action")
}
