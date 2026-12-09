package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// reply is the outcome of one deliver/send or cancel request.
type reply struct {
	ok          bool
	appliedMode Mode
	degraded    bool
	cancelled   bool
	err         error
}

// agentSupervisor owns the lifecycle of one runtime agent: spawn (DSH Host
// process or in-process driver + external agent process), ready handshake,
// restart with backoff, delivery/cancel forwarding and stop.
type agentSupervisor struct {
	m    *Manager
	spec AgentSpec
	log  *slog.Logger

	token   string
	dir     string // <data>/agents/<id>
	workDir string
	dshHome string

	mu         sync.Mutex
	state      State
	session    string
	generation int
	stopping   bool
	started    bool
	prepared   bool

	proc         *os.Process
	driverIn     io.WriteCloser
	driverCancel context.CancelFunc
	conn         *dshConn
	pending      map[string]chan reply

	readyCh   chan struct{}
	readyOnce sync.Once
	readyErr  error

	endedCh   chan struct{}
	endedOnce sync.Once
	lastErr   error

	runReadyCh chan struct{}
	stopCh     chan struct{}
	stopOnce   sync.Once

	writeMu sync.Mutex // serializes command writes to the driver pipe
}

func newSupervisor(m *Manager, spec AgentSpec) *agentSupervisor {
	dir := filepath.Join(m.dataDir, "agents", spec.AgentID)
	token := spec.Env[spec.TokenEnv]
	if token == "" {
		token = spec.Env["AG_AGENT_TOKEN"]
	}
	workDir := spec.Cwd
	if workDir == "" {
		workDir = filepath.Join(dir, "work")
	}
	logger := m.log.With("agent", spec.AgentID, "runtime", spec.Runtime)
	return &agentSupervisor{
		m:          m,
		spec:       spec,
		log:        logger,
		token:      token,
		dir:        dir,
		workDir:    workDir,
		dshHome:    filepath.Join(dir, "dsh-home"),
		state:      StateSpawning,
		pending:    make(map[string]chan reply),
		readyCh:    make(chan struct{}),
		endedCh:    make(chan struct{}),
		runReadyCh: make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		session:    spec.SessionID,
	}
}

// start launches the supervisor loop and waits until the runtime is ready.
func (s *agentSupervisor) start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return s.waitReady(ctx)
	}
	s.started = true
	s.state = StateSpawning
	s.mu.Unlock()

	go s.run()

	return s.waitReady(ctx)
}

// waitReady blocks until the next ready handshake, terminal failure or ctx.
func (s *agentSupervisor) waitReady(ctx context.Context) error {
	timeout := time.NewTimer(s.m.deps.ReadyTimeout)
	defer timeout.Stop()
	select {
	case <-s.readyCh:
		s.mu.Lock()
		err := s.readyErr
		s.mu.Unlock()
		return err
	case <-s.endedCh:
		s.mu.Lock()
		err := s.lastErr
		s.mu.Unlock()
		if err == nil {
			err = newError(CodeSpawnFailed, true, "runtime for agent %s exited before ready", s.spec.AgentID)
		}
		return err
	case <-ctx.Done():
		return newError(CodeReadyTimeout, true, "waiting for agent %s runtime ready: %v", s.spec.AgentID, ctx.Err())
	case <-timeout.C:
		return newError(CodeReadyTimeout, true, "agent %s runtime not ready within %s", s.spec.AgentID, s.m.deps.ReadyTimeout)
	}
}

// run is the supervision loop: it executes the runtime until it exits, then
// restarts it with exponential backoff (resuming the session) until RestartMax
// consecutive failures.
func (s *agentSupervisor) run() {
	defer s.markEnded()
	attempts := 0
	backoff := s.m.deps.RestartBackoff
	for {
		if s.isStopping() || s.m.isClosed() {
			s.setState(StateStopped)
			return
		}
		err := s.runOnce()
		s.failPending(newError(CodeTurnFailed, true, "agent %s runtime exited before acknowledging the request: %v", s.spec.AgentID, err))
		if s.isStopping() || s.m.isClosed() {
			s.setState(StateStopped)
			return
		}
		if errors.Is(err, context.Canceled) {
			s.setState(StateStopped)
			return
		}
		attempts++
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		if attempts > s.m.deps.RestartMax {
			code := CodeSpawnFailed
			retryable := false
			if IsCode(err, CodeReadyTimeout) {
				code = CodeReadyTimeout
				retryable = true
			}
			fatal := newError(code, retryable, "agent %s runtime failed %d times, giving up: %v", s.spec.AgentID, attempts, err)
			s.log.Error("runtime giving up after restart limit", "attempts", attempts, "error", err)
			s.setState(StateCrashed)
			s.failReady(fatal)
			s.m.emit(Event{Type: EventFatal, AgentID: s.spec.AgentID, Error: fatal.Error()})
			return
		}
		s.log.Warn("runtime crashed; restarting", "attempt", attempts, "backoff", backoff, "error", err)
		s.setState(StateSpawning)
		s.m.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "restarting", Error: errString(err)})
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-s.stopCh:
			timer.Stop()
			s.setState(StateStopped)
			return
		case <-s.m.rootCtx.Done():
			timer.Stop()
			s.setState(StateStopped)
			return
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (s *agentSupervisor) runOnce() error {
	s.mu.Lock()
	s.runReadyCh = make(chan struct{}, 1)
	runtimeKind := s.spec.Runtime
	s.mu.Unlock()
	switch runtimeKind {
	case "dsh":
		return s.runOnceDSH()
	case "fake":
		return s.runOnceFake()
	default:
		return s.runOnceDriver()
	}
}

