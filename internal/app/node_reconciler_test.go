package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

type reconcilerFixture struct {
	env     *appEnv
	node    shared.Node
	conn    *fakeNodeConn
	agentID string
	ctx     context.Context
}

// newReconcilerFixture creates a node-mode env with the background reconciler
// effectively disabled (1h tick) so tests drive runReconcilerTick with exact
// timestamps.
func newReconcilerFixture(t *testing.T, agentStatus string) *reconcilerFixture {
	t.Helper()
	oldTick := reconcilerTickInterval
	reconcilerTickInterval = time.Hour
	t.Cleanup(func() { reconcilerTickInterval = oldTick })

	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "recon-node", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	ctx := context.Background()
	res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Recon Leader", Runtime: shared.RuntimeFake, NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	if agentStatus != "" {
		if err := env.store.UpdateAgentStatus(ctx, res.Agent.ID, agentStatus, "", healthNowString()); err != nil {
			t.Fatalf("set agent status %s: %v", agentStatus, err)
		}
	}
	env.app.RecordNodeConnected(node.ID, "epoch-recon")
	return &reconcilerFixture{env: env, node: node, conn: conn, agentID: res.Agent.ID, ctx: ctx}
}

// enableAgentSilentAutoCancel opts into the legacy bound auto-cancel flow for
// tests whose purpose is the cancel/token/quota/backoff behavior.
func enableAgentSilentAutoCancel(t *testing.T, env *appEnv) {
	t.Helper()
	if _, _, err := env.app.UpdateSettings([]byte(`{"health":{"agentSilentAutoCancel":true}}`)); err != nil {
		t.Fatalf("enable health.agent_silent_auto_cancel: %v", err)
	}
}

func (f *reconcilerFixture) agent(t *testing.T) shared.Agent {
	t.Helper()
	ag, found, err := f.env.store.GetAgent(f.ctx, f.agentID)
	if err != nil || !found {
		t.Fatalf("get agent %s: found=%v err=%v", f.agentID, found, err)
	}
	return ag
}

func (f *reconcilerFixture) heartbeat(t *testing.T, digests ...nodewire.AgentDigest) {
	t.Helper()
	f.env.app.RecordNodeHeartbeat(f.node.ID, nodewire.Heartbeat{
		Seq: 1, Epoch: "epoch-recon", SentAt: healthNowString(), Agents: digests,
	})
}

func (f *reconcilerFixture) tick(t *testing.T, now time.Time) {
	t.Helper()
	f.env.app.runReconcilerTick(f.ctx, now)
	f.waitActions(t)
}

// seedPendingDelivery inserts one pending delivery row so the reconciler sees
// real queued work for the agent.
func seedPendingDelivery(t *testing.T, f *reconcilerFixture, id string) {
	t.Helper()
	if err := f.env.store.InsertDelivery(f.ctx, shared.Delivery{
		ID: id, AgentID: f.agentID, RoomID: "room-recon", MessageIDs: "[]",
		RequestedMode: "followup", Status: shared.DeliveryPending, CreatedAt: healthNowString(),
	}); err != nil {
		t.Fatalf("insert pending delivery: %v", err)
	}
}

// waitActions waits for the async reconciler actions dispatched by a tick.
func (f *reconcilerFixture) waitActions(t *testing.T) {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !f.env.app.waitReconcilerActions(waitCtx) {
		t.Fatal("timed out waiting for reconciler actions")
	}
}

func withNodeEvidence(env *appEnv, nodeID string, mutate func(ev *nodeEvidence)) {
	env.app.nodeEvidenceMu.Lock()
	defer env.app.nodeEvidenceMu.Unlock()
	ev := env.app.nodeEvidenceLocked(nodeID)
	mutate(ev)
}

func reconcilerAuditCount(t *testing.T, env *appEnv, action, target string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(
		`SELECT count(*) FROM audit_log WHERE actor_id = 'system' AND action = ? AND target = ?`,
		action, target).Scan(&n); err != nil {
		t.Fatalf("count audit %s/%s: %v", action, target, err)
	}
	return n
}

func reconcilerAuditDetail(t *testing.T, env *appEnv, action, target string) map[string]any {
	t.Helper()
	var raw string
	if err := env.db.QueryRow(
		`SELECT detail FROM audit_log WHERE actor_id = 'system' AND action = ? AND target = ? ORDER BY id DESC LIMIT 1`,
		action, target).Scan(&raw); err != nil {
		t.Fatalf("read audit detail %s/%s: %v", action, target, err)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(raw), &detail); err != nil {
		t.Fatalf("decode audit detail %s/%s: %v (%s)", action, target, err, raw)
	}
	return detail
}

func requireBusEvent(t *testing.T, env *appEnv, afterID int64, typ string) map[string]any {
	t.Helper()
	replay, _, cancel := env.app.Bus().Subscribe(afterID, 256)
	defer cancel()
	for _, ev := range replay {
		if ev.Type != typ {
			continue
		}
		var data map[string]any
		_ = json.Unmarshal(ev.Data, &data)
		return data
	}
	t.Fatalf("bus event %q not published after id %d (got %d events)", typ, afterID, len(replay))
	return nil
}

func requireNoBusEvent(t *testing.T, env *appEnv, afterID int64, typ string) {
	t.Helper()
	replay, _, cancel := env.app.Bus().Subscribe(afterID, 256)
	defer cancel()
	for _, ev := range replay {
		if ev.Type == typ {
			t.Fatalf("unexpected bus event %q: %s", typ, ev.Data)
		}
	}
}

// ----- P1-D channel health ping timeout -----

func TestChannelHealthPingTimeout(t *testing.T) {
	t.Run("unanswered newer ping turns outbound down ping_timeout", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		f.heartbeat(t, activeDigest(f.agentID))
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now
			ev.lastDigestAt = now
			ev.lastPongAt = now.Add(-pingTimeout - 2*time.Second)
			ev.lastPingSentAt = now.Add(-pingTimeout - time.Second)
		})
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now)
		requireHealth(t, h, "ok", "down", "outbound_down", "ping_timeout")
	})

	t.Run("pong newer than ping clears ping_timeout", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		f.heartbeat(t, activeDigest(f.agentID))
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now
			ev.lastDigestAt = now
			ev.lastPingSentAt = now.Add(-pingTimeout - time.Second)
			ev.lastPongAt = now.Add(-pingTimeout) // later than ping sent
		})
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now)
		requireHealth(t, h, "ok", "ok", "normal", "")
	})

	t.Run("ping timeout with inbound down is both_down", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		d := activeDigest(f.agentID)
		d.TurnActive = true
		d.LastEventAt = now.Add(-agentSilentWindow - time.Minute).Format(time.RFC3339Nano)
		f.heartbeat(t, d)
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now
			ev.lastDigestAt = now
			ev.lastPongAt = now.Add(-pingTimeout - 2*time.Second)
			ev.lastPingSentAt = now.Add(-pingTimeout - time.Second)
		})
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now)
		requireHealth(t, h, "down", "down", "both_down", "agent_silent")
	})

	t.Run("legacy node without epoch or digest stays unknown and is not pinged", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		f.env.app.RecordNodeConnected(f.node.ID, "")
		f.env.app.RecordNodeHeartbeat(f.node.ID, nodewire.Heartbeat{Seq: 1})
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now.Add(-nodePingInterval - time.Second)
			ev.lastPongAt = time.Time{}
			ev.lastPingSentAt = now.Add(-pingTimeout - time.Second)
		})
		f.tick(t, now)
		if pings := f.conn.framesOfType(nodewire.TypeNodePing); len(pings) != 0 {
			t.Fatalf("legacy node received %d node.ping frame(s), want 0", len(pings))
		}
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now)
		requireHealth(t, h, "unknown", "unknown", "unknown", "legacy_node_no_digest")
	})
}

