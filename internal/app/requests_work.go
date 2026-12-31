package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// registerWorkDecisionHandlers wires the real approval effects for the three
// request kinds (handback, final_rollup, proposal). Each handler runs inside
// the request-decision transaction and only uses the transactional q.
func (r *Requests) registerWorkDecisionHandlers() {
	r.RegisterDecisionHandler(shared.RequestKindHandback, r.decideHandbackRequest)
	r.RegisterDecisionHandler(shared.RequestKindFinalRollup, r.decideFinalRollupRequest)
	r.RegisterDecisionHandler(shared.RequestKindProposal, r.decideProposalRequest)
}

func workDecisionAuthorRole(ctx context.Context, q ports.Queries, reqMsg shared.Message, want string) error {
	role := strings.TrimSpace(reqMsg.AuthorKind)
	ag, found, err := q.GetAgent(ctx, strings.TrimSpace(reqMsg.AuthorID))
	if err != nil {
		return internal(err)
	}
	if found {
		role = ag.Role
	}
	if role != want {
		return shared.Forbidden(fmt.Sprintf("request author role must be %s", want)).
			WithHint("only a " + want + " can send this request kind")
	}
	return nil
}

// workDecisionActiveLeader is the shared "effective Leader" rule for
// final_rollup/proposal requests: the author agent must still exist, still have
// role=leader, and must not be archived.
func workDecisionActiveLeader(ctx context.Context, q ports.Queries, reqMsg shared.Message) error {
	ag, found, err := q.GetAgent(ctx, strings.TrimSpace(reqMsg.AuthorID))
	if err != nil {
		return internal(err)
	}
	if !found || ag.Role != shared.RoleLeader || ag.Status == shared.AgentArchived {
		return shared.Forbidden("request author role must be leader").
			WithHint("the request author must be an active leader (role=leader, not archived)")
	}
	return nil
}

func workDecisionQueryErr(err error) error {
	if err == nil {
		return nil
	}
	if se, ok := shared.AsError(err); ok {
		return se
	}
	return internal(err)
}

// workDecisionValidationInternal reports whether a validation/query error is
// INTERNAL (a real backend failure that must abort and roll back a decision
// or projection) rather than a business rule rejection that can be skipped.
func workDecisionValidationInternal(err error) bool {
	if err == nil {
		return false
	}
	se, ok := shared.AsError(err)
	return !ok || se.Code == shared.CodeInternal
}

// validateHandbackRequestTargets applies the approval-time handback rules
// against current data: the author must be a Niuma, taskId must be present,
// the task must exist and be owned by the author, be in_progress (or legacy
// blocked), and its issue must exist and not be cancelled or archived.
// It is shared by approval and send-time validation so an unapprovable
// handback is rejected when the request card is sent.
func (r *Requests) validateHandbackRequestTargets(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent) (shared.Task, shared.Issue, error) {
	if err := workDecisionAuthorRole(ctx, q, reqMsg, shared.RoleNiuma); err != nil {
		return shared.Task{}, shared.Issue{}, err
	}
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return shared.Task{}, shared.Issue{}, shared.BadArg("handback request requires taskId").
			WithHint("set taskId to the in_progress task you own (see task_list)")
	}
	task, found, err := q.GetTask(ctx, taskID)
	if err != nil {
		return shared.Task{}, shared.Issue{}, workDecisionQueryErr(err)
	}
	if !found {
		return shared.Task{}, shared.Issue{}, shared.NotFound("task not found: " + taskID).
			WithHint("check taskId with task_list")
	}
	if strings.TrimSpace(task.OwnerAgentID) != strings.TrimSpace(reqMsg.AuthorID) {
		return shared.Task{}, shared.Issue{}, shared.BadArg("handback task must be owned by the request author: " + taskID).
			WithHint("use a task assigned to you (ownerAgentId = your agentId); see task_list")
	}
	if task.Status != shared.TaskInProgress && task.Status != shared.TaskBlocked {
		return shared.Task{}, shared.Issue{}, shared.Conflict("task must be in_progress (or legacy blocked) for handback: " + task.Status).
			WithHint("send the handback while the task is in_progress; approval marks the task done automatically")
	}
	issue, found, err := q.GetIssue(ctx, task.IssueID)
	if err != nil {
		return shared.Task{}, shared.Issue{}, workDecisionQueryErr(err)
	}
	if !found {
		return shared.Task{}, shared.Issue{}, shared.NotFound("issue not found for task: " + task.IssueID).
			WithHint("the task references a missing issue; check task_read")
	}
	if issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
		return shared.Task{}, shared.Issue{}, shared.Conflict("task issue is cancelled or archived: " + issue.ID).
			WithHint("a handback cannot complete a task whose issue is cancelled or archived")
	}
	return task, issue, nil
}