func (s *agentSupervisor) markEnded() { s.endedOnce.Do(func() { close(s.endedCh) }) }

func (s *agentSupervisor) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateStopped || s.state == StateCrashed {
		return false
	}
	return true
}

func (s *agentSupervisor) currentState() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *agentSupervisor) setState(state State) {
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
}

func (s *agentSupervisor) currentSessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

func (s *agentSupervisor) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

func (s *agentSupervisor) failReady(err error) {
	s.readyOnce.Do(func() {
		s.mu.Lock()
		s.readyErr = err
		s.mu.Unlock()
		close(s.readyCh)
	})
}

func (s *agentSupervisor) setPrepared() {
	s.mu.Lock()
	s.prepared = true
	s.mu.Unlock()
}

func (s *agentSupervisor) isPrepared() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prepared
}

// handleReady runs on the first (and every subsequent reconnect) ready
// handshake. It is idempotent: the first ready closes readyCh, later ones are
// reported as status events so the hub can re-render agent state.
func (s *agentSupervisor) handleReady(sessionID string, resumed bool, runtimeName string) {
	first := false
	s.readyOnce.Do(func() {
		first = true
		close(s.readyCh)
	})
	s.mu.Lock()
	if sessionID != "" {
		s.session = sessionID
	}
	s.state = StateIdle
	session := s.session
	s.mu.Unlock()

	if resumed {
		s.log.Info("runtime resumed session", "runtime", runtimeName, "session", session)
	}
	if first {
		s.m.emit(Event{Type: EventReady, AgentID: s.spec.AgentID, Status: "ready"})
	} else {
		s.m.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "ready"})
	}
}

// ---------------------------------------------------------------------------
// Request/response plumbing
// ---------------------------------------------------------------------------

func (s *agentSupervisor) addPending() (string, chan reply) {
	rid := newRequestID()
	ch := make(chan reply, 1)
	s.mu.Lock()
	s.pending[rid] = ch
	s.mu.Unlock()
	return rid, ch
}

func (s *agentSupervisor) removePending(rid string) {
	s.mu.Lock()
	delete(s.pending, rid)
	s.mu.Unlock()
}

func (s *agentSupervisor) completePending(rid string, rep reply) {
	if rid == "" {
		return
	}
	s.mu.Lock()
	ch := s.pending[rid]
	delete(s.pending, rid)
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- rep:
		default:
		}
	}
}

func (s *agentSupervisor) failPending(err error) {
	s.mu.Lock()
	pending := s.pending
	s.pending = make(map[string]chan reply)
	s.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- reply{err: err}:
		default:
		}
	}
}

func (s *agentSupervisor) waitReply(ctx context.Context, ch chan reply) (reply, error) {
	timer := time.NewTimer(s.m.deps.RequestTimeout)
	defer timer.Stop()
	select {
	case rep := <-ch:
		return rep, rep.err
	case <-ctx.Done():
		return reply{}, newError(CodeDeliverTimeout, true, "agent %s did not acknowledge in time: %v", s.spec.AgentID, ctx.Err())
	case <-timer.C:
		return reply{}, newError(CodeDeliverTimeout, true, "agent %s did not acknowledge within %s", s.spec.AgentID, s.m.deps.RequestTimeout)
	case <-s.endedCh:
		return reply{}, newError(CodeTurnFailed, true, "agent %s runtime exited while waiting for acknowledgement", s.spec.AgentID)
	}
}

