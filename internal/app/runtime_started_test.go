package app

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func TestDecideRuntimeStart(t *testing.T) {
	active, sleeping, stopped := nodewire.ProcessStateActive, nodewire.ProcessStateSleeping, nodewire.ProcessStateStopped
	cases := []struct {
		name string
		prev string
		next string
		want runtimeStartAction
	}{
		{"sleeping wakes: stamps", sleeping, active, runtimeStartStamp},
		{"stopped starts: stamps", stopped, active, runtimeStartStamp},
		{"duplicate active keeps", active, active, runtimeStartKeep},
		{"unknown active after hub restart keeps stored start", "", active, runtimeStartKeep},
		{"sleeping clears", active, sleeping, runtimeStartClear},
		{"stopped clears", active, stopped, runtimeStartClear},
		{"unknown to stopped clears", "", stopped, runtimeStartClear},
		{"no state reported keeps", active, "", runtimeStartKeep},
	}
	for _, c := range cases {
		if got := decideRuntimeStart(c.prev, c.next); got != c.want {
			t.Errorf("%s: decideRuntimeStart(%q,%q) = %v, want %v", c.name, c.prev, c.next, got, c.want)
		}
	}
}

// The ack is judged against the state at send time, so a snapshot that already
// reads active does not hide a start.
func TestDecideCommandRuntimeStart(t *testing.T) {
	active, sleeping, stopped := nodewire.ProcessStateActive, nodewire.ProcessStateSleeping, nodewire.ProcessStateStopped
	start, deliver := nodewire.TypeAgentStart, nodewire.TypeAgentDeliver
	cases := []struct {
		name       string
		frame      string
		sent, prev string
		next       string
		want       runtimeStartAction
	}{
		{"start sent unknown, snapshot already active: stamps", start, "", active, active, runtimeStartStamp},
		{"start sent unknown, no snapshot yet: stamps", start, "", "", active, runtimeStartStamp},
		{"start sent stopped: stamps", start, stopped, stopped, active, runtimeStartStamp},
		{"start sent while active: keeps", start, active, active, active, runtimeStartKeep},
		{"start sent while active after restart: keeps", start, active, "", active, runtimeStartKeep},
		{"deliver wakes sleeping process: stamps", deliver, sleeping, active, active, runtimeStartStamp},
		{"deliver to active process: keeps", deliver, active, active, active, runtimeStartKeep},
		{"deliver sent unknown after restart: keeps", deliver, "", "", active, runtimeStartKeep},
		{"start acked sleeping: clears", start, "", "", sleeping, runtimeStartClear},
	}
	for _, c := range cases {
		if got := decideCommandRuntimeStart(c.frame, c.sent, c.prev, c.next); got != c.want {
			t.Errorf("%s: decideCommandRuntimeStart(%s,sent=%q,prev=%q,next=%q) = %v, want %v",
				c.name, c.frame, c.sent, c.prev, c.next, got, c.want)
		}
	}
}

// runtimeStartEnv is a node-execution app: the broker holds the processState
// projection the start rules read.
func runtimeStartEnv(t *testing.T) *appEnv {
	t.Helper()
	env := newAppEnvOpts(t, func(d *Deps) { d.Runtime = nil })
	if !env.app.nodeExecution || env.app.broker == nil {
		t.Fatalf("node mode not enabled")
	}
	return env
}

func runtimeStartedOf(t *testing.T, env *appEnv, agentID string) string {
	t.Helper()
	ag, ok, err := env.store.GetAgent(context.Background(), agentID)
	if err != nil || !ok {
		t.Fatalf("get agent %s: ok=%v err=%v", agentID, ok, err)
	}
	return ag.RuntimeStartedAt
}

// snapshotProcess reports one agent's processState the way a node snapshot does.
// Each agent gets its own node so one snapshot does not replace another's.
func snapshotProcess(env *appEnv, agentID, state string) {
	env.app.broker.applySnapshot("node_"+agentID, []nodewire.AgentSnapshot{{
		AgentID: agentID, Status: shared.AgentIdle, ProcessState: state,
	}})
}

// registerCommand records a pending command the way sendAndWait does, capturing
// the processState at send time. It returns the command id.
func registerCommand(env *appEnv, agentID, cmdID, frame string) string {
	b := env.app.broker
	b.mu.Lock()
	b.pending[cmdID] = nodePending{
		nodeID: "node_" + agentID, agentID: agentID, frameType: frame,
		processStateAtSend: b.snapshotProcessStateLocked("node_"+agentID, agentID),
		ch:                 make(chan nodewire.Ack, 1),
	}
	b.mu.Unlock()
	return cmdID
}

