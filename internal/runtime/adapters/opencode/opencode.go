// Package opencode is the OpenCode runtime adapter (Stage 5, the fifth formal
// runtime). It drives OpenCode v2 (`opencode run --format json`) over the
// normalized stdio JSONL driver contract (D2 §1.2), like the other in-process
// drivers (codex / claude / pi).
//
// OpenCode's non-interactive `run` command is one-shot: one `opencode run`
// process executes one turn and exits. Continuity is carried by the OpenCode
// session id (`ses_...`, passed back with `--session`); the adapter keeps the
// same session id across restarts and reports it in the `ready` frame so the
// hub can resume it after stop/start or idle sleep/wake. A fresh agent has no
// session id yet: OpenCode v2.0.32 rejects an explicit --session id that does
// not exist with a bogus "Free usage limit reached" on free models, so the
// first turn runs without --session and the id is learned from the JSONL
// output (published via a follow-up ready frame before turn.end).
//
// Isolation: every agent gets a private OpenCode home under
// <agentDir>/opencode-home (HOME + XDG_CONFIG/HOME/data/state/cache) and an
// explicit OPENCODE_CONFIG file under <agentDir>/opencode/opencode.json.
// Project-level opencode.json files are disabled (OPENCODE_DISABLE_PROJECT_CONFIG)
// so a repository config can neither override the platform MCP mount nor
// change permissions/model. The user's global ~/.config/opencode and
// ~/.local/share/opencode/auth.json are never read or touched (free models
// need no credentials; paid providers are supplied via process env). The
// platform MCP token stays in the child process environment: the config only
// contains the `{env:AG_AGENT_TOKEN}` indirection, never the secret value.
//
// Prompt injection: the app-composed final instruction text (AgentSpec.SystemPrompt)
// is written to <agentDir>/opencode/instructions.md (0600) and referenced from
// the config's `instructions` list; OpenCode loads it on every turn (verified
// against opencode v2.0.32: a unique marker in SystemPrompt is recalled by the
// model). Skills are folded into that text by the app, like the other runtimes.
//
// MCP: the platform endpoint is mounted as a remote MCP server named
// "platform" with `protocol: "legacy"` (the hub speaks MCP 2025-06-18; v2
// probes the newer 2026-07-28 revision first) and `codemode: false` so the
// tools stay on the provider's native tool list (`platform_room_say`, ...).
// Turns run with `--auto`: in non-interactive `run` mode that is what makes
// the platform MCP tools callable (verified with a real MCP endpoint).
package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	defaultTurnTimeout = 170 * time.Second
	maxTurnTimeout     = 175 * time.Second

	maxQueuedSends = 8

	// maxLineBytes bounds one JSONL stdout line (tool output can be large).
	maxLineBytes = 32 << 20

	// shutdownGrace is how long a stop waits for `opencode run` after SIGTERM
	// before killing its process group.
	shutdownGrace = 1500 * time.Millisecond
	killGrace     = 1200 * time.Millisecond
	versionGrace  = 5 * time.Second
)

// Config is the adapter config document: the D2 §4 base fields plus OpenCode
// specific optional extensions.
type Config struct {
	adapterproto.Config
	OpencodeBin   string   `json:"opencodeBin,omitempty"`
	OpencodeArgs  []string `json:"opencodeArgs,omitempty"`
	TurnTimeoutMs int      `json:"turnTimeoutMs,omitempty"`
	Debug         *bool    `json:"debug,omitempty"`
}

// modelRef is the resolved `provider/model` passed to `--model`.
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

// turnState is one in-flight `opencode run` turn.
type turnState struct {
	requestID string
	startedAt time.Time
	timer     *time.Timer

	cancelRequested bool
	timedOut        bool

	errCode      string
	errMessage   string
	errRetryable bool
}

type queuedSend struct {
	cmd       adapterproto.Inbound
	appliedAs string
	degraded  bool
}

type childExit struct {
	gen    int
	err    error
	stderr string
}

// tailBuffer keeps the last max bytes written to it (runtime stderr).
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
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

func (t *tailBuffer) Reset() {
	t.mu.Lock()
	t.buf = nil
	t.mu.Unlock()
}

