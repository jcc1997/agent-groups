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
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// reply is the outcome of one deliver/send or cancel request.
type reply struct {
	ok            bool
	appliedMode   Mode
	degraded      bool
	degradeReason string
	cancelled     bool
	err           error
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

	proc            *os.Process
	driverIn        io.WriteCloser
	driverCancel    context.CancelFunc
	runtimeVersion  string
	lastTraceparent string
	conn            *dshConn
	connCh          chan struct{}
	queued          int
	pending         map[string]chan reply
	currentTurnID   string

	dedupeMu    sync.Mutex
	dedupe      map[string]cachedDelivery
	dedupeOrder []string

	readyCh   chan struct{}
	readyOnce sync.Once
	readyErr  error

	endedCh   chan struct{}
	endedOnce sync.Once
	lastErr   error

	runReadyCh chan struct{}
	stopCh     chan struct{}
	stopOnce   sync.Once

	// retryableTimeoutStreak counts consecutive retryable turn timeouts for
	// this agent. It is guarded by mu: a DSH reconnect can leave an old frame
	// reader running briefly alongside the new connection's reader.
	retryableTimeoutStreak int
	// procReadyCh is the pid-record barrier for the current external Host
	// launch: ready must not be published before host.pid exists (orphan
	// cleanup depends on it). See beginProcRecord/waitProcRecorded.
	procReadyMu sync.Mutex
	procReadyCh chan struct{}

	writeMu sync.Mutex // serializes command writes to the driver pipe
	// readyMu serializes ready handshake settlement with the stop transition:
	// a ready either completes before stop() flips stopping, or observes it and
	// is ignored (RT-11). It is never held while waiting for the run loop.
	readyMu sync.Mutex
	// dshFrameMu serializes DSH plugin frame handling across connections so a
	// replaced connection's late frame cannot interleave with the current one.
	dshFrameMu sync.Mutex

	// Fake script mode (AG_FAKE_SCRIPT) per-agent wake queue and worker.
	fakeMu            sync.Mutex
	fakeQueue         []*fakeScriptWake
	fakeBusy          bool
	fakeWorkerStarted bool
	fakeWakeCh        chan struct{}
	fakeCancel        context.CancelFunc
}

// retryableTimeoutEscalationThreshold is how many consecutive retryable turn
// timeouts the supervisor tolerates before classifying the failure as a
// terminal `error` event. A retryable timeout is recoverable by definition:
// the runtime has already ended the turn and can accept the next one, so the
// hub must not persist it as a terminal error on the first occurrence
// (req_20261220T034101_2ece041d: TURN_TIMEOUT -> error -> pending delivery
// finalised failed -> cursor stuck -> room_say NOT_CAUGHT_UP).
const retryableTimeoutEscalationThreshold = 3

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
		dedupe:     make(map[string]cachedDelivery),
		connCh:     make(chan struct{}),
	}
}

// runtimeCwd returns the working directory the runtime (and the agent's own
// tools) operate in. Stage 4 remediation B2: when the application bound a
// project worktree, the runtime uses it; otherwise the legacy per-agent work dir
// is kept. The runtime never creates/clones worktrees (task-17 owns lifecycle).
func (s *agentSupervisor) runtimeCwd() string {
	if path := strings.TrimSpace(s.spec.WorktreePath); path != "" {
		return path
	}
	return s.workDir
}

// cachedDelivery is one remembered send result for requestId idempotency (lead
// ruling Q8): a retried delivery with the same requestId must not create a
// second turn and must return the same applied mode/error.
type cachedDelivery struct {
	applied       Mode
	degraded      bool
	degradeReason string
	errCode       string
	errMsg        string
	retryable     bool
	hasErr        bool
}

const requestDedupeCap = 256

// cacheableDeliveryResult reports whether a send outcome may be remembered for
// requestId dedupe. Only successfully applied deliveries are cacheable:
// failures — retryable/backpressure errors such as QUEUE_FULL, BUSY,
// DELIVER_TIMEOUT, TURN_FAILED, NOT_READY as well as terminal argument/config
// errors — were not applied, so retrying the same requestId must re-evaluate
// the runtime instead of permanently replaying a stale error. Applied successes
// stay cached so a retried delivery id never starts a second turn.
func cacheableDeliveryResult(err error) bool {
	return err == nil
}

