package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func roomSayContentText(t *testing.T, msg map[string]any) string {
	t.Helper()
	raw, ok := msg["content"].([]any)
	if !ok || len(raw) == 0 {
		t.Fatalf("message content = %#v, want a non-empty array", msg["content"])
	}
	var b strings.Builder
	for _, item := range raw {
		if s, ok := item.(string); ok {
			b.WriteString(s)
		}
	}
	return b.String()
}

// TestRoomSayTolerantShorthands covers #87 T3: the common room_say slips are
// accepted (content string, message text field, nested request fields, single
// string mentions, single message object/string) while the parsed message keeps
// the documented shape.
func TestRoomSayTolerantShorthands(t *testing.T) {
	e, leader, _, office, niumaIDs := newOfficeWithNiuma(t, "阿牛")

	t.Run("messages[].content as a string", func(t *testing.T) {
		out, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"messages": []map[string]any{{"content": "字符串内容"}},
		})
		if toolErr != nil {
			t.Fatalf("content string message: %v", toolErr)
		}
		if got := roomSayContentText(t, officeSentMessages(t, out)[0]); got != "字符串内容" {
			t.Fatalf("content text = %q, want 字符串内容", got)
		}
	})

	t.Run("shorthand content as a string", func(t *testing.T) {
		out, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId":  office,
			"content": "shorthand 字符串",
		})
		if toolErr != nil {
			t.Fatalf("shorthand content string: %v", toolErr)
		}
		if got := roomSayContentText(t, officeSentMessages(t, out)[0]); got != "shorthand 字符串" {
			t.Fatalf("shorthand content text = %q, want shorthand 字符串", got)
		}
	})

	t.Run("message text field fills content", func(t *testing.T) {
		out, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"messages": []map[string]any{{"text": "text 字段"}},
		})
		if toolErr != nil {
			t.Fatalf("message text field: %v", toolErr)
		}
		if got := roomSayContentText(t, officeSentMessages(t, out)[0]); got != "text 字段" {
			t.Fatalf("content text = %q, want text 字段", got)
		}
	})

	t.Run("mentions as one string", func(t *testing.T) {
		out, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"mentions": niumaIDs[0],
			"messages": []map[string]any{{"content": []any{"hi"}}},
		})
		if toolErr != nil {
			t.Fatalf("mentions string: %v", toolErr)
		}
		mentions, _ := officeSentMessages(t, out)[0]["mentions"].([]any)
		if len(mentions) != 1 || mentions[0] != niumaIDs[0] {
			t.Fatalf("mentions = %#v, want [%s]", mentions, niumaIDs[0])
		}
	})

	t.Run("messages as a single object, a single string or an array of strings", func(t *testing.T) {
		out, toolErr := e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"messages": map[string]any{"content": []any{"single object"}},
		})
		if toolErr != nil {
			t.Fatalf("messages single object: %v", toolErr)
		}
		if got := roomSayContentText(t, officeSentMessages(t, out)[0]); got != "single object" {
			t.Fatalf("single object text = %q, want single object", got)
		}
		out, toolErr = e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"messages": "single string",
		})
		if toolErr != nil {
			t.Fatalf("messages single string: %v", toolErr)
		}
		if got := roomSayContentText(t, officeSentMessages(t, out)[0]); got != "single string" {
			t.Fatalf("single string text = %q, want single string", got)
		}
		out, toolErr = e.callTool(leader, "room_say", map[string]any{
			"roomId":   office,
			"messages": []any{"array one", "array two"},
		})
		if toolErr != nil {
			t.Fatalf("messages array of strings: %v", toolErr)
		}
		sent := officeSentMessages(t, out)
		if len(sent) != 2 || roomSayContentText(t, sent[0]) != "array one" || roomSayContentText(t, sent[1]) != "array two" {
			t.Fatalf("array of strings messages = %v, want array one + array two", sent)
		}
	})
}

// TestParseRoomSayNestedCardFlatten checks the nested request/decision card
// form is flattened to the documented top-level fields at parse time.
func TestParseRoomSayNestedCardFlatten(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		typ  string
	}{
		{
			name: "request nested under request",
			raw:  `{"roomId":"r1","messages":[{"content":[{"type":"request","kind":"handback","request":{"taskId":"task_1","body":"请确认"}}]}]}`,
			typ:  shared.ContentTypeRequest,
		},
		{
			name: "request kind only inside nested object",
			raw:  `{"roomId":"r1","messages":[{"content":[{"type":"request","request":{"kind":"handback","taskId":"task_1","body":"请确认"}}]}]}`,
			typ:  shared.ContentTypeRequest,
		},
		{
			name: "decision nested under decision",
			raw:  `{"roomId":"r1","messages":[{"content":[{"type":"decision","decision":{"request":"msg_1","approve":true}}]}]}`,
			typ:  shared.ContentTypeDecision,
		},
	}
	for _, tc := range cases {
		batch, derr := parseRoomSayArgs(json.RawMessage(tc.raw))
		if derr != nil {
			t.Fatalf("%s: parse = %v, want success", tc.name, derr)
		}
		if len(batch.Messages) != 1 || len(batch.Messages[0].Content) != 1 {
			t.Fatalf("%s: parsed messages = %+v, want one message with one part", tc.name, batch.Messages)
		}
		part := batch.Messages[0].Content[0]
		if part.Type != tc.typ {
			t.Fatalf("%s: part type = %q, want %q", tc.name, part.Type, tc.typ)
		}
		switch tc.typ {
		case shared.ContentTypeRequest:
			if part.Request == nil || part.Request.Kind != shared.RequestKindHandback ||
				part.Request.TaskID != "task_1" || part.Request.Body != "请确认" {
				t.Fatalf("%s: flattened request = %+v", tc.name, part.Request)
			}
		case shared.ContentTypeDecision:
			if part.Decision == nil || part.Decision.Request != "msg_1" || !part.Decision.Approve {
				t.Fatalf("%s: flattened decision = %+v", tc.name, part.Decision)
			}
		}
	}

	// Explicit top-level fields win over the nested object.
	batch, derr := parseRoomSayArgs(json.RawMessage(
		`{"roomId":"r1","messages":[{"content":[{"type":"request","kind":"proposal","request":{"kind":"handback","body":"b"}}]}]}`,
	))
	if derr != nil {
		t.Fatalf("outer precedence parse = %v", derr)
	}
	if got := batch.Messages[0].Content[0].Request; got == nil || got.Kind != shared.RequestKindProposal || got.Body != "b" {
		t.Fatalf("outer precedence request = %+v, want kind=proposal body=b", got)
	}
}

