package app

import (
	"context"
	"sort"
	"strings"
	"time"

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

// sayGateClass is the unified pre-send unread-gate classification for one
// room_say message. room_say (#87 T1) and the cross-room broadcast primitive
// (#88 T2) share this single decision:
//   - sayGateConversation: the message expects a reply (main-timeline chat or a
//     thread reply). The sender must have caught up in that conversation scope,
//     otherwise the send fails with NOT_CAUGHT_UP.
//   - sayGateAnnounce: a notice / announce / broadcast does not expect a reply,
//     so unrelated unread messages never block it.
type sayGateClass int

const (
	sayGateConversation sayGateClass = iota
	sayGateAnnounce
)

// sayGateClassOf is the one classification helper for room_say gate decisions.
// Thread replies are always conversation: the per-thread unread gate stays in
// force even when the batch is flagged announce. Otherwise a notice card
// (kind:"notice") or an announce/broadcast marker is an announcement; plain
// chat is conversation.
func sayGateClassOf(kind string, announce, threadReply bool) sayGateClass {
	if threadReply {
		return sayGateConversation
	}
	if announce || strings.EqualFold(strings.TrimSpace(kind), shared.MessageNotice) {
		return sayGateAnnounce
	}
	return sayGateConversation
}

// sayGateNeedsCatchUp reports whether the unread gate applies to a class: only
// messages that expect a reply (conversation / thread replies) are gated.
func sayGateNeedsCatchUp(class sayGateClass) bool {
	return class == sayGateConversation
}

// sayBatchGateClass classifies a whole room_say batch with the same helper: any
// conversation or thread-reply message makes the batch conversation, so mixed
// batches keep the gate; only a batch whose messages are all announcements is
// announce. Decision messages are routed into the request's thread (auto-root),
// so they stay conversation-class even inside an announce batch. Broadcast
// callers (#88 T2) that gate once per room use this.
func sayBatchGateClass(batch rooms.SayBatch) sayGateClass {
	if len(batch.Messages) == 0 {
		return sayGateConversation
	}
	for _, in := range batch.Messages {
		threadReply := strings.TrimSpace(firstNonEmpty(
			in.ReplyTo, batch.ReplyTo, in.ThreadRootID, batch.ThreadRootID,
		)) != ""
		if sayContentHasDecision(in.Content) ||
			sayGateNeedsCatchUp(sayGateClassOf(in.Kind, batch.Announce, threadReply)) {
			return sayGateConversation
		}
	}
	return sayGateAnnounce
}

func sayContentHasDecision(content shared.Content) bool {
	for _, part := range content {
		if part.Type == shared.ContentTypeDecision {
			return true
		}
	}
	return false
}

// sayBatchTargets resolves every message's reply target in a room_say batch
// the same way insertion does, deduping targets so a batch may mix main and
// several threads without checking/reporting a scope twice. autoRoots maps a
// message index to the request thread root used by single-decision approval
// messages that have no explicit reply_to/threadRootId. Announcement-class
// messages (notice cards, announce/broadcast) expect no reply, so they skip
// the unread gate and contribute no target; thread replies always stay
// conversation-class and keep their gate.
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
		if !sayGateNeedsCatchUp(sayGateClassOf(in.Kind, batch.Announce, rootID != "")) {
			continue
		}
		if seen[rootID] {
			continue
		}
		seen[rootID] = true
		out = append(out, sayGateTarget{threadRootID: rootID})
	}
	return out, nil
}

