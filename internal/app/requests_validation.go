package app

import (
	"context"
	"fmt"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

func requestRecipientFailureMessage(reason string) string {
	switch reason {
	case "recipient_not_member":
		return "request recipient is not a member of this room"
	case "invalid_request_room":
		return "request kind is not allowed in this room type"
	default:
		return "request has no resolvable recipient in this room"
	}
}

// recipientForKind resolves who can approve a request kind and checks
// that the recipient can actually decide in this room (member and compatible
// room kind): handback → the Niuma author's Leader in an office room;
// final_rollup/proposal → CoS in a leader room. ok=false returns a stable
// reason string used in structured validation details.
func (r *Requests) recipientForKind(ctx context.Context, q ports.Queries, roomID, authorID, kind string) (shared.RequestActor, bool, string, error) {
	var recipient shared.RequestActor
	switch kind {
	case shared.RequestKindHandback:
		ag, found, err := q.GetAgent(ctx, authorID)
		if err != nil {
			return shared.RequestActor{}, false, "", err
		}
		if !found {
			return shared.RequestActor{}, false, "recipient_not_found", nil
		}
		leaderID := strings.TrimSpace(ag.LeaderID)
		if leaderID == "" {
			roles, rerr := r.app.inbox.OfficeRoles(ctx, q, roomID)
			if rerr != nil {
				return shared.RequestActor{}, false, "", rerr
			}
			leaderID = roles.leaderID
		}
		if leaderID == "" {
			return shared.RequestActor{}, false, "recipient_not_found", nil
		}
		leader, found, err := q.GetAgent(ctx, leaderID)
		if err != nil {
			return shared.RequestActor{}, false, "", err
		}
		if !found {
			recipient = shared.RequestActor{ID: leaderID, Name: leaderID, Role: shared.RoleLeader}
		} else {
			recipient = requestActorForAgent(leader)
		}
	case shared.RequestKindFinalRollup, shared.RequestKindProposal:
		sec, found, err := q.GetAgentByRole(ctx, shared.RoleCoS)
		if err != nil {
			return shared.RequestActor{}, false, "", err
		}
		if !found {
			return shared.RequestActor{}, false, "recipient_not_found", nil
		}
		recipient = requestActorForAgent(sec)
	default:
		return shared.RequestActor{}, false, "invalid_request_kind", nil
	}
	room, found, err := q.GetRoom(ctx, roomID)
	if err != nil {
		return shared.RequestActor{}, false, "", err
	}
	if !found {
		return recipient, false, "invalid_request_room", nil
	}
	if _, member, err := q.GetRoomMemberByAgent(ctx, roomID, recipient.ID); err != nil {
		return shared.RequestActor{}, false, "", err
	} else if !member {
		return recipient, false, "recipient_not_member", nil
	}
	switch kind {
	case shared.RequestKindHandback:
		if room.Kind != shared.RoomOffice {
			return recipient, false, "invalid_request_room", nil
		}
	case shared.RequestKindFinalRollup, shared.RequestKindProposal:
		if room.Kind != shared.RoomLeader {
			return recipient, false, "invalid_request_room", nil
		}
	}
	return recipient, true, "", nil
}

func decisionPartError(code string, msgIndex, partIndex int, requestID, reason, message string) *shared.Error {
	e := shared.NewError(code, message)
	e.Details = map[string]any{
		"messageIndex": msgIndex,
		"partIndex":    partIndex,
		"requestId":    requestID,
		"reason":       reason,
	}
	return e
}

type requestDecisionActual struct {
	Status            string                `json:"status"`
	Approve           bool                  `json:"approve"`
	DecidedBy         *shared.RequestActor  `json:"decidedBy,omitempty"`
	DecidedAt         string                `json:"decidedAt,omitempty"`
	DecisionMessageID string                `json:"decisionMessageId,omitempty"`
	Reason            string                `json:"reason,omitempty"`
	Result            *shared.RequestResult `json:"result,omitempty"`
}

func requestDecisionState(rec shared.RequestDecisionRecord) shared.MessageRequestState {
	st := shared.MessageRequestState{
		Status:            rec.Status,
		DecidedAt:         rec.DecidedAt,
		DecisionMessageID: rec.DecisionMessageID,
		Reason:            strings.TrimSpace(rec.Reason),
	}
	if rec.DecidedBy.ID != "" || rec.DecidedBy.Name != "" || rec.DecidedBy.Role != "" {
		actor := rec.DecidedBy
		st.DecidedBy = &actor
	}
	if !requestResultEmpty(rec.Result) {
		res := requestResultClean(rec.Result)
		st.Result = &res
	}
	return st
}

func (r *Requests) decisionConflictError(ctx context.Context, q ports.Queries, viewerRole string, msgIndex, partIndex int, requestID string, rec shared.RequestDecisionRecord) *shared.Error {
	st := requestDecisionState(rec)
	st.DecidedBy = r.app.viewerProjection(audienceForRole(viewerRole), q).ProjectRequestActor(ctx, st.DecidedBy)
	actual := requestDecisionActual{
		Status:            st.Status,
		Approve:           rec.Approve,
		DecidedBy:         st.DecidedBy,
		DecidedAt:         st.DecidedAt,
		DecisionMessageID: st.DecisionMessageID,
		Reason:            st.Reason,
		Result:            st.Result,
	}
	e := shared.Conflict("request " + requestID + " has already been " + rec.Status).
		WithHint("only the first decision takes effect; details.actual carries who decided and the result")
	e.Details = map[string]any{
		"messageIndex": msgIndex,
		"partIndex":    partIndex,
		"requestId":    requestID,
		"reason":       "already_decided",
		"actual":       actual,
	}
	return e
}

type requestContentPart struct {
	index int
	part  shared.ContentPart
}

func requestPartsWithIndex(content shared.Content) []requestContentPart {
	out := make([]requestContentPart, 0, 1)
	for i, part := range content {
		if part.Type == shared.ContentTypeRequest {
			out = append(out, requestContentPart{index: i, part: part})
		}
	}
	return out
}

// decisionRequestPartError records both indices: partIndex is the decision
// part inside the decision message, while requestPartIndex identifies the
// offending request part inside the referenced request message.
func decisionRequestPartError(code string, msgIndex, decisionPartIndex, requestPartIndex int, requestID, reason, message string) *shared.Error {
	e := decisionPartError(code, msgIndex, decisionPartIndex, requestID, reason, message)
	if d, ok := e.Details.(map[string]any); ok {
		d["requestPartIndex"] = requestPartIndex
	}
	return e
}

func (r *Requests) resolveDecisionRequest(ctx context.Context, q ports.Queries, roomID, requestID string, msgIndex, partIndex int) (shared.Message, shared.RequestContent, shared.RequestActor, error) {
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionPartError(
			shared.CodeBadArg, msgIndex, partIndex, reqID, "request_required",
			fmt.Sprintf("messages[%d].content[%d]: decision request is required", msgIndex, partIndex))
	}
	reqMsg, found, err := q.GetMessage(ctx, reqID)
	if err != nil {
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, internal(err)
	}
	if !found {
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionPartError(
			shared.CodeBadArg, msgIndex, partIndex, reqID, "request_not_found",
			fmt.Sprintf("messages[%d].content[%d]: request message %s not found", msgIndex, partIndex, reqID))
	}
	if reqMsg.RoomID != roomID {
		e := decisionPartError(
			shared.CodeBadArg, msgIndex, partIndex, reqID, "request_not_in_room",
			fmt.Sprintf("messages[%d].content[%d]: request message %s is not in this room", msgIndex, partIndex, reqID))
		hint := fmt.Sprintf("该请求在房间 %s；请到那个房间回复该请求（request message %s）", reqMsg.RoomID, reqID)
		if rootID := strings.TrimSpace(reqMsg.ThreadRootID); rootID != "" {
			hint += fmt.Sprintf("；它所在的 thread root 是 %s", rootID)
		}
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, e.WithHint(hint)
	}
	requestParts := requestPartsWithIndex(reqMsg.Content)
	if len(requestParts) == 0 {
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionPartError(
			shared.CodeBadArg, msgIndex, partIndex, reqID, "not_request_message",
			fmt.Sprintf("messages[%d].content[%d]: message %s is not a request message", msgIndex, partIndex, reqID))
	}
	// Revalidate every stored request part against the author's actual role,
	// room membership, and that part's recipient/room constraints. A forged or
	// legacy mixed message must be rejected as a whole before any handler runs.
	author, authorFound, err := q.GetAgent(ctx, reqMsg.AuthorID)
	if err != nil {
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, internal(err)
	}
	authorRole := reqMsg.AuthorKind
	if authorFound {
		authorRole = author.Role
	}
	memberChecked := false
	authorMember := false
	var firstReqPart shared.RequestContent
	var recipient shared.RequestActor
	for i, rp := range requestParts {
		partRef := fmt.Sprintf("messages[%d].content[%d]: request %s content[%d]", msgIndex, partIndex, reqID, rp.index)
		if rp.part.Request == nil {
			return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionRequestPartError(
				shared.CodeBadArg, msgIndex, partIndex, rp.index, reqID, "request_required",
				partRef+".request is required")
		}
		reqPart := *rp.part.Request
		if i == 0 {
			firstReqPart = reqPart
		}
		if verr := rooms.ValidateRequestPart(reqPart, authorRole); verr != nil {
			roleReason := "request_author_role_forbidden"
			if d, ok := verr.Details.(map[string]any); ok {
				if rr, _ := d["reason"].(string); rr != "" && rr != "request_role_forbidden" {
					roleReason = rr
				}
			}
			return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionRequestPartError(
				verr.Code, msgIndex, partIndex, rp.index, reqID, roleReason,
				partRef+": author: "+verr.Message)
		}
		if !memberChecked {
			_, member, merr := q.GetRoomMemberByAgent(ctx, roomID, reqMsg.AuthorID)
			if merr != nil {
				return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, internal(merr)
			}
			authorMember = member
			memberChecked = true
		}
		if !authorMember {
			return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionRequestPartError(
				shared.CodeBadArg, msgIndex, partIndex, rp.index, reqID, "request_author_not_member",
				partRef+": author is not a member of this room")
		}
		partRecipient, ok, reason, rerr := r.recipientForKind(ctx, q, roomID, reqMsg.AuthorID, reqPart.Kind)
		if rerr != nil {
			return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, internal(rerr)
		}
		if !ok {
			return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionRequestPartError(
				shared.CodeBadArg, msgIndex, partIndex, rp.index, reqID, reason,
				partRef+": "+requestRecipientFailureMessage(reason))
		}
		if i == 0 {
			recipient = partRecipient
		} else if recipient.ID != partRecipient.ID {
			return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionRequestPartError(
				shared.CodeBadArg, msgIndex, partIndex, rp.index, reqID, "request_recipient_mismatch",
				partRef+": request kind resolves to a different recipient")
		}
	}
	return reqMsg, firstReqPart, recipient, nil
}

