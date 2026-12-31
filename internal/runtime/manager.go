// Package runtime is the hub-side runtime layer (D2 v0.3): it owns the DSH
// control plane over a unix socket, the in-process codex/claude/pi drivers (one
// goroutine per agent inside the hub process) and the per-agent supervision
// shared by all of them. There are only two process types: the hub process and
// the external agent process (dsh Host / codex app-server / claude / pi); no
// adapter subprocess exists.
//
// The hub only talks to this package through the Port/AgentRuntime contract
// (port.go). Manager implements AgentRuntime and adds close/observability
// helpers (Close/Err/Agents) the hub uses for ordered shutdown.
package runtime

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters"
	"agent-groups/internal/runtime/adapters/opencode"
)

// ManagerDeps configures a Manager. DataDir, Version and Logger are the fields
// every caller supplies; the remaining fields are optional overrides used by
// tests and by packaging.
type ManagerDeps struct {
	DataDir string
	Version string
	Logger  *slog.Logger

	// DSHBin is the dsh launcher (default "dsh" from PATH).
	DSHBin string
	// DSHProfile is the DSH profile name used for every agent (default "ag").
	DSHProfile string
	// PluginDir is the absolute path of the Host-only DSH plugin bundle
	// (default: $AG_PLUGIN_DIR, then <exe>/plugins/dsh, <exe>/../plugins/dsh,
	// <cwd>/plugins/dsh).
	PluginDir string
	// DriverFactory overrides the in-process driver constructor for codex/
	// claude/pi (tests only; nil uses adapters.NewDriver, D2 v0.3 §1.1).
	DriverFactory func(runtimeName string, base adapterproto.Config) (adapterproto.Driver, error)
	// SkipDSHInstall skips the dsh profile/plugin installation commands. The
	// manager still writes the profile patch; packaging pipelines that ship a
	// prebuilt DSH_HOME and unit tests use this.
	SkipDSHInstall bool

	// ReadyTimeout bounds how long Spawn waits for a runtime ready handshake
	// (default 90s; D2 §1.2 asks adapters to be ready within 60s).
	ReadyTimeout time.Duration
	// PrepareTimeout bounds DSH profile init / plugin install commands (default 180s).
	PrepareTimeout time.Duration
	// StopTimeout is the graceful stop budget before SIGKILL (default 5s).
	StopTimeout time.Duration
	// RequestTimeout bounds deliver/send/cancel acknowledgement waits (default 20s).
	RequestTimeout time.Duration
	// CompactTimeout bounds how long Compact waits for the runtime to confirm
	// compaction finished (default 4m). Compaction can take minutes, so it must
	// not reuse RequestTimeout.
	CompactTimeout time.Duration
	// RestartMax is the number of consecutive crash restarts before the agent is
	// marked crashed (default 5, D2 §2: 3–5).
	RestartMax int
	// RestartBackoff is the first restart delay, doubled per attempt (default 1s).
	RestartBackoff time.Duration
	// EmitAssistantText enables turn.text events (default false, D2 §8).
	EmitAssistantText bool

	// Tracer creates runtime-layer spans (`runtime.send`, obs-shape §3). nil =
	// no-op; the hub-backend owns the OTel SDK/exporter implementation. Optional.
	Tracer Tracer
	// TraceparentFromContext extracts the W3C traceparent the delivery layer put
	// on ctx; it is forwarded in driver/DSH deliver frames and echoed on runtime
	// events for turn records (obs-shape §3/§4). Optional.
	TraceparentFromContext func(ctx context.Context) string

	// DSHDisconnectQueueMax bounds deliveries queued while a DSH plugin is
	// disconnected (D2 §5 失败恢复矩阵: 断线期间投递排队). Default 32.
	DSHDisconnectQueueMax int
	// DSHReconnectGrace bounds how long a delivery waits for the DSH plugin to
	// reconnect before failing with DELIVER_TIMEOUT and emitting status=stalled.
	// Default 30s.
	DSHReconnectGrace time.Duration
}

// Manager supervises every runtime agent of one hub process. It implements Port
// and additionally exposes persistence/observability helpers.
type Manager struct {
	deps ManagerDeps
	log  *slog.Logger

	dataDir    string
	socketPath string
	// socketTempDir is set when the data-dir socket path exceeds the unix socket
	// length limit; the listener then lives in a short temp dir.
	socketTempDir string

	eventsMu     sync.Mutex
	events       chan Event
	eventsClosed bool

	mu     sync.Mutex
	agents map[string]*agentSupervisor
	// spawnMu holds one mutex per agent id that serializes Manager.Spawn's
	// check/register/start (single-flight; RT-12). The per-agent mutex is
	// acquired without holding mu; Stop/Close never take it.
	spawnMu map[string]*sync.Mutex
	// stopGen is the per-agent explicit-Stop generation. Spawn captures it
	// before acting and aborts with CodeStopped when an explicit Stop races
	// with the spawn, so a concurrent Stop is never undone by Spawn (RT-12).
	// Guarded by mu.
	stopGen map[string]uint64
	// conns tracks every accepted DSH plugin connection so Close can actively
	// close them instead of waiting for a plugin process to exit (RT-09).
	conns  map[*dshConn]struct{}
	ln     net.Listener
	closed bool

	initErr error

	rootCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	pluginDir     string
	pluginName    string
	pluginVersion string

	// newDriver builds the in-process driver for one agent (D2 v0.3 §1.1).
	newDriver func(runtimeName string, base adapterproto.Config) (adapterproto.Driver, error)

	// dsh version probe cache (Stage 4 remediation Q5: pin DSH minor version).
	versionMu         sync.Mutex
	dshVersionChecked bool
	dshVersionValue   string
	dshVersionErr     error

	// fakeScript is the optional AG_FAKE_SCRIPT playback engine (lazy; nil
	// when script playback is disabled). See fakescript.go.
	fakeScriptOnce sync.Once
	fakeScript     *fakeScriptEngine
}

