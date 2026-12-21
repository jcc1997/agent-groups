package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

type healthFixture struct {
	env     *appEnv
	node    shared.Node
	conn    *fakeNodeConn
	agentID string
	ctx     context.Context
}

func newHealthFixture(t *testing.T, status string) *healthFixture {
	t.Helper()
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "health-node", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	ctx := context.Background()
	res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Health Leader", Runtime: shared.RuntimeFake, NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	agentID := res.Agent.ID
	if status != "" {
		if err := env.store.UpdateAgentStatus(ctx, agentID, status, "", healthNowString()); err != nil {
			t.Fatalf("set agent status %s: %v", status, err)
		}
	}
	env.app.RecordNodeConnected(node.ID, "epoch-health")
	return &healthFixture{env: env, node: node, conn: conn, agentID: agentID, ctx: ctx}
}

func healthNowString() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (f *healthFixture) agent(t *testing.T) shared.Agent {
	t.Helper()
	ag, found, err := f.env.store.GetAgent(f.ctx, f.agentID)
	if err != nil || !found {
		t.Fatalf("get agent %s: found=%v err=%v", f.agentID, found, err)
	}
	return ag
}

func (f *healthFixture) digest(t *testing.T, agents ...nodewire.AgentDigest) {
	t.Helper()
	f.env.app.RecordNodeHeartbeat(f.node.ID, nodewire.Heartbeat{
		Seq: 1, Epoch: "epoch-health", SentAt: healthNowString(), Agents: agents,
	})
}

func (f *healthFixture) health(t *testing.T, now time.Time) *shared.ChannelHealth {
	t.Helper()
	return f.env.app.ChannelHealthForAgent(f.agent(t), now)
}

func activeDigest(agentID string) nodewire.AgentDigest {
	return nodewire.AgentDigest{
		AgentID: agentID, ProcessState: nodewire.ProcessStateActive,
		SessionID: "sess-health", EventSeq: 3, LastAppliedSeq: 2,
	}
}

func requireHealth(t *testing.T, h *shared.ChannelHealth, inbound, outbound, overall, reason string) {
	t.Helper()
	if h == nil {
		t.Fatalf("health = nil, want inbound=%s outbound=%s overall=%s reason=%s", inbound, outbound, overall, reason)
	}
	if h.Inbound != inbound || h.Outbound != outbound || h.Overall != overall || h.Reason != reason {
		t.Fatalf("health = %+v, want inbound=%s outbound=%s overall=%s reason=%s", *h, inbound, outbound, overall, reason)
	}
}

func TestChannelHealthNormalAndEvidenceTimestamps(t *testing.T) {
	f := newHealthFixture(t, shared.AgentRunning)
	f.digest(t, activeDigest(f.agentID))
	now := time.Now().UTC()

	h := f.health(t, now)
	requireHealth(t, h, "ok", "ok", "normal", "")
	if h.Since != "" {
		t.Fatalf("normal health Since = %q, want empty", h.Since)
	}
	if h.LastInboundAt == "" || h.LastOutboundAt == "" {
		t.Fatalf("normal health missing evidence timestamps: %+v", *h)
	}
	in, err := time.Parse(time.RFC3339Nano, h.LastInboundAt)
	if err != nil || now.Sub(in) > time.Minute {
		t.Fatalf("LastInboundAt = %q err=%v", h.LastInboundAt, err)
	}
	beforePong, _ := time.Parse(time.RFC3339Nano, h.LastOutboundAt)

	// A recorded pong becomes the latest outbound evidence.
	time.Sleep(2 * time.Millisecond)
	f.env.app.RecordNodePong(f.node.ID, nodewire.NodePong{Seq: 1, EchoSeq: 1, SentAt: healthNowString()})
	h2 := f.health(t, time.Now().UTC())
	requireHealth(t, h2, "ok", "ok", "normal", "")
	afterPong, err := time.Parse(time.RFC3339Nano, h2.LastOutboundAt)
	if err != nil || !afterPong.After(beforePong) {
		t.Fatalf("LastOutboundAt did not advance after pong: %q -> %q", h.LastOutboundAt, h2.LastOutboundAt)
	}
}

