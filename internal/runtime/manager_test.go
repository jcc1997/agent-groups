package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapterproto"
)

// testBin holds helper binaries built once by TestMain: the fake DSH Host
// (socket control plane) and the fake vendor CLIs driven in-process by the
// codex/claude/pi drivers. They live outside the product code so `go test`
// exercises the real process/socket/guard paths without model calls.
var (
	testBinDir      string
	fakeDSHBin      string
	fakeCodexBin    string
	fakeClaudeBin   string
	fakePiBin       string
	fakeOpencodeBin string
	nodePath        string
	fakePluginMJS   string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ag-rt-bin-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create test bin dir: %v\n", err)
		os.Exit(1)
	}
	fakeDSHBin = filepath.Join(dir, "fakedsh")
	fakeCodexBin = filepath.Join(dir, "fakecodex")
	fakeClaudeBin = filepath.Join(dir, "fakeclaude")
	fakePiBin = filepath.Join(dir, "fakepi")
	fakeOpencodeBin = filepath.Join(dir, "fakeopencode")
	build := func(out, pkg string) {
		cmd := exec.Command("go", "build", "-o", out, pkg)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "build %s: %v\n", pkg, err)
			_ = os.RemoveAll(dir)
			os.Exit(1)
		}
	}
	build(fakeDSHBin, "./testdata/fakedsh")
	build(fakeCodexBin, "./adapters/codex/testdata/fakecodex")
	build(fakeClaudeBin, "./adapters/claude/testdata/fakeclaude")
	build(fakePiBin, "./adapters/pi/testdata/fakepi")
	build(fakeOpencodeBin, "./adapters/opencode/testdata/fakeopencode")
	nodePath, _ = exec.LookPath("node")
	if wd, err := os.Getwd(); err == nil {
		fakePluginMJS = filepath.Join(wd, "testdata", "fake-plugin.mjs")
	}
	testBinDir = dir

	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

