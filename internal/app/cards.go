package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/shared"
)

// cardTitleMaxLen bounds derived card titles (same 300-rune rule as the old
// todo title).
const cardTitleMaxLen = 300

func truncateCardTitle(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= cardTitleMaxLen {
		return s
	}
	return s[:cardTitleMaxLen]
}

// cardFor derives the read-only card projection of one message (CR-004).
// Card state is never stored on the message row.
func (a *App) cardFor(ctx context.Context, m shared.Message) *shared.Card {
	switch m.Kind {
	case shared.MessageNotice:
		text := strings.TrimSpace(m.Content.PlainText())
		return &shared.Card{Kind: shared.CardNotice, ID: m.ID, Text: text, Title: text}
	}
	return nil
}

// decorateMessageFields attaches the derived read-only card and request/
// decision projections to a message without applying an audience projection.
func (a *App) decorateMessageFields(ctx context.Context, m shared.Message) shared.Message {
	m.Card = a.cardFor(ctx, m)
	a.requests.DecorateMessageRequestViews(ctx, &m)
	return m
}

// DecorateMessage attaches the derived read-only card projection (if any) to a
// message and applies the Boss audience projection. Used by every Boss-facing
// message read path (REST, SSE) and by internal callers; the BossAuthored
// marker and Boss page context are retained here.
func (a *App) DecorateMessage(ctx context.Context, m shared.Message) shared.Message {
	return a.viewerProjection(AudienceBoss, nil).ProjectMessage(ctx, a.decorateMessageFields(ctx, m))
}

// DecorateMessageForAgent decorates one message for an agent viewer through
// ViewerProjection: every agent view strips the Boss page context
// (viewId/viewUrl), and only the CoS (and Boss) may observe the BossAuthored
// marker and Boss decidedBy identity; Leader and Niuma views strip the marker
// and rewrite Boss decidedBy actors to CoS (the author stays CoS).
func (a *App) DecorateMessageForAgent(ctx context.Context, agent shared.Agent, m shared.Message) shared.Message {
	return a.viewerProjection(audienceForAgent(agent), nil).ProjectMessage(ctx, a.decorateMessageFields(ctx, m))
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
