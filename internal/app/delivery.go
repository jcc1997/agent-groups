package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/delivery"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// deliveryBatch is the coalescing window buffer for one agent (D1 delivery:
// one active delivery timeline per agent, window ~1s, batch limit 20).
type deliveryBatch struct {
	agentID    string
	roomID     string
	messages   []shared.Message
	hasNotices bool
	system     []string // non-room platform messages (D2 §8.1 reminders)
	timer      *time.Timer
}

// deliveryDispatcher coalesces room messages and pushes one envelope per
// window through runtime.Port.Send (D1 §6.1, D3 §2.6).
type deliveryDispatcher struct {
	app *App

	mu      sync.Mutex
	batches map[string]*deliveryBatch
	ctx     context.Context
	stopped bool
}

func newDeliveryDispatcher(a *App) *deliveryDispatcher {
	return &deliveryDispatcher{app: a, batches: map[string]*deliveryBatch{}}
}

func (d *deliveryDispatcher) start(ctx context.Context) {
	d.mu.Lock()
	d.ctx = ctx
	d.stopped = false
	d.mu.Unlock()
}

func (d *deliveryDispatcher) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
	for _, b := range d.batches {
		if b.timer != nil {
			b.timer.Stop()
		}
	}
	d.batches = map[string]*deliveryBatch{}
}

// enqueue appends messages to the agent's window buffer (resetting the window).
func (d *deliveryDispatcher) enqueue(agentID string, msgs []shared.Message, roomID string) {
	if len(msgs) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	b := d.batches[agentID]
	if b == nil {
		b = &deliveryBatch{agentID: agentID}
		d.batches[agentID] = b
	}
	b.roomID = roomID
	for _, m := range msgs {
		dup := false
		for _, existing := range b.messages {
			if existing.ID == m.ID {
				dup = true
				break
			}
		}
		if !dup {
			b.messages = append(b.messages, m)
		}
	}
	d.scheduleLocked(b)
}

// dropAgent discards any pending (not yet flushed) batch for agentID. Used when
// the agent's site changes: the old-site queue must never be delivered, and the
// new site's backlog is re-queued from seq > cursor.
func (d *deliveryDispatcher) dropAgent(agentID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b, ok := d.batches[agentID]; ok {
		if b.timer != nil {
			b.timer.Stop()
		}
		delete(d.batches, agentID)
	}
}

// enqueueSystem queues a non-room platform message (e.g. no_reply reminder).
func (d *deliveryDispatcher) enqueueSystem(agentID, text string) {
	if text == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	b := d.batches[agentID]
	if b == nil {
		b = &deliveryBatch{agentID: agentID}
		d.batches[agentID] = b
	}
	b.system = append(b.system, text)
	d.scheduleLocked(b)
}

// enqueueNotices asks for an idle inbox flush (notices are merged into delivery).
func (d *deliveryDispatcher) enqueueNotices(agentID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	b := d.batches[agentID]
	if b == nil {
		b = &deliveryBatch{agentID: agentID}
		d.batches[agentID] = b
	}
	b.hasNotices = true
	d.scheduleLocked(b)
}

func (d *deliveryDispatcher) scheduleLocked(b *deliveryBatch) {
	window := d.app.window
	flush := func() { d.flush(b.agentID) }
	if b.timer == nil {
		b.timer = time.AfterFunc(window, flush)
		return
	}
	b.timer.Reset(window)
}

