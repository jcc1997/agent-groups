package sqlite

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestMessageViewContextPersistenceAndLegacyRows proves the v100 messages
// schema stores Boss page context additively and reads rows that predate the
// new columns (SQL defaults) as empty strings.
func TestMessageViewContextPersistenceAndLegacyRows(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()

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
	for _, c := range []string{"view_id", "view_url"} {
		if !cols[c] {
			t.Fatalf("messages.%s column missing: %v", c, cols)
		}
	}

	now := "2026-01-01T00:00:00Z"
	if err := s.CreateRoom(ctx, shared.Room{
		ID: "room_v", Kind: shared.RoomLeader, Title: "L", Status: shared.RoomOpen, CreatedAt: now,
	}, nil); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	msg := shared.Message{
		ID: "msg_with_view", RoomID: "room_v", Seq: 1,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss, BossAuthored: true,
		ViewID: "view-1", ViewURL: "/projects/p1/issues/i1#task-1",
		Content: shared.TextContent("带上下文"), Kind: shared.MessageText,
		Mentions: json.RawMessage("[]"), CreatedAt: now,
	}
	if err := s.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	got, found, err := s.GetMessage(ctx, msg.ID)
	if err != nil || !found {
		t.Fatalf("GetMessage: found=%v err=%v", found, err)
	}
	if got.ViewID != "view-1" || got.ViewURL != "/projects/p1/issues/i1#task-1" || !got.BossAuthored {
		t.Fatalf("stored view context = %+v", got)
	}
	// MessagesByIDs/MessagesAfter share scanMessage/messageColumns.
	byIDs, err := s.MessagesByIDs(ctx, []string{msg.ID})
	if err != nil || len(byIDs) != 1 || byIDs[0].ViewURL != msg.ViewURL || byIDs[0].ViewID != msg.ViewID {
		t.Fatalf("MessagesByIDs view context = %+v err=%v", byIDs, err)
	}

	// Legacy row shape: raw insert omitting view_id/view_url uses the schema
	// defaults and scans safely as empty zero values.
	if _, err := db.Exec(`INSERT INTO messages (id, room_id, seq, author_id, author_kind, boss_authored, content, kind, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"msg_legacy", "room_v", 2, shared.BossMemberID, shared.AuthorBoss, 0, `["旧行"]`, shared.MessageText, now); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	legacy, found, err := s.GetMessage(ctx, "msg_legacy")
	if err != nil || !found {
		t.Fatalf("GetMessage legacy: found=%v err=%v", found, err)
	}
	if legacy.ViewID != "" || legacy.ViewURL != "" || legacy.BossAuthored {
		t.Fatalf("legacy row view context = %+v, want empty", legacy)
	}
	after, err := s.MessagesAfter(ctx, "room_v", "", 0, 10)
	if err != nil || len(after) != 2 || after[1].ViewURL != "" || after[1].ViewID != "" {
		t.Fatalf("MessagesAfter legacy = %+v err=%v", after, err)
	}
}
