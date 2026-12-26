package sqlite

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestMessageContentRoundTrip proves the messages.content column stores the
// JSON content array (text strings and card objects) and reads it back
// unchanged, replacing the old text column.
func TestMessageContentRoundTrip(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()

	// Schema: messages has content and no text column.
	rows, err := db.Query(`SELECT name FROM pragma_table_info('messages')`)
	if err != nil {
		t.Fatalf("table_info messages: %v", err)
	}
	cols := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan column: %v", err)
		}
		cols[name] = true
	}
	_ = rows.Close()
	if !cols["content"] {
		t.Fatalf("messages.content column missing: %v", cols)
	}
	if cols["text"] {
		t.Fatalf("messages.text column should be gone: %v", cols)
	}
	if cols["reference"] {
		t.Fatalf("messages.reference column should be gone: %v", cols)
	}

	now := "2026-01-01T00:00:00Z"
	if err := s.CreateRoom(ctx, shared.Room{
		ID: "room_c", Kind: shared.RoomLeader, Title: "L", Status: shared.RoomOpen, CreatedAt: now,
	}, nil); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	base := shared.Message{
		RoomID: "room_c", AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
		Kind: shared.MessageText, Mentions: json.RawMessage("[]"), CreatedAt: now,
	}

	textOnly := base
	textOnly.ID, textOnly.Seq = "msg_c1", 1
	textOnly.Content = shared.Content{shared.TextPart("你好")}

	withLink := base
	withLink.ID, withLink.Seq = "msg_c2", 2
	withLink.Content = shared.Content{shared.TextPart("看图"), shared.LinkPart("https://example.com")}

	empty := base
	empty.ID, empty.Seq = "msg_c3", 3

	for _, m := range []shared.Message{textOnly, withLink, empty} {
		if err := s.InsertMessage(ctx, m); err != nil {
			t.Fatalf("InsertMessage %s: %v", m.ID, err)
		}
	}

	// The stored column holds the raw JSON content array.
	for id, want := range map[string]string{
		textOnly.ID: `["你好"]`,
		withLink.ID: `["看图",{"type":"link","url":"https://example.com"}]`,
		empty.ID:    `[]`,
	} {
		var raw string
		if err := s.queryRow(ctx, `SELECT content FROM messages WHERE id = ?`, id).Scan(&raw); err != nil {
			t.Fatalf("read raw content %s: %v", id, err)
		}
		if raw != want {
			t.Fatalf("stored content %s = %s, want %s", id, raw, want)
		}
	}

	gotText, found, err := s.GetMessage(ctx, textOnly.ID)
	if err != nil || !found {
		t.Fatalf("GetMessage textOnly: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(gotText.Content, textOnly.Content) {
		t.Fatalf("textOnly content = %#v, want %#v", gotText.Content, textOnly.Content)
	}

	gotLink, found, err := s.GetMessage(ctx, withLink.ID)
	if err != nil || !found {
		t.Fatalf("GetMessage withLink: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(gotLink.Content, withLink.Content) {
		t.Fatalf("withLink content = %#v, want %#v", gotLink.Content, withLink.Content)
	}
	if gotLink.Content.PlainText() != "看图" || !gotLink.Content.HasObject() {
		t.Fatalf("withLink helpers: PlainText=%q HasObject=%v", gotLink.Content.PlainText(), gotLink.Content.HasObject())
	}
	gotEmpty, found, err := s.GetMessage(ctx, empty.ID)
	if err != nil || !found || len(gotEmpty.Content) != 0 {
		t.Fatalf("empty content = %#v found=%v err=%v", gotEmpty.Content, found, err)
	}

	// MessagesAfter returns rows in seq order with content intact.
	page, err := s.MessagesAfter(ctx, "room_c", "", 0, 10)
	if err != nil {
		t.Fatalf("MessagesAfter: %v", err)
	}
	if len(page) != 3 || !reflect.DeepEqual(page[0].Content, textOnly.Content) || !reflect.DeepEqual(page[1].Content, withLink.Content) {
		t.Fatalf("MessagesAfter content = %+v", page)
	}

	// UpdateMessageContent rewrites content + data in place.
	updated := shared.Content{
		shared.TextPart("已更新"),
		shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "请确认"}),
	}
	if err := s.UpdateMessageContent(ctx, withLink.ID, updated, json.RawMessage(`{"note":"ok"}`)); err != nil {
		t.Fatalf("UpdateMessageContent: %v", err)
	}
	gotUpdated, found, err := s.GetMessage(ctx, withLink.ID)
	if err != nil || !found {
		t.Fatalf("GetMessage updated: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(gotUpdated.Content, updated) || string(gotUpdated.Data) != `{"note":"ok"}` {
		t.Fatalf("updated message = content:%#v data:%s", gotUpdated.Content, gotUpdated.Data)
	}
}