func (r *Requests) validateRequestDecider(ctx context.Context, q ports.Queries, roomID string, actor actorInfo, reqMsg shared.Message, recipient shared.RequestActor, msgIndex, partIndex int, requestID string) error {
	if actor.Role == shared.RoleBoss || actor.ID == shared.BossMemberID {
		if room, found, err := q.GetRoom(ctx, roomID); err != nil {
			return internal(err)
		} else if found && (room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice) {
			// T6: Boss may speak in Leader/team rooms as CoS without being a member.
			return nil
		}
		member, err := q.IsBossMember(ctx, roomID)
		if err != nil {
			return internal(err)
		}
		if !member {
			return decisionPartError(shared.CodeForbidden, msgIndex, partIndex, requestID, "boss_not_member",
				"boss is not a member of this room")
		}
		return nil
	}
	if actor.ID == reqMsg.AuthorID {
		return decisionPartError(shared.CodeForbidden, msgIndex, partIndex, requestID, "self_decision",
			fmt.Sprintf("messages[%d].content[%d]: the request author cannot decide their own request %s", msgIndex, partIndex, requestID))
	}
	if actor.ID != recipient.ID {
		return decisionPartError(shared.CodeForbidden, msgIndex, partIndex, requestID, "not_recipient",
			fmt.Sprintf("messages[%d].content[%d]: only the request recipient can decide request %s", msgIndex, partIndex, requestID))
	}
	return nil
}

