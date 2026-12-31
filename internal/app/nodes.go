package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodedist"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/version"
)

const (
	nodeJoinTokenTTL = 15 * time.Minute
	nodeOnlineWindow = 45 * time.Second
	nodeLostWindow   = 5 * time.Minute
)

// IssueNodeJoinToken creates a one-time short-lived token for a new node.
func (a *App) IssueNodeJoinToken(ctx context.Context) (string, string, error) {
	raw, hash, gerr := token.Generate(token.KindNode)
	if gerr != nil {
		return "", "", internal(gerr)
	}
	now := time.Now().UTC()
	expires := now.Add(nodeJoinTokenTTL).Format(time.RFC3339)
	if err := a.store.CreateNodeJoinToken(ctx, hash, expires, now.Format(time.RFC3339)); err != nil {
		return "", "", internal(err)
	}
	return raw, expires, nil
}

// JoinNode consumes a join token and returns the node token exactly once.
func (a *App) JoinNode(ctx context.Context, in shared.NodeJoinInput) (shared.NodeJoinResult, error) {
	rawJoin := strings.TrimSpace(in.Token)
	if rawJoin == "" {
		return shared.NodeJoinResult{}, shared.BadArg("join token is required")
	}
	caps := json.RawMessage("{}")
	if len(in.Capabilities) > 0 {
		if !json.Valid(in.Capabilities) {
			return shared.NodeJoinResult{}, shared.BadArg("capabilities must be valid JSON")
		}
		caps = in.Capabilities
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "node"
	}
	if len([]rune(name)) > 120 {
		return shared.NodeJoinResult{}, shared.BadArg("node name is too long")
	}
	now := time.Now().UTC()
	ok, err := a.store.ConsumeNodeJoinToken(ctx, token.Hash(rawJoin), now.Format(time.RFC3339))
	if err != nil {
		return shared.NodeJoinResult{}, internal(err)
	}
	if !ok {
		return shared.NodeJoinResult{}, shared.NewError(shared.CodeUnauthorized, "join token is invalid, expired, or already used")
	}
	nodeID := id.New("node")
	rawToken, hash, gerr := token.Generate(token.KindNode)
	if gerr != nil {
		return shared.NodeJoinResult{}, internal(gerr)
	}
	node := shared.Node{
		ID: nodeID, Name: name, TokenHash: hash,
		Version: in.Version, Platform: in.Platform, Arch: in.Arch,
		Capabilities: caps, CreatedAt: now.Format(time.RFC3339),
	}
	if err := a.store.CreateNode(ctx, node); err != nil {
		return shared.NodeJoinResult{}, internal(err)
	}
	node = a.decorateNode(node, now)
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "node.join", nodeID,
		jsonString(map[string]any{"name": name, "platform": in.Platform, "arch": in.Arch}), now.Format(time.RFC3339))
	return shared.NodeJoinResult{Node: node, Token: rawToken}, nil
}

// ListNodes returns all nodes with a derived online status.
func (a *App) ListNodes(ctx context.Context) ([]shared.Node, error) {
	rows, err := a.store.ListNodes(ctx)
	if err != nil {
		return nil, internal(err)
	}
	now := time.Now().UTC()
	for i := range rows {
		rows[i] = a.decorateNode(rows[i], now)
	}
	return rows, nil
}

// GetNode returns one node with status.
func (a *App) GetNode(ctx context.Context, nodeID string) (shared.Node, error) {
	node, found, err := a.store.GetNode(ctx, nodeID)
	if err != nil {
		return shared.Node{}, internal(err)
	}
	if !found {
		return shared.Node{}, mapNotFound("node not found")
	}
	return a.decorateNode(node, time.Now().UTC()), nil
}

// RenameNode updates a node's display name.
func (a *App) RenameNode(ctx context.Context, nodeID, name string) (shared.Node, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 120 {
		return shared.Node{}, shared.BadArg("invalid node name")
	}
	ok, err := a.store.RenameNode(ctx, nodeID, name, nowString())
	if err != nil {
		return shared.Node{}, internal(err)
	}
	if !ok {
		return shared.Node{}, mapNotFound("node not found")
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "node.rename", nodeID, jsonString(map[string]any{"name": name}), nowString())
	return a.GetNode(ctx, nodeID)
}

