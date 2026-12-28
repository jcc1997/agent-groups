package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/nodewire"
)

// ----- CODE-05: delivery batches must not be lost on shutdown or transient store errors -----

// faultStore wraps the real SQLite store so tests can inject transient site /
// room lookup failures without touching production code.
type faultStore struct {
	*sqlite.Store
	mu         sync.Mutex
	getSiteErr error
	getRoomFn  func(call int, id string) error
	getRoomN   int
}

func (s *faultStore) setGetSiteErr(err error) {
	s.mu.Lock()
	s.getSiteErr = err
	s.mu.Unlock()
}

func (s *faultStore) setGetRoomHook(fn func(call int, id string) error) {
	s.mu.Lock()
	s.getRoomFn = fn
	s.getRoomN = 0
	s.mu.Unlock()
}

func (s *faultStore) GetSite(ctx context.Context, agentID string) (shared.Site, bool, error) {
	s.mu.Lock()
	err := s.getSiteErr
	s.mu.Unlock()
	if err != nil {
		return shared.Site{}, false, err
	}
	return s.Store.GetSite(ctx, agentID)
}

func (s *faultStore) GetRoom(ctx context.Context, id string) (shared.Room, bool, error) {
	s.mu.Lock()
	s.getRoomN++
	call := s.getRoomN
	fn := s.getRoomFn
	s.mu.Unlock()
	if fn != nil {
		if err := fn(call, id); err != nil {
			return shared.Room{}, false, err
		}
	}
	return s.Store.GetRoom(ctx, id)
}

func newFaultM7Env(t *testing.T, window time.Duration, mutate func(*Deps)) (*m7Env, *faultStore) {
	t.Helper()
	var fs *faultStore
	env := newM7EnvOpts(t, window, func(d *Deps) {
		fs = &faultStore{Store: d.Store.(*sqlite.Store)}
		d.Store = fs
		if mutate != nil {
			mutate(d)
		}
	})
	return env, fs
}

// TestDeliveryStopPersistsUnflushedBatchAndReplaysAfterRestart: a batch still
// inside its coalescing window when the Hub shuts down is persisted as a
// pending delivery row instead of being dropped; after restart, node hello
// replay delivers it exactly once. A second stop call must not duplicate it.
func TestDeliveryStopPersistsUnflushedBatchAndReplaysAfterRestart(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.Runtime = nil
		d.DeliveryWindow = 5 * time.Second
	})
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled: nodeExecution=%v broker=%v", env.app.nodeExecution, env.app.broker)
	}
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-stop-window", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	leaderID, roomID := m64CreateLeader(t, env)
	ctx := context.Background()
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "sess-stop", nowString()); err != nil {
		t.Fatalf("seed idle status: %v", err)
	}
	env.app.HandleNodeSnapshot(node.ID, nodewire.Snapshot{Agents: []nodewire.AgentSnapshot{
		m64Snap(leaderID, nodewire.ProcessStateActive, "sess-stop"),
	}})

	msg, err := env.bossText(roomID, "queued in shutdown window", "")
	if err != nil {
		t.Fatalf("bossText: %v", err)
	}
	// Still inside the 5s coalescing window: nothing persisted or sent yet.
	time.Sleep(30 * time.Millisecond)
	if rows, _ := env.store.ListDeliveriesByStatus(ctx, shared.DeliveryPending, 10); len(rows) != 0 {
		t.Fatalf("precondition: pending rows before shutdown = %+v", rows)
	}
	if frames := conn.framesOfType(nodewire.TypeAgentDeliver); len(frames) != 0 {
		t.Fatalf("precondition: unexpected wire sends before shutdown = %d", len(frames))
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	env.app.Shutdown(stopCtx)
	cancel()
	// Idempotent: a second stop must not create another delivery row.
	env.app.dispatcher.stop()

	pending, err := env.store.ListDeliveriesByStatus(ctx, shared.DeliveryPending, 10)
	if err != nil {
		t.Fatalf("list pending after stop: %v", err)
	}
	var row shared.Delivery
	count := 0
	for _, r := range pending {
		if r.AgentID == leaderID {
			row = r
			count++
		}
	}
	if count != 1 {
		t.Fatalf("pending rows after stop = %d, want 1 (%+v)", count, pending)
	}
	if row.Seq != 1 || row.RoomID != roomID || !strings.Contains(row.MessageIDs, msg.ID) {
		t.Fatalf("shutdown pending row = %+v, want seq=1 room=%s msg=%s", row, roomID, msg.ID)
	}
	if frames := conn.framesOfType(nodewire.TypeAgentDeliver); len(frames) != 0 {
		t.Fatalf("stop persisted pending but sent %d wire frames", len(frames))
	}

	// Restart the Hub on the same data dir; node reconnects and hello replay
	// delivers the persisted pending row.
	env2 := m66RestartApp(t, env)
	conn2 := &fakeNodeConn{}
	conn2.onSend = func(frame nodewire.Frame) {
		ack, ok := autoAckNodeReply(frame)
		if !ok {
			return
		}
		payload, _ := json.Marshal(ack)
		env2.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	env2.app.RegisterNodeConnection(node.ID, conn2)
	env2.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: leaderID, ProcessState: nodewire.ProcessStateActive, SessionID: "sess-stop", LastAppliedSeq: 0},
	}})
	waitUntil(t, "shutdown batch replayed applied", func() bool {
		for _, r := range m65RowsOf(env2, leaderID, shared.DeliveryApplied) {
			if r.ID == row.ID {
				return true
			}
		}
		return false
	})
	frames := conn2.framesOfType(nodewire.TypeAgentDeliver)
	if len(frames) != 1 {
		t.Fatalf("replay frames = %d, want 1", len(frames))
	}
	payloads := m65DeliverPayloads(frames)
	if payloads[0].Seq != 1 || !strings.Contains(payloads[0].Text, "queued in shutdown window") {
		t.Fatalf("replay payload = %+v", payloads[0])
	}
}

