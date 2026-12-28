package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// RequestDecisionHandler is the module-5 registration point for a request
// decision. It runs inside the same SQLite transaction that stores the
// decision message: returning an error rolls back the message, decision rows
// and every other side effect. It is called for both approve=true and
// approve=false (inspect dec.Approve); the optional result is recorded on the
// request decision (the first non-empty result wins when a message has
// multiple request parts).
type RequestDecisionHandler func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error)

// RegisterRequestDecisionHandler registers (or, with nil, removes) the handler
// for a request kind (handback|final_rollup|proposal). Unregistered kinds are
// a no-op for both approval and rejection. Registration is concurrency-safe.
func (a *App) RegisterRequestDecisionHandler(kind string, handler RequestDecisionHandler) {
	kind = strings.TrimSpace(kind)
	a.requestDecisionMu.Lock()
	defer a.requestDecisionMu.Unlock()
	if a.requestDecisionHooks == nil {
		a.requestDecisionHooks = map[string]RequestDecisionHandler{}
	}
	if handler == nil {
		delete(a.requestDecisionHooks, kind)
		return
	}
	a.requestDecisionHooks[kind] = handler
}

func (a *App) requestDecisionHandler(kind string) RequestDecisionHandler {
	a.requestDecisionMu.RLock()
	defer a.requestDecisionMu.RUnlock()
	return a.requestDecisionHooks[kind]
}

// UpdateRequestDecisionResult lets module 5/9 update the optional result line
// after a decision (the request projection reflects it on the next read).
func (a *App) UpdateRequestDecisionResult(ctx context.Context, requestMessageID string, result shared.RequestResult, updatedAt string) error {
	if updatedAt == "" {
		updatedAt = nowString()
	}
	changed, err := a.store.UpdateRequestDecisionResult(ctx, requestMessageID, requestResultClean(result), updatedAt)
	if err != nil {
		return internal(err)
	}
	if changed {
		a.publishRequestMessageUpdates(ctx, requestMessageID)
	}
	return nil
}

// WithdrawRequest marks an undecided request as withdrawn ("不用批了") for
// module 5/9. An already approved/rejected request is never overwritten.
func (a *App) WithdrawRequest(ctx context.Context, requestMessageID, updatedAt string) error {
	if updatedAt == "" {
		updatedAt = nowString()
	}
	changed, err := a.store.WithdrawRequestDecision(ctx, requestMessageID, updatedAt)
	if err != nil {
		return internal(err)
	}
	if changed {
		a.publishRequestMessageUpdates(ctx, requestMessageID)
	}
	return nil
}

// requestTargetScope selects undecided requests tied to issues and/or tasks.
type requestTargetScope struct {
	issueIDs map[string]bool
	taskIDs  map[string]bool
}

func requestMatchesTargetScope(req shared.RequestContent, scope requestTargetScope) bool {
	switch req.Kind {
	case shared.RequestKindHandback:
		return scope.taskIDs[strings.TrimSpace(req.TaskID)]
	case shared.RequestKindFinalRollup:
		for _, issueID := range req.IssueIDs {
			if scope.issueIDs[strings.TrimSpace(issueID)] {
				return true
			}
		}
	}
	// Proposals are project-level and not tied to a single issue or task.
	return false
}

