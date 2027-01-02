// Package opencode is the OpenCode runtime adapter (Stage 5, the fifth formal
// runtime). It drives one long-lived OpenCode v2 server per agent
// (`opencode serve --stdio --port 0 --hostname 127.0.0.1`) over the v2 HTTP
// API and translates the hub's stdio JSONL contract into sessions, prompts,
// SSE events, interrupts and permission replies.
//
// Why a resident server: older revisions spawned `opencode run` once per
// turn. That one-shot path is removed (M10 remediation, 2026-12-17): it cold
// started every turn, could not steer or cancel mid-turn and could not expose
// a persistent session/process. The resident driver keeps one server process
// (and one OpenCode session) alive across turns, so follow-up turns reuse the
// same process, session context and provider-side cache.
//
// Lifecycle: the driver starts `opencode serve --stdio --port 0` at startup.
// The server prints one JSON line `{"url":"http://127.0.0.1:<random port>"}`
// and exits by itself when its stdin closes. Only loopback is used (the URL
// is validated to be http://127.0.0.1:*); a random per-agent password is
// passed to the child through OPENCODE_PASSWORD and sent as HTTP Basic auth
// (`opencode:<password>`); the URL and password are never written to config,
// session files, logs or manifests. A per-agent random port means many
// resident servers can coexist without port contention.
//
// Isolation: every agent gets a private OpenCode home under
// <agentDir>/opencode-home (HOME + XDG dirs) and an explicit config file under
// <agentDir>/opencode/opencode.json; project-level opencode.json files are
// disabled (OPENCODE_DISABLE_PROJECT_CONFIG) so a repository config can
// neither override the platform MCP mount nor change permissions/model. The
// user's global ~/.config/opencode and ~/.local/share/opencode/auth.json are
// never read or touched. Provider credentials for paid/Go models come from
// the child process environment only (e.g. OPENCODE_API_KEY passed by the
// node operation environment); free models need no credentials.
//
// Prompt injection: the app-composed final instruction text (AgentSpec's
// SystemPrompt) is written to <agentDir>/opencode/instructions.md (0600) and
// referenced from the config's `instructions` list; OpenCode loads it for
// every session.
//
// MCP: the platform endpoint is mounted as a remote MCP server named
// "platform" with `protocol: "legacy"` (the hub speaks MCP 2025-06-18) and
// `codemode: false` so tools stay on the provider's native tool list. The
// auth header references the token through `{env:AG_AGENT_TOKEN}`; the config
// never contains the literal token. SECURITY NOTE: the OpenCode HTTP API's
// GET /api/config resolves `{env:...}` references and returns the plaintext
// token (verified against v2.6.0). The local API URL/password therefore stay
// inside this driver: they are never exposed to the model, the hub UI or
// logs, and the server binds 127.0.0.1 only. The same caveat applies to any
// future proxy/debug endpoint around this driver.
//
// Permissions: there is no `--auto` any more. Every session is created with
// an explicit permission ruleset (see buildPermissionRules) and permission
// requests arriving as `permission.asked` SSE events are answered by
// permissionDecision: the runtime default is danger-full-access (shell/git
// allowed), while sensitive reads of hub logs/data and credential stores stay
// denied; explicit workspace-write or read-only configs stay restricted.
package opencode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// Name is the runtime id.
const Name = "opencode"

const (
	adapterVersion = "1.0.0"

	// DefaultModel is the safe zero-config default: a FREE OpenCode model.
	// Empty AgentSpec.Model/Provider must never silently select a paid model.
	DefaultModel = "opencode/deepseek-v4.1-flash-free"

	defaultProvider = "opencode"

	// DefaultTurnTimeout is the default inactivity budget for one OpenCode
	// turn. Unlike the hard wall-clock per-turn limits of the other drivers,
	// meaningful progress from the active turn's session resets this timer;
	// only a turn silent for this long is interrupted with TURN_TIMEOUT.
	DefaultTurnTimeout = 10 * time.Minute
	// MaxTurnTimeout is the ceiling for an explicitly configured OpenCode
	// turn idle timeout (the manager validates per-agent overrides against
	// the same ceiling).
	MaxTurnTimeout = 30 * time.Minute

	maxQueuedSends = 8

	versionGrace     = 5 * time.Second
	serverStartGrace = 15 * time.Second
	shutdownGrace    = 1500 * time.Millisecond
	killGrace        = 1200 * time.Millisecond
	// interruptGrace is how long cancel/timeout waits for the server's
	// execution.interrupted event after POST /interrupt before killing it.
	interruptGrace = 5 * time.Second
	// sseReconnectDelay is the backoff before retrying GET /api/event after a
	// stream error (idle only; a mid-turn stream loss fails the turn).
	sseReconnectDelay = 300 * time.Millisecond

	// maxPendingStartEvents bounds SSE events buffered while a turn-start
	// prompt HTTP is in flight (the loop stays responsive; buffered events are
	// replayed once the prompt is acknowledged, or dropped if it fails).
	maxPendingStartEvents = 2048
	// maxPendingSteers bounds concurrent in-flight steer prompt HTTP calls so
	// a burst of steer frames cannot grow the background goroutine set without
	// limit. Excess steers fail visibly (STEER_FAILED) so the hub can fall
	// back to a followup delivery.
	maxPendingSteers = 8

	// defaultPromptTimeout bounds POST /api/session/{id}/prompt. It must stay
	// below the upstream deliver acknowledgement budgets (Manager
	// RequestTimeout 20s, nodeBroker nodeDeliverAckTimeout 20s) so a slow or
	// hung prompt HTTP yields a deterministic SPAWN_FAILED/PROMPT_FAILED/
	// STEER_FAILED result before the hub/node times out with DELIVER_TIMEOUT.
	defaultPromptTimeout = 10 * time.Second
	sessionCreateTimeout = 20 * time.Second
	interruptHTTPTimeout = 5 * time.Second
	permissionTimeout    = 8 * time.Second

	// compactStartTimeout bounds POST /api/session/{id}/compact. Compaction
	// itself then runs asynchronously until session.compaction.ended/failed.
	compactStartTimeout = 15 * time.Second
)

// compactTimeout bounds how long the adapter waits for session.compaction.ended
// (or .failed) after POST /api/session/{id}/compact was accepted. A variable
// only so tests can shorten it; production waits generously since compaction
// is a summarisation model call (#146).
var compactTimeout = 3 * time.Minute

// SetCompactTimeoutForTest lowers the compaction completion timeout for tests
// and returns the previous value.
func SetCompactTimeoutForTest(limit time.Duration) time.Duration {
	old := compactTimeout
	compactTimeout = limit
	return old
}

// Config is the adapter config document: the D2 §4 base fields plus OpenCode
// specific optional extensions.
type Config struct {
	adapterproto.Config
	OpencodeBin   string   `json:"opencodeBin,omitempty"`
	OpencodeArgs  []string `json:"opencodeArgs,omitempty"`
	TurnTimeoutMs int      `json:"turnTimeoutMs,omitempty"`
	Debug         *bool    `json:"debug,omitempty"`
}

// modelRef is the resolved `provider/model` used for sessions.
type modelRef struct {
	Full      string // e.g. opencode/deepseek-v4.1-flash-free
	Provider  string // e.g. opencode
	Model     string // e.g. deepseek-v4.1-flash-free
	Defaulted bool   // true when the free default was applied
}

// resolveModel implements the OpenCode model rules:
//
//   - both empty (or provider=opencode) → free default, never a paid model;
//   - model already contains "/" → use verbatim (provider/model);
//   - provider + bare model → provider/model;
//   - bare model without provider → opencode/<model>;
//   - a non-opencode provider with an empty model is rejected (no silent
//     guessing that could pick a paid/different model).
func resolveModel(provider, model string) (modelRef, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	if model == "" {
		if provider != "" && provider != defaultProvider {
			return modelRef{}, fmt.Errorf("opencode model is empty for provider %q; set model to provider/model (empty model only defaults to the free %s)", provider, DefaultModel)
		}
		prov, id, _ := strings.Cut(DefaultModel, "/")
		return modelRef{Full: DefaultModel, Provider: prov, Model: id, Defaulted: true}, nil
	}
	if strings.ContainsAny(model, " \t\r\n") {
		return modelRef{}, fmt.Errorf("opencode model %q must not contain whitespace", model)
	}
	if strings.Contains(model, "/") {
		prov, id, _ := strings.Cut(model, "/")
		if strings.TrimSpace(prov) == "" || strings.TrimSpace(id) == "" {
			return modelRef{}, fmt.Errorf("opencode model %q is not a valid provider/model", model)
		}
		return modelRef{Full: model, Provider: strings.ToLower(prov), Model: id}, nil
	}
	if provider == "" {
		provider = defaultProvider
	}
	return modelRef{Full: provider + "/" + model, Provider: provider, Model: model}, nil
}

// turnState is OpenCode-specific bookkeeping for one started turn. The shared
// TurnEngine owns the active turn itself (request id, start time, steers,
// timer, queue and dispatch); this state is created when the turn's prompt is
// acknowledged and cleared when the turn finishes.
type turnState struct {
	// awaitingExecutionStart is set on a turn started immediately after a
	// timeout/cancel: progress events from the old execution cannot extend its
	// idle timer until the new turn's own execution.started is observed.
	awaitingExecutionStart bool
	cancelRequested        bool
	// interruptInFlight/deferred bind conditional cancel to the exact turn:
	// no next turn is dispatched until the interrupt HTTP finishes, so a late
	// session-level interrupt can never affect the queued T2.
	interruptInFlight bool
	interruptDeferred bool
	timedOut          bool
	errCode           string
	errMessage        string
	errRetryable      bool
	toolCalls         int
	toolNames         map[string]string
	toolStarted       map[string]bool
	// tokens accumulates this turn's token deltas derived from the session's
	// cumulative session.usage.updated counters; usageSeen marks that at least
	// one readable usage update arrived for this turn.
	tokens    adapterutil.TokenCounts
	usageSeen bool
}

