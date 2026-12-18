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
	"agent-groups/internal/version"
)

// RequestNodeUpdate implements POST /api/v1/nodes/{id}/update: pick the
// highest hub-hosted node build that is newer than the node's reported build,
// compatible with this hub and available for the node's platform/arch, then
// send it a node.update frame pointing at the download path.
//
// The node's own token (not the boss token) authorizes the subsequent artifact
// download; this method only runs behind the boss-authenticated hub route.
func (a *App) RequestNodeUpdate(ctx context.Context, nodeID string) (shared.NodeUpdateTicket, error) {
	node, err := a.GetNode(ctx, nodeID)
	if err != nil {
		return shared.NodeUpdateTicket{}, err
	}
	if node.RevokedAt != "" {
		return shared.NodeUpdateTicket{}, shared.Conflict("node is revoked: " + node.Name).
			WithHint("revoked nodes cannot be updated; join a new node instead")
	}
	platform := nodePlatformKey(node)
	if platform == "" {
		return shared.NodeUpdateTicket{}, shared.NewError(shared.CodeNodeUpdateUnavailable,
			fmt.Sprintf("node %q does not report platform/arch; cannot select a build", node.Name)).
			WithHint("reconnect the node with a build that reports platform/arch in node.hello")
	}
	build, ok := nodedist.PickUpdate(a.dataDir, node.Version, platform, a.version)
	if !ok {
		reported := strings.TrimSpace(node.Version)
		if reported == "" {
			reported = "unknown"
		}
		return shared.NodeUpdateTicket{}, shared.NewError(shared.CodeNodeUpdateUnavailable,
			fmt.Sprintf("no newer compatible node build for %s is available on this hub (node %q at %s, hub accepts %s)",
				platform, node.Name, reported, version.CompatRangeString())).
			WithHint("publish the node distribution on the hub (make node-dist VERSION=<version>, then deploy), or use a node with a supported platform/arch")
	}
	artifact, ok := build.Manifest.Platforms[platform]
	if !ok {
		return shared.NodeUpdateTicket{}, shared.NewError(shared.CodeNodeUpdateUnavailable,
			fmt.Sprintf("node build %s has no artifact for %s", build.Version, platform))
	}
	commandID := id.New("cmd")
	path := nodedist.URLPath(build.Version, platform)
	payload, err := json.Marshal(nodewire.NodeUpdate{
		CommandID: commandID,
		Version:   build.Version,
		Platform:  platform,
		Path:      path,
		SHA256:    artifact.SHA256,
		Size:      artifact.Size,
	})
	if err != nil {
		return shared.NodeUpdateTicket{}, internal(err)
	}
	sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = a.SendNodeFrame(sendCtx, node.ID, nodewire.Frame{
		ID:      commandID,
		Type:    nodewire.TypeNodeUpdate,
		Payload: payload,
	})
	cancel()
	if err != nil {
		return shared.NodeUpdateTicket{}, err
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "node.update", node.ID,
		jsonString(map[string]any{
			"fromVersion": node.Version,
			"toVersion":   build.Version,
			"platform":    platform,
			"commandId":   commandID,
			"sha256":      artifact.SHA256,
			"size":        artifact.Size,
		}), nowString())
	a.log.Info("node update dispatched", "nodeId", node.ID, "fromVersion", node.Version,
		"toVersion", build.Version, "platform", platform, "commandId", commandID)
	return shared.NodeUpdateTicket{
		NodeID:    node.ID,
		CommandID: commandID,
		Version:   build.Version,
		Platform:  platform,
		Path:      path,
		SHA256:    artifact.SHA256,
		Size:      artifact.Size,
	}, nil
}
