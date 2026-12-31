package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// P1-D reconciler: active node judgement, outbound ping probing, and unified
// agent recovery (design §4/§7/§8).
//
// It is an in-memory, evidence-driven loop with no new tables:
//   - node liveness is derived from NodeEvidence (Connected + fresh heartbeat),
//     replacing the DB TTL while evidence exists in this process;
//   - connected capability nodes are probed with node.ping when outbound
//     evidence is older than nodePingInterval;
//   - agents on connected nodes with a fresh digest get bounded auto-recovery
//     actions (wake / cancel) with per-agent hourly quota (audit_log backed) and
//     in-memory backoff;
//   - node/agent health transitions are audited and published on the SSE bus.
//
// It never mutates agent lifecycle status and never calls StartAgent/Stop: the
// only actions are the existing narrow autoWakeAgent (hub.agent.start without
// a status write) and runtime.Cancel (interrupt the current turn).

const (
	autoRecoverPerHour     = 3
	autoRecoverAuditAction = "agent.auto_recover"
	reconcilerActor        = "system"
	nodePingSendTimeout    = 2 * time.Second

	reasonProcessSleeping = "process_sleeping"
	reasonNodeOnline      = "node_online"
)

// Durations are package vars so tests can shrink them deterministically.
var (
	// reconcilerTickInterval is the low-frequency reconciler sweep interval.
	reconcilerTickInterval = 5 * time.Second
	// nodePingInterval is the idle outbound-probe interval for capability nodes.
	nodePingInterval = 30 * time.Second
	// autoRecoverBackoffBase / Max bound per-agent auto-recovery retries
	// (500ms -> 30s); the hourly quota is durable via audit_log.
	autoRecoverBackoffBase = 500 * time.Millisecond
	autoRecoverBackoffMax  = 30 * time.Second
)

// Node channel states used by the reconciler and decorateNode.
const (
	nodeChannelOnline  = "online"
	nodeChannelStale   = "stale"
	nodeChannelOffline = "offline"
)

type nodeReconcilerState struct {
	State    string
	Reason   string
	Degraded bool
}

type agentReconcilerState struct {
	// Health transition dedupe (overall|reason key and previous values).
	HealthKey     string
	HealthOverall string
	HealthReason  string
	// Auto-recovery backoff/quota state (memory only; quota count is from audit).
	LastAttempt time.Time
	Failures    int
	QuotaLogged bool
	// CancelSkip records the last reason a bound auto-cancel was skipped
	// (missing turn token on an old node, turn already inactive/changed) so
	// the skip is logged once per condition instead of every tick.
	CancelSkip string
}

// nodeReconcilerLoop runs the low-frequency reconciliation sweep until ctx is
// cancelled. Started by App.Start only in node execution mode.
func (a *App) nodeReconcilerLoop(ctx context.Context) {
	interval := reconcilerTickInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.runReconcilerTick(ctx, time.Now().UTC())
		}
	}
}

// runReconcilerTick is the single deterministic tick entry point (also invoked
// directly by tests with a chosen timestamp). The nodeBroker owns the node-mode
// gate: a nil broker (in-process runtime) makes the tick a no-op.
func (a *App) runReconcilerTick(ctx context.Context, now time.Time) {
	if a == nil {
		return
	}
	a.broker.runReconcilerTick(ctx, now)
}

func (a *App) runNodeReconcilerTick(ctx context.Context, now time.Time) {
	if a == nil {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	// 1) Node active judgement + state-transition events + outbound probes.
	nodes, err := a.store.ListNodes(ctx)
	if err != nil {
		a.log.Warn("reconciler: list nodes failed", "error", err)
	} else {
		for _, node := range nodes {
			if node.RevokedAt != "" {
				a.forgetNodeReconcilerState(node.ID)
				continue
			}
			ev := a.NodeEvidence(node.ID)
			if !nodeEvidenceHasEvidence(ev) {
				continue
			}
			state, reason := nodeChannelVerdict(ev, now)
			a.observeNodeChannel(ctx, node.ID, state, reason, ev, now)

			if !ev.Connected || (ev.Epoch == "" && !ev.HasDigest) {
				continue // old node or disconnected: no active probe
			}
			latest := latestTime(ev.LastPongAt, ev.LastPingSentAt, ev.LastDigestAt, a.nodeLastAckedAt(node.ID))
			if latest.IsZero() {
				latest = ev.LastFrameAt
			}
			if !latest.IsZero() && now.Sub(latest) > nodePingInterval {
				a.sendNodeProbe(ctx, node.ID, ev, now)
			}
		}
	}

	// 2) Agent health transitions + bounded auto-recovery (wake/cancel).
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("reconciler: list agents failed", "error", err)
		return
	}
	for i := range agents {
		agent := agents[i]
		if strings.TrimSpace(agent.ID) == "" {
			continue
		}
		h := a.ChannelHealthForAgent(agent, now)
		a.observeAgentHealthTransition(ctx, agent, h, now)
		a.reconcileAgentRecovery(ctx, agent, h, now)
	}
}