// flush sends the current batch for agentID, if any.
func (d *deliveryDispatcher) flush(agentID string) {
	d.mu.Lock()
	b := d.batches[agentID]
	if b == nil {
		d.mu.Unlock()
		return
	}
	delete(d.batches, agentID)
	if b.timer != nil {
		b.timer.Stop()
	}
	ctx := d.ctx
	stopped := d.stopped
	d.mu.Unlock()
	if stopped {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	d.app.deliverBatch(ctx, b)
}

// deliverBatch splits oversized batches (D3 batchLimit) and pushes each chunk.
func (a *App) deliverBatch(ctx context.Context, b *deliveryBatch) {
	if len(b.messages) == 0 && !b.hasNotices && len(b.system) == 0 {
		return
	}
	limit := a.batchLimit
	if limit <= 0 {
		limit = 20
	}
	if len(b.messages) <= limit {
		a.deliverChunk(ctx, b)
		return
	}
	msgs := b.messages
	first := true
	for len(msgs) > 0 {
		chunk := msgs
		if len(chunk) > limit {
			chunk = chunk[:limit]
		}
		chunkRoom := b.roomID
		if len(chunk) > 0 {
			chunkRoom = chunk[0].RoomID
		}
		child := &deliveryBatch{agentID: b.agentID, roomID: chunkRoom, messages: chunk}
		if first {
			child.hasNotices = b.hasNotices
			child.system = b.system
			first = false
		}
		a.deliverChunk(ctx, child)
		msgs = msgs[len(chunk):]
	}
}

// deliverChunk renders one envelope and pushes it to the runtime with retry
// (D3 §2.6 + delivery retry policy from config [delivery]).
//
// M7 site gate: right before sending, the batch is re-checked against the
// agent's current site. Messages queued for an old site are dropped (never
// sent, cursor untouched); only messages whose room == current site go out.
// Notices/system reminders are cross-room and still flow.
func (a *App) deliverChunk(ctx context.Context, b *deliveryBatch) {
	flushStart := time.Now()
	ctx, flushSpan := a.startSpan(ctx, "delivery.flush", map[string]any{
		"agent.id": b.agentID, "room.id": b.roomID, "batchSize": len(b.messages),
	})
	defer func() {
		endSpan(flushSpan, map[string]any{
			"outcome":     "flushed",
			"duration_ms": time.Since(flushStart).Milliseconds(),
		})
	}()
	if len(b.messages) == 0 && len(b.system) > 0 {
		a.deliverSystem(ctx, b)
		return
	}
	notices, err := a.store.PendingNotices(ctx, b.agentID)
	if err != nil {
		a.log.Warn("load pending notices failed", "agentId", b.agentID, "error", err)
	}
	pendingCards, perr := a.PendingCards(ctx, b.agentID)
	if perr != nil {
		a.log.Warn("load pending cards failed", "agentId", b.agentID, "error", perr)
	}

	// M7 site gate: verify immediately before sending and filter out any queued
	// message whose room is not the agent's current site.
	if len(b.messages) > 0 {
		siteRoomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, b.agentID)
		if serr != nil || !ok {
			a.log.Warn("delivery dropped: no current site", "agentId", b.agentID, "batchRoom", b.roomID)
			return
		}
		kept := make([]shared.Message, 0, len(b.messages))
		for _, m := range b.messages {
			if m.RoomID == siteRoomID {
				kept = append(kept, m)
			}
		}
		if len(kept) != len(b.messages) {
			a.log.Info("delivery filtered by site", "agentId", b.agentID, "site", siteRoomID,
				"queued", len(b.messages), "kept", len(kept), "batchRoom", b.roomID)
		}
		b.messages = kept
	}
	if len(b.messages) == 0 && len(notices) == 0 && len(b.system) == 0 {
		return
	}
	text := delivery.RenderEnvelope(b.messages, notices, pendingCards)
	if len(b.system) > 0 {
		text += "\n" + strings.Join(b.system, "\n\n") + "\n"
	}
	// Lead ruling B1: stopped/error/archived agents fail delivery, not queue.
	if agent, found, err := a.store.GetAgent(ctx, b.agentID); err == nil && found {
		switch agent.Status {
		case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
			a.publish("delivery.failed", map[string]any{
				"agentId": b.agentID, "roomId": b.roomID, "messages": len(b.messages),
				"error": "agent is " + agent.Status,
			})
			return
		}
	}
	ids := delivery.CoalesceMessageIDs(b.messages)
	idsJSON, _ := json.Marshal(ids)
	roomID := b.roomID
	if len(b.messages) > 0 {
		roomID = b.messages[0].RoomID
	}
	now := nowString()
	row := shared.Delivery{
		ID:            id.New("dlv"),
		AgentID:       b.agentID,
		RoomID:        roomID,
		MessageIDs:    string(idsJSON),
		RequestedMode: string(runtime.ModeFollowup),
		Status:        "queued",
		CreatedAt:     now,
	}
	if err := a.store.InsertDelivery(ctx, row); err != nil {
		a.log.Warn("insert delivery failed", "agentId", b.agentID, "error", err)
	}

	inflightRooms := []string{roomID}
	for _, m := range b.messages {
		inflightRooms = append(inflightRooms, m.RoomID)
	}
	a.setInflight(b.agentID, inflightRooms...)
	// Keep the rooms marked inflight until this chunk is finalized and the
	// agent cursor has advanced: the runtime Send returns before the cursor
	// update below, and an agent may call room_say immediately on receipt. The
	// catch-up gate accepts either cursor >= latest or inflight, so clearing
	// early opens a NOT_CAUGHT_UP window for no reason.
	defer a.clearInflight(b.agentID)
	applied, lastErr := a.sendWithRetry(ctx, b.agentID, text, row.ID)
	if lastErr != nil {
		_ = a.store.FinalizeDelivery(ctx, row.ID, "failed", "", lastErr.Error())
		a.publish("delivery.failed", map[string]any{
			"agentId":  b.agentID,
			"roomId":   roomID,
			"messages": len(b.messages),
			"error":    lastErr.Error(),
		})
		return
	}
	_ = a.store.FinalizeDelivery(ctx, row.ID, "applied", string(applied), "")
	a.noteDelivery(b.agentID, row.ID, roomID)
	// agent.turn span spans delivery → runtime → turn finished (obs-shape §3).
	_, turnSpan := a.startSpan(ctx, "agent.turn", map[string]any{
		"agent.id": b.agentID, "room.id": roomID, "delivery.id": row.ID, "mode": "followup",
	})
	a.noteTurnSpan(b.agentID, turnSpan)
	msgRefs := make([]map[string]any, 0, len(b.messages))
	for _, m := range b.messages {
		msgRefs = append(msgRefs, map[string]any{"roomId": m.RoomID, "seq": m.Seq, "kind": m.Kind})
	}
	traceID := ""
	if a.tracer != nil {
		traceID = a.tracer.TraceIDFrom(ctx)
	}
	a.turnRecordStart(row.ID, b.agentID, roomID, msgRefs, traceID)

	// Advance the agent cursor only after the runtime accepted the batch; the
	// room_say gate relies on it (NOT_CAUGHT_UP, D3 §2.5). A filtered-out
	// old-site batch never reaches this point, so old-room cursors are untouched.
	maxSeqByRoom := map[string]int64{}
	for _, m := range b.messages {
		if m.Seq > maxSeqByRoom[m.RoomID] {
			maxSeqByRoom[m.RoomID] = m.Seq
		}
	}
	for room, seq := range maxSeqByRoom {
		if err := a.store.CursorSet(ctx, b.agentID, rooms.RoomScope(room), seq, nowString()); err != nil {
			a.log.Warn("advance cursor failed", "agentId", b.agentID, "roomId", room, "error", err)
		}
	}
	if len(notices) > 0 {
		ids := make([]string, 0, len(notices))
		for _, n := range notices {
			ids = append(ids, n.ID)
		}
		if err := a.store.MarkNoticesDelivered(ctx, ids, nowString()); err != nil {
			a.log.Warn("mark notices delivered failed", "agentId", b.agentID, "error", err)
		}
	}
}