// NewManager builds a manager bound to deps.DataDir. The returned manager is
// always usable as a value; a hub-socket setup failure is reported by Err (and
// by every Spawn). This keeps the constructor shape required by the project
// (NewManager(ManagerDeps) *Manager); callers that prefer an error can use New.
func NewManager(deps ManagerDeps) *Manager {
	m := &Manager{
		deps:    normalizeDeps(deps),
		log:     deps.Logger,
		agents:  make(map[string]*agentSupervisor),
		spawnMu: make(map[string]*sync.Mutex),
		stopGen: make(map[string]uint64),
		conns:   make(map[*dshConn]struct{}),
		events:  make(chan Event, 4096),
	}
	if m.log == nil {
		m.log = slog.Default()
	}
	if m.deps.Version == "" {
		m.deps.Version = "0.0.0"
	}
	m.newDriver = m.deps.DriverFactory
	if m.newDriver == nil {
		m.newDriver = adapters.NewDriver
	}

	dataDir, err := filepath.Abs(m.deps.DataDir)
	if err != nil {
		m.initErr = newError(CodeInvalidSpec, false, "resolve data dir: %v", err)
		return m
	}
	m.dataDir = dataDir
	if err := os.MkdirAll(filepath.Join(dataDir, "agents"), 0o700); err != nil {
		m.initErr = newError(CodeSpawnFailed, false, "create agents dir: %v", err)
		return m
	}
	m.rootCtx, m.cancel = context.WithCancel(context.Background())
	// D5 obs-shape §1: runtime per-agent logs live under <data>/logs/
	// (adapter-<agentId>.log / dsh-<agentId>.log); agentDir keeps pid/ready/prompt.
	if err := os.MkdirAll(filepath.Join(dataDir, "logs"), 0o700); err != nil {
		m.initErr = newError(CodeSpawnFailed, false, "create logs dir: %v", err)
		return m
	}
	m.resolvePlugin()
	m.cleanupOrphans()
	if err := m.startListener(); err != nil {
		m.initErr = newError(CodeSpawnFailed, false, "%v", err)
		return m
	}
	m.wg.Add(1)
	go m.acceptLoop()
	return m
}

// New is the error-returning variant of NewManager. It is kept small on top of
// NewManager so both call styles stay consistent.
func New(deps ManagerDeps) (*Manager, error) {
	m := NewManager(deps)
	if err := m.Err(); err != nil {
		return nil, err
	}
	return m, nil
}

// Err reports a terminal initialization error (socket setup, data dir). A nil
// manager is not returned by NewManager, so this is the only setup error path.
func (m *Manager) Err() error {
	if m == nil {
		return newError(CodeInternal, false, "nil runtime manager")
	}
	return m.initErr
}

func normalizeDeps(deps ManagerDeps) ManagerDeps {
	if deps.DSHBin == "" {
		deps.DSHBin = "dsh"
	}
	if deps.DSHProfile == "" {
		deps.DSHProfile = "ag"
	}
	if deps.ReadyTimeout <= 0 {
		deps.ReadyTimeout = 90 * time.Second
	}
	if deps.PrepareTimeout <= 0 {
		deps.PrepareTimeout = 180 * time.Second
	}
	if deps.StopTimeout <= 0 {
		deps.StopTimeout = 5 * time.Second
	}
	if deps.RequestTimeout <= 0 {
		deps.RequestTimeout = 20 * time.Second
	}
	if deps.CompactTimeout <= 0 {
		deps.CompactTimeout = DefaultCompactTimeout
	}
	if deps.RestartMax <= 0 {
		deps.RestartMax = 5
	}
	if deps.RestartBackoff <= 0 {
		deps.RestartBackoff = time.Second
	}
	if deps.DSHDisconnectQueueMax <= 0 {
		deps.DSHDisconnectQueueMax = 32
	}
	if deps.DSHReconnectGrace <= 0 {
		deps.DSHReconnectGrace = 30 * time.Second
	}
	return deps
}

// SocketPath returns the unix socket path the DSH plugins connect to (may be
// empty when listener setup failed).
func (m *Manager) SocketPath() string { return m.socketPath }

// LogDir returns the runtime log directory (<data>/logs) where per-agent
// adapter/dsh logs are written (D5 obs-shape §1).
func (m *Manager) LogDir() string { return filepath.Join(m.dataDir, "logs") }

// Events returns the normalized runtime event stream. The channel is closed by
// Close after every agent has stopped.
func (m *Manager) Events() <-chan Event { return m.events }

func (m *Manager) emit(ev Event) {
	m.eventsMu.Lock()
	defer m.eventsMu.Unlock()
	if m.eventsClosed {
		return
	}
	select {
	case m.events <- ev:
	default:
		m.log.Warn("runtime event dropped (consumer too slow)", "type", ev.Type, "agent", ev.AgentID)
	}
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *Manager) agent(agentID string) *agentSupervisor {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agents[agentID]
}