// sayGateScopes converts the resolved batch targets into the gate scopes
// understood by Inbox.BlockingUnread.
func sayGateScopes(targets []sayGateTarget) GateScopes {
	scopes := GateScopes{Threads: map[string]bool{}}
	for _, t := range targets {
		if t.threadRootID == "" {
			scopes.Main = true
			continue
		}
		scopes.Threads[t.threadRootID] = true
	}
	return scopes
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

func (a *App) sayBlockingDetails(ctx context.Context, agent shared.Agent, msgs []shared.Message) sayBlockingDetails {
	out := sayBlockingDetails{Messages: make([]sayBlockingMessageDetail, 0, len(msgs))}
	projection := a.viewerProjection(audienceForAgent(agent), nil)
	for _, m := range msgs {
		author := projection.AuthorIdentity(ctx, m)
		detail := sayBlockingMessageDetail{
			ID:           m.ID,
			Seq:          m.Seq,
			RoomID:       m.RoomID,
			ThreadRootID: m.ThreadRootID,
			AuthorID:     author.ID,
			AuthorName:   author.Name,
			AuthorRole:   author.Role,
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
func (a *App) sayNotCaughtUpError(ctx context.Context, agent shared.Agent, msgs []shared.Message, clientRequestID string) *shared.Error {
	roomID := ""
	if len(msgs) > 0 {
		roomID = msgs[0].RoomID
	}
	e := shared.NewError(shared.CodeNotCaughtUp, "agent has unread messages in this room").
		WithHint(sayNotCaughtUpHint(roomID, clientRequestID))
	e.Details = a.sayBlockingDetails(ctx, agent, msgs)
	return e
}

// sayGateRetryTTL bounds how long a NOT_CAUGHT_UP rejection lets the same
// clientRequestId's first retry through without re-entering the unread gate.
const sayGateRetryTTL = 10 * time.Minute

func sayGateRetryKey(agentID, roomID, clientRequestID string) string {
	return agentID + "\x00" + roomID + "\x00" + clientRequestID
}

// rememberSayGateRetry records that clientRequestID was rejected by the unread
// gate. The rejection already returned details.messages and marked the blockers
// read, so the first retry with the same key must not loop on newer unread
// messages (#87 T2).
func (a *App) rememberSayGateRetry(agentID, roomID, clientRequestID string, now time.Time) {
	if clientRequestID == "" {
		return
	}
	a.sayGateRetryMu.Lock()
	defer a.sayGateRetryMu.Unlock()
	if a.sayGateRetry == nil {
		a.sayGateRetry = map[string]time.Time{}
	}
	for key, expiry := range a.sayGateRetry {
		if !now.Before(expiry) {
			delete(a.sayGateRetry, key)
		}
	}
	a.sayGateRetry[sayGateRetryKey(agentID, roomID, clientRequestID)] = now.Add(sayGateRetryTTL)
}

// consumeSayGateRetry reports whether this attempt is the remembered retry for
// a clientRequestId rejected by the unread gate. The token is one-shot: the
// next attempt with the same key runs the unread gate again.
func (a *App) consumeSayGateRetry(agentID, roomID, clientRequestID string, now time.Time) bool {
	if clientRequestID == "" {
		return false
	}
	key := sayGateRetryKey(agentID, roomID, clientRequestID)
	a.sayGateRetryMu.Lock()
	defer a.sayGateRetryMu.Unlock()
	expiry, ok := a.sayGateRetry[key]
	if !ok {
		return false
	}
	delete(a.sayGateRetry, key)
	return now.Before(expiry)
}

// sayNotCaughtUpHint gives the one-step path to continue an overlapping
// room_say: call room_say again with the same roomId/reply_to/threadRootId (and
// the same clientRequestId, whose first retry skips the gate once), or read the
// remaining unread messages with room_read first. It names only tools the
// caller can run and the room it was posting to.
func sayNotCaughtUpHint(roomID, clientRequestID string) string {
	readFirst := `call room_read first, then call room_say again`
	if roomID != "" {
		readFirst = `call room_read {"roomId":"` + roomID + `"} first (add "thread":"<rootId>" to read one thread), then call room_say again`
	}
	retry := `call room_say again with the same roomId and reply_to/threadRootId`
	if roomID != "" {
		retry = `call room_say again with roomId "` + roomID + `" and the same reply_to/threadRootId`
	}
	if clientRequestID != "" {
		retry += ` plus clientRequestId "` + clientRequestID + `" (its first retry is let through even if newer unread messages arrive)`
		return `details.messages are the blocking new messages (already marked read). Reply in one step: ` + retry + `. If you still have unread messages you have not seen, ` + readFirst + `.`
	}
	return `details.messages are the blocking new messages (already marked read). Reply in one step: ` + retry + ` — the blockers are already marked read, so the retry sends directly. If you still have unread messages you have not seen, ` + readFirst + `.`
}
