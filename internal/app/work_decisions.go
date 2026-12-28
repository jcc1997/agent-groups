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
func (a *App) registerWorkDecisionHandlers() {
	a.RegisterRequestDecisionHandler(shared.RequestKindHandback, a.decideHandbackRequest)
	a.RegisterRequestDecisionHandler(shared.RequestKindFinalRollup, a.decideFinalRollupRequest)
	a.RegisterRequestDecisionHandler(shared.RequestKindProposal, a.decideProposalRequest)
}

// workDecisionAuditActor attributes the business effect of a decision: a Boss
// HTTP decision speaks through CoS but is recorded as Boss, while agent
// decisions are recorded as the deciding agent.
func workDecisionAuditActor(decMsg shared.Message) string {
	if decMsg.BossAuthored {
		return shared.BossMemberID
	}
	return strings.TrimSpace(decMsg.AuthorID)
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
		return shared.Forbidden(fmt.Sprintf("request author role must be %s", want))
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
		return shared.Forbidden("request author role must be leader")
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

func (a *App) decideHandbackRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	if !dec.Approve {
		return shared.RequestResult{}, nil
	}
	if err := workDecisionAuthorRole(ctx, q, reqMsg, shared.RoleNiuma); err != nil {
		return shared.RequestResult{}, err
	}
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return shared.RequestResult{}, shared.BadArg("handback request requires taskId")
	}
	task, found, err := q.GetTask(ctx, taskID)
	if err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	if !found {
		return shared.RequestResult{}, shared.NotFound("task not found: " + taskID)
	}
	if strings.TrimSpace(task.OwnerAgentID) != strings.TrimSpace(reqMsg.AuthorID) {
		return shared.RequestResult{}, shared.BadArg("handback task must be owned by the request author: " + taskID)
	}
	if task.Status != shared.TaskInProgress && task.Status != shared.TaskBlocked {
		return shared.RequestResult{}, shared.Conflict("task must be in_progress (or legacy blocked) for handback: " + task.Status)
	}
	issue, found, err := q.GetIssue(ctx, task.IssueID)
	if err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	if !found {
		return shared.RequestResult{}, shared.NotFound("issue not found for task: " + task.IssueID)
	}
	if issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
		return shared.RequestResult{}, shared.Conflict("task issue is cancelled or archived: " + issue.ID)
	}

	now := nowString()
	task.Status = shared.TaskDone
	task.UpdatedAt = now
	if err := q.UpdateTask(ctx, task); err != nil {
		return shared.RequestResult{}, workDecisionQueryErr(err)
	}
	detail := map[string]any{
		"issueId":           task.IssueID,
		"requestMessageId":  reqMsg.ID,
		"decisionMessageId": decMsg.ID,
	}
	if err := a.auditWith(ctx, q, workDecisionAuditActor(decMsg), "task.complete", task.ID, reqMsg.RoomID, decMsg.ID, detail); err != nil {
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
func (a *App) validateFinalRollupRequestTargets(ctx context.Context, q ports.Queries, reqMsg shared.Message, rawIssueIDs []string) ([]shared.Issue, error) {
	if err := workDecisionActiveLeader(ctx, q, reqMsg); err != nil {
		return nil, err
	}
	issueIDs := dedupeIssueIDs(rawIssueIDs)
	if len(issueIDs) == 0 {
		return nil, shared.BadArg("final_rollup request requires issueIds")
	}
	issues := make([]shared.Issue, 0, len(issueIDs))
	projectID := ""
	for _, issueID := range issueIDs {
		issue, found, err := q.GetIssue(ctx, issueID)
		if err != nil {
			return nil, workDecisionQueryErr(err)
		}
		if !found {
			return nil, shared.NotFound("issue not found: " + issueID)
		}
		if projectID == "" {
			projectID = issue.ProjectID
		} else if issue.ProjectID != projectID {
			return nil, shared.BadArg("final_rollup issues must all belong to the same project")
		}
		if strings.TrimSpace(issue.OwnerAgentID) != strings.TrimSpace(reqMsg.AuthorID) {
			return nil, shared.BadArg("final_rollup issues must be owned by the request author: " + issueID)
		}
		if issue.Status == shared.IssueCancelled || strings.TrimSpace(issue.ArchivedAt) != "" {
			return nil, shared.Conflict("issue is cancelled or archived: " + issueID)
		}
		if issue.Status == shared.IssueAccepted || issue.Status == shared.IssueClosed {
			return nil, shared.Conflict("issue is already completed: " + issueID)
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

func (a *App) decideFinalRollupRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	if !dec.Approve {
		// Rejection is allowed for invalid/foreign targets, but events are only
		// emitted when the whole request message passes the same validation as
		// projection/approval readiness. Invalid/overlapping multi-part
		// messages emit nothing; INTERNAL lookup failures propagate so the
		// decision transaction rolls back.
		parts, verr := a.validateRequestMessageForDecision(ctx, q, reqMsg.RoomID, reqMsg)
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
	issues, verr := a.validateFinalRollupRequestTargets(ctx, q, reqMsg, req.IssueIDs)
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
		if err := a.auditWith(ctx, q, workDecisionAuditActor(decMsg), "issue.complete", issues[i].ID, reqMsg.RoomID, decMsg.ID, detail); err != nil {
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

func composeProposalGoal(background, desiredResult string) string {
	return "背景：\n" + background + "\n\n想要的结果：\n" + desiredResult
}

// proposalProjectID resolves the proposal target project: explicit projectId
// must exist; otherwise the project of the leader's most recently updated
// owned issue is used.
func (a *App) proposalProjectID(ctx context.Context, q ports.Queries, leaderID, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested != "" {
		if _, found, err := q.GetProject(ctx, requested); err != nil {
			return "", workDecisionQueryErr(err)
		} else if !found {
			return "", shared.NotFound("project not found: " + requested)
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
		return "", shared.BadArg("projectId is required for proposal: leader has no owned issue to infer the project from")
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
func (a *App) validateProposalRequestTargets(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent) (proposalRequestTarget, error) {
	if err := workDecisionActiveLeader(ctx, q, reqMsg); err != nil {
		return proposalRequestTarget{}, err
	}
	title := strings.TrimSpace(req.Title)
	background := strings.TrimSpace(req.Background)
	desired := strings.TrimSpace(req.DesiredResult)
	if title == "" {
		return proposalRequestTarget{}, shared.BadArg("proposal request requires title")
	}
	if background == "" {
		return proposalRequestTarget{}, shared.BadArg("proposal request requires background")
	}
	if desired == "" {
		return proposalRequestTarget{}, shared.BadArg("proposal request requires desiredResult")
	}
	if len(title) > work.TitleMaxLen {
		return proposalRequestTarget{}, shared.BadArg("proposal title is too long")
	}
	goal := composeProposalGoal(background, desired)
	if len(goal) > work.DescriptionMaxLen {
		return proposalRequestTarget{}, shared.BadArg("proposal issue text is too long")
	}
	projectID, err := a.proposalProjectID(ctx, q, reqMsg.AuthorID, req.ProjectID)
	if err != nil {
		return proposalRequestTarget{}, err
	}
	return proposalRequestTarget{projectID: projectID, title: title, goal: goal}, nil
}

type validatedRequestPart struct {
	req    shared.RequestContent
	issues []shared.Issue
	title  string
}

// validateRequestMessageForDecision validates one whole request message the
// same way projection needs it to be approvable:
//   - full decision preconditions (role/body/membership/recipient placement)
//     via resolveDecisionRequest;
//   - every request part passes its approval-time target/field validation
//     against current data;
//   - no two final_rollup parts overlap on the same issue (which would make
//     approval fail on the second part).
//
// It returns the validated request parts (final_rollup issues and proposal
// title) for projection entries and reject-event targeting.
func (a *App) validateRequestMessageForDecision(ctx context.Context, q ports.Queries, roomID string, msg shared.Message) ([]validatedRequestPart, error) {
	if _, _, _, verr := a.resolveDecisionRequest(ctx, q, roomID, msg.ID, 0, 0); verr != nil {
		return nil, verr
	}
	parts := make([]validatedRequestPart, 0, len(requestPartsWithIndex(msg.Content)))
	seenFinalIssue := map[string]bool{}
	for _, part := range msg.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil {
			continue
		}
		req := *part.Request
		switch req.Kind {
		case shared.RequestKindFinalRollup:
			issues, verr := a.validateFinalRollupRequestTargets(ctx, q, msg, req.IssueIDs)
			if verr != nil {
				return nil, verr
			}
			for _, issue := range issues {
				if seenFinalIssue[issue.ID] {
					return nil, shared.BadArg("request message has overlapping final_rollup targets: " + issue.ID)
				}
				seenFinalIssue[issue.ID] = true
			}
			parts = append(parts, validatedRequestPart{req: req, issues: issues})
		case shared.RequestKindProposal:
			target, verr := a.validateProposalRequestTargets(ctx, q, msg, req)
			if verr != nil {
				return nil, verr
			}
			parts = append(parts, validatedRequestPart{req: req, title: target.title})
		}
	}
	return parts, nil
}

func (a *App) decideProposalRequest(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	if !dec.Approve {
		return shared.RequestResult{}, nil
	}
	target, verr := a.validateProposalRequestTargets(ctx, q, reqMsg, req)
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
	if err := a.auditWith(ctx, q, workDecisionAuditActor(decMsg), "issue.create", created.ID, reqMsg.RoomID, decMsg.ID, detail); err != nil {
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
