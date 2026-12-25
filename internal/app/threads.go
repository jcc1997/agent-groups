package app

import (
	"context"
	"sort"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// resolveThreadRoot validates a room_say/boss threadRootId against roomID and
// resolves it to the thread's root (main-level) message. A reply to a message
// inside an existing thread resolves to that thread's root; nested threads are
// impossible.
func (a *App) resolveThreadRoot(ctx context.Context, q ports.Queries, roomID, targetID string) (shared.Message, error) {
	target, found, err := q.GetMessage(ctx, targetID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found || target.RoomID != roomID {
		return shared.Message{}, shared.BadArg("threadRootId must reference a room-level message in this room")
	}
	rootID := target.ID
	if target.ThreadRootID != "" {
		rootID = target.ThreadRootID
	}
	root, found, err := q.GetMessage(ctx, rootID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found || root.RoomID != roomID || root.ThreadRootID != "" {
		return shared.Message{}, shared.BadArg("threadRootId must reference a room-level message in this room")
	}
	return root, nil
}

// prepareThreadMessageTx ensures the thread row exists for root and records
// niuma participants: root @-mentioned niuma, the author when it is a niuma
// member (spoke in the thread), and niuma mentioned in this thread message.
// It returns the niuma mentioned in this message that were not yet followers
// (they receive this message + the thread root as one ordered batch).
func (a *App) prepareThreadMessageTx(ctx context.Context, q ports.Queries, room shared.Room, root shared.Message, msg shared.Message, mentions []string, now string) ([]string, error) {
	if _, err := q.EnsureThread(ctx, id.New("thr"), room.ID, root.ID, now); err != nil {
		return nil, err
	}
	roles, err := a.loadOfficeMemberRoles(ctx, q, room.ID)
	if err != nil {
		return nil, err
	}
	for mid := range mentionsSet(root.Mentions) {
		if roles.niuma[mid] {
			if err := q.AddThreadFollower(ctx, root.ID, mid); err != nil {
				return nil, err
			}
		}
	}
	if roles.niuma[msg.AuthorID] {
		if err := q.AddThreadFollower(ctx, root.ID, msg.AuthorID); err != nil {
			return nil, err
		}
	}
	invited := make([]string, 0, len(mentions))
	for _, mid := range normalizeMentions(mentions) {
		if mid == msg.AuthorID || !roles.niuma[mid] {
			continue
		}
		already, err := q.IsThreadFollower(ctx, root.ID, mid)
		if err != nil {
			return nil, err
		}
		if !already {
			invited = append(invited, mid)
		}
		if err := q.AddThreadFollower(ctx, root.ID, mid); err != nil {
			return nil, err
		}
	}
	return invited, nil
}

type pendingThreadInvite struct {
	agentID  string
	messages []shared.Message
}

func threadInvitesFor(root, msg shared.Message, agentIDs []string) []pendingThreadInvite {
	if len(agentIDs) == 0 {
		return nil
	}
	msgs := []shared.Message{root, msg}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].Seq < msgs[j].Seq })
	out := make([]pendingThreadInvite, 0, len(agentIDs))
	for _, id := range agentIDs {
		out = append(out, pendingThreadInvite{agentID: id, messages: msgs})
	}
	return out
}

// enqueueThreadInvites queues the root + inviting thread message batch ahead of
// normal fanout; fanout dedupes the message id inside the coalescing window.
func (a *App) enqueueThreadInvites(ctx context.Context, roomID string, invites []pendingThreadInvite) {
	for _, inv := range invites {
		a.dispatcher.enqueue(inv.agentID, inv.messages, roomID)
	}
}
