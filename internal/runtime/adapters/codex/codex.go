// Package codex is the Codex runtime adapter (D2 §3.2). It drives a long-lived
// `codex app-server` child over JSON-RPC stdio and translates the hub's stdio
// JSONL contract (D2 §1.2) into turn/start, turn/steer, turn/interrupt,
// thread/start and thread/resume.
//
// The manager runs this driver in-process (D2 v0.3 §1.1), one goroutine per
// agent, exchanging the normalized JSONL frames over an io.Pipe pair; the driver
// spawns and supervises the external `codex app-server` agent process.
//
// Capabilities per D2 §1.3 are hard issues: followup, steer, resume and
// cancel are all implemented; a steer without an active turn is rejected with
// UNSUPPORTED_MODE/ NO_ACTIVE_TURN instead of being silently degraded.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// Name is the runtime id.
const Name = "codex"

const (
	adapterVersion = "1.0.0"
	clientName     = "agent-groups-codex-adapter"

	defaultModel   = "gpt-5.6-luna"
	defaultEffort  = "low"
	defaultSandbox = "danger-full-access"
	defaultPolicy  = "never"

	initTimeout      = 30 * time.Second
	threadTimeout    = 90 * time.Second
	turnStartTimeout = 45 * time.Second
	steerTimeout     = 30 * time.Second
	interruptTimeout = 10 * time.Second
	// compactStartTimeout bounds the thread/compact/start RPC; actual
	// compaction then runs asynchronously until thread/compacted.
	compactStartTimeout = 30 * time.Second
	// maxTurnLimit is the ceiling for an explicit opt-in turn timeout; the
	// default TurnTimeoutMs=0 disables whole-turn wall-clock timers.
	maxTurnLimit     = 30 * time.Minute
	shutdownGrace    = 4 * time.Second
	processKillGrace = 3 * time.Second
)

// minTurnLimit is the adapter-enforced minimum hard turn limit (30s). It is a
// variable only so the runtime conformance suite can shorten it temporarily;
// production code never changes the default.
var minTurnLimit = 30 * time.Second

// compactTimeout bounds how long the adapter waits for a thread/compacted
// notification after thread/compact/start was accepted. A variable only so
// tests can shorten it; production waits generously since compaction can be
// slow on a large thread.
var compactTimeout = 3 * time.Minute

// SetCompactTimeoutForTest lowers the compaction completion timeout for tests
// and returns the previous value.
func SetCompactTimeoutForTest(limit time.Duration) time.Duration {
	old := compactTimeout
	compactTimeout = limit
	return old
}

// SetMinTurnLimitForTest lowers the adapter's minimum turn-timeout floor for a
// conformance run and returns the previous value. It exists only for the
// Manager-visible TURN_TIMEOUT/recovery check; production never calls it.
func SetMinTurnLimitForTest(limit time.Duration) time.Duration {
	old := minTurnLimit
	minTurnLimit = limit
	return old
}

// Config is the adapter config document: the D2 §4 base fields plus codex
// specific optional extensions.
type Config struct {
	adapterproto.Config
	Effort         string   `json:"effort"`         // reasoning effort, default low
	Sandbox        string   `json:"sandbox"`        // thread sandbox; empty derives from PermissionMode (danger-full-access default)
	ApprovalPolicy string   `json:"approvalPolicy"` // thread approval policy, default never
	ApprovalMode   string   `json:"approvalMode"`   // decline (default) | accept
	CodexBin       string   `json:"codexBin"`       // default $CODEX_BIN or "codex"
	CodexHome      string   `json:"codexHome"`      // default <AG_AGENT_DIR>/codex-home; explicit always wins
	CodexArgs      []string `json:"codexArgs"`      // extra `codex app-server` args
	TurnTimeoutMs  int64    `json:"turnTimeoutMs"`  // explicit hard per-turn timeout; <=0 disables it
	StreamDeltas   *bool    `json:"streamDeltas"`   // emit text.delta extras
	ExtraEvents    *bool    `json:"extraEvents"`    // emit text.delta/tool/approval extras
	DisableUserMCP *bool    `json:"disableUserMcp"` // -c mcp_servers={} when no platform MCP
	Debug          *bool    `json:"debug"`          // frame logging stderr
}

func (c *Config) normalize() error {
	if c.Runtime != "" && c.Runtime != Name {
		return fmt.Errorf("config runtime %q does not match codex adapter", c.Runtime)
	}
	if c.Model == "" {
		c.Model = defaultModel
	}
	if c.Effort == "" {
		c.Effort = defaultEffort
	}
	if c.Sandbox == "" {
		// Derive the thread sandbox from the platform permission mode. Only
		// PermissionMode is consulted here; a non-empty Config.Sandbox always
		// wins. Explicit workspace-write / read-only stay restricted; empty,
		// default, full-access aliases and unknown modes map to the runtime
		// default danger-full-access.
		switch strings.ToLower(strings.TrimSpace(c.PermissionMode)) {
		case "workspace-write", "acceptedits":
			c.Sandbox = "workspace-write"
		case "read-only", "readonly", "plan":
			c.Sandbox = "read-only"
		default:
			c.Sandbox = defaultSandbox
		}
	}
	if c.ApprovalPolicy == "" {
		c.ApprovalPolicy = defaultPolicy
	}
	if c.ApprovalMode == "" {
		c.ApprovalMode = "decline"
	}
	if c.ApprovalMode != "decline" && c.ApprovalMode != "accept" {
		return fmt.Errorf("config approvalMode %q must be decline or accept", c.ApprovalMode)
	}
	if c.Cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("config cwd empty and getwd failed: %w", err)
		}
		c.Cwd = wd
	}
	if err := os.MkdirAll(c.Cwd, 0o755); err != nil {
		return fmt.Errorf("cannot create cwd %q: %w", c.Cwd, err)
	}
	if c.TurnTimeoutMs > 0 {
		limit := time.Duration(c.TurnTimeoutMs) * time.Millisecond
		if limit < minTurnLimit {
			limit = minTurnLimit
		}
		if limit > maxTurnLimit {
			limit = maxTurnLimit
		}
		c.TurnTimeoutMs = limit.Milliseconds()
	}
	if c.CodexBin == "" {
		c.CodexBin = os.Getenv("CODEX_BIN")
	}
	if c.CodexBin == "" {
		c.CodexBin = "codex"
	}
	return nil
}

// ---------------------------------------------------------------------------
// JSON-RPC plumbing
// ---------------------------------------------------------------------------

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type callResult struct {
	result  json.RawMessage
	rpcErr  *rpcError
	errCode string
	errMsg  string
}

func (c callResult) failed() bool { return c.rpcErr != nil || c.errCode != "" }

func (c callResult) describe() string {
	if c.rpcErr != nil {
		msg := c.rpcErr.Message
		if msg == "" {
			msg = "json-rpc error"
		}
		return fmt.Sprintf("%s (code=%d)", adapterutil.Truncate(msg, 1500), c.rpcErr.Code)
	}
	if c.errCode != "" {
		return c.errMsg + " (" + c.errCode + ")"
	}
	return "ok"
}

type pendingCall struct {
	method string
	cb     func(callResult)
}

type timerKind int

const (
	timerRPC timerKind = iota
	timerTurnLimit
	timerForceEnd
	timerShutdown
	timerCompact
)

type timerEvent struct {
	kind  timerKind
	token int64
}

type stdinLine []byte
type stdinEOF struct{}
type stdinReadFailed struct{ err error }
type stdoutReadFailed struct{ err error }
type procExited struct{ err error }
type rpcReceived struct{ msg *rpcMessage }

