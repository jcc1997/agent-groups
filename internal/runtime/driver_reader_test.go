package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// testOversizeFrameBytes is one byte above the shared adapterproto line limit.
// It is written directly to the driver stdout pipe so the supervisor's frame
// reader hits the scanner limit.
const testOversizeFrameBytes = adapterproto.MaxLineBytes + 1

// runHealthyReaderTestDriver serves the small subset of the driver contract
// these tests need: ready, one acknowledged send per request and a completed
// turn.
func runHealthyReaderTestDriver(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	enc := adapterproto.NewEncoder(stdout)
	if err := enc.Encode(adapterproto.Frame{Type: "ready", Protocol: adapterproto.Protocol, Runtime: "codex", SessionID: "sess-reader"}); err != nil {
		return err
	}
	frames := make(chan *adapterproto.Frame, 8)
	go func() {
		defer close(frames)
		reader := adapterproto.NewReader(stdin)
		for {
			frame, err := reader.Next()
			if err != nil {
				return
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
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
			okTrue := true
			if err := enc.Encode(adapterproto.Frame{Type: "send_result", RequestID: frame.RequestID, OK: &okTrue, AppliedMode: "followup"}); err != nil {
				return err
			}
			_ = enc.Encode(adapterproto.Frame{Type: "event", Event: "turn.started", Data: json.RawMessage(`{"turnId":"t1"}`)})
			_ = enc.Encode(adapterproto.Frame{Type: "event", Event: "turn.finished", Data: json.RawMessage(`{"turnId":"t1","reason":"completed"}`)})
		}
	}
}

// oversizeFrameDriver accepts the first send without acknowledging it and
// writes a frame line larger than the protocol limit directly to stdout, then
// remains in its run loop until canceled. The second attempt behaves normally.
type oversizeFrameDriver struct {
	attempts atomic.Int32
}

func (d *oversizeFrameDriver) Run(ctx context.Context, stdin io.Reader, stdout, _ io.Writer) error {
	if d.attempts.Add(1) > 1 {
		return runHealthyReaderTestDriver(ctx, stdin, stdout)
	}
	enc := adapterproto.NewEncoder(stdout)
	if err := enc.Encode(adapterproto.Frame{Type: "ready", Protocol: adapterproto.Protocol, Runtime: "codex", SessionID: "sess-oversize"}); err != nil {
		return err
	}
	reader := adapterproto.NewReader(stdin)
	frame, err := reader.Next()
	if err != nil {
		return err
	}
	if frame.Type != "send" {
		return fmt.Errorf("expected send frame, got %q", frame.Type)
	}
	// No send_result: the request stays pending until the supervisor reacts.
	line := strings.Repeat("x", testOversizeFrameBytes) + "\n"
	if _, err := io.WriteString(stdout, line); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

// stdoutFailureDriver makes the driver stdout stream fail (read error or
// premature EOF) right after ready while the driver keeps running, simulating
// a reader goroutine that exited without the run loop noticing.
type stdoutFailureDriver struct {
	attempts atomic.Int32
	eof      bool
}

func (d *stdoutFailureDriver) Run(ctx context.Context, stdin io.Reader, stdout, _ io.Writer) error {
	if d.attempts.Add(1) > 1 {
		return runHealthyReaderTestDriver(ctx, stdin, stdout)
	}
	enc := adapterproto.NewEncoder(stdout)
	if err := enc.Encode(adapterproto.Frame{Type: "ready", Protocol: adapterproto.Protocol, Runtime: "codex", SessionID: "sess-readerror"}); err != nil {
		return err
	}
	pipe, ok := stdout.(*io.PipeWriter)
	if !ok {
		return fmt.Errorf("driver stdout is %T, want *io.PipeWriter", stdout)
	}
	if d.eof {
		_ = pipe.Close()
	} else {
		_ = pipe.CloseWithError(errors.New("simulated driver stdout read failure"))
	}
	<-ctx.Done()
	return nil
}

// healthyDriver is the baseline scripted driver for the normal stop test.
type healthyDriver struct {
	attempts atomic.Int32
}

func (d *healthyDriver) Run(ctx context.Context, stdin io.Reader, stdout, _ io.Writer) error {
	d.attempts.Add(1)
	return runHealthyReaderTestDriver(ctx, stdin, stdout)
}

func newReaderTestManager(t *testing.T, factory func(string, adapterproto.Config) (adapterproto.Driver, error)) *Manager {
	t.Helper()
	return newTestManager(t, func(deps *ManagerDeps) {
		deps.RestartMax = 3
		deps.RestartBackoff = 10 * time.Millisecond
		deps.ReadyTimeout = 2 * time.Second
		deps.RequestTimeout = 2 * time.Second
		deps.StopTimeout = 300 * time.Millisecond
		deps.DriverFactory = factory
	})
}

// TestDriverOversizedFrameFailsPendingAndRestarts is the RT-07 regression: a
// driver frame line above the line limit must be reported to the supervisor
// as a driver failure. The pending request fails promptly (retryable
// TURN_FAILED), the driver is canceled and restarted, and the next delivery
// succeeds. The old implementation stopped reading silently and left Send
// waiting until DELIVER_TIMEOUT while the agent stayed "running".
func TestDriverOversizedFrameFailsPendingAndRestarts(t *testing.T) {
	driver := &oversizeFrameDriver{}
	m := newReaderTestManager(t, func(string, adapterproto.Config) (adapterproto.Driver, error) {
		return driver, nil
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const agentID = "ag-frame-too-large"
	if err := m.Spawn(ctx, specFor("codex", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventReady && ev.AgentID == agentID
	})

	start := time.Now()
	_, err := m.Send(ctx, agentID, "trigger oversized frame", ModeFollowup)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("Send succeeded although the driver frame reader failed")
	}
	var re *Error
	if !errors.As(err, &re) || re.Code != CodeTurnFailed || !re.Retryable {
		t.Fatalf("pending request failure = %v (%+v), want retryable %s", err, re, CodeTurnFailed)
	}
	if elapsed >= m.deps.RequestTimeout {
		t.Fatalf("Send waited %s (request timeout) instead of failing when the reader died", elapsed)
	}
	restarting := sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "restarting"
	})
	if !strings.Contains(strings.ToLower(restarting.Error), "exceed") {
		t.Fatalf("restarting error has no oversized-frame detail: %q", restarting.Error)
	}
	eventually(t, 5*time.Second, func() bool {
		state, err := m.State(agentID)
		return err == nil && state == StateIdle
	})
	if got := driver.attempts.Load(); got < 2 {
		t.Fatalf("driver attempts = %d, want a restart", got)
	}
	if sink.has(func(ev Event) bool { return ev.Type == EventFatal && ev.AgentID == agentID }) {
		t.Fatalf("oversized frame exhausted the restart budget unexpectedly: %s", describeEvents(sink.all()))
	}
	if _, err := m.Send(ctx, agentID, "after restart", ModeFollowup); err != nil {
		t.Fatalf("Send after restart: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
	})
}

// TestDriverReaderFailureRestarts covers a read error and a premature EOF on
// the driver frame stream while the driver itself keeps running. Both must be
// reported as driver failures and go through the existing restart path.
func TestDriverReaderFailureRestarts(t *testing.T) {
	for _, tc := range []struct {
		name string
		eof  bool
	}{
		{"read error", false},
		{"premature EOF", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver := &stdoutFailureDriver{eof: tc.eof}
			m := newReaderTestManager(t, func(string, adapterproto.Config) (adapterproto.Driver, error) {
				return driver, nil
			})
			sink := newEventSink(m)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			const agentID = "ag-reader-failure"
			if err := m.Spawn(ctx, specFor("codex", agentID)); err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			sink.waitFor(t, 5*time.Second, func(ev Event) bool {
				return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "restarting"
			})
			eventually(t, 5*time.Second, func() bool {
				state, err := m.State(agentID)
				return err == nil && state == StateIdle
			})
			if got := driver.attempts.Load(); got < 2 {
				t.Fatalf("driver attempts = %d, want a restart after reader exit", got)
			}
			if sink.has(func(ev Event) bool {
				return ev.Type == EventStatus && ev.AgentID == agentID && ev.Status == "error"
			}) {
				t.Fatalf("restartable driver reader failure pinned terminal status=error: %s", describeEvents(sink.all()))
			}
			if _, err := m.Send(ctx, agentID, "after restart", ModeFollowup); err != nil {
				t.Fatalf("Send after restart: %v", err)
			}
			sink.waitFor(t, 5*time.Second, func(ev Event) bool {
				return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
			})
		})
	}
}