func TestChannelHealthNodeDownAndHeartbeatStale(t *testing.T) {
	t.Run("disconnected", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentRunning)
		f.digest(t, activeDigest(f.agentID))
		f.env.app.UnregisterNodeConnection(f.node.ID, f.conn)
		h := f.health(t, time.Now().UTC())
		requireHealth(t, h, "down", "down", "both_down", "node_offline")
		if h.Since == "" {
			t.Fatalf("abnormal health Since is empty: %+v", *h)
		}
	})
	t.Run("heartbeat stale", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentRunning)
		f.digest(t, activeDigest(f.agentID))
		h := f.health(t, time.Now().UTC().Add(nodeHeartbeatStale+time.Minute))
		requireHealth(t, h, "down", "down", "both_down", "node_heartbeat_stale")
	})
	t.Run("fresh hello before first heartbeat is not stale", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentIdle)
		h := f.health(t, time.Now().UTC())
		// No digest yet on a new connection → legacy/unknown, never stale.
		requireHealth(t, h, "unknown", "unknown", "unknown", "legacy_node_no_digest")
	})
}

func TestChannelHealthLegacyNodeNoDigest(t *testing.T) {
	f := newHealthFixture(t, shared.AgentRunning)
	// Old-style heartbeat {seq} — no Agents digest recorded.
	f.env.app.RecordNodeHeartbeat(f.node.ID, nodewire.Heartbeat{Seq: 5})
	h := f.health(t, time.Now().UTC())
	requireHealth(t, h, "unknown", "unknown", "unknown", "legacy_node_no_digest")
	if h.Since != "" {
		t.Fatalf("legacy unknown health has abnormal Since=%q", h.Since)
	}
	if h.LastInboundAt == "" {
		t.Fatalf("legacy health missing LastInboundAt from heartbeat: %+v", *h)
	}
}

func TestChannelHealthInboundMissingProcessAndSilent(t *testing.T) {
	t.Run("running digest missing process is inbound_down", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentRunning)
		// HasDigest true, but the digest only carries another agent.
		f.digest(t, nodewire.AgentDigest{AgentID: "other-agent", ProcessState: nodewire.ProcessStateActive})
		h := f.health(t, time.Now().UTC())
		if h == nil || h.Inbound != "down" || h.Reason != "process_missing" || h.Overall != "inbound_down" {
			t.Fatalf("missing-process health = %+v, want inbound=down reason=process_missing overall=inbound_down", h)
		}
		if h.Since == "" {
			t.Fatalf("inbound_down Since is empty")
		}
		// Projection active proves outbound still ok; overall stays inbound_down.
		f.env.app.broker.applySnapshot(f.node.ID, []nodewire.AgentSnapshot{{
			AgentID: f.agentID, Status: shared.AgentRunning, ProcessState: nodewire.ProcessStateActive,
		}})
		h = f.health(t, time.Now().UTC())
		requireHealth(t, h, "down", "ok", "inbound_down", "process_missing")
	})
	t.Run("idle digest missing process is no_digest_entry", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentIdle)
		f.digest(t, nodewire.AgentDigest{AgentID: "other-agent", ProcessState: nodewire.ProcessStateActive})
		h := f.health(t, time.Now().UTC())
		if h == nil || h.Inbound != "down" || h.Reason != "no_digest_entry" || h.Overall != "inbound_down" {
			t.Fatalf("missing-entry health = %+v, want inbound=down reason=no_digest_entry overall=inbound_down", h)
		}
	})
	t.Run("active turn silent is inbound_down", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentRunning)
		now := time.Now().UTC()
		d := activeDigest(f.agentID)
		d.TurnActive = true
		d.LastEventAt = now.Add(-agentSilentWindow - time.Minute).Format(time.RFC3339Nano)
		f.digest(t, d)
		h := f.health(t, now)
		requireHealth(t, h, "down", "ok", "inbound_down", "agent_silent")

		// Recent activity clears agent_silent.
		d.LastEventAt = now.Add(-time.Minute).Format(time.RFC3339Nano)
		f.digest(t, d)
		h = f.health(t, now)
		requireHealth(t, h, "ok", "ok", "normal", "")
	})
}

