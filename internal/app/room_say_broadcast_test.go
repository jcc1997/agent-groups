package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// broadcastCall invokes room_say and unwraps the node-local tmp spill envelope
// when the broadcast result exceeds the inline cap (per-room errors carrying
// NOT_CAUGHT_UP details routinely do).
func broadcastCall(t *testing.T, e *m7Env, agentID string, args map[string]any) (map[string]any, *shared.Error) {
	t.Helper()
	out, terr := e.callTool(agentID, "room_say", args)
	if terr != nil {
		return nil, terr
	}
	if truncated, _ := out["truncated"].(bool); truncated {
		dir, _ := out["tmpDir"].(string)
		if dir == "" {
			t.Fatalf("room_say result truncated without tmpDir: %v", out)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "output.txt"))
		if err != nil {
			t.Fatalf("read spilled room_say output: %v", err)
		}
		var full map[string]any
		if err := json.Unmarshal(raw, &full); err != nil {
			t.Fatalf("decode spilled room_say output: %v", err)
		}
		return full, nil
	}
	return out, nil
}

func broadcastResults(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["results"].([]any)
	if !ok {
		t.Fatalf("broadcast results = %#v, want an array", out["results"])
	}
	results := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("broadcast result item = %#v, want an object", item)
		}
		results = append(results, m)
	}
	return results
}

func roomSayResultIDs(t *testing.T, result map[string]any) []string {
	t.Helper()
	raw, ok := result["messageIds"].([]any)
	if !ok {
		t.Fatalf("result messageIds = %#v, want an array", result["messageIds"])
	}
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		id, ok := item.(string)
		if !ok {
			t.Fatalf("result messageId = %#v, want a string", item)
		}
		ids = append(ids, id)
	}
	return ids
}

func resultErrorCode(t *testing.T, result map[string]any) string {
	t.Helper()
	errObj, ok := result["error"].(map[string]any)
	if !ok {
		t.Fatalf("result error = %#v, want an object", result["error"])
	}
	code, _ := errObj["code"].(string)
	return code
}

// TestBroadcastRoomSayRoomIDs: one room_say call posts the same batch into
// every room in roomIds and returns per-room results (#88 T1).
func TestBroadcastRoomSayRoomIDs(t *testing.T) {
	e := newM7Env(t)
	_, roomA := e.createLeader("Leader A")
	_, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()

	out, toolErr := broadcastCall(t, e, secID, map[string]any{
		"roomIds":  []string{roomA, roomB},
		"messages": []map[string]any{{"content": []any{"恢复排期通知"}}},
	})
	if toolErr != nil {
		t.Fatalf("broadcast room_say = %v, want success", toolErr)
	}
	if out["ok"] != true {
		t.Fatalf("broadcast ok = %v, want true", out["ok"])
	}
	results := broadcastResults(t, out)
	if len(results) != 2 {
		t.Fatalf("broadcast results = %d, want 2", len(results))
	}
	for i, roomID := range []string{roomA, roomB} {
		r := results[i]
		if r["roomId"] != roomID || r["ok"] != true {
			t.Fatalf("result[%d] = %v, want ok for %s", i, r, roomID)
		}
		ids := roomSayResultIDs(t, r)
		if len(ids) != 1 {
			t.Fatalf("result[%d] messageIds = %v, want 1 id", i, ids)
		}
		msgs, err := e.store.RoomMessagesAfter(e.ctx, roomID, 0, 100)
		if err != nil || len(msgs) != 1 {
			t.Fatalf("room %s messages = %d err=%v, want 1", roomID, len(msgs), err)
		}
		if msgs[0].ID != ids[0] || msgs[0].Content.PlainText() != "恢复排期通知" {
			t.Fatalf("room %s message = %s/%q, want id %s with the broadcast text",
				roomID, msgs[0].ID, msgs[0].Content.PlainText(), ids[0])
		}
	}
}

