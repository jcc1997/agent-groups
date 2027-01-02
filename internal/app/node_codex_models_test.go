package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestNodeListReportsCodexModels pins that a node-advertised codex model
// catalog (from the C1/C2 node probe) flows through node_list unchanged, while
// other runtimes and legacy/unsupported nodes keep their existing behavior.
func TestNodeListReportsCodexModels(t *testing.T) {
	env := newNodeModeEnv(t)

	codexOKCaps := `{"runtimes":[` +
		`{"id":"codex","version":"0.180.0","modelsSource":"probe","modelsStatus":"ok","models":["gpt-5-codex","gpt-5"]},` +
		`{"id":"claude","version":"2.1.0","modelsSource":"catalog","modelsStatus":"ok","models":["sonnet","opus","haiku"]}` +
		`],"modelsRefresh":true}`
	codexErrCaps := `{"runtimes":[` +
		`{"id":"codex","version":"0.180.0","modelsSource":"probe","modelsStatus":"error","modelsError":"codex debug models failed (exit 3); check ~/.codex config"}` +
		`],"modelsRefresh":true}`
	codexUnsupportedCaps := `{"runtimes":[{"id":"codex","version":"0.180.0","modelsSource":"none","modelsStatus":"unsupported"}]}`
	codexLegacyCaps := `{"runtimes":[{"id":"codex","version":"0.180.0"}]}`

	okNode := addTestNode(t, env, "codex-node", codexOKCaps, nil)
	errNode := addTestNode(t, env, "codex-err-node", codexErrCaps, nil)
	unsupportedNode := addTestNode(t, env, "codex-unsupported-node", codexUnsupportedCaps, nil)
	legacyNode := addTestNode(t, env, "codex-legacy-node", codexLegacyCaps, nil)

	result, toolErr := env.callTool("agent-codex-list-test", "node_list", map[string]any{})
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
	byID := map[string]any{}
	for _, raw := range nodes {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("node_list entry = %T %v, want object", raw, raw)
		}
		id, _ := item["id"].(string)
		byID[id] = item
	}
	runtimeByID := func(nodeID, runtimeID string) map[string]any {
		item, ok := byID[nodeID].(map[string]any)
		if !ok {
			t.Fatalf("node %q missing from node_list: %v", nodeID, nodes)
		}
		rts, _ := item["runtimes"].([]any)
		for _, raw := range rts {
			rt, _ := raw.(map[string]any)
			if rt["id"] == runtimeID {
				return rt
			}
		}
		t.Fatalf("runtime %q missing on node %q: %v", runtimeID, nodeID, rts)
		return nil
	}

	// codex ok: models + status, no error.
	codex := runtimeByID(okNode.ID, "codex")
	if codex["modelsStatus"] != "ok" {
		t.Fatalf("codex modelsStatus = %v, want ok", codex["modelsStatus"])
	}
	wantModels := []any{"gpt-5-codex", "gpt-5"}
	if !reflect.DeepEqual(codex["models"], wantModels) {
		t.Fatalf("codex models = %#v, want %#v", codex["models"], wantModels)
	}
	if _, has := codex["modelsError"]; has {
		t.Fatalf("codex ok entry unexpectedly has modelsError: %#v", codex)
	}
	// Other runtimes unchanged.
	claude := runtimeByID(okNode.ID, "claude")
	if claude["modelsStatus"] != "ok" || !reflect.DeepEqual(claude["models"], []any{"sonnet", "opus", "haiku"}) {
		t.Fatalf("claude entry changed: %#v", claude)
	}

	// codex error: status error + modelsError carried, empty model list.
	codexErr := runtimeByID(errNode.ID, "codex")
	if codexErr["modelsStatus"] != "error" {
		t.Fatalf("codex error status = %v, want error", codexErr["modelsStatus"])
	}
	if got, _ := codexErr["modelsError"].(string); !strings.Contains(got, "codex debug models failed") {
		t.Fatalf("codex modelsError = %q, want failed message", got)
	}
	if !reflect.DeepEqual(codexErr["models"], []any{}) {
		t.Fatalf("codex error models = %#v, want empty array", codexErr["models"])
	}

	// Unsupported codex stays unsupported with an empty list.
	unsup := runtimeByID(unsupportedNode.ID, "codex")
	if unsup["modelsStatus"] != "unsupported" || !reflect.DeepEqual(unsup["models"], []any{}) {
		t.Fatalf("unsupported codex entry = %#v, want unsupported + empty models", unsup)
	}

	// Legacy codex (no model fields) degrades to unknown + empty list.
	legacy := runtimeByID(legacyNode.ID, "codex")
	if legacy["modelsStatus"] != "unknown" || !reflect.DeepEqual(legacy["models"], []any{}) {
		t.Fatalf("legacy codex entry = %#v, want unknown + empty models", legacy)
	}
}

