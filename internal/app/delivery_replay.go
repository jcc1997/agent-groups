package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"agent-groups/internal/domain/delivery"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// M6.5 Hub-side delivery seq / replay / recovery.
//
// Every room batch gets one persistent delivery row with an atomically allocated
// per-agent seq (InsertDeliveryWithSeq). The row is inserted `pending`; each
// wire attempt flips it to `dispatched`; success → `applied` (+cursor/notice),
// terminal errors → `failed`, transport-class errors stay `pending` (or
// dispatched) for the next node.hello replay.
//
// A node.hello snapshot carries lastAppliedSeq per agent. Replay settles
// seq<=lastAppliedSeq without re-sending (ack loss / already applied; cursor is
// repaired from message_ids) and re-sends the first seq>lastAppliedSeq rows in
// seq order. Replay is asynchronous (never blocks the WS read loop) and
// serialized with live batches by a per-agent delivery mutex — a higher seq is
// never sent while an older pending row still exists.

// errDeliveryCancelled marks a row cancelled by a site change before/while its
// send was being prepared. The row has already been finalised `failed` with
// last_error "site changed"; callers must not overwrite it or advance cursors.
var errDeliveryCancelled = errors.New("delivery cancelled: site changed")

type replayOutcome int

const (
	replayApplied  replayOutcome = iota // sent+applied, or settled via lastAppliedSeq
	replayFailed                        // terminal failed; continue with the next seq
	replayDeferred                      // transport-class failure; stop (seq order)
)

// ----- per-agent delivery serialization + site-cancel markers -----

// agentDeliveryMutex returns the per-agent delivery mutex (created lazily).
func (a *App) agentDeliveryMutex(agentID string) *sync.Mutex {
	a.deliveryLocksMu.Lock()
	defer a.deliveryLocksMu.Unlock()
	if a.deliveryLocks == nil {
		a.deliveryLocks = map[string]*sync.Mutex{}
	}
	mu := a.deliveryLocks[agentID]
	if mu == nil {
		mu = &sync.Mutex{}
		a.deliveryLocks[agentID] = mu
	}
	return mu
}

func (a *App) lockAgentDelivery(agentID string) func() {
	mu := a.agentDeliveryMutex(agentID)
	mu.Lock()
	return mu.Unlock
}

// tryLockAgentDelivery acquires the per-agent delivery lock without blocking.
// It is used by best-effort background sweeps that must never wait behind a
// live send.
func (a *App) tryLockAgentDelivery(agentID string) (func(), bool) {
	mu := a.agentDeliveryMutex(agentID)
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

func (a *App) markDeliveryCancelled(id string) {
	a.deliveryCancelMu.Lock()
	if a.deliveryCancelled == nil {
		a.deliveryCancelled = map[string]bool{}
	}
	a.deliveryCancelled[id] = true
	a.deliveryCancelMu.Unlock()
}

func (a *App) isDeliveryCancelled(id string) bool {
	a.deliveryCancelMu.Lock()
	defer a.deliveryCancelMu.Unlock()
	return a.deliveryCancelled[id]
}

// appContext returns the App lifecycle context (or Background when Start was
// not called, e.g. bare unit tests of the broker).
func (a *App) appContext() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// lastAppliedSeqFor returns the node-reported applied checkpoint for agentID
// from the in-memory snapshot/ack projection (0 = unknown).
func (a *App) lastAppliedSeqFor(agentID string) int64 {
	if a.broker == nil {
		return 0
	}
	if p, ok := a.broker.agentProjection(agentID); ok {
		return p.LastAppliedSeq
	}
	return 0
}

// ----- delivery row helpers -----

func parseDeliveryMessageIDs(raw string) []string {
	var ids []string
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	return ids
}

func deliveryMessageCount(raw string) int {
	return len(parseDeliveryMessageIDs(raw))
}

// loadDeliveryMessages loads the row's message ids in their original order.
// missing=true when at least one referenced message no longer exists.
func (a *App) loadDeliveryMessages(ctx context.Context, ids []string) (ordered []shared.Message, missing bool) {
	if len(ids) == 0 {
		return nil, false
	}
	found, err := a.store.MessagesByIDs(ctx, ids)
	if err != nil {
		a.log.Warn("load delivery messages failed", "ids", len(ids), "error", err)
		return nil, true
	}
	byID := make(map[string]shared.Message, len(found))
	for _, m := range found {
		byID[m.ID] = m
	}
	ordered = make([]shared.Message, 0, len(ids))
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			missing = true
			continue
		}
		ordered = append(ordered, m)
	}
	return ordered, missing
}

