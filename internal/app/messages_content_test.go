package app

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestRoomSayContentArrayRoundTrip proves the room_say content array (text
// strings plus card objects) is accepted, stored, and read back intact for
// valid T5 request and decision content parts.
func TestRoomSayContentArrayRoundTrip(t *testing.T) {
	env := newAppEnv(t)
	registerRequestDecisionStubs(env.app)
	leaderID, _, _ := env.createLeader("周")
	niumaID, _, officeID := env.spawnWorker(leaderID, map[string]any{"name": "阿牛"})
	hatchProject := t5SeedRequestProject(t, context.Background(), env.store, "content roundtrip")
	hatchIssue := t5SeedRequestIssue(t, context.Background(), env.store, hatchProject.ID, leaderID, "content roundtrip issue")
	hatchTask := t5SeedRequestTask(t, context.Background(), env.store, hatchIssue.ID, niumaID, "content roundtrip task")

	requestContent := []any{
		"看图",
		map[string]any{"type": "link", "url": "https://example.com"},
		map[string]any{"type": "request", "kind": "handback", "body": "请确认", "taskId": hatchTask.ID},
	}
	data, toolErr := env.callToolFull(niumaID, "room_say", map[string]any{
		"roomId":   officeID,
		"messages": []map[string]any{{"kind": "text", "content": requestContent}},
	})
	if toolErr != nil {
		t.Fatalf("room_say request content array: %v", toolErr)
	}
	reqMsg := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	if _, hasText := reqMsg["text"]; hasText {
		t.Fatalf("room_say message JSON must not carry text: %v", reqMsg)
	}
	rawContent, err := json.Marshal(reqMsg["content"])
	if err != nil {
		t.Fatalf("marshal response content: %v", err)
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(rawContent, &elems); err != nil {
		t.Fatalf("decode response content: %v", err)
	}
	if len(elems) != 3 || string(elems[0]) != `"看图"` {
		t.Fatalf("response content array = %s", rawContent)
	}
	reqID := reqMsg["id"].(string)

	// Mark the request read for the Leader, then approve with another content
	// array carrying text, link and decision parts.
	if _, readErr := env.callTool(leaderID, "room_read", map[string]any{"roomId": officeID}); readErr != nil {
		t.Fatalf("leader room_read: %v", readErr)
	}
	decisionContent := []any{
		"批准",
		map[string]any{"type": "link", "url": "https://example.com/approved"},
		map[string]any{"type": "decision", "request": reqID, "approve": true},
	}
	data, toolErr = env.callToolFull(leaderID, "room_say", map[string]any{
		"roomId":   officeID,
		"messages": []map[string]any{{"kind": "text", "content": decisionContent}},
	})
	if toolErr != nil {
		t.Fatalf("room_say decision content array: %v", toolErr)
	}
	decMsg := data.(map[string]any)["messages"].([]any)[0].(map[string]any)
	if _, hasText := decMsg["text"]; hasText {
		t.Fatalf("room_say decision message JSON must not carry text: %v", decMsg)
	}
	rawContent, err = json.Marshal(decMsg["content"])
	if err != nil {
		t.Fatalf("marshal decision response content: %v", err)
	}
	elems = nil
	if err := json.Unmarshal(rawContent, &elems); err != nil {
		t.Fatalf("decode decision response content: %v", err)
	}
	if len(elems) != 3 || string(elems[0]) != `"批准"` {
		t.Fatalf("decision response content array = %s", rawContent)
	}

	page, err := env.app.ListMessagesPage(context.Background(), officeID, "", 0, 10)
	if err != nil {
		t.Fatalf("ListMessagesPage: %v", err)
	}
	if len(page.Messages) != 2 {
		t.Fatalf("stored messages = %d, want 2", len(page.Messages))
	}
	wantRequest := shared.Content{
		shared.TextPart("看图"),
		shared.LinkPart("https://example.com"),
		shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "请确认", TaskID: hatchTask.ID}),
	}
	if !reflect.DeepEqual(page.Messages[0].Content, wantRequest) {
		t.Fatalf("stored request content = %#v, want %#v", page.Messages[0].Content, wantRequest)
	}
	if got := page.Messages[0].Content.PlainText(); got != "看图" {
		t.Fatalf("stored request content PlainText = %q, want 看图", got)
	}
	wantDecision := shared.Content{
		shared.TextPart("批准"),
		shared.LinkPart("https://example.com/approved"),
		shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}),
	}
	if !reflect.DeepEqual(page.Messages[1].Content, wantDecision) {
		t.Fatalf("stored decision content = %#v, want %#v", page.Messages[1].Content, wantDecision)
	}
}