// ackCommand settles a pending command with an ack, as the node's ack handler does.
func ackCommand(env *appEnv, cmdID, state string) {
	b := env.app.broker
	b.mu.Lock()
	p, ok := b.pending[cmdID]
	if ok {
		delete(b.pending, cmdID)
		b.applyAckCommandLocked(p.agentID, p.nodeID, nodewire.Ack{CommandID: cmdID, ProcessState: state}, p.frameType, p.processStateAtSend)
	}
	b.mu.Unlock()
	b.flushRuntimeStarts()
}

// ackProcess settles a command sent just now (its send-time state is the current one).
func ackProcess(env *appEnv, agentID, frame, state string) {
	cmd := registerCommand(env, agentID, "cmd_"+agentID+"_"+frame, frame)
	ackCommand(env, cmd, state)
}

// forgetProjections simulates a Hub restart: the in-memory processState is gone.
func forgetProjections(env *appEnv) {
	b := env.app.broker
	b.mu.Lock()
	b.snapshots = nil
	b.mu.Unlock()
}

func TestRuntimeStartFollowsProcessState(t *testing.T) {
	env := runtimeStartEnv(t)
	ctx := context.Background()
	const id = "ag_rt"
	dashSeedAgent(t, env, shared.Agent{ID: id, Role: shared.RoleNiuma, Name: "RT", Status: shared.AgentIdle, LeaderID: "ld_rt"}, "{}")

	snapshotProcess(env, id, nodewire.ProcessStateStopped)
	if v := runtimeStartedOf(t, env, id); v != "" {
		t.Fatalf("stopped: runtimeStartedAt = %q, want empty", v)
	}

	// An explicit start command that acks active is a start.
	ackProcess(env, id, nodewire.TypeAgentStart, nodewire.ProcessStateActive)
	if runtimeStartedOf(t, env, id) == "" {
		t.Fatalf("explicit start ack: runtimeStartedAt empty, want stamped")
	}

	// Going to sleep (the node stops an idle process) clears the start; the
	// status row stays idle, which is exactly why status alone cannot tell.
	snapshotProcess(env, id, nodewire.ProcessStateSleeping)
	if v := runtimeStartedOf(t, env, id); v != "" {
		t.Fatalf("sleeping: runtimeStartedAt = %q, want cleared", v)
	}

	// Waking through a delivery re-times the start from the wake.
	ackProcess(env, id, nodewire.TypeAgentDeliver, nodewire.ProcessStateActive)
	woke := runtimeStartedOf(t, env, id)
	if woke == "" {
		t.Fatalf("wake after sleep: runtimeStartedAt empty, want a new start")
	}

	// A repeated active report is not a new start.
	snapshotProcess(env, id, nodewire.ProcessStateActive)
	if v := runtimeStartedOf(t, env, id); v != woke {
		t.Fatalf("duplicate active changed runtimeStartedAt: %q -> %q", woke, v)
	}

	// Hub restart: the projection is gone and the stored start survives an
	// active report; the Hub does not stamp a fresh start.
	forgetProjections(env)
	snapshotProcess(env, id, nodewire.ProcessStateActive)
	if v := runtimeStartedOf(t, env, id); v != woke {
		t.Fatalf("hub restart with stored start: runtimeStartedAt = %q, want kept %q", v, woke)
	}

	// Hub restart with no stored start: an active report leaves it empty.
	if err := env.store.ClearAgentRuntimeStartedAt(ctx, id); err != nil {
		t.Fatalf("clear: %v", err)
	}
	forgetProjections(env)
	snapshotProcess(env, id, nodewire.ProcessStateActive)
	if v := runtimeStartedOf(t, env, id); v != "" {
		t.Fatalf("hub restart without stored start: runtimeStartedAt = %q, want empty", v)
	}
}