// TestDriverStopDoesNotReportReaderFailure guards the normal stop path: the
// driver frame stream necessarily ends via EOF/closed pipe during stop, which
// must not be reported as an unexpected driver failure or trigger a restart.
func TestDriverStopDoesNotReportReaderFailure(t *testing.T) {
	driver := &healthyDriver{}
	m := newReaderTestManager(t, func(string, adapterproto.Config) (adapterproto.Driver, error) {
		return driver, nil
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const agentID = "ag-clean-stop"
	if err := m.Spawn(ctx, specFor("codex", agentID)); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == agentID })
	if _, err := m.Send(ctx, agentID, "hello", ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool {
		return ev.Type == EventTurnFinished && ev.AgentID == agentID && ev.Status == "completed"
	})
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	state, err := m.State(agentID)
	if err != nil || state != StateStopped {
		t.Fatalf("state after Stop = %q (err=%v), want stopped", state, err)
	}
	time.Sleep(150 * time.Millisecond)
	if sink.has(func(ev Event) bool {
		return ev.AgentID == agentID && (ev.Type == EventFatal || (ev.Type == EventStatus && ev.Status == "restarting"))
	}) {
		t.Fatalf("normal stop reported a driver failure/restart: %s", describeEvents(sink.all()))
	}
	if got := driver.attempts.Load(); got != 1 {
		t.Fatalf("driver attempts after stop = %d, want 1", got)
	}
}
