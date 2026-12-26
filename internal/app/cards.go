package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// cardTitleMaxLen bounds derived card titles (same 300-rune rule as the old
// todo title).
const cardTitleMaxLen = 300

// stringSliceOf converts a decoded JSON array ([]any) or []string to []string.
func stringSliceOf(v any) []string {
	switch raw := v.(type) {
	case []string:
		out := make([]string, 0, len(raw))
		for _, s := range raw {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

func truncateCardTitle(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= cardTitleMaxLen {
		return s
	}
	return s[:cardTitleMaxLen]
}

// cardFor derives the read-only card projection of one message (CR-004).
// Card state is never stored on the message row: approvals derive from decision
// messages.
func (a *App) cardFor(ctx context.Context, m shared.Message) *shared.Card {
	switch m.Kind {
	case shared.MessageApprovalRequest:
		data := cardDataMap(m.Data)
		text := strings.TrimSpace(m.Content.PlainText())
		c := &shared.Card{
			Kind:    shared.CardApproval,
			ID:      m.ID,
			Status:  shared.CardPending,
			Title:   truncateCardTitle(firstNonEmpty(stringOf(data["action"]), stringOf(data["summary"]), text)),
			Why:     firstNonEmpty(stringOf(data["summary"]), text),
			Risk:    stringOf(data["risk"]),
			Options: stringSliceOf(data["options"]),
		}
		if dec, found, err := a.store.DecisionForRef(ctx, m.ID); err == nil && found {
			if dd, derr := rooms.ParseDecision(dec.Data); derr == nil {
				if dd.Decision == shared.DecisionApproved {
					c.Status = shared.CardApproved
				} else {
					c.Status = shared.CardRejected
				}
			}
		}
		return c
	case shared.MessageNotice:
		text := strings.TrimSpace(m.Content.PlainText())
		return &shared.Card{Kind: shared.CardNotice, ID: m.ID, Text: text, Title: text}
	}
	return nil
}

// DecorateMessage attaches the derived read-only card projection (if any) to a
// message. Used by every Boss-facing message read path (REST, SSE) and by
// internal callers; the BossAuthored marker is retained here.
func (a *App) DecorateMessage(ctx context.Context, m shared.Message) shared.Message {
	m.Card = a.cardFor(ctx, m)
	a.decorateRequestViews(ctx, &m)
	return m
}

// DecorateMessageForAgent decorates one message for an agent viewer. Only the
// CoS (and Boss) may observe the BossAuthored marker, the Boss page context
// (viewUrl) and Boss decidedBy identity; Leader and Niuma views strip the
// marker/context and rewrite Boss decidedBy actors to CoS (the author stays
// CoS).
func (a *App) DecorateMessageForAgent(ctx context.Context, agent shared.Agent, m shared.Message) shared.Message {
	m = a.DecorateMessage(ctx, m)
	if agent.Role != shared.RoleCoS && agent.Role != shared.RoleBoss {
		m.BossAuthored = false
		m.ViewID = ""
		m.ViewURL = ""
		for i := range m.Requests {
			m.Requests[i].DecidedBy = a.maskBossDecisionActorForViewer(ctx, a.store, m.Requests[i].DecidedBy, agent.Role)
		}
		for i := range m.Decisions {
			m.Decisions[i].DecidedBy = a.maskBossDecisionActorForViewer(ctx, a.store, m.Decisions[i].DecidedBy, agent.Role)
		}
	}
	return m
}

// DecorateMessagesForAgent decorates a slice for one agent viewer, stripping
// the Boss marker unless the viewer is the CoS.
func (a *App) DecorateMessagesForAgent(ctx context.Context, agent shared.Agent, msgs []shared.Message) []shared.Message {
	out := make([]shared.Message, len(msgs))
	for i, m := range msgs {
		out[i] = a.DecorateMessageForAgent(ctx, agent, m)
	}
	return out
}

// DecorateMessages decorates a slice in place (returns a new slice).
func (a *App) DecorateMessages(ctx context.Context, msgs []shared.Message) []shared.Message {
	out := make([]shared.Message, len(msgs))
	for i, m := range msgs {
		out[i] = a.DecorateMessage(ctx, m)
	}
	return out
}

// PendingCards derives the agent's unresolved card summaries from the messages
// it authored (approval_request). Read-only;
// used by the delivery envelope's pending_cards field.
func (a *App) PendingCards(ctx context.Context, agentID string) ([]shared.Card, error) {
	msgs, err := a.store.AuthorMessagesByKinds(ctx, agentID, []string{
		shared.MessageApprovalRequest,
	}, 50)
	if err != nil {
		return nil, internal(err)
	}
	out := make([]shared.Card, 0, len(msgs))
	for _, m := range msgs {
		decorated := a.DecorateMessage(ctx, m)
		if decorated.Card != nil && decorated.Card.Status == shared.CardPending {
			out = append(out, *decorated.Card)
		}
	}
	return out, nil
}

// PublishCardUpdate emits message.updated for a card message after its derived
// status changed (decision close). The messages row itself
// is never mutated in place.
func (a *App) PublishCardUpdate(ctx context.Context, roomID, messageID string) {
	msg, found, err := a.store.GetMessage(ctx, messageID)
	if err != nil || !found {
		return
	}
	decorated := a.DecorateMessage(ctx, msg)
	if roomID == "" {
		roomID = msg.RoomID
	}
	a.publish("message.updated", map[string]any{"roomId": roomID, "message": decorated})
}