// Adapter is one OpenCode adapter instance.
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

	model                 modelRef
	sessionID             string
	resumed               bool
	lastAdvertisedSession string
	runtimeVersion        string

	ready bool

	cmds      chan adapterproto.Inbound
	events    chan []byte
	childExit chan childExit
	timeouts  chan struct{}
	closed    chan struct{}
	closeOnce sync.Once

	turn       *turnState
	queue      []queuedSend
	seq        int
	cmd        *exec.Cmd
	stderrTail *tailBuffer

	finished bool
	exitCode int
	fatalMsg string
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
	// A fresh agent has no session yet. OpenCode v2.0.32 rejects an explicit
	// --session id that does not exist yet with "Free usage limit reached" on
	// free models, so the first turn creates the session implicitly and the id
	// is learned from the JSONL output (see advertiseSession). Resuming an
	// existing session works with --session.
	sessionID := strings.TrimSpace(cfg.SessionID)
	resumed := sessionID != ""
	if cfg.TurnTimeoutMs <= 0 {
		cfg.TurnTimeoutMs = cfg.Limits.TurnIdleTimeoutMs
	}
	timeout := defaultTurnTimeout
	if cfg.TurnTimeoutMs > 0 {
		timeout = time.Duration(cfg.TurnTimeoutMs) * time.Millisecond
		if timeout > maxTurnTimeout {
			timeout = maxTurnTimeout
		}
	}
	a := &Adapter{
		cfg:         cfg,
		model:       model,
		sessionID:   sessionID,
		resumed:     resumed,
		turnTimeout: timeout,
		cmds:        make(chan adapterproto.Inbound, 32),
		events:      make(chan []byte, 4096),
		childExit:   make(chan childExit, 4),
		timeouts:    make(chan struct{}, 1),
		closed:      make(chan struct{}),
		stderrTail:  &tailBuffer{max: 16 << 10},
	}
	a.debug = (cfg.Debug != nil && *cfg.Debug) || os.Getenv("OPENCODE_ADAPTER_DEBUG") == "1"
	return a, nil
}

func (a *Adapter) exitErr() error {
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
	if a.errWriter != nil {
		fmt.Fprintf(a.errWriter, "[opencode-adapter] "+format+"\n", args...)
		return
	}
	fmt.Fprintf(os.Stderr, "[opencode-adapter] "+format+"\n", args...)
}