// ----- P1-D node active judgement, decorateNode, probes -----

func TestReconcilerNodeHeartbeatStaleAndRecovery(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	now := time.Now().UTC()
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, now) // baseline online: no event

	withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
		ev.connected = true
		ev.lastHeartbeatAt = now.Add(-nodeHeartbeatStale - time.Second)
		ev.lastFrameAt = now
	})
	before := f.env.app.bus.LastID()
	f.tick(t, now)

	if n := reconcilerAuditCount(t, f.env, "node.channel_degraded", f.node.ID); n != 1 {
		t.Fatalf("node.channel_degraded audits = %d, want 1", n)
	}
	detail := reconcilerAuditDetail(t, f.env, "node.channel_degraded", f.node.ID)
	if detail["reason"] != reasonNodeHeartbeatStale || detail["epoch"] != "epoch-recon" || detail["lastHeartbeatAt"] == "" {
		t.Fatalf("degraded audit detail = %v", detail)
	}
	nodeHealth := requireBusEvent(t, f.env, before, "node.health")
	if nodeHealth["state"] != nodeChannelStale || nodeHealth["reason"] != reasonNodeHeartbeatStale {
		t.Fatalf("node.health payload = %v", nodeHealth)
	}
	got, err := f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOffline {
		t.Fatalf("decorateNode status = %q err=%v, want offline", got.Status, err)
	}
	// Repeated stale ticks do not duplicate the degraded audit/publish.
	before = f.env.app.bus.LastID()
	f.tick(t, now)
	if n := reconcilerAuditCount(t, f.env, "node.channel_degraded", f.node.ID); n != 1 {
		t.Fatalf("duplicate node.channel_degraded audits = %d, want 1", n)
	}
	requireNoBusEvent(t, f.env, before, "node.health")

	// Fresh heartbeat recovers the node once.
	f.heartbeat(t, activeDigest(f.agentID))
	before = f.env.app.bus.LastID()
	recoverNow := time.Now().UTC()
	f.tick(t, recoverNow)
	if n := reconcilerAuditCount(t, f.env, "node.channel_recovered", f.node.ID); n != 1 {
		t.Fatalf("node.channel_recovered audits = %d, want 1", n)
	}
	nodeHealth = requireBusEvent(t, f.env, before, "node.health")
	if nodeHealth["state"] != nodeChannelOnline {
		t.Fatalf("node.health recovery payload = %v", nodeHealth)
	}
	got, err = f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOnline {
		t.Fatalf("decorateNode status after recovery = %q err=%v, want online", got.Status, err)
	}
}

func TestReconcilerNodeDisconnectOfflineAndRecovered(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	now := time.Now().UTC()
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, now)

	f.env.app.RecordNodeDisconnected(f.node.ID)
	before := f.env.app.bus.LastID()
	f.tick(t, now)
	if n := reconcilerAuditCount(t, f.env, "node.channel_degraded", f.node.ID); n != 1 {
		t.Fatalf("node.channel_degraded audits = %d, want 1", n)
	}
	detail := reconcilerAuditDetail(t, f.env, "node.channel_degraded", f.node.ID)
	if detail["reason"] != reasonNodeOffline || detail["epoch"] != "epoch-recon" || detail["lastHeartbeatAt"] == "" {
		t.Fatalf("degraded audit detail = %v", detail)
	}
	nodeHealth := requireBusEvent(t, f.env, before, "node.health")
	if nodeHealth["state"] != nodeChannelOffline || nodeHealth["reason"] != reasonNodeOffline {
		t.Fatalf("node.health payload = %v", nodeHealth)
	}
	got, err := f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOffline {
		t.Fatalf("disconnected decorateNode status = %q err=%v, want offline", got.Status, err)
	}
	f.tick(t, now)
	if n := reconcilerAuditCount(t, f.env, "node.channel_degraded", f.node.ID); n != 1 {
		t.Fatalf("disconnected repeated ticks produced %d degraded audits, want 1", n)
	}

	f.env.app.RecordNodeConnected(f.node.ID, "epoch-recon-2")
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, time.Now().UTC())
	if n := reconcilerAuditCount(t, f.env, "node.channel_recovered", f.node.ID); n != 1 {
		t.Fatalf("node.channel_recovered audits = %d, want 1", n)
	}
	got, err = f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOnline {
		t.Fatalf("reconnected decorateNode status = %q err=%v, want online", got.Status, err)
	}
}

func TestReconcilerDecoratedNodeUsesEvidenceWithTTLFallback(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentIdle)
	now := time.Now().UTC()
	// Live in-process evidence wins over a stale DB LastSeenAt.
	lost := now.Add(-2 * time.Minute).Format(time.RFC3339)
	if err := f.env.store.UpdateNodeHeartbeat(f.ctx, f.node.ID, "test", "linux", "amd64", `{"runtimes":[{"id":"fake"}]}`, lost); err != nil {
		t.Fatalf("age node last_seen: %v", err)
	}
	got, err := f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOnline {
		t.Fatalf("connected fresh evidence status = %q err=%v, want online", got.Status, err)
	}
	// Connected but frame stale (before first heartbeat) => offline, not recently_lost.
	withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
		ev.connected = true
		ev.lastHeartbeatAt = time.Time{}
		ev.lastFrameAt = now.Add(-nodeHeartbeatStale - time.Second)
	})
	got, err = f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOffline {
		t.Fatalf("stale evidence status = %q err=%v, want offline", got.Status, err)
	}
	// A fresh heartbeat makes it online again.
	f.env.app.RecordNodeHeartbeat(f.node.ID, nodewire.Heartbeat{Seq: 1})
	got, err = f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeOnline {
		t.Fatalf("fresh heartbeat status = %q err=%v, want online", got.Status, err)
	}
	// No in-process evidence: fall back to the legacy DB TTL windows.
	f.env.app.nodeEvidenceMu.Lock()
	delete(f.env.app.nodeEvidence, f.node.ID)
	f.env.app.nodeEvidenceMu.Unlock()
	if err := f.env.store.UpdateNodeHeartbeat(f.ctx, f.node.ID, "test", "linux", "amd64", `{"runtimes":[{"id":"fake"}]}`, lost); err != nil {
		t.Fatalf("age node last_seen again: %v", err)
	}
	got, err = f.env.app.GetNode(f.ctx, f.node.ID)
	if err != nil || got.Status != shared.NodeRecentlyLost {
		t.Fatalf("no-evidence TTL status = %q err=%v, want recently_lost", got.Status, err)
	}
}

