package runtime

// Part 3 (D5 observability + reliability) tests: runtime.send span hook,
// traceparent propagation through driver/DSH frames, version/session enrichment
// on events, DSH disconnect delivery queue (D2 §5), log paths, close ordering.
// Shapes: recorded in internal obs code and docs/architecture.md §6.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordedSpan struct {
	name  string
	attrs map[string]any
	end   map[string]any
}

type recordingTracer struct {
	mu    sync.Mutex
	spans []*recordedSpan
}

func (t *recordingTracer) StartSpan(ctx context.Context, name string, attrs map[string]any) (context.Context, Span) {
	span := &recordedSpan{name: name, attrs: attrs}
	t.mu.Lock()
	t.spans = append(t.spans, span)
	t.mu.Unlock()
	return ctx, span
}

func (s *recordedSpan) End(attrs map[string]any) { s.end = attrs }

func (t *recordingTracer) snapshot() []*recordedSpan {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*recordedSpan, len(t.spans))
	copy(out, t.spans)
	return out
}

const testTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func traceparentHook(string) func(context.Context) string {
	return func(context.Context) string { return testTraceparent }
}

// TestRuntimeSendSpanAndFakeTraceparent verifies the runtime.send span hook
// (attributes per obs-shape §3) and that events carry the delivery traceparent +
// session/version enrichment for turn records (§4).
func TestRuntimeSendSpanAndFakeTraceparent(t *testing.T) {
	tracer := &recordingTracer{}
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.Tracer = tracer
		deps.TraceparentFromContext = traceparentHook(testTraceparent)
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("fake", "ag-obs")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	applied, err := m.SendWithRequestID(ctx, "ag-obs", "hello", ModeFollowup, "dlv-1")
	if err != nil || applied != ModeFollowup {
		t.Fatalf("send = %q, %v", applied, err)
	}
	finished := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-obs"
	})
	if finished.Traceparent != testTraceparent {
		t.Fatalf("turn.finished.Traceparent = %q, want %q", finished.Traceparent, testTraceparent)
	}
	if finished.SessionID != "fake-ag-obs" {
		t.Fatalf("turn.finished.SessionID = %q, want fake-ag-obs", finished.SessionID)
	}
	started := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnStarted && ev.AgentID == "ag-obs"
	})
	if started.Traceparent != testTraceparent {
		t.Fatalf("turn.started.Traceparent = %q", started.Traceparent)
	}

	spans := tracer.snapshot()
	if len(spans) != 1 || spans[0].name != "runtime.send" {
		t.Fatalf("spans = %+v, want one runtime.send", spans)
	}
	attrs := spans[0].attrs
	if attrs["agent.id"] != "ag-obs" || attrs["runtime"] != "fake" ||
		attrs["delivery.id"] != "dlv-1" || attrs["mode"] != "followup" {
		t.Fatalf("runtime.send attrs = %v", attrs)
	}
	if spans[0].end["outcome"] != "ok" || spans[0].end["degraded"] != false {
		t.Fatalf("runtime.send end attrs = %v", spans[0].end)
	}
}

// TestDriverTraceparentAndVersionRoundTrip: Codex driver keeps the traceparent
// from the deliver frame through the adapter event frames and the manager tags
// the resulting events with traceparent + runtime version.
func TestDriverTraceparentAndVersionRoundTrip(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.TraceparentFromContext = traceparentHook(testTraceparent)
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("codex", "ag-tp-codex")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := m.SendWithRequestID(ctx, "ag-tp-codex", "hello", ModeFollowup, "dlv-tp"); err != nil {
		t.Fatalf("send: %v", err)
	}
	finished := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-tp-codex"
	})
	if finished.Traceparent != testTraceparent {
		t.Fatalf("codex turn.finished.Traceparent = %q, want %q", finished.Traceparent, testTraceparent)
	}
	if finished.RuntimeVersion != "codex-cli 0.134.0" {
		t.Fatalf("codex turn.finished.RuntimeVersion = %q", finished.RuntimeVersion)
	}
	if finished.SessionID == "" {
		t.Fatalf("codex turn.finished.SessionID empty")
	}
}

// TestDSHTraceparentRoundTrip: DSH fake host echoes the deliver traceparent on
// its event frames (same behaviour the real plugin implements).
func TestDSHTraceparentRoundTrip(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.TraceparentFromContext = traceparentHook(testTraceparent)
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("dsh", "ag-tp-dsh")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := m.SendWithRequestID(ctx, "ag-tp-dsh", "hello", ModeFollowup, "dlv-dsh"); err != nil {
		t.Fatalf("send: %v", err)
	}
	finished := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-tp-dsh"
	})
	if finished.Traceparent != testTraceparent {
		t.Fatalf("dsh turn.finished.Traceparent = %q, want %q", finished.Traceparent, testTraceparent)
	}
	if finished.RuntimeVersion != "0.2.2-rc.5" {
		t.Fatalf("dsh turn.finished.RuntimeVersion = %q", finished.RuntimeVersion)
	}
}

// TestDSHDisconnectQueue: while the plugin is disconnected, a delivery is queued
// and flushed after reconnect (D2 §5: 断线期间投递排队).
func TestDSHDisconnectQueue(t *testing.T) {
	t.Setenv("FAKE_DSH_DROP_ONCE_MS", "300")
	t.Setenv("FAKE_DSH_RECONNECT", "1")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DSHReconnectGrace = 3 * time.Second
		deps.DSHDisconnectQueueMax = 4
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("dsh", "ag-dsh-queue")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	// Wait for the simulated disconnect before delivering.
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-dsh-queue" && ev.Status == "disconnected"
	})
	start := time.Now()
	applied, err := m.Send(ctx, "ag-dsh-queue", "queued delivery", ModeFollowup)
	if err != nil {
		t.Fatalf("queued send failed: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q", applied)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("send returned before reconnect (elapsed %s); not queued", elapsed)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == "ag-dsh-queue"
	})
	if sink.has(func(ev Event) bool { return ev.Status == "stalled" }) {
		t.Fatalf("unexpected stalled event for a successful reconnect")
	}
}

