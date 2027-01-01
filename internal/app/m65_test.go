package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/nodewire"
)

// ----- M6.5 (seq delivery / offline pending / hello replay / ack loss) -----

func m65DeliverSeqs(frames []nodewire.Frame) []int64 {
	out := make([]int64, 0, len(frames))
	for _, f := range frames {
		var p nodewire.AgentDeliver
		if json.Unmarshal(f.Payload, &p) == nil {
			out = append(out, p.Seq)
		}
	}
	return out
}

func m65DeliverPayloads(frames []nodewire.Frame) []nodewire.AgentDeliver {
	out := make([]nodewire.AgentDeliver, 0, len(frames))
	for _, f := range frames {
		var p nodewire.AgentDeliver
		if json.Unmarshal(f.Payload, &p) == nil {
			out = append(out, p)
		}
	}
	return out
}

func m65RowsOf(env *appEnv, agentID, status string) []shared.Delivery {
	rows, _ := env.store.ListDeliveriesByStatus(context.Background(), status, 200)
	out := make([]shared.Delivery, 0, len(rows))
	for _, r := range rows {
		if r.AgentID == agentID {
			out = append(out, r)
		}
	}
	return out
}

// m65WaitOfflinePendingSettled waits for the initial offline delivery attempt
// to fail to pending (NODE_OFFLINE) so reconnect/read steps are not racing the
// transient dispatched state of that attempt.
func m65WaitOfflinePendingSettled(t *testing.T, env *appEnv, agentID string) shared.Delivery {
	t.Helper()
	var out shared.Delivery
	waitUntil(t, "offline pending settled for "+agentID, func() bool {
		rows := m65RowsOf(env, agentID, shared.DeliveryPending)
		if len(rows) != 1 || !strings.Contains(rows[0].LastError, "NODE_OFFLINE") {
			return false
		}
		out = rows[0]
		return true
	})
	return out
}