// rememberDelivery stores the terminal applied result of one requestId, bounded
// to the last requestDedupeCap entries (oldest evicted first).
func (s *agentSupervisor) rememberDelivery(requestID string, applied Mode, err error) {
	s.rememberDeliveryResult(requestID, DeliveryResult{Applied: applied}, err)
}

func (s *agentSupervisor) rememberDeliveryResult(requestID string, res DeliveryResult, err error) {
	if requestID == "" || !cacheableDeliveryResult(err) {
		return
	}
	entry := cachedDelivery{applied: res.Applied, degraded: res.Degraded, degradeReason: res.DegradeReason}
	s.dedupeMu.Lock()
	if _, exists := s.dedupe[requestID]; exists {
		s.dedupeMu.Unlock()
		return
	}
	s.dedupe[requestID] = entry
	s.dedupeOrder = append(s.dedupeOrder, requestID)
	for len(s.dedupeOrder) > requestDedupeCap {
		oldest := s.dedupeOrder[0]
		s.dedupeOrder = s.dedupeOrder[1:]
		delete(s.dedupe, oldest)
	}
	s.dedupeMu.Unlock()
}

// lookupDelivery returns a cached terminal result for requestID.
func (s *agentSupervisor) lookupDelivery(requestID string) (Mode, error, bool) {
	res, err, ok := s.lookupDeliveryResult(requestID)
	return res.Applied, err, ok
}

func (s *agentSupervisor) lookupDeliveryResult(requestID string) (DeliveryResult, error, bool) {
	if requestID == "" {
		return DeliveryResult{}, nil, false
	}
	s.dedupeMu.Lock()
	entry, ok := s.dedupe[requestID]
	s.dedupeMu.Unlock()
	if !ok {
		return DeliveryResult{}, nil, false
	}
	if entry.hasErr {
		return DeliveryResult{}, &Error{Code: entry.errCode, Message: entry.errMsg, Retryable: entry.retryable}, true
	}
	return DeliveryResult{Applied: entry.applied, Degraded: entry.degraded, DegradeReason: entry.degradeReason}, nil, true
}

// sendWithRequestID is Send with caller-provided idempotency key (lead Q8).
func (s *agentSupervisor) sendWithRequestID(ctx context.Context, text string, mode Mode, requestID string) (Mode, error) {
	res, err := s.sendWithRequestIDResult(ctx, text, mode, requestID)
	return res.Applied, err
}

// sendWithRequestIDResult is sendWithRequestID carrying the additive applied
// mode / degraded metadata reported by the runtime.
func (s *agentSupervisor) sendWithRequestIDResult(ctx context.Context, text string, mode Mode, requestID string) (DeliveryResult, error) {
	if res, err, ok := s.lookupDeliveryResult(requestID); ok {
		s.log.Info("duplicate delivery requestId; returning cached result", "requestId", requestID, "applied", res.Applied)
		return res, err
	}
	traceparent := s.m.traceparentFromContext(ctx)
	s.setLastTraceparent(traceparent)
	spanCtx, span := s.m.startSpan(ctx, "runtime.send", map[string]any{
		"agent.id":    s.spec.AgentID,
		"runtime":     s.spec.Runtime,
		"delivery.id": requestID,
		"mode":        string(mode),
	})
	if spanCtx != nil {
		ctx = spanCtx
	}
	if traceparent != "" {
		ctx = context.WithValue(ctx, traceparentContextKey{}, traceparent)
	}
	res, err := s.sendResult(ctx, text, mode, requestID)
	endAttrs := map[string]any{
		"degraded": res.Degraded || (res.Applied != "" && res.Applied != mode),
		"outcome":  "ok",
	}
	if err != nil {
		endAttrs["outcome"] = "error"
		endAttrs["error.code"] = CodeOf(err)
	}
	span.End(endAttrs)
	s.rememberDeliveryResult(requestID, res, err)
	return res, err
}

// setRuntimeVersion records the vendor runtime version reported by the ready
// handshake (or probed by the manager for DSH).
func (s *agentSupervisor) setRuntimeVersion(version string) {
	version = strings.TrimSpace(version)
	if version == "" {
		return
	}
	s.mu.Lock()
	s.runtimeVersion = version
	s.mu.Unlock()
}

