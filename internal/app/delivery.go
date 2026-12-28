package app

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/delivery"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// systemReminder is one non-room platform message. SnapshotJSON marks a
// replayable system row (kickoff/notice); empty keeps the legacy ephemeral
// no_reply reminder behavior.
type systemReminder struct {
	text         string
	snapshotJSON string
}

// deliveryBatch is the coalescing window buffer for one agent (D1 delivery:
// one active delivery timeline per agent, window ~1s, batch limit 20).
type deliveryBatch struct {
	agentID    string
	roomID     string
	messages   []shared.Message
	hasNotices bool
	system     []systemReminder // non-room platform messages (D2 §8.1 reminders)
	// systemRollbacks runs when the corresponding queued system reminder is
	// dropped or fails before delivery (e.g. manual unreplied retry state).
	systemRollbacks []func()
	timer           *time.Timer
}

// deliveryDispatcher coalesces room messages and pushes one envelope per
// window through runtime.Port.Send (D1 §6.1, D3 §2.6).
type deliveryDispatcher struct {
	app *App

	mu            sync.Mutex
	cond          *sync.Cond
	batches       map[string]*deliveryBatch
	activeFlushes int
	ctx           context.Context
	stopped       bool
}

func newDeliveryDispatcher(a *App) *deliveryDispatcher {
	d := &deliveryDispatcher{app: a, batches: map[string]*deliveryBatch{}}
	d.cond = sync.NewCond(&d.mu)
	return d
}

func (d *deliveryDispatcher) start(ctx context.Context) {
	d.mu.Lock()
	d.ctx = ctx
	d.stopped = false
	d.mu.Unlock()
}

// stop shuts the dispatcher down without losing queued messages. Any batch
// still inside its coalescing window (or popped by a flush racing shutdown) is
// synchronously persisted as a pending delivery row under the per-agent
// delivery lock, so the normal node.hello replay / auto-drain path delivers it
// after restart instead of the batch disappearing with the in-memory map.
// stop waits for in-flight flushes first (they see stopped and persist their
// own batch) and is idempotent: a second stop has no batches left to persist.
func (d *deliveryDispatcher) stop() {
	d.mu.Lock()
	d.stopped = true
	pending := make([]*deliveryBatch, 0, len(d.batches))
	for _, b := range d.batches {
		if b.timer != nil {
			b.timer.Stop()
		}
		pending = append(pending, b)
	}
	d.batches = map[string]*deliveryBatch{}
	for d.activeFlushes > 0 {
		d.cond.Wait()
	}
	d.mu.Unlock()
	for _, b := range pending {
		d.app.persistStoppedBatch(b)
	}
}

// persistStoppedBatch persists an unflushed batch as a pending delivery row
// during shutdown. Shutdown cancels the App lifecycle context before stopping
// the dispatcher while the store is still open, so persistence uses a detached
// context.
func (a *App) persistStoppedBatch(b *deliveryBatch) {
	if b == nil || len(b.messages) == 0 {
		return
	}
	base := context.Background()
	a.mu.Lock()
	if a.ctx != nil {
		base = context.WithoutCancel(a.ctx)
	}
	a.mu.Unlock()
	unlock := a.lockAgentDelivery(b.agentID)
	defer unlock()
	a.persistPendingBatchLocked(base, b, "shutdown")
}

// requeue puts a batch back into the agent's coalescing buffer after a
// transient persistence failure. It is a no-op after stop; retry uses the
// normal coalescing window so buffered memory stays bounded by queued messages.
func (d *deliveryDispatcher) requeue(b *deliveryBatch) {
	if b == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	cur := d.batches[b.agentID]
	if cur == nil {
		cur = &deliveryBatch{agentID: b.agentID}
		d.batches[b.agentID] = cur
	}
	if cur.roomID == "" {
		cur.roomID = b.roomID
	}
	seen := make(map[string]bool, len(cur.messages)+len(b.messages))
	for _, m := range cur.messages {
		seen[m.ID] = true
	}
	for _, m := range b.messages {
		if m.ID != "" && seen[m.ID] {
			continue
		}
		if m.ID != "" {
			seen[m.ID] = true
		}
		cur.messages = append(cur.messages, m)
	}
	cur.messages = sortDeliveryBatchMessages(cur.messages)
	if len(b.system) > 0 {
		cur.system = append(cur.system, b.system...)
		cur.systemRollbacks = append(cur.systemRollbacks, b.systemRollbacks...)
	}
	if b.hasNotices {
		cur.hasNotices = true
	}
	d.scheduleLocked(cur)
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
	b.messages = sortDeliveryBatchMessages(b.messages)
	d.scheduleLocked(b)
}