// ----- node active judgement -----

// nodeEvidenceHasEvidence reports whether this Hub process holds any in-memory
// connection evidence for the node (as opposed to a DB-only row from an old
// test or a node that never connected). LastFrameAt counts too: a connection
// that dropped before its first heartbeat must project offline instead of
// falling back to the persisted DB TTL.
func nodeEvidenceHasEvidence(ev NodeEvidenceSnapshot) bool {
	return ev.Connected || !ev.LastHeartbeatAt.IsZero() || !ev.LastFrameAt.IsZero()
}

// nodeChannelVerdict maps NodeEvidence to online/stale/offline:
//   - disconnected => offline (node_offline);
//   - connected but heartbeat (or frame before first heartbeat) silent beyond
//     nodeHeartbeatStale => stale (node_heartbeat_stale);
//   - otherwise online.
func nodeChannelVerdict(ev NodeEvidenceSnapshot, now time.Time) (state, reason string) {
	if !ev.Connected {
		return nodeChannelOffline, reasonNodeOffline
	}
	ref := ev.LastHeartbeatAt
	if ref.IsZero() {
		ref = ev.LastFrameAt
	}
	if !ref.IsZero() && now.Sub(ref) > nodeHeartbeatStale {
		return nodeChannelStale, reasonNodeHeartbeatStale
	}
	return nodeChannelOnline, ""
}

func (a *App) forgetNodeReconcilerState(nodeID string) {
	a.reconcilerMu.Lock()
	delete(a.reconcilerNodes, nodeID)
	delete(a.reconcilerPingFail, nodeID)
	a.reconcilerMu.Unlock()
}

func (a *App) observeNodeChannel(ctx context.Context, nodeID, state, reason string, ev NodeEvidenceSnapshot, now time.Time) {
	degraded := state != nodeChannelOnline
	a.reconcilerMu.Lock()
	if a.reconcilerNodes == nil {
		a.reconcilerNodes = map[string]nodeReconcilerState{}
	}
	prev, seen := a.reconcilerNodes[nodeID]
	a.reconcilerNodes[nodeID] = nodeReconcilerState{State: state, Reason: reason, Degraded: degraded}
	a.reconcilerMu.Unlock()

	eventReason := reason
	if eventReason == "" {
		eventReason = reasonNodeOnline
	}
	if !seen {
		if !degraded {
			return // initial healthy observation: record only, no event
		}
		a.emitNodeChannelEvent(ctx, "node.channel_degraded", nodeID, state, prev, eventReason, ev, now)
		return
	}
	if prev.Degraded == degraded {
		return // same health class (including stale<->offline): no duplicate event
	}
	action := "node.channel_degraded"
	if !degraded {
		action = "node.channel_recovered"
	}
	a.emitNodeChannelEvent(ctx, action, nodeID, state, prev, eventReason, ev, now)
}

func (a *App) emitNodeChannelEvent(ctx context.Context, action, nodeID, state string, prev nodeReconcilerState, reason string, ev NodeEvidenceSnapshot, now time.Time) {
	detail := map[string]any{
		"state":           state,
		"previousState":   prev.State,
		"reason":          reason,
		"epoch":           ev.Epoch,
		"lastHeartbeatAt": formatHealthTime(ev.LastHeartbeatAt),
		"lastFrameAt":     formatHealthTime(ev.LastFrameAt),
		"connected":       ev.Connected,
	}
	a.writeReconcilerAudit(ctx, action, nodeID, detail, now)
	a.publish("node.health", map[string]any{
		"nodeId":          nodeID,
		"state":           state,
		"previousState":   prev.State,
		"reason":          reason,
		"epoch":           ev.Epoch,
		"lastHeartbeatAt": formatHealthTime(ev.LastHeartbeatAt),
		"connected":       ev.Connected,
	})
}