func TestReconcilerPingProbeAndTimeout(t *testing.T) {
	t.Run("idle digest node gets sequenced node.ping and pong clears timeout", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		f.heartbeat(t, activeDigest(f.agentID))
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now
			ev.lastDigestAt = now.Add(-nodePingInterval - time.Second)
			ev.lastPongAt = time.Time{}
			ev.lastPingSentAt = time.Time{}
			ev.lastPingSeq = 0
		})
		f.tick(t, now)
		pings := f.conn.framesOfType(nodewire.TypeNodePing)
		if len(pings) != 1 {
			t.Fatalf("node.ping frames = %d, want 1", len(pings))
		}
		var first nodewire.NodePing
		if err := json.Unmarshal(pings[0].Payload, &first); err != nil || first.Seq != 1 || first.SentAt == "" {
			t.Fatalf("first node.ping payload = %+v err=%v", first, err)
		}
		ev := f.env.app.NodeEvidence(f.node.ID)
		if ev.LastPingSeq != 1 || !ev.LastPingSentAt.Equal(now) {
			t.Fatalf("ping sent evidence = seq:%d at:%v, want seq=1 at=%v", ev.LastPingSeq, ev.LastPingSentAt, now)
		}
		// Still within nodePingInterval: no duplicate probe.
		f.tick(t, now.Add(time.Second))
		if got := len(f.conn.framesOfType(nodewire.TypeNodePing)); got != 1 {
			t.Fatalf("node.ping frames after 1s = %d, want 1", got)
		}
		// Later idle window sends a monotonically increasing Seq.
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now
			ev.lastDigestAt = now.Add(-nodePingInterval - time.Second)
			ev.lastPongAt = time.Time{}
			ev.lastPingSentAt = now.Add(-nodePingInterval - time.Second)
		})
		f.tick(t, now)
		pings = f.conn.framesOfType(nodewire.TypeNodePing)
		if len(pings) != 2 {
			t.Fatalf("node.ping frames after second idle window = %d, want 2", len(pings))
		}
		var second nodewire.NodePing
		if err := json.Unmarshal(pings[1].Payload, &second); err != nil || second.Seq != 2 {
			t.Fatalf("second node.ping payload = %+v err=%v, want seq=2", second, err)
		}
		// Pong arrives after the ping: health is normal, no ping_timeout.
		pongPayload, _ := json.Marshal(nodewire.NodePong{Seq: 2, EchoSeq: 2, SentAt: healthNowString()})
		f.env.app.HandleNodeFrame(f.node.ID, nodewire.Frame{ID: pings[1].ID, Type: nodewire.TypeNodePong, Payload: pongPayload})
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now.Add(pingTimeout+time.Second))
		requireHealth(t, h, "ok", "ok", "normal", "")
	})

	t.Run("no pong past pingTimeout turns health outbound_down", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		f.heartbeat(t, activeDigest(f.agentID))
		withNodeEvidence(f.env, f.node.ID, func(ev *nodeEvidence) {
			ev.lastHeartbeatAt = now
			ev.lastFrameAt = now
			ev.lastDigestAt = now.Add(-nodePingInterval - time.Second)
			ev.lastPongAt = time.Time{}
			ev.lastPingSentAt = time.Time{}
		})
		f.tick(t, now)
		if pings := f.conn.framesOfType(nodewire.TypeNodePing); len(pings) != 1 {
			t.Fatalf("node.ping frames = %d, want 1", len(pings))
		}
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now.Add(pingTimeout+time.Second))
		requireHealth(t, h, "ok", "down", "outbound_down", "ping_timeout")
	})
}

// ----- P1-D agent auto recovery -----

func TestReconcilerAgentProcessMissingWake(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	now := time.Now().UTC()
	// Digest exists but omits this running agent => inbound down process_missing.
	f.heartbeat(t, nodewire.AgentDigest{AgentID: "other-agent", ProcessState: nodewire.ProcessStateActive})
	before := f.env.app.bus.LastID()
	f.tick(t, now)

	starts := f.conn.framesOfType(nodewire.TypeAgentStart)
	if len(starts) != 1 {
		t.Fatalf("hub.agent.start frames = %d, want 1", len(starts))
	}
	var start nodewire.AgentStart
	if err := json.Unmarshal(starts[0].Payload, &start); err != nil || start.AgentID != f.agentID {
		t.Fatalf("agent.start payload = %+v err=%v, want agent %s", start, err, f.agentID)
	}
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 1 {
		t.Fatalf("agent.auto_recover audits = %d, want 1", n)
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["action"] != "wake" || detail["reason"] != reasonProcessMissing || detail["countInWindow"] != float64(1) {
		t.Fatalf("auto_recover detail = %v", detail)
	}
	if _, ok := detail["evidence"].(map[string]any); !ok {
		t.Fatalf("auto_recover detail missing evidence: %v", detail)
	}
	recovered := requireBusEvent(t, f.env, before, "agent.recovered")
	if recovered["action"] != "wake" || recovered["reason"] != reasonProcessMissing {
		t.Fatalf("agent.recovered payload = %v", recovered)
	}
	// Recovery never rewrites the visible DB status in this slice.
	if got := f.agent(t).Status; got != shared.AgentRunning {
		t.Fatalf("agent status after wake = %q, want unchanged running", got)
	}
}

func TestReconcilerAgentStoppedDigestWake(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentIdle)
	now := time.Now().UTC()
	seedPendingDelivery(t, f, "dlv_recon_stopped")
	d := activeDigest(f.agentID)
	d.ProcessState = nodewire.ProcessStateStopped
	f.heartbeat(t, d)
	f.tick(t, now)

	if starts := f.conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("hub.agent.start frames = %d, want 1 for stopped digest", len(starts))
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["action"] != "wake" || detail["reason"] != reasonProcessStopped {
		t.Fatalf("stopped digest auto_recover detail = %v", detail)
	}
}