// installFakeCLI copies a fake vendor CLI into a temp dir under the expected
// name and prepends it to PATH for the test. The in-process driver resolves the
// vendor binary at Run time via PATH.
func installFakeCLI(t *testing.T, bin, name string) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, name)
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatalf("read fake cli %s: %v", bin, err)
	}
	if err := os.WriteFile(target, data, 0o700); err != nil {
		t.Fatalf("install fake cli %s: %v", name, err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// readPidFile reads an integer pid file (0 when absent/unparsable).
func readPidFile(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var pid int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err != nil {
		return 0
	}
	return pid
}

// newTestManager creates a manager in a short temp data dir (unix socket paths
// must stay under ~100 bytes) and closes it on cleanup.
func newTestManager(t *testing.T, mutate func(*ManagerDeps)) *Manager {
	t.Helper()
	dir, err := os.MkdirTemp("", "agrt-")
	if err != nil {
		t.Fatalf("temp data dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	deps := ManagerDeps{
		DataDir:        dir,
		Version:        "test",
		Logger:         testLogger(),
		DSHBin:         fakeDSHBin,
		SkipDSHInstall: true,
		ReadyTimeout:   5 * time.Second,
		PrepareTimeout: 2 * time.Second,
		StopTimeout:    2 * time.Second,
		RequestTimeout: 2 * time.Second,
		RestartMax:     2,
		RestartBackoff: 10 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&deps)
	}
	m := NewManager(deps)
	if m.Err() != nil {
		t.Fatalf("NewManager: %v (%v)", m.Err(), m.Err())
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// eventSink drains the manager event channel into a slice for assertions.
type eventSink struct {
	mu     sync.Mutex
	events []Event
	notify chan struct{}
}

func newEventSink(m *Manager) *eventSink {
	s := &eventSink{notify: make(chan struct{}, 1)}
	go func() {
		for ev := range m.Events() {
			s.mu.Lock()
			s.events = append(s.events, ev)
			s.mu.Unlock()
			select {
			case s.notify <- struct{}{}:
			default:
			}
		}
	}()
	return s
}

func (s *eventSink) all() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Event, len(s.events))
	copy(out, s.events)
	return out
}

// waitFor polls until pred matches one of the collected events.
func (s *eventSink) waitFor(t *testing.T, timeout time.Duration, pred func(Event) bool) Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, ev := range s.all() {
			if pred(ev) {
				return ev
			}
		}
		select {
		case <-s.notify:
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatalf("event not observed within %s; collected: %s", timeout, describeEvents(s.all()))
	return Event{}
}

func (s *eventSink) has(pred func(Event) bool) bool {
	for _, ev := range s.all() {
		if pred(ev) {
			return true
		}
	}
	return false
}

// waitForSince polls until pred matches one of the events collected at or
// after index since (see indexAfter). It keeps a "ready after restarting"
// assertion from matching an earlier ready.
func (s *eventSink) waitForSince(t *testing.T, since int, timeout time.Duration, pred func(Event) bool) Event {
	t.Helper()
	if since < 0 {
		since = 0
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		events := s.all()
		for i := since; i < len(events); i++ {
			if pred(events[i]) {
				return events[i]
			}
		}
		select {
		case <-s.notify:
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatalf("event not observed within %s after index %d; collected: %s", timeout, since, describeEvents(s.all()))
	return Event{}
}

// indexAfter returns the index right after the first collected event matching
// pred, so a later waitForSince only sees events that follow it. The sink is
// append-only, so a returned index stays valid. Returns 0 when nothing matches.
func (s *eventSink) indexAfter(pred func(Event) bool) int {
	for i, ev := range s.all() {
		if pred(ev) {
			return i + 1
		}
	}
	return 0
}

// isAgentReadySignal matches both ready signals the supervisor emits for one
// agent: the first-ready EventReady and the restart/reconnect EventStatus
// status=ready (see handleReady). readyOnce only marks the FIRST ready as
// EventReady, so when the first spawn crashes before ever reporting ready the
// post-restart ready IS that first-ready EventReady (#150). A wait for "ready
// after a restart" must accept either type.
func isAgentReadySignal(ev Event, agentID string) bool {
	return ev.AgentID == agentID && ev.Status == "ready" &&
		(ev.Type == EventReady || ev.Type == EventStatus)
}

func describeEvents(events []Event) string {
	var b strings.Builder
	for _, ev := range events {
		fmt.Fprintf(&b, "[%s agent=%s status=%s err=%s] ", ev.Type, ev.AgentID, ev.Status, ev.Error)
	}
	return b.String()
}

func specFor(runtimeName, agentID string) AgentSpec {
	return AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:        agentID,
			Runtime:        runtimeName,
			Model:          "test-model",
			Provider:       "opencode-go",
			PermissionMode: "workspace-write",
		},
		Env: map[string]string{"AG_AGENT_TOKEN": "aga_testtoken_" + agentID},
	}
}

func eventually(t *testing.T, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pred() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func pidFromFile(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read pid file: %v", err)
	}
	var pid int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err != nil {
		t.Fatalf("parse pid file: %v", err)
	}
	return pid
}

// ---------------------------------------------------------------------------
// fake runtime
// ---------------------------------------------------------------------------

func TestFakeRuntimeLifecycle(t *testing.T) {
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("fake", "ag-fake1")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-fake1" })
	if got := m.SessionID("ag-fake1"); got != "fake-ag-fake1" {
		t.Fatalf("SessionID = %q, want fake-ag-fake1", got)
	}
	state, err := m.State("ag-fake1")
	if err != nil || state != StateIdle {
		t.Fatalf("State = %q, %v; want idle", state, err)
	}

	applied, err := m.Send(ctx, "ag-fake1", "hello boss", ModeFollowup)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q, want followup", applied)
	}
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventTurnStarted && ev.AgentID == "ag-fake1" })
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventTurnFinished && ev.AgentID == "ag-fake1" })

	if err := m.Cancel(ctx, "ag-fake1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := m.Stop(ctx, "ag-fake1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	state, _ = m.State("ag-fake1")
	if state != StateStopped {
		t.Fatalf("state after stop = %q, want stopped", state)
	}
	// Stopping twice is a no-op.
	if err := m.Stop(ctx, "ag-fake1"); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

// ---------------------------------------------------------------------------
// DSH control plane against the fake Host
// ---------------------------------------------------------------------------

func TestDSHProtocolSpawnSendCancelStop(t *testing.T) {
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("dsh", "ag-dsh1")
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	ready := sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-dsh1" })
	if ready.AgentID != "ag-dsh1" {
		t.Fatalf("ready agent = %q", ready.AgentID)
	}
	if got := m.SessionID("ag-dsh1"); got != "dsh-sess-ag-dsh1" {
		t.Fatalf("SessionID = %q, want dsh-sess-ag-dsh1", got)
	}
	// host.pid must be recorded so orphan cleanup can find it.
	if _, err := os.Stat(filepath.Join(m.deps.DataDir, "agents", "ag-dsh1", "host.pid")); err != nil {
		t.Fatalf("host.pid missing: %v", err)
	}

	applied, err := m.Send(ctx, "ag-dsh1", "first task", ModeFollowup)
	if err != nil {
		t.Fatalf("Send followup: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q, want followup", applied)
	}
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventTurnStarted && ev.AgentID == "ag-dsh1" })
	sink.waitFor(t, 2*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-dsh1" && ev.Status == "completed"
	})

	// Idle steer is explicitly degraded by the plugin to followup.
	applied, err = m.Send(ctx, "ag-dsh1", "steer while idle", ModeSteer)
	if err != nil {
		t.Fatalf("Send steer: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("idle steer applied = %q, want followup (explicit degrade)", applied)
	}

	if err := m.Cancel(ctx, "ag-dsh1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := m.Stop(ctx, "ag-dsh1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.deps.DataDir, "agents", "ag-dsh1", "host.pid")); !os.IsNotExist(err) {
		t.Fatalf("host.pid should be removed after stop, err=%v", err)
	}
	// The Host process must be gone.
	eventually(t, 2*time.Second, func() bool {
		state, _ := m.State("ag-dsh1")
		return state == StateStopped
	})
}