func (r *Requests) decideHandbackRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	if !dec.Approve {
		return shared.RequestResult{}, nil
	}
	task, issue, verr := r.validateHandbackRequestTargets(ctx, q, reqMsg, req)
	if verr != nil {
		return shared.RequestResult{}, verr
	}

	now := nowString()
	task.Status = shared.TaskDone
	task.UpdatedAt = now
	if err := q.UpdateTask(ctx, task); err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	// Approving one Handback closes every other undecided Handback for the
	// same task (auto-supersede) so a done task never keeps stale pending
	// cards next to the approved one.
	superseded, serr := r.SupersedePendingHandbacksTx(ctx, q, task.ID, reqMsg.ID, now)
	if serr != nil {
		return shared.RequestResult{}, workDecisionQueryErr(serr)
	}
	stageRequestMessageUpdate(ctx, superseded...)
	detail := map[string]any{
		"issueId":           task.IssueID,
		"requestMessageId":  reqMsg.ID,
		"decisionMessageId": decMsg.ID,
	}
	if err := r.app.auditWith(ctx, q, decisionAuditActor(decMsg), "task.complete", task.ID, reqMsg.RoomID, decMsg.ID, detail); err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	stageDecisionEvent(ctx, "task.updated", map[string]any{
		"projectId": issue.ProjectID, "issueId": issue.ID, "taskId": task.ID, "action": "complete",
	})
	stageDecisionEvent(ctx, "issue.updated", map[string]any{
		"projectId": issue.ProjectID, "issueId": issue.ID, "action": "task-complete",
	})
	result := shared.RequestResult{Label: "task 已完成", RefID: task.ID}
	if task.Number > 0 && issue.ProjectID != "" {
		if link := issueDeepLink(issue.ProjectID, task.IssueID); link != "" {
			result.URL = link + "#task-" + strconv.Itoa(task.Number)
		}
	}
	return result, nil
}