// nodeLastAckedAt returns the newest successful command-ack timestamp across
// the agent projections reported for nodeID (LastAckedAt is per-agent in the
// broker, in-memory only).
func (a *App) nodeLastAckedAt(nodeID string) time.Time {
	return a.broker.lastAckedAtForNode(nodeID)
}

// sendNodeProbe dispatches one outbound node.ping asynchronously (CODE-07):
// a slow/blocked node never stalls the reconciliation sweep or probe delivery
// to other nodes. In-flight dedupe per node skips a probe while the previous
// one for the same node is still waiting.
func (a *App) sendNodeProbe(ctx context.Context, nodeID string, ev NodeEvidenceSnapshot, now time.Time) {
	seq := ev.LastPingSeq + 1
	if seq <= 0 {
		seq = 1
	}
	ping := nodewire.NodePing{
		Seq:    seq,
		SentAt: now.UTC().Format(time.RFC3339Nano),
	}
	payload, err := json.Marshal(ping)
	if err != nil {
		a.log.Warn("reconciler: marshal node.ping failed", "nodeId", nodeID, "error", err)
		return
	}
	frame := nodewire.Frame{
		ID:      id.New("ping"),
		Type:    nodewire.TypeNodePing,
		Payload: payload,
	}
	a.launchReconcilerAction(ctx, "node:"+nodeID, reconcilerActionTimeoutProbe, nil, func(actx context.Context) {
		if err := a.SendNodeFrame(actx, nodeID, frame); err != nil {
			if a.markNodePingFailure(nodeID) {
				a.log.Warn("reconciler: node ping send failed", "nodeId", nodeID, "epoch", ev.Epoch, "error", err)
				a.writeReconcilerAudit(ctx, "node.ping_failed", nodeID, map[string]any{
					"reason":          "ping_send_failed",
					"epoch":           ev.Epoch,
					"lastHeartbeatAt": formatHealthTime(ev.LastHeartbeatAt),
					"error":           err.Error(),
				}, now)
			}
			return
		}
		a.clearNodePingFailure(nodeID)
		a.RecordNodePingSent(nodeID, seq, now)
	})
}

func (a *App) markNodePingFailure(nodeID string) bool {
	a.reconcilerMu.Lock()
	defer a.reconcilerMu.Unlock()
	if a.reconcilerPingFail == nil {
		a.reconcilerPingFail = map[string]bool{}
	}
	if a.reconcilerPingFail[nodeID] {
		return false
	}
	a.reconcilerPingFail[nodeID] = true
	return true
}

func (a *App) clearNodePingFailure(nodeID string) {
	a.reconcilerMu.Lock()
	delete(a.reconcilerPingFail, nodeID)
	a.reconcilerMu.Unlock()
}

// ----- agent health transition events -----

func isAbnormalOverall(overall string) bool {
	switch overall {
	case "", healthNormal, healthUnknown:
		return false
	}
	return true
}

