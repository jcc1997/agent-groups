package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// registerNodeTools registers the machine/model discovery surface (PRD 4.4).
// The tool table has no role filtering yet, so every agent sees node_list.
func registerNodeTools() {
	registerTool("node_list", "列出所有机器（Node）：id、名字、是否在线，以及每台机器上各 Runtime 的模型（models、modelsStatus、modelsError 如有）；节点重启/恢复中时带 status=recovering（此时 online=false，稍后自行恢复）。CoS 开工时用它挑机器、Runtime 和模型；没有能力信息的老节点返回空模型列表和 unknown 状态；已撤销的机器不列出。", `{
		"type":"object","properties":{},"additionalProperties":false}`, toolNodeList)
}

// nodeRuntimeModels is one runtime entry in node_list: the advertised model
// list and its discovery status/error. Models is always an array (possibly
// empty); ModelsStatus defaults to "unknown" for legacy nodes that never
// advertised model discovery fields.
type nodeRuntimeModels struct {
	ID           string   `json:"id"`
	Models       []string `json:"models"`
	ModelsStatus string   `json:"modelsStatus"`
	ModelsError  string   `json:"modelsError,omitempty"`
}

// nodeListItem is one machine in the node_list result.
type nodeListItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
	// Status is additive: set only while the node is in its transitional
	// recovering window; omitted for online/offline/legacy nodes so their
	// existing node_list output stays byte-identical.
	Status   string              `json:"status,omitempty"`
	Runtimes []nodeRuntimeModels `json:"runtimes"`
}

// nodeRuntimeModelsFromCaps extracts runtime model entries from a node's
// capabilities JSON. Missing/legacy/empty/unparseable capabilities degrade to
// an empty list instead of an error.
func nodeRuntimeModelsFromCaps(raw json.RawMessage) []nodeRuntimeModels {
	out := []nodeRuntimeModels{}
	if len(raw) == 0 {
		return out
	}
	var caps struct {
		Runtimes []struct {
			ID           string   `json:"id"`
			Models       []string `json:"models"`
			ModelsStatus string   `json:"modelsStatus"`
			ModelsError  string   `json:"modelsError"`
		} `json:"runtimes"`
	}
	if err := json.Unmarshal(raw, &caps); err != nil {
		return out
	}
	for _, rt := range caps.Runtimes {
		id := strings.TrimSpace(rt.ID)
		if id == "" {
			continue
		}
		entry := nodeRuntimeModels{
			ID:           id,
			Models:       append([]string{}, rt.Models...),
			ModelsStatus: strings.TrimSpace(rt.ModelsStatus),
			ModelsError:  strings.TrimSpace(rt.ModelsError),
		}
		if entry.ModelsStatus == "" {
			entry.ModelsStatus = "unknown"
		}
		out = append(out, entry)
	}
	return out
}

func toolNodeList(ctx context.Context, a *App, _ string, _ json.RawMessage) (any, error) {
	nodes, err := a.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]nodeListItem, 0, len(nodes))
	for _, node := range nodes {
		// Revoked machines are terminal (token invalid, agents stopped); they
		// must not be offered as placement/model choices.
		if node.RevokedAt != "" {
			continue
		}
		item := nodeListItem{
			ID:       node.ID,
			Name:     node.Name,
			Online:   node.Status == shared.NodeOnline,
			Runtimes: nodeRuntimeModelsFromCaps(node.Capabilities),
		}
		if node.Status == shared.NodeRecovering {
			item.Status = shared.NodeRecovering
		}
		items = append(items, item)
	}
	return map[string]any{"nodes": items}, nil
}