// sortDeliveryBatchMessages orders each room's coalesced messages by their
// room-global seq while preserving the first-seen room order. This keeps
// invite (root + reply) and normal fanout messages from the same room_say
// batch in seq order regardless of which enqueue path ran first, so the
// envelope latest_seq is the room's maximum.
func sortDeliveryBatchMessages(messages []shared.Message) []shared.Message {
	if len(messages) < 2 {
		return messages
	}
	order := make([]string, 0, 2)
	byRoom := make(map[string][]shared.Message, 2)
	for _, m := range messages {
		if _, seen := byRoom[m.RoomID]; !seen {
			order = append(order, m.RoomID)
		}
		byRoom[m.RoomID] = append(byRoom[m.RoomID], m)
	}
	out := make([]shared.Message, 0, len(messages))
	for _, roomID := range order {
		group := byRoom[roomID]
		sort.SliceStable(group, func(i, j int) bool { return group[i].Seq < group[j].Seq })
		out = append(out, group...)
	}
	return out
}

// takeAgent removes and returns the unflushed coalescing batch for agentID,
// stopping its window timer. It returns nil when nothing is queued. A site
// change uses it to salvage still-deliverable office-leader messages before
// dropping the stale old-site rest.
func (d *deliveryDispatcher) takeAgent(agentID string) *deliveryBatch {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.batches[agentID]
	if !ok {
		return nil
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	delete(d.batches, agentID)
	return b
}

// dropAgent discards any pending (not yet flushed) batch for agentID.
func (d *deliveryDispatcher) dropAgent(agentID string) {
	if b := d.takeAgent(agentID); b != nil {
		d.app.rollbackSystemReminders(b)
	}
}

// enqueueSystem queues a non-room platform message (e.g. no_reply reminder).
func (d *deliveryDispatcher) enqueueSystem(agentID, text string) {
	d.enqueueSystemWithRollback(agentID, text, nil)
}

// enqueueSystemWithRollback queues a non-room platform message and registers a
// callback that runs if that reminder is dropped or fails before delivery.
func (d *deliveryDispatcher) enqueueSystemWithRollback(agentID, text string, onFailure func()) {
	d.enqueueSystemReminder(agentID, systemReminder{text: text}, onFailure)
}

// enqueueSystemWithSnapshot queues a replayable snapshot-backed system reminder.
func (d *deliveryDispatcher) enqueueSystemWithSnapshot(agentID, text, snapshotJSON string) {
	if snapshotJSON == "" {
		d.enqueueSystem(agentID, text)
		return
	}
	d.enqueueSystemReminder(agentID, systemReminder{text: text, snapshotJSON: snapshotJSON}, nil)
}

func (d *deliveryDispatcher) enqueueSystemReminder(agentID string, item systemReminder, onFailure func()) {
	if item.text == "" {
		return
	}
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		if onFailure != nil {
			onFailure()
		}
		return
	}
	b := d.batches[agentID]
	if b == nil {
		b = &deliveryBatch{agentID: agentID}
		d.batches[agentID] = b
	}
	b.system = append(b.system, item)
	b.systemRollbacks = append(b.systemRollbacks, onFailure)
	d.scheduleLocked(b)
	d.mu.Unlock()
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

// flush pops the agent's coalescing batch and processes it under the per-agent
// delivery lock (M6.5: one batch/chunk/replay at a time per agent, so per-agent
// seq order equals wire send order).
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
	d.activeFlushes++
	ctx := d.ctx
	stopped := d.stopped
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.activeFlushes--
		if d.activeFlushes == 0 {
			d.cond.Broadcast()
		}
		d.mu.Unlock()
	}()
	if stopped {
		// Shutdown raced the window timer: persist the popped batch instead of
		// dropping it; stop() waits for activeFlushes before closing the store.
		d.app.persistStoppedBatch(b)
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	unlock := d.app.lockAgentDelivery(agentID)
	defer unlock()
	d.app.deliverBatch(ctx, b)
}

