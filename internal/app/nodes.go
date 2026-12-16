package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

const (
	nodeJoinTokenTTL = 15 * time.Minute
	nodeOnlineWindow = 45 * time.Second
	nodeLostWindow   = 5 * time.Minute
)

// IssueNodeJoinToken creates a one-time short-lived token for a new node.
func (a *App) IssueNodeJoinToken(ctx context.Context) (string, string, error) {
	raw, hash := token.Generate(token.KindNode)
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
	rawToken, hash := token.Generate(token.KindNode)
	node := shared.Node{
		ID: nodeID, Name: name, TokenHash: hash,
		Version: in.Version, Platform: in.Platform, Arch: in.Arch,
		Capabilities: caps, CreatedAt: now.Format(time.RFC3339),
	}
	if err := a.store.CreateNode(ctx, node); err != nil {
		return shared.NodeJoinResult{}, internal(err)
	}
	node = decorateNode(node, now)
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
		rows[i] = decorateNode(rows[i], now)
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
	return decorateNode(node, time.Now().UTC()), nil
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

// RevokeNode disconnects a node permanently (the WS layer will close it).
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
	a.CloseNodeConnection(nodeID)
	return nil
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
		if decorateNode(row, now).Status == shared.NodeOnline {
			online = append(online, row)
		}
	}
	switch len(online) {
	case 0:
		return "", shared.NewError(shared.CodeNodeOffline, "no online execution node is available").
			WithHint("start or join an ag-node first (Setup step 05 / Settings → 执行节点), or pass nodeId explicitly")
	case 1:
		return online[0].ID, nil
	default:
		return "", shared.BadArg("nodeId is required when multiple execution nodes are online").
			WithHint("pick an online node in the create form or pass nodeId")
	}
}

// resolveNodeForCreate validates the placement target at creation time: an
// explicit node must exist and not be revoked (it may be offline; StartAgent
// enforces online at start time). Empty nodeId uses defaultNodeID.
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
			WithHint("choose another execution node")
	}
	return decorateNode(node, time.Now().UTC()), nil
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
			WithHint("the agent's execution node is missing; recreate the agent on an available node")
	}
	if node.RevokedAt != "" {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline, "node is revoked: "+node.Name).
			WithHint("the agent cannot run on a revoked node")
	}
	return decorateNode(node, time.Now().UTC()), nil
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
			WithHint("wait for the node to reconnect or start the agent on an online node")
	}
	if runtimeName != "" && !nodeHasRuntime(node, runtimeName) {
		return shared.Node{}, shared.NewError(shared.CodeRuntimeUnavailable,
			fmt.Sprintf("runtime %q is not available on node %q", runtimeName, node.Name)).
			WithHint("choose a node whose capabilities advertise this runtime, or install/login the runtime on the node")
	}
	return node, nil
}

// nodeHasRuntime reports whether the node's advertised capabilities include
// runtimeName. Unknown/empty capabilities never match.
func nodeHasRuntime(node shared.Node, runtimeName string) bool {
	if runtimeName == "" || len(node.Capabilities) == 0 {
		return false
	}
	var caps struct {
		Runtimes []struct {
			ID string `json:"id"`
		} `json:"runtimes"`
	}
	if err := json.Unmarshal(node.Capabilities, &caps); err != nil {
		return false
	}
	for _, rt := range caps.Runtimes {
		if rt.ID == runtimeName {
			return true
		}
	}
	return false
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
	return decorateNode(node, time.Now().UTC()), nil
}

func decorateNode(node shared.Node, now time.Time) shared.Node {
	if node.RevokedAt != "" {
		node.Status = shared.NodeRevoked
		return node
	}
	if node.LastSeenAt == "" {
		node.Status = shared.NodeOffline
		return node
	}
	seen, err := time.Parse(time.RFC3339, node.LastSeenAt)
	if err != nil {
		node.Status = shared.NodeOffline
		return node
	}
	age := now.Sub(seen)
	switch {
	case age <= nodeOnlineWindow:
		node.Status = shared.NodeOnline
	case age <= nodeLostWindow:
		node.Status = shared.NodeRecentlyLost
	default:
		node.Status = shared.NodeOffline
	}
	return node
}
