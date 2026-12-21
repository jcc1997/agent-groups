package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

func TestReconcilerAgentSilentCancelAndHealthEvents(t *testing.T) {
	f := newReconcilerFixture(t, shared.AgentRunning)
	now := time.Now().UTC()
	// Baseline healthy turn (recent activity) => normal.
	f.heartbeat(t, activeDigest(f.agentID))
	f.tick(t, now)

	// Active turn goes silent past agentSilentWindow.
	silent := activeDigest(f.agentID)
	silent.TurnActive = true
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
	detail := reconcilerAuditDetail(t, f.env, autoRecoverAuditAction, f.agentID)
	if detail["action"] != "cancel" || detail["reason"] != reasonAgentSilent {
		t.Fatalf("agent_silent auto_recover detail = %v", detail)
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