// deliverBatch splits oversized batches (D3 batchLimit) and pushes each chunk.
// The per-agent delivery lock is held by the caller (flush/replay).
func (a *App) deliverBatch(ctx context.Context, b *deliveryBatch) {
	if len(b.messages) == 0 && !b.hasNotices && len(b.system) == 0 {
		return
	}
	limit := a.batchLimit
	if limit <= 0 {
		limit = 20
	}
	if len(b.messages) <= limit {
		a.deliverChunkLocked(ctx, b)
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
			child.system = b.system
			child.systemRollbacks = b.systemRollbacks
			first = false
		}
		msgs = msgs[len(chunk):]
		if len(msgs) == 0 {
			// Run the unified notice check after the last room chunk so all
			// room messages are delivered before the idle notice push.
			child.hasNotices = b.hasNotices
		}
		a.deliverChunkLocked(ctx, child)
	}
}

// deliverChunk is the locked entry point (used by tests); production callers
// already hold the per-agent delivery lock and call deliverChunkLocked.
func (a *App) deliverChunk(ctx context.Context, b *deliveryBatch) {
	unlock := a.lockAgentDelivery(b.agentID)
	defer unlock()
	a.deliverChunkLocked(ctx, b)
}

// deliverChunkLocked renders one batch into a persistent delivery row and
// hands it to processReplayRowLocked (the same M6.5 path used by hello replay):
//
//   - pending row with an atomically allocated per-agent seq;
//   - older pending/dispatched rows are drained first (seq order); if one is
//     still undeliverable (transport class) the new batch is persisted pending
//     without being sent, so a higher seq never overtakes a lower one;
//   - transport-class errors leave the row pending for hello replay; terminal
//     errors finalise `failed` (+ delivery.failed event);
//   - success → applied + cursor/notice + turn record.
//
// M7 site gate: messages queued for an old site are dropped before a row is
// created (no dangling row); notices/system reminders are cross-room and flow.
func (a *App) deliverChunkLocked(ctx context.Context, b *deliveryBatch) {
	if b.hasNotices {
		// Unified notice push runs once the batch (including split room
		// chunks and system reminders) has been processed, so room delivery
		// still comes first and notices only go out while the agent is idle.
		defer a.finishNoticePushLocked(ctx, b.agentID)
	}
	// A coalescing window normally holds one room, but the office-leader
	// exception lets a leader's window contain both its current site's room
	// and a niuma-authored office room. Delivery rows are single-room units
	// (site gate, stale-row cancellation and replay all key on the row room),
	// so deliver each room's messages as its own row in order.
	if len(b.messages) > 1 {
		if parts := splitDeliveryMessagesByRoom(b.messages); len(parts) > 1 {
			for i, part := range parts {
				child := &deliveryBatch{agentID: b.agentID, roomID: part[0].RoomID, messages: part}
				if i == 0 {
					child.system = b.system
					child.systemRollbacks = b.systemRollbacks
				}
				a.deliverChunkLocked(ctx, child)
			}
			return
		}
	}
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
		a.deliverSystemLocked(ctx, b)
		return
	}
	// M7 site gate: verify immediately before persisting and filter out any
	// queued message whose room is not the agent's current site. Exception:
	// niuma-authored office messages are deliverable to that office's leader
	// regardless of the leader's current site (office-leader guarantee).
	if len(b.messages) > 0 {
		siteRoomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, b.agentID)
		if serr != nil {
			// Transient store/context error, not a permanent "no site": never
			// drop the batch. Persist it pending so auto-drain/hello replay
			// retries once the error clears.
			a.log.Warn("delivery deferred: resolve site failed", "agentId", b.agentID,
				"batchRoom", b.roomID, "error", serr)
			a.deferBatchLocked(ctx, b, "resolve site failed")
			return
		}
		kept := make([]shared.Message, 0, len(b.messages))
		viewer := Viewer{Agent: shared.Agent{ID: b.agentID}, SiteRoomID: siteRoomID, SiteOK: ok}
		for _, m := range b.messages {
			decision, derr := a.inbox.Delivery(ctx, a.store, viewer, m)
			if derr != nil {
				// Transient routing-check error: keep the whole batch together
				// (partially filtering it could silently drop this message) and
				// let replay re-evaluate deliverability.
				a.log.Warn("delivery deferred: routing check failed", "agentId", b.agentID,
					"messageId", m.ID, "error", derr)
				a.deferBatchLocked(ctx, b, "routing check failed")
				return
			}
			if decision == DeliveryAllowed {
				kept = append(kept, m)
			}
		}
		if !ok && len(kept) == 0 {
			a.log.Warn("delivery dropped: no current site", "agentId", b.agentID, "batchRoom", b.roomID)
			a.rollbackSystemReminders(b)
			return
		}
		if len(kept) != len(b.messages) {
			a.log.Info("delivery filtered by site", "agentId", b.agentID, "site", siteRoomID,
				"queued", len(b.messages), "kept", len(kept), "batchRoom", b.roomID)
		}
		b.messages = kept
	}
	if len(b.messages) == 0 && len(b.system) == 0 {
		return
	}
	if len(b.system) > 0 {
		// System reminders (no_reply etc.) are ephemeral and carry no message
		// ids to rebuild from; they are delivered as their own "system" row.
		a.deliverSystemLocked(ctx, b)
		b.system = nil
		if len(b.messages) == 0 {
			return
		}
	}

	ids := delivery.CoalesceMessageIDs(b.messages)
	idsJSON, _ := json.Marshal(ids)
	roomID := b.roomID
	if len(b.messages) > 0 {
		roomID = b.messages[0].RoomID
	}
	// 4-T6: record the mode actually requested for this delivery: steer only
	// for an interrupt batch whose recipient is busy, otherwise followup.
	// applied_mode later records what the runtime actually did (a busy steer
	// may degrade to followup).
	requestedMode := runtime.ModeFollowup
	if len(b.messages) > 0 {
		if agent, found, aerr := a.store.GetAgent(ctx, b.agentID); aerr == nil && found {
			if a.deliveryIsInterrupt(ctx, agent, b.messages) && a.deliveryAgentBusy(ctx, b.agentID) {
				requestedMode = runtime.ModeSteer
			}
		}
	}

	// Drain older pending/dispatched rows in seq order before allocating a newer
	// seq. If an older row is still undeliverable (transport class), persist this
	// batch pending without sending: hello replay flushes everything in order.
	remaining := a.replayPendingForAgentLocked(ctx, b.agentID)

	now := nowString()
	row := shared.Delivery{
		ID:            id.New("dlv"),
		AgentID:       b.agentID,
		RoomID:        roomID,
		MessageIDs:    string(idsJSON),
		RequestedMode: string(requestedMode),
		Status:        shared.DeliveryPending,
		CreatedAt:     now,
	}
	stored, ierr := a.store.InsertDeliveryWithSeq(ctx, row)
	if ierr != nil && ctx.Err() != nil {
		// Shutdown cancelled the context before the insert: the store is still
		// open, so persist the same row with a detached context.
		stored, ierr = a.store.InsertDeliveryWithSeq(context.WithoutCancel(ctx), row)
	}
	if ierr != nil {
		a.log.Warn("insert delivery failed", "agentId", b.agentID, "error", ierr)
		// Transient persistence error: keep the batch buffered for retry
		// rather than dropping the messages.
		a.dispatcher.requeue(b)
		return
	}
	if remaining {
		// Older pending rows are still undeliverable (transport/backpressure):
		// keep the new row pending behind them and make sure the bounded
		// auto-drain retries them when capacity returns.
		if ctx.Err() == nil {
			a.notePendingDelivery(b.agentID)
		}
		a.log.Info("delivery persisted pending: older pending seq exists", "deliveryId", stored.ID,
			"seq", stored.Seq, "agentId", b.agentID)
		return
	}
	if ctx.Err() != nil {
		// Row is persisted pending; a restarted hub replays it (the cancelled
		// context must not turn a shutdown into a dropped batch).
		return
	}
	if outcome := a.processReplayRowLocked(ctx, stored, a.lastAppliedSeqFor(b.agentID)); outcome == replayDeferred {
		a.notePendingDelivery(b.agentID)
	}
}

