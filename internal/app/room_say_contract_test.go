package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func roomSayMessageCount(t *testing.T, e *m7Env, roomID string) int {
	t.Helper()
	page, err := e.app.ListMessagesPage(e.ctx, roomID, "", 0, 100)
	if err != nil {
		t.Fatalf("list messages in %s: %v", roomID, err)
	}
	return len(page.Messages)
}

// AG-05: room_say must strictly decode its arguments. `room` (the room_read
// parameter name) and camelCase `replyTo` used to be silently ignored, landing
// messages in the current site room / main conversation; content type errors
// leaked Go type names.
func TestRoomSayStrictDecodeAndAliases(t *testing.T) {
	t.Run("room alias targets the named room, not the current site", func(t *testing.T) {
		e, leader, leaderRoom, office, _ := newOfficeWithNiuma(t, "阿牛")
		target := office
		if e.siteRoom(leader) == office {
			target = leaderRoom
		}
		out, terr := e.callTool(leader, "room_say", map[string]any{
			"room":     target,
			"messages": []map[string]any{{"content": []any{"to the named room"}}},
		})
		if terr != nil {
			t.Fatalf("room_say with room alias: %v", terr)
		}
		msg := officeSentMessages(t, out)[0]
		if msg["roomId"] != target {
			t.Fatalf("room_say room alias landed in %v, want %s", msg["roomId"], target)
		}
		if got := e.siteRoom(leader); got != target {
			t.Fatalf("leader site after room alias send = %s, want %s", got, target)
		}
	})

	t.Run("camelCase replyTo replies in the thread", func(t *testing.T) {
		e, leader, _, office, _ := newOfficeWithNiuma(t, "阿牛")
		root := sayInOffice(t, e, leader, office, "", nil, "root")
		out, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"replyTo":  messageID(t, root),
			"messages": []map[string]any{{"content": []any{"reply"}}},
		})
		if terr != nil {
			t.Fatalf("room_say replyTo alias: %v", terr)
		}
		reply := officeSentMessages(t, out)[0]
		if reply["threadRootId"] != messageID(t, root) {
			t.Fatalf("replyTo threadRootId = %v, want %s", reply["threadRootId"], messageID(t, root))
		}
	})

	t.Run("message-level replyTo alias replies in the thread", func(t *testing.T) {
		e, leader, _, office, _ := newOfficeWithNiuma(t, "阿牛")
		root := sayInOffice(t, e, leader, office, "", nil, "root")
		out, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId": office,
			"messages": []map[string]any{{
				"content": []any{"reply"},
				"replyTo": messageID(t, root),
			}},
		})
		if terr != nil {
			t.Fatalf("room_say message replyTo alias: %v", terr)
		}
		reply := officeSentMessages(t, out)[0]
		if reply["threadRootId"] != messageID(t, root) {
			t.Fatalf("message replyTo threadRootId = %v, want %s", reply["threadRootId"], messageID(t, root))
		}
	})

	t.Run("unknown top-level and message keys are BAD_ARG with hint and no message", func(t *testing.T) {
		e, leader, _, office, _ := newOfficeWithNiuma(t, "阿牛")
		before := roomSayMessageCount(t, e, office)
		_, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"text":     "legacy ignored field",
			"messages": []map[string]any{{"content": []any{"x"}}},
		})
		if terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("room_say unknown top-level arg: want BAD_ARG, got %v", terr)
		}
		if !strings.Contains(terr.Message, "unknown argument") || !strings.Contains(terr.Message, "text") {
			t.Fatalf("unknown top-level arg error = %q, want unknown argument naming text", terr.Message)
		}
		if !strings.Contains(terr.Hint, "messages") || !strings.Contains(terr.Hint, `["文字"]`) {
			t.Fatalf("unknown top-level arg hint = %q, want actionable shape example", terr.Hint)
		}

		_, terr = e.callTool(leader, "room_say", map[string]any{
			"roomId": office,
			"messages": []map[string]any{{
				"content": []any{"x"},
				"bogus":   true,
			}},
		})
		if terr == nil || terr.Code != shared.CodeBadArg || !strings.Contains(terr.Message, "unknown argument") {
			t.Fatalf("room_say unknown message key: want BAD_ARG unknown argument, got %v", terr)
		}
		if got := roomSayMessageCount(t, e, office); got != before {
			t.Fatalf("rejected room_say stored messages: %d -> %d", before, got)
		}
	})

	t.Run("content type errors give an actionable example without Go type names", func(t *testing.T) {
		e, leader, _, office, _ := newOfficeWithNiuma(t, "阿牛")
		cases := []struct {
			name    string
			content any
		}{
			{"string", "hello"},
			{"number", 42},
			{"object", map[string]any{"type": "text"}},
			{"element_number", []any{1}},
			{"unknown_card_type", []any{map[string]any{"type": "bogus"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, terr := e.callTool(leader, "room_say", map[string]any{
					"roomId":   office,
					"messages": []map[string]any{{"content": tc.content}},
				})
				if terr == nil || terr.Code != shared.CodeBadArg {
					t.Fatalf("content %s: want BAD_ARG, got %v", tc.name, terr)
				}
				for _, leak := range []string{"shared.", "Go value", "Go struct", "ContentPart", "[]shared"} {
					if strings.Contains(terr.Message, leak) || strings.Contains(terr.Hint, leak) {
						t.Fatalf("content %s error leaks Go type %q: message=%q hint=%q", tc.name, leak, terr.Message, terr.Hint)
					}
				}
				if !strings.Contains(terr.Message, `["文字"]`) {
					t.Fatalf("content %s error = %q, want actionable content example", tc.name, terr.Message)
				}
			})
		}
	})

	t.Run("single-message shorthand stays accepted", func(t *testing.T) {
		e, leader, _, office, _ := newOfficeWithNiuma(t, "阿牛")
		out, terr := e.callTool(leader, "room_say", map[string]any{
			"roomId":  office,
			"content": []any{"shorthand"},
		})
		if terr != nil {
			t.Fatalf("room_say shorthand: %v", terr)
		}
		msg := officeSentMessages(t, out)[0]
		if msg["roomId"] != office {
			t.Fatalf("shorthand message roomId = %v, want %s", msg["roomId"], office)
		}
	})
}