func (s *agentSupervisor) currentRuntimeVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runtimeVersion
}

// setLastTraceparent records the W3C traceparent of the delivery currently being
// processed; runtime events emitted for that turn are tagged with it so the app
// can write one trace id in the turn record (obs-shape §3/§4).
func (s *agentSupervisor) setLastTraceparent(traceparent string) {
	if traceparent == "" {
		return
	}
	s.mu.Lock()
	s.lastTraceparent = traceparent
	s.mu.Unlock()
}

func (s *agentSupervisor) currentTraceparent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastTraceparent
}

// waitForConn blocks until a DSH plugin connection is bound or the grace period
// expires. Used by sendDSH to queue deliveries while the plugin is disconnected
// (D2 §5 失败恢复矩阵: 断线期间投递排队).
func (s *agentSupervisor) waitForConn(ctx context.Context, grace time.Duration) error {
	if conn := s.getConn(); conn != nil {
		return nil
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	for {
		s.mu.Lock()
		conn := s.conn
		wait := s.connCh
		s.mu.Unlock()
		if conn != nil {
			return nil
		}
		select {
		case <-wait:
		case <-timer.C:
			return newError(CodeDeliverTimeout, true, "dsh plugin did not reconnect within %s", grace)
		case <-ctx.Done():
			return newError(CodeDeliverTimeout, true, "delivery cancelled while dsh plugin was disconnected: %v", ctx.Err())
		case <-s.endedCh:
			return newError(CodeTurnFailed, true, "runtime exited while waiting for the dsh plugin to reconnect")
		}
	}
}

// emit publishes one normalized event, filling the additive D5 fields
// (agent id/session/runtime version/traceparent) so the app does not need extra
// Manager calls when writing turn records.
func (s *agentSupervisor) emit(ev Event) {
	if ev.AgentID == "" {
		ev.AgentID = s.spec.AgentID
	}
	if ev.SessionID == "" {
		ev.SessionID = s.currentSessionID()
	}
	if ev.RuntimeVersion == "" {
		ev.RuntimeVersion = s.currentRuntimeVersion()
	}
	if ev.Traceparent == "" {
		ev.Traceparent = s.currentTraceparent()
	}
	s.m.emit(ev)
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

	// Skills/prompt hot reload (skills v2 contract §6): the app reloads a running
	// niuma as Stop then Spawn with the new AgentSpec. Each new supervisor owns a
	// fresh spec, so render the prompt artifacts from THAT spec before the runtime
	// starts; this also covers the in-process fake runtime (previously only
	// driver/DSH spawns wrote artifacts). Rendering here guarantees artifacts are
	// never stale after a successful reload, even if the runtime later fails to
	// start (the failed start must not leave the previous spec's prompt visible).
	if err := s.syncPromptArtifacts(); err != nil {
		s.mu.Lock()
		s.state = StateCrashed
		s.mu.Unlock()
		s.failReady(err)
		s.markEnded()
		return err
	}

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
		// The runtime ended (crash/exit) while a turn was in flight. Some
		// adapters report turn.end on their own; when they do not (DSH host
		// crash, pi child exit, ...) synthesize the missing terminal event so
		// the Hub status and Node turnActive converge instead of staying stuck
		// in running/busy.
		s.endInterruptedTurn()
		// Non-retryable contract/compat failures fail fast instead of burning the
		// restart budget (e.g. an unsupported dsh version, lead ruling Q5).
		if IsCode(err, CodeRuntimeVersionUnsupported) {
			s.setState(StateCrashed)
			s.failReady(err)
			s.emit(Event{Type: EventFatal, AgentID: s.spec.AgentID, Error: errString(err)})
			return
		}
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
			s.emit(Event{Type: EventFatal, AgentID: s.spec.AgentID, Error: fatal.Error()})
			return
		}
		s.log.Warn("runtime crashed; restarting", "attempt", attempts, "backoff", backoff, "error", err)
		s.setState(StateSpawning)
		s.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "restarting", Error: errString(err)})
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

