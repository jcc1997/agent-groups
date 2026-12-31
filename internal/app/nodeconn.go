package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// NodeConnection is one live WebSocket connection to an ag-node.
type NodeConnection interface {
	Send(ctx context.Context, frame nodewire.Frame) error
	Close()
}

// RegisterNodeConnection makes a node addressable by the Broker. A reconnect
// replaces the previous connection.
func (a *App) RegisterNodeConnection(nodeID string, conn NodeConnection) {
	a.nodeConnsMu.Lock()
	old := a.nodeConns[nodeID]
	replaced := old != nil && old != conn
	if replaced {
		old.Close()
	}
	a.nodeConns[nodeID] = conn
	a.nodeConnsMu.Unlock()
	// P1: mark connection evidence connected; the hub immediately follows up
	// with RecordNodeConnected(nodeID, helloEpoch) to bind the new epoch.
	a.markNodeConnected(nodeID)
	if replaced {
		// Commands sent on the replaced socket will never be acked; fail them
		// immediately so callers can retry instead of waiting for the timeout.
		a.broker.failPendingForNode(nodeID)
	}
}

// UnregisterNodeConnection removes conn only if it is still the active one.
func (a *App) UnregisterNodeConnection(nodeID string, conn NodeConnection) {
	removed := false
	a.nodeConnsMu.Lock()
	if a.nodeConns[nodeID] == conn {
		delete(a.nodeConns, nodeID)
		removed = true
	}
	a.nodeConnsMu.Unlock()
	if removed {
		a.RecordNodeDisconnected(nodeID)
		a.broker.failPendingForNode(nodeID)
		// H3: a node transport loss must not leave a stale working indicator.
		// Clear the live in-memory state only; DB status reconciliation stays
		// owned by the existing node hello/reconnect path.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		a.clearWorkingForNode(ctx, nodeID, "node.disconnected")
		cancel()
	}
}

// SendNodeFrame routes one command/event frame to a connected node.
func (a *App) SendNodeFrame(ctx context.Context, nodeID string, frame nodewire.Frame) error {
	a.nodeConnsMu.RLock()
	conn := a.nodeConns[nodeID]
	a.nodeConnsMu.RUnlock()
	if conn == nil {
		return shared.NewError(shared.CodeNodeOffline, "node is not connected").WithHint("wait for the node to reconnect")
	}
	return conn.Send(ctx, frame)
}

// HandleNodeFrame routes an inbound node frame (ack / agent event) to the node
// broker. It is a no-op when the app runs with an injected in-process runtime
// (unit tests / legacy mode).
func (a *App) HandleNodeFrame(nodeID string, frame nodewire.Frame) {
	if a.broker == nil {
		return
	}
	a.broker.HandleFrame(nodeID, frame)
}

// IsNodeConnected reports whether a live node WebSocket is registered for
// nodeID (used by the auto local node startup to wait briefly for its socket).
func (a *App) IsNodeConnected(nodeID string) bool {
	a.nodeConnsMu.RLock()
	defer a.nodeConnsMu.RUnlock()
	return a.nodeConns[nodeID] != nil
}

