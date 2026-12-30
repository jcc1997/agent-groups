package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/platform/obs"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters"
	"agent-groups/internal/runtime/adapters/opencode"
)

// ---------------------------------------------------------------------------
// In-process drivers (D2 v0.3 §1.1/§1.2): codex / claude / pi drivers are
// library code running as one goroutine per agent inside the hub process. The
// manager and the driver exchange the normalized JSONL frames over an io.Pipe
// pair; the driver spawns and supervises the external agent process itself.
// There is no adapter subprocess, no adapter pid file and no adapter stdio
// process pipe.
// ---------------------------------------------------------------------------

// driverConfig builds the in-memory driver config from the agent spec, and the
// on-disk copy used for diagnostics (D2 §4; secrets stay out of the file).
func (s *agentSupervisor) driverConfig() adapterproto.Config {
	env := make(map[string]string, len(s.spec.Env)+1)
	for key, value := range s.spec.Env {
		env[key] = value
	}
	// The driver runs inside the hub process; it needs the agent directory to
	// place the external agent-process pid file and diagnostics.
	env["AG_AGENT_DIR"] = s.dir
	limits := adapterproto.Limits{FollowupQueueMax: 20}
	if s.spec.Runtime == adapters.RuntimeOpencode {
		// OpenCode applies an inactivity-based turn timeout with its own
		// default idle budget and ceiling (see opencode.DefaultTurnTimeout /
		// MaxTurnTimeout). The other drivers have no default whole-turn
		// wall-clock timeout; only an explicit spec.TurnTimeoutMs opts in.
		limits.TurnIdleTimeoutMs = int(opencode.DefaultTurnTimeout / time.Millisecond)
	}
	if s.spec.TurnTimeoutMs > 0 {
		limits.TurnIdleTimeoutMs = s.spec.TurnTimeoutMs
	}
	if s.spec.FollowupQueueMax > 0 {
		limits.FollowupQueueMax = s.spec.FollowupQueueMax
	}
	agentSpec := s.spec.AgentSpec
	agentSpec.SessionID = s.currentSessionID()
	agentSpec.SystemPrompt = effectiveInstructions(s.spec)
	return adapterproto.Config{
		AgentSpec:    agentSpec,
		Cwd:          s.runtimeCwd(),
		MCP:          adapterproto.MCP{URL: s.spec.MCPURL, TokenEnv: s.spec.TokenEnv},
		Limits:       limits,
		Env:          env,
		WorktreePath: s.spec.WorktreePath,
	}
}

// prepareDriver writes the per-agent config file (D2 §4, 0600) and returns the
// in-memory config. The file omits the Env map (json:"-"), so no token or
// credential ever lands on disk.
func (s *agentSupervisor) prepareDriver() (adapterproto.Config, error) {
	for _, dir := range []string{s.dir, s.workDir, s.runtimeCwd()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return adapterproto.Config{}, newError(CodeSpawnFailed, true, "create agent dir %s: %v", dir, err)
		}
	}
	cfg := s.driverConfig()
	path := filepath.Join(s.dir, "adapter-config.json")
	if err := writeJSONLine(path, cfg); err != nil {
		return adapterproto.Config{}, newError(CodeSpawnFailed, false, "write adapter config: %v", err)
	}
	return cfg, nil
}