func TestChannelHealthQueueFullSleepingStopped(t *testing.T) {
	t.Run("queue full is degraded", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentRunning)
		d := activeDigest(f.agentID)
		d.QueueDepth = 20
		d.QueueFull = true
		f.digest(t, d)
		h := f.health(t, time.Now().UTC())
		requireHealth(t, h, "ok", "degraded", "degraded", "queue_full")
	})
	t.Run("sleeping wakeable is normal", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentIdle)
		d := activeDigest(f.agentID)
		d.ProcessState = nodewire.ProcessStateSleeping
		f.digest(t, d)
		h := f.health(t, time.Now().UTC())
		requireHealth(t, h, "ok", "ok", "normal", "")
	})
	t.Run("stopped while wakeable is degraded wake_required", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentRunning)
		d := activeDigest(f.agentID)
		d.ProcessState = nodewire.ProcessStateStopped
		f.digest(t, d)
		h := f.health(t, time.Now().UTC())
		requireHealth(t, h, "ok", "degraded", "degraded", "wake_required")
	})
	t.Run("stopped while expected error is outbound_down", func(t *testing.T) {
		f := newHealthFixture(t, shared.AgentError)
		d := activeDigest(f.agentID)
		d.ProcessState = nodewire.ProcessStateStopped
		f.digest(t, d)
		h := f.health(t, time.Now().UTC())
		requireHealth(t, h, "ok", "down", "outbound_down", "process_stopped")
	})
}

func TestChannelHealthTerminalAgentsReturnNil(t *testing.T) {
	for _, status := range []string{shared.AgentStopped, shared.AgentArchived, shared.AgentCreated} {
		t.Run(status, func(t *testing.T) {
			f := newHealthFixture(t, status)
			f.digest(t, activeDigest(f.agentID))
			if h := f.health(t, time.Now().UTC()); h != nil {
				t.Fatalf("%s agent health = %+v, want nil (no false fault)", status, *h)
			}
		})
	}
}

func TestChannelHealthSinceTracksAbnormalTransitions(t *testing.T) {
	f := newHealthFixture(t, shared.AgentIdle)
	f.digest(t, activeDigest(f.agentID))
	t0 := time.Now().UTC()
	if h := f.health(t, t0); h.Overall != "normal" || h.Since != "" {
		t.Fatalf("normal health = %+v", *h)
	}
	stopped := activeDigest(f.agentID)
	stopped.ProcessState = nodewire.ProcessStateStopped
	f.digest(t, stopped)
	h1 := f.health(t, t0)
	if h1.Overall != "degraded" || h1.Since == "" {
		t.Fatalf("degraded health = %+v, want non-empty Since", *h1)
	}
	since1 := h1.Since
	// Same abnormal state later (still within the heartbeat freshness window)
	// keeps the original Since.
	h2 := f.health(t, t0.Add(10*time.Second))
	if h2.Overall != "degraded" || h2.Since != since1 {
		t.Fatalf("Since changed while still degraded: %q -> %q (%+v)", since1, h2.Since, *h2)
	}
	// Back to normal clears Since, next entry starts a new Since.
	f.digest(t, activeDigest(f.agentID))
	if h := f.health(t, t0.Add(20*time.Second)); h.Overall != "normal" || h.Since != "" {
		t.Fatalf("recovered health = %+v", *h)
	}
	f.digest(t, stopped)
	h3 := f.health(t, t0.Add(30*time.Second))
	if h3.Overall != "degraded" || h3.Since == "" || h3.Since == since1 {
		t.Fatalf("new abnormal Since = %q, want fresh after recovery (old %q)", h3.Since, since1)
	}
}