func (a *App) observeAgentHealthTransition(ctx context.Context, agent shared.Agent, h *shared.ChannelHealth, now time.Time) {
	a.reconcilerMu.Lock()
	if a.reconcilerAgents == nil {
		a.reconcilerAgents = map[string]agentReconcilerState{}
	}
	st, seen := a.reconcilerAgents[agent.ID]
	if h == nil {
		// Terminal/created agents have no health projection: clear tracking so a
		// later accepted state starts from a fresh baseline.
		if seen {
			delete(a.reconcilerAgents, agent.ID)
		}
		a.reconcilerMu.Unlock()
		return
	}
	key := h.Overall + "|" + h.Reason
	if seen && st.HealthKey == key {
		a.reconcilerMu.Unlock()
		return
	}
	prevOverall, prevReason := st.HealthOverall, st.HealthReason
	hadPrev := seen && st.HealthKey != ""
	st.HealthKey = key
	st.HealthOverall = h.Overall
	st.HealthReason = h.Reason
	a.reconcilerAgents[agent.ID] = st
	a.reconcilerMu.Unlock()

	if !hadPrev {
		return // first observation only records the baseline: no duplicate event
	}
	curAbnormal := isAbnormalOverall(h.Overall)
	prevAbnormal := isAbnormalOverall(prevOverall)
	detail := map[string]any{
		"overall":         h.Overall,
		"reason":          h.Reason,
		"inbound":         h.Inbound,
		"outbound":        h.Outbound,
		"since":           h.Since,
		"previousOverall": prevOverall,
		"previousReason":  prevReason,
		"nodeId":          agent.NodeID,
		"lastInboundAt":   h.LastInboundAt,
		"lastOutboundAt":  h.LastOutboundAt,
	}
	payload := map[string]any{
		"agentId":         agent.ID,
		"nodeId":          agent.NodeID,
		"health":          h,
		"overall":         h.Overall,
		"reason":          h.Reason,
		"previousOverall": prevOverall,
		"previousReason":  prevReason,
	}
	switch {
	case curAbnormal:
		a.writeReconcilerAudit(ctx, "agent.health_degraded", agent.ID, detail, now)
		a.publish("agent.health", payload)
	case h.Overall == healthNormal && prevAbnormal:
		a.writeReconcilerAudit(ctx, "agent.health_recovered", agent.ID, detail, now)
		a.publish("agent.health", payload)
	default:
		// Non-abnormal changes (e.g. unknown -> normal) are recorded only.
	}
}

// ----- agent auto-recovery (wake / cancel) -----

// agentRecoveryAction derives the bounded recovery action from fresh evidence.
// Only agents on connected nodes with a fresh digest are passed here. A
// sleeping/stopped agent is only woken when real work is waiting (a pending
// delivery, a non-empty runtime queue, or an active turn) or when the health
// evidence says the process is missing; a normal idle+sleeping+empty-queue
// agent must not churn auto-wakes or burn hourly quota.
func agentRecoveryAction(agent shared.Agent, h *shared.ChannelHealth, digest nodewire.AgentDigest, hasDigestEntry bool, proj nodeAgentProjection, hasProj bool, hasPendingDelivery bool) (action, reason string) {
	if h == nil {
		return "", ""
	}
	switch agent.Status {
	case shared.AgentStopped, shared.AgentArchived, shared.AgentCreated:
		return "", ""
	}
	// A silent active turn (digest TurnActive + LastEventAt beyond the agent
	// silent window => health reason agent_silent). This only derives intent:
	// reconcileAgentRecovery gates the cancel behind the opt-in
	// [health] agent_silent_auto_cancel setting; default is warn-only.
	if h.Inbound == channelDown && h.Reason == reasonAgentSilent && hasDigestEntry && digest.TurnActive {
		return "cancel", reasonAgentSilent
	}
	if !autoWakeStatus(agent.Status) {
		return "", ""
	}
	// Health exception: a runnable-status agent whose process is missing from
	// the node digest is woken even without queued work.
	if h.Inbound == channelDown && h.Reason == reasonProcessMissing {
		return "wake", reasonProcessMissing
	}
	if !hasRealWork(digest, hasDigestEntry, proj, hasProj, hasPendingDelivery) {
		return "", ""
	}
	switch recoveryWakeState(digest, hasDigestEntry, proj, hasProj) {
	case nodewire.ProcessStateStopped:
		return "wake", reasonProcessStopped
	case nodewire.ProcessStateSleeping:
		return "wake", reasonProcessSleeping
	}
	return "", ""
}

// recoveryWakeState returns the process state a wake would act on: the fresh
// digest first, with the broker projection as the old-node fallback.
func recoveryWakeState(digest nodewire.AgentDigest, hasDigestEntry bool, proj nodeAgentProjection, hasProj bool) string {
	if hasDigestEntry {
		if state := strings.TrimSpace(digest.ProcessState); state != "" {
			return state
		}
	}
	if hasProj {
		return strings.TrimSpace(proj.ProcessState)
	}
	return ""
}

