package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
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
		"同一条消息", "issue_update", "accepted",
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
	for _, want := range []string{`kind:"handback"`, `kind:"final_rollup"`, `kind:"proposal"`, `type:"decision"`, "issueIds", "approve", "同一条消息"} {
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

// TestDocumentedRequestCardExamplesValidate pins that the exact flat card
// shapes documented in the common prompt and built-in skills parse and pass
// the real validation paths (a nested request object would fail here).
func TestDocumentedRequestCardExamplesValidate(t *testing.T) {
	requests := []struct {
		name    string
		role    string
		content string
		kind    string
	}{
		{"handback", shared.RoleNiuma, `[{"type":"request","kind":"handback","taskId":"task_1","body":"做完了"},"请确认"]`, shared.RequestKindHandback},
		{"final_rollup", shared.RoleLeader, `[{"type":"request","kind":"final_rollup","issueIds":["iss_1"],"body":"验收记录","url":"https://example.com"},"请验收"]`, shared.RequestKindFinalRollup},
		{"proposal", shared.RoleLeader, `[{"type":"request","kind":"proposal","title":"t","background":"b","desiredResult":"d","body":"b","projectId":"proj_1"}]`, shared.RequestKindProposal},
	}
	for _, tc := range requests {
		t.Run(tc.name, func(t *testing.T) {
			var content shared.Content
			if err := json.Unmarshal([]byte(tc.content), &content); err != nil {
				t.Fatalf("documented example does not parse: %v", err)
			}
			var part *shared.RequestContent
			for i := range content {
				if content[i].Type == shared.ContentTypeRequest {
					part = content[i].Request
				}
			}
			if part == nil {
				t.Fatalf("documented example has no request part: %s", tc.content)
			}
			if part.Kind != tc.kind {
				t.Fatalf("request kind = %q, want %q", part.Kind, tc.kind)
			}
			if serr := rooms.ValidateRequestPart(*part, tc.role); serr != nil {
				t.Fatalf("documented request rejected: %v", serr)
			}
		})
	}

	decisionCases := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"approve", `[{"type":"decision","request":"msg_1","approve":true},"可以"]`, false},
		{"reject_with_reason", `[{"type":"decision","request":"msg_1","approve":false},"差一条"]`, false},
		{"reject_without_reason", `[{"type":"decision","request":"msg_1","approve":false}]`, true},
	}
	for _, tc := range decisionCases {
		t.Run(tc.name, func(t *testing.T) {
			var content shared.Content
			if err := json.Unmarshal([]byte(tc.content), &content); err != nil {
				t.Fatalf("documented decision does not parse: %v", err)
			}
			serr := rooms.ValidateDecisionContent(content, "content", 0)
			if tc.wantErr && serr == nil {
				t.Fatalf("expected validation error, got nil")
			}
			if !tc.wantErr && serr != nil {
				t.Fatalf("documented decision rejected: %v", serr)
			}
		})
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
	if got := schema.Properties["model"].Description; !strings.Contains(got, "node_list") || !strings.Contains(got, "provider/model") {
		t.Fatalf("agent_create model description = %q, want node_list + provider/model guidance", got)
	}
	if got := schema.Properties["provider"].Description; !strings.Contains(got, "OpenCode") {
		t.Fatalf("agent_create provider description = %q, want OpenCode scope noted", got)
	}
}

func TestAgentRuntimeValidationNamesOpenCode(t *testing.T) {
	for _, in := range []shared.CreateAgentInput{{}, {Runtime: "bogus"}} {
		err := agents.ValidateCreate(in)
		if err == nil {
			t.Fatalf("ValidateCreate(%+v) succeeded, want error", in)
		}
		if !strings.Contains(err.Error(), "opencode") {
			t.Fatalf("ValidateCreate(%+v) error = %q, want opencode listed", in, err.Error())
		}
	}
}