// advanceCursorForMessages advances each touched room's agent cursor to at
// least the max delivered message seq (never moves it backwards). Idempotent:
// used both after a normal applied delivery and when settling ack-lost rows.
func (a *App) advanceCursorForMessages(ctx context.Context, agentID string, msgs []shared.Message) {
	maxByRoom := map[string]int64{}
	for _, m := range msgs {
		if m.Seq > maxByRoom[m.RoomID] {
			maxByRoom[m.RoomID] = m.Seq
		}
	}
	for room, seq := range maxByRoom {
		cur, err := a.store.CursorGet(ctx, agentID, rooms.RoomScope(room))
		if err == nil && seq <= cur {
			continue
		}
		if err := a.store.CursorSet(ctx, agentID, rooms.RoomScope(room), seq, nowString()); err != nil {
			a.log.Warn("advance cursor failed", "agentId", agentID, "roomId", room, "error", err)
		}
	}
}

// completeDeliverySuccess finalises an applied delivery: status applied, cursor
// advance, turn record/span + delivery note (for live and replayed unsent
// rows; ack-lost settlement uses settleAppliedDelivery).
func (a *App) completeDeliverySuccess(ctx context.Context, row shared.Delivery, applied runtime.Mode, msgs []shared.Message) {
	// Advance the cursor BEFORE persisting the terminal `applied` row: anyone
	// who waits for the row (tests, replay, operators) must never observe
	// "applied" with a stale cursor. Cursor writes are idempotent and an
	// ahead-of-row cursor is repaired by replay, so this order is also the
	// safer one if the process dies between the two writes.
	a.advanceCursorForMessages(ctx, row.AgentID, msgs)
	_ = a.store.FinalizeDelivery(ctx, row.ID, shared.DeliveryApplied, string(applied), "")
	roomID := row.RoomID
	if roomID == "" && len(msgs) > 0 {
		roomID = msgs[0].RoomID
	}
	a.noteDelivery(row.AgentID, row.ID, roomID)
	mode := string(applied)
	if mode == "" {
		mode = string(runtime.ModeFollowup)
	}
	_, turnSpan := a.startSpan(ctx, "agent.turn", map[string]any{
		"agent.id": row.AgentID, "room.id": roomID, "delivery.id": row.ID, "mode": mode,
	})
	a.noteTurnSpan(row.AgentID, turnSpan)
	msgRefs := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		msgRefs = append(msgRefs, map[string]any{"roomId": m.RoomID, "seq": m.Seq, "kind": m.Kind})
	}
	traceID := ""
	if a.tracer != nil {
		traceID = a.tracer.TraceIDFrom(ctx)
	}
	a.turnRecordStart(row.ID, row.AgentID, roomID, msgRefs, traceID)
	a.scheduleNoticeCheck(ctx, row.AgentID)
}

