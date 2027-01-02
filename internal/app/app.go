// Package app is the application layer: use-case orchestration across domains,
// transactions, runtime port calls and event publication (D1 §3.3 / §4.1).
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/delivery"
	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/dshconfig"
	"agent-groups/internal/platform/events"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/runtime"
)

// Deps are the application dependencies, assembled in cmd/agent-groups.
type Deps struct {
	Store ports.Store
	// Runtime is the execution port. Production leaves it nil: the hub then
	// runs in node mode and routes execution to ag-node through nodeBroker
	// (M6.3). Tests inject a runtime.Port fake here and stay in the legacy
	// in-process mode; New wraps it via runtime.AsAgentRuntime.
	Runtime   runtime.Port
	Bus       *events.Bus
	Detector  ports.RuntimeDetector
	Knowledge ports.Knowledge
	Boards    ports.BoardStore
	Git       ports.GitCommitter
	DataDir   string
	Version   string
	MCPURL    string
	PublicURL string
	// DeliveryWindow is the coalescing window (D3 delivery.windowMs, default 1s).
	DeliveryWindow time.Duration
	// ObsEnabled controls the /meta obs block (log paths).
	ObsEnabled bool
	// MCPToolTimeout bounds sync MCP tool calls (D3: 30s default).
	MCPToolTimeout time.Duration
	// PageRouterTimeout bounds page_router push/replace waiting for the Boss
	// page result POST (default 10s, shorter than MCPToolTimeout).
	PageRouterTimeout time.Duration
	// MCPQPS is the per-agent tool-call rate limit (D3: 10 QPS default).
	MCPQPS int
	// DeliveryBatchLimit / DeliveryRetryMax / DeliveryRetryBackoff implement
	// D3 §2.6 delivery batching + retry (config [delivery]).
	DeliveryBatchLimit   int
	DeliveryRetryMax     int
	DeliveryRetryBackoff time.Duration
	// DeliveryPendingRetryBase / DeliveryPendingRetryMax bound the automatic
	// pending-delivery re-drain backoff after transport/backpressure failures
	// (defaults 500ms initial, 30s cap). Zero selects the defaults.
	DeliveryPendingRetryBase time.Duration
	DeliveryPendingRetryMax  time.Duration
	// Delivery retry budgets before a pending row is dead-lettered (F2 I1/I4).
	// Backpressure rows are bounded much tighter than transport rows; zero
	// selects the defaults in delivery_budget.go.
	DeliveryBackpressureMaxAttempts int
	DeliveryBackpressureMaxAge      time.Duration
	DeliveryTransportMaxAttempts    int
	DeliveryTransportMaxAge         time.Duration
	// TmpRetention / TmpMaxPerAgentMB clean tool-output tmp dirs (D3 §5 tmp.*).
	TmpRetentionDays int
	TmpMaxPerAgentMB int
	// ImageMaxBytes / ImagePoolMaxBytes bound the Hub image pool (per file /
	// total). Zero selects the defaults (5 MiB / 1 GiB).
	ImageMaxBytes     int64
	ImagePoolMaxBytes int64
	// TurnRecords / Metrics enable obs-shape §4/§5 file writers.
	TurnRecords bool
	Metrics     bool
	// ObsRotation bounds obs JSONL/log files and maintenance cleanup
	// (obs.retention_days / obs.max_total_mb; zero selects the defaults).
	ObsRotation obs.LogRotation
	// Tracer is the OTel wrapper (obs-shape §3; optional).
	Tracer *obs.Tracer
	Logger *slog.Logger
	// WatchdogTickInterval overrides the #70 watchdog scheduler cadence
	// (default 5s). Zero selects DefaultWatchdogTickInterval.
	WatchdogTickInterval time.Duration
}