// persistedSessionUsage is the last observed session-cumulative token counter
// written next to session.txt so a resumed session after adapter restart
// continues from the prior baseline instead of re-counting the whole session.
type persistedSessionUsage struct {
	SessionID  string `json:"sessionId"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	Reasoning  int64  `json:"reasoning"`
	CacheRead  int64  `json:"cacheRead"`
	CacheWrite int64  `json:"cacheWrite"`
}

const sessionUsageFile = "usage.json"

func (a *Adapter) sessionUsagePath() string {
	return filepath.Join(a.configDir, sessionUsageFile)
}

// loadSessionUsage restores the persisted cumulative baseline only when it
// belongs to the current session; a fresh session always starts from zero.
func (a *Adapter) loadSessionUsage() {
	if a.configDir == "" || a.sessionID == "" {
		return
	}
	data, err := os.ReadFile(a.sessionUsagePath())
	if err != nil {
		return
	}
	var p persistedSessionUsage
	if err := json.Unmarshal(data, &p); err != nil || p.SessionID != a.sessionID {
		return
	}
	if a.sessionUsage == nil {
		a.sessionUsage = map[string]adapterutil.TokenCounts{}
	}
	a.sessionUsage[a.sessionID] = adapterutil.TokenCounts{
		Input: p.Input, Output: p.Output, Reasoning: p.Reasoning,
		CacheRead: p.CacheRead, CacheWrite: p.CacheWrite,
	}
}

// persistSessionUsage atomically records the latest cumulative counters for
// the current session (0600 alongside session.txt).
func (a *Adapter) persistSessionUsage(counts adapterutil.TokenCounts) {
	if a.configDir == "" || a.sessionID == "" {
		return
	}
	data, err := json.Marshal(persistedSessionUsage{
		SessionID: a.sessionID, Input: counts.Input, Output: counts.Output,
		Reasoning: counts.Reasoning, CacheRead: counts.CacheRead, CacheWrite: counts.CacheWrite,
	})
	if err != nil {
		return
	}
	data = append(data, '\n')
	if err := writeFileAtomic(a.sessionUsagePath(), data, 0o600); err != nil {
		a.logf("persist session usage failed: %v", err)
	}
}

func usageInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case float32:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

// parseTokenCounts converts a decoded tokens object into
// adapterutil.TokenCounts. Missing fields count as zero; ok is false when
// tokens is not an object with any recognized counter. Nested cache.read/cache.write win over top-level
// cacheRead/cache_read fallbacks when both are present.
func parseTokenCounts(tokens any) (adapterutil.TokenCounts, bool) {
	m, ok := tokens.(map[string]any)
	if !ok {
		return adapterutil.TokenCounts{}, false
	}
	var out adapterutil.TokenCounts
	found := false
	readParsed, writeParsed := false, false
	take := func(dst *int64, v any) bool {
		if n, ok := usageInt(v); ok {
			*dst = n
			found = true
			return true
		}
		return false
	}
	take(&out.Input, m["input"])
	take(&out.Output, m["output"])
	take(&out.Reasoning, m["reasoning"])
	if cache, ok := m["cache"].(map[string]any); ok {
		readParsed = take(&out.CacheRead, cache["read"])
		writeParsed = take(&out.CacheWrite, cache["write"])
	}
	takeFallback := func(dst *int64, parsed bool, keys ...string) {
		if parsed {
			return
		}
		for _, key := range keys {
			if n, ok := usageInt(m[key]); ok {
				*dst = n
				found = true
				return
			}
		}
	}
	takeFallback(&out.CacheRead, readParsed, "cacheRead", "cache_read", "cache.read")
	takeFallback(&out.CacheWrite, writeParsed, "cacheWrite", "cache_write", "cache.write")
	return out, found
}

type interruptResult struct {
	requestID string
	err       error
}

const (
	promptKindTurn  = "turn"
	promptKindSteer = "steer"
)

// promptResult is the asynchronous outcome of one POST /prompt HTTP call
// issued from a background goroutine; the event loop receives it on
// promptResults so SSE events, cancel, timeout and stop stay responsive while
// the request is in flight.
type promptResult struct {
	gen  uint64
	kind string
	err  error
}

// compactResult is the outcome of the POST /api/session/{id}/compact call.
// seq matches the compaction request it belongs to so a late result from an
// already-timed-out request can never resolve a newer one.
type compactResult struct {
	seq int64
	err error
}

// pendingPrompt tracks one in-flight prompt HTTP call. gen is the loop-side
// guard: a result whose pendingPrompt is gone (cancelled/stopped) or whose gen
// no longer matches is stale and ignored, so a late response can never start
// a turn or be applied to a newer turn.
type pendingPrompt struct {
	gen            uint64
	kind           string
	requestID      string // Inbound.RequestID (send_result correlation)
	turnRequestID  string // steer only: the active turn this steer is bound to
	text           string
	delivery       string
	idempotencyKey string
	cancel         context.CancelFunc
}

// Adapter is one resident per-agent OpenCode driver.
type Adapter struct {
	cfg         Config
	emit        *adapterutil.Emitter
	debug       bool
	errWriter   io.Writer
	turnTimeout time.Duration

	agentDir   string
	homeDir    string
	configDir  string
	configPath string
	instrPath  string
	cwd        string
	bin        string

	model          modelRef
	sessionID      string
	resumed        bool
	runtimeVersion string
	// sessionUsage stores the last cumulative token counters observed per
	// session so each turn can report its own delta.
	sessionUsage map[string]adapterutil.TokenCounts

	// Local server connection details. Never logged or persisted.
	baseURL    string
	password   string
	httpClient *http.Client
	transport  *http.Transport

	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stderrTail *tailBuffer
	serverDone chan struct{}
	serverMu   sync.Mutex
	serverErr  error
	waitOnce   sync.Once

	sseCtx       context.Context
	sseCancel    context.CancelFunc
	sseReady     chan struct{}
	sseReadyOnce sync.Once

	cmds             chan adapterproto.Inbound
	readErrs         chan error
	sseCh            chan opencodeEvent
	sseErr           chan error
	forceEnd         chan string
	interruptResults chan interruptResult
	promptResults    chan promptResult
	compactResults   chan compactResult
	compactTimeouts  chan int64
	stopCh           chan struct{}
	stopOnce         sync.Once
	cleanupOnce      sync.Once

	// rootCtx is the adapter lifetime context (cancelled by cleanup on
	// stop/Close); every background HTTP call derives from it so stop/Close
	// cancels in-flight prompt/permission/interrupt requests. bgWG tracks
	// those goroutines so cleanup waits for them without leaking.
	rootCtx    context.Context
	rootCancel context.CancelFunc
	bgWG       sync.WaitGroup

	promptTimeout      time.Duration
	promptSeq          uint64
	pendingStart       *pendingPrompt
	pendingSteers      map[uint64]*pendingPrompt
	pendingStartEvents []opencodeEvent

	// turns owns the followup queue, active turn, steer/cancel decisions,
	// idle timer and dispatch; turn holds OpenCode-specific per-turn state for
	// the started turn (nil while idle or before the prompt is acknowledged).
	turns *adapterutil.TurnEngine
	turn  *turnState
	seq   int
	// staleProgressBarrier is carried into the next turn after a turn ended by
	// timeout or cancel (see turnState.awaitingExecutionStart).
	staleProgressBarrier bool
	cancelTimer          *time.Timer

	// Compact (#146): at most one in-flight session compaction. compactPending
	// marks that POST /api/session/{id}/compact was accepted and we still owe
	// the hub a compact_result; compactSeq invalidates stale results/timers.
	compactPending bool
	compactReqID   string
	compactSeq     int64
	compactTimer   *time.Timer

	ready    bool
	finished bool
	exitCode int
	fatalMsg string
	runErr   error
}

// New builds an OpenCode adapter from cfg.
func New(cfg Config) (*Adapter, error) {
	if cfg.Runtime != "" && !strings.EqualFold(cfg.Runtime, Name) {
		return nil, fmt.Errorf("config runtime %q does not match opencode adapter", cfg.Runtime)
	}
	model, err := resolveModel(cfg.Provider, cfg.Model)
	if err != nil {
		return nil, err
	}
	sessionID := strings.TrimSpace(cfg.SessionID)
	resumed := sessionID != ""
	if cfg.TurnTimeoutMs <= 0 {
		cfg.TurnTimeoutMs = cfg.Limits.TurnIdleTimeoutMs
	}
	timeout := DefaultTurnTimeout
	if cfg.TurnTimeoutMs > 0 {
		timeout = time.Duration(cfg.TurnTimeoutMs) * time.Millisecond
		if timeout > MaxTurnTimeout {
			timeout = MaxTurnTimeout
		}
	}
	transport := &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 4}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	a := &Adapter{
		cfg:              cfg,
		model:            model,
		sessionID:        sessionID,
		resumed:          resumed,
		turnTimeout:      timeout,
		promptTimeout:    defaultPromptTimeout,
		transport:        transport,
		httpClient:       &http.Client{Transport: transport},
		cmds:             make(chan adapterproto.Inbound, 64),
		readErrs:         make(chan error, 1),
		sseCh:            make(chan opencodeEvent, 512),
		sseErr:           make(chan error, 1),
		forceEnd:         make(chan string, 1),
		interruptResults: make(chan interruptResult, 8),
		promptResults:    make(chan promptResult, 32),
		compactResults:   make(chan compactResult, 4),
		compactTimeouts:  make(chan int64, 4),
		stopCh:           make(chan struct{}),
		rootCtx:          rootCtx,
		rootCancel:       rootCancel,
		pendingSteers:    map[uint64]*pendingPrompt{},
		serverDone:       make(chan struct{}),
		sseReady:         make(chan struct{}),
		stderrTail:       &tailBuffer{max: 16 << 10},
	}
	a.debug = (cfg.Debug != nil && *cfg.Debug) || os.Getenv("OPENCODE_ADAPTER_DEBUG") == "1"
	a.turns = newTurnEngine(a)
	return a, nil
}

// newTurnEngine builds the shared delivery/turn engine for a. The adapter
// owns the OpenCode server lifecycle, HTTP/SSE protocol, session and usage
// logic; the engine owns the followup queue, active turn, steer/cancel
// decisions, idle timer and dispatch of queued sends.
func newTurnEngine(a *Adapter) *adapterutil.TurnEngine {
	engine := adapterutil.NewTurnEngine(adapterutil.TurnEngineConfig{
		QueueLimit:                 a.queueLimit(),
		TurnTimeout:                a.turnTimeout,
		DeferTurnStart:             true,
		RequireStartedTurnForSteer: true,
		CancelHandler:              a.handleCancel,
	})
	engine.SetHost(turnHost{a: a})
	if a.emit != nil {
		engine.SetEmitter(a.emit)
	}
	return engine
}

// turnHost is the OpenCode-specific surface of adapterutil.TurnEngine.
type turnHost struct{ a *Adapter }

func (h turnHost) BeginTurn(cmd adapterproto.Inbound) bool {
	return h.a.beginTurn(cmd)
}

func (h turnHost) InjectSteer(turn *adapterutil.Turn, cmd adapterproto.Inbound) adapterutil.SteerResult {
	return h.a.injectSteer(turn, cmd)
}

func (h turnHost) AbandonActiveTurn(*adapterutil.Turn) {
	// OpenCode cancels through CancelHandler and ends turns on vendor events.
}

func (h turnHost) TurnFinished(*adapterutil.Turn) {
	h.a.turn = nil
}

func (h turnHost) Logf(format string, args ...any) {
	h.a.logf(format, args...)
}

func (a *Adapter) exitErr() error {
	if a.runErr != nil {
		return a.runErr
	}
	if a.exitCode == 0 {
		return nil
	}
	if a.fatalMsg == "" {
		return errors.New("opencode adapter exited with an error")
	}
	return errors.New(a.fatalMsg)
}

func (a *Adapter) logf(format string, args ...any) {
	if !a.debug {
		return
	}
	msg := fmt.Sprintf("[opencode-adapter] "+format, args...)
	msg = a.sanitize(msg)
	if a.errWriter != nil {
		fmt.Fprintln(a.errWriter, msg)
		return
	}
	fmt.Fprintln(os.Stderr, msg)
}

// Run executes the resident driver until the runtime stops.
func (a *Adapter) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	a.emit = adapterutil.NewEmitter(stdout)
	if a.turns == nil {
		a.turns = newTurnEngine(a)
	}
	a.turns.SetEmitter(a.emit)
	a.errWriter = stderr
	if ctx != nil {
		// Tie the adapter lifetime context (prompt/permission/interrupt HTTP
		// calls) to the driver ctx; cleanup cancels it on stop/Close too.
		if a.rootCancel != nil {
			a.rootCancel()
		}
		a.rootCtx, a.rootCancel = context.WithCancel(ctx)
	}
	defer func() {
		if r := recover(); r != nil {
			// Contain a driver panic inside the hub process: kill the vendor
			// server process group and report the failure so the supervisor
			// restarts the driver and resumes the session.
			a.killServerNow()
			a.cleanup()
			err = fmt.Errorf("opencode driver panic: %v", r)
		}
		a.cleanup()
		adapterutil.RemoveAgentPID(a.agentDir, 0)
	}()
	if stdin == nil {
		stdin = os.Stdin
	}
	if err := a.setupPaths(); err != nil {
		a.fatal("SPAWN_FAILED", err.Error())
		return a.exitErr()
	}
	bin, err := a.resolveBin()
	if err != nil {
		a.fatal("RUNTIME_NOT_FOUND", err.Error())
		return a.exitErr()
	}
	a.bin = bin
	a.runtimeVersion = a.probeVersion()
	if err := a.startServer(ctx); err != nil {
		a.fatal("SPAWN_FAILED", a.sanitize(err.Error()))
		return a.exitErr()
	}
	if err := a.createSession(ctx); err != nil {
		a.fatal("SPAWN_FAILED", a.sanitize("create opencode session: "+err.Error()))
		return a.exitErr()
	}
	a.loadSessionUsage()
	if a.resumed {
		// OpenCode keeps the model on the session itself (session_v2.model).
		// Re-posting /api/session with an existing id returns the session
		// unchanged, so a changed agent config would otherwise be ignored on
		// every resumed conversation. session.switchModel changes the model of
		// the existing session from its next model call on.
		if err := a.switchSessionModel(ctx); err != nil {
			a.logf("switch session model failed (continuing): %v", err)
		}
	}
	a.sseCtx, a.sseCancel = context.WithCancel(a.rootCtx)
	// Subscribe to the SSE event stream BEFORE announcing ready, so a send
	// accepted immediately after ready can never race ahead of our subscription
	// and lose the first execution events.
	go a.readSSE(a.sseCtx)
	select {
	case <-a.sseReady:
	case <-time.After(2 * time.Second):
		a.logf("opencode event stream did not connect within 2s; continuing")
	case <-a.serverDone:
		a.handleServerExit()
		return a.exitErr()
	case <-ctx.Done():
		a.shutdown()
		return a.exitErr()
	}
	a.ready = true
	a.logf("ready session=%s model=%s version=%s", a.sessionID, a.model.Full, a.runtimeVersion)
	a.emit.Ready(adapterutil.ReadyFrame{
		Runtime:        Name,
		SessionID:      a.sessionID,
		Resumed:        a.resumed,
		Model:          a.model.Model,
		Provider:       a.model.Provider,
		RuntimeVersion: a.runtimeVersion,
	})
	if a.sessionID != "" {
		_ = writeFileAtomic(filepath.Join(a.configDir, "session.txt"), []byte(a.sessionID+"\n"), 0o600)
	}
	go a.readStdin(stdin)
	a.loop(ctx)
	return a.exitErr()
}

// ---------------------------------------------------------------------------
// setup: paths, prompt file, config
// ---------------------------------------------------------------------------

func (a *Adapter) setupPaths() error {
	agentDir := adapterutil.AgentDir(a.cfg.Env, a.cfg.Cwd)
	if strings.TrimSpace(agentDir) == "" {
		agentDir = "."
	}
	abs, err := filepath.Abs(agentDir)
	if err != nil {
		return fmt.Errorf("resolve agent dir %q: %w", agentDir, err)
	}
	a.agentDir = abs
	a.homeDir = filepath.Join(abs, "opencode-home")
	a.configDir = filepath.Join(abs, "opencode")
	a.configPath = filepath.Join(a.configDir, "opencode.json")
	a.instrPath = filepath.Join(a.configDir, "instructions.md")
	a.cwd = strings.TrimSpace(a.cfg.Cwd)
	if a.cwd == "" {
		a.cwd = filepath.Join(abs, "work")
	}
	for _, dir := range []string{a.homeDir, a.configDir, a.cwd} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}

	// The final app-composed instructions (fixed layers + role + skills + hard
	// rules) are injected verbatim through the `instructions` file list.
	prompt := a.cfg.SystemPrompt
	if strings.TrimSpace(prompt) == "" {
		_ = os.Remove(a.instrPath)
		prompt = ""
	} else {
		if err := writeFileAtomic(a.instrPath, []byte(prompt+"\n"), 0o600); err != nil {
			return fmt.Errorf("write instructions: %w", err)
		}
	}
	doc := a.buildFileConfig(prompt != "")
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode opencode config: %w", err)
	}
	if err := writeFileAtomic(a.configPath, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write opencode config: %w", err)
	}
	return nil
}

type fileConfig struct {
	Schema       string   `json:"$schema,omitempty"`
	Model        string   `json:"model,omitempty"`
	Instructions []string `json:"instructions,omitempty"`
	MCP          *fileMCP `json:"mcp,omitempty"`
}

type fileMCP struct {
	Servers map[string]fileMCPServer `json:"servers"`
}

type fileMCPServer struct {
	Type     string            `json:"type"`
	URL      string            `json:"url"`
	OAuth    bool              `json:"oauth"`
	Protocol string            `json:"protocol,omitempty"`
	Codemode bool              `json:"codemode"`
	Headers  map[string]string `json:"headers,omitempty"`
}

func (a *Adapter) tokenEnv() string {
	if env := strings.TrimSpace(a.cfg.MCP.TokenEnv); env != "" {
		return env
	}
	if env := strings.TrimSpace(a.cfg.TokenEnv); env != "" {
		return env
	}
	return "AG_AGENT_TOKEN"
}

// buildFileConfig renders the per-agent OpenCode config. It never includes a
// credential value: the MCP Authorization header references the token through
// OpenCode's `{env:NAME}` interpolation.
func (a *Adapter) buildFileConfig(withInstructions bool) fileConfig {
	doc := fileConfig{
		Schema: "https://opencode.ai/config.json",
		Model:  a.model.Full,
	}
	if withInstructions {
		doc.Instructions = []string{a.instrPath}
	}
	if url := strings.TrimSpace(a.cfg.MCP.URL); url != "" {
		doc.MCP = &fileMCP{Servers: map[string]fileMCPServer{
			"platform": {
				Type:     "remote",
				URL:      url,
				OAuth:    false,
				Protocol: "legacy",
				Codemode: false,
				Headers: map[string]string{
					"Authorization": "Bearer {env:" + a.tokenEnv() + "}",
				},
			},
		}}
	}
	return doc
}

// ---------------------------------------------------------------------------
// child process environment / binary resolution
// ---------------------------------------------------------------------------

func (a *Adapter) childEnv() []string {
	home := a.homeDir
	overrides := map[string]string{
		"HOME": home,
		// cmd.Dir changes the process cwd but not the inherited PWD variable;
		// OpenCode resolves its workspace/git root from the environment, so a
		// stale PWD would point it at the hub's repo instead of the agent cwd.
		"PWD":                             a.cwd,
		"XDG_CONFIG_HOME":                 filepath.Join(home, ".config"),
		"XDG_DATA_HOME":                   filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":                  filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME":                  filepath.Join(home, ".cache"),
		"OPENCODE_CONFIG":                 a.configPath,
		"OPENCODE_CONFIG_DIR":             a.configDir,
		"OPENCODE_DISABLE_PROJECT_CONFIG": "1",
		"OPENCODE_DISABLE_AUTOUPDATE":     "1",
	}
	return adapterutil.ProcessEnv(a.cfg.Env, overrides)
}

// resolveBin finds the opencode CLI. Explicit config wins (and must exist), then
// OPENCODE_BIN, then PATH, then the common install locations.
func (a *Adapter) resolveBin() (string, error) {
	for _, explicit := range []struct{ name, value string }{
		{"config.opencodeBin", a.cfg.OpencodeBin},
		{"config.runtimeBin", a.cfg.RuntimeBin},
		{"OPENCODE_BIN", os.Getenv("OPENCODE_BIN")},
	} {
		value := strings.TrimSpace(explicit.value)
		if value == "" {
			continue
		}
		path := value
		if !strings.ContainsRune(path, os.PathSeparator) {
			found, err := exec.LookPath(path)
			if err != nil {
				return "", fmt.Errorf("opencode CLI %q (from %s) not found: %w", value, explicit.name, err)
			}
			path = found
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			return "", fmt.Errorf("opencode CLI %q (from %s) is not an executable file", value, explicit.name)
		}
		return path, nil
	}
	if path, err := exec.LookPath("opencode"); err == nil {
		return path, nil
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		"/opt/homebrew/bin/opencode",
		"/usr/local/bin/opencode",
		"/tmp/opencode-install/opencode",
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".opencode", "bin", "opencode"),
			filepath.Join(home, ".local", "bin", "opencode"),
			filepath.Join(home, ".bun", "bin", "opencode"),
		)
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", errors.New("opencode CLI not found: install opencode v2 (https://opencode.ai) on PATH, or set config.opencodeBin / OPENCODE_BIN")
}

func (a *Adapter) probeVersion() string {
	ctx, cancel := context.WithTimeout(a.rootCtx, versionGrace)
	defer cancel()
	out, err := exec.CommandContext(ctx, a.bin, "--version").Output()
	if err != nil {
		a.logf("opencode --version failed: %v", err)
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	return adapterutil.Truncate(line, 120)
}

// serverArgs builds the resident server argv. Caller-provided extra args come
// first; the flags the driver depends on come last so they win.
func (a *Adapter) serverArgs() []string {
	args := []string{"serve"}
	args = append(args, a.cfg.RuntimeArgs...)
	args = append(args, a.cfg.OpencodeArgs...)
	args = append(args, "--stdio", "--port", "0", "--hostname", "127.0.0.1")
	return args
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// startServer spawns the resident `opencode serve --stdio` process and waits
// for its URL line. Only loopback URLs are accepted.
func (a *Adapter) startServer(ctx context.Context) error {
	pw, err := randomToken(32)
	if err != nil {
		return fmt.Errorf("generate server password: %w", err)
	}
	a.password = pw
	args := a.serverArgs()
	cmd := exec.Command(a.bin, args...)
	cmd.Dir = a.cwd
	env := make([]string, 0, len(a.childEnv())+2)
	for _, kv := range a.childEnv() {
		if strings.HasPrefix(kv, "OPENCODE_PASSWORD=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "OPENCODE_PASSWORD="+a.password)
	cmd.Stderr = a.stderrTail
	adapterutil.ConfigureAgentProcess(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("opencode server stdout: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("opencode server stdin: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start opencode serve: %w", err)
	}
	a.cmd = cmd
	a.stdin = stdin
	adapterutil.WriteAgentPID(a.agentDir, cmd.Process.Pid)

	reader := bufio.NewReaderSize(stdout, 1<<20)
	type firstLine struct {
		line []byte
		err  error
	}
	lineCh := make(chan firstLine, 1)
	go func() {
		line, err := reader.ReadBytes('\n')
		lineCh <- firstLine{line: line, err: err}
	}()
	var raw []byte
	select {
	case got := <-lineCh:
		if got.err != nil && len(got.line) == 0 {
			a.abortServer()
			return fmt.Errorf("read opencode server url: %w", got.err)
		}
		raw = got.line
	case <-time.After(serverStartGrace):
		a.abortServer()
		return fmt.Errorf("opencode server did not print its url within %s", serverStartGrace)
	case <-ctx.Done():
		a.abortServer()
		return ctx.Err()
	}
	var announced struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &announced); err != nil || announced.URL == "" {
		a.abortServer()
		return fmt.Errorf("opencode server url line is invalid: %s", adapterutil.Truncate(strings.TrimSpace(string(raw)), 200))
	}
	parsed, err := url.Parse(announced.URL)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" {
		a.abortServer()
		return fmt.Errorf("opencode server announced a non-loopback url (refusing): %q", adapterutil.Truncate(announced.URL, 120))
	}
	if strings.TrimSpace(parsed.Path) != "" && parsed.Path != "/" {
		a.abortServer()
		return fmt.Errorf("opencode server url has an unexpected path")
	}
	a.baseURL = "http://" + parsed.Host
	go a.drainStdout(reader, stdout)
	a.startWaiter()
	a.logf("opencode server started pid=%d version=%s", cmd.Process.Pid, a.runtimeVersion)
	return nil
}

// drainStdout keeps reading server stdout (diagnostics) so the pipe can never
// fill up and block the server. Log lines are not expected without --print-logs.
func (a *Adapter) drainStdout(reader *bufio.Reader, stdout io.ReadCloser) {
	scanner := adapterutil.NewNativeScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			a.logf("opencode server stdout: %s", adapterutil.Truncate(line, 400))
		}
	}
	if err := scanner.Err(); err != nil {
		a.logf("opencode server stdout reader failed: %v", adapterutil.LineReadError("opencode server stdout", adapterproto.MaxNativeLineBytes, err))
	}
	_ = stdout.Close()
}

// startWaiter starts the single cmd.Wait goroutine that reaps the server and
// closes serverDone. startWaiter must only be called once stdout reading is no
// longer needed (or after startup failed and the process is being killed).
func (a *Adapter) startWaiter() {
	if a.cmd == nil {
		return
	}
	a.waitOnce.Do(func() { go a.waitServer() })
}

// abortServer reaps and kills a server that failed startup.
func (a *Adapter) abortServer() {
	if a.cmd == nil {
		return
	}
	a.startWaiter()
	a.killServerNow()
}

func (a *Adapter) waitServer() {
	err := a.cmd.Wait()
	a.serverMu.Lock()
	a.serverErr = err
	a.serverMu.Unlock()
	adapterutil.RemoveAgentPID(a.agentDir, 0)
	close(a.serverDone)
}

func (a *Adapter) serverExitError() error {
	a.serverMu.Lock()
	defer a.serverMu.Unlock()
	return a.serverErr
}

func (a *Adapter) signalGroup(sig syscall.Signal) {
	cmd := a.cmd
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, sig); err != nil {
		_ = cmd.Process.Signal(sig)
	}
}

// killServerNow force-kills the server process group (panic / fatal / grace
// expiry paths). The waiter closes serverDone so cleanup does not block.
func (a *Adapter) killServerNow() {
	a.signalGroup(syscall.SIGKILL)
	if a.stdin != nil {
		_ = a.stdin.Close()
	}
}

// cleanup terminates the resident server (if still running): close stdin so
// the stdio-mode server exits by itself, then SIGTERM/SIGKILL the process
// group after the grace periods. Idempotent and safe to call from any path.
func (a *Adapter) cleanup() {
	a.cleanupOnce.Do(func() {
		a.stopOnce.Do(func() { close(a.stopCh) })
		if a.rootCancel != nil {
			a.rootCancel()
		}
		if a.sseCancel != nil {
			a.sseCancel()
		}
		if a.pendingStart != nil && a.pendingStart.cancel != nil {
			a.pendingStart.cancel()
		}
		a.pendingStart = nil
		a.pendingStartEvents = nil
		for gen, p := range a.pendingSteers {
			if p.cancel != nil {
				p.cancel()
			}
			delete(a.pendingSteers, gen)
		}
		if a.turns != nil {
			a.turns.StopTurnTimer()
		}
		a.turn = nil
		if a.cancelTimer != nil {
			a.cancelTimer.Stop()
			a.cancelTimer = nil
		}
		if a.stdin != nil {
			_ = a.stdin.Close()
		}
		if a.cmd != nil && a.cmd.Process != nil {
			a.startWaiter()
			select {
			case <-a.serverDone:
			case <-time.After(shutdownGrace):
				a.signalGroup(syscall.SIGTERM)
				select {
				case <-a.serverDone:
				case <-time.After(killGrace):
					a.signalGroup(syscall.SIGKILL)
					select {
					case <-a.serverDone:
					case <-time.After(killGrace):
					}
				}
			}
		}
		a.cmd = nil
		a.transport.CloseIdleConnections()
		// Wait for canceled background HTTP goroutines (prompt, interrupt,
		// permission) to unwind so stop/Close never leaks them.
		a.bgWG.Wait()
		adapterutil.RemoveAgentPID(a.agentDir, 0)
	})
}

func (a *Adapter) stopping() bool {
	select {
	case <-a.stopCh:
		return true
	default:
		return false
	}
}

// ---------------------------------------------------------------------------
// HTTP client (v2 API)
// ---------------------------------------------------------------------------

func (a *Adapter) authHeader() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+a.password))
}

func (a *Adapter) doJSON(ctx context.Context, method, path string, body any, timeout time.Duration) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	reqCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(reqCtx, method, a.baseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", a.authHeader())
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, data, fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode,
			adapterutil.Truncate(strings.TrimSpace(string(data)), 300))
	}
	return resp.StatusCode, data, nil
}

// createSession creates a fresh OpenCode session, or resumes the persisted one
// by passing its id (POST /api/session returns an existing session unchanged).
func (a *Adapter) createSession(ctx context.Context) error {
	body := map[string]any{
		"title":       "ag-" + a.cfg.AgentID,
		"model":       map[string]any{"providerID": a.model.Provider, "id": a.model.Model},
		"location":    map[string]any{"directory": a.cwd},
		"permissions": buildPermissionRules(a.cfg.PermissionMode, a.cwd),
	}
	requestedID := a.sessionID
	if requestedID != "" {
		body["id"] = requestedID
	}
	_, data, err := a.doJSON(ctx, http.MethodPost, "/api/session", body, sessionCreateTimeout)
	if err != nil {
		return err
	}
	var resp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("decode session response: %w", err)
	}
	if resp.Data.ID == "" {
		return errors.New("session response has no id")
	}
	if requestedID != "" && resp.Data.ID != requestedID {
		return fmt.Errorf("resume session %q failed: server returned %q", requestedID, resp.Data.ID)
	}
	a.sessionID = resp.Data.ID
	return nil
}

// switchSessionModel applies the configured model to an existing session
// (POST /api/session/{id}/model, operationId session.switchModel). The
// conversation (and its context) is preserved; only the model for the next
// model call changes.
func (a *Adapter) switchSessionModel(ctx context.Context) error {
	path := "/api/session/" + url.PathEscape(a.sessionID) + "/model"
	body := map[string]any{
		"model": map[string]any{"id": a.model.Model, "providerID": a.model.Provider},
	}
	_, _, err := a.doJSON(ctx, http.MethodPost, path, body, sessionCreateTimeout)
	return err
}

// promptIDFor returns the OpenCode prompt `id` idempotency key
// (session.prompt `id`: sending the same id again returns the original item
// instead of adding a second message, so retries are safe). The key is the
// hub delivery idempotency key (Inbound.IdempotencyKey) when present, falling
// back to the adapter request id, scoped to the session so a retried delivery
// in the same session reuses the exact id while a different delivery or
// session gets a distinct id.
func promptIDFor(sessionID, idempotencyKey, requestID string) string {
	key := strings.TrimSpace(idempotencyKey)
	if key == "" {
		key = strings.TrimSpace(requestID)
	}
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(sessionID + "\x00" + key))
	return "msg_ag_" + hex.EncodeToString(sum[:16])
}

func (a *Adapter) promptTimeoutValue() time.Duration {
	if a.promptTimeout > 0 {
		return a.promptTimeout
	}
	return defaultPromptTimeout
}

// postPrompt enqueues one user message in the session. delivery is "queue"
// (start/continue as a new turn) or "steer" (inject into the running turn).
// promptID carries the OpenCode idempotency key (omitted when empty). ctx is
// the per-call cancellable context linked to the adapter lifetime; the call
// is bounded by promptTimeout (well below the upstream ack budget).
func (a *Adapter) postPrompt(ctx context.Context, text, delivery, promptID string) error {
	path := "/api/session/" + url.PathEscape(a.sessionID) + "/prompt"
	body := map[string]any{"text": text, "delivery": delivery}
	if promptID != "" {
		body["id"] = promptID
	}
	_, _, err := a.doJSON(ctx, http.MethodPost, path, body, a.promptTimeoutValue())
	return err
}

// ---------------------------------------------------------------------------
// hub input → turns
// ---------------------------------------------------------------------------

func (a *Adapter) readStdin(r io.Reader) {
	commands, errs := adapterutil.StreamInputWithError(r)
	for in := range commands {
		select {
		case a.cmds <- in:
		case <-a.stopCh:
			return
		}
	}
	if err := <-errs; err != nil {
		select {
		case a.readErrs <- err:
		case <-a.stopCh:
		}
		return
	}
	select {
	case a.cmds <- adapterproto.Inbound{Type: "__eof"}:
	case <-a.stopCh:
	}
}

func (a *Adapter) loop(ctx context.Context) {
	for !a.finished {
		select {
		case in := <-a.cmds:
			if in.Type == "__eof" {
				a.shutdown()
				return
			}
			a.handleInbound(in)
		case err := <-a.readErrs:
			a.fatal("RUNTIME_READ_FAILED", err.Error())
		case ev := <-a.sseCh:
			a.onSSEEvent(ev)
		case err := <-a.sseErr:
			a.onSSEError(err)
		case <-a.serverDone:
			a.handleServerExit()
			return
		case <-a.turns.TimeoutChan():
			a.onTurnTimeout()
		case requestID := <-a.forceEnd:
			a.onForceEnd(requestID)
		case res := <-a.interruptResults:
			a.onInterruptResult(res)
		case res := <-a.promptResults:
			a.onPromptResult(res)
		case res := <-a.compactResults:
			a.onCompactResult(res)
		case seq := <-a.compactTimeouts:
			a.onCompactTimeout(seq)
		case <-ctx.Done():
			a.shutdown()
			return
		}
	}
}

func (a *Adapter) handleInbound(in adapterproto.Inbound) {
	if in.Traceparent != "" {
		a.emit.SetTraceparent(in.Traceparent)
	}
	switch strings.ToLower(strings.TrimSpace(in.Type)) {
	case "send":
		a.handleSend(in)
	case "cancel", "interrupt":
		a.handleCancel(in)
	case "compact":
		a.handleCompact(in)
	case "stop":
		a.shutdown()
	default:
		a.logf("unknown hub command type=%q", in.Type)
	}
}

func (a *Adapter) queueLimit() int {
	if limit := a.cfg.Limits.FollowupQueueMax; limit > 0 {
		return limit
	}
	return maxQueuedSends
}

func (a *Adapter) nextID(prefix string) string {
	a.seq++
	return fmt.Sprintf("%s-%d", prefix, a.seq)
}

func (a *Adapter) handleSend(in adapterproto.Inbound) {
	if strings.TrimSpace(in.RequestID) == "" {
		in.RequestID = a.nextID("send")
	}
	if strings.TrimSpace(in.Text) == "" {
		a.emit.SendResult(in.RequestID, false, "", false, "INVALID_ARGUMENT", "send.text is empty")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "followup"
	}
	if mode != "followup" && mode != "steer" {
		a.emit.SendResult(in.RequestID, false, "", false, "UNSUPPORTED_MODE", "opencode adapter does not support mode "+mode)
		return
	}
	// TurnEngine decides busy steer (OpenCode inbox delivery:"steer"), idle
	// steer degradation to followup, the followup queue and dispatch.
	a.turns.HandleSend(in, mode)
}

func (a *Adapter) handleCancel(in adapterproto.Inbound) {
	engTurn := a.turns.ActiveTurn()
	if a.turn == nil {
		// No started turn. A prompt still awaiting its acknowledge can be
		// cancelled; an idle cancel is a no-op.
		if p := a.pendingStart; p != nil {
			if expected := strings.TrimSpace(in.ExpectedTurnID); expected != "" && p.requestID != expected {
				a.emit.CancelResult(in.RequestID, true, false, "", "")
				return
			}
			a.emit.CancelResult(in.RequestID, true, true, "", "")
			requestID := p.requestID
			a.pendingStart = nil
			a.pendingStartEvents = nil
			if p.cancel != nil {
				p.cancel()
			}
			if engTurn != nil && engTurn.RequestID == requestID {
				a.turns.FailTurnStart(requestID, "CANCELLED", "opencode prompt cancelled before acknowledgement")
			} else {
				a.emit.SendResult(requestID, false, "", false, "CANCELLED", "opencode prompt cancelled before acknowledgement")
			}
			return
		}
		a.emit.CancelResult(in.RequestID, true, false, "", "")
		return
	}
	if engTurn == nil {
		a.emit.CancelResult(in.RequestID, true, false, "", "")
		return
	}
	if expected := strings.TrimSpace(in.ExpectedTurnID); expected != "" && engTurn.RequestID != expected {
		a.emit.CancelResult(in.RequestID, true, false, "", "")
		return
	}
	a.emit.CancelResult(in.RequestID, true, true, "", "")
	if a.turn.cancelRequested {
		return
	}
	a.turn.cancelRequested = true
	a.turns.StopTurnTimer()
	a.failPendingSteers("opencode steer: turn cancelled")
	a.requestInterrupt(engTurn.RequestID)
}

func (a *Adapter) onTurnTimeout() {
	engTurn := a.turns.ActiveTurn()
	t := a.turn
	if engTurn == nil {
		return
	}
	if t == nil {
		// A deferred turn-start prompt has no idle timer of its own; the timer
		// is re-armed when the prompt is acknowledged.
		a.turns.StopTurnTimer()
		return
	}
	if t.timedOut || t.cancelRequested {
		return
	}
	t.timedOut = true
	a.turns.StopTurnTimer()
	a.requestInterrupt(engTurn.RequestID)
}

// ---------------------------------------------------------------------------
// compaction (#146)
// ---------------------------------------------------------------------------

// handleCompact triggers one OpenCode session compaction (POST
// /api/session/{id}/compact) and answers the hub only after
// session.compaction.ended confirms completion. It never fakes success:
// missing session, an active turn, an already running compaction, a rejected
// compact request and a missing completion notification all produce an
// explicit compact_result error. The session itself is never reset/deleted.
func (a *Adapter) handleCompact(in adapterproto.Inbound) {
	if strings.TrimSpace(in.RequestID) == "" {
		in.RequestID = a.nextID("compact")
	}
	if a.sessionID == "" {
		a.emit.CompactResult(in.RequestID, false, "NO_SESSION", "opencode session is not ready yet")
		return
	}
	if a.turns != nil && a.turns.ActiveTurn() != nil {
		a.emit.CompactResult(in.RequestID, false, "TURN_ACTIVE", "cannot compact while a turn is active")
		return
	}
	if a.compactPending {
		a.emit.CompactResult(in.RequestID, false, "COMPACT_IN_PROGRESS", "a compaction is already running for this session")
		return
	}
	a.compactPending = true
	a.compactReqID = in.RequestID
	a.compactSeq++
	seq := a.compactSeq
	sid := a.sessionID
	a.bgWG.Add(1)
	go func() {
		defer a.bgWG.Done()
		ctx, cancel := context.WithTimeout(a.rootCtx, compactStartTimeout)
		defer cancel()
		// v2: POST /api/session/{sessionID}/compact, body {} — queues a
		// compaction message ("Session.Inbox.Compaction") and starts the
		// summarisation; completion is reported over SSE.
		_, _, err := a.doJSON(ctx, http.MethodPost, "/api/session/"+url.PathEscape(sid)+"/compact", map[string]any{}, compactStartTimeout)
		select {
		case a.compactResults <- compactResult{seq: seq, err: err}:
		case <-a.stopCh:
		}
	}()
}

// onCompactResult handles the POST /compact outcome: a rejected request fails
// the hub's compact_result immediately; an accepted one arms the completion
// timer (session.compaction.ended/failed resolves it first when it arrives).
func (a *Adapter) onCompactResult(res compactResult) {
	if a.finished || !a.compactPending || a.compactSeq != res.seq {
		return
	}
	if res.err != nil {
		reqID := a.compactReqID
		a.clearCompact()
		a.emit.CompactResult(reqID, false, "COMPACT_START_FAILED", "opencode session compact failed: "+a.sanitize(res.err.Error()))
		return
	}
	a.armCompactTimeout(res.seq)
}

// armCompactTimeout bounds the wait for the compaction completion event so a
// lost event can never leave the hub hanging.
func (a *Adapter) armCompactTimeout(seq int64) {
	if a.compactTimer != nil {
		a.compactTimer.Stop()
	}
	a.compactTimer = time.AfterFunc(compactTimeout, func() {
		select {
		case a.compactTimeouts <- seq:
		case <-a.stopCh:
		}
	})
}

// onCompactTimeout answers an explicit COMPACT_TIMEOUT when OpenCode never
// reported session.compaction.ended/failed in time.
func (a *Adapter) onCompactTimeout(seq int64) {
	if a.finished || !a.compactPending || a.compactSeq != seq {
		return
	}
	reqID := a.compactReqID
	a.clearCompact()
	a.emit.CompactResult(reqID, false, "COMPACT_TIMEOUT",
		fmt.Sprintf("opencode did not report session.compaction.ended within %s", compactTimeout))
}

// completeCompact resolves the in-flight compaction when OpenCode reports
// session.compaction.ended/messages.completed for this session. A completion
// with no compaction in flight (e.g. an auto-compaction triggered by the
// server itself) is ignored.
func (a *Adapter) completeCompact(source string) {
	if !a.compactPending {
		a.logf("ignoring %s (no compaction in flight)", source)
		return
	}
	reqID := a.compactReqID
	a.clearCompact()
	a.emit.CompactResult(reqID, true, "", "")
}

// failCompact answers the in-flight compaction with an explicit error when
// OpenCode reports session.compaction.failed.
func (a *Adapter) failCompact(source string, err *opencodeError) {
	if !a.compactPending {
		a.logf("ignoring %s (no compaction in flight)", source)
		return
	}
	reqID := a.compactReqID
	a.clearCompact()
	message := "opencode compaction failed"
	if err != nil {
		if err.Message != "" {
			message += ": " + err.Message
		} else if err.Type != "" {
			message += ": " + err.Type
		}
	}
	a.emit.CompactResult(reqID, false, "COMPACT_FAILED", a.sanitize(message))
}

// clearCompact drops the in-flight compaction bookkeeping and invalidates any
// pending timer/result for it.
func (a *Adapter) clearCompact() {
	if a.compactTimer != nil {
		a.compactTimer.Stop()
		a.compactTimer = nil
	}
	a.compactPending = false
	a.compactReqID = ""
	a.compactSeq++
}

// noteTurnProgress resets the active turn's idle timer when ev is meaningful
// progress from that turn's session. Events for another session, events after
// timeout/cancel, and unknown/telemetry-only events never extend a turn.
func (a *Adapter) noteTurnProgress(ev opencodeEvent) bool {
	t := a.turn
	if t == nil || t.timedOut || t.cancelRequested || t.awaitingExecutionStart || a.finished {
		return false
	}
	if !a.eventForSession(ev) {
		return false
	}
	a.turns.ResetTurnTimer()
	return true
}

// requestInterrupt asks the server to stop the running execution. If the
// server does not confirm with execution.interrupted within interruptGrace,
// onForceEnd kills the server process group (the driver then exits with an
// error so the supervisor restarts it).
func (a *Adapter) requestInterrupt(requestID string) {
	engTurn := a.turns.ActiveTurn()
	t := a.turn
	if engTurn == nil || t == nil || engTurn.RequestID != requestID || t.interruptInFlight {
		return
	}
	t.interruptInFlight = true
	sid := a.sessionID
	if a.cancelTimer == nil {
		a.cancelTimer = time.AfterFunc(interruptGrace, func() {
			select {
			case a.forceEnd <- requestID:
			default:
			}
		})
	}
	a.bgWG.Add(1)
	go func() {
		defer a.bgWG.Done()
		path := "/api/session/" + url.PathEscape(sid) + "/interrupt"
		_, _, err := a.doJSON(a.rootCtx, http.MethodPost, path, nil, interruptHTTPTimeout)
		select {
		case a.interruptResults <- interruptResult{requestID: requestID, err: err}:
		case <-a.stopCh:
		}
	}()
}

// onInterruptResult completes the cancel HTTP coordination. The turn that was
// being interrupted cannot be finalized/dispatch the queue until this result
// arrives; if that turn already ended naturally, the interrupt has nothing to
// affect and no forced server kill is needed.
func (a *Adapter) onInterruptResult(res interruptResult) {
	engTurn := a.turns.ActiveTurn()
	t := a.turn
	if engTurn == nil || t == nil || engTurn.RequestID != res.requestID {
		return
	}
	t.interruptInFlight = false
	if res.err != nil {
		a.logf("interrupt request failed: %v", res.err)
		if t.interruptDeferred {
			// The turn already ended naturally while the HTTP call was in
			// flight; never kill the server / next turn for a stale interrupt.
			a.finishTurn()
			return
		}
		a.onForceEnd(res.requestID)
		return
	}
	if t.interruptDeferred {
		a.finishTurn()
	}
}

func (a *Adapter) onForceEnd(requestID string) {
	engTurn := a.turns.ActiveTurn()
	t := a.turn
	if engTurn == nil || t == nil || engTurn.RequestID != requestID {
		return
	}
	if t.interruptDeferred {
		// T1 already ended naturally while the interrupt HTTP was in flight.
		// Finish the deferred wait and dispatch the next turn without killing
		// the resident server (a late result for T1 is ignored by requestID).
		// A late/error HTTP timeout is treated as a failed stale interrupt.
		a.logf("interrupt wait expired after natural turn end requestId=%s; keeping server", requestID)
		t.interruptInFlight = false
		t.interruptDeferred = false
		a.finishTurn()
		return
	}
	a.logf("interrupt grace expired for requestId=%s; killing opencode server", requestID)
	t.interruptInFlight = false
	t.interruptDeferred = false
	a.finishTurn()
	a.killServerNow()
}

// onSSEEvent dispatches one SSE event. While a turn-start prompt HTTP is in
// flight the loop is no longer blocked on it, so session events for that
// prompt may arrive before it is acknowledged; they are buffered (bounded)
// and replayed once the turn starts, or dropped if the prompt fails/cancels.
func (a *Adapter) onSSEEvent(ev opencodeEvent) {
	if a.pendingStart != nil {
		if len(a.pendingStartEvents) < maxPendingStartEvents {
			a.pendingStartEvents = append(a.pendingStartEvents, ev)
		}
		return
	}
	a.handleEvent(ev)
}

// launchPrompt runs one POST /prompt on a bounded background goroutine and
// delivers its outcome to the event loop through promptResults. The request
// context is derived from the adapter lifetime ctx (cancelled by stop/Close
// and by per-prompt cancel) and bounded by promptTimeout inside postPrompt.
func (a *Adapter) launchPrompt(p *pendingPrompt) {
	ctx, cancel := context.WithCancel(a.rootCtx)
	p.cancel = cancel
	pathSessionID := a.sessionID
	promptID := promptIDFor(pathSessionID, p.idempotencyKey, p.requestID)
	a.bgWG.Add(1)
	go func() {
		defer a.bgWG.Done()
		err := a.postPrompt(ctx, p.text, p.delivery, promptID)
		cancel()
		select {
		case a.promptResults <- promptResult{gen: p.gen, kind: p.kind, err: err}:
		case <-a.stopCh:
		}
	}()
}

// beginTurn is the TurnHost half of the deferred turn start: it launches the
// asynchronous POST /prompt so SSE/cancel/timeout/stop stay responsive while
// the request is in flight. send_result and turn.start are emitted when
// onTurnPromptResult receives the acknowledge (beginAcknowledgedTurn) or its
// failure (failTurnStart). TurnEngine has already recorded the active turn.
func (a *Adapter) beginTurn(cmd adapterproto.Inbound) bool {
	a.promptSeq++
	p := &pendingPrompt{
		gen:            a.promptSeq,
		kind:           promptKindTurn,
		requestID:      cmd.RequestID,
		text:           cmd.Text,
		delivery:       "queue",
		idempotencyKey: cmd.IdempotencyKey,
	}
	a.pendingStart = p
	a.pendingStartEvents = a.pendingStartEvents[:0]
	a.launchPrompt(p)
	return true
}

// startSteerPrompt delivers a mid-turn steer asynchronously, bound to the
// exact turn that was active when the steer arrived.
func (a *Adapter) startSteerPrompt(in adapterproto.Inbound, turnRequestID string) {
	a.promptSeq++
	p := &pendingPrompt{
		gen:            a.promptSeq,
		kind:           promptKindSteer,
		requestID:      in.RequestID,
		turnRequestID:  turnRequestID,
		text:           in.Text,
		delivery:       "steer",
		idempotencyKey: in.IdempotencyKey,
	}
	a.pendingSteers[p.gen] = p
	a.launchPrompt(p)
}

func (a *Adapter) onPromptResult(res promptResult) {
	switch res.kind {
	case promptKindTurn:
		a.onTurnPromptResult(res)
	case promptKindSteer:
		a.onSteerPromptResult(res)
	}
}

func (a *Adapter) onTurnPromptResult(res promptResult) {
	p := a.pendingStart
	if p == nil || p.gen != res.gen {
		// Stale result (cancelled/stopped/superseded): drop it so it can never
		// start a turn or clobber a newer turn.
		return
	}
	a.pendingStart = nil
	events := a.pendingStartEvents
	a.pendingStartEvents = nil
	if p.cancel != nil {
		p.cancel()
	}
	if a.finished {
		return
	}
	if res.err != nil {
		a.failTurnStart(p, res.err)
		return
	}
	a.beginAcknowledgedTurn(p, events)
}

func (a *Adapter) failTurnStart(p *pendingPrompt, err error) {
	message := a.sanitize("opencode prompt: " + err.Error())
	engTurn := a.turns.ActiveTurn()
	if engTurn == nil || engTurn.RequestID != p.requestID {
		// The turn was already dropped from the engine; still report the
		// failure to the hub.
		code, _ := adapterutil.NormalizeError("SPAWN_FAILED", message, false)
		a.emit.SendResult(p.requestID, false, "", false, code, message)
		return
	}
	if engTurn.StartReported {
		// A queued send was acknowledged when queued; report the start failure
		// on the event stream instead of a second send_result.
		code, _ := adapterutil.NormalizeError("PROMPT_FAILED", message, false)
		a.emit.Event("turn.start", map[string]any{"requestId": p.requestID})
		a.emit.Event("error", map[string]any{"code": code, "message": adapterutil.Truncate(message, 2000)})
		a.turns.FinishTurnData(map[string]any{"reason": "error", "requestId": p.requestID})
		return
	}
	code, _ := adapterutil.NormalizeError("SPAWN_FAILED", message, false)
	a.turns.FailTurnStart(p.requestID, code, message)
}

// beginAcknowledgedTurn starts the OpenCode-side bookkeeping once the prompt
// HTTP is acknowledged: TurnEngine emits the ok send_result (unless the send
// was already acknowledged while queued), the idle timer is armed and
// turn.start is emitted before replaying SSE events buffered during the start.
func (a *Adapter) beginAcknowledgedTurn(p *pendingPrompt, buffered []opencodeEvent) {
	engTurn := a.turns.ActiveTurn()
	if engTurn == nil || engTurn.RequestID != p.requestID {
		return
	}
	a.turn = &turnState{
		awaitingExecutionStart: a.staleProgressBarrier,
		toolNames:              map[string]string{},
		toolStarted:            map[string]bool{},
	}
	a.staleProgressBarrier = false
	a.turns.ResetTurnTimer()
	a.turns.AckTurnStart(p.requestID)
	a.logf("turn started requestId=%s model=%s session=%s", p.requestID, a.model.Full, a.sessionID)
	a.emit.Event("turn.start", map[string]any{"requestId": p.requestID})
	for _, ev := range buffered {
		a.handleEvent(ev)
	}
}

func (a *Adapter) onSteerPromptResult(res promptResult) {
	p, ok := a.pendingSteers[res.gen]
	if !ok {
		// Stale (turn ended/cancelled) or already failed by failPendingSteers.
		return
	}
	delete(a.pendingSteers, res.gen)
	if p.cancel != nil {
		p.cancel()
	}
	if a.finished {
		return
	}
	engTurn := a.turns.ActiveTurn()
	t := a.turn
	if engTurn == nil || t == nil || engTurn.RequestID != p.turnRequestID || t.cancelRequested || t.timedOut {
		a.emit.SendResult(p.requestID, false, "", false, "STEER_FAILED", "opencode steer: turn ended before acknowledgement")
		return
	}
	if res.err != nil {
		message := a.sanitize("opencode steer: " + res.err.Error())
		a.emit.SendResult(p.requestID, false, "", false, "STEER_FAILED", message)
		return
	}
	engTurn.SteerCount++
	a.logf("steer accepted requestId=%s active=%s", p.requestID, engTurn.RequestID)
	a.emit.SendResult(p.requestID, true, "steer", false, "", "")
}

// injectSteer starts a mid-turn steer prompt bound to the active turn. The
// acknowledgment is asynchronous (SteerDeferred), so the prompt result emits
// the send_result.
func (a *Adapter) injectSteer(turn *adapterutil.Turn, in adapterproto.Inbound) adapterutil.SteerResult {
	t := a.turn
	if t == nil || turn == nil || a.turns.ActiveTurn() != turn {
		return adapterutil.SteerUnavailable
	}
	if t.cancelRequested || t.timedOut {
		a.emit.SendResult(in.RequestID, false, "", false, "STEER_FAILED", "opencode steer: turn is being interrupted")
		return adapterutil.SteerRejected
	}
	if len(a.pendingSteers) >= maxPendingSteers {
		a.emit.SendResult(in.RequestID, false, "", false, "STEER_FAILED", "opencode steer: too many in-flight steers")
		return adapterutil.SteerRejected
	}
	a.startSteerPrompt(in, turn.RequestID)
	return adapterutil.SteerDeferred
}

// failPendingSteers cancels and fails every in-flight steer bound to a
// finishing turn: a steer must never be applied to a later turn or leave the
// hub waiting after its turn ended.
func (a *Adapter) failPendingSteers(message string) {
	if len(a.pendingSteers) == 0 {
		return
	}
	pending := a.pendingSteers
	a.pendingSteers = map[uint64]*pendingPrompt{}
	for _, p := range pending {
		if p.cancel != nil {
			p.cancel()
		}
		if a.finished {
			continue
		}
		a.emit.SendResult(p.requestID, false, "", false, "STEER_FAILED", a.sanitize(message))
	}
}

func (a *Adapter) setTurnError(code, message string, retryable bool) {
	if a.turn == nil {
		return
	}
	a.turn.errCode = code
	a.turn.errMessage = a.sanitize(message)
	a.turn.errRetryable = retryable
}

// recordTurnError maps a structured OpenCode error onto the D2 error model.
func (a *Adapter) recordTurnError(e *opencodeError) {
	if a.turn == nil || e == nil {
		return
	}
	code, retryable := classifyProviderError(e)
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = "opencode reported an error"
	}
	if e.Type != "" {
		message = e.Type + ": " + message
	}
	if e.Status != 0 {
		message = fmt.Sprintf("%s (status %d)", message, e.Status)
	}
	a.turn.errCode = code
	a.turn.errMessage = a.sanitize(message)
	a.turn.errRetryable = retryable
}

// finishTurn emits the terminal error (if any) and turn.end for the active
// turn, then starts the next queued send.
func (a *Adapter) finishTurn() {
	engTurn := a.turns.ActiveTurn()
	t := a.turn
	if engTurn == nil || t == nil {
		return
	}
	a.failPendingSteers("opencode steer: turn ended before acknowledgement")
	if t.interruptInFlight {
		// Wait for the conditional interrupt HTTP to complete before emitting
		// turn.end or starting the next queued turn.
		t.interruptDeferred = true
		a.turns.StopTurnTimer()
		return
	}
	if a.cancelTimer != nil {
		a.cancelTimer.Stop()
		a.cancelTimer = nil
	}
	reason := "end_turn"
	switch {
	case t.cancelRequested:
		reason = "cancelled"
	case t.timedOut:
		reason = "timeout"
		a.emit.Event("error", map[string]any{
			"code":      "TURN_TIMEOUT",
			"message":   fmt.Sprintf("opencode turn did not finish within %s", a.turnTimeout),
			"retryable": true,
		})
	case t.errCode != "":
		reason = "error"
		code, retryable := adapterutil.NormalizeError(t.errCode, t.errMessage, t.errRetryable)
		a.emit.Event("error", map[string]any{
			"code":      code,
			"message":   adapterutil.Truncate(t.errMessage, 2000),
			"retryable": retryable,
		})
	}
	if reason == "cancelled" || reason == "timeout" {
		// The old execution may still have progress events in flight while the
		// next turn starts; block resets until that next turn reports its own
		// execution.started.
		a.staleProgressBarrier = true
	}
	data := map[string]any{
		"reason":     reason,
		"requestId":  engTurn.RequestID,
		"durationMs": time.Since(engTurn.StartedAt).Milliseconds(),
	}
	if engTurn.SteerCount > 0 {
		data["steers"] = engTurn.SteerCount
	}
	if t.toolCalls > 0 {
		data["toolCalls"] = t.toolCalls
	}
	if t.usageSeen {
		data["usage"] = t.tokens.AsMap()
	}
	a.logf("turn finished requestId=%s reason=%s", engTurn.RequestID, reason)
	a.turns.FinishTurnData(data)
}

// shutdown is the graceful stop path (stop command / stdin EOF / ctx cancel).
func (a *Adapter) shutdown() {
	if a.finished {
		return
	}
	a.finished = true
	if a.turns != nil {
		a.turns.StopDispatching()
	}
	a.cleanup()
}

func (a *Adapter) fatal(code, message string) {
	if a.finished {
		return
	}
	message = a.sanitize(message)
	a.exitCode = 1
	a.fatalMsg = code + ": " + message
	a.emit.Fatal(code, adapterutil.Truncate(message, 3000))
	a.finished = true
	if a.turns != nil {
		a.turns.StopDispatching()
	}
	if a.cmd != nil {
		a.killServerNow()
	}
}

// handleServerExit runs when the resident server process exits on its own.
// If it was not requested, the active turn fails with RUNTIME_EXIT and the
// driver returns an error so the supervisor restarts it (the session id is
// persisted in the agent state and reused for resume).
func (a *Adapter) handleServerExit() {
	if a.finished {
		return
	}
	a.finished = true
	if a.turns != nil {
		a.turns.StopDispatching()
	}
	err := a.serverExitError()
	msg := "opencode server exited unexpectedly"
	if err != nil {
		msg += ": " + err.Error()
	}
	if tail := strings.TrimSpace(a.sanitize(a.stderrTail.String())); tail != "" {
		msg += "; stderr tail: " + adapterutil.Truncate(tail, 800)
	}
	if a.turn != nil {
		a.setTurnError("RUNTIME_EXIT", msg, false)
		a.finishTurn()
	}
	a.runErr = errors.New(msg)
}

// ---------------------------------------------------------------------------
// SSE event stream
// ---------------------------------------------------------------------------

type opencodeEvent struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func parseSSEEvent(payload string) (opencodeEvent, error) {
	var ev opencodeEvent
	raw := []byte(strings.TrimSpace(payload))
	if len(raw) == 0 {
		return ev, errors.New("empty SSE event")
	}
	// Real v2 encodes the event as a JSON string inside the SSE data field;
	// accept a bare JSON object as well (future-proof / test doubles).
	if raw[0] == '"' {
		var inner string
		if err := json.Unmarshal(raw, &inner); err != nil {
			return ev, err
		}
		raw = []byte(inner)
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return ev, err
	}
	if ev.Type == "" {
		return ev, errors.New("event without type")
	}
	return ev, nil
}

func (a *Adapter) readSSE(ctx context.Context) {
	client := &http.Client{Transport: a.transport}
	for {
		if a.stopping() {
			return
		}
		err := a.readSSEOnce(ctx, client)
		if a.stopping() {
			return
		}
		if err == nil {
			err = errors.New("event stream closed")
		}
		a.logf("opencode event stream ended: %v", err)
		select {
		case a.sseErr <- err:
		default:
		}
		select {
		case <-a.stopCh:
			return
		case <-time.After(sseReconnectDelay):
		}
	}
}

func (a *Adapter) readSSEOnce(ctx context.Context, client *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/api/event", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", a.authHeader())
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET /api/event: HTTP %d: %s", resp.StatusCode, adapterutil.Truncate(strings.TrimSpace(string(body)), 200))
	}
	a.sseReadyOnce.Do(func() { close(a.sseReady) })
	scanner := adapterutil.NewNativeScanner(resp.Body)
	var data []string
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		switch {
		case strings.HasPrefix(line, "data:"):
			value := strings.TrimPrefix(line, "data:")
			value = strings.TrimPrefix(value, " ")
			data = append(data, value)
		case line == "":
			if len(data) == 0 {
				continue
			}
			payload := strings.Join(data, "\n")
			data = data[:0]
			ev, err := parseSSEEvent(payload)
			if err != nil {
				a.logf("unhandled opencode SSE payload: %v", err)
				continue
			}
			select {
			case a.sseCh <- ev:
			case <-a.stopCh:
				return nil
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return adapterutil.LineReadError("opencode SSE", adapterproto.MaxNativeLineBytes, err)
	}
	return io.EOF
}

func (a *Adapter) onSSEError(err error) {
	if a.finished || err == nil {
		return
	}
	a.logf("opencode event stream error: %v", err)
	if errors.Is(err, adapterproto.ErrLineTooLong) {
		// A single SSE line above the native limit breaks the event stream;
		// retrying cannot recover the missed events. Fail visibly so the
		// supervisor restarts the driver.
		a.fatal("RUNTIME_READ_FAILED", adapterutil.LineReadError("opencode SSE", adapterproto.MaxNativeLineBytes, err).Error())
		return
	}
	if a.turn == nil {
		// Idle: the reader retries with a short backoff; no turn to fail.
		return
	}
	// A dying server tears down the SSE stream and exits at almost the same
	// moment; give the waiter a short window so a crash is reported as
	// RUNTIME_EXIT (server exited) instead of a bare stream disconnect.
	select {
	case <-a.serverDone:
		a.handleServerExit()
		return
	case <-time.After(150 * time.Millisecond):
	}
	// Losing the event stream mid-turn means we could miss the execution end
	// and leave the turn hanging; fail visibly and let the supervisor restart.
	a.finished = true
	if a.turns != nil {
		a.turns.StopDispatching()
	}
	a.setTurnError("RUNTIME_EXIT", "opencode event stream disconnected: "+err.Error(), true)
	a.finishTurn()
	a.runErr = fmt.Errorf("opencode event stream disconnected: %w", err)
}

// ---------------------------------------------------------------------------
// SSE event → normalized hub events
// ---------------------------------------------------------------------------

type sessionEventData struct {
	SessionID string `json:"sessionID"`
}

type textDeltaEvent struct {
	SessionID string `json:"sessionID"`
	Delta     string `json:"delta"`
}

type toolEvent struct {
	SessionID string         `json:"sessionID"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Error     *opencodeError `json:"error"`
}