// deferBatchLocked persists a batch after a transient site/routing error and
// asks the pending auto-drain to retry it, instead of dropping queued messages.
// System reminders are rolled back because the batch did not deliver.
func (a *App) deferBatchLocked(ctx context.Context, b *deliveryBatch, reason string) {
	if a.persistPendingBatchLocked(ctx, b, reason) && ctx.Err() == nil {
		a.notePendingDelivery(b.agentID)
	}
	a.rollbackSystemReminders(b)
}

// persistPendingBatchLocked writes b.messages as pending delivery row(s)
// without attempting a wire send. It is the safety net for transient routing
// errors and for unflushed batches at dispatcher shutdown: messages already
// stored in the messages table must never disappear without a delivery row.
// Messages already covered by a pending/dispatched row are skipped so retries
// and repeated stop calls cannot create duplicate rows. Caller holds the
// per-agent delivery lock.
func (a *App) persistPendingBatchLocked(ctx context.Context, b *deliveryBatch, reason string) bool {
	if b == nil || len(b.messages) == 0 {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		ctx = context.WithoutCancel(ctx)
	}
	covered := a.pendingDeliveryMessageIDs(ctx, b.agentID)
	msgs := make([]shared.Message, 0, len(b.messages))
	for _, m := range b.messages {
		if m.ID != "" && covered[m.ID] {
			continue
		}
		msgs = append(msgs, m)
	}
	if len(msgs) == 0 {
		return false
	}
	parts := [][]shared.Message{msgs}
	if len(msgs) > 1 {
		if split := splitDeliveryMessagesByRoom(msgs); len(split) > 1 {
			parts = split
		}
	}
	requestedMode := runtime.ModeFollowup
	if agent, found, aerr := a.store.GetAgent(ctx, b.agentID); aerr == nil && found {
		if a.deliveryIsInterrupt(ctx, agent, msgs) && a.deliveryAgentBusy(ctx, b.agentID) {
			requestedMode = runtime.ModeSteer
		}
	}
	inserted := false
	for _, part := range parts {
		ids := delivery.CoalesceMessageIDs(part)
		idsJSON, _ := json.Marshal(ids)
		roomID := b.roomID
		if len(part) > 0 && part[0].RoomID != "" {
			roomID = part[0].RoomID
		}
		row := shared.Delivery{
			ID:            id.New("dlv"),
			AgentID:       b.agentID,
			RoomID:        roomID,
			MessageIDs:    string(idsJSON),
			RequestedMode: string(requestedMode),
			Status:        shared.DeliveryPending,
			CreatedAt:     nowString(),
		}
		stored, ierr := a.store.InsertDeliveryWithSeq(ctx, row)
		if ierr != nil {
			a.log.Warn("persist pending delivery failed", "agentId", b.agentID, "roomId", roomID,
				"reason", reason, "error", ierr)
			continue
		}
		inserted = true
		a.log.Info("delivery persisted pending", "deliveryId", stored.ID, "seq", stored.Seq,
			"agentId", b.agentID, "roomId", roomID, "messages", len(part), "reason", reason)
	}
	return inserted
}