// runOnceDriver runs one driver goroutine to completion. It returns an error
// when the driver failed (the supervision loop decides about restart/backoff)
// and errStopped when the supervisor is shutting down.
func (s *agentSupervisor) runOnceDriver() error {
	cfg, err := s.prepareDriver()
	if err != nil {
		return err
	}
	driver, err := s.m.newDriver(s.spec.Runtime, cfg)
	if err != nil {
		return newError(CodeSpawnFailed, false, "%s driver init failed: %v", s.spec.Runtime, err)
	}

	inR, inW := io.Pipe()   // manager → driver
	outR, outW := io.Pipe() // driver → manager

	logPath := s.m.adapterLogPath(s.spec.AgentID)
	logWriter, err := obs.NewRotatingWriterWithRotation(logPath, obs.LogRotation{})
	if err != nil {
		_ = inW.Close()
		_ = outW.Close()
		return newError(CodeSpawnFailed, true, "open adapter log: %v", err)
	}

	driverCtx, cancelDriver := context.WithCancel(s.m.rootCtx)
	s.mu.Lock()
	s.driverIn = inW
	s.driverCancel = cancelDriver
	s.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		var runErr error
		defer func() {
			// Contain a driver panic: it must never take the hub down
			// (D2 v0.3 §1.1.1). The adapters also self-recover to kill the agent
			// process; this is the last-resort boundary.
			if recovered := recover(); recovered != nil {
				runErr = fmt.Errorf("%s driver panic: %v", s.spec.Runtime, recovered)
			}
			// Publish the result before closing stdout so that when the frame
			// reader observes EOF it can still see the normal driver result.
			done <- runErr
			_ = outW.Close()
		}()
		runErr = driver.Run(driverCtx, inR, outW, logWriter)
	}()

	readerResult := make(chan error, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		readerResult <- s.readDriverFrames(outR)
	}()

	s.log.Info("in-process runtime driver started", "runtime", s.spec.Runtime)
	_ = s.writeRunStatus()

	finish := func() {
		cancelDriver()
		s.mu.Lock()
		s.driverIn = nil
		s.driverCancel = nil
		s.mu.Unlock()
		_ = inW.Close()
		_ = outR.Close()
		select {
		case <-readerDone:
		case <-time.After(2 * time.Second):
		}
		_ = logWriter.Close()
	}

	// stopDriver cancels the driver, closes the read side of the stdout pipe so
	// a driver blocked writing a frame fails immediately instead of hanging,
	// waits for the driver goroutine (bounded, D2 v0.3 §1.1.1) and tears down
	// the per-run resources.
	stopDriver := func() {
		s.cancelDriverRuntime()
		_ = outR.Close()
		s.shutdownDriver(done)
		finish()
	}

	select {
	case runErr := <-done:
		finish()
		return s.driverExitError(runErr, logPath)
	case rerr := <-readerResult:
		if s.isStopping() || s.m.isClosed() {
			stopDriver()
			return errStopped
		}
		if rerr == nil {
			// The frame stream ended (EOF/closed pipe) while the supervisor
			// still expected the driver to run. A normal driver exit has
			// already published `done` before closing stdout; prefer it.
			select {
			case runErr := <-done:
				finish()
				return s.driverExitError(runErr, logPath)
			default:
			}
			rerr = newError(CodeSpawnFailed, true, "%s driver for agent %s closed its stdout while still running", s.spec.Runtime, s.spec.AgentID)
		}
		// Unexpected reader exit (oversized frame, read failure or premature
		// EOF). The driver may still be running or blocked writing to the
		// abandoned pipe: cancel it, unblock its writes and wait it out so the
		// supervision loop fails pending requests and restarts it (RT-07).
		s.log.Warn("driver frame reader failed", "error", rerr)
		stopDriver()
		return rerr
	case <-s.stopCh:
		stopDriver()
		return errStopped
	case <-s.m.rootCtx.Done():
		stopDriver()
		return errStopped
	}
}

// driverExitError maps a finished driver goroutine result onto the supervision
// loop error (errStopped during normal shutdown, retryable SPAWN_FAILED
// otherwise).
func (s *agentSupervisor) driverExitError(runErr error, logPath string) error {
	if s.isStopping() || s.m.isClosed() {
		return errStopped
	}
	s.killAgentProcessFromPIDFile()
	return newError(CodeSpawnFailed, true, "%s driver for agent %s exited: %v%s", s.spec.Runtime, s.spec.AgentID, runErr, driverLogTail(logPath))
}

// shutdownDriver cancels the driver context (the adapters kill their vendor
// process and return) and waits it out. A driver that ignores cancellation is
// contained: its agent process is force-killed from the pid file and the
// supervisor stops waiting for the goroutine (D2 v0.3 §1.1.1), so the hub stays
// responsive.
func (s *agentSupervisor) shutdownDriver(done <-chan error) {
	s.cancelDriverRuntime()
	select {
	case <-done:
		s.killAgentProcessFromPIDFile()
		return
	case <-time.After(s.m.deps.StopTimeout):
		s.log.Warn("driver did not exit after cancellation; force-killing agent process", "agent", s.spec.AgentID)
		s.killAgentProcessFromPIDFile()
		select {
		case <-done:
		case <-time.After(time.Second):
			s.log.Error("driver goroutine still running after force-kill; continuing shutdown", "agent", s.spec.AgentID)
		}
	}
}