// settleAppliedDelivery settles a row the node already applied (ack lost or a
// crash between ack and the hub's applied write) without re-sending anything:
// status applied, snapshot side effects applied (notified_seq/notices
// delivered), cursor repaired from message_ids. No turn record is created
// (it may already exist from the first attempt / the node side).
func (a *App) settleAppliedDelivery(ctx context.Context, row shared.Delivery, msgs []shared.Message) {
	mode := strings.TrimSpace(row.AppliedMode)
	if mode == "" {
		if strings.EqualFold(strings.TrimSpace(row.RequestedMode), string(runtime.ModeSteer)) {
			// A requested-steer row with no persisted applied mode was actually
			// applied as followup (the runtime accepted it); never settle it as
			// steer. Prefer the Node snapshot's real checkpoint applied mode,
			// and default to followup for old nodes lacking the field.
			if a.nodeExecution && a.broker != nil {
				if p, ok := a.broker.agentProjection(row.AgentID); ok && p.LastAppliedSeq == row.Seq {
					m := strings.TrimSpace(p.LastAppliedMode)
					if m == string(runtime.ModeSteer) || m == string(runtime.ModeFollowup) {
						mode = m
					}
				}
			}
			if mode == "" {
				mode = string(runtime.ModeFollowup)
			}
		} else {
			mode = row.RequestedMode
		}
	}
	// Apply notice snapshot BEFORE finalizing applied: if the process dies
	// between the two writes, the row stays replayable and the idempotent
	// snapshot is reapplied on the next settlement instead of re-pushing a
	// duplicate notice. A snapshot that fails to apply leaves the row pending.
	if snap, ok := parseNoticeSnapshot(row.NoticeSnapshot); ok {
		if err := a.applyNoticeSnapshot(ctx, row.AgentID, snap); err != nil {
			a.log.Warn("settle applied: apply notice snapshot failed", "deliveryId", row.ID,
				"agentId", row.AgentID, "error", err)
			return
		}
	}
	_ = a.store.FinalizeDelivery(ctx, row.ID, shared.DeliveryApplied, mode, "")
	a.advanceCursorForMessages(ctx, row.AgentID, msgs)
	a.scheduleNoticeCheck(ctx, row.AgentID)
	a.log.Info("delivery settled via lastAppliedSeq (no re-send)", "deliveryId", row.ID, "agentId", row.AgentID, "seq", row.Seq)
}

// failDeliveryRow finalises a terminal failure (status failed + failure class
// + optional delivery.failed event). Transport-class errors never call this.
// An abandoned row is an explicit dead-letter: it additionally gets a
// delivery.dead_lettered audit entry so it can be found and requeued manually.
func (a *App) failDeliveryRow(ctx context.Context, row shared.Delivery, class deliveryFailureClass, reason string, notify bool) {
	if err := a.store.FinalizeDeliveryFailure(ctx, row.ID, class.String(), reason); err != nil {
		a.log.Warn("finalize delivery failure failed", "deliveryId", row.ID, "agentId", row.AgentID, "error", err)
	}
	if class.isAbandoned() {
		a.log.Warn("delivery dead-lettered", "deliveryId", row.ID, "agentId", row.AgentID,
			"seq", row.Seq, "roomId", row.RoomID, "attempts", row.Attempts, "error", reason)
	} else {
		a.log.Info("delivery failed terminally (deferred)", "deliveryId", row.ID, "agentId", row.AgentID,
			"seq", row.Seq, "roomId", row.RoomID, "error", reason)
	}
	if notify {
		// Surface the failure to the agent sender(s) in a durable inbox
		// notice + audit + log (who did not receive and why); storage,
		// replay and cursor semantics are unchanged.
		a.notifyDeliveryFailure(ctx, row, reason)
		a.publish("delivery.failed", map[string]any{
			"agentId":  row.AgentID,
			"roomId":   row.RoomID,
			"messages": deliveryMessageCount(row.MessageIDs),
			"error":    reason,
		})
	}
	if class.isAbandoned() {
		ids := parseDeliveryMessageIDs(row.MessageIDs)
		sourceMessage := ""
		if len(ids) > 0 {
			sourceMessage = ids[0]
		}
		detail := map[string]any{
			"deliveryId":   row.ID,
			"seq":          row.Seq,
			"roomId":       row.RoomID,
			"attempts":     row.Attempts,
			"messageIds":   ids,
			"failureClass": class.String(),
			"error":        reason,
			"autoRetry":    false,
			"hint":         "manual requeue via delivery_requeue (CoS/Boss) after the target is runnable",
		}
		if err := a.auditWith(ctx, a.store, "system", "delivery.dead_lettered", row.AgentID, row.RoomID, sourceMessage, detail); err != nil {
			a.log.Warn("dead-letter audit write failed", "deliveryId", row.ID, "error", err)
		}
		// I2: the dead-letter is now resolved, so the contiguous resolved prefix
		// may move and unblock room_say even though cursor stays behind. The
		// per-agent delivery lock is held by every failDeliveryRow caller.
		a.advanceResolvedWatermarkLocked(ctx, row.AgentID, row.RoomID)
	}
	// Terminal/abandoned notice rows must NOT immediately schedule a fresh
	// notice check: the agent is still idle and the same terminal failure would
	// rebuild a new snapshot row every window (1Hz failure loop). The pending
	// notice rows/rooms remain unnotified; a later external trigger (idle
	// transition, start/turn end, new room message) or notice_list can retry.
}