// RevokeNode permanently revokes a node (M6.6 revoke reconcile / F9):
//
//  1. mark the node revoked (node token/auth immediately invalid; frames from
//     this node are fenced by HandleFrame/nodeFrameAllowed from now on);
//  2. tell a still-connected node hub.node.revoked (it stops all agents and
//     exits; it also cannot reconnect because its token is revoked);
//  3. reconcile its non-terminal agents → stopped (session kept) with an audit
//     entry (actor=boss), fail its pending/dispatched deliveries "node revoked"
//     (no send/cursor/replay) and project its agents stopped;
//  4. close/drop the WebSocket and fail any pending command waiters.
//
// Already-applied deliveries, other nodes and archived agents are untouched.
func (a *App) RevokeNode(ctx context.Context, nodeID string) error {
	ok, err := a.store.RevokeNode(ctx, nodeID, nowString())
	if err != nil {
		return internal(err)
	}
	if !ok {
		return mapNotFound("node not found")
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "node.revoke", nodeID, "{}", nowString())
	// Tell a connected node to stop its agents before dropping the socket.
	if a.IsNodeConnected(nodeID) {
		payload, _ := json.Marshal(nodewire.NodeRevoked{Reason: "revoked by boss"})
		sendCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = a.SendNodeFrame(sendCtx, nodeID, nodewire.Frame{Type: nodewire.TypeNodeRevoked, Payload: payload})
		cancel()
	}
	// Reconcile BEFORE closing the socket: rows are marked cancelled+failed
	// first, so an in-flight delivery that fails on close cannot flip them back
	// to pending, and any late ack is already fenced by the revoked node check.
	if a.broker != nil {
		a.reconcileRevokedNode(ctx, nodeID)
	}
	a.CloseNodeConnection(nodeID)
	return nil
}

// reconcileRevokedNode applies the M6.6 revoke cleanup for nodeID:
//   - non-terminal agents (created/starting/idle/running/stalled) → stopped,
//     session preserved, audit entry actor=boss, SSE agent.status published;
//   - pending/dispatched deliveries of the node's agents → failed, last_error
//     "node revoked...", in-memory cancel markers set (no send, no cursor
//     advance, no replay, no delivery.failed noise);
//   - project the node's agents processState=stopped so the API no longer
//     claims an active process on a revoked node (nodeStatus=revoked comes from
//     the node record). Explicit stopped/error/archived statuses are kept.
func (a *App) reconcileRevokedNode(ctx context.Context, nodeID string) {
	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("revoke reconcile: list agents failed", "nodeId", nodeID, "error", err)
		return
	}
	now := nowString()
	nodeAgents := make([]shared.Agent, 0)
	for _, ag := range all {
		if ag.NodeID != nodeID {
			continue
		}
		nodeAgents = append(nodeAgents, ag)
		switch ag.Status {
		case shared.AgentCreated, shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
			updated, uerr := a.store.UpdateAgentStatusFrom(ctx, ag.ID, shared.AgentStopped, "", now, []string{ag.Status})
			if uerr != nil {
				a.log.Warn("revoke reconcile: stop agent failed", "nodeId", nodeID, "agentId", ag.ID, "error", uerr)
				continue
			}
			if !updated {
				continue // a concurrent user stop/archive already won
			}
			// A node revoke stops the agent; a queued when-idle restart must
			// not revive it on a revoked node.
			a.clearPendingRestart(ctx, ag.ID)
			_ = a.store.InsertAudit(ctx, shared.BossMemberID, "agent.stop", ag.ID,
				jsonString(map[string]any{"reason": "node revoked", "nodeId": nodeID}), now)
			a.log.Info("revoke reconcile: agent stopped", "nodeId", nodeID, "agentId", ag.ID,
				"from", ag.Status, "sessionId", ag.SessionID)
			a.publishAgentStatus(ctx, ag.ID, "node revoked")
		}
	}

	// Fail pending/dispatched deliveries for every agent of the revoked node.
	// Serialize with replay/send preparation when the per-agent lock is free
	// (a send in flight holds it across wire I/O); the cancel marker and
	// conditional terminal write fence any late ack without blocking revoke.
	const revokeReason = "node revoked: delivery cancelled"
	for _, ag := range nodeAgents {
		unlock, locked := a.tryLockAgentDelivery(ag.ID)
		rows, rerr := a.store.ListDeliveriesForReplay(ctx, ag.ID, nil)
		if rerr != nil {
			if locked {
				unlock()
			}
			a.log.Warn("revoke reconcile: list deliveries failed", "nodeId", nodeID, "agentId", ag.ID, "error", rerr)
			continue
		}
		for _, row := range rows {
			if a.cancelDeliveryRow(ctx, row, revokeReason) {
				a.log.Info("revoke reconcile: pending delivery failed", "nodeId", nodeID, "agentId", ag.ID,
					"deliveryId", row.ID, "seq", row.Seq, "was", row.Status)
			}
		}
		if locked {
			unlock()
		}
	}

	// Projection: the revoked node's agents now report processState=stopped
	// (session kept for resumable/audit). Build from the pre-revoke projection
	// so sessionId/lastAppliedSeq survive when the DB session is empty.
	snaps := make([]nodewire.AgentSnapshot, 0, len(nodeAgents))
	for _, ag := range nodeAgents {
		if ag.Status == shared.AgentArchived {
			continue
		}
		snap := nodewire.AgentSnapshot{AgentID: ag.ID, ProcessState: nodewire.ProcessStateStopped, SessionID: ag.SessionID}
		if p, okp := a.broker.agentProjection(ag.ID); okp {
			if snap.SessionID == "" {
				snap.SessionID = p.SessionID
			}
			snap.LastAppliedSeq = p.LastAppliedSeq
		}
		if snap.SessionID == "" {
			snap.SessionID = a.broker.SessionID(ag.ID)
		}
		snaps = append(snaps, snap)
	}
	a.broker.applySnapshot(nodeID, snaps)
}

