package app

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// Hub-side compact intent state machine (#54 C2a).
//
// One compact intent per agent moves linearly through:
//
//	requested -> queued -> running -> done | failed
//
// The state is in-memory only (no DB schema change): a Hub restart forgets the
// last intent. Every transition writes an audit row (agent.compact_requested /
// agent.compact_queued / agent.compact_running / agent.compact_done /
// agent.compact_failed). requestCompact is the single reusable entry point for
// the three C2a tools and (later) C2b's Boss /compact command.
//
// Execution: an idle target is claimed into running immediately and a
// background goroutine calls AgentRuntime.Compact; a busy target stays queued
// and is claimed when the agent next becomes idle (triggerPendingCompact from
// applyRuntimeStatus), so a running turn is never interrupted. A claimed intent
// executes exactly once; failures are terminal (no automatic retry/loop) and
// never reset the runtime session.
const (
	compactStateRequested = "requested"
	compactStateQueued    = "queued"
	compactStateRunning   = "running"
	compactStateDone      = "done"
	compactStateFailed    = "failed"

	// compactNoticeKind is the additive durable notice kind sent to the
	// requester when a compact intent finishes (done or failed).
	compactNoticeKind = "agent.compact"

	// compactSystemActor is the audit actor for transitions the Hub performs on
	// its own (running/done/failed).
	compactSystemActor = "system"

	// compactRunTimeout bounds one AgentRuntime.Compact call; codex compaction
	// can take minutes on a large thread.
	compactRunTimeout = 5 * time.Minute

	// compactFailureUnsupported is the terminal reason when the runtime has no
	// compact capability (runtime.ErrUnsupported).
	compactFailureUnsupported = "unsupported"
)

// compactIntent is one in-memory per-agent compact intent snapshot.
type compactIntent struct {
	State       string
	RequestedBy string
	Reason      string
	At          string
	UpdatedAt   string
}

// compactTokenRe scrubs agent tokens from a compact failure reason so a raw
// runtime error can never leak a credential into audit/notice text.
var compactTokenRe = regexp.MustCompile(`aga_[A-Za-z0-9_-]+`)

// compactStateFor returns the current compact intent snapshot for agentID.
func (a *App) compactStateFor(agentID string) (compactIntent, bool) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return compactIntent{}, false
	}
	a.compactMu.Lock()
	defer a.compactMu.Unlock()
	intent, ok := a.compactIntents[agentID]
	return intent, ok
}

// compactBlocksDelivery reports whether a compact intent is currently running
// for agentID (#54 C2b). While compaction runs, new deliveries stay pending in
// seq order (processReplayRowLocked returns replayDeferred) and are drained by
// finishCompact; compaction must never interleave with a new turn.
func (a *App) compactBlocksDelivery(agentID string) bool {
	intent, ok := a.compactStateFor(agentID)
	return ok && intent.State == compactStateRunning
}

// updateCompactIntent applies fn to the agent's existing intent under the lock
// and returns the updated snapshot (ok=false when no intent exists).
func (a *App) updateCompactIntent(agentID string, fn func(*compactIntent)) (compactIntent, bool) {
	a.compactMu.Lock()
	defer a.compactMu.Unlock()
	intent, ok := a.compactIntents[agentID]
	if !ok {
		return compactIntent{}, false
	}
	fn(&intent)
	a.compactIntents[agentID] = intent
	return intent, true
}