// Adapter is one codex adapter instance.
type Adapter struct {
	cfg  Config
	emit *adapterutil.Emitter
	errs *adapterutil.StderrRing

	stdin    io.WriteCloser
	stdout   io.ReadCloser
	stderr   io.ReadCloser
	cmd      *exec.Cmd
	exited   bool
	procErr  error
	procDone chan struct{}

	nextID  int64
	pending map[int64]pendingCall

	threadID      string
	model         string
	modelProvider string
	sessionArg    string
	codexHome     string
	agentDir      string
	version       string

	turns *adapterutil.TurnEngine

	turnSeq      int64
	turnTimedOut bool

	// Compact (#54 C1): at most one in-flight compaction. compactPending marks
	// that thread/compact/start was accepted and we still owe the hub a
	// compact_result; compactSeq invalidates stale completion timers.
	// compactTurnID is the turn id of the in-flight compaction when known;
	// compactSeenTurns remembers turn ids that already finished or timed out so
	// a late thread/compacted / contextCompaction item cannot resolve a newer
	// request.
	compactPending   bool
	compactReqID     string
	compactSeq       int64
	compactTurnID    string
	compactSeenTurns map[string]struct{}

	// Token usage: thread-level cumulative counters from app-server
	// `thread/tokenUsage/updated` notifications, converted to per-turn deltas
	// against usageBaseline (persisted per thread so a resumed thread after an
	// adapter restart does not re-count earlier turns). turnUsage accumulates
	// the current turn's deltas; usageSeen marks a non-zero delta was credited.
	usageBaseline       tokenCounts
	usageBaselineThread string
	turnUsage           tokenCounts
	usageSeen           bool

	stopping bool
	finished bool
	exitCode int
	fatalMsg string

	events  chan any
	timerCh chan timerEvent
	done    chan struct{}

	startedAt time.Time
}

// New builds an adapter from cfg.
func New(cfg Config) (*Adapter, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	a := &Adapter{
		cfg:        cfg,
		emit:       adapterutil.NewEmitter(os.Stdout),
		errs:       adapterutil.NewStderrRing(40),
		procDone:   make(chan struct{}),
		pending:    make(map[int64]pendingCall),
		events:     make(chan any, 4096),
		timerCh:    make(chan timerEvent, 256),
		done:       make(chan struct{}),
		startedAt:  time.Now(),
		sessionArg: strings.TrimSpace(cfg.SessionID),
	}
	a.turns = newTurnEngine(a)
	return a, nil
}

// newTurnEngine builds the shared delivery/turn engine for a. The adapter owns
// only vendor I/O and Codex-specific bookkeeping; the engine owns the queue,
// active turn, steer/cancel decisions and dispatch of queued sends.
func newTurnEngine(a *Adapter) *adapterutil.TurnEngine {
	engine := adapterutil.NewTurnEngine(adapterutil.TurnEngineConfig{
		QueueLimit:             a.queueLimit(),
		QueueFullMessage:       "follow-up queue is full",
		DeferTurnStart:         true,
		IdleSteerPolicy:        adapterutil.IdleSteerReject,
		IdleSteerRejectCode:    "UNSUPPORTED_MODE",
		IdleSteerRejectMessage: "turn/steer requires an active turn; send mode=followup to start one",
		CancelHandler:          a.handleCancel,
	})
	engine.SetHost(turnHost{a: a})
	if a.emit != nil {
		engine.SetEmitter(a.emit)
	}
	return engine
}

// turnHost is the Codex-specific surface of adapterutil.TurnEngine.
type turnHost struct{ a *Adapter }

func (h turnHost) BeginTurn(cmd adapterproto.Inbound) bool {
	return h.a.beginTurn(cmd)
}

func (h turnHost) InjectSteer(turn *adapterutil.Turn, cmd adapterproto.Inbound) adapterutil.SteerResult {
	return h.a.injectSteer(turn, cmd)
}

func (h turnHost) AbandonActiveTurn(turn *adapterutil.Turn) {
	h.a.abandonActiveTurn(turn)
}

func (h turnHost) TurnFinished(turn *adapterutil.Turn) {
	h.a.turnFinished(turn)
}

func (h turnHost) Logf(format string, args ...any) {
	h.a.debugf(format, args...)
}

func (a *Adapter) debugf(format string, args ...any) {
	if a.cfg.Debug != nil && *a.cfg.Debug {
		fmt.Fprintf(os.Stderr, "[%s +%dms] %s\n", clientName, time.Since(a.startedAt).Milliseconds(), fmt.Sprintf(format, args...))
	}
}

func (a *Adapter) extraEvents() bool {
	return a.cfg.ExtraEvents != nil && *a.cfg.ExtraEvents
}

func (a *Adapter) finish(code int, fatalMessage string) {
	if a.finished {
		return
	}
	a.finished = true
	a.exitCode = code
	a.fatalMsg = fatalMessage
	close(a.done)
	if a.stdin != nil {
		_ = a.stdin.Close()
	}
	if a.cmd != nil && a.cmd.Process != nil && !a.exited {
		pid := a.cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		_ = a.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-a.procDone:
		case <-time.After(processKillGrace):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = a.cmd.Process.Kill()
			select {
			case <-a.procDone:
			case <-time.After(2 * time.Second):
			}
		}
	}
	adapterutil.RemoveAgentPID(a.agentDir, 0)
}

// killAgentProcess force-kills the external agent process tree; used by the
// panic containment path and by the manager-driven stop watchdog.
func (a *Adapter) killAgentProcess() {
	if a.cmd == nil || a.cmd.Process == nil {
		adapterutil.RemoveAgentPID(a.agentDir, 0)
		return
	}
	pid := a.cmd.Process.Pid
	adapterutil.RemoveAgentPID(a.agentDir, pid)
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = a.cmd.Process.Kill()
}

func (a *Adapter) fatal(code, message string) {
	message = adapterutil.Truncate(message, 4000)
	a.emit.Fatal(code, message)
	a.finish(1, code+": "+message)
}

// ---------------------------------------------------------------------------
// Run entry points
// ---------------------------------------------------------------------------

// Run executes the adapter until the runtime stops. A nil error means a clean
// (requested) shutdown; fatal contract errors surface as an error so the shared
// binary can exit non-zero.
func (a *Adapter) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	a.agentDir = adapterutil.AgentDir(a.cfg.Env, a.cfg.Cwd)
	defer func() {
		if r := recover(); r != nil {
			// A driver panic must not take the hub down (D2 v0.3 §1.1.1): kill
			// the external agent process, drop the pid file and report failure so
			// the supervisor can restart the driver and resume the session.
			a.killAgentProcess()
			err = fmt.Errorf("codex driver panic: %v", r)
		}
		adapterutil.RemoveAgentPID(a.agentDir, 0)
	}()
	if stdout != nil {
		a.emit = adapterutil.NewEmitter(stdout)
	}
	if a.turns == nil {
		a.turns = newTurnEngine(a)
	}
	a.turns.SetEmitter(a.emit)
	if stdin == nil {
		stdin = os.Stdin
	}
	if err := a.prepareCodexHome(); err != nil {
		a.fatal("CODEX_HOME_FAILED", err.Error())
	}
	a.start(stdin)
	for !a.finished {
		select {
		case ev := <-a.events:
			a.dispatch(ev)
		case t := <-a.timerCh:
			a.onTimer(t)
		case <-ctx.Done():
			a.beginShutdown("context")
		}
	}
	if a.exitCode != 0 {
		msg := a.fatalMsg
		if msg == "" {
			msg = "adapter exited non-zero"
		}
		return errors.New(msg)
	}
	return nil
}

// ---------------------------------------------------------------------------
// process lifecycle
// ---------------------------------------------------------------------------

