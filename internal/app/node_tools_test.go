package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestNodeListReportsOnlineOfflineAndRuntimeModels pins the node_list tool
// contract (PRD 4.4: 看有哪些机器和模型). The wire shape is:
//
//	{
//	  "nodes": [
//	    {
//	      "id": "node_abc",
//	      "name": "Mac",
//	      "online": true,
//	      "runtimes": [
//	        {"id": "claude", "models": ["sonnet","opus","haiku"], "modelsStatus": "ok"},
//	        {"id": "opencode", "models": ["opencode-go/hy4-flash"], "modelsStatus": "error",
//	         "modelsError": "opencode models failed (exit 3)"},
//	        {"id": "codex", "models": [], "modelsStatus": "unsupported"}
//	      ]
//	    }
//	  ]
//	}
func TestNodeListReportsOnlineOfflineAndRuntimeModels(t *testing.T) {
	env := newNodeModeEnv(t)

	onlineCaps := `{"runtimes":[` +
		`{"id":"claude","version":"2.1.0","models":["sonnet","opus","haiku"],"modelsSource":"catalog","modelsStatus":"ok"},` +
		`{"id":"opencode","version":"0.2.0","models":["opencode-go/hy4-flash"],"modelsSource":"probe","modelsStatus":"error","modelsError":"opencode models failed (exit 3)"},` +
		`{"id":"codex","version":"1.0.0","modelsSource":"none","modelsStatus":"unsupported"}` +
		`],"modelsRefresh":true}`
	online := addTestNode(t, env, "macbook", onlineCaps, nil)

	// Legacy node: runtime entries carry no model fields at all; joined but
	// never connected, so it is offline.
	ctx := context.Background()
	rawJoin, _, err := env.app.IssueNodeJoinToken(ctx)
	if err != nil {
		t.Fatalf("issue join token: %v", err)
	}
	offlineJoined, err := env.app.JoinNode(ctx, shared.NodeJoinInput{
		Token: rawJoin, Name: "old-linux", Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"claude","version":"1.0.0"}]}`),
	})
	if err != nil {
		t.Fatalf("join legacy node: %v", err)
	}
	offline := offlineJoined.Node

	// Old node with no capability payload at all: empty runtime list, no error.
	bare := addTestNode(t, env, "bare-node", `{}`, nil)

	// Registered in the shared tool surface with the empty-object input schema.
	found := false
	for _, spec := range env.app.ToolSpecs() {
		if spec.Name != "node_list" {
			continue
		}
		found = true
		var schema map[string]any
		if err := json.Unmarshal(spec.InputSchema, &schema); err != nil || schema["type"] != "object" {
			t.Fatalf("node_list input schema = %s err=%v", spec.InputSchema, err)
		}
	}
	if !found {
		t.Fatal("node_list is not registered in ToolSpecs")
	}

	result, toolErr := env.callTool("agent-node-list-test", "node_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("node_list returned error: %+v", toolErr)
	}
	out, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("node_list result = %T %v, want object", result, result)
	}
	nodes, ok := out["nodes"].([]any)
	if !ok {
		t.Fatalf("node_list nodes = %T %v, want array", out["nodes"], out["nodes"])
	}
	if len(nodes) != 3 {
		t.Fatalf("node_list returned %d nodes, want 3: %v", len(nodes), nodes)
	}
	byID := map[string]any{}
	for _, raw := range nodes {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("node_list entry = %T %v, want object", raw, raw)
		}
		id, _ := item["id"].(string)
		byID[id] = item
	}

	wantOnline := map[string]any{
		"id":     online.ID,
		"name":   "macbook",
		"online": true,
		"runtimes": []any{
			map[string]any{"id": "claude", "models": []any{"sonnet", "opus", "haiku"}, "modelsStatus": "ok"},
			map[string]any{"id": "opencode", "models": []any{"opencode-go/hy4-flash"}, "modelsStatus": "error",
				"modelsError": "opencode models failed (exit 3)"},
			map[string]any{"id": "codex", "models": []any{}, "modelsStatus": "unsupported"},
		},
	}
	if got := byID[online.ID]; !reflect.DeepEqual(got, wantOnline) {
		t.Fatalf("online node entry = %#v, want %#v", got, wantOnline)
	}

	wantOffline := map[string]any{
		"id":     offline.ID,
		"name":   "old-linux",
		"online": false,
		"runtimes": []any{
			map[string]any{"id": "claude", "models": []any{}, "modelsStatus": "unknown"},
		},
	}
	if got := byID[offline.ID]; !reflect.DeepEqual(got, wantOffline) {
		t.Fatalf("offline legacy node entry = %#v, want %#v", got, wantOffline)
	}

	wantBare := map[string]any{
		"id":       bare.ID,
		"name":     "bare-node",
		"online":   true,
		"runtimes": []any{},
	}
	if got := byID[bare.ID]; !reflect.DeepEqual(got, wantBare) {
		t.Fatalf("bare node entry = %#v, want %#v", got, wantBare)
	}

	// Sanity: the result is ordinary JSON (no nil slices, no raw capabilities).
	if _, err := json.Marshal(result); err != nil {
		t.Fatalf("node_list result is not JSON-encodable: %v", err)
	}
}

// TestNodeListStaysInlineForRealisticModelCatalog proves node_list is not
// truncated by the generic 1KB / 100-line inline caps: three machines each
// with 25 OpenCode models exceed both limits but every node and model must
// reach the agent intact.
func TestNodeListStaysInlineForRealisticModelCatalog(t *testing.T) {
	env := newNodeModeEnv(t)
	const modelsPerNode = 25
	nodeIDs := make([]string, 0, 3)
	for n := 0; n < 3; n++ {
		models := make([]string, 0, modelsPerNode)
		for i := 0; i < modelsPerNode; i++ {
			models = append(models, fmt.Sprintf("opencode-go/model-%02d", i))
		}
		caps, err := json.Marshal(map[string]any{
			"runtimes": []any{
				map[string]any{"id": "opencode", "version": "0.2.0", "models": models,
					"modelsSource": "probe", "modelsStatus": "ok"},
				map[string]any{"id": "claude", "version": "2.1.0", "models": []string{"sonnet", "opus", "haiku"},
					"modelsSource": "catalog", "modelsStatus": "ok"},
			},
			"modelsRefresh": true,
		})
		if err != nil {
			t.Fatalf("marshal capabilities: %v", err)
		}
		node := addTestNode(t, env, fmt.Sprintf("machine-%d", n), string(caps), nil)
		nodeIDs = append(nodeIDs, node.ID)
	}

	result, toolErr := env.callTool("agent-node-list-big", "node_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("node_list returned error: %+v", toolErr)
	}
	out, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("node_list result = %T %v, want object", result, result)
	}
	if _, truncated := out["truncated"]; truncated {
		t.Fatalf("node_list was truncated instead of staying inline: %v", out)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal node_list result: %v", err)
	}
	if len(raw) <= maxInlineBytes {
		t.Fatalf("fixture = %d bytes, want > generic inline cap %d", len(raw), maxInlineBytes)
	}
	if lines := toolResultLines(result, raw); lines <= maxInlineLines {
		t.Fatalf("fixture pretty-prints to %d lines, want > generic cap %d", lines, maxInlineLines)
	}

	nodes, _ := out["nodes"].([]any)
	if len(nodes) != len(nodeIDs) {
		t.Fatalf("node_list returned %d nodes, want %d", len(nodes), len(nodeIDs))
	}
	byID := map[string]map[string]any{}
	for _, rawNode := range nodes {
		item, ok := rawNode.(map[string]any)
		if !ok {
			t.Fatalf("node entry = %T, want object", rawNode)
		}
		id, _ := item["id"].(string)
		byID[id] = item
	}
	for _, id := range nodeIDs {
		item, ok := byID[id]
		if !ok {
			t.Fatalf("node %s missing from node_list result: %v", id, out)
		}
		runtimes, _ := item["runtimes"].([]any)
		if len(runtimes) != 2 {
			t.Fatalf("node %s runtimes = %v, want 2", id, runtimes)
		}
		oc := runtimes[0].(map[string]any)
		models, _ := oc["models"].([]any)
		if len(models) != modelsPerNode {
			t.Fatalf("node %s opencode models = %d, want %d complete", id, len(models), modelsPerNode)
		}
		if models[0] != "opencode-go/model-00" || models[modelsPerNode-1] != fmt.Sprintf("opencode-go/model-%02d", modelsPerNode-1) {
			t.Fatalf("node %s opencode models first/last = %v/%v", id, models[0], models[modelsPerNode-1])
		}
	}
}

// TestNodeListExcludesRevokedNodes pins that revoked machines are not offered
// as placement/model choices even though they still carry old capabilities.
func TestNodeListExcludesRevokedNodes(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	active := addTestNode(t, env, "active-node", `{"runtimes":[{"id":"claude","models":["sonnet"],"modelsStatus":"ok"}]}`, nil)
	revoked := addTestNode(t, env, "revoked-node", `{"runtimes":[{"id":"claude","models":["opus"],"modelsStatus":"ok"}]}`, nil)
	if err := env.app.RevokeNode(ctx, revoked.ID); err != nil {
		t.Fatalf("revoke node: %v", err)
	}

	result, toolErr := env.callTool("agent-node-list-revoked", "node_list", map[string]any{})
	if toolErr != nil {
		t.Fatalf("node_list returned error: %+v", toolErr)
	}
	out := result.(map[string]any)
	nodes, _ := out["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("node_list returned %d nodes, want only the active node: %v", len(nodes), nodes)
	}
	if got := nodes[0].(map[string]any)["id"]; got != active.ID {
		t.Fatalf("node_list[0] = %v, want active node %s", got, active.ID)
	}
}
