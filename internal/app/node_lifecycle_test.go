package app

import (
	"context"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func nodeListItemByID(t *testing.T, result any, id string) map[string]any {
	t.Helper()
	out, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("node_list result = %T, want object", result)
	}
	nodes, _ := out["nodes"].([]any)
	for _, raw := range nodes {
		item, _ := raw.(map[string]any)
		if item["id"] == id {
			return item
		}
	}
	t.Fatalf("node %q missing from node_list: %v", id, nodes)
	return nil
}

// TestNodeLifecycleRecoveringProjectionAndNodeList pins #56 N3: a restarting
// node that reports lifecycle=recovering projects status=recovering (and
// node_list exposes it), then returns to online once it reports online.
func TestNodeLifecycleRecoveringProjectionAndNodeList(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "recover-node", `{"runtimes":[{"id":"codex"}]}`, nil)

	env.app.RecordNodeLifecycle(node.ID, shared.NodeLifecycleRecovering)
	got, err := env.app.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if got.Status != shared.NodeRecovering {
		t.Fatalf("node status = %q, want recovering", got.Status)
	}
	list, err := env.app.ListNodes(ctx)
	if err != nil || len(list) != 1 || list[0].Status != shared.NodeRecovering {
		t.Fatalf("ListNodes = %+v err=%v, want recovering", list, err)
	}
	result, toolErr := env.callTool("agent-lifecycle-test", "node_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("node_list: %+v", toolErr)
	}
	item := nodeListItemByID(t, result, node.ID)
	if item["online"] != false || item["status"] != shared.NodeRecovering {
		t.Fatalf("recovering node_list item = %v, want online=false status=recovering", item)
	}

	// A heartbeat reporting lifecycle=online recovers the projection.
	env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{Lifecycle: shared.NodeLifecycleOnline})
	got, err = env.app.GetNode(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNode after online heartbeat: %v", err)
	}
	if got.Status != shared.NodeOnline {
		t.Fatalf("node status after online heartbeat = %q, want online", got.Status)
	}
	result, toolErr = env.callTool("agent-lifecycle-test", "node_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("node_list after online: %+v", toolErr)
	}
	item = nodeListItemByID(t, result, node.ID)
	if item["online"] != true {
		t.Fatalf("online node_list item = %v, want online=true", item)
	}
	if _, has := item["status"]; has {
		t.Fatalf("online node_list item must not carry a status field: %v", item)
	}
}

// TestNodeLifecycleLegacyAndGapFallbacksUnchanged pins that an old node with no
// lifecycle field keeps the existing TTL projection (short gap → recently_lost)
// and that a disconnected recovering node still projects offline.
func TestNodeLifecycleLegacyAndGapFallbacksUnchanged(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()

	node := addTestNode(t, env, "old-node", `{}`, nil)
	env.app.nodeEvidenceMu.Lock()
	delete(env.app.nodeEvidence, node.ID)
	env.app.nodeEvidenceMu.Unlock()
	lost := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	if err := env.store.UpdateNodeHeartbeat(ctx, node.ID, "test", "linux", "amd64", `{}`, lost); err != nil {
		t.Fatalf("age node: %v", err)
	}
	got, err := env.app.GetNode(ctx, node.ID)
	if err != nil || got.Status != shared.NodeRecentlyLost {
		t.Fatalf("legacy short-gap status = %q err=%v, want recently_lost", got.Status, err)
	}
	result, toolErr := env.callTool("agent-lifecycle-test", "node_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("node_list: %+v", toolErr)
	}
	item := nodeListItemByID(t, result, node.ID)
	if item["online"] != false {
		t.Fatalf("legacy recent node_list online = %v, want false", item["online"])
	}
	if _, has := item["status"]; has {
		t.Fatalf("legacy node_list item must not carry a status field: %v", item)
	}

	// Transport truth wins: a disconnected recovering node is offline.
	recovering := addTestNode(t, env, "disc-node", `{}`, nil)
	env.app.RecordNodeLifecycle(recovering.ID, shared.NodeLifecycleRecovering)
	env.app.RecordNodeDisconnected(recovering.ID)
	got, err = env.app.GetNode(ctx, recovering.ID)
	if err != nil || got.Status != shared.NodeOffline {
		t.Fatalf("disconnected recovering node status = %q err=%v, want offline", got.Status, err)
	}
}
