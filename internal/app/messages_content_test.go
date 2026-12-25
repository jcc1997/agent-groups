package app

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestRoomSayContentArrayRoundTrip proves the room_say content array (text
// strings plus card objects) is accepted, stored, and read back intact.
func TestRoomSayContentArrayRoundTrip(t *testing.T) {
	env := newAppEnv(t)
	agentID, _, roomID := env.createLeader("周")

	data, toolErr := env.callToolFull(agentID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{{
			"kind": "text",
			"content": []any{
				"看图",
				map[string]any{"type": "link", "url": "https://example.com"},
				map[string]any{"type": "request", "kind": "handback", "body": "请确认"},
				map[string]any{"type": "decision", "request": "msg_31", "approve": true},
			},
		}},
	})
	if toolErr != nil {
		t.Fatalf("room_say content array: %v", toolErr)
	}
	rawMsg := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	if _, hasText := rawMsg["text"]; hasText {
		t.Fatalf("room_say message JSON must not carry text: %v", rawMsg)
	}
	rawContent, err := json.Marshal(rawMsg["content"])
	if err != nil {
		t.Fatalf("marshal response content: %v", err)
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(rawContent, &elems); err != nil {
		t.Fatalf("decode response content: %v", err)
	}
	if len(elems) != 4 || string(elems[0]) != `"看图"` {
		t.Fatalf("response content array = %s", rawContent)
	}

	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil {
		t.Fatalf("ListMessagesPage: %v", err)
	}
	if len(page.Messages) != 1 {
		t.Fatalf("stored messages = %d, want 1", len(page.Messages))
	}
	want := shared.Content{
		shared.TextPart("看图"),
		shared.LinkPart("https://example.com"),
		shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "请确认"}),
		shared.DecisionPart(shared.DecisionContent{Request: "msg_31", Approve: true}),
	}
	if !reflect.DeepEqual(page.Messages[0].Content, want) {
		t.Fatalf("stored content = %#v, want %#v", page.Messages[0].Content, want)
	}
	if got := page.Messages[0].Content.PlainText(); got != "看图" {
		t.Fatalf("stored content PlainText = %q, want 看图", got)
	}
}