// requestCompact registers a compact intent for agentID on behalf of
// requestedBy. It is the single reusable entry point for agent_compact,
// worker_compact, agent_request_compact and (C2b) the Boss /compact command.
//
// The call returns as soon as the intent is accepted with its current state;
// it never waits for compaction to finish. An idle target is claimed into
// running right away; a busy target stays queued until the next idle. An
// already in-flight intent (queued/running) for the same agent is returned
// unchanged instead of stacking a second compaction.
func (a *App) requestCompact(ctx context.Context, agentID, requestedBy string) (compactIntent, error) {
	agentID = strings.TrimSpace(agentID)
	requestedBy = strings.TrimSpace(requestedBy)
	if agentID == "" {
		return compactIntent{}, shared.BadArg("agentId is required")
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return compactIntent{}, internal(err)
	}
	if !found {
		return compactIntent{}, shared.NotFound("agent not found")
	}
	if agent.Status == shared.AgentArchived {
		return compactIntent{}, shared.Conflict("agent is archived").
			WithHint("an archived agent cannot be compacted")
	}

	now := nowString()
	a.compactMu.Lock()
	if cur, ok := a.compactIntents[agentID]; ok &&
		(cur.State == compactStateQueued || cur.State == compactStateRunning) {
		// In-flight: return the current state without stacking a second intent.
		a.compactMu.Unlock()
		return cur, nil
	}
	intent := compactIntent{
		State:       compactStateRequested,
		RequestedBy: requestedBy,
		At:          now,
		UpdatedAt:   now,
	}
	a.compactIntents[agentID] = intent
	a.compactMu.Unlock()
	a.auditCompact(ctx, requestedBy, "agent.compact_requested", agentID, intent, nil)

	// Every accepted request enters the queue; when the target is idle it is
	// claimed into running immediately below.
	if queued, ok := a.updateCompactIntent(agentID, func(cur *compactIntent) {
		cur.State = compactStateQueued
		cur.UpdatedAt = nowString()
	}); ok {
		a.auditCompact(ctx, requestedBy, "agent.compact_queued", agentID, queued,
			map[string]any{"targetStatus": agent.Status})
	}
	if agent.Status == shared.AgentIdle {
		a.startCompactIfQueued(ctx, agentID)
	}
	if cur, ok := a.compactStateFor(agentID); ok {
		return cur, nil
	}
	// Unreachable in practice (the intent was just written); return the
	// requested snapshot rather than a zero value.
	return compactIntent{State: compactStateRequested, RequestedBy: requestedBy, At: now, UpdatedAt: now}, nil
}

// startCompactIfQueued claims a queued intent (queued -> running) and runs the
// compaction in a background goroutine. It re-checks that the agent is still
// idle so a racing turn is never interrupted, and is safe to call repeatedly:
// only the caller that performs queued -> running runs the compaction.
func (a *App) startCompactIfQueued(ctx context.Context, agentID string) bool {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" || a.store == nil {
		return false
	}
	ag, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found || ag.Status != shared.AgentIdle {
		return false
	}
	a.compactMu.Lock()
	intent, ok := a.compactIntents[agentID]
	if !ok || intent.State != compactStateQueued {
		a.compactMu.Unlock()
		return false
	}
	intent.State = compactStateRunning
	intent.UpdatedAt = nowString()
	a.compactIntents[agentID] = intent
	a.compactMu.Unlock()
	a.auditCompact(ctx, intent.RequestedBy, "agent.compact_running", agentID, intent, nil)
	go a.runCompact(agentID)
	return true
}

// triggerPendingCompact runs a queued compact intent once agentID is idle. It
// is called from applyRuntimeStatus (idle branch) and safe to call repeatedly
// (duplicate idle events cannot start the intent twice).
func (a *App) triggerPendingCompact(ctx context.Context, agentID string) {
	if agentID == "" || a.store == nil {
		return
	}
	if _, ok := a.compactStateFor(agentID); !ok {
		return
	}
	a.startCompactIfQueued(ctx, agentID)
}

// runCompact performs the actual compaction for a claimed intent, then records
// the terminal state. It uses the app context (not the request context) because
// the requester's tool call has already returned.
func (a *App) runCompact(agentID string) {
	ctx, cancel := context.WithTimeout(a.appContext(), compactRunTimeout)
	defer cancel()
	var err error
	if a.runtime == nil {
		err = runtime.ErrUnsupported
	} else {
		err = a.runtime.Compact(ctx, agentID)
	}
	a.finishCompact(ctx, agentID, err)
}

// finishCompact moves a running intent to its terminal state (done | failed),
// audits it and notifies the requester. A failure never retries and never
// resets the runtime session.
func (a *App) finishCompact(ctx context.Context, agentID string, cause error) {
	state := compactStateDone
	reason := ""
	if cause != nil {
		state = compactStateFailed
		reason = compactFailureReason(cause)
	}
	a.compactMu.Lock()
	intent, ok := a.compactIntents[agentID]
	if !ok || intent.State != compactStateRunning {
		a.compactMu.Unlock()
		return
	}
	intent.State = state
	intent.Reason = reason
	intent.UpdatedAt = nowString()
	a.compactIntents[agentID] = intent
	a.compactMu.Unlock()
	action := "agent.compact_done"
	var extra map[string]any
	if cause != nil {
		action = "agent.compact_failed"
		extra = map[string]any{"unsupported": reason == compactFailureUnsupported}
	}
	a.auditCompact(ctx, compactSystemActor, action, agentID, intent, extra)
	a.sendCompactNotice(ctx, agentID, intent)
	// Compaction ended (done or failed): resume deliveries that queued while it
	// ran (they stayed pending in seq order) and re-check the idle notice push.
	a.kickPendingDrain(agentID)
	a.scheduleNoticeCheck(ctx, agentID)
}

