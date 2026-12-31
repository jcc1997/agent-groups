// Package pi is the Pi runtime adapter (D2 §3.4). It drives one long-lived
// `pi --mode rpc` child over strict JSONL (stdin commands, stdout responses and
// events) and translates the hub's stdio JSONL contract (D2 §1.2) onto it.
//
// Framing rule (verified in the S2 spike): stdout is split on LF only; a reader
// that also treats U+2028/U+2029 as newlines corrupts JSON strings. Settlement
// is agent_settled (not agent_end): agent_end only ends one low-level run.
package pi

import (
	"bufio"
	"context"
	"crypto/rand"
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
const Name = "pi"

const (
	adapterVersion     = "1.0.0"
	initTimeout        = 90 * time.Second
	sendAckTimeout     = 30 * time.Second
	childShutdowngrace = 6 * time.Second
	maxQueuedSends     = 8
)

// maxTurnTimeout is the ceiling for an explicit opt-in turn timeout; the
// default TurnTimeoutMs=0 disables the whole-turn wall-clock timer.
const maxTurnTimeout = 30 * time.Minute

// Config is the adapter config document: the D2 §4 base fields plus Pi
// specific optional extensions.
type Config struct {
	adapterproto.Config
	PiBin         string   `json:"piBin,omitempty"`
	PiArgs        []string `json:"piArgs,omitempty"`
	TurnTimeoutMs int      `json:"turnTimeoutMs,omitempty"`
	Debug         *bool    `json:"debug,omitempty"`
}

// assistantMessageEvent is the streaming delta payload pi emits.
type assistantMessageEvent struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
}

// rpcRecord is the subset of the pi RPC wire protocol the adapter uses.
type rpcRecord struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success *bool           `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`

	AssistantMessageEvent *assistantMessageEvent `json:"assistantMessageEvent"`
	Message               json.RawMessage        `json:"message"`
	ToolResults           json.RawMessage        `json:"toolResults"`
	ToolCallID            string                 `json:"toolCallId"`
	ToolName              string                 `json:"toolName"`
	IsError               *bool                  `json:"isError"`
	Aborted               *bool                  `json:"aborted"`

	Method string `json:"method"`
	Title  string `json:"title"`
}

// piTokenCounts is the per-turn token usage collected from Pi assistant
// message/toolResult usage objects. It renders the same shape as the shared
// runtime.Event Usage (input/output/reasoning + nested cache.read/write).
type piTokenCounts struct {
	Input      int64
	Output     int64
	Reasoning  int64
	CacheRead  int64
	CacheWrite int64
}

func (t *piTokenCounts) add(other piTokenCounts) {
	t.Input += other.Input
	t.Output += other.Output
	t.Reasoning += other.Reasoning
	t.CacheRead += other.CacheRead
	t.CacheWrite += other.CacheWrite
}

func (t piTokenCounts) asMap() map[string]any {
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

// piUsageFields is the Pi Usage object (message-types.md): camelCase counters
// reported per assistant message/toolResult. cost/totalTokens/cacheWrite1h are
// deliberately ignored (tokens are accounted per counter; cacheWrite1h is a
// subset of cacheWrite and totalTokens would double count).
type piUsageFields struct {
	Input      *float64 `json:"input"`
	Output     *float64 `json:"output"`
	Reasoning  *float64 `json:"reasoning"`
	CacheRead  *float64 `json:"cacheRead"`
	CacheWrite *float64 `json:"cacheWrite"`
}

func (u *piUsageFields) counts() (piTokenCounts, bool) {
	if u == nil {
		return piTokenCounts{}, false
	}
	var c piTokenCounts
	found := false
	take := func(dst *int64, v *float64) {
		if v == nil {
			return
		}
		*dst += int64(*v)
		found = true
	}
	take(&c.Input, u.Input)
	take(&c.Output, u.Output)
	take(&c.Reasoning, u.Reasoning)
	take(&c.CacheRead, u.CacheRead)
	take(&c.CacheWrite, u.CacheWrite)
	return c, found
}

// parsePiTurnUsage reads the assistant message usage plus any toolResults
// usage (nested model work) carried by one Pi turn_end record.
func parsePiTurnUsage(rec *rpcRecord) (piTokenCounts, bool) {
	var total piTokenCounts
	found := false
	if len(rec.Message) > 0 {
		var msg struct {
			Usage *piUsageFields `json:"usage"`
		}
		if err := json.Unmarshal(rec.Message, &msg); err == nil {
			if c, ok := msg.Usage.counts(); ok {
				total.add(c)
				found = true
			}
		}
	}
	if len(rec.ToolResults) > 0 {
		var results []struct {
			Usage *piUsageFields `json:"usage"`
		}
		if err := json.Unmarshal(rec.ToolResults, &results); err == nil {
			for _, r := range results {
				if c, ok := r.Usage.counts(); ok {
					total.add(c)
					found = true
				}
			}
		}
	}
	return total, found
}

type getStateData struct {
	Model struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		API      string `json:"api"`
	} `json:"model"`
	SessionID   string `json:"sessionId"`
	SessionFile string `json:"sessionFile"`
	IsStreaming bool   `json:"isStreaming"`
}

type pendingCall struct {
	timer     *time.Timer
	onResp    func(*rpcRecord)
	onTimeout func()
}

type timeoutMsg struct {
	kind string
	id   string
}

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

