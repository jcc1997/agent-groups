package hub

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func t7OpenSSE(t *testing.T, env *testEnv, path string, headers map[string]string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.server.URL+path, nil)
	if err != nil {
		cancel()
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open SSE %s: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE %s status = %d", path, resp.StatusCode)
	}
	return resp, bufio.NewReader(resp.Body), cancel
}

func t7ReadMarker(t *testing.T, br *bufio.Reader, timeout time.Duration, want string) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			return false
		}
		data, _ := ev["data"].(map[string]any)
		if data["marker"] == want {
			return true
		}
	}
	return false
}

func TestT7SSEFirstConnectSkipsReplayAndReconnectReplays(t *testing.T) {
	env := newTestEnv(t)
	oldID := env.app.Bus().Publish("system.notice", map[string]any{"marker": "old"})

	// First connection without Last-Event-ID/after: old events are not replayed.
	resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events", nil)
	if t7ReadMarker(t, br, 120*time.Millisecond, "old") {
		t.Fatalf("first SSE connection replayed an old event")
	}
	_ = resp.Body.Close()
	cancel()

	// Explicit after=0 is treated as a first connection too (the web SSE client
	// sends after=0 on initial connect).
	resp, br, cancel = t7OpenSSE(t, env, "/api/v1/events?after=0", nil)
	if t7ReadMarker(t, br, 120*time.Millisecond, "old") {
		t.Fatalf("after=0 SSE connection replayed an old event")
	}
	_ = resp.Body.Close()
	cancel()

	// Live events published after a first connection still stream.
	resp, br, cancel = t7OpenSSE(t, env, "/api/v1/events", nil)
	time.Sleep(60 * time.Millisecond)
	newID := env.app.Bus().Publish("system.notice", map[string]any{"marker": "new"})
	if !t7ReadMarker(t, br, time.Second, "new") {
		t.Fatalf("first SSE connection did not receive a live event")
	}
	_ = resp.Body.Close()
	cancel()
	_ = newID

	// Reconnect with Last-Event-ID replays events after that id (the new event,
	// not the old one).
	resp, br, cancel = t7OpenSSE(t, env, "/api/v1/events", map[string]string{
		"Last-Event-ID": fmt.Sprintf("%d", oldID),
	})
	if !t7ReadMarker(t, br, time.Second, "new") {
		t.Fatalf("Last-Event-ID reconnect did not replay the missed event")
	}
	if t7ReadMarker(t, br, 80*time.Millisecond, "old") {
		t.Fatalf("Last-Event-ID reconnect replayed an event at/before its cursor")
	}
	_ = resp.Body.Close()
	cancel()

	// The ?after= fallback keeps reconnect replay semantics too.
	resp, br, cancel = t7OpenSSE(t, env, fmt.Sprintf("/api/v1/events?after=%d", oldID), nil)
	if !t7ReadMarker(t, br, time.Second, "new") {
		t.Fatalf("after= reconnect did not replay the missed event")
	}
	_ = resp.Body.Close()
	cancel()
}

func TestT7MessagesHTTPPositionParams(t *testing.T) {
	env := newTestEnv(t)
	_, _, roomID := env.createLeader("Leader", "fake", "")
	ids := make([]string, 0, 10)
	for i := 1; i <= 10; i++ {
		status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
			"kind": "text", "content": []any{fmt.Sprintf("m%d", i)},
		})
		if status != http.StatusOK {
			t.Fatalf("post message %d = %d %v", i, status, body)
		}
		ids = append(ids, dataOf(t, body)["message"].(map[string]any)["id"].(string))
	}
	seqsOf := func(body map[string]any) string {
		msgs := dataOf(t, body)["messages"].([]any)
		parts := make([]string, 0, len(msgs))
		for _, raw := range msgs {
			parts = append(parts, fmt.Sprintf("%.0f", raw.(map[string]any)["seq"].(float64)))
		}
		return strings.Join(parts, ",")
	}
	checkGet := func(query, want string) {
		t.Helper()
		status, body := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?"+query, env.boss, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d %v", query, status, body)
		}
		if got := seqsOf(body); got != want {
			t.Fatalf("GET %s seqs = %s, want %s", query, got, want)
		}
	}
	checkGet("beforeSeq=7&limit=3", "4,5,6")
	checkGet("aroundSeq=3&limit=3", "2,3,4")
	checkGet("aroundMessageId="+ids[4]+"&limit=3", "4,5,6")
	checkGet("aroundMessageId=msg_missing&limit=3", "")
	status, body := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=1&beforeSeq=5", env.boss, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("mutually exclusive HTTP params = %d %v, want 400", status, body)
	}
}

