package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// toolContractSchema is the subset of a tool input schema the conformance tests
// inspect. All tools in the registry must declare a closed object schema.
type toolContractSchema struct {
	Type                 string                            `json:"type"`
	Properties           map[string]toolContractSchemaProp `json:"properties"`
	Required             []string                          `json:"required"`
	AdditionalProperties *bool                             `json:"additionalProperties"`
}

type toolContractSchemaProp struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum"`
	Minimum     *float64 `json:"minimum"`
	Maximum     *float64 `json:"maximum"`
}

func parseToolContractSchema(t *testing.T, tool string) toolContractSchema {
	t.Helper()
	def, ok := toolRegistry[tool]
	if !ok {
		t.Fatalf("tool %s is not registered", tool)
	}
	var schema toolContractSchema
	if err := json.Unmarshal(def.spec.InputSchema, &schema); err != nil {
		t.Fatalf("%s schema is not valid JSON: %v", tool, err)
	}
	return schema
}

// AG-15: every tool schema is a closed JSON object, and every required field is
// actually declared in properties.
func TestAllToolSchemasAreClosedObjects(t *testing.T) {
	if len(toolRegistry) == 0 {
		t.Fatalf("tool registry is empty")
	}
	for name, def := range toolRegistry {
		if def.spec.Name != name {
			t.Fatalf("tool %s spec name = %q", name, def.spec.Name)
		}
		if strings.TrimSpace(def.spec.Description) == "" {
			t.Fatalf("tool %s has empty description", name)
		}
		var raw map[string]any
		if err := json.Unmarshal(def.spec.InputSchema, &raw); err != nil {
			t.Fatalf("tool %s input schema is not JSON: %v", name, err)
		}
		schema := parseToolContractSchema(t, name)
		if schema.Type != "object" {
			t.Fatalf("tool %s schema type = %q, want object", name, schema.Type)
		}
		if name == "settings_update" {
			// settings_update is a dynamic settings merge-patch (the accepted
			// keys are validated by the settings patcher, not a closed schema).
			if schema.AdditionalProperties == nil || !*schema.AdditionalProperties {
				t.Fatalf("settings_update schema must keep additionalProperties:true: %s", def.spec.InputSchema)
			}
		} else if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Fatalf("tool %s schema must set additionalProperties:false: %s", name, def.spec.InputSchema)
		}
		if schema.Properties == nil {
			t.Fatalf("tool %s schema must declare properties: %s", name, def.spec.InputSchema)
		}
		for _, req := range schema.Required {
			if _, ok := schema.Properties[req]; !ok {
				t.Fatalf("tool %s schema requires undeclared property %q", name, req)
			}
		}
		for prop, p := range schema.Properties {
			if p.Type == "" {
				t.Fatalf("tool %s property %q has no type: %s", name, prop, def.spec.InputSchema)
			}
		}
	}
}

// AG-15: worker_spawn.prompt is optional in the handler (empty prompt falls
// back to the built-in niuma-default persona), so the schema must not require
// it and must say so; the handler must actually accept a prompt-less spawn.
func TestWorkerSpawnPromptSchemaMatchesHandler(t *testing.T) {
	schema := parseToolContractSchema(t, "worker_spawn")
	for _, req := range schema.Required {
		if req == "prompt" {
			t.Fatalf("worker_spawn schema still requires prompt: %s", toolRegistry["worker_spawn"].spec.InputSchema)
		}
	}
	promptProp, ok := schema.Properties["prompt"]
	if !ok {
		t.Fatalf("worker_spawn schema missing prompt property")
	}
	if !strings.Contains(promptProp.Description, "可选") && !strings.Contains(promptProp.Description, "缺省") {
		t.Fatalf("worker_spawn prompt description = %q, want optional/fallback wording", promptProp.Description)
	}
	for _, req := range parseToolContractSchema(t, "agent_create").Required {
		if req == "prompt" {
			t.Fatalf("agent_create schema requires prompt, inconsistent with worker_spawn/agent_create(niuma)")
		}
	}

	env := newM7Env(t)
	leaderID, _ := env.createLeader("Leader NoPrompt")
	out, serr := env.callTool(leaderID, "worker_spawn", map[string]any{"name": "No Prompt Worker"})
	if serr != nil {
		t.Fatalf("worker_spawn without prompt: %v", serr)
	}
	agentMap, _ := out["agent"].(map[string]any)
	niumaID, _ := agentMap["id"].(string)
	if niumaID == "" {
		t.Fatalf("worker_spawn without prompt returned no agent id: %v", out)
	}
	cfgRaw, err := env.store.GetAgentConfig(env.ctx, niumaID)
	if err != nil {
		t.Fatalf("read spawned config: %v", err)
	}
	cfg := decodeConfigObject(t, cfgRaw)
	if p, _ := cfg["prompt"].(string); strings.TrimSpace(p) != "" {
		t.Fatalf("prompt-less worker_spawn stored prompt %q", p)
	}
}

