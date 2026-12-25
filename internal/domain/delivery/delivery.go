// Package delivery renders the delivery envelope pushed to an agent (D3 §2.6)
// and defines the coalescing/window rules. The queue itself lives in the
// application layer because it needs clocks and the runtime port.
package delivery

import (
	"fmt"
	"strconv"
	"strings"

	"agent-groups/internal/domain/shared"
)

// WindowMs is the default delivery window (D3 §5 delivery.windowMs).
const WindowMs = 1000

// BatchLimit is the maximum messages per delivery batch (D3 §5).
const BatchLimit = 20

// AuthorLabel renders a stable author label for the envelope.
func AuthorLabel(m shared.Message) string {
	switch m.AuthorKind {
	case shared.AuthorBoss:
		return "boss"
	case shared.AuthorSystem:
		return "system"
	}
	return m.AuthorID
}

// RenderEnvelope builds the system/context text delivered to an agent. It
// always ends with the reply-contract reminder (D3 §2.6). pending_cards are
// derived from the agent's authored card messages (CR-004; no todo storage).
func RenderEnvelope(messages []shared.Message, notices []shared.Notice, pendingCards []shared.Card) string {
	return RenderEnvelopeWithRoots(messages, notices, pendingCards, nil)
}

// RenderEnvelopeWithRoots is RenderEnvelope plus the root messages needed to
// render each threaded message line with its thread/root context (PRD 4.4).
func RenderEnvelopeWithRoots(messages []shared.Message, notices []shared.Notice, pendingCards []shared.Card, roots map[string]shared.Message) string {
	var b strings.Builder
	b.WriteString("[agent-groups delivery]\n")
	if len(pendingCards) > 0 {
		b.WriteString(fmt.Sprintf("pending_cards: %d\n", len(pendingCards)))
		for _, c := range pendingCards {
			fmt.Fprintf(&b, "- card kind=%s id=%s status=%s title=%s\n", c.Kind, c.ID, c.Status, c.Title)
		}
	}

	if len(messages) > 0 {
		byRoom := map[string][]shared.Message{}
		var order []string
		for _, m := range messages {
			if _, ok := byRoom[m.RoomID]; !ok {
				order = append(order, m.RoomID)
			}
			byRoom[m.RoomID] = append(byRoom[m.RoomID], m)
		}
		for _, roomID := range order {
			msgs := byRoom[roomID]
			thread := ""
			if msgs[0].ThreadRootID != "" {
				sameThread := true
				for _, m := range msgs[1:] {
					if m.ThreadRootID != msgs[0].ThreadRootID {
						sameThread = false
						break
					}
				}
				if sameThread {
					thread = " thread=" + msgs[0].ThreadRootID
				}
			}
			fmt.Fprintf(&b, "room: %s%s latest_seq=%d unread=%d\n", roomID, thread, msgs[len(msgs)-1].Seq, len(msgs))
			for _, m := range msgs {
				var line string
				if m.ThreadRootID != "" {
					rootSeq := m.ThreadRootID
					excerpt := "[message]"
					if root, ok := roots[m.ThreadRootID]; ok {
						rootSeq = strconv.FormatInt(root.Seq, 10)
						excerpt = threadRootExcerpt(root)
					}
					line = fmt.Sprintf("#%d %s 在 #%s「%s」的 thread 里：%s", m.Seq, AuthorLabel(m), rootSeq, excerpt, RenderContent(m.Content))
				} else {
					line = fmt.Sprintf("#%d [%s] %s: %s", m.Seq, m.Kind, AuthorLabel(m), RenderContent(m.Content))
				}
				if len(m.Data) > 0 && string(m.Data) != "{}" && string(m.Data) != "null" {
					line += " data=" + string(m.Data)
				}
				b.WriteString(line + "\n")
			}
		}
	}

	if len(notices) > 0 {
		b.WriteString(fmt.Sprintf("pending_notices: %d 条（inbox，详情用 notice_list/notice_read）\n", len(notices)))
		for _, n := range notices {
			fmt.Fprintf(&b, "- notice %s kind=%s payload=%s\n", n.ID, n.Kind, string(n.Payload))
		}
	}

	b.WriteString("note: 回复必须用 room_say；知会/审批卡也用 room_say；无需回复调用 no_reply。\n")
	return b.String()
}

// RenderContent renders a message content array for the delivery envelope:
// text segments are joined in order and typed objects become short
// placeholders so no part is lost.
func RenderContent(content shared.Content) string {
	var b strings.Builder
	prevObject := false
	for _, part := range content {
		var piece string
		isObject := part.Type != ""
		if isObject {
			piece = contentPlaceholder(part)
			if piece == "" {
				continue
			}
		} else {
			piece = part.Text
			if piece == "" {
				continue
			}
		}
		if b.Len() > 0 && (isObject || prevObject) && !endsWithSpace(b.String()) {
			b.WriteByte(' ')
		}
		b.WriteString(piece)
		prevObject = isObject
	}
	return b.String()
}

// threadRootExcerpt returns the short root-message opening shown in thread
// delivery lines: text parts joined, trimmed and truncated with "…" when long;
// card/object-only roots get a non-empty placeholder.
func threadRootExcerpt(root shared.Message) string {
	var text strings.Builder
	for _, part := range root.Content {
		if part.Type == "" {
			text.WriteString(part.Text)
		}
	}
	if joined := strings.TrimSpace(strings.Join(strings.Fields(text.String()), " ")); joined != "" {
		return truncateRunes(joined, 14)
	}
	if root.Kind != "" && root.Kind != shared.MessageText {
		return "[" + root.Kind + "]"
	}
	if rendered := strings.TrimSpace(RenderContent(root.Content)); rendered != "" {
		return truncateRunes(rendered, 14)
	}
	return "[message]"
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

func endsWithSpace(s string) bool {
	if s == "" {
		return true
	}
	switch s[len(s)-1] {
	case ' ', '\t', '\n', '\r':
		return true
	}
	return false
}

// contentPlaceholder is the short envelope representation of an object part.
func contentPlaceholder(part shared.ContentPart) string {
	switch part.Type {
	case shared.ContentTypeImage:
		target := ""
		if part.Image != nil {
			target = firstNonEmptyString(part.Image.URL, part.Image.ID)
		}
		if target == "" {
			return "[image]"
		}
		return "[image: " + target + "]"
	case shared.ContentTypeLink:
		url := ""
		if part.Link != nil {
			url = part.Link.URL
		}
		if url == "" {
			return "[link]"
		}
		return "[link: " + url + "]"
	case shared.ContentTypeRequest:
		req := part.Request
		if req == nil {
			return "[request]"
		}
		out := "[request: " + req.Kind
		if req.URL != "" {
			out += " " + req.URL
		}
		if req.Body != "" {
			out += " " + req.Body
		}
		return out + "]"
	case shared.ContentTypeDecision:
		dec := part.Decision
		if dec == nil {
			return "[decision]"
		}
		verdict := "reject"
		if dec.Approve {
			verdict = "approve"
		}
		return "[decision: " + dec.Request + " " + verdict + "]"
	}
	return "[" + part.Type + "]"
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// RenderNoticesOnly renders a notices-only push (idle inbox flush).
func RenderNoticesOnly(notices []shared.Notice) string {
	return RenderEnvelope(nil, notices, nil)
}

// CoalesceMessageIDs returns the message ids of a batch in order.
func CoalesceMessageIDs(msgs []shared.Message) []string {
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	return ids
}