func TestReconcilerAgentProjectionFallbackWake(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentIdle)
	now := time.Now().UTC()
	seedPendingDelivery(t, f, "dlv_recon_proj")
	// Digest lacks this agent (legacy process fact missing) but the broker
	// projection says stopped; an idle agent is wakeable => wake.
	f.heartbeat(t, nodewire.AgentDigest{AgentID: "other-agent", ProcessState: nodewire.ProcessStateActive})
	f.env.app.broker.applySnapshot(f.node.ID, []nodewire.AgentSnapshot{{
		AgentID: f.agentID, Status: shared.AgentIdle, ProcessState: nodewire.ProcessStateStopped,
	}})
	f.tick(t, now)

	if starts := f.conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("hub.agent.start frames = %d, want 1 for projection stopped fallback", len(starts))
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["action"] != "wake" || detail["reason"] != reasonProcessStopped {
		t.Fatalf("projection fallback auto_recover detail = %v", detail)
	}
}

// agentRecoveryAction must only wake a sleeping/stopped agent when real work
// is waiting or health says the process is missing; a normal idle+sleeping
// agent with an empty queue must produce no action.
func TestAgentRecoveryActionRequiresRealWork(t *testing.T) {
	healthy := &shared.ChannelHealth{Inbound: channelOK, Outbound: channelOK}
	processMissing := &shared.ChannelHealth{Inbound: channelDown, Outbound: channelOK, Reason: reasonProcessMissing}
	silent := &shared.ChannelHealth{Inbound: channelDown, Outbound: channelOK, Reason: reasonAgentSilent}
	ag := func(status string) shared.Agent { return shared.Agent{ID: "ag-1", Status: status} }
	sleeping := nodewire.AgentDigest{AgentID: "ag-1", ProcessState: nodewire.ProcessStateSleeping}
	stopped := nodewire.AgentDigest{AgentID: "ag-1", ProcessState: nodewire.ProcessStateStopped}
	active := nodewire.AgentDigest{AgentID: "ag-1", ProcessState: nodewire.ProcessStateActive}
	queued := nodewire.AgentDigest{AgentID: "ag-1", ProcessState: nodewire.ProcessStateSleeping, QueueDepth: 2}
	activeTurn := nodewire.AgentDigest{AgentID: "ag-1", ProcessState: nodewire.ProcessStateSleeping, TurnActive: true, TurnToken: "turn-1"}
	projSleeping := nodeAgentProjection{NodeTurnView: NodeTurnView{ProcessState: nodewire.ProcessStateSleeping}}
	projStopped := nodeAgentProjection{NodeTurnView: NodeTurnView{ProcessState: nodewire.ProcessStateStopped}}

	cases := []struct {
		name      string
		agent     shared.Agent
		h         *shared.ChannelHealth
		digest    nodewire.AgentDigest
		hasDigest bool
		proj      nodeAgentProjection
		hasProj   bool
		pending   bool
		wantAct   string
		wantRsn   string
	}{
		{"idle sleeping empty queue", ag(shared.AgentIdle), healthy, sleeping, true, nodeAgentProjection{}, false, false, "", ""},
		{"idle stopped empty queue", ag(shared.AgentIdle), healthy, stopped, true, nodeAgentProjection{}, false, false, "", ""},
		{"idle sleeping pending delivery", ag(shared.AgentIdle), healthy, sleeping, true, nodeAgentProjection{}, false, true, "wake", reasonProcessSleeping},
		{"idle stopped pending delivery", ag(shared.AgentIdle), healthy, stopped, true, nodeAgentProjection{}, false, true, "wake", reasonProcessStopped},
		{"sleeping queue depth", ag(shared.AgentIdle), healthy, queued, true, nodeAgentProjection{}, false, false, "wake", reasonProcessSleeping},
		{"sleeping active turn", ag(shared.AgentIdle), healthy, activeTurn, true, nodeAgentProjection{}, false, false, "wake", reasonProcessSleeping},
		{"projection fallback sleeping pending", ag(shared.AgentIdle), healthy, nodewire.AgentDigest{}, false, projSleeping, true, true, "wake", reasonProcessSleeping},
		{"projection fallback stopped pending", ag(shared.AgentIdle), healthy, nodewire.AgentDigest{}, false, projStopped, true, true, "wake", reasonProcessStopped},
		{"projection fallback sleeping empty", ag(shared.AgentIdle), healthy, nodewire.AgentDigest{}, false, projSleeping, true, false, "", ""},
		{"process missing wakes without work", ag(shared.AgentRunning), processMissing, nodewire.AgentDigest{}, false, nodeAgentProjection{}, false, false, "wake", reasonProcessMissing},
		{"silent active turn cancels", ag(shared.AgentRunning), silent, activeTurn, true, nodeAgentProjection{}, false, false, "cancel", reasonAgentSilent},
		{"running active turn no wake", ag(shared.AgentRunning), healthy, active, true, nodeAgentProjection{}, false, true, "", ""},
		{"stopped DB status never wakes", ag(shared.AgentStopped), healthy, stopped, true, nodeAgentProjection{}, false, true, "", ""},
		{"nil health no action", ag(shared.AgentIdle), nil, sleeping, true, nodeAgentProjection{}, false, true, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			act, rsn := agentRecoveryAction(tc.agent, tc.h, tc.digest, tc.hasDigest, tc.proj, tc.hasProj, tc.pending)
			if act != tc.wantAct || rsn != tc.wantRsn {
				t.Fatalf("agentRecoveryAction = (%q,%q), want (%q,%q)", act, rsn, tc.wantAct, tc.wantRsn)
			}
		})
	}
}

// An idle sleeping agent with no queued work must not wake, must not add an
// audit entry, and must not consume quota or log the quota WARN even when the
// hourly quota is already exhausted.
func TestReconcilerIdleSleepingNoWorkDoesNotWakeOrBurnQuota(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentIdle)
	now := time.Now().UTC()
	for i := 0; i < autoRecoverPerHour; i++ {
		f.env.app.writeReconcilerAudit(f.ctx, autoRecoverAuditAction, f.agentID,
			map[string]any{"action": "wake", "reason": reasonProcessSleeping, "countInWindow": i + 1}, now.Add(-time.Minute))
	}
	var logBuf bytes.Buffer
	f.env.app.log = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	before := f.env.app.bus.LastID()

	d := activeDigest(f.agentID)
	d.ProcessState = nodewire.ProcessStateSleeping
	d.TurnActive = false
	d.QueueDepth = 0
	f.heartbeat(t, d)
	f.tick(t, now)

	if starts := f.conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("idle sleeping empty-queue agent sent %d hub.agent.start frames, want 0", len(starts))
	}
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != autoRecoverPerHour {
		t.Fatalf("auto_recover audits = %d, want unchanged %d", n, autoRecoverPerHour)
	}
	if strings.Contains(logBuf.String(), "hourly quota exhausted") {
		t.Fatalf("no-action tick logged quota exhausted WARN: %s", logBuf.String())
	}
	requireNoBusEvent(t, f.env, before, "agent.recovered")
}

