package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestT6BossAsCoSHTTPAndSSE(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, leaderRoom := env.createLeader("Leader", "fake", "")

	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{
		"runtime": "dsh", "model": "sec-model", "provider": "sec-provider",
	})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	cosData := body["data"].(map[string]any)
	cosAgent := cosData["agent"].(map[string]any)
	cosID := cosAgent["id"].(string)
	cosToken := cosData["token"].(string)
	bossRoomID := cosData["roomId"].(string)

	status, body = env.do(http.MethodPost, "/api/v1/leaders/"+leaderID+"/workers", env.boss, map[string]any{
		"name": "开发", "runtime": "fake",
	})
	if status != http.StatusOK {
		t.Fatalf("create worker = %d %v", status, body)
	}
	officeID := body["data"].(map[string]any)["roomId"].(string)

	// Boss speaks in the Leader room: stored and returned as CoS + bossAuthored.
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+leaderRoom+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"按钮放底部"}, "clientRequestId": "t6-http-1",
	})
	if status != http.StatusOK {
		t.Fatalf("boss leader message = %d %v", status, body)
	}
	msg := body["data"].(map[string]any)["message"].(map[string]any)
	if msg["authorId"] != cosID || msg["authorKind"] != shared.AuthorCoS || msg["bossAuthored"] != true {
		t.Fatalf("boss leader message = %v, want cos/%s + bossAuthored", msg, cosID)
	}
	msgID := msg["id"].(string)
	status, replay := env.do(http.MethodPost, "/api/v1/rooms/"+leaderRoom+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"不同"}, "clientRequestId": "t6-http-1",
	})
	if status != http.StatusOK || replay["data"].(map[string]any)["message"].(map[string]any)["id"] != msgID {
		t.Fatalf("idempotent HTTP replay = %d %v, want id %s", status, replay, msgID)
	}

	// Boss GET messages + room summary carry the marker; authorName stays CoS.
	status, page := env.do(http.MethodGet, "/api/v1/rooms/"+leaderRoom+"/messages?afterSeq=0", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss GET leader messages = %d %v", status, page)
	}
	foundBossView := false
	for _, raw := range page["data"].(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == msgID {
			foundBossView = true
			if m["bossAuthored"] != true || m["authorId"] != cosID || m["authorKind"] != shared.AuthorCoS {
				t.Fatalf("boss message page view = %v", m)
			}
		}
	}
	if !foundBossView {
		t.Fatalf("boss page missing message %s", msgID)
	}
	status, roomsBody := env.do(http.MethodGet, "/api/v1/rooms", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET rooms = %d %v", status, roomsBody)
	}
	foundSummary := false
	for _, raw := range roomsBody["data"].(map[string]any)["rooms"].([]any) {
		item := raw.(map[string]any)
		room := item["room"].(map[string]any)
		if room["id"] != leaderRoom {
			continue
		}
		lm, _ := item["latestMessage"].(map[string]any)
		if lm == nil || lm["authorId"] != cosID || lm["authorRole"] != shared.RoleCoS || lm["authorName"] != "Old Humpy" || lm["bossAuthored"] != true {
			t.Fatalf("leader room latestMessage = %v, want CoS author + bossAuthored", lm)
		}
		foundSummary = true
	}
	if !foundSummary {
		t.Fatalf("GET rooms missing leader room %s", leaderRoom)
	}
	// Office visibility + thread filter work for Boss.
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+officeID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"团队通知"},
	})
	if status != http.StatusOK {
		t.Fatalf("boss office message = %d %v", status, body)
	}
	officeRoot := body["data"].(map[string]any)["message"].(map[string]any)
	if officeRoot["authorId"] != cosID || officeRoot["authorKind"] != shared.AuthorCoS || officeRoot["bossAuthored"] != true {
		t.Fatalf("boss office message = %v", officeRoot)
	}
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+officeID+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"thread reply"}, "threadRootId": officeRoot["id"],
	})
	if status != http.StatusOK {
		t.Fatalf("boss office thread reply = %d %v", status, body)
	}
	threadReplyID := body["data"].(map[string]any)["message"].(map[string]any)["id"].(string)
	status, body = env.do(http.MethodGet, "/api/v1/rooms/"+officeID+"/messages?afterSeq=0&threadRootId="+officeRoot["id"].(string), env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("boss GET office thread = %d %v", status, body)
	}
	foundThread := false
	for _, raw := range body["data"].(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == threadReplyID {
			foundThread = true
			if m["bossAuthored"] != true || m["threadRootId"] != officeRoot["id"] {
				t.Fatalf("boss office thread reply view = %v", m)
			}
		}
	}
	if !foundThread {
		t.Fatalf("boss office thread filter missing reply %s", threadReplyID)
	}

	// Leader MCP view: CoS author, no marker / Boss trace.
	leaderData, terr := env.toolData(leaderToken, "room_read", map[string]any{"roomId": leaderRoom, "afterSeq": 0})
	if terr != nil {
		t.Fatalf("leader room_read: %v", terr)
	}
	leaderMsgs := leaderData.(map[string]any)["messages"].([]any)
	var leaderView map[string]any
	for _, raw := range leaderMsgs {
		m := raw.(map[string]any)
		if m["id"] == msgID {
			leaderView = m
		}
	}
	if leaderView == nil || leaderView["authorId"] != cosID || leaderView["authorKind"] != shared.AuthorCoS {
		t.Fatalf("leader room_read view = %v", leaderView)
	}
	if _, has := leaderView["bossAuthored"]; has {
		t.Fatalf("leader room_read leaked bossAuthored: %v", leaderView)
	}
	rawLeader, _ := json.Marshal(leaderView)
	for _, needle := range []string{"Boss", "bossAuthored", "Boss 说的"} {
		if strings.Contains(string(rawLeader), needle) {
			t.Fatalf("leader room_read leaked %q: %s", needle, rawLeader)
		}
	}

	// CoS MCP view: notice + room_read show Boss said it.
	noticeData, terr := env.toolData(cosToken, "notice_list", map[string]any{})
	if terr != nil {
		t.Fatalf("cos notice_list: %v", terr)
	}
	foundNotice := false
	for _, raw := range noticeData.(map[string]any)["rooms"].([]any) {
		r := raw.(map[string]any)
		if r["room"] == leaderRoom {
			foundNotice = true
			name, _ := r["name"].(string)
			if !strings.Contains(name, "Boss 说的") || r["latest"] != "按钮放底部" {
				t.Fatalf("cos notice room = %v", r)
			}
		}
	}
	if !foundNotice {
		t.Fatalf("cos notice missing leader room: %v", noticeData)
	}
	cosDataRead, terr := env.toolData(cosToken, "room_read", map[string]any{"roomId": leaderRoom})
	if terr != nil {
		t.Fatalf("cos room_read leader: %v", terr)
	}
	foundCosView := false
	for _, raw := range cosDataRead.(map[string]any)["messages"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == msgID {
			foundCosView = true
			if m["bossAuthored"] != true || m["authorId"] != cosID {
				t.Fatalf("cos room_read view = %v", m)
			}
		}
	}
	if !foundCosView {
		t.Fatalf("cos room_read missing %s: %v", msgID, cosDataRead)
	}

	// Boss SSE message.created for a CoS-as-Boss message carries the marker.
	after := env.app.Bus().LastID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		env.server.URL+"/api/v1/events?after="+fmt.Sprintf("%d", after), nil)
	if err != nil {
		t.Fatalf("SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("SSE open: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	br := bufio.NewReader(resp.Body)

	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+leaderRoom+"/messages", env.boss, map[string]any{
		"kind": "text", "content": []any{"SSE 标记"},
	})
	if status != http.StatusOK {
		t.Fatalf("SSE boss message = %d %v", status, body)
	}
	sseMsgID := body["data"].(map[string]any)["message"].(map[string]any)["id"].(string)
	sawSSE := false
	deadline := time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != "message.created" {
			continue
		}
		payload, _ := ev["data"].(map[string]any)
		m, _ := payload["message"].(map[string]any)
		if m["id"] == sseMsgID {
			sawSSE = true
			if m["bossAuthored"] != true || m["authorId"] != cosID || m["authorKind"] != shared.AuthorCoS {
				t.Fatalf("boss SSE message.created = %v", m)
			}
			break
		}
	}
	if !sawSSE {
		t.Fatalf("boss SSE missing message.created for %s", sseMsgID)
	}
	_ = bossRoomID
}
