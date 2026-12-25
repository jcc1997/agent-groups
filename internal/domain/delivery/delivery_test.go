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
	// Legacy notice rows passed here must not render a second pending_notices
	// system: notices now flow through the unified idle notice push only.
	notices := []shared.Notice{
		{ID: "not_1", Kind: "approval.resolved", Payload: []byte(`{"decision":"approved"}`)},
	}
	cards := []shared.Card{{Kind: shared.CardApproval, ID: "msg_card", Status: shared.CardPending, Title: "Approve file edit"}}
	text := RenderEnvelope(nil, notices, cards)
	for _, want := range []string{
		"pending_cards: 1", "kind=approval", "id=msg_card", "status=pending", "Approve file edit",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("envelope missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"pending_notices", "notice not_1", "approval.resolved"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("envelope still contains legacy notice content %q:\n%s", unwanted, text)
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

// Thread delivery lines carry their own thread id + root opening (truncated
// text, or a non-empty placeholder for card-only roots); main lines stay in
// their existing format.
func TestRenderEnvelopeThreadLines(t *testing.T) {
	rootText := shared.Message{
		ID: "msg_root", RoomID: "room_1", Seq: 12, AuthorID: "ag_z", AuthorKind: shared.AuthorLeader,
		Kind: shared.MessageText, Content: shared.TextContent("Frame 写好了，请按这个方案开始做"),
	}
	rootCard := shared.Message{
		ID: "msg_root2", RoomID: "room_1", Seq: 12, AuthorID: "ag_z", AuthorKind: shared.AuthorLeader,
		Kind: shared.MessageApprovalRequest, Content: shared.Content{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "请确认"})},
	}
	msgs := []shared.Message{
		{ID: "msg_t1", RoomID: "room_1", ThreadRootID: "msg_root", Seq: 15, AuthorID: "ag_x", AuthorKind: shared.AuthorLeader,
			Kind: shared.MessageText, Content: shared.TextContent("好，改完了")},
		{ID: "msg_main", RoomID: "room_1", Seq: 16, AuthorID: "boss", AuthorKind: shared.AuthorBoss,
			Kind: shared.MessageText, Content: shared.TextContent("hello")},
		{ID: "msg_t2", RoomID: "room_1", ThreadRootID: "msg_root2", Seq: 17, AuthorID: "ag_y", AuthorKind: shared.AuthorNiuma,
			Kind: shared.MessageText, Content: shared.TextContent("收到")},
	}
	text := RenderEnvelopeWithRoots(msgs, nil, nil, map[string]shared.Message{
		"msg_root": rootText, "msg_root2": rootCard,
	})
	for _, want := range []string{
		"#15 ag_x 在 #12「Frame 写好了，请按这个…」的 thread 里：好，改完了",
		"#16 [text] boss: hello",
		"#17 ag_y 在 #12「[approval_request]」的 thread 里：收到",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("thread envelope missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "thread=") {
		t.Fatalf("mixed-thread batch must not rely on room header thread=:\n%s", text)
	}
}

// A truthy thread hint alone must not suppress per-line context when every
// message is in the same thread.
func TestRenderEnvelopeSingleThreadHeaderAndLine(t *testing.T) {
	root := shared.Message{ID: "msg_root", RoomID: "room_1", Seq: 1, AuthorID: "boss", AuthorKind: shared.AuthorBoss,
		Kind: shared.MessageText, Content: shared.TextContent("短根消息")}
	msg := shared.Message{ID: "msg_t", RoomID: "room_1", ThreadRootID: "msg_root", Seq: 2, AuthorID: "ag_a", AuthorKind: shared.AuthorNiuma,
		Kind: shared.MessageText, Content: shared.TextContent("回复")}
	text := RenderEnvelopeWithRoots([]shared.Message{msg}, nil, nil, map[string]shared.Message{"msg_root": root})
	for _, want := range []string{"thread=msg_root", "#2 ag_a 在 #1「短根消息」的 thread 里：回复"} {
		if !strings.Contains(text, want) {
			t.Fatalf("same-thread envelope missing %q:\n%s", want, text)
		}
	}
}

func TestRenderEnvelopeBossAuthoredMarker(t *testing.T) {
	main := shared.Message{ID: "m1", RoomID: "room_1", Seq: 1, AuthorID: "cos", AuthorKind: shared.AuthorCoS,
		BossAuthored: true, Kind: shared.MessageText, Content: shared.TextContent("按钮放底部")}
	root := shared.Message{ID: "root", RoomID: "room_1", Seq: 1, AuthorID: "cos", AuthorKind: shared.AuthorCoS,
		BossAuthored: true, Kind: shared.MessageText, Content: shared.TextContent("根")}
	reply := shared.Message{ID: "m2", RoomID: "room_1", ThreadRootID: "root", Seq: 2, AuthorID: "cos", AuthorKind: shared.AuthorCoS,
		BossAuthored: true, Kind: shared.MessageText, Content: shared.TextContent("thread 里")}
	text := RenderEnvelopeWithRoots([]shared.Message{main, reply}, nil, nil, map[string]shared.Message{"root": root})
	if !strings.Contains(text, "#1 [text] cos（Boss 说的）: 按钮放底部") ||
		!strings.Contains(text, "#2 cos（Boss 说的） 在 #1「根」的 thread 里：thread 里") {
		t.Fatalf("Boss-authored envelope marker missing:\n%s", text)
	}
	// Non-CoS views clear the bool before rendering; false must emit no marker.
	main.BossAuthored = false
	plain := RenderEnvelopeWithRoots([]shared.Message{main}, nil, nil, nil)
	if strings.Contains(plain, "Boss") {
		t.Fatalf("unmarked envelope leaked Boss:\n%s", plain)
	}
}