// endInterruptedTurn synthesizes a terminal turn event after runOnce returned
// an error while a turn was still active. The Hub and Node both derive their
// busy/idle state from turn events; without this, a crash that produced no
// adapter turn.end leaves Hub status=running and Node turnActive=true forever.
func (s *agentSupervisor) endInterruptedTurn() {
	if s.isStopping() || s.m.isClosed() {
		return
	}
	s.mu.Lock()
	if s.state != StateRunning {
		s.mu.Unlock()
		return
	}
	turnID := s.currentTurnID
	s.currentTurnID = ""
	s.retryableTimeoutStreak = 0
	s.mu.Unlock()
	s.setState(StateIdle)
	s.emit(Event{Type: EventTurnFinished, AgentID: s.spec.AgentID, TurnID: turnID, Status: "error"})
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

// alive reports whether this supervisor still has a live run generation that
// Manager.Spawn may reuse: started, not stopping, not in a terminal state and
// its supervision loop has not ended. A stopped/crashed/stopping supervisor or
// one whose run loop already exited must be replaced rather than reused.
func (s *agentSupervisor) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopping {
		return false
	}
	switch s.state {
	case StateStopping, StateStopped, StateCrashed:
		return false
	}
	select {
	case <-s.endedCh:
		return false
	default:
		return true
	}
}

func (s *agentSupervisor) currentState() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// terminalLocked reports whether the supervisor is in a final lifecycle state.
// Callers must hold s.mu.
func (s *agentSupervisor) terminalLocked() bool {
	return s.state == StateStopped || s.state == StateCrashed
}

// setStateLocked applies the terminal-state guard. Callers must hold s.mu.
// Terminal states are final for this supervisor instance: a late runtime event
// (e.g. turn.finished from the reader goroutine after stop() returned) must
// not revive a stopped/crashed agent back to idle or running.
func (s *agentSupervisor) setStateLocked(state State) {
	if s.terminalLocked() && state != StateStopped && state != StateCrashed {
		return
	}
	s.state = state
}

func (s *agentSupervisor) setState(state State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setStateLocked(state)
}

// readyRejectedLocked reports whether a ready handshake must be ignored: the
// supervisor is stopping or already terminal. Callers must hold s.mu.
func (s *agentSupervisor) readyRejectedLocked() bool {
	if s.stopping {
		return true
	}
	switch s.state {
	case StateStopping, StateStopped, StateCrashed:
		return true
	}
	return false
}

// canAcceptReady reports whether a plugin/driver ready handshake may attach
// and settle this supervisor.
func (s *agentSupervisor) canAcceptReady() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.readyRejectedLocked()
}

func (s *agentSupervisor) currentSessionID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

func (s *agentSupervisor) currentTurnIDValue() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentTurnID
}

func (s *agentSupervisor) activeTurnInfo() (active bool, turnID string, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == StateRunning, s.currentTurnID, true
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
	// Fast reject before waiting on any barrier: a ready handshake for a
	// stopping or terminal supervisor must never publish ready/session or
	// release waitReady (RT-11).
	s.mu.Lock()
	rejected := s.readyRejectedLocked()
	s.mu.Unlock()
	if rejected {
		s.log.Debug("ignoring ready handshake for stopping or terminal supervisor", "agent", s.spec.AgentID, "runtime", runtimeName)
		return
	}
	// A DSH Host can report ready before the launching goroutine recorded its
	// pid file. Never publish ready (or release waitReady) before the process
	// record exists: orphan cleanup and the host.pid contract depend on it.
	if runtimeName == "dsh" {
		s.waitProcRecorded()
	}
	// Serialize settlement with stop(): holding readyMu across the state change
	// and event emission guarantees a ready either finishes before stop begins
	// or observes stopping/terminal below and is dropped. stop() only takes
	// readyMu for its state transition, never while waiting for the run loop.
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	// Publish the session/state BEFORE releasing waitReady: callers of
	// Spawn()/Manager.SessionID() may read the session as soon as readyCh is
	// closed (observed as a flaky "" → session race on a restarted driver).
	s.mu.Lock()
	if s.readyRejectedLocked() {
		s.mu.Unlock()
		s.log.Debug("ignoring late ready handshake for stopping or terminal supervisor", "agent", s.spec.AgentID, "runtime", runtimeName)
		return
	}
	if sessionID != "" {
		s.session = sessionID
	}
	// Reconcile instead of clobbering: a reconnect ready must not overwrite an
	// active turn's running state (the turn events own running → idle). Only a
	// non-running lifecycle state settles to idle here, through the same
	// terminal guard as every other transition.
	settledIdle := false
	if s.state != StateRunning {
		s.setStateLocked(StateIdle)
		settledIdle = true
	}
	session := s.session
	s.mu.Unlock()

	first := false
	s.readyOnce.Do(func() {
		first = true
		close(s.readyCh)
	})

	if resumed {
		s.log.Info("runtime resumed session", "runtime", runtimeName, "session", session)
	}
	if first {
		s.emit(Event{Type: EventReady, AgentID: s.spec.AgentID, Status: "ready"})
		return
	}
	s.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "ready"})
	if settledIdle {
		// A restart/reconnect settled the supervisor back to idle. The ready
		// status above keeps the existing reconnect signal, but the Hub only
		// persists real agent statuses, so also report idle to converge a
		// status left running/stalled by the crash (RT-05). A reconnect while
		// a turn is still running (settledIdle=false) emits only "ready".
		s.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "idle"})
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
	failPendingReplies(pending, err)
}

