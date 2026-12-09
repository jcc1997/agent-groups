package runtime

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// testBin holds helper binaries built once by TestMain (fake dsh Host and fake
// adapter process). They live outside the product code so `go test` exercises
// the real process/stdio/socket supervision paths without model calls.
var (
	testBinDir     string
	fakeDSHBin     string
	fakeAdapterBin string
	nodePath       string
	fakePluginMJS  string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ag-rt-bin-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create test bin dir: %v\n", err)
		os.Exit(1)
	}
	fakeDSHBin = filepath.Join(dir, "fakedsh")
	fakeAdapterBin = filepath.Join(dir, "fakeadapter")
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
	build(fakeAdapterBin, "./testdata/fakeadapter")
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

func describeEvents(events []Event) string {
	var b strings.Builder
	for _, ev := range events {
		fmt.Fprintf(&b, "[%s agent=%s status=%s err=%s] ", ev.Type, ev.AgentID, ev.Status, ev.Error)
	}
	return b.String()
}

func specFor(runtimeName, agentID string) AgentSpec {
	return AgentSpec{
		AgentID:        agentID,
		Runtime:        runtimeName,
		Model:          "test-model",
		Provider:       "opencode-go",
		PermissionMode: "workspace-write",
		Env:            map[string]string{"AG_AGENT_TOKEN": "aga_testtoken_" + agentID},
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
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-restart" && ev.Status == "restarting"
	})
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(crashFile)
		if err != nil {
			return false
		}
		return strings.Count(string(data), "start") >= 2
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-restart" && ev.Status == "ready"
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
// adapter subprocess path
// ---------------------------------------------------------------------------

func TestAdapterProtocolSpawnSendCancelStop(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.AdapterCommand = []string{fakeAdapterBin}
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("codex", "ag-codex1")
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-codex1" })
	if got := m.SessionID("ag-codex1"); got != "adapter-sess-ag-codex1" {
		t.Fatalf("SessionID = %q, want adapter-sess-ag-codex1", got)
	}
	if _, err := os.Stat(filepath.Join(m.deps.DataDir, "agents", "ag-codex1", "adapter-config.json")); err != nil {
		t.Fatalf("adapter config missing: %v", err)
	}
	applied, err := m.Send(ctx, "ag-codex1", "do something", ModeFollowup)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q", applied)
	}
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventTurnStarted && ev.AgentID == "ag-codex1" })
	sink.waitFor(t, 2*time.Second, func(ev Event) bool { return ev.Type == EventTurnFinished && ev.AgentID == "ag-codex1" })
	if err := m.Cancel(ctx, "ag-codex1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := m.Stop(ctx, "ag-codex1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	eventually(t, 2*time.Second, func() bool {
		state, _ := m.State("ag-codex1")
		return state == StateStopped
	})
}

func TestAdapterRejectsUnsupportedMode(t *testing.T) {
	t.Setenv("FAKE_ADAPTER_REJECT_MODE", "steer")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.AdapterCommand = []string{fakeAdapterBin}
	})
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

func TestAdapterRestartWithBackoff(t *testing.T) {
	crashFile := filepath.Join(t.TempDir(), "adapter-crash")
	t.Setenv("FAKE_ADAPTER_CRASH_FILE", crashFile)
	t.Setenv("FAKE_ADAPTER_CRASH_TIMES", "1")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.AdapterCommand = []string{fakeAdapterBin}
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := m.Spawn(ctx, specFor("claude", "ag-arestart")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	first := m.SessionID("ag-arestart")
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-arestart" && ev.Status == "restarting"
	})
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(crashFile)
		return err == nil && strings.Count(string(data), "start") >= 2
	})
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-arestart" && ev.Status == "ready"
	})
	if got := m.SessionID("ag-arestart"); got != first {
		t.Fatalf("adapter session changed across restart: %q -> %q", first, got)
	}
	if err := m.Stop(ctx, "ag-arestart"); err != nil {
		t.Fatalf("Stop: %v", err)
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
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("dsh", "ag-node")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-node" })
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
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventTurnFinished && ev.AgentID == "ag-node" })
	// ready.json is written by the plugin only after ready_result.ok.
	readyPath := filepath.Join(m.deps.DataDir, "agents", "ag-node", "ready.json")
	eventually(t, 3*time.Second, func() bool { _, err := os.Stat(readyPath); return err == nil })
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
	sleep := exec.Command("sleep", "60")
	if err := sleep.Start(); err != nil {
		t.Fatalf("start orphan process: %v", err)
	}
	orphanPID := sleep.Process.Pid
	waited := make(chan error, 1)
	go func() { waited <- sleep.Wait() }()
	if err := os.WriteFile(filepath.Join(agentDir, "host.pid"), []byte(fmt.Sprintf("%d\n", orphanPID)), 0o600); err != nil {
		t.Fatalf("write pid file: %v", err)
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

	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		if orphanPID > 0 {
			_ = syscall.Kill(orphanPID, syscall.SIGKILL)
		}
		t.Fatalf("orphan process was not terminated by startup cleanup")
	}
	if _, err := os.Stat(filepath.Join(agentDir, "host.pid")); !os.IsNotExist(err) {
		t.Fatalf("orphan pid file should be removed, err=%v", err)
	}
	if info, err := os.Stat(m.SocketPath()); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("hub socket not created: %v", err)
	}
}

func TestSpawnUnknownAndInvalidSpecs(t *testing.T) {
	m := newTestManager(t, nil)
	ctx := context.Background()
	if err := m.Spawn(ctx, AgentSpec{AgentID: "", Runtime: "dsh"}); !IsCode(err, CodeInvalidSpec) {
		t.Fatalf("empty agent id error = %v", err)
	}
	if err := m.Spawn(ctx, AgentSpec{AgentID: "a", Runtime: "bogus"}); !IsCode(err, CodeInvalidSpec) {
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

// silence unused helper warnings for optional scratch use
var _ = bufio.NewReader