// TestBroadcastRoomSayPerRoomFailures: an unread-blocked room, a non-member
// room and an unknown room are reported per room while the deliverable room
// still gets the message.
func TestBroadcastRoomSayPerRoomFailures(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomBlocked := e.createLeader("Leader B")
	_, office := e.createNiuma(leaderA, "阿牛")
	secID, _ := e.seedCoS()
	t3cInsertMessage(t, e, roomBlocked, 1, "", leaderB, shared.AuthorLeader, "unread in B", nil)
	missing := "room_does_not_exist"

	out, toolErr := broadcastCall(t, e, secID, map[string]any{
		"roomIds":  []string{roomA, roomBlocked, office, missing},
		"messages": []map[string]any{{"content": []any{"同文广播"}}},
	})
	if toolErr != nil {
		t.Fatalf("broadcast room_say = %v, want a per-room results response", toolErr)
	}
	if out["ok"] != false {
		t.Fatalf("broadcast ok = %v, want false with failures", out["ok"])
	}
	results := broadcastResults(t, out)
	if len(results) != 4 {
		t.Fatalf("broadcast results = %d, want 4", len(results))
	}

	if results[0]["roomId"] != roomA || results[0]["ok"] != true {
		t.Fatalf("roomA result = %v, want ok", results[0])
	}
	if results[1]["roomId"] != roomBlocked || results[1]["ok"] != false ||
		resultErrorCode(t, results[1]) != shared.CodeNotCaughtUp {
		t.Fatalf("blocked room result = %v, want NOT_CAUGHT_UP", results[1])
	}
	if results[2]["roomId"] != office || results[2]["ok"] != false ||
		resultErrorCode(t, results[2]) != shared.CodeForbidden {
		t.Fatalf("office (non-member) result = %v, want FORBIDDEN", results[2])
	}
	if results[3]["roomId"] != missing || results[3]["ok"] != false ||
		resultErrorCode(t, results[3]) != shared.CodeNotFound {
		t.Fatalf("missing room result = %v, want NOT_FOUND", results[3])
	}

	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomA, 0, 100); len(msgs) != 1 {
		t.Fatalf("roomA messages = %d, want 1", len(msgs))
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomBlocked, 0, 100); len(msgs) != 1 {
		t.Fatalf("blocked room messages = %d, want 1 (only the blocker)", len(msgs))
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, office, 0, 100); len(msgs) != 0 {
		t.Fatalf("office messages = %d, want 0 (forbidden)", len(msgs))
	}
}

// TestBroadcastRoomSayToLeaders: toLeaders resolves every open leader direct
// room (CoS only), including leaders created after the CoS.
func TestBroadcastRoomSayToLeaders(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	_, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()
	_, roomC := e.createLeader("Leader C") // created after the CoS exists

	out, toolErr := broadcastCall(t, e, secID, map[string]any{
		"toLeaders": true,
		"messages":  []map[string]any{{"content": []any{"调度通知"}}},
	})
	if toolErr != nil {
		t.Fatalf("toLeaders broadcast = %v, want success", toolErr)
	}
	results := broadcastResults(t, out)
	if len(results) != 3 {
		t.Fatalf("toLeaders results = %d, want 3 leader rooms", len(results))
	}
	got := map[string]bool{}
	for _, r := range results {
		roomID, _ := r["roomId"].(string)
		got[roomID] = true
		if r["ok"] != true {
			t.Fatalf("toLeaders result for %s = %v, want ok", roomID, r)
		}
	}
	for _, roomID := range []string{roomA, roomB, roomC} {
		if !got[roomID] {
			t.Fatalf("toLeaders missing leader room %s in %v", roomID, got)
		}
	}
	// Sorted by room id for stable results.
	for i := 1; i < len(results); i++ {
		if results[i-1]["roomId"].(string) > results[i]["roomId"].(string) {
			t.Fatalf("toLeaders results not sorted by roomId: %v", results)
		}
	}

	// Only the CoS may resolve by leader role.
	_, toolErr = e.callTool(leaderA, "room_say", map[string]any{
		"toLeaders": true,
		"messages":  []map[string]any{{"content": []any{"leader broadcast"}}},
	})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("leader toLeaders = %v, want FORBIDDEN", toolErr)
	}

	// toLeaders combines with roomIds and dedupes the overlap.
	out, toolErr = broadcastCall(t, e, secID, map[string]any{
		"toLeaders": true,
		"roomIds":   []string{roomA},
		"messages":  []map[string]any{{"content": []any{"调度通知 2"}}},
	})
	if toolErr != nil {
		t.Fatalf("toLeaders + roomIds = %v", toolErr)
	}
	union := broadcastResults(t, out)
	if len(union) != 3 {
		t.Fatalf("toLeaders + roomIds results = %d, want 3 (deduped union)", len(union))
	}
	counts := map[string]int{}
	for _, r := range union {
		roomID, _ := r["roomId"].(string)
		counts[roomID]++
	}
	if counts[roomA] != 1 {
		t.Fatalf("toLeaders + roomIds roomA count = %d, want 1", counts[roomA])
	}
}

