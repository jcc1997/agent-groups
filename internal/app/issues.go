package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// IssueCreateInput is the shared create payload for issue_create / Boss
// POST /api/v1/projects/{id}/issues.
type IssueCreateInput struct {
	ProjectID        string `json:"projectId"`
	Title            string `json:"title"`
	Goal             string `json:"goal"`
	Frame            string `json:"frame"`
	Track            string `json:"track"`
	Priority         string `json:"priority"`
	OwnerAgentID     string `json:"ownerAgentId"`
	WaitingOnIssueID string `json:"waitingOnIssueId"`
	// Status is only honoured by the Boss HTTP create path; the MCP
	// issue_create tool always creates draft (待处理).
	Status string `json:"status,omitempty"`
}

// IssuePatchInput is the shared patch for issue_update and Boss
// PATCH /api/v1/issues/{id}. Pointers distinguish omitted from explicit empty
// (clear) values.
type IssuePatchInput struct {
	Title            *string `json:"title"`
	Goal             *string `json:"goal"`
	Frame            *string `json:"frame"`
	Track            *string `json:"track"`
	Priority         *string `json:"priority"`
	WaitingOnIssueID *string `json:"waitingOnIssueId"`
	OwnerAgentID     *string `json:"ownerAgentId"`
	Status           *string `json:"status"`
	Archived         *bool   `json:"archived"`

	// present records which JSON keys the caller supplied (set by the MCP
	// issue_update handler); it catches explicit null/empty extra fields so a
	// Leader cannot smuggle another field past the frame-only permission.
	present map[string]bool
}

func issuePatchLeaderHasExtraFields(in IssuePatchInput) bool {
	for key := range in.present {
		if key != "issueId" && key != "frame" {
			return true
		}
	}
	return in.Title != nil || in.Goal != nil || in.Track != nil || in.Priority != nil ||
		in.WaitingOnIssueID != nil || in.OwnerAgentID != nil || in.Status != nil || in.Archived != nil
}

// IssueListFilter backs issue_list (MCP). Empty filters match everything.
type IssueListFilter struct {
	ProjectID       string
	Status          string
	Track           string
	OwnerAgentID    string
	Priority        string
	IncludeArchived bool
}

// IssueReadResult is the issue_read / Boss issue detail bundle.
type IssueReadResult struct {
	Issue    shared.Issue
	Tasks    []shared.Task
	Project  shared.Project
	Playbook string
	Tracks   []string
}

func loadIssueActor(ctx context.Context, q ports.Queries, actorID string) (shared.Agent, *shared.Error) {
	if actorID == shared.BossMemberID {
		return shared.Agent{ID: shared.BossMemberID, Role: shared.RoleBoss, Name: "Boss"}, nil
	}
	ag, found, err := q.GetAgent(ctx, actorID)
	if err != nil {
		return shared.Agent{}, internal(err)
	}
	if !found {
		return shared.Agent{}, shared.NewError(shared.CodeUnauthorized, "agent not found for token")
	}
	return ag, nil
}

func validateIssueOwnerTarget(ctx context.Context, q ports.Queries, ownerID string) *shared.Error {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return nil
	}
	ag, found, err := q.GetAgent(ctx, ownerID)
	if err != nil {
		return internal(err)
	}
	if !found {
		return shared.NotFound("owner agent not found")
	}
	if ag.Role != shared.RoleLeader || ag.Status == shared.AgentArchived {
		return shared.BadArg("ownerAgentId must be an active (non-archived) leader")
	}
	return nil
}

func validateIssueText(title, goal, frame string) *shared.Error {
	if strings.TrimSpace(title) == "" {
		return shared.BadArg("title is required")
	}
	if len(title) > work.TitleMaxLen {
		return shared.BadArg("title is too long")
	}
	if len(goal) > work.DescriptionMaxLen || len(frame) > work.DescriptionMaxLen || len(goal)+len(frame) > work.DescriptionMaxLen {
		return shared.BadArg("issue text is too long")
	}
	return nil
}

func validateIssueCreateStatus(status string) *shared.Error {
	switch status {
	case "", shared.IssueDraft, shared.IssueOpen, shared.IssueCancelled:
		return nil
	case shared.IssueAccepted, shared.IssueClosed:
		return shared.Conflict("issue cannot be created as accepted; accepted only comes from an approved Final Rollup request").
			WithHint("create it as draft/open/cancelled; to complete an issue the Leader sends a final_rollup request card via room_say and the CoS approves it with a decision")
	default:
		return shared.BadArg("status must be draft, open, or cancelled")
	}
}

func validateIssueUpdateStatus(status string) *shared.Error {
	switch status {
	case shared.IssueDraft, shared.IssueOpen, shared.IssueCancelled:
		return nil
	case shared.IssueAccepted, shared.IssueClosed:
		return shared.Conflict("issue cannot be completed directly; accepted only comes from an approved Final Rollup request").
			WithHint("to complete an issue the Leader sends a final_rollup request card via room_say and the CoS approves it with a decision; or use status open/draft/cancelled")
	default:
		return shared.BadArg("status must be draft, open, or cancelled")
	}
}

func issueProjectAndPlaybook(ctx context.Context, q ports.Queries, projectID string) (shared.Project, string, *shared.Error) {
	project, found, err := q.GetProject(ctx, projectID)
	if err != nil {
		return shared.Project{}, "", internal(err)
	}
	if !found {
		return shared.Project{}, "", shared.NotFound("project not found")
	}
	playbook := work.ApplyStarterPlaybookContent(project.Playbook)
	return project, playbook, nil
}