// deliveryErrorTerminal classifies a send error. Transport-class errors
// (NODE_OFFLINE / NODE_ACK_TIMEOUT / WAKE_TIMEOUT / QUEUE_FULL / other runtime
// backpressure / AGENT_NOT_RUNNING while the DB status is still runnable /
// closed connections / unknown in-process errors) are retryable and keep the
// row pending for auto-drain retry and replay. Explicit terminal errors
// (agent stopped/error/archived, missing runtime/config, bad protocol args)
// fail the row.
func (a *App) deliveryErrorTerminal(ctx context.Context, agentID string, err error) bool {
	if err == nil || errors.Is(err, errDeliveryCancelled) {
		return false
	}
	se, ok := shared.AsError(err)
	if !ok {
		// In-process runtimes and context cancellation: treat as transport-class.
		return false
	}
	switch se.Code {
	case shared.CodeNodeOffline, shared.CodeWakeTimeout, "NODE_ACK_TIMEOUT", "QUEUE_FULL", "BUSY":
		return false
	case shared.CodeAgentNotRunning:
		agent, found, gerr := a.store.GetAgent(ctx, agentID)
		if gerr != nil || !found {
			return true
		}
		return !autoWakeStatus(agent.Status)
	case shared.CodeRuntimeUnavailable, shared.CodeRuntimeConfigRequired, shared.CodeRuntimeVersionUnsupported,
		shared.CodeBadArg, shared.CodeForbidden, shared.CodeNotFound, shared.CodeUnauthorized,
		shared.CodeProtocolMismatch, shared.CodeNodeImmutable:
		return true
	}
	return false
}

// pendingDeliveryMessageIDs returns the message ids already covered by
// pending/dispatched rows for agentID (used to de-duplicate backlog enqueue).
func (a *App) pendingDeliveryMessageIDs(ctx context.Context, agentID string) map[string]bool {
	out := map[string]bool{}
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		return out
	}
	for _, row := range rows {
		for _, id := range parseDeliveryMessageIDs(row.MessageIDs) {
			out[id] = true
		}
	}
	return out
}

// ----- site-change cancellation -----

// cancelStaleSiteDeliveries fails pending/dispatched rows for agentID whose
// room is no longer the agent's current site (site change). Rows are marked
// failed "site changed" (no cursor advance, no delivery.failed event) and the
// in-memory cancel marker prevents an in-flight preparation from sending them.
func (a *App) cancelStaleSiteDeliveries(ctx context.Context, agentID, currentRoomID string) {
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		a.log.Warn("cancel stale deliveries: list failed", "agentId", agentID, "error", err)
		return
	}
	for _, row := range rows {
		if row.RoomID == "" || row.RoomID == "system" || row.RoomID == currentRoomID {
			continue
		}
		// Office-leader guarantee: niuma-authored office messages remain
		// deliverable to that office's leader even after the leader's site
		// changes, so a pending row for them is not stale.
		if a.deliveryRowOfficeLeader(ctx, agentID, row) {
			continue
		}
		a.markDeliveryCancelled(row.ID)
		_ = a.store.FinalizeDeliveryFailure(ctx, row.ID, deliveryFailureDeferred.String(), "site changed: delivery room is no longer the agent's current site")
		a.log.Info("delivery cancelled: site changed", "deliveryId", row.ID, "agentId", agentID,
			"seq", row.Seq, "roomId", row.RoomID, "currentSite", currentRoomID)
	}
}

