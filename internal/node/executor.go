package node

// M6.3/M6.4 Node execution plane (D8 §6–§8).
//
// The Executor is the Node-local bridge between the Hub control channel
// (hub.agent.start/deliver/stop/cancel) and the runtime.Manager. It keeps the
// WebSocket read loop non-blocking: every command is queued per agent and
// executed by a FIFO worker, while acks are correlated by command id and kept
// in a small bounded done-cache so retried commands are idempotent across
// reconnects (M6.3 minimal ack semantics; persistent seq/replay is M6.5).
//
// M6.4 adds the Node-local process lifecycle: an idle timer stops an agent's
// runtime after a configurable TTL (processState=sleeping, session kept and
// cached in memory) and a later deliver wakes it with the same session. An
// explicit hub.agent.stop marks the agent stopped and is never auto-woken.
// state.json persists only sessionId/processState/lastAppliedSeq/lastAppliedMode
// (never the agent token or spec, which stay in memory); full snapshots are
// reported in node.hello and node.agent.snapshot frames.
//
// M6.5 adds persistent per-agent seq checkpoints: a delivery with seq>0 is
// applied at most once. Successful delivery persists lastAppliedSeq (and the
// applied mode) before the ack is written; a replayed seq<=lastAppliedSeq is
// acknowledged from state without calling Manager.Send and without waking a
// sleeping agent. Seq<=0 keeps the legacy M6.3 path (no seq dedupe).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/dshconfig"
	"agent-groups/internal/runtime"
)

const (
	// ackCacheSize bounds how many command acks are remembered for idempotent
	// retries (FIFO eviction). The Hub retries recent command ids only.
	ackCacheSize = 512
	// defaultAgentTokenEnv is the runtime env variable that carries the agent's
	// own MCP token (matches runtime.Manager's default).
	defaultAgentTokenEnv = "AG_AGENT_TOKEN"
	// maxAgentIDLen keeps workspace directory names short.
	maxAgentIDLen = 128
	// maxAckErrorLen caps a sanitized ack error message.
	maxAckErrorLen = 400
	// defaultIdleTTL is how long an idle agent stays active before its runtime
	// process is stopped (D8 §6.3). Overridden by AG_NODE_IDLE_TTL_MS.
	defaultIdleTTL = 10 * time.Minute
	// stateFileVersion is the on-disk state.json schema version (M6.4).
	stateFileVersion = 1
)

// ReplyFunc writes one frame back to the Hub connection that carried a
// command. It is connection-scoped: a nil error means the frame was written.
type ReplyFunc func(nodewire.Frame) error

// executorBackend is the subset of *runtime.Manager the Executor needs. It is
// an interface only so tests can inject a blocking/stub manager.
type executorBackend interface {
	Spawn(ctx context.Context, spec runtime.AgentSpec) error
	SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error)
	Cancel(ctx context.Context, agentID string) error
	Stop(ctx context.Context, agentID string) error
	Events() <-chan runtime.Event
	SessionID(agentID string) string
	RuntimeVersion(agentID string) string
	State(agentID string) (runtime.State, error)
	Agents() []string
	Close() error
}

// resultSendBackend is the optional detailed send extension implemented by
// *runtime.Manager: it carries the additive degraded flag/reason alongside the
// applied mode. Stub backends in tests keep using executorBackend.
type resultSendBackend interface {
	SendWithRequestIDResult(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error)
}

func boolPtr(v bool) *bool { return &v }

// Executor runs Hub-dispatched agent commands on this Node through a
// runtime.Manager and exposes the manager's normalized event stream.
type Executor struct {
	backend       executorBackend
	bootID        string
	workspaceRoot string
	dataDir       string
	version       string
	log           *slog.Logger
	idleTTL       time.Duration

	// Node-local tool-output tmp retention (AG_NODE_TOOL_TMP_* env; defaults
	// 7 days / 200 MiB per agent / 512 run dirs). Pruned after each successful
	// tool-output write, scoped to that agent's own .agent-groups/tmp root.
	toolTmpRetention time.Duration
	toolTmpMaxBytes  int64
	toolTmpMaxDirs   int

	// Cached delivery-image retention (AG_NODE_IMAGE_* env; defaults 7 days /
	// 200 MiB / 512 files per agent). Pruned after each delivery that writes
	// images, scoped to that agent's own .agent-groups/images root.
	imageRetention time.Duration
	imageMaxBytes  int64
	imageMaxFiles  int

	ctx    context.Context
	cancel context.CancelFunc

	// mu guards queues, agents, the idle timer generation/timers and closed.
	// Lock order: mu → agentQueue.mu (never the reverse).
	mu         sync.Mutex
	queues     map[string]*agentQueue
	agents     map[string]*agentRuntimeState
	idleTimers map[string]*time.Timer
	idleGen    map[string]uint64
	closed     bool
	wg         sync.WaitGroup

	done *ackCache

	// P1 heartbeat digest event counter (guarded by mu): per-agent monotonic
	// eventSeq and last event timestamp. Kept outside agentRuntimeState so an
	// event that races ahead of start bookkeeping is still counted.
	eventSeqs   map[string]int64
	lastEventAt map[string]string

	// toolOutputMu serializes node-local tool-output writes (write + prune) so
	// concurrent writes cannot prune each other's in-flight run dirs. It is
	// never held while acquiring mu.
	toolOutputMu sync.Mutex

	// outEvents is the fan-out of runtime events: the Executor's own observer
	// reads backend.Events() for turn/lifecycle accounting and re-emits every
	// event here for the connection pump and tests.
	outEvents chan runtime.Event
	eventWG   sync.WaitGroup

	// snapSignal is a coalescing "the full snapshot changed" signal for the
	// connection-scoped snapshot pump.
	snapSignal chan struct{}

	// images materializes Hub-pool images into the agent workspace for
	// deliveries (nil keeps deliveries text-only).
	images ImageFetcher

	// persistMu guards persistLocks. persistLocks holds one mutex per agent
	// that serializes persistState's snapshot + temp write + rename so an
	// older snapshot can never overwrite a newer state.json and concurrent
	// writers never share a temp file. Lock order: persistMu → per-agent
	// persist lock → mu. Never acquire a persist lock while holding mu.
	persistMu    sync.Mutex
	persistLocks map[string]*sync.Mutex

	// persistHook (tests only) runs after the state snapshot and before the
	// temp file write, inside the per-agent persist lock.
	persistHook func(agentID string)
}

// NewExecutor creates the Node execution plane. dataDir is the Node data
// directory (never the Hub's); workspaceRoot is where agent working
// directories are created (<workspaceRoot>/<agentId>, 0700).
func NewExecutor(dataDir, workspaceRoot, version string, logger *slog.Logger) (*Executor, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("node executor: data dir is required")
	}
	if strings.TrimSpace(workspaceRoot) == "" {
		return nil, errors.New("node executor: workspace root is required")
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("node executor: resolve data dir: %w", err)
	}
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("node executor: resolve workspace root: %w", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("node executor: create workspace root: %w", err)
	}
	mgr := runtime.NewManager(runtime.ManagerDeps{
		DataDir: absData,
		Version: version,
		Logger:  logger,
		// W3C traceparent arrives in hub.agent.deliver; the runtime manager
		// echoes it on the turn events it emits so the Hub can join records.
		TraceparentFromContext: traceparentFromContext,
	})
	if err := mgr.Err(); err != nil {
		_ = mgr.Close()
		return nil, fmt.Errorf("node executor: init runtime manager: %w", err)
	}
	return newExecutor(mgr, root, absData, version, logger), nil
}

// agentRuntimeState is the Node's per-agent protocol state (M6.4). The cached
// runtime spec lives in memory only (it carries the agent's own MCP token);
// state.json persists only sessionId/processState/lastAppliedSeq/lastAppliedMode.
type agentRuntimeState struct {
	turnRev      int64
	spec         runtime.AgentSpec
	hasSpec      bool
	sessionID    string
	processState string
	turnActive   bool
	// activeTurnToken identifies the currently active turn (empty when no
	// turn is active or before the first turn.started event). Hub cancel
	// retries carry ExpectedTurnToken so they never cancel a newer turn.
	activeTurnToken string
	lastAppliedSeq  int64
	lastAppliedMode string
	// Last application's degraded metadata is checkpointed with the seq so
	// replay/duplicate acks preserve the original interrupt outcome instead of
	// re-interpreting an applied followup as a fresh degraded accept.
	lastAppliedDegraded      bool
	lastAppliedDegradeReason string
}

// persistedAgentState is the on-disk <nodeDataDir>/agents/<agentId>/state.json
// schema (0600, atomic replace). lastAppliedSeq/lastAppliedMode are the M6.5
// delivery checkpoint (lastAppliedMode is the runtime-applied mode of that
// seq). No token, no spec and no Hub-local path is ever stored.
type persistedAgentState struct {
	Version                  int    `json:"version"`
	AgentID                  string `json:"agentId"`
	SessionID                string `json:"sessionId,omitempty"`
	ProcessState             string `json:"processState,omitempty"`
	LastAppliedSeq           int64  `json:"lastAppliedSeq,omitempty"`
	LastAppliedMode          string `json:"lastAppliedMode,omitempty"`
	LastAppliedDegraded      bool   `json:"lastAppliedDegraded,omitempty"`
	LastAppliedDegradeReason string `json:"lastAppliedDegradeReason,omitempty"`
	UpdatedAt                string `json:"updatedAt,omitempty"`
}