// Run executes the adapter until the runtime stops.
func (a *Adapter) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	a.emit = adapterutil.NewEmitter(stdout)
	a.errWriter = stderr
	defer func() {
		if r := recover(); r != nil {
			// Contain a driver panic inside the hub process: kill the vendor
			// process group and report the failure so the supervisor restarts
			// the driver and resumes the session.
			a.killChildNow()
			err = fmt.Errorf("opencode driver panic: %v", r)
		}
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
	a.lastAdvertisedSession = a.sessionID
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
	ctx, cancel := context.WithTimeout(context.Background(), versionGrace)
	defer cancel()
	out, err := exec.CommandContext(ctx, a.bin, "--version").Output()
	if err != nil {
		a.logf("opencode --version failed: %v", err)
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	return adapterutil.Truncate(line, 120)
}

// runArgs builds the per-turn `opencode run` argv. Caller-provided extra args
// come first; the flags the adapter depends on (JSONL format, standalone
// private server, --auto, the resolved model and the session) come last so they
// cannot be silently overridden.
func (a *Adapter) runArgs() []string {
	args := []string{"run"}
	args = append(args, a.cfg.RuntimeArgs...)
	args = append(args, a.cfg.OpencodeArgs...)
	args = append(args,
		"--standalone",
		"--format", "json",
		"--auto",
		"--model", a.model.Full,
	)
	// Only pass --session when we have an id that already exists (learned from
	// the previous turn or restored from the persisted agent record). OpenCode
	// v2.0.32 reports a bogus "Free usage limit reached" for `--session <new>`
	// on free models; the first turn creates the session implicitly instead.
	if a.sessionID != "" {
		args = append(args, "--session", a.sessionID)
	}
	return args
}

// ---------------------------------------------------------------------------
// hub input → turns
// ---------------------------------------------------------------------------

func (a *Adapter) readStdin(r io.Reader) {
	commands := adapterutil.StreamInput(r)
	for in := range commands {
		select {
		case a.cmds <- in:
		case <-a.closed:
			return
		}
	}
	select {
	case a.cmds <- adapterproto.Inbound{Type: "__eof"}:
	case <-a.closed:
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
		case line := <-a.events:
			a.handleEventLine(line)
		case ev := <-a.childExit:
			a.onChildExit(ev)
		case <-a.timeouts:
			a.onTurnTimeout()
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
	// OpenCode `run` is one-shot: a steer cannot be injected into the running
	// turn. It is queued as the next followup turn and the degradation is
	// reported explicitly (D2 §1.3: steer may degrade, never silently).
	applied := "followup"
	degraded := mode == "steer"
	if a.turn != nil || len(a.queue) > 0 {
		if len(a.queue) >= a.queueLimit() {
			a.emit.SendResult(in.RequestID, false, "", false, "QUEUE_FULL", "too many queued sends; wait for the current turn to finish")
			return
		}
		a.queue = append(a.queue, queuedSend{cmd: in, appliedAs: applied, degraded: degraded})
		a.emit.SendResult(in.RequestID, true, applied, degraded, "", "")
		return
	}
	a.startTurn(in, applied, degraded, false)
}

func (a *Adapter) handleCancel(in adapterproto.Inbound) {
	if a.turn == nil {
		a.emit.CancelResult(in.RequestID, true, false, "", "")
		return
	}
	a.emit.CancelResult(in.RequestID, true, true, "", "")
	if a.turn.cancelRequested {
		return
	}
	a.turn.cancelRequested = true
	if a.turn.timer != nil {
		a.turn.timer.Stop()
	}
	// Killing the process group is the only interrupt the one-shot CLI offers;
	// the session (and the previous completed turns) remains resumable.
	a.signalChild(a.cmd, syscall.SIGKILL)
}

func (a *Adapter) onTurnTimeout() {
	if a.turn == nil || a.turn.timedOut || a.turn.cancelRequested {
		return
	}
	a.turn.timedOut = true
	if a.turn.timer != nil {
		a.turn.timer.Stop()
	}
	a.signalChild(a.cmd, syscall.SIGKILL)
}

func (a *Adapter) startTurn(in adapterproto.Inbound, appliedAs string, degraded, alreadyReported bool) {
	requestID := in.RequestID
	cmd := exec.Command(a.bin, a.runArgs()...)
	cmd.Dir = a.cwd
	cmd.Env = a.childEnv()
	cmd.Stdin = strings.NewReader(in.Text)
	cmd.Stderr = a.stderrTail
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, pipeErr := cmd.StdoutPipe()
	if pipeErr == nil {
		pipeErr = cmd.Start()
	}
	if pipeErr != nil {
		message := a.sanitize("start opencode: " + pipeErr.Error())
		if alreadyReported {
			// The hub already got send_result ok while this send was queued.
			a.emit.Event("turn.start", map[string]any{"requestId": requestID})
			a.emit.Event("error", map[string]any{"code": "SPAWN_FAILED", "message": adapterutil.Truncate(message, 2000)})
			a.emit.Event("turn.end", map[string]any{"reason": "error", "requestId": requestID})
		} else {
			a.emit.SendResult(requestID, false, "", false, "SPAWN_FAILED", message)
		}
		a.dispatchNextQueued()
		return
	}
	a.seq++
	gen := a.seq
	a.cmd = cmd
	a.stderrTail.Reset()
	adapterutil.WriteAgentPID(a.agentDir, cmd.Process.Pid)

	turn := &turnState{requestID: requestID, startedAt: time.Now()}
	a.turn = turn
	if a.turnTimeout > 0 {
		turn.timer = time.AfterFunc(a.turnTimeout, func() {
			select {
			case a.timeouts <- struct{}{}:
			default:
			}
		})
	}
	go a.readChild(gen, cmd, stdout)
	if !alreadyReported {
		a.emit.SendResult(requestID, true, appliedAs, degraded, "", "")
	}
	a.emit.Event("turn.start", map[string]any{"requestId": requestID})
	a.logf("turn started requestId=%s pid=%d model=%s session=%s", requestID, cmd.Process.Pid, a.model.Full, a.sessionID)
}

func (a *Adapter) dispatchNextQueued() {
	for a.turn == nil && len(a.queue) > 0 && !a.finished {
		next := a.queue[0]
		a.queue = a.queue[1:]
		a.startTurn(next.cmd, next.appliedAs, next.degraded, true)
	}
}

// ---------------------------------------------------------------------------
// child stdout (JSONL) → normalized events
// ---------------------------------------------------------------------------

func (a *Adapter) readChild(gen int, cmd *exec.Cmd, stdout io.ReadCloser) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
readLoop:
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		select {
		case a.events <- line:
		case <-a.closed:
			break readLoop
		}
	}
	scanErr := scanner.Err()
	err := cmd.Wait()
	adapterutil.RemoveAgentPID(a.agentDir, cmd.Process.Pid)
	if scanErr != nil && err == nil {
		err = fmt.Errorf("read opencode stdout: %w", scanErr)
	}
	ev := childExit{gen: gen, err: err, stderr: a.stderrTail.String()}
	// Always deliver the exit event: shutdown() waits on this channel after
	// closing a.closed, and the buffered channel never blocks for the single
	// active child.
	a.childExit <- ev
}