// hasRealWork reports whether an agent has queued work that justifies waking a
// sleeping/stopped runtime: a pending delivery, a non-empty runtime queue, or
// an active turn (digest first, broker projection as the old-node fallback).
func hasRealWork(digest nodewire.AgentDigest, hasDigestEntry bool, proj nodeAgentProjection, hasProj bool, hasPendingDelivery bool) bool {
	if hasPendingDelivery {
		return true
	}
	if hasDigestEntry && (digest.QueueDepth > 0 || digest.TurnActive) {
		return true
	}
	if hasProj && proj.TurnActive != nil && *proj.TurnActive {
		return true
	}
	return false
}

func (a *App) reconcileAgentRecovery(ctx context.Context, agent shared.Agent, h *shared.ChannelHealth, now time.Time) {
	if h == nil {
		return
	}
	switch agent.Status {
	case shared.AgentStopped, shared.AgentArchived, shared.AgentCreated:
		return
	}
	nodeID := strings.TrimSpace(agent.NodeID)
	if nodeID == "" {
		return
	}
	ev := a.NodeEvidence(nodeID)
	if !ev.Connected || !ev.HasDigest || ev.LastDigestAt.IsZero() || now.Sub(ev.LastDigestAt) > nodeHeartbeatStale {
		return
	}
	digest, hasDigestEntry := ev.Digest[agent.ID]
	proj, hasProj := a.broker.agentProjection(agent.ID)
	wakeState := recoveryWakeState(digest, hasDigestEntry, proj, hasProj)
	hasPendingDelivery := false
	if autoWakeStatus(agent.Status) && (wakeState == nodewire.ProcessStateStopped || wakeState == nodewire.ProcessStateSleeping) {
		hasPendingDelivery = a.hasPendingDeliveries(ctx, agent.ID)
	}
	action, reason := agentRecoveryAction(agent, h, digest, hasDigestEntry, proj, hasProj, hasPendingDelivery)
	if action == "" {
		a.resetAgentRecoveryCondition(agent.ID)
		return
	}

	// agent_silent auto-cancel is opt-in via [health] agent_silent_auto_cancel.
	// Default false: keep the health warning/audit/bus projection only, without
	// cancelling the turn, writing agent.auto_recover, consuming quota, or
	// touching existing reconciler state. Config read failures default false.
	if action == "cancel" && reason == reasonAgentSilent {
		cfg, err := a.Settings()
		if err != nil || !cfg.Health.AgentSilentAutoCancel {
			return
		}
	}

	// Auto-cancel is bound to the exact active turn observed in the digest.
	// Old nodes (no turnToken) or a turn that already ended/changed are skipped
	// instead of issuing a tokenless cancel that could kill a newer turn.
	cancelToken := ""
	if action == "cancel" {
		var skipReason string
		cancelToken, skipReason = reconcilerCancelToken(digest, hasDigestEntry, proj, hasProj)
		if cancelToken == "" {
			a.noteAgentCancelSkipped(agent.ID, skipReason)
			return
		}
	}

	since := now.Add(-time.Hour).UTC().Format(time.RFC3339)
	count, err := a.store.CountAuditEntries(ctx, autoRecoverAuditAction, agent.ID, since)
	if err != nil {
		a.log.Warn("reconciler: count auto-recovery audits failed", "agentId", agent.ID, "error", err)
		return
	}
	st := a.getAgentReconcilerState(agent.ID)
	if count >= autoRecoverPerHour {
		if !st.QuotaLogged {
			a.mutateAgentReconcilerState(agent.ID, func(st *agentReconcilerState) { st.QuotaLogged = true })
			a.log.Warn("reconciler: agent auto-recovery hourly quota exhausted",
				"agentId", agent.ID, "action", action, "reason", reason, "countInWindow", count)
		}
		return
	}
	if st.QuotaLogged {
		a.mutateAgentReconcilerState(agent.ID, func(st *agentReconcilerState) { st.QuotaLogged = false })
	}
	if !st.LastAttempt.IsZero() && now.Sub(st.LastAttempt) < autoRecoverBackoff(st.Failures) {
		return
	}

	hCopy := *h
	evidence := buildAgentRecoveryEvidence(agent, ev, digest, hasDigestEntry, proj, hasProj, &hCopy)
	timeout := reconcilerActionTimeoutWake
	if action == "cancel" {
		timeout = reconcilerActionTimeoutCancel
	}
	key := "agent:" + agent.ID
	// Reserve LastAttempt synchronously once the action slot is claimed so a
	// second tick during the async action cannot dispatch a duplicate, while
	// the slow runtime/node call itself runs off the sweep goroutine.
	launched := a.launchReconcilerAction(ctx, key, timeout, func() {
		a.mutateAgentReconcilerState(agent.ID, func(st *agentReconcilerState) {
			st.LastAttempt = now
			st.CancelSkip = ""
		})
	}, func(actx context.Context) {
		var actErr error
		switch action {
		case "wake":
			actErr = a.autoWakeAgent(actx, agent.ID, "reconciler_"+reason)
		case "cancel":
			actErr = a.cancelAgentTurnWithToken(actx, agent.ID, cancelToken)
		}
		a.mutateAgentReconcilerState(agent.ID, func(st *agentReconcilerState) {
			if actErr != nil {
				st.Failures++
			} else {
				st.Failures = 0
			}
		})

		detail := map[string]any{
			"action":        action,
			"reason":        reason,
			"countInWindow": count + 1,
			"evidence":      evidence,
			"success":       actErr == nil,
		}
		if cancelToken != "" {
			detail["expectedTurnToken"] = cancelToken
		}
		if actErr != nil {
			detail["error"] = actErr.Error()
		}
		a.writeReconcilerAudit(ctx, autoRecoverAuditAction, agent.ID, detail, now)
		if actErr != nil {
			a.log.Warn("reconciler: agent auto-recovery failed",
				"agentId", agent.ID, "action", action, "reason", reason, "error", actErr)
			return
		}
		a.log.Info("reconciler: agent auto-recovered",
			"agentId", agent.ID, "action", action, "reason", reason, "countInWindow", count+1)
		a.publish("agent.recovered", map[string]any{
			"agentId":       agent.ID,
			"nodeId":        agent.NodeID,
			"action":        action,
			"reason":        reason,
			"countInWindow": count + 1,
			"health":        hCopy,
			"recoveredAt":   formatHealthTime(now),
		})
	})
	if !launched {
		return
	}
}

