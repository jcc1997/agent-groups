package app

import (
	"context"
	"strings"
	"sync"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// RequestDecisionHandler is the module-5 registration point for a request
// decision. It runs inside the same SQLite transaction that stores the
// decision message: returning an error rolls back the message, decision rows
// and every other side effect. It is called for both approve=true and
// approve=false (inspect dec.Approve); the optional result is recorded on the
// request decision (the first non-empty result wins when a message has
// multiple request parts).
type RequestDecisionHandler func(ctx context.Context, q ports.Queries, reqMsg shared.Message, req shared.RequestContent, dec shared.DecisionContent, decMsg shared.Message) (shared.RequestResult, error)

// Requests is the single owner of the request lifecycle: request/decision
// kind and recipient rules, send-time validation, decision validation and
// conflict handling, pending-request projection (with an in-process cache
// invalidated by committed writes), decision handler dispatch and effects,
// withdrawal, and result updates.
// See requests_validation.go, requests_work.go, requests_boss.go and
// requests_pending.go for the owning rule implementations.
type Requests struct {
	app *App

	hooksMu sync.RWMutex
	hooks   map[string]RequestDecisionHandler

	// Pending-request projection cache (requests_pending.go). It stores one
	// snapshot and only reuses it while the store's committed-data version is
	// unchanged; nothing is persisted.
	pendingMu      sync.Mutex
	pendingCache   pendingRequestSnapshot
	pendingVersion int64
	pendingValid   bool
	pendingBuilds  int
}

func newRequests(a *App) *Requests {
	return &Requests{app: a, hooks: map[string]RequestDecisionHandler{}}
}

// RegisterDecisionHandler registers (or, with nil, removes) the handler for a
// request kind (handback|final_rollup|proposal). Unregistered kinds are a
// no-op for both approval and rejection. Registration is concurrency-safe.
func (r *Requests) RegisterDecisionHandler(kind string, handler RequestDecisionHandler) {
	kind = strings.TrimSpace(kind)
	r.hooksMu.Lock()
	defer r.hooksMu.Unlock()
	if r.hooks == nil {
		r.hooks = map[string]RequestDecisionHandler{}
	}
	if handler == nil {
		delete(r.hooks, kind)
		return
	}
	r.hooks[kind] = handler
}

func (r *Requests) decisionHandler(kind string) RequestDecisionHandler {
	r.hooksMu.RLock()
	defer r.hooksMu.RUnlock()
	return r.hooks[kind]
}

// UpdateDecisionResult lets module 5/9 update the optional result line after a
// decision (the request projection reflects it on the next read).
func (r *Requests) UpdateDecisionResult(ctx context.Context, requestMessageID string, result shared.RequestResult, updatedAt string) error {
	if updatedAt == "" {
		updatedAt = nowString()
	}
	changed, err := r.app.store.UpdateRequestDecisionResult(ctx, requestMessageID, requestResultClean(result), updatedAt)
	if err != nil {
		return internal(err)
	}
	if changed {
		r.publishMessageUpdates(ctx, requestMessageID)
	}
	return nil
}

// Withdraw marks an undecided request as withdrawn ("不用批了") for module
// 5/9. An already approved/rejected request is never overwritten.
func (r *Requests) Withdraw(ctx context.Context, requestMessageID, updatedAt string) error {
	if updatedAt == "" {
		updatedAt = nowString()
	}
	changed, err := r.app.store.WithdrawRequestDecision(ctx, requestMessageID, updatedAt)
	if err != nil {
		return internal(err)
	}
	if changed {
		r.publishMessageUpdates(ctx, requestMessageID)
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

// WithdrawForScopeTx withdraws every undecided request message whose target
// matches the given issues/tasks inside the active transaction and returns
// the message ids whose state changed (callers publish message.updated only
// after the transaction commits). Handback requests target a task, so all
// tasks belonging to the given issues are included. Proposal requests are
// project-level and stay pending. Already approved/rejected/withdrawn requests
// are never overwritten.
func (r *Requests) WithdrawForScopeTx(ctx context.Context, q ports.Queries, issueIDs, taskIDs []string, now string) ([]string, error) {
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

// publishMessageUpdates emits message.updated for each existing request
// message after its derived decision state changed (decision, result update or
// withdrawal). It reads/decorates the committed message and skips missing ids.
func (r *Requests) publishMessageUpdates(ctx context.Context, requestMessageIDs ...string) {
	seen := map[string]bool{}
	for _, requestMessageID := range requestMessageIDs {
		requestMessageID = strings.TrimSpace(requestMessageID)
		if requestMessageID == "" || seen[requestMessageID] {
			continue
		}
		seen[requestMessageID] = true
		msg, found, err := r.app.store.GetMessage(ctx, requestMessageID)
		if err != nil || !found {
			continue
		}
		msg.ClientMsgID = unscopeStoredClientMsgID(msg.ClientMsgID)
		decorated := r.app.DecorateMessage(ctx, msg)
		r.app.publish("message.updated", map[string]any{"roomId": decorated.RoomID, "message": decorated})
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

func (r *Requests) actorForInfo(ctx context.Context, q ports.Queries, actor actorInfo) (shared.RequestActor, error) {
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

// ----- App thin delegates (existing package-internal/test call sites) -----

// RegisterRequestDecisionHandler registers (or, with nil, removes) the handler
// for a request kind (handback|final_rollup|proposal). Unregistered kinds are
// a no-op for both approval and rejection. Registration is concurrency-safe.
func (a *App) RegisterRequestDecisionHandler(kind string, handler RequestDecisionHandler) {
	a.requests.RegisterDecisionHandler(kind, handler)
}

// UpdateRequestDecisionResult lets module 5/9 update the optional result line
// after a decision (the request projection reflects it on the next read).
func (a *App) UpdateRequestDecisionResult(ctx context.Context, requestMessageID string, result shared.RequestResult, updatedAt string) error {
	return a.requests.UpdateDecisionResult(ctx, requestMessageID, result, updatedAt)
}

// WithdrawRequest marks an undecided request as withdrawn ("不用批了") for
// module 5/9. An already approved/rejected request is never overwritten.
func (a *App) WithdrawRequest(ctx context.Context, requestMessageID, updatedAt string) error {
	return a.requests.Withdraw(ctx, requestMessageID, updatedAt)
}

// pendingRequestSnapshot is the existing package-internal/test seam for the
// pending request projection; the Requests module owns it.
func (a *App) pendingRequestSnapshot(ctx context.Context, q ports.Queries) (pendingRequestSnapshot, error) {
	return a.requests.PendingSnapshot(ctx, q)
}