// ValidateSayBatchRequestTargets validates every request card in a room_say
// batch against the same approval-time target/field rules used by decision
// handlers and pending-request projections: handback task ownership/state,
// final_rollup issue ownership/state/same-project and no overlapping targets,
// and proposal fields/project resolution. Rejecting here prevents "dead"
// requests that would never project into work_overview/pendingRequest and
// only fail on approval. It runs before the posting gate (no side effects)
// and again inside the write transaction (concurrent state change guard).
func (r *Requests) ValidateSayBatchRequestTargets(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, batch rooms.SayBatch) error {
	for i, in := range batch.Messages {
		hasRequest := false
		hasHandback := false
		for _, part := range in.Content {
			if part.Type == shared.ContentTypeRequest && part.Request != nil {
				hasRequest = true
				if part.Request.Kind == shared.RequestKindHandback {
					hasHandback = true
				}
			}
		}
		if !hasRequest {
			continue
		}
		reqMsg := shared.Message{
			RoomID: room.ID, AuthorID: actor.ID, AuthorKind: actor.Role, Content: in.Content,
		}
		if _, verr := r.validateRequestPartsForDecision(ctx, q, reqMsg); verr != nil {
			return requestMessagePartError(verr, i)
		}
		if hasHandback {
			if terr := r.validateHandbackThreadAnchor(ctx, q, room.ID, batch, i, in); terr != nil {
				return terr
			}
		}
	}
	return nil
}