// Spawn starts (or reuses) the runtime process for spec. It returns once the
// runtime reported ready, or with READY_TIMEOUT/SPAWN_FAILED on failure.
//
// Spawn is single-flight per agent (RT-12): the check, replacement and
// registration run under a per-agent mutex, so concurrent Spawn calls create
// at most one supervisor/driver. An alive supervisor is reused only when its
// spec is compatible (same runtime/model/provider/env/workspace/prompt/
// permissions, with the session-id rules below); a changed spec stops the old
// supervisor and starts a new one instead of silently keeping the old config.
// Session compatibility: the next SessionID may repeat the supervisor's
// original requested SessionID or match its current runtime session; an empty
// SessionID after a non-empty requested one (reset-session) restarts.
func (m *Manager) Spawn(ctx context.Context, spec AgentSpec) error {
	if err := m.Err(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Remember whether the caller supplied an agent token before validateSpec
	// generates one: an omitted token must not look like a spec change on a
	// repeated Spawn.
	tokenEnv := spec.TokenEnv
	if tokenEnv == "" {
		tokenEnv = "AG_AGENT_TOKEN"
	}
	autoToken := strings.TrimSpace(spec.Env[tokenEnv]) == ""
	if err := m.validateSpec(&spec); err != nil {
		return err
	}

	spawnMu := m.agentSpawnMutex(spec.AgentID)
	spawnMu.Lock()
	defer spawnMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return newError(CodeStopped, false, "runtime manager is closed")
	}
	stopGen := m.stopGen[spec.AgentID]
	existing := m.agents[spec.AgentID]
	m.mu.Unlock()

	if spawnCheckHook != nil {
		spawnCheckHook(spec.AgentID)
	}

	if existing != nil && existing.alive() {
		if autoToken && existing.spec.TokenEnv == spec.TokenEnv && existing.token != "" {
			spec.Env[spec.TokenEnv] = existing.token
		}
		if SpecReuseCompatible(existing.spec, existing.currentSessionID(), spec) {
			if err := existing.waitReady(ctx); err != nil {
				if aerr := m.spawnAborted(spec.AgentID, stopGen); aerr != nil {
					return aerr
				}
				return err
			}
			// Only report success for the same live run generation: if the
			// supervisor stopped or crashed while waitReady blocked, fall
			// through and replace it instead of reusing a dead runtime (RT-11).
			if existing.alive() && m.agent(spec.AgentID) == existing {
				if aerr := m.spawnAborted(spec.AgentID, stopGen); aerr != nil {
					return aerr
				}
				return nil
			}
		}
	}
	if aerr := m.spawnAborted(spec.AgentID, stopGen); aerr != nil {
		return aerr
	}
	if existing != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), m.deps.StopTimeout)
		serr := existing.stop(stopCtx, m.deps.StopTimeout)
		cancel()
		if serr != nil && existing.alive() {
			return newError(CodeSpawnFailed, true, "stop previous runtime for agent %s: %v", spec.AgentID, serr)
		}
		if aerr := m.spawnAborted(spec.AgentID, stopGen); aerr != nil {
			return aerr
		}
	}
	sup := newSupervisor(m, spec)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return newError(CodeStopped, false, "runtime manager is closed")
	}
	if m.stopGen[spec.AgentID] != stopGen {
		m.mu.Unlock()
		return newError(CodeStopped, false, "agent %s was stopped during spawn", spec.AgentID)
	}
	m.agents[spec.AgentID] = sup
	m.mu.Unlock()

	if err := sup.start(ctx); err != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), m.deps.StopTimeout)
		_ = sup.stop(stopCtx, m.deps.StopTimeout)
		cancel()
		if aerr := m.spawnAborted(spec.AgentID, stopGen); aerr != nil {
			return aerr
		}
		return err
	}
	return nil
}

// agentSpawnMutex returns the per-agent single-flight lock used by Spawn.
func (m *Manager) agentSpawnMutex(agentID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	mu := m.spawnMu[agentID]
	if mu == nil {
		mu = &sync.Mutex{}
		m.spawnMu[agentID] = mu
	}
	return mu
}

// spawnAborted reports whether an explicit Stop or Close ran since Spawn
// captured stopGen; a racing Spawn must not (re)start the agent.
func (m *Manager) spawnAborted(agentID string, stopGen uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return newError(CodeStopped, false, "runtime manager is closed")
	}
	if m.stopGen[agentID] != stopGen {
		return newError(CodeStopped, false, "agent %s was stopped during spawn", agentID)
	}
	return nil
}

// Send delivers text to the agent and returns the mode the runtime actually
// applied (D2 §1.3: steer may degrade, never silently).
func (m *Manager) Send(ctx context.Context, agentID, text string, mode Mode) (Mode, error) {
	return m.SendWithRequestID(ctx, agentID, text, mode, newRequestID())
}

// SendWithRequestID delivers text with a caller-provided idempotency key (lead
// ruling Q8, D2 §1.2 rule 2). A repeated requestId within the per-agent bounded
// window (last 256) returns the previously applied mode/error without creating a
// second turn. The hub delivery layer should pass its delivery/client request id
// so retried deliveries are deduplicated at the runtime boundary.
func (m *Manager) SendWithRequestID(ctx context.Context, agentID, text string, mode Mode, requestID string) (Mode, error) {
	res, err := m.SendWithRequestIDResult(ctx, agentID, text, mode, requestID)
	return res.Applied, err
}