// deliverSystemLocked handles non-room system reminders (no_reply) via their
// own persistent "system" delivery rows. Snapshot-less reminder rows keep the
// legacy join/rollback behavior (replay abandons them as best-effort);
// snapshot-backed items (kickoff/notices) are delivered as replayable rows.
func (a *App) deliverSystemLocked(ctx context.Context, b *deliveryBatch) {
	if len(b.system) == 0 {
		return
	}
	plain := make([]string, 0, len(b.system))
	flushPlain := func() bool {
		if len(plain) == 0 {
			return true
		}
		text := strings.Join(plain, "\n\n")
		plain = plain[:0]
		return a.deliverSystemRowLocked(ctx, b.agentID, text, "")
	}
	ok := true
	for _, item := range b.system {
		if item.snapshotJSON == "" {
			plain = append(plain, item.text)
			continue
		}
		if !flushPlain() || !a.deliverSystemRowLocked(ctx, b.agentID, item.text, item.snapshotJSON) {
			ok = false
			break
		}
	}
	if ok {
		ok = flushPlain()
	}
	if !ok {
		a.rollbackSystemReminders(b)
		return
	}
	b.systemRollbacks = nil
}

// deliverRawSystemLocked sends one raw text as a persistent "system" delivery
// row (no snapshot side effects; used by no_reply reminders).
func (a *App) deliverRawSystemLocked(ctx context.Context, agentID, text string) bool {
	return a.deliverSystemRowLocked(ctx, agentID, text, "")
}