// idleTTLFromEnv reads AG_NODE_IDLE_TTL_MS (milliseconds). Unset/invalid keeps
// the 10 minute default; 0 disables idle sleep (dev/debug).
func idleTTLFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_IDLE_TTL_MS"))
	if raw == "" {
		return defaultIdleTTL
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms < 0 {
		return defaultIdleTTL
	}
	if ms == 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

func newExecutor(backend executorBackend, workspaceRoot, dataDir, version string, logger *slog.Logger) *Executor {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Executor{
		backend:          backend,
		bootID:           fmt.Sprintf("boot-%d-%d", os.Getpid(), time.Now().UnixNano()),
		workspaceRoot:    workspaceRoot,
		dataDir:          dataDir,
		version:          version,
		log:              logger,
		idleTTL:          idleTTLFromEnv(),
		toolTmpRetention: toolTmpRetentionFromEnv(),
		toolTmpMaxBytes:  toolTmpMaxBytesFromEnv(),
		toolTmpMaxDirs:   toolTmpMaxDirsFromEnv(),
		imageRetention:   imageRetentionFromEnv(),
		imageMaxBytes:    imageMaxBytesFromEnv(),
		imageMaxFiles:    imageMaxFilesFromEnv(),
		ctx:              ctx,
		cancel:           cancel,
		queues:           make(map[string]*agentQueue),
		agents:           make(map[string]*agentRuntimeState),
		idleTimers:       make(map[string]*time.Timer),
		idleGen:          make(map[string]uint64),
		done:             newAckCache(ackCacheSize),
		eventSeqs:        make(map[string]int64),
		lastEventAt:      make(map[string]string),
		outEvents:        make(chan runtime.Event, 4096),
		snapSignal:       make(chan struct{}, 1),
	}
	e.loadPersistedStates()
	if backend != nil {
		e.eventWG.Add(1)
		go func() {
			defer e.eventWG.Done()
			e.runEventLoop()
		}()
	}
	return e
}

// SetImageFetcher wires the Hub image downloader used to materialize delivery
// images into the agent workspace. Wire it once at node startup before
// deliveries are handled; nil keeps deliveries text-only.
func (e *Executor) SetImageFetcher(f ImageFetcher) { e.images = f }

// Close stops all agent workers and the underlying runtime manager. It is
// idempotent.
func (e *Executor) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	queues := make([]*agentQueue, 0, len(e.queues))
	for _, q := range e.queues {
		queues = append(queues, q)
	}
	for _, timer := range e.idleTimers {
		if timer != nil {
			timer.Stop()
		}
	}
	e.idleTimers = make(map[string]*time.Timer)
	e.mu.Unlock()

	e.cancel()
	for _, q := range queues {
		q.close()
	}
	e.wg.Wait()
	var err error
	if e.backend != nil {
		err = e.backend.Close()
		// Closing the manager closes its event channel, which ends the fan-out
		// loop and closes outEvents for in-flight event consumers.
		e.eventWG.Wait()
	}
	return err
}

// Events exposes the normalized runtime event fan-out for the connection-scoped
// event pump (node.agent.event) and tests.
func (e *Executor) Events() <-chan runtime.Event {
	if e == nil {
		return nil
	}
	return e.outEvents
}

// SnapshotSignal returns a coalescing notification that the full agent snapshot
// changed. Receivers answer it by calling Snapshot() for the latest full view
// and sending one node.agent.snapshot frame (trigger points: start/ready, wake,
// idle sleep, explicit stop, StopAll/revoke, session change).
func (e *Executor) SnapshotSignal() <-chan struct{} {
	if e == nil {
		return nil
	}
	return e.snapSignal
}

func (e *Executor) notifySnapshot() {
	if e == nil || e.snapSignal == nil {
		return
	}
	select {
	case e.snapSignal <- struct{}{}:
	default: // a signal is already pending; the receiver reads the latest snapshot
	}
}

// Snapshot returns the Node-local agent view advertised in node.hello and
// node.agent.snapshot. It is always a non-nil slice sorted by agentId and
// includes manager-known agents plus persisted entries loaded from state.json
// (those have no live process/spec and report processState=stopped).
// LastAppliedSeq is the persisted M6.5 seq checkpoint (0 when no seq delivery
// has been applied yet) so a Hub hello/reconcile can short-circuit applied work.
// resolveTurnActive is the single source of truth for an agent's active-turn
// state: a successful backend state query is authoritative (running vs not),
// with the executor's observed turnActive flag as fallback when the backend
// cannot report a state (stub/old backend). Snapshot and acks share it so they
// never report different values for the same moment.
func resolveTurnActive(hasState, turnActive bool, state runtime.State, stateErr error) (active, known bool) {
	if hasState {
		active, known = turnActive, true
	}
	if stateErr == nil {
		active, known = state == runtime.StateRunning, true
	}
	return active, known
}

// turnActiveState returns the unified active-turn state plus the node-local
// event counter at the same instant (for ordering against event frames).
func (e *Executor) turnActiveState(agentID string) (active, known bool, seq int64, token string, rev int64) {
	if e == nil {
		return false, false, 0, "", 0
	}
	e.mu.Lock()
	st := e.agents[agentID]
	seq = e.eventSeqs[agentID]
	hasState := st != nil
	turnActive := false
	if st != nil {
		turnActive = st.turnActive
		rev = st.turnRev
		if turnActive {
			token = st.activeTurnToken
		}
	}
	e.mu.Unlock()
	var state runtime.State
	var stateErr error
	if e.backend != nil {
		state, stateErr = e.backend.State(agentID)
	} else {
		stateErr = errors.New("no backend")
	}
	active, known = resolveTurnActive(hasState, turnActive, state, stateErr)
	if !active {
		token = ""
	}
	return active, known, seq, token, rev
}

// stampTurnAck sets the unified TurnActive and EventSeq fields on an ack.
func (e *Executor) stampTurnAck(ack *nodewire.Ack, agentID string) {
	if ack == nil {
		return
	}
	active, known, seq, token, rev := e.turnActiveState(agentID)
	ack.EventSeq = seq
	ack.TurnToken = token
	ack.BootID = e.bootID
	ack.TurnRev = rev
	if known {
		ack.TurnActive = boolPtr(active)
	} else {
		ack.TurnActive = nil
	}
}

// turnActivePtr reports the observed active-turn state for an ack. Nil means
// neither source knows the agent.
func (e *Executor) turnActivePtr(agentID string) *bool {
	active, known, _, _, _ := e.turnActiveState(agentID)
	if !known {
		return nil
	}
	return boolPtr(active)
}

// BootID identifies this node process run (sent in hello/snapshot/ack/event).
func (e *Executor) BootID() string {
	if e == nil {
		return ""
	}
	return e.bootID
}