// A sleeping idle agent with a pending delivery is real work and does wake.
func TestReconcilerIdleSleepingWithPendingDeliveryWakes(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentIdle)
	now := time.Now().UTC()
	seedPendingDelivery(t, f, "dlv_recon_pending_wake")
	d := activeDigest(f.agentID)
	d.ProcessState = nodewire.ProcessStateSleeping
	f.heartbeat(t, d)
	f.tick(t, now)

	if starts := f.conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("hub.agent.start frames = %d, want 1 for pending delivery", len(starts))
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["action"] != "wake" || detail["reason"] != reasonProcessSleeping {
		t.Fatalf("pending delivery auto_recover detail = %v", detail)
	}
}

func TestReconcilerAgentSilentCancelAndHealthEvents(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	enableAgentSilentAutoCancel(t, f.env)
	now := time.Now().UTC()
	// Baseline healthy turn (recent activity) => normal.
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, now)

	// Active turn goes silent past agentSilentWindow.
	silent := activeDigest(f.agentID)
	silent.TurnActive = true
	silent.TurnToken = "turn-silent-1"
	silent.TurnRev = 4
	silent.LastEventAt = now.Add(-agentSilentWindow - time.Minute).Format(time.RFC3339Nano)
	f.heartbeat(t, silent)
	before := f.env.app.bus.LastID()
	f.tick(t, now)

	cancels := f.conn.framesOfType(nodewire.TypeAgentCancel)
	if len(cancels) != 1 {
		t.Fatalf("hub.agent.cancel frames = %d, want 1", len(cancels))
	}
	var cancelPayload nodewire.AgentCancel
	if err := json.Unmarshal(cancels[0].Payload, &cancelPayload); err != nil || cancelPayload.AgentID != f.agentID {
		t.Fatalf("agent.cancel payload = %+v err=%v, want agent %s", cancelPayload, err, f.agentID)
	}
	if cancelPayload.ExpectedTurnToken != "turn-silent-1" {
		t.Fatalf("agent.cancel ExpectedTurnToken = %q, want turn-silent-1", cancelPayload.ExpectedTurnToken)
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["action"] != "cancel" || detail["reason"] != reasonAgentSilent {
		t.Fatalf("agent_silent auto_recover detail = %v", detail)
	}
	if detail["expectedTurnToken"] != "turn-silent-1" {
		t.Fatalf("agent_silent auto_recover expectedTurnToken = %v", detail["expectedTurnToken"])
	}
	recovered := requireBusEvent(t, f.env, before, "agent.recovered")
	if recovered["action"] != "cancel" || recovered["reason"] != reasonAgentSilent {
		t.Fatalf("agent.recovered cancel payload = %v", recovered)
	}
	if n := reconcilerAuditCount(t, f.env, "agent.health_degraded", f.agentID); n != 1 {
		t.Fatalf("agent.health_degraded audits = %d, want 1", n)
	}
	healthEv := requireBusEvent(t, f.env, before, "agent.health")
	if healthEv["overall"] != healthInboundDown || healthEv["reason"] != reasonAgentSilent {
		t.Fatalf("agent.health payload = %v", healthEv)
	}
	if got := f.agent(t).Status; got != shared.AgentRunning {
		t.Fatalf("agent status after cancel = %q, want unchanged running", got)
	}
}

func TestReconcilerAgentSilentDefaultWarnOnly(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	now := time.Now().UTC()
	// Baseline healthy turn (recent activity) => normal.
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, now)

	// Active turn goes silent past agentSilentWindow with default config.
	silent := activeDigest(f.agentID)
	silent.TurnActive = true
	silent.TurnToken = "turn-silent-default"
	silent.TurnRev = 4
	silent.LastEventAt = now.Add(-agentSilentWindow - time.Minute).Format(time.RFC3339Nano)
	f.heartbeat(t, silent)
	before := f.env.app.bus.LastID()
	f.tick(t, now)

	if cancels := f.conn.framesOfType(nodewire.TypeAgentCancel); len(cancels) != 0 {
		t.Fatalf("default agent_silent sent %d hub.agent.cancel frame(s), want 0", len(cancels))
	}
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
		t.Fatalf("default agent_silent auto_recover audits = %d, want 0", n)
	}
	if n := reconcilerAuditCount(t, f.env, "agent.health_degraded", f.agentID); n != 1 {
		t.Fatalf("default agent_silent agent.health_degraded audits = %d, want 1", n)
	}
	healthEv := requireBusEvent(t, f.env, before, "agent.health")
	if healthEv["overall"] != healthInboundDown || healthEv["reason"] != reasonAgentSilent {
		t.Fatalf("default agent_silent agent.health payload = %v", healthEv)
	}
	requireNoBusEvent(t, f.env, before, "agent.recovered")
	h := f.env.app.ChannelHealthForAgent(f.agent(t), now)
	requireHealth(t, h, "down", "ok", healthInboundDown, reasonAgentSilent)
	if got := f.agent(t).Status; got != shared.AgentRunning {
		t.Fatalf("agent status after default agent_silent = %q, want unchanged running", got)
	}

	// Repeated silent tick stays warn-only and does not accumulate auto_recover.
	f.tick(t, now.Add(time.Second))
	if cancels := f.conn.framesOfType(nodewire.TypeAgentCancel); len(cancels) != 0 {
		t.Fatalf("repeated default agent_silent sent %d hub.agent.cancel frame(s), want 0", len(cancels))
	}
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
		t.Fatalf("repeated default agent_silent auto_recover audits = %d, want 0", n)
	}

	// Fresh turn activity recovers health as before.
	f.heartbeat(t, activeDigest(f.agentID))
	before = f.env.app.bus.LastID()
	f.tick(t, now.Add(2*time.Second))
	if n := reconcilerAuditCount(t, f.env, "agent.health_recovered", f.agentID); n != 1 {
		t.Fatalf("agent.health_recovered audits after silent turn recovers = %d, want 1", n)
	}
	recovered := requireBusEvent(t, f.env, before, "agent.health")
	if recovered["overall"] != healthNormal {
		t.Fatalf("agent.health recovered payload = %v", recovered)
	}
}