// opencodeLine is the subset of `opencode run --format json` JSONL we consume.
type opencodeLine struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionID"`
	Part      json.RawMessage `json:"part"`
	Error     *opencodeError  `json:"error"`
}

type opencodeError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

type opencodePart struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Tool  string `json:"tool"`
	ID    string `json:"id"`
	State *struct {
		Status string `json:"status"`
	} `json:"state"`
}

func (a *Adapter) handleEventLine(line []byte) {
	var ev opencodeLine
	if err := json.Unmarshal(line, &ev); err != nil {
		a.logf("unparsed opencode stdout line: %v", err)
		return
	}
	if ev.SessionID != "" && ev.SessionID != a.sessionID {
		a.logf("opencode reported session %s (adapter session %s)", ev.SessionID, a.sessionID)
		a.sessionID = ev.SessionID
	}
	switch ev.Type {
	case "text":
		var part opencodePart
		if json.Unmarshal(ev.Part, &part) != nil || part.Text == "" {
			return
		}
		if a.turn != nil {
			a.emit.Event("text", map[string]any{"text": part.Text})
		}
	case "tool_use":
		var part opencodePart
		if json.Unmarshal(ev.Part, &part) != nil {
			return
		}
		ok := part.State != nil && part.State.Status == "completed"
		a.emit.Event("status", map[string]any{
			"phase":      "tool_end",
			"tool":       part.Tool,
			"toolCallId": part.ID,
			"ok":         ok,
		})
	case "error":
		if ev.Error == nil {
			a.recordError(&opencodeError{Type: "error", Message: "opencode reported an unspecified error"})
			return
		}
		a.recordError(ev.Error)
	case "step_start", "step_finish":
		// step_finish carries token/cost bookkeeping; the hub event model does
		// not consume it. step_start marks a model/tool step inside the turn.
	case "":
		a.logf("opencode JSONL line without type")
	default:
		a.logf("unhandled opencode event type=%q", ev.Type)
	}
}

// classifyProviderError maps an OpenCode JSONL error onto the D2 error model.
func classifyProviderError(e *opencodeError) (code string, retryable bool) {
	if e == nil {
		return "TURN_FAILED", false
	}
	typ := strings.ToLower(e.Type)
	msg := strings.ToLower(e.Message)
	switch {
	case e.Status == 429 || strings.Contains(typ, "quota") || strings.Contains(typ, "rate") ||
		strings.Contains(msg, "usage limit") || strings.Contains(msg, "rate limit"):
		return "TURN_FAILED", true
	case e.Status == 401 || e.Status == 403 || strings.Contains(typ, "auth") ||
		strings.Contains(msg, "unauthorized") || strings.Contains(msg, "api key") || strings.Contains(msg, "not logged in"):
		return "AUTH_REQUIRED", false
	case strings.Contains(msg, "model") && (strings.Contains(msg, "not found") || strings.Contains(msg, "not exist") || strings.Contains(msg, "invalid")):
		return "RUNTIME_VERSION_UNSUPPORTED", false
	default:
		return "TURN_FAILED", false
	}
}