// TestValidateNodeRuntimeModelCodex pins that codex is validated against the
// node-advertised model list: listed models pass, unlisted ones fail with
// RUNTIME_UNAVAILABLE + actionable hint, and legacy/unsupported nodes are not
// blocked.
func TestValidateNodeRuntimeModelCodex(t *testing.T) {
	nodeWith := func(name string, rts ...string) shared.Node {
		caps := `{"runtimes":[` + strings.Join(rts, ",") + `]}`
		return shared.Node{ID: "node_" + name, Name: name, Capabilities: json.RawMessage(caps)}
	}
	codexOK := `{"id":"codex","version":"0.180.0","modelsSource":"probe","modelsStatus":"ok","models":["gpt-5-codex","gpt-5"]}`
	codexUnsupported := `{"id":"codex","version":"0.180.0","modelsSource":"none","modelsStatus":"unsupported"}`
	codexError := `{"id":"codex","version":"0.180.0","modelsSource":"probe","modelsStatus":"error","modelsError":"codex debug models failed"}`
	codexErrorStale := `{"id":"codex","version":"0.180.0","modelsSource":"probe","modelsStatus":"error","models":["gpt-5-codex"],"modelsError":"codex debug models failed"}`
	codexLegacy := `{"id":"codex","version":"0.180.0"}`
	claudeOnly := `{"id":"claude","version":"2.1.0","modelsSource":"catalog","modelsStatus":"ok","models":["sonnet"]}`

	cases := []struct {
		name     string
		node     shared.Node
		runtime  string
		model    string
		wantErr  bool
		wantHint []string
	}{
		{"codex first model accepted", nodeWith("codex-ok", codexOK), "codex", "gpt-5-codex", false, nil},
		{"codex second model accepted", nodeWith("codex-ok", codexOK), "codex", "gpt-5", false, nil},
		{"codex empty model skips check", nodeWith("codex-ok", codexOK), "codex", "", false, nil},
		{"codex unlisted model rejected", nodeWith("codex-ok", codexOK), "codex", "gpt-4o", true, []string{"node_list", "refresh"}},
		{"legacy codex not blocked", nodeWith("codex-legacy", codexLegacy), "codex", "whatever-model", false, nil},
		{"unsupported codex not blocked", nodeWith("codex-unsupported", codexUnsupported), "codex", "whatever-model", false, nil},
		{"probe error codex not blocked", nodeWith("codex-error", codexError), "codex", "e2e-model-x", false, nil},
		{"probe error stale list not blocked", nodeWith("codex-error-stale", codexErrorStale), "codex", "e2e-model-x", false, nil},
		{"codex not advertised rejected", nodeWith("claude-only", claudeOnly), "codex", "gpt-5-codex", true, []string{"node_list"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateNodeRuntimeModel(tc.node, tc.runtime, tc.model)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("validateNodeRuntimeModel = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("validateNodeRuntimeModel = nil, want RUNTIME_UNAVAILABLE")
			}
			se, ok := shared.AsError(err)
			if !ok || se.Code != shared.CodeRuntimeUnavailable {
				t.Fatalf("error = %v, want RUNTIME_UNAVAILABLE", err)
			}
			for _, want := range tc.wantHint {
				if !strings.Contains(se.Hint, want) {
					t.Fatalf("hint = %q, want substring %q", se.Hint, want)
				}
			}
		})
	}
}