// deliveryRowHasSendAttempt reports whether a replay row carries evidence that
// the Hub actually attempted to send it (attempts counted after a failed wire
// attempt, or status dispatched left by a pre-send crash / lost ack). Only
// such rows may be settled applied from lastAppliedSeq.
func deliveryRowHasSendAttempt(row shared.Delivery) bool {
	if row.Attempts > 0 {
		return true
	}
	switch row.Status {
	case shared.DeliveryDispatched, "sent":
		return true
	}
	return false
}

// ----- replay -----

// threadRootsForMessages loads the root message of every threaded message in
// msgs so the envelope can render each thread line with its root context.
func (a *App) threadRootsForMessages(ctx context.Context, msgs []shared.Message) map[string]shared.Message {
	ids := make([]string, 0)
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.ThreadRootID != "" && !seen[m.ThreadRootID] {
			seen[m.ThreadRootID] = true
			ids = append(ids, m.ThreadRootID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	roots, err := a.store.MessagesByIDs(ctx, ids)
	if err != nil {
		a.log.Warn("load thread roots for envelope failed", "count", len(ids), "error", err)
		return nil
	}
	out := make(map[string]shared.Message, len(roots))
	for _, r := range roots {
		out[r.ID] = r
	}
	return out
}

// replaySystemRowLocked handles a pending/dispatched RoomID=="system" row.
// Legacy no_reply reminders are ephemeral and have no snapshot (abandoned as
// before). Unified notice rows carry a snapshot: resend the exact stored text
// only while the agent is idle, then apply the snapshot before finalizing
// applied. Transport failures stay pending for auto-drain/hello replay.
func (a *App) replaySystemRowLocked(ctx context.Context, row shared.Delivery) replayOutcome {
	snap, ok := parseNoticeSnapshot(row.NoticeSnapshot)
	if !ok || strings.TrimSpace(snap.Text) == "" {
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, "system reminder cannot be replayed after transport failure", false)
		return replayFailed
	}
	agent, found, gerr := a.store.GetAgent(ctx, row.AgentID)
	if gerr != nil || !found {
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, "agent not found", true)
		return replayFailed
	}
	switch agent.Status {
	case shared.AgentStopped, shared.AgentError, shared.AgentArchived, shared.AgentCreated:
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned,
			"notice not pushed while agent is "+agent.Status, true)
		return replayFailed
	case shared.AgentIdle:
		if a.hasInflight(row.AgentID) {
			return replayDeferred
		}
	default:
		// Busy: never interrupt; wait for the next idle transition hook.
		return replayDeferred
	}
	// A pull via notice_list may have already applied the same side effects
	// while this transport-failed row was waiting to replay: settle it without
	// re-pushing the same notice.
	if a.noticeSnapshotSatisfied(ctx, row.AgentID, snap) {
		// Skipped send: never record a delivered instruction version here.
		mode := row.AppliedMode
		if mode == "" {
			mode = row.RequestedMode
		}
		_ = a.store.FinalizeDelivery(ctx, row.ID, shared.DeliveryApplied, mode, "")
		a.scheduleNoticeCheck(ctx, row.AgentID)
		return replayApplied
	}
	// 8-T3: the persisted snapshot text may carry an older refresh block.
	// Strip it, then recompute from the current delivered version (no block if
	// already delivered/refreshed, latest block if changed, same block if still
	// pending) so a replay never sends a stale or duplicate refresh block.
	baseText := stripInstructionRefresh(snap.Text)
	deliveryText, instructionDigest := a.prepareInstructionDelivery(ctx, row.AgentID, baseText, false)
	if strings.TrimSpace(deliveryText) == "" {
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, "notice text is empty after instruction refresh", false)
		return replayFailed
	}
	applied, lastErr := a.sendWithRetry(ctx, row.AgentID, deliveryText, row.ID, row.Seq)
	if lastErr != nil {
		if errors.Is(lastErr, errDeliveryCancelled) {
			return replayFailed
		}
		if a.deliveryErrorTerminal(ctx, row.AgentID, lastErr) {
			a.failDeliveryRow(ctx, row, a.classifyDeliverySendError(ctx, row.AgentID, lastErr), lastErr.Error(), true)
			return replayFailed
		}
		// Transport-class: row stays pending; auto-drain/hello replay retries.
		return replayDeferred
	}
	// Record immediately after the runtime accepted the send, before the
	// snapshot/finalize DB writes that may fail and leave the row replayable.
	a.recordDeliveredInstructionVersion(row.AgentID, instructionDigest)
	if err := a.applyNoticeSnapshot(ctx, row.AgentID, snap); err != nil {
		a.log.Warn("replay notice: apply snapshot failed", "deliveryId", row.ID, "agentId", row.AgentID, "error", err)
		a.notePendingDelivery(row.AgentID)
		return replayDeferred
	}
	_ = a.store.FinalizeDelivery(ctx, row.ID, shared.DeliveryApplied, string(applied), "")
	a.scheduleNoticeCheck(ctx, row.AgentID)
	return replayApplied
}