// prepareCodexHome resolves the per-agent CODEX_HOME. An explicit
// Config.CodexHome always wins; otherwise a known agent dir gets its own
// isolated <agentDir>/codex-home, so an ambient CODEX_HOME exported in the
// parent process (developer shell, another agent, CI) can never redirect the
// agent's config or make it write into a shared host CODEX_HOME. Ambient
// CODEX_HOME is only a fallback when no agent dir is known.
func (a *Adapter) prepareCodexHome() error {
	home := strings.TrimSpace(a.cfg.CodexHome)
	if home == "" && a.agentDir != "" {
		home = filepath.Join(a.agentDir, "codex-home")
	}
	if home == "" {
		home = strings.TrimSpace(os.Getenv("CODEX_HOME"))
	}
	if home == "" {
		return nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create CODEX_HOME: %w", err)
	}
	a.codexHome = home
	a.emitStatus(map[string]any{"phase": "codex_home", "path": home})
	// D2 §3.2: copy the user's login state read-only into the per-agent home;
	// never modify ~/.codex.
	authPath := filepath.Join(home, "auth.json")
	if _, err := os.Stat(authPath); errors.Is(err, os.ErrNotExist) {
		if userHome, err := os.UserHomeDir(); err == nil {
			src := filepath.Join(userHome, ".codex", "auth.json")
			if data, err := os.ReadFile(src); err == nil {
				_ = adapterutilWrite0600(authPath, data)
			}
		}
	}
	// D2 §3.2: the per-agent CODEX_HOME needs the provider/model configuration
	// too, otherwise an isolated home has no route to the model. Carry the
	// user's config over read-only (never write ~/.codex) and append the
	// manager-owned platform MCP entry.
	var baseConfig []byte
	if userHome, err := os.UserHomeDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(userHome, ".codex", "config.toml")); err == nil {
			baseConfig = data
		}
	}
	managed := ""
	if a.cfg.MCP.URL != "" {
		managed = fmt.Sprintf(`
# == agent-groups runtime manager: shared platform MCP endpoint (managed) ==
[mcp_servers.platform]
url = %q
bearer_token_env_var = %q
# Auto-approve platform tools: they are the agent's only channel to the boss;
# without this Codex non-interactive sessions reject MCP calls ("user rejected
# MCP tool call"). Sandbox/approval controls for shell/file actions stay intact.
default_tools_approval_mode = "approve"
`, a.cfg.MCP.URL, tokenEnv(a.cfg.MCP.TokenEnv, a.cfg.TokenEnv))
	}
	if len(baseConfig) > 0 || managed != "" {
		var builder strings.Builder
		builder.Write(baseConfig)
		if len(baseConfig) > 0 && baseConfig[len(baseConfig)-1] != '\n' {
			builder.WriteByte('\n')
		}
		builder.WriteString(managed)
		if err := adapterutilWrite0600(filepath.Join(home, "config.toml"), []byte(builder.String())); err != nil {
			return fmt.Errorf("write CODEX_HOME/config.toml: %w", err)
		}
	}
	return nil
}

func tokenEnv(tokenEnvValue, fallback string) string {
	if tokenEnvValue != "" {
		return tokenEnvValue
	}
	if fallback != "" {
		return fallback
	}
	return "AG_AGENT_TOKEN"
}

func adapterutilWrite0600(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func (a *Adapter) codexVersion() string {
	if a.version != "" {
		return a.version
	}
	out, err := exec.Command(a.cfg.CodexBin, "--version").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	a.version = adapterutil.Truncate(line, 120)
	return a.version
}

func (a *Adapter) spawnCodex(stdin io.Reader) error {
	if _, err := exec.LookPath(a.cfg.CodexBin); err != nil {
		return fmt.Errorf("%s not found in PATH: %w", a.cfg.CodexBin, err)
	}
	args := []string{"app-server", "--disable", "multi_agent"}
	if a.cfg.MCP.URL != "" {
		// The platform MCP endpoint is a loopback HTTP service; allow sandboxed
		// network so tool discovery/transport works (D5 §8 loopback only).
		args = append(args, "-c", "sandbox_workspace_write.network_access=true")
	}
	disableMCP := true
	if a.cfg.DisableUserMCP != nil {
		disableMCP = *a.cfg.DisableUserMCP
	}
	if disableMCP && a.cfg.MCP.URL == "" {
		args = append(args, "-c", "mcp_servers={}")
	}
	args = append(args, a.cfg.CodexArgs...)

	cmd := exec.Command(a.cfg.CodexBin, args...)
	cmd.Dir = a.cfg.Cwd
	overrides := map[string]string{}
	if a.codexHome != "" {
		overrides["CODEX_HOME"] = a.codexHome
	}
	cmd.Env = adapterutil.ProcessEnv(a.cfg.Env, overrides)
	pipeIn, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe: %w", err)
	}
	pipeOut, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	pipeErr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("stderr pipe: %w", err)
	}
	// Run codex app-server in its own process group so finish/killAgentProcess
	// can signal the whole agent tree (app-server plus any shell/tool children)
	// with kill(-pid), and so orphan cleanup can find it by pgid == pid.
	adapterutil.ConfigureAgentProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start codex app-server: %w", err)
	}
	adapterutil.WriteAgentPID(a.agentDir, cmd.Process.Pid)
	a.cmd = cmd
	a.stdin = pipeIn
	a.stdout = pipeOut
	a.stderr = pipeErr

	go a.readCodexStdout()
	go a.errs.DrainStderr(pipeErr)
	go a.readHubStdin(stdin)
	childPID := cmd.Process.Pid
	go func() {
		err := cmd.Wait()
		adapterutil.RemoveAgentPID(a.agentDir, childPID)
		a.procErr = err
		close(a.procDone)
		select {
		case a.events <- procExited{err: err}:
		case <-a.done:
		}
	}()
	return nil
}

func (a *Adapter) readCodexStdout() {
	scanner := adapterutil.NewNativeScanner(a.stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			a.debugf("codex stdout non-JSON: %s", adapterutil.Truncate(line, 300))
			continue
		}
		a.debugf("<- %s", adapterutil.Truncate(line, 600))
		select {
		case a.events <- rpcReceived{msg: &msg}:
		case <-a.done:
			return
		}
	}
	if err := scanner.Err(); err != nil {
		// A child process exit closes the stdout pipe (cmd.Wait) before the
		// procExited event is dispatched; that is a process exit, not a
		// stdout reader failure.
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return
		}
		select {
		case a.events <- stdoutReadFailed{err: err}:
		case <-a.done:
		}
	}
}

func (a *Adapter) readHubStdin(stdin io.Reader) {
	commands, errs := adapterutil.StreamInputWithError(stdin)
	for in := range commands {
		select {
		case a.events <- stdinLineFromFrame(in):
		case <-a.done:
			return
		}
	}
	if err := <-errs; err != nil {
		select {
		case a.events <- stdinReadFailed{err: err}:
		case <-a.done:
		}
		return
	}
	select {
	case a.events <- stdinEOF{}:
	case <-a.done:
	}
}

// stdinLineFromFrame bridges the shared Inbound type into the local event loop.
func stdinLineFromFrame(in adapterproto.Inbound) stdinLine {
	raw, _ := json.Marshal(in)
	return stdinLine(raw)
}

// ---------------------------------------------------------------------------
// timers
// ---------------------------------------------------------------------------

func (a *Adapter) schedule(kind timerKind, token int64, d time.Duration) {
	if d <= 0 {
		d = time.Millisecond
	}
	time.AfterFunc(d, func() {
		select {
		case a.timerCh <- timerEvent{kind: kind, token: token}:
		case <-a.done:
		}
	})
}