type usageEventData struct {
	SessionID string          `json:"sessionID"`
	Cost      json.RawMessage `json:"cost"`
	Tokens    json.RawMessage `json:"tokens"`
}

type failedEventData struct {
	SessionID string        `json:"sessionID"`
	Error     opencodeError `json:"error"`
}

type interruptedEventData struct {
	SessionID string `json:"sessionID"`
	Reason    string `json:"reason"`
}

func (a *Adapter) eventForSession(ev opencodeEvent) bool {
	var d sessionEventData
	if err := json.Unmarshal(ev.Data, &d); err != nil || d.SessionID == "" {
		return false
	}
	return d.SessionID == a.sessionID
}

func (a *Adapter) toolNameLocked(id, name string) string {
	if a.turn == nil {
		return name
	}
	if name != "" {
		a.turn.toolNames[id] = name
	}
	if stored := a.turn.toolNames[id]; stored != "" {
		return stored
	}
	return id
}

func (a *Adapter) handleEvent(ev opencodeEvent) {
	switch ev.Type {
	case "session.text.delta":
		if a.turn == nil || !a.eventForSession(ev) {
			return
		}
		var d textDeltaEvent
		if json.Unmarshal(ev.Data, &d) != nil || d.Delta == "" {
			return
		}
		a.noteTurnProgress(ev)
		a.emit.Event("text", map[string]any{"text": d.Delta})

	case "session.tool.input.started":
		if a.turn == nil || !a.eventForSession(ev) {
			return
		}
		var d toolEvent
		if json.Unmarshal(ev.Data, &d) != nil || d.ID == "" {
			return
		}
		a.noteTurnProgress(ev)
		name := a.toolNameLocked(d.ID, d.Name)
		if !a.turn.toolStarted[d.ID] {
			a.turn.toolStarted[d.ID] = true
			a.turn.toolCalls++
			a.emit.Event("status", map[string]any{"phase": "tool_start", "tool": name, "toolCallId": d.ID})
		}

	case "session.tool.called":
		if a.turn == nil || !a.eventForSession(ev) {
			return
		}
		var d toolEvent
		if json.Unmarshal(ev.Data, &d) != nil || d.ID == "" {
			return
		}
		a.noteTurnProgress(ev)
		if a.turn.toolStarted[d.ID] {
			return
		}
		a.turn.toolStarted[d.ID] = true
		a.turn.toolCalls++
		a.emit.Event("status", map[string]any{"phase": "tool_start", "tool": a.toolNameLocked(d.ID, d.Name), "toolCallId": d.ID})

	case "session.tool.success", "session.tool.failed":
		if a.turn == nil || !a.eventForSession(ev) {
			return
		}
		var d toolEvent
		if json.Unmarshal(ev.Data, &d) != nil || d.ID == "" {
			return
		}
		a.noteTurnProgress(ev)
		name := a.toolNameLocked(d.ID, "")
		if !a.turn.toolStarted[d.ID] {
			a.turn.toolStarted[d.ID] = true
			a.turn.toolCalls++
			a.emit.Event("status", map[string]any{"phase": "tool_start", "tool": name, "toolCallId": d.ID})
		}
		ok := ev.Type == "session.tool.success"
		event := map[string]any{"phase": "tool_end", "tool": name, "toolCallId": d.ID, "ok": ok}
		if !ok && d.Error != nil && d.Error.Message != "" {
			event["error"] = adapterutil.Truncate(a.sanitize(d.Error.Message), 300)
		}
		a.emit.Event("status", event)

	case "session.usage.updated":
		if !a.eventForSession(ev) {
			return
		}
		var d usageEventData
		if json.Unmarshal(ev.Data, &d) != nil {
			return
		}
		progressOK := a.noteTurnProgress(ev)
		var cost, tokens any
		if len(d.Cost) > 0 {
			_ = json.Unmarshal(d.Cost, &cost)
		}
		if len(d.Tokens) > 0 {
			_ = json.Unmarshal(d.Tokens, &tokens)
		}
		usage := map[string]any{"tokens": tokens, "cost": cost}
		// Emit the raw session usage event unchanged for compatibility, then
		// derive this turn's delta from the session-cumulative counters.
		a.emit.Event("usage", usage)
		if counts, ok := parseTokenCounts(tokens); ok {
			if a.sessionUsage == nil {
				a.sessionUsage = map[string]adapterutil.TokenCounts{}
			}
			delta := counts.Delta(a.sessionUsage[a.sessionID])
			a.sessionUsage[a.sessionID] = counts
			a.persistSessionUsage(counts)
			// Only credit the active turn when the same stale/cancel barrier
			// used by other turn-scoped events allows progress (a late usage
			// update from a cancelled/timed-out execution must not land on the
			// next turn). The baseline above still advances so the next delta
			// does not re-count this event either.
			if a.turn != nil && progressOK {
				a.turn.tokens = a.turn.tokens.Add(delta)
				a.turn.usageSeen = true
			}
		}

	case "session.execution.started":
		// turn.start is emitted by startTurn once the prompt was accepted.
		// execution.started is informational here (and may be replayed).
		if a.turn != nil && a.eventForSession(ev) {
			// A fresh execution.started marks the new turn's execution and is
			// the only event allowed to lift the post-timeout/cancel barrier.
			a.turn.awaitingExecutionStart = false
			a.noteTurnProgress(ev)
			a.logf("execution started requestId=%s", a.turns.ActiveTurn().RequestID)
		}

	case "session.execution.succeeded":
		if a.eventForSession(ev) && a.turn != nil {
			a.finishTurn()
		}

	case "session.execution.failed":
		if !a.eventForSession(ev) {
			return
		}
		var d failedEventData
		_ = json.Unmarshal(ev.Data, &d)
		if a.turn == nil {
			a.logf("execution failed without an active turn: type=%s message=%s", d.Error.Type, d.Error.Message)
			return
		}
		a.recordTurnError(&d.Error)
		a.finishTurn()

	case "session.execution.interrupted":
		if a.turn == nil || !a.eventForSession(ev) {
			return
		}
		var d interruptedEventData
		_ = json.Unmarshal(ev.Data, &d)
		if !a.turn.cancelRequested && !a.turn.timedOut {
			a.setTurnError("TURN_FAILED", fmt.Sprintf("opencode execution interrupted (reason=%s)", d.Reason), true)
		}
		a.finishTurn()

	case "permission.asked":
		a.handlePermissionAsked(ev)

	// #146: session compaction (POST /api/session/{id}/compact). Only events of
	// this adapter's session count; the completion events resolve the in-flight
	// compact_result.
	case "session.compaction.started":
		if !a.eventForSession(ev) {
			return
		}
		if a.compactPending {
			// The summarisation actually began: restart the completion window
			// from here so queue time before the start does not count.
			a.armCompactTimeout(a.compactSeq)
			a.logf("compaction started")
		}

	case "session.compaction.delta":
		// Streaming summary text: progress only, no hub event.

	case "session.compaction.ended":
		if !a.eventForSession(ev) {
			return
		}
		a.completeCompact("session.compaction.ended")

	case "session.compaction.failed":
		if !a.eventForSession(ev) {
			return
		}
		var d compactionFailedEvent
		_ = json.Unmarshal(ev.Data, &d)
		a.failCompact("session.compaction.failed", &d.Error)

	default:
		a.logf("unhandled opencode event type=%q", ev.Type)
	}
}

