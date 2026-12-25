package hub

import (
	"net/http"
	"reflect"
	"testing"
)

// TestBossMessageContentJSONRoundTrip pins the Boss HTTP message JSON: the
// content array (text string + card object) round-trips through POST and GET,
// and the legacy text field is gone.
func TestBossMessageContentJSONRoundTrip(t *testing.T) {
	env := newTestEnv(t)
	_, _, roomID := env.createLeader("周", "dsh", "")

	want := []any{"看图", map[string]any{"type": "link", "url": "https://example.com"}}
	status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"content": want,
	})
	if status != http.StatusOK {
		t.Fatalf("post content status = %d body=%v", status, body)
	}
	msg := body["data"].(map[string]any)["message"].(map[string]any)
	if _, hasText := msg["text"]; hasText {
		t.Fatalf("POST message JSON must not carry text: %v", msg)
	}
	if !reflect.DeepEqual(msg["content"], want) {
		t.Fatalf("POST message content = %#v, want %#v", msg["content"], want)
	}

	status, page := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list messages status = %d body=%v", status, page)
	}
	msgs := page["data"].(map[string]any)["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %v, want 1", msgs)
	}
	listed := msgs[0].(map[string]any)
	if _, hasText := listed["text"]; hasText {
		t.Fatalf("GET message JSON must not carry text: %v", listed)
	}
	if !reflect.DeepEqual(listed["content"], want) {
		t.Fatalf("GET message content = %#v, want %#v", listed["content"], want)
	}
}