// App is the application service root.
type App struct {
	store                ports.Store
	runtime              runtime.AgentRuntime
	bus                  *events.Bus
	detector             ports.RuntimeDetector
	knowledge            ports.Knowledge
	boards               ports.BoardStore
	git                  ports.GitCommitter
	idemMu               sync.Mutex
	idem                 map[string]string
	requests             *Requests
	imageMu              sync.Mutex
	dataDir              string
	version              string
	mcpURL               string
	publicURL            string
	imageFileLimit       int64
	imageTotalLimit      int64
	window               time.Duration
	obsEnabled           bool
	mcpToolTimeout       time.Duration
	mcpQPS               int
	pageRouter           *pageRouterState
	batchLimit           int
	deliveryRetryMax     int
	deliveryRetryBackoff time.Duration

	tmpRetentionDays int
	tmpMaxPerAgentMB int
	obsRotation      obs.LogRotation
	tracer           *obs.Tracer
	turnRecorder     *obs.TurnRecorder
	metricsWriter    *obs.MetricsWriter
	sseConnections   int64
	errorCounter     int64
	runtimeFatalMu   sync.Mutex
	runtimeFatal     map[string]int64
	rateMu           sync.Mutex
	rateWindows      map[string][]time.Time
	sayGateRetryMu   sync.Mutex
	sayGateRetry     map[string]time.Time // rejected clientRequestIds that get one gate-free retry (#87 T2)
	startedAt        time.Time
	log              *slog.Logger

	// watchdogTickInterval is the #70 watchdog scheduler cadence (0 = default).
	watchdogTickInterval time.Duration

	// patrolMu guards patrolLastTickAt, the last automatic patrol tick time
	// (RFC3339, "" until the first tick) surfaced by patrol_status (#148).
	patrolMu         sync.Mutex
	patrolLastTickAt string

	dispatcher *deliveryDispatcher
	inbox      Inbox

	// Pending-delivery auto-drain loop lifecycle (delivery_auto_drain.go):
	// pendingStopped gates new wakeups, pendingWake wakes the loop. The signal
	// sets and per-agent retry state live in deliveryCoordinator.
	pendingMu      sync.Mutex
	pendingWake    chan struct{}
	pendingStopped bool

	// M6.5 delivery serialization: one mutex per agent across live batches,
	// replay and backlog sends (seq order must never be violated), bounded
	// markers for rows cancelled by a site change / node revoke while a send
	// was being prepared or was in flight, the in-flight room set and the
	// auto-drain scheduling state. The coordinator is the single owner of all
	// of that and the retry-budget policy.
	deliveryCoord     *deliveryCoordinator
	deliveryCoordOnce sync.Once

	// Per-agent explicit lifecycle serialization (start/stop/restart/continue/
	// reset_session/archive/config runtime changes): a slow runtime Spawn/Stop
	// or a concurrent manager action must not race into archived->idle.
	lifecycleLocksMu sync.Mutex
	lifecycleLocks   map[string]*sync.Mutex

	// Per-file knowledge mutation serialization (kb_*, knowledge_*,
	// Boss PUT): file write/read-modify-write and its audit/FTS/git side
	// effects commit in write order for the same canonical path.
	knowledgeLocksMu sync.Mutex
	knowledgeLocks   map[string]*sync.Mutex

	// 8-T3 in-memory delivered instruction/skill version per agent (digest).
	// Empty/absent = unknown (fresh Hub process or restart → at most one safe
	// refresh resend on the next real delivery).
	instructionVersionMu sync.Mutex
	instructionVersions  map[string]string

	nodeConnsMu sync.RWMutex
	nodeConns   map[string]NodeConnection

	// REL-4 in-memory tracking of dispatched node.update / rollback commands so
	// the node's UPDATE_FAILED ack (immediate failure or after an automatic
	// rollback) is logged/audited. Bounded by command age; never persisted.
	nodeUpdateMu   sync.Mutex
	nodeUpdateCmds map[string]nodeUpdateCommand

	// P1 in-memory connection evidence per node (epoch/heartbeat digest/pong);
	// never persisted (see node_evidence.go).
	nodeEvidenceMu sync.Mutex
	nodeEvidence   map[string]*nodeEvidence

	// P1-C read-only channel-health projection bookkeeping: first time each
	// agent entered its current abnormal health state (in-memory only, updated
	// when the projection is computed; never persisted).
	healthMu    sync.Mutex
	healthSince map[string]healthSinceState

	// P1-D reconciler in-memory bookkeeping (node health transitions, agent
	// health transition dedupe, auto-recovery backoff/quota log dedupe).
	// Never persisted; quota counts come from audit_log.
	reconcilerMu       sync.Mutex
	reconcilerNodes    map[string]nodeReconcilerState
	reconcilerAgents   map[string]agentReconcilerState
	reconcilerPingFail map[string]bool
	reconcilerActions  *reconcilerActionRunner

	// #97 W2: cross-agent upstream incident notice aggregation (in-memory
	// only; the incident itself is derived from agent_error_events):
	//   - NoticeAt: group key + recipient -> time of the last aggregated
	//     incident notice (window rate limit);
	//   - Deferred: group key -> lone upstream episode notices held for
	//     upstreamIncidentDebounce so a simultaneous burst collapses into one
	//     incident notice instead of per-agent noise.
	upstreamIncidentMu       sync.Mutex
	upstreamIncidentNoticeAt map[string]time.Time
	upstreamIncidentDeferred map[string]*upstreamIncidentDeferredGroup

	// M6.3 node execution: enabled when Deps.Runtime is nil. broker implements
	// runtime.AgentRuntime over the node WebSocket; localNodeID is the
	// auto-started local node used as the default placement target.
	// nodeExecution records that construction-time choice (used by tests); all
	// runtime/placement behavior routes through nil-safe broker methods.
	nodeExecution bool
	broker        *nodeBroker
	localNodeMu   sync.RWMutex
	localNodeID   string

	// turns tracks the per-agent current turn for the D2 §8.1 reply contract.
	turnsMu sync.Mutex
	turns   map[string]*turnState

	// working is the ephemeral H3 in-room working/thinking indicator state
	// (agent.working SSE); never persisted into messages or the DB.
	workingMu sync.Mutex
	working   map[string]workingState

	// lastErrors is the last runtime/spawn failure per agent (diagnostic
	// projection; cleared on the next healthy ready/turn). See last_error.go.
	lastErrMu  sync.Mutex
	lastErrors map[string]agentLastError
	// interruptedTurnIDs records, per agent, the TurnID of the most recent
	// retryable-timeout interrupted turn (in-memory only; cleared on recovery).
	// Additive projection for #42 S2; deliberately not persisted so no DB
	// schema/wire change is needed (lost on Hub restart).
	interruptedTurnMu  sync.Mutex
	interruptedTurnIDs map[string]string
	// stalledNotifiedTurnIDs dedupes agent.stalled notices (#42 S3): per agent
	// it stores the last interrupted TurnID already notified. Cleared on
	// recovery alongside lastError/interruptedTurnId (in-memory only).
	stalledNoticeMu        sync.Mutex
	stalledNotifiedTurnIDs map[string]string

	// errorClasses records the explicit classification of each agent's CURRENT
	// error event (code/retryable/recoverable/session; in-memory only). The Hub
	// narrow error->idle recovery (agent_recovery.go) trusts only this record,
	// never error text or stale dead-letter rows. Entering error writes it;
	// returning to idle/running/starting (or a new session) clears it.
	errClassMu sync.Mutex
	errClasses map[string]agentErrorClass

	// compactIntents is the in-memory per-agent compact intent state machine
	// (#54 C2a: requested -> queued -> running -> done | failed). Never
	// persisted (no DB schema change); every transition writes an audit row.
	compactMu      sync.Mutex
	compactIntents map[string]compactIntent

	// compactFeedbackRooms maps an agent (the CoS) to the room where the Boss
	// last issued /compact so the completion feedback lands in the same room
	// (#54 C2b). In-memory only.
	compactFeedbackMu    sync.Mutex
	compactFeedbackRooms map[string]string

	// boardMu serialises whiteboard read-modify-write (content truth is markdown,
	// D4 §2.2: single-process mutex is the serialization point).
	boardMu sync.Mutex

	// e2eFakeRuntime exposes the in-process fake runtime in GET /meta so the
	// E2E harness can create the first leader through the UI. Env gated:
	// AG_E2E_FAKE_RUNTIME=1 (never visible to normal users).
	e2eFakeRuntime bool

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New builds the application service root.
func New(d Deps) *App {
	var rt runtime.AgentRuntime
	if d.Runtime != nil {
		rt = runtime.AsAgentRuntime(d.Runtime)
	}
	bus := d.Bus
	if bus == nil {
		bus = events.New()
	}
	window := d.DeliveryWindow
	if window <= 0 {
		window = time.Duration(delivery.WindowMs) * time.Millisecond
	}
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	obsRotation := d.ObsRotation.Normalize()
	var turnRecorder *obs.TurnRecorder
	if d.TurnRecords {
		turnRecorder = obs.NewTurnRecorderWithRotation(filepath.Join(d.DataDir, "logs"), obsRotation)
	}
	var metricsWriter *obs.MetricsWriter
	if d.Metrics {
		metricsWriter = obs.NewMetricsWriterWithRotation(d.DataDir, obsRotation)
	}
	a := &App{
		store:                d.Store,
		runtime:              rt,
		bus:                  bus,
		detector:             d.Detector,
		knowledge:            d.Knowledge,
		boards:               d.Boards,
		git:                  d.Git,
		idem:                 map[string]string{},
		dataDir:              d.DataDir,
		version:              d.Version,
		mcpURL:               d.MCPURL,
		publicURL:            d.PublicURL,
		window:               window,
		obsEnabled:           d.ObsEnabled,
		mcpToolTimeout:       d.MCPToolTimeout,
		mcpQPS:               d.MCPQPS,
		pageRouter:           newPageRouterState(d.PageRouterTimeout),
		batchLimit:           clampBatchLimit(d.DeliveryBatchLimit),
		deliveryRetryMax:     d.DeliveryRetryMax,
		deliveryRetryBackoff: d.DeliveryRetryBackoff,

		tmpRetentionDays:       d.TmpRetentionDays,
		tmpMaxPerAgentMB:       d.TmpMaxPerAgentMB,
		obsRotation:            obsRotation,
		imageFileLimit:         d.ImageMaxBytes,
		imageTotalLimit:        d.ImagePoolMaxBytes,
		tracer:                 d.Tracer,
		turnRecorder:           turnRecorder,
		metricsWriter:          metricsWriter,
		runtimeFatal:           map[string]int64{},
		lastErrors:             map[string]agentLastError{},
		interruptedTurnIDs:     map[string]string{},
		stalledNotifiedTurnIDs: map[string]string{},
		errClasses:             map[string]agentErrorClass{},
		compactIntents:         map[string]compactIntent{},
		compactFeedbackRooms:   map[string]string{},
		rateWindows:            map[string][]time.Time{},
		sayGateRetry:           map[string]time.Time{},
		startedAt:              time.Now().UTC(),
		log:                    logger,
		watchdogTickInterval:   d.WatchdogTickInterval,
		nodeConns:              map[string]NodeConnection{},
		nodeEvidence:           map[string]*nodeEvidence{},
		healthSince:            map[string]healthSinceState{},
		reconcilerNodes:        map[string]nodeReconcilerState{},
		reconcilerAgents:       map[string]agentReconcilerState{},
		reconcilerActions:      newReconcilerActionRunner(),
		turns:                  map[string]*turnState{},
		working:                map[string]workingState{},
		e2eFakeRuntime:         os.Getenv("AG_E2E_FAKE_RUNTIME") == "1",
		pendingWake:            make(chan struct{}, 1),
	}
	a.deliveryCoord = newDeliveryCoordinator(deliveryBudgetConfig{
		backpressureMaxAttempts: d.DeliveryBackpressureMaxAttempts,
		backpressureMaxAge:      d.DeliveryBackpressureMaxAge,
		transportMaxAttempts:    d.DeliveryTransportMaxAttempts,
		transportMaxAge:         d.DeliveryTransportMaxAge,
		pendingRetryBase:        d.DeliveryPendingRetryBase,
		pendingRetryMax:         d.DeliveryPendingRetryMax,
	})
	a.requests = newRequests(a)
	a.dispatcher = newDeliveryDispatcher(a)
	// M6.3: no injected runtime => Hub is control-plane only; agents are
	// executed by ag-node and reached through nodeBroker, which satisfies
	// runtime.AgentRuntime directly.
	if rt == nil {
		a.nodeExecution = true
		a.broker = newNodeBroker(a)
		a.runtime = a.broker
	} else {
		a.runtime = rt
	}
	a.requests.registerWorkDecisionHandlers()
	return a
}

// Bus exposes the SSE event bus to the hub inbound layer.
func (a *App) Bus() *events.Bus { return a.bus }

// Store exposes the persistence root (hub metadata/tests only).
func (a *App) Store() ports.Store { return a.store }

// Start launches background loops (delivery flush + runtime events).
func (a *App) Start(ctx context.Context) {
	a.mu.Lock()
	if a.cancel != nil {
		a.mu.Unlock()
		return
	}
	a.ctx, a.cancel = context.WithCancel(ctx)
	runCtx := a.ctx
	a.mu.Unlock()

	a.normalizeFixedSites(runCtx)
	a.warnLegacyPromptOverrides()
	a.dispatcher.start(runCtx)
	a.startPendingDeliveryRetryLoop(runCtx)
	// M6.6: converge agents left in an unconfirmed transitional state by a
	// previous hub process (starting/running → stalled; idle/stopped untouched)
	// before pending deliveries start waiting for a node hello.
	a.reconcileAgentsOnStartup(runCtx)
	// #71: one-time idempotent data migration of legacy issue statuses
	// (open/accepting/rejected/closed → the issue lifecycle); reports to log
	// and an issue.status.migrate audit row when rows actually move.
	a.migrateIssueStatusesOnStartup(runCtx)
	// #92 P2b: one-time idempotent cleanup of legacy pending requests that can
	// no longer be decided (Handbacks on done tasks, old Final Rollups on
	// closed issues) → superseded so they stop showing up as pending.
	a.reconcileStalePendingRequestsOnStartup(runCtx)
	// Pending "restart when idle" intents are persisted on the agent row and
	// survive a Hub restart: re-apply them for idle agents now (node mode waits
	// for the node's hello before touching an unreachable node's agents).
	a.resumePendingRestarts(runCtx)
	a.recoverQueuedDeliveries(runCtx)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.maintenanceLoop(runCtx)
	}()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.metricsLoop(runCtx)
	}()
	// #70: watchdog scheduler (due-scan → CAS claim → fire Notice + audit).
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.watchdogLoop(runCtx)
	}()
	// #148: automatic patrol loop (read-only checks → patrol.reminder notices + audit).
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.patrolLoop(runCtx)
	}()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.consumeRuntimeEvents(runCtx)
	}()
	if a.broker != nil {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			a.nodeReconcilerLoop(runCtx)
		}()
	}
}