// processReplayRowLocked handles one pending/dispatched delivery row in seq
// order. Must be called with the per-agent delivery lock held.
func (a *App) processReplayRowLocked(ctx context.Context, row shared.Delivery, lastApplied int64) replayOutcome {
	if a.isDeliveryCancelled(row.ID) {
		return replayFailed
	}
	ids := parseDeliveryMessageIDs(row.MessageIDs)
	msgs, missing := a.loadDeliveryMessages(ctx, ids)

	// 1) ack lost / already applied on the node: settle without re-sending,
	//    but ONLY when this row carries real send-attempt evidence (attempts or
	//    ever-dispatched). A requeued/never-attempted row whose seq is already
	//    at/below the node checkpoint cannot be settled (it was never actually
	//    delivered) nor sent (the Node dedupes it and fake-ACKs) — dead-letter
	//    it with the reason instead of fabricating an applied row.
	if row.Seq > 0 && row.Seq <= lastApplied {
		if deliveryRowHasSendAttempt(row) {
			a.settleAppliedDelivery(ctx, row, msgs)
			return replayApplied
		}
		reason := fmt.Sprintf("requeued/unattempted delivery seq %d <= node lastAppliedSeq %d; refusing false applied without a send attempt (resend as a new message)", row.Seq, lastApplied)
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, reason, true)
		return replayFailed
	}

	// 2) system rows: reminders have no message rows to rebuild text from;
	//    notice rows carry their snapshot text so they can be resent or
	//    settled without losing/duplicating the notice.
	if row.RoomID == "system" {
		return a.replaySystemRowLocked(ctx, row)
	}

	// 3) a room batch whose messages vanished cannot be reconstructed.
	if len(ids) > 0 && (missing || len(msgs) == 0) {
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, "messages missing: cannot rebuild delivery envelope", true)
		return replayFailed
	}

	agent, found, gerr := a.store.GetAgent(ctx, row.AgentID)
	if gerr != nil || !found {
		a.failDeliveryRow(ctx, row, deliveryFailureAbandoned, "agent not found", true)
		return replayFailed
	}
	if agent.Status == shared.AgentStopped || agent.Status == shared.AgentError || agent.Status == shared.AgentArchived {
		errText := "agent is " + agent.Status
		if le := a.lastErrorFor(agent.ID); le != "" {
			errText += ": " + le
		}
		a.failDeliveryRow(ctx, row, classifyAgentTerminalFailure(agent.Status, errText), errText, true)
		return replayFailed
	}

	if len(msgs) > 0 {
		// Site gate: non-office room messages are only delivered while their
		// room is the agent's current site; stale-site rows stay deferred and
		// never advance the old-room cursor. Office-routed messages are routed
		// per recipient: addressed messages are delivered regardless of site
		// (leader exception / niuma team room), while messages never meant for
		// this agent are dropped from the row and never replayed to it.
		siteRoomID, _, ok, serr := a.resolveSiteRoomID(ctx, a.store, row.AgentID)
		if serr != nil {
			// Transient store/context error: keep the row pending (never
			// finalise it as a site change); auto-drain/hello replay retries.
			a.log.Warn("delivery replay deferred: resolve site failed", "deliveryId", row.ID,
				"agentId", row.AgentID, "error", serr)
			return replayDeferred
		}
		kept := make([]shared.Message, 0, len(msgs))
		allowed := true
		transient := false
		for _, m := range msgs {
			deliverable, derr := a.messageDeliverableTo(ctx, a.store, row.AgentID, m, siteRoomID, ok)
			if derr != nil {
				a.log.Warn("delivery replay deferred: routing check failed", "deliveryId", row.ID,
					"agentId", row.AgentID, "messageId", m.ID, "error", derr)
				transient = true
				break
			}
			if deliverable {
				kept = append(kept, m)
				continue
			}
			_, office, routable, rerr := a.officeRoomRoutability(ctx, a.store, m)
			if rerr != nil {
				a.log.Warn("delivery replay deferred: office routing check failed", "deliveryId", row.ID,
					"agentId", row.AgentID, "messageId", m.ID, "error", rerr)
				transient = true
				break
			}
			if office && routable {
				continue // office message addressed to someone else: never replay to this agent
			}
			allowed = false
			break
		}
		if transient {
			return replayDeferred
		}
		if allowed {
			msgs = kept
		}
		if !allowed {
			a.failDeliveryRow(ctx, row, deliveryFailureDeferred, "site changed: delivery room is no longer the agent's site", false)
			return replayFailed
		}
		if len(msgs) == 0 {
			a.settleAppliedDelivery(ctx, row, nil)
			return replayApplied
		}
	} else {
		// Nothing left to deliver: settle applied without re-sending.
		a.settleAppliedDelivery(ctx, row, nil)
		return replayApplied
	}

	// Every agent envelope strips the Boss page context (viewId/viewUrl):
	// the site record stays on the Boss message view only, and CoS reads the
	// current site through page_router action=current.
	for i := range msgs {
		msgs[i].ViewID = ""
		msgs[i].ViewURL = ""
	}
	if agent.Role != shared.RoleCoS {
		// Leader/Niuma envelopes must carry zero Boss trace: the message is
		// simply CoS-authored to them. The CoS keeps the marker so the
		// renderer appends "Boss 说的".
		for i := range msgs {
			msgs[i].BossAuthored = false
		}
	}
	envelope := delivery.RenderEnvelopeWithRoots(msgs, nil, a.threadRootsForMessages(ctx, msgs))
	// 8-T3: append the latest effective instructions/skills when this agent's
	// delivered version is stale; no-op when already current.
	text, instructionDigest := a.prepareInstructionDelivery(ctx, row.AgentID, envelope, false)

	inflightRooms := []string{row.RoomID}
	for _, m := range msgs {
		inflightRooms = append(inflightRooms, m.RoomID)
	}
	a.setInflight(row.AgentID, inflightRooms...)
	defer a.clearInflight(row.AgentID)

	interrupt := a.deliveryRowIsInterrupt(ctx, agent, row, msgs)
	requestedSteer := strings.EqualFold(strings.TrimSpace(row.RequestedMode), string(runtime.ModeSteer))
	applied, lastErr := a.sendWithRetryInterrupt(ctx, row.AgentID, text, row.ID, row.Seq, interrupt, requestedSteer)
	if lastErr != nil {
		if errors.Is(lastErr, errDeliveryCancelled) {
			return replayFailed
		}
		if a.deliveryErrorTerminal(ctx, row.AgentID, lastErr) {
			a.failDeliveryRow(ctx, row, a.classifyDeliverySendError(ctx, row.AgentID, lastErr), lastErr.Error(), true)
			return replayFailed
		}
		// Transport-class: row stays pending (sendWithRetry recorded last_error).
		return replayDeferred
	}
	// Record the delivered instruction version after the runtime accepted the
	// send, before cursor/finalize DB writes that may fail and leave the row
	// replayable (a retry must not repeat the refresh block).
	a.recordDeliveredInstructionVersion(row.AgentID, instructionDigest)
	a.completeDeliverySuccess(ctx, row, applied, msgs)
	return replayApplied
}