// TestRequestDecisionRoundTrip proves the request_decisions table stores and
// reads the new request/decision state on a fresh schema.
func TestRequestDecisionRoundTrip(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()
	now := "2026-01-01T00:00:00Z"
	if err := s.CreateRoom(ctx, shared.Room{
		ID: "room_rd", Kind: shared.RoomLeader, Title: "L", Status: shared.RoomOpen, CreatedAt: now,
	}, nil); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	for _, m := range []shared.Message{
		{ID: "msg_req", RoomID: "room_rd", Seq: 1, AuthorID: "leader-1", AuthorKind: shared.AuthorLeader,
			Kind: shared.MessageText, Content: shared.Content{shared.TextPart("请批"), shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b"})},
			Mentions: json.RawMessage("[]"), CreatedAt: now},
		{ID: "msg_dec", RoomID: "room_rd", Seq: 2, AuthorID: "boss", AuthorKind: shared.AuthorBoss,
			Kind: shared.MessageText, Content: shared.Content{shared.TextPart("同意"), shared.DecisionPart(shared.DecisionContent{Request: "msg_req", Approve: true})},
			Mentions: json.RawMessage("[]"), CreatedAt: now},
	} {
		if err := s.InsertMessage(ctx, m); err != nil {
			t.Fatalf("InsertMessage %s: %v", m.ID, err)
		}
	}
	rec := shared.RequestDecisionRecord{
		RequestMessageID: "msg_req", DecisionMessageID: "msg_dec", Status: shared.RequestStatusApproved,
		Approve: true, DecidedBy: shared.RequestActor{ID: "boss", Name: "Boss", Role: shared.RoleBoss, IsBoss: true},
		DecidedAt: now, Reason: "ok", Result: shared.RequestResult{Label: "done", RefID: "iss_1", URL: "/issues/iss_1"},
		UpdatedAt: now,
	}
	if err := s.InsertRequestDecision(ctx, rec); err != nil {
		t.Fatalf("InsertRequestDecision: %v", err)
	}
	got, found, err := s.GetRequestDecision(ctx, "msg_req")
	if err != nil || !found {
		t.Fatalf("GetRequestDecision: found=%v err=%v", found, err)
	}
	if got.RequestMessageID != rec.RequestMessageID || got.DecisionMessageID != rec.DecisionMessageID ||
		got.Status != rec.Status || !got.Approve || got.DecidedBy.ID != "boss" || !got.DecidedBy.IsBoss ||
		got.Reason != "ok" || got.Result.Label != "done" || got.Result.RefID != "iss_1" || got.Result.URL != "/issues/iss_1" ||
		got.UpdatedAt != now {
		t.Fatalf("GetRequestDecision = %+v", got)
	}
	updated := shared.RequestResult{Label: "verified"}
	changed, err := s.UpdateRequestDecisionResult(ctx, "msg_req", updated, "2026-01-02T00:00:00Z")
	if err != nil || !changed {
		t.Fatalf("UpdateRequestDecisionResult changed=%v err=%v", changed, err)
	}
	got, _, _ = s.GetRequestDecision(ctx, "msg_req")
	if got.Result.Label != "verified" || got.Result.RefID != "" || got.UpdatedAt != "2026-01-02T00:00:00Z" {
		t.Fatalf("request decision after result update = %+v", got)
	}
	if _, found, err := s.GetRequestDecision(ctx, "msg_dec"); err != nil || found {
		t.Fatalf("decision message unexpectedly has a decision row: found=%v err=%v", found, err)
	}
}