// SetLocalNodeID records the node auto-registered/started by this hub (cmd
// localnode). It is the default placement target for leaders created without
// an explicit nodeId and for niuma without a leader node.
func (a *App) SetLocalNodeID(nodeID string) {
	a.localNodeMu.Lock()
	a.localNodeID = strings.TrimSpace(nodeID)
	a.localNodeMu.Unlock()
}

func (a *App) localNode() string {
	a.localNodeMu.RLock()
	defer a.localNodeMu.RUnlock()
	return a.localNodeID
}

// defaultNodeID resolves the placement default: the tracked local node when it
// still exists and is not revoked, else the single online non-revoked node.
func (a *App) defaultNodeID(ctx context.Context) (string, error) {
	if id := a.localNode(); id != "" {
		node, found, err := a.store.GetNode(ctx, id)
		if err != nil {
			return "", internal(err)
		}
		if found && node.RevokedAt == "" {
			return node.ID, nil
		}
	}
	rows, err := a.store.ListNodes(ctx)
	if err != nil {
		return "", internal(err)
	}
	now := time.Now().UTC()
	online := make([]shared.Node, 0, 1)
	for _, row := range rows {
		if row.RevokedAt != "" {
			continue
		}
		if a.decorateNode(row, now).Status == shared.NodeOnline {
			online = append(online, row)
		}
	}
	switch len(online) {
	case 0:
		return "", shared.NewError(shared.CodeNodeOffline, "no online execution node is available").
			WithHint("call node_list to check execution nodes and their runtimes; if none is online, ask the CoS to arrange starting or joining an ag-node (Setup step 05 / Settings → 执行节点), then retry with that nodeId")
	case 1:
		return online[0].ID, nil
	default:
		return "", shared.BadArg("nodeId is required when multiple execution nodes are online").
			WithHint("call node_list and pass nodeId of one online node that advertises the agent's runtime")
	}
}