// warnLegacyPromptOverrides logs a one-line warning at startup when an old
// config.toml still carries the retired global [prompts] role_* overrides. M9
// ignores them at runtime (fixed L0 + per-agent personas/templates instead);
// the TOML keys stay parseable for one release so existing configs load.
func (a *App) warnLegacyPromptOverrides() {
	cfg, err := a.Settings()
	if err != nil {
		return
	}
	set := make([]string, 0, 3)
	if strings.TrimSpace(cfg.Prompts.RoleLeader) != "" {
		set = append(set, "role_leader")
	}
	if strings.TrimSpace(cfg.Prompts.RoleNiuma) != "" {
		set = append(set, "role_niuma")
	}
	if strings.TrimSpace(cfg.Prompts.RoleCoS) != "" {
		set = append(set, "role_cos")
	}
	if len(set) > 0 {
		a.log.Warn("legacy config.toml [prompts] overrides are ignored since M9; edit per-agent personas or persona templates instead",
			"ignoredKeys", strings.Join(set, ","))
	}
}

// reconcileAgentsOnStartup is the M6.6 hub startup reconcile. A fresh hub has no
// node connections yet, so a DB `starting`/`running` agent cannot be confirmed:
// mark it `stalled` (session kept, recoverable via explicit start or delivery
// auto-wake). `idle` is deliberately untouched so a node hello replay can still
// auto-wake it (F8); `stopped`/`error`/`archived` are explicit terminal states
// and are never changed. Only node execution mode has node reconcile; injected
// in-process runtimes (legacy tests) are left alone.
func (a *App) reconcileAgentsOnStartup(ctx context.Context) {
	if a.broker == nil {
		return
	}
	all, err := a.store.ListAgents(ctx)
	if err != nil {
		a.log.Warn("startup reconcile: list agents failed", "error", err)
		return
	}
	now := nowString()
	for _, ag := range all {
		if ag.Status != shared.AgentStarting && ag.Status != shared.AgentRunning {
			continue
		}
		updated, uerr := a.store.UpdateAgentStatusFrom(ctx, ag.ID, shared.AgentStalled, "", now, []string{ag.Status})
		if uerr != nil {
			a.log.Warn("startup reconcile: update failed", "agentId", ag.ID, "from", ag.Status, "error", uerr)
			continue
		}
		if updated {
			a.log.Info("startup reconcile: unconfirmed agent marked stalled", "agentId", ag.ID,
				"from", ag.Status, "nodeId", ag.NodeID, "sessionId", ag.SessionID)
		}
	}
}

