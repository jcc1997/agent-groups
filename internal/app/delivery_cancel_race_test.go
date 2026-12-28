package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// CODE-10 regressions: site-change cancellation vs in-flight sends must never
// let a late applied result overwrite a cancelled/failed row, and the
// in-memory cancellation marker table must stay bounded and be consumed once
// its purpose (recognising a late result / stopping replay) is served.

type cancelRaceEnv struct {
	env          *appEnv
	ctx          context.Context
	conn         *fakeNodeConn
	node         shared.Node
	leaderID     string
	roomID       string
	officeRoomID string
}

func newCancelRaceEnv(t *testing.T, onDeliverConn func(env *appEnv, nodeID string, frame nodewire.Frame)) *cancelRaceEnv {
	t.Helper()
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-cancel-race", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "sess-cancel-race", nowString()); err != nil {
		t.Fatalf("seed idle status: %v", err)
	}
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(leaderID, nodewire.ProcessStateActive, "sess-cancel-race"),
	}})
	if _, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "Niuma", Runtime: shared.RuntimeFake, Prompt: "x",
	}, shared.BossMemberID); err != nil {
		t.Fatalf("create niuma/office: %v", err)
	}
	officeRoomID := ""
	rooms, _ := env.store.ListRoomsByAgent(ctx, leaderID)
	for _, r := range rooms {
		if r.Kind == shared.RoomOffice {
			officeRoomID = r.ID
		}
	}
	if officeRoomID == "" {
		t.Fatalf("office room not found for leader")
	}
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentDeliver {
			if ack, ok := autoAckNodeReply(frame); ok {
				payload, _ := json.Marshal(ack)
				env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			}
			return
		}
		onDeliverConn(env, node.ID, frame)
	}
	return &cancelRaceEnv{env: env, ctx: ctx, conn: conn, node: node, leaderID: leaderID, roomID: roomID, officeRoomID: officeRoomID}
}

// TestDeliverySiteCancelWinsOverInFlightApplied: a site change arrives while a
// send is waiting for the node ack. The cancel fails the row "site changed";
// when the ack then arrives (success), the late applied result must not
// overwrite failed, advance the old-room cursor, or record a turn.
func TestDeliverySiteCancelWinsOverInFlightApplied(t *testing.T) {
	attempted := make(chan struct{}, 1)
	release := make(chan struct{})
	var e *cancelRaceEnv
	e = newCancelRaceEnv(t, func(env *appEnv, nodeID string, frame nodewire.Frame) {
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			t.Errorf("decode deliver frame: %v", err)
			return
		}
		select {
		case attempted <- struct{}{}:
		default:
		}
		<-release
		ack := nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID, Seq: p.Seq, AppliedMode: p.Mode}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	})
	if _, err := e.env.bossText(e.roomID, "in-flight stale site message", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	select {
	case <-attempted:
	case <-time.After(3 * time.Second):
		t.Fatalf("delivery attempt was never sent")
	}

	// Site change while the send is blocked on the node ack.
	if _, err := e.env.app.RoomEnter(e.ctx, e.leaderID, e.officeRoomID); err != nil {
		t.Fatalf("room_enter office: %v", err)
	}
	failed := m65RowsOf(e.env, e.leaderID, shared.DeliveryFailed)
	if len(failed) != 1 || !strings.Contains(failed[0].LastError, "site changed") {
		t.Fatalf("failed rows after site change = %+v, want one site-changed failure", failed)
	}
	rowID := failed[0].ID
	if got := e.env.app.deliveryCancelledCount(); got != 1 {
		t.Fatalf("cancel markers after site change = %d, want 1 (waiting for in-flight result)", got)
	}

	// The in-flight ack now succeeds: it must be recognised as cancelled.
	close(release)
	waitUntil(t, "in-flight cancel marker consumed", func() bool {
		return e.env.app.deliveryCancelledCount() == 0
	})
	// Give the sender goroutine a moment to finish any post-ack path.
	time.Sleep(50 * time.Millisecond)
	row, found, err := e.env.store.GetDelivery(e.ctx, rowID)
	if err != nil || !found {
		t.Fatalf("get cancelled row: found=%v err=%v", found, err)
	}
	if row.Status != shared.DeliveryFailed {
		t.Fatalf("in-flight ack overwrote cancelled row: status=%q row=%+v", row.Status, row)
	}
	if !strings.Contains(row.LastError, "site changed") {
		t.Fatalf("cancelled reason changed to %q", row.LastError)
	}
	for _, r := range m65RowsOf(e.env, e.leaderID, shared.DeliveryApplied) {
		if r.ID == rowID || r.RoomID == e.roomID {
			t.Fatalf("cancelled in-flight delivery was recorded applied: %+v", r)
		}
	}
	if cur, _ := e.env.store.CursorGet(e.ctx, e.leaderID, "room:"+e.roomID); cur != 0 {
		t.Fatalf("old-room cursor advanced to %d by a cancelled stale-site delivery", cur)
	}
}