// TestDSHDisconnectQueueOverflow: the disconnect queue is bounded; an
// overflowing delivery fails with BUSY instead of piling up.
func TestDSHDisconnectQueueOverflow(t *testing.T) {
	t.Setenv("FAKE_DSH_DROP_ONCE_MS", "800")
	t.Setenv("FAKE_DSH_RECONNECT", "1")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DSHReconnectGrace = 3 * time.Second
		deps.DSHDisconnectQueueMax = 1
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("dsh", "ag-dsh-overflow")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == "ag-dsh-overflow" && ev.Status == "disconnected"
	})
	firstErr := make(chan error, 1)
	go func() {
		_, err := m.Send(ctx, "ag-dsh-overflow", "first queued", ModeFollowup)
		firstErr <- err
	}()
	time.Sleep(100 * time.Millisecond) // let the first delivery enter the queue
	if _, err := m.Send(ctx, "ag-dsh-overflow", "second", ModeFollowup); err == nil {
		t.Fatalf("second delivery should be rejected while the disconnect queue is full")
	} else if CodeOf(err) != CodeBusy {
		t.Fatalf("overflow error = %v, want BUSY", err)
	}
	select {
	case err := <-firstErr:
		if err != nil {
			t.Fatalf("first queued delivery failed: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("first queued delivery did not complete")
	}
}

// TestRuntimeLogPaths: per-agent runtime logs go to <data>/logs/ per obs-shape
// §1; the agent dir keeps pid/ready/prompt files only.
func TestRuntimeLogPaths(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	// Spawn boots the fake codex/dsh CLIs; on a loaded machine (load 20-40)
	// the ready handshake can take well past the 5s newTestManager default
	// (READY_TIMEOUT load flake, #95 T95e). The product default is 90s.
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.ReadyTimeout = 30 * time.Second
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("codex", "ag-log-codex")); err != nil {
		t.Fatalf("Spawn codex: %v", err)
	}
	if err := m.Spawn(ctx, specFor("dsh", "ag-log-dsh")); err != nil {
		t.Fatalf("Spawn dsh: %v", err)
	}
	if got := m.LogDir(); got != filepath.Join(m.deps.DataDir, "logs") {
		t.Fatalf("LogDir = %q", got)
	}
	adapterLog := filepath.Join(m.LogDir(), "adapter-ag-log-codex.log")
	dshLog := filepath.Join(m.LogDir(), "dsh-ag-log-dsh.log")
	for _, path := range []string{adapterLog, dshLog} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected runtime log %s: %v", path, err)
		}
	}
	for _, old := range []string{"driver.log", "host.log"} {
		if _, err := os.Stat(filepath.Join(m.deps.DataDir, "agents", "ag-log-codex", old)); !os.IsNotExist(err) {
			t.Fatalf("legacy %s should not exist in agent dir (err=%v)", old, err)
		}
	}
}

// TestCloseOrderingStopsAllAgents: Close stops every agent process, removes the
// socket and closes the event channel (stop/close ordering).
func TestCloseOrderingStopsAllAgents(t *testing.T) {
	m := newTestManager(t, nil)
	events := m.Events()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("dsh", "ag-close-a")); err != nil {
		t.Fatalf("Spawn a: %v", err)
	}
	if err := m.Spawn(ctx, specFor("dsh", "ag-close-b")); err != nil {
		t.Fatalf("Spawn b: %v", err)
	}
	// Consume events until the second ready event is observed (no eventSink so we
	// can later assert the channel closes).
	for ready := false; !ready; {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("event channel closed before ready")
			}
			if ev.Type == EventReady && ev.AgentID == "ag-close-b" {
				ready = true
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timeout waiting for ready")
		}
	}
	pidA := readPidFile(t, filepath.Join(m.deps.DataDir, "agents", "ag-close-a", "host.pid"))
	pidB := readPidFile(t, filepath.Join(m.deps.DataDir, "agents", "ag-close-b", "host.pid"))
	if pidA <= 0 || pidB <= 0 {
		t.Fatalf("expected host pids, got %d/%d", pidA, pidB)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	eventually(t, 5*time.Second, func() bool { return !processAlive(pidA) && !processAlive(pidB) })
	if _, err := os.Stat(m.SocketPath()); !os.IsNotExist(err) {
		t.Fatalf("hub socket should be removed after Close (err=%v)", err)
	}
	// After Close the event channel must be closed (drain buffered events first).
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return // closed: pass
			}
		case <-deadline:
			t.Fatalf("event channel not closed after Close")
		}
	}
}

// TestLogTailRedaction guards that dsh/adapter log tails surfaced in errors are
// bounded and redacted (D5 §4).
func TestLogTailRedaction(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dsh-test.log")
	content := strings.Join([]string{
		"normal line",
		"token=aga_abcdefghijklmnopqrstuvwxyz",
		"Authorization: Bearer abcdefghijklmnop",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	tail := hostLogTail(path)
	if strings.Contains(tail, "aga_abcdefghijklmnopqrstuvwxyz") || strings.Contains(tail, "Bearer abcdefghijklmnop") {
		t.Fatalf("log tail not redacted: %s", tail)
	}
	if !strings.Contains(tail, "normal line") || len(tail) > 2200 {
		t.Fatalf("unexpected log tail: %q", tail)
	}
}
