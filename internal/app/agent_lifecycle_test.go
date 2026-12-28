package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/token"
	"agent-groups/internal/runtime"
)

// TestStopAgentRuntimeFailureKeepsStatusAndReturnsError: a failed runtime Stop
// must not be reported as success or persisted as stopped. Already-stopped /
// not-running runtime errors stay idempotent successes.
func TestStopAgentRuntimeFailureKeepsStatusAndReturnsError(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _, _ := env.createLeader("Stop Failure")
	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("start: %v", err)
	}

	// Structured runtime/node errors are surfaced unchanged.
	env.rt.setStopErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
	if _, err := env.app.StopAgent(ctx, agentID); err == nil {
		t.Fatalf("StopAgent succeeded while runtime stop failed")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline {
		t.Fatalf("StopAgent error = %v, want %s", err, shared.CodeNodeOffline)
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentIdle {
		t.Fatalf("status after failed stop = %q, want idle (unchanged)", ag.Status)
	}

	// Unstructured runtime errors become RUNTIME_UNAVAILABLE and also leave
	// status untouched.
	env.rt.setStopErr(errors.New("stop timed out"))
	if _, err := env.app.StopAgent(ctx, agentID); err == nil {
		t.Fatalf("StopAgent succeeded on raw runtime stop error")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeRuntimeUnavailable {
		t.Fatalf("StopAgent raw error = %v, want %s", err, shared.CodeRuntimeUnavailable)
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentIdle {
		t.Fatalf("status after raw stop failure = %q, want idle (unchanged)", ag.Status)
	}

	// "Already stopped / not running" errors are idempotent: the desired
	// stopped state is already reached.
	for _, stopErr := range []error{
		shared.NewError(shared.CodeAgentNotRunning, "agent is not running"),
		shared.NewError("STOPPED", "agent runtime is stopping"),
	} {
		if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "", nowString()); err != nil {
			t.Fatalf("reset status idle: %v", err)
		}
		env.rt.setStopErr(stopErr)
		got, err := env.app.StopAgent(ctx, agentID)
		if err != nil {
			t.Fatalf("StopAgent(%v): %v, want idempotent success", stopErr, err)
		}
		if got.Status != shared.AgentStopped {
			t.Fatalf("status after idempotent stop = %q, want stopped", got.Status)
		}
	}
}

// TestLifecycleCallersAbortOnStopFailure: callers that must stop before
// continuing (restart, reset-session, manager recovery) abort on a failed Stop
// without writing stopped or spawning; delete still archives best-effort and
// revokes the token.
func TestLifecycleCallersAbortOnStopFailure(t *testing.T) {
	t.Run("restart", func(t *testing.T) {
		env := newAppEnv(t)
		ctx := context.Background()
		agentID, _, _ := env.createLeader("Restart Stop Fail")
		if _, err := env.app.StartAgent(ctx, agentID); err != nil {
			t.Fatalf("start: %v", err)
		}
		if err := env.store.SetAgentSession(ctx, agentID, "sess-keep", nowString()); err != nil {
			t.Fatalf("seed session: %v", err)
		}
		spawns := env.rt.spawnCountFor(agentID)
		env.rt.setStopErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		if _, err := env.app.RestartAgent(ctx, shared.BossMemberID, agentID); err == nil {
			t.Fatalf("RestartAgent succeeded while stop failed")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline {
			t.Fatalf("RestartAgent error = %v, want %s", err, shared.CodeNodeOffline)
		}
		ag := env.agent(agentID)
		if ag.Status != shared.AgentIdle || ag.SessionID != "sess-keep" {
			t.Fatalf("agent after failed restart = status:%q session:%q, want idle/sess-keep", ag.Status, ag.SessionID)
		}
		if got := env.rt.spawnCountFor(agentID); got != spawns {
			t.Fatalf("spawns after failed restart = %d, want %d", got, spawns)
		}
	})

	t.Run("reset_session", func(t *testing.T) {
		env := newAppEnv(t)
		ctx := context.Background()
		agentID, _, _ := env.createLeader("Reset Stop Fail")
		if _, err := env.app.StartAgent(ctx, agentID); err != nil {
			t.Fatalf("start: %v", err)
		}
		if err := env.store.SetAgentSession(ctx, agentID, "sess-keep", nowString()); err != nil {
			t.Fatalf("seed session: %v", err)
		}
		spawns := env.rt.spawnCountFor(agentID)
		env.rt.setStopErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		if _, err := env.app.ResetAgentSession(ctx, shared.BossMemberID, agentID); err == nil {
			t.Fatalf("ResetAgentSession succeeded while stop failed")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline {
			t.Fatalf("ResetAgentSession error = %v, want %s", err, shared.CodeNodeOffline)
		}
		ag := env.agent(agentID)
		if ag.Status != shared.AgentIdle || ag.SessionID != "sess-keep" {
			t.Fatalf("agent after failed reset = status:%q session:%q, want idle/sess-keep", ag.Status, ag.SessionID)
		}
		if got := env.rt.spawnCountFor(agentID); got != spawns {
			t.Fatalf("spawns after failed reset = %d, want %d", got, spawns)
		}
	})

	t.Run("manager_start", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		spawns := f.env.rt.spawnCountFor(f.niumaA)
		f.env.rt.setStopErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr == nil {
			t.Fatalf("worker_start succeeded while stop failed")
		} else if serr.Code != shared.CodeNodeOffline {
			t.Fatalf("worker_start error = %v, want %s", serr, shared.CodeNodeOffline)
		}
		if ag := f.env.agent(f.niumaA); ag.Status != shared.AgentError {
			t.Fatalf("niuma status after failed manager start = %q, want error", ag.Status)
		}
		if got := f.env.rt.spawnCountFor(f.niumaA); got != spawns {
			t.Fatalf("spawns after failed manager start = %d, want %d", got, spawns)
		}
	})

	t.Run("delete_archives_best_effort", func(t *testing.T) {
		env := newAppEnv(t)
		ctx := context.Background()
		agentID, rawToken, _ := env.createLeader("Delete Stop Fail")
		if _, err := env.app.StartAgent(ctx, agentID); err != nil {
			t.Fatalf("start: %v", err)
		}
		env.rt.setStopErr(shared.NewError(shared.CodeNodeOffline, "node offline"))
		ag, err := env.app.DeleteAgent(ctx, shared.BossMemberID, agentID)
		if err != nil {
			t.Fatalf("DeleteAgent with failed stop: %v", err)
		}
		if ag.Status != shared.AgentArchived {
			t.Fatalf("status after delete = %q, want archived", ag.Status)
		}
		_, revoked, found, lerr := env.store.LookupTokenAny(ctx, token.Hash(rawToken))
		if lerr != nil || !found || !revoked {
			t.Fatalf("token after delete: found=%v revoked=%v err=%v, want revoked", found, revoked, lerr)
		}
		if got := env.rt.stopsFor(agentID); got < 1 {
			t.Fatalf("runtime stop not attempted on delete (stops=%d)", got)
		}
	})
}

// TestAutoWakeAgentExclusiveWithExplicitStart: delivery/reconciler implicit
// wake and an explicit StartAgent on the same stalled agent must serialize on
// the per-agent lifecycle lock and issue exactly one hub.agent.start.
func TestAutoWakeAgentExclusiveWithExplicitStart(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-wake-race", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentStalled, "sess-race", nowString()); err != nil {
		t.Fatalf("seed stalled: %v", err)
	}
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateStopped, SessionID: "sess-race"},
	}})
	if ag := env.agent(agentID); ag.Status != shared.AgentStalled {
		t.Fatalf("hello reconcile changed stalled -> %q", ag.Status)
	}

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondStarted := make(chan struct{}, 1)
	var mu sync.Mutex
	var firstOnce sync.Once
	startFrames := 0
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeAgentStart {
			return
		}
		mu.Lock()
		startFrames++
		n := startFrames
		mu.Unlock()
		if n == 1 {
			firstOnce.Do(func() { close(firstStarted) })
			<-releaseFirst
		} else {
			select {
			case secondStarted <- struct{}{}:
			default:
			}
		}
		ack := nodewire.Ack{CommandID: frame.ID, SessionID: "sess-race", RuntimeVersion: "fake-1", ProcessState: nodewire.ProcessStateActive}
		payload, _ := json.Marshal(ack)
		env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}

	wakeDone := make(chan error, 1)
	go func() { wakeDone <- env.app.autoWakeAgent(ctx, agentID, "test_race") }()
	select {
	case <-firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("auto-wake never sent hub.agent.start")
	}

	startDone := make(chan error, 1)
	go func() {
		_, err := env.app.StartAgent(ctx, agentID)
		startDone <- err
	}()

	duplicate := false
	select {
	case <-secondStarted:
		duplicate = true
	case <-time.After(300 * time.Millisecond):
	}
	close(releaseFirst)
	wakeErr := <-wakeDone
	startErr := <-startDone

	mu.Lock()
	frames := startFrames
	mu.Unlock()
	if duplicate || frames != 1 {
		t.Fatalf("auto-wake and explicit start issued %d hub.agent.start frames, want 1", frames)
	}
	if wakeErr != nil {
		t.Fatalf("autoWakeAgent: %v", wakeErr)
	}
	if startErr != nil {
		t.Fatalf("StartAgent: %v", startErr)
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentIdle {
		t.Fatalf("status after serialized wake/start = %q, want idle", ag.Status)
	}
	detail := mustM64Detail(t, env, agentID)
	if detail.Agent.ProcessState != nodewire.ProcessStateActive {
		t.Fatalf("processState after serialized wake/start = %q, want active", detail.Agent.ProcessState)
	}
}