// send dispatches one delivery to the runtime appropriate for this agent
// (in-process driver for codex/claude/pi; socket/plugin for DSH).
func (s *agentSupervisor) send(ctx context.Context, text string, mode Mode) (Mode, error) {
	if text == "" {
		return "", newError(CodeUnsupportedMode, false, "empty message text")
	}
	switch s.spec.Runtime {
	case "dsh":
		return s.sendDSH(ctx, text, mode)
	case "fake":
		return s.sendFake(ctx, text, mode)
	default:
		return s.sendDriver(ctx, text, mode)
	}
}

func (s *agentSupervisor) cancel(ctx context.Context) error {
	switch s.spec.Runtime {
	case "dsh":
		return s.cancelDSH(ctx)
	case "fake":
		return nil
	default:
		return s.cancelDriver(ctx)
	}
}

// stop gracefully stops the agent: it signals the run loop, which terminates
// the process tree, and waits for shutdown (SIGKILL after the grace period).
func (s *agentSupervisor) stop(ctx context.Context, grace time.Duration) error {
	s.mu.Lock()
	if s.state == StateStopped || s.state == StateCrashed {
		s.mu.Unlock()
		return nil
	}
	s.stopping = true
	s.state = StateStopping
	proc := s.proc
	conn := s.conn
	s.mu.Unlock()
	s.stopOnce.Do(func() { close(s.stopCh) })

	// In-process drivers (D2 v0.3): cancel the driver context; it kills its
	// external agent process and returns. The supervisor's run loop then exits.
	s.cancelDriverRuntime()

	// The DSH plugin has no hub→plugin stop frame (D2 §3.1); the process group
	// termination below is the contract.
	if conn != nil {
		_ = conn.write(&dshFrame{Type: "error", Error: &adapterproto.Error{Code: CodeStopped, Message: "hub is stopping this agent"}})
	}
	if proc != nil {
		signalProcess(proc.Pid, syscall.SIGTERM)
	}

	ended := make(chan struct{})
	go func() {
		select {
		case <-s.endedCh:
		case <-time.After(grace):
			if proc != nil {
				signalProcess(proc.Pid, syscall.SIGKILL)
			}
		}
		close(ended)
	}()
	select {
	case <-s.endedCh:
		s.setState(StateStopped)
		return nil
	case <-ended:
		select {
		case <-s.endedCh:
			s.setState(StateStopped)
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-ctx.Done():
		if proc != nil {
			signalProcess(proc.Pid, syscall.SIGKILL)
		}
		return ctx.Err()
	}
}

// setProc records the running process and updates the pid file.
func (s *agentSupervisor) setProc(proc *os.Process, pidName string) {
	s.mu.Lock()
	s.proc = proc
	s.mu.Unlock()
	if proc != nil && pidName != "" {
		_ = writeFileAtomic(filepath.Join(s.dir, pidName), []byte(strconv.Itoa(proc.Pid)), 0o600)
	}
}

func (s *agentSupervisor) clearProc(pidName string) {
	s.mu.Lock()
	s.proc = nil
	s.mu.Unlock()
	if pidName != "" {
		_ = os.Remove(filepath.Join(s.dir, pidName))
	}
}

// terminateProcessGroup stops the supervised process tree and waits for the
// caller's wait channel (cmd.Wait) with a bounded grace period.
func (s *agentSupervisor) terminateProcessGroup(pid int, waitCh <-chan error, grace time.Duration) {
	if pid <= 0 {
		return
	}
	signalProcess(pid, syscall.SIGTERM)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-waitCh:
		return
	case <-timer.C:
	}
	signalProcess(pid, syscall.SIGKILL)
	select {
	case <-waitCh:
	case <-time.After(2 * time.Second):
	}
}

// getConn returns the current DSH plugin connection (nil when disconnected).
func (s *agentSupervisor) getConn() *dshConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

// detachConn drops conn if it is still the active one, failing in-flight
// requests so the hub sees an actionable delivery-unknown error.
func (s *agentSupervisor) detachConn(conn *dshConn) {
	s.mu.Lock()
	if s.conn == conn {
		s.conn = nil
	}
	stopping := s.stopping
	s.mu.Unlock()
	conn.close()
	if !stopping {
		s.log.Warn("dsh plugin disconnected")
		s.m.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "disconnected"})
		s.failPending(newError(CodeDeliverTimeout, true, "dsh plugin disconnected before acknowledging the request (delivery unknown)"))
	}
}

// attachConn binds a freshly authenticated plugin connection to this agent,
// replacing (and closing) a previous connection from an older Host generation.
func (s *agentSupervisor) attachConn(conn *dshConn) {
	s.mu.Lock()
	old := s.conn
	s.conn = conn
	s.mu.Unlock()
	if old != nil && old != conn {
		old.close()
	}
}

// eventData helpers ---------------------------------------------------------