func TestT7RoomsHTTPSummaryLatestMessageAndMembers(t *testing.T) {
	env := newTestEnv(t)
	leaderID, _, roomID := env.createLeader("Leader", "fake", "")
	status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"latest text", map[string]any{"type": "link", "url": "https://example.com"}},
	})
	if status != http.StatusOK {
		t.Fatalf("post message = %d %v", status, body)
	}
	msgID := dataOf(t, body)["message"].(map[string]any)["id"].(string)

	status, body = env.do(http.MethodGet, "/api/v1/rooms?agentId="+leaderID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET rooms = %d %v", status, body)
	}
	rooms := dataOf(t, body)["rooms"].([]any)
	var summary map[string]any
	foundOfficeSummary := false
	for _, raw := range rooms {
		item := raw.(map[string]any)
		if item["room"].(map[string]any)["id"] == roomID {
			summary = item
		} else if item["room"].(map[string]any)["kind"] == shared.RoomOffice {
			foundOfficeSummary = true
		}
	}
	if summary == nil {
		t.Fatalf("rooms = %v, missing leader room %s", rooms, roomID)
	}
	if !foundOfficeSummary {
		t.Fatalf("agent-filtered rooms = %v, missing team office summary", rooms)
	}
	lm, ok := summary["latestMessage"].(map[string]any)
	if !ok {
		t.Fatalf("room summary latestMessage missing: %v", summary)
	}
	if lm["id"] != msgID || lm["text"] != "latest text" || lm["authorName"] != "Boss" || lm["authorRole"] != shared.RoleBoss ||
		lm["kind"] != shared.MessageText || lm["createdAt"] == "" || lm["seq"].(float64) != 1 || lm["threadRootId"] != "" {
		t.Fatalf("latestMessage = %v", lm)
	}
	members, ok := summary["members"].([]any)
	if !ok || len(members) != 2 {
		t.Fatalf("room summary members = %v, want boss+leader", summary["members"])
	}
	roles := map[string]bool{}
	for _, raw := range members {
		roles[raw.(map[string]any)["role"].(string)] = true
	}
	if !roles[shared.RoleBoss] || !roles[shared.RoleLeader] {
		t.Fatalf("member roles = %v", roles)
	}

	// Empty room: latestMessage omitted/null.
	emptyID, _, emptyRoom := env.createLeader("Empty", "fake", "")
	status, body = env.do(http.MethodGet, "/api/v1/rooms?agentId="+emptyID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET empty rooms = %d %v", status, body)
	}
	var empty map[string]any
	for _, raw := range dataOf(t, body)["rooms"].([]any) {
		item := raw.(map[string]any)
		if item["room"].(map[string]any)["id"] == emptyRoom {
			empty = item
		}
	}
	if empty == nil {
		t.Fatalf("empty room summary missing from %v", body)
	}
	if lm, present := empty["latestMessage"]; present && lm != nil {
		t.Fatalf("empty room latestMessage = %v, want omitted/null", lm)
	}
}

func TestT7BossHTTPRejectsForgedInterruptData(t *testing.T) {
	env := newTestEnv(t)
	_, _, roomID := env.createLeader("Leader", "fake", "")
	status, body := env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"forge"},
		"data": map[string]any{"interrupt": true},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("boss HTTP data.interrupt status = %d %v, want 400", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET messages = %d %v", status, body)
	}
	data := dataOf(t, body)
	if msgs, _ := data["messages"].([]any); len(msgs) != 0 || data["latestSeq"].(float64) != 0 {
		t.Fatalf("forged boss message persisted: %v", data)
	}
	// A normal Boss message with unrelated data still succeeds (no marker).
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+roomID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"normal"}, "data": map[string]any{"note": "ok"},
	})
	if status != http.StatusOK {
		t.Fatalf("normal boss message = %d %v", status, body)
	}
}
