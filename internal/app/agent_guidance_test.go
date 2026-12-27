package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestAgentFacingRequestCardGuidance pins the Agent-facing request/decision
// card contract on the tool surface. T3 (2026-12-27) showed Leaders and CoS
// only sending plain-text Final Rollups because neither the built-in guidance
// nor the room_say schema named the flat request/decision fields, leaving
// issues stuck at open.
func TestAgentFacingRequestCardGuidance(t *testing.T) {
	say := toolRegistry["room_say"].spec
	for _, want := range []string{
		`"kind":"handback"`, `"taskId"`, `"kind":"final_rollup"`, `"issueIds"`,
		`"kind":"proposal"`, `"type":"decision"`, `"request"`, `"approve"`,
		"issue_update", "accepted",
	} {
		if !strings.Contains(say.Description, want) {
			t.Fatalf("room_say description missing %q", want)
		}
	}
	var schema struct {
		Properties struct {
			Messages struct {
				Items struct {
					Properties struct {
						Content struct {
							Description string `json:"description"`
						} `json:"content"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"messages"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(say.InputSchema, &schema); err != nil {
		t.Fatalf("room_say schema is not valid JSON: %v", err)
	}
	contentDesc := schema.Properties.Messages.Items.Properties.Content.Description
	for _, want := range []string{`kind:"handback"`, `kind:"final_rollup"`, `kind:"proposal"`, `type:"decision"`, "issueIds", "approve"} {
		if !strings.Contains(contentDesc, want) {
			t.Fatalf("room_say content schema missing %q: %s", want, contentDesc)
		}
	}

	update := toolRegistry["issue_update"].spec.Description
	for _, want := range []string{"accepted", "final_rollup", "decision"} {
		if !strings.Contains(update, want) {
			t.Fatalf("issue_update description missing %q", want)
		}
	}
}

func TestAgentCreateSchemaNamesOpenCodeAndModelFormat(t *testing.T) {
	create := toolRegistry["agent_create"].spec
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(create.InputSchema, &schema); err != nil {
		t.Fatalf("agent_create schema is not valid JSON: %v", err)
	}
	if got := schema.Properties["runtime"].Description; !strings.Contains(got, "opencode") {
		t.Fatalf("agent_create runtime description = %q, want opencode listed", got)
	}
	if got := schema.Properties["model"].Description; !strings.Contains(got, "provider/model") {
		t.Fatalf("agent_create model description = %q, want provider/model format guidance", got)
	}
	if got := schema.Properties["provider"].Description; !strings.Contains(got, "provider") {
		t.Fatalf("agent_create provider description = %q, want provider guidance", got)
	}
}