func TestReconcilerAgentHealthRecovered(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	now := time.Now().UTC()
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, now) // baseline normal, no event

	f.env.app.RecordNodeDisconnected(f.node.ID)
	before := f.env.app.bus.LastID()
	f.tick(t, now)
	if n := reconcilerAuditCount(t, f.env, "agent.health_degraded", f.agentID); n != 1 {
		t.Fatalf("agent.health_degraded audits = %d, want 1", n)
	}
	degraded := requireBusEvent(t, f.env, before, "agent.health")
	if degraded["overall"] != healthBothDown || degraded["reason"] != reasonNodeOffline {
		t.Fatalf("agent.health degraded payload = %v", degraded)
	}
	// Dedupe: same health key on a later tick does not emit again.
	before = f.env.app.bus.LastID()
	f.tick(t, now)
	if n := reconcilerAuditCount(t, f.env, "agent.health_degraded", f.agentID); n != 1 {
		t.Fatalf("duplicate agent.health_degraded audits = %d, want 1", n)
	}
	requireNoBusEvent(t, f.env, before, "agent.health")
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
		t.Fatalf("offline node triggered %d auto_recover audits, want 0", n)
	}

	// Reconnect + fresh digest recovers health to normal.
	f.env.app.RecordNodeConnected(f.node.ID, "epoch-recon-2")
	f.heartbeat(t, activeDigest(f.agentID))
	before = f.env.app.bus.LastID()
	f.tick(t, time.Now().UTC())
	if n := reconcilerAuditCount(t, f.env, "agent.health_recovered", f.agentID); n != 1 {
		t.Fatalf("agent.health_recovered audits = %d, want 1", n)
	}
	recovered := requireBusEvent(t, f.env, before, "agent.health")
	if recovered["overall"] != healthNormal {
		t.Fatalf("agent.health recovered payload = %v", recovered)
	}
}

func TestReconcilerSkipsTerminalAgents(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentStopped)
	now := time.Now().UTC()
	d := activeDigest(f.agentID)
	d.ProcessState = nodewire.ProcessStateStopped
	f.heartbeat(t, d)
	f.tick(t, now)
	if starts := f.conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("terminal agent was auto-woken with %d hub.agent.start frame(s)", len(starts))
	}
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
		t.Fatalf("terminal agent auto_recover audits = %d, want 0", n)
	}
	if n := reconcilerAuditCount(t, f.env, "agent.health_degraded", f.agentID); n != 0 {
		t.Fatalf("terminal agent health_degraded audits = %d, want 0", n)
	}
	if got := f.agent(t).Status; got != shared.AgentStopped {
		t.Fatalf("terminal agent status = %q, want stopped unchanged", got)
	}
}

type failingNodeConn struct{}

func (failingNodeConn) Send(context.Context, nodewire.Frame) error {
	return errors.New("test node connection send failed")
}
func (failingNodeConn) Close() {}

func TestReconcilerAutoRecoverQuotaAndBackoff(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	// Replace the auto-acking conn with one whose Send always fails so every
	// wake attempt fails and consecutive backoff grows 500ms -> 1s -> ...
	f.env.app.RegisterNodeConnection(f.node.ID, failingNodeConn{})
	f.env.app.RecordNodeConnected(f.node.ID, "epoch-recon")
	now := time.Now().UTC()
	f.heartbeat(t, nodewire.AgentDigest{AgentID: "other-agent", ProcessState: nodewire.ProcessStateActive})

	// Attempt 1 at t0 (immediate: no prior attempt).
	f.tick(t, now)
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 1 {
		t.Fatalf("audits after attempt 1 = %d, want 1", n)
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["success"] != false || detail["action"] != "wake" || detail["reason"] != reasonProcessMissing {
		t.Fatalf("attempt 1 audit detail = %v", detail)
	}

	// 100ms later: within 500ms base backoff => skipped, no new audit.
	f.tick(t, now.Add(100*time.Millisecond))
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 1 {
		t.Fatalf("audits inside base backoff = %d, want 1", n)
	}

	// After base backoff: attempt 2 fails; failures=2 => next delay 1s.
	t2 := now.Add(autoRecoverBackoffBase + 10*time.Millisecond)
	f.tick(t, t2)
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 2 {
		t.Fatalf("audits after attempt 2 = %d, want 2", n)
	}
	f.tick(t, t2.Add(autoRecoverBackoffBase))
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 2 {
		t.Fatalf("audits inside doubled backoff = %d, want 2", n)
	}

	// After 1s: attempt 3 fails; hourly quota is now exhausted.
	t3 := t2.Add(2*autoRecoverBackoffBase + 10*time.Millisecond)
	f.tick(t, t3)
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 3 {
		t.Fatalf("audits after attempt 3 = %d, want 3", n)
	}
	detail = reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["countInWindow"] != float64(3) {
		t.Fatalf("attempt 3 countInWindow = %v, want 3", detail["countInWindow"])
	}
	// Further ticks (even long after backoff) cannot exceed the hourly quota.
	f.tick(t, t3.Add(10*time.Second))
	f.tick(t, t3.Add(20*time.Second))
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 3 {
		t.Fatalf("audits past hourly quota = %d, want 3", n)
	}
}

// TestReconcilerLoopStartsInNodeMode verifies App.Start launches the
// reconciler goroutine in node execution mode (shortened tick).
func TestReconcilerLoopStartsInNodeMode(t *testing.T) {
	oldTick := reconcilerTickInterval
	reconcilerTickInterval = 20 * time.Millisecond
	t.Cleanup(func() { reconcilerTickInterval = oldTick })

	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "loop-node", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.RecordNodeConnected(node.ID, "epoch-loop")
	env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{Seq: 1, Epoch: "epoch-loop", SentAt: healthNowString()})
	env.app.RecordNodeDisconnected(node.ID)
	waitUntil(t, "reconciler loop node.channel_degraded audit", func() bool {
		var n int
		_ = env.db.QueryRow(
			`SELECT count(*) FROM audit_log WHERE action = 'node.channel_degraded' AND target = ?`, node.ID).Scan(&n)
		return n == 1
	})
	detail := reconcilerAuditDetail(t, env, "node.channel_degraded", node.ID)
	if !strings.Contains(detail["reason"].(string), "node_offline") {
		t.Fatalf("loop degraded audit detail = %v", detail)
	}
}

// ----- CODE-07 / RT-15: token-bound auto-cancel + non-blocking actions -----

func silentTurnDigest(agentID, token string, now time.Time) nodewire.AgentDigest {
	d := activeDigest(agentID)
	d.TurnActive = true
	d.TurnToken = token
	d.TurnRev = 4
	d.LastEventAt = now.Add(-agentSilentWindow - time.Minute).Format(time.RFC3339Nano)
	return d
}

// tokenCancelNode models a node's conditional-cancel behavior: a cancel
// carrying the current turn's token cancels it (Cancelled=true); a stale token
// is a no-op (Cancelled=false) and leaves the newer turn active.
type tokenCancelNode struct {
	mu      sync.Mutex
	current map[string]string
	cancels []nodewire.AgentCancel
}