// compactionFailedEvent is the v2 session.compaction.failed payload: it
// carries the same structured error shape as session.execution.failed.
type compactionFailedEvent struct {
	SessionID string        `json:"sessionID"`
	Reason    string        `json:"reason"`
	Error     opencodeError `json:"error"`
}

// opencodeError is the structured error carried by execution/step/tool events
// (v2 event payload) and the legacy provider error shape.
type opencodeError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

// classifyProviderError maps an OpenCode structured error onto the D2 error model.
func classifyProviderError(e *opencodeError) (code string, retryable bool) {
	if e == nil {
		return "TURN_FAILED", false
	}
	typ := strings.ToLower(e.Type)
	msg := strings.ToLower(e.Message)
	switch {
	case adapterutil.IsRateLimitError(e.Status, e.Type, e.Message) ||
		strings.Contains(typ, "rate-limit") ||
		strings.Contains(typ, "free-limit") || strings.Contains(typ, "free_limit"):
		return adapterutil.CodeRateLimited, false
	case e.Status == 401 || e.Status == 403 || strings.Contains(typ, "auth") || strings.Contains(typ, "credential") ||
		strings.Contains(msg, "unauthorized") || strings.Contains(msg, "api key") || strings.Contains(msg, "not logged in"):
		return "AUTH_REQUIRED", false
	case strings.Contains(typ, "model") && (strings.Contains(typ, "not") || strings.Contains(typ, "unavailable") || strings.Contains(typ, "invalid")) ||
		strings.Contains(msg, "model") && (strings.Contains(msg, "not found") || strings.Contains(msg, "not exist") || strings.Contains(msg, "invalid") || strings.Contains(msg, "unavailable")):
		return "MODEL_UNAVAILABLE", false
	default:
		return "TURN_FAILED", false
	}
}