// decisionThreadRoot returns the thread root a decision about reqMsg belongs
// to: the request's own thread root, or the request message itself when the
// request is a main-level message (replying to it starts that thread).
func decisionThreadRoot(reqMsg shared.Message) string {
	if root := strings.TrimSpace(reqMsg.ThreadRootID); root != "" {
		return root
	}
	return reqMsg.ID
}

func taskAnchorIDSet(tasks []shared.Task) map[string]bool {
	set := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		if task.ID != "" {
			set[task.ID] = true
		}
	}
	return set
}

func taskAnchorsOverlap(a, b []shared.Task) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := taskAnchorIDSet(a)
	for _, task := range b {
		if set[task.ID] {
			return true
		}
	}
	return false
}

// validateDecisionThreadOwnership rejects a decision posted into a thread that
// contradicts the referenced request: the request must live in the same thread
// (same thread root, or the request message itself when main-level), or the
// target thread's T1 task anchors must overlap the request's task anchors.
// An explicit reply_to into an unanchored thread stays allowed only when the
// request also carries no task anchor (non-task discussions).
func (r *Requests) validateDecisionThreadOwnership(ctx context.Context, q ports.Queries, roomID string, batch rooms.SayBatch, msgIndex int, in rooms.SayInput, dp sayDecisionPlan) error {
	expected := decisionThreadRoot(dp.reqMsg)
	explicit := firstNonEmpty(in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID)
	if strings.TrimSpace(explicit) == "" {
		return nil // the auto-thread target is the request's own thread
	}
	target, rerr := r.app.resolveThreadRoot(ctx, q, roomID, explicit)
	if rerr != nil {
		if e, ok := shared.AsError(rerr); ok {
			return e
		}
		return internal(rerr)
	}
	if target.ID == expected {
		return nil
	}
	targetAnchors, aerr := r.app.threadAnchorTasks(ctx, q, target)
	if aerr != nil {
		return internal(aerr)
	}
	reqAnchors, berr := r.app.threadAnchorTasks(ctx, q, dp.reqMsg)
	if berr != nil {
		return internal(berr)
	}
	// Explicit cross-thread replies stay allowed when neither side carries task
	// anchors (single chat / non-task topics). Otherwise the request's task
	// anchors must overlap the target thread's anchors.
	if len(targetAnchors) == 0 && len(reqAnchors) == 0 {
		return nil
	}
	if taskAnchorsOverlap(targetAnchors, reqAnchors) {
		return nil
	}
	anchorText := "无 task 锚点"
	if len(targetAnchors) > 0 {
		anchorText = taskHintLabelList(targetAnchors)
	}
	e := decisionPartError(shared.CodeBadArg, msgIndex, dp.partIndex, dp.requestID, "decision_thread_mismatch",
		fmt.Sprintf("messages[%d].content[%d]: decision for request %s does not belong in thread %s (target thread anchors: %s)",
			msgIndex, dp.partIndex, dp.requestID, threadRootHintLabel(target), anchorText))
	return e.WithHint(r.decisionThreadMismatchHint(ctx, q, dp, target, targetAnchors))
}