// Adapter is one Pi adapter instance.
type Adapter struct {
	cfg   Config
	emit  *adapterutil.Emitter
	debug bool

	errWriter io.Writer

	agentDir string
	homeDir  string
	sessDir  string
	cwd      string

	cmd       *exec.Cmd
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	childExit chan error
	childDown bool

	records  chan *rpcRecord
	cmds     chan adapterproto.Inbound
	timeouts chan timeoutMsg
	readErrs chan error

	pending map[string]*pendingCall
	seq     int

	initID          string
	ready           bool
	queue           []adapterproto.Inbound
	shutdownStarted bool
	finished        bool
	exitCode        int
	fatalMsg        string

	sessionID   string
	sessionFile string
	modelID     string
	providerID  string

	streaming   bool
	turnStarted bool
	turns       *adapterutil.TurnEngine

	// turnUsage accumulates this hub turn's token usage across Pi's inner
	// assistant turns (tool loop, retries); usageSeen marks at least one
	// usage object arrived. Reported on turn.end and reset per hub turn.
	turnUsage piTokenCounts
	usageSeen bool

	stderrTail *tailBuffer
	startedAt  time.Time
	closed     chan struct{}
}

// New builds a Pi adapter from cfg.
func New(cfg Config) (*Adapter, error) {
	if cfg.Runtime != "" && !strings.EqualFold(cfg.Runtime, Name) {
		return nil, fmt.Errorf("config runtime %q does not match pi adapter", cfg.Runtime)
	}
	if cfg.Provider == "" {
		cfg.Provider = "opencode-go"
	}
	if cfg.Model == "" {
		cfg.Model = "deepseek-v4.1-flash"
	}
	a := &Adapter{
		cfg:        cfg,
		records:    make(chan *rpcRecord, 512),
		cmds:       make(chan adapterproto.Inbound, 32),
		timeouts:   make(chan timeoutMsg, 32),
		readErrs:   make(chan error, 2),
		closed:     make(chan struct{}),
		pending:    make(map[string]*pendingCall),
		childExit:  make(chan error, 1),
		stderrTail: &tailBuffer{max: 16 * 1024},
		startedAt:  time.Now(),
	}
	a.debug = cfg.Debug != nil && *cfg.Debug || os.Getenv("PI_ADAPTER_DEBUG") == "1"
	a.turns = newTurnEngine(a)
	return a, nil
}

// newTurnEngine builds the shared delivery/turn engine for a. The adapter
// owns the Pi RPC/protocol, session and usage logic; the engine owns the
// followup queue, active turn, steer/cancel decisions, turn timer and
// dispatch of queued sends.
func newTurnEngine(a *Adapter) *adapterutil.TurnEngine {
	engine := adapterutil.NewTurnEngine(adapterutil.TurnEngineConfig{
		QueueLimit:       a.queueLimit(),
		QueueFullMessage: "too many queued sends",
		// Pi emits send_result when its prompt RPC responds and turn.start on
		// agent_start, so the engine defers both to the host.
		DeferTurnStart: true,
		TurnTimeout:    a.turnTimeout(),
		CancelHandler:  a.handleCancel,
	})
	engine.SetHost(turnHost{a: a})
	if a.emit != nil {
		engine.SetEmitter(a.emit)
	}
	return engine
}

// turnHost is the Pi-specific surface of adapterutil.TurnEngine.
type turnHost struct{ a *Adapter }

func (h turnHost) BeginTurn(cmd adapterproto.Inbound) bool {
	return h.a.beginTurn(cmd)
}

func (h turnHost) InjectSteer(turn *adapterutil.Turn, cmd adapterproto.Inbound) adapterutil.SteerResult {
	return h.a.injectSteer(cmd)
}

func (h turnHost) AbandonActiveTurn(*adapterutil.Turn) {
	// Pi cancels through CancelHandler/sendAbort; the turn ends on
	// agent_settled, so the built-in abandon path is never used.
}

func (h turnHost) TurnFinished(*adapterutil.Turn) {
	h.a.turnFinished()
}

func (h turnHost) Logf(format string, args ...any) {
	h.a.logf(format, args...)
}

func (a *Adapter) turnFinished() {
	a.turnStarted = false
	a.resetTurnUsage()
}

// Run executes the adapter until the runtime stops.
func (a *Adapter) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	a.emit = adapterutil.NewEmitter(stdout)
	if a.turns == nil {
		a.turns = newTurnEngine(a)
	}
	a.turns.SetEmitter(a.emit)
	defer func() {
		if r := recover(); r != nil {
			// Contain a driver panic inside the hub process (D2 v0.3 §1.1.1):
			// kill the pi agent process, drop its pid file and report the failure
			// so the supervisor restarts the driver and resumes.
			a.killAgentProcess()
			err = fmt.Errorf("pi driver panic: %v", r)
		}
		adapterutil.RemoveAgentPID(a.agentDir, 0)
	}()
	a.errWriter = stderr
	if stdin == nil {
		stdin = os.Stdin
	}
	if err := a.setupPaths(); err != nil {
		a.emit.Fatal("PATH_ERROR", err.Error())
		a.exitCode = 1
		a.fatalMsg = err.Error()
		return err
	}
	if err := a.spawnPi(); err != nil {
		a.emit.Fatal("PI_SPAWN_FAILED", err.Error())
		a.exitCode = 1
		a.fatalMsg = err.Error()
		return err
	}
	initTimer := time.AfterFunc(initTimeout, func() {
		a.notifyTimeout(timeoutMsg{kind: "init"})
	})
	go a.readStdin(stdin)
	a.loop(ctx, initTimer)
	return a.exitErr()
}