// ---------------------------------------------------------------------------
// permissions
// ---------------------------------------------------------------------------

// permissionRule mirrors OpenCode v2 Session.get ruleset entries:
// {"action","resource","effect"} with effect allow|deny|ask.
type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

type permissionAskedData struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Save      []string `json:"save"`
	Message   string   `json:"message"`
}

func normalizePermissionMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "read-only", "readonly", "plan":
		return "read-only"
	case "workspace-write", "acceptedits", "dontask":
		return "workspace-write"
	default:
		// Runtime default (empty, danger-full-access aliases, default, unknown).
		return "full"
	}
}

// buildPermissionRules returns the session permissions ruleset sent on
// POST /api/session. It replaces the old `--auto` (allow everything) mode:
//   - baseline allow keeps platform MCP tools and normal workspace tools working;
//   - sensitive reads (hub logs/data, credential stores, .ssh) are denied;
//   - `.agent-groups` reads are denied for absolute paths and for workspace
//     relative paths (OpenCode v2.6.0 FileAccess.resolve returns relative
//     resources for workspace files, so the old `*/.agent-groups*` pattern
//     alone missed `.agent-groups/...`);
//   - reading the agent's own node-local tool tmp (<cwd>/.agent-groups/tmp/**,
//     where the Node persists oversized tool/knowledge results) is routed to
//     `ask` (never `allow`) after those denies. OpenCode's rule matching is
//     lexical, so an `ask` forces the request through permissionDecision,
//     which resolves symlinks and rejects escapes before answering once;
//     every other .agent-groups path, other agents' tmp, hub data and
//     credentials stay denied at the rule layer;
//   - .env reads ask (and the driver rejects them);
//   - workspace-write additionally routes shell/edit/write through `ask`, so
//     permissionDecision can allow workspace edits and reject unsandboxed shell;
//   - read-only denies all mutating actions;
//   - danger-full-access (the default) adds no asks; sensitive-read denies stay.
func buildPermissionRules(mode, cwd string) []permissionRule {
	nm := normalizePermissionMode(mode)
	rules := []permissionRule{
		{Action: "*", Resource: "*", Effect: "allow"},
		{Action: "read", Resource: "*.env", Effect: "ask"},
		{Action: "read", Resource: "*.env.*", Effect: "ask"},
		{Action: "read", Resource: "*hub.log*", Effect: "deny"},
		{Action: "read", Resource: "*hub-data*", Effect: "deny"},
		{Action: "read", Resource: "*/.agent-groups*", Effect: "deny"},
		{Action: "read", Resource: ".agent-groups*", Effect: "deny"},
		{Action: "read", Resource: "./.agent-groups*", Effect: "deny"},
		{Action: "read", Resource: "*auth.json*", Effect: "deny"},
		{Action: "read", Resource: "*opencode.db*", Effect: "deny"},
		{Action: "read", Resource: "*/.ssh/*", Effect: "deny"},
		{Action: "read", Resource: "*id_rsa*", Effect: "deny"},
		{Action: "read", Resource: "*id_ed25519*", Effect: "deny"},
	}
	switch nm {
	case "full":
		// Runtime default: no additional asks; sensitive-read denies stay.
	case "read-only":
		for _, action := range []string{"edit", "write", "patch", "bash", "shell", "delete"} {
			rules = append(rules, permissionRule{Action: action, Resource: "*", Effect: "deny"})
		}
	default: // workspace-write
		for _, action := range []string{"edit", "write", "patch", "bash", "shell", "webfetch"} {
			rules = append(rules, permissionRule{Action: action, Resource: "*", Effect: "ask"})
		}
	}
	// Platform MCP tools are always allowed (they are the agent's only external
	// channel and never touch the local filesystem).
	for _, action := range []string{"platform_*", "mcp__platform__*", "platform.*"} {
		rules = append(rules, permissionRule{Action: action, Resource: "*", Effect: "allow"})
	}
	// Node-local tool tmp: the Node writes oversized tool/knowledge results
	// under <cwd>/.agent-groups/tmp/<tool>-<utc>-<rand>/output.txt. Route
	// reading this agent's own tmp tree to `ask`; appended last so it overrides
	// the generic ".agent-groups" read deny for that path alone. The driver's
	// permissionDecision then resolves the requested path (following symlinks)
	// and only allows reads that stay inside the agent's own mounted tmp; a
	// symlink placed in tmp cannot escape. `allow` here would bypass that
	// guard entirely (OpenCode's rule engine is lexical and last-match-wins).
	// Other workspaces' tmp, hub/node data dirs and credentials keep the deny
	// rules (absolute and relative .agent-groups forms).
	if tmp := ownToolTmpRoot(cwd); tmp != "" {
		for _, resource := range []string{
			tmp, tmp + "/*", tmp + "/**", tmp + "/**/*",
			// OpenCode v2.6.0 FileAccess.resolve returns workspace-relative
			// resources for files inside the agent cwd; cover those and
			// "./"-prefixed forms too.
			".agent-groups/tmp", ".agent-groups/tmp/*", ".agent-groups/tmp/**", ".agent-groups/tmp/**/*",
			"./.agent-groups/tmp", "./.agent-groups/tmp/*", "./.agent-groups/tmp/**", "./.agent-groups/tmp/**/*",
		} {
			rules = append(rules, permissionRule{Action: "read", Resource: resource, Effect: "ask"})
		}
	}
	return rules
}