// resolveNodeForCreate validates the placement target at creation time: an
// explicit node must exist, not be revoked, be compatible and be online;
// empty nodeId uses defaultNodeID. Placing a new agent on an offline node fails
// immediately instead of creating an agent that cannot start.
func (a *App) resolveNodeForCreate(ctx context.Context, nodeID string) (shared.Node, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		resolved, err := a.defaultNodeID(ctx)
		if err != nil {
			return shared.Node{}, err
		}
		nodeID = resolved
	}
	node, found, err := a.store.GetNode(ctx, nodeID)
	if err != nil {
		return shared.Node{}, internal(err)
	}
	if !found {
		return shared.Node{}, shared.NotFound("node not found: " + nodeID)
	}
	if node.RevokedAt != "" {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline, "node is revoked: "+node.Name).
			WithHint("call node_list and pass nodeId of another online compatible node")
	}
	node = a.decorateNode(node, time.Now().UTC())
	if node.Status != shared.NodeOnline {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline,
			fmt.Sprintf("node %q is %s; cannot create agent on it", node.Name, node.Status)).
			WithHint("call node_list and pass nodeId of an online node, or ask the CoS to reconnect node " + node.ID)
	}
	if !node.Compatible {
		return shared.Node{}, nodeIncompatibleError(node)
	}
	return node, nil
}

// resolveNodeForAgent returns the node an existing agent is placed on. It
// requires the node to exist and not be revoked, but does not require it to be
// online (Stop/cleanup still route to a recently-lost node when reachable).
func (a *App) resolveNodeForAgent(ctx context.Context, agent shared.Agent) (shared.Node, error) {
	nodeID := strings.TrimSpace(agent.NodeID)
	if nodeID == "" {
		resolved, err := a.defaultNodeID(ctx)
		if err != nil {
			return shared.Node{}, err
		}
		nodeID = resolved
	}
	node, found, err := a.store.GetNode(ctx, nodeID)
	if err != nil {
		return shared.Node{}, internal(err)
	}
	if !found {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline, "node not found: "+nodeID).
			WithHint("the node " + nodeID + " for agent " + agent.ID + " is missing: call node_list and recreate the agent on an available node, or ask the CoS to rejoin that node")
	}
	if node.RevokedAt != "" {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline, "node is revoked: "+node.Name).
			WithHint("node " + node.ID + " is revoked: call node_list and recreate or move agent " + agent.ID + " to an available node (agent_update/worker_spawn nodeId)")
	}
	return a.decorateNode(node, time.Now().UTC()), nil
}

// validateNodeForStart enforces D8 §5 at start time: the target node must be
// online and advertise the agent's effective runtime.
func (a *App) validateNodeForStart(ctx context.Context, agent shared.Agent, runtimeName string) (shared.Node, error) {
	node, err := a.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return shared.Node{}, err
	}
	if node.Status != shared.NodeOnline {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline,
			fmt.Sprintf("node %q is %s; cannot start agent %s", node.Name, node.Status, agent.ID)).
			WithHint("node " + node.ID + " is offline: call node_list and start agent " + agent.ID + " on an online node (nodeId), or ask the CoS to reconnect node " + node.ID)
	}
	if !node.Compatible {
		return shared.Node{}, nodeIncompatibleError(node)
	}
	if runtimeName != "" && !nodeHasRuntime(node, runtimeName) {
		return shared.Node{}, shared.NewError(shared.CodeRuntimeUnavailable,
			fmt.Sprintf("runtime %q is not available on node %q", runtimeName, node.Name)).
			WithHint("call node_list and choose a node that advertises runtime " + runtimeName + " (pass its nodeId), or ask the CoS to install/login the runtime on node " + node.ID)
	}
	return node, nil
}

// nodeRuntimeCapability is one runtime entry in a node's advertised
// capabilities JSON (id/version plus optional model-discovery fields from
// internal/node/models.go).
type nodeRuntimeCapability struct {
	ID           string   `json:"id"`
	Version      string   `json:"version,omitempty"`
	Models       []string `json:"models,omitempty"`
	ModelsStatus string   `json:"modelsStatus,omitempty"`
	ModelsError  string   `json:"modelsError,omitempty"`
}

