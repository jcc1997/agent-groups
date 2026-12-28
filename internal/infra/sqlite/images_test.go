package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// TestSetImageReferenceFirstReferenceWins pins the conditional UPDATE: only an
// unbound image (empty room_id) is bound, and later references never move it to
// another room or replace the first message id.
func TestSetImageReferenceFirstReferenceWins(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()
	img := shared.Image{
		ID: "img_cond", SHA256: "sha-cond", Size: 10, ContentType: "image/png",
		CreatedBy: "agent-a", CreatedAt: "2026-01-01T00:00:00Z",
	}
	if err := s.InsertImage(ctx, img); err != nil {
		t.Fatalf("InsertImage: %v", err)
	}
	if err := s.SetImageReference(ctx, img.ID, "room-a", "msg-a"); err != nil {
		t.Fatalf("first SetImageReference: %v", err)
	}
	if err := s.SetImageReference(ctx, img.ID, "room-b", "msg-b"); err != nil {
		t.Fatalf("second SetImageReference: %v", err)
	}
	got, found, err := s.GetImage(ctx, img.ID)
	if err != nil || !found {
		t.Fatalf("GetImage: found=%v err=%v", found, err)
	}
	if got.RoomID != "room-a" || got.MessageID != "msg-a" {
		t.Fatalf("binding after second reference = room %q msg %q, want room-a/msg-a", got.RoomID, got.MessageID)
	}
}

// TestSetImageReferenceConcurrentFirstWins checks concurrent conditional binds
// through immediate write transactions: every call succeeds without SQLITE_BUSY
// and exactly one room/message pair wins and stays put.
func TestSetImageReferenceConcurrentFirstWins(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()
	img := shared.Image{
		ID: "img_race", SHA256: "sha-race", Size: 10, ContentType: "image/png",
		CreatedBy: "agent-a", CreatedAt: "2026-01-01T00:00:00Z",
	}
	if err := s.InsertImage(ctx, img); err != nil {
		t.Fatalf("InsertImage: %v", err)
	}
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = s.WithTx(ctx, func(q ports.Queries) error {
				return q.SetImageReference(ctx, img.ID, fmt.Sprintf("room-%d", i), fmt.Sprintf("msg-%d", i))
			})
		}(i)
	}
	close(start)
	wg.Wait()
	for i, werr := range errs {
		if werr != nil {
			t.Fatalf("goroutine %d SetImageReference: %v", i, werr)
		}
	}
	got, found, err := s.GetImage(ctx, img.ID)
	if err != nil || !found {
		t.Fatalf("GetImage: found=%v err=%v", found, err)
	}
	// The room/message pair must come from the same winning writer.
	ok := false
	for i := 0; i < n; i++ {
		if got.RoomID == fmt.Sprintf("room-%d", i) && got.MessageID == fmt.Sprintf("msg-%d", i) {
			ok = true
			break
		}
	}
	if !ok {
		t.Fatalf("concurrent binding = room %q msg %q, not a single writer's pair", got.RoomID, got.MessageID)
	}
}