func TestChannelHealthDecorateAgentJSON(t *testing.T) {
	f := newHealthFixture(t, shared.AgentRunning)
	f.digest(t, activeDigest(f.agentID))

	detail, err := f.env.app.GetAgentDetail(f.ctx, f.agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	requireHealth(t, detail.Agent.Health, "ok", "ok", "normal", "")
	raw, err := json.Marshal(detail.Agent)
	if err != nil {
		t.Fatalf("marshal agent: %v", err)
	}
	for _, want := range []string{`"health":{`, `"inbound":"ok"`, `"outbound":"ok"`, `"overall":"normal"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("decorated agent JSON missing %s: %s", want, raw)
		}
	}

	list, err := f.env.app.ListAgentsFiltered(f.ctx, "", "")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListAgentsFiltered = %d err=%v", len(list), err)
	}
	requireHealth(t, list[0].Health, "ok", "ok", "normal", "")
}

func TestChannelHealthReadOnlyNoSideEffects(t *testing.T) {
	f := newHealthFixture(t, shared.AgentIdle)
	f.digest(t, activeDigest(f.agentID))
	beforeAgent := f.agent(t)
	beforeEvidence := f.env.app.NodeEvidence(f.node.ID)
	beforeDetail, err := f.env.app.GetAgentDetail(f.ctx, f.agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail: %v", err)
	}
	var auditBefore int
	if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditBefore); err != nil {
		t.Fatalf("audit count: %v", err)
	}

	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		requireHealth(t, f.health(t, now), "ok", "ok", "normal", "")
	}

	afterAgent := f.agent(t)
	if afterAgent.Status != beforeAgent.Status || afterAgent.UpdatedAt != beforeAgent.UpdatedAt ||
		afterAgent.SessionID != beforeAgent.SessionID || afterAgent.NodeID != beforeAgent.NodeID {
		t.Fatalf("health projection mutated DB agent: before=%+v after=%+v", beforeAgent, afterAgent)
	}
	afterEvidence := f.env.app.NodeEvidence(f.node.ID)
	if !afterEvidence.Connected || afterEvidence.Epoch != beforeEvidence.Epoch ||
		!afterEvidence.LastHeartbeatAt.Equal(beforeEvidence.LastHeartbeatAt) ||
		!afterEvidence.LastDigestAt.Equal(beforeEvidence.LastDigestAt) {
		t.Fatalf("health projection mutated node evidence: before=%+v after=%+v", beforeEvidence, afterEvidence)
	}
	var auditAfter int
	if err := f.env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditAfter); err != nil {
		t.Fatalf("audit count: %v", err)
	}
	if auditAfter != auditBefore {
		t.Fatalf("health projection wrote audit rows: %d -> %d", auditBefore, auditAfter)
	}
	afterDetail, err := f.env.app.GetAgentDetail(f.ctx, f.agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail after: %v", err)
	}
	if afterDetail.Agent.Status != beforeDetail.Agent.Status ||
		afterDetail.Agent.ProcessState != beforeDetail.Agent.ProcessState ||
		afterDetail.Agent.SessionState != beforeDetail.Agent.SessionState ||
		afterDetail.Agent.UpdatedAt != beforeDetail.Agent.UpdatedAt {
		t.Fatalf("health projection mutated detail projections: before=%+v after=%+v", beforeDetail.Agent, afterDetail.Agent)
	}

	// Terminal agent rejected from health (nil) leaves the abnormal clock clean.
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.agentID, shared.AgentStopped, "", healthNowString()); err != nil {
		t.Fatalf("stop agent: %v", err)
	}
	if h := f.health(t, now); h != nil {
		t.Fatalf("stopped agent health = %+v, want nil", *h)
	}
}