// failPendingReplies settles the already-detached pending request channels.
func failPendingReplies(pending map[string]chan reply, err error) {
	for _, ch := range pending {
		select {
		case ch <- reply{err: err}:
		default:
		}
	}
}

func (s *agentSupervisor) waitReply(ctx context.Context, ch chan reply) (reply, error) {
	return s.waitReplyWithTimeout(ctx, ch, s.m.deps.RequestTimeout)
}

// waitReplyWithTimeout is waitReply with a caller-chosen upper bound (e.g.
// Compact uses CompactTimeout instead of the short delivery RequestTimeout).
// The caller's ctx deadline still wins when it is shorter.
func (s *agentSupervisor) waitReplyWithTimeout(ctx context.Context, ch chan reply, timeout time.Duration) (reply, error) {
	if timeout <= 0 {
		timeout = s.m.deps.RequestTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case rep := <-ch:
		return rep, rep.err
	case <-ctx.Done():
		return reply{}, newError(CodeDeliverTimeout, true, "agent %s did not acknowledge in time: %v", s.spec.AgentID, ctx.Err())
	case <-timer.C:
		return reply{}, newError(CodeDeliverTimeout, true, "agent %s did not acknowledge within %s", s.spec.AgentID, timeout)
	case <-s.endedCh:
		return reply{}, newError(CodeTurnFailed, true, "agent %s runtime exited while waiting for acknowledgement", s.spec.AgentID)
	}
}

// send dispatches one delivery and returns the applied mode only (legacy
// internal helper).
func (s *agentSupervisor) send(ctx context.Context, text string, mode Mode) (Mode, error) {
	res, err := s.sendResult(ctx, text, mode, "")
	return res.Applied, err
}

// sendResult dispatches one delivery to the runtime appropriate for this agent
// (in-process driver for codex/claude/pi; socket/plugin for DSH) and keeps the
// additive degraded metadata. idempotencyKey is the caller's stable delivery
// idempotency key (SendWithRequestID requestID; empty for legacy sends).
func (s *agentSupervisor) sendResult(ctx context.Context, text string, mode Mode, idempotencyKey string) (DeliveryResult, error) {
	if text == "" {
		return DeliveryResult{}, newError(CodeUnsupportedMode, false, "empty message text")
	}
	switch s.spec.Runtime {
	case "dsh":
		return s.sendDSH(ctx, text, mode)
	case "fake":
		applied, err := s.sendFake(ctx, text, mode)
		return DeliveryResult{Applied: applied}, err
	default:
		return s.sendDriver(ctx, text, mode, idempotencyKey)
	}
}

func (s *agentSupervisor) cancel(ctx context.Context) error {
	switch s.spec.Runtime {
	case "dsh":
		return s.cancelDSH(ctx)
	case "fake":
		return s.cancelFake(ctx)
	default:
		return s.cancelDriver(ctx)
	}
}