func (e *Executor) Snapshot() []nodewire.AgentSnapshot {
	if e == nil {
		return []nodewire.AgentSnapshot{}
	}
	ids := e.locallyPresentAgentIDs()
	e.mu.Lock()
	defer e.mu.Unlock()

	inBackend := make(map[string]bool, len(ids))
	if e.backend != nil {
		for _, agentID := range e.backend.Agents() {
			inBackend[agentID] = true
		}
	}
	out := make([]nodewire.AgentSnapshot, 0, len(ids))
	for _, agentID := range ids {
		snap := nodewire.AgentSnapshot{
			AgentID:  agentID,
			EventSeq: e.eventSeqs[agentID],
			BootID:   e.bootID,
		}
		hasState := false
		turnActive := false
		if st := e.agents[agentID]; st != nil {
			hasState = true
			snap.SessionID = st.sessionID
			snap.ProcessState = st.processState
			snap.LastAppliedSeq = st.lastAppliedSeq
			snap.LastAppliedMode = st.lastAppliedMode
			snap.LastAppliedDegraded = st.lastAppliedDegraded
			snap.LastAppliedDegradeReason = st.lastAppliedDegradeReason
			snap.TurnRev = st.turnRev
			turnActive = st.turnActive
			if st.turnActive {
				snap.TurnToken = st.activeTurnToken
			}
		}
		if inBackend[agentID] {
			state, stateErr := e.backend.State(agentID)
			if stateErr == nil {
				snap.Status = string(state)
			}
			if active, known := resolveTurnActive(hasState, turnActive, state, stateErr); known {
				snap.TurnActive = boolPtr(active)
			}
		} else {
			snap.Status = "stopped"
			if hasState {
				snap.TurnActive = boolPtr(turnActive)
			}
		}
		if snap.SessionID == "" && e.backend != nil {
			snap.SessionID = e.backend.SessionID(agentID)
		}
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

// StopAll stops every agent known to the runtime manager (used when the Hub
// revokes this node). Stops are best effort; errors are logged. Every known
// agent becomes processState=stopped (sessions kept), persisted, and a full
// snapshot is signalled.
func (e *Executor) StopAll(ctx context.Context) {
	if e == nil {
		return
	}
	for _, agentID := range e.knownAgentIDs() {
		if err := e.backend.Stop(ctx, agentID); err != nil {
			e.log.Warn("node stop agent failed", "agentId", agentID, "code", runtime.CodeOf(err),
				"error", e.sanitizeError(err.Error(), ""))
		}
		e.mu.Lock()
		st := e.agents[agentID]
		sessionID := ""
		if st != nil {
			st.processState = nodewire.ProcessStateStopped
			st.turnActive = false
			st.activeTurnToken = ""
			st.turnRev++
			if sid := e.backend.SessionID(agentID); sid != "" {
				st.sessionID = sid
			}
			sessionID = st.sessionID
			e.stopIdleTimerLocked(agentID)
		}
		e.mu.Unlock()
		if st != nil {
			e.persistState(agentID)
			e.log.Info("agent stopped by node revoke", "agentId", agentID, "sessionId", sessionID)
		}
	}
	e.notifySnapshot()
}

// knownAgentIDs returns the union of runtime manager agents and Node state
// entries (including persisted entries loaded from state.json), sorted.
func (e *Executor) knownAgentIDs() []string {
	seen := make(map[string]bool, 8)
	var ids []string
	if e.backend != nil {
		for _, id := range e.backend.Agents() {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	e.mu.Lock()
	for id := range e.agents {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	e.mu.Unlock()
	sort.Strings(ids)
	return ids
}

// locallyPresentAgentIDs returns the sorted ids of agents this Node still owns
// locally: agents managed by the runtime backend, agents started or woken in
// this Node process run (hasSpec), and agents with local activity (events or a
// per-agent queue). Entries restored only from state.json (never started this
// run, absent from the backend, no activity) are deliberately excluded so
// leftover disk rows do not flood the Hub's snapshot/digest with stale agents.
func (e *Executor) locallyPresentAgentIDs() []string {
	seen := make(map[string]bool, 8)
	var ids []string
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if e.backend != nil {
		for _, id := range e.backend.Agents() {
			add(id)
		}
	}
	e.mu.Lock()
	for id, st := range e.agents {
		if st != nil && st.hasSpec {
			add(id)
		}
	}
	for id := range e.eventSeqs {
		add(id)
	}
	for id := range e.lastEventAt {
		add(id)
	}
	for id := range e.queues {
		add(id)
	}
	e.mu.Unlock()
	sort.Strings(ids)
	return ids
}

// Dispatch routes one Hub command frame to the per-agent serial worker (except
// hub.tool.output.write, which runs asynchronously off the per-agent queue and
// only touches node-local tmp). It never blocks on Spawn/Send: parsing/enqueue
// only. Malformed payloads are acknowledged immediately with BAD_ARG.
func (e *Executor) Dispatch(frame nodewire.Frame, reply ReplyFunc) {
	switch frame.Type {
	case nodewire.TypeAgentStart:
		var p nodewire.AgentStart
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.start payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		agentID := strings.TrimSpace(p.AgentID)
		if agentID == "" {
			agentID = strings.TrimSpace(p.Spec.AgentID)
		}
		e.enqueue(agentID, commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleStart(ctx, commandID, p)
		})

	case nodewire.TypeAgentDeliver:
		var p nodewire.AgentDeliver
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.deliver payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleDeliver(ctx, commandID, p)
		})

	case nodewire.TypeAgentStop:
		var p nodewire.AgentStop
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.stop payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleStop(ctx, commandID, p)
		})

	case nodewire.TypeAgentCancel:
		var p nodewire.AgentCancel
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.cancel payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleCancel(ctx, commandID, p)
		})

	case nodewire.TypeAgentCompact:
		var p nodewire.AgentCompact
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid agent.compact payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		e.enqueue(strings.TrimSpace(p.AgentID), commandID, reply, func(ctx context.Context) nodewire.Ack {
			return e.handleCompact(ctx, commandID, p)
		})

	case nodewire.TypeToolOutputWrite:
		var p nodewire.ToolOutputWrite
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: frame.ID, ErrorCode: shared.CodeBadArg, Error: "invalid tool.output.write payload"})
			return
		}
		commandID := effectiveCommandID(frame.ID, p.CommandID)
		agentID := strings.TrimSpace(p.AgentID)
		// Reject unsafe/foreign agents before creating a per-agent queue.
		if err := validateAgentID(agentID); err != nil {
			e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: shared.CodeBadArg, Error: "invalid agentId"})
			return
		}
		if !e.agentOwned(agentID) {
			e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: shared.CodeToolForbidden, Error: "agent is not owned by this node"})
			return
		}
		e.dispatchToolOutput(agentID, commandID, reply, p)

	default:
		e.log.Debug("node executor ignoring unknown frame", "type", frame.Type)
	}
}

// ---------------------------------------------------------------------------
// Per-agent FIFO workers
// ---------------------------------------------------------------------------

type executorJob struct {
	commandID string
	reply     ReplyFunc
	run       func(context.Context) nodewire.Ack
	// idleSleep marks an internally scheduled idle-sleep job (no ack, no cache).
	// idleGen ties it to the timer generation so a cancelled/reset timer never
	// puts an already-idle agent to sleep early.
	idleSleep bool
	idleGen   uint64
}

// agentQueue is an unbounded FIFO fed by the WebSocket read loop and drained
// sequentially by one worker goroutine per agent. Cond-based because the queue
// must never block (or drop) a Dispatch from the read loop.
type agentQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	jobs   []executorJob
	busy   bool
	closed bool
}

func newAgentQueue() *agentQueue {
	q := &agentQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *agentQueue) push(job executorJob) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	q.jobs = append(q.jobs, job)
	q.cond.Signal()
	return true
}

func (q *agentQueue) pop() (executorJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.jobs) == 0 && !q.closed {
		q.cond.Wait()
	}
	if q.closed {
		return executorJob{}, false
	}
	job := q.jobs[0]
	q.jobs[0] = executorJob{}
	q.jobs = q.jobs[1:]
	q.busy = true
	return job, true
}

func (q *agentQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.jobs = nil
	q.cond.Broadcast()
	q.mu.Unlock()
}

// finishJob clears the in-flight marker after the worker has handled a job.
func (q *agentQueue) finishJob() {
	q.mu.Lock()
	q.busy = false
	q.mu.Unlock()
}

// idle reports whether no job is queued or executing for this agent.
func (q *agentQueue) idle() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs) == 0 && !q.busy
}

// depth returns how many pending jobs are waiting in the queue (excluding a
// job currently executing).
func (q *agentQueue) depth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

func (e *Executor) enqueue(agentID, commandID string, reply ReplyFunc, run func(context.Context) nodewire.Ack) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: runtime.CodeStopped, Error: "node executor is shutting down"})
		return
	}
	// Any new command for this agent cancels a pending idle sleep (and makes a
	// stale idle-sleep job that already reached the queue a no-op).
	e.stopIdleTimerLocked(agentID)
	q := e.queues[agentID]
	if q == nil {
		q = newAgentQueue()
		e.queues[agentID] = q
		e.wg.Add(1)
		go e.worker(agentID, q)
	}
	e.mu.Unlock()
	if !q.push(executorJob{commandID: commandID, reply: reply, run: run}) {
		e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: runtime.CodeStopped, Error: "node executor is shutting down"})
	}
}

// dispatchToolOutput handles hub.tool.output.write independently of the
// per-agent serial FIFO worker. A tool-output write only touches the agent's
// node-local tmp (never the runtime), so it does not need to wait behind a
// running deliver/spawn. This matters for synchronous runtimes (e.g. a turn
// that calls an MCP tool returning a large result and blocks until the Hub
// acks the node-local write): queueing the write behind that turn deadlocked
// until the Hub's node ack timeout. It still rejects after Close and resets
// the idle timer like any other command for the agent.
func (e *Executor) dispatchToolOutput(agentID, commandID string, reply ReplyFunc, p nodewire.ToolOutputWrite) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		e.reply(reply, nodewire.Ack{CommandID: commandID, ErrorCode: runtime.CodeStopped, Error: "node executor is shutting down"})
		return
	}
	// Register with e.wg under e.mu before Close can flip closed and call Wait.
	e.stopIdleTimerLocked(agentID)
	e.wg.Add(1)
	e.mu.Unlock()

	go func() {
		defer e.wg.Done()
		// A retried command may have been acknowledged already; keep the same
		// successful-ack idempotency the per-agent worker gave tool outputs.
		if ack, cached := e.done.get(commandID); cached && ack.Seq <= 0 && ack.ErrorCode == "" && ack.Error == "" {
			e.reply(reply, ack)
			e.maybeArmIdle(agentID)
			return
		}
		e.toolOutputMu.Lock()
		ack := e.handleToolOutput(commandID, p)
		e.toolOutputMu.Unlock()
		if commandID != "" && ack.ErrorCode == "" && ack.Error == "" {
			e.done.put(commandID, ack)
		}
		e.reply(reply, ack)
		e.maybeArmIdle(agentID)
	}()
}

func (e *Executor) worker(agentID string, q *agentQueue) {
	defer e.wg.Done()
	for {
		job, ok := q.pop()
		if !ok {
			return
		}
		if job.idleSleep {
			e.runIdleSleep(agentID, job.idleGen)
			q.finishJob()
			e.maybeArmIdle(agentID)
			continue
		}
		// A retried command may have been queued before the first attempt
		// finished: re-check the done cache when the job reaches the head.
		// Only successful acks are cached: a failed command (e.g. QUEUE_FULL
		// backpressure or a transient transport error) must be re-evaluated
		// when the Hub retries the same command/delivery id. seq>0 deliveries
		// are answered by handleDeliver from the persisted lastAppliedSeq
		// instead, so the ack carries the CURRENT processState (a cached ack
		// may still say "active" after the agent went asleep).
		if ack, cached := e.done.get(job.commandID); cached && ack.Seq <= 0 && ack.ErrorCode == "" && ack.Error == "" {
			e.reply(job.reply, ack)
			q.finishJob()
			e.maybeArmIdle(agentID)
			continue
		}
		ack := job.run(e.ctx)
		if ack.CommandID == "" {
			ack.CommandID = job.commandID
		}
		if job.commandID != "" && ack.ErrorCode == "" && ack.Error == "" {
			e.done.put(job.commandID, ack)
		}
		e.reply(job.reply, ack)
		q.finishJob()
		e.maybeArmIdle(agentID)
	}
}

