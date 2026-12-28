package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/runtime"
)

// startRunningAgent creates a leader and drives it into an active turn
// (status=running) so tests can queue a deferred restart.
func startRunningAgent(t *testing.T, env *appEnv, name string) string {
	t.Helper()
	ctx := context.Background()
	agentID, _, _ := env.createLeader(name)
	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start agent %s: %v", agentID, err)
	}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
	waitUntil(t, "agent "+agentID+" running", func() bool {
		return env.agent(agentID).Status == shared.AgentRunning
	})
	return agentID
}

func auditCountFor(t *testing.T, env *appEnv, action, target string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND target = ?`, action, target).Scan(&n); err != nil {
		t.Fatalf("count audit %s/%s: %v", action, target, err)
	}
	return n
}

func latestAudit(t *testing.T, env *appEnv, action, target string) (actor, detail string) {
	t.Helper()
	if err := env.db.QueryRow(
		`SELECT actor_id, detail FROM audit_log WHERE action = ? AND target = ? ORDER BY id DESC LIMIT 1`,
		action, target,
	).Scan(&actor, &detail); err != nil {
		t.Fatalf("latest audit %s/%s: %v", action, target, err)
	}
	return actor, detail
}

func auditDetailMap(t *testing.T, detail string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(detail), &out); err != nil {
		t.Fatalf("decode audit detail %q: %v", detail, err)
	}
	return out
}

// TestDeferredRestartQueuedWhileRunningRunsOnceOnTurnFinished: when=idle on a
// running agent records the pending intent without touching the runtime; the
// queued restart runs exactly once (stop -> start, latest config) when the turn
// finishes, and duplicate when=idle / turn.finished calls are idempotent.
func TestDeferredRestartQueuedWhileRunningRunsOnceOnTurnFinished(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID := startRunningAgent(t, env, "Deferred Leader")
	spawnsBefore := env.rt.spawnCountFor(agentID)
	if spawnsBefore != 1 {
		t.Fatalf("initial spawns = %d, want 1", spawnsBefore)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, agentID, json.RawMessage(`{"model":"model-new"}`)); err != nil {
		t.Fatalf("update config: %v", err)
	}

	detail, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID)
	if err != nil {
		t.Fatalf("RestartAgentWhenIdle: %v", err)
	}
	if detail.Agent.Status != shared.AgentRunning || !detail.Agent.RestartPending {
		t.Fatalf("queued detail = status:%q pending:%v, want running/true", detail.Agent.Status, detail.Agent.RestartPending)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
		t.Fatalf("queued restart spawned runtime: %d -> %d", spawnsBefore, got)
	}
	if got := env.rt.stopsFor(agentID); got != 0 {
		t.Fatalf("queued restart stopped runtime: stops=%d, want 0", got)
	}
	if got := auditCountFor(t, env, "agent.restart_scheduled", agentID); got != 1 {
		t.Fatalf("agent.restart_scheduled audits = %d, want 1", got)
	}
	if actor, _ := latestAudit(t, env, "agent.restart_scheduled", agentID); actor != shared.BossMemberID {
		t.Fatalf("agent.restart_scheduled actor = %q, want boss", actor)
	}

	// Duplicate request while still running: idempotent, no second queue/audit.
	detail, err = env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID)
	if err != nil {
		t.Fatalf("duplicate RestartAgentWhenIdle: %v", err)
	}
	if !detail.Agent.RestartPending || detail.Agent.Status != shared.AgentRunning {
		t.Fatalf("duplicate queued detail = status:%q pending:%v, want running/true", detail.Agent.Status, detail.Agent.RestartPending)
	}
	if got := auditCountFor(t, env, "agent.restart_scheduled", agentID); got != 1 {
		t.Fatalf("agent.restart_scheduled audits after duplicate = %d, want 1", got)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
		t.Fatalf("duplicate queued restart spawned runtime: %d -> %d", spawnsBefore, got)
	}

	// Finish the turn: idle transition triggers the single stop -> start.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
	waitUntil(t, "deferred restart applied", func() bool {
		ag := env.agent(agentID)
		return ag.Status == shared.AgentIdle && !ag.RestartPending &&
			env.rt.spawnCountFor(agentID) == spawnsBefore+1 &&
			auditCountFor(t, env, "agent.restart", agentID) == 1
	})
	if got := env.rt.stopsFor(agentID); got != 1 {
		t.Fatalf("deferred restart stops = %d, want 1", got)
	}
	spec, ok := env.rt.spawnSpecFor(agentID)
	if !ok || spec.Model != "model-new" {
		t.Fatalf("respawned spec = %+v (ok=%v), want model=model-new", spec, ok)
	}
	actor, rawDetail := latestAudit(t, env, "agent.restart", agentID)
	if actor != pendingRestartActor {
		t.Fatalf("deferred agent.restart actor = %q, want %q", actor, pendingRestartActor)
	}
	restartDetail := auditDetailMap(t, rawDetail)
	if restartDetail["trigger"] != "when_idle" || restartDetail["result"] != recoveryResultOK {
		t.Fatalf("deferred agent.restart detail = %v, want trigger=when_idle result=ok", restartDetail)
	}

	// A late duplicate turn.finished must not trigger a second restart.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
	time.Sleep(200 * time.Millisecond)
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore+1 {
		t.Fatalf("duplicate turn.finished respawned runtime: spawns=%d, want %d", got, spawnsBefore+1)
	}
	if got := env.rt.stopsFor(agentID); got != 1 {
		t.Fatalf("duplicate turn.finished stopped runtime: stops=%d, want 1", got)
	}
}

// TestDeferredRestartImmediateWhenIdleStoppedAndArchived: with no turn in
// flight "when idle" means now (stop -> start immediately); archived agents are
// refused with CONFLICT.
func TestDeferredRestartImmediateWhenIdleStoppedAndArchived(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _, _ := env.createLeader("Immediate Leader")
	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := env.rt.spawnCountFor(agentID); got != 1 {
		t.Fatalf("initial spawns = %d, want 1", got)
	}

	detail, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID)
	if err != nil {
		t.Fatalf("RestartAgentWhenIdle (idle): %v", err)
	}
	if detail.Agent.Status != shared.AgentIdle || detail.Agent.RestartPending {
		t.Fatalf("idle when=idle detail = status:%q pending:%v, want idle/false", detail.Agent.Status, detail.Agent.RestartPending)
	}
	if got := env.rt.spawnCountFor(agentID); got != 2 {
		t.Fatalf("idle when=idle spawns = %d, want 2", got)
	}
	if got := env.rt.stopsFor(agentID); got != 1 {
		t.Fatalf("idle when=idle stops = %d, want 1", got)
	}
	if got := auditCountFor(t, env, "agent.restart_scheduled", agentID); got != 0 {
		t.Fatalf("immediate restart queued a scheduled audit: %d", got)
	}
	actor, rawDetail := latestAudit(t, env, "agent.restart", agentID)
	if actor != shared.BossMemberID {
		t.Fatalf("immediate agent.restart actor = %q, want boss", actor)
	}
	if d := auditDetailMap(t, rawDetail); d["trigger"] != "when_idle" || d["result"] != recoveryResultOK {
		t.Fatalf("immediate when=idle audit detail = %v", d)
	}

	// Stopped: nothing is in flight, so when=idle restarts immediately too.
	if _, err := env.app.StopAgent(ctx, agentID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	detail, err = env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID)
	if err != nil {
		t.Fatalf("RestartAgentWhenIdle (stopped): %v", err)
	}
	if detail.Agent.Status != shared.AgentIdle || detail.Agent.RestartPending {
		t.Fatalf("stopped when=idle detail = status:%q pending:%v, want idle/false", detail.Agent.Status, detail.Agent.RestartPending)
	}
	if got := env.rt.spawnCountFor(agentID); got != 3 {
		t.Fatalf("stopped when=idle spawns = %d, want 3", got)
	}

	// Archived: CONFLICT, and no restart.
	if _, err := env.app.DeleteAgent(ctx, shared.BossMemberID, agentID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	spawnsAfterArchive := env.rt.spawnCountFor(agentID)
	if _, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID); err == nil {
		t.Fatalf("RestartAgentWhenIdle (archived) succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeConflict {
		t.Fatalf("archived when=idle error = %v, want CONFLICT", err)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsAfterArchive {
		t.Fatalf("archived when=idle spawned runtime: %d -> %d", spawnsAfterArchive, got)
	}

	if _, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, "missing"); err == nil {
		t.Fatalf("RestartAgentWhenIdle (missing) succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("missing when=idle error = %v, want NOT_FOUND", err)
	}
}

// TestDeferredRestartClearedByExplicitLifecycleActions: manual stop, archive,
// restart and reset_session all consume/clear a queued when-idle intent, and no
// late turn.finished/idle event auto-starts the agent afterwards.
func TestDeferredRestartClearedByExplicitLifecycleActions(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		act  func(env *appEnv, agentID string) error
	}{
		{"stop", func(env *appEnv, agentID string) error {
			_, err := env.app.StopAgent(ctx, agentID)
			return err
		}},
		{"archive", func(env *appEnv, agentID string) error {
			_, err := env.app.DeleteAgent(ctx, shared.BossMemberID, agentID)
			return err
		}},
		{"restart", func(env *appEnv, agentID string) error {
			_, err := env.app.RestartAgent(ctx, shared.BossMemberID, agentID)
			return err
		}},
		{"reset_session", func(env *appEnv, agentID string) error {
			_, err := env.app.ResetAgentSession(ctx, shared.BossMemberID, agentID)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newAppEnv(t)
			agentID := startRunningAgent(t, env, "Cancel "+tc.name)
			if detail, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID); err != nil || !detail.Agent.RestartPending {
				t.Fatalf("queue pending: detail=%+v err=%v", detail.Agent, err)
			}
			if err := tc.act(env, agentID); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if ag := env.agent(agentID); ag.RestartPending {
				t.Fatalf("%s left restartPending=true (status=%q)", tc.name, ag.Status)
			}
			spawnsAfter := env.rt.spawnCountFor(agentID)
			stopsAfter := env.rt.stopsFor(agentID)
			env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
			env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentIdle}
			time.Sleep(200 * time.Millisecond)
			if got := env.rt.spawnCountFor(agentID); got != spawnsAfter {
				t.Fatalf("%s + late events spawned runtime: %d -> %d", tc.name, spawnsAfter, got)
			}
			if got := env.rt.stopsFor(agentID); got != stopsAfter {
				t.Fatalf("%s + late events stopped runtime: %d -> %d", tc.name, stopsAfter, got)
			}
			if ag := env.agent(agentID); ag.RestartPending {
				t.Fatalf("%s + late events revived restartPending", tc.name)
			}
		})
	}
}

// TestDeferredRestartFailureIsConsumedWithoutLoop: a failed deferred restart
// (spawn or stop failure) consumes the intent once, records the existing
// failure surface (audit result=failed, lastError for spawn failure) and does
// not retry on repeated idle/turn.finished events.
func TestDeferredRestartFailureIsConsumedWithoutLoop(t *testing.T) {
	ctx := context.Background()

	t.Run("spawn_failure", func(t *testing.T) {
		env := newAppEnv(t)
		agentID := startRunningAgent(t, env, "Spawn Fail")
		if detail, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID); err != nil || !detail.Agent.RestartPending {
			t.Fatalf("queue pending: detail=%+v err=%v", detail.Agent, err)
		}
		var attempts int32
		env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
			if spec.AgentID == agentID {
				atomic.AddInt32(&attempts, 1)
			}
			return nil
		})
		env.rt.setSpawnErr(agentID, errors.New("spawn exploded"))
		env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
		waitUntil(t, "failed deferred restart recorded", func() bool {
			ag := env.agent(agentID)
			return !ag.RestartPending && ag.Status == shared.AgentError && auditCountFor(t, env, "agent.restart", agentID) == 1
		})
		if got := atomic.LoadInt32(&attempts); got != 1 {
			t.Fatalf("spawn attempts = %d, want 1", got)
		}
		if got := env.rt.stopsFor(agentID); got != 1 {
			t.Fatalf("stops = %d, want 1", got)
		}
		if ag := env.agent(agentID); ag.LastError == "" {
			t.Fatalf("spawn failure left empty lastError")
		}
		actor, rawDetail := latestAudit(t, env, "agent.restart", agentID)
		if actor != pendingRestartActor {
			t.Fatalf("failed agent.restart actor = %q, want %q", actor, pendingRestartActor)
		}
		if d := auditDetailMap(t, rawDetail); d["result"] != recoveryResultFailed || d["trigger"] != "when_idle" {
			t.Fatalf("failed agent.restart detail = %v", d)
		}

		env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentIdle}
		time.Sleep(250 * time.Millisecond)
		if got := atomic.LoadInt32(&attempts); got != 1 {
			t.Fatalf("spawn failure looped: attempts=%d, want 1", got)
		}
		if got := env.rt.stopsFor(agentID); got != 1 {
			t.Fatalf("spawn failure looped stops: %d, want 1", got)
		}
	})

	t.Run("stop_failure", func(t *testing.T) {
		env := newAppEnv(t)
		agentID := startRunningAgent(t, env, "Stop Fail")
		if detail, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID); err != nil || !detail.Agent.RestartPending {
			t.Fatalf("queue pending: detail=%+v err=%v", detail.Agent, err)
		}
		spawnsBefore := env.rt.spawnCountFor(agentID)
		env.rt.setStopErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
		waitUntil(t, "failed deferred stop recorded", func() bool {
			return !env.agent(agentID).RestartPending && auditCountFor(t, env, "agent.restart", agentID) == 1
		})
		if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
			t.Fatalf("stop failure still spawned: %d -> %d", spawnsBefore, got)
		}
		if got := env.rt.stopsFor(agentID); got != 1 {
			t.Fatalf("stops = %d, want 1", got)
		}
		actor, rawDetail := latestAudit(t, env, "agent.restart", agentID)
		if actor != pendingRestartActor {
			t.Fatalf("failed agent.restart actor = %q, want %q", actor, pendingRestartActor)
		}
		if d := auditDetailMap(t, rawDetail); d["result"] != recoveryResultFailed || d["trigger"] != "when_idle" {
			t.Fatalf("failed agent.restart detail = %v", d)
		}

		// Agent stayed idle; repeated idle events must not retry the consumed intent.
		env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
		env.rt.events <- runtime.Event{Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentIdle}
		time.Sleep(250 * time.Millisecond)
		if got := env.rt.stopsFor(agentID); got != 1 {
			t.Fatalf("stop failure looped: stops=%d, want 1", got)
		}
		if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
			t.Fatalf("stop failure looped spawns: %d, want %d", got, spawnsBefore)
		}
	})
}

// restartAppInstance is one Hub process over a shared store (for restart tests).
type restartAppInstance struct {
	app  *App
	rt   *fakeRuntime
	stop func()
}

func newRestartHubStore(t *testing.T) (string, *sqlite.Store) {
	t.Helper()
	dir := t.TempDir()
	if err := config.WriteDefault(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatalf("write default config: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return dir, db.NewStore()
}

func startRestartApp(t *testing.T, dir string, store *sqlite.Store, rt *fakeRuntime) *restartAppInstance {
	t.Helper()
	a := New(Deps{
		Store: store, Runtime: rt, DataDir: dir, Version: "test",
		MCPURL: "http://127.0.0.1:4517/mcp", DeliveryWindow: 20 * time.Millisecond,
		Knowledge: files.NewKnowledgeWriter(dir), Boards: boards.New(dir),
		MCPQPS: 10000,
	})
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
			defer c()
			a.Shutdown(shutdown)
		})
	}
	t.Cleanup(stop)
	return &restartAppInstance{app: a, rt: rt, stop: stop}
}

// TestDeferredRestartRestoredAfterHubRestart: the pending intent lives on the
// agent row, so a new App over the same DB applies it: immediately at startup
// for an already-idle agent, and on the next turn.finished/idle transition for
// an agent that was still running when the previous Hub stopped.
func TestDeferredRestartRestoredAfterHubRestart(t *testing.T) {
	ctx := context.Background()

	t.Run("idle_at_startup", func(t *testing.T) {
		dir, store := newRestartHubStore(t)
		rt1 := newFakeRuntime()
		inst1 := startRestartApp(t, dir, store, rt1)
		res, err := inst1.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "Hub Restart Idle", Runtime: shared.RuntimeDSH, Model: "m-old", Provider: "p",
		})
		if err != nil {
			t.Fatalf("create leader: %v", err)
		}
		agentID := res.Agent.ID
		if _, err := inst1.app.StartAgent(ctx, agentID); err != nil {
			t.Fatalf("start: %v", err)
		}
		rt1.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
		waitUntil(t, "agent running before queue", func() bool {
			ag, found, err := store.GetAgent(ctx, agentID)
			return err == nil && found && ag.Status == shared.AgentRunning
		})
		if _, err := inst1.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID); err != nil {
			t.Fatalf("queue pending: %v", err)
		}
		// Simulate the previous Hub dying after the turn ended (DB already idle
		// with the persisted intent, before the old process triggered it).
		if err := store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("seed idle status: %v", err)
		}
		inst1.stop()

		rt2 := newFakeRuntime()
		_ = startRestartApp(t, dir, store, rt2)
		waitUntil(t, "startup restored pending restart", func() bool {
			ag, found, err := store.GetAgent(ctx, agentID)
			return err == nil && found && ag.Status == shared.AgentIdle && !ag.RestartPending && rt2.spawnCountFor(agentID) == 1
		})
		if got := rt2.stopsFor(agentID); got != 1 {
			t.Fatalf("startup restored restart stops = %d, want 1", got)
		}
	})

	t.Run("running_then_turn_finished", func(t *testing.T) {
		dir, store := newRestartHubStore(t)
		rt1 := newFakeRuntime()
		inst1 := startRestartApp(t, dir, store, rt1)
		res, err := inst1.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "Hub Restart Running", Runtime: shared.RuntimeDSH, Model: "m-old", Provider: "p",
		})
		if err != nil {
			t.Fatalf("create leader: %v", err)
		}
		agentID := res.Agent.ID
		if _, err := inst1.app.StartAgent(ctx, agentID); err != nil {
			t.Fatalf("start: %v", err)
		}
		rt1.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
		waitUntil(t, "agent running before queue", func() bool {
			ag, found, err := store.GetAgent(ctx, agentID)
			return err == nil && found && ag.Status == shared.AgentRunning
		})
		if _, err := inst1.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID); err != nil {
			t.Fatalf("queue pending: %v", err)
		}
		inst1.stop()

		rt2 := newFakeRuntime()
		_ = startRestartApp(t, dir, store, rt2)
		time.Sleep(150 * time.Millisecond)
		ag, found, err := store.GetAgent(ctx, agentID)
		if err != nil || !found {
			t.Fatalf("get agent after restart: found=%v err=%v", found, err)
		}
		if !ag.RestartPending || ag.Status != shared.AgentRunning {
			t.Fatalf("after restart = status:%q pending:%v, want running/pending", ag.Status, ag.RestartPending)
		}
		if got := rt2.spawnCountFor(agentID); got != 0 {
			t.Fatalf("restart triggered a non-idle agent: spawns=%d", got)
		}

		// The next turn.finished makes it idle and applies the persisted intent.
		rt2.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
		waitUntil(t, "restored restart after turn.finished", func() bool {
			ag, found, err := store.GetAgent(ctx, agentID)
			return err == nil && found && ag.Status == shared.AgentIdle && !ag.RestartPending && rt2.spawnCountFor(agentID) == 1
		})
		if got := rt2.stopsFor(agentID); got != 1 {
			t.Fatalf("restored restart stops = %d, want 1", got)
		}
	})
}

// TestDeferredRestartQueuedWhileStartingDoesNotBlock: when=idle during an
// in-flight start records the intent without waiting on the lifecycle lock and
// restarts once that start confirms idle.
func TestDeferredRestartQueuedWhileStartingDoesNotBlock(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _, _ := env.createLeader("Starting Leader")
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
		if spec.AgentID == agentID {
			once.Do(func() { close(entered) })
			<-release
		}
		return nil
	})
	startDone := make(chan error, 1)
	go func() {
		_, err := env.app.StartAgent(ctx, agentID)
		startDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatalf("start never reached runtime Spawn")
	}
	waitUntil(t, "agent starting", func() bool { return env.agent(agentID).Status == shared.AgentStarting })

	type queueResult struct {
		detail shared.AgentDetail
		err    error
	}
	queued := make(chan queueResult, 1)
	go func() {
		d, err := env.app.RestartAgentWhenIdle(ctx, shared.BossMemberID, agentID)
		queued <- queueResult{detail: d, err: err}
	}()
	select {
	case res := <-queued:
		if res.err != nil {
			t.Fatalf("RestartAgentWhenIdle while starting: %v", res.err)
		}
		if res.detail.Agent.Status != shared.AgentStarting || !res.detail.Agent.RestartPending {
			t.Fatalf("queued while starting detail = status:%q pending:%v, want starting/true", res.detail.Agent.Status, res.detail.Agent.RestartPending)
		}
	case <-time.After(1 * time.Second):
		close(release)
		t.Fatalf("RestartAgentWhenIdle blocked on the in-flight start")
	}
	close(release)
	if err := <-startDone; err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	waitUntil(t, "queued restart applied after starting finished", func() bool {
		ag := env.agent(agentID)
		return ag.Status == shared.AgentIdle && !ag.RestartPending && env.rt.spawnCountFor(agentID) == 2 && env.rt.stopsFor(agentID) == 1
	})
}
