package app

import (
	"strings"
	"time"

	"agent-groups/internal/nodewire"
)

// P1 Hub-side connection evidence (in-memory only).
//
// The Node owns process/queue/checkpoint facts and reports them in
// node.heartbeat (optional Agents digest) plus the connection epoch in
// node.hello. The Hub records that evidence per node here so a future health
// projection/reconciler can derive per-node and per-agent health without a
// second persisted fact source: a Hub restart rebuilds it from the next hello
// and heartbeat. Old nodes that send only {seq} heartbeats and no epoch keep
// the pre-P1 behavior (no digest, no epoch fencing).

// nodeEvidence is the mutable per-node record guarded by App.nodeEvidenceMu.
type nodeEvidence struct {
	connected bool
	epoch     string
	// lifecycle is the last node-reported lifecycle ("recovering"/"online";
	// "" = old node that never reported it).
	lifecycle       string
	lastFrameAt     time.Time
	lastHeartbeatAt time.Time
	lastDigestAt    time.Time
	lastPongAt      time.Time
	lastPingSentAt  time.Time
	digest          map[string]nodewire.AgentDigest
	lastPongSeq     int64
	lastPongEchoSeq int64
	lastPongSentAt  string
	lastPingSeq     int64
}

// NodeEvidenceSnapshot is a caller-owned copy of one node's connection
// evidence. Digest is a fresh map copy; callers may mutate the snapshot.
type NodeEvidenceSnapshot struct {
	NodeID    string
	Connected bool
	Epoch     string
	// Lifecycle is the last node-reported lifecycle ("" = old node/unknown).
	Lifecycle       string
	LastFrameAt     time.Time
	LastHeartbeatAt time.Time
	LastDigestAt    time.Time
	LastPongAt      time.Time
	LastPingSentAt  time.Time
	Digest          map[string]nodewire.AgentDigest
	// HasDigest reports whether at least one heartbeat with an Agents digest
	// has been recorded on this connection (old nodes: false).
	HasDigest       bool
	LastPongSeq     int64
	LastPongEchoSeq int64
	LastPongSentAt  string
	LastPingSeq     int64
}

func (a *App) nodeEvidenceLocked(nodeID string) *nodeEvidence {
	if a.nodeEvidence == nil {
		a.nodeEvidence = map[string]*nodeEvidence{}
	}
	ev := a.nodeEvidence[nodeID]
	if ev == nil {
		ev = &nodeEvidence{}
		a.nodeEvidence[nodeID] = ev
	}
	return ev
}

// RecordNodeConnected starts a new connection's evidence: Connected=true,
// Epoch set to the hello epoch (may be empty for an old node), and all
// connection-scoped heartbeat/digest/pong evidence cleared.
func (a *App) RecordNodeConnected(nodeID, epoch string) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	*ev = nodeEvidence{
		connected:   true,
		epoch:       strings.TrimSpace(epoch),
		lastFrameAt: time.Now().UTC(),
	}
}

// RecordNodeLifecycle records the lifecycle a node reports in node.hello
// (additive; empty for old nodes, which keeps their existing projection).
func (a *App) RecordNodeLifecycle(nodeID, lifecycle string) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	ev.lifecycle = strings.ToLower(strings.TrimSpace(lifecycle))
}

// markNodeConnected flags an existing/new connection record connected without
// discarding previously recorded evidence. Used by RegisterNodeConnection;
// the hub then calls RecordNodeConnected with the new hello epoch to reset
// connection-scoped evidence.
func (a *App) markNodeConnected(nodeID string) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	ev.connected = true
	ev.lastFrameAt = time.Now().UTC()
}

// RecordNodeDisconnected marks the node connection down. Last epoch/digest are
// kept for diagnostics.
func (a *App) RecordNodeDisconnected(nodeID string) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	if ev := a.nodeEvidence[nodeID]; ev != nil {
		ev.connected = false
	}
}

