package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/id"
)

// RefreshNodeModels implements POST /api/v1/nodes/{id}/models/refresh: ask the
// connected node to re-run runtime model discovery now (one runtime when
// runtimeName is set, otherwise every runtime that supports discovery), persist
// the capabilities snapshot carried by its ack, and return the updated node.
//
// HTTP 200 means the refresh flow completed on the node; per-runtime probe
// outcomes are in capabilities.runtimes[].modelsStatus/modelsError. Old nodes
// without the modelsRefresh capability are refused with
// MODELS_REFRESH_UNSUPPORTED, an offline node with NODE_OFFLINE (retryable) and
// a silent node with NODE_ACK_TIMEOUT (retryable).
func (a *App) RefreshNodeModels(ctx context.Context, nodeID, runtimeName string) (shared.Node, error) {
	node, err := a.GetNode(ctx, nodeID)
	if err != nil {
		return shared.Node{}, err
	}
	if node.RevokedAt != "" {
		return shared.Node{}, shared.Conflict("node is revoked: " + node.Name).
			WithHint("revoked nodes cannot refresh models; join a new node instead")
	}
	runtimeName = strings.TrimSpace(runtimeName)
	if runtimeName != "" && !shared.IsRuntime(runtimeName) {
		return shared.Node{}, shared.BadArg("unknown runtime: " + runtimeName)
	}
	if !nodeSupportsModelsRefresh(node) {
		return shared.Node{}, shared.NewError(shared.CodeModelsRefreshUnsupported,
			"node "+node.Name+" does not support model refresh").
			WithHint("upgrade the node to a build that advertises modelsRefresh support")
	}
	if a.broker == nil {
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline, "node is not connected").
			WithHint("wait for the node to reconnect").WithRetryable()
	}
	commandID := id.New("cmd")
	payload, err := json.Marshal(nodewire.ModelsRefresh{CommandID: commandID, Runtime: runtimeName})
	if err != nil {
		return shared.Node{}, internal(err)
	}
	ack, err := a.broker.sendAndWait(ctx, node.ID, "", nodewire.Frame{
		ID: commandID, Type: nodewire.TypeNodeModelsRefresh, Payload: payload,
	}, a.broker.modelsRefreshTimeout())
	if err != nil {
		if se, ok := shared.AsError(err); ok {
			if se.Code == shared.CodeNodeOffline {
				return shared.Node{}, se.WithRetryable()
			}
			return shared.Node{}, se
		}
		// A raw connection write error means the node dropped while we were
		// sending the refresh frame: treat it as offline (retryable 503), not
		// an opaque INTERNAL 500.
		return shared.Node{}, shared.NewError(shared.CodeNodeOffline,
			"node "+node.Name+" connection failed before acknowledgement: "+err.Error()).
			WithHint("wait for the node to reconnect").WithRetryable()
	}
	if len(ack.Capabilities) > 0 {
		if !isNodeCapabilitiesObject(ack.Capabilities) {
			return shared.Node{}, internal(errBadNodeCapabilities)
		}
		if err := a.store.UpdateNodeHeartbeat(ctx, node.ID, node.Version, node.Platform, node.Arch,
			string(ack.Capabilities), nowString()); err != nil {
			return shared.Node{}, internal(err)
		}
	}
	return a.GetNode(ctx, node.ID)
}

// nodeSupportsModelsRefresh reports whether a node advertised explicit model
// refresh support (hub.node.models.refresh). Old nodes omit the field.
func nodeSupportsModelsRefresh(node shared.Node) bool {
	if len(node.Capabilities) == 0 {
		return false
	}
	var caps struct {
		ModelsRefresh bool `json:"modelsRefresh"`
	}
	if err := json.Unmarshal(node.Capabilities, &caps); err != nil {
		return false
	}
	return caps.ModelsRefresh
}

var errBadNodeCapabilities = shared.InternalErr("node returned invalid capabilities")

// isNodeCapabilitiesObject reports whether raw is a JSON object (not a
// string, null, array or scalar), so malformed acks never overwrite the
// persisted capabilities snapshot.
func isNodeCapabilitiesObject(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var obj map[string]json.RawMessage
	return json.Unmarshal([]byte(trimmed), &obj) == nil
}