func validateWaitingOnIssue(ctx context.Context, q ports.Queries, projectID, selfID, waitingID string) *shared.Error {
	waitingID = strings.TrimSpace(waitingID)
	if waitingID == "" {
		return nil
	}
	if selfID != "" && waitingID == selfID {
		return shared.BadArg("waitingOnIssueId cannot point to the issue itself")
	}
	target, found, err := q.GetIssue(ctx, waitingID)
	if err != nil {
		return internal(err)
	}
	if !found || target.ProjectID != projectID {
		return shared.BadArg("waitingOnIssueId must be an existing issue in the same project")
	}
	return nil
}

func displayIssueCopy(r shared.Issue) shared.Issue {
	r.Status = work.DisplayIssueStatus(r.Status)
	return r
}

func displayIssuesCopy(in []shared.Issue) []shared.Issue {
	out := make([]shared.Issue, len(in))
	for i := range in {
		out[i] = displayIssueCopy(in[i])
	}
	return out
}

// CreateIssueBy creates a new issue through the shared Boss/CoS path.
func (a *App) CreateIssueBy(ctx context.Context, actorID string, in IssueCreateInput) (shared.Issue, error) {
	actor, aerr := loadIssueActor(ctx, a.store, actorID)
	if aerr != nil {
		return shared.Issue{}, aerr
	}
	if actor.Role != shared.RoleCoS && actor.Role != shared.RoleBoss {
		return shared.Issue{}, shared.Forbidden("issue_create is only allowed for the cos")
	}
	projectID := strings.TrimSpace(in.ProjectID)
	if projectID == "" {
		return shared.Issue{}, shared.BadArg("projectId is required")
	}
	title := strings.TrimSpace(in.Title)
	goal := in.Goal
	frame := in.Frame
	if verr := validateIssueText(title, goal, frame); verr != nil {
		return shared.Issue{}, verr
	}
	project, playbook, perr := issueProjectAndPlaybook(ctx, a.store, projectID)
	if perr != nil {
		return shared.Issue{}, perr
	}
	track := strings.TrimSpace(in.Track)
	if verr := work.ValidateIssueTrack(playbook, track); verr != nil {
		return shared.Issue{}, verr
	}
	priority := strings.TrimSpace(in.Priority)
	if priority == "" {
		priority = shared.IssuePriorityMedium
	}
	if verr := work.ValidateIssuePriority(priority); verr != nil {
		return shared.Issue{}, verr
	}
	owner := strings.TrimSpace(in.OwnerAgentID)
	if verr := validateIssueOwnerTarget(ctx, a.store, owner); verr != nil {
		return shared.Issue{}, verr
	}
	waiting := strings.TrimSpace(in.WaitingOnIssueID)
	if verr := validateWaitingOnIssue(ctx, a.store, projectID, "", waiting); verr != nil {
		return shared.Issue{}, verr
	}
	status := strings.TrimSpace(in.Status)
	if verr := validateIssueCreateStatus(status); verr != nil {
		return shared.Issue{}, verr
	}
	if status == "" {
		status = shared.IssueDraft
	}
	now := nowString()
	closedAt := ""
	if status == shared.IssueCancelled {
		closedAt = now
	}
	r := shared.Issue{
		ID:               id.New("iss"),
		ProjectID:        project.ID,
		Title:            title,
		Goal:             goal,
		OwnerAgentID:     owner,
		Priority:         priority,
		Track:            track,
		WaitingOnIssueID: waiting,
		Frame:            frame,
		Status:           status,
		CreatedAt:        now,
		UpdatedAt:        now,
		ClosedAt:         closedAt,
	}
	var created shared.Issue
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		if cerr := q.CreateIssue(ctx, r); cerr != nil {
			return cerr
		}
		got, found, gerr := q.GetIssue(ctx, r.ID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("issue not found after create")
		}
		created = got
		detail := map[string]any{
			"projectId":        created.ProjectID,
			"number":           created.Number,
			"title":            created.Title,
			"status":           created.Status,
			"priority":         created.Priority,
			"track":            created.Track,
			"ownerAgentId":     created.OwnerAgentID,
			"waitingOnIssueId": created.WaitingOnIssueID,
			"frameLength":      len([]rune(created.Frame)),
			"framePreview":     auditPreview(created.Frame),
		}
		return a.auditWith(ctx, q, actorID, "issue.create", created.ID, "", "", detail)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Issue{}, e
		}
		return shared.Issue{}, internal(err)
	}
	a.gitTrigger("issue-create", created.Title)
	a.publish("issue.updated", map[string]any{
		"projectId": created.ProjectID, "issueId": created.ID, "action": "create",
	})
	if actorID == shared.BossMemberID {
		a.notifyIssueCreatedByBoss(ctx, created, project.Name)
	}
	decorated, derr := a.decorateStoredIssue(ctx, created)
	if derr != nil {
		return shared.Issue{}, internal(derr)
	}
	return displayIssueCopy(decorated), nil
}

type issueUpdateOptions struct {
	auditAction    string
	publishAction  string
	convergeSource string
	cancelReason   string
	notifyBoss     bool
}

// issueTxBeforeRecheckHook is a test seam invoked at the start of an issue
// update transaction, before the fresh issue read and permission/field
// validation. Production leaves it nil; tests use it to simulate a concurrent
// ownership or status change so in-transaction re-authorization is exercised
// deterministically.
var issueTxBeforeRecheckHook func(ctx context.Context, q ports.Queries)