// findNodeRuntime returns the capability entry a node advertises for
// runtimeName. Unknown/empty capabilities never match.
func findNodeRuntime(node shared.Node, runtimeName string) (nodeRuntimeCapability, bool) {
	runtimeName = strings.TrimSpace(runtimeName)
	if runtimeName == "" || len(node.Capabilities) == 0 {
		return nodeRuntimeCapability{}, false
	}
	var caps struct {
		Runtimes []nodeRuntimeCapability `json:"runtimes"`
	}
	if err := json.Unmarshal(node.Capabilities, &caps); err != nil {
		return nodeRuntimeCapability{}, false
	}
	for _, rt := range caps.Runtimes {
		if rt.ID == runtimeName {
			return rt, true
		}
	}
	return nodeRuntimeCapability{}, false
}

// nodeHasRuntime reports whether the node's advertised capabilities include
// runtimeName. Unknown/empty capabilities never match.
func nodeHasRuntime(node shared.Node, runtimeName string) bool {
	_, ok := findNodeRuntime(node, runtimeName)
	return ok
}

// validateNodeRuntimeModel enforces that node advertises runtimeName and,
// when it reports a model list for that runtime, that model is in the list.
// Legacy nodes that never reported model discovery (modelsStatus empty or
// "unsupported", or the runtime entry omits the model fields) skip the model
// check so old nodes are not blocked.
func validateNodeRuntimeModel(node shared.Node, runtimeName, model string) error {
	runtimeName = strings.TrimSpace(runtimeName)
	model = strings.TrimSpace(model)
	rt, ok := findNodeRuntime(node, runtimeName)
	if !ok {
		return shared.NewError(shared.CodeRuntimeUnavailable,
			fmt.Sprintf("runtime %q is not available on node %q", runtimeName, node.Name)).
			WithHint("call node_list and choose a node that advertises runtime " + runtimeName + " (pass its nodeId), or ask the CoS to install/login the runtime on node " + node.ID)
	}
	if model == "" {
		return nil
	}
	// Only enforce the advertised list when model discovery actually succeeded.
	// A failed probe (modelsStatus "error", list unknown/stale) cannot say
	// anything about which models are valid, so it must not block a runtime
	// switch or config save (#121).
	switch strings.TrimSpace(rt.ModelsStatus) {
	case "", "unsupported", "unknown", "error":
		return nil
	}
	for _, m := range rt.Models {
		if m == model {
			return nil
		}
	}
	return shared.NewError(shared.CodeRuntimeUnavailable,
		fmt.Sprintf("model %q is not available for runtime %q on node %q", model, runtimeName, node.Name)).
		WithHint("call node_list, pick a model from node " + node.ID + "'s runtime model list and pass it, or ask the CoS to refresh the node's models")
}

// HeartbeatNode authenticates a node token and refreshes capabilities/status.
func (a *App) HeartbeatNode(ctx context.Context, nodeID, rawToken string, in shared.NodeJoinInput) (shared.Node, error) {
	node, found, err := a.store.GetNodeByTokenHash(ctx, token.Hash(strings.TrimSpace(rawToken)))
	if err != nil {
		return shared.Node{}, internal(err)
	}
	if !found || node.ID != nodeID || node.RevokedAt != "" {
		return shared.Node{}, shared.NewError(shared.CodeUnauthorized, "invalid node token")
	}
	caps := json.RawMessage("{}")
	if len(in.Capabilities) > 0 {
		if !json.Valid(in.Capabilities) {
			return shared.Node{}, shared.BadArg("capabilities must be valid JSON")
		}
		caps = in.Capabilities
	}
	now := nowString()
	if err := a.store.UpdateNodeHeartbeat(ctx, nodeID, in.Version, in.Platform, in.Arch, string(caps), now); err != nil {
		return shared.Node{}, internal(err)
	}
	return a.GetNode(ctx, nodeID)
}

// NodeFromToken authenticates a node bearer token (WS auth later).
func (a *App) NodeFromToken(ctx context.Context, rawToken string) (shared.Node, error) {
	node, found, err := a.store.GetNodeByTokenHash(ctx, token.Hash(strings.TrimSpace(rawToken)))
	if err != nil {
		return shared.Node{}, internal(err)
	}
	if !found || node.RevokedAt != "" {
		return shared.Node{}, shared.NewError(shared.CodeUnauthorized, "invalid node token")
	}
	return a.decorateNode(node, time.Now().UTC()), nil
}