func (a *Adapter) onTimer(t timerEvent) {
	switch t.kind {
	case timerRPC:
		call, ok := a.pending[t.token]
		if !ok {
			return
		}
		delete(a.pending, t.token)
		a.debugf("rpc timeout method=%s id=%d", call.method, t.token)
		call.cb(callResult{errCode: "RPC_TIMEOUT", errMsg: fmt.Sprintf("codex app-server request %q timed out", call.method)})
	case timerTurnLimit:
		if a.activeTurnID() == "" || t.token != a.turnSeq || a.turnTimedOut {
			return
		}
		a.turnTimedOut = true
		turnID := a.activeTurnID()
		a.emit.RetryableErrorEvent("TURN_TIMEOUT", fmt.Sprintf("turn %s exceeded the %dms adapter turn limit; interrupting", turnID, a.cfg.TurnTimeoutMs))
		a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": turnID}, interruptTimeout, func(callResult) {})
		a.schedule(timerForceEnd, 0, 5*time.Second)
	case timerForceEnd:
		turnID := a.activeTurnID()
		if turnID == "" {
			return
		}
		endData := map[string]any{"turnId": turnID, "reason": "timeout", "timedOut": true}
		a.attachTurnUsage(endData)
		a.turns.FinishTurnData(endData)
		if a.stopping {
			a.finish(0, "")
			return
		}
	case timerShutdown:
		if !a.stopping {
			return
		}
		if turnID := a.activeTurnID(); turnID != "" {
			endData := map[string]any{"turnId": turnID, "reason": "interrupted"}
			a.attachTurnUsage(endData)
			a.turns.FinishTurnData(endData)
		}
		a.finish(0, "")
	case timerCompact:
		if !a.compactPending || t.token != a.compactSeq {
			return
		}
		reqID := a.compactReqID
		a.markCompactTurnSeen(a.compactTurnID)
		a.compactPending = false
		a.compactReqID = ""
		a.compactTurnID = ""
		a.compactSeq++
		a.emit.CompactResult(reqID, false, "COMPACT_TIMEOUT",
			fmt.Sprintf("codex did not report thread/compacted within %s", compactTimeout))
	}
}

// ---------------------------------------------------------------------------
// JSON-RPC client
// ---------------------------------------------------------------------------

func (a *Adapter) writeRPC(v any) {
	if a.stdin == nil {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		a.debugf("marshal rpc frame: %v", err)
		return
	}
	data = append(data, '\n')
	a.debugf("-> %s", adapterutil.Truncate(string(data), 600))
	if _, err := a.stdin.Write(data); err != nil {
		a.debugf("write to codex stdin: %v", err)
	}
}

func (a *Adapter) request(method string, params any, timeout time.Duration, cb func(callResult)) {
	a.nextID++
	id := a.nextID
	a.pending[id] = pendingCall{method: method, cb: cb}
	raw, err := json.Marshal(params)
	if err != nil {
		delete(a.pending, id)
		cb(callResult{errCode: "BAD_REQUEST", errMsg: err.Error()})
		return
	}
	a.writeRPC(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(raw)})
	a.schedule(timerRPC, id, timeout)
}

func (a *Adapter) respondServerRequest(id json.RawMessage, result any) {
	a.writeRPC(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (a *Adapter) respondServerRequestError(id json.RawMessage, code int, message string) {
	a.writeRPC(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

// ---------------------------------------------------------------------------
// startup
// ---------------------------------------------------------------------------

func (a *Adapter) start(stdin io.Reader) {
	if err := a.spawnCodex(stdin); err != nil {
		code := "SPAWN_FAILED"
		if IsNotFound(err) {
			code = "RUNTIME_NOT_FOUND"
		}
		a.fatal(code, err.Error())
		return
	}
	a.debugf("codex app-server started pid=%d", a.cmd.Process.Pid)
	a.request("initialize", map[string]any{
		"clientInfo": map[string]any{"name": clientName, "version": adapterVersion},
	}, initTimeout, a.onInitialized)
}

// IsNotFound reports whether err is a missing-binary error.
func IsNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "not found in PATH") || errors.Is(err, os.ErrNotExist)
}

func mapRuntimeErrorCode(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "not logged in"), strings.Contains(lower, "login"),
		strings.Contains(lower, "auth"), strings.Contains(lower, "api key"), strings.Contains(lower, "unauthorized"):
		return "AUTH_REQUIRED"
	case adapterutil.IsModelUnavailableMessage(message):
		return "MODEL_UNAVAILABLE"
	default:
		return "RUNTIME_ERROR"
	}
}

func (a *Adapter) onInitialized(cr callResult) {
	if cr.failed() {
		describe := cr.describe()
		a.fatal(mapRuntimeErrorCode(describe), "codex app-server initialize failed: "+describe)
		return
	}
	if a.sessionArg != "" {
		a.resumeThread()
		return
	}
	a.startThread()
}