// NodeConnected refreshes node liveness/capabilities from node.hello.
func (a *App) NodeConnected(ctx context.Context, nodeID string, hello nodewire.Hello) (shared.Node, error) {
	caps := hello.Capabilities
	if len(caps) == 0 {
		caps = json.RawMessage("{}")
	} else if !json.Valid(caps) {
		return shared.Node{}, shared.BadArg("invalid node capabilities")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := a.store.UpdateNodeHeartbeat(ctx, nodeID, hello.Version, hello.Platform, hello.Arch, string(caps), now); err != nil {
		return shared.Node{}, internal(err)
	}
	return a.GetNode(ctx, nodeID)
}

// HandleNodeHello applies the full replace-all agent snapshot carried by a
// node's first-connection node.hello (M6.4), reconciles DB agent statuses
// against it (M6.6), and schedules asynchronous delivery replay (M6.5).
// Heartbeats deliberately do NOT go through this: they only refresh
// liveness/capabilities via NodeConnected and must not replay the handshake
// hello over a newer node.agent.snapshot.
func (a *App) HandleNodeHello(nodeID string, hello nodewire.Hello) {
	if a.broker == nil {
		return
	}
	if !a.broker.nodeFrameAllowed(nodeID) {
		a.log.Warn("node hello ignored: node unknown or revoked", "nodeId", nodeID)
		return
	}
	// M6.4 + M6.6 ownership: a hello may only describe existing, non-archived
	// agents actually placed on this node. Unknown / foreign / archived entries
	// are dropped with a warning before they can enter the projection or drive
	// reconcile/replay.
	agents := a.broker.filterSnapshotAgents(nodeID, hello.Agents)
	// M6.4: the handshake hello is a full replace-all snapshot projection.
	// BootID identifies one node process run; a changed boot resets the node
	// projection (TurnSeq/TurnActive/TurnToken) before applying the snapshot.
	a.broker.applySnapshotWithBoot(nodeID, hello.BootID, agents)
	// M6.6: reconcile DB statuses (starting/running without an active process →
	// stalled, etc.) BEFORE replay starts so replay sees converged statuses.
	ctx, cancel := context.WithTimeout(a.appContext(), 10*time.Second)
	a.reconcileHelloAgents(ctx, nodeID, agents)
	// A disconnect clears the ephemeral working projection; rebuild it from the
	// reconciled DB rows + hello snapshot (or clear any leftover indicator).
	a.reconcileHelloWorking(ctx, nodeID, agents)
	// Resume persisted "restart when idle" intents for this node's idle agents
	// now that the node is reachable again (startup resume skipped them while
	// the node was offline).
	a.triggerPendingRestartsForNode(ctx, nodeID)
	cancel()
	// M6.5: hello.Agents[].lastAppliedSeq drives asynchronous delivery replay
	// (ack-loss settlement + re-send of seq > lastAppliedSeq). It runs in its own
	// goroutine so the node WebSocket read loop is never blocked.
	a.startReplayForNode(nodeID, agents)
}

// snapshotTurnActive reports whether a hello snapshot confirms an active
// turn. TurnActive (additive, new nodes) wins; Status="running" is the
// fallback for nodes that report runtime state without the additive field.
// Old nodes that report neither are treated as not running (preserving the
// existing M6.6 mapping).
func snapshotTurnActive(snap nodewire.AgentSnapshot, inSnapshot bool) bool {
	if !inSnapshot {
		return false
	}
	if snap.TurnActive != nil {
		return *snap.TurnActive
	}
	switch strings.ToLower(strings.TrimSpace(snap.Status)) {
	case shared.AgentRunning:
		return true
	}
	return false
}

// snapshotTurnExplicitlyInactive reports a new node explicitly saying no turn
// is active (TurnActive pointer false), as opposed to an old node that simply
// omitted the field.
func snapshotTurnExplicitlyInactive(snap nodewire.AgentSnapshot, inSnapshot bool) bool {
	return inSnapshot && snap.TurnActive != nil && !*snap.TurnActive
}

// snapshotLegacyInactive reports an old node (no TurnActive field) explicitly
// reporting a non-active status such as idle. This is real inactive evidence
// (running/starting converge to idle); only a missing/unknown status stays
// conservative.
func snapshotLegacyInactive(snap nodewire.AgentSnapshot, inSnapshot bool) bool {
	if !inSnapshot || snap.TurnActive != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(snap.Status)) {
	case shared.AgentIdle, shared.AgentStopped, shared.AgentError, shared.AgentStalled,
		"ready", "sleeping", "offline", "disconnected":
		return true
	}
	return false
}

// reconcileHelloStatus is the M6.6 hello reconcile transition table for one DB
// agent of the node (from = current DB status, processState/inSnapshot/turnActive
// = hello view). Empty result means "leave unchanged".
//
//	starting  + active + turn running → running (a turn is actually in progress)
//	starting  + active (no turn)     → idle    (spawn finished, ack/DB write lost)
//	starting  + non-active / absent  → stalled
//	running   + active + explicit turn inactive (new node) → idle
//	running   + active               → running (unchanged)
//	running   + non-active / absent  → stalled
//	stalled   + active + turn running → running (process came back mid-turn)
//	stalled   + active (no turn)     → idle    (process came back idle)
//	stalled   + non-active / absent  → stalled (unchanged)
//	idle + active + turn running      → running (process came back mid-turn; DB write lost)
//	idle / created (otherwise)        → unchanged (idle is never auto-started; delivery auto-wake handles it)
//	stopped / error / archived        → unchanged (explicit user/terminal states are never revived)
func reconcileHelloStatus(from, processState string, turnActive, turnExplicitlyInactive, legacyInactive, inSnapshot bool) string {
	// A confirmed running turn implies an active process even if an old node
	// omitted processState.
	ps := strings.TrimSpace(processState)
	if ps == nodewire.ProcessStateSleeping || ps == nodewire.ProcessStateStopped {
		// An explicit process-gone state is stronger evidence than a legacy
		// status label: running/starting converge to stalled, not idle.
		legacyInactive = false
	}
	active := inSnapshot && (ps == nodewire.ProcessStateActive || turnActive)
	switch from {
	case shared.AgentStarting:
		if active {
			if turnActive {
				return shared.AgentRunning
			}
			return shared.AgentIdle
		}
		if legacyInactive {
			return shared.AgentIdle
		}
		return shared.AgentStalled
	case shared.AgentRunning:
		if active {
			if turnExplicitlyInactive || legacyInactive {
				return shared.AgentIdle
			}
			return ""
		}
		if legacyInactive {
			return shared.AgentIdle
		}
		return shared.AgentStalled
	case shared.AgentStalled:
		if active {
			if turnActive {
				return shared.AgentRunning
			}
			return shared.AgentIdle
		}
		if legacyInactive {
			return shared.AgentIdle
		}
		return ""
	case shared.AgentIdle:
		if active && turnActive {
			return shared.AgentRunning
		}
		return ""
	default:
		return ""
	}
}