func (e *Executor) reply(reply ReplyFunc, ack nodewire.Ack) {
	if reply == nil {
		return
	}
	payload, err := json.Marshal(ack)
	if err != nil {
		e.log.Warn("node ack encode failed", "commandId", ack.CommandID, "error", err)
		return
	}
	frame := nodewire.Frame{ID: ack.CommandID, Type: nodewire.TypeNodeAck, Payload: payload}
	if err := reply(frame); err != nil {
		e.log.Debug("node ack send failed", "commandId", ack.CommandID, "error", err)
	}
}

// ---------------------------------------------------------------------------
// Command handlers
// ---------------------------------------------------------------------------

func (e *Executor) handleStart(ctx context.Context, commandID string, p nodewire.AgentStart) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	fail := func(code, msg string) nodewire.Ack {
		ack.ErrorCode = code
		ack.Error = msg
		return ack
	}

	agentID := strings.TrimSpace(p.AgentID)
	spec := p.Spec
	specAgentID := strings.TrimSpace(spec.AgentID)
	if agentID == "" {
		agentID = specAgentID
	}
	if agentID == "" {
		return fail(shared.CodeBadArg, "agentId is required")
	}
	if specAgentID != "" && specAgentID != agentID {
		return fail(shared.CodeBadArg, "agentId does not match spec.agentId")
	}
	if err := validateAgentID(agentID); err != nil {
		return fail(shared.CodeBadArg, e.sanitizeError(err.Error(), spec.Token))
	}
	spec.AgentID = agentID

	// Remember the previous process state: hub.agent.start is the Hub's
	// pre-wake path for a sleeping agent, so the log can report the wake.
	//
	// Do NOT fill an empty spec.SessionID from st.sessionID. The hub's
	// agents.session_id is the single source of truth: a cleared session means
	// the hub wants a fresh one (reset-session / runtime switch). Falling back
	// to the node cache made reset-session a no-op and let a Claude UUID leak
	// into an OpenCode start. Hub restarts still resume because the DB
	// session_id is included in the spec.
	prevState := ""
	var prevSpec runtime.AgentSpec
	var prevHasSpec bool
	var prevSessionID string
	e.mu.Lock()
	if st := e.agents[agentID]; st != nil {
		prevState = st.processState
		prevSpec = st.spec
		prevHasSpec = st.hasSpec
		prevSessionID = st.sessionID
	}
	e.mu.Unlock()

	rspec, code, err := e.runtimeSpec(spec)
	if err != nil {
		if code == "" {
			code = shared.CodeInternal
		}
		e.log.Warn("agent start rejected", "agentId", agentID, "code", code, "commandId", commandID)
		return fail(code, e.sanitizeError(err.Error(), spec.Token))
	}
	// RT-12: an explicit start for an active runtime with a changed spec must
	// apply the new spec instead of silently keeping the old process. Stop the
	// old runtime first (mirroring hub restart/reset-session stop -> start
	// semantics); an unchanged spec stays an idempotent reuse delegated to
	// backend.Spawn.
	restarting := prevState == nodewire.ProcessStateActive && prevHasSpec &&
		!runtime.SpecReuseCompatible(prevSpec, prevSessionID, rspec)
	if restarting {
		e.log.Info("agent start spec changed; restarting runtime", "agentId", agentID,
			"prevRuntime", prevSpec.Runtime, "runtime", rspec.Runtime,
			"prevModel", prevSpec.Model, "model", rspec.Model, "commandId", commandID)
		if err := e.backend.Stop(ctx, agentID); err != nil {
			code := ackErrorCode(err, "start")
			e.log.Warn("agent stop before respawn failed", "agentId", agentID, "code", code, "commandId", commandID)
			return fail(code, e.sanitizeError(err.Error(), spec.Token))
		}
	}
	if err := e.backend.Spawn(ctx, rspec); err != nil {
		if restarting {
			// The old runtime was already stopped; reflect the real state so
			// the node does not keep reporting the agent as active.
			e.mu.Lock()
			if st := e.agents[agentID]; st != nil {
				st.processState = nodewire.ProcessStateStopped
				st.turnActive = false
				st.activeTurnToken = ""
				st.turnRev++
				if sid := e.backend.SessionID(agentID); sid != "" {
					st.sessionID = sid
				}
			}
			e.mu.Unlock()
			e.persistState(agentID)
			e.notifySnapshot()
		}
		code := ackErrorCode(err, "start")
		e.log.Warn("agent spawn failed", "agentId", agentID, "code", code, "commandId", commandID)
		return fail(code, e.sanitizeError(err.Error(), spec.Token))
	}
	sessionID := e.backend.SessionID(agentID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(spec.SessionID)
	}
	runtimeVersion := e.backend.RuntimeVersion(agentID)

	e.mu.Lock()
	st := e.agents[agentID]
	if st == nil {
		st = &agentRuntimeState{}
		e.agents[agentID] = st
	}
	// Keep the requested SessionID in the cached spec: SpecReuseCompatible
	// compares it against the live session id (st.sessionID) so an empty
	// reset-session spec restarts while a repeated original start reuses.
	st.spec = rspec
	st.hasSpec = true
	st.sessionID = sessionID
	st.processState = nodewire.ProcessStateActive
	st.turnActive = false
	st.activeTurnToken = ""
	st.turnRev++
	e.mu.Unlock()
	e.persistState(agentID)
	e.notifySnapshot()

	ack.SessionID = sessionID
	ack.RuntimeVersion = runtimeVersion
	ack.ProcessState = nodewire.ProcessStateActive
	e.stampTurnAck(&ack, agentID)
	e.log.Info("agent started", "agentId", agentID, "runtime", rspec.Runtime,
		"sessionId", ack.SessionID, "commandId", commandID)
	if prevState == nodewire.ProcessStateSleeping {
		// Hub-driven pre-wake (hub.agent.start) of an idle-sleeping agent. The
		// deliver-driven wake path logs the same line from handleDeliver.
		e.log.Info("agent woken from idle sleep", "agentId", agentID,
			"sessionId", ack.SessionID, "commandId", commandID)
	}
	return ack
}