// SendWithRequestIDResult is SendWithRequestID plus the additive degraded
// metadata (applied mode + degraded flag/reason). Existing Port callers keep
// using SendWithRequestID.
func (m *Manager) SendWithRequestIDResult(ctx context.Context, agentID, text string, mode Mode, requestID string) (DeliveryResult, error) {
	if mode != ModeSteer && mode != ModeFollowup {
		return DeliveryResult{}, newError(CodeUnsupportedMode, false, "unknown delivery mode %q", string(mode))
	}
	sup := m.agent(agentID)
	if sup == nil {
		return DeliveryResult{}, newError(CodeAgentNotFound, false, "agent %s has no runtime", agentID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return sup.sendWithRequestIDResult(ctx, text, mode, strings.TrimSpace(requestID))
}

// SendWithSeqResult implements AgentRuntime. The in-process Manager has no
// node-side delivery seq checkpoint, so seq is accepted and ignored;
// idempotency is keyed by requestID (see SendWithRequestIDResult). On success
// an empty Applied is normalized to the requested mode like the legacy send
// selection did.
func (m *Manager) SendWithSeqResult(ctx context.Context, agentID, text string, mode Mode, requestID string, seq int64) (DeliveryResult, error) {
	res, err := m.SendWithRequestIDResult(ctx, agentID, text, mode, requestID)
	if err == nil && res.Applied == "" {
		res.Applied = mode
	}
	return res, err
}

// Cancel cancels the agent's active turn without stopping the runtime.
func (m *Manager) Cancel(ctx context.Context, agentID string) error {
	sup := m.agent(agentID)
	if sup == nil {
		return newError(CodeAgentNotFound, false, "agent %s has no runtime", agentID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return sup.cancel(ctx)
}

// UnknownActiveTurnFallsBackToDB implements AgentRuntime. The in-process
// Manager preserves the historical weak DB status fallback when no supervised
// runtime reports an active turn.
func (m *Manager) UnknownActiveTurnFallsBackToDB() bool { return true }

// PersistToolOutput implements AgentRuntime. The in-process Manager has no
// node-local tmp; callers keep the legacy Hub-local fallback.
func (m *Manager) PersistToolOutput(context.Context, string, string, string) (ToolOutput, error) {
	return ToolOutput{}, ErrUnsupported
}

// CancelTurn conditionally cancels the exact active turn identified by
// expectedTurnID. The runtime adapter compares the identity serially with its
// own active turn; mismatch (or an already-ended turn) is a no-op returning
// cancelled=false. Runtimes without reliable conditional cancel also return
// false so the Hub can fall back to followup without killing a newer turn.
func (m *Manager) CancelTurn(ctx context.Context, agentID, expectedTurnID string) (bool, error) {
	sup := m.agent(agentID)
	if sup == nil {
		return false, newError(CodeAgentNotFound, false, "agent %s has no runtime", agentID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return sup.cancelTurn(ctx, expectedTurnID)
}

// CancelWithToken implements AgentRuntime. The in-process Manager identifies
// turns by ActiveTurnInfo's turnID and supports CancelTurn; it has no node
// turn-token binding, so token-bound cancel is explicitly unsupported.
func (m *Manager) CancelWithToken(ctx context.Context, agentID, expectedTurnToken string) error {
	return ErrUnsupported
}

// Compact triggers one context compaction for the agent's current session and
// returns nil only after the runtime confirms it finished. An unknown agent is
// a not-found error; the supervisor delegates to the adapter, which returns
// ErrUnsupported for runtimes without a native compaction capability (today
// only codex supports it).
func (m *Manager) Compact(ctx context.Context, agentID string) error {
	sup := m.agent(agentID)
	if sup == nil {
		return newError(CodeAgentNotFound, false, "agent %s has no runtime", agentID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return sup.compact(ctx)
}

// ActiveTurnInfo reports active state plus the runtime's current turn
// identity (empty when unknown) for conditional interrupt cancellation.
func (m *Manager) ActiveTurnInfo(agentID string) (active bool, turnID string, known bool) {
	sup := m.agent(agentID)
	if sup == nil {
		return false, "", false
	}
	return sup.activeTurnInfo()
}

// Stop gracefully stops the agent runtime. Stopping an unknown or already
// stopped agent is a no-op so the hub can retry shutdown safely.
func (m *Manager) Stop(ctx context.Context, agentID string) error {
	m.mu.Lock()
	m.stopGen[agentID]++
	sup := m.agents[agentID]
	m.mu.Unlock()
	if sup == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return sup.stop(ctx, m.deps.StopTimeout)
}

// SessionID returns the runtime session id reported by the last ready
// handshake (DSH sessionId, codex threadId, claude session id, ...). The hub
// persists it on the agent record so a later Spawn resumes the conversation.
func (m *Manager) SessionID(agentID string) string {
	sup := m.agent(agentID)
	if sup == nil {
		return ""
	}
	return sup.currentSessionID()
}

// RuntimeVersion returns the vendor runtime version reported by the ready
// handshake (DSH: probed dsh version; Codex/Claude: CLI --version) for agentID
// (empty when unknown). Stage 4 remediation lead ruling Q5.
func (m *Manager) RuntimeVersion(agentID string) string {
	sup := m.agent(agentID)
	if sup == nil {
		return ""
	}
	return sup.currentRuntimeVersion()
}

// State returns the supervisor state of agentID.
func (m *Manager) State(agentID string) (State, error) {
	sup := m.agent(agentID)
	if sup == nil {
		return "", newError(CodeAgentNotFound, false, "agent %s has no runtime", agentID)
	}
	return sup.currentState(), nil
}

// ActiveTurn reports whether the agent is currently inside an active turn.
// known=false means no supervised runtime exists for agentID; known=true with
// active=false covers ready/idle/spawning/stopped/crashed states.
func (m *Manager) ActiveTurn(agentID string) (active bool, known bool) {
	sup := m.agent(agentID)
	if sup == nil {
		return false, false
	}
	return sup.currentState() == StateRunning, true
}

// CachedDelivery returns a previously applied delivery result cached for
// requestID (used by the delivery layer to preserve idempotency across replay).
func (m *Manager) CachedDelivery(agentID, requestID string) (DeliveryResult, bool) {
	sup := m.agent(agentID)
	if sup == nil {
		return DeliveryResult{}, false
	}
	res, err, ok := sup.lookupDeliveryResult(strings.TrimSpace(requestID))
	if !ok || err != nil {
		return DeliveryResult{}, false
	}
	return res, true
}

// ForgetSession implements AgentRuntime. The in-process Manager keeps no
// session cache outside the live supervisor (the Hub's agents.session_id is
// the source of truth), so there is nothing to forget.
func (m *Manager) ForgetSession(agentID string) {}

// Agents returns the runtime agent ids currently known to the manager.
func (m *Manager) Agents() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.agents))
	for id := range m.agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Close stops every supervised runtime and closes the DSH socket server. It is
// idempotent and intended for ordered hub shutdown.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	agents := make([]*agentSupervisor, 0, len(m.agents))
	for _, sup := range m.agents {
		agents = append(agents, sup)
	}
	conns := make([]*dshConn, 0, len(m.conns))
	for c := range m.conns {
		conns = append(conns, c)
	}
	ln := m.ln
	m.mu.Unlock()

	if m.cancel != nil {
		m.cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	// Actively close accepted plugin connections: an idle plugin reader must
	// not keep Close (and its wait group) blocked on a socket it no longer
	// services (RT-09). dshConn.close never waits behind a stalled writer.
	for _, c := range conns {
		c.close()
	}
	var wg sync.WaitGroup
	for _, sup := range agents {
		wg.Add(1)
		go func(sup *agentSupervisor) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), m.deps.StopTimeout+2*time.Second)
			defer cancel()
			_ = sup.stop(ctx, m.deps.StopTimeout)
		}(sup)
	}
	wg.Wait()
	m.wg.Wait()

	if m.socketPath != "" {
		_ = os.Remove(m.socketPath)
		_ = os.Remove(hubSocketOwnerPath(m.socketPath))
	}
	if m.socketTempDir != "" {
		_ = os.RemoveAll(m.socketTempDir)
	}
	m.eventsMu.Lock()
	if !m.eventsClosed {
		m.eventsClosed = true
		close(m.events)
	}
	m.eventsMu.Unlock()
	return nil
}

// cloneAgentSpec deep-copies the mutable parts of spec (Env map and Skills
// slice) so validation/normalization never mutates a caller's shared spec and
// concurrent Spawn calls with the same AgentSpec value do not race on its map.
func cloneAgentSpec(spec AgentSpec) AgentSpec {
	if spec.Env != nil {
		env := make(map[string]string, len(spec.Env))
		for key, value := range spec.Env {
			env[key] = value
		}
		spec.Env = env
	}
	if spec.Skills != nil {
		skills := make([]Skill, len(spec.Skills))
		copy(skills, spec.Skills)
		spec.Skills = skills
	}
	return spec
}

func (m *Manager) validateSpec(spec *AgentSpec) error {
	*spec = cloneAgentSpec(*spec)
	if spec.AgentID == "" {
		return newError(CodeInvalidSpec, false, "agent id is required")
	}
	switch spec.Runtime {
	case "dsh", "codex", "claude", "pi", "opencode", "fake":
	default:
		return newError(CodeInvalidSpec, false, "unknown runtime %q (want dsh|codex|claude|pi|opencode|fake)", spec.Runtime)
	}
	if spec.Env == nil {
		spec.Env = make(map[string]string)
	}
	if spec.TokenEnv == "" {
		spec.TokenEnv = "AG_AGENT_TOKEN"
	}
	if spec.Env[spec.TokenEnv] == "" {
		spec.Env[spec.TokenEnv] = generateToken()
	}
	if spec.PermissionMode == "" {
		// Runtime startup defaults to full access for every role/runtime.
		spec.PermissionMode = "danger-full-access"
	}
	// Stage 4 remediation (B1/B2): normalize the app-composed identity/prompt
	// contract, accepting the documented AG_AGENT_* Env fallback keys.
	normalizeAgentSpec(spec, func(format string, args ...any) {
		m.log.Warn(fmt.Sprintf(format, args...), "agent", spec.AgentID)
	})
	if spec.WorktreePath != "" {
		abs, err := filepath.Abs(spec.WorktreePath)
		if err != nil {
			return newError(CodeInvalidSpec, false, "resolve worktree path %q: %v", spec.WorktreePath, err)
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			// The worktree lifecycle belongs to the application (task-17); the
			// runtime must never create/clone a repo, so a missing path is a
			// caller error rather than something to materialize here.
			return newError(CodeInvalidSpec, false, "worktree path %q does not exist or is not a directory", abs)
		}
		spec.WorktreePath = abs
	}
	if spec.Cwd != "" {
		if abs, err := filepath.Abs(spec.Cwd); err == nil {
			spec.Cwd = abs
		}
	}
	if spec.TurnTimeoutMs > 0 {
		// Explicit opt-in turn timeouts use the same range for every runtime:
		// 30s minimum .. OpenCode's 30m ceiling. Runtimes have no default
		// whole-turn wall-clock limit.
		minMs := turnTimeoutMinMs
		maxMs := int(opencode.MaxTurnTimeout / time.Millisecond)
		if spec.TurnTimeoutMs < minMs {
			spec.TurnTimeoutMs = minMs
		}
		if spec.TurnTimeoutMs > maxMs {
			spec.TurnTimeoutMs = maxMs
		}
	}
	if spec.FollowupQueueMax < 0 {
		spec.FollowupQueueMax = 0
	}
	if spec.FollowupQueueMax > 100 {
		spec.FollowupQueueMax = 100
	}
	return nil
}

// turnTimeoutMinMs is the lower bound validateSpec applies to an explicit
// per-agent turn timeout. It matches the documented 30s minimum; tests may
// lower it (restoring it afterwards) to exercise the timeout/recovery path
// quickly without waiting 30s per runtime.
var turnTimeoutMinMs = 30000

// spawnCheckHook is a test-only seam invoked inside Spawn after acquiring the
// per-agent spawn lock and capturing the existing supervisor, before acting on
// it. nil in production.
var spawnCheckHook func(agentID string)

func generateToken() string {
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	return "aga_" + hex.EncodeToString(buf)
}

// ---------------------------------------------------------------------------
// DSH unix socket control plane (D2 §3.1)
// ---------------------------------------------------------------------------

// Hub socket owner metadata + retry seams (issue #56 N1).
//
// After a successful listen we write a JSON sidecar next to hub.sock. A new
// node starting against the same data dir reads it to tell a leftover instance
// of itself (same dataDir → wait for it to exit) from a foreign hub (different
// dataDir → fail immediately), and to name the occupant in the error.
var (
	hubSocketRetryWindow   = 15 * time.Second
	hubSocketRetryInterval = 500 * time.Millisecond
	hubSocketDialTimeout   = 250 * time.Millisecond
)

type hubSocketOwnerMeta struct {
	PID       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
	DataDir   string `json:"dataDir"`
	Version   string `json:"version,omitempty"`
}

func hubSocketOwnerPath(socketPath string) string { return socketPath + ".owner" }

func readHubSocketOwner(socketPath string) (hubSocketOwnerMeta, bool) {
	raw, err := os.ReadFile(hubSocketOwnerPath(socketPath))
	if err != nil {
		return hubSocketOwnerMeta{}, false
	}
	var meta hubSocketOwnerMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return hubSocketOwnerMeta{}, false
	}
	return meta, true
}

func writeHubSocketOwner(socketPath, dataDir, version string) error {
	raw, err := json.Marshal(hubSocketOwnerMeta{
		PID:       os.Getpid(),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		DataDir:   dataDir,
		Version:   version,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(hubSocketOwnerPath(socketPath), raw, 0o600)
}

// describeHubSocketOccupant renders a single-line, actionable description of
// whoever holds hub.sock. It only carries local operator-facing socket/pid/
// data-dir details (no tokens or environment).
func describeHubSocketOccupant(socketPath string, meta hubSocketOwnerMeta, known bool) string {
	if !known {
		return fmt.Sprintf("occupant unknown (no owner metadata at %s); check for another node process using the same data-dir, stop it, then restart this node",
			hubSocketOwnerPath(socketPath))
	}
	pid := "unknown"
	action := "check for another node process using the same data-dir and stop it"
	if meta.PID > 0 {
		pid = strconv.Itoa(meta.PID)
		action = fmt.Sprintf("check for another node process using the same data-dir and stop it (kill %d)", meta.PID)
	}
	started := meta.StartedAt
	if started == "" {
		started = "unknown"
	}
	dataDir := meta.DataDir
	if dataDir == "" {
		dataDir = "unknown"
	}
	return fmt.Sprintf("occupant pid=%s startedAt=%s data-dir=%s; %s, then restart this node",
		pid, started, dataDir, action)
}

func sameHubSocketDataDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// removeStaleHubSocket deletes a hub.sock left behind by a dead listener (and
// any stale owner metadata next to it).
func removeStaleHubSocket(socketPath string) error {
	if err := os.Remove(socketPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale hub socket %s: %w", socketPath, err)
	}
	_ = os.Remove(hubSocketOwnerPath(socketPath))
	return nil
}

// reclaimHubSocket handles an existing hub.sock before we listen:
//   - dial fails → stale socket: remove it and let the caller listen (unchanged);
//   - live occupant with our own dataDir (leftover instance) → bounded retry
//     until it releases the socket, then remove the stale file and continue;
//   - live foreign/unknown occupant → fail immediately with an actionable error.
func (m *Manager) reclaimHubSocket(socketPath string) error {
	deadline := time.Now().Add(hubSocketRetryWindow)
	for {
		conn, dialErr := net.DialTimeout("unix", socketPath, hubSocketDialTimeout)
		if dialErr != nil {
			return removeStaleHubSocket(socketPath)
		}
		_ = conn.Close()

		owner, known := readHubSocketOwner(socketPath)
		if !known || !sameHubSocketDataDir(owner.DataDir, m.dataDir) {
			return fmt.Errorf("hub socket %s is already in use; %s",
				socketPath, describeHubSocketOccupant(socketPath, owner, known))
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("hub socket %s is still held by a leftover instance of this node after waiting %s; %s",
				socketPath, hubSocketRetryWindow, describeHubSocketOccupant(socketPath, owner, known))
		}
		m.log.Warn("hub socket held by a leftover node instance; waiting for it to exit",
			"socket", socketPath, "occupantPid", owner.PID, "retryIn", hubSocketRetryInterval)
		time.Sleep(hubSocketRetryInterval)
	}
}

func (m *Manager) startListener() error {
	path := filepath.Join(m.dataDir, "hub.sock")
	// AF_UNIX sun_path is short on macOS (104 bytes); fall back to a short temp
	// dir when the configured data dir is deep (e.g. a long test temp dir).
	if len(path) > 100 {
		dir, err := os.MkdirTemp("", "ag-hub-")
		if err != nil {
			return fmt.Errorf("create short socket dir: %w", err)
		}
		m.socketTempDir = dir
		path = filepath.Join(dir, "hub.sock")
	}
	if _, err := os.Stat(path); err == nil {
		// A stale socket file from a crashed hub must not block startup; a live
		// one owned by a leftover instance of this node is waited on for a
		// bounded window; a foreign owner fails immediately with diagnostics.
		if err := m.reclaimHubSocket(path); err != nil {
			return err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("chmod hub socket: %w", err)
	}
	if err := writeHubSocketOwner(path, m.dataDir, m.deps.Version); err != nil {
		m.log.Warn("write hub socket owner metadata failed", "socket", path, "error", err)
	}
	m.ln = ln
	m.socketPath = path
	m.log.Info("runtime hub socket listening", "socket", path)
	return nil
}

func (m *Manager) acceptLoop() {
	defer m.wg.Done()
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			if m.isClosed() || errors.Is(err, net.ErrClosed) {
				return
			}
			m.log.Warn("runtime hub socket accept failed", "error", err)
			select {
			case <-time.After(100 * time.Millisecond):
			case <-m.rootCtx.Done():
				return
			}
			continue
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.handleDSHConn(conn)
		}()
	}
}

// defaultDSHWriteTimeout bounds one plugin socket write when no manager
// RequestTimeout was supplied (matches the ManagerDeps default).
const defaultDSHWriteTimeout = 20 * time.Second

// dshStopWriteTimeout is the short best-effort budget for the stop error frame
// written while stopping an agent (RT-09): a plugin that stopped reading must
// not delay or block process termination.
const dshStopWriteTimeout = 500 * time.Millisecond

// dshConn is one accepted plugin connection.
type dshConn struct {
	conn net.Conn
	enc  *adapterproto.Encoder
	// mu serializes frame writes and their deadline setup.
	mu     sync.Mutex
	closed atomic.Bool
	// writeTimeout is the per-write budget (Manager RequestTimeout at accept).
	writeTimeout time.Duration
	// attached is set once the connection became its supervisor's active
	// connection. Guarded by the supervisor's mu. A connection that is no
	// longer active but was attached before is stale: its late ready/frames
	// are ignored and its detach is silent.
	attached bool

	agentID string
	sup     *agentSupervisor
}

func newDSHConn(conn net.Conn) *dshConn {
	return newDSHConnWithTimeout(conn, defaultDSHWriteTimeout)
}

func newDSHConnWithTimeout(conn net.Conn, timeout time.Duration) *dshConn {
	if timeout <= 0 {
		timeout = defaultDSHWriteTimeout
	}
	return &dshConn{conn: conn, enc: adapterproto.NewEncoder(conn), writeTimeout: timeout}
}

func (c *dshConn) timeout() time.Duration {
	if c.writeTimeout <= 0 {
		return defaultDSHWriteTimeout
	}
	return c.writeTimeout
}

// write sends one frame with the connection's default write deadline.
func (c *dshConn) write(frame *dshFrame) error {
	return c.writeWithTimeout(frame, c.timeout())
}

// writeWithTimeout sends one frame with an explicit write deadline budget.
func (c *dshConn) writeWithTimeout(frame *dshFrame, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = c.timeout()
	}
	return c.writeDeadline(frame, time.Now().Add(timeout))
}

// writeContext sends one frame bounded by min(RequestTimeout, ctx deadline).
func (c *dshConn) writeContext(ctx context.Context, frame *dshFrame) error {
	timeout := c.timeout()
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		return newError(CodeDeliverTimeout, true, "write to dsh plugin timed out before send")
	}
	return c.writeDeadline(frame, time.Now().Add(timeout))
}

func (c *dshConn) writeDeadline(frame *dshFrame, deadline time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return newError(CodeNotReady, true, "dsh plugin connection is closed")
	}
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		return newError(CodeNotReady, true, "set dsh plugin write deadline: %v", err)
	}
	if err := c.enc.Encode(frame); err != nil {
		// A failed or timed-out write may have left a partial frame on the
		// stream; close the connection so the plugin reconnects rather than
		// reading corrupt JSON. close is lock-free, so this cannot deadlock.
		c.close()
		if isTimeoutError(err) {
			return newError(CodeDeliverTimeout, true, "write to dsh plugin timed out: %v", err)
		}
		return newError(CodeNotReady, true, "write to dsh plugin failed: %v", err)
	}
	return nil
}