// decorateNode fills the read projections on a node row: liveness status,
// build compatibility with this hub, and hub-hosted update availability.
func (a *App) decorateNode(node shared.Node, now time.Time) shared.Node {
	// Local is the additive projection of the Hub's auto-started local node
	// id; it stays true for offline/revoked local nodes, and false/omitted
	// when no local id is set or for every other node.
	localNodeID := a.localNode()
	node.Local = localNodeID != "" && node.ID == localNodeID
	// Build compatibility is derived from the reported node build (stored from
	// node.hello / join / heartbeat) and this hub's declared node range.
	node.Compatible = version.CompatibleWithHub(a.version, node.Version)
	node.CompatRange = version.CompatRangeString()
	if node.RevokedAt != "" {
		node.Status = shared.NodeRevoked
		return node
	}
	// P1-D active node judgement: when this process has connection evidence
	// (Connected or a recorded heartbeat), derive status from that evidence
	// instead of the DB LastSeenAt TTL: connected + fresh heartbeat/frame is
	// online; disconnected or heartbeat/frame stale (> nodeHeartbeatStale) is
	// offline. Nodes with no in-process evidence (old tests / never connected)
	// keep the legacy TTL fallback below.
	if ev := a.NodeEvidence(node.ID); nodeEvidenceHasEvidence(ev) {
		if state, _ := nodeChannelVerdict(ev, now); state == nodeChannelOnline {
			// A node inside its post-restart recovery window reports
			// lifecycle=recovering; expose the additive recovering status.
			// Old nodes never report it (empty) → plain online as before.
			if nodeLifecycleIsRecovering(ev.Lifecycle) {
				node.Status = shared.NodeRecovering
			} else {
				node.Status = shared.NodeOnline
			}
		} else {
			node.Status = shared.NodeOffline
		}
	} else if node.LastSeenAt == "" {
		node.Status = shared.NodeOffline
	} else if seen, err := time.Parse(time.RFC3339, node.LastSeenAt); err != nil {
		node.Status = shared.NodeOffline
	} else {
		age := now.Sub(seen)
		switch {
		case age <= nodeOnlineWindow:
			node.Status = shared.NodeOnline
		case age <= nodeLostWindow:
			node.Status = shared.NodeRecentlyLost
		default:
			node.Status = shared.NodeOffline
		}
	}
	// Hub-hosted updates are a best-effort projection: missing node-dist simply
	// means no update is offered.
	if platform := nodePlatformKey(node); platform != "" && a.dataDir != "" {
		if target, ok := nodedist.PickUpdate(a.dataDir, node.Version, platform, a.version); ok {
			node.UpdateAvailable = true
			node.LatestVersion = target.Version
		}
	}
	return node
}

// nodeLifecycleIsRecovering reports whether a node-reported lifecycle value
// means "restarting/recovering" (an old node reports nothing → false).
func nodeLifecycleIsRecovering(lifecycle string) bool {
	switch strings.ToLower(strings.TrimSpace(lifecycle)) {
	case shared.NodeLifecycleRecovering, "starting":
		return true
	}
	return false
}

// nodePlatformKey is the node-dist platform key ("<os>-<arch>", e.g.
// "linux-amd64") for a node row; empty when the node never reported both.
func nodePlatformKey(node shared.Node) string {
	platform := strings.ToLower(strings.TrimSpace(node.Platform))
	arch := strings.ToLower(strings.TrimSpace(node.Arch))
	if platform == "" || arch == "" {
		return ""
	}
	return platform + "-" + arch
}

// nodeIncompatibleError is the actionable rejection for placing or starting a
// new agent on a node whose build is outside this hub's compatibility range.
func nodeIncompatibleError(node shared.Node) error {
	reported := strings.TrimSpace(node.Version)
	if reported == "" {
		reported = "unknown"
	}
	return shared.NewError(shared.CodeNodeVersionIncompatible,
		fmt.Sprintf("node %q build %s is not compatible with this hub (requires %s)",
			node.Name, reported, version.CompatRangeString())).
		WithHint("call node_list and retry with nodeId of a compatible online node, or ask the CoS to update node " + node.ID +
			" (Settings → 执行节点 → 更新, or POST /api/v1/nodes/" + node.ID + "/update), then retry")
}