func (e *Executor) handleDeliver(ctx context.Context, commandID string, p nodewire.AgentDeliver) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID, DeliveryID: p.DeliveryID, Seq: p.Seq}
	fail := func(code, msg string) nodewire.Ack {
		ack.ErrorCode = code
		ack.Error = msg
		return ack
	}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		return fail(shared.CodeBadArg, err.Error())
	}
	if p.Text == "" {
		return fail(shared.CodeBadArg, "delivery text is required")
	}
	mode := runtime.Mode(strings.TrimSpace(p.Mode))
	if mode == "" {
		mode = runtime.ModeFollowup
	}
	if mode != runtime.ModeSteer && mode != runtime.ModeFollowup {
		return fail(runtime.CodeUnsupportedMode, "unsupported delivery mode")
	}
	requestID := strings.TrimSpace(p.DeliveryID)
	if requestID == "" {
		requestID = commandID
	}
	ctx = withTraceparent(ctx, p.Traceparent)

	e.mu.Lock()
	st := e.agents[agentID]
	var processState string
	var cachedSpec runtime.AgentSpec
	var hasSpec bool
	var cachedSession string
	var lastAppliedSeq int64
	var lastAppliedMode string
	var lastAppliedDegraded bool
	var lastAppliedDegradeReason string
	if st != nil {
		processState = st.processState
		cachedSpec = st.spec
		hasSpec = st.hasSpec
		cachedSession = st.sessionID
		lastAppliedSeq = st.lastAppliedSeq
		lastAppliedMode = st.lastAppliedMode
		lastAppliedDegraded = st.lastAppliedDegraded
		lastAppliedDegradeReason = st.lastAppliedDegradeReason
	}
	e.mu.Unlock()

	// M6.5 seq idempotency: a delivery whose seq was already applied (Hub
	// replay after an ack loss, or a Node restart where the in-memory done
	// cache is gone) is acknowledged from persisted state. It never calls
	// Manager.Send and never wakes a sleeping agent; ProcessState echoes the
	// current state so the Hub does not mistake it for active.
	if p.Seq > 0 && st != nil && p.Seq <= lastAppliedSeq {
		dupMode := lastAppliedMode
		if dupMode == "" {
			dupMode = string(mode)
		}
		ack.AppliedMode = dupMode
		// Preserve the original application's degraded metadata (never invent
		// duplicate-applied-mode): replay of a busy accepted followup must keep
		// degraded=false so the Hub retries Cancel instead of treating it as an
		// idle-degraded accept, while an originally idle-degraded accept stays
		// degraded and is never cancelled.
		ack.Degraded = boolPtr(lastAppliedDegraded)
		ack.DegradeReason = lastAppliedDegradeReason
		e.stampTurnAck(&ack, agentID)
		ack.SessionID = cachedSession
		if ack.SessionID == "" {
			ack.SessionID = e.backend.SessionID(agentID)
		}
		ack.ProcessState = processState
		ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
		e.log.Info("duplicate delivery seq acknowledged from persisted state",
			"agentId", agentID, "seq", p.Seq, "lastAppliedSeq", lastAppliedSeq, "deliveryId", p.DeliveryID)
		return ack
	}

	switch processState {
	case nodewire.ProcessStateStopped:
		// Explicit hub.agent.stop (or a Node-restart entry with no cached
		// spec): never auto-wake on deliver; only hub.agent.start can.
		e.log.Info("agent deliver rejected: agent is stopped", "agentId", agentID, "deliveryId", p.DeliveryID)
		return fail(shared.CodeAgentNotRunning, "agent is stopped on this node; start it with hub.agent.start")
	case nodewire.ProcessStateSleeping:
		if !hasSpec {
			return fail(shared.CodeAgentNotRunning, "agent is sleeping without a cached spec on this node; start it with hub.agent.start")
		}
		// Wake: resume the preserved session, then deliver. The per-agent FIFO
		// worker serializes wake and any concurrent deliveries for this agent.
		wokenSession, err := e.wakeSleepingAgent(ctx, agentID, cachedSpec, cachedSession)
		if err != nil {
			code := ackErrorCode(err, "start")
			e.log.Warn("agent wake failed", "agentId", agentID, "code", code, "deliveryId", p.DeliveryID)
			// Stay sleeping so a retry can attempt to wake again.
			return fail(code, e.sanitizeError(err.Error(), ""))
		}
		e.log.Info("agent woken from idle sleep", "agentId", agentID, "sessionId", wokenSession, "deliveryId", p.DeliveryID)
	}

	// Hub-pool images are written into the agent workspace and their readable
	// paths injected into the envelope before the runtime sees it. Duplicate
	// seq deliveries returned above are never re-fetched.
	p.Text = e.injectDeliveryImages(ctx, agentID, p.Text)

	var applied runtime.Mode
	var degraded bool
	var degradeReason string
	if detailed, ok := e.backend.(resultSendBackend); ok {
		res, err := detailed.SendWithRequestIDResult(ctx, agentID, p.Text, mode, requestID)
		if err != nil {
			code := ackErrorCode(err, "deliver")
			e.log.Warn("agent deliver failed", "agentId", agentID, "code", code, "deliveryId", p.DeliveryID)
			return fail(code, e.sanitizeError(err.Error(), ""))
		}
		applied, degraded, degradeReason = res.Applied, res.Degraded, res.DegradeReason
	} else {
		var err error
		applied, err = e.backend.SendWithRequestID(ctx, agentID, p.Text, mode, requestID)
		if err != nil {
			code := ackErrorCode(err, "deliver")
			e.log.Warn("agent deliver failed", "agentId", agentID, "code", code, "deliveryId", p.DeliveryID)
			return fail(code, e.sanitizeError(err.Error(), ""))
		}
	}
	if applied == "" {
		applied = mode
	}

	sessionID := e.backend.SessionID(agentID)
	runtimeVersion := e.backend.RuntimeVersion(agentID)
	changed := false
	e.mu.Lock()
	cur := e.agents[agentID]
	if cur == nil && p.Seq > 0 {
		// Defensive: a seq delivery succeeded on a runtime the Node was not
		// tracking. Keep the checkpoint rather than losing it.
		cur = &agentRuntimeState{}
		e.agents[agentID] = cur
		changed = true
	}
	processState = ""
	if cur != nil {
		if sessionID != "" && cur.sessionID != sessionID {
			cur.sessionID = sessionID
			changed = true
		}
		if cur.processState == "" || cur.processState == nodewire.ProcessStateSleeping {
			cur.processState = nodewire.ProcessStateActive
			cur.turnRev++
			changed = true
		}
		if p.Seq > 0 && p.Seq > cur.lastAppliedSeq {
			// The checkpoint (seq + applied mode) is written with the
			// session/processState update BEFORE the ack: the worker only
			// writes node.ack after this handler returns. Seq gaps are accepted
			// in arrival order (the Hub replays in ascending seq order); the
			// checkpoint advances to this seq, so any later lower seq is
			// acknowledged as an already-applied duplicate.
			cur.lastAppliedSeq = p.Seq
			cur.lastAppliedMode = string(applied)
			cur.lastAppliedDegraded = degraded
			cur.lastAppliedDegradeReason = degradeReason
			changed = true
		}
		processState = cur.processState
	}
	e.mu.Unlock()
	if changed {
		e.persistState(agentID)
		e.notifySnapshot()
	}

	ack.AppliedMode = string(applied)
	ack.Degraded = boolPtr(degraded)
	ack.DegradeReason = degradeReason
	e.stampTurnAck(&ack, agentID)
	ack.SessionID = sessionID
	ack.RuntimeVersion = runtimeVersion
	ack.ProcessState = processState
	return ack
}

func (e *Executor) handleStop(ctx context.Context, commandID string, p nodewire.AgentStop) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		ack.ErrorCode = shared.CodeBadArg
		ack.Error = err.Error()
		return ack
	}
	if err := e.backend.Stop(ctx, agentID); err != nil {
		ack.ErrorCode = ackErrorCode(err, "stop")
		ack.Error = e.sanitizeError(err.Error(), "")
		e.log.Warn("agent stop failed", "agentId", agentID, "code", ack.ErrorCode)
		return ack
	}
	e.mu.Lock()
	st := e.agents[agentID]
	stopped := false
	if st != nil {
		st.processState = nodewire.ProcessStateStopped
		st.turnActive = false
		st.activeTurnToken = ""
		st.turnRev++
		if sid := e.backend.SessionID(agentID); sid != "" {
			st.sessionID = sid
		}
		e.stopIdleTimerLocked(agentID)
		ack.SessionID = st.sessionID
		ack.ProcessState = nodewire.ProcessStateStopped
		stopped = true
	}
	e.mu.Unlock()
	if stopped {
		e.persistState(agentID)
		e.notifySnapshot()
	} else {
		ack.SessionID = e.backend.SessionID(agentID)
	}
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	e.stampTurnAck(&ack, agentID)
	e.log.Info("agent stopped", "agentId", agentID, "commandId", commandID)
	return ack
}

func (e *Executor) handleCancel(ctx context.Context, commandID string, p nodewire.AgentCancel) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		ack.ErrorCode = shared.CodeBadArg
		ack.Error = err.Error()
		return ack
	}
	// A cancel bound to a specific turn is delegated to the runtime/adapter
	// conditional cancel (same serial point as the adapter's current turn).
	// Backends without reliable conditional cancel are no-op (never cancel a
	// possibly newer turn).
	if expected := strings.TrimSpace(p.ExpectedTurnToken); expected != "" {
		type conditionalCancelBackend interface {
			CancelTurn(ctx context.Context, agentID, expectedTurnID string) (cancelled bool, err error)
		}
		if cc, ok := e.backend.(conditionalCancelBackend); ok {
			cancelled, err := cc.CancelTurn(ctx, agentID, expected)
			if err != nil {
				ack.ErrorCode = ackErrorCode(err, "cancel")
				ack.Error = e.sanitizeError(err.Error(), "")
				e.log.Warn("agent conditional cancel failed", "agentId", agentID, "code", ack.ErrorCode)
				return ack
			}
			ack.Cancelled = boolPtr(cancelled)
		} else {
			ack.Cancelled = boolPtr(false)
		}
		e.mu.Lock()
		processState := ""
		if st := e.agents[agentID]; st != nil {
			processState = st.processState
		}
		e.mu.Unlock()
		ack.SessionID = e.backend.SessionID(agentID)
		ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
		ack.ProcessState = processState
		e.stampTurnAck(&ack, agentID)
		return ack
	}
	if err := e.backend.Cancel(ctx, agentID); err != nil {
		ack.ErrorCode = ackErrorCode(err, "cancel")
		ack.Error = e.sanitizeError(err.Error(), "")
		e.log.Warn("agent cancel failed", "agentId", agentID, "code", ack.ErrorCode)
		return ack
	}
	e.mu.Lock()
	st := e.agents[agentID]
	processState := ""
	if st != nil {
		processState = st.processState
		if sid := e.backend.SessionID(agentID); sid != "" && sid != st.sessionID {
			st.sessionID = sid
		}
	}
	e.mu.Unlock()
	ack.SessionID = e.backend.SessionID(agentID)
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	ack.ProcessState = processState
	e.stampTurnAck(&ack, agentID)
	return ack
}