// issueTxBeforeWriteHook is a test seam invoked after the fresh read and
// validation but just before the conditional write. Tests use it to simulate
// a writer landing between read and write so the CAS conflict path is covered.
var issueTxBeforeWriteHook func(ctx context.Context, q ports.Queries)

func invokeIssueTxRecheckHook(ctx context.Context, q ports.Queries) {
	if issueTxBeforeRecheckHook != nil {
		issueTxBeforeRecheckHook(ctx, q)
	}
}

func invokeIssueTxBeforeWriteHook(ctx context.Context, q ports.Queries) {
	if issueTxBeforeWriteHook != nil {
		issueTxBeforeWriteHook(ctx, q)
	}
}

// UpdateIssueBy applies the new issue permission matrix for issue_update and
// Boss PATCH /api/v1/issues/{id}.
func (a *App) UpdateIssueBy(ctx context.Context, actorID, issueID string, in IssuePatchInput) (shared.Issue, error) {
	return a.updateIssueBy(ctx, actorID, issueID, in, issueUpdateOptions{
		auditAction: "issue.update", publishAction: "update", convergeSource: "issue_update", notifyBoss: true,
	})
}

func (a *App) updateIssueBy(ctx context.Context, actorID, issueID string, in IssuePatchInput, opt issueUpdateOptions) (shared.Issue, error) {
	issueID = strings.TrimSpace(issueID)
	var (
		r                   shared.Issue
		oldStatus           string
		changed             []string
		noChange            bool
		isBoss              bool
		withdrawnRequestIDs []string
	)
	// Read, authorize, validate and write in one transaction: the store's
	// immediate-lock transaction serializes writers, and the conditional
	// UpdateIssueCAS below additionally guards the row against any stale
	// snapshot. Without this, a stale read could pass an out-of-date Leader
	// ownership check or overwrite a concurrent owner/status/archive change.
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		invokeIssueTxRecheckHook(ctx, q)
		actor, aerr := loadIssueActor(ctx, q, actorID)
		if aerr != nil {
			return aerr
		}
		if issueID == "" {
			return shared.BadArg("issueId is required")
		}
		fresh, found, gerr := q.GetIssue(ctx, issueID)
		if gerr != nil {
			return internal(gerr)
		}
		if !found {
			return shared.NotFound("issue not found")
		}
		r = fresh
		isLeader := actor.Role == shared.RoleLeader
		isCoS := actor.Role == shared.RoleCoS
		isBoss = actor.Role == shared.RoleBoss
		if !isLeader && !isCoS && !isBoss {
			return shared.Forbidden("issue_update is only allowed for the cos, the responsible leader (frame), or the boss")
		}
		if isLeader {
			if strings.TrimSpace(r.OwnerAgentID) != actor.ID {
				return shared.Forbidden("leaders can only update the Frame of an issue they own")
			}
			if issuePatchLeaderHasExtraFields(in) {
				return shared.Forbidden("leaders may only update frame on their own issue; other fields are not allowed")
			}
			if in.Frame == nil {
				return shared.BadArg("frame is required")
			}
		}
		if opt.auditAction == "" {
			opt.auditAction = "issue.update"
		}
		if opt.publishAction == "" {
			opt.publishAction = "update"
		}
		if opt.convergeSource == "" {
			opt.convergeSource = "issue_update"
		}
		old := r
		now := nowString()
		changed = make([]string, 0, 9)
		changes := map[string]any{}
		record := func(field, oldValue, newValue string) {
			changed = append(changed, field)
			var fromVal, toVal any
			switch field {
			case "frame":
				fromVal = auditStringMeta(oldValue)
				toVal = auditStringMeta(newValue)
			default:
				fromVal = oldValue
				toVal = newValue
			}
			changes[field] = map[string]any{"from": fromVal, "to": toVal}
		}
		if in.Title != nil {
			title := strings.TrimSpace(*in.Title)
			if title == "" {
				return shared.BadArg("title must not be empty")
			}
			if len(title) > work.TitleMaxLen {
				return shared.BadArg("title is too long")
			}
			if title != r.Title {
				record("title", r.Title, title)
				r.Title = title
			}
		}
		if in.Goal != nil {
			goal := *in.Goal
			if len(goal) > work.DescriptionMaxLen {
				return shared.BadArg("goal is too long")
			}
			if goal != r.Goal {
				record("goal", r.Goal, goal)
				r.Goal = goal
			}
		}
		if in.Frame != nil {
			frame := *in.Frame
			if len(frame) > work.DescriptionMaxLen {
				return shared.BadArg("frame is too long")
			}
			if frame != r.Frame {
				record("frame", r.Frame, frame)
				r.Frame = frame
			}
		}
		if in.Track != nil {
			track := strings.TrimSpace(*in.Track)
			_, playbook, perr := issueProjectAndPlaybook(ctx, q, r.ProjectID)
			if perr != nil {
				return perr
			}
			if verr := work.ValidateIssueTrack(playbook, track); verr != nil {
				return verr
			}
			if track != r.Track {
				record("track", r.Track, track)
				r.Track = track
			}
		}
		if in.Priority != nil {
			priority := strings.TrimSpace(*in.Priority)
			if verr := work.ValidateIssuePriority(priority); verr != nil {
				return verr
			}
			if priority != r.Priority {
				record("priority", r.Priority, priority)
				r.Priority = priority
			}
		}
		if in.WaitingOnIssueID != nil {
			waiting := strings.TrimSpace(*in.WaitingOnIssueID)
			if verr := validateWaitingOnIssue(ctx, q, r.ProjectID, r.ID, waiting); verr != nil {
				return verr
			}
			if waiting != r.WaitingOnIssueID {
				record("waitingOnIssueId", r.WaitingOnIssueID, waiting)
				r.WaitingOnIssueID = waiting
			}
		}
		if in.OwnerAgentID != nil {
			owner := strings.TrimSpace(*in.OwnerAgentID)
			if verr := validateIssueOwnerTarget(ctx, q, owner); verr != nil {
				return verr
			}
			if owner != r.OwnerAgentID {
				record("ownerAgentId", r.OwnerAgentID, owner)
				r.OwnerAgentID = owner
			}
		}
		oldStatus = r.Status
		if in.Status != nil {
			status := strings.TrimSpace(*in.Status)
			if verr := validateIssueUpdateStatus(status); verr != nil {
				return verr
			}
			if status != r.Status {
				record("status", r.Status, status)
				r.Status = status
			}
		}
		if r.Status == shared.IssueCancelled {
			// Any transition into cancelled (including accepted/closed ->
			// cancelled) records the new cancellation time; only an unchanged
			// already-cancelled issue keeps its prior closed_at.
			if oldStatus != shared.IssueCancelled || r.ClosedAt == "" {
				r.ClosedAt = now
			}
		} else if in.Status != nil {
			if r.ClosedAt != "" {
				r.ClosedAt = ""
			}
			if r.Status == shared.IssueOpen && (oldStatus == shared.IssueAccepted || oldStatus == shared.IssueClosed) {
				r.AcceptanceRound++
			}
		}
		// Keep archived_at consistent: only completed/cancelled issues may be
		// archived; reopening stores clears archived_at.
		oldArchivedAt := r.ArchivedAt
		if in.Archived != nil {
			if *in.Archived {
				if !work.IssueArchivable(r.Status) {
					return shared.Conflict("only accepted or cancelled issues can be archived").
						WithHint("complete or cancel the issue first, then archive it")
				}
				if r.ArchivedAt == "" {
					r.ArchivedAt = now
				}
			} else {
				r.ArchivedAt = ""
			}
		} else if !work.IssueArchivable(r.Status) && r.ArchivedAt != "" {
			r.ArchivedAt = ""
		}
		if (r.ArchivedAt != "") != (oldArchivedAt != "") {
			record("archived", fmt.Sprintf("%t", oldArchivedAt != ""), fmt.Sprintf("%t", r.ArchivedAt != ""))
		}
		if len(changed) == 0 {
			noChange = true
			return nil
		}
		r.UpdatedAt = now
		detail := map[string]any{
			"issueId":         r.ID,
			"projectId":       r.ProjectID,
			"changed":         changed,
			"changes":         changes,
			"status":          r.Status,
			"priority":        r.Priority,
			"track":           r.Track,
			"ownerAgentId":    r.OwnerAgentID,
			"acceptanceRound": r.AcceptanceRound,
		}
		if old.OwnerAgentID != r.OwnerAgentID {
			detail["previousOwnerAgentId"] = old.OwnerAgentID
		}
		if opt.cancelReason != "" {
			detail["reason"] = opt.cancelReason
		}
		invokeIssueTxBeforeWriteHook(ctx, q)
		updated, uerr := q.UpdateIssueCAS(ctx, old, r)
		if uerr != nil {
			return uerr
		}
		if !updated {
			return shared.Conflict("issue was modified concurrently; update not applied").
				WithHint("re-read the issue and re-apply the update; the latest state is stored")
		}
		if _, cerr := a.convergeIssueTasksTx(ctx, q, r, actorID, opt.convergeSource, now); cerr != nil {
			return cerr
		}
		// Cancelling or archiving an issue makes every undecided request tied to
		// it (final_rollup targets and handbacks for its tasks) moot: withdraw
		// them in the same transaction so the cards become 不用批了.
		if r.Status == shared.IssueCancelled || strings.TrimSpace(r.ArchivedAt) != "" {
			ids, werr := a.withdrawRequestsForScopeTx(ctx, q, []string{r.ID}, nil, now)
			if werr != nil {
				return werr
			}
			withdrawnRequestIDs = append(withdrawnRequestIDs, ids...)
		}
		return a.auditWith(ctx, q, actorID, opt.auditAction, r.ID, "", "", detail)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Issue{}, e
		}
		return shared.Issue{}, internal(err)
	}
	if noChange {
		decorated, derr := a.decorateStoredIssue(ctx, r)
		if derr != nil {
			return shared.Issue{}, internal(derr)
		}
		return displayIssueCopy(decorated), nil
	}
	a.gitTrigger("issue-update", r.ID)
	a.publishRequestMessageUpdates(ctx, withdrawnRequestIDs...)
	a.publish("issue.updated", map[string]any{
		"projectId": r.ProjectID, "issueId": r.ID, "action": opt.publishAction,
	})
	if isBoss && opt.notifyBoss {
		name := ""
		if p, _, perr := issueProjectAndPlaybook(ctx, a.store, r.ProjectID); perr == nil {
			name = p.Name
		}
		notifyOpt := opt
		if opt.auditAction == "issue.update" && r.Status != oldStatus && r.Status == shared.IssueOpen &&
			(oldStatus == shared.IssueAccepted || oldStatus == shared.IssueClosed || oldStatus == shared.IssueCancelled) {
			notifyOpt.auditAction = "issue.reopen"
		}
		a.notifyIssueChangedByBoss(ctx, r, changed, name, notifyOpt)
	}
	decorated, derr := a.decorateStoredIssue(ctx, r)
	if derr != nil {
		return shared.Issue{}, internal(derr)
	}
	return displayIssueCopy(decorated), nil
}