func TestDSHResumeSessionID(t *testing.T) {
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	spec := specFor("dsh", "ag-resume")
	spec.SessionID = "sess-from-db"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if got := m.SessionID("ag-resume"); got != "sess-from-db" {
		t.Fatalf("SessionID = %q, want sess-from-db", got)
	}
	if err := m.Stop(ctx, "ag-resume"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestDSHReadyTimeout(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.ReadyTimeout = 400 * time.Millisecond
		deps.RestartMax = 0
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	spec := specFor("dsh", "ag-noc")
	spec.Env["FAKE_DSH_NO_CONNECT"] = "1"
	err := m.Spawn(ctx, spec)
	if err == nil {
		t.Fatalf("Spawn should have failed with ready timeout")
	}
	if !IsCode(err, CodeReadyTimeout) {
		t.Fatalf("error code = %q (%v), want READY_TIMEOUT", CodeOf(err), err)
	}
	if _, stateErr := m.State("ag-noc"); stateErr == nil {
		// supervisor exists; it must not be running anymore
		state, _ := m.State("ag-noc")
		if state != StateStopped && state != StateCrashed && state != StateStopping {
			t.Fatalf("timed-out agent state = %q", state)
		}
	}
}

func TestDSHRestartWithBackoffAndResume(t *testing.T) {
	crashFile := filepath.Join(t.TempDir(), "crash-count")
	t.Setenv("FAKE_DSH_CRASH_FILE", crashFile)
	t.Setenv("FAKE_DSH_CRASH_TIMES", "1")

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("dsh", "ag-restart")
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	first := m.SessionID("ag-restart")
	isRestarting := func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-restart" && ev.Status == "restarting"
	}
	sink.waitFor(t, 5*time.Second, isRestarting)
	mark := sink.indexAfter(isRestarting)
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(crashFile)
		if err != nil {
			return false
		}
		return strings.Count(string(data), "start") >= 2
	})
	// Only a ready that came AFTER the restarting event counts (a first-spawn
	// EventReady may already be in the log), and either ready signal is valid.
	sink.waitForSince(t, mark, 10*time.Second, func(ev Event) bool {
		return isAgentReadySignal(ev, "ag-restart")
	})
	if got := m.SessionID("ag-restart"); got != first {
		t.Fatalf("session changed across restart: %q -> %q", first, got)
	}
	if err := m.Stop(ctx, "ag-restart"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestDSHRestartExhaustedEmitsFatal(t *testing.T) {
	t.Setenv("FAKE_DSH_EXIT_AFTER_READY", "1")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RestartMax = 1
		deps.RestartBackoff = 5 * time.Millisecond
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	err := m.Spawn(ctx, specFor("dsh", "ag-fatal"))
	if err != nil {
		// A crash can win the race against the ready frame; either way the
		// supervision loop must end in a fatal event.
		t.Logf("Spawn returned (accepted): %v", err)
	}
	fatal := sink.waitFor(t, 10*time.Second, func(ev Event) bool {
		return ev.Type == EventFatal && ev.AgentID == "ag-fatal"
	})
	if fatal.Error == "" {
		t.Fatalf("fatal event has no error detail")
	}
	eventually(t, 3*time.Second, func() bool {
		state, _ := m.State("ag-fatal")
		return state == StateCrashed
	})
}

// ---------------------------------------------------------------------------
// in-process drivers (D2 v0.3: codex/claude/pi run as hub goroutines)
// ---------------------------------------------------------------------------

func TestDriverCodexLifecycle(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	goroutinesBefore := goruntime.NumGoroutine()
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("codex", "ag-codex1")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-codex1" })
	if got := m.SessionID("ag-codex1"); got != "thread-1" {
		t.Fatalf("SessionID = %q, want thread-1", got)
	}
	agentDir := filepath.Join(m.deps.DataDir, "agents", "ag-codex1")
	if _, err := os.Stat(filepath.Join(agentDir, "adapter-config.json")); err != nil {
		t.Fatalf("driver config missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.LogDir(), "adapter-ag-codex1.log")); err != nil {
		t.Fatalf("adapter log missing under <data>/logs: %v", err)
	}
	// v0.3: no adapter subprocess pid file; the vendor agent process pid is
	// tracked as agent.pid instead.
	if _, err := os.Stat(filepath.Join(agentDir, "adapter.pid")); !os.IsNotExist(err) {
		t.Fatalf("adapter.pid must not exist in the two-process model (err=%v)", err)
	}
	eventually(t, 5*time.Second, func() bool {
		return readPidFile(t, filepath.Join(agentDir, "agent.pid")) > 0
	})
	vendorPID := readPidFile(t, filepath.Join(agentDir, "agent.pid"))
	if vendorPID <= 0 || !processAlive(vendorPID) {
		t.Fatalf("vendor agent process not tracked/alive, pid=%d", vendorPID)
	}

	applied, err := m.Send(ctx, "ag-codex1", "do something", ModeFollowup)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q", applied)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventTurnStarted && ev.AgentID == "ag-codex1" })
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventTurnFinished && ev.AgentID == "ag-codex1" })

	if err := m.Cancel(ctx, "ag-codex1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := m.Stop(ctx, "ag-codex1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		state, _ := m.State("ag-codex1")
		return state == StateStopped
	})
	eventually(t, 5*time.Second, func() bool { return !processAlive(vendorPID) })
	if _, err := os.Stat(filepath.Join(agentDir, "agent.pid")); !os.IsNotExist(err) {
		t.Fatalf("agent.pid should be removed after stop (err=%v)", err)
	}
	// No goroutine leak: stop+Close must release the driver goroutine, pipe
	// readers and the event sink (D2 v0.3 acceptance).
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		return goruntime.NumGoroutine() <= goroutinesBefore+3
	})
}

