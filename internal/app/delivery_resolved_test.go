package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// I2 regressions: the resolved watermark only moves over a contiguous resolved
// prefix, never across pending work, and unblocks room_say after a dead-letter
// (req_20261220T034101_2ece041d).

func seedRoomMessages(t *testing.T, env *appEnv, roomID string, n int) []shared.Message {
	t.Helper()
	ctx := context.Background()
	out := make([]shared.Message, 0, n)
	for i := 1; i <= n; i++ {
		m := shared.Message{
			ID: fmt.Sprintf("msg-%s-%d", roomID, i), RoomID: roomID, Seq: int64(i),
			AuthorID: shared.BossMemberID, AuthorKind: "boss", Content: shared.TextContent(fmt.Sprintf("message %d", i)),
			Kind: shared.MessageText, CreatedAt: nowString(),
		}
		if err := env.store.InsertMessage(ctx, m); err != nil {
			t.Fatalf("insert message %d: %v", i, err)
		}
		out = append(out, m)
	}
	return out
}

func insertDeliveryRow(t *testing.T, env *appEnv, agentID, roomID string, msgIDs []string, status, failureClass string) shared.Delivery {
	t.Helper()
	raw, _ := json.Marshal(msgIDs)
	row, err := env.store.InsertDeliveryWithSeq(context.Background(), shared.Delivery{
		ID: id.New("dlv"), AgentID: agentID, RoomID: roomID, MessageIDs: string(raw),
		RequestedMode: "followup", Status: shared.DeliveryPending, CreatedAt: nowString(),
	})
	if err != nil {
		t.Fatalf("insert delivery: %v", err)
	}
	switch status {
	case shared.DeliveryApplied:
		if err := env.store.FinalizeDelivery(context.Background(), row.ID, shared.DeliveryApplied, "followup", ""); err != nil {
			t.Fatalf("finalize applied: %v", err)
		}
	case shared.DeliveryFailed:
		if err := env.store.FinalizeDeliveryFailure(context.Background(), row.ID, failureClass, "test failure"); err != nil {
			t.Fatalf("finalize failed: %v", err)
		}
	}
	return row
}