// handleCompact delegates one hub.agent.compact command to the owning runtime's
// Compact capability (#54 C1b). It acknowledges ok only after the runtime
// reports compaction finished; a runtime without the capability (or without an
// optional compactBackend) acks COMPACT_UNSUPPORTED so the Hub can surface
// runtime.ErrUnsupported instead of pretending success.
func (e *Executor) handleCompact(ctx context.Context, commandID string, p nodewire.AgentCompact) nodewire.Ack {
	ack := nodewire.Ack{CommandID: commandID}
	agentID := strings.TrimSpace(p.AgentID)
	if err := validateAgentID(agentID); err != nil {
		ack.ErrorCode = shared.CodeBadArg
		ack.Error = err.Error()
		return ack
	}

	// An idle-sleeping agent has its runtime stopped after the idle TTL; compact
	// targets an idle agent, so wake it first (preserving the session) exactly
	// like deliver does. An explicitly stopped agent is never auto-woken.
	e.mu.Lock()
	st := e.agents[agentID]
	var processState string
	var cachedSpec runtime.AgentSpec
	var hasSpec bool
	var cachedSession string
	if st != nil {
		processState = st.processState
		cachedSpec = st.spec
		hasSpec = st.hasSpec
		cachedSession = st.sessionID
	}
	e.mu.Unlock()
	switch processState {
	case nodewire.ProcessStateStopped:
		ack.ErrorCode = shared.CodeAgentNotRunning
		ack.Error = "agent is stopped on this node; start it with hub.agent.start"
		return ack
	case nodewire.ProcessStateSleeping:
		if !hasSpec {
			ack.ErrorCode = shared.CodeAgentNotRunning
			ack.Error = "agent is sleeping without a cached spec on this node; start it with hub.agent.start"
			return ack
		}
		wokenSession, err := e.wakeSleepingAgent(ctx, agentID, cachedSpec, cachedSession)
		if err != nil {
			code := ackErrorCode(err, "start")
			e.log.Warn("agent wake failed", "agentId", agentID, "code", code)
			ack.ErrorCode = code
			ack.Error = e.sanitizeError(err.Error(), "")
			return ack
		}
		e.log.Info("agent woken from idle sleep", "agentId", agentID, "sessionId", wokenSession, "commandId", commandID)
	}

	type compactBackend interface {
		Compact(ctx context.Context, agentID string) error
	}
	cb, ok := e.backend.(compactBackend)
	if !ok {
		ack.ErrorCode = nodewire.CodeAgentCompactUnsupported
		ack.Error = "runtime does not support compact"
		return ack
	}
	if err := cb.Compact(ctx, agentID); err != nil {
		if errors.Is(err, runtime.ErrUnsupported) {
			ack.ErrorCode = nodewire.CodeAgentCompactUnsupported
			ack.Error = "runtime does not support compact"
			return ack
		}
		ack.ErrorCode = ackErrorCode(err, "compact")
		ack.Error = e.sanitizeError(err.Error(), "")
		e.log.Warn("agent compact failed", "agentId", agentID, "code", ack.ErrorCode)
		return ack
	}
	ack.SessionID = e.backend.SessionID(agentID)
	ack.RuntimeVersion = e.backend.RuntimeVersion(agentID)
	e.stampTurnAck(&ack, agentID)
	e.log.Info("agent compacted", "agentId", agentID, "commandId", commandID)
	return ack
}

// wakeSleepingAgent wakes an idle-sleeping agent by resuming its preserved
// session (the deliver wake path). The caller already read the cached spec and
// session from e.agents without holding e.mu. Returns the woken session id.
func (e *Executor) wakeSleepingAgent(ctx context.Context, agentID string, cachedSpec runtime.AgentSpec, cachedSession string) (string, error) {
	sessionID := e.backend.SessionID(agentID)
	if sessionID == "" {
		sessionID = cachedSession
	}
	wakeSpec := cachedSpec
	wakeSpec.SessionID = sessionID
	if err := e.backend.Spawn(ctx, wakeSpec); err != nil {
		return "", err
	}
	wokenSession := e.backend.SessionID(agentID)
	if wokenSession == "" {
		wokenSession = sessionID
	}
	e.mu.Lock()
	if cur := e.agents[agentID]; cur != nil {
		cur.processState = nodewire.ProcessStateActive
		cur.sessionID = wokenSession
		cur.spec = wakeSpec
		cur.spec.SessionID = wokenSession
		cur.hasSpec = true
		cur.turnRev++
	}
	e.mu.Unlock()
	e.persistState(agentID)
	e.notifySnapshot()
	return wokenSession, nil
}

// ---------------------------------------------------------------------------
// M6.4 per-agent lifecycle: state.json persistence, idle sleep/wake, events
// ---------------------------------------------------------------------------

func (e *Executor) stateFilePath(agentID string) string {
	return filepath.Join(e.dataDir, "agents", agentID, "state.json")
}

// loadPersistedStates restores session ids from <dataDir>/agents/<id>/state.json
// on Node start. The runtime spec (and its token) is intentionally not
// persisted, so loaded entries report processState=stopped: they can only be
// resumed via hub.agent.start (which carries a fresh spec + sessionId).
func (e *Executor) loadPersistedStates() {
	if strings.TrimSpace(e.dataDir) == "" {
		return
	}
	agentsDir := filepath.Join(e.dataDir, "agents")
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		agentID := entry.Name()
		if validateAgentID(agentID) != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(agentsDir, agentID, "state.json"))
		if err != nil {
			continue
		}
		var p persistedAgentState
		if err := json.Unmarshal(raw, &p); err != nil {
			e.log.Warn("ignore invalid node state.json", "agentId", agentID, "error", err)
			continue
		}
		e.mu.Lock()
		if _, exists := e.agents[agentID]; !exists {
			e.agents[agentID] = &agentRuntimeState{
				sessionID:                strings.TrimSpace(p.SessionID),
				processState:             nodewire.ProcessStateStopped,
				lastAppliedSeq:           p.LastAppliedSeq,
				lastAppliedMode:          strings.TrimSpace(p.LastAppliedMode),
				lastAppliedDegraded:      p.LastAppliedDegraded,
				lastAppliedDegradeReason: strings.TrimSpace(p.LastAppliedDegradeReason),
			}
		}
		e.mu.Unlock()
	}
}

// persistLock returns the per-agent mutex serializing persistState.
func (e *Executor) persistLock(agentID string) *sync.Mutex {
	e.persistMu.Lock()
	defer e.persistMu.Unlock()
	if e.persistLocks == nil {
		e.persistLocks = make(map[string]*sync.Mutex)
	}
	lock := e.persistLocks[agentID]
	if lock == nil {
		lock = &sync.Mutex{}
		e.persistLocks[agentID] = lock
	}
	return lock
}

// persistState atomically writes <dataDir>/agents/<id>/state.json (0600) with
// only sessionId/processState/lastAppliedSeq/lastAppliedMode. It never writes
// the token, the spec or any Hub-local path.
//
// The whole snapshot → temp write → rename sequence is serialized per agent
// (persistLock), while e.mu is only held for the in-memory copy. Taking the
// snapshot inside that critical section guarantees:
//   - concurrent callers for one agent never race on a shared temp file;
//   - a slow caller with an older snapshot cannot rename after a newer one,
//     so on restart lastAppliedSeq/session never roll back (at-most-once
//     delivery replay relies on a monotonic checkpoint).
func (e *Executor) persistState(agentID string) {
	if validateAgentID(agentID) != nil || strings.TrimSpace(e.dataDir) == "" {
		return
	}
	lock := e.persistLock(agentID)
	lock.Lock()
	defer lock.Unlock()

	e.mu.Lock()
	st := e.agents[agentID]
	if st == nil {
		e.mu.Unlock()
		return
	}
	p := persistedAgentState{
		Version:                  stateFileVersion,
		AgentID:                  agentID,
		SessionID:                st.sessionID,
		ProcessState:             st.processState,
		LastAppliedSeq:           st.lastAppliedSeq,
		LastAppliedMode:          st.lastAppliedMode,
		LastAppliedDegraded:      st.lastAppliedDegraded,
		LastAppliedDegradeReason: st.lastAppliedDegradeReason,
		UpdatedAt:                time.Now().UTC().Format(time.RFC3339),
	}
	hook := e.persistHook
	e.mu.Unlock()

	if hook != nil {
		hook(agentID)
	}

	dir := filepath.Join(e.dataDir, "agents", agentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.log.Warn("persist agent state: create dir failed", "agentId", agentID, "error", err)
		return
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		e.log.Warn("persist agent state: encode failed", "agentId", agentID, "error", err)
		return
	}
	raw = append(raw, '\n')
	tmpFile, err := os.CreateTemp(dir, "state.json.tmp-*")
	if err != nil {
		e.log.Warn("persist agent state: create temp failed", "agentId", agentID, "error", err)
		return
	}
	tmp := tmpFile.Name()
	fail := func(step string, err error) {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		e.log.Warn("persist agent state: "+step+" failed", "agentId", agentID, "error", err)
	}
	if _, err := tmpFile.Write(raw); err != nil {
		fail("write", err)
		return
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		fail("chmod", err)
		return
	}
	if err := tmpFile.Sync(); err != nil {
		fail("sync", err)
		return
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		e.log.Warn("persist agent state: close failed", "agentId", agentID, "error", err)
		return
	}
	if err := os.Rename(tmp, filepath.Join(dir, "state.json")); err != nil {
		_ = os.Remove(tmp)
		e.log.Warn("persist agent state: rename failed", "agentId", agentID, "error", err)
	}
}

// stopIdleTimerLocked cancels any pending idle timer for agentID and bumps its
// generation so an idle-sleep job already queued (or firing) becomes stale.
// Caller holds e.mu.
func (e *Executor) stopIdleTimerLocked(agentID string) {
	e.idleGen[agentID]++
	if t := e.idleTimers[agentID]; t != nil {
		t.Stop()
		delete(e.idleTimers, agentID)
	}
}

// maybeArmIdle (re)arms the idle timer when the agent is active, has no turn in
// flight and its per-agent queue is empty. It runs after every worker job and
// after turn-lifecycle events.
func (e *Executor) maybeArmIdle(agentID string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	st := e.agents[agentID]
	if st == nil || st.processState != nodewire.ProcessStateActive || st.turnActive {
		e.stopIdleTimerLocked(agentID)
		return
	}
	if q := e.queues[agentID]; q != nil && !q.idle() {
		e.stopIdleTimerLocked(agentID)
		return
	}
	if e.idleTTL <= 0 {
		return
	}
	gen := e.idleGen[agentID] + 1
	e.idleGen[agentID] = gen
	if t := e.idleTimers[agentID]; t != nil {
		t.Stop()
	}
	e.idleTimers[agentID] = time.AfterFunc(e.idleTTL, func() { e.onIdleTimer(agentID, gen) })
}