// withdrawRequestsForScopeTx withdraws every undecided request message whose
// target matches the given issues/tasks inside the active transaction and
// returns the message ids whose state changed (callers publish message.updated
// only after the transaction commits). Handback requests target a task, so all
// tasks belonging to the given issues are included. Proposal requests are
// project-level and stay pending. Already approved/rejected/withdrawn requests
// are never overwritten.
func (a *App) withdrawRequestsForScopeTx(ctx context.Context, q ports.Queries, issueIDs, taskIDs []string, now string) ([]string, error) {
	scope := requestTargetScope{
		issueIDs: map[string]bool{},
		taskIDs:  map[string]bool{},
	}
	for _, issueID := range issueIDs {
		issueID = strings.TrimSpace(issueID)
		if issueID == "" {
			continue
		}
		scope.issueIDs[issueID] = true
		tasks, err := q.ListTasks(ctx, issueID)
		if err != nil {
			return nil, err
		}
		for _, task := range tasks {
			if taskID := strings.TrimSpace(task.ID); taskID != "" {
				scope.taskIDs[taskID] = true
			}
		}
	}
	for _, taskID := range taskIDs {
		if taskID = strings.TrimSpace(taskID); taskID != "" {
			scope.taskIDs[taskID] = true
		}
	}
	if len(scope.issueIDs) == 0 && len(scope.taskIDs) == 0 {
		return nil, nil
	}
	msgs, err := q.UndecidedRequestMessages(ctx)
	if err != nil {
		return nil, err
	}
	var withdrawn []string
	for _, msg := range msgs {
		matched := false
		for _, part := range msg.Content {
			if part.Type != shared.ContentTypeRequest || part.Request == nil {
				continue
			}
			if requestMatchesTargetScope(*part.Request, scope) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		changed, werr := q.WithdrawRequestDecision(ctx, msg.ID, now)
		if werr != nil {
			return nil, werr
		}
		if changed {
			withdrawn = append(withdrawn, msg.ID)
		}
	}
	return withdrawn, nil
}

// requestDecisionIDs extracts deduped request message ids decided by a batch's
// plans in first-seen order.
func requestDecisionIDs(plans []sayMessagePlan) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(plans))
	for _, plan := range plans {
		for _, dp := range plan.decisions {
			id := strings.TrimSpace(dp.requestID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// unscopeStoredClientMsgID reverses scopedClientID for event payloads: the
// stored client_msg_id is "<actor>:<raw>#<index>" while API/tool responses
// expose the raw clientRequestId (and message.created strips it the same way).
func unscopeStoredClientMsgID(raw string) string {
	if raw == "" {
		return ""
	}
	if idx := strings.LastIndex(raw, "#"); idx >= 0 && idx+1 < len(raw) {
		digits := true
		for _, r := range raw[idx+1:] {
			if r < '0' || r > '9' {
				digits = false
				break
			}
		}
		if digits {
			raw = raw[:idx]
		}
	}
	if idx := strings.Index(raw, ":"); idx >= 0 {
		raw = raw[idx+1:]
	}
	return raw
}

// publishRequestMessageUpdates emits message.updated for each existing request
// message after its derived decision state changed (decision, result update or
// withdrawal). It reads/decorates the committed message and skips missing ids.
func (a *App) publishRequestMessageUpdates(ctx context.Context, requestMessageIDs ...string) {
	seen := map[string]bool{}
	for _, requestMessageID := range requestMessageIDs {
		requestMessageID = strings.TrimSpace(requestMessageID)
		if requestMessageID == "" || seen[requestMessageID] {
			continue
		}
		seen[requestMessageID] = true
		msg, found, err := a.store.GetMessage(ctx, requestMessageID)
		if err != nil || !found {
			continue
		}
		msg.ClientMsgID = unscopeStoredClientMsgID(msg.ClientMsgID)
		decorated := a.DecorateMessage(ctx, msg)
		a.publish("message.updated", map[string]any{"roomId": decorated.RoomID, "message": decorated})
	}
}

func requestResultEmpty(r shared.RequestResult) bool {
	return strings.TrimSpace(r.Label) == "" && strings.TrimSpace(r.RefID) == "" && strings.TrimSpace(r.URL) == ""
}

func requestResultClean(r shared.RequestResult) shared.RequestResult {
	return shared.RequestResult{
		Label: strings.TrimSpace(r.Label),
		RefID: strings.TrimSpace(r.RefID),
		URL:   strings.TrimSpace(r.URL),
	}
}

func requestActorForAgent(ag shared.Agent) shared.RequestActor {
	name := strings.TrimSpace(ag.Name)
	if ag.Role == shared.RoleCoS {
		name = "CoS"
	}
	if name == "" {
		name = ag.ID
	}
	return shared.RequestActor{ID: ag.ID, Name: name, Role: ag.Role}
}

func bossRequestActor() shared.RequestActor {
	return shared.RequestActor{ID: shared.BossMemberID, Name: "Boss", Role: shared.RoleBoss, IsBoss: true}
}

// coSDecisionActor returns the identity Leader/Niuma should see for a decision
// actually made by Boss: the actual CoS agent's id/name/role, without the Boss
// marker. When CoS has not been created yet, fall back to the generic CoS
// identity (still no Boss marker).
func (a *App) coSDecisionActor(ctx context.Context, q ports.Queries) shared.RequestActor {
	if ag, found, err := q.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found {
		name := strings.TrimSpace(ag.Name)
		if name == "" {
			name = "CoS"
		}
		return shared.RequestActor{ID: ag.ID, Name: name, Role: shared.RoleCoS}
	}
	return shared.RequestActor{ID: shared.RoleCoS, Name: "CoS", Role: shared.RoleCoS}
}

// maskBossDecisionActorForViewer rewrites a Boss decidedBy actor to the CoS
// identity for non-CoS/non-Boss viewers (Leader/Niuma). CoS and Boss views keep
// the real Boss actor. Non-Boss actors pass through unchanged.
func (a *App) maskBossDecisionActorForViewer(ctx context.Context, q ports.Queries, actor *shared.RequestActor, viewerRole string) *shared.RequestActor {
	if actor == nil || viewerRole == shared.RoleCoS || viewerRole == shared.RoleBoss {
		return actor
	}
	if !actor.IsBoss && actor.ID != shared.BossMemberID && actor.Role != shared.RoleBoss {
		return actor
	}
	masked := a.coSDecisionActor(ctx, q)
	return &masked
}

func (a *App) requestActorForInfo(ctx context.Context, q ports.Queries, actor actorInfo) (shared.RequestActor, error) {
	if actor.Role == shared.RoleBoss || actor.ID == shared.BossMemberID {
		return bossRequestActor(), nil
	}
	if actor.Role == shared.RoleCoS {
		return shared.RequestActor{ID: actor.ID, Name: "CoS", Role: shared.RoleCoS}, nil
	}
	ag, found, err := q.GetAgent(ctx, actor.ID)
	if err != nil {
		return shared.RequestActor{}, internal(err)
	}
	if !found {
		name := strings.TrimSpace(actor.ID)
		return shared.RequestActor{ID: actor.ID, Name: name, Role: actor.Role}, nil
	}
	return requestActorForAgent(ag), nil
}

func contentHasDecisionParts(c shared.Content) bool {
	for _, p := range c {
		if p.Type == shared.ContentTypeDecision {
			return true
		}
	}
	return false
}

func contentHasRequestParts(c shared.Content) bool {
	for _, p := range c {
		if p.Type == shared.ContentTypeRequest {
			return true
		}
	}
	return false
}

func firstRequestPart(c shared.Content) (shared.RequestContent, bool) {
	for _, p := range c {
		if p.Type == shared.ContentTypeRequest && p.Request != nil {
			return *p.Request, true
		}
	}
	return shared.RequestContent{}, false
}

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

// requestRecipientForKind resolves who can approve a request kind and checks
// that the recipient can actually decide in this room (member and compatible
// room kind): handback → the Niuma author's Leader in an office room;
// final_rollup/proposal → CoS in a leader room. ok=false returns a stable
// reason string used in structured validation details.
func (a *App) requestRecipientForKind(ctx context.Context, q ports.Queries, roomID, authorID, kind string) (shared.RequestActor, bool, string, error) {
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
			roles, rerr := a.loadOfficeMemberRoles(ctx, q, roomID)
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

func (a *App) requestDecisionConflictError(ctx context.Context, q ports.Queries, viewerRole string, msgIndex, partIndex int, requestID string, rec shared.RequestDecisionRecord) *shared.Error {
	st := requestDecisionState(rec)
	st.DecidedBy = a.maskBossDecisionActorForViewer(ctx, q, st.DecidedBy, viewerRole)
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

func (a *App) resolveDecisionRequest(ctx context.Context, q ports.Queries, roomID, requestID string, msgIndex, partIndex int) (shared.Message, shared.RequestContent, shared.RequestActor, error) {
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
		return shared.Message{}, shared.RequestContent{}, shared.RequestActor{}, decisionPartError(
			shared.CodeBadArg, msgIndex, partIndex, reqID, "request_not_in_room",
			fmt.Sprintf("messages[%d].content[%d]: request message %s is not in this room", msgIndex, partIndex, reqID))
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
				if r, _ := d["reason"].(string); r != "" && r != "request_role_forbidden" {
					roleReason = r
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
		partRecipient, ok, reason, rerr := a.requestRecipientForKind(ctx, q, roomID, reqMsg.AuthorID, reqPart.Kind)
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

func (a *App) validateRequestDecider(ctx context.Context, q ports.Queries, roomID string, actor actorInfo, reqMsg shared.Message, recipient shared.RequestActor, msgIndex, partIndex int, requestID string) error {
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
			fmt.Sprintf("messages[%d].content[%d]: only the request recipient or boss can decide request %s", msgIndex, partIndex, requestID))
	}
	return nil
}

// validateSayBatchRequestTargets validates every request card in a room_say
// batch against the same approval-time target/field rules used by decision
// handlers and pending-request projections: handback task ownership/state,
// final_rollup issue ownership/state/same-project and no overlapping targets,
// and proposal fields/project resolution. Rejecting here prevents "dead"
// requests that would never project into work_overview/pendingRequest and
// only fail on approval. It runs before the posting gate (no side effects)
// and again inside the write transaction (concurrent state change guard).
func (a *App) validateSayBatchRequestTargets(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, batch rooms.SayBatch) error {
	for i, in := range batch.Messages {
		hasRequest := false
		for _, part := range in.Content {
			if part.Type == shared.ContentTypeRequest && part.Request != nil {
				hasRequest = true
				break
			}
		}
		if !hasRequest {
			continue
		}
		reqMsg := shared.Message{
			RoomID: room.ID, AuthorID: actor.ID, AuthorKind: actor.Role, Content: in.Content,
		}
		if _, verr := a.validateRequestPartsForDecision(ctx, q, reqMsg); verr != nil {
			return requestMessagePartError(verr, i)
		}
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

// prepareSayBatchRequestDecisions validates request recipients and decision
// targets/authorization before the posting gate. It returns one plan per batch
// message (nil when the batch has no request/decision content).
func (a *App) prepareSayBatchRequestDecisions(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, batch rooms.SayBatch) ([]sayMessagePlan, error) {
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
			if _, ok, reason, err := a.requestRecipientForKind(ctx, q, room.ID, actor.ID, part.Request.Kind); err != nil {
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
			reqMsg, reqPart, recipient, rerr := a.resolveDecisionRequest(ctx, q, room.ID, reqID, i, j)
			if rerr != nil {
				return nil, rerr
			}
			if aerr := a.validateRequestDecider(ctx, q, room.ID, actor, reqMsg, recipient, i, j, reqID); aerr != nil {
				return nil, aerr
			}
			if rec, found, derr := q.GetRequestDecision(ctx, reqID); derr != nil {
				return nil, internal(derr)
			} else if found {
				return nil, a.requestDecisionConflictError(ctx, q, actor.Role, i, j, reqID, rec)
			}
			seenRequests[reqID] = true
			decs = append(decs, sayDecisionPlan{
				partIndex: j, requestID: reqID, dec: dec, reqMsg: reqMsg, reqPart: reqPart, recipient: recipient,
			})
		}
		plans[i].decisions = decs
		if len(decs) == 1 {
			explicit := firstNonEmpty(in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID)
			if strings.TrimSpace(explicit) == "" {
				rootID := decs[0].reqMsg.ThreadRootID
				if rootID == "" {
					rootID = decs[0].reqMsg.ID
				}
				plans[i].autoThreadRootID = rootID
			}
		}
	}
	return plans, nil
}

// recheckSayBatchDecisionConflicts re-reads the decisions planned before the
// posting gate. If a concurrent actor decided one of the requests in between,
// the sender is the losing decider and must see CONFLICT with the actual
// result, not NOT_CAUGHT_UP for the decision message that caused the block.
func (a *App) recheckSayBatchDecisionConflicts(ctx context.Context, q ports.Queries, actor actorInfo, plans []sayMessagePlan) error {
	for i := range plans {
		for _, dp := range plans[i].decisions {
			rec, found, err := q.GetRequestDecision(ctx, dp.requestID)
			if err != nil {
				return internal(err)
			}
			if found {
				return a.requestDecisionConflictError(ctx, q, actor.Role, i, dp.partIndex, dp.requestID, rec)
			}
		}
	}
	return nil
}

// validateSayBatchDecisionPlanTx revalidates and reloads the plan inside the
// write transaction. The request_decisions primary key is the final atomic
// guard; this check returns the existing actual result for a losing concurrent
// decision.
func (a *App) validateSayBatchDecisionPlanTx(ctx context.Context, q ports.Queries, room shared.Room, actor actorInfo, plans []sayMessagePlan) error {
	seen := map[string]bool{}
	for i := range plans {
		for j := range plans[i].decisions {
			dp := &plans[i].decisions[j]
			reqID := strings.TrimSpace(dp.requestID)
			if seen[reqID] {
				return decisionPartError(shared.CodeBadArg, i, dp.partIndex, reqID, "duplicate_request",
					fmt.Sprintf("messages[%d].content[%d]: duplicate decision for request %s", i, dp.partIndex, reqID))
			}
			reqMsg, reqPart, recipient, err := a.resolveDecisionRequest(ctx, q, room.ID, reqID, i, dp.partIndex)
			if err != nil {
				return err
			}
			if aerr := a.validateRequestDecider(ctx, q, room.ID, actor, reqMsg, recipient, i, dp.partIndex, reqID); aerr != nil {
				return aerr
			}
			if rec, found, derr := q.GetRequestDecision(ctx, reqID); derr != nil {
				return internal(derr)
			} else if found {
				return a.requestDecisionConflictError(ctx, q, actor.Role, i, dp.partIndex, reqID, rec)
			}
			seen[reqID] = true
			dp.reqMsg = reqMsg
			dp.reqPart = reqPart
			dp.recipient = recipient
		}
	}
	return nil
}

// invokeRequestDecisionHandlersTx calls the registered handler for each
// request part in reqMsg inside the active transaction. The first non-empty
// returned result wins (ordinary one-request messages return exactly one).
func (a *App) invokeRequestDecisionHandlersTx(ctx context.Context, q ports.Queries, reqMsg shared.Message, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error) {
	var result shared.RequestResult
	for _, part := range reqMsg.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil {
			continue
		}
		handler := a.requestDecisionHandler(part.Request.Kind)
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

// decorateRequestViews attaches the derived request/decision projections to a
// message JSON. Storage content is never mutated; pending/decided state comes
// from request_decisions rows.
func (a *App) decorateRequestViews(ctx context.Context, m *shared.Message) {
	if contentHasRequestParts(m.Content) {
		states := make([]shared.MessageRequestState, 0, 1)
		rec, recFound, _ := a.store.GetRequestDecision(ctx, m.ID)
		for _, part := range m.Content {
			if part.Type != shared.ContentTypeRequest || part.Request == nil {
				continue
			}
			if recFound {
				states = append(states, requestDecisionState(rec))
				continue
			}
			st := shared.MessageRequestState{Status: shared.RequestStatusPending}
			if actor, ok, _, err := a.requestRecipientForKind(ctx, a.store, m.RoomID, m.AuthorID, part.Request.Kind); err == nil && ok {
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
			if reqMsg, found, err := a.store.GetMessage(ctx, reqID); err == nil && found {
				if reqPart, ok := firstRequestPart(reqMsg.Content); ok {
					s.Kind = reqPart.Kind
					s.Title = truncateCardTitle(strings.TrimSpace(reqPart.Body))
					s.URL = reqPart.URL
				}
			}
			if rec, found, err := a.store.GetRequestDecision(ctx, reqID); err == nil && found && rec.DecisionMessageID == m.ID {
				if rec.DecidedBy.ID != "" || rec.DecidedBy.Name != "" || rec.DecidedBy.Role != "" {
					actor := rec.DecidedBy
					s.DecidedBy = &actor
				}
			}
			if s.DecidedBy == nil {
				actor, _ := a.requestActorForInfo(ctx, a.store, actorInfo{ID: m.AuthorID, Role: m.AuthorKind, AuthorKind: m.AuthorKind})
				s.DecidedBy = &actor
			}
			summaries = append(summaries, s)
		}
		m.Decisions = summaries
	}
}

// bossRequestDecision implements POST /api/v1/rooms/{id}/messages with content
// decision parts: the stored message is authored by CoS, while the decision
// record/audit identify Boss as the operator (decidedBy.isBoss=true).
func (a *App) bossRequestDecision(ctx context.Context, roomID string, in shared.BossMessageInput) (shared.Message, error) {
	if verr := validateBossMessageViewContext(in); verr != nil {
		return shared.Message{}, verr
	}
	room, found, err := a.store.GetRoom(ctx, roomID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, mapNotFound("room not found")
	}
	if room.Status == shared.RoomClosed {
		return shared.Message{}, shared.NewError(shared.CodeRoomClosed, "room is closed")
	}
	if room.Kind != shared.RoomLeader && room.Kind != shared.RoomOffice {
		bossMember, merr := a.store.IsBossMember(ctx, roomID)
		if merr != nil {
			return shared.Message{}, internal(merr)
		}
		if !bossMember {
			return shared.Message{}, shared.Forbidden("boss is not a member of this room")
		}
	}
	cos, found, err := a.store.GetAgentByRole(ctx, shared.RoleCoS)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, shared.NewError(shared.CodeCoSNotCreated, "cos agent is required to record a boss request decision")
	}

	clientMsgID := strings.TrimSpace(in.ClientRequestID)
	scopedID := scopedClientID(shared.BossMemberID, clientMsgID, 0)
	if clientMsgID != "" {
		if existing, derr := a.messagesByClientIDs(ctx, []string{scopedID}); derr != nil {
			return shared.Message{}, derr
		} else if len(existing) == 1 {
			existing[0].ClientMsgID = clientMsgID
			return a.DecorateMessage(ctx, existing[0]), nil
		}
	}

	batch := rooms.SayBatch{
		RoomID:          roomID,
		ReplyTo:         in.ThreadRootID,
		ThreadRootID:    in.ThreadRootID,
		Messages:        []rooms.SayInput{{Kind: shared.MessageText, Content: in.Content, Data: in.Data, ReplyTo: in.ThreadRootID}},
		Mentions:        in.Mentions,
		ClientRequestID: in.ClientRequestID,
	}
	actor := bossActor()
	plans, perr := a.prepareSayBatchRequestDecisions(ctx, a.store, room, actor, batch)
	if perr != nil {
		if e, ok := shared.AsError(perr); ok {
			return shared.Message{}, e
		}
		return shared.Message{}, internal(perr)
	}
	mentions, merr := a.validateBossMentions(ctx, a.store, roomID, in.Mentions)
	if merr != nil {
		return shared.Message{}, merr
	}
	if (room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice) && len(mentions) == 0 {
		if leaderID := a.roomLeaderID(ctx, roomID); leaderID != "" {
			mentions = append(mentions, leaderID)
		}
	}
	now := nowString()
	var (
		msg           shared.Message
		resolvedRoot  shared.Message
		pendingInvite []pendingThreadInvite
		changes       []SiteChange
	)
	ctx, decisionEvents := withDecisionEventCollector(ctx)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		if len(plans) > 0 {
			if verr := a.validateSayBatchDecisionPlanTx(ctx, q, room, actor, plans); verr != nil {
				return verr
			}
		}
		threadRoot := strings.TrimSpace(in.ThreadRootID)
		if threadRoot == "" && len(plans) > 0 {
			threadRoot = plans[0].autoThreadRootID
		}
		if threadRoot != "" {
			root, rerr := a.resolveThreadRoot(ctx, q, roomID, threadRoot)
			if rerr != nil {
				return rerr
			}
			resolvedRoot = root
		}
		seq, serr := q.LatestSeq(ctx, roomID, "")
		if serr != nil {
			return serr
		}
		mentionsJSON, _ := json.Marshal(mentions)
		data, imageIDs, derr := a.normalizeMessageData(ctx, q, actor, nil, roomID, rooms.NormalizeData(in.Data))
		if derr != nil {
			return derr
		}
		msg = shared.Message{
			ID:           id.New("msg"),
			RoomID:       roomID,
			ThreadRootID: resolvedRoot.ID,
			Seq:          seq + 1,
			AuthorID:     cos.ID,
			AuthorKind:   shared.AuthorCoS,
			BossAuthored: true,
			ViewID:       in.ViewID,
			ViewURL:      in.ViewURL,
			Content:      in.Content,
			Kind:         shared.MessageText,
			Data:         data,
			Mentions:     mentionsJSON,
			ClientMsgID:  scopedID,
			CreatedAt:    now,
		}
		if err := q.InsertMessage(ctx, msg); err != nil {
			return err
		}
		if err := a.bindImageReferences(ctx, q, imageIDs, roomID, msg.ID); err != nil {
			return err
		}
		if len(plans) > 0 {
			reason := strings.TrimSpace(msg.Content.PlainText())
			for _, dp := range plans[0].decisions {
				status := shared.RequestStatusRejected
				if dp.dec.Approve {
					status = shared.RequestStatusApproved
				}
				rec := shared.RequestDecisionRecord{
					RequestMessageID:  dp.requestID,
					DecisionMessageID: msg.ID,
					Status:            status,
					Approve:           dp.dec.Approve,
					DecidedBy:         bossRequestActor(),
					DecidedAt:         now,
					Reason:            reason,
					UpdatedAt:         now,
				}
				if ierr := q.InsertRequestDecision(ctx, rec); ierr != nil {
					return ierr
				}
				res, herr := a.invokeRequestDecisionHandlersTx(ctx, q, dp.reqMsg, dp.dec, msg)
				if herr != nil {
					return herr
				}
				if !requestResultEmpty(res) {
					if _, uerr := q.UpdateRequestDecisionResult(ctx, dp.requestID, requestResultClean(res), now); uerr != nil {
						return uerr
					}
				}
			}
		}
		if resolvedRoot.ID != "" {
			invited, perr := a.prepareThreadMessageTx(ctx, q, room, resolvedRoot, msg, mentions, now)
			if perr != nil {
				return perr
			}
			pendingInvite = append(pendingInvite, threadInvitesFor(resolvedRoot, msg, invited)...)
		}
		if err := q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(roomID), msg.Seq, now); err != nil {
			return err
		}
		cs, serr := a.applySendSiteRulesTx(ctx, q, room, agentActor(cos), msg.ID, mentions)
		if serr != nil {
			return serr
		}
		changes = cs
		sendDetail := map[string]any{
			"roomId": roomID, "messageId": msg.ID, "kind": msg.Kind, "mentions": mentions,
			"authorId": cos.ID, "authorKind": shared.AuthorCoS, "operator": shared.BossMemberID,
			"bossAuthored": true,
		}
		if len(plans) > 0 {
			sendDetail["decisions"] = decisionAuditItems(plans[0].decisions)
		}
		if aerr := a.auditWith(ctx, q, shared.BossMemberID, "message.send", msg.ID, roomID, msg.ID, sendDetail); aerr != nil {
			return aerr
		}
		if len(plans) > 0 {
			detail := requestDecisionAuditDetails(roomID, msg.ID, actor, plans[0].decisions)
			detail["authorId"] = cos.ID
			detail["authorRole"] = shared.AuthorCoS
			detail["operator"] = shared.BossMemberID
			detail["operatorRole"] = shared.RoleBoss
			if aerr := a.auditWith(ctx, q, shared.BossMemberID, "request.decision", msg.ID, roomID, msg.ID, detail); aerr != nil {
				return aerr
			}
		}
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.Message{}, e
		}
		if isUniqueViolation(err) {
			if clientMsgID != "" {
				if existing, derr := a.messagesByClientIDs(ctx, []string{scopedID}); derr == nil && len(existing) == 1 {
					existing[0].ClientMsgID = clientMsgID
					return a.DecorateMessage(ctx, existing[0]), nil
				}
			}
			return shared.Message{}, shared.Conflict("request has already been decided or duplicate clientRequestId")
		}
		return shared.Message{}, internal(err)
	}
	if clientMsgID != "" {
		msg.ClientMsgID = clientMsgID
	}
	a.recordBossMessageViewContext(in)
	msg = a.DecorateMessage(ctx, msg)
	a.publish("message.created", map[string]any{"roomId": roomID, "message": msg})
	a.publishRequestMessageUpdates(ctx, requestDecisionIDs(plans)...)
	a.publishDecisionEvents(decisionEvents)
	a.PublishSiteChanges(ctx, changes)
	// Boss-authored (as CoS): pass no author agent so the CoS remains an unread
	// notice candidate for this message (it must see Boss spoke; not own).
	a.enqueueSendBatch(ctx, roomID, "", []shared.Message{msg}, pendingInvite)
	return msg, nil
}