// replayPendingForAgentLocked drains all pending/dispatched rows of agentID in
// seq order. Returns true when at least one row is still pending (transport
// class) — the caller must not send a newer seq in that case.
func (a *App) replayPendingForAgentLocked(ctx context.Context, agentID string) bool {
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		a.log.Warn("replay: list pending failed", "agentId", agentID, "error", err)
		return false
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return true
		}
		if a.deadLetterIfBudgetExhausted(ctx, row) {
			continue
		}
		outcome := a.processReplayRowLocked(ctx, row, a.lastAppliedSeqFor(agentID))
		if outcome == replayDeferred {
			return true
		}
	}
	rest, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		return false
	}
	return len(rest) > 0
}

// startReplayForNode schedules the asynchronous hello replay for one node. The
// snapshot map is the hello's authoritative lastAppliedSeq view: agents absent
// from hello.Agents get lastAppliedSeq=0 (and pending rows for this node are
// still replayed for them).
func (a *App) startReplayForNode(nodeID string, agents []nodewire.AgentSnapshot) {
	helloLastApplied := make(map[string]int64, len(agents))
	order := make([]string, 0, len(agents))
	for _, snap := range agents {
		id := strings.TrimSpace(snap.AgentID)
		if id == "" {
			continue
		}
		if _, seen := helloLastApplied[id]; !seen {
			order = append(order, id)
		}
		helloLastApplied[id] = snap.LastAppliedSeq
	}
	go a.replayNodeDeliveries(nodeID, order, helloLastApplied)
}