func dedupeIssueIDs(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// validateFinalRollupRequestTargets applies the approval-time target rules for
// one final_rollup request against current data: the request author must still
// be a leader, the deduped issueIds must be non-empty, every issue must exist,
// belong to one project and be owned by the author, and must not be cancelled,
// archived or already completed. It is shared by approval and read-model
// projection so pendingRequest/awaitingCoS never expose a request whose
// approval would fail for target/author reasons.
func (r *Requests) validateFinalRollupRequestTargets(ctx context.Context, q ports.Queries, reqMsg shared.Message, rawIssueIDs []string) ([]shared.Issue, error) {
	if err := workDecisionActiveLeader(ctx, q, reqMsg); err != nil {
		return nil, err
	}
	issueIDs := dedupeIssueIDs(rawIssueIDs)
	if len(issueIDs) == 0 {
		return nil, shared.BadArg("final_rollup request requires issueIds").
			WithHint("set issueIds to one or more open issues you own in the same project (see issue_list)")
	}
	issues := make([]shared.Issue, 0, len(issueIDs))
	projectID := ""
	for _, issueID := range issueIDs {
		issue, found, err := q.GetIssue(ctx, issueID)
		if err != nil {
			return nil, workDecisionQueryErr(err)
		}
		if !found {
			return nil, shared.NotFound("issue not found: " + issueID).
				WithHint("check issueIds with issue_list")
		}
		if projectID == "" {
			projectID = issue.ProjectID
		} else if issue.ProjectID != projectID {
			return nil, shared.BadArg("final_rollup issues must all belong to the same project").
				WithHint("list only issues from one project in a single final_rollup")
		}
		if strings.TrimSpace(issue.OwnerAgentID) != strings.TrimSpace(reqMsg.AuthorID) {
			return nil, shared.BadArg("final_rollup issues must be owned by the request author: " + issueID).
				WithHint("only include issues where ownerAgentId is your agentId; see issue_list")
		}
		if issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
			return nil, shared.Conflict("issue is cancelled or archived: " + issueID).
				WithHint("remove cancelled or archived issues from issueIds")
		}
		if issue.Status == shared.IssueAccepted || issue.Status == shared.IssueClosed {
			return nil, shared.Conflict("issue is already completed: " + issueID).
				WithHint("remove already-completed issues from issueIds; final_rollup accepts only open work")
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

func (r *Requests) decideFinalRollupRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	if !dec.Approve {
		// Rejection is allowed for invalid/foreign targets, but events are only
		// emitted when the whole request message passes the same validation as
		// projection/approval readiness. Invalid/overlapping multi-part
		// messages emit nothing; INTERNAL lookup failures propagate so the
		// decision transaction rolls back.
		parts, verr := r.validateRequestMessageForDecision(ctx, q, reqMsg.RoomID, reqMsg)
		if verr != nil {
			if workDecisionValidationInternal(verr) {
				return shared.RequestResult{}, verr
			}
			return shared.RequestResult{}, nil
		}
		seenTargets := map[string]bool{}
		for _, part := range parts {
			for _, issue := range part.issues {
				if seenTargets[issue.ID] {
					continue
				}
				seenTargets[issue.ID] = true
				stageDecisionEvent(ctx, "issue.updated", map[string]any{
					"projectId": issue.ProjectID, "issueId": issue.ID, "action": "decision-rejected",
				})
			}
		}
		return shared.RequestResult{}, nil
	}
	issues, verr := r.validateFinalRollupRequestTargets(ctx, q, reqMsg, req.IssueIDs)
	if verr != nil {
		return shared.RequestResult{}, verr
	}

	label := "issue 已完成"
	if len(issues) > 1 {
		label = fmt.Sprintf("%d 个 issue 已完成", len(issues))
	}
	now := nowString()
	for i := range issues {
		expected := issues[i]
		issues[i].Status = shared.IssueAccepted
		issues[i].ClosedAt = now
		issues[i].UpdatedAt = now
		ok, err := q.UpdateIssueCAS(ctx, expected, issues[i])
		if err != nil {
			return shared.RequestResult{}, workDecisionQueryErr(err)
		}
		if !ok {
			return shared.RequestResult{}, shared.Conflict("issue was modified concurrently: " + issues[i].ID).
				WithHint("re-read the issue and re-approve the final_rollup decision")
		}
		detail := map[string]any{
			"requestMessageId":  reqMsg.ID,
			"decisionMessageId": decMsg.ID,
			"result":            label,
		}
		if err := r.app.auditWith(ctx, q, decisionAuditActor(decMsg), "issue.complete", issues[i].ID, reqMsg.RoomID, decMsg.ID, detail); err != nil {
			return shared.RequestResult{}, workDecisionQueryErr(err)
		}
		stageDecisionEvent(ctx, "issue.updated", map[string]any{
			"projectId": issues[i].ProjectID, "issueId": issues[i].ID, "action": "complete",
		})
	}
	first := issues[0]
	result := shared.RequestResult{Label: label, RefID: first.ID}
	if link := issueDeepLink(first.ProjectID, first.ID); link != "" {
		result.URL = link
	}
	return result, nil
}

// App delegate kept for existing package-internal decision tests.
func (a *App) decideFinalRollupRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	return a.requests.decideFinalRollupRequest(ctx, q, reqMsg, req, dec, decMsg)
}

func composeProposalGoal(background, desiredResult string) string {
	return "背景：\n" + background + "\n\n想要的结果：\n" + desiredResult
}

// proposalProjectID resolves the proposal target project: explicit projectId
// must exist; otherwise the project of the leader's most recently updated
// owned issue is used.
func (r *Requests) proposalProjectID(ctx context.Context, q ports.Queries, leaderID, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested != "" {
		if _, found, err := q.GetProject(ctx, requested); err != nil {
			return "", workDecisionQueryErr(err)
		} else if !found {
			return "", shared.NotFound("project not found: " + requested).
				WithHint("pass an existing projectId from project_list, or omit projectId to infer it from your most recently updated owned issue")
		}
		return requested, nil
	}
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return "", workDecisionQueryErr(err)
	}
	bestProject := ""
	bestUpdated := ""
	bestCreated := ""
	bestID := ""
	for _, project := range projects {
		issues, lerr := q.ListIssues(ctx, project.ID)
		if lerr != nil {
			return "", workDecisionQueryErr(lerr)
		}
		for _, issue := range issues {
			if strings.TrimSpace(issue.OwnerAgentID) != strings.TrimSpace(leaderID) {
				continue
			}
			if bestProject == "" || issue.UpdatedAt > bestUpdated ||
				(issue.UpdatedAt == bestUpdated && issue.CreatedAt > bestCreated) ||
				(issue.UpdatedAt == bestUpdated && issue.CreatedAt == bestCreated && issue.ID > bestID) {
				bestProject = project.ID
				bestUpdated = issue.UpdatedAt
				bestCreated = issue.CreatedAt
				bestID = issue.ID
			}
		}
	}
	if bestProject == "" {
		return "", shared.BadArg("projectId is required for proposal: leader has no owned issue to infer the project from").
			WithHint("pass projectId explicitly (see project_list), or first own an issue in the target project")
	}
	return bestProject, nil
}