func (a *Adapter) exitErr() error {
	if a.exitCode == 0 {
		return nil
	}
	if a.fatalMsg == "" {
		return errors.New("pi adapter exited with an error")
	}
	return errors.New(a.fatalMsg)
}

func (a *Adapter) logf(format string, args ...any) {
	if !a.debug {
		return
	}
	if a.errWriter != nil {
		fmt.Fprintf(a.errWriter, "[pi-adapter] "+format+"\n", args...)
		return
	}
	fmt.Fprintf(os.Stderr, "[pi-adapter] "+format+"\n", args...)
}

func (a *Adapter) turnTimeout() time.Duration {
	if a.cfg.TurnTimeoutMs <= 0 {
		// No default whole-turn wall-clock timeout; TurnEngine sees
		// TurnTimeout<=0 and leaves the turn timer nil.
		return 0
	}
	limit := time.Duration(a.cfg.TurnTimeoutMs) * time.Millisecond
	if limit < minTurnTimeout {
		limit = minTurnTimeout
	}
	if limit > maxTurnTimeout {
		limit = maxTurnTimeout
	}
	return limit
}

// minTurnTimeout is the adapter-enforced minimum explicit turn timeout (30s).
// It is a variable only so the runtime conformance suite can shorten it
// temporarily; production code never changes the default.
var minTurnTimeout = 30 * time.Second

// SetMinTurnTimeoutForTest lowers the adapter's minimum turn-timeout floor for
// a conformance run and returns the previous value. It exists only for the
// Manager-visible TURN_TIMEOUT/recovery check; production never calls it.
func SetMinTurnTimeoutForTest(limit time.Duration) time.Duration {
	old := minTurnTimeout
	minTurnTimeout = limit
	return old
}

// ---------------------------------------------------------------------------
// setup / child process
// ---------------------------------------------------------------------------

const (
	sessionHintFile       = "pi-session-hint.json"
	legacySessionHintFile = "pi-session-file.txt"
)

// sessionHint binds a Pi session file to the Hub session id that produced it.
// A hint is trusted only when its SessionID matches the Hub-requested resume
// session (RT-17).
type sessionHint struct {
	SessionID   string `json:"sessionId"`
	SessionFile string `json:"sessionFile"`
}

func (a *Adapter) setupPaths() error {
	// The driver runs inside the hub process, so the per-agent directory comes
	// from the manager-supplied config env (AG_AGENT_DIR), not the hub process
	// environment (D2 v0.3 §1.2).
	agentDir := adapterutil.AgentDir(a.cfg.Env, a.cfg.Cwd)
	if agentDir == "" {
		agentDir = "."
	}
	a.agentDir = agentDir
	a.homeDir = filepath.Join(agentDir, "pi-agent")
	a.sessDir = filepath.Join(a.homeDir, "sessions")
	if a.cfg.Cwd != "" {
		a.cwd = a.cfg.Cwd
	} else {
		a.cwd = filepath.Join(agentDir, "work")
	}
	for _, dir := range []string{a.homeDir, a.sessDir, a.cwd} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	a.writeMCPConfig()
	return nil
}

// writeMCPConfig mounts the shared platform MCP endpoint for Pi. The exact Pi
// config file shape is the least-verified part of this adapter (S2 did not wire
// MCP); the file is only written when the hub supplies an MCP URL, and the
// runtime is otherwise fully functional.
func (a *Adapter) writeMCPConfig() {
	if a.cfg.MCP.URL == "" {
		return
	}
	tokenEnv := a.cfg.MCP.TokenEnv
	if tokenEnv == "" {
		tokenEnv = a.cfg.TokenEnv
	}
	if tokenEnv == "" {
		tokenEnv = "AG_AGENT_TOKEN"
	}
	payload := map[string]any{
		"mcpServers": map[string]any{
			"platform": map[string]any{
				"type":              "http",
				"url":               a.cfg.MCP.URL,
				"bearerTokenEnvVar": tokenEnv,
			},
		},
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(a.homeDir, "mcp.json"), append(data, '\n'), 0o600)
}

func (a *Adapter) sessionHintPath() string {
	return filepath.Join(a.agentDir, sessionHintFile)
}

func (a *Adapter) legacySessionHintPath() string {
	return filepath.Join(a.agentDir, legacySessionHintFile)
}

// clearSessionHint removes the validated hint and the legacy unvalidated
// plain-path hint written by earlier versions.
func (a *Adapter) clearSessionHint() {
	_ = os.Remove(a.sessionHintPath())
	_ = os.Remove(a.legacySessionHintPath())
}

// readSessionHint returns the persisted hint only when it belongs to requested
// and still points at an existing regular session file. Malformed, expired or
// mismatched hints are deleted so they can never resume an old session; legacy
// plain-path hints are never trusted because they carry no SessionID.
func (a *Adapter) readSessionHint(requested string) (sessionHint, bool) {
	_ = os.Remove(a.legacySessionHintPath())
	data, err := os.ReadFile(a.sessionHintPath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			a.clearSessionHint()
		}
		return sessionHint{}, false
	}
	var hint sessionHint
	if err := json.Unmarshal(data, &hint); err != nil {
		a.clearSessionHint()
		return sessionHint{}, false
	}
	hint.SessionID = strings.TrimSpace(hint.SessionID)
	hint.SessionFile = strings.TrimSpace(hint.SessionFile)
	if hint.SessionID == "" || hint.SessionID != requested || hint.SessionFile == "" {
		a.clearSessionHint()
		return sessionHint{}, false
	}
	stat, err := os.Stat(hint.SessionFile)
	if err != nil || !stat.Mode().IsRegular() {
		a.clearSessionHint()
		return sessionHint{}, false
	}
	return hint, true
}