type threadInfo struct {
	Thread struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"thread"`
	Model         string `json:"model"`
	ModelProvider string `json:"modelProvider"`
}

func (a *Adapter) threadParams() map[string]any {
	params := map[string]any{
		"cwd":            a.cfg.Cwd,
		"sandbox":        a.cfg.Sandbox,
		"approvalPolicy": a.cfg.ApprovalPolicy,
	}
	if a.cfg.Provider != "" {
		params["modelProvider"] = a.cfg.Provider
	}
	// Stage 4 remediation B1: app-composed final instructions are injected via
	// the app-server `developerInstructions` field (codex-cli 0.134.0 schema),
	// applied for both thread/start and thread/resume.
	if prompt := strings.TrimSpace(a.cfg.SystemPrompt); prompt != "" {
		params["developerInstructions"] = prompt
	}
	return params
}

// queueLimit bounds the adapter-side follow-up queue (D2 §4 limits.followupQueueMax).
func (a *Adapter) queueLimit() int {
	if limit := a.cfg.Limits.FollowupQueueMax; limit > 0 {
		return limit
	}
	return 20
}

func (a *Adapter) startThread() {
	params := a.threadParams()
	params["model"] = a.cfg.Model
	a.request("thread/start", params, threadTimeout, func(cr callResult) {
		if cr.failed() {
			a.fatal("THREAD_START_FAILED", "codex thread/start failed: "+cr.describe())
			return
		}
		a.onThreadReady(cr.result)
	})
}

func (a *Adapter) resumeThread() {
	params := a.threadParams()
	params["threadId"] = a.sessionArg
	params["model"] = a.cfg.Model
	a.request("thread/resume", params, threadTimeout, func(cr callResult) {
		if cr.failed() {
			a.debugf("thread/resume %s failed: %s; starting a new thread", a.sessionArg, cr.describe())
			a.emitStatus(map[string]any{"status": "warning", "message": "thread/resume failed for " + a.sessionArg + "; started a new thread instead"})
			a.sessionArg = ""
			a.startThread()
			return
		}
		a.onThreadReady(cr.result)
	})
}

func (a *Adapter) onThreadReady(raw json.RawMessage) {
	var info threadInfo
	if err := json.Unmarshal(raw, &info); err != nil || info.Thread.ID == "" {
		a.fatal("THREAD_START_FAILED", "codex thread start/resume returned no thread id: "+adapterutil.Truncate(string(raw), 1500))
		return
	}
	a.threadID = info.Thread.ID
	a.model = info.Model
	if a.model == "" {
		a.model = a.cfg.Model
	}
	a.modelProvider = info.ModelProvider
	if a.cfg.Provider != "" {
		a.modelProvider = a.cfg.Provider
	}
	a.debugf("thread ready id=%s model=%s provider=%s", a.threadID, a.model, a.modelProvider)
	a.loadUsageBaseline()
	a.emit.Ready(adapterutil.ReadyFrame{
		Runtime:        Name,
		SessionID:      a.threadID,
		Model:          a.model,
		Provider:       a.modelProvider,
		RuntimeVersion: a.codexVersion(),
	})
}

// ---------------------------------------------------------------------------
// event loop / hub commands
// ---------------------------------------------------------------------------

func (a *Adapter) dispatch(ev any) {
	switch e := ev.(type) {
	case stdinLine:
		a.onHubLine([]byte(e))
	case stdinEOF:
		a.debugf("hub stdin closed")
		a.beginShutdown("stdin-eof")
	case stdinReadFailed:
		a.onStdinReadFailed(e.err)
	case stdoutReadFailed:
		a.onStdoutReadFailed(e.err)
	case rpcReceived:
		a.onCodexMessage(e.msg)
	case procExited:
		a.onProcExited()
	case timerEvent:
		a.onTimer(e)
	}
}

func (a *Adapter) beginShutdown(reason string) {
	if a.stopping {
		return
	}
	a.stopping = true
	if a.turns != nil {
		a.turns.StopDispatching()
	}
	a.debugf("shutdown requested reason=%s", reason)
	if a.turns == nil || a.turns.ActiveTurn() == nil {
		a.finish(0, "")
		return
	}
	if turnID := a.activeTurnID(); turnID != "" {
		a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": turnID}, interruptTimeout, func(callResult) {})
	}
	a.schedule(timerShutdown, 0, shutdownGrace)
}

func (a *Adapter) onHubLine(line []byte) {
	var msg adapterproto.Inbound
	if err := json.Unmarshal(line, &msg); err != nil {
		a.debugf("invalid hub JSON: %s", adapterutil.Truncate(string(line), 300))
		return
	}
	if msg.Traceparent != "" {
		a.emit.SetTraceparent(msg.Traceparent)
	}
	switch msg.Type {
	case "send":
		if a.stopping {
			a.emit.SendResult(msg.RequestID, false, "", false, "SHUTTING_DOWN", "adapter is shutting down")
			return
		}
		a.onSend(msg)
	case "cancel":
		a.turns.HandleCancel(msg)
	case "compact":
		a.handleCompact(msg)
	case "stop":
		a.debugf("hub stop command")
		a.beginShutdown("stop")
	default:
		a.debugf("unknown hub message type %q", msg.Type)
	}
}

func (a *Adapter) onSend(msg adapterproto.Inbound) {
	mode := msg.Mode
	if mode == "" {
		mode = "followup"
	}
	switch mode {
	case "followup":
		a.onFollowup(msg)
	case "steer":
		a.onSteer(msg)
	default:
		a.emit.SendResult(msg.RequestID, false, "", false, "UNSUPPORTED_MODE", "codex adapter does not support mode "+mode)
	}
}

func (a *Adapter) onFollowup(msg adapterproto.Inbound) {
	if a.threadID == "" {
		a.emit.SendResult(msg.RequestID, false, "", false, "NO_SESSION", "codex thread is not ready yet")
		return
	}
	if turn := a.turns.ActiveTurn(); turn != nil && turn.RequestID == msg.RequestID {
		return // idempotent replay of an accepted send
	}
	a.turns.HandleSend(msg, "followup")
}

func (a *Adapter) onSteer(msg adapterproto.Inbound) {
	if a.threadID == "" {
		a.emit.SendResult(msg.RequestID, false, "", false, "NO_SESSION", "codex thread is not ready yet")
		return
	}
	// Idle steer is rejected by the engine policy; never silently degraded.
	a.turns.HandleSend(msg, "steer")
}

// handleCancel interrupts the active turn asynchronously; the runtime's
// turn/completed (status=interrupted) produces the turn.end event.
func (a *Adapter) handleCancel(msg adapterproto.Inbound) {
	turnID := a.activeTurnID()
	if turnID == "" {
		a.emit.CancelResult(msg.RequestID, true, false, "", "")
		return
	}
	if expected := strings.TrimSpace(msg.ExpectedTurnID); expected != "" && turnID != expected {
		a.emit.CancelResult(msg.RequestID, true, false, "", "")
		return
	}
	a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": turnID}, interruptTimeout, func(cr callResult) {
		if cr.failed() {
			a.emit.CancelResult(msg.RequestID, false, false, "CANCEL_FAILED", "codex turn/interrupt failed: "+cr.describe())
			return
		}
		a.emit.CancelResult(msg.RequestID, true, true, "", "")
	})
}

// handleCompact triggers one Codex thread compaction and answers the hub only
// after thread/compacted confirms completion. It never fakes success: missing
// thread, an active turn, a rejected start request, or a missing completion
// notification all produce an explicit compact_result error.
func (a *Adapter) handleCompact(msg adapterproto.Inbound) {
	if a.threadID == "" {
		a.emit.CompactResult(msg.RequestID, false, "NO_SESSION", "codex thread is not ready yet")
		return
	}
	if a.turns != nil && a.turns.ActiveTurn() != nil {
		a.emit.CompactResult(msg.RequestID, false, "TURN_ACTIVE", "cannot compact while a turn is active")
		return
	}
	if a.compactPending {
		a.emit.CompactResult(msg.RequestID, false, "COMPACT_IN_PROGRESS", "a compaction is already running for this thread")
		return
	}
	a.compactPending = true
	a.compactReqID = msg.RequestID
	a.compactTurnID = ""
	a.compactSeq++
	seq := a.compactSeq
	a.request("thread/compact/start", map[string]any{"threadId": a.threadID}, compactStartTimeout, func(cr callResult) {
		if cr.failed() {
			if a.compactPending && a.compactSeq == seq {
				a.compactPending = false
				a.compactReqID = ""
				a.emit.CompactResult(msg.RequestID, false, "COMPACT_START_FAILED", "codex thread/compact/start failed: "+cr.describe())
			}
			return
		}
		// The start request was accepted; Codex finishes asynchronously with a
		// thread/compacted notification. Bound the wait so a lost notification
		// can never leave the hub hanging.
		a.schedule(timerCompact, seq, compactTimeout)
	})
}

// onThreadCompacted completes the in-flight compaction (deprecated codex
// notification, still emitted by 0.180 alongside the ContextCompaction item).
func (a *Adapter) onThreadCompacted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
	}
	_ = json.Unmarshal(params, &p)
	if p.ThreadID != "" && p.ThreadID != a.threadID {
		a.debugf("ignoring thread/compacted for foreign thread %q", p.ThreadID)
		return
	}
	a.completeCompact(p.TurnID, "thread/compacted")
}

// completeCompact resolves the in-flight compaction when the completion is
// attributable to the current request: a completion for a turn that already
// finished or timed out is ignored, as is one whose known turn id does not
// match the recorded compact turn.
func (a *Adapter) completeCompact(turnID, source string) {
	if !a.compactPending {
		a.debugf("ignoring out-of-band %s (no compaction in flight)", source)
		return
	}
	if a.compactTurnSeen(turnID) {
		a.debugf("ignoring stale %s for turn %q (already finished or timed out)", source, turnID)
		return
	}
	if a.compactTurnID != "" && turnID != "" && turnID != a.compactTurnID {
		a.debugf("ignoring %s for turn %q (pending compact turn %q)", source, turnID, a.compactTurnID)
		return
	}
	reqID := a.compactReqID
	a.markCompactTurnSeen(a.compactTurnID)
	a.markCompactTurnSeen(turnID)
	a.compactPending = false
	a.compactReqID = ""
	a.compactTurnID = ""
	a.compactSeq++
	a.emit.CompactResult(reqID, true, "", "")
}

func (a *Adapter) compactTurnSeen(turnID string) bool {
	if turnID == "" || a.compactSeenTurns == nil {
		return false
	}
	_, ok := a.compactSeenTurns[turnID]
	return ok
}

func (a *Adapter) markCompactTurnSeen(turnID string) {
	if turnID == "" {
		return
	}
	if a.compactSeenTurns == nil {
		a.compactSeenTurns = map[string]struct{}{}
	}
	if len(a.compactSeenTurns) >= 32 {
		// Timeouts are rare; bound the set rather than grow forever.
		a.compactSeenTurns = map[string]struct{}{}
	}
	a.compactSeenTurns[turnID] = struct{}{}
}

// ---------------------------------------------------------------------------
// turns
// ---------------------------------------------------------------------------

// beginTurn is the adapter-side half of TurnEngine's deferred turn start: it
// resets per-turn bookkeeping and sends turn/start; the engine records the
// active turn after this returns true and the RPC callback acknowledges it.
func (a *Adapter) beginTurn(cmd adapterproto.Inbound) bool {
	a.turnSeq++
	a.turnTimedOut = false
	a.turnUsage = tokenCounts{}
	a.usageSeen = false
	params := map[string]any{
		"threadId": a.threadID,
		"input":    []any{map[string]any{"type": "text", "text": cmd.Text, "text_elements": []any{}}},
	}
	if a.cfg.Effort != "" {
		params["effort"] = a.cfg.Effort
	}
	requestID := cmd.RequestID
	a.request("turn/start", params, turnStartTimeout, func(cr callResult) {
		if cr.failed() {
			a.turns.FailTurnStart(requestID, "TURN_START_FAILED", "codex turn/start failed: "+cr.describe())
			if a.stopping {
				a.finish(0, "")
			}
			return
		}
		turn := a.turns.ActiveTurn()
		if turn == nil || turn.RequestID != requestID {
			a.debugf("ignoring stale turn/start response for %s", requestID)
			return
		}
		var res struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(cr.result, &res)
		if res.Turn.ID != "" {
			turn.TurnID = res.Turn.ID
		}
		if a.cfg.TurnTimeoutMs > 0 {
			a.schedule(timerTurnLimit, a.turnSeq, time.Duration(a.cfg.TurnTimeoutMs)*time.Millisecond)
		}
		a.turns.AckTurnStart(requestID)
	})
	return true
}

// injectSteer sends turn/steer for the active vendor turn. The acknowledgment
// is asynchronous (TurnEngine SteerDeferred), so the RPC callback emits the
// send_result once the vendor responds.
func (a *Adapter) injectSteer(turn *adapterutil.Turn, msg adapterproto.Inbound) adapterutil.SteerResult {
	if a.threadID == "" {
		a.emit.SendResult(msg.RequestID, false, "", false, "NO_SESSION", "codex thread is not ready yet")
		return adapterutil.SteerRejected
	}
	if turn == nil || turn.TurnID == "" {
		// Codex can only inject into an active turn; never silently degrade.
		a.emit.SendResult(msg.RequestID, false, "", false, "UNSUPPORTED_MODE",
			"turn/steer requires an active turn; send mode=followup to start one")
		return adapterutil.SteerRejected
	}
	params := map[string]any{
		"threadId":       a.threadID,
		"expectedTurnId": turn.TurnID,
		"input":          []any{map[string]any{"type": "text", "text": msg.Text, "text_elements": []any{}}},
	}
	a.request("turn/steer", params, steerTimeout, func(cr callResult) {
		if cr.failed() {
			a.emit.SendResult(msg.RequestID, false, "", false, "STEER_REJECTED", "codex turn/steer rejected: "+cr.describe())
			return
		}
		a.emit.SendResult(msg.RequestID, true, "steer", false, "", "")
	})
	return adapterutil.SteerDeferred
}

func (a *Adapter) abandonActiveTurn(turn *adapterutil.Turn) {
	if a.stopping || turn == nil || turn.TurnID == "" {
		return
	}
	a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": turn.TurnID}, interruptTimeout, func(callResult) {})
}

// turnFinished resets per-turn Codex bookkeeping once TurnEngine clears the
// active turn.
func (a *Adapter) turnFinished(turn *adapterutil.Turn) {
	a.turnTimedOut = false
	a.turnUsage = tokenCounts{}
	a.usageSeen = false
}

// activeTurnID returns the vendor turn id of the active turn, or "" when idle
// or while turn/start has not been acknowledged yet.
func (a *Adapter) activeTurnID() string {
	if a.turns == nil {
		return ""
	}
	if turn := a.turns.ActiveTurn(); turn != nil {
		return turn.TurnID
	}
	return ""
}

func (a *Adapter) onTurnStarted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(params, &p)
	turn := a.turns.ActiveTurn()
	if turn == nil {
		// A manual compaction may run as its own synthetic turn. Remember its
		// turn id so a late completion from a previous compaction cannot be
		// mistaken for the in-flight one.
		if p.Turn.ID != "" && a.compactPending && a.compactTurnID == "" &&
			(p.ThreadID == "" || p.ThreadID == a.threadID) && !a.compactTurnSeen(p.Turn.ID) {
			a.compactTurnID = p.Turn.ID
			a.debugf("recording compact turn id=%s", p.Turn.ID)
			return
		}
		a.debugf("ignoring turn/started for inactive turn %s", p.Turn.ID)
		return
	}
	if p.Turn.ID != "" {
		turn.TurnID = p.Turn.ID
	}
	if a.cfg.TurnTimeoutMs > 0 {
		a.schedule(timerTurnLimit, a.turnSeq, time.Duration(a.cfg.TurnTimeoutMs)*time.Millisecond)
	}
	a.emit.Event("turn.start", map[string]any{"turnId": p.Turn.ID, "threadId": p.ThreadID})
}

func (a *Adapter) onTurnCompleted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			DurationMs *int64 `json:"durationMs"`
			Error      *struct {
				Message        string          `json:"message"`
				CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		a.debugf("bad turn/completed params: %v", err)
		return
	}
	// Ignore a completion for a turn this adapter no longer tracks: timerForceEnd
	// already emitted the terminal turn.end for a hung timed-out turn, so a
	// late turn/completed from codex must not produce a duplicate terminal event.
	activeTurn := a.activeTurnID()
	if activeTurn == "" || (p.Turn.ID != "" && p.Turn.ID != activeTurn) {
		a.debugf("ignoring turn/completed for inactive turn %s (active=%s)", p.Turn.ID, activeTurn)
		return
	}
	status := p.Turn.Status
	if status == "" {
		status = "completed"
	}
	data := map[string]any{"turnId": p.Turn.ID, "threadId": p.ThreadID, "reason": status}
	if p.Turn.DurationMs != nil {
		data["durationMs"] = *p.Turn.DurationMs
	}
	if p.Turn.Error != nil {
		data["errorMessage"] = adapterutil.Truncate(p.Turn.Error.Message, 1500)
		data["errorCode"] = rpcErrorCode(p.Turn.Error.CodexErrorInfo)
	}
	if a.turnTimedOut {
		// The adapter's own turn timer interrupted this turn. Codex answers
		// turn/interrupt with status=interrupted; carry an explicit marker so
		// the supervisor keeps counting consecutive timeout turns instead of
		// resetting the streak on the literal reason (RT-14).
		data["timedOut"] = true
	}
	a.attachTurnUsage(data)
	a.turns.FinishTurnData(data)
	if a.stopping {
		a.finish(0, "")
		return
	}
}

func rpcErrorCode(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		for key := range obj {
			return key
		}
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	return ""
}

// ---------------------------------------------------------------------------
// token usage (thread/tokenUsage/updated)
// ---------------------------------------------------------------------------

// tokenCounts is the per-turn/thread-cumulative token counter shape shared
// with the other runtimes (tokens only; cost is never tracked).
type tokenCounts struct {
	Input      int64
	Output     int64
	Reasoning  int64
	CacheRead  int64
	CacheWrite int64
}

func (t *tokenCounts) add(other tokenCounts) {
	t.Input += other.Input
	t.Output += other.Output
	t.Reasoning += other.Reasoning
	t.CacheRead += other.CacheRead
	t.CacheWrite += other.CacheWrite
}

func (t tokenCounts) isZero() bool {
	return t.Input == 0 && t.Output == 0 && t.Reasoning == 0 && t.CacheRead == 0 && t.CacheWrite == 0
}

// asMap renders the shared usage shape (cache nested), matching OpenCode.
func (t tokenCounts) asMap() map[string]any {
	return map[string]any{
		"input":     t.Input,
		"output":    t.Output,
		"reasoning": t.Reasoning,
		"cache": map[string]any{
			"read":  t.CacheRead,
			"write": t.CacheWrite,
		},
	}
}

// deltaTokenCounts subtracts previous thread-cumulative counters from the
// current ones. A counter that goes backwards (thread reset/rollback) uses the
// current value as the delta, matching the OpenCode adapter.
func deltaTokenCounts(prev, cur tokenCounts) tokenCounts {
	sub := func(c, p int64) int64 {
		if c >= p {
			return c - p
		}
		return c
	}
	return tokenCounts{
		Input:      sub(cur.Input, prev.Input),
		Output:     sub(cur.Output, prev.Output),
		Reasoning:  sub(cur.Reasoning, prev.Reasoning),
		CacheRead:  sub(cur.CacheRead, prev.CacheRead),
		CacheWrite: sub(cur.CacheWrite, prev.CacheWrite),
	}
}

// codexTokenUsageBreakdown is the app-server TokenUsageBreakdown shape carried
// by `thread/tokenUsage/updated` (params.tokenUsage.total / .last).
type codexTokenUsageBreakdown struct {
	TotalTokens           int64 `json:"totalTokens"`
	InputTokens           int64 `json:"inputTokens"`
	CachedInputTokens     int64 `json:"cachedInputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
}