type proposalRequestTarget struct {
	projectID string
	title     string
	goal      string
}

// validateProposalRequestTargets applies the approval-time proposal rules
// against current data: the author must be an effective Leader (exists, role
// leader, not archived), title/background/desiredResult must be non-empty and
// within limits, and projectId must exist or be inferable from the author's
// owned issues. It is shared by approval and awaitingCoS projection so an
// unapprovable proposal is never shown as waiting on the CoS.
func (r *Requests) validateProposalRequestTargets(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent) (proposalRequestTarget, error) {
	if err := workDecisionActiveLeader(ctx, q, reqMsg); err != nil {
		return proposalRequestTarget{}, err
	}
	title := strings.TrimSpace(req.Title)
	background := strings.TrimSpace(req.Background)
	desired := strings.TrimSpace(req.DesiredResult)
	if title == "" {
		return proposalRequestTarget{}, shared.BadArg("proposal request requires title").
			WithHint("include a non-empty title in the proposal request card")
	}
	if background == "" {
		return proposalRequestTarget{}, shared.BadArg("proposal request requires background").
			WithHint("include a non-empty background in the proposal request card")
	}
	if desired == "" {
		return proposalRequestTarget{}, shared.BadArg("proposal request requires desiredResult").
			WithHint("include a non-empty desiredResult in the proposal request card")
	}
	if len(title) > work.TitleMaxLen {
		return proposalRequestTarget{}, shared.BadArg("proposal title is too long").
			WithHint(fmt.Sprintf("shorten title to at most %d characters", work.TitleMaxLen))
	}
	goal := composeProposalGoal(background, desired)
	if len(goal) > work.DescriptionMaxLen {
		return proposalRequestTarget{}, shared.BadArg("proposal issue text is too long").
			WithHint(fmt.Sprintf("shorten background and desiredResult; combined text must fit in %d characters", work.DescriptionMaxLen))
	}
	projectID, err := r.proposalProjectID(ctx, q, reqMsg.AuthorID, req.ProjectID)
	if err != nil {
		return proposalRequestTarget{}, err
	}
	return proposalRequestTarget{projectID: projectID, title: title, goal: goal}, nil
}

type validatedRequestPart struct {
	req       shared.RequestContent
	issues    []shared.Issue
	title     string
	projectID string
}

// requestPartError attaches the content part index and request kind to a
// request-part validation error while preserving the base code, message, hint
// and any existing details.
func requestPartError(err error, partIndex int, kind string) error {
	se, ok := shared.AsError(err)
	if !ok {
		return err
	}
	out := *se
	details := map[string]any{}
	if d, ok := se.Details.(map[string]any); ok {
		for k, v := range d {
			details[k] = v
		}
	}
	details["partIndex"] = partIndex
	if kind != "" {
		details["requestKind"] = kind
	}
	out.Details = details
	return &out
}

// requestMessagePartError attaches the batch message index to a request-part
// validation error while keeping the part details added by requestPartError.
func requestMessagePartError(err error, messageIndex int) error {
	se, ok := shared.AsError(err)
	if !ok {
		return err
	}
	out := *se
	details := map[string]any{}
	if d, ok := se.Details.(map[string]any); ok {
		for k, v := range d {
			details[k] = v
		}
	}
	details["messageIndex"] = messageIndex
	out.Details = details
	return &out
}