// cancelDriverRuntime cancels the current driver goroutine, if any.
func (s *agentSupervisor) cancelDriverRuntime() {
	s.mu.Lock()
	cancel := s.driverCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// killAgentProcessFromPIDFile reaps the external agent process recorded by the
// driver in <agentDir>/agent.pid. Used on driver hang/panic containment and when
// a driver exits without cleaning up its child.
func (s *agentSupervisor) killAgentProcessFromPIDFile() {
	pidPath := filepath.Join(s.dir, "agent.pid")
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return
	}
	pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
	_ = os.Remove(pidPath)
	if parseErr != nil || pid <= 0 || pid == os.Getpid() {
		return
	}
	if processTreeAlive(pid) {
		s.log.Warn("killing external agent process", "agent", s.spec.AgentID, "pid", pid)
		terminateProcess(pid, 2*time.Second)
	}
}

// readDriverFrames decodes driver → manager frames from the in-process pipe.
// A nil result means the stream reached EOF or the manager closed the pipe
// during shutdown; any other error (oversized line or read failure) is a
// driver failure the supervision loop must handle.
func (s *agentSupervisor) readDriverFrames(r io.Reader) error {
	reader := adapterproto.NewReader(r)
	reader.SetOnBadLine(func(line string, err error) {
		s.log.Debug("discarding non-frame driver output line", "error", err, "bytes", len(line))
	})
	for {
		frame, err := reader.Next()
		if err == nil {
			s.handleDriverFrame(frame)
			continue
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
			return nil
		}
		if errors.Is(err, adapterproto.ErrLineTooLong) {
			return newError(CodeDriverFrameTooLarge, true, "%s driver for agent %s frame exceeds %d bytes", s.spec.Runtime, s.spec.AgentID, adapterproto.MaxLineBytes)
		}
		return newError(CodeSpawnFailed, true, "%s driver for agent %s frame reader failed: %v", s.spec.Runtime, s.spec.AgentID, err)
	}
}

// handleDriverFrame maps one normalized driver frame onto the supervisor state
// (same frame semantics as the DSH plugin path, D2 §1.2).
func (s *agentSupervisor) handleDriverFrame(frame *adapterproto.Frame) {
	switch frame.Type {
	case "ready":
		s.setRuntimeVersion(frame.RuntimeVersion)
		if frame.Protocol != 0 && frame.Protocol != adapterproto.Protocol {
			s.recordFatal(newError(CodeProtocolMismatch, false, "driver protocol %d, hub protocol %d", frame.Protocol, adapterproto.Protocol))
			s.cancelDriverRuntime()
			return
		}
		if frame.Runtime != "" && frame.Runtime != s.spec.Runtime {
			s.log.Warn("driver runtime mismatch", "ready", frame.Runtime, "spec", s.spec.Runtime)
		}
		s.handleReady(frame.SessionID, frame.Resumed, s.spec.Runtime)
	case "send_result", "deliver_result":
		rep := reply{ok: frame.OKValue(), appliedMode: Mode(frame.Mode()), degraded: frame.Degraded != nil && *frame.Degraded, degradeReason: strings.TrimSpace(frame.DegradeReason)}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "cancel_result":
		rep := reply{ok: frame.OKValue(), cancelled: frame.Cancelled != nil && *frame.Cancelled}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "compact_result":
		// Additive capability reply (#54 C1): the adapter confirms only after
		// its runtime reports compaction finished. Older adapters never send
		// this frame, so a hub that asks them times out rather than assuming
		// success.
		rep := reply{ok: frame.OKValue()}
		if !rep.ok {
			rep.err = errorFromProto(frame.Error)
		}
		s.completePending(frame.RequestID, rep)
	case "event":
		var data map[string]any
		if len(frame.Data) > 0 {
			_ = json.Unmarshal(frame.Data, &data)
		}
		s.handleRuntimeEvent(frame.Event, data, nil, frame.Traceparent)
	case "fatal":
		err := errorFromProto(frame.Error)
		s.log.Error("driver reported a fatal error", "error", err)
		// Route through the shared runtime-error classification: a restartable
		// process-exit fatal becomes a recoverable stall, while a truly
		// non-recoverable adapter fatal still surfaces as terminal error.
		s.handleRuntimeEvent("error", map[string]any{
			"code": err.Code, "message": err.Message, "retryable": err.Retryable,
		}, nil, "")
		s.recordFatal(err)
		// The contract says the driver exits after a fatal frame; cancel its
		// context as well so a misbehaving driver still terminates cleanly.
		s.cancelDriverRuntime()
	default:
		s.log.Debug("ignoring unknown driver frame", "type", frame.Type)
	}
}