// Shutdown stops background loops and waits for them (bounded by ctx).
func (a *App) Shutdown(ctx context.Context) {
	a.mu.Lock()
	cancel := a.cancel
	a.cancel = nil
	a.mu.Unlock()
	a.pendingMu.Lock()
	a.pendingStopped = true
	a.pendingMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.closePageRouter()
	a.dispatcher.stop()
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		// Bounded reconciler actions are launched from the reconciler loop;
		// once that loop (part of a.wg) has exited no new actions start, so it
		// is safe to wait for the in-flight ones here too.
		if a.reconcilerActions != nil {
			a.reconcilerActions.wait()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	if a.metricsWriter != nil {
		_ = a.metricsWriter.Close()
	}
	if a.turnRecorder != nil {
		_ = a.turnRecorder.Close()
	}
}

// Meta implements GET /api/v1/meta.
func (a *App) Meta(ctx context.Context) (shared.MetaOutput, error) {
	schemaVersion, err := a.store.SchemaVersion(ctx)
	if err != nil {
		return shared.MetaOutput{}, shared.InternalErr("read schema version")
	}
	runtimes := shared.RuntimeDetection{}
	if a.detector != nil {
		runtimes = a.detector.Detect(ctx)
	}
	for _, rt := range shared.Runtimes() {
		if _, ok := runtimes[rt]; !ok {
			runtimes[rt] = shared.RuntimeInfo{Available: false, Error: "runtime detector not configured"}
		}
	}
	if a.e2eFakeRuntime {
		runtimes[shared.RuntimeFake] = shared.RuntimeInfo{Available: true, Version: "fake", State: "ready"}
	}
	onboardingCompleted := false
	needsCoS := false
	if cfg, _, cerr := config.Load(a.SettingsPath()); cerr != nil {
		a.log.Warn("load settings for meta failed", "error", cerr)
	} else {
		// M7: onboarding only counts as complete when the cos exists.
		_, hasCoS, serr := a.cosAgent(ctx)
		if serr != nil {
			a.log.Warn("load cos for meta failed", "error", serr)
		}
		onboardingCompleted = cfg.Onboarding.Completed && hasCoS
		// Existing instance: onboarding already completed before M7 but no
		// cos yet → frontend uses the one-time create-cos entry
		// instead of replaying /setup.
		needsCoS = cfg.Onboarding.Completed && !hasCoS
	}
	// M6.3b F11: dshDefaults is a first-run form prefill hint only (the UI uses
	// it to prefill empty inputs). It is not an execution default: StartAgent /
	// buildAgentSpec never read it, and the node resolves missing DSH
	// model/provider from its own local dshconfig.Read() fallback.
	localDSH := dshconfig.Read()
	logDir := filepath.Join(a.dataDir, "logs")
	obsDir := filepath.Join(a.dataDir, "obs")
	return shared.MetaOutput{
		Version:         a.version,
		DBSchemaVersion: schemaVersion,
		PublicURL:       a.publicURL,
		DataDir:         a.dataDir,
		LogDir:          logDir,
		Logs: map[string]string{
			"hub":   filepath.Join(logDir, "hub.log"),
			"turns": filepath.Join(logDir, "turns"),
		},
		StartedAt:           a.startedAt.Format(time.RFC3339),
		Runtimes:            runtimes,
		OnboardingCompleted: onboardingCompleted,
		NeedsCoS:            needsCoS,
		DshDefaults: &shared.DshDefaults{
			Model:                localDSH.Model,
			Provider:             localDSH.Provider,
			Profile:              localDSH.Profile,
			Source:               localDSH.Source,
			CredentialsAvailable: localDSH.CredentialsAvailable,
		},
		PromptDefaults: &shared.PromptDefaults{
			CommonPrompt: agents.CommonPrompt(),
			CoSPrompt:    agents.CoSPrompt(),
			LeaderPrompt: agents.LeaderPrompt(),
			NiumaPrompt:  agents.NiumaPrompt(),
			// Legacy API aliases: old clients read these two fields for the
			// fixed product text, now merged into CommonPrompt (prompt-v10).
			PlatformIntro:           agents.CommonPrompt(),
			CollaborationWorkflow:   agents.CommonPrompt(),
			HardRules:               agents.HardRules(),
			DefaultCoSPersona:       agents.DefaultCoSPersona(),
			DefaultNiumaPersona:     agents.DefaultNiumaPersona(),
			DefaultLeaderTemplateID: agents.DefaultLeaderTemplateID,
			PromptVersion:           agents.PromptVersion,
		},
		Obs: shared.ObsMeta{
			Enabled: a.obsEnabled,
			LogDir:  logDir,
			Logs: map[string]string{
				"hub":         filepath.Join(logDir, "hub.log"),
				"adapter_tpl": filepath.Join(logDir, "adapter-<agentId>.log"),
				"dsh_tpl":     filepath.Join(logDir, "dsh-<agentId>.log"),
			},
			TurnsDir:    filepath.Join(logDir, "turns"),
			TracesFile:  filepath.Join(obsDir, "traces.jsonl"),
			MetricsFile: filepath.Join(obsDir, "metrics.jsonl"),
		},
	}, nil
}

// ----- helpers -----

func nowString() string { return time.Now().UTC().Format(time.RFC3339) }

// SSEConnected/SSEDisconnected maintain the /metrics snapshot counter.
func (a *App) SSEConnected()    { atomic.AddInt64(&a.sseConnections, 1) }
func (a *App) SSEDisconnected() { atomic.AddInt64(&a.sseConnections, -1) }

// countError increments the app error counter shown in metrics snapshots.
func (a *App) countError() { atomic.AddInt64(&a.errorCounter, 1) }

func clampBatchLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	return limit
}