// ownToolTmpRoot is the agent's own node-local tool tmp directory as a slash
// path (used both for the permission rule and the decision predicate). It is
// derived only from the adapter's spawned cwd; empty cwd yields no exemption.
func ownToolTmpRoot(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Join(filepath.Clean(cwd), ".agent-groups", "tmp"))
}

func pathWithinRoot(path, root string) bool {
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// isOwnToolTmpResource reports whether resource resolves to a path inside the
// agent's own <cwd>/.agent-groups/tmp tree. The tmp root itself must resolve
// to exactly <resolvedCwd>/.agent-groups/tmp (so replacing tmp with a symlink
// to a sensitive dir does not extend the exemption), and the resource must
// resolve under that root (so a symlink created inside tmp cannot redirect
// the read to a sensitive file). Resources for other agents' workspaces or
// other .agent-groups dirs do not match.
func isOwnToolTmpResource(resource, cwd string) bool {
	resource = strings.TrimSpace(resource)
	cwd = strings.TrimSpace(cwd)
	if resource == "" || cwd == "" || strings.ContainsRune(resource, '\x00') {
		return false
	}
	if !filepath.IsAbs(resource) {
		resource = filepath.Join(cwd, resource)
	}
	resolvedCwd, err := filepath.EvalSymlinks(filepath.Clean(cwd))
	if err != nil {
		return false
	}
	expectedRoot := filepath.Join(resolvedCwd, ".agent-groups", "tmp")
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Join(filepath.Clean(cwd), ".agent-groups", "tmp"))
	if err != nil {
		return false
	}
	if filepath.Clean(resolvedRoot) != expectedRoot {
		return false
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(resource))
	if err != nil {
		return false
	}
	return pathWithinRoot(resolved, resolvedRoot)
}