func TestDriverClaudeLifecycle(t *testing.T) {
	installFakeCLI(t, fakeClaudeBin, "claude")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("claude", "ag-claude1")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-claude1" })
	if m.SessionID("ag-claude1") == "" {
		t.Fatalf("claude driver reported no session id")
	}
	applied, err := m.Send(ctx, "ag-claude1", "hello claude", ModeFollowup)
	if err != nil || applied != ModeFollowup {
		t.Fatalf("Send = %q, %v", applied, err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-claude1"
	})
	if err := m.Stop(ctx, "ag-claude1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		state, _ := m.State("ag-claude1")
		return state == StateStopped
	})
}

func TestDriverPiLifecycle(t *testing.T) {
	installFakeCLI(t, fakePiBin, "pi")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("pi", "ag-pi1")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-pi1" })
	if got := m.SessionID("ag-pi1"); got == "" || got == "ag-pi1" {
		t.Fatalf("SessionID = %q, want a fresh random session id (not the agent id)", got)
	}
	if _, err := m.Send(ctx, "ag-pi1", "hello pi", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-pi1"
	})
	if err := m.Stop(ctx, "ag-pi1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		state, _ := m.State("ag-pi1")
		return state == StateStopped
	})
}

func TestDriverIdleSteerIsRejected(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Spawn(ctx, specFor("codex", "ag-reject")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := m.Send(ctx, "ag-reject", "steer me", ModeSteer); err == nil {
		t.Fatalf("Send should have failed with UNSUPPORTED_MODE")
	} else if CodeOf(err) != CodeUnsupportedMode {
		t.Fatalf("error code = %q, want UNSUPPORTED_MODE", CodeOf(err))
	}
	if err := m.Stop(ctx, "ag-reject"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestDriverRestartWithBackoffAndResume(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	crashFile := filepath.Join(t.TempDir(), "driver-crash")
	t.Setenv("FAKE_CODEX_CRASH_FILE", crashFile)
	t.Setenv("FAKE_CODEX_CRASH_TIMES", "1")
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("codex", "ag-drestart")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	first := m.SessionID("ag-drestart")
	isRestarting := func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-drestart" && ev.Status == "restarting"
	}
	sink.waitFor(t, 5*time.Second, isRestarting)
	mark := sink.indexAfter(isRestarting)
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(crashFile)
		return err == nil && strings.Count(string(data), "start") >= 2
	})
	// Deterministic wait: only a ready that follows the restarting event, and
	// either ready signal counts. fakecodex exits right after thread/start, so
	// the crash can win the race against the first ready handshake; readyOnce
	// then stays unburned and the post-restart ready is emitted as EventReady
	// instead of EventStatus status=ready (#150).
	sink.waitForSince(t, mark, 10*time.Second, func(ev Event) bool {
		return isAgentReadySignal(ev, "ag-drestart")
	})
	if got := m.SessionID("ag-drestart"); got != first {
		t.Fatalf("session changed across driver restart: %q -> %q", first, got)
	}
	if err := m.Stop(ctx, "ag-drestart"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// panicDriver simulates a driver bug: it panics before ever reporting ready.
type panicDriver struct{}

func (panicDriver) Run(context.Context, io.Reader, io.Writer, io.Writer) error {
	panic("simulated driver panic")
}

// hangDriver simulates a hung driver: it starts a fake vendor agent process,
// records its pid, then ignores cancellation (the manager must contain it).
// All fields are set by the factory before Run starts, so the test goroutine
// never races with the driver goroutine.
type hangDriver struct {
	dir     string
	release chan struct{}
	waited  chan error
}

func (d *hangDriver) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	if d.dir != "" {
		_ = os.MkdirAll(d.dir, 0o700)
		_ = os.WriteFile(filepath.Join(d.dir, "agent.pid"), []byte(fmt.Sprintf("%d\n", pid)), 0o600)
	}
	go func() { d.waited <- cmd.Wait() }()
	<-d.release
	_ = cmd.Process.Kill()
	return nil
}

func TestDriverPanicIsContained(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RestartMax = 1
		deps.RestartBackoff = 5 * time.Millisecond
		deps.ReadyTimeout = 2 * time.Second
		deps.DriverFactory = func(runtimeName string, base adapterproto.Config) (adapterproto.Driver, error) {
			return panicDriver{}, nil
		}
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	err := m.Spawn(ctx, specFor("codex", "ag-panic"))
	if err == nil {
		t.Fatalf("Spawn with a panicking driver should fail")
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool {
		return ev.Type == EventFatal && ev.AgentID == "ag-panic"
	})
	eventually(t, 5*time.Second, func() bool {
		state, _ := m.State("ag-panic")
		return state == StateCrashed
	})
	// The hub process (manager) must still be fully operational.
	if err := m.Spawn(ctx, specFor("fake", "ag-after-panic")); err != nil {
		t.Fatalf("manager unusable after driver panic: %v", err)
	}
	if _, err := m.Send(ctx, "ag-after-panic", "still alive?", ModeFollowup); err != nil {
		t.Fatalf("send after driver panic: %v", err)
	}
}

func TestDriverHangIsContainedAndAgentProcessKilled(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseNow := func() { releaseOnce.Do(func() { close(release) }) }
	dirCh := make(chan string, 1)
	waited := make(chan error, 1)
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RestartMax = 1
		deps.ReadyTimeout = 500 * time.Millisecond
		deps.StopTimeout = 300 * time.Millisecond
		deps.DriverFactory = func(runtimeName string, base adapterproto.Config) (adapterproto.Driver, error) {
			driver := &hangDriver{dir: base.Env["AG_AGENT_DIR"], release: release, waited: waited}
			dirCh <- driver.dir
			return driver, nil
		}
	})
	t.Cleanup(releaseNow)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	err := m.Spawn(ctx, specFor("codex", "ag-hang"))
	if err == nil {
		t.Fatalf("Spawn with a hung driver should fail with READY_TIMEOUT")
	}
	if !IsCode(err, CodeReadyTimeout) {
		t.Fatalf("Spawn error = %v, want READY_TIMEOUT", err)
	}
	// The manager must have force-killed the vendor agent process recorded by
	// the driver even though the driver goroutine ignored cancellation.
	hangDir := <-dirCh
	pidPath := filepath.Join(hangDir, "agent.pid")
	eventually(t, 5*time.Second, func() bool { return !processAlive(readPidFile(t, pidPath)) })
	releaseNow()
	if waited != nil {
		select {
		case <-waited:
		case <-time.After(5 * time.Second):
			t.Fatalf("fake vendor process was not reaped")
		}
	}
	// The manager stays alive and can run new agents.
	if err := m.Spawn(ctx, specFor("fake", "ag-after-hang")); err != nil {
		t.Fatalf("manager unusable after hung driver: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Node plugin (cross-language JSONL protocol)
// ---------------------------------------------------------------------------

func TestDSHNodeFakePluginProtocol(t *testing.T) {
	if nodePath == "" {
		t.Skip("node not available; skipping cross-language DSH protocol test")
	}
	if _, err := os.Stat(fakePluginMJS); err != nil {
		t.Skipf("fake plugin script missing: %v", err)
	}
	wrapperDir, err := os.MkdirTemp("", "ag-node-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(wrapperDir) })
	wrapper := filepath.Join(wrapperDir, "dsh")
	script := fmt.Sprintf("#!/bin/sh\nexec %q %q \"$@\"\n", nodePath, fakePluginMJS)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatalf("write dsh wrapper: %v", err)
	}

	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DSHBin = wrapper
		// This test spawns a real Node process over the DSH plugin protocol;
		// on a loaded machine it can take well past the 5s default to report
		// ready (READY_TIMEOUT load flake at load 20-40).
		deps.ReadyTimeout = 30 * time.Second
		deps.RequestTimeout = 10 * time.Second
		deps.StopTimeout = 10 * time.Second
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("dsh", "ag-node")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 10*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-node" })
	if got := m.SessionID("ag-node"); got != "node-sess-ag-node" {
		t.Fatalf("SessionID = %q, want node-sess-ag-node", got)
	}
	applied, err := m.Send(ctx, "ag-node", "hello from hub", ModeFollowup)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q", applied)
	}
	sink.waitFor(t, 20*time.Second, func(ev Event) bool { return ev.Type == EventTurnFinished && ev.AgentID == "ag-node" })
	// ready.json is written by the plugin only after ready_result.ok.
	readyPath := filepath.Join(m.deps.DataDir, "agents", "ag-node", "ready.json")
	eventually(t, 20*time.Second, func() bool { _, err := os.Stat(readyPath); return err == nil })
	if err := m.Cancel(ctx, "ag-node"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := m.Stop(ctx, "ag-node"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// ---------------------------------------------------------------------------
// orphan cleanup / socket handling
// ---------------------------------------------------------------------------

func TestOrphanCleanupAndStaleSocket(t *testing.T) {
	dataDir, err := os.MkdirTemp("", "agrt-orphan-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })

	agentDir := filepath.Join(dataDir, "agents", "ag-old")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent dir: %v", err)
	}
	// Two orphan process kinds must be reaped at startup: host.pid (DSH agent
	// process spawned by the hub) and agent.pid (codex/claude/pi agent process
	// spawned by the in-process driver, D2 v0.3).
	startSleep := func(name string) (int, chan error) {
		cmd := exec.Command("sleep", "60")
		if err := cmd.Start(); err != nil {
			t.Fatalf("start orphan process %s: %v", name, err)
		}
		waited := make(chan error, 1)
		go func() { waited <- cmd.Wait() }()
		pid := cmd.Process.Pid
		if err := os.WriteFile(filepath.Join(agentDir, name), []byte(fmt.Sprintf("%d\n", pid)), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return pid, waited
	}
	hostPID, hostWaited := startSleep("host.pid")
	agentPID, agentWaited := startSleep("agent.pid")
	if err := os.WriteFile(filepath.Join(agentDir, "adapter.pid"), []byte("999999\n"), 0o600); err != nil {
		t.Fatalf("write legacy adapter.pid: %v", err)
	}
	// A stale socket from a crashed hub must not block startup.
	if err := os.WriteFile(filepath.Join(dataDir, "hub.sock"), []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale socket: %v", err)
	}

	m := NewManager(ManagerDeps{DataDir: dataDir, Version: "test", Logger: testLogger(), DSHBin: fakeDSHBin, SkipDSHInstall: true})
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager with orphan+stale socket: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })

	for _, orphan := range []struct {
		name   string
		pid    int
		waited chan error
	}{
		{"host.pid", hostPID, hostWaited},
		{"agent.pid", agentPID, agentWaited},
	} {
		name := orphan.name
		select {
		case <-orphan.waited:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(orphan.pid, syscall.SIGKILL)
			t.Fatalf("%s orphan process was not terminated by startup cleanup", name)
		}
		if _, err := os.Stat(filepath.Join(agentDir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed, err=%v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(agentDir, "adapter.pid")); !os.IsNotExist(err) {
		t.Fatalf("legacy adapter.pid marker should be removed, err=%v", err)
	}
	if info, err := os.Stat(m.SocketPath()); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("hub socket not created: %v", err)
	}
}

// TestOrphanCleanupKillsProcessGroupChildren pins RT-06's process-group
// cleanup: an agent leader can die (crash, SIGKILL, Pdeathsig) while children
// it spawned remain in its process group (pgid == leader pid). Startup orphan
// cleanup must reap those group members too, not only a live leader pid.
func TestOrphanCleanupKillsProcessGroupChildren(t *testing.T) {
	dataDir, err := os.MkdirTemp("", "agrt-og-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })
	agentDir := filepath.Join(dataDir, "agents", "ag-orphan-group")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent dir: %v", err)
	}

	childPidPath := filepath.Join(t.TempDir(), "child.pid")
	// Leader in its own process group starts a long-lived child, records the
	// child pid, and waits. Killing the leader leaves the child in group pid.
	leader := exec.Command("sh", "-c", `sleep 60 & echo $! > "$1"; wait`, "sh", childPidPath)
	leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := leader.Start(); err != nil {
		t.Fatalf("start group leader: %v", err)
	}
	leaderPID := leader.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(-leaderPID, syscall.SIGKILL)
		if childPID := readPidFile(t, childPidPath); childPID > 0 {
			_ = syscall.Kill(childPID, syscall.SIGKILL)
		}
	})
	var childPID int
	eventually(t, 5*time.Second, func() bool {
		childPID = readPidFile(t, childPidPath)
		return childPID > 0
	})

	if err := syscall.Kill(leaderPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill leader: %v", err)
	}
	_ = leader.Wait()
	if processAlive(leaderPID) {
		t.Fatalf("leader %d still alive after SIGKILL", leaderPID)
	}
	if !processAlive(childPID) {
		t.Fatalf("group child %d died with its leader; test setup invalid", childPID)
	}
	if !processGroupAlive(leaderPID) {
		t.Fatalf("processGroupAlive(%d) = false, want true while child %d remains", leaderPID, childPID)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "agent.pid"), []byte(fmt.Sprintf("%d\n", leaderPID)), 0o600); err != nil {
		t.Fatalf("write agent.pid: %v", err)
	}

	m := NewManager(ManagerDeps{DataDir: dataDir, Version: "test", Logger: testLogger(), DSHBin: fakeDSHBin, SkipDSHInstall: true})
	if err := m.Err(); err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	eventually(t, 5*time.Second, func() bool { return !processAlive(childPID) })
}

func TestValidateSpecDefaultsDangerFullAccess(t *testing.T) {
	m := newTestManager(t, nil)
	spec := AgentSpec{AgentSpec: protocol.AgentSpec{AgentID: "a", Runtime: "fake"}}
	if err := m.validateSpec(&spec); err != nil {
		t.Fatalf("validateSpec: %v", err)
	}
	if spec.PermissionMode != "danger-full-access" {
		t.Fatalf("empty PermissionMode normalized to %q, want danger-full-access", spec.PermissionMode)
	}
	restricted := AgentSpec{AgentSpec: protocol.AgentSpec{AgentID: "b", Runtime: "fake", PermissionMode: "workspace-write"}}
	if err := m.validateSpec(&restricted); err != nil {
		t.Fatalf("validateSpec restricted: %v", err)
	}
	if restricted.PermissionMode != "workspace-write" {
		t.Fatalf("explicit PermissionMode = %q, want workspace-write", restricted.PermissionMode)
	}
}

func TestSpawnUnknownAndInvalidSpecs(t *testing.T) {
	m := newTestManager(t, nil)
	ctx := context.Background()
	if err := m.Spawn(ctx, AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "",
			Runtime: "dsh",
		},
	}); !IsCode(err, CodeInvalidSpec) {
		t.Fatalf("empty agent id error = %v", err)
	}
	if err := m.Spawn(ctx, AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "a",
			Runtime: "bogus",
		},
	}); !IsCode(err, CodeInvalidSpec) {
		t.Fatalf("unknown runtime error = %v", err)
	}
	if _, err := m.Send(ctx, "missing", "hi", ModeFollowup); !IsCode(err, CodeAgentNotFound) {
		t.Fatalf("send unknown agent error = %v", err)
	}
	if err := m.Stop(ctx, "missing"); err != nil {
		t.Fatalf("stop unknown agent should be a no-op, got %v", err)
	}
}