// persistSessionHint records the live Pi session for a later resume by the same
// Hub SessionID. It is written atomically with 0600 permissions (the file
// contains a local path) and removes any legacy unvalidated hint.
func (a *Adapter) persistSessionHint() {
	if a.sessionID == "" || a.sessionFile == "" {
		a.clearSessionHint()
		return
	}
	data, err := json.Marshal(sessionHint{SessionID: a.sessionID, SessionFile: a.sessionFile})
	if err != nil {
		return
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(a.sessionHintPath()), ".pi-session-hint-*.tmp")
	if err != nil {
		a.logf("write session hint: %v", err)
		return
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		a.logf("write session hint: %v", err)
		return
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		a.logf("write session hint: %v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		a.logf("write session hint: %v", err)
		return
	}
	if err := os.Rename(tmpName, a.sessionHintPath()); err != nil {
		a.logf("write session hint: %v", err)
		return
	}
	_ = os.Remove(a.legacySessionHintPath())
}

// newSessionID returns a random UUID v4 for a fresh Pi session. Session ids
// must not be derived from the agent id: reset-session must not reopen a
// session file left behind by an earlier run (RT-17).
func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// sessionLaunchArgs decides how Pi opens its session. With a Hub SessionID it
// resumes the validated hint for that exact session, otherwise falling back to
// --session-id <SessionID>. Without one (first start or reset-session) it
// clears any old hint and starts a fresh random session instead of a fixed
// agentId-derived id.
func (a *Adapter) sessionLaunchArgs() ([]string, error) {
	requested := strings.TrimSpace(a.cfg.SessionID)
	if requested == "" {
		a.clearSessionHint()
		fresh, err := newSessionID()
		if err != nil {
			return nil, fmt.Errorf("generate pi session id: %w", err)
		}
		return []string{"--session-id", fresh}, nil
	}
	if hint, ok := a.readSessionHint(requested); ok {
		return []string{"--session", hint.SessionFile}, nil
	}
	return []string{"--session-id", requested}, nil
}

func (a *Adapter) piArgs(sessionArgs []string) []string {
	args := []string{
		"--mode", "rpc",
		"--provider", a.cfg.Provider,
		"--model", a.cfg.Model,
		"--session-dir", a.sessDir,
	}
	// Stage 4 remediation B1: inject the app-composed final instructions.
	if prompt := strings.TrimSpace(a.cfg.SystemPrompt); prompt != "" {
		args = append(args, "--append-system-prompt", prompt)
	}
	return append(args, sessionArgs...)
}

func (a *Adapter) resolvePiCommand() (name string, args []string, err error) {
	sessionArgs, err := a.sessionLaunchArgs()
	if err != nil {
		return "", nil, err
	}
	piArgs := append(a.piArgs(sessionArgs), a.cfg.PiArgs...)
	candidates := []string{}
	if a.cfg.PiBin != "" {
		candidates = append(candidates, a.cfg.PiBin)
	}
	if env := strings.TrimSpace(os.Getenv("PI_BIN")); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates,
		filepath.Join(a.agentDir, "node_modules", ".bin", "pi"),
		filepath.Join(a.agentDir, "..", "node_modules", ".bin", "pi"),
	)
	for _, candidate := range candidates {
		if stat, err := os.Stat(candidate); err == nil && !stat.IsDir() {
			return candidate, piArgs, nil
		}
	}
	if path, err := exec.LookPath("pi"); err == nil {
		return path, piArgs, nil
	}
	return "", nil, errors.New("pi CLI not found: set config.piBin/PI_BIN or put pi on PATH (@earendil-works/pi-coding-agent 1.6.0, pinned)")
}

func (a *Adapter) spawnPi() error {
	name, args, err := a.resolvePiCommand()
	if err != nil {
		return err
	}
	overrides := map[string]string{
		"PI_CODING_AGENT_DIR":   a.homeDir,
		"PI_OFFLINE":            "1",
		"PI_SKIP_VERSION_CHECK": "1",
		"PI_TELEMETRY":          "0",
	}
	if credential := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")); credential == "" {
		if inherited := strings.TrimSpace(a.cfg.Env["OPENCODE_API_KEY"]); inherited != "" {
			overrides["OPENCODE_API_KEY"] = inherited
		}
	}
	env := adapterutil.ProcessEnv(a.cfg.Env, overrides)
	cmd := exec.Command(name, args...)
	cmd.Dir = a.cwd
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("stderr pipe: %w", err)
	}
	adapterutil.ConfigureAgentProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pi: %w", err)
	}
	a.cmd = cmd
	a.stdin = stdin
	childPID := cmd.Process.Pid
	adapterutil.WriteAgentPID(a.agentDir, childPID)
	go a.readStdout(stdout)
	go a.readStderr(stderr)
	go func() {
		err := cmd.Wait()
		adapterutil.RemoveAgentPID(a.agentDir, childPID)
		a.childExit <- err
	}()
	a.logf("pi spawned pid=%d model=%s provider=%s", childPID, a.cfg.Model, a.cfg.Provider)
	return nil
}

func (a *Adapter) readStdout(r io.Reader) {
	scanner := adapterutil.NewNativeScanner(r)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec rpcRecord
		if jsonErr := json.Unmarshal([]byte(line), &rec); jsonErr != nil {
			a.logf("unparsed pi stdout line: %v", jsonErr)
			continue
		}
		select {
		case a.records <- &rec:
		case <-a.closed:
			return
		}
	}
	if err := scanner.Err(); err != nil {
		// Pipe closure from child exit is reported by childExit; only real
		// reader failures belong on readErrs.
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return
		}
		select {
		case a.readErrs <- adapterutil.LineReadError("pi stdout", adapterproto.MaxNativeLineBytes, err):
		case <-a.closed:
		}
	}
}

