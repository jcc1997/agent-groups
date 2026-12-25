package delivery

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestRenderEnvelope(t *testing.T) {
	msgs := []shared.Message{
		{ID: "msg_1", RoomID: "room_1", Seq: 1, AuthorKind: shared.AuthorBoss, AuthorID: "boss", Content: shared.TextContent("hello"), Kind: shared.MessageText},
		{ID: "msg_2", RoomID: "room_1", Seq: 2, AuthorKind: shared.AuthorLeader, AuthorID: "ag_1", Content: shared.TextContent("hi"), Kind: shared.MessageText,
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

// RenderContent joins text segments in order and renders card objects as
// short placeholders so nothing is lost in the delivery envelope.
func TestRenderContentPlaceholders(t *testing.T) {
	if got := RenderContent(shared.Content{shared.TextPart("你"), shared.TextPart("好")}); got != "你好" {
		t.Fatalf("text-only RenderContent = %q, want 你好", got)
	}

	msgs := []shared.Message{{
		ID: "msg_c", RoomID: "room_1", Seq: 1, AuthorKind: shared.AuthorBoss, AuthorID: "boss", Kind: shared.MessageText,
		Content: shared.Content{
			shared.TextPart("看图"),
			shared.LinkPart("https://example.com"),
			shared.ImagePart(shared.ImageContent{ID: "img_1"}),
			shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "请确认"}),
			shared.DecisionPart(shared.DecisionContent{Request: "msg_31", Approve: true}),
			shared.DecisionPart(shared.DecisionContent{Request: "msg_32", Approve: false}),
		},
	}}
	text := RenderEnvelope(msgs, nil, nil)
	want := "#1 [text] boss: 看图 [link: https://example.com] [image: img_1] [request: handback 请确认] [decision: msg_31 approve] [decision: msg_32 reject]"
	if !strings.Contains(text, want) {
		t.Fatalf("envelope missing %q:\n%s", want, text)
	}
}