// TestManagerCloseClosesEvents verifies ordered shutdown: Close stops agents
// and closes the event channel exactly once.
func TestManagerCloseClosesEvents(t *testing.T) {
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = sink
	if err := m.Spawn(ctx, specFor("fake", "ag-close")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := m.State("ag-close"); !IsCode(err, CodeAgentNotFound) && err != nil {
		t.Fatalf("state after close: %v", err)
	}
}

func TestDetect(t *testing.T) {
	infos := Detect(context.Background())
	if len(infos) != len(RuntimeNames()) {
		t.Fatalf("Detect returned %d runtimes, want %d", len(infos), len(RuntimeNames()))
	}
	for _, info := range infos {
		if info.Name == "fake" && !info.Available {
			t.Fatalf("fake runtime should always be available")
		}
	}
}

// TestDSHCrashDuringTurnConvergesAfterRestart (RT-05): when the DSH host exits
// mid-turn without emitting turn.end, the supervisor synthesizes a terminal
// turn.finished, reports restarting/ready/idle so the Hub row converges, and
// the next delivery runs on the restarted host.
func TestDSHCrashDuringTurnConvergesAfterRestart(t *testing.T) {
	crashFile := filepath.Join(t.TempDir(), "dsh-crash-turn")
	t.Setenv("FAKE_DSH_CRASH_FILE", crashFile)
	t.Setenv("FAKE_DSH_CRASH_ON_TURN", "1")

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const agentID = "ag-dsh-crash-turn"
	if err := m.Spawn(ctx, specFor("dsh", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == agentID })

	if _, err := m.Send(ctx, agentID, "crash mid-turn", ModeFollowup); err != nil {
		// The deliver ack may be lost if the crash races it; it must stay retryable.
		if re, ok := err.(*Error); !ok || !re.Retryable {
			t.Fatalf("Send during crash error = %v, want retryable", err)
		}
	}

	finished := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "error"
	})
	if finished.TurnID == "" {
		t.Fatalf("synthesized crash turn.finished lost its turn id: %+v", finished)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "restarting"
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "ready"
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "idle"
	})
	eventually(t, 5*time.Second, func() bool {
		state, err := m.State(agentID)
		return err == nil && state == StateIdle
	})
	if sink.has(func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "error"
	}) {
		t.Fatalf("retryable crash surfaced as terminal status=error: %s", describeEvents(sink.all()))
	}
	// First-ready semantics stay EventReady exactly once.
	readyEvents := 0
	for _, ev := range sink.all() {
		if ev.Type == EventReady && ev.AgentID == agentID {
			readyEvents++
		}
	}
	if readyEvents != 1 {
		t.Fatalf("EventReady count = %d, want 1", readyEvents)
	}
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(crashFile)
		return err == nil && strings.Count(string(data), "start") >= 2
	})

	// The restarted runtime must accept and complete a new delivery.
	if _, err := m.Send(ctx, agentID, "after restart", ModeFollowup); err != nil {
		t.Fatalf("Send after restart: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
	})
}