// looksLikeOwnToolTmpPath reports whether resource names the agent's own
// node-local tool tmp tree lexically (or via the resolved tmp root), without
// following the requested file itself. It is used to decide whether a read
// request must pass through the own-tmp symlink guard even when resolution
// fails or escapes; non-own paths are left to the normal permission policy.
func looksLikeOwnToolTmpPath(resource, cwd string) bool {
	resource = strings.TrimSpace(resource)
	cwd = strings.TrimSpace(cwd)
	if resource == "" || cwd == "" || strings.ContainsRune(resource, '\x00') {
		return false
	}
	if !filepath.IsAbs(resource) {
		resource = filepath.Join(cwd, resource)
	}
	candidate := filepath.Clean(resource)
	tmpRoot := filepath.Join(filepath.Clean(cwd), ".agent-groups", "tmp")
	if pathWithinRoot(candidate, tmpRoot) {
		return true
	}
	if resolvedRoot, err := filepath.EvalSymlinks(tmpRoot); err == nil {
		return pathWithinRoot(candidate, resolvedRoot)
	}
	return false
}

// permissionActionIsReadOnly reports whether an OpenCode tool action only
// reads/observes. The own-tool-tmp exemption is limited to these actions;
// mutating and shell actions keep the existing sensitive-resource checks.
func permissionActionIsReadOnly(action string) bool {
	switch action {
	case "edit", "write", "patch", "create", "delete", "move", "apply_patch",
		"bash", "shell", "terminal", "execute", "exec":
		return false
	}
	return true
}