// TestRoomSayBadArgPointsAtFieldWithExample: BAD_ARG names the offending field
// (messages[i].content[k] etc.) and carries the correct content example, while
// unknown keys stay BAD_ARG.
func TestRoomSayBadArgPointsAtFieldWithExample(t *testing.T) {
	e, leader, _, office, _ := newOfficeWithNiuma(t, "阿牛")

	cases := []struct {
		name      string
		args      map[string]any
		field     string
		example   string
		wantExtra string
	}{
		{
			name:    "content not an array",
			args:    map[string]any{"roomId": office, "messages": []map[string]any{{"content": 42}}},
			field:   "messages[0].content",
			example: `["文字"]`,
		},
		{
			name:    "content element not a string or card",
			args:    map[string]any{"roomId": office, "messages": []map[string]any{{"content": []any{1}}}},
			field:   "messages[0].content[0]",
			example: `["文字"]`,
		},
		{
			name:      "unknown card type",
			args:      map[string]any{"roomId": office, "messages": []map[string]any{{"content": []any{map[string]any{"type": "bogus"}}}}},
			field:     "messages[0].content[0]",
			example:   `["文字"]`,
			wantExtra: "image|link|request|decision",
		},
		{
			name:    "kind not a string",
			args:    map[string]any{"roomId": office, "messages": []map[string]any{{"kind": 5, "content": []any{"x"}}}},
			field:   "messages[0].kind",
			example: `"text"`,
		},
		{
			name:    "messages not an array",
			args:    map[string]any{"roomId": office, "messages": 42},
			field:   "messages",
			example: `[{"content":["文字"]}]`,
		},
		{
			name:      "nested request not an object",
			args:      map[string]any{"roomId": office, "messages": []map[string]any{{"content": []any{map[string]any{"type": "request", "request": "oops"}}}}},
			field:     "messages[0].content[0].request",
			example:   `["文字"]`,
			wantExtra: "must be an object",
		},
	}
	for _, tc := range cases {
		_, toolErr := e.callTool(leader, "room_say", tc.args)
		if toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", tc.name, toolErr)
		}
		if !strings.Contains(toolErr.Message, tc.field) {
			t.Fatalf("%s: message %q missing field %q", tc.name, toolErr.Message, tc.field)
		}
		if !strings.Contains(toolErr.Message, tc.example) && !strings.Contains(toolErr.Hint, tc.example) {
			t.Fatalf("%s: message/hint missing example %q: message=%q hint=%q", tc.name, tc.example, toolErr.Message, toolErr.Hint)
		}
		if tc.wantExtra != "" && !strings.Contains(toolErr.Message+toolErr.Hint, tc.wantExtra) {
			t.Fatalf("%s: message/hint missing %q: message=%q hint=%q", tc.name, tc.wantExtra, toolErr.Message, toolErr.Hint)
		}
		for _, leak := range []string{"Go struct", "Go value", "shared.", "Go value"} {
			if strings.Contains(toolErr.Message, leak) || strings.Contains(toolErr.Hint, leak) {
				t.Fatalf("%s: error leaks Go type %q: message=%q hint=%q", tc.name, leak, toolErr.Message, toolErr.Hint)
			}
		}
	}

	// Unknown keys stay BAD_ARG (strict decode not weakened).
	_, toolErr := e.callTool(leader, "room_say", map[string]any{
		"roomId":   office,
		"messages": []map[string]any{{"content": []any{"x"}, "bogus": true}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg ||
		!strings.Contains(toolErr.Message, "unknown argument") || !strings.Contains(toolErr.Message, "bogus") {
		t.Fatalf("unknown message key = %v, want BAD_ARG naming bogus", toolErr)
	}
	_, toolErr = e.callTool(leader, "room_say", map[string]any{
		"roomId":   office,
		"bogusTop": true,
		"messages": []map[string]any{{"content": []any{"x"}}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "unknown argument") {
		t.Fatalf("unknown top-level key = %v, want BAD_ARG", toolErr)
	}
}