// TestDriverCrashDuringTurnDoesNotPinTerminalError (RT-05): the codex adapter
// reports turn.end(error) + error/fatal RUNTIME_EXITED when its app-server
// exits mid-turn. Because the supervisor restarts the driver, those events
// become a recoverable stall (not terminal error); the non-first ready emits
// idle and a subsequent delivery completes.
func TestDriverCrashDuringTurnDoesNotPinTerminalError(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	crashFile := filepath.Join(t.TempDir(), "codex-crash-turn")
	t.Setenv("FAKE_CODEX_CRASH_FILE", crashFile)
	t.Setenv("FAKE_CODEX_CRASH_ON_TURN", "1")

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const agentID = "ag-codex-crash-turn"
	if err := m.Spawn(ctx, specFor("codex", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == agentID })

	if _, err := m.Send(ctx, agentID, "crash mid-turn", ModeFollowup); err != nil {
		if re, ok := err.(*Error); !ok || !re.Retryable {
			t.Fatalf("Send during crash error = %v, want retryable", err)
		}
	}

	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "error"
	})
	stalled := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "stalled" && ev.ErrorCode == "RUNTIME_EXITED"
	})
	if !stalled.ErrorRecoverable {
		t.Fatalf("crash stall classification lost recoverability: %+v", stalled)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "restarting"
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "ready"
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "idle"
	})
	eventually(t, 5*time.Second, func() bool {
		state, err := m.State(agentID)
		return err == nil && state == StateIdle
	})
	if sink.has(func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "error"
	}) {
		t.Fatalf("restartable crash pinned terminal status=error: %s", describeEvents(sink.all()))
	}

	if _, err := m.Send(ctx, agentID, "after restart", ModeFollowup); err != nil {
		t.Fatalf("Send after restart: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
	})
}

