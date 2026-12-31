package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// pendingHandbackNow is the clock used to compute pending-handback age/stale.
// It is a package-level seam so tests can pin "now" without touching storage.
var pendingHandbackNow = func() time.Time { return time.Now().UTC() }

// pendingHandbackAge formats an age compactly (45s / 12m / 5h / 2d).
func pendingHandbackAge(seconds int64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%dh", seconds/3600)
	default:
		return fmt.Sprintf("%dd", seconds/86400)
	}
}

// pendingHandbackView projects one pending-handback entry at read time
// (status=pending, age and stale derived from CreatedAt vs now).
func pendingHandbackView(entry pendingHandbackEntry, now time.Time) shared.PendingHandback {
	view := shared.PendingHandback{
		MessageID:   entry.messageID,
		RoomID:      entry.roomID,
		TaskID:      entry.taskID,
		IssueID:     entry.issueID,
		AuthorID:    entry.authorID,
		AuthorName:  entry.authorName,
		Body:        entry.body,
		URL:         entry.url,
		Status:      shared.RequestStatusPending,
		CreatedAt:   entry.createdAt,
		TaskStatus:  entry.taskStatus,
		TaskNumber:  entry.taskNumber,
		TaskTitle:   entry.taskTitle,
		IssueNumber: entry.issueNumber,
		IssueTitle:  entry.issueTitle,
	}
	if created, err := time.Parse(time.RFC3339, strings.TrimSpace(entry.createdAt)); err == nil {
		secs := int64(now.Sub(created).Seconds())
		if secs < 0 {
			secs = 0
		}
		view.AgeSeconds = secs
		view.Age = pendingHandbackAge(secs)
		view.Stale = secs > shared.PendingHandbackStaleAfter
	}
	return view
}

// PendingHandbacks returns the pending-handback read model at now (oldest
// first within issue/task grouping), used by work_overview and tests.
func (r *Requests) PendingHandbacks(ctx context.Context, q ports.Queries, now time.Time) ([]shared.PendingHandback, error) {
	snap, err := r.PendingSnapshot(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]shared.PendingHandback, 0, len(snap.handback))
	for _, entry := range snap.handback {
		out = append(out, pendingHandbackView(entry, now))
	}
	return out, nil
}

// SupersedePendingHandbacksTx marks every undecided Handback request targeting
// taskID (except excludeMessageID) as superseded inside the active
// transaction and returns the message ids whose derived state changed. The
// request messages themselves are never rewritten. Already decided/withdrawn/
// superseded requests are left untouched.
func (r *Requests) SupersedePendingHandbacksTx(ctx context.Context, q ports.Queries, taskID, excludeMessageID, now string) ([]string, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, nil
	}
	if now == "" {
		now = nowString()
	}
	msgs, err := q.UndecidedRequestMessages(ctx)
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, msg := range msgs {
		if msg.ID == excludeMessageID {
			continue
		}
		matched := false
		for _, hb := range handbackRequestParts(msg.Content) {
			if hb.taskID == taskID {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		did, serr := q.SupersedeRequestDecision(ctx, msg.ID, now)
		if serr != nil {
			return nil, serr
		}
		if did {
			changed = append(changed, msg.ID)
		}
	}
	return changed, nil
}

// WithdrawHandbackRequest lets the author withdraw their own undecided
// Handback request before a decision ("不用批了"). It returns the decorated
// message so callers can show the new status. Non-handback requests and
// requests by other authors are rejected; an already decided request returns
// the existing decision conflict.
func (a *App) WithdrawHandbackRequest(ctx context.Context, agentID, requestMessageID string) (shared.Message, error) {
	requestMessageID = strings.TrimSpace(requestMessageID)
	if requestMessageID == "" {
		return shared.Message{}, shared.BadArg("requestMessageId is required").
			WithHint("pass the pending handback request message id (see work_overview.pendingHandbacks or room_read)")
	}
	agent, aerr := loadAgent(ctx, a, agentID)
	if aerr != nil {
		return shared.Message{}, aerr
	}
	msg, found, err := a.store.GetMessage(ctx, requestMessageID)
	if err != nil {
		return shared.Message{}, internal(err)
	}
	if !found {
		return shared.Message{}, shared.NotFound("request message not found: " + requestMessageID)
	}
	if len(handbackRequestParts(msg.Content)) == 0 {
		return shared.Message{}, shared.BadArg("request_withdraw only supports handback requests").
			WithHint("only an undecided handback request can be withdrawn by its author")
	}
	if strings.TrimSpace(msg.AuthorID) != agent.ID {
		return shared.Message{}, shared.Forbidden("only the request author can withdraw this handback").
			WithHint("ask the submitting niuma to withdraw, or the Leader to reject the request")
	}
	if rec, decided, derr := a.store.GetRequestDecision(ctx, requestMessageID); derr != nil {
		return shared.Message{}, internal(derr)
	} else if decided {
		return shared.Message{}, shared.Conflict("request " + requestMessageID + " has already been " + rec.Status).
			WithHint("only an undecided request can be withdrawn; the existing decision stays final")
	}
	changed, werr := a.store.WithdrawRequestDecision(ctx, requestMessageID, nowString())
	if werr != nil {
		return shared.Message{}, internal(werr)
	}
	if changed {
		a.requests.publishMessageUpdates(ctx, requestMessageID)
	}
	updated, found, gerr := a.store.GetMessage(ctx, requestMessageID)
	if gerr != nil {
		return shared.Message{}, internal(gerr)
	}
	if !found {
		return shared.Message{}, shared.NotFound("request message not found: " + requestMessageID)
	}
	return a.DecorateMessage(ctx, updated), nil
}

func toolRequestWithdraw(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequestMessageID string `json:"requestMessageId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	msg, err := a.WithdrawHandbackRequest(ctx, agentID, args.RequestMessageID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"requestMessageId": msg.ID,
		"status":           shared.RequestStatusWithdrawn,
		"message":          msg,
	}, nil
}
