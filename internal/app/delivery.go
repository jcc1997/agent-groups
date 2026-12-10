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
	b.messages = append(b.messages, msgs...)
	d.scheduleLocked(b)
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

// deliverBatch renders one envelope and pushes it to the agent runtime.
func (a *App) deliverBatch(ctx context.Context, b *deliveryBatch) {
	if len(b.messages) == 0 && !b.hasNotices && len(b.system) == 0 {
		return
	}
	if len(b.messages) == 0 && len(b.system) > 0 {
		// Reminder/system-only delivery: agent state gate (lead ruling B1: delivery
		// to stopped/error/archived agents fails rather than sitting in the queue).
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
		var (
			applied runtime.Mode
			sendErr error
		)
		if sender, ok := a.runtime.(interface {
			SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
		}); ok {
			applied, sendErr = sender.SendWithRequestID(ctx, b.agentID, text, runtime.ModeFollowup, row.ID)
		} else {
			applied, sendErr = a.runtime.Send(ctx, b.agentID, text, runtime.ModeFollowup)
		}
		if sendErr != nil {
			_ = a.store.UpdateDelivery(ctx, row.ID, "failed", "", false, sendErr.Error())
			a.publish("delivery.failed", map[string]any{"agentId": b.agentID, "roomId": "system", "messages": 0, "error": sendErr.Error()})
			return
		}
		_ = a.store.UpdateDelivery(ctx, row.ID, "applied", string(applied), false, "")
		return
	}
	notices, err := a.store.PendingNotices(ctx, b.agentID)
	if err != nil {
		a.log.Warn("load pending notices failed", "agentId", b.agentID, "error", err)
	}
	var pendingTodo *shared.Todo
	if t, ok, err := a.store.PendingTodo(ctx, b.agentID); err == nil && ok {
		pendingTodo = &t
	}
	if len(b.messages) == 0 && len(notices) == 0 {
		return
	}
	text := delivery.RenderEnvelope(b.messages, notices, pendingTodo)
	if len(b.system) > 0 {
		text += "\n" + strings.Join(b.system, "\n\n") + "\n"
	}
	// Lead ruling B1: stopped/error/archived agents must fail delivery, not queue.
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
	if roomID == "" && len(b.messages) > 0 {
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
	var (
		applied runtime.Mode
		sendErr error
	)
	// Runtime managers expose an idempotent request-id send (runtim-layer
	// contract); fall back to the plain Port.Send for minimal fakes.
	if sender, ok := a.runtime.(interface {
		SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
	}); ok {
		applied, sendErr = sender.SendWithRequestID(ctx, b.agentID, text, runtime.ModeFollowup, row.ID)
	} else {
		applied, sendErr = a.runtime.Send(ctx, b.agentID, text, runtime.ModeFollowup)
	}
	a.clearInflight(b.agentID)
	if sendErr != nil {
		_ = a.store.UpdateDelivery(ctx, row.ID, "failed", "", false, sendErr.Error())
		a.publish("delivery.failed", map[string]any{
			"agentId":  b.agentID,
			"roomId":   roomID,
			"messages": len(b.messages),
			"error":    sendErr.Error(),
		})
		return
	}
	_ = a.store.UpdateDelivery(ctx, row.ID, "applied", string(applied), false, "")

	// Advance the agent cursor only after the runtime accepted the batch; the
	// room_say gate relies on it (NOT_CAUGHT_UP, D3 §2.5).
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