// TestAutoWakeSerializesWithStop: an explicit StopAgent must wait for an
// in-flight implicit wake start ack instead of racing a stop ahead of it.
func TestAutoWakeSerializesWithStop(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-wake-stop", `{"runtimes":[{"id":"fake"}]}`, conn)
	env.app.SetLocalNodeID(node.ID)
	agentID, _ := m64CreateLeader(t, env)
	if err := env.store.UpdateAgentStatus(ctx, agentID, shared.AgentIdle, "sess-stop", nowString()); err != nil {
		t.Fatalf("seed idle: %v", err)
	}
	env.app.HandleNodeHello(node.ID, nodewire.Hello{Protocol: nodewire.ProtocolVersion, Agents: []nodewire.AgentSnapshot{
		{AgentID: agentID, ProcessState: nodewire.ProcessStateSleeping, SessionID: "sess-stop"},
	}})

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	var firstOnce sync.Once
	released := false
	stopBeforeRelease := false
	startFrames, stopFrames := 0, 0
	conn.onSend = func(frame nodewire.Frame) {
		switch frame.Type {
		case nodewire.TypeAgentStart:
			mu.Lock()
			startFrames++
			n := startFrames
			mu.Unlock()
			if n == 1 {
				firstOnce.Do(func() { close(firstStarted) })
				<-releaseFirst
			}
			ack := nodewire.Ack{CommandID: frame.ID, SessionID: "sess-stop", RuntimeVersion: "fake-1", ProcessState: nodewire.ProcessStateActive}
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		case nodewire.TypeAgentStop:
			mu.Lock()
			stopFrames++
			if !released {
				stopBeforeRelease = true
			}
			mu.Unlock()
			ack := nodewire.Ack{CommandID: frame.ID, ProcessState: nodewire.ProcessStateStopped}
			payload, _ := json.Marshal(ack)
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
	}

	wakeDone := make(chan error, 1)
	go func() { wakeDone <- env.app.autoWakeAgent(ctx, agentID, "test_stop_race") }()
	select {
	case <-firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("auto-wake never sent hub.agent.start")
	}

	stopDone := make(chan error, 1)
	go func() {
		_, err := env.app.StopAgent(ctx, agentID)
		stopDone <- err
	}()
	time.Sleep(300 * time.Millisecond)

	mu.Lock()
	released = true
	stopAhead := stopBeforeRelease
	mu.Unlock()
	close(releaseFirst)
	wakeErr := <-wakeDone
	stopErr := <-stopDone

	if stopAhead {
		t.Fatalf("StopAgent sent hub.agent.stop before the in-flight auto-wake start was acknowledged")
	}
	if wakeErr != nil {
		t.Fatalf("autoWakeAgent: %v", wakeErr)
	}
	if stopErr != nil {
		t.Fatalf("StopAgent: %v", stopErr)
	}
	mu.Lock()
	starts, stops := startFrames, stopFrames
	mu.Unlock()
	if starts != 1 || stops != 1 {
		t.Fatalf("frames after wake+stop = starts:%d stops:%d, want 1/1", starts, stops)
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentStopped {
		t.Fatalf("status after wake+stop = %q, want stopped", ag.Status)
	}
}

// TestConcurrentStartAndArchiveLeavesArchived: archive (delete) serializes
// with an in-flight start, archives unconditionally from non-archived states,
// and late runtime events cannot revive the archived row.
func TestConcurrentStartAndArchiveLeavesArchived(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	agentID, _, _ := env.createLeader("Archive Race")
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
		t.Fatalf("StartAgent never reached Spawn")
	}
	archiveDone := make(chan error, 1)
	go func() {
		_, err := env.app.DeleteAgent(ctx, shared.BossMemberID, agentID)
		archiveDone <- err
	}()
	select {
	case err := <-archiveDone:
		close(release)
		<-startDone
		t.Fatalf("DeleteAgent completed while StartAgent still held the lifecycle lock (err=%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	startErr := <-startDone
	archiveErr := <-archiveDone
	if startErr != nil {
		t.Fatalf("StartAgent: %v", startErr)
	}
	if archiveErr != nil {
		t.Fatalf("DeleteAgent: %v", archiveErr)
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentArchived {
		t.Fatalf("status after concurrent start/archive = %q, want archived", ag.Status)
	}
	// A late runtime event must not move the archived row out of its terminal state.
	env.rt.events <- runtime.Event{Type: runtime.EventReady, AgentID: agentID, Status: shared.AgentIdle}
	time.Sleep(120 * time.Millisecond)
	if ag := env.agent(agentID); ag.Status != shared.AgentArchived {
		t.Fatalf("late runtime event changed archived status to %q", ag.Status)
	}
	if _, err := env.app.StartAgent(ctx, agentID); err == nil {
		t.Fatalf("StartAgent on archived agent succeeded")
	}
}