// TestDeliverySiteCancelAfterAppliedKeepsApplied: when the send already
// finalised applied, a later site change must not fail or rewrite the row and
// must not leave a cancel marker behind.
func TestDeliverySiteCancelAfterAppliedKeepsApplied(t *testing.T) {
	e := newCancelRaceEnv(t, func(env *appEnv, nodeID string, frame nodewire.Frame) {
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			t.Errorf("decode deliver frame: %v", err)
			return
		}
		ack := nodewire.Ack{CommandID: frame.ID, DeliveryID: p.DeliveryID, Seq: p.Seq, AppliedMode: p.Mode}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	})
	msg, err := e.env.bossText(e.roomID, "applied before site change", "")
	if err != nil {
		t.Fatalf("bossText: %v", err)
	}
	applied := m64WaitDeliveries(t, e.env, e.leaderID, shared.DeliveryApplied, 1)
	rowID := applied[0].ID
	waitUntil(t, "cursor advanced after applied", func() bool {
		cur, _ := e.env.store.CursorGet(e.ctx, e.leaderID, "room:"+e.roomID)
		return cur >= msg.Seq
	})

	if _, err := e.env.app.RoomEnter(e.ctx, e.leaderID, e.officeRoomID); err != nil {
		t.Fatalf("room_enter office: %v", err)
	}
	row, found, gerr := e.env.store.GetDelivery(e.ctx, rowID)
	if gerr != nil || !found {
		t.Fatalf("get applied row: found=%v err=%v", found, gerr)
	}
	if row.Status != shared.DeliveryApplied {
		t.Fatalf("site change rewrote applied row: %+v", row)
	}
	if got := e.env.app.deliveryCancelledCount(); got != 0 {
		t.Fatalf("cancel markers after applied row = %d, want 0", got)
	}
	if cur, _ := e.env.store.CursorGet(e.ctx, e.leaderID, "room:"+e.roomID); cur < msg.Seq {
		t.Fatalf("cursor moved backwards after site change: %d < %d", cur, msg.Seq)
	}
}

// TestDeliverySiteCancelDoesNotOverwriteExistingFailure: a row already failed
// by another path is not re-failed/overwritten when a cancellation arrives,
// and a cancellation listed before the failure loses cleanly (CAS false).
func TestDeliverySiteCancelDoesNotOverwriteExistingFailure(t *testing.T) {
	env := newAppEnv(t)
	leaderID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	msgs := seedRoomMessages(t, env, roomID, 1)
	insertDeliveryRow(t, env, leaderID, roomID, []string{msgs[0].ID}, shared.DeliveryFailed, "abandoned")
	failed := m65RowsOf(env, leaderID, shared.DeliveryFailed)
	if len(failed) != 1 {
		t.Fatalf("seed failed rows = %+v", failed)
	}
	if changed, err := env.store.FinalizeDeliveryFailureCAS(ctx, failed[0].ID,
		deliveryFailureDeferred.String(), "site changed: stale"); err != nil || changed {
		t.Fatalf("FinalizeDeliveryFailureCAS on failed row = %v, %v; want false, nil", changed, err)
	}
	row, _, _ := env.store.GetDelivery(ctx, failed[0].ID)
	if row.Status != shared.DeliveryFailed || row.LastError != "test failure" || row.FailureClass != "abandoned" {
		t.Fatalf("existing failure was overwritten: %+v", row)
	}
	// cancelStaleSiteDeliveries only lists pending/dispatched rows, so the
	// already-failed row is untouched and no marker is created.
	env.app.cancelStaleSiteDeliveries(ctx, leaderID, "some-other-room")
	if got := env.app.deliveryCancelledCount(); got != 0 {
		t.Fatalf("cancel markers after already-failed row = %d, want 0", got)
	}
}