func (a *Adapter) readStderr(r io.Reader) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			a.stderrTail.Write([]byte(line))
			a.logf("pi stderr: %s", strings.TrimRight(line, "\r\n"))
		}
		if err != nil {
			return
		}
	}
}

func (a *Adapter) readStdin(r io.Reader) {
	commands, errs := adapterutil.StreamInputWithError(r)
	for in := range commands {
		select {
		case a.cmds <- in:
		case <-a.closed:
			return
		}
	}
	if err := <-errs; err != nil {
		select {
		case a.readErrs <- err:
		case <-a.closed:
		}
		return
	}
	select {
	case a.cmds <- adapterproto.Inbound{Type: "__eof"}:
	case <-a.closed:
	}
}

// ensureClosedCh creates the shutdown channel lazily.
func (a *Adapter) ensureClosedCh() chan struct{} {
	if a.closed == nil {
		a.closed = make(chan struct{})
	}
	return a.closed
}

// ---------------------------------------------------------------------------
// rpc write/request
// ---------------------------------------------------------------------------

func (a *Adapter) nextID(prefix string) string {
	a.seq++
	return fmt.Sprintf("%s-%d", prefix, a.seq)
}

func (a *Adapter) writeRPC(obj map[string]any) error {
	data, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.stdin == nil {
		return errors.New("pi stdin is closed")
	}
	_, err = a.stdin.Write(append(data, '\n'))
	return err
}

func (a *Adapter) request(prefix string, timeout time.Duration, payload map[string]any, onResp func(*rpcRecord), onTimeout func()) (string, error) {
	id := a.nextID(prefix)
	payload["id"] = id
	call := &pendingCall{onResp: onResp, onTimeout: onTimeout}
	if timeout > 0 {
		call.timer = time.AfterFunc(timeout, func() {
			a.notifyTimeout(timeoutMsg{kind: "response", id: id})
		})
	}
	a.pending[id] = call
	if err := a.writeRPC(payload); err != nil {
		delete(a.pending, id)
		if call.timer != nil {
			call.timer.Stop()
		}
		return id, err
	}
	return id, nil
}

func (a *Adapter) notifyTimeout(msg timeoutMsg) {
	select {
	case a.timeouts <- msg:
	default:
	}
}

// ---------------------------------------------------------------------------
// event handling
// ---------------------------------------------------------------------------

func (a *Adapter) handleRecord(rec *rpcRecord) {
	switch rec.Type {
	case "response":
		a.handleResponse(rec)
	case "agent_start":
		a.handleAgentStart()
	case "turn_end":
		a.noteTurnUsage(rec)
		if text := assistantText(rec.Message); text != "" {
			a.emit.Event("text", map[string]any{"text": text})
		}
	case "agent_end":
		var data struct {
			WillRetry bool `json:"willRetry"`
		}
		_ = json.Unmarshal(rec.Data, &data)
		if data.WillRetry {
			a.emit.Event("status", map[string]any{"phase": "agent_retry"})
		}
	case "agent_settled":
		a.handleAgentSettled(rec)
	case "tool_execution_start":
		a.emit.Event("status", map[string]any{"phase": "tool_start", "tool": rec.ToolName, "toolCallId": rec.ToolCallID})
	case "tool_execution_end":
		isErr := rec.IsError != nil && *rec.IsError
		a.emit.Event("status", map[string]any{"phase": "tool_end", "tool": rec.ToolName, "toolCallId": rec.ToolCallID, "isError": isErr})
	case "extension_ui_request":
		// Fail closed: no approval channel in D2 v1; never let pi hang on a UI.
		a.emit.Event("status", map[string]any{"phase": "extension_ui_request", "method": rec.Method, "note": "auto-cancelled"})
		_ = a.writeRPC(map[string]any{"type": "extension_ui_response", "id": rec.ID, "cancelled": true})
	case "error":
		message := a.sanitize(strings.TrimSpace(rec.Error + " " + string(rec.Message)))
		code, _ := adapterutil.NormalizeError("RUNTIME_ERROR", message, false)
		a.emit.Event("error", map[string]any{"code": code, "message": message})
	default:
		a.logf("unhandled pi record type=%q", rec.Type)
	}
}

func (a *Adapter) handleResponse(rec *rpcRecord) {
	call, ok := a.pending[rec.ID]
	if !ok {
		return
	}
	delete(a.pending, rec.ID)
	if call.timer != nil {
		call.timer.Stop()
	}
	if call.onResp != nil {
		call.onResp(rec)
	}
}

func (a *Adapter) activeTurnID() string {
	if a.turns == nil {
		return ""
	}
	if turn := a.turns.ActiveTurn(); turn != nil {
		return turn.RequestID
	}
	return ""
}

func (a *Adapter) handleAgentStart() {
	turn := a.turns.ActiveTurn()
	if turn == nil {
		// A late agent_start from a run whose hub turn already timed out or
		// was cancelled. There is no active turn to attribute it to; emitting
		// turn.start would create an orphan start with no matching finish.
		return
	}
	a.streaming = true
	requestID := turn.RequestID
	if !a.turnStarted {
		a.turnStarted = true
		a.resetTurnUsage()
		a.emit.Event("turn.start", map[string]any{"requestId": requestID})
		return
	}
	// A retried/restarted low-level run continues the same hub turn, so the
	// usage accumulator is intentionally kept.
	a.emit.Event("status", map[string]any{"phase": "agent_restart", "requestId": requestID})
}