func m65AddOfflineLeader(t *testing.T, env *appEnv, name string) (agentID, roomID string, node shared.Node, conn *fakeNodeConn) {
	t.Helper()
	conn = &fakeNodeConn{}
	node = addTestNode(t, env, "node-"+name, `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID = m64CreateLeader(t, env)
	// Seed the runnable DB state + an active node snapshot.
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentIdle, "sess-"+name, nowString()); err != nil {
		t.Fatalf("seed idle status: %v", err)
	}
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateActive, "sess-"+name),
	}})
	return agentID, roomID, node, conn
}

// TestM65SeqMonotonicPerAgent: live deliveries get strictly increasing per-agent
// seq (independent across agents) and the wire AgentDeliver.Seq carries the
// persisted row seq.
func TestM65SeqMonotonicPerAgent(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-seq", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderA, roomA := m64CreateLeader(t, env)
	leaderB, roomB := m64CreateLeader(t, env)

	for i, text := range []string{"m1", "m2", "m3"} {
		if _, err := env.bossText(roomA, text, ""); err != nil {
			t.Fatalf("bossText m%d: %v", i+1, err)
		}
		m64WaitDeliveries(t, env, leaderA, "applied", i+1)
	}
	rowsA := m65RowsOf(env, leaderA, "applied")
	if len(rowsA) != 3 {
		t.Fatalf("leader A applied rows = %d, want 3", len(rowsA))
	}
	seen := map[int64]bool{}
	for _, r := range rowsA {
		if r.Seq <= 0 || seen[r.Seq] {
			t.Fatalf("leader A bad/duplicate seq: %+v", rowsA)
		}
		seen[r.Seq] = true
	}
	framesA := conn.framesOfType(nodewire.TypeAgentDeliver)
	seqs := m65DeliverSeqs(framesA)
	if len(seqs) != 3 || seqs[0] >= seqs[1] || seqs[1] >= seqs[2] || seqs[0] <= 0 {
		t.Fatalf("leader A wire seqs = %v, want 3 strictly increasing >0", seqs)
	}
	// wire DeliveryID/Seq corresponds to the persisted applied row.
	byID := map[string]shared.Delivery{}
	for _, r := range rowsA {
		byID[r.ID] = r
	}
	for _, p := range m65DeliverPayloads(framesA) {
		r, ok := byID[p.DeliveryID]
		if !ok || r.Seq != p.Seq {
			t.Fatalf("wire delivery %s seq=%d does not match row %+v", p.DeliveryID, p.Seq, r)
		}
	}

	if _, err := env.bossText(roomB, "b1", ""); err != nil {
		t.Fatalf("bossText B: %v", err)
	}
	m64WaitDeliveries(t, env, leaderB, "applied", 1)
	rowsB := m65RowsOf(env, leaderB, "applied")
	if len(rowsB) != 1 || rowsB[0].Seq != 1 {
		t.Fatalf("leader B seq should be independent and start at 1: %+v", rowsB)
	}
	// A second B delivery gets seq 2 (still independent of A's 3).
	if _, err := env.bossText(roomB, "b2", ""); err != nil {
		t.Fatalf("bossText B2: %v", err)
	}
	m64WaitDeliveries(t, env, leaderB, "applied", 2)
	rowsB = m65RowsOf(env, leaderB, "applied")
	if len(rowsB) != 2 {
		t.Fatalf("leader B applied rows = %d, want 2", len(rowsB))
	}
}

// TestM65ConcurrentDeliverySerialized: two concurrent deliverChunk calls for the
// same agent serialize under the per-agent delivery lock; seq allocation and wire
// order are strictly 1,2.
func TestM65ConcurrentDeliverySerialized(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-conc", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)

	// Stop the dispatcher window so the messages persist without auto-delivery.
	env.app.dispatcher.stop()
	for _, text := range []string{"conc-1", "conc-2"} {
		if _, err := env.bossText(roomID, text, ""); err != nil {
			t.Fatalf("bossText: %v", err)
		}
	}
	page, err := env.app.ListMessagesPage(context.Background(), roomID, "", 0, 10)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("messages = %+v err=%v", page.Messages, err)
	}
	ctx := context.Background()
	start := make(chan struct{})
	done := make(chan struct{}, 2)
	for _, m := range page.Messages {
		m := m
		go func() {
			<-start
			env.app.deliverChunk(ctx, &deliveryBatch{agentID: leaderID, roomID: roomID, messages: []shared.Message{m}})
			done <- struct{}{}
		}()
	}
	close(start)
	for i := 0; i < 2; i++ {
		<-done
	}
	m64WaitDeliveries(t, env, leaderID, "applied", 2)
	rows := m65RowsOf(env, leaderID, "applied")
	if len(rows) != 2 {
		t.Fatalf("applied rows = %d, want 2", len(rows))
	}
	seen := map[int64]bool{}
	for _, r := range rows {
		if r.Seq <= 0 || seen[r.Seq] {
			t.Fatalf("concurrent delivery seqs not unique/positive: %+v", rows)
		}
		seen[r.Seq] = true
	}
	frames := conn.framesOfType(nodewire.TypeAgentDeliver)
	seqs := m65DeliverSeqs(frames)
	if len(seqs) != 2 || seqs[0] != 1 || seqs[1] != 2 {
		t.Fatalf("wire send order = %v, want [1 2]", seqs)
	}
}

// TestM65OfflinePendingThenHelloReplay: while the node is disconnected new
// messages become durable pending rows (never failed, no delivery.failed, cursor
// untouched); node.hello replays them in seq order exactly once.
func TestM65OfflinePendingThenHelloReplay(t *testing.T) {
	env := newNodeModeEnv(t)
	agentID, roomID, node, conn := m65AddOfflineLeader(t, env, "offline")
	ctx := context.Background()
	env.app.UnregisterNodeConnection(node.ID, conn)
	before := env.app.bus.LastID()

	if _, err := env.bossText(roomID, "offline-A", ""); err != nil {
		t.Fatalf("bossText A: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "pending", 1)
	if _, err := env.bossText(roomID, "offline-B", ""); err != nil {
		t.Fatalf("bossText B: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "pending", 2)

	pending := m65RowsOf(env, agentID, "pending")
	if len(pending) != 2 {
		t.Fatalf("pending rows = %+v, want 2", pending)
	}
	seqs := []int64{pending[0].Seq, pending[1].Seq}
	if seqs[0] >= seqs[1] || seqs[0] <= 0 {
		t.Fatalf("offline pending seqs not ascending: %v", seqs)
	}
	if failed := m65RowsOf(env, agentID, "failed"); len(failed) != 0 {
		t.Fatalf("offline deliveries must not fail: %+v", failed)
	}
	if applied := m65RowsOf(env, agentID, "applied"); len(applied) != 0 {
		t.Fatalf("offline deliveries must not apply: %+v", applied)
	}
	if evs := deliveryEventTypes(env.app, before); evs["delivery.failed"] != 0 {
		t.Fatalf("offline pending published delivery.failed: %v", evs)
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced to %d while node offline", cur)
	}
	if a, _, _ := env.store.GetAgent(ctx, agentID); a.Status != shared.AgentIdle {
		t.Fatalf("DB status changed while offline: %q", a.Status)
	}

	// Node reconnects: hello carries the full snapshot (active, lastAppliedSeq=0).
	env.app.RegisterNodeConnection(node.ID, conn)
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-offline"},
	}})
	m64WaitDeliveries(t, env, agentID, "applied", 2)

	frames := conn.framesOfType(nodewire.TypeAgentDeliver)
	got := m65DeliverPayloads(frames)
	if len(got) != 2 || got[0].Seq != pending[0].Seq || got[1].Seq != pending[1].Seq {
		t.Fatalf("replay wire seqs = %v, want %v", m65DeliverSeqs(frames), seqs)
	}
	if !strings.Contains(got[0].Text, "offline-A") || !strings.Contains(got[1].Text, "offline-B") {
		t.Fatalf("replay envelopes out of order / wrong content: [%q] [%q]", got[0].Text, got[1].Text)
	}
	if strings.Contains(got[0].Text, "offline-B") || strings.Contains(got[1].Text, "offline-A") {
		t.Fatalf("replay envelopes mixed messages: [%q] [%q]", got[0].Text, got[1].Text)
	}
	if rows := m65RowsOf(env, agentID, "applied"); len(rows) != 2 {
		t.Fatalf("applied rows after replay = %d, want 2", len(rows))
	}
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur <= 0 {
		t.Fatalf("cursor not repaired after replay: %d", cur)
	}
}

// TestM65AckLossSettledByLastAppliedSeq: seq<=hello.lastAppliedSeq is settled
// applied without any re-send (ack lost); higher seq rows still replay.
func TestM65AckLossSettledByLastAppliedSeq(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-ackloss", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-ack", nowString())

	// Persist two messages without auto-delivery.
	env.app.dispatcher.stop()
	for _, text := range []string{"lost-ack-1", "lost-ack-2"} {
		if _, err := env.bossText(roomID, text, ""); err != nil {
			t.Fatalf("bossText: %v", err)
		}
	}
	page, _ := env.app.ListMessagesPage(ctx, roomID, "", 0, 10)
	if len(page.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(page.Messages))
	}
	ids1, _ := json.Marshal([]string{page.Messages[0].ID})
	ids2, _ := json.Marshal([]string{page.Messages[1].ID})
	// row1 carries send-attempt evidence (attempts=1) even though it is back to
	// pending after a failed wire attempt: it may have reached the node and lost
	// its ack, so lastAppliedSeq settles it without re-sending. A requeued or
	// never-attempted pending row (attempts=0, status pending) must NOT be
	// settled from lastAppliedSeq; see the requeue replay test.
	row1, err := env.store.InsertDeliveryWithSeq(ctx, shared.Delivery{ID: "dlv-loss-1", AgentID: agentID, RoomID: roomID,
		MessageIDs: string(ids1), RequestedMode: "followup", Status: shared.DeliveryPending, Attempts: 1, CreatedAt: nowString()})
	if err != nil {
		t.Fatalf("insert row1: %v", err)
	}
	row2, err := env.store.InsertDeliveryWithSeq(ctx, shared.Delivery{ID: "dlv-loss-2", AgentID: agentID, RoomID: roomID,
		MessageIDs: string(ids2), RequestedMode: "followup", Status: shared.DeliveryDispatched, CreatedAt: nowString()})
	if err != nil {
		t.Fatalf("insert row2: %v", err)
	}
	if row1.Seq != 1 || row2.Seq != 2 {
		t.Fatalf("seqs = %d,%d, want 1,2", row1.Seq, row2.Seq)
	}

	// hello: node persisted lastAppliedSeq=1 (row1 was applied but its ack was
	// lost); row2 (seq 2) was never applied and must be replayed.
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-ack", LastAppliedSeq: 1},
	}})
	m64WaitDeliveries(t, env, agentID, "applied", 2)

	frames := m65DeliverPayloads(conn.framesOfType(nodewire.TypeAgentDeliver))
	if len(frames) != 1 {
		t.Fatalf("ack-loss settlement re-sent rows: deliver frames = %d, want 1 (only seq2)", len(frames))
	}
	if frames[0].Seq != 2 || frames[0].DeliveryID != "dlv-loss-2" {
		t.Fatalf("replayed frame = seq:%d id:%s, want seq2/dlv-loss-2", frames[0].Seq, frames[0].DeliveryID)
	}
	if !strings.Contains(frames[0].Text, "lost-ack-2") || strings.Contains(frames[0].Text, "lost-ack-1") {
		t.Fatalf("replayed text should contain only message 2: %q", frames[0].Text)
	}
	// Cursor repaired through the settled row + applied row.
	if cur, _ := env.store.CursorGet(ctx, agentID, "room:"+roomID); cur != page.Messages[1].Seq {
		t.Fatalf("cursor after settle = %d, want %d", cur, page.Messages[1].Seq)
	}
	for _, r := range m65RowsOf(env, agentID, "applied") {
		if r.Status != shared.DeliveryApplied {
			t.Fatalf("row not applied: %+v", r)
		}
	}
}

// TestM65StoppedSnapshotReplayWakesWithSession: Node restart reports stopped +
// sessionId (lastAppliedSeq 0); replay ensureAwake sends hub.agent.start with the
// DB session id, then delivers seq 1.
func TestM65StoppedSnapshotReplayWakesWithSession(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-restart", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-restart", nowString())

	env.app.UnregisterNodeConnection(node.ID, conn)
	if _, err := env.bossText(roomID, "after node restart", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "pending", 1)
	m65WaitOfflinePendingSettled(t, env, agentID)

	env.app.RegisterNodeConnection(node.ID, conn)
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-restart", LastAppliedSeq: 0},
	}})
	m64WaitDeliveries(t, env, agentID, "applied", 1)

	starts := conn.framesOfType(nodewire.TypeAgentStart)
	if len(starts) != 1 {
		t.Fatalf("replay ensureAwake start frames = %d, want 1", len(starts))
	}
	var st nodewire.AgentStart
	if err := json.Unmarshal(starts[0].Payload, &st); err != nil || st.AgentID != agentID || st.Spec.SessionID != "sess-restart" {
		t.Fatalf("wake start = %+v err=%v, want session sess-restart", st, err)
	}
	delivers := conn.framesOfType(nodewire.TypeAgentDeliver)
	if len(delivers) != 1 || m65DeliverSeqs(delivers)[0] != 1 {
		t.Fatalf("replay deliver = %v, want one seq1", m65DeliverSeqs(delivers))
	}
	if a, _, _ := env.store.GetAgent(ctx, agentID); a.Status != shared.AgentIdle {
		t.Fatalf("DB status after replay wake = %q, want idle", a.Status)
	}
}

// TestM65SiteChangeCancelsOldPending: a pending row for the old site is failed
// "site changed" (cursor untouched, never sent); returning queues a fresh seq for
// the new-site backlog and replays it exactly once.
func TestM65SiteChangeCancelsOldPending(t *testing.T) {
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-site", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	_ = env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "sess-site", nowString())
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(leaderID, nodewire.ProcessStateActive, "sess-site"),
	}})
	// Create the leader's office room (shared office) so room_enter can move site.
	if _, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{Name: "Niuma", Runtime: shared.RuntimeFake, Prompt: "x"}, shared.BossMemberID); err != nil {
		t.Fatalf("create niuma/office: %v", err)
	}
	var officeRoom shared.Room
	for _, r := range func() []shared.Room { rs, _ := env.store.ListRoomsByAgent(ctx, leaderID); return rs }() {
		if r.Kind == shared.RoomOffice {
			officeRoom = r
		}
	}
	if officeRoom.ID == "" {
		t.Fatalf("office room not found for leader")
	}

	env.app.UnregisterNodeConnection(node.ID, conn)
	if _, err := env.bossText(roomID, "stale site message", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, leaderID, "pending", 1)
	pendingRow := m65WaitOfflinePendingSettled(t, env, leaderID)
	pending := []shared.Delivery{pendingRow}
	if len(pending) != 1 || pending[0].RoomID != roomID {
		t.Fatalf("initial pending = %+v", pending)
	}
	oldSeq := pending[0].Seq
	if cur, _ := env.store.CursorGet(ctx, leaderID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced while pending: %d", cur)
	}

	// Site change → old-site pending row is cancelled (failed, no cursor).
	if _, err := env.app.RoomEnter(ctx, leaderID, officeRoom.ID); err != nil {
		t.Fatalf("room_enter office: %v", err)
	}
	var failed []shared.Delivery
	waitUntil(t, "old-site delivery failed", func() bool {
		rows := m65RowsOf(env, leaderID, "failed")
		if len(rows) != 1 || rows[0].ID != pending[0].ID || rows[0].Seq != oldSeq {
			return false
		}
		failed = rows
		return true
	})
	if !strings.Contains(failed[0].LastError, "site changed") {
		t.Fatalf("old-site failure reason = %q", failed[0].LastError)
	}
	if cur, _ := env.store.CursorGet(ctx, leaderID, "room:"+roomID); cur != 0 {
		t.Fatalf("cursor advanced to %d by cancelled stale-site row", cur)
	}

	// Force the legitimate idle notice push here so the unread notice row
	// (RoomID "system") is deterministically present: it races in after the
	// site-change cancel (no pending rows) and must be ignored by the backlog
	// and deliver assertions below.
	env.app.pushNoticeIfIdleLocked(ctx, leaderID)
	// Returning to the leader room queues a fresh backlog delivery (new seq).
	if _, err := env.app.RoomEnter(ctx, leaderID, roomID); err != nil {
		t.Fatalf("room_enter leader room: %v", err)
	}
	// RoomEnter enqueues the new-site backlog asynchronously; wait for the
	// fresh row (the previous pending row may still be visible briefly).
	var newPending []shared.Delivery
	waitUntil(t, "new-site backlog pending", func() bool {
		rows := m65RowsOf(env, leaderID, "pending")
		roomRows := make([]shared.Delivery, 0, len(rows))
		for _, r := range rows {
			// A legitimate system notice row (RoomID "system") may race in from
			// the idle notice push; only the original room backlog is asserted.
			if r.Seq > oldSeq && r.RoomID == roomID {
				roomRows = append(roomRows, r)
			}
		}
		if len(roomRows) == 1 {
			newPending = roomRows
			return true
		}
		return false
	})
	if len(newPending) != 1 || newPending[0].Seq <= oldSeq || newPending[0].RoomID != roomID {
		t.Fatalf("new-site backlog pending = %+v (oldSeq=%d)", newPending, oldSeq)
	}
	newSeq := newPending[0].Seq

	env.app.RegisterNodeConnection(node.ID, conn)
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: leaderID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-site", LastAppliedSeq: 0},
	}})
	// Wait for the new-site backlog row itself to be applied: when a legitimate
	// system notice row is pending as well (its seq precedes the backlog), the
	// notice is delivered first and the backlog follows.
	backlogID := newPending[0].ID
	waitUntil(t, "new-site backlog row applied", func() bool {
		row, found, gerr := env.store.GetDelivery(ctx, backlogID)
		return gerr == nil && found && row.Status == shared.DeliveryApplied
	})

	frames := conn.framesOfType(nodewire.TypeAgentDeliver)
	deliverSeqs := m65DeliverSeqs(frames)
	// A legitimate system notice delivery (RoomID "system", e.g. the unread
	// summary pushed by the idle notice check) may be sent together with the
	// new-site backlog. The old-site row (seq <= oldSeq) must never be re-sent
	// and the new-site backlog must be delivered exactly once.
	roomDeliverSeqs := make([]int64, 0, 1)
	for _, f := range frames {
		var p nodewire.AgentDeliver
		if uerr := json.Unmarshal(f.Payload, &p); uerr != nil {
			t.Fatalf("decode deliver frame: %v", uerr)
		}
		if p.Seq <= oldSeq {
			t.Fatalf("old-site delivery re-sent after site change: seq %d (frames=%v)", p.Seq, deliverSeqs)
		}
		row, found, gerr := env.store.GetDelivery(ctx, p.DeliveryID)
		if gerr != nil || !found {
			t.Fatalf("deliver frame delivery %q not found (err=%v)", p.DeliveryID, gerr)
		}
		if row.RoomID == "system" {
			continue // legitimate notice delivery
		}
		if row.RoomID != roomID {
			t.Fatalf("deliver frame room = %q, want %q (frames=%v)", row.RoomID, roomID, deliverSeqs)
		}
		roomDeliverSeqs = append(roomDeliverSeqs, p.Seq)
	}
	if len(roomDeliverSeqs) != 1 || roomDeliverSeqs[0] != newSeq {
		t.Fatalf("deliver frames after site change = %v (room seqs=%v), want only new seq %d", deliverSeqs, roomDeliverSeqs, newSeq)
	}
	if cur, _ := env.store.CursorGet(ctx, leaderID, "room:"+roomID); cur == 0 {
		t.Fatalf("cursor not advanced after replay of new-site backlog")
	}
}

// TestM65TerminalErrorsFailDelivery: DB stopped/error/archived and config errors
// finalise the row failed (+ delivery.failed event); transport-class errors do
// not (covered by the offline test above).
func TestM65TerminalErrorsFailDelivery(t *testing.T) {
	t.Run("agent stopped", func(t *testing.T) {
		env := newNodeModeEnv(t)
		conn := &fakeNodeConn{}
		node := addTestNode(t, env, "node-term1", `{"runtimes":[{"id":"fake"}]}`, conn)
		env.app.SetLocalNodeID(node.ID)
		agentID, roomID := m64CreateLeader(t, env)
		_ = env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentStopped, "sess-s", nowString())
		before := env.app.bus.LastID()
		if _, err := env.bossText(roomID, "no wake", ""); err != nil {
			t.Fatalf("bossText: %v", err)
		}
		failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
		if !strings.Contains(failed[0].LastError, "agent is stopped") {
			t.Fatalf("failed last error = %q", failed[0].LastError)
		}
		waitUntil(t, "terminal failure publishes delivery.failed", func() bool {
			return deliveryEventTypes(env.app, before)["delivery.failed"] > 0
		})
		if evs := deliveryEventTypes(env.app, before); evs["delivery.failed"] == 0 {
			t.Fatalf("terminal failure did not publish delivery.failed: %v", evs)
		}
		if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
			t.Fatalf("stopped agent was auto-woken: start frames=%d", len(starts))
		}
		if delivers := conn.framesOfType(nodewire.TypeAgentDeliver); len(delivers) != 0 {
			t.Fatalf("stopped agent received a deliver frame")
		}
	})

	t.Run("runtime config error ack", func(t *testing.T) {
		env := newNodeModeEnv(t)
		conn := &fakeNodeConn{}
		node := addTestNode(t, env, "node-term2", `{"runtimes":[{"id":"fake"}]}`, conn)
		env.app.SetLocalNodeID(node.ID)
		agentID, roomID := m64CreateLeader(t, env)
		_ = env.store.UpdateAgentStatus(context.Background(), agentID, shared.AgentIdle, "sess-c", nowString())
		env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
			m64Snap(agentID, nodewire.ProcessStateActive, "sess-c"),
		}})
		conn.onSend = func(frame nodewire.Frame) {
			if frame.Type != nodewire.TypeAgentDeliver {
				ack, ok := autoAckNodeReply(frame)
				if !ok {
					return
				}
				payload, _ := json.Marshal(ack)
				env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
				return
			}
			payload, _ := json.Marshal(nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeRuntimeConfigRequired, Error: "runtime needs model/provider"})
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
		if _, err := env.bossText(roomID, "bad config", ""); err != nil {
			t.Fatalf("bossText: %v", err)
		}
		failed := m64WaitDeliveries(t, env, agentID, "failed", 1)
		if !strings.Contains(failed[0].LastError, shared.CodeRuntimeConfigRequired) {
			t.Fatalf("failed last error = %q, want RUNTIME_CONFIG_REQUIRED", failed[0].LastError)
		}
		if len(conn.framesOfType(nodewire.TypeAgentDeliver)) != 1 {
			t.Fatalf("terminal config error must not be retried")
		}
	})
}

// TestM65HelloWithoutAgentsStillReplays: an old node / partial hello (no
// Agents list) replays that node's pending agents with lastAppliedSeq=0.
func TestM65HelloWithoutAgentsStillReplays(t *testing.T) {
	env := newNodeModeEnv(t)
	agentID, roomID, node, conn := m65AddOfflineLeader(t, env, "oldnode")
	env.app.UnregisterNodeConnection(node.ID, conn)
	if _, err := env.bossText(roomID, "old node replay", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	m64WaitDeliveries(t, env, agentID, "pending", 1)

	env.app.RegisterNodeConnection(node.ID, conn)
	// hello without an Agents snapshot (old Node).
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion})
	m64WaitDeliveries(t, env, agentID, "applied", 1)
	frames := conn.framesOfType(nodewire.TypeAgentDeliver)
	if len(frames) != 1 || m65DeliverSeqs(frames)[0] != 1 {
		t.Fatalf("old-node hello replay frames = %v, want one seq1", m65DeliverSeqs(frames))
	}
}

// TestM65HubRestartPreservesPendingThenReplays: after a hub shutdown/restart on
// the same data dir, pending rows survive intact (old recovery would fail them);
// node hello (stopped snapshot + session) wakes the old idle agent and replays.
func TestM65HubRestartPreservesPendingThenReplays(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-hubrestart", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, roomID := m64CreateLeader(t, env)
	_ = env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-hub", nowString())
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(agentID, nodewire.ProcessStateActive, "sess-hub"),
	}})
	env.app.UnregisterNodeConnection(node.ID, conn)

	if _, err := env.bossText(roomID, "survive hub restart", ""); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	pending := m64WaitDeliveries(t, env, agentID, "pending", 1)
	pendingID := pending[0].ID
	pendingSeq := pending[0].Seq

	// "Hard" hub stop: cancel all app goroutines and detach the old app.
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
	env.app.Shutdown(stopCtx)
	stopCancel()

	// Restart on the same data dir: new DB handle + new App instance.
	db2, err := sqlite.Open(filepath.Join(env.dir, "hub.db"))
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	store2 := db2.NewStore()
	app2 := New(Deps{
		Store: store2, DataDir: env.dir, Version: "test",
		MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: 20 * time.Millisecond, MCPQPS: 10000,
		Knowledge: files.NewKnowledgeWriter(env.dir), Boards: boards.New(env.dir),
	})
	ctx2, cancel2 := context.WithCancel(context.Background())
	app2.Start(ctx2)
	t.Cleanup(func() {
		cancel2()
		sd, cc := context.WithTimeout(context.Background(), 2*time.Second)
		defer cc()
		app2.Shutdown(sd)
		_ = db2.Close()
	})

	// A new node connection acks into the restarted app.
	conn2 := &fakeNodeConn{}
	nodeID := node.ID
	conn2.onSend = func(frame nodewire.Frame) {
		ack, ok := autoAckNodeReply(frame)
		if !ok {
			return
		}
		payload, _ := json.Marshal(ack)
		app2.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	app2.RegisterNodeConnection(nodeID, conn2)

	// Reconnect hello: Node restarted from state.json → stopped + session,
	// lastAppliedSeq=0 → replay must wake the old idle agent with the session.
	app2.HandleNodeHello(nodeID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-hub", LastAppliedSeq: 0},
	}})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rows, _ := store2.ListDeliveriesByStatus(ctx, "applied", 20)
		for _, r := range rows {
			if r.ID == pendingID {
				goto applied
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pending delivery %s not replayed/applied after hub restart", pendingID)
applied:
	rows, _ := store2.ListDeliveriesByStatus(ctx, "applied", 20)
	if len(rows) != 1 || rows[0].ID != pendingID || rows[0].Seq != pendingSeq {
		t.Fatalf("applied rows after hub restart = %+v", rows)
	}
	if failed, _ := store2.ListDeliveriesByStatus(ctx, "failed", 20); len(failed) != 0 {
		t.Fatalf("hub restart failed deliveries: %+v", failed)
	}
	starts := conn2.framesOfType(nodewire.TypeAgentStart)
	if len(starts) != 1 {
		t.Fatalf("hub-restart replay start frames = %d, want 1 (ensureAwake)", len(starts))
	}
	var st nodewire.AgentStart
	if err := json.Unmarshal(starts[0].Payload, &st); err != nil || st.Spec.SessionID != "sess-hub" {
		t.Fatalf("hub-restart wake spec = %+v err=%v, want session sess-hub", st, err)
	}
	delivers := conn2.framesOfType(nodewire.TypeAgentDeliver)
	if len(delivers) != 1 || m65DeliverSeqs(delivers)[0] != pendingSeq {
		t.Fatalf("hub-restart replay deliver = %v, want seq %d", m65DeliverSeqs(delivers), pendingSeq)
	}
}