// reconcileHelloAgents converges the DB statuses of nodeID's agents against the
// authoritative hello snapshot (already ownership-filtered). Agents missing
// from the snapshot are treated as "no active process" (non-active) for
// starting/running → stalled; idle remains idle so delivery auto-wake still
// works (F8). Explicit stopped/error/archived are never changed. Sessions are
// not rewritten here: the broker projection carries the hello session, DB
// session ids are persisted from runtime events (M6.4/M6.5 contract).
func (a *App) reconcileHelloAgents(ctx context.Context, nodeID string, snapshot []nodewire.AgentSnapshot) {
	if nodeID == "" {
		return
	}
	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("hello reconcile: list agents failed", "nodeId", nodeID, "error", err)
		return
	}
	present := make(map[string]nodewire.AgentSnapshot, len(snapshot))
	for _, snap := range snapshot {
		present[snap.AgentID] = snap
	}
	now := nowString()
	for _, ag := range all {
		if ag.NodeID != nodeID {
			continue
		}
		snap, inSnapshot := present[ag.ID]
		turnActive := snapshotTurnActive(snap, inSnapshot)
		turnInactive := snapshotTurnExplicitlyInactive(snap, inSnapshot)
		legacyInactive := snapshotLegacyInactive(snap, inSnapshot)
		to := reconcileHelloStatus(ag.Status, snap.ProcessState, turnActive, turnInactive, legacyInactive, inSnapshot)
		if to == "" || to == ag.Status {
			continue
		}
		// Compare-and-set on the status we read so a concurrent stop/archive
		// (or a live transition) is never overwritten by reconcile.
		updated, uerr := a.store.UpdateAgentStatusFrom(ctx, ag.ID, to, "", now, []string{ag.Status})
		if uerr != nil {
			a.log.Warn("hello reconcile: update failed", "nodeId", nodeID, "agentId", ag.ID, "from", ag.Status, "to", to, "error", uerr)
			continue
		}
		if !updated {
			continue
		}
		a.log.Info("hello reconcile: agent status converged", "nodeId", nodeID, "agentId", ag.ID,
			"from", ag.Status, "to", to, "processState", snap.ProcessState, "inSnapshot", inSnapshot)
		a.publishAgentStatus(ctx, ag.ID, "reconcile")
		// Reuse the unified runtime status side effects for a converged row:
		// running/idle clear lastError and the working projection follows the
		// new status (restored for running, cleared for idle/stalled).
		ev := runtime.Event{Type: runtime.EventStatus, AgentID: ag.ID, Status: to}
		a.updateLastErrorForStatus(ctx, ag.ID, to, ev, "")
		a.applyRuntimeWorking(ctx, ev)
		if to == shared.AgentIdle {
			a.scheduleNoticeCheck(ctx, ag.ID)
		}
	}
}

// HandleNodeSnapshot applies one node.agent.snapshot frame payload (full
// replace-all view). Hub WS ingress routes TypeNodeSnapshot through
// HandleNodeFrame → nodeBroker.HandleFrame → here; exposed for tests/tools.
func (a *App) HandleNodeSnapshot(nodeID string, snap nodewire.Snapshot) {
	if a.broker == nil {
		return
	}
	a.broker.HandleSnapshot(nodeID, snap)
}

// NodeConnectionCount is used by tests/diagnostics.
func (a *App) NodeConnectionCount() int {
	a.nodeConnsMu.RLock()
	defer a.nodeConnsMu.RUnlock()
	return len(a.nodeConns)
}

// CloseNodeConnection drops any active WebSocket for a revoked node.
func (a *App) CloseNodeConnection(nodeID string) {
	a.nodeConnsMu.Lock()
	conn := a.nodeConns[nodeID]
	delete(a.nodeConns, nodeID)
	a.nodeConnsMu.Unlock()
	a.broker.failPendingForNode(nodeID)
	if conn != nil {
		conn.Close()
	}
}