func (a *Adapter) recordError(e *opencodeError) {
	if a.turn == nil {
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

// advertiseSession publishes a session id learned from the vendor JSONL via a
// follow-up ready frame. The hub supervisor updates its session from ready
// frames only (an event-timestamp field is not trusted for session state), and
// emitting it before turn.end makes the corresponding turn.finished event carry
// the new session id.
func (a *Adapter) advertiseSession() {
	if a.sessionID == "" || a.sessionID == a.lastAdvertisedSession {
		return
	}
	a.lastAdvertisedSession = a.sessionID
	a.emit.Ready(adapterutil.ReadyFrame{
		Runtime:        Name,
		SessionID:      a.sessionID,
		Resumed:        a.resumed,
		Model:          a.model.Model,
		Provider:       a.model.Provider,
		RuntimeVersion: a.runtimeVersion,
	})
	_ = writeFileAtomic(filepath.Join(a.configDir, "session.txt"), []byte(a.sessionID+"\n"), 0o600)
	a.logf("session discovered: %s", a.sessionID)
}

func (a *Adapter) onChildExit(ev childExit) {
	if a.cmd == nil && a.turn == nil {
		return
	}
	// All stdout lines were enqueued before the childExit event; drain them
	// before deciding how the turn ended.
	for {
		select {
		case line := <-a.events:
			a.handleEventLine(line)
			continue
		default:
		}
		break
	}
	a.cmd = nil
	// The first turn's JSONL carries the session id OpenCode created
	// implicitly. Publish it via a second ready frame before turn.end so the
	// supervisor's session (and the subsequent turn.finished event) already
	// carry it — stop/start and idle sleep/wake can then resume this session.
	a.advertiseSession()
	t := a.turn
	if t == nil {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	a.turn = nil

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
		a.emit.Event("error", map[string]any{
			"code":      t.errCode,
			"message":   adapterutil.Truncate(t.errMessage, 2000),
			"retryable": t.errRetryable,
		})
	case ev.err != nil:
		reason = "error"
		message := "opencode exited with error: " + ev.err.Error()
		if tail := strings.TrimSpace(a.sanitize(ev.stderr)); tail != "" {
			message += "; stderr tail: " + adapterutil.Truncate(tail, 800)
		}
		a.emit.Event("error", map[string]any{
			"code":      "RUNTIME_EXIT",
			"message":   adapterutil.Truncate(message, 2000),
			"retryable": false,
		})
	}
	a.logf("turn finished requestId=%s reason=%s", t.requestID, reason)
	a.emit.Event("turn.end", map[string]any{
		"reason":     reason,
		"requestId":  t.requestID,
		"durationMs": time.Since(t.startedAt).Milliseconds(),
	})
	a.dispatchNextQueued()
}

// ---------------------------------------------------------------------------
// lifecycle
// ---------------------------------------------------------------------------

func (a *Adapter) closeClosed() {
	a.closeOnce.Do(func() { close(a.closed) })
}

func (a *Adapter) signalChild(cmd *exec.Cmd, sig syscall.Signal) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, sig); err != nil {
		_ = cmd.Process.Signal(sig)
		return
	}
}

// shutdown is the graceful stop path: SIGTERM the process group, wait up to
// shutdownGrace, then SIGKILL. The session itself stays in OpenCode's DB.
func (a *Adapter) shutdown() {
	if a.finished {
		return
	}
	a.finished = true
	if a.turn != nil && a.turn.timer != nil {
		a.turn.timer.Stop()
	}
	a.turn = nil
	a.queue = nil
	a.closeClosed()
	cmd := a.cmd
	if cmd != nil && cmd.Process != nil {
		pid := cmd.Process.Pid
		a.signalChild(cmd, syscall.SIGTERM)
		select {
		case <-a.childExit:
		case <-time.After(shutdownGrace):
			a.signalChild(cmd, syscall.SIGKILL)
			select {
			case <-a.childExit:
			case <-time.After(killGrace):
			}
		}
		adapterutil.RemoveAgentPID(a.agentDir, pid)
	}
	a.cmd = nil
}

// killChildNow force-kills the current process group and waits briefly for the
// childExit event so no vendor process outlives the driver (panic / fatal path).
func (a *Adapter) killChildNow() {
	cmd := a.cmd
	if cmd == nil || cmd.Process == nil {
		return
	}
	a.signalChild(cmd, syscall.SIGKILL)
	select {
	case <-a.childExit:
	case <-time.After(killGrace):
	}
	a.cmd = nil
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
	a.closeClosed()
	if a.turn != nil && a.turn.timer != nil {
		a.turn.timer.Stop()
	}
	a.turn = nil
	a.killChildNow()
}

// sanitize removes token/secret-looking environment values from diagnostics.
// The hub log and error events must never leak a credential.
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