// deliverSystem handles non-room system messages (no_reply reminder) with retry.
func (a *App) deliverSystem(ctx context.Context, b *deliveryBatch) {
	if agent, found, err := a.store.GetAgent(ctx, b.agentID); err == nil && found {
		switch agent.Status {
		case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
			a.publish("delivery.failed", map[string]any{
				"agentId": b.agentID, "roomId": "system", "messages": 0,
				"error": "agent is " + agent.Status,
			})
			return
		}
	}
	now := nowString()
	text := strings.Join(b.system, "\n\n")
	row := shared.Delivery{ID: id.New("dlv"), AgentID: b.agentID, RoomID: "system",
		MessageIDs: "[]", RequestedMode: string(runtime.ModeFollowup), Status: "queued", CreatedAt: now}
	if err := a.store.InsertDelivery(ctx, row); err != nil {
		a.log.Warn("insert system delivery failed", "agentId", b.agentID, "error", err)
	}
	applied, lastErr := a.sendWithRetry(ctx, b.agentID, text, row.ID)
	if lastErr != nil {
		_ = a.store.FinalizeDelivery(ctx, row.ID, "failed", "", lastErr.Error())
		a.publish("delivery.failed", map[string]any{"agentId": b.agentID, "roomId": "system", "messages": 0, "error": lastErr.Error()})
		return
	}
	_ = a.store.FinalizeDelivery(ctx, row.ID, "applied", string(applied), "")
}