// TestDeliveryTransientSiteErrorPersistsPendingAndRetries: a resolveSiteRoomID
// transient error must persist the batch pending (not drop it) and auto-drain
// must deliver it once the store recovers. Permanent site mismatch is still
// dropped (covered by TestM7FlushSiteGateRechecksBeforeSend).
func TestDeliveryTransientSiteErrorPersistsPendingAndRetries(t *testing.T) {
	env, fs := newFaultM7Env(t, 150*time.Millisecond, func(d *Deps) {
		d.DeliveryPendingRetryBase = 10 * time.Millisecond
		d.DeliveryPendingRetryMax = 50 * time.Millisecond
	})
	leaderID, roomID := env.createLeader("Leader A")
	msg := env.bossSend(roomID, "survive transient site error")
	// Inject the store failure after enqueue (fanout itself reads site) and
	// before the coalescing window flushes.
	fs.setGetSiteErr(errors.New("sqlite busy"))

	var row shared.Delivery
	waitUntil(t, "pending row persisted after transient site error", func() bool {
		rows, err := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryPending, 10)
		if err != nil {
			return false
		}
		for _, r := range rows {
			if r.AgentID == leaderID && strings.Contains(r.MessageIDs, msg.ID) {
				row = r
				return true
			}
		}
		return false
	})
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("no send expected while site resolve fails, got %+v", sends)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryFailed, 10); len(failed) != 0 {
		t.Fatalf("transient site error must not finalise failed: %+v", failed)
	}

	// Clear the store error: auto-drain retries the pending row and delivers it.
	fs.setGetSiteErr(nil)
	waitUntil(t, "transient-error batch delivered", func() bool {
		for _, s := range env.rt.sendsFor(leaderID) {
			if strings.Contains(s.text, "survive transient site error") {
				return true
			}
		}
		return false
	})
	waitUntil(t, "pending row applied after retry", func() bool {
		rows, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryApplied, 10)
		for _, r := range rows {
			if r.ID == row.ID {
				return true
			}
		}
		return false
	})
	if rows, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryPending, 10); len(rows) != 0 {
		t.Fatalf("pending rows after successful retry = %+v", rows)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryFailed, 10); len(failed) != 0 {
		t.Fatalf("unexpected failed rows: %+v", failed)
	}
}

// TestDeliveryReplayTransientSiteErrorStaysPending: replay/auto-drain of an
// already-pending row must keep it pending (not finalise it as a site change)
// while resolveSiteRoomID fails transiently, then deliver after recovery.
func TestDeliveryReplayTransientSiteErrorStaysPending(t *testing.T) {
	env, fs := newFaultM7Env(t, 150*time.Millisecond, nil)
	leaderID, roomID := env.createLeader("Leader A")
	msg := env.bossSend(roomID, "replay under transient site error")
	fs.setGetSiteErr(errors.New("sqlite busy"))

	var row shared.Delivery
	waitUntil(t, "pending row persisted", func() bool {
		rows, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryPending, 10)
		for _, r := range rows {
			if r.AgentID == leaderID && strings.Contains(r.MessageIDs, msg.ID) {
				row = r
				return true
			}
		}
		return false
	})
	if remaining := env.app.drainPendingForAgent(context.Background(), leaderID); !remaining {
		t.Fatalf("drain should report remaining pending while site resolve fails")
	}
	rows, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryPending, 10)
	found := false
	for _, r := range rows {
		if r.ID == row.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending row %s disappeared after transient replay error: pending=%+v", row.ID, rows)
	}
	if failed, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryFailed, 10); len(failed) != 0 {
		t.Fatalf("transient replay site error finalised failed: %+v", failed)
	}

	fs.setGetSiteErr(nil)
	if remaining := env.app.drainPendingForAgent(context.Background(), leaderID); remaining {
		t.Fatalf("drain still reports pending after store recovered")
	}
	sends := env.rt.sendsFor(leaderID)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "replay under transient site error") {
		t.Fatalf("replay sends = %+v, want one delivery", sends)
	}
}