// cancelTurn conditionally cancels the turn identified by expectedTurnID. The
// adapter compares the identity in its own serial handler; mismatch is a
// no-op (cancelled=false). Runtimes without reliable identity (dsh plugin)
// return false without cancelling.
func (s *agentSupervisor) cancelTurn(ctx context.Context, expectedTurnID string) (bool, error) {
	expectedTurnID = strings.TrimSpace(expectedTurnID)
	if expectedTurnID == "" {
		return false, nil
	}
	switch s.spec.Runtime {
	case "dsh":
		return false, nil
	case "fake":
		if s.currentTurnIDValue() != expectedTurnID {
			return false, nil
		}
		if err := s.cancelFake(ctx); err != nil {
			return false, err
		}
		return true, nil
	default:
		return s.cancelDriverTurn(ctx, expectedTurnID)
	}
}

// compact triggers one context compaction for the agent's current session and
// returns only after the runtime confirms it finished. The codex and opencode
// adapters (and the fake runtime) implement it; every other runtime is
// explicitly ErrUnsupported (never a silent success and never a reset_session
// fallback).
func (s *agentSupervisor) compact(ctx context.Context) error {
	switch s.spec.Runtime {
	case "codex", "opencode":
		return s.compactDriver(ctx)
	case "fake":
		return s.compactFake(ctx)
	default:
		return ErrUnsupported
	}
}

