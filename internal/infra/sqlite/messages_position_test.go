package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestMessagesBeforeAroundThreadFilter(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()
	now := "2026-01-01T00:00:00Z"
	if err := s.CreateRoom(ctx, shared.Room{
		ID: "room_pos", Kind: shared.RoomLeader, Title: "L", Status: shared.RoomOpen, CreatedAt: now,
	}, nil); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	// 1 main rootA, 2 reply rootA, 3 main rootB, 4 reply rootA, 5 main, 6 reply rootB.
	threadRoots := []string{"", "rootA", "", "rootA", "", "rootB"}
	for i, tr := range threadRoots {
		m := shared.Message{
			ID: "msg_pos_" + string(rune('1'+i)), RoomID: "room_pos", ThreadRootID: tr, Seq: int64(i + 1),
			AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
			Content: shared.TextContent("m"), Kind: shared.MessageText, CreatedAt: now,
		}
		if err := s.InsertMessage(ctx, m); err != nil {
			t.Fatalf("InsertMessage %d: %v", i+1, err)
		}
	}
	seqs := func(msgs []shared.Message) []int64 {
		out := make([]int64, len(msgs))
		for i, m := range msgs {
			out[i] = m.Seq
		}
		return out
	}
	equal := func(got, want []int64) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	check := func(name string, msgs []shared.Message, err error, want ...int64) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !equal(seqs(msgs), want) {
			t.Fatalf("%s seqs = %v, want %v", name, seqs(msgs), want)
		}
	}

	// MessagesAfter empty-thread returns the room timeline (main + replies);
	// non-empty restricts to thread replies.
	msgs, err := s.MessagesAfter(ctx, "room_pos", "", 0, 10)
	check("after room", msgs, err, 1, 2, 3, 4, 5, 6)
	msgs, err = s.MessagesAfter(ctx, "room_pos", "rootA", 1, 10)
	check("after threadA", msgs, err, 2, 4)

	// MessagesBefore: newest before boundary, ascending; empty/limit edge cases.
	msgs, err = s.MessagesBefore(ctx, "room_pos", "", 5, 2)
	check("before 5 limit2", msgs, err, 3, 4)
	msgs, err = s.MessagesBefore(ctx, "room_pos", "", 7, 3)
	check("before 7 limit3", msgs, err, 4, 5, 6)
	msgs, err = s.MessagesBefore(ctx, "room_pos", "", 1, 3)
	check("before 1", msgs, err)
	msgs, err = s.MessagesBefore(ctx, "room_pos", "rootA", 5, 1)
	check("before threadA", msgs, err, 4)

	// MessagesAround: anchor included, roughly half before/after, fills from the
	// available side at edges, and honours thread filter.
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 3, 3)
	check("around 3 limit3", msgs, err, 2, 3, 4)
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 1, 4)
	check("around 1 limit4", msgs, err, 1, 2, 3, 4)
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 6, 4)
	check("around 6 limit4", msgs, err, 3, 4, 5, 6)
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 4, 5)
	check("around 4 limit5", msgs, err, 2, 3, 4, 5, 6)
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 3, 1)
	check("around 3 limit1", msgs, err, 3)
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 10, 3)
	check("around beyond end", msgs, err, 4, 5, 6)
	msgs, err = s.MessagesAround(ctx, "room_pos", "", 0, 3)
	check("around before start", msgs, err, 1, 2, 3)
	msgs, err = s.MessagesAround(ctx, "room_pos", "rootA", 4, 2)
	check("around threadA limit2 at end", msgs, err, 2, 4)
	msgs, err = s.MessagesAround(ctx, "room_pos", "rootA", 2, 3)
	check("around threadA start", msgs, err, 2, 4)
}