// A new agent's first start: the node sends the snapshot before the start ack,
// so the snapshot reads active while the Hub has no earlier state. The start
// must still be recorded when the ack lands.
func TestRuntimeStartRecordedWhenSnapshotArrivesBeforeStartAck(t *testing.T) {
	env := runtimeStartEnv(t)
	const id = "ag_first"
	dashSeedAgent(t, env, shared.Agent{ID: id, Role: shared.RoleNiuma, Name: "First", Status: shared.AgentStarting, LeaderID: "ld_rt"}, "{}")

	// The Hub sends start: nothing is known about the process yet.
	cmd := registerCommand(env, id, "cmd_first_start", nodewire.TypeAgentStart)
	// The node's snapshot reports active before the ack: unknown -> active keeps.
	snapshotProcess(env, id, nodewire.ProcessStateActive)
	if v := runtimeStartedOf(t, env, id); v != "" {
		t.Fatalf("snapshot before ack: runtimeStartedAt = %q, want empty until the ack", v)
	}
	// The ack lands; the send-time state was unknown, so this is the start.
	ackCommand(env, cmd, nodewire.ProcessStateActive)
	if v := runtimeStartedOf(t, env, id); v == "" {
		t.Fatalf("start ack after an early snapshot: runtimeStartedAt empty, want stamped")
	}
}

// Sending start to an agent that is already active does not move its start.
func TestRuntimeStartDuplicateStartKeepsStart(t *testing.T) {
	env := runtimeStartEnv(t)
	ctx := context.Background()
	const id = "ag_dup"
	dashSeedAgent(t, env, shared.Agent{ID: id, Role: shared.RoleNiuma, Name: "Dup", Status: shared.AgentIdle, LeaderID: "ld_rt"}, "{}")
	snapshotProcess(env, id, nodewire.ProcessStateStopped)
	ackProcess(env, id, nodewire.TypeAgentStart, nodewire.ProcessStateActive)
	const original = "2026-12-31T10:00:00Z"
	if err := env.store.SetAgentRuntimeStartedAt(ctx, id, original); err != nil {
		t.Fatalf("set start: %v", err)
	}

	// Start again while the process is active: send-time state is active.
	cmd := registerCommand(env, id, "cmd_dup_start", nodewire.TypeAgentStart)
	snapshotProcess(env, id, nodewire.ProcessStateActive)
	ackCommand(env, cmd, nodewire.ProcessStateActive)
	if v := runtimeStartedOf(t, env, id); v != original {
		t.Fatalf("duplicate start moved runtimeStartedAt: %q, want %q", v, original)
	}
}

// A status move to starting->stalled must not stamp a start while the process
// is not confirmed up. The status path never stamps, so this holds by design;
// the test pins it through the store path too.
func TestRuntimeStartNotStampedByStalledStatus(t *testing.T) {
	env := runtimeStartEnv(t)
	ctx := context.Background()
	const id = "ag_stall"
	dashSeedAgent(t, env, shared.Agent{ID: id, Role: shared.RoleNiuma, Name: "Stall", Status: shared.AgentStarting, LeaderID: "ld_rt"}, "{}")
	if moved, err := env.store.UpdateAgentStatusFrom(ctx, id, shared.AgentStalled, "", "2026-12-31T10:00:00Z", []string{shared.AgentStarting}); err != nil || !moved {
		t.Fatalf("starting->stalled: moved=%v err=%v", moved, err)
	}
	if v := runtimeStartedOf(t, env, id); v != "" {
		t.Fatalf("starting->stalled stamped runtimeStartedAt = %q, want empty", v)
	}
}

func TestDashboardLeaderProcessState(t *testing.T) {
	env := runtimeStartEnv(t)
	ctx := context.Background()
	dashSeedAgent(t, env, shared.Agent{ID: "ld_up", Role: shared.RoleLeader, Name: "Up", Status: shared.AgentIdle}, "{}")
	dashSeedAgent(t, env, shared.Agent{ID: "ld_unknown", Role: shared.RoleLeader, Name: "Unknown", Status: shared.AgentIdle}, "{}")
	snapshotProcess(env, "ld_up", nodewire.ProcessStateSleeping)

	got, err := env.app.DashboardLeaders(ctx, "")
	if err != nil {
		t.Fatalf("DashboardLeaders: %v", err)
	}
	byID := map[string]shared.DashboardLeader{}
	for _, l := range got.Leaders {
		byID[l.ID] = l
	}
	if byID["ld_up"].ProcessState != nodewire.ProcessStateSleeping {
		t.Fatalf("ld_up processState = %q, want sleeping", byID["ld_up"].ProcessState)
	}
	if byID["ld_unknown"].ProcessState != "" {
		t.Fatalf("ld_unknown processState = %q, want empty (unknown)", byID["ld_unknown"].ProcessState)
	}
}
