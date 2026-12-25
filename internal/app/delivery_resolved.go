package app

import (
	"context"
	"sort"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// Resolved watermark (F2 I2, req_20261220T034101_2ece041d).
//
// `cursor` keeps its meaning: the highest top-level message seq successfully
// delivered. A terminal dead-letter never delivers its message, so the cursor
// would stay behind forever and the room_say gate would keep rejecting the
// agent. The resolved watermark is a separate, derived position: the highest
// seq whose whole top-level prefix is *resolved* (applied or explicitly
// dead-lettered). The gate uses max(cursor, resolved); cursor is never rewritten
// and the backlog path (room > cursor) is untouched.
//
// Invariants:
//   - only an abandoned dead-letter may advance it (deferred failures never do);
//   - it only moves over a contiguous resolved prefix, stopping at the first
//     message that is unresolved or covered by a pending/dispatched row;
//   - it is monotonic (CursorSet uses MAX) and persisted in the existing
//     cursors table under room:<id>:resolved (no schema change).

const (
	resolvedWatermarkPage         = 500
	resolvedWatermarkMessageLimit = 1000
)

// resolvedScope is the derived cursor scope for the resolved watermark.
func resolvedScope(roomID string) string { return rooms.RoomScope(roomID) + ":resolved" }

// caughtUpSeq is the position the send gate compares with latest: the agent is
// caught up when max(cursor, resolved) >= latest.
func (a *App) caughtUpSeq(ctx context.Context, agentID, roomID string) int64 {
	cursor, err := a.store.CursorGet(ctx, agentID, rooms.RoomScope(roomID))
	if err != nil {
		cursor = 0
	}
	resolved, err := a.store.CursorGet(ctx, agentID, resolvedScope(roomID))
	if err != nil {
		resolved = 0
	}
	if resolved > cursor {
		return resolved
	}
	return cursor
}

// deliveryCoverage classifies every delivery row of one agent by message id:
// resolved (applied or abandoned dead-letter), pending/dispatched, or neither
// (deferred failures are deliberately not resolved).
type deliveryCoverage struct {
	resolved   map[string]bool
	pending    map[string]bool
	resolvedBy map[string][]string
}

func (a *App) deliveryCoverage(ctx context.Context, agentID string) (*deliveryCoverage, error) {
	cov := &deliveryCoverage{
		resolved:   map[string]bool{},
		pending:    map[string]bool{},
		resolvedBy: map[string][]string{},
	}
	var after int64
	for {
		rows, err := a.store.ListDeliveriesForAgentAfterSeq(ctx, agentID, after, resolvedWatermarkPage)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return cov, nil
		}
		for _, row := range rows {
			after = row.Seq
			ids := parseDeliveryMessageIDs(row.MessageIDs)
			switch {
			case row.Status == shared.DeliveryApplied:
				for _, id := range ids {
					cov.resolved[id] = true
					cov.resolvedBy[id] = append(cov.resolvedBy[id], row.ID)
				}
			case row.Status == shared.DeliveryFailed && row.FailureClass == deliveryFailureAbandoned.String():
				for _, id := range ids {
					cov.resolved[id] = true
					cov.resolvedBy[id] = append(cov.resolvedBy[id], row.ID)
				}
			case row.Status == shared.DeliveryPending || row.Status == shared.DeliveryDispatched:
				for _, id := range ids {
					cov.pending[id] = true
				}
			}
		}
		if len(rows) < resolvedWatermarkPage {
			return cov, nil
		}
	}
}

