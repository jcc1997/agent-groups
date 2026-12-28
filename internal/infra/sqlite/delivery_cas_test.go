package sqlite

import (
	"fmt"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
)

// CODE-10 store-level terminal guards: applied/failed rows are immutable for
// delivery writes so a late send result cannot overwrite a cancelled row and a
// cancellation cannot overwrite an applied row.
func TestDeliveryFinalizeTerminalGuards(t *testing.T) {
	s, ctx := m65NewStore(t)

	// pending → applied wins; a later failure/cancel CAS must not overwrite it.
	if err := s.InsertDelivery(ctx, m65Delivery("d-applied", "agent-a", shared.DeliveryPending)); err != nil {
		t.Fatalf("insert applied row: %v", err)
	}
	if changed, err := s.FinalizeDeliveryCAS(ctx, "d-applied", shared.DeliveryApplied, "followup", ""); err != nil || !changed {
		t.Fatalf("FinalizeDeliveryCAS pending→applied = %v, %v; want true, nil", changed, err)
	}
	if changed, err := s.FinalizeDeliveryFailureCAS(ctx, "d-applied", "deferred", "site changed"); err != nil || changed {
		t.Fatalf("FinalizeDeliveryFailureCAS on applied = %v, %v; want false, nil", changed, err)
	}
	if err := s.FinalizeDeliveryFailure(ctx, "d-applied", "deferred", "site changed"); err != nil {
		t.Fatalf("FinalizeDeliveryFailure on applied: %v", err)
	}
	if err := s.UpdateDelivery(ctx, "d-applied", shared.DeliveryPending, "", false, "retry"); err != nil {
		t.Fatalf("UpdateDelivery on applied: %v", err)
	}
	if err := s.FinalizeDelivery(ctx, "d-applied", shared.DeliveryDispatched, "", ""); err != nil {
		t.Fatalf("FinalizeDelivery(dispatched) on applied: %v", err)
	}
	got, _, err := s.GetDelivery(ctx, "d-applied")
	if err != nil || got.Status != shared.DeliveryApplied || got.LastError != "" || got.FailureClass != "" {
		t.Fatalf("applied row mutated: %+v err=%v", got, err)
	}

	// pending → failed (cancel) wins; a later applied/dispatch/pending update
	// must not overwrite it.
	if err := s.InsertDelivery(ctx, m65Delivery("d-failed", "agent-b", shared.DeliveryPending)); err != nil {
		t.Fatalf("insert failed row: %v", err)
	}
	if changed, err := s.FinalizeDeliveryFailureCAS(ctx, "d-failed", "deferred", "site changed"); err != nil || !changed {
		t.Fatalf("FinalizeDeliveryFailureCAS pending→failed = %v, %v; want true, nil", changed, err)
	}
	if changed, err := s.FinalizeDeliveryCAS(ctx, "d-failed", shared.DeliveryApplied, "followup", ""); err != nil || changed {
		t.Fatalf("FinalizeDeliveryCAS(applied) on failed = %v, %v; want false, nil", changed, err)
	}
	if err := s.FinalizeDelivery(ctx, "d-failed", shared.DeliveryApplied, "followup", ""); err != nil {
		t.Fatalf("FinalizeDelivery(applied) on failed: %v", err)
	}
	if err := s.FinalizeDelivery(ctx, "d-failed", shared.DeliveryDispatched, "", ""); err != nil {
		t.Fatalf("FinalizeDelivery(dispatched) on failed: %v", err)
	}
	if err := s.UpdateDelivery(ctx, "d-failed", shared.DeliveryPending, "", false, "retry"); err != nil {
		t.Fatalf("UpdateDelivery on failed: %v", err)
	}
	got, _, err = s.GetDelivery(ctx, "d-failed")
	if err != nil || got.Status != shared.DeliveryFailed || got.LastError != "site changed" || got.FailureClass != "deferred" {
		t.Fatalf("failed row mutated: %+v err=%v", got, err)
	}

	// A failed row may still be re-classified to abandoned (dead-letter) by the
	// legacy FinalizeDeliveryFailure, while an applied row may not.
	if err := s.FinalizeDeliveryFailure(ctx, "d-failed", "abandoned", "dead-lettered"); err != nil {
		t.Fatalf("FinalizeDeliveryFailure failed→abandoned: %v", err)
	}
	got, _, _ = s.GetDelivery(ctx, "d-failed")
	if got.Status != shared.DeliveryFailed || got.FailureClass != "abandoned" || got.LastError != "dead-lettered" {
		t.Fatalf("failed→abandoned update not applied: %+v", got)
	}

	// Requeue is the only way out of failed; after requeue finalisation works.
	if ok, err := s.RequeueDelivery(ctx, "d-failed"); err != nil || !ok {
		t.Fatalf("RequeueDelivery: ok=%v err=%v", ok, err)
	}
	if changed, err := s.FinalizeDeliveryCAS(ctx, "d-failed", shared.DeliveryApplied, "followup", ""); err != nil || !changed {
		t.Fatalf("FinalizeDeliveryCAS after requeue = %v, %v; want true, nil", changed, err)
	}
}

// TestDeliveryFinalizeCASConcurrentWinner: when applied and failed race on the
// same pending row exactly one wins and the row stays in that terminal state.
func TestDeliveryFinalizeCASConcurrentWinner(t *testing.T) {
	s, ctx := m65NewStore(t)
	const n = 24
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("d-race-%d", i)
		if err := s.InsertDelivery(ctx, m65Delivery(id, "agent-race", shared.DeliveryPending)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
		var wg sync.WaitGroup
		var applied, failed bool
		var aerr, ferr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			applied, aerr = s.FinalizeDeliveryCAS(ctx, id, shared.DeliveryApplied, "followup", "")
		}()
		go func() {
			defer wg.Done()
			failed, ferr = s.FinalizeDeliveryFailureCAS(ctx, id, "deferred", "site changed")
		}()
		wg.Wait()
		if aerr != nil || ferr != nil {
			t.Fatalf("%s: errors applied=%v failed=%v", id, aerr, ferr)
		}
		if applied == failed {
			t.Fatalf("%s: applied=%v failed=%v, want exactly one winner", id, applied, failed)
		}
		got, _, err := s.GetDelivery(ctx, id)
		if err != nil {
			t.Fatalf("%s: get: %v", id, err)
		}
		if applied && got.Status != shared.DeliveryApplied {
			t.Fatalf("%s: applied won but status=%q", id, got.Status)
		}
		if failed && (got.Status != shared.DeliveryFailed || got.LastError != "site changed") {
			t.Fatalf("%s: failed won but row=%+v", id, got)
		}
	}
}
