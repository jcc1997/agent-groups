package app

import (
	"context"
	"encoding/json"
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