// noteTurnUsage adds one Pi turn_end record's usage to the active hub turn.
// Records arriving while no hub turn is active are ignored so late usage from
// a cancelled/timed-out run cannot leak into the next turn.
func (a *Adapter) noteTurnUsage(rec *rpcRecord) {
	if !a.turnStarted {
		return
	}
	counts, ok := parsePiTurnUsage(rec)
	if !ok {
		return
	}
	a.turnUsage.add(counts)
	a.usageSeen = true
}

// takeTurnUsage returns this turn's usage in the shared runtime.Event shape
// (nil when the runtime reported none) and resets the accumulator.
func (a *Adapter) takeTurnUsage() map[string]any {
	if !a.usageSeen {
		a.resetTurnUsage()
		return nil
	}
	usage := a.turnUsage.asMap()
	a.resetTurnUsage()
	return usage
}

func (a *Adapter) resetTurnUsage() {
	a.turnUsage = piTokenCounts{}
	a.usageSeen = false
}

func (a *Adapter) handleAgentSettled(rec *rpcRecord) {
	aborted := rec.Aborted != nil && *rec.Aborted
	a.streaming = false
	turn := a.turns.ActiveTurn()
	if turn == nil {
		a.turnStarted = false
		a.resetTurnUsage()
		return
	}
	if !a.turnStarted {
		// A settled event for the previous (timed-out/cancelled) run arrived
		// after a new hub turn was created but before its agent_start. Do not
		// let that stale settlement finish the new turn.
		return
	}
	reason := "end_turn"
	if aborted {
		reason = "aborted"
	}
	data := map[string]any{"reason": reason, "requestId": turn.RequestID, "aborted": aborted}
	if usage := a.takeTurnUsage(); usage != nil {
		data["usage"] = usage
	}
	a.turns.FinishTurnData(data)
}

func (a *Adapter) onResponseTimeout(id string) {
	call, ok := a.pending[id]
	if !ok {
		return
	}
	delete(a.pending, id)
	if call.timer != nil {
		call.timer.Stop()
	}
	if call.onTimeout != nil {
		call.onTimeout()
	}
}

func (a *Adapter) onTurnTimeout() {
	turn := a.turns.ActiveTurn()
	if turn == nil {
		return
	}
	running := a.streaming
	if running {
		a.sendAbort()
	}
	a.emit.RetryableErrorEvent("TURN_TIMEOUT", fmt.Sprintf("pi turn did not settle within %s", a.turnTimeout()))
	timeoutData := map[string]any{"reason": "timeout", "requestId": turn.RequestID}
	if usage := a.takeTurnUsage(); usage != nil {
		timeoutData["usage"] = usage
	}
	hadQueued := a.turns.QueueLen() > 0
	// The timed-out run is closed from the hub turn's perspective: a late
	// agent_settled from it must not finish the next turn, and the next
	// recovery run must report a fresh turn.start.
	a.turnStarted = false
	if running {
		a.streaming = false
	}
	a.turns.FinishTurnData(timeoutData)
	if hadQueued {
		a.emit.Event("status", map[string]any{"phase": "queue_dropped", "aborted": true})
	}
}

// ---------------------------------------------------------------------------
// hub command handling
// ---------------------------------------------------------------------------

func (a *Adapter) handleInbound(in adapterproto.Inbound) {
	if in.Traceparent != "" {
		a.emit.SetTraceparent(in.Traceparent)
	}
	if !a.ready && in.Type != "stop" && in.Type != "cancel" {
		if len(a.queue) >= a.queueLimit() {
			a.emit.SendResult(in.RequestID, false, "", false, "QUEUE_FULL", "too many queued sends")
			return
		}
		a.queue = append(a.queue, in)
		return
	}
	switch in.Type {
	case "send":
		a.handleSend(in)
	case "stop":
		a.shutdown(0)
	case "cancel":
		a.handleCancel(in)
	case "__eof":
		a.shutdown(0)
	default:
		a.logf("unknown hub command type=%q", in.Type)
	}
}

// queueLimit bounds the adapter-side command queue (D2 §4 limits.followupQueueMax).
func (a *Adapter) queueLimit() int {
	if limit := a.cfg.Limits.FollowupQueueMax; limit > 0 {
		return limit
	}
	return maxQueuedSends
}

func (a *Adapter) handleSend(in adapterproto.Inbound) {
	if in.RequestID == "" {
		in.RequestID = a.nextID("send")
	}
	if strings.TrimSpace(in.Text) == "" {
		a.emit.SendResult(in.RequestID, false, "", false, "INVALID_ARGUMENT", "send.text is empty")
		return
	}
	mode := in.Mode
	if mode == "" {
		mode = "followup"
	}
	switch mode {
	case "followup", "steer":
		// The engine handles busy steer injection, explicit idle-steer
		// degradation, the followup queue and dispatch.
		a.turns.HandleSend(in, mode)
	default:
		a.emit.SendResult(in.RequestID, false, "", false, "UNSUPPORTED_MODE", "pi adapter does not support mode "+mode)
	}
}