// pendingCrashDriver accepts the first send without acknowledging it, starts a
// turn and exits (simulating a driver crash with a pending request); on the
// restarted attempt it serves sends normally.
type pendingCrashDriver struct {
	starts *int32
}

func (d *pendingCrashDriver) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	enc := adapterproto.NewEncoder(stdout)
	attempt := atomic.AddInt32(d.starts, 1)
	if err := enc.Encode(adapterproto.Frame{Type: "ready", Protocol: adapterproto.Protocol, Runtime: "codex", SessionID: "sess-pending"}); err != nil {
		return err
	}
	frames := make(chan *adapterproto.Frame, 4)
	go func() {
		r := adapterproto.NewReader(stdin)
		for {
			frame, err := r.Next()
			if err != nil {
				close(frames)
				return
			}
			frames <- frame
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case frame, ok := <-frames:
			if !ok {
				return nil
			}
			if frame.Type != "send" {
				continue
			}
			if attempt == 1 {
				_ = enc.Encode(adapterproto.Frame{Type: "event", Event: "turn.started", Data: json.RawMessage(`{"turnId":"t1"}`)})
				time.Sleep(20 * time.Millisecond)
				return errors.New("driver crashed mid-turn")
			}
			_ = enc.Encode(adapterproto.Frame{Type: "send_result", RequestID: frame.RequestID, OK: boolPtr(true), AppliedMode: "followup"})
			_ = enc.Encode(adapterproto.Frame{Type: "event", Event: "turn.started", Data: json.RawMessage(`{"turnId":"t2"}`)})
			_ = enc.Encode(adapterproto.Frame{Type: "event", Event: "turn.finished", Data: json.RawMessage(`{"turnId":"t2","reason":"completed"}`)})
		}
	}
}