// TestDeliveryCancelMarkerBoundedAndTTL: the marker table is capped, expired
// entries are pruned on mark/read, and explicit sweep empties it.
func TestDeliveryCancelMarkerBoundedAndTTL(t *testing.T) {
	env := newAppEnv(t)
	a := env.app

	for i := 0; i < deliveryCancelMarkerMax+64; i++ {
		a.markDeliveryCancelled(fmt.Sprintf("dlv-cap-%d", i), deliveryFailureDeferred.String(), "site changed")
	}
	if got := a.deliveryCancelledCount(); got > deliveryCancelMarkerMax {
		t.Fatalf("cancel marker table grew past cap: %d > %d", got, deliveryCancelMarkerMax)
	}

	// Explicit TTL sweep drops everything, and reads treat aged entries as gone.
	a.clearDeliveryCancelled("dlv-cap-0")
	a.markDeliveryCancelled("dlv-ttl", deliveryFailureDeferred.String(), "site changed")
	if !a.isDeliveryCancelled("dlv-ttl") {
		t.Fatalf("fresh marker not visible")
	}
	a.pruneDeliveryCancelled(time.Now().Add(deliveryCancelMarkerTTL + time.Second))
	if got := a.deliveryCancelledCount(); got != 0 {
		t.Fatalf("cancel markers after TTL sweep = %d, want 0", got)
	}
	a.markDeliveryCancelled("dlv-aged", deliveryFailureDeferred.String(), "site changed")
	a.deliveryCancelMu.Lock()
	a.deliveryCancelled["dlv-aged"] = deliveryCancelMarker{
		at:           time.Now().Add(-deliveryCancelMarkerTTL - time.Second),
		failureClass: deliveryFailureDeferred.String(),
		reason:       "site changed",
	}
	a.deliveryCancelMu.Unlock()
	if a.isDeliveryCancelled("dlv-aged") {
		t.Fatalf("aged cancel marker still reported as cancelled")
	}
	if got := a.deliveryCancelledCount(); got != 0 {
		t.Fatalf("aged marker not dropped on read: %d", got)
	}
}

// TestDeliveryLateAppliedAfterCancelRejectedAndMarkerCleared: a late success
// result for a cancelled row is rejected (no cursor/ applied write) and
// consumes the marker; replay of a marked pending row finalises failed without
// sending.
func TestDeliveryLateAppliedAfterCancelRejectedAndMarkerCleared(t *testing.T) {
	env := newAppEnv(t)
	leaderID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	msgs := seedRoomMessages(t, env, roomID, 1)
	row := insertDeliveryRow(t, env, leaderID, roomID, []string{msgs[0].ID}, shared.DeliveryPending, "")

	if !env.app.cancelDeliveryRow(ctx, row, "site changed: test") {
		t.Fatalf("cancelDeliveryRow did not fail the pending row")
	}
	if got := env.app.deliveryCancelledCount(); got != 1 {
		t.Fatalf("marker count after cancel = %d, want 1 for the in-flight late result", got)
	}
	// Simulated late applied result (as if the ack arrived after the cancel).
	outcome := env.app.completeDeliverySuccess(ctx, row, runtime.ModeFollowup, msgs)
	if outcome != replayFailed {
		t.Fatalf("completeDeliverySuccess outcome = %v, want replayFailed", outcome)
	}
	got, _, _ := env.store.GetDelivery(ctx, row.ID)
	if got.Status != shared.DeliveryFailed {
		t.Fatalf("late applied overwrote cancelled row: %+v", got)
	}
	if cur, _ := env.store.CursorGet(ctx, leaderID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced by rejected late applied: %d", cur)
	}
	if n := env.app.deliveryCancelledCount(); n != 0 {
		t.Fatalf("marker count after late result consumed = %d, want 0", n)
	}

	// Replay of a pending row whose DB failure write has not landed yet (only
	// the marker exists) finalises failed via the marker and never sends.
	row2 := insertDeliveryRow(t, env, leaderID, roomID, []string{msgs[0].ID}, shared.DeliveryPending, "")
	env.app.markDeliveryCancelled(row2.ID, deliveryFailureDeferred.String(), "site changed: replay")
	before := len(env.rt.sendsFor(leaderID))
	if outcome := env.app.processReplayRowLocked(ctx, row2, 0); outcome != replayFailed {
		t.Fatalf("processReplayRowLocked(cancelled) = %v, want replayFailed", outcome)
	}
	got2, _, _ := env.store.GetDelivery(ctx, row2.ID)
	if got2.Status != shared.DeliveryFailed || !strings.Contains(got2.LastError, "site changed") {
		t.Fatalf("replay did not finalise cancelled row from marker: %+v", got2)
	}
	if after := len(env.rt.sendsFor(leaderID)); after != before {
		t.Fatalf("cancelled replay sent %d message(s)", after-before)
	}
	if n := env.app.deliveryCancelledCount(); n != 0 {
		t.Fatalf("marker count after replay consumed = %d, want 0", n)
	}
}