// deliverSystemRowLocked sends one raw text as a persistent "system" delivery
// row. Shared by no_reply reminders and the unified idle notice push; notice
// rows carry a JSON snapshot so replay/settle can apply notified_seq and mark
// system notices delivered only after the row is known applied.
func (a *App) deliverSystemRowLocked(ctx context.Context, agentID, text, snapshotJSON string) bool {
	if text == "" {
		return false
	}
	if agent, found, err := a.store.GetAgent(ctx, agentID); err == nil && found {
		switch agent.Status {
		case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
			errText := "agent is " + agent.Status
			if le := a.lastErrorFor(agent.ID); le != "" {
				errText += ": " + le
			}
			a.publish("delivery.failed", map[string]any{
				"agentId": agentID, "roomId": "system", "messages": 0,
				"error": errText,
			})
			return false
		}
	}
	// Never put a system seq ahead of an older pending delivery.
	if a.replayPendingForAgentLocked(ctx, agentID) {
		if ctx.Err() == nil {
			a.notePendingDelivery(agentID)
		}
		a.log.Info("system message dropped: older pending delivery exists", "agentId", agentID)
		return false
	}
	// 8-T3: append the latest effective-instructions refresh when this agent
	// has not received the current version, and persist the final text in a
	// snapshot-backed row so replay can strip/recompute the same refresh block.
	deliveryText, instructionDigest := a.prepareInstructionDelivery(ctx, agentID, text, false)
	if strings.TrimSpace(deliveryText) == "" {
		return false
	}
	if snapshotJSON != "" {
		if snap, ok := parseNoticeSnapshot(snapshotJSON); ok {
			snap.Text = deliveryText
			if encoded := encodeNoticeSnapshot(snap); encoded != "" {
				snapshotJSON = encoded
			}
		}
	}
	now := nowString()
	row := shared.Delivery{ID: id.New("dlv"), AgentID: agentID, RoomID: "system",
		MessageIDs: "[]", RequestedMode: string(runtime.ModeFollowup), Status: shared.DeliveryPending,
		CreatedAt: now, NoticeSnapshot: snapshotJSON}
	stored, ierr := a.store.InsertDeliveryWithSeq(ctx, row)
	if ierr != nil {
		a.log.Warn("insert system delivery failed", "agentId", agentID, "error", ierr)
		return false
	}
	applied, lastErr := a.sendWithRetry(ctx, agentID, deliveryText, stored.ID, stored.Seq)
	if lastErr != nil {
		if errors.Is(lastErr, errDeliveryCancelled) {
			return false
		}
		if a.deliveryErrorTerminal(ctx, agentID, lastErr) {
			a.failDeliveryRow(ctx, stored, a.classifyDeliverySendError(ctx, agentID, lastErr), lastErr.Error(), true)
		} else if snapshotJSON != "" && ctx.Err() == nil {
			// Replayable system row: leave it pending and let the bounded
			// auto-drain/hello replay retry the same row/seq.
			a.notePendingDelivery(agentID)
		}
		return false
	}
	// Record immediately after the runtime accepted the send, before the
	// snapshot/finalize DB writes that may fail and leave the row replayable.
	a.recordDeliveredInstructionVersion(agentID, instructionDigest)
	// Apply snapshot side effects BEFORE finalizing applied: a crash between
	// them leaves the row replayable, and replay settlement reapplies the
	// idempotent snapshot instead of re-pushing a duplicate notice.
	if snapshotJSON != "" {
		snap, ok := parseNoticeSnapshot(snapshotJSON)
		if !ok {
			a.log.Warn("decode notice snapshot failed", "agentId", agentID, "deliveryId", stored.ID)
			a.notePendingDelivery(agentID)
			return false
		}
		if err := a.applyNoticeSnapshot(ctx, agentID, snap); err != nil {
			a.log.Warn("apply notice snapshot failed", "agentId", agentID, "deliveryId", stored.ID, "error", err)
			a.notePendingDelivery(agentID)
			return false
		}
	}
	changed, ferr := a.store.FinalizeDeliveryCAS(ctx, stored.ID, shared.DeliveryApplied, string(applied), "")
	if ferr != nil {
		a.log.Warn("finalize system delivery failed", "agentId", agentID, "deliveryId", stored.ID, "error", ferr)
		a.notePendingDelivery(agentID)
		return false
	}
	if !changed {
		// A concurrent node revoke cancelled the row: keep it failed.
		a.clearDeliveryCancelled(stored.ID)
		return false
	}
	return true
}

