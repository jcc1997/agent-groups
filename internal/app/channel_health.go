package app

import (
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// P1-C read-only bidirectional channel health projection (design §4).
//
// This file derives per-agent health purely in memory from existing evidence:
//   - App.NodeEvidence(nodeID): Connected/Epoch/LastHeartbeatAt/LastDigestAt/
//     HasDigest/Digest/LastPongAt (recorded by node_evidence.go);
//   - broker.agentProjection(agentID): last snapshot/ack process state and the
//     successful-ack timestamp;
//   - the agent's DB status / NodeID.
//
// It never persists anything, never mutates state/status/delivery, and is
// consumed by decorateRuntimeProjection (agent JSON health field).

// Thresholds (package vars so tests can override them deterministically).
var (
	// nodeHeartbeatStale: heartbeat silent > 3× the 15s node heartbeat interval.
	nodeHeartbeatStale = 45 * time.Second
	// agentSilentWindow: an active turn with no activity for this long is a
	// stalled inbound path (design §4.2 agent_silent). In node mode this only
	// warns/records by default; auto-cancel is opt-in via
	// [health] agent_silent_auto_cancel.
	agentSilentWindow = 15 * time.Minute
	// pingFreshWindow: a node.pong within this window is fresh outbound-path
	// evidence used when no per-agent process state exists.
	pingFreshWindow = 45 * time.Second
	// pingTimeout: a hub-initiated node.ping unanswered for longer than this is
	// outbound-path failure evidence (design §4.1 / §7).
	pingTimeout = 10 * time.Second
)

// Channel health vocabulary (matches shared.ChannelHealth JSON fields).
const (
	channelOK       = "ok"
	channelDegraded = "degraded"
	channelDown     = "down"
	channelUnknown  = "unknown"

	healthNormal       = "normal"
	healthDegraded     = "degraded"
	healthInboundDown  = "inbound_down"
	healthOutboundDown = "outbound_down"
	healthBothDown     = "both_down"
	healthUnknown      = "unknown"

	reasonNodeOffline        = "node_offline"
	reasonNodeHeartbeatStale = "node_heartbeat_stale"
	reasonLegacyNodeNoDigest = "legacy_node_no_digest"
	reasonAgentSilent        = "agent_silent"
	reasonProcessMissing     = "process_missing"
	reasonNoDigestEntry      = "no_digest_entry"
	reasonQueueFull          = "queue_full"
	reasonWakeRequired       = "wake_required"
	reasonProcessStopped     = "process_stopped"
	reasonPingTimeout        = "ping_timeout"
)

// healthSinceState remembers when an agent first entered its current abnormal
// health state (in-memory only; cleared on normal/unknown/terminal).
type healthSinceState struct {
	key   string
	since time.Time
}

// ChannelHealthForAgent computes the read-only health projection for one
// agent. The node broker owns the node-mode gate (nil broker = no node
// execution => nil). It also returns nil for an empty agentID or terminal
// agent (stopped/archived/created — deliberately not reported abnormal so
// explicit stop/archive on an offline node never shows a false fault).
//
// The returned pointer is a fresh copy; Since is filled from the App's
// in-memory state-transition clock.
func (a *App) ChannelHealthForAgent(agent shared.Agent, now time.Time) *shared.ChannelHealth {
	if a == nil {
		return nil
	}
	return a.broker.channelHealthForAgent(agent, now)
}

func (b *nodeBroker) channelHealthForAgent(agent shared.Agent, now time.Time) *shared.ChannelHealth {
	if b == nil || b.app == nil || strings.TrimSpace(agent.ID) == "" {
		return nil
	}
	a := b.app
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	proj, hasProj := b.agentProjection(agent.ID)
	var ev NodeEvidenceSnapshot
	if nodeID := strings.TrimSpace(agent.NodeID); nodeID != "" {
		ev = a.NodeEvidence(nodeID)
	}
	h := computeChannelHealth(agent, proj, hasProj, ev, now)
	if h == nil {
		a.clearHealthSince(agent.ID)
		return nil
	}
	a.stampHealthSince(agent.ID, h, now)
	return h
}

// computeChannelHealth is the pure derivation (no App state mutation). Since
// is left empty for the caller to stamp.
func computeChannelHealth(agent shared.Agent, proj nodeAgentProjection, hasProj bool, ev NodeEvidenceSnapshot, now time.Time) *shared.ChannelHealth {
	if strings.TrimSpace(agent.ID) == "" {
		return nil
	}
	// Explicit terminal/created statuses are not reported abnormal: return nil
	// (agent.Health omitted) and never synthesize an offline/both_down fault.
	switch agent.Status {
	case shared.AgentStopped, shared.AgentArchived, shared.AgentCreated:
		return nil
	}

	now = now.UTC()
	h := &shared.ChannelHealth{
		Inbound:  channelUnknown,
		Outbound: channelUnknown,
		Overall:  healthUnknown,
	}
	// Single turn/freshness query for the broker projection (process state and
	// last successful-ack time); zero when this agent has no projection.
	projQ := NodeTurnQuery{}
	if hasProj {
		projQ = proj.Query()
	}

	// Latest inbound positive evidence timestamp (heartbeat and/or digest).
	if in := latestTime(ev.LastHeartbeatAt, ev.LastDigestAt); !in.IsZero() {
		h.LastInboundAt = formatHealthTime(in)
	}
	// Latest outbound positive evidence: last successful command ack or pong;
	// if neither has been observed on this connection, fall back to the last
	// digest time (the node proved it processed a Hub request).
	out := latestTime(projQ.FreshAt, ev.LastPongAt)
	if out.IsZero() {
		out = ev.LastDigestAt
	}
	if !out.IsZero() {
		h.LastOutboundAt = formatHealthTime(out)
	}

	// 1) Node transport abnormal: connection closed or heartbeat stale
	//    (> 3× the 15s heartbeat interval). Both paths are down.
	if !ev.Connected {
		h.Inbound, h.Outbound, h.Overall, h.Reason = channelDown, channelDown, healthBothDown, reasonNodeOffline
		return h
	}
	hbRef := ev.LastHeartbeatAt
	if hbRef.IsZero() {
		// A connection that just completed hello has no heartbeat yet; use the
		// last accepted frame time as the freshness reference until the first
		// heartbeat arrives (avoids reporting node_heartbeat_stale immediately).
		hbRef = ev.LastFrameAt
	}
	if !hbRef.IsZero() && now.Sub(hbRef) > nodeHeartbeatStale {
		h.Inbound, h.Outbound, h.Overall, h.Reason = channelDown, channelDown, healthBothDown, reasonNodeHeartbeatStale
		return h
	}

	// 2) Old node without heartbeat digest: keep legacy behavior, report
	//    unknown instead of a false alarm. An epoch-capable node that has not
	//    sent a digest yet can still be probed: an unanswered ping turns only
	//    its outbound side down (old nodes without epoch never receive pings).
	if !ev.HasDigest {
		h.Inbound, h.Outbound, h.Overall, h.Reason = channelUnknown, channelUnknown, healthUnknown, reasonLegacyNodeNoDigest
		if pingTimedOut(ev, now) {
			h.Outbound = channelDown
			h.Reason = reasonPingTimeout
		}
		return h
	}

	digest, hasEntry := ev.Digest[agent.ID]
	digestQ := DigestTurnQuery(digest)
	digestState := ""
	if hasEntry {
		digestState = digestQ.ProcessState
	}

	// 3) Inbound (agent → Hub): a digest entry with a process state is proof
	//    of life; an active turn with stale/no recent activity is agent_silent;
	//    a missing process fact while the Hub expects running/starting is
	//    process_missing (otherwise no_digest_entry).
	inbound := channelOK
	inboundReason := ""
	if hasEntry && digestState != "" {
		if digestQ.Active && digestSilent(digest.LastEventAt, now) {
			inbound = channelDown
			inboundReason = reasonAgentSilent
		}
	} else {
		inbound = channelDown
		if agent.Status == shared.AgentRunning || agent.Status == shared.AgentStarting {
			inboundReason = reasonProcessMissing
		} else {
			inboundReason = reasonNoDigestEntry
		}
	}

	// 4) Outbound (Hub → agent): digest facts first, projection process state
	//    as fallback when this agent has no digest entry; a fresh node.pong is
	//    the last resort positive node-path evidence. No process fact at all
	//    with no fresh pong leaves outbound unknown.
	state := digestState
	queueFull := hasEntry && digest.QueueFull
	if state == "" && hasProj {
		state = projQ.ProcessState
	}
	wakeable := isWakeableDBStatus(agent.Status)
	outbound := channelUnknown
	outboundReason := ""
	switch {
	case queueFull:
		outbound = channelDegraded
		outboundReason = reasonQueueFull
	case state == nodewire.ProcessStateActive:
		outbound = channelOK
	case state == nodewire.ProcessStateSleeping && wakeable:
		outbound = channelOK
	case state == nodewire.ProcessStateStopped && wakeable:
		outbound = channelDegraded
		outboundReason = reasonWakeRequired
	case state != "":
		outbound = channelDown
		outboundReason = reasonProcessStopped
	case freshPong(ev.LastPongAt, now):
		outbound = channelOK
	default:
		outbound = channelUnknown
	}
	// P1-D outbound ping timeout: only for nodes with digest/epoch capability
	// (old nodes never receive pings and keep legacy unknown), while connected
	// and after a later ping went unanswered past pingTimeout. This turns the
	// outbound side down (outbound_down when inbound is ok; both_down when the
	// inbound side is also down).
	if pingTimedOut(ev, now) {
		outbound = channelDown
		outboundReason = reasonPingTimeout
	}

	h.Inbound = inbound
	h.Outbound = outbound
	h.Overall, h.Reason = composeOverallHealth(inbound, inboundReason, outbound, outboundReason)
	return h
}

// composeOverallHealth maps (inbound, outbound) into the Overall/Reason pair.
// Combinations not listed in design §4 are resolved conservatively: an inbound
// down dominates outbound degraded, and inbound down with outbound unknown is
// still inbound_down (a broken return path is real evidence).
func composeOverallHealth(inbound, inboundReason, outbound, outboundReason string) (string, string) {
	switch {
	case inbound == channelOK && outbound == channelOK:
		return healthNormal, ""
	case inbound == channelOK && outbound == channelDegraded:
		return healthDegraded, outboundReason
	case inbound == channelDown && outbound == channelDown:
		if inboundReason != "" {
			return healthBothDown, inboundReason
		}
		return healthBothDown, outboundReason
	case inbound == channelDown && (outbound == channelOK || outbound == channelDegraded || outbound == channelUnknown):
		return healthInboundDown, inboundReason
	case inbound == channelOK && outbound == channelDown:
		return healthOutboundDown, outboundReason
	case inbound == channelUnknown || outbound == channelUnknown:
		return healthUnknown, inboundReason
	default:
		return healthUnknown, inboundReason
	}
}

// digestSilent reports whether a turn-active digest's LastEventAt is older
// than agentSilentWindow. An empty/unparseable timestamp is not treated as
// stale (no proof of silence).
func digestSilent(lastEventAt string, now time.Time) bool {
	raw := strings.TrimSpace(lastEventAt)
	if raw == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return false
		}
	}
	return now.Sub(t) > agentSilentWindow
}

