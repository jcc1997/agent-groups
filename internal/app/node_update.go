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
		if latest, has := nodedist.LatestCompatible(a.dataDir, platform, a.version); has && version.SameLabel(latest.Version, node.Version) {
			return shared.NodeUpdateTicket{}, shared.NewError(shared.CodeNodeUpdateUnavailable,
				fmt.Sprintf("node %q is already on the latest compatible build %s for %s (hub accepts %s)",
					node.Name, latest.Version, platform, version.CompatRangeString())).
				WithHint("no update is needed; refresh the node list if the displayed version looks stale")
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
	a.trackNodeUpdateCommand(commandID, node.ID, nodewire.NodeUpdateActionUpdate, build.Version)
	sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = a.SendNodeFrame(sendCtx, node.ID, nodewire.Frame{
		ID:      commandID,
		Type:    nodewire.TypeNodeUpdate,
		Payload: payload,
	})
	cancel()
	if err != nil {
		a.forgetNodeUpdateCommand(commandID)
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

// RequestNodeRollback implements POST /api/v1/nodes/{id}/update with
// {"action":"rollback"}: tell a connected node to restore its retained
// `<exe>.prev` build (REL-4). The node reports UPDATE_FAILED via node.ack when
// no previous build is available; a successful rollback re-execs the node,
// which reconnects with the previous version.
func (a *App) RequestNodeRollback(ctx context.Context, nodeID string) (shared.NodeUpdateTicket, error) {
	node, err := a.GetNode(ctx, nodeID)
	if err != nil {
		return shared.NodeUpdateTicket{}, err
	}
	if node.RevokedAt != "" {
		return shared.NodeUpdateTicket{}, shared.Conflict("node is revoked: " + node.Name).
			WithHint("revoked nodes cannot be rolled back; join a new node instead")
	}
	commandID := id.New("cmd")
	payload, err := json.Marshal(nodewire.NodeUpdate{
		CommandID: commandID,
		Action:    nodewire.NodeUpdateActionRollback,
	})
	if err != nil {
		return shared.NodeUpdateTicket{}, internal(err)
	}
	a.trackNodeUpdateCommand(commandID, node.ID, nodewire.NodeUpdateActionRollback, node.Version)
	sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = a.SendNodeFrame(sendCtx, node.ID, nodewire.Frame{
		ID:      commandID,
		Type:    nodewire.TypeNodeUpdate,
		Payload: payload,
	})
	cancel()
	if err != nil {
		a.forgetNodeUpdateCommand(commandID)
		return shared.NodeUpdateTicket{}, err
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "node.rollback", node.ID,
		jsonString(map[string]any{
			"fromVersion": node.Version,
			"commandId":   commandID,
		}), nowString())
	a.log.Info("node rollback dispatched", "nodeId", node.ID, "fromVersion", node.Version,
		"commandId", commandID)
	return shared.NodeUpdateTicket{
		NodeID:    node.ID,
		CommandID: commandID,
		Action:    nodewire.NodeUpdateActionRollback,
	}, nil
}

const nodeUpdateCommandTTL = 30 * time.Minute

type nodeUpdateCommand struct {
	nodeID        string
	action        string
	targetVersion string
	sentAt        time.Time
}

func (a *App) trackNodeUpdateCommand(commandID, nodeID, action, targetVersion string) {
	if commandID == "" {
		return
	}
	now := time.Now()
	a.nodeUpdateMu.Lock()
	defer a.nodeUpdateMu.Unlock()
	if a.nodeUpdateCmds == nil {
		a.nodeUpdateCmds = map[string]nodeUpdateCommand{}
	}
	for id, rec := range a.nodeUpdateCmds {
		if now.Sub(rec.sentAt) > nodeUpdateCommandTTL {
			delete(a.nodeUpdateCmds, id)
		}
	}
	a.nodeUpdateCmds[commandID] = nodeUpdateCommand{
		nodeID: nodeID, action: action, targetVersion: targetVersion, sentAt: now,
	}
}

func (a *App) forgetNodeUpdateCommand(commandID string) {
	a.nodeUpdateMu.Lock()
	delete(a.nodeUpdateCmds, commandID)
	a.nodeUpdateMu.Unlock()
}

// handleNodeUpdateAck consumes a node.ack matching a dispatched node.update or
// rollback command (unclaimed by the agent-command broker). Failure acks are
// logged and audited; late/unknown acks are ignored.
func (a *App) handleNodeUpdateAck(nodeID string, ack nodewire.Ack) bool {
	if ack.CommandID == "" {
		return false
	}
	a.nodeUpdateMu.Lock()
	rec, ok := a.nodeUpdateCmds[ack.CommandID]
	if ok && rec.nodeID == nodeID {
		delete(a.nodeUpdateCmds, ack.CommandID)
	} else {
		ok = false
	}
	a.nodeUpdateMu.Unlock()
	if !ok {
		return false
	}
	if strings.TrimSpace(ack.ErrorCode) != "" || strings.TrimSpace(ack.Error) != "" {
		action := "node.update"
		if rec.action == nodewire.NodeUpdateActionRollback {
			action = "node.rollback"
		}
		a.log.Warn("node update command failed", "nodeId", nodeID, "action", rec.action,
			"targetVersion", rec.targetVersion, "commandId", ack.CommandID,
			"errorCode", ack.ErrorCode, "error", ack.Error)
		ctx, cancel := context.WithTimeout(a.appContext(), 5*time.Second)
		defer cancel()
		_ = a.store.InsertAudit(ctx, shared.BossMemberID, action, nodeID,
			jsonString(map[string]any{
				"commandId":     ack.CommandID,
				"result":        "failed",
				"action":        rec.action,
				"targetVersion": rec.targetVersion,
				"errorCode":     ack.ErrorCode,
				"error":         ack.Error,
			}), nowString())
		return true
	}
	a.log.Info("node update command acknowledged", "nodeId", nodeID, "action", rec.action,
		"targetVersion", rec.targetVersion, "commandId", ack.CommandID)
	return true
}