type toolContractCase struct {
	tool  string
	actor string // "leader", "niuma", "cos"
	// base carries a decode-valid argument object (all required fields present
	// when required behavior is checked; values may fail later business
	// validation on purpose so probes do not mutate state).
	base map[string]any
}

func contractActor(env *m7Env, kind, leaderID, niumaID, cosID string) string {
	switch kind {
	case "leader":
		return leaderID
	case "niuma":
		return niumaID
	case "cos":
		return cosID
	}
	panic("unknown actor kind " + kind)
}

func contractProbeValue(prop toolContractSchemaProp) any {
	if len(prop.Enum) > 0 {
		return prop.Enum[0]
	}
	switch prop.Type {
	case "string":
		return "probe"
	case "boolean":
		return true
	case "integer", "number":
		return 1
	case "array":
		return []any{}
	case "object":
		return map[string]any{}
	default:
		return "probe"
	}
}

func contractIsUnknownArgError(err *shared.Error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Message)
	return strings.Contains(msg, "unknown argument") || strings.Contains(msg, "unknown config field") ||
		strings.Contains(msg, "unknown permissions field")
}

// AG-15: schema property ↔ handler conformance for the core tool families
// (room/messaging, worker/agent management, workspace work):
//   - every schema-declared property is accepted by the handler decoder (never
//     rejected as an unknown argument);
//   - unknown top-level fields are rejected with BAD_ARG (strict decoding);
//   - every schema-required field is actually required by the handler.
func TestCoreToolSchemaHandlerConformance(t *testing.T) {
	cases := []toolContractCase{
		// Room / messaging
		{tool: "whoami", actor: "leader", base: map[string]any{}},
		{tool: "room_read", actor: "leader", base: map[string]any{}},
		{tool: "room_say", actor: "leader", base: map[string]any{
			"messages": []map[string]any{{"content": []any{"hi"}}},
		}},
		{tool: "no_reply", actor: "leader", base: map[string]any{}},
		{tool: "notice_list", actor: "leader", base: map[string]any{}},
		{tool: "room_members", actor: "leader", base: map[string]any{}},
		{tool: "room_enter", actor: "leader", base: map[string]any{"roomId": "probe"}},

		// Worker management (leader)
		{tool: "worker_spawn", actor: "leader", base: map[string]any{"runtime": "bogus"}},
		{tool: "worker_list", actor: "leader", base: map[string]any{}},
		{tool: "worker_stop", actor: "leader", base: map[string]any{"agentId": "niuma"}},
		{tool: "worker_config", actor: "leader", base: map[string]any{"agentId": "niuma"}},
		{tool: "worker_start", actor: "leader", base: map[string]any{"agentId": "niuma"}},
		{tool: "worker_restart", actor: "leader", base: map[string]any{"agentId": "niuma"}},
		{tool: "worker_continue", actor: "leader", base: map[string]any{"agentId": "niuma"}},
		{tool: "worker_reset_session", actor: "leader", base: map[string]any{"agentId": "niuma"}},
		{tool: "worker_archive", actor: "leader", base: map[string]any{"agentId": "niuma"}},

		// Agent management (cos)
		{tool: "agent_list", actor: "cos", base: map[string]any{}},
		{tool: "agent_get", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "agent_create", actor: "cos", base: map[string]any{"runtime": "bogus"}},
		{tool: "agent_update", actor: "cos", base: map[string]any{"agentId": "niuma"}},
		{tool: "agent_start", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "agent_stop", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "agent_delete", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "agent_restart", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "agent_continue", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "agent_reset_session", actor: "cos", base: map[string]any{"agentId": "leader"}},
		{tool: "delivery_requeue", actor: "cos", base: map[string]any{"deliveryId": "probe"}},

		// Work hierarchy
		{tool: "project_create", actor: "cos", base: map[string]any{"name": ""}},
		{tool: "project_read", actor: "leader", base: map[string]any{"projectId": "probe"}},
		{tool: "project_update", actor: "cos", base: map[string]any{"projectId": "probe"}},
		{tool: "project_list", actor: "leader", base: map[string]any{}},
		{tool: "work_overview", actor: "cos", base: map[string]any{}},
		{tool: "playbook_read", actor: "leader", base: map[string]any{"projectId": "probe"}},
		{tool: "playbook_update", actor: "cos", base: map[string]any{"projectId": "probe", "content": "x"}},
		{tool: "issue_create", actor: "cos", base: map[string]any{"projectId": "probe", "title": "t"}},
		{tool: "issue_list", actor: "leader", base: map[string]any{}},
		{tool: "issue_read", actor: "leader", base: map[string]any{"issueId": "probe"}},
		{tool: "issue_update", actor: "cos", base: map[string]any{"issueId": "probe"}},
		{tool: "issue_owner", actor: "cos", base: map[string]any{"issueId": "probe", "action": "claim"}},
		{tool: "task_create", actor: "cos", base: map[string]any{"issueId": "probe", "title": "t"}},
		{tool: "task_read", actor: "leader", base: map[string]any{"taskId": "probe"}},
		{tool: "task_update", actor: "cos", base: map[string]any{"taskId": "probe"}},
		{tool: "task_list", actor: "leader", base: map[string]any{"issueId": "probe"}},
		{tool: "task_search", actor: "leader", base: map[string]any{}},
		{tool: "task_assign", actor: "cos", base: map[string]any{"taskId": "probe"}},
		{tool: "task_status", actor: "cos", base: map[string]any{"taskId": "probe", "status": "done"}},
		{tool: "task_note", actor: "cos", base: map[string]any{"taskId": "probe", "text": "x"}},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.tool, func(t *testing.T) {
			env := newM7Env(t)
			leaderID, _ := env.createLeader("Contract Leader")
			niumaID, _ := env.createNiuma(leaderID, "Contract Niuma")
			cosID, _ := env.seedCoS()
			actor := contractActor(env, tc.actor, leaderID, niumaID, cosID)

			base := cloneContractArgs(tc.base, leaderID, niumaID)
			schema := parseToolContractSchema(t, tc.tool)

			// 1. Unknown top-level fields are rejected with BAD_ARG.
			unknownArgs := cloneContractArgs(base, leaderID, niumaID)
			unknownArgs["__bogus_field__"] = true
			if _, serr := env.callTool(actor, tc.tool, unknownArgs); serr == nil {
				t.Fatalf("%s accepted unknown argument __bogus_field__ (schema additionalProperties:false)", tc.tool)
			} else if serr.Code != shared.CodeBadArg || !contractIsUnknownArgError(serr) {
				t.Fatalf("%s unknown argument error = %s %q, want BAD_ARG unknown argument", tc.tool, serr.Code, serr.Message)
			}

			// 2. Every schema property is accepted by the handler decoder.
			for prop, propSchema := range schema.Properties {
				probeArgs := cloneContractArgs(base, leaderID, niumaID)
				probeArgs[prop] = contractProbeValue(propSchema)
				if _, serr := env.callTool(actor, tc.tool, probeArgs); contractIsUnknownArgError(serr) {
					t.Fatalf("%s schema declares property %q but handler rejected it as unknown: %s", tc.tool, prop, serr.Message)
				}
			}

			// 3. Every schema-required field is enforced by the handler.
			for _, req := range schema.Required {
				missingArgs := cloneContractArgs(base, leaderID, niumaID)
				delete(missingArgs, req)
				if _, serr := env.callTool(actor, tc.tool, missingArgs); serr == nil {
					t.Fatalf("%s accepted call missing schema-required field %q", tc.tool, req)
				}
			}
		})
	}
}

func cloneContractArgs(base map[string]any, leaderID, niumaID string) map[string]any {
	out := make(map[string]any, len(base))
	for k, v := range base {
		switch tv := v.(type) {
		case string:
			if tv == "leader" {
				out[k] = leaderID
				continue
			}
			if tv == "niuma" {
				out[k] = niumaID
				continue
			}
			out[k] = tv
		default:
			out[k] = v
		}
	}
	return out
}