func isTimeoutError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (c *dshConn) close() {
	if !c.closed.Swap(true) {
		_ = c.conn.Close()
	}
}

// handleDSHConn runs the hub side of D2 §3.1: the plugin connects, sends hello,
// the hub authenticates it against the spawned spec (agentId + token), then the
// plugin sends ready; afterwards deliver/event frames flow.
func (m *Manager) registerConn(c *dshConn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.conns[c] = struct{}{}
	return true
}

func (m *Manager) unregisterConn(c *dshConn) {
	m.mu.Lock()
	delete(m.conns, c)
	m.mu.Unlock()
}

func (m *Manager) handleDSHConn(conn net.Conn) {
	c := newDSHConnWithTimeout(conn, m.deps.RequestTimeout)
	if !m.registerConn(c) {
		c.close()
		return
	}
	defer func() {
		m.unregisterConn(c)
		c.close()
	}()

	// hello must arrive quickly; a connection that never identifies itself is
	// dropped so stale sockets cannot pile up.
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	reader := newDSHReader(conn)
	hello, err := reader.next()
	if err != nil {
		m.log.Debug("dsh plugin closed before hello", "error", err)
		return
	}
	if hello.Type != "hello" {
		_ = c.write(&dshFrame{Type: "hello_result", OK: boolPtr(false), Error: &adapterproto.Error{
			Code: CodeProtocolMismatch, Message: "first frame must be hello", Retryable: false,
		}})
		return
	}
	if err := m.authenticateDSHHello(c, hello); err != nil {
		_ = c.write(&dshFrame{Type: "hello_result", OK: boolPtr(false), Error: &adapterproto.Error{
			Code: CodeOf(err), Message: err.Error(), Retryable: true,
		}})
		m.log.Warn("rejected dsh plugin hello", "agent", hello.AgentID, "error", err)
		return
	}
	if err := c.write(&dshFrame{Type: "hello_result", OK: boolPtr(true)}); err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	m.log.Debug("dsh plugin hello accepted", "agent", c.agentID)

	failed := false
	for {
		frame, err := reader.next()
		if err != nil {
			if !errors.Is(err, io.EOF) && !isClosedErr(err) && !failed {
				m.log.Debug("dsh plugin connection ended", "agent", c.agentID, "error", err)
			}
			break
		}
		if c.sup.handleDSHFrame(c, frame) {
			failed = true // protocol/auth failure: stop reading
			break
		}
	}
	if c.sup != nil {
		c.sup.detachConn(c)
	}
}

