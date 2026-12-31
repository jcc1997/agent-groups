package app

import "sort"

// Resolved watermark prefix (issue #11, frame criterion 4).
//
// The resolved watermark only advances over the contiguous resolved prefix of
// the visible top-level room timeline after max(cursor, resolved). This file
// holds the pure decision rule so it can be exercised in memory without SQLite
// or an App. The caller (advanceResolvedWatermarkLocked) reads the room
// timeline, checks visibility, assembles per-message coverage, and persists
// the outcome.

const (
	resolvedStopPending    = "pending"
	resolvedStopUnresolved = "unresolved"
)

// resolvedPrefixMessage is the caller-precomputed classification of one room
// message for the resolved-watermark walk.
type resolvedPrefixMessage struct {
	ID         string
	Seq        int64
	Visible    bool
	Pending    bool
	Resolved   bool
	ResolvedBy []string
}

// resolvedPrefixStop records the first visible message that stopped the walk.
type resolvedPrefixStop struct {
	Seq       int64
	MessageID string
	Reason    string
}

// resolvedPrefixOutcome is the pure result of walking the timeline.
type resolvedPrefixOutcome struct {
	// NewSeq is the new watermark position; it equals start when nothing
	// advanced.
	NewSeq int64
	// PrefixCount is the number of visible messages crossed.
	PrefixCount int
	// CoveredDeliveryIDs are the deduplicated, sorted delivery rows that
	// resolved the crossed messages.
	CoveredDeliveryIDs []string
	// Stopped is nil when the walk never hit a blocking message.
	Stopped *resolvedPrefixStop
}

// deliveryCoordinatorResolvedPrefix walks msgs (in room timeline order) from
// start and returns the contiguous resolved prefix.
//
// Rules (identical to the previous inline loop):
//   - invisible messages are skipped: they neither count nor block;
//   - a pending/dispatched row wins over an applied row: the walk stops with
//     reason "pending" even when the message is also resolved;
//   - a visible message that is neither resolved nor pending stops the walk
//     with reason "unresolved" (deferred failures are not resolved);
//   - only the first stop is recorded.
func deliveryCoordinatorResolvedPrefix(start int64, msgs []resolvedPrefixMessage) resolvedPrefixOutcome {
	outcome := resolvedPrefixOutcome{NewSeq: start}
	covered := map[string]bool{}
	for _, m := range msgs {
		if !m.Visible {
			continue
		}
		switch {
		case m.Pending:
			outcome.Stopped = &resolvedPrefixStop{Seq: m.Seq, MessageID: m.ID, Reason: resolvedStopPending}
		case !m.Resolved:
			outcome.Stopped = &resolvedPrefixStop{Seq: m.Seq, MessageID: m.ID, Reason: resolvedStopUnresolved}
		}
		if outcome.Stopped != nil {
			break
		}
		outcome.NewSeq = m.Seq
		outcome.PrefixCount++
		for _, id := range m.ResolvedBy {
			covered[id] = true
		}
	}
	ids := make([]string, 0, len(covered))
	for id := range covered {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	outcome.CoveredDeliveryIDs = ids
	return outcome
}
