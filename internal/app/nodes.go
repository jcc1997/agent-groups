package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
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
	a.CloseNodeConnection(nodeID)
	return nil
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