func (m *Manager) authenticateDSHHello(c *dshConn, hello *dshFrame) error {
	if hello.AgentID == "" {
		return newError(CodeProtocolMismatch, false, "hello.agentId is required")
	}
	sup := m.agent(hello.AgentID)
	if sup == nil {
		return newError(CodeAgentNotFound, false, "unknown agent %s", hello.AgentID)
	}
	if hello.Protocol != 0 && hello.Protocol != adapterproto.Protocol {
		return newError(CodeProtocolMismatch, false, "plugin protocol %d, hub protocol %d", hello.Protocol, adapterproto.Protocol)
	}
	if subtle.ConstantTimeCompare([]byte(hello.Token), []byte(sup.token)) != 1 {
		return newError(CodeAuthRequired, false, "invalid agent token")
	}
	c.agentID = hello.AgentID
	c.sup = sup
	return nil
}

// ---------------------------------------------------------------------------
// Orphan cleanup (D2 §2)
// ---------------------------------------------------------------------------

// cleanupOrphans scans <data>/agents/<id>/ for pid files left by a previous hub
// process and terminates runtime processes that are still alive.
func (m *Manager) cleanupOrphans() {
	agentsDir := filepath.Join(m.dataDir, "agents")
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(agentsDir, entry.Name())
		// host.pid: DSH agent process (spawned by the hub).
		// agent.pid: codex/claude/pi agent process (spawned by the in-process
		//            driver, D2 v0.3).
		// adapter.pid: legacy v0.2 adapter-subprocess marker; reaped so an
		//              upgrade restart cannot leave a stale agent host behind.
		for _, name := range []string{"host.pid", "agent.pid", "adapter.pid"} {
			pidPath := filepath.Join(dir, name)
			data, err := os.ReadFile(pidPath)
			if err != nil {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil || pid <= 0 || pid == os.Getpid() {
				_ = os.Remove(pidPath)
				continue
			}
			if processTreeAlive(pid) {
				m.log.Warn("killing orphan runtime process from previous hub run", "agent", entry.Name(), "pid", pid)
				terminateProcess(pid, 2*time.Second)
			}
			_ = os.Remove(pidPath)
		}
		_ = os.Remove(filepath.Join(dir, "ready.json"))
	}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// processGroupAlive reports whether any process remains in the process group
// led by pid, including children that outlived their group leader (the group
// keeps the pgid after the leader exits). Only groups led by pid are probed:
// a live process that belongs to some other group is not treated as a group
// leader, and the manager's own process group is never probed.
func processGroupAlive(pid int) bool {
	if pid <= 0 || pid == os.Getpid() || pid == syscall.Getpgrp() {
		return false
	}
	pgid, err := syscall.Getpgid(pid)
	if err == nil {
		return pgid == pid
	}
	if !errors.Is(err, syscall.ESRCH) {
		return false
	}
	// The leader is gone; its children may still be in group pid.
	err = syscall.Kill(-pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// processTreeAlive reports whether the process or any member of the process
// group it leads is still alive.
func processTreeAlive(pid int) bool {
	return processAlive(pid) || processGroupAlive(pid)
}

// terminateProcess asks a runtime process (and its process group, which the
// manager sets when spawning) to exit, then force-kills it.
func terminateProcess(pid int, grace time.Duration) {
	signalProcess(pid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !processTreeAlive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	signalProcess(pid, syscall.SIGKILL)
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !processTreeAlive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func signalProcess(pid int, sig syscall.Signal) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	// Agents spawn as their own process-group leader (Setpgid), so signalling
	// -pid reaches the launcher and every child it created, even after the
	// leader exited. Restrict group signals to groups led by pid and never
	// target the manager's own group; otherwise fall back to the single pid.
	if processGroupAlive(pid) {
		if err := syscall.Kill(-pid, sig); err == nil {
			return
		}
	}
	_ = syscall.Kill(pid, sig)
}

// ---------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------

func boolPtr(v bool) *bool { return &v }

func newRequestID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "r_" + hex.EncodeToString(buf)
}

// tailString returns at most max trailing bytes of b (for actionable errors).
func tailString(b []byte, max int) string {
	s := strings.TrimSpace(string(b))
	if len(s) <= max {
		return s
	}
	return "…" + s[len(s)-max:]
}

func isClosedErr(err error) bool {
	return errors.Is(err, net.ErrClosed) || strings.Contains(err.Error(), "use of closed network connection")
}

// writeFileAtomic writes data to path with mode, replacing it atomically.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// writeJSONLine is a tiny helper for adapter config files.
func writeJSONLine(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeFileAtomic(path, b, 0o600)
}

// ensure executable exists, returning a RUNTIME_NOT_FOUND structured error.
func requireBinary(bin string) (string, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		return "", newError(CodeRuntimeNotFound, false, "%s not found in PATH: %v", bin, err)
	}
	return path, nil
}