func installTokenCancelNode(env *appEnv, nodeID string, conn *fakeNodeConn) *tokenCancelNode {
	n := &tokenCancelNode{current: map[string]string{}}
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentCancel {
			if ack, ok := autoAckNodeReply(frame); ok {
				payload, _ := json.Marshal(ack)
				env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			}
			return
		}
		var p nodewire.AgentCancel
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			return
		}
		n.mu.Lock()
		n.cancels = append(n.cancels, p)
		cancelled := p.ExpectedTurnToken != "" && p.ExpectedTurnToken == n.current[p.AgentID]
		if cancelled {
			n.current[p.AgentID] = ""
		}
		remaining := n.current[p.AgentID]
		n.mu.Unlock()
		ack := nodewire.Ack{
			CommandID:    frame.ID,
			Cancelled:    boolPtrFlag(cancelled),
			TurnActive:   boolPtrFlag(remaining != ""),
			TurnToken:    remaining,
			ProcessState: nodewire.ProcessStateActive,
		}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(nodeID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	return n
}

func (n *tokenCancelNode) currentToken(agentID string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.current[agentID]
}

func (n *tokenCancelNode) setCurrent(agentID, token string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.current[agentID] = token
}

func (n *tokenCancelNode) cancelsFor(agentID string) []nodewire.AgentCancel {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]nodewire.AgentCancel, 0, len(n.cancels))
	for _, c := range n.cancels {
		if c.AgentID == agentID {
			out = append(out, c)
		}
	}
	return out
}

func TestReconcilerAutoCancelRequiresMatchingTurnToken(t *testing.T) {
	t.Run("old node without digest turnToken is not auto-cancelled", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		enableAgentSilentAutoCancel(t, f.env)
		now := time.Now().UTC()
		f.heartbeat(t, silentTurnDigest(f.agentID, "", now))
		f.tick(t, now)
		if frames := f.conn.framesOfType(nodewire.TypeAgentCancel); len(frames) != 0 {
			t.Fatalf("legacy digest without turnToken sent %d cancel frame(s), want 0", len(frames))
		}
		if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
			t.Fatalf("legacy digest auto_recover audits = %d, want 0", n)
		}
		// The health projection still reports the silent turn; repeated ticks
		// stay a safe no-op instead of falling back to an unconditional cancel.
		h := f.env.app.ChannelHealthForAgent(f.agent(t), now)
		requireHealth(t, h, "down", "ok", healthInboundDown, reasonAgentSilent)
		f.tick(t, now.Add(time.Second))
		if frames := f.conn.framesOfType(nodewire.TypeAgentCancel); len(frames) != 0 {
			t.Fatalf("repeated legacy ticks sent %d cancel frame(s), want 0", len(frames))
		}
	})

	t.Run("token from digest cancels matching active turn", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		enableAgentSilentAutoCancel(t, f.env)
		now := time.Now().UTC()
		node := installTokenCancelNode(f.env, f.node.ID, f.conn)
		node.setCurrent(f.agentID, "turn-1")
		f.heartbeat(t, silentTurnDigest(f.agentID, "turn-1", now))
		f.tick(t, now)

		cancels := f.conn.framesOfType(nodewire.TypeAgentCancel)
		if len(cancels) != 1 {
			t.Fatalf("hub.agent.cancel frames = %d, want 1", len(cancels))
		}
		var payload nodewire.AgentCancel
		if err := json.Unmarshal(cancels[0].Payload, &payload); err != nil || payload.ExpectedTurnToken != "turn-1" {
			t.Fatalf("cancel payload = %+v err=%v, want expectedTurnToken turn-1", payload, err)
		}
		if got := node.currentToken(f.agentID); got != "" {
			t.Fatalf("matching token cancel left active turn %q, want cancelled", got)
		}
		detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
		if detail["action"] != "cancel" || detail["success"] != true || detail["expectedTurnToken"] != "turn-1" {
			t.Fatalf("auto_recover detail = %v", detail)
		}
	})

	t.Run("stale digest token cannot cancel a newer turn", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		enableAgentSilentAutoCancel(t, f.env)
		now := time.Now().UTC()
		node := installTokenCancelNode(f.env, f.node.ID, f.conn)
		// The digest observed silent turn-1, but turn-2 started on the node
		// before the reconciler's cancel reached it.
		node.setCurrent(f.agentID, "turn-2")
		f.heartbeat(t, silentTurnDigest(f.agentID, "turn-1", now))
		f.tick(t, now)

		cancels := f.conn.framesOfType(nodewire.TypeAgentCancel)
		if len(cancels) != 1 {
			t.Fatalf("hub.agent.cancel frames = %d, want 1", len(cancels))
		}
		var payload nodewire.AgentCancel
		if err := json.Unmarshal(cancels[0].Payload, &payload); err != nil || payload.ExpectedTurnToken != "turn-1" {
			t.Fatalf("cancel payload = %+v err=%v, want bound to turn-1", payload, err)
		}
		if got := node.currentToken(f.agentID); got != "turn-2" {
			t.Fatalf("stale cancel changed active turn token to %q, want turn-2 preserved", got)
		}
		if p, ok := f.env.app.broker.agentProjection(f.agentID); !ok || p.TurnToken != "turn-2" || p.TurnActive == nil || !*p.TurnActive {
			t.Fatalf("projection after stale cancel = %+v ok=%v, want active turn-2", p, ok)
		}
		detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
		if detail["action"] != "cancel" || detail["expectedTurnToken"] != "turn-1" {
			t.Fatalf("auto_recover detail = %v", detail)
		}
	})

	t.Run("projection showing a newer turn token skips cancel", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		enableAgentSilentAutoCancel(t, f.env)
		now := time.Now().UTC()
		f.heartbeat(t, silentTurnDigest(f.agentID, "turn-1", now))
		f.env.app.broker.applySnapshot(f.node.ID, []nodewire.AgentSnapshot{{
			AgentID: f.agentID, Status: shared.AgentRunning, ProcessState: nodewire.ProcessStateActive,
			TurnActive: boolPtrFlag(true), TurnToken: "turn-2", EventSeq: 2, TurnRev: 2,
		}})
		f.tick(t, now)
		if frames := f.conn.framesOfType(nodewire.TypeAgentCancel); len(frames) != 0 {
			t.Fatalf("changed projection sent %d cancel frame(s), want 0", len(frames))
		}
		if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
			t.Fatalf("changed projection auto_recover audits = %d, want 0", n)
		}
	})

	t.Run("projection showing an inactive turn skips cancel", func(t *testing.T) {
		f := newReconcilerFixture(t, shared.AgentRunning)
		enableAgentSilentAutoCancel(t, f.env)
		now := time.Now().UTC()
		f.heartbeat(t, silentTurnDigest(f.agentID, "turn-1", now))
		f.env.app.broker.applySnapshot(f.node.ID, []nodewire.AgentSnapshot{{
			AgentID: f.agentID, Status: shared.AgentRunning, ProcessState: nodewire.ProcessStateActive,
			TurnActive: boolPtrFlag(false), EventSeq: 2, TurnRev: 2,
		}})
		f.tick(t, now)
		if frames := f.conn.framesOfType(nodewire.TypeAgentCancel); len(frames) != 0 {
			t.Fatalf("inactive projection sent %d cancel frame(s), want 0", len(frames))
		}
		if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 0 {
			t.Fatalf("inactive projection auto_recover audits = %d, want 0", n)
		}
	})
}