// counts maps a Codex breakdown into the shared shape. Codex/OpenAI
// inputTokens INCLUDES cachedInputTokens, while the shared shape (OpenCode /
// Anthropic) reports input exclusive of cache.read, so cached tokens are
// subtracted from input. Codex reports no cache-write counter.
func (b codexTokenUsageBreakdown) counts() tokenCounts {
	clamp := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	input := clamp(b.InputTokens) - clamp(b.CachedInputTokens)
	if input < 0 {
		input = 0
	}
	return tokenCounts{
		Input:      input,
		Output:     clamp(b.OutputTokens),
		Reasoning:  clamp(b.ReasoningOutputTokens),
		CacheRead:  clamp(b.CachedInputTokens),
		CacheWrite: 0,
	}
}

const codexUsageBaselineFile = "codex-usage.json"

type persistedCodexUsage struct {
	ThreadID   string `json:"threadId"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	Reasoning  int64  `json:"reasoning"`
	CacheRead  int64  `json:"cacheRead"`
	CacheWrite int64  `json:"cacheWrite"`
}

func (a *Adapter) usageBaselinePath() string {
	if a.agentDir == "" {
		return ""
	}
	return filepath.Join(a.agentDir, codexUsageBaselineFile)
}

// loadUsageBaseline restores the persisted cumulative baseline only when it
// belongs to the current thread; a fresh thread starts from zero.
func (a *Adapter) loadUsageBaseline() {
	a.usageBaseline = tokenCounts{}
	a.usageBaselineThread = a.threadID
	path := a.usageBaselinePath()
	if path == "" || a.threadID == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var p persistedCodexUsage
	if err := json.Unmarshal(data, &p); err != nil || p.ThreadID != a.threadID {
		return
	}
	a.usageBaseline = tokenCounts{
		Input: p.Input, Output: p.Output, Reasoning: p.Reasoning,
		CacheRead: p.CacheRead, CacheWrite: p.CacheWrite,
	}
}

// persistUsageBaseline atomically records the latest thread-cumulative
// counters (0600) so a resumed thread after an adapter restart keeps counting
// from this baseline instead of re-counting old turns.
func (a *Adapter) persistUsageBaseline() {
	path := a.usageBaselinePath()
	if path == "" || a.threadID == "" {
		return
	}
	data, err := json.Marshal(persistedCodexUsage{
		ThreadID: a.threadID,
		Input:    a.usageBaseline.Input, Output: a.usageBaseline.Output,
		Reasoning: a.usageBaseline.Reasoning,
		CacheRead: a.usageBaseline.CacheRead, CacheWrite: a.usageBaseline.CacheWrite,
	})
	if err != nil {
		return
	}
	if err := writeCodexFileAtomic(path, data, 0o600); err != nil {
		a.debugf("persist usage baseline failed: %v", err)
	}
}

func writeCodexFileAtomic(path string, data []byte, mode os.FileMode) error {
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

// onTokenUsageUpdated consumes Codex app-server's
// `thread/tokenUsage/updated` notification:
//
//	{"threadId","turnId","tokenUsage":{"total":{TokenUsageBreakdown},
//	 "last":{TokenUsageBreakdown},"modelContextWindow":N}}
//
// `total` is thread-cumulative across turns, so each turn's usage is the delta
// against the previous baseline (persisted per thread). `last` is not used
// because it reflects only the most recent model call. A notification whose
// turnId is not the active turn still advances the baseline but is not
// credited, so late events from a cancelled/completed turn cannot land on the
// next turn or be re-counted later.
func (a *Adapter) onTokenUsageUpdated(params json.RawMessage) {
	var p struct {
		ThreadID   string `json:"threadId"`
		TurnID     string `json:"turnId"`
		TokenUsage *struct {
			Total *codexTokenUsageBreakdown `json:"total"`
			Last  *codexTokenUsageBreakdown `json:"last"`
		} `json:"tokenUsage"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		a.debugf("bad thread/tokenUsage/updated params: %v", err)
		return
	}
	if p.TokenUsage == nil || p.TokenUsage.Total == nil {
		return
	}
	if p.ThreadID != "" && a.threadID != "" && p.ThreadID != a.threadID {
		return
	}
	if a.usageBaselineThread != a.threadID {
		a.usageBaseline = tokenCounts{}
		a.usageBaselineThread = a.threadID
	}
	cur := p.TokenUsage.Total.counts()
	delta := deltaTokenCounts(a.usageBaseline, cur)
	a.usageBaseline = cur
	a.persistUsageBaseline()
	activeTurn := a.activeTurnID()
	if delta.isZero() || activeTurn == "" {
		return
	}
	if p.TurnID != "" && p.TurnID != activeTurn {
		return
	}
	a.turnUsage.add(delta)
	a.usageSeen = true
}