func (r *Requests) decisionThreadMismatchHint(ctx context.Context, q ports.Queries, dp sayDecisionPlan, target shared.Message, targetAnchors []shared.Task) string {
	targetDesc := "当前 thread " + threadRootHintLabel(target)
	if len(targetAnchors) > 0 {
		targetDesc += " 锚定 " + taskHintLabelList(targetAnchors)
	}
	if rootID := strings.TrimSpace(dp.reqMsg.ThreadRootID); rootID != "" {
		if root, found, err := q.GetMessage(ctx, rootID); err == nil && found {
			return fmt.Sprintf("该请求在 thread %s（thread root %s）；请在该 thread 里回复它（reply_to 请求消息 %q 或 thread root %q）；%s。",
				threadRootHintLabel(root), rootID, dp.requestID, rootID, targetDesc)
		}
	}
	return fmt.Sprintf("该请求是主对话消息 %s；请直接 reply_to 该请求消息（会自动进入它的 thread）；%s。",
		dp.requestID, targetDesc)
}

// validateHandbackThreadAnchor rejects a handback card sent into a thread that
// is clearly anchored to another task. Main-level handbacks and unanchored
// threads (no anchor task) are unaffected.
func (r *Requests) validateHandbackThreadAnchor(ctx context.Context, q ports.Queries, roomID string, batch rooms.SayBatch, msgIndex int, in rooms.SayInput) error {
	explicit := firstNonEmpty(in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID)
	if strings.TrimSpace(explicit) == "" {
		return nil
	}
	root, rerr := r.app.resolveThreadRoot(ctx, q, roomID, explicit)
	if rerr != nil {
		if e, ok := shared.AsError(rerr); ok {
			return e
		}
		return internal(rerr)
	}
	anchors, aerr := r.app.threadAnchorTasks(ctx, q, root)
	if aerr != nil {
		return internal(aerr)
	}
	if len(anchors) == 0 {
		return nil
	}
	anchorSet := taskAnchorIDSet(anchors)
	for idx, part := range in.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil || part.Request.Kind != shared.RequestKindHandback {
			continue
		}
		taskID := strings.TrimSpace(part.Request.TaskID)
		if taskID == "" || anchorSet[taskID] {
			continue
		}
		e := shared.BadArg(fmt.Sprintf("messages[%d].content[%d]: handback task %s does not belong to thread %s (anchored to %s)",
			msgIndex, idx, taskID, threadRootHintLabel(root), taskHintLabelList(anchors)))
		hint := fmt.Sprintf("当前 thread %s 锚定 %s；请到锚定 task %s 的 thread 里发 handback，或改为主对话直接发。",
			threadRootHintLabel(root), taskHintLabelList(anchors), taskID)
		if correct, ok, ferr := r.app.findTaskThreadRoot(ctx, q, roomID, taskID); ferr == nil && ok {
			hint = fmt.Sprintf("正确 thread 是 %s（thread root %s）；当前 thread %s 锚定 %s。",
				threadRootHintLabel(correct), correct.ID, threadRootHintLabel(root), taskHintLabelList(anchors))
		}
		return requestMessagePartError(requestPartError(e.WithHint(hint), idx, shared.RequestKindHandback), msgIndex)
	}
	return nil
}

// sayDecisionPlan is one validated decision part in a room_say message.
type sayDecisionPlan struct {
	partIndex int
	requestID string
	dec       shared.DecisionContent
	reqMsg    shared.Message
	reqPart   shared.RequestContent
	recipient shared.RequestActor
}

// sayMessagePlan carries per-message request/decision planning for one batch.
type sayMessagePlan struct {
	autoThreadRootID string
	decisions        []sayDecisionPlan
}