// TestBroadcastRoomSayIdempotentReplay: replaying a broadcast with the same
// clientRequestId returns the same per-room message ids and sends nothing.
func TestBroadcastRoomSayIdempotentReplay(t *testing.T) {
	e := newM7Env(t)
	_, roomA := e.createLeader("Leader A")
	_, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()

	args := map[string]any{
		"roomIds": []string{roomA, roomB}, "clientRequestId": "bc-idem-1",
		"messages": []map[string]any{{"content": []any{"同文一次"}}},
	}
	out1, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("broadcast = %v", toolErr)
	}
	first := broadcastResults(t, out1)
	out2, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("broadcast replay = %v", toolErr)
	}
	second := broadcastResults(t, out2)
	if len(first) != len(second) || len(first) != 2 {
		t.Fatalf("replay results lengths = %d/%d, want 2", len(first), len(second))
	}
	for i := range first {
		if first[i]["roomId"] != second[i]["roomId"] || first[i]["ok"] != true || second[i]["ok"] != true {
			t.Fatalf("replay result[%d] = %v, want same ok room as %v", i, second[i], first[i])
		}
		a := roomSayResultIDs(t, first[i])
		b := roomSayResultIDs(t, second[i])
		if len(a) != 1 || len(b) != 1 || a[0] != b[0] {
			t.Fatalf("replay ids[%d] = %v, want %v (no duplicate send)", i, b, a)
		}
	}
	for _, roomID := range []string{roomA, roomB} {
		if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomID, 0, 100); len(msgs) != 1 {
			t.Fatalf("room %s messages after replay = %d, want 1", roomID, len(msgs))
		}
	}
}

// TestBroadcastRoomSayRetryAfterPartialFailure: the first broadcast can fail a
// room (NOT_CAUGHT_UP) while succeeding others; retrying the same
// clientRequestId only sends the failed room, and the succeeded room replays.
func TestBroadcastRoomSayRetryAfterPartialFailure(t *testing.T) {
	e := newM7Env(t)
	_, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()
	t3cInsertMessage(t, e, roomB, 1, "", leaderB, shared.AuthorLeader, "unread in B", nil)

	args := map[string]any{
		"roomIds": []string{roomA, roomB}, "clientRequestId": "bc-retry-1",
		"messages": []map[string]any{{"content": []any{"同文重试"}}},
	}
	out1, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("broadcast = %v", toolErr)
	}
	first := broadcastResults(t, out1)
	if first[0]["ok"] != true || first[1]["ok"] != false || resultErrorCode(t, first[1]) != shared.CodeNotCaughtUp {
		t.Fatalf("first broadcast results = %v, want roomA ok and roomB NOT_CAUGHT_UP", first)
	}
	roomAIDs := roomSayResultIDs(t, first[0])

	out2, toolErr := broadcastCall(t, e, secID, args)
	if toolErr != nil {
		t.Fatalf("broadcast retry = %v", toolErr)
	}
	second := broadcastResults(t, out2)
	if second[0]["ok"] != true || second[1]["ok"] != true {
		t.Fatalf("retry results = %v, want both ok (roomB blocker was marked read)", second)
	}
	if ids := roomSayResultIDs(t, second[0]); len(ids) != 1 || ids[0] != roomAIDs[0] {
		t.Fatalf("roomA retry ids = %v, want replay of %v", ids, roomAIDs)
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomA, 0, 100); len(msgs) != 1 {
		t.Fatalf("roomA messages = %d, want 1 (no duplicate)", len(msgs))
	}
	if msgs, _ := e.store.RoomMessagesAfter(e.ctx, roomB, 0, 100); len(msgs) != 2 {
		t.Fatalf("roomB messages = %d, want 2 (blocker + broadcast)", len(msgs))
	}
}