// reconcilerCancelToken resolves the digest's active-turn token for a bound
// auto-cancel. ok=false with a skip reason means the cancel must not be sent:
// the node is old (no token), the turn already ended, or the broker projection
// shows a different (newer) turn token has started since the digest.
func reconcilerCancelToken(digest nodewire.AgentDigest, hasDigest bool, proj nodeAgentProjection, hasProj bool) (token, skipReason string) {
	if !hasDigest {
		return "", "missing_turn_token"
	}
	token = strings.TrimSpace(digest.TurnToken)
	if token == "" {
		return "", "missing_turn_token"
	}
	if hasProj {
		if proj.TurnActive != nil && !*proj.TurnActive {
			return "", "turn_inactive"
		}
		if pt := strings.TrimSpace(proj.TurnToken); pt != "" && pt != token {
			return "", "turn_changed"
		}
	}
	return token, ""
}

// cancelAgentTurnWithToken requests a conditional cancel bound to the exact
// turn token. Runtimes without token-bound cancel are refused: never fall back
// to an unconditional Cancel that could interrupt a newer turn.
func (a *App) cancelAgentTurnWithToken(ctx context.Context, agentID, expectedTurnToken string) error {
	expectedTurnToken = strings.TrimSpace(expectedTurnToken)
	if expectedTurnToken == "" {
		return shared.NewError(shared.CodeBadArg, "auto-cancel requires a non-empty expected turn token")
	}
	if a.runtime == nil {
		return shared.NewError(shared.CodeInternal, "runtime is not configured")
	}
	err := a.runtime.CancelWithToken(ctx, agentID, expectedTurnToken)
	if errors.Is(err, runtime.ErrUnsupported) {
		return shared.NewError(shared.CodeInternal, "runtime does not support token-bound cancel")
	}
	return err
}

