package app

import (
	"context"
	"encoding/json"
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
// messages, acceptances from acceptances rows, meeting_request from meetings.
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
	case shared.MessageAcceptance:
		data := cardDataMap(m.Data)
		c := &shared.Card{
			Kind:        shared.CardAcceptance,
			ID:          m.ID,
			Status:      shared.CardPending,
			IssueID:     stringOf(data["issueId"]),
			IssueIDs:    stringSliceOf(data["issueIds"]),
			Summary:     stringOf(data["summary"]),
			HowVerified: stringOf(data["howVerified"]),
			Evidence:    stringSliceOf(data["evidence"]),
			KnownLimits: stringOf(data["knownLimits"]),
			Branch:      stringOf(data["branch"]),
			Note:        stringOf(data["note"]),
		}
		if v, ok := data["round"].(float64); ok {
			c.Round = int(v)
		}
		// Result cards carry the acceptance id in data; the original card
		// message is itself the acceptance (legacy layout).
		acceptanceID := stringOf(data["acceptanceId"])
		if acceptanceID == "" {
			acceptanceID = m.ID
		}
		if acc, found, err := a.store.GetAcceptance(ctx, acceptanceID); err == nil && found {
			if c.IssueID == "" {
				c.IssueID = acc.IssueID
			}
			if len(c.IssueIDs) == 0 {
				c.IssueIDs = acc.AllIssueIDs()
			}
			if c.Summary == "" {
				c.Summary = acc.Summary
			}
			if c.Branch == "" {
				c.Branch = acc.Branch
			}
			if len(c.Evidence) == 0 && acc.Evidence != "" {
				_ = json.Unmarshal([]byte(acc.Evidence), &c.Evidence)
			}
			if c.Round == 0 {
				c.Round = acc.Round
			}
			switch acc.Status {
			case shared.AcceptanceAccepted:
				c.Status = shared.CardApproved
			case shared.AcceptanceRejected:
				c.Status = shared.CardRejected
			case shared.AcceptanceWithdrawn:
				c.Status = shared.CardWithdrawn
			case shared.AcceptanceSuperseded:
				c.Status = shared.CardSuperseded
			default:
				c.Status = shared.CardPending
			}
		}
		if c.IssueID != "" {
			if req, found, err := a.store.GetIssue(ctx, c.IssueID); err == nil && found && strings.TrimSpace(req.Title) != "" {
				c.Title = truncateCardTitle("验收：" + req.Title)
			}
		}
		// The Boss decision lives in the same conversation stream as a decision
		// message referencing this card: it carries the note / reject reason and
		// is the fallback status when the acceptance row is gone (legacy).
		if c.Note == "" {
			if dec, found, derr := a.store.DecisionForRef(ctx, m.ID); derr == nil && found {
				if dd, perr := rooms.ParseDecision(dec.Data); perr == nil {
					c.Note = strings.TrimSpace(dd.Note)
					if c.Status == shared.CardPending {
						if dd.Decision == shared.DecisionApproved {
							c.Status = shared.CardApproved
						} else {
							c.Status = shared.CardRejected
						}
					}
				}
			}
		}
		if c.Title == "" {
			if c.Summary != "" {
				c.Title = truncateCardTitle("验收：" + c.Summary)
			} else {
				c.Title = "验收请求"
			}
		}
		return c
	case shared.MessageMeetingRequest:
		data := cardDataMap(m.Data)
		c := &shared.Card{
			Kind:           shared.CardMeetingRequest,
			ID:             m.ID,
			Status:         shared.CardPending,
			MeetingID:      stringOf(data["meetingId"]),
			Title:          truncateCardTitle(stringOf(data["title"])),
			Agenda:         stringOf(data["agenda"]),
			ParticipantIDs: stringSliceOf(data["participantIds"]),
			ProjectID:      stringOf(data["projectId"]),
			IssueID:        stringOf(data["issueId"]),
		}
		if c.MeetingID != "" {
			if mtg, found, err := a.store.GetMeeting(ctx, c.MeetingID); err == nil && found {
				if c.Title == "" {
					c.Title = truncateCardTitle(mtg.Title)
				}
				if c.Agenda == "" {
					c.Agenda = mtg.Agenda
				}
				switch mtg.Status {
				case shared.MeetingOpen, shared.MeetingClosed:
					c.Status = shared.CardConfirmed
				case shared.MeetingCancelled:
					c.Status = shared.CardDeclined
				default:
					c.Status = shared.CardPending
				}
			}
		}
		if c.Title == "" {
			c.Title = truncateCardTitle(strings.TrimSpace(m.Content.PlainText()))
		}
		return c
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
// it authored (approval_request / acceptance / meeting_request). Read-only;
// used by the delivery envelope's pending_cards field.
func (a *App) PendingCards(ctx context.Context, agentID string) ([]shared.Card, error) {
	msgs, err := a.store.AuthorMessagesByKinds(ctx, agentID, []string{
		shared.MessageApprovalRequest, shared.MessageAcceptance, shared.MessageMeetingRequest,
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
// status changed (decision / meeting confirm / close). The messages row itself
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

// MeetingRequestCardMessage finds the leader-room meeting_request card message
// belonging to a meeting (meeting_request cards exist only for leader-created
// requests; meeting_create has none).
func (a *App) MeetingRequestCardMessage(ctx context.Context, meeting shared.Meeting) (shared.Message, bool, error) {
	if meeting.CreatedBy == "" {
		return shared.Message{}, false, nil
	}
	creator, found, err := a.store.GetAgent(ctx, meeting.CreatedBy)
	if err != nil {
		return shared.Message{}, false, internal(err)
	}
	if !found || creator.Role != shared.RoleLeader {
		return shared.Message{}, false, nil
	}
	room, ok, err := a.store.LeaderRoomForAgent(ctx, creator.ID)
	if err != nil {
		return shared.Message{}, false, internal(err)
	}
	if !ok {
		return shared.Message{}, false, nil
	}
	msgs, err := a.store.MessagesAfter(ctx, room.ID, "", 0, 1000)
	if err != nil {
		return shared.Message{}, false, internal(err)
	}
	var hit shared.Message
	var foundHit bool
	for _, m := range msgs {
		if m.Kind != shared.MessageMeetingRequest {
			continue
		}
		if stringOf(cardDataMap(m.Data)["meetingId"]) == meeting.ID {
			hit = m
			foundHit = true
		}
	}
	if !foundHit {
		return shared.Message{}, false, nil
	}
	return hit, true, nil
}
