package shared

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestContentJSONRoundTrip pins the message content array wire format: plain
// text is a bare JSON string and cards are typed objects (PRD 4.4).
func TestContentJSONRoundTrip(t *testing.T) {
	want := Content{
		TextPart("看图"),
		LinkPart("https://example.com"),
		ImagePart(ImageContent{ID: "img_1", URL: "/api/v1/images/img_1", SHA256: "abc", Size: 3, ContentType: "image/png"}),
		RequestPart(RequestContent{Kind: RequestKindHandback, URL: "https://example.com/t/1", Body: "做完了，请确认"}),
		DecisionPart(DecisionContent{Request: "msg_31", Approve: true}),
		DecisionPart(DecisionContent{Request: "msg_32", Approve: false}),
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil {
		t.Fatalf("unmarshal raw elements: %v", err)
	}
	if len(elems) != len(want) {
		t.Fatalf("marshaled %d elements, want %d: %s", len(elems), len(want), raw)
	}
	if string(elems[0]) != `"看图"` {
		t.Fatalf("text element = %s, want bare JSON string %s", elems[0], `"看图"`)
	}
	if string(elems[1]) != `{"type":"link","url":"https://example.com"}` {
		t.Fatalf("link element = %s", elems[1])
	}
	if kept := string(elems[5]); kept != `{"type":"decision","approve":false,"request":"msg_32"}` &&
		kept != `{"approve":false,"request":"msg_32","type":"decision"}` {
		t.Fatalf("approve=false decision must keep approve: %s", kept)
	}

	var got Content
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
}

// TestContentJSONRejectsInvalidParts rejects elements that are neither a
// string nor a supported typed object.
func TestContentJSONRejectsInvalidParts(t *testing.T) {
	for _, raw := range []string{
		`[123]`,
		`[null]`,
		`[true]`,
		`[{"type":"unknown"}]`,
		`[{"url":"https://example.com"}]`,
		`["ok", {"type":""}]`,
		`{"text":"not an array"}`,
	} {
		var c Content
		if err := json.Unmarshal([]byte(raw), &c); err == nil {
			t.Fatalf("Unmarshal(%s) accepted invalid content: %#v", raw, c)
		}
	}
}

func TestContentHelpers(t *testing.T) {
	text := Content{TextPart("你好"), TextPart("，世界")}
	if got := text.PlainText(); got != "你好，世界" {
		t.Fatalf("PlainText = %q", got)
	}
	if !text.HasText() || text.HasObject() {
		t.Fatalf("text-only helpers: HasText=%v HasObject=%v", text.HasText(), text.HasObject())
	}
	if got := text.TextBytes(); got != len("你好，世界") {
		t.Fatalf("TextBytes = %d, want %d", got, len("你好，世界"))
	}

	objects := Content{TextPart("   "), LinkPart("https://example.com")}
	if objects.HasText() {
		t.Fatalf("blank text must not count as HasText")
	}
	if !objects.HasObject() {
		t.Fatalf("object part must report HasObject")
	}
	if got := objects.PlainText(); got != "   " {
		t.Fatalf("PlainText joined text segments = %q", got)
	}
	if got := (Content{TextPart("hi"), LinkPart("https://example.com")}).TextBytes(); got != 2 {
		t.Fatalf("TextBytes ignores object parts, got %d", got)
	}
}

// TestMessageJSONUsesContentNotText pins the message wire shape: content is
// always an array and there is no text field.
func TestMessageJSONUsesContentNotText(t *testing.T) {
	raw, err := json.Marshal(Message{ID: "msg_1", Content: Content{TextPart("你好")}})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("decode message JSON: %v", err)
	}
	if _, has := fields["text"]; has {
		t.Fatalf("message JSON must not carry text: %s", raw)
	}
	if string(fields["content"]) != `["你好"]` {
		t.Fatalf("message content = %s, want [\"你好\"]", fields["content"])
	}

	raw, err = json.Marshal(Message{ID: "msg_2"})
	if err != nil {
		t.Fatalf("Marshal empty: %v", err)
	}
	fields = nil
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("decode empty message JSON: %v", err)
	}
	if string(fields["content"]) != `[]` {
		t.Fatalf("empty message content = %s, want []", fields["content"])
	}
}

func TestBossMessageInputContentDecode(t *testing.T) {
	var in BossMessageInput
	if err := json.Unmarshal([]byte(`{"content":["看图",{"type":"link","url":"https://example.com"}]}`), &in); err != nil {
		t.Fatalf("decode BossMessageInput: %v", err)
	}
	want := Content{TextPart("看图"), LinkPart("https://example.com")}
	if !reflect.DeepEqual(in.Content, want) {
		t.Fatalf("BossMessageInput.Content = %#v, want %#v", in.Content, want)
	}
}