// validateRequestPartsForDecision validates every request part of one request
// message against current data the same way approval and projection need it
// to be approvable:
//   - every request part passes its approval-time target/field validation
//     (handback task ownership/state, final_rollup issue ownership/state and
//     same-project rule, proposal fields/project resolution);
//   - no two final_rollup parts overlap on the same issue (which would make
//     approval fail on the second part).
//
// It returns the validated request parts (final_rollup issues and proposal
// title) for projection entries and reject-event targeting. It is shared by
// stored-message validation (projection/reject events) and send-time
// validation in room_say.
func (r *Requests) validateRequestPartsForDecision(ctx context.Context, q ports.Queries, reqMsg shared.Message) ([]validatedRequestPart, error) {
	parts := make([]validatedRequestPart, 0, len(requestPartsWithIndex(reqMsg.Content)))
	seenFinalIssue := map[string]bool{}
	for idx, part := range reqMsg.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil {
			continue
		}
		req := *part.Request
		switch req.Kind {
		case shared.RequestKindHandback:
			if _, _, verr := r.validateHandbackRequestTargets(ctx, q, reqMsg, req); verr != nil {
				return nil, requestPartError(verr, idx, req.Kind)
			}
			parts = append(parts, validatedRequestPart{req: req})
		case shared.RequestKindFinalRollup:
			issues, verr := r.validateFinalRollupRequestTargets(ctx, q, reqMsg, req.IssueIDs)
			if verr != nil {
				return nil, requestPartError(verr, idx, req.Kind)
			}
			for _, issue := range issues {
				if seenFinalIssue[issue.ID] {
					return nil, requestPartError(shared.BadArg("request message has overlapping final_rollup targets: "+issue.ID).
						WithHint("list each issue once across this message's final_rollup parts"), idx, req.Kind)
				}
				seenFinalIssue[issue.ID] = true
			}
			parts = append(parts, validatedRequestPart{req: req, issues: issues})
		case shared.RequestKindProposal:
			target, verr := r.validateProposalRequestTargets(ctx, q, reqMsg, req)
			if verr != nil {
				return nil, requestPartError(verr, idx, req.Kind)
			}
			parts = append(parts, validatedRequestPart{req: req, title: target.title, projectID: target.projectID})
		}
	}
	return parts, nil
}

// validateRequestMessageForDecision validates one stored request message the
// same way projection needs it to be approvable:
//   - full decision preconditions (role/body/membership/recipient placement)
//     via resolveDecisionRequest;
//   - every request part passes its approval-time target/field validation
//     against current data via validateRequestPartsForDecision;
//   - no two final_rollup parts overlap on the same issue (which would make
//     approval fail on the second part).
func (r *Requests) validateRequestMessageForDecision(ctx context.Context, q ports.Queries, roomID string, msg shared.Message) ([]validatedRequestPart, error) {
	if _, _, _, verr := r.resolveDecisionRequest(ctx, q, roomID, msg.ID, 0, 0); verr != nil {
		return nil, verr
	}
	return r.validateRequestPartsForDecision(ctx, q, msg)
}

func (r *Requests) decideProposalRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	if !dec.Approve {
		return shared.RequestResult{}, nil
	}
	target, verr := r.validateProposalRequestTargets(ctx, q, reqMsg, req)
	if verr != nil {
		return shared.RequestResult{}, verr
	}
	title := target.title
	goal := target.goal
	projectID := target.projectID

	now := nowString()
	issue := shared.Issue{
		ID:           id.New("iss"),
		ProjectID:    projectID,
		Title:        title,
		Goal:         goal,
		Priority:     shared.IssuePriorityMedium,
		Status:       shared.IssueDraft,
		OwnerAgentID: "",
		Frame:        "",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := q.CreateIssue(ctx, issue); err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	created, found, err := q.GetIssue(ctx, issue.ID)
	if err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	if !found {
		return shared.RequestResult{}, shared.InternalErr("issue not found after proposal create")
	}
	detail := map[string]any{
		"source":            "proposal",
		"requestMessageId":  reqMsg.ID,
		"decisionMessageId": decMsg.ID,
		"projectId":         created.ProjectID,
	}
	if err := r.app.auditWith(ctx, q, decisionAuditActor(decMsg), "issue.create", created.ID, reqMsg.RoomID, decMsg.ID, detail); err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	stageDecisionEvent(ctx, "issue.updated", map[string]any{
		"projectId": created.ProjectID, "issueId": created.ID, "action": "create",
	})
	result := shared.RequestResult{
		Label: fmt.Sprintf("已新建 issue #%d", created.Number),
		RefID: created.ID,
	}
	if link := issueDeepLink(created.ProjectID, created.ID); link != "" {
		result.URL = link
	}
	return result, nil
}