// compactFailureReason turns a Compact error into a short, single-line,
// token-scrubbed terminal reason. ErrUnsupported maps to "unsupported".
func compactFailureReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, runtime.ErrUnsupported) {
		return compactFailureUnsupported
	}
	msg := strings.TrimSpace(err.Error())
	if se, ok := shared.AsError(err); ok && strings.TrimSpace(se.Message) != "" {
		msg = strings.TrimSpace(se.Message)
	}
	msg = compactTokenRe.ReplaceAllString(msg, "***")
	msg = strings.Join(strings.Fields(msg), " ")
	if msg == "" {
		msg = "compact failed"
	}
	return truncateRunes(msg, maxMessageRunes)
}

// compactViewReason defensively scrubs the stored compact failure reason
// before it is projected into the agent view (#54 C4): the state machine
// already scrubs on write, and this keeps the read surface safe as well.
func compactViewReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return ""
	}
	reason = compactTokenRe.ReplaceAllString(reason, "***")
	return truncateRunes(reason, maxMessageRunes)
}

// compactNoticeText renders the requester-facing message + hint for a terminal
// compact intent. It never promises an automatic retry.
func compactNoticeText(agent shared.Agent, intent compactIntent) (string, string) {
	name := strings.TrimSpace(agent.Name)
	if name == "" {
		name = agent.ID
	}
	if intent.State == compactStateDone {
		return name + " 的上下文压缩已完成（compact done）",
			"无需操作：compact 已完成，会话上下文已压缩。"
	}
	if intent.Reason == compactFailureUnsupported {
		return name + " 的上下文压缩失败：当前 runtime 不支持 compact（unsupported）",
			"当前 runtime 不支持 compact；不会自动重试，也不会 reset session。"
	}
	return name + " 的上下文压缩失败：" + intent.Reason,
		"compact 失败，原 session 已保留；不会自动重试，可稍后重新发起。"
}

// sendCompactNotice writes one durable agent.compact Notice for the requester
// (the agent that asked for this compaction) and lets the dispatcher push it.
// The Boss has no agent notice inbox: C2b renders its /compact feedback in the
// CoS Chat receipt instead.
func (a *App) sendCompactNotice(ctx context.Context, agentID string, intent compactIntent) {
	requester := strings.TrimSpace(intent.RequestedBy)
	if requester == "" {
		return
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return
	}
	if requester == shared.BossMemberID {
		// The Boss has no agent notice inbox: the /compact completion/failure
		// feedback is posted visibly in the CoS Chat instead (#54 C2b).
		a.postBossCompactResult(ctx, agent, intent)
		return
	}
	message, hint := compactNoticeText(agent, intent)
	payload := map[string]any{
		"agentId":     agent.ID,
		"agentName":   agent.Name,
		"role":        agent.Role,
		"state":       intent.State,
		"result":      intent.State,
		"reason":      intent.Reason,
		"requestedBy": intent.RequestedBy,
		"at":          intent.UpdatedAt,
		"message":     message,
		"hint":        hint,
	}
	raw, _ := json.Marshal(payload)
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   requester,
		Kind:      compactNoticeKind,
		Payload:   raw,
		Priority:  1,
		Status:    shared.NoticePending,
		CreatedAt: intent.UpdatedAt,
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("agent.compact notice insert failed",
			"agentId", agent.ID, "recipientId", requester, "error", err)
		return
	}
	if a.dispatcher != nil {
		a.dispatcher.enqueueNotices(requester)
	}
}

// auditCompact writes one compact state transition to the audit log.
func (a *App) auditCompact(ctx context.Context, actorID, action, agentID string, intent compactIntent, extra map[string]any) {
	detail := map[string]any{
		"state":       intent.State,
		"requestedBy": intent.RequestedBy,
		"at":          intent.UpdatedAt,
	}
	if intent.Reason != "" {
		detail["reason"] = intent.Reason
	}
	for key, value := range extra {
		detail[key] = value
	}
	a.audit(ctx, a.store, actorID, action, agentID, detail)
}

// compactIntentResult is the tool-facing snapshot of one compact intent.
func compactIntentResult(agentID string, intent compactIntent) map[string]any {
	out := map[string]any{
		"agentId":     agentID,
		"state":       intent.State,
		"requestedBy": intent.RequestedBy,
		"at":          intent.UpdatedAt,
	}
	if intent.Reason != "" {
		out["reason"] = intent.Reason
	}
	return out
}