// beginTurn sends the Pi prompt RPC for a turn started by TurnEngine. It is
// the host half of the deferred turn start: send_result is emitted from the
// RPC response and turn.start from agent_start.
func (a *Adapter) beginTurn(cmd adapterproto.Inbound) bool {
	requestID := cmd.RequestID
	degraded := strings.EqualFold(strings.TrimSpace(cmd.Mode), "steer")
	payload := map[string]any{"type": "prompt", "message": cmd.Text}
	if a.streaming {
		payload["streamingBehavior"] = "followUp"
	}
	_, err := a.request("prompt", sendAckTimeout, payload, func(rec *rpcRecord) {
		if rec.Success == nil || !*rec.Success {
			a.handlePromptFailure(requestID, rec)
			return
		}
		if disposition(rec) == "handled" {
			a.handlePromptHandled(requestID, degraded)
			return
		}
		// Emits the ok send_result once: a queued send was already
		// acknowledged when queued, and a direct turn is acknowledged here.
		a.turns.AckTurnStart(requestID)
	}, func() {
		a.handlePromptAckTimeout(requestID)
	})
	if err != nil {
		a.emit.SendResult(requestID, false, "", false, "RUNTIME_EXITED", err.Error())
		return false
	}
	return true
}

func (a *Adapter) handlePromptFailure(requestID string, rec *rpcRecord) {
	message := a.sanitize(responseError(rec))
	turn := a.turns.ActiveTurn()
	if turn != nil && turn.RequestID == requestID && a.turnStarted {
		data := map[string]any{"reason": "send_failed", "requestId": requestID}
		if usage := a.takeTurnUsage(); usage != nil {
			data["usage"] = usage
		}
		a.turns.FinishTurnData(data)
		a.emit.SendResult(requestID, false, "", false, "SEND_REJECTED", message)
		return
	}
	if turn != nil && turn.RequestID == requestID {
		a.turns.FailTurnStart(requestID, "SEND_REJECTED", message)
		return
	}
	a.emit.SendResult(requestID, false, "", false, "SEND_REJECTED", message)
}

func (a *Adapter) handlePromptHandled(requestID string, degraded bool) {
	turn := a.turns.ActiveTurn()
	matches := turn != nil && turn.RequestID == requestID
	// A queued send was already acknowledged when it entered the queue.
	if !matches || !turn.StartReported {
		if degraded {
			a.emit.SendResultWithDegrade(requestID, true, "followup", true, "agent-idle", "", "")
		} else {
			a.emit.SendResult(requestID, true, "", false, "", "")
		}
	}
	if matches {
		// A handled prompt starts no run and consumes no modeled tokens.
		a.turns.FinishTurnData(map[string]any{"reason": "handled", "requestId": requestID})
		return
	}
	a.emit.Event("turn.end", map[string]any{"reason": "handled", "requestId": requestID})
}

func (a *Adapter) handlePromptAckTimeout(requestID string) {
	turn := a.turns.ActiveTurn()
	if turn != nil && turn.RequestID == requestID {
		if !a.turnStarted {
			a.turns.FailTurnStart(requestID, "SEND_TIMEOUT", "pi did not acknowledge prompt")
			return
		}
		a.turns.StopTurnTimer()
	}
	a.emit.SendResult(requestID, false, "", false, "SEND_TIMEOUT", "pi did not acknowledge prompt")
}

// injectSteer sends the Pi steer RPC for the active turn. The acknowledgment
// is asynchronous (SteerDeferred), so the RPC callback emits the send_result.
func (a *Adapter) injectSteer(cmd adapterproto.Inbound) adapterutil.SteerResult {
	_, err := a.request("steer", sendAckTimeout, map[string]any{"type": "steer", "message": cmd.Text}, func(rec *rpcRecord) {
		if rec.Success == nil || !*rec.Success {
			a.emit.SendResult(cmd.RequestID, false, "", false, "SEND_REJECTED", a.sanitize(responseError(rec)))
			return
		}
		a.emit.SendResult(cmd.RequestID, true, "steer", false, "", "")
		a.emit.Event("status", map[string]any{"phase": "steer_queued", "disposition": disposition(rec)})
	}, func() {
		a.emit.SendResult(cmd.RequestID, false, "", false, "SEND_TIMEOUT", "pi did not acknowledge steer")
	})
	if err != nil {
		a.emit.SendResult(cmd.RequestID, false, "", false, "RUNTIME_EXITED", err.Error())
	}
	return adapterutil.SteerDeferred
}

func (a *Adapter) handleCancel(in adapterproto.Inbound) {
	turn := a.turns.ActiveTurn()
	cancelled := a.streaming
	if expected := strings.TrimSpace(in.ExpectedTurnID); expected != "" {
		if turn == nil || !a.streaming || turn.RequestID != expected {
			a.emit.CancelResult(in.RequestID, true, false, "", "")
			return
		}
		cancelled = true
	}
	a.emit.CancelResult(in.RequestID, true, cancelled, "", "")
	if cancelled {
		a.sendAbort()
	}
}

func (a *Adapter) sendAbort() {
	_, _ = a.request("abort", 10*time.Second, map[string]any{"type": "abort"}, nil, nil)
}

// ---------------------------------------------------------------------------
// lifecycle
// ---------------------------------------------------------------------------