func autoRecoverBackoff(failures int) time.Duration {
	base := autoRecoverBackoffBase
	if base <= 0 {
		base = 500 * time.Millisecond
	}
	max := autoRecoverBackoffMax
	if max <= 0 {
		max = 30 * time.Second
	}
	if max < base {
		max = base
	}
	step := failures
	if step < 1 {
		step = 1
	}
	delay := base
	for i := 1; i < step; i++ {
		if delay >= max || delay > max/2 {
			return max
		}
		delay *= 2
	}
	if delay > max {
		delay = max
	}
	return delay
}

func buildAgentRecoveryEvidence(agent shared.Agent, ev NodeEvidenceSnapshot, digest nodewire.AgentDigest, hasDigestEntry bool, proj nodeAgentProjection, hasProj bool, h *shared.ChannelHealth) map[string]any {
	evidence := map[string]any{
		"nodeId":          agent.NodeID,
		"agentStatus":     agent.Status,
		"epoch":           ev.Epoch,
		"lastHeartbeatAt": formatHealthTime(ev.LastHeartbeatAt),
		"lastDigestAt":    formatHealthTime(ev.LastDigestAt),
		"digestPresent":   hasDigestEntry,
		"health": map[string]any{
			"inbound":  h.Inbound,
			"outbound": h.Outbound,
			"overall":  h.Overall,
			"reason":   h.Reason,
		},
	}
	if hasDigestEntry {
		evidence["processState"] = digest.ProcessState
		evidence["turnActive"] = digest.TurnActive
		evidence["turnToken"] = digest.TurnToken
		evidence["turnRev"] = digest.TurnRev
		evidence["lastEventAt"] = digest.LastEventAt
		evidence["queueDepth"] = digest.QueueDepth
		evidence["queueFull"] = digest.QueueFull
		evidence["eventSeq"] = digest.EventSeq
		evidence["lastAppliedSeq"] = digest.LastAppliedSeq
		evidence["sessionId"] = digest.SessionID
	}
	if hasProj {
		evidence["projectionProcessState"] = proj.ProcessState
	}
	return evidence
}

func (a *App) getAgentReconcilerState(agentID string) agentReconcilerState {
	a.reconcilerMu.Lock()
	defer a.reconcilerMu.Unlock()
	if a.reconcilerAgents == nil {
		a.reconcilerAgents = map[string]agentReconcilerState{}
	}
	return a.reconcilerAgents[agentID]
}

func (a *App) mutateAgentReconcilerState(agentID string, fn func(st *agentReconcilerState)) {
	a.reconcilerMu.Lock()
	defer a.reconcilerMu.Unlock()
	if a.reconcilerAgents == nil {
		a.reconcilerAgents = map[string]agentReconcilerState{}
	}
	st := a.reconcilerAgents[agentID]
	fn(&st)
	a.reconcilerAgents[agentID] = st
}

func (a *App) resetAgentRecoveryCondition(agentID string) {
	a.mutateAgentReconcilerState(agentID, func(st *agentReconcilerState) {
		if st.Failures != 0 || st.QuotaLogged || st.CancelSkip != "" {
			st.Failures = 0
			st.QuotaLogged = false
			st.CancelSkip = ""
		}
	})
}

func (a *App) noteAgentCancelSkipped(agentID, skipReason string) {
	first := false
	a.mutateAgentReconcilerState(agentID, func(st *agentReconcilerState) {
		if st.CancelSkip != skipReason {
			st.CancelSkip = skipReason
			first = true
		}
	})
	if first {
		a.log.Warn("reconciler: agent auto-cancel skipped",
			"agentId", agentID, "reason", skipReason)
	}
}

func (a *App) writeReconcilerAudit(ctx context.Context, action, target string, detail map[string]any, now time.Time) {
	raw, err := json.Marshal(detail)
	if err != nil {
		raw = []byte("{}")
	}
	entry := shared.AuditEntry{
		ActorID:   reconcilerActor,
		Action:    action,
		Target:    target,
		Detail:    string(raw),
		CreatedAt: now.UTC().Format(time.RFC3339),
	}
	if err := a.store.InsertAuditEntry(ctx, entry); err != nil {
		a.log.Warn("reconciler: audit write failed", "action", action, "target", target, "error", err)
	}
}