// advanceResolvedWatermark must be called with the per-agent delivery lock
// held. It walks the top-level room timeline after max(cursor, resolved) and
// advances the watermark over the contiguous prefix that is fully resolved and
// not covered by any pending/dispatched row. It writes the watermark and the
// cursor.resolved_advanced audit only when it actually advances (no side
// effects otherwise).
func (a *App) advanceResolvedWatermarkLocked(ctx context.Context, agentID, roomID string) {
	if roomID == "" || roomID == "system" {
		return
	}
	start := a.caughtUpSeq(ctx, agentID, roomID)
	cov, err := a.deliveryCoverage(ctx, agentID)
	if err != nil {
		a.log.Warn("resolved watermark: coverage read failed", "agentId", agentID, "roomId", roomID, "error", err)
		return
	}
	msgs, err := a.store.RoomMessagesAfter(ctx, roomID, start, resolvedWatermarkMessageLimit)
	if err != nil {
		a.log.Warn("resolved watermark: room messages read failed", "agentId", agentID, "roomId", roomID, "error", err)
		return
	}

	newSeq := start
	prefixCount := 0
	covered := map[string]bool{}
	var stopped map[string]any
	for _, m := range msgs {
		// Messages not delivered to this agent (other threads in an office,
		// or its own messages) must not block the resolved prefix.
		visible, verr := a.messageVisibleIgnoringSite(ctx, a.store, agentID, m)
		if verr != nil {
			a.log.Warn("resolved watermark: visibility read failed", "agentId", agentID, "messageId", m.ID, "error", verr)
			return
		}
		if !visible {
			continue
		}
		switch {
		case cov.pending[m.ID]:
			stopped = map[string]any{"seq": m.Seq, "messageId": m.ID, "reason": "pending"}
		case !cov.resolved[m.ID]:
			stopped = map[string]any{"seq": m.Seq, "messageId": m.ID, "reason": "unresolved"}
		}
		if stopped != nil {
			break
		}
		newSeq = m.Seq
		prefixCount++
		for _, id := range cov.resolvedBy[m.ID] {
			covered[id] = true
		}
	}
	if newSeq <= start {
		return
	}
	if err := a.store.CursorSet(ctx, agentID, resolvedScope(roomID), newSeq, nowString()); err != nil {
		a.log.Warn("resolved watermark: persist failed", "agentId", agentID, "roomId", roomID, "error", err)
		return
	}
	deliveryIDs := make([]string, 0, len(covered))
	for id := range covered {
		deliveryIDs = append(deliveryIDs, id)
	}
	sort.Strings(deliveryIDs)
	detail := map[string]any{
		"roomId":             roomID,
		"from":               start,
		"to":                 newSeq,
		"prefixCount":        prefixCount,
		"coveredDeliveryIds": deliveryIDs,
		"source":             "dead_letter",
	}
	if stopped != nil {
		detail["stoppedAt"] = stopped
	}
	if err := a.auditWith(ctx, a.store, "system", "cursor.resolved_advanced", agentID, roomID, "", detail); err != nil {
		a.log.Warn("resolved watermark: audit write failed", "agentId", agentID, "roomId", roomID, "error", err)
	}
	a.log.Info("resolved watermark advanced", "agentId", agentID, "roomId", roomID,
		"from", start, "to", newSeq, "coveredDeliveries", len(deliveryIDs))
}

// countMessagesAtOrBelow counts the walked messages whose seq is <= newSeq.
func countMessagesAtOrBelow(msgs []shared.Message, newSeq int64) int {
	n := 0
	for _, m := range msgs {
		if m.Seq <= newSeq {
			n++
		}
	}
	return n
}

// advanceResolvedWatermark is the locking wrapper (tests / future callers).
func (a *App) advanceResolvedWatermark(ctx context.Context, agentID, roomID string) {
	unlock := a.lockAgentDelivery(agentID)
	defer unlock()
	a.advanceResolvedWatermarkLocked(ctx, agentID, roomID)
}

// resolvedWatermarkFor reads the persisted watermark (diagnostic/tests).
func (a *App) resolvedWatermarkFor(ctx context.Context, agentID, roomID string) int64 {
	seq, err := a.store.CursorGet(ctx, agentID, resolvedScope(roomID))
	if err != nil {
		return 0
	}
	return seq
}