func jsonString(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// audit writes one audit_log row inside q (tx or store). When the actor is a
// cos agent, delegated_by='boss' is derived server-side (never trusted
// from the client).
func (a *App) audit(ctx context.Context, q ports.Queries, actorID, action, target string, detail any) {
	_ = a.auditWith(ctx, q, actorID, action, target, "", "", detail)
}

// auditWith writes one audit_log row including the M7 server-verifiable source
// columns (source_room_id / source_message_id) and derived delegated_by.
func (a *App) auditWith(ctx context.Context, q ports.Queries, actorID, action, target, sourceRoomID, sourceMessageID string, detail any) error {
	entry := shared.AuditEntry{
		ActorID:         actorID,
		Action:          action,
		Target:          target,
		Detail:          jsonString(detail),
		CreatedAt:       nowString(),
		SourceRoomID:    sourceRoomID,
		SourceMessageID: sourceMessageID,
	}
	if actorID != "" && actorID != shared.BossMemberID {
		if ag, found, err := q.GetAgent(ctx, actorID); err == nil && found && ag.Role == shared.RoleCoS {
			entry.DelegatedBy = shared.BossMemberID
		}
	}
	if err := q.InsertAuditEntry(ctx, entry); err != nil {
		a.log.Warn("audit write failed", "action", action, "error", err)
		return err
	}
	return nil
}

// gitTrigger schedules a debounced auto-git commit (non-blocking, ADR-0010).
func (a *App) gitTrigger(trigger, summary string) {
	if a.git == nil {
		return
	}
	a.git.Trigger(trigger, summary)
}

// GitStatus returns the auto-git status for /settings and E2E E8.
func (a *App) GitStatus() shared.GitStatus {
	if a.git == nil {
		return shared.GitStatus{Enabled: false}
	}
	return a.git.Status()
}

func (a *App) publish(typ string, data any) {
	a.bus.Publish(typ, data)
}

// mapNotFound turns a boolean "not found" into a structured NOT_FOUND error.
func mapNotFound(msg string) *shared.Error { return shared.NotFound(msg) }

func internal(err error) *shared.Error {
	return shared.NewError(shared.CodeInternal, err.Error())
}

// unavailableRuntime is the fallback runtime.Port used until the runtime
// manager is wired in / when it is unavailable.
type unavailableRuntime struct{}

func (unavailableRuntime) Spawn(context.Context, runtime.AgentSpec) error {
	return shared.NewError(shared.CodeRuntimeUnavailable, "runtime manager is not available yet").
		WithHint("start the hub with a configured runtime manager (M1 wiring)")
}

func (unavailableRuntime) Send(context.Context, string, string, runtime.Mode) (runtime.Mode, error) {
	return "", shared.NewError(shared.CodeRuntimeUnavailable, "runtime manager is not available yet")
}

func (unavailableRuntime) Cancel(context.Context, string) error {
	return shared.NewError(shared.CodeRuntimeUnavailable, "runtime manager is not available yet")
}

func (unavailableRuntime) Stop(context.Context, string) error {
	return shared.NewError(shared.CodeRuntimeUnavailable, "runtime manager is not available yet")
}

func (unavailableRuntime) Events() <-chan runtime.Event { return nil }

var _ runtime.Port = unavailableRuntime{}

func fmtErr(format string, args ...any) *shared.Error {
	return shared.NewError(shared.CodeInternal, fmt.Sprintf(format, args...))
}

// setInflight marks rooms as being delivered to agentID right now.
func (a *App) setInflight(agentID string, rooms ...string) {
	a.deliveryCoordinator().setInflight(agentID, rooms...)
}

func (a *App) clearInflight(agentID string) {
	a.deliveryCoordinator().clearInflight(agentID)
}

// isInflight reports whether a delivery for roomID is being handed to agentID.
func (a *App) isInflight(agentID, roomID string) bool {
	return a.deliveryCoordinator().isInflight(agentID, roomID)
}

// hasInflight reports whether any delivery for agentID is being handed to the
// runtime right now.
func (a *App) hasInflight(agentID string) bool {
	return a.deliveryCoordinator().hasInflight(agentID)
}

// isUniqueViolation reports a SQLite UNIQUE constraint failure without
// importing the sqlite driver from the application layer.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