// PrepareSayBatchDecisions validates request recipients and decision
// targets/authorization before the posting gate. It returns one plan per batch
// message (nil when the batch has no request/decision content).
func (r *Requests) PrepareSayBatchDecisions(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, batch rooms.SayBatch) ([]sayMessagePlan, error) {
	hasAny := false
	for _, in := range batch.Messages {
		if contentHasRequestParts(in.Content) || contentHasDecisionParts(in.Content) {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return nil, nil
	}
	plans := make([]sayMessagePlan, len(batch.Messages))
	seenRequests := map[string]bool{}
	for i, in := range batch.Messages {
		for j, part := range in.Content {
			if part.Type != shared.ContentTypeRequest || part.Request == nil {
				continue
			}
			if _, ok, reason, err := r.recipientForKind(ctx, q, room.ID, actor.ID, part.Request.Kind); err != nil {
				return nil, internal(err)
			} else if !ok {
				return nil, decisionPartError(shared.CodeBadArg, i, j, "", reason,
					fmt.Sprintf("messages[%d].content[%d]: %s", i, j, requestRecipientFailureMessage(reason)))
			}
		}
		var decs []sayDecisionPlan
		for j, part := range in.Content {
			if part.Type != shared.ContentTypeDecision {
				continue
			}
			if part.Decision == nil {
				return nil, decisionPartError(shared.CodeBadArg, i, j, "", "decision_required",
					fmt.Sprintf("messages[%d].content[%d].decision is required", i, j))
			}
			dec := *part.Decision
			reqID := strings.TrimSpace(dec.Request)
			if seenRequests[reqID] {
				return nil, decisionPartError(shared.CodeBadArg, i, j, reqID, "duplicate_request",
					fmt.Sprintf("messages[%d].content[%d]: duplicate decision for request %s", i, j, reqID))
			}
			reqMsg, reqPart, recipient, rerr := r.resolveDecisionRequest(ctx, q, room.ID, reqID, i, j)
			if rerr != nil {
				return nil, rerr
			}
			if aerr := r.validateRequestDecider(ctx, q, room.ID, actor, reqMsg, recipient, i, j, reqID); aerr != nil {
				return nil, aerr
			}
			if rec, found, derr := q.GetRequestDecision(ctx, reqID); derr != nil {
				return nil, internal(derr)
			} else if found {
				return nil, r.decisionConflictError(ctx, q, actor.Role, i, j, reqID, rec)
			}
			seenRequests[reqID] = true
			decs = append(decs, sayDecisionPlan{
				partIndex: j, requestID: reqID, dec: dec, reqMsg: reqMsg, reqPart: reqPart, recipient: recipient,
			})
		}
		explicit := firstNonEmpty(in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID)
		for _, dp := range decs {
			if terr := r.validateDecisionThreadOwnership(ctx, q, room.ID, batch, i, in, dp); terr != nil {
				return nil, terr
			}
		}
		plans[i].decisions = decs
		if len(decs) == 1 && strings.TrimSpace(explicit) == "" {
			rootID := decs[0].reqMsg.ThreadRootID
			if rootID == "" {
				rootID = decs[0].reqMsg.ID
			}
			plans[i].autoThreadRootID = rootID
		}
	}
	return plans, nil
}

// RecheckSayBatchDecisionConflicts re-reads the decisions planned before the
// posting gate. If a concurrent actor decided one of the requests in between,
// the sender is the losing decider and must see CONFLICT with the actual
// result, not NOT_CAUGHT_UP for the decision message that caused the block.
func (r *Requests) RecheckSayBatchDecisionConflicts(ctx context.Context, q ports.Queries, actor actorInfo, plans []sayMessagePlan) error {
	for i := range plans {
		for _, dp := range plans[i].decisions {
			rec, found, err := q.GetRequestDecision(ctx, dp.requestID)
			if err != nil {
				return internal(err)
			}
			if found {
				return r.decisionConflictError(ctx, q, actor.Role, i, dp.partIndex, dp.requestID, rec)
			}
		}
	}
	return nil
}

// ValidateSayBatchDecisionPlanTx revalidates and reloads the plan inside the
// write transaction. The request_decisions primary key is the final atomic
// guard; this check returns the existing actual result for a losing concurrent
// decision.
func (r *Requests) ValidateSayBatchDecisionPlanTx(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, plans []sayMessagePlan) error {
	seen := map[string]bool{}
	for i := range plans {
		for j := range plans[i].decisions {
			dp := &plans[i].decisions[j]
			reqID := strings.TrimSpace(dp.requestID)
			if seen[reqID] {
				return decisionPartError(shared.CodeBadArg, i, dp.partIndex, reqID, "duplicate_request",
					fmt.Sprintf("messages[%d].content[%d]: duplicate decision for request %s", i, dp.partIndex, reqID))
			}
			reqMsg, reqPart, recipient, err := r.resolveDecisionRequest(ctx, q, room.ID, reqID, i, dp.partIndex)
			if err != nil {
				return err
			}
			if aerr := r.validateRequestDecider(ctx, q, room.ID, actor, reqMsg, recipient, i, dp.partIndex, reqID); aerr != nil {
				return aerr
			}
			if rec, found, derr := q.GetRequestDecision(ctx, reqID); derr != nil {
				return internal(derr)
			} else if found {
				return r.decisionConflictError(ctx, q, actor.Role, i, dp.partIndex, reqID, rec)
			}
			seen[reqID] = true
			dp.reqMsg = reqMsg
			dp.reqPart = reqPart
			dp.recipient = recipient
		}
	}
	return nil
}

// InvokeDecisionHandlersTx calls the registered handler for each request part
// in reqMsg inside the active transaction. The first non-empty returned
// result wins (ordinary one-request messages return exactly one).
func (r *Requests) InvokeDecisionHandlersTx(ctx context.Context, q ports.Queries, reqMsg shared.Message, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	var result shared.RequestResult
	for _, part := range reqMsg.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil {
			continue
		}
		handler := r.decisionHandler(part.Request.Kind)
		if handler == nil {
			continue
		}
		res, err := handler(ctx, q, reqMsg, *part.Request, dec, decMsg)
		if err != nil {
			return shared.RequestResult{}, err
		}
		res = requestResultClean(res)
		if requestResultEmpty(result) && !requestResultEmpty(res) {
			result = res
		}
	}
	return result, nil
}