// gatedNodeConn parks matching outbound frames until released or ctx timeout.
type gatedNodeConn struct {
	*fakeNodeConn
	gateFor func(nodewire.Frame) bool
	entered chan nodewire.Frame
	release chan struct{}
}

func (g *gatedNodeConn) Send(ctx context.Context, frame nodewire.Frame) error {
	if g.gateFor != nil && g.gateFor(frame) {
		select {
		case g.entered <- frame:
		default:
		}
		select {
		case <-g.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return g.fakeNodeConn.Send(ctx, frame)
}

func TestReconcilerAsyncActionsDoNotBlockSweep(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	enableAgentSilentAutoCancel(t, f.env)
	now := time.Now().UTC()
	niuma, err := f.env.app.CreateNiuma(f.ctx, f.agentID, shared.WorkerCreateInput{
		Prompt: "async worker", Runtime: shared.RuntimeFake, NodeID: f.node.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if err := f.env.store.UpdateAgentStatus(f.ctx, niuma.Agent.ID, shared.AgentRunning, "", healthNowString()); err != nil {
		t.Fatalf("set niuma running: %v", err)
	}

	gated := &gatedNodeConn{
		fakeNodeConn: &fakeNodeConn{},
		gateFor: func(frame nodewire.Frame) bool {
			if frame.Type != nodewire.TypeAgentCancel {
				return false
			}
			var p nodewire.AgentCancel
			return json.Unmarshal(frame.Payload, &p) == nil && p.AgentID == f.agentID
		},
		entered: make(chan nodewire.Frame, 8),
		release: make(chan struct{}),
	}
	node := installTokenCancelNode(f.env, f.node.ID, gated.fakeNodeConn)
	node.setCurrent(f.agentID, "turn-leader")
	node.setCurrent(niuma.Agent.ID, "turn-niuma")
	f.env.app.RegisterNodeConnection(f.node.ID, gated)
	t.Cleanup(func() { f.env.app.UnregisterNodeConnection(f.node.ID, gated) })

	f.heartbeat(t, silentTurnDigest(f.agentID, "turn-leader", now), silentTurnDigest(niuma.Agent.ID, "turn-niuma", now))

	// The blocked leader cancel must not stall the sweep itself.
	start := time.Now()
	f.env.app.runReconcilerTick(f.ctx, now)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("reconciler tick blocked for %s on a slow action", elapsed)
	}
	select {
	case <-gated.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked leader cancel never reached the node connection")
	}
	// The other agent's cancel is delivered and acked while the first is parked.
	waitUntil(t, "other agent cancel while leader action blocked", func() bool {
		return len(node.cancelsFor(niuma.Agent.ID)) == 1
	})
	if got := node.currentToken(niuma.Agent.ID); got != "" {
		t.Fatalf("niuma active turn %q was not cancelled while leader action blocked", got)
	}
	waitUntil(t, "unblocked niuma recovery audit", func() bool {
		return reconcilerAuditCount(t, f.env, autoRecoverAuditAction, niuma.Agent.ID) == 1
	})

	// A later tick while the first action is still in flight must not start a
	// duplicate action for the same agent.
	f.env.app.runReconcilerTick(f.ctx, now.Add(time.Second))
	select {
	case <-gated.entered:
		t.Fatal("second tick started a duplicate in-flight action for the same agent")
	case <-time.After(100 * time.Millisecond):
	}

	close(gated.release)
	f.waitActions(t)
	cancels := node.cancelsFor(f.agentID)
	if len(cancels) != 1 || cancels[0].ExpectedTurnToken != "turn-leader" {
		t.Fatalf("leader cancels = %+v, want exactly one bound to turn-leader", cancels)
	}
	if got := node.currentToken(f.agentID); got != "" {
		t.Fatalf("leader active turn %q was not cancelled after release", got)
	}
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 1 {
		t.Fatalf("leader auto_recover audits = %d, want 1", n)
	}
}

func TestReconcilerActionTimeoutIsBoundedAndRetryable(t *testing.T) {
	oldTimeout := reconcilerActionTimeoutCancel
	reconcilerActionTimeoutCancel = 60 * time.Millisecond
	t.Cleanup(func() { reconcilerActionTimeoutCancel = oldTimeout })

	f := newReconcilerFixture(t, shared.AgentRunning)
	enableAgentSilentAutoCancel(t, f.env)
	now := time.Now().UTC()
	var gate atomic.Bool
	gate.Store(true)
	gated := &gatedNodeConn{
		fakeNodeConn: &fakeNodeConn{},
		gateFor: func(frame nodewire.Frame) bool {
			return gate.Load() && frame.Type == nodewire.TypeAgentCancel
		},
		entered: make(chan nodewire.Frame, 4),
		release: make(chan struct{}),
	}
	node := installTokenCancelNode(f.env, f.node.ID, gated.fakeNodeConn)
	node.setCurrent(f.agentID, "turn-timeout")
	f.env.app.RegisterNodeConnection(f.node.ID, gated)
	t.Cleanup(func() { f.env.app.UnregisterNodeConnection(f.node.ID, gated) })
	f.heartbeat(t, silentTurnDigest(f.agentID, "turn-timeout", now))

	start := time.Now()
	f.env.app.runReconcilerTick(f.ctx, now)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("reconciler tick blocked for %s on a slow cancel", elapsed)
	}
	f.waitActions(t)
	if got := time.Since(start); got > 2*time.Second {
		t.Fatalf("timed-out cancel action took %s, want bounded near 60ms", got)
	}
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["success"] != false || detail["error"] == nil || detail["action"] != "cancel" {
		t.Fatalf("timed-out action detail = %v, want success=false with error", detail)
	}
	if got := node.currentToken(f.agentID); got != "turn-timeout" {
		t.Fatalf("timed-out cancel changed active turn to %q, want turn-timeout preserved", got)
	}

	// After the timeout/backoff, a later tick retries with the bound token.
	gate.Store(false)
	f.env.app.runReconcilerTick(f.ctx, now.Add(autoRecoverBackoffBase+10*time.Millisecond))
	f.waitActions(t)
	if n := reconcilerAuditCount(t, f.env, autoRecoverAuditAction, f.agentID); n != 2 {
		t.Fatalf("auto_recover audits after retry = %d, want 2", n)
	}
	detail = reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["success"] != true || detail["expectedTurnToken"] != "turn-timeout" {
		t.Fatalf("retry detail = %v, want success with turn-timeout", detail)
	}
	if got := node.currentToken(f.agentID); got != "" {
		t.Fatalf("retry left active turn %q, want cancelled", got)
	}
}