// stop gracefully stops the agent: it signals the run loop, which terminates
// the process tree, and waits for shutdown (SIGKILL after the grace period).
func (s *agentSupervisor) stop(ctx context.Context, grace time.Duration) error {
	// Serialize the stopping transition with handleReady (RT-11): once
	// stopping is set, a concurrent/late ready observes it and is dropped.
	s.readyMu.Lock()
	s.mu.Lock()
	if s.terminalLocked() {
		s.mu.Unlock()
		s.readyMu.Unlock()
		return nil
	}
	s.stopping = true
	s.state = StateStopping
	proc := s.proc
	conn := s.conn
	s.mu.Unlock()
	s.readyMu.Unlock()
	s.stopOnce.Do(func() { close(s.stopCh) })

	// In-process drivers (D2 v0.3): cancel the driver context; it kills its
	// external agent process and returns. The supervisor's run loop then exits.
	s.cancelDriverRuntime()

	// The DSH plugin has no hub→plugin stop frame (D2 §3.1); the process group
	// termination below is the contract. The best-effort error frame uses a
	// short write deadline so a plugin that stopped reading cannot block stop
	// (RT-09).
	if conn != nil {
		_ = conn.writeWithTimeout(&dshFrame{Type: "error", Error: &adapterproto.Error{Code: CodeStopped, Message: "hub is stopping this agent"}}, dshStopWriteTimeout)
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

// beginProcRecord opens the pid-record barrier for one external Host launch.
// finishProcRecord must be called exactly once for the returned channel.
func (s *agentSupervisor) beginProcRecord() chan struct{} {
	ch := make(chan struct{})
	s.procReadyMu.Lock()
	s.procReadyCh = ch
	s.procReadyMu.Unlock()
	return ch
}

func (s *agentSupervisor) finishProcRecord(ch chan struct{}) {
	s.procReadyMu.Lock()
	if s.procReadyCh == ch {
		s.procReadyCh = nil
	}
	s.procReadyMu.Unlock()
	close(ch)
}

// waitProcRecorded blocks until the current Host launch recorded its pid file.
// No pending launch (reconnect ready, other runtimes) returns immediately.
func (s *agentSupervisor) waitProcRecorded() {
	s.procReadyMu.Lock()
	ch := s.procReadyCh
	s.procReadyMu.Unlock()
	if ch != nil {
		<-ch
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

// detachConn drops conn only if it is still the active connection: it clears
// the slot, fails in-flight requests so the hub sees an actionable
// delivery-unknown error, and emits the disconnected status. A connection that
// was already replaced by a newer one is closed silently so its reader exiting
// cannot disturb the live connection's pending requests or state.
func (s *agentSupervisor) detachConn(conn *dshConn) {
	s.mu.Lock()
	if s.conn != conn {
		s.mu.Unlock()
		conn.close()
		return
	}
	s.conn = nil
	stopping := s.stopping
	var pending map[string]chan reply
	if !stopping {
		pending = s.pending
		s.pending = make(map[string]chan reply)
	}
	s.mu.Unlock()
	conn.close()
	if !stopping {
		s.log.Warn("dsh plugin disconnected")
		if !s.m.isClosed() {
			s.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: "disconnected"})
		}
		failPendingReplies(pending, newError(CodeDeliverTimeout, true, "dsh plugin disconnected before acknowledging the request (delivery unknown)"))
	}
}

// attachConn binds a freshly authenticated plugin connection to this agent,
// replacing (and closing) a previous connection from an older Host generation.
// A connection that was attached before and is no longer current (replaced or
// detached) is stale and can never re-attach; it returns false.
func (s *agentSupervisor) attachConn(conn *dshConn) bool {
	s.mu.Lock()
	if s.readyRejectedLocked() {
		s.mu.Unlock()
		return false
	}
	if s.conn != conn && conn.attached {
		s.mu.Unlock()
		return false
	}
	old := s.conn
	s.conn = conn
	conn.attached = true
	wait := s.connCh
	s.connCh = make(chan struct{}) // fresh channel for the next outage
	close(wait)                    // wake deliveries queued during the outage
	s.mu.Unlock()
	if old != nil && old != conn {
		old.close()
	}
	return true
}

// connCanAttach reports whether conn may become the active connection through
// a ready handshake: the current connection (idempotent re-ready) or a fresh
// authenticated connection that has never been attached. Replaced/detached
// connections are stale and ignored.
func (s *agentSupervisor) connCanAttach(conn *dshConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn == conn || !conn.attached
}

// connIsCurrent reports whether conn is the active plugin connection.
func (s *agentSupervisor) connIsCurrent(conn *dshConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn == conn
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
func (s *agentSupervisor) handleRuntimeEvent(name string, data map[string]any, flat *dshFrame, traceparent string) {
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
	if traceparent == "" && flat != nil {
		traceparent = flat.Traceparent
	}
	if traceparent == "" {
		traceparent = s.currentTraceparent()
	}
	turnID := dataString(data, "turnId", "turn", "requestId")
	if turnID == "" {
		turnID = flatString("turnId")
	}
	switch normalizeEventName(name) {
	case "turn.started":
		s.setState(StateRunning)
		s.mu.Lock()
		s.currentTurnID = turnID
		s.mu.Unlock()
		s.emit(Event{Type: EventTurnStarted, AgentID: s.spec.AgentID, TurnID: turnID})
	case "turn.finished":
		s.setState(StateIdle)
		reason := dataString(data, "reason")
		if reason == "" {
			reason = flatString("reason")
		}
		// A timeout keeps the streak: it is exactly the retryable failure the
		// streak counts. Adapters that interrupt a timed-out turn may report a
		// vendor reason such as "interrupted" (Codex answers turn/interrupt with
		// status=interrupted), so trust the structured timedOut marker when the
		// adapter provides one; the literal "timeout" reason remains the
		// fallback for adapters/DSH frames that do not carry it.
		timedOut, _ := data["timedOut"].(bool)
		if reason == "timeout" {
			timedOut = true
		}
		s.mu.Lock()
		s.currentTurnID = ""
		if !timedOut {
			s.retryableTimeoutStreak = 0
		}
		s.mu.Unlock()
		usage, _ := data["usage"].(map[string]any)
		finish := Event{Type: EventTurnFinished, AgentID: s.spec.AgentID, TurnID: turnID, Status: reason, Usage: usage}
		// A timed-out turn end carries the same retryable timeout
		// classification as the preceding status=stalled event, so downstream
		// consumers can tell an interrupted turn.finished from a healthy idle
		// without changing the adapter-reported Status. Keep this additive:
		// non-timeout finishes leave the classification fields at their zero
		// values.
		if timedOut {
			finish.ErrorCode = "TURN_TIMEOUT"
			finish.ErrorRetryable = true
			finish.ErrorRecoverable = true
		}
		s.emit(finish)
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
		if len(detail) > adapterproto.MaxEventMessageBytes {
			detail = adapterutil.Truncate(detail, adapterproto.MaxEventMessageBytes)
		}
		s.emit(Event{Type: EventStatus, AgentID: s.spec.AgentID, Status: status, Error: detail})
	case "text":
		if !s.m.deps.EmitAssistantText {
			return // D2 §8: assistant text is off by default
		}
		text := dataString(data, "text")
		if text == "" {
			return
		}
		if len(text) > adapterproto.MaxEventTextBytes {
			text = adapterutil.Truncate(text, adapterproto.MaxEventTextBytes)
		}
		s.emit(Event{Type: EventTurnText, AgentID: s.spec.AgentID, TurnID: turnID, Text: text})
	case "error":
		code := dataString(data, "code")
		message := dataString(data, "message")
		if len(message) > adapterproto.MaxEventMessageBytes {
			message = adapterutil.Truncate(message, adapterproto.MaxEventMessageBytes)
		}
		retryable, _ := data["retryable"].(bool)
		code, retryable = adapterutil.NormalizeError(code, message, retryable)
		const rateLimitHint = " — 限流：平台不自动重试，可等待、错峰或换模型"
		if code == adapterutil.CodeRateLimited {
			// Reserve room so the actionable hint is never truncated away.
			const reserve = 128
			if room := adapterproto.MaxEventMessageBytes - reserve; room > 0 && len(message) > room {
				message = adapterutil.Truncate(message, room)
			}
		}
		detail := strings.TrimSpace(code + ": " + message)
		if code == adapterutil.CodeRateLimited {
			detail += rateLimitHint
		}
		if len(detail) > adapterproto.MaxEventMessageBytes {
			detail = adapterutil.Truncate(detail, adapterproto.MaxEventMessageBytes)
		}
		if retryable && code == "TURN_TIMEOUT" {
			// The adapter explicitly marked this timeout retryable: keep the
			// agent recoverable (`stalled`) instead of driving the hub into the
			// terminal `error` state, and only escalate after a run of them.
			s.mu.Lock()
			s.retryableTimeoutStreak++
			streak := s.retryableTimeoutStreak
			s.mu.Unlock()
			status := "stalled"
			errCode := code
			recoverable := true
			if streak >= retryableTimeoutEscalationThreshold {
				status = "error"
				// Independent marker so the hub's finite error recovery (F2 I3)
				// never undoes this escalation.
				detail = "TURN_TIMEOUT_ESCALATED: " + message
				errCode = "TURN_TIMEOUT_ESCALATED"
				recoverable = false
			}
			s.log.Warn("retryable turn timeout",
				"streak", streak,
				"threshold", retryableTimeoutEscalationThreshold,
				"classifiedAs", status)
			s.emit(Event{
				Type: EventStatus, AgentID: s.spec.AgentID, Status: status, Error: detail,
				ErrorCode: errCode, ErrorRetryable: retryable, ErrorRecoverable: recoverable,
			})
			return
		}
		if isRuntimeCrashErrorCode(code) {
			// The runtime process died mid-turn; the supervision loop will
			// restart it (or emit EventFatal once the restart budget is spent).
			// Report a recoverable stall rather than a terminal error so a
			// successful restart converges back to idle and the Hub keeps
			// accepting deliveries (RT-05).
			s.mu.Lock()
			s.retryableTimeoutStreak = 0
			s.mu.Unlock()
			s.emit(Event{
				Type: EventStatus, AgentID: s.spec.AgentID, Status: "stalled", Error: detail,
				ErrorCode: code, ErrorRetryable: retryable, ErrorRecoverable: true,
			})
			return
		}
		// Explicit classification: the adapter error code/retryable flag is
		// passed through truthfully and recoverability is never inferred from
		// the Error text (a non-retryable TURN_TIMEOUT is terminal error).
		s.emit(Event{
			Type: EventStatus, AgentID: s.spec.AgentID, Status: "error", Error: detail,
			ErrorCode: code, ErrorRetryable: retryable, ErrorRecoverable: false,
		})
	default:
		s.log.Debug("ignoring runtime event", "event", name)
	}
}

// isRuntimeCrashErrorCode reports process-exit error codes reported by the
// adapters when the supervised runtime process/stream dies. These are
// restartable by the supervisor, so they must not pin the Hub in terminal
// error before the restart succeeds.
func isRuntimeCrashErrorCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "RUNTIME_EXITED", "RUNTIME_EXIT", "PI_EXITED", "RUNTIME_READ_FAILED":
		return true
	}
	return false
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
	// DSH host and host-side dsh CLI commands inherit the hub environment;
	// apply the same macOS token-backed git auth shaping as the in-process
	// adapter children so shell tools never reach osxkeychain.
	return adapterutil.EnsureGitAuthEnvForRuntime(env)
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