// rollbackSystemReminders runs the failure callbacks of any queued system
// reminders in b and clears them so a retry/drain cannot invoke them twice.
func (a *App) rollbackSystemReminders(b *deliveryBatch) {
	if b == nil || len(b.systemRollbacks) == 0 {
		return
	}
	callbacks := b.systemRollbacks
	b.systemRollbacks = nil
	for _, fn := range callbacks {
		if fn != nil {
			fn()
		}
	}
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

// sendWithRetry sends one persisted delivery row with retry/backoff and a
// stable request id + seq (the node dedupes by seq/requestId; at-least-once).
//
// M6.5 state transitions: before every wire attempt the row is marked
// `dispatched` (no attempts increment); a failed attempt increments attempts and
// reverts the row to `pending` with last_error. Transport-class errors return
// after the retry budget and leave the row pending for the bounded auto-drain
// retry (and hello replay); terminal errors return immediately so the caller
// can finalise `failed`.
func (a *App) sendWithRetry(ctx context.Context, agentID, text, requestID string, seq int64) (runtime.Mode, error) {
	return a.sendWithRetryMode(ctx, agentID, text, requestID, seq, false)
}

// sendWithRetryMode is sendWithRetry with the 4-T6 interrupt flag. Interrupt
// rows keep the same persisted requestId/seq across transport retries, while
// their internal steer/cancel/followup-fallback transitions are handled per
// attempt (see delivery_interrupt.go).
func (a *App) sendWithRetryMode(ctx context.Context, agentID, text, requestID string, seq int64, interrupt bool) (runtime.Mode, error) {
	return a.sendWithRetryInterrupt(ctx, agentID, text, requestID, seq, interrupt, false)
}

func (a *App) sendWithRetryInterrupt(ctx context.Context, agentID, text, requestID string, seq int64, interrupt, requestedSteer bool) (runtime.Mode, error) {
	maxAttempts := a.deliveryRetryMax
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var (
		applied runtime.Mode
		lastErr error
	)
	interruptState := &interruptSendState{replaySteer: requestedSteer}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if a.consumeDeliveryCancelled(ctx, requestID) {
			return "", errDeliveryCancelled
		}
		// Mark dispatched BEFORE the wire attempt so a crash mid-send is
		// visible as `dispatched` for replay. Attempts are counted on failures.
		// The store refuses terminal rows, so a cancelled row stays failed.
		_ = a.store.FinalizeDelivery(ctx, requestID, shared.DeliveryDispatched, "", "")
		if a.consumeDeliveryCancelled(ctx, requestID) {
			return "", errDeliveryCancelled
		}
		if interrupt {
			applied, lastErr = a.sendInterruptAttempt(ctx, agentID, text, requestID, seq, interruptState)
		} else {
			applied, lastErr = a.sendDeliverySeqMode(ctx, agentID, text, requestID, seq, runtime.ModeFollowup)
		}
		if lastErr == nil {
			// A cancellation that landed while we waited for the node wins:
			// consume it so the caller does not finalise this row applied.
			if a.consumeDeliveryCancelled(ctx, requestID) {
				return "", errDeliveryCancelled
			}
			return applied, nil
		}
		a.log.Warn("delivery attempt failed", "agentId", agentID, "attempt", attempt, "max", maxAttempts, "error", lastErr)
		if a.consumeDeliveryCancelled(ctx, requestID) {
			// A site change / node revoke cancelled this row while we were
			// waiting for the node: keep it failed (do not overwrite with pending).
			return "", errDeliveryCancelled
		}
		// Transport-class errors keep the row pending with last_error (never
		// failed, no delivery.failed, no cursor advance). Terminal errors are
		// finalised `failed` by the caller after this returns. An accepted
		// followup persists its real applied mode=followup so replay never
		// mistakes it for an unapplied steer row.
		_ = a.store.UpdateDelivery(ctx, requestID, shared.DeliveryPending, "", false, lastErr.Error())
		if a.deliveryErrorTerminal(ctx, agentID, lastErr) {
			return "", lastErr
		}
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
	if ctx.Err() == nil {
		// The row remains pending after the bounded immediate attempts:
		// schedule the auto-drain backoff retry (capacity may free when the
		// current runtime turn finishes).
		a.notePendingDelivery(agentID)
	}
	return "", lastErr
}

// sendDelivery sends one delivery attempt without an explicit seq (the runtime
// Port legacy path, used by direct unit-test calls); production delivery rows go
// through sendDeliverySeq with their persisted seq.
func (a *App) sendDelivery(ctx context.Context, agentID, text, requestID string) (runtime.Mode, error) {
	return a.sendDeliverySeq(ctx, agentID, text, requestID, 0)
}

// sendDeliverySeq keeps the legacy followup-only signature for existing
// callers/tests.
func (a *App) sendDeliverySeq(ctx context.Context, agentID, text, requestID string, seq int64) (runtime.Mode, error) {
	return a.sendDeliverySeqMode(ctx, agentID, text, requestID, seq, runtime.ModeFollowup)
}

// sendDeliverySeq sends one delivery attempt and, in node mode, wires the M6.4
// implicit wake in front of it:
//   - snapshot says the node process is sleeping/stopped while the DB status is
//     still idle/running → hub.agent.start (DB spec + session) first, without
//     touching agents.status;
//   - snapshot unknown/stale but the deliver ack is AGENT_NOT_RUNNING and the DB
//     status is still idle/running → wake once and retry the deliver exactly
//     once (same delivery id + seq, so node-side dedupe stays safe).
//
// Explicit stopped/created/error/archived DB states are never auto-woken.
func (a *App) sendDeliverySeqMode(ctx context.Context, agentID, text, requestID string, seq int64, mode runtime.Mode) (runtime.Mode, error) {
	res, err := a.sendDeliverySeqModeResult(ctx, agentID, text, requestID, seq, mode)
	return normalizeInterruptApplied(res.Applied, mode), err
}

func (a *App) sendDeliverySeqModeResult(ctx context.Context, agentID, text, requestID string, seq int64, mode runtime.Mode) (runtime.DeliveryResult, error) {
	if mode != runtime.ModeSteer {
		mode = runtime.ModeFollowup
	}
	if a.nodeExecution {
		if err := a.preWakeForDelivery(ctx, agentID); err != nil {
			return runtime.DeliveryResult{}, err
		}
	}
	res, lastErr := a.sendDeliveryOnceModeResult(ctx, agentID, text, requestID, seq, mode)
	if lastErr == nil || !a.nodeExecution {
		return res, lastErr
	}
	if woke, werr := a.wakeAfterAgentNotRunning(ctx, agentID, lastErr); werr != nil {
		return runtime.DeliveryResult{}, werr
	} else if woke {
		return a.sendDeliveryOnceModeResult(ctx, agentID, text, requestID, seq, mode)
	}
	return res, lastErr
}

// sendDeliveryOnce prefers the M6.5 seq-carrying broker method, then the M6.3
// SendWithRequestID interface, then the plain runtime.Port Send. In-process
// fake runtimes keep working through the fallbacks.
func (a *App) sendDeliveryOnce(ctx context.Context, agentID, text, requestID string, seq int64) (runtime.Mode, error) {
	return a.sendDeliveryOnceMode(ctx, agentID, text, requestID, seq, runtime.ModeFollowup)
}

func (a *App) sendDeliveryOnceMode(ctx context.Context, agentID, text, requestID string, seq int64, mode runtime.Mode) (runtime.Mode, error) {
	res, err := a.sendDeliveryOnceModeResult(ctx, agentID, text, requestID, seq, mode)
	return normalizeInterruptApplied(res.Applied, mode), err
}

func (a *App) sendDeliveryOnceModeResult(ctx context.Context, agentID, text, requestID string, seq int64, mode runtime.Mode) (runtime.DeliveryResult, error) {
	if mode != runtime.ModeSteer {
		mode = runtime.ModeFollowup
	}
	if sender, ok := a.runtime.(interface {
		SendWithSeqResult(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error)
	}); ok {
		res, err := sender.SendWithSeqResult(ctx, agentID, text, mode, requestID, seq)
		if err == nil && res.Applied == "" {
			res.Applied = mode
		}
		return res, err
	}
	if sender, ok := a.runtime.(interface {
		SendWithSeq(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error)
	}); ok {
		applied, err := sender.SendWithSeq(ctx, agentID, text, mode, requestID, seq)
		if err == nil && applied == "" {
			applied = mode
		}
		return runtime.DeliveryResult{Applied: applied}, err
	}
	if sender, ok := a.runtime.(interface {
		SendWithRequestIDResult(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error)
	}); ok {
		res, err := sender.SendWithRequestIDResult(ctx, agentID, text, mode, requestID)
		if err == nil && res.Applied == "" {
			res.Applied = mode
		}
		return res, err
	}
	if sender, ok := a.runtime.(interface {
		SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
	}); ok {
		applied, err := sender.SendWithRequestID(ctx, agentID, text, mode, requestID)
		if err == nil && applied == "" {
			applied = mode
		}
		return runtime.DeliveryResult{Applied: applied}, err
	}
	applied, err := a.runtime.Send(ctx, agentID, text, mode)
	if err == nil && applied == "" {
		applied = mode
	}
	return runtime.DeliveryResult{Applied: applied}, err
}

// recoverQueuedDeliveries is the M6.5 hub-startup hook. It no longer fails or
// re-queues pending/dispatched deliveries: rows left by a crash (including the
// legacy queued/sent spellings, normalized by the store) are preserved and
// replayed when the owning node reconnects and sends node.hello (lastAppliedSeq
// reconcile). Agents with pending rows are woken from their DB session by that
// replay.
func (a *App) recoverQueuedDeliveries(ctx context.Context) {
	agents, err := a.store.ListPendingDeliveryAgents(ctx)
	if err != nil {
		a.log.Warn("recover deliveries: list pending agents failed", "error", err)
		return
	}
	if len(agents) > 0 {
		a.log.Info("pending deliveries preserved for node hello replay", "agents", len(agents))
	}
}