// pendingCount returns the number of queued agent batches (metrics snapshot).
func (d *deliveryDispatcher) pendingCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	count := 0
	for _, b := range d.batches {
		count += len(b.messages)
	}
	return count
}

// sendWithRetry sends one delivery with retry/backoff and a stable request id
// (runtime manager dedupes retries; at-least-once semantics).
func (a *App) sendWithRetry(ctx context.Context, agentID, text, requestID string) (runtime.Mode, error) {
	maxAttempts := a.deliveryRetryMax
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var (
		applied runtime.Mode
		lastErr error
	)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		applied, lastErr = a.sendDelivery(ctx, agentID, text, requestID)
		if lastErr == nil {
			return applied, nil
		}
		a.log.Warn("delivery attempt failed", "agentId", agentID, "attempt", attempt, "max", maxAttempts, "error", lastErr)
		_ = a.store.UpdateDelivery(ctx, requestID, "queued", "", false, lastErr.Error())
		if attempt >= maxAttempts {
			break
		}
		if a.deliveryRetryBackoff > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(a.deliveryRetryBackoff * time.Duration(attempt)):
			}
		}
	}
	return "", lastErr
}

// sendDelivery prefers Manager.SendWithRequestID (idempotent retries).
func (a *App) sendDelivery(ctx context.Context, agentID, text, requestID string) (runtime.Mode, error) {
	if sender, ok := a.runtime.(interface {
		SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
	}); ok {
		return sender.SendWithRequestID(ctx, agentID, text, runtime.ModeFollowup, requestID)
	}
	return a.runtime.Send(ctx, agentID, text, runtime.ModeFollowup)
}

// recoverQueuedDeliveries re-queues deliveries left queued by a hub crash
// (D4 §5 / H5): old rows are marked failed with a recovery note, messages are
// re-delivered from the DB (at-least-once).
func (a *App) recoverQueuedDeliveries(ctx context.Context) {
	rows, err := a.store.ListDeliveriesByStatus(ctx, "queued", 200)
	if err != nil {
		a.log.Warn("recover deliveries: list failed", "error", err)
		return
	}
	for _, row := range rows {
		var ids []string
		if err := json.Unmarshal([]byte(row.MessageIDs), &ids); err != nil || len(ids) == 0 {
			_ = a.store.UpdateDelivery(ctx, row.ID, "failed", "", false, "recovered after hub restart: no message ids")
			continue
		}
		msgs, err := a.store.MessagesByIDs(ctx, ids)
		if err != nil || len(msgs) == 0 {
			_ = a.store.UpdateDelivery(ctx, row.ID, "failed", "", false, "recovered after hub restart: messages missing")
			continue
		}
		// Keep the original message order.
		byID := map[string]shared.Message{}
		for _, m := range msgs {
			byID[m.ID] = m
		}
		ordered := make([]shared.Message, 0, len(ids))
		for _, mID := range ids {
			if m, ok := byID[mID]; ok {
				ordered = append(ordered, m)
			}
		}
		if len(ordered) == 0 {
			_ = a.store.UpdateDelivery(ctx, row.ID, "failed", "", false, "recovered after hub restart: messages missing")
			continue
		}
		_ = a.store.UpdateDelivery(ctx, row.ID, "failed", "", false, "recovered after hub restart: requeued")
		a.dispatcher.enqueue(row.AgentID, ordered, row.RoomID)
		a.log.Info("recovered queued delivery after restart", "deliveryId", row.ID, "agentId", row.AgentID, "messages", len(ordered))
	}
}