// attachTurnUsage adds this turn's accumulated usage map to a turn.end
// payload when any non-zero usage was credited.
func (a *Adapter) attachTurnUsage(data map[string]any) {
	if !a.usageSeen {
		return
	}
	data["usage"] = a.turnUsage.asMap()
}

// ---------------------------------------------------------------------------
// codex notifications / server requests
// ---------------------------------------------------------------------------

func (a *Adapter) onCodexMessage(msg *rpcMessage) {
	if msg.Method == "" {
		if !rawIDPresent(msg.ID) {
			return
		}
		id, ok := rawIDInt64(msg.ID)
		if !ok {
			return
		}
		call, found := a.pending[id]
		if !found {
			return
		}
		delete(a.pending, id)
		if msg.Error != nil {
			call.cb(callResult{rpcErr: msg.Error})
			return
		}
		call.cb(callResult{result: msg.Result})
		return
	}
	if rawIDPresent(msg.ID) {
		a.onServerRequest(msg)
		return
	}
	a.onNotification(msg)
}

func (a *Adapter) onNotification(msg *rpcMessage) {
	switch msg.Method {
	case "turn/started":
		a.onTurnStarted(msg.Params)
	case "turn/completed":
		a.onTurnCompleted(msg.Params)
	case "thread/compacted":
		a.onThreadCompacted(msg.Params)
	case "thread/tokenUsage/updated":
		a.onTokenUsageUpdated(msg.Params)
	case "item/agentMessage/delta":
		if a.extraEvents() {
			var p struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
				Delta    string `json:"delta"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if a.turns != nil {
				a.turns.MarkTextSeen()
			}
			a.emit.Event("text.delta", map[string]any{"text": p.Delta, "turnId": p.TurnID, "threadId": p.ThreadID})
		}
	case "item/completed":
		a.onItemCompleted(msg.Params)
	case "item/started":
		a.onItemStarted(msg.Params)
	case "thread/status/changed":
		var p struct {
			ThreadID string `json:"threadId"`
			Status   struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		a.emitStatus(map[string]any{"status": p.Status.Type, "threadId": p.ThreadID})
	case "error":
		var p struct {
			ThreadID  string `json:"threadId"`
			TurnID    string `json:"turnId"`
			WillRetry bool   `json:"willRetry"`
			Error     struct {
				Message        string          `json:"message"`
				CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		code := rpcErrorCode(p.Error.CodexErrorInfo)
		if code == "" {
			code = "RUNTIME_ERROR"
		}
		code, _ = adapterutil.NormalizeError(code, p.Error.Message, false)
		// A rate limit must always surface as a terminal error so the platform
		// does not auto-retry it (and the agent_retry progress signal cannot
		// swallow it), even when Codex app-server sets willRetry:true.
		if p.WillRetry && code != adapterutil.CodeRateLimited {
			// Codex app-server retries transient stream failures itself within
			// the active turn (willRetry:true). Emitting an `error` event here
			// would make the supervisor classify it as a terminal error and pin
			// the Hub agent in `error`, where the retried turn's later
			// running/idle transitions are rejected. Emit a non-terminal retry
			// progress signal (same shape as Pi's agent_retry) that keeps the
			// diagnostic code/message instead.
			a.emitStatus(map[string]any{
				"phase": "agent_retry", "code": code,
				"message":  adapterutil.Truncate(p.Error.Message, 2000),
				"threadId": p.ThreadID, "turnId": p.TurnID, "willRetry": true,
			})
			return
		}
		a.emit.Event("error", map[string]any{
			"code": code, "message": adapterutil.Truncate(p.Error.Message, 2000),
			"threadId": p.ThreadID, "turnId": p.TurnID, "willRetry": false,
		})
	case "warning", "configWarning":
		var p struct {
			Message string `json:"message"`
			Summary string `json:"summary"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		text := p.Message
		if text == "" {
			text = p.Summary
		}
		a.emitStatus(map[string]any{"level": "warning", "message": adapterutil.Truncate(text, 1000)})
	}
}

func (a *Adapter) onItemCompleted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Server   string `json:"server"`
			Tool     string `json:"tool"`
			Status   string `json:"status"`
			Duration *int64 `json:"durationMs"`
		} `json:"item"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	item := p.Item
	switch item.Type {
	case "contextCompaction":
		if p.ThreadID != "" && p.ThreadID != a.threadID {
			a.debugf("ignoring contextCompaction for foreign thread %q", p.ThreadID)
			return
		}
		a.completeCompact(p.TurnID, "item/completed contextCompaction")
	case "agentMessage":
		if a.turns != nil {
			a.turns.MarkTextSeen()
		}
		data := map[string]any{"text": item.Text, "itemId": item.ID, "turnId": p.TurnID, "threadId": p.ThreadID}
		if item.Phase != "" {
			data["phase"] = item.Phase
		}
		a.emit.Event("text", data)
	case "mcpToolCall":
		if !a.extraEvents() {
			return
		}
		data := map[string]any{
			"phase": "completed", "kind": item.Type, "itemId": item.ID,
			"turnId": p.TurnID, "threadId": p.ThreadID,
			"server": item.Server, "tool": item.Tool, "status": item.Status,
		}
		if item.Duration != nil {
			data["durationMs"] = *item.Duration
		}
		a.emit.Event("tool", data)
	}
}

// onItemStarted records the turn id of an in-flight compaction when codex
// announces the ContextCompaction item before completing it.
func (a *Adapter) onItemStarted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			Type string `json:"type"`
		} `json:"item"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	if p.Item.Type != "contextCompaction" {
		return
	}
	if p.ThreadID != "" && p.ThreadID != a.threadID {
		return
	}
	if p.TurnID != "" && a.compactPending && a.compactTurnID == "" && !a.compactTurnSeen(p.TurnID) {
		a.compactTurnID = p.TurnID
		a.debugf("recording compact turn id=%s (contextCompaction item started)", p.TurnID)
	}
}

