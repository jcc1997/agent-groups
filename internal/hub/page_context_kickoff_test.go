package hub

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestBossPageContextHTTPMessage(t *testing.T) {
	env := newTestEnv(t)
	_, _, roomID := env.createLeader("Leader", "fake", "")
	if _, verr := env.app.RegisterPageView("view-hub"); verr != nil {
		t.Fatalf("register view-hub: %v", verr)
	}
	path := "/api/v1/rooms/" + roomID + "/messages"
	status, body := env.do(http.MethodPost, path, env.boss, map[string]any{
		"kind": "text", "content": []any{"带上下文"},
		"viewId": "view-hub", "viewUrl": "/projects/p1/issues/i1#task-1",
	})
	if status != http.StatusOK {
		t.Fatalf("POST message with context = %d %v", status, body)
	}
	msg := body["data"].(map[string]any)["message"].(map[string]any)
	if msg["viewUrl"] != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("message response viewUrl = %v", msg)
	}
	if _, has := msg["viewId"]; has {
		t.Fatalf("message response leaked viewId: %v", msg)
	}
	msgID := msg["id"].(string)
	stored, found, err := env.store.GetMessage(t.Context(), msgID)
	if err != nil || !found || stored.ViewID != "view-hub" || stored.ViewURL != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("stored message context = %+v found=%v err=%v", stored, found, err)
	}
	if got := env.app.PageRouterCurrent(); got.Status != "ok" || got.URL != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("PageRouterCurrent after HTTP message = %+v", got)
	}
	// Boss read route retains viewUrl.
	status, body = env.do(http.MethodGet, path+"?limit=50", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET messages = %d %v", status, body)
	}
	msgs := body["data"].(map[string]any)["messages"].([]any)
	foundView := false
	for _, item := range msgs {
		m := item.(map[string]any)
		if m["id"] == msgID {
			foundView = m["viewUrl"] == "/projects/p1/issues/i1#task-1"
			if _, has := m["viewId"]; has {
				t.Fatalf("GET messages leaked viewId: %v", m)
			}
		}
	}
	if !foundView {
		t.Fatalf("GET messages missing viewUrl on %s: %v", msgID, msgs)
	}

	// Invalid viewId/viewUrl rejected as BAD_ARG without persisting.
	for _, in := range []map[string]any{
		{"kind": "text", "content": []any{"x"}, "viewId": "bad/id", "viewUrl": "/ok"},
		{"kind": "text", "content": []any{"x"}, "viewId": "view-hub", "viewUrl": "https://example.com/x"},
		{"kind": "text", "content": []any{"x"}, "viewId": "view-hub", "viewUrl": "/a//b"},
	} {
		status, body = env.do(http.MethodPost, path, env.boss, in)
		if status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != shared.CodeBadArg {
			t.Fatalf("invalid context %v = %d %v, want 400 BAD_ARG", in, status, body)
		}
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM messages WHERE room_id = ?`, roomID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("messages after invalid context = %d err=%v, want 1", count, err)
	}
}

func TestPageContextHiddenFromCoSViewsHTTP(t *testing.T) {
	env := newTestEnv(t)
	_, cosToken := hubCreateCoS(t, env)
	_, _, leaderRoom := env.createLeader("Leader", "fake", "")
	if _, verr := env.app.RegisterPageView("view-hub"); verr != nil {
		t.Fatalf("register view-hub: %v", verr)
	}
	path := "/api/v1/rooms/" + leaderRoom + "/messages"
	status, body := env.do(http.MethodPost, path, env.boss, map[string]any{
		"kind": "text", "content": []any{"带上下文"},
		"viewId": "view-hub", "viewUrl": "/projects/p1/issues/i1#task-1",
	})
	if status != http.StatusOK {
		t.Fatalf("POST message with context = %d %v", status, body)
	}
	msg := body["data"].(map[string]any)["message"].(map[string]any)
	if msg["viewUrl"] != "/projects/p1/issues/i1#task-1" || msg["bossAuthored"] != true {
		t.Fatalf("Boss POST response = %v, want viewUrl + bossAuthored", msg)
	}
	msgID := msg["id"].(string)

	// Boss read route retains viewUrl.
	status, body = env.do(http.MethodGet, path+"?limit=50", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET messages = %d %v", status, body)
	}
	foundView := false
	for _, item := range body["data"].(map[string]any)["messages"].([]any) {
		m := item.(map[string]any)
		if m["id"] == msgID {
			foundView = m["viewUrl"] == "/projects/p1/issues/i1#task-1"
		}
	}
	if !foundView {
		t.Fatalf("Boss GET messages missing viewUrl on %s", msgID)
	}

	// CoS MCP room_read strips viewUrl/viewId but keeps bossAuthored.
	data, terr := env.toolData(cosToken, "room_read", map[string]any{"roomId": leaderRoom, "afterSeq": 0})
	if terr != nil {
		t.Fatalf("cos room_read: %v", terr)
	}
	var cosView map[string]any
	for _, item := range data.(map[string]any)["messages"].([]any) {
		m := item.(map[string]any)
		if m["id"] == msgID {
			cosView = m
		}
	}
	if cosView == nil || cosView["bossAuthored"] != true {
		t.Fatalf("cos room_read view = %v, want bossAuthored true", cosView)
	}
	for _, key := range []string{"viewUrl", "viewId"} {
		if _, has := cosView[key]; has {
			t.Fatalf("cos room_read leaked %s: %v", key, cosView)
		}
	}
	rawCos, _ := json.Marshal(cosView)
	for _, needle := range []string{"/projects/p1/issues/i1#task-1", "viewUrl", "viewId", "当时在看"} {
		if strings.Contains(string(rawCos), needle) {
			t.Fatalf("cos room_read leaked %q: %s", needle, rawCos)
		}
	}

	// CoS can still read the current site via page_router action=current.
	data, terr = env.toolData(cosToken, "page_router", map[string]any{"action": "current"})
	if terr != nil {
		t.Fatalf("cos page_router current: %v", terr)
	}
	out := data.(map[string]any)
	if out["status"] != "ok" || out["url"] != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("cos page_router current = %v, want ok /projects/p1/issues/i1#task-1", out)
	}
}

func TestKickoffOnboardingHTTPSettings(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("POST /cos = %d %v", status, body)
	}
	cosID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)

	status, body = env.do(http.MethodPatch, "/api/v1/settings", env.boss, map[string]any{
		"onboarding": map[string]any{"completed": true},
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH settings complete = %d %v", status, body)
	}
	sends := env.waitSends(cosID, 1)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "首次设置") || !strings.Contains(sends[0].text, "想做什么") {
		t.Fatalf("kickoff sends = %+v", sends)
	}
	var msgCount int
	if err := env.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&msgCount); err != nil || msgCount != 0 {
		t.Fatalf("kickoff created message rows = %d err=%v, want 0", msgCount, err)
	}
	// Repeated PATCH after restart-like reload is still idempotent.
	status, _ = env.do(http.MethodPatch, "/api/v1/settings", env.boss, map[string]any{
		"onboarding": map[string]any{"completed": true},
	})
	if status != http.StatusOK {
		t.Fatalf("repeat PATCH settings = %d", status)
	}
	time.Sleep(80 * time.Millisecond)
	if sends = env.rt.sendsFor(cosID); len(sends) != 1 {
		t.Fatalf("kickoff sends after repeat PATCH = %d, want 1", len(sends))
	}
}