// ListIssues backs issue_list (any role): optional project/status/track/owner/
// priority filters; archived issues are excluded unless includeArchived=true.
func (a *App) ListIssues(ctx context.Context, f IssueListFilter) ([]shared.Issue, error) {
	projectID := strings.TrimSpace(f.ProjectID)
	statusFilter := strings.TrimSpace(f.Status)
	if statusFilter != "" {
		switch statusFilter {
		case shared.IssueDraft, shared.IssueOpen, shared.IssueAccepted, shared.IssueCancelled:
		default:
			return nil, shared.BadArg("status filter must be draft, open, accepted, or cancelled")
		}
	}
	priorityFilter := strings.TrimSpace(f.Priority)
	if priorityFilter != "" {
		if verr := work.ValidateIssuePriority(priorityFilter); verr != nil {
			return nil, verr
		}
	}
	trackFilter := strings.TrimSpace(f.Track)
	ownerFilter := strings.TrimSpace(f.OwnerAgentID)
	var raw []shared.Issue
	if projectID != "" {
		if _, found, err := a.store.GetProject(ctx, projectID); err != nil {
			return nil, internal(err)
		} else if !found {
			return nil, mapNotFound("project not found")
		}
		list, err := a.store.ListIssues(ctx, projectID)
		if err != nil {
			return nil, internal(err)
		}
		raw = list
	} else {
		projects, err := a.store.ListProjects(ctx)
		if err != nil {
			return nil, internal(err)
		}
		for _, p := range projects {
			list, lerr := a.store.ListIssues(ctx, p.ID)
			if lerr != nil {
				return nil, internal(lerr)
			}
			raw = append(raw, list...)
		}
	}
	decorated, err := a.decorateIssues(ctx, a.store, raw)
	if err != nil {
		return nil, internal(err)
	}
	out := make([]shared.Issue, 0, len(decorated))
	for _, r := range decorated {
		if !f.IncludeArchived && r.ArchivedAt != "" {
			continue
		}
		displayStatus := work.DisplayIssueStatus(r.Status)
		if statusFilter != "" && displayStatus != statusFilter {
			continue
		}
		if trackFilter != "" && r.Track != trackFilter {
			continue
		}
		if ownerFilter != "" && r.OwnerAgentID != ownerFilter {
			continue
		}
		if priorityFilter != "" && r.Priority != priorityFilter {
			continue
		}
		r.Status = displayStatus
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ProjectID != out[j].ProjectID {
			return out[i].ProjectID < out[j].ProjectID
		}
		if out[i].Number != out[j].Number {
			return out[i].Number < out[j].Number
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out, nil
}

// ReadIssue returns the issue_read bundle: issue, decorated tasks, project
// summary, full Playbook and parsed Track names.
func (a *App) ReadIssue(ctx context.Context, issueID string) (IssueReadResult, error) {
	r, found, err := a.store.GetIssue(ctx, issueID)
	if err != nil {
		return IssueReadResult{}, internal(err)
	}
	if !found {
		return IssueReadResult{}, mapNotFound("issue not found")
	}
	tasks, err := a.store.ListTasks(ctx, issueID)
	if err != nil {
		return IssueReadResult{}, internal(err)
	}
	decorated, derr := a.decorateIssue(ctx, a.store, r, tasks)
	if derr != nil {
		return IssueReadResult{}, internal(derr)
	}
	decoratedTasks, terr := a.decorateTasks(ctx, a.store, r, tasks)
	if terr != nil {
		return IssueReadResult{}, internal(terr)
	}
	project, playbook, perr := issueProjectAndPlaybook(ctx, a.store, r.ProjectID)
	if perr != nil {
		return IssueReadResult{}, perr
	}
	project.Playbook = ""
	return IssueReadResult{
		Issue:    displayIssueCopy(decorated),
		Tasks:    decoratedTasks,
		Project:  project,
		Playbook: playbook,
		Tracks:   work.PlaybookTracks(playbook),
	}, nil
}

func issueFieldLabel(field string) string {
	switch field {
	case "title":
		return "标题"
	case "goal":
		return "目标"
	case "frame":
		return "Frame"
	case "track":
		return "Track"
	case "priority":
		return "优先级"
	case "waitingOnIssueId":
		return "等待的 issue"
	case "ownerAgentId":
		return "负责人"
	case "status":
		return "状态"
	case "archived":
		return "归档"
	case "number":
		return "编号"
	default:
		return field
	}
}

func priorityLabel(priority string) string {
	switch priority {
	case shared.IssuePriorityHigh:
		return "高"
	case shared.IssuePriorityMedium:
		return "中"
	case shared.IssuePriorityLow:
		return "低"
	default:
		return priority
	}
}

func issueStatusLabel(status string) string {
	switch status {
	case shared.IssueDraft:
		return "待处理"
	case shared.IssueOpen, shared.IssueAccepting, shared.IssueRejected:
		return "进行中"
	case shared.IssueAccepted, shared.IssueClosed:
		return "完成"
	case shared.IssueCancelled:
		return "取消"
	default:
		return status
	}
}

func taskStatusLabel(status string) string {
	switch status {
	case shared.TaskBacklog:
		return "待办"
	case shared.TaskInProgress:
		return "进行中"
	case shared.TaskBlocked:
		return "阻塞"
	case shared.TaskDone:
		return "完成"
	case shared.TaskCancelled:
		return "取消"
	default:
		return status
	}
}

func detailString(detail map[string]any, key string) string {
	switch v := detail[key].(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%v", v)
	case bool:
		return fmt.Sprintf("%t", v)
	default:
		return ""
	}
}

func detailFields(detail map[string]any) []string {
	raw, ok := detail["changed"]
	if !ok {
		return nil
	}
	out := []string{}
	switch list := raw.(type) {
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, list...)
	}
	return out
}

func issueChangeFieldValue(detail map[string]any, field, side string) any {
	changes, _ := detail["changes"].(map[string]any)
	change, _ := changes[field].(map[string]any)
	if change == nil {
		return nil
	}
	return change[side]
}

func issueChangeSideString(detail map[string]any, field, side string) string {
	v := issueChangeFieldValue(detail, field, side)
	switch val := v.(type) {
	case string:
		return val
	case map[string]any:
		return detailString(val, "preview")
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", val)
	}
}

func issueChangeSummary(actorLabel string, entry shared.AuditEntry, r shared.Issue, task *shared.Task) string {
	var detail map[string]any
	_ = json.Unmarshal([]byte(entry.Detail), &detail)
	if detail == nil {
		detail = map[string]any{}
	}
	num := r.Number
	title := r.Title
	if t := detailString(detail, "title"); t != "" && entry.Action == "issue.create" {
		title = t
	}
	prefix := fmt.Sprintf("#%d", num)
	taskTitle := ""
	if task != nil {
		taskTitle = task.Title
	}
	issueTitle := "『" + title + "』"
	switch entry.Action {
	case "issue.create":
		return fmt.Sprintf("%s 创建了 issue %s%s", actorLabel, prefix, issueTitle)
	case "issue.complete":
		return fmt.Sprintf("%s 完成了 issue %s%s", actorLabel, prefix, issueTitle)
	case "issue.update":
		fields := detailFields(detail)
		if len(fields) == 1 {
			switch fields[0] {
			case "priority":
				return fmt.Sprintf("%s 把 %s 的优先级改成%s", actorLabel, prefix, priorityLabel(issueChangeSideString(detail, "priority", "to")))
			case "frame":
				return fmt.Sprintf("%s 更新了 Frame", actorLabel)
			case "title":
				return fmt.Sprintf("%s 把 %s 的标题改成『%s』", actorLabel, prefix, issueChangeSideString(detail, "title", "to"))
			case "status":
				return fmt.Sprintf("%s 把 %s 的状态改成%s", actorLabel, prefix, issueStatusLabel(issueChangeSideString(detail, "status", "to")))
			case "ownerAgentId":
				to := issueChangeSideString(detail, "ownerAgentId", "to")
				if to == "" {
					return fmt.Sprintf("%s 把 %s 的负责人置空", actorLabel, prefix)
				}
				return fmt.Sprintf("%s 把 %s 的负责人改成 %s", actorLabel, prefix, to)
			case "archived":
				if issueChangeSideString(detail, "archived", "to") == "true" {
					return fmt.Sprintf("%s 归档了 issue %s", actorLabel, prefix)
				}
				return fmt.Sprintf("%s 取消归档了 issue %s", actorLabel, prefix)
			case "track":
				return fmt.Sprintf("%s 把 %s 的 Track 改成 %s", actorLabel, prefix, issueChangeSideString(detail, "track", "to"))
			case "goal":
				return fmt.Sprintf("%s 更新了 %s 的目标", actorLabel, prefix)
			case "waitingOnIssueId":
				return fmt.Sprintf("%s 更新了 %s 的等待 issue", actorLabel, prefix)
			default:
				return fmt.Sprintf("%s 更新了 %s 的%s", actorLabel, prefix, issueFieldLabel(fields[0]))
			}
		}
		if len(fields) > 1 {
			labels := make([]string, 0, len(fields))
			for _, f := range fields {
				labels = append(labels, issueFieldLabel(f))
			}
			return fmt.Sprintf("%s 更新了 %s 的%s", actorLabel, prefix, strings.Join(labels, "、"))
		}
		return fmt.Sprintf("%s 更新了 issue %s", actorLabel, prefix)
	case "issue.cancel":
		reason := detailString(detail, "reason")
		if reason != "" {
			return fmt.Sprintf("%s 取消了 issue %s（%s）", actorLabel, prefix, reason)
		}
		return fmt.Sprintf("%s 取消了 issue %s", actorLabel, prefix)
	case "issue.reopen":
		return fmt.Sprintf("%s 重新打开了 issue %s", actorLabel, prefix)
	case "issue.archive":
		return fmt.Sprintf("%s 归档了 issue %s", actorLabel, prefix)
	case "issue.unarchive":
		return fmt.Sprintf("%s 取消归档了 issue %s", actorLabel, prefix)
	case "issue.claim", "issue.transfer", "issue.release", "issue.owner.override":
		to := detailString(detail, "to")
		if entry.Action == "issue.claim" && to == "" {
			to = detailString(detail, "actorId")
		}
		if entry.Action == "issue.release" || to == "" {
			return fmt.Sprintf("%s 把 %s 的负责人置空", actorLabel, prefix)
		}
		return fmt.Sprintf("%s 把 %s 的负责人改成 %s", actorLabel, prefix, to)
	case "issue.tasks.converged":
		count := detailString(detail, "changedCount")
		return fmt.Sprintf("%s 收敛了 %s 的 %s 个任务", actorLabel, prefix, count)
	case "task.create":
		return fmt.Sprintf("%s 创建了 %s 的任务『%s』", actorLabel, prefix, taskTitle)
	case "task.assign":
		to := detailString(detail, "ownerAgentId")
		if to == "" {
			return fmt.Sprintf("%s 回收了 %s 的任务『%s』的负责人", actorLabel, prefix, taskTitle)
		}
		return fmt.Sprintf("%s 把 %s 的任务『%s』指派给 %s", actorLabel, prefix, taskTitle, to)
	case "task.status":
		to := detailString(detail, "status")
		if to == "" {
			to = detailString(detail, "toStatus")
		}
		return fmt.Sprintf("%s 把 %s 的任务『%s』状态改成%s", actorLabel, prefix, taskTitle, taskStatusLabel(to))
	case "task.note":
		return fmt.Sprintf("%s 给 %s 的任务『%s』加了备注", actorLabel, prefix, taskTitle)
	case "task.update", "task_assign":
		return fmt.Sprintf("%s 更新了 %s 的任务『%s』", actorLabel, prefix, taskTitle)
	case "task.complete":
		if taskTitle != "" {
			return fmt.Sprintf("%s 完成了 %s 的任务『%s』", actorLabel, prefix, taskTitle)
		}
		return fmt.Sprintf("%s 完成了 %s 的一个任务", actorLabel, prefix)
	default:
		if taskTitle != "" {
			return fmt.Sprintf("%s %s 了 %s 的任务『%s』", actorLabel, entry.Action, prefix, taskTitle)
		}
		return fmt.Sprintf("%s %s 了 issue %s", actorLabel, entry.Action, prefix)
	}
}

// BossIssueChanges implements GET /api/v1/issues/{id}/changes: audit rows for
// the issue itself and its task targets, newest first, with a readable summary.
func (a *App) BossIssueChanges(ctx context.Context, issueID string, limit int) ([]shared.IssueChange, error) {
	issue, found, err := a.store.GetIssue(ctx, issueID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, mapNotFound("issue not found")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	tasks, err := a.store.ListTasks(ctx, issueID)
	if err != nil {
		return nil, internal(err)
	}
	taskByID := make(map[string]*shared.Task, len(tasks))
	targets := make([]string, 0, len(tasks)+1)
	targets = append(targets, issueID)
	for i := range tasks {
		taskByID[tasks[i].ID] = &tasks[i]
		targets = append(targets, tasks[i].ID)
	}
	entries, err := a.store.ListAuditEntriesByTargets(ctx, targets, limit)
	if err != nil {
		return nil, internal(err)
	}
	agentCache := map[string]shared.Agent{}
	getAgent := func(id string) (shared.Agent, bool) {
		if ag, ok := agentCache[id]; ok {
			return ag, true
		}
		ag, ok, gerr := a.store.GetAgent(ctx, id)
		if gerr != nil || !ok {
			return shared.Agent{}, false
		}
		agentCache[id] = ag
		return ag, true
	}
	out := make([]shared.IssueChange, 0, len(entries))
	for _, entry := range entries {
		isBoss := entry.ActorID == shared.BossMemberID
		actorName := entry.ActorID
		actorRole := ""
		actorLabel := entry.ActorID
		if isBoss {
			actorName, actorRole, actorLabel = "Boss", shared.RoleBoss, "Boss"
		} else if ag, ok := getAgent(entry.ActorID); ok {
			actorName, actorRole = ag.Name, ag.Role
			switch ag.Role {
			case shared.RoleCoS:
				actorLabel = "CoS"
			case shared.RoleLeader:
				actorLabel = ag.Name
				if actorLabel == "" {
					actorLabel = "Leader"
				}
			default:
				actorLabel = ag.Name
				if actorLabel == "" {
					actorLabel = ag.Role
				}
			}
		} else if entry.ActorID == "system" {
			actorName, actorLabel = "system", "系统"
		}
		var task *shared.Task
		if t, ok := taskByID[entry.Target]; ok {
			task = t
		}
		var detail json.RawMessage
		var detailObj map[string]any
		if strings.TrimSpace(entry.Detail) != "" && json.Valid([]byte(entry.Detail)) && strings.TrimSpace(entry.Detail) != "{}" {
			detail = json.RawMessage(entry.Detail)
			_ = json.Unmarshal([]byte(entry.Detail), &detailObj)
		}
		roomID, messageID := a.issueChangeAnchors(ctx, entry, detailObj)
		out = append(out, shared.IssueChange{
			ID:        entry.ID,
			ActorID:   entry.ActorID,
			ActorName: actorName,
			ActorRole: actorRole,
			IsBoss:    isBoss,
			Action:    entry.Action,
			Summary:   issueChangeSummary(actorLabel, entry, issue, task),
			Detail:    detail,
			CreatedAt: entry.CreatedAt,
			RoomID:    roomID,
			MessageID: messageID,
		})
	}
	return out, nil
}

// issueChangeAnchors resolves the room/message anchor for a change entry:
// audit source columns first, then structured detail fields, and finally the
// message referenced by detail when only its id is available.
func (a *App) issueChangeAnchors(ctx context.Context, entry shared.AuditEntry, detail map[string]any) (string, string) {
	roomID := strings.TrimSpace(entry.SourceRoomID)
	messageID := strings.TrimSpace(entry.SourceMessageID)
	if roomID == "" {
		roomID = detailString(detail, "roomId")
	}
	if messageID == "" {
		messageID = detailString(detail, "messageId")
		if messageID == "" {
			messageID = detailString(detail, "decisionMessageId")
		}
		if messageID == "" {
			messageID = detailString(detail, "requestMessageId")
		}
	}
	if roomID == "" {
		lookupID := messageID
		if ref := detailString(detail, "requestMessageId"); ref != "" {
			lookupID = ref
		}
		if lookupID != "" {
			if msg, found, err := a.store.GetMessage(ctx, lookupID); err == nil && found {
				roomID = msg.RoomID
			}
		}
	}
	return roomID, messageID
}

func issueChangeLabels(fields []string) []string {
	labels := make([]string, 0, len(fields))
	for _, f := range fields {
		labels = append(labels, issueFieldLabel(f))
	}
	return labels
}

func (a *App) issueOwnerName(ctx context.Context, ownerID string) string {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return ""
	}
	ag, found, err := a.store.GetAgent(ctx, ownerID)
	if err != nil || !found {
		return ownerID
	}
	if ag.Name != "" {
		return ag.Name
	}
	return ag.ID
}

func issueDeepLink(projectID, issueID string) string {
	if projectID == "" || issueID == "" {
		return ""
	}
	return "/projects/" + projectID + "/issues/" + issueID
}

func (a *App) bumpIssueNotice(ctx context.Context, recipientID string, issue shared.Issue, projectName, message string, fields []string) {
	extra := map[string]any{
		"issueId": issue.ID, "number": issue.Number, "issueNumber": issue.Number,
		"title": issue.Title, "status": work.DisplayIssueStatus(issue.Status),
	}
	if link := issueDeepLink(issue.ProjectID, issue.ID); link != "" {
		extra["url"] = link
	}
	a.notifyWorkChangedWithExtra(ctx, recipientID, issue.ProjectID, projectName, message, fields, extra)
}

func (a *App) notifyIssueCreatedByBoss(ctx context.Context, issue shared.Issue, projectName string) {
	fields := []string{"title", "priority"}
	base := fmt.Sprintf("Boss 创建了 issue #%d『%s』", issue.Number, issue.Title)
	if issue.OwnerAgentID != "" {
		fields = append(fields, "ownerAgentId")
		base += "，负责人 " + a.issueOwnerName(ctx, issue.OwnerAgentID)
	}
	if issue.Priority != "" {
		base += "（优先级" + priorityLabel(issue.Priority) + "）"
	}
	if issue.Track != "" {
		fields = append(fields, "track")
	}
	if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.ID != "" {
		a.bumpIssueNotice(ctx, cos.ID, issue, projectName, base, fields)
	}
	if owner := strings.TrimSpace(issue.OwnerAgentID); owner != "" && owner != shared.BossMemberID {
		msg := fmt.Sprintf("Boss 把 issue #%d『%s』交给你负责", issue.Number, issue.Title)
		a.bumpIssueNotice(ctx, owner, issue, projectName, msg, fields)
	}
}

func notificationFieldOrder(changed []string) []string {
	// Keep the priority/Frame order used in product notices (e.g.
	// "Boss 改了 issue #11『标题』的优先级、Frame").
	out := make([]string, 0, len(changed))
	appendField := func(want string) {
		for _, f := range changed {
			if f == want && !containsString(out, want) {
				out = append(out, f)
				return
			}
		}
	}
	for _, first := range []string{"priority", "frame", "title", "goal", "track", "waitingOnIssueId", "ownerAgentId", "status", "archived"} {
		appendField(first)
	}
	for _, f := range changed {
		if !containsString(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func (a *App) notifyIssueChangedByBoss(ctx context.Context, newIssue shared.Issue, changed []string, projectName string, opt issueUpdateOptions) {
	if len(changed) == 0 {
		return
	}
	ordered := notificationFieldOrder(changed)
	labels := issueChangeLabels(ordered)
	var bossMsg string
	switch {
	case opt.auditAction == "issue.cancel" || opt.publishAction == "cancel" ||
		(containsString(changed, "status") && newIssue.Status == shared.IssueCancelled):
		bossMsg = fmt.Sprintf("Boss 取消了 issue #%d『%s』", newIssue.Number, newIssue.Title)
	case opt.auditAction == "issue.reopen" || opt.publishAction == "reopen":
		bossMsg = fmt.Sprintf("Boss 重新打开了 issue #%d", newIssue.Number)
	case len(changed) == 1 && changed[0] == "ownerAgentId":
		if ownerID := strings.TrimSpace(newIssue.OwnerAgentID); ownerID != "" {
			bossMsg = fmt.Sprintf("Boss 把 issue #%d 改派给%s", newIssue.Number, a.issueOwnerName(ctx, ownerID))
		} else {
			bossMsg = fmt.Sprintf("Boss 把 issue #%d 的负责人置空", newIssue.Number)
		}
	default:
		bossMsg = fmt.Sprintf("Boss 改了 issue #%d『%s』的%s", newIssue.Number, newIssue.Title, strings.Join(labels, "、"))
		if containsString(changed, "ownerAgentId") && newIssue.OwnerAgentID != "" {
			bossMsg += "（新负责人：" + a.issueOwnerName(ctx, newIssue.OwnerAgentID) + "）"
		}
		if containsString(changed, "status") {
			bossMsg += "（新状态：" + issueStatusLabel(newIssue.Status) + "）"
		}
	}
	if cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found && cos.ID != "" {
		a.bumpIssueNotice(ctx, cos.ID, newIssue, projectName, bossMsg, changed)
	}
	// Only the currently responsible leader is notified.
	if ownerID := strings.TrimSpace(newIssue.OwnerAgentID); ownerID != "" && ownerID != shared.BossMemberID {
		leaderMsg := fmt.Sprintf("你手上的 issue #%d『%s』改了", newIssue.Number, newIssue.Title)
		a.bumpIssueNotice(ctx, ownerID, newIssue, projectName, leaderMsg, changed)
	}
}
