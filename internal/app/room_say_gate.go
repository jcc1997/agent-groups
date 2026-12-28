package app

import (
	"context"
	"sort"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// sayGateTarget is one conversation scope a room_say batch will post into:
// threadRootID == "" is the room main conversation, otherwise the root message
// id of the targeted thread.
type sayGateTarget struct {
	threadRootID string
}

// sayBatchTargets resolves every message's reply target in a room_say batch
// the same way insertion does, deduping targets so a batch may mix main and
// several threads without checking/reporting a scope twice. autoRoots maps a
// message index to the request thread root used by single-decision approval
// messages that have no explicit reply_to/threadRootId.
func (a *App) sayBatchTargets(ctx context.Context, q ports.Queries, roomID string, batch rooms.SayBatch, autoRoots map[int]string) ([]sayGateTarget, error) {
	out := make([]sayGateTarget, 0, len(batch.Messages))
	seen := map[string]bool{}
	for i, in := range batch.Messages {
		rootID := strings.TrimSpace(autoRoots[i])
		if rootID == "" {
			raw := firstNonEmpty(in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID)
			if raw != "" {
				root, err := a.resolveThreadRoot(ctx, q, roomID, raw)
				if err != nil {
					return nil, err
				}
				rootID = root.ID
			}
		}
		if seen[rootID] {
			continue
		}
		seen[rootID] = true
		out = append(out, sayGateTarget{threadRootID: rootID})
	}
	return out, nil
}

// collectSayBlockers scans the room once and returns the visible unread
// messages blocking the targeted scopes, ordered by seq ASC and deduped by
// message id. It also returns the highest blocking seq per target scope so the
// caller can mark exactly those messages read:
//   - main targets (threadRootID == "") consider main-timeline messages
//     (ThreadRootID == "") and mark via rooms.MainScope;
//   - thread targets consider that thread's root plus replies and mark via
//     rooms.ThreadScope. Other threads (and main unread for a thread-only
//     batch) remain untouched.
//
// resolvedFloor is the dead-letter resolved watermark; the caller's room cursor
// is folded into floor just like the pre-scope gate did.
func (a *App) collectSayBlockers(ctx context.Context, q ports.Queries, room shared.Room, agent shared.Agent,
	targets []sayGateTarget, resolvedFloor int64) (blockers []shared.Message, mainMaxSeq int64, threadMaxSeq map[string]int64, err error) {
	read, err := a.loadAgentReadCursors(ctx, q, agent.ID, room.ID)
	if err != nil {
		return nil, 0, nil, err
	}
	floor := resolvedFloor
	if read.roomCursor > floor {
		floor = read.roomCursor
	}
	mainTarget := false
	threadTargets := map[string]bool{}
	for _, t := range targets {
		if t.threadRootID == "" {
			mainTarget = true
			continue
		}
		threadTargets[t.threadRootID] = true
	}
	threadMaxSeq = make(map[string]int64, len(threadTargets))
	if !mainTarget && len(threadTargets) == 0 {
		return nil, 0, threadMaxSeq, nil
	}

	seenIDs := map[string]bool{}
	after := floor
	for {
		page, err := q.RoomMessagesAfter(ctx, room.ID, after, 500)
		if err != nil {
			return nil, 0, nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			unread, uerr := a.messageUnreadForAgent(ctx, q, room, agent, m, read, floor)
			if uerr != nil {
				return nil, 0, nil, uerr
			}
			if !unread {
				continue
			}
			matched := false
			if mainTarget && m.ThreadRootID == "" {
				matched = true
				if m.Seq > mainMaxSeq {
					mainMaxSeq = m.Seq
				}
			}
			for rootID := range threadTargets {
				if m.ID == rootID || m.ThreadRootID == rootID {
					matched = true
					if m.Seq > threadMaxSeq[rootID] {
						threadMaxSeq[rootID] = m.Seq
					}
				}
			}
			if matched && !seenIDs[m.ID] {
				seenIDs[m.ID] = true
				blockers = append(blockers, m)
			}
		}
		after = page[len(page)-1].Seq
		if len(page) < 500 {
			break
		}
	}
	sort.Slice(blockers, func(i, j int) bool {
		if blockers[i].Seq == blockers[j].Seq {
			return blockers[i].ID < blockers[j].ID
		}
		return blockers[i].Seq < blockers[j].Seq
	})
	return blockers, mainMaxSeq, threadMaxSeq, nil
}

// markSayBlockersRead records the blocking new messages as read for the
// sender in the same scoped cursors the unified read predicate uses. Main
// blockers advance main:<roomId>; thread blockers advance thread:<rootId>;
// the room cursor and other threads stay untouched.
func (a *App) markSayBlockersRead(ctx context.Context, agentID, roomID string, mainMaxSeq int64, threadMaxSeq map[string]int64) error {
	rootIDs := make([]string, 0, len(threadMaxSeq))
	for rootID, seq := range threadMaxSeq {
		if seq > 0 {
			rootIDs = append(rootIDs, rootID)
		}
	}
	if mainMaxSeq <= 0 && len(rootIDs) == 0 {
		return nil
	}
	sort.Strings(rootIDs)
	now := nowString()
	return a.store.WithTx(ctx, func(q ports.Queries) error {
		if mainMaxSeq > 0 {
			if err := q.CursorSet(ctx, agentID, rooms.MainScope(roomID), mainMaxSeq, now); err != nil {
				return err
			}
		}
		for _, rootID := range rootIDs {
			if err := q.CursorSet(ctx, agentID, rooms.ThreadScope(rootID), threadMaxSeq[rootID], now); err != nil {
				return err
			}
		}
		return nil
	})
}

type sayBlockingRequestDetail struct {
	Kind          string   `json:"kind"`
	URL           string   `json:"url,omitempty"`
	Body          string   `json:"body"`
	TaskID        string   `json:"taskId,omitempty"`
	IssueIDs      []string `json:"issueIds,omitempty"`
	ProjectID     string   `json:"projectId,omitempty"`
	Title         string   `json:"title,omitempty"`
	Background    string   `json:"background,omitempty"`
	DesiredResult string   `json:"desiredResult,omitempty"`
}

type sayBlockingDecisionDetail struct {
	Request string `json:"request"`
	Approve bool   `json:"approve"`
	// Kind is the referenced request kind when it can be resolved.
	Kind string `json:"kind,omitempty"`
}

// sayBlockingMessageDetail is the wire projection of one blocking new message
// returned in NOT_CAUGHT_UP details.messages. Text stays the plain-text view;
// request/decision objects are projected as optional structured summaries so
// object-only blockers still show what they ask or decide.
type sayBlockingMessageDetail struct {
	ID           string                      `json:"id"`
	Seq          int64                       `json:"seq"`
	RoomID       string                      `json:"roomId"`
	ThreadRootID string                      `json:"threadRootId"`
	AuthorID     string                      `json:"authorId"`
	AuthorName   string                      `json:"authorName"`
	AuthorRole   string                      `json:"authorRole"`
	CreatedAt    string                      `json:"createdAt"`
	Text         string                      `json:"text"`
	Requests     []sayBlockingRequestDetail  `json:"requests,omitempty"`
	Decisions    []sayBlockingDecisionDetail `json:"decisions,omitempty"`
}

type sayBlockingDetails struct {
	Messages []sayBlockingMessageDetail `json:"messages"`
}

func (a *App) sayBlockingDetails(ctx context.Context, msgs []shared.Message) sayBlockingDetails {
	out := sayBlockingDetails{Messages: make([]sayBlockingMessageDetail, 0, len(msgs))}
	for _, m := range msgs {
		name, role := a.messageAuthorNameRole(ctx, m)
		detail := sayBlockingMessageDetail{
			ID:           m.ID,
			Seq:          m.Seq,
			RoomID:       m.RoomID,
			ThreadRootID: m.ThreadRootID,
			AuthorID:     m.AuthorID,
			AuthorName:   name,
			AuthorRole:   role,
			CreatedAt:    m.CreatedAt,
			Text:         m.Content.PlainText(),
		}
		for _, part := range m.Content {
			switch part.Type {
			case shared.ContentTypeRequest:
				if part.Request != nil {
					detail.Requests = append(detail.Requests, sayBlockingRequestDetail{
						Kind: part.Request.Kind, URL: part.Request.URL, Body: part.Request.Body,
						TaskID: part.Request.TaskID, IssueIDs: part.Request.IssueIDs,
						ProjectID: part.Request.ProjectID, Title: part.Request.Title,
						Background: part.Request.Background, DesiredResult: part.Request.DesiredResult,
					})
				}
			case shared.ContentTypeDecision:
				if part.Decision != nil {
					dd := sayBlockingDecisionDetail{Request: part.Decision.Request, Approve: part.Decision.Approve}
					if reqMsg, found, err := a.store.GetMessage(ctx, strings.TrimSpace(part.Decision.Request)); err == nil && found {
						if reqPart, ok := firstRequestPart(reqMsg.Content); ok {
							dd.Kind = reqPart.Kind
						}
					}
					detail.Decisions = append(detail.Decisions, dd)
				}
			}
		}
		out.Messages = append(out.Messages, detail)
	}
	return out
}

// sayNotCaughtUpError builds the structured overlap rejection: NOT_CAUGHT_UP
// (HTTP 409) with details.messages carrying the blocking new sentence(s).
func (a *App) sayNotCaughtUpError(ctx context.Context, msgs []shared.Message) *shared.Error {
	roomID := ""
	if len(msgs) > 0 {
		roomID = msgs[0].RoomID
	}
	e := shared.NewError(shared.CodeNotCaughtUp, "agent has unread messages in this room").
		WithHint(sayNotCaughtUpHint(roomID))
	e.Details = a.sayBlockingDetails(ctx, msgs)
	return e
}

// sayNotCaughtUpHint gives two executable steps for an overlapping room_say:
// reply to the blocking messages in details.messages directly, or see the
// remaining unread messages with room_read first. It names only tools the
// caller can run and the room it was posting to.
func sayNotCaughtUpHint(roomID string) string {
	if roomID != "" {
		return `details.messages are the blocking new messages (already marked read). To reply, call room_say again with roomId "` + roomID + `" and the same reply_to/threadRootId to send the reply now; if you still have unread messages you have not seen, call room_read {"roomId":"` + roomID + `"} first (add "thread":"<rootId>" to read one thread), then call room_say again.`
	}
	return `details.messages are the blocking new messages (already marked read). To reply, call room_say again with the same roomId and reply_to/threadRootId to send the reply now; if you still have unread messages you have not seen, call room_read first, then call room_say again.`
}