// writeDriverFrame sends one command frame to the in-process driver.
func (s *agentSupervisor) writeDriverFrame(frame *adapterproto.Inbound) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	writer := s.driverIn
	s.mu.Unlock()
	if writer == nil {
		return newError(CodeNotReady, true, "agent %s driver is not running", s.spec.AgentID)
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return newError(CodeInternal, false, "encode driver frame: %v", err)
	}
	data = append(data, '\n')
	if _, err := writer.Write(data); err != nil {
		return newError(CodeNotReady, true, "write driver frame: %v", err)
	}
	return nil
}

func (s *agentSupervisor) sendDriver(ctx context.Context, text string, mode Mode, idempotencyKey string) (DeliveryResult, error) {
	state := s.currentState()
	if state == StateSpawning || state == StateStopping || state == StateStopped || state == StateCrashed {
		return DeliveryResult{}, newError(CodeNotReady, true, "agent %s driver is %s", s.spec.AgentID, state)
	}
	rid, ch := s.addPending()
	defer s.removePending(rid)
	traceparent := traceparentFromContextValue(ctx)
	if err := s.writeDriverFrame(&adapterproto.Inbound{
		Type:           "send",
		RequestID:      rid,
		Text:           text,
		Mode:           string(mode),
		Traceparent:    traceparent,
		IdempotencyKey: idempotencyKey,
	}); err != nil {
		return DeliveryResult{}, err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return DeliveryResult{}, err
	}
	if !rep.ok {
		return DeliveryResult{}, rep.err
	}
	applied := rep.appliedMode
	if applied == "" {
		applied = mode
	}
	if applied != ModeSteer && applied != ModeFollowup {
		return DeliveryResult{}, newError(CodeProtocolMismatch, false, "driver returned unknown applied mode %q", string(applied))
	}
	return DeliveryResult{Applied: applied, Degraded: rep.degraded, DegradeReason: rep.degradeReason}, nil
}

// cancelDriverTurn sends a conditional cancel bound to expectedTurnID; the
// adapter checks it against its own active turn in the same serial handler.
func (s *agentSupervisor) cancelDriverTurn(ctx context.Context, expectedTurnID string) (bool, error) {
	rid, ch := s.addPending()
	defer s.removePending(rid)
	if err := s.writeDriverFrame(&adapterproto.Inbound{Type: "cancel", RequestID: rid, ExpectedTurnID: expectedTurnID}); err != nil {
		return false, err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return false, err
	}
	if !rep.ok {
		return false, rep.err
	}
	return rep.cancelled, nil
}

func (s *agentSupervisor) cancelDriver(ctx context.Context) error {
	rid, ch := s.addPending()
	defer s.removePending(rid)
	if err := s.writeDriverFrame(&adapterproto.Inbound{Type: "cancel", RequestID: rid}); err != nil {
		return err
	}
	rep, err := s.waitReply(ctx, ch)
	if err != nil {
		return err
	}
	if !rep.ok {
		return rep.err
	}
	return nil
}

// compactDriver sends the additive compact control frame to the in-process
// driver and waits for the adapter's compact_result. The adapter confirms only
// after the runtime reports compaction finished; a missing session, active
// turn, adapter error, or timeout comes back as an explicit error (never a
// silent success).
func (s *agentSupervisor) compactDriver(ctx context.Context) error {
	state := s.currentState()
	if state == StateSpawning || state == StateStopping || state == StateStopped || state == StateCrashed {
		return newError(CodeNotReady, true, "agent %s driver is %s", s.spec.AgentID, state)
	}
	rid, ch := s.addPending()
	defer s.removePending(rid)
	if err := s.writeDriverFrame(&adapterproto.Inbound{Type: "compact", RequestID: rid}); err != nil {
		return err
	}
	// Compaction runs asynchronously in the adapter (codex allows 3m), so wait
	// with the dedicated CompactTimeout rather than the short delivery
	// RequestTimeout. A shorter caller ctx deadline still wins.
	rep, err := s.waitReplyWithTimeout(ctx, ch, s.m.deps.CompactTimeout)
	if err != nil {
		return err
	}
	if !rep.ok {
		return rep.err
	}
	return nil
}

// driverLogTail returns a redacted, bounded tail of the per-agent driver log
// for actionable spawn/exit errors.
func driverLogTail(path string) string {
	return hostLogTail(path)
}

// writeRunStatus records the driver start in the agent dir for diagnostics.
func (s *agentSupervisor) writeRunStatus() error {
	data, err := json.Marshal(map[string]any{
		"agentId":   s.spec.AgentID,
		"runtime":   s.spec.Runtime,
		"startedAt": time.Now().UTC().Format(time.RFC3339),
		"driver":    "in-process",
	})
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, "driver.json"), data, 0o600)
}
