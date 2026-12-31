package app

import (
	"reflect"
	"testing"
)

// Pure in-memory tests for the resolved watermark prefix rule (issue #11,
// frame criterion 4). No SQLite, no App, no test environment setup.

func TestDeliveryCoordinatorResolvedPrefix(t *testing.T) {
	msg := func(id string, seq int64, resolved bool, resolvedBy ...string) resolvedPrefixMessage {
		return resolvedPrefixMessage{
			ID: id, Seq: seq, Visible: true, Resolved: resolved, ResolvedBy: resolvedBy,
		}
	}

	t.Run("contiguous prefix", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(0, []resolvedPrefixMessage{
			msg("m1", 1, true, "d1"),
			msg("m2", 2, true, "d1", "d2"),
			msg("m3", 3, true, "d3"),
		})
		if got.NewSeq != 3 || got.PrefixCount != 3 || got.Stopped != nil {
			t.Fatalf("outcome = %+v, want NewSeq=3 PrefixCount=3 Stopped=nil", got)
		}
		if want := []string{"d1", "d2", "d3"}; !reflect.DeepEqual(got.CoveredDeliveryIDs, want) {
			t.Fatalf("covered = %v, want %v (deduplicated)", got.CoveredDeliveryIDs, want)
		}
	})

	t.Run("stops at pending even when resolved", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(0, []resolvedPrefixMessage{
			msg("m1", 1, true, "d1"),
			{ID: "m2", Seq: 2, Visible: true, Resolved: true, Pending: true, ResolvedBy: []string{"d2"}},
			msg("m3", 3, true, "d3"),
		})
		if got.NewSeq != 1 || got.PrefixCount != 1 {
			t.Fatalf("outcome = %+v, want NewSeq=1 PrefixCount=1", got)
		}
		wantStop := &resolvedPrefixStop{Seq: 2, MessageID: "m2", Reason: resolvedStopPending}
		if !reflect.DeepEqual(got.Stopped, wantStop) {
			t.Fatalf("stopped = %+v, want %+v", got.Stopped, wantStop)
		}
		if want := []string{"d1"}; !reflect.DeepEqual(got.CoveredDeliveryIDs, want) {
			t.Fatalf("covered = %v, want %v (pending message's row must not be covered)", got.CoveredDeliveryIDs, want)
		}
	})

	t.Run("deferred is not resolved", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(0, []resolvedPrefixMessage{
			msg("m1", 1, true, "d1"),
			{ID: "m2", Seq: 2, Visible: true}, // failed/deferred: neither resolved nor pending
			msg("m3", 3, true, "d3"),
		})
		if got.NewSeq != 1 || got.PrefixCount != 1 {
			t.Fatalf("outcome = %+v, want NewSeq=1 PrefixCount=1", got)
		}
		wantStop := &resolvedPrefixStop{Seq: 2, MessageID: "m2", Reason: resolvedStopUnresolved}
		if !reflect.DeepEqual(got.Stopped, wantStop) {
			t.Fatalf("stopped = %+v, want %+v", got.Stopped, wantStop)
		}
	})

	t.Run("invisible messages are skipped", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(0, []resolvedPrefixMessage{
			msg("m1", 1, true, "d1"),
			{ID: "hidden-pending", Seq: 2, Visible: false, Pending: true},
			{ID: "hidden-unresolved", Seq: 3, Visible: false},
			msg("m4", 4, true, "d4"),
		})
		if got.NewSeq != 4 || got.PrefixCount != 2 || got.Stopped != nil {
			t.Fatalf("outcome = %+v, want NewSeq=4 PrefixCount=2 Stopped=nil", got)
		}
		if want := []string{"d1", "d4"}; !reflect.DeepEqual(got.CoveredDeliveryIDs, want) {
			t.Fatalf("covered = %v, want %v", got.CoveredDeliveryIDs, want)
		}
	})

	t.Run("stops at uncovered message and records first stop only", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(0, []resolvedPrefixMessage{
			msg("m1", 1, true, "d1"),
			{ID: "m2", Seq: 2, Visible: true},                                // unresolved
			{ID: "m3", Seq: 3, Visible: true, Pending: true, Resolved: true}, // later pending
		})
		wantStop := &resolvedPrefixStop{Seq: 2, MessageID: "m2", Reason: resolvedStopUnresolved}
		if !reflect.DeepEqual(got.Stopped, wantStop) {
			t.Fatalf("stopped = %+v, want %+v", got.Stopped, wantStop)
		}
		if got.NewSeq != 1 || got.PrefixCount != 1 {
			t.Fatalf("outcome = %+v, want NewSeq=1 PrefixCount=1", got)
		}
	})

	t.Run("empty input makes no progress", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(7, nil)
		if got.NewSeq != 7 || got.PrefixCount != 0 || got.Stopped != nil {
			t.Fatalf("outcome = %+v, want NewSeq=7 PrefixCount=0 Stopped=nil", got)
		}
		if got.CoveredDeliveryIDs == nil || len(got.CoveredDeliveryIDs) != 0 {
			t.Fatalf("covered = %#v, want empty non-nil slice", got.CoveredDeliveryIDs)
		}
	})

	t.Run("no progress when first visible message stops or seqs do not exceed start", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(5, []resolvedPrefixMessage{
			{ID: "m1", Seq: 6, Visible: true}, // unresolved
		})
		if got.NewSeq > 5 || got.PrefixCount != 0 || got.Stopped == nil {
			t.Fatalf("outcome = %+v, want no progress with stop reason", got)
		}

		// start ahead of every message: outcome carries NewSeq <= start so the
		// caller treats it as no progress.
		got = deliveryCoordinatorResolvedPrefix(5, []resolvedPrefixMessage{
			msg("m1", 1, true, "d1"),
			msg("m2", 2, true, "d2"),
		})
		if got.NewSeq > 5 {
			t.Fatalf("NewSeq = %d, want <= start 5 (no progress)", got.NewSeq)
		}
	})

	t.Run("covered delivery ids are deduplicated and sorted", func(t *testing.T) {
		got := deliveryCoordinatorResolvedPrefix(0, []resolvedPrefixMessage{
			msg("m1", 1, true, "z-row", "a-row"),
			msg("m2", 2, true, "a-row", "m-row"),
			msg("m3", 3, true, "z-row", "b-row"),
		})
		want := []string{"a-row", "b-row", "m-row", "z-row"}
		if !reflect.DeepEqual(got.CoveredDeliveryIDs, want) {
			t.Fatalf("covered = %v, want %v", got.CoveredDeliveryIDs, want)
		}
	})
}