func (a *Adapter) handleInitResponse(rec *rpcRecord) {
	if rec.Success == nil || !*rec.Success {
		a.fatal("PI_INIT_FAILED", "pi get_state failed: "+a.sanitize(responseError(rec)))
		return
	}
	var st getStateData
	if err := json.Unmarshal(rec.Data, &st); err != nil {
		a.fatal("PI_INIT_BAD_RESPONSE", "cannot parse get_state data: "+err.Error())
		return
	}
	if st.SessionID == "" {
		a.fatal("PI_INIT_NO_SESSION", "pi get_state returned no sessionId")
		return
	}
	a.sessionID = st.SessionID
	a.sessionFile = st.SessionFile
	a.modelID = st.Model.ID
	a.providerID = st.Model.Provider
	if a.modelID == "" {
		a.modelID = a.cfg.Model
	}
	if a.providerID == "" {
		a.providerID = a.cfg.Provider
	}
	a.persistSessionHint()
	a.ready = true
	a.logf("ready sessionId=%s model=%s provider=%s", a.sessionID, a.modelID, a.providerID)
	a.emit.Ready(adapterutil.ReadyFrame{
		Runtime:   Name,
		SessionID: a.sessionID,
		Resumed:   strings.TrimSpace(a.cfg.SessionID) != "",
		Model:     a.modelID,
		Provider:  a.providerID,
	})
	queued := a.queue
	a.queue = nil
	for _, in := range queued {
		a.handleInbound(in)
	}
}

func (a *Adapter) onChildExit(err error) {
	a.childDown = true
	if a.shutdownStarted {
		return
	}
	message := "pi process exited unexpectedly"
	if err != nil {
		message += ": " + err.Error()
	}
	if tail := strings.TrimSpace(a.sanitize(a.stderrTail.String())); tail != "" {
		message += "; stderr tail: " + adapterutil.Truncate(tail, 800)
	}
	fatalErr := adapterutil.Truncate(message, 3000)
	a.emit.ErrorEvent("RUNTIME_EXITED", fatalErr)
	a.emit.Fatal("PI_EXITED", fatalErr)
	a.finish(1, "PI_EXITED: "+fatalErr)
}

// killAgentProcess force-kills the pi agent process tree (panic containment and
// manager stop watchdog).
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

func (a *Adapter) stopChild() {
	if a.childDown {
		return
	}
	if a.stdin != nil {
		_ = a.stdin.Close()
		a.stdin = nil
	}
	select {
	case <-a.childExit:
		a.childDown = true
		return
	case <-time.After(childShutdowngrace):
	}
	if a.cmd != nil && a.cmd.Process != nil {
		_ = syscall.Kill(-a.cmd.Process.Pid, syscall.SIGTERM)
		_ = a.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-a.childExit:
		a.childDown = true
		return
	case <-time.After(2 * time.Second):
	}
	if a.cmd != nil && a.cmd.Process != nil {
		_ = syscall.Kill(-a.cmd.Process.Pid, syscall.SIGKILL)
		_ = a.cmd.Process.Kill()
	}
	select {
	case <-a.childExit:
		a.childDown = true
	case <-time.After(time.Second):
	}
}

func (a *Adapter) fatal(code, message string) {
	a.emit.Fatal(code, adapterutil.Truncate(a.sanitize(message), 3000))
	a.finish(1, code+": "+message)
}

func (a *Adapter) finish(code int, fatalMessage string) {
	if a.finished {
		return
	}
	a.finished = true
	a.exitCode = code
	a.fatalMsg = fatalMessage
	a.shutdownStarted = true
	close(a.ensureClosedCh())
	if a.turns != nil {
		a.turns.StopDispatching()
		a.turns.StopTurnTimer()
	}
	for id, call := range a.pending {
		if call.timer != nil {
			call.timer.Stop()
		}
		delete(a.pending, id)
	}
	a.stopChild()
}

func (a *Adapter) shutdown(code int) { a.finish(code, "") }

func (a *Adapter) loop(ctx context.Context, initTimer *time.Timer) {
	initID, err := a.request("init", 0, map[string]any{"type": "get_state"}, a.handleInitResponse, nil)
	if err != nil {
		a.fatal("PI_WRITE_FAILED", "cannot send get_state: "+err.Error())
		return
	}
	a.initID = initID
	for !a.finished {
		select {
		case rec := <-a.records:
			a.handleRecord(rec)
		case err := <-a.readErrs:
			a.fatal("RUNTIME_READ_FAILED", err.Error())
		case in := <-a.cmds:
			a.handleInbound(in)
		case err := <-a.childExit:
			a.childDown = true
			a.onChildExit(err)
		case <-a.turns.TimeoutChan():
			a.onTurnTimeout()
		case msg := <-a.timeouts:
			switch msg.kind {
			case "init":
				a.fatal("PI_INIT_TIMEOUT", fmt.Sprintf("pi did not answer get_state within %s", initTimeout))
			case "response":
				a.onResponseTimeout(msg.id)
			}
		case <-ctx.Done():
			a.shutdown(0)
		}
		if a.ready && initTimer != nil {
			initTimer.Stop()
			initTimer = nil
		}
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func (a *Adapter) sanitize(s string) string {
	s = adapterutil.Truncate(s, 1200)
	if credential := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")); credential != "" {
		s = strings.ReplaceAll(s, credential, "[REDACTED]")
	}
	return s
}

func disposition(rec *rpcRecord) string {
	if len(rec.Data) == 0 {
		return ""
	}
	var data struct {
		Disposition string `json:"disposition"`
	}
	if err := json.Unmarshal(rec.Data, &data); err != nil {
		return ""
	}
	return data.Disposition
}

func responseError(rec *rpcRecord) string {
	if rec.Error != "" {
		return rec.Error
	}
	return "pi rejected the command"
}

func assistantText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return ""
	}
	if len(message.Content) == 0 {
		return ""
	}
	var plain string
	if err := json.Unmarshal(message.Content, &plain); err == nil {
		return plain
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(message.Content, &blocks); err != nil {
		return ""
	}
	var b strings.Builder
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}