func TestResolvedWatermarkContiguousPrefix(t *testing.T) {
	env := newAppEnv(t)
	agentID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	msgs := seedRoomMessages(t, env, roomID, 5)

	insertDeliveryRow(t, env, agentID, roomID, []string{msgs[0].ID, msgs[1].ID}, shared.DeliveryApplied, "")
	abandoned3 := insertDeliveryRow(t, env, agentID, roomID, []string{msgs[2].ID}, shared.DeliveryFailed, "abandoned")
	deferred4 := insertDeliveryRow(t, env, agentID, roomID, []string{msgs[3].ID}, shared.DeliveryFailed, "deferred")
	insertDeliveryRow(t, env, agentID, roomID, []string{msgs[4].ID}, shared.DeliveryApplied, "")

	env.app.advanceResolvedWatermark(ctx, agentID, roomID)
	if got := env.app.resolvedWatermarkFor(ctx, agentID, roomID); got != 3 {
		t.Fatalf("resolved = %d, want 3 (stops at deferred message 4)", got)
	}

	var detail string
	if err := env.db.QueryRow(
		`SELECT detail FROM audit_log WHERE action = 'cursor.resolved_advanced' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("resolved audit missing: %v", err)
	}
	for _, want := range []string{`"roomId":"` + roomID + `"`, `"from":0`, `"to":3`, abandoned3.ID, `"reason":"unresolved"`} {
		if !strings.Contains(detail, want) {
			t.Fatalf("resolved audit detail = %s, missing %q", detail, want)
		}
	}

	// The deferred row becomes an abandoned dead-letter: the prefix can now
	// continue to the applied message 5.
	if err := env.store.FinalizeDeliveryFailure(ctx, deferred4.ID, "abandoned", "now dead-lettered"); err != nil {
		t.Fatalf("dead-letter deferred row: %v", err)
	}
	env.app.advanceResolvedWatermark(ctx, agentID, roomID)
	if got := env.app.resolvedWatermarkFor(ctx, agentID, roomID); got != 5 {
		t.Fatalf("resolved = %d, want 5 after the gap was dead-lettered", got)
	}
	// cursor itself is untouched: only the watermark moved.
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor = %d, want 0 (watermark must not rewrite cursor)", cur)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"caught up via resolved"}}},
	}); toolErr != nil {
		t.Fatalf("room_say with resolved=latest = %v, want success", toolErr)
	}
}

func TestResolvedWatermarkStopsAtPendingEvenWhenApplied(t *testing.T) {
	env := newAppEnv(t)
	agentID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	msgs := seedRoomMessages(t, env, roomID, 2)

	_ = insertDeliveryRow(t, env, agentID, roomID, []string{msgs[0].ID}, shared.DeliveryApplied, "")
	applied2 := insertDeliveryRow(t, env, agentID, roomID, []string{msgs[1].ID}, shared.DeliveryApplied, "")
	pending2 := insertDeliveryRow(t, env, agentID, roomID, []string{msgs[1].ID}, shared.DeliveryPending, "")

	env.app.advanceResolvedWatermark(ctx, agentID, roomID)
	if got := env.app.resolvedWatermarkFor(ctx, agentID, roomID); got != 1 {
		t.Fatalf("resolved = %d, want 1: must never cross a pending row", got)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"must stay blocked"}}},
	}); toolErr == nil || toolErr.Code != shared.CodeNotCaughtUp {
		t.Fatalf("room_say with unresolved msg2 = %v, want NOT_CAUGHT_UP", toolErr)
	}

	if err := env.store.FinalizeDelivery(ctx, pending2.ID, shared.DeliveryApplied, "followup", ""); err != nil {
		t.Fatalf("apply pending row: %v", err)
	}
	env.app.advanceResolvedWatermark(ctx, agentID, roomID)
	if got := env.app.resolvedWatermarkFor(ctx, agentID, roomID); got != 2 {
		t.Fatalf("resolved = %d, want 2 after the pending row applied (applied row %s)", got, applied2.ID)
	}
	if _, toolErr := env.callTool(agentID, "room_say", map[string]any{
		"roomId": roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"now allowed"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after resolution = %v, want success", toolErr)
	}
}

func TestResolvedWatermarkIgnoresDeferred(t *testing.T) {
	env := newAppEnv(t)
	agentID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	msgs := seedRoomMessages(t, env, roomID, 1)
	_ = insertDeliveryRow(t, env, agentID, roomID, []string{msgs[0].ID}, shared.DeliveryFailed, "deferred")

	env.app.advanceResolvedWatermark(ctx, agentID, roomID)
	if got := env.app.resolvedWatermarkFor(ctx, agentID, roomID); got != 0 {
		t.Fatalf("resolved = %d, want 0: deferred failures are not resolved", got)
	}
	var n int
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'cursor.resolved_advanced'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("resolved audit count = %d err=%v, want 0 (no side effects)", n, err)
	}
}

// TestResolvedWatermarkFromRealDeadLetter is the end-to-end half: the I1 budget
// dead-letters the row, I2 advances the watermark, and room_say unblocks while
// the cursor is still 0.
func TestResolvedWatermarkFromRealDeadLetter(t *testing.T) {
	f := setupDeadLettered(t, nil)
	ctx := context.Background()
	if got := f.env.app.resolvedWatermarkFor(ctx, f.agentID, f.roomID); got < f.rowSeq {
		t.Fatalf("resolved = %d, want >= dead-lettered seq %d", got, f.rowSeq)
	}
	if cur, _ := f.env.store.CursorGet(ctx, f.agentID, "room:"+f.roomID); cur != 0 {
		t.Fatalf("cursor = %d, want 0 (only the watermark moves)", cur)
	}
	// Fresh store over the same DB: the watermark is persisted, not in memory.
	fresh := f.env.db.NewStore()
	if got, err := fresh.CursorGet(ctx, f.agentID, resolvedScope(f.roomID)); err != nil || got < f.rowSeq {
		t.Fatalf("persisted resolved = %d err=%v, want >= %d", got, err, f.rowSeq)
	}
	if _, toolErr := f.env.callTool(f.agentID, "room_say", map[string]any{
		"roomId": f.roomID, "messages": []map[string]any{{"kind": "text", "content": []any{"unblocked by watermark"}}},
	}); toolErr != nil {
		t.Fatalf("room_say after dead-letter watermark = %v, want success", toolErr)
	}
}

func TestResolvedWatermarkConcurrentAdvance(t *testing.T) {
	env := newAppEnv(t)
	agentID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	msgs := seedRoomMessages(t, env, roomID, 5)
	for i := 0; i < 4; i++ {
		_ = insertDeliveryRow(t, env, agentID, roomID, []string{msgs[i].ID}, shared.DeliveryApplied, "")
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env.app.advanceResolvedWatermark(ctx, agentID, roomID)
		}()
	}
	// Concurrent enqueue of a pending row for message 5 under the same
	// per-agent delivery lock: the watermark must never cross it.
	wg.Add(1)
	go func() {
		defer wg.Done()
		unlock := env.app.lockAgentDelivery(agentID)
		defer unlock()
		if _, err := env.store.InsertDeliveryWithSeq(ctx, shared.Delivery{
			ID: id.New("dlv"), AgentID: agentID, RoomID: roomID, MessageIDs: `["` + msgs[4].ID + `"]`,
			RequestedMode: "followup", Status: shared.DeliveryPending, CreatedAt: nowString(),
		}); err != nil {
			t.Errorf("concurrent enqueue: %v", err)
		}
	}()
	wg.Wait()

	if got := env.app.resolvedWatermarkFor(ctx, agentID, roomID); got != 4 {
		t.Fatalf("resolved = %d, want 4 (contiguous applied prefix, pending msg5 not crossed)", got)
	}
}