// RecordNodeFrame records one accepted inbound frame timestamp for nodeID.
func (a *App) RecordNodeFrame(nodeID string) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	ev.lastFrameAt = time.Now().UTC()
}

// RecordNodeHeartbeat records one accepted node.heartbeat (already epoch
// checked by the hub ingress). LastHeartbeatAt always advances; when the
// heartbeat carries an Agents digest, LastDigestAt and the per-agent digest
// map are replaced (old nodes without Agents leave LastDigestAt/HasDigest
// false and the digest empty for this connection).
func (a *App) RecordNodeHeartbeat(nodeID string, hb nodewire.Heartbeat) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	now := time.Now().UTC()
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	ev.lastFrameAt = now
	ev.lastHeartbeatAt = now
	if lifecycle := strings.ToLower(strings.TrimSpace(hb.Lifecycle)); lifecycle != "" {
		ev.lifecycle = lifecycle
	}
	if len(hb.Agents) == 0 {
		return
	}
	digest := make(map[string]nodewire.AgentDigest, len(hb.Agents))
	for _, d := range hb.Agents {
		agentID := strings.TrimSpace(d.AgentID)
		if agentID == "" {
			continue
		}
		d.AgentID = agentID
		digest[agentID] = d
	}
	ev.digest = digest
	ev.lastDigestAt = now
}

// RecordNodePingSent records one hub-initiated node.ping probe send. It is
// pure in-memory outbound evidence (never persisted); at is the send timestamp
// used for channel-health ping timeout checks.
func (a *App) RecordNodePingSent(nodeID string, seq int64, at time.Time) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	ev.lastPingSentAt = at
	ev.lastPingSeq = seq
}

// RecordNodePong records one node.pong probe reply (routed from the broker's
// HandleFrame TypeNodePong branch).
func (a *App) RecordNodePong(nodeID string, p nodewire.NodePong) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}
	now := time.Now().UTC()
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidenceLocked(nodeID)
	ev.lastFrameAt = now
	ev.lastPongAt = now
	ev.lastPongSeq = p.Seq
	ev.lastPongEchoSeq = p.EchoSeq
	ev.lastPongSentAt = p.SentAt
}

// NodeEvidence returns a copy of the node's current in-memory evidence.
func (a *App) NodeEvidence(nodeID string) NodeEvidenceSnapshot {
	nodeID = strings.TrimSpace(nodeID)
	snap := NodeEvidenceSnapshot{NodeID: nodeID}
	if nodeID == "" {
		return snap
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	ev := a.nodeEvidence[nodeID]
	if ev == nil {
		return snap
	}
	snap.Connected = ev.connected
	snap.Epoch = ev.epoch
	snap.Lifecycle = ev.lifecycle
	snap.LastFrameAt = ev.lastFrameAt
	snap.LastHeartbeatAt = ev.lastHeartbeatAt
	snap.LastDigestAt = ev.lastDigestAt
	snap.LastPongAt = ev.lastPongAt
	snap.LastPingSentAt = ev.lastPingSentAt
	snap.HasDigest = !ev.lastDigestAt.IsZero()
	snap.LastPongSeq = ev.lastPongSeq
	snap.LastPongEchoSeq = ev.lastPongEchoSeq
	snap.LastPongSentAt = ev.lastPongSentAt
	snap.LastPingSeq = ev.lastPingSeq
	if len(ev.digest) > 0 {
		snap.Digest = make(map[string]nodewire.AgentDigest, len(ev.digest))
		for id, d := range ev.digest {
			snap.Digest[id] = d
		}
	}
	return snap
}

// NodeEpoch returns the hello epoch recorded for the node's current
// connection ("" for an old node or unknown node).
func (a *App) NodeEpoch(nodeID string) string {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return ""
	}
	a.nodeEvidenceMu.Lock()
	defer a.nodeEvidenceMu.Unlock()
	if ev := a.nodeEvidence[nodeID]; ev != nil {
		return ev.epoch
	}
	return ""
}
