package hub

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// TestT4MCPRoomSayOverlapErrorIncludesDetails asserts the actual MCP wire
// error shape for an overlapped room_say: existing {code,message,hint} fields
// stay compatible and details.messages carries the blocking new message.
func TestT4MCPRoomSayOverlapErrorIncludesDetails(t *testing.T) {
	env := newTestEnv(t)
	_, mcpToken, roomID := env.createLeader("周", "dsh", "")
	createdAt := time.Now().UTC().Format(time.RFC3339)
	msg := shared.Message{
		ID: "msg_hub_t4_blocker", RoomID: roomID, Seq: 1,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
		Content: shared.TextContent("new sentence"), Kind: shared.MessageText,
		Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: createdAt,
	}
	if err := env.store.InsertMessage(context.Background(), msg); err != nil {
		t.Fatalf("insert unread boss message: %v", err)
	}

	_, errPayload := env.toolData(mcpToken, "room_say", map[string]any{
		"roomId": roomID, "clientRequestId": "hub-t4-overlap",
		"messages": []map[string]any{{"kind": "text", "content": []any{"blocked reply"}}},
	})
	if errPayload == nil {
		t.Fatalf("overlapped room_say succeeded, want NOT_CAUGHT_UP error payload")
	}
	if errPayload["code"] != shared.CodeNotCaughtUp {
		t.Fatalf("MCP error code = %v, want %s (payload=%v)", errPayload["code"], shared.CodeNotCaughtUp, errPayload)
	}
	if msgText, _ := errPayload["message"].(string); msgText == "" {
		t.Fatalf("MCP error missing message: %v", errPayload)
	}
	if hint, _ := errPayload["hint"].(string); hint == "" {
		t.Fatalf("MCP error missing hint: %v", errPayload)
	}
	details, ok := errPayload["details"].(map[string]any)
	if !ok {
		t.Fatalf("MCP error missing details object: %v", errPayload)
	}
	rawMsgs, ok := details["messages"].([]any)
	if !ok || len(rawMsgs) != 1 {
		t.Fatalf("details.messages = %#v, want 1 blocking message", details["messages"])
	}
	got, ok := rawMsgs[0].(map[string]any)
	if !ok {
		t.Fatalf("details.messages[0] not object: %#v", rawMsgs[0])
	}
	want := map[string]any{
		"id": msg.ID, "seq": float64(1), "roomId": roomID, "threadRootId": "",
		"authorId": shared.BossMemberID, "authorName": "Boss", "authorRole": shared.RoleBoss,
		"createdAt": createdAt, "text": "new sentence",
	}
	if len(got) != len(want) {
		t.Fatalf("details.messages[0] = %v, want exactly keys %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("details.messages[0].%s = %#v, want %#v (all=%v)", k, got[k], v, got)
		}
	}
}
