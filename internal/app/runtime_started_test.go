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
		name     string
		prev     string
		next     string
		explicit bool
		want     runtimeStartAction
	}{
		{"sleeping wakes: restart stamps", sleeping, active, false, runtimeStartStamp},
		{"stopped starts: stamps", stopped, active, false, runtimeStartStamp},
		{"explicit start from unknown stamps", "", active, true, runtimeStartStamp},
		{"duplicate active keeps", active, active, false, runtimeStartKeep},
		{"duplicate active start keeps", active, active, true, runtimeStartKeep},
		{"unknown active after hub restart keeps stored start", "", active, false, runtimeStartKeep},
		{"sleeping clears", active, sleeping, false, runtimeStartClear},
		{"stopped clears", active, stopped, false, runtimeStartClear},
		{"unknown to stopped clears", "", stopped, false, runtimeStartClear},
		{"no state reported keeps", active, "", false, runtimeStartKeep},
	}
	for _, c := range cases {
		if got := decideRuntimeStart(c.prev, c.next, c.explicit); got != c.want {
			t.Errorf("%s: decideRuntimeStart(%q,%q,%v) = %v, want %v", c.name, c.prev, c.next, c.explicit, got, c.want)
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

// ackProcess folds one node.ack for a command of the given frame type.
func ackProcess(env *appEnv, agentID, frame, state string) {
	b := env.app.broker
	b.mu.Lock()
	b.applyAckCommandLocked(agentID, "node_"+agentID, nodewire.Ack{ProcessState: state}, frame)
	b.mu.Unlock()
	b.flushRuntimeStarts()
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
	started := runtimeStartedOf(t, env, id)
	if started == "" {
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

// A status move to starting->stalled must not stamp a start while the process
// is not confirmed up. The status path never stamps, so this holds by design;
// the test pins it through the broker path too.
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