func TestBroadcastRoomSayArgValidation(t *testing.T) {
	e := newM7Env(t)
	_, roomA := e.createLeader("Leader A")
	secID, _ := e.seedCoS()
	msg := []map[string]any{{"content": []any{"x"}}}

	// roomId and roomIds/toLeaders are mutually exclusive.
	_, toolErr := e.callTool(secID, "room_say", map[string]any{
		"roomId": roomA, "roomIds": []string{roomA}, "messages": msg,
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "not both") {
		t.Fatalf("roomId + roomIds = %v, want BAD_ARG", toolErr)
	}
	_, toolErr = e.callTool(secID, "room_say", map[string]any{
		"roomId": roomA, "toLeaders": true, "messages": msg,
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("roomId + toLeaders = %v, want BAD_ARG", toolErr)
	}

	// Empty roomIds is an error (not a silent single-site fallback).
	_, toolErr = e.callTool(secID, "room_say", map[string]any{
		"roomIds": []string{}, "messages": msg,
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "at least one room id") {
		t.Fatalf("empty roomIds = %v, want BAD_ARG", toolErr)
	}

	// A single roomId string is tolerated for roomIds and deduped.
	out, toolErr := broadcastCall(t, e, secID, map[string]any{
		"roomIds":  roomA,
		"messages": []map[string]any{{"content": []any{"单个 roomIds 字符串"}}},
	})
	if toolErr != nil {
		t.Fatalf("roomIds string = %v", toolErr)
	}
	if res := broadcastResults(t, out); len(res) != 1 || res[0]["roomId"] != roomA || res[0]["ok"] != true {
		t.Fatalf("roomIds string results = %v, want one ok result for %s", res, roomA)
	}
	out, toolErr = broadcastCall(t, e, secID, map[string]any{
		"roomIds":  []string{roomA, roomA},
		"messages": []map[string]any{{"content": []any{"去重"}}},
	})
	if toolErr != nil {
		t.Fatalf("duplicate roomIds = %v", toolErr)
	}
	if res := broadcastResults(t, out); len(res) != 1 {
		t.Fatalf("duplicate roomIds results = %d, want 1 deduped result", len(res))
	}

	// toLeaders must be a boolean.
	_, toolErr = e.callTool(secID, "room_say", map[string]any{
		"toLeaders": "yes", "messages": msg,
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "toLeaders") {
		t.Fatalf("toLeaders string = %v, want BAD_ARG naming toLeaders", toolErr)
	}
	// roomIds must be strings.
	_, toolErr = e.callTool(secID, "room_say", map[string]any{
		"roomIds": []any{1}, "messages": msg,
	})
	if toolErr == nil || toolErr.Code != shared.CodeBadArg || !strings.Contains(toolErr.Message, "roomIds") {
		t.Fatalf("roomIds number = %v, want BAD_ARG naming roomIds", toolErr)
	}
}