// TestDeliveryTransientRoutingErrorKeepsWholeBatch: when one message's routing
// check fails transiently, the whole batch is persisted pending (never a
// partially filtered row that drops the failing message); replay then delivers
// both messages in order.
func TestDeliveryTransientRoutingErrorKeepsWholeBatch(t *testing.T) {
	env, fs := newFaultM7Env(t, 250*time.Millisecond, func(d *Deps) {
		// Keep auto-drain from racing the inspection below; the test drives the
		// replay explicitly after clearing the injected error.
		d.DeliveryPendingRetryBase = 5 * time.Second
		d.DeliveryPendingRetryMax = 5 * time.Second
	})
	leaderID, roomID := env.createLeader("Leader A")
	m1 := env.bossSend(roomID, "first message")
	m2 := env.bossSend(roomID, "second message")
	// GetRoom calls in the flush: #1 resolveSiteRoomID, #2 message 1,
	// #3 message 2 (which fails transiently).
	fs.setGetRoomHook(func(call int, id string) error {
		if id == roomID && call == 3 {
			return errors.New("sqlite busy")
		}
		return nil
	})

	var row shared.Delivery
	waitUntil(t, "pending row persisted after routing error", func() bool {
		rows, _ := env.store.ListDeliveriesByStatus(env.ctx, shared.DeliveryPending, 10)
		for _, r := range rows {
			if r.AgentID == leaderID {
				row = r
				return true
			}
		}
		return false
	})
	if !strings.Contains(row.MessageIDs, m1.ID) || !strings.Contains(row.MessageIDs, m2.ID) {
		t.Fatalf("pending row message ids = %s, want both %s and %s", row.MessageIDs, m1.ID, m2.ID)
	}
	if sends := env.rt.sendsFor(leaderID); len(sends) != 0 {
		t.Fatalf("no send expected while routing check fails, got %+v", sends)
	}

	fs.setGetRoomHook(nil)
	if remaining := env.app.drainPendingForAgent(context.Background(), leaderID); remaining {
		t.Fatalf("drain reports rows still pending after routing error cleared")
	}
	sends := env.rt.sendsFor(leaderID)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "first message") || !strings.Contains(sends[0].text, "second message") {
		t.Fatalf("replayed sends = %+v, want one envelope with both messages", sends)
	}
}

// TestDeliveryPermanentSiteMismatchStillDropped: a message whose room is not
// the agent's current site remains a permanent drop at flush time (backlog
// handles it later): no delivery row of any status is created.
func TestDeliveryPermanentSiteMismatchStillDropped(t *testing.T) {
	env, _ := newFaultM7Env(t, 20*time.Millisecond, nil)
	leaderA, roomA := env.createLeader("Leader A")
	leaderB, roomB := env.createLeader("Leader B")
	// Send in Leader B's room while Leader A is sited in roomA.
	msg := env.bossSend(roomB, "not for leader A")
	env.waitSends(leaderB, 1)
	// Force Leader A's stale batch (as if queued while sited in roomB) through
	// the flush gate with no delay from the coalescing window.
	unlock := env.app.lockAgentDelivery(leaderA)
	env.app.deliverChunkLocked(env.ctx, &deliveryBatch{agentID: leaderA, roomID: roomB, messages: []shared.Message{msg}})
	unlock()
	for _, status := range []string{shared.DeliveryPending, shared.DeliveryDispatched, shared.DeliveryApplied, shared.DeliveryFailed} {
		rows, _ := env.store.ListDeliveriesByStatus(env.ctx, status, 50)
		for _, r := range rows {
			if r.AgentID == leaderA {
				t.Fatalf("permanent site mismatch created %s delivery row for leader A: %+v (roomA=%s)", status, r, roomA)
			}
		}
	}
}