var sensitiveResourceMarkers = []string{
	"hub.log", "hub-data", ".agent-groups", "auth.json", "opencode.db",
	"/.ssh/", "id_rsa", "id_ed25519", "credentials", ".credentials",
}

func isSensitiveResource(resource string) bool {
	lower := strings.ToLower(strings.TrimSpace(resource))
	if lower == "" {
		return false
	}
	for _, marker := range sensitiveResourceMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(resource)))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	return false
}

func withinWorkspace(resource, cwd string) bool {
	resource = strings.TrimSpace(resource)
	if resource == "" || cwd == "" {
		return false
	}
	if strings.Contains(resource, "\x00") {
		return false
	}
	if !filepath.IsAbs(resource) {
		// Relative paths are resolved against the agent workspace.
		resource = filepath.Join(cwd, resource)
	}
	resource = filepath.Clean(resource)
	cwd = filepath.Clean(cwd)
	if resource == cwd {
		return true
	}
	return strings.HasPrefix(resource, cwd+string(os.PathSeparator))
}

func selfOrPlatformAction(action string) bool {
	if action == "" {
		return false
	}
	if strings.HasPrefix(action, "platform") || strings.Contains(action, "platform") {
		return true
	}
	return false
}

// permissionDecision answers a permission.asked event without a human in the
// loop. Runtime default (danger-full-access) approves everything except
// sensitive reads at the ruleset layer; explicit workspace-write allows
// platform MCP tools, workspace reads/edits and web reads while rejecting
// sensitive reads, out-of-workspace writes and unsandboxed shell; read-only
// rejects mutations.
func (a *Adapter) permissionDecision(p permissionAskedData) (decision, reason string) {
	mode := normalizePermissionMode(a.cfg.PermissionMode)
	action := strings.ToLower(strings.TrimSpace(p.Action))
	if action == "question" {
		return "once", "question"
	}
	if selfOrPlatformAction(action) {
		return "once", "platform MCP tool"
	}
	readOnlyAction := permissionActionIsReadOnly(action)
	// Own node-local tool tmp guard applies in every mode, including
	// danger-full-access: OpenCode routes these reads here because of our
	// `ask` rules (the rule layer is lexical and cannot follow symlinks).
	// Reject any requested own-tmp path that resolves outside the agent's own
	// tmp root (symlink inside tmp, symlinked tmp root, missing target).
	ownTmpRequested := false
	if readOnlyAction {
		for _, r := range p.Resources {
			if !looksLikeOwnToolTmpPath(r, a.cwd) {
				continue
			}
			ownTmpRequested = true
			if !isOwnToolTmpResource(r, a.cwd) {
				return "reject", "node-local tool tmp path is missing or escapes the agent's own tmp"
			}
		}
	}
	if mode == "full" {
		if ownTmpRequested {
			return "once", "own node-local tool tmp read"
		}
		return "once", "danger-full-access"
	}
	sensitive := false
	for _, r := range p.Resources {
		if readOnlyAction && isOwnToolTmpResource(r, a.cwd) {
			// The agent's own node-local tool output was validated above
			// (symlink-resolved inside the agent's own tmp); all other
			// ".agent-groups" resources stay sensitive.
			continue
		}
		if isSensitiveResource(r) {
			sensitive = true
			break
		}
	}
	switch action {
	case "read":
		if sensitive {
			return "reject", "sensitive resource"
		}
		if mode == "workspace-write" {
			for _, r := range p.Resources {
				if r != "" && !withinWorkspace(r, a.cwd) && !(readOnlyAction && isOwnToolTmpResource(r, a.cwd)) {
					return "reject", "read outside workspace"
				}
			}
		}
		return "once", "read"
	case "edit", "write", "patch", "create", "delete", "move", "apply_patch":
		if mode == "read-only" {
			return "reject", "read-only mode"
		}
		if sensitive {
			return "reject", "sensitive resource"
		}
		for _, r := range p.Resources {
			if r != "" && !withinWorkspace(r, a.cwd) {
				return "reject", "write outside workspace"
			}
		}
		return "once", "workspace edit"
	case "bash", "shell", "terminal", "execute", "exec":
		// OpenCode v2 runs shell commands unsandboxed with the server env (which
		// includes the MCP token). workspace-write therefore rejects shell; use
		// danger-full-access to opt in explicitly.
		return "reject", "shell disabled in workspace-write mode (no OS sandbox); use danger-full-access"
	case "webfetch", "websearch":
		return "once", "network read"
	default:
		// Unknown tool actions are treated as non-mutating MCP/tool calls; the
		// mutating and shell actions are all enumerated above.
		return "once", "non-mutating tool"
	}
}

func (a *Adapter) handlePermissionAsked(ev opencodeEvent) {
	var p permissionAskedData
	if err := json.Unmarshal(ev.Data, &p); err != nil || p.ID == "" {
		return
	}
	if p.SessionID != a.sessionID {
		return
	}
	a.noteTurnProgress(ev)
	decision, reason := a.permissionDecision(p)
	a.logf("permission asked id=%s action=%s -> %s (%s)", p.ID, p.Action, decision, reason)
	a.emit.Event("status", map[string]any{
		"phase": "permission", "action": p.Action, "decision": decision, "reason": reason,
	})
	sid, rid := p.SessionID, p.ID
	a.bgWG.Add(1)
	go func() {
		defer a.bgWG.Done()
		path := "/api/session/" + url.PathEscape(sid) + "/permission/" + url.PathEscape(rid) + "/reply"
		if _, _, err := a.doJSON(a.rootCtx, http.MethodPost, path,
			map[string]any{"decision": decision, "message": reason}, permissionTimeout); err != nil {
			a.logf("permission reply failed id=%s: %v", rid, err)
		}
	}()
}

// ---------------------------------------------------------------------------
// diagnostics helpers
// ---------------------------------------------------------------------------

// sanitize removes token/secret-looking environment values (and the generated
// server password) from diagnostics. The hub log and error events must never
// leak a credential.
func (a *Adapter) sanitize(s string) string {
	if s == "" {
		return ""
	}
	out := s
	redact := func(value string) {
		value = strings.TrimSpace(value)
		if len(value) >= 8 {
			out = strings.ReplaceAll(out, value, "[REDACTED]")
		}
	}
	redact(a.password)
	for key, value := range a.cfg.Env {
		if secretLike(key) {
			redact(value)
		}
	}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || !secretLike(key) {
			continue
		}
		redact(value)
	}
	return out
}

func secretLike(key string) bool {
	upper := strings.ToUpper(key)
	for _, marker := range []string{"TOKEN", "SECRET", "PASSWORD", "API_KEY", "APIKEY", "CREDENTIAL"} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

// tailBuffer keeps the last max bytes written to it (stderr diagnostics).
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// writeFileAtomic writes data to path with mode via tmp+rename.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
