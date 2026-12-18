package delivery

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestRenderEnvelope(t *testing.T) {
	msgs := []shared.Message{
		{ID: "msg_1", RoomID: "room_1", Seq: 1, AuthorKind: shared.AuthorBoss, AuthorID: "boss", Text: "hello", Kind: shared.MessageText},
		{ID: "msg_2", RoomID: "room_1", Seq: 2, AuthorKind: shared.AuthorLeader, AuthorID: "ag_1", Text: "hi", Kind: shared.MessageText,
			Data: []byte(`{"action":"a"}`)},
	}
	text := RenderEnvelope(msgs, nil, nil)
	for _, want := range []string{
		"room: room_1", "latest_seq=2", "unread=2", "#1 [text] boss: hello", "#2 [text] ag_1: hi",
		`data={"action":"a"}`, "room_say", "no_reply",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("envelope missing %q:\n%s", want, text)
		}
	}
	if len(CoalesceMessageIDs(msgs)) != 2 {
		t.Fatalf("message ids = %v", CoalesceMessageIDs(msgs))
	}
}

func TestRenderEnvelopeNoticesAndPendingCards(t *testing.T) {
	notices := []shared.Notice{
		{ID: "not_1", Kind: "approval.resolved", Payload: []byte(`{"decision":"approved"}`)},
	}
	cards := []shared.Card{{Kind: shared.CardApproval, ID: "msg_card", Status: shared.CardPending, Title: "Approve file edit"}}
	text := RenderEnvelope(nil, notices, cards)
	for _, want := range []string{
		"pending_cards: 1", "kind=approval", "id=msg_card", "status=pending", "Approve file edit",
		"pending_notices: 1", "notice not_1", "approval.resolved",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("envelope missing %q:\n%s", want, text)
		}
	}
}

func TestAuthorLabel(t *testing.T) {
	if got := AuthorLabel(shared.Message{AuthorKind: shared.AuthorBoss, AuthorID: "x"}); got != "boss" {
		t.Fatalf("boss label = %q", got)
	}
	if got := AuthorLabel(shared.Message{AuthorKind: shared.AuthorLeader, AuthorID: "ag_1"}); got != "ag_1" {
		t.Fatalf("agent label = %q", got)
	}
}

func TestRenderEnvelopeStripsImagePayloads(t *testing.T) {
	msgs := []shared.Message{
		{ID: "msg_1", RoomID: "room_1", Seq: 1, AuthorKind: shared.AuthorBoss, AuthorID: "boss", Kind: shared.MessageText,
			Data: []byte(`{"images":["data:image/png;base64,AAAA"],"note":"caption"}`)},
		{ID: "msg_2", RoomID: "room_1", Seq: 2, AuthorKind: shared.AuthorBoss, AuthorID: "boss", Kind: shared.MessageText,
			Data: []byte(`{"images":["data:image/png;base64,AAAA"]}`)},
	}
	text := RenderEnvelope(msgs, nil, nil)
	if strings.Contains(text, "base64") || strings.Contains(text, "data:image") {
		t.Fatalf("envelope leaked image payload:\n%s", text)
	}
	if !strings.Contains(text, `data={"note":"caption"}`) {
		t.Fatalf("envelope dropped non-image data:\n%s", text)
	}
	if got := strings.Count(text, "[images: 1]"); got != 2 {
		t.Fatalf("image markers = %d, want 2:\n%s", got, text)
	}
}