func dataString(data map[string]any, keys ...string) string {
	for _, key := range keys {
		v, ok := data[key]
		if !ok {
			continue
		}
		switch value := v.(type) {
		case string:
			if value != "" {
				return value
			}
		case fmt.Stringer:
			return value.String()
		case nil:
			continue
		default:
			return fmt.Sprint(value)
		}
	}
	return ""
}

func normalizeEventName(name string) string {
	switch name {
	case "turn.start", "turn.started":
		return "turn.started"
	case "turn.end", "turn.finished":
		return "turn.finished"
	case "text", "turn.text":
		return "text"
	default:
		return name
	}
}

// handleRuntimeEvent maps one normalized runtime event into a Port event. Both
// the DSH plugin and the adapter processes use the same D2 §1.2.1 shapes.
func (s *agentSupervisor) handleRuntimeEvent(name string, data map[string]any, flat *dshFrame) {
	if data == nil {
		data = map[string]any{}
	}
	flatString := func(keys ...string) string {
		if flat == nil {
			return ""
		}
		for _, key := range keys {
			switch key {
			case "reason":
				if value, ok := anyString(flat.Reason); ok {
					return value
				}
			case "status":
				if flat.Status != "" {
					return flat.Status
				}
			case "sessionId":
				if flat.SessionID != "" {
					return flat.SessionID
				}
			case "turnId":
				if value, ok := anyString(flat.Turn); ok {
					return value
				}
			case "durationMs":
				if flat.DurationMs > 0 {
					return strconv.FormatInt(flat.DurationMs, 10)
				}
			}
		}
		return ""
	}
	turnID := dataString(data, "turnId", "turn")
	if turnID == "" {
		turnID = flatString("turnId")
	}
	switch normalizeEventName(name) {
	case "turn.started":
		s.setState(StateRunning)
		s.m.emit(Event{Type: EventTurnStarted, AgentID: s.spec.AgentID, TurnID: turnID})
	case "turn.finished":
		s.setState(StateIdle)
		reason := dataString(data, "reason")
		if reason == "" {
			reason = flatString("reason")
		}
		s.m.emit(Event{Type: EventTurnFinished, AgentID: s.spec.AgentID, TurnID: turnID, Status: reason})
	case "status":
		status := dataString(data, "status")
		if status == "" {
			status = flatString("status")
		}
		switch status {
		case "running", "active":
			s.setState(StateRunning)
		case "idle":
			s.setState(StateIdle)
		}
		detail := dataString(data, "reason")
		if detail == "" {
			detail = dataString(data, "message")
		}
		s.m.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: status, Error: detail})
	case "text":
		if !s.m.deps.EmitAssistantText {
			return // D2 §8: assistant text is off by default
		}
		text := dataString(data, "text")
		if text == "" {
			return
		}
		s.m.emit(Event{Type: EventTurnText, AgentID: s.spec.AgentID, TurnID: turnID, Text: text})
	case "error":
		code := dataString(data, "code")
		message := dataString(data, "message")
		s.m.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "error", Error: strings.TrimSpace(code + ": " + message)})
	default:
		s.log.Debug("ignoring runtime event", "event", name)
	}
}

func anyString(v any) (string, bool) {
	switch value := v.(type) {
	case string:
		if value != "" {
			return value, true
		}
	case map[string]any:
		if kind := dataString(value, "kind", "reason", "status"); kind != "" {
			return kind, true
		}
	case fmt.Stringer:
		return value.String(), true
	case nil:
		return "", false
	default:
		return fmt.Sprint(value), true
	}
	return "", false
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// sanitizedEnv copies the process environment minus agent/runtime-specific
// variables that must not leak between agents (D2 §6 env whitelist spirit).
func sanitizedEnv(extra map[string]string) []string {
	blocked := func(key string) bool {
		switch {
		case strings.HasPrefix(key, "AG_"):
			return true
		case key == "DSH_HOME", key == "DSH_AGENTS_HOME", key == "DSH_PROFILE", key == "DSH_PROFILE_DIR", key == "DSH_AGENT_PRESET":
			return true
		}
		return false
	}
	env := make([]string, 0, len(os.Environ())+len(extra))
	seen := make(map[string]bool, len(extra))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || blocked(key) {
			continue
		}
		if _, override := extra[key]; override {
			continue
		}
		env = append(env, entry)
	}
	keys := make([]string, 0, len(extra))
	for key := range extra {
		keys = append(keys, key)
	}
	sortStrings(keys)
	for _, key := range keys {
		env = append(env, key+"="+extra[key])
		seen[key] = true
	}
	_ = seen
	return env
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