func decisionAuditItem(dp sayDecisionPlan) map[string]any {
	return map[string]any{
		"requestId": dp.requestID,
		"approve":   dp.dec.Approve,
		"kind":      dp.reqPart.Kind,
	}
}

func decisionAuditItems(plans []sayDecisionPlan) []map[string]any {
	items := make([]map[string]any, 0, len(plans))
	for _, dp := range plans {
		items = append(items, decisionAuditItem(dp))
	}
	return items
}

func requestDecisionAuditDetails(roomID, msgID string, actor actorInfo, plans []sayDecisionPlan) map[string]any {
	return map[string]any{
		"roomId":    roomID,
		"messageId": msgID,
		"actorId":   actor.ID,
		"actorRole": actor.Role,
		"decisions": decisionAuditItems(plans),
	}
}

// DecorateMessageRequestViews attaches the derived request/decision
// projections to a message JSON. Storage content is never mutated;
// pending/decided state comes from request_decisions rows.
func (r *Requests) DecorateMessageRequestViews(ctx context.Context, m *shared.Message) {
	if contentHasRequestParts(m.Content) {
		states := make([]shared.MessageRequestState, 0, 1)
		rec, recFound, _ := r.app.store.GetRequestDecision(ctx, m.ID)
		for _, part := range m.Content {
			if part.Type != shared.ContentTypeRequest || part.Request == nil {
				continue
			}
			if recFound {
				states = append(states, requestDecisionState(rec))
				continue
			}
			st := shared.MessageRequestState{Status: shared.RequestStatusPending}
			if actor, ok, _, err := r.recipientForKind(ctx, r.app.store, m.RoomID, m.AuthorID, part.Request.Kind); err == nil && ok {
				a := actor
				st.PendingWith = &a
			}
			states = append(states, st)
		}
		m.Requests = states
	}
	if contentHasDecisionParts(m.Content) {
		summaries := make([]shared.MessageDecisionSummary, 0, 1)
		for _, part := range m.Content {
			if part.Type != shared.ContentTypeDecision || part.Decision == nil {
				continue
			}
			reqID := strings.TrimSpace(part.Decision.Request)
			s := shared.MessageDecisionSummary{Request: reqID, Approve: part.Decision.Approve}
			if reqMsg, found, err := r.app.store.GetMessage(ctx, reqID); err == nil && found {
				if reqPart, ok := firstRequestPart(reqMsg.Content); ok {
					s.Kind = reqPart.Kind
					s.Title = truncateCardTitle(strings.TrimSpace(reqPart.Body))
					s.URL = reqPart.URL
				}
			}
			if rec, found, err := r.app.store.GetRequestDecision(ctx, reqID); err == nil && found && rec.DecisionMessageID == m.ID {
				if rec.DecidedBy.ID != "" || rec.DecidedBy.Name != "" || rec.DecidedBy.Role != "" {
					actor := rec.DecidedBy
					s.DecidedBy = &actor
				}
			}
			if s.DecidedBy == nil {
				actor, _ := r.actorForInfo(ctx, r.app.store, actorInfo{ID: m.AuthorID, Role: m.AuthorKind, AuthorKind: m.AuthorKind})
				s.DecidedBy = &actor
			}
			summaries = append(summaries, s)
		}
		m.Decisions = summaries
	}
}
