package app

import (
	"context"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// TestAgentUnreadProjectionUsesBossCursorForLeaderAndCoS pins the Boss-side
// projection for GET /cos and GET /agents: Leader/CoS unreadCount counts room
// messages (including thread replies) after the Boss read cursor, not the
// agent's own cursor, and clears once the Boss reads the room.
func TestAgentUnreadProjectionUsesBossCursorForLeaderAndCoS(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leaderID, leaderRoom := e.createLeader("Leader")
	secID, bossRoom := e.seedCoS()
	ctx := context.Background()

	// Boss posts in the boss room; CoS replies. The CoS's own cursor advances,
	// but the Boss has not read the reply yet → GET /cos must show unread > 0.
	if _, err := e.app.BossSendMessage(ctx, bossRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("boss to cos"),
	}); err != nil {
		t.Fatalf("boss send boss room: %v", err)
	}
	e.waitSends(secID, 1)
	e.waitCaughtUp(secID, bossRoom)
	if _, terr := e.callTool(secID, "room_say", map[string]any{
		"roomId":   bossRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{"cos reply"}}},
	}); terr != nil {
		t.Fatalf("cos room_say: %v", terr)
	}
	info, err := e.app.GetCoS(ctx)
	if err != nil {
		t.Fatalf("GetCoS: %v", err)
	}
	if info.UnreadCount <= 0 {
		t.Fatalf("GET /cos unreadCount = %d after cos reply, want > 0 (Boss has not read)", info.UnreadCount)
	}
	// Boss reads the room: cursor advances to the latest seq and unread clears.
	if _, err := e.app.ListMessagesPage(ctx, bossRoom, "", 0, 100); err != nil {
		t.Fatalf("boss read boss room: %v", err)
	}
	info, err = e.app.GetCoS(ctx)
	if err != nil {
		t.Fatalf("GetCoS after read: %v", err)
	}
	if info.UnreadCount != 0 {
		t.Fatalf("GET /cos unreadCount = %d after boss read, want 0", info.UnreadCount)
	}

	// Same for a Leader in its leader room: Boss posts, Leader replies, and the
	// GET /agents projection stays unread for the Boss until the Boss reads.
	if _, err := e.app.BossSendMessage(ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("boss to leader"),
	}); err != nil {
		t.Fatalf("boss send leader room: %v", err)
	}
	e.waitSends(leaderID, 1)
	e.waitCaughtUp(leaderID, leaderRoom)
	if _, terr := e.callTool(leaderID, "room_say", map[string]any{
		"roomId":   leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{"leader reply"}}},
	}); terr != nil {
		t.Fatalf("leader room_say: %v", terr)
	}
	detail, err := e.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	if detail.Agent.UnreadCount <= 0 {
		t.Fatalf("GET /agents leader unreadCount = %d after leader reply, want > 0 (Boss has not read)", detail.Agent.UnreadCount)
	}
	agents, err := e.app.ListAgentsFiltered(ctx, "", shared.RoleLeader)
	if err != nil {
		t.Fatalf("ListAgentsFiltered: %v", err)
	}
	found := false
	for _, ag := range agents {
		if ag.ID == leaderID {
			found = true
			if ag.UnreadCount <= 0 {
				t.Fatalf("GET /agents list leader unreadCount = %d, want > 0", ag.UnreadCount)
			}
		}
	}
	if !found {
		t.Fatalf("leader %s missing from GET /agents list", leaderID)
	}
	if _, err := e.app.ListMessagesPage(ctx, leaderRoom, "", 0, 100); err != nil {
		t.Fatalf("boss read leader room: %v", err)
	}
	detail, err = e.app.GetAgentDetail(ctx, leaderID)
	if err != nil {
		t.Fatalf("GetAgentDetail after read: %v", err)
	}
	if detail.Agent.UnreadCount != 0 {
		t.Fatalf("GET /agents leader unreadCount = %d after boss read, want 0", detail.Agent.UnreadCount)
	}
	agents, err = e.app.ListAgentsFiltered(ctx, "", shared.RoleLeader)
	if err != nil {
		t.Fatalf("ListAgentsFiltered after read: %v", err)
	}
	for _, ag := range agents {
		if ag.ID == leaderID && ag.UnreadCount != 0 {
			t.Fatalf("GET /agents list leader unreadCount = %d after boss read, want 0", ag.UnreadCount)
		}
	}
}