// replayNodeDeliveries runs the hello-driven replay off the WS read loop.
func (a *App) replayNodeDeliveries(nodeID string, helloAgents []string, helloLastApplied map[string]int64) {
	ctx := a.appContext()
	if ctx.Err() != nil {
		return
	}
	seen := map[string]bool{}
	targets := make([]string, 0, len(helloAgents))
	for _, id := range helloAgents {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		targets = append(targets, id)
	}
	// Pending rows of this node's agents that the hello snapshot did not list
	// (old Node without Agents, or a partial snapshot): lastAppliedSeq=0.
	if pending, err := a.store.ListPendingDeliveryAgents(ctx); err == nil {
		for _, id := range pending {
			if seen[id] {
				continue
			}
			ag, found, gerr := a.store.GetAgent(ctx, id)
			if gerr != nil || !found || ag.NodeID != nodeID {
				continue
			}
			seen[id] = true
			targets = append(targets, id)
		}
	}
	for _, agentID := range targets {
		if ctx.Err() != nil {
			return
		}
		a.replayAgentDeliveries(ctx, agentID, helloLastApplied[agentID])
	}
}

// replayAgentDeliveries replays one agent's pending rows in seq order under the
// per-agent delivery lock (serialized with live batches). A transport-class
// failure stops the loop so a higher seq is never sent before a lower one.
func (a *App) replayAgentDeliveries(ctx context.Context, agentID string, lastApplied int64) {
	unlock := a.lockAgentDelivery(agentID)
	defer unlock()
	rows, err := a.store.ListDeliveriesForReplay(ctx, agentID, nil)
	if err != nil {
		a.log.Warn("replay: list rows failed", "agentId", agentID, "error", err)
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		if outcome := a.processReplayRowLocked(ctx, row, lastApplied); outcome == replayDeferred {
			return
		}
	}
}