// onIdleTimer fires after the idle TTL. It enqueues an internal sleep job behind
// any already-queued commands so the actual Stop is serialized with the agent's
// FIFO worker (never concurrent with Spawn/Send for the same agent).
func (e *Executor) onIdleTimer(agentID string, gen uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.idleGen[agentID] != gen {
		return
	}
	delete(e.idleTimers, agentID)
	st := e.agents[agentID]
	if st == nil || st.processState != nodewire.ProcessStateActive || st.turnActive {
		return
	}
	q := e.queues[agentID]
	if q == nil || !q.idle() {
		return
	}
	q.push(executorJob{idleSleep: true, idleGen: gen})
}

// runIdleSleep executes one scheduled idle sleep at the head of the agent's
// FIFO queue. An enqueue after the timer fired bumped the generation and makes
// this call a no-op; once Manager.Stop succeeds the agent is sleeping even if a
// new delivery arrived while Stop was in flight (that deliver will wake it).
func (e *Executor) runIdleSleep(agentID string, gen uint64) {
	e.mu.Lock()
	if e.closed || e.idleGen[agentID] != gen {
		e.mu.Unlock()
		return
	}
	st := e.agents[agentID]
	if st == nil || st.processState != nodewire.ProcessStateActive || st.turnActive {
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()

	if err := e.backend.Stop(e.ctx, agentID); err != nil {
		e.log.Warn("idle sleep stop failed", "agentId", agentID, "code", runtime.CodeOf(err),
			"error", e.sanitizeError(err.Error(), ""))
		return
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	st = e.agents[agentID]
	if st == nil || st.processState != nodewire.ProcessStateActive {
		e.mu.Unlock()
		return
	}
	st.processState = nodewire.ProcessStateSleeping
	st.turnActive = false
	st.activeTurnToken = ""
	st.turnRev++
	if sid := e.backend.SessionID(agentID); sid != "" {
		st.sessionID = sid
	}
	sessionID := st.sessionID
	e.mu.Unlock()

	e.persistState(agentID)
	e.notifySnapshot()
	e.log.Info("agent idle sleeping", "agentId", agentID, "sessionId", sessionID)
}

// runEventLoop owns the single consumer of backend.Events(). It observes turn
// lifecycle events for idle-timer accounting and forwards every event to
// outEvents for the connection pump (non-blocking, so it can never stall the
// runtime manager's emit path or the WS read loop).
func (e *Executor) runEventLoop() {
	defer close(e.outEvents)
	for ev := range e.backend.Events() {
		ev = e.observeEvent(ev)
		select {
		case e.outEvents <- ev:
		default:
			e.log.Warn("node runtime event dropped (forward buffer full)", "type", ev.Type, "agentId", ev.AgentID)
		}
	}
}

// observeEvent folds one runtime event into the per-agent lifecycle state and
// triggers the snapshot/timer side effects. It returns the event stamped with
// the node-local EventSeq so the WS pump and Hub can order turnActive updates.
// It never blocks.
func (e *Executor) observeEvent(ev runtime.Event) runtime.Event {
	if ev.AgentID == "" {
		return ev
	}
	agentID := ev.AgentID
	sessionChanged := false
	turnChanged := false

	// Lifecycle/status events that can follow a runtime crash or restart are
	// reconciled against the authoritative backend state before taking e.mu.
	// A crashed/restarting runtime must clear a stale turnActive (otherwise
	// idle sleep never arms and health digests stay busy), while a reconnect
	// that happens during a genuinely running turn must keep it active.
	reconcileTurn := false
	var reconcileState runtime.State
	var reconcileErr error
	if e.backend != nil {
		switch ev.Type {
		case runtime.EventReady:
			reconcileTurn = true
		case runtime.EventStatus:
			reconcileTurn = statusReconcilesTurn(ev.Status)
		}
	}
	if reconcileTurn {
		reconcileState, reconcileErr = e.backend.State(agentID)
	}

	e.mu.Lock()
	// P1 heartbeat digest: eventSeq advances whenever the executor observes an
	// event for this agent (the point just before runEventLoop fans it out as
	// node.agent.event). It is monotonic for the node process, which also
	// guarantees monotonicity within one Hub connection; an event dropped by a
	// full forward buffer still advances the counter so the Hub sees a gap.
	e.eventSeqs[agentID]++
	ev.EventSeq = e.eventSeqs[agentID]
	e.lastEventAt[agentID] = time.Now().UTC().Format(time.RFC3339Nano)
	st := e.agents[agentID]
	hadState := st != nil
	if st != nil && ev.SessionID != "" && ev.SessionID != st.sessionID {
		st.sessionID = ev.SessionID
		sessionChanged = true
	}
	stateChanged := false
	switch ev.Type {
	case runtime.EventTurnStarted:
		if st != nil && st.processState == nodewire.ProcessStateActive {
			if !st.turnActive {
				st.turnActive = true
				turnChanged = true
				stateChanged = true
			}
			token := strings.TrimSpace(ev.TurnID)
			if token == "" {
				token = fmt.Sprintf("turn-seq-%d", ev.EventSeq)
			}
			if st.activeTurnToken != token {
				st.activeTurnToken = token
				stateChanged = true
			}
			ev.TurnToken = token
			e.stopIdleTimerLocked(agentID)
		}
	case runtime.EventTurnFinished, runtime.EventFatal:
		if st != nil && st.turnActive {
			st.turnActive = false
			st.activeTurnToken = ""
			turnChanged = true
			stateChanged = true
		}
	case runtime.EventStatus, runtime.EventReady:
		if st != nil && st.turnActive && reconcileTurn &&
			statusConfirmsTurnInactive(ev.Status, reconcileState, reconcileErr) {
			st.turnActive = false
			st.activeTurnToken = ""
			turnChanged = true
			stateChanged = true
		}
	}
	if st != nil && stateChanged {
		st.turnRev++
	}
	if st != nil {
		ev.TurnRev = st.turnRev
	}
	ev.BootID = e.bootID
	e.mu.Unlock()

	if sessionChanged {
		e.persistState(agentID)
	}
	if turnChanged {
		e.notifySnapshot()
	}
	switch ev.Type {
	case runtime.EventTurnFinished, runtime.EventFatal:
		e.maybeArmIdle(agentID)
		if sessionChanged && !turnChanged {
			e.notifySnapshot()
		}
	case runtime.EventReady:
		// "ready" snapshot trigger (start completion). If the state does not
		// exist yet (ready can race ahead of handleStart's bookkeeping),
		// handleStart notifies instead.
		if turnChanged {
			e.maybeArmIdle(agentID)
		}
		if hadState || sessionChanged {
			e.notifySnapshot()
		}
	default:
		if turnChanged {
			e.maybeArmIdle(agentID)
		}
		if sessionChanged && !turnChanged {
			e.notifySnapshot()
		}
	}
	return ev
}

// statusReconcilesTurn reports whether a runtime status event describes a
// runtime lifecycle boundary whose turn active state should be re-checked
// against the backend (crash/restart/stall/error/completion/reconnect).
func statusReconcilesTurn(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "restarting", "ready", "idle", "stalled", "error", "fatal", "stopped", "offline":
		return true
	}
	return false
}

// statusConfirmsTurnInactive reports whether a lifecycle status event (with
// the backend state queried for the same agent) proves no turn is active.
// "restarting" is definitive: the supervisor emits it only after the runtime
// stopped and is being restarted. Other statuses require an authoritative
// backend state that is not StateRunning, so a reconnect/status event that
// races an active turn never marks it idle.
func statusConfirmsTurnInactive(status string, state runtime.State, stateErr error) bool {
	if strings.EqualFold(strings.TrimSpace(status), "restarting") {
		return stateErr != nil || state != runtime.StateRunning
	}
	if stateErr != nil {
		return false
	}
	return state != runtime.StateRunning
}

// defaultDigestQueueLimit mirrors the runtime manager's default follow-up
// queue cap when an agent spec leaves FollowupQueueMax unset.
const defaultDigestQueueLimit = 20

// HealthDigest returns the node-local running summary carried by
// node.heartbeat (P1): one AgentDigest per known agent, sorted by agentId.
//
//   - processState / sessionId / lastAppliedSeq / turnActive come from the
//     same node-local state as Snapshot();
//   - eventSeq is the per-agent monotonic counter advanced in observeEvent
//     (see the comment there);
//   - queueDepth is the waiting-job count of the per-agent executor FIFO and
//     queueFull is true when that depth reaches the spec's positive
//     FollowupQueueMax (or the runtime default when unset).
func (e *Executor) HealthDigest() []nodewire.AgentDigest {
	if e == nil {
		return []nodewire.AgentDigest{}
	}
	ids := e.locallyPresentAgentIDs()
	e.mu.Lock()
	defer e.mu.Unlock()

	out := make([]nodewire.AgentDigest, 0, len(ids))
	for _, agentID := range ids {
		st := e.agents[agentID]
		d := nodewire.AgentDigest{
			AgentID:     agentID,
			EventSeq:    e.eventSeqs[agentID],
			LastEventAt: e.lastEventAt[agentID],
		}
		if st != nil {
			d.ProcessState = st.processState
			d.LastAppliedSeq = st.lastAppliedSeq
			d.SessionID = st.sessionID
			d.TurnActive = st.turnActive
			d.TurnRev = st.turnRev
			if st.turnActive {
				d.TurnToken = st.activeTurnToken
			}
		}
		if d.SessionID == "" && e.backend != nil {
			d.SessionID = e.backend.SessionID(agentID)
		}
		if q := e.queues[agentID]; q != nil {
			d.QueueDepth = q.depth()
		}
		limit := defaultDigestQueueLimit
		if st != nil && st.hasSpec && st.spec.FollowupQueueMax > 0 {
			limit = st.spec.FollowupQueueMax
		}
		d.QueueFull = limit > 0 && d.QueueDepth >= limit
		out = append(out, d)
	}
	return out
}

// runtimeSpec explicitly rebuilds the runtime.AgentSpec from the wire DTO.
// Only the Node knows local paths: Cwd is <workspaceRoot>/<agentId> (created
// 0700), WorktreePath is intentionally empty and Env carries only the agent's
// own MCP token plus the four per-agent git identity fields
// (GIT_AUTHOR_NAME/EMAIL, GIT_COMMITTER_NAME/EMAIL; empty committer falls back
// to author). Branch is guidance metadata, never a worktree path.
func (e *Executor) runtimeSpec(w nodewire.AgentSpec) (runtime.AgentSpec, string, error) {
	if err := validateAgentID(w.AgentID); err != nil {
		return runtime.AgentSpec{}, shared.CodeBadArg, err
	}
	if strings.TrimSpace(w.Runtime) == "" {
		return runtime.AgentSpec{}, shared.CodeBadArg, errors.New("spec.runtime is required")
	}
	if w.Runtime == shared.RuntimeDSH && (strings.TrimSpace(w.Model) == "" || strings.TrimSpace(w.Provider) == "") {
		defaults := dshconfig.Read()
		if strings.TrimSpace(w.Model) == "" {
			w.Model = strings.TrimSpace(defaults.Model)
		}
		if strings.TrimSpace(w.Provider) == "" {
			w.Provider = strings.TrimSpace(defaults.Provider)
		}
		if w.Model == "" || w.Provider == "" {
			return runtime.AgentSpec{}, shared.CodeRuntimeConfigRequired,
				errors.New("runtime dsh requires model and provider (configure the agent or the node's local DSH default model)")
		}
	}

	dir, err := e.agentDir(w.AgentID)
	if err != nil {
		return runtime.AgentSpec{}, shared.CodeBadArg, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return runtime.AgentSpec{}, runtime.CodeSpawnFailed, fmt.Errorf("create agent workspace: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		e.log.Debug("agent workspace chmod failed", "agentId", w.AgentID, "error", err)
	}

	tokenEnv := strings.TrimSpace(w.TokenEnv)
	if tokenEnv == "" {
		tokenEnv = defaultAgentTokenEnv
	}
	shared := w.AgentSpec
	shared.TokenEnv = tokenEnv
	if len(shared.Skills) == 0 {
		shared.Skills = nil
	}
	out := runtime.AgentSpec{
		AgentSpec:    shared,
		Cwd:          dir,
		Env:          map[string]string{tokenEnv: w.Token},
		WorktreePath: "",
	}
	// Per-agent git identity travels as additive wire fields and reaches the
	// runtime child process only through env (never gitconfig).
	if v := strings.TrimSpace(w.GitAuthorName); v != "" {
		out.Env["GIT_AUTHOR_NAME"] = v
	}
	if v := strings.TrimSpace(w.GitAuthorEmail); v != "" {
		out.Env["GIT_AUTHOR_EMAIL"] = v
	}
	if v := strings.TrimSpace(w.GitCommitterName); v != "" {
		out.Env["GIT_COMMITTER_NAME"] = v
	} else if v := strings.TrimSpace(w.GitAuthorName); v != "" {
		out.Env["GIT_COMMITTER_NAME"] = v
	}
	if v := strings.TrimSpace(w.GitCommitterEmail); v != "" {
		out.Env["GIT_COMMITTER_EMAIL"] = v
	} else if v := strings.TrimSpace(w.GitAuthorEmail); v != "" {
		out.Env["GIT_COMMITTER_EMAIL"] = v
	}
	return out, "", nil
}

// ---------------------------------------------------------------------------
// Workspace path safety
// ---------------------------------------------------------------------------

// safeAgentIDPattern accepts a single path-safe segment (agent slugs are
// lowercase; legacy/test ids may use uppercase, digits, dot, underscore, dash).
var safeAgentIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// validateAgentID rejects ids that could escape the workspace root.
func validateAgentID(agentID string) error {
	if agentID == "" {
		return errors.New("agentId is required")
	}
	if len(agentID) > maxAgentIDLen {
		return errors.New("agentId is too long")
	}
	if !safeAgentIDPattern.MatchString(agentID) {
		return errors.New("agentId must be a single safe path segment")
	}
	if filepath.Base(agentID) != agentID || filepath.Clean(agentID) != agentID {
		return errors.New("agentId must be a single safe path segment")
	}
	return nil
}

// agentDir resolves <workspaceRoot>/<agentId> and verifies it stays inside the
// workspace root.
func (e *Executor) agentDir(agentID string) (string, error) {
	if err := validateAgentID(agentID); err != nil {
		return "", err
	}
	dir := filepath.Join(e.workspaceRoot, agentID)
	rel, err := filepath.Rel(e.workspaceRoot, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("agent workspace escapes the workspace root")
	}
	return dir, nil
}

// ---------------------------------------------------------------------------
// Ack error mapping / sanitization
// ---------------------------------------------------------------------------

// ackErrorCode maps a runtime error onto the wire ack error code. Unknown
// runtime errors keep their structured code; a missing runtime becomes
// AGENT_NOT_RUNNING so the Hub can render an actionable state.
func ackErrorCode(err error, op string) string {
	if err == nil {
		return ""
	}
	if code := runtime.CodeOf(err); code != "" {
		switch code {
		case runtime.CodeAgentNotFound:
			return shared.CodeAgentNotRunning
		case runtime.CodeNotReady, runtime.CodeStopped:
			if op == "deliver" || op == "cancel" {
				return shared.CodeAgentNotRunning
			}
		}
		return code
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return runtime.CodeDeliverTimeout
	case errors.Is(err, context.Canceled):
		return runtime.CodeStopped
	}
	return shared.CodeInternal
}

var agentTokenPattern = regexp.MustCompile(`aga_[A-Za-z0-9_-]+`)

// sanitizeError returns a single-line, length-bounded error message with the
// agent token and Node-local paths removed. Ack errors go back to the Hub, so
// they must never carry credentials or filesystem layout.
func (e *Executor) sanitizeError(msg, token string) string {
	msg = strings.Join(strings.Fields(msg), " ")
	if token = strings.TrimSpace(token); token != "" {
		msg = strings.ReplaceAll(msg, token, "[redacted]")
	}
	msg = agentTokenPattern.ReplaceAllString(msg, "[redacted]")
	for _, p := range []struct{ path, repl string }{
		{e.workspaceRoot, "<workspace>"},
		{e.dataDir, "<node-data>"},
	} {
		if p.path != "" && p.path != "/" {
			msg = strings.ReplaceAll(msg, p.path, p.repl)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		msg = strings.ReplaceAll(msg, home, "<home>")
	}
	if runes := []rune(msg); len(runes) > maxAckErrorLen {
		msg = string(runes[:maxAckErrorLen]) + "…"
	}
	return msg
}

// ---------------------------------------------------------------------------
// Bounded command-id ack cache
// ---------------------------------------------------------------------------

// ackCache remembers the Ack produced for recent command ids so a Hub retry
// (same commandId) is acknowledged with the original result without running
// the command again. FIFO eviction bounds memory.
type ackCache struct {
	mu    sync.Mutex
	max   int
	items map[string]nodewire.Ack
	order []string
}

func newAckCache(max int) *ackCache {
	if max <= 0 {
		max = ackCacheSize
	}
	return &ackCache{max: max, items: make(map[string]nodewire.Ack)}
}

func (c *ackCache) get(commandID string) (nodewire.Ack, bool) {
	if c == nil || commandID == "" {
		return nodewire.Ack{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ack, ok := c.items[commandID]
	return ack, ok
}

func (c *ackCache) put(commandID string, ack nodewire.Ack) {
	if c == nil || commandID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[commandID]; ok {
		c.items[commandID] = ack
		return
	}
	for len(c.order) >= c.max {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.items, oldest)
	}
	c.items[commandID] = ack
	c.order = append(c.order, commandID)
}

// effectiveCommandID follows the wire rule: the ack commandId is the frame id
// the Hub sent (for deliveries the Hub uses the delivery id). Payload
// commandId is the fallback for frames without an id.
func effectiveCommandID(frameID, payloadCommandID string) string {
	if id := strings.TrimSpace(frameID); id != "" {
		return id
	}
	return strings.TrimSpace(payloadCommandID)
}

// agentEventFromRuntime maps runtime.Event to the wire node.agent.event DTO.
// Both are the neutral protocol.Event, so the conversion is a no-op and any
// shared field added to the protocol flows to the wire automatically.
func agentEventFromRuntime(ev runtime.Event) nodewire.AgentEvent {
	return nodewire.AgentEvent(ev)
}

// traceparentContextKey carries the W3C traceparent from a hub.agent.deliver
// frame into the runtime manager (ManagerDeps.TraceparentFromContext).
type traceparentContextKey struct{}

func withTraceparent(ctx context.Context, traceparent string) context.Context {
	if strings.TrimSpace(traceparent) == "" {
		return ctx
	}
	return context.WithValue(ctx, traceparentContextKey{}, traceparent)
}

func traceparentFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(traceparentContextKey{}).(string)
	return value
}