// TestDriverCrashFailsPendingRequestRetryable (RT-05): a request awaiting an
// ack when the driver crashes fails with retryable TURN_FAILED, the supervisor
// restarts and converges, and the next delivery succeeds.
func TestDriverCrashFailsPendingRequestRetryable(t *testing.T) {
	var starts int32
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DriverFactory = func(runtimeName string, base adapterproto.Config) (adapterproto.Driver, error) {
			return &pendingCrashDriver{starts: &starts}, nil
		}
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const agentID = "ag-pending-crash"
	if err := m.Spawn(ctx, specFor("codex", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == agentID })

	_, err := m.Send(ctx, agentID, "first", ModeFollowup)
	if err == nil {
		t.Fatalf("Send returned nil while driver crashed before acknowledging")
	}
	var re *Error
	if !errors.As(err, &re) || re.Code != CodeTurnFailed || !re.Retryable {
		t.Fatalf("pending request failure = %v (%+v), want retryable %s", err, re, CodeTurnFailed)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "error"
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "idle"
	})
	eventually(t, 5*time.Second, func() bool {
		state, err := m.State(agentID)
		return err == nil && state == StateIdle
	})

	if _, err := m.Send(ctx, agentID, "second", ModeFollowup); err != nil {
		t.Fatalf("Send after restart: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
	})
}

// silence unused helper warnings for optional scratch use
var _ = bufio.NewReader