func freshPong(lastPongAt, now time.Time) bool {
	return !lastPongAt.IsZero() && now.Sub(lastPongAt) <= pingFreshWindow
}

// pingTimedOut reports whether a hub-sent node.ping is still unanswered after
// pingTimeout. It only applies to capability nodes (epoch or digest) that are
// currently connected; LastPingSentAt must be strictly later than LastPongAt so
// an older pong cannot mask a newer probe.
func pingTimedOut(ev NodeEvidenceSnapshot, now time.Time) bool {
	if ev.Epoch == "" && !ev.HasDigest {
		return false
	}
	if !ev.Connected || ev.LastPingSentAt.IsZero() {
		return false
	}
	if !ev.LastPingSentAt.After(ev.LastPongAt) {
		return false
	}
	return now.Sub(ev.LastPingSentAt) > pingTimeout
}

func isWakeableDBStatus(status string) bool {
	switch status {
	case shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
		return true
	}
	return false
}

func latestTime(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func formatHealthTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// ----- Since bookkeeping (App in-memory map) -----

func (a *App) stampHealthSince(agentID string, h *shared.ChannelHealth, now time.Time) {
	if h == nil {
		return
	}
	abnormal := h.Overall != healthNormal && h.Overall != healthUnknown
	a.healthMu.Lock()
	defer a.healthMu.Unlock()
	if a.healthSince == nil {
		a.healthSince = map[string]healthSinceState{}
	}
	if !abnormal {
		delete(a.healthSince, agentID)
		h.Since = ""
		return
	}
	key := h.Overall + "|" + h.Reason
	st, ok := a.healthSince[agentID]
	if !ok || st.key != key {
		st = healthSinceState{key: key, since: now}
		a.healthSince[agentID] = st
	}
	h.Since = formatHealthTime(st.since)
}

func (a *App) clearHealthSince(agentID string) {
	a.healthMu.Lock()
	delete(a.healthSince, agentID)
	a.healthMu.Unlock()
}