func (a *Adapter) onServerRequest(msg *rpcMessage) {
	// D2 v0.2 has no hub→adapter approval channel: answer fail-closed so the
	// runtime never hangs on an approval prompt (approvals are room cards).
	accept := a.cfg.ApprovalMode == "accept"
	a.debugf("server request method=%s approvalMode=%s", msg.Method, a.cfg.ApprovalMode)
	switch msg.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		decision := "decline"
		if accept {
			decision = "accept"
		}
		a.respondServerRequest(msg.ID, map[string]any{"decision": decision})
	case "applyPatchApproval", "execCommandApproval":
		decision := "denied"
		if accept {
			decision = "approved"
		}
		a.respondServerRequest(msg.ID, map[string]any{"decision": decision})
	case "item/permissions/requestApproval":
		a.respondServerRequest(msg.ID, map[string]any{"permissions": map[string]any{}})
	case "item/tool/requestUserInput":
		a.respondServerRequest(msg.ID, map[string]any{"answers": map[string]any{}})
	case "mcpServer/elicitation/request":
		a.respondServerRequest(msg.ID, map[string]any{"action": "decline"})
	default:
		a.debugf("unsupported server request method=%s params=%s", msg.Method, adapterutil.Truncate(string(msg.Params), 400))
		a.respondServerRequestError(msg.ID, -32601, "adapter does not support server request "+msg.Method)
	}
}

// onStdoutReadFailed reports a bounded-stdout reader failure to the adapter
// loop as a fatal runtime error instead of leaving the agent silently stuck.
func (a *Adapter) onStdoutReadFailed(err error) {
	if a.stopping || a.finished {
		return
	}
	msg := adapterutil.Truncate(adapterutil.LineReadError("codex stdout", adapterproto.MaxNativeLineBytes, err).Error(), 3000)
	if turnID := a.activeTurnID(); turnID != "" {
		endData := map[string]any{"turnId": turnID, "reason": "error", "errorMessage": msg}
		a.attachTurnUsage(endData)
		if a.turns != nil {
			a.turns.StopDispatching()
			a.turns.FinishTurnData(endData)
		}
	}
	a.emit.ErrorEvent("RUNTIME_READ_FAILED", msg)
	a.fatal("RUNTIME_READ_FAILED", msg)
}

// onStdinReadFailed reports a hub-stdin reader failure as a fatal runtime error
// so the supervisor can restart the driver and fail pending requests.
func (a *Adapter) onStdinReadFailed(err error) {
	if a.stopping || a.finished {
		return
	}
	msg := adapterutil.Truncate(adapterutil.LineReadError("hub stdin", adapterproto.MaxLineBytes, err).Error(), 3000)
	a.emit.ErrorEvent("RUNTIME_READ_FAILED", msg)
	a.fatal("RUNTIME_READ_FAILED", msg)
}

func (a *Adapter) onProcExited() {
	a.exited = true
	if a.stopping {
		a.finish(0, "")
		return
	}
	msg := "codex app-server exited unexpectedly"
	if a.procErr != nil {
		msg += ": " + a.procErr.Error()
	}
	if tail := a.errs.Tail(); tail != "" {
		msg += "; stderr tail: " + tail
	}
	msg = adapterutil.Truncate(msg, 3000)
	if turnID := a.activeTurnID(); turnID != "" {
		endData := map[string]any{"turnId": turnID, "reason": "error", "errorMessage": msg}
		a.attachTurnUsage(endData)
		if a.turns != nil {
			a.turns.StopDispatching()
			a.turns.FinishTurnData(endData)
		}
	}
	a.emit.ErrorEvent("RUNTIME_EXITED", msg)
	a.fatal("RUNTIME_EXITED", msg)
}

func (a *Adapter) emitStatus(data map[string]any) { a.emit.Event("status", data) }

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

func rawIDPresent(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

func rawIDInt64(raw json.RawMessage) (int64, bool) {
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	v, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return v, true
}
