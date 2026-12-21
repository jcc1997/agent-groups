package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// F2 I1/I4 storage contract (schema v10: failure_class + requeued_at):
// failure classification and manual requeue keep the original row
// id/seq/message_ids/created_at, stamp requeued_at and reset the retry budget
// (req_20261220T034101_2ece041d).
func TestDeliveryFailureClassAndRequeue(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	s := db.NewStore()
	ctx := context.Background()
	createdAt := time.Now().UTC().Format(time.RFC3339)

	row, err := s.InsertDeliveryWithSeq(ctx, shared.Delivery{
		ID: "dlv-1", AgentID: "ag-1", RoomID: "room-1", MessageIDs: `["msg-1"]`,
		RequestedMode: "followup", Status: shared.DeliveryPending, CreatedAt: createdAt,
	})
	if err != nil || row.Seq != 1 {
		t.Fatalf("insert = %+v err=%v, want seq 1", row, err)
	}
	if _, found, err := s.GetDelivery(ctx, "dlv-missing"); err != nil || found {
		t.Fatalf("GetDelivery(missing) found=%v err=%v, want false/nil", found, err)
	}

	if err := s.FinalizeDeliveryFailure(ctx, "dlv-1", "abandoned", "retry budget exhausted"); err != nil {
		t.Fatalf("FinalizeDeliveryFailure: %v", err)
	}
	got, found, err := s.GetDelivery(ctx, "dlv-1")
	if err != nil || !found {
		t.Fatalf("GetDelivery after failure: found=%v err=%v", found, err)
	}
	if got.Status != shared.DeliveryFailed || got.FailureClass != "abandoned" || got.LastError != "retry budget exhausted" {
		t.Fatalf("failed row = %+v, want failed/abandoned with reason", got)
	}
	if got.RequeuedAt != "" {
		t.Fatalf("failed row RequeuedAt = %q, want empty before requeue", got.RequeuedAt)
	}

	beforeRequeue := time.Now().UTC().Add(-time.Second)
	ok, err := s.RequeueDelivery(ctx, "dlv-1")
	if err != nil || !ok {
		t.Fatalf("RequeueDelivery = %v err=%v, want true/nil", ok, err)
	}
	got, _, err = s.GetDelivery(ctx, "dlv-1")
	if err != nil {
		t.Fatalf("GetDelivery after requeue: %v", err)
	}
	if got.Status != shared.DeliveryPending || got.FailureClass != "" || got.LastError != "" || got.Attempts != 0 {
		t.Fatalf("requeued row = %+v, want pending with a fresh budget", got)
	}
	if got.ID != "dlv-1" || got.Seq != 1 || got.MessageIDs != `["msg-1"]` {
		t.Fatalf("requeue changed identity: %+v", got)
	}
	if got.CreatedAt != createdAt {
		t.Fatalf("requeue changed createdAt: %q -> %q, want original preserved", createdAt, got.CreatedAt)
	}
	requeuedAt, err := time.Parse(time.RFC3339, got.RequeuedAt)
	if err != nil || got.RequeuedAt == "" || requeuedAt.Before(beforeRequeue.Add(-time.Second)) {
		t.Fatalf("requeued row RequeuedAt = %q err=%v, want now", got.RequeuedAt, err)
	}

	if ok, err := s.RequeueDelivery(ctx, "dlv-1"); err != nil || ok {
		t.Fatalf("second RequeueDelivery = %v err=%v, want false/nil (not failed)", ok, err)
	}
	if err := s.FinalizeDelivery(ctx, "dlv-1", shared.DeliveryApplied, "followup", ""); err != nil {
		t.Fatalf("FinalizeDelivery applied: %v", err)
	}
	if ok, err := s.RequeueDelivery(ctx, "dlv-1"); err != nil || ok {
		t.Fatalf("RequeueDelivery(applied) = %v err=%v, want false/nil", ok, err)
	}
}
