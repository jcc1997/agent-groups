package app

import (
	"context"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Compatibility wrappers kept for existing package tests. Production entry
// points call Inbox (inbox.go) directly so visibility rules have one owner.

func (a *App) messageVisibleIgnoringSite(ctx context.Context, q ports.Queries, agentID string, msg shared.Message) (bool, error) {
	return a.inbox.CanReadIgnoringSite(ctx, q, agentID, msg)
}

func (a *App) messageUnreadIgnoringSite(ctx context.Context, q ports.Queries, agentID string, msg shared.Message, read *agentReadCursors, floor int64) (bool, error) {
	return a.inbox.unreadIgnoringSite(ctx, q, agentID, msg, read, floor)
}

func (a *App) hasUnreadVisibleAfter(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent, afterSeq int64) (bool, error) {
	return a.inbox.HasUnread(ctx, q, Viewer{Agent: agent, Room: room, Floor: afterSeq})
}

func (a *App) unreadCountForAgent(ctx context.Context, q ports.Queries, agentID, roomID string) int {
	room, found, err := q.GetRoom(ctx, roomID)
	if err != nil || !found {
		return 0
	}
	agent, found, err := q.GetAgent(ctx, agentID)
	if err != nil || !found {
		return 0
	}
	count, err := a.inbox.UnreadCount(ctx, q, Viewer{Agent: agent, Room: room})
	if err != nil {
		return count
	}
	return count
}

func (a *App) visibleUnreadMessagesForAgent(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent) ([]shared.Message, error) {
	return a.inbox.Unread(ctx, q, Viewer{Agent: agent, Room: room})
}
