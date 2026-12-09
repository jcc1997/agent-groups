// Command adapter is the S2 spike adapter for Claude Code.
//
// It implements the hub<->adapter contract in spike/stage2/s2/CONTRACT.md:
// newline-delimited JSON on stdin (hub -> adapter) and stdout (adapter -> hub).
//
// The adapter drives one long-lived `claude` CLI process in stream-json print
// mode:
//
//	claude -p --input-format stream-json --output-format stream-json --verbose ...
//
// User messages are piped into the same process, so the conversation stays
// alive without paying --resume reload cost on every turn. If the CLI process
// dies, the adapter respawns it lazily on the next send, using --resume
// <sessionId> when a transcript is known to exist.
//
// A turn is a pure text completion: built-in tools are disabled (--tools "")
// and MCP servers are ignored (--strict-mcp-config); permissions are
// non-interactive (--permission-mode dontAsk).
//
// Capabilities: followup=true, steer=true, resume=true, cancel=true (best
// effort: kill the CLI and resume on the next turn), approval=false.
//
// Steering: a user message written into the CLI while a turn is in flight is
// injected by Claude Code at the next step boundary of that same turn (it
// does not abort a running tool call; the turn still ends with one result).
// Mid-turn mode=steer is therefore forwarded to the CLI stdin immediately,
// while mid-turn mode=followup is queued by the adapter and runs as its own
// next turn (never silently converted into a steer).
//
// This is spike code, not product code. It is stdlib-only on purpose.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	adapterName    = "claude-stream-json"
	adapterVersion = "0.2.0"

	defaultModel = "haiku"

	// defaultTurnTimeout is deliberately below the 180s contract cap so the
	// adapter can emit error + turn.end before a supervising smoke timeout fires.
	defaultTurnTimeout = 175 * time.Second
	maxTurnTimeout     = 180 * time.Second

	// startupGrace is how long we watch for an immediate CLI death before
	// declaring the runtime ready. Resuming a session gets a longer grace
	// because the CLI validates the session id on startup and exits with
	// "No conversation found" when it is gone.
	startupGrace       = 250 * time.Millisecond
	resumeStartupGrace = 1200 * time.Millisecond

	// shutdownGrace is how long we wait for the CLI to exit after stdin EOF
	// before escalating to SIGTERM/SIGKILL.
	shutdownGrace = 2 * time.Second

	maxQueuedSends = 8
	maxStderrTail  = 8 * 1024
)

// Config mirrors the adapter config JSON described by the contract, plus two
// optional spike-only fields (claudeBin, turnTimeoutMs).
type Config struct {
	AgentID       string  `json:"agentId"`
	Runtime       string  `json:"runtime"`
	Provider      string  `json:"provider"`
	Model         string  `json:"model"`
	Cwd           string  `json:"cwd"`
	SessionID     *string `json:"sessionId"`
	ClaudeBin     string  `json:"claudeBin,omitempty"`
	TurnTimeoutMs int     `json:"turnTimeoutMs,omitempty"`

	// Optional tool exposure. Default (empty Tools) is a pure text turn:
	// --tools "" plus --strict-mcp-config. Tests that need a multi-step turn
	// (e.g. a long Bash sleep) set Tools/AllowedTools explicitly.
	Tools          []string `json:"tools,omitempty"`
	AllowedTools   []string `json:"allowedTools,omitempty"`
	PermissionMode string   `json:"permissionMode,omitempty"`
}

type capabilities struct {
	Followup bool `json:"followup"`
	Steer    bool `json:"steer"`
	Resume   bool `json:"resume"`
	Cancel   bool `json:"cancel"`
}

var adapterCapabilities = capabilities{
	Followup: true,
	Steer:    true,
	Resume:   true,
	Cancel:   true,
}

// hubCommand is a command received from the hub on stdin.
type hubCommand struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Text      string `json:"text"`
	Mode      string `json:"mode"`
}

// claudeEvent is the subset of Claude Code stream-json output the adapter
// understands. Unknown fields and unknown event types are ignored.
type claudeEvent struct {
	Type              string   `json:"type"`
	Subtype           string   `json:"subtype"`
	SessionID         string   `json:"session_id"`
	Result            *string  `json:"result"`
	IsError           bool     `json:"is_error"`
	TerminalReason    string   `json:"terminal_reason"`
	DurationMs        int64    `json:"duration_ms"`
	TotalCostUSD      *float64 `json:"total_cost_usd"`
	APIErrorStatus    *int     `json:"api_error_status"`
	Errors            []string `json:"errors"`
	NumTurns          int      `json:"num_turns"`
	ClaudeCodeVersion string   `json:"claude_code_version"`
	Message           *struct {
		Content []claudeContentBlock `json:"content"`
	} `json:"message"`
}

type claudeContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type procExitEvent struct {
	gen    int
	err    error
	stderr string
}

type turnState struct {
	requestID     string
	startedAt     time.Time
	timer         *time.Timer
	textSeen      bool
	steerCount    int
	pendingSteers []string
	implicit      bool
}

// queuedSend is a send accepted while another turn is running; it is applied
// as its own follow-up turn once the current turn ends.
type queuedSend struct {
	cmd       hubCommand
	appliedAs string
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func newTailBuffer(max int) *tailBuffer { return &tailBuffer{max: max} }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if n >= t.max {
		t.buf.Reset()
		t.buf.Write(p[n-t.max:])
		return n, nil
	}
	if t.buf.Len()+n > t.max {
		drop := t.buf.Len() + n - t.max
		keep := append([]byte(nil), t.buf.Bytes()[drop:]...)
		t.buf.Reset()
		t.buf.Write(keep)
	}
	t.buf.Write(p)
	return n, nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

// procHandle is one running `claude` CLI process.
type procHandle struct {
	gen    int
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *tailBuffer
	done   chan struct{}
	once   sync.Once
}

func (p *procHandle) finish() { p.once.Do(func() { close(p.done) }) }

func (p *procHandle) signal(sig syscall.Signal) {
	if p.cmd.Process == nil {
		return
	}
	// The CLI is started in its own process group; signal the group and the
	// leader. Errors are ignored: the process may already be gone.
	_ = syscall.Kill(-p.cmd.Process.Pid, sig)
	_ = p.cmd.Process.Signal(sig)
}

// stopAsync closes stdin (graceful in stream-json print mode) and escalates to
// SIGTERM/SIGKILL in the background.
func (p *procHandle) stopAsync(grace time.Duration) {
	_ = p.stdin.Close()
	go func() {
		select {
		case <-p.done:
			return
		case <-time.After(grace):
		}
		p.signal(syscall.SIGTERM)
		select {
		case <-p.done:
			return
		case <-time.After(2 * time.Second):
		}
		p.signal(syscall.SIGKILL)
	}()
}

type adapter struct {
	cfg             Config
	bin             string
	cwd             string
	sessionID       string
	resumeNext      bool
	persisted       bool
	sawRuntime      bool
	lastSpawnResume bool
	turnTimeout     time.Duration

	out    *bufio.Writer
	outErr error

	hubLines    chan []byte
	claudeLines chan []byte
	procExits   chan procExitEvent
	hubEOF      chan struct{}
	closed      chan struct{}
	sigCh       chan os.Signal

	proc         *procHandle
	gen          int
	turn         *turnState
	queue        []queuedSend
	orphanSteers []string
	stopping     bool
}

func newAdapter(cfg Config, bin, cwd, sessionID string, resumeNext bool, turnTimeout time.Duration) *adapter {
	a := &adapter{
		cfg:         cfg,
		bin:         bin,
		cwd:         cwd,
		sessionID:   sessionID,
		resumeNext:  resumeNext,
		turnTimeout: turnTimeout,
		out:         bufio.NewWriterSize(os.Stdout, 64*1024),
		hubLines:    make(chan []byte, 64),
		claudeLines: make(chan []byte, 1024),
		procExits:   make(chan procExitEvent, 4),
		hubEOF:      make(chan struct{}),
		closed:      make(chan struct{}),
		sigCh:       make(chan os.Signal, 2),
	}
	signal.Notify(a.sigCh, syscall.SIGTERM, syscall.SIGINT)
	return a
}

func main() {
	configPath := flag.String("config", "", "path to adapter config JSON")
	showVersion := flag.Bool("version", false, "print adapter version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("%s %s\n", adapterName, adapterVersion)
		return
	}
	if strings.TrimSpace(*configPath) == "" {
		fmt.Fprintln(os.Stderr, "usage: adapter --config <config.json>")
		os.Exit(2)
	}

	raw, err := os.ReadFile(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read config %s: %v\n", *configPath, err)
		os.Exit(2)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "parse config %s: %v\n", *configPath, err)
		os.Exit(2)
	}
	if cfg.Runtime != "" && !strings.EqualFold(cfg.Runtime, "claude") {
		fmt.Fprintf(os.Stderr, "unsupported runtime %q: this adapter drives claude only\n", cfg.Runtime)
		os.Exit(2)
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		cfg.Model = defaultModel
	}

	cwd, err := resolveCwd(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve cwd: %v\n", err)
		os.Exit(2)
	}
	bin, err := resolveClaudeBin(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve claude binary: %v\n", err)
		os.Exit(2)
	}

	sessionID := ""
	resumeNext := false
	if cfg.SessionID != nil {
		if s := strings.TrimSpace(*cfg.SessionID); s != "" {
			sessionID = s
			resumeNext = true
		}
	}
	if sessionID == "" {
		id, err := newUUID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "generate session id: %v\n", err)
			os.Exit(2)
		}
		sessionID = id
	}

	turnTimeout := defaultTurnTimeout
	if cfg.TurnTimeoutMs > 0 {
		turnTimeout = time.Duration(cfg.TurnTimeoutMs) * time.Millisecond
	}
	if turnTimeout <= 0 || turnTimeout > maxTurnTimeout {
		turnTimeout = defaultTurnTimeout
	}

	a := newAdapter(cfg, bin, cwd, sessionID, resumeNext, turnTimeout)
	a.logf("start %s v%s model=%s session=%s cwd=%s timeout=%s tools=%v", adapterName, adapterVersion, cfg.Model, sessionID, cwd, turnTimeout, cfg.Tools)

	a.checkAuth()
	if err := a.spawn(); err != nil {
		a.fatalExit("RUNTIME_UNAVAILABLE", err.Error())
	}
	a.waitStartup()
	a.emitReady()
	a.run()
}

// checkAuth is a best-effort preflight so `ready` means "the CLI is installed
// and authenticated". If `claude auth status` is unavailable (older CLI), the
// adapter continues and lets the first turn surface any auth problem.
func (a *adapter) checkAuth() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.bin, "auth", "status")
	cmd.Dir = a.cwd
	out, err := cmd.Output()
	if err != nil {
		a.logf("auth preflight unavailable, continuing: %v", err)
		return
	}
	var status struct {
		LoggedIn     bool   `json:"loggedIn"`
		AuthMethod   string `json:"authMethod"`
		APIKeySource string `json:"apiKeySource"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		a.logf("auth preflight: unparsable output, continuing")
		return
	}
	a.logf("auth preflight: loggedIn=%v authMethod=%s", status.LoggedIn, status.AuthMethod)
	if !status.LoggedIn {
		a.fatalExit("AUTH_REQUIRED", "claude CLI reports loggedIn=false; run `claude auth login`")
	}
}

// spawn starts the long-lived CLI process. It is one process per adapter
// lifetime unless the CLI dies, in which case the next send respawns it.
func (a *adapter) spawn() error {
	a.gen++
	gen := a.gen
	// Prefer --resume when a transcript exists: launching with --session-id for
	// an already-persisted session would collide, while --resume for a missing
	// one fails with "No conversation found". A killed turn may have written a
	// partial transcript, so checking the file beats in-memory bookkeeping.
	useResume := a.resumeNext || a.persisted || a.transcriptExists()

	permissionMode := strings.TrimSpace(a.cfg.PermissionMode)
	if permissionMode == "" {
		permissionMode = "dontAsk"
	}
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--model", a.cfg.Model,
		"--permission-mode", permissionMode,
	}
	if len(a.cfg.Tools) == 0 {
		// Default: no built-in tools -> a turn is a pure text completion.
		args = append(args, "--tools", "")
	} else {
		args = append(args, "--tools")
		args = append(args, a.cfg.Tools...)
	}
	if len(a.cfg.AllowedTools) > 0 {
		args = append(args, "--allowedTools")
		args = append(args, a.cfg.AllowedTools...)
	}
	// Ignore user MCP servers in every mode: a spike turn must not depend on
	// (or pay for) unrelated MCP endpoints.
	args = append(args, "--strict-mcp-config")
	if useResume {
		args = append(args, "--resume", a.sessionID)
	} else {
		args = append(args, "--session-id", a.sessionID)
	}

	cmd := exec.Command(a.bin, args...)
	cmd.Dir = a.cwd
	cmd.Env = os.Environ()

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
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", a.bin, err)
	}
	a.resumeNext = false
	a.lastSpawnResume = useResume

	p := &procHandle{
		gen:    gen,
		cmd:    cmd,
		stdin:  stdin,
		stderr: newTailBuffer(maxStderrTail),
		done:   make(chan struct{}),
	}
	a.proc = p
	mode := "fresh"
	if useResume {
		mode = "resume"
	}
	a.logf("spawned claude pid=%d mode=%s session=%s", cmd.Process.Pid, mode, a.sessionID)

	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); a.pumpClaudeStdout(p, stdout) }()
	go func() { defer readers.Done(); a.pumpClaudeStderr(p, stderr) }()
	go func() {
		// Wait only after both pipes reached EOF; calling Wait earlier can
		// close the pipes and lose the final `result` line.
		readers.Wait()
		waitErr := cmd.Wait()
		p.finish()
		ev := procExitEvent{gen: gen, err: waitErr, stderr: p.stderr.String()}
		select {
		case a.procExits <- ev:
		case <-a.closed:
		}
	}()
	return nil
}

func (a *adapter) pumpClaudeStdout(p *procHandle, r io.Reader) {
	br := bufio.NewReaderSize(r, 256*1024)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			select {
			case a.claudeLines <- trimmed:
			case <-a.closed:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *adapter) pumpClaudeStderr(p *procHandle, r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			_, _ = p.stderr.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (a *adapter) pumpHub(r io.Reader) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			select {
			case a.hubLines <- trimmed:
			case <-a.closed:
				return
			}
		}
		if err != nil {
			select {
			case <-a.closed:
			default:
				close(a.hubEOF)
			}
			return
		}
	}
}

// waitStartup catches a CLI that dies immediately (bad flag, broken wrapper,
// failed resume) before we claim ready.
func (a *adapter) waitStartup() {
	grace := startupGrace
	if a.lastSpawnResume {
		grace = resumeStartupGrace
	}
	select {
	case ev := <-a.procExits:
		detail := a.describeExit(ev)
		if isMissingSession(detail) {
			a.fatalExit("RESUME_FAILED", "configured sessionId cannot be resumed: "+detail)
		}
		a.fatalExit("RUNTIME_EXITED", "claude exited during startup: "+detail)
	case <-time.After(grace):
	}
}

func (a *adapter) run() {
	go a.pumpHub(os.Stdin)
	for {
		var turnC <-chan time.Time
		if a.turn != nil && a.turn.timer != nil {
			turnC = a.turn.timer.C
		}
		select {
		case line := <-a.hubLines:
			a.handleHubLine(line)
		case <-a.hubEOF:
			a.shutdown(0)
		case line := <-a.claudeLines:
			a.handleClaudeLine(line)
		case ev := <-a.procExits:
			a.handleProcExit(ev)
		case <-turnC:
			a.handleTurnTimeout()
		case <-a.sigCh:
			a.shutdown(0)
		}
		if a.outErr != nil {
			a.shutdown(0)
		}
	}
}

func (a *adapter) handleHubLine(line []byte) {
	var cmd hubCommand
	if err := json.Unmarshal(line, &cmd); err != nil {
		a.logf("ignoring non-JSON hub line: %s", truncate(redact(string(line)), 200))
		return
	}
	switch strings.ToLower(strings.TrimSpace(cmd.Type)) {
	case "send":
		a.handleSend(cmd)
	case "stop":
		a.shutdown(0)
	case "cancel", "interrupt":
		a.handleCancel(cmd)
	default:
		a.logf("ignoring unknown hub command type=%q", cmd.Type)
	}
}

func (a *adapter) handleSend(cmd hubCommand) {
	mode := strings.ToLower(strings.TrimSpace(cmd.Mode))
	switch mode {
	case "", "followup", "steer":
	default:
		// Contract: never silently downgrade an unsupported mode.
		a.emitSendResult(cmd.RequestID, false, false, "",
			"UNSUPPORTED_MODE", fmt.Sprintf("mode %q is not supported by the claude adapter", mode))
		return
	}
	if strings.TrimSpace(cmd.Text) == "" {
		a.emitSendResult(cmd.RequestID, false, false, "", "INVALID_ARGUMENT", "send.text must not be empty")
		return
	}

	// Mid-turn steer: forward the user message into the running CLI turn right
	// away. Claude Code injects it at the next step boundary of the same turn
	// (running tool calls are not aborted; the turn still ends with one
	// result). Do not queue it and do not downgrade it.
	if mode == "steer" && a.turn != nil && a.proc != nil {
		if a.injectSteer(cmd) {
			return
		}
		// Injection failed (broken pipe): fall through to a queued follow-up.
	}

	if a.turn != nil || len(a.queue) > 0 {
		if len(a.queue) >= maxQueuedSends {
			a.emitSendResult(cmd.RequestID, false, false, "", "QUEUE_FULL",
				"too many queued sends; wait for the current turn to finish")
			return
		}
		// Mid-turn followup (and a steer that arrives while idle): queue it as
		// its own next turn. Never silently turn a followup into a steer.
		a.queue = append(a.queue, queuedSend{cmd: cmd, appliedAs: "followup"})
		a.logf("queued send %s appliedAs=followup", cmd.RequestID)
		a.emitSendResult(cmd.RequestID, true, true, "followup", "", "")
		return
	}
	// Idle: followup and steer both start a fresh turn. Platform layers should
	// not ask for steer while idle, so report it as applied-as-followup.
	a.startTurn(cmd, "followup")
}

// injectSteer writes a user message into the in-flight CLI turn.
func (a *adapter) injectSteer(cmd hubCommand) bool {
	line, err := userMessageLine(cmd.Text)
	if err != nil {
		a.emitSendResult(cmd.RequestID, false, false, "", "INTERNAL_ERROR", "encode steer message: "+err.Error())
		return true
	}
	if _, err := a.proc.stdin.Write(append(line, '\n')); err != nil {
		a.logf("steer %s write failed: %v", cmd.RequestID, err)
		return false
	}
	a.turn.pendingSteers = append(a.turn.pendingSteers, cmd.RequestID)
	a.turn.steerCount++
	a.logf("steer %s injected into running turn %s", cmd.RequestID, a.turn.requestID)
	a.emitSendResult(cmd.RequestID, true, true, "steer", "", "")
	return true
}

// startTurn writes one user message into the CLI and opens a turn.
func (a *adapter) startTurn(cmd hubCommand, appliedAs string) {
	if a.proc == nil {
		if err := a.spawn(); err != nil {
			a.emitSendResult(cmd.RequestID, false, false, "", "RUNTIME_UNAVAILABLE", err.Error())
			a.logf("respawn failed: %v", err)
			return
		}
	}
	line, err := userMessageLine(cmd.Text)
	if err != nil {
		a.emitSendResult(cmd.RequestID, false, false, "", "INTERNAL_ERROR", "encode user message: "+err.Error())
		return
	}
	if _, err := a.proc.stdin.Write(append(line, '\n')); err != nil {
		a.dropCurrentProc()
		a.emitSendResult(cmd.RequestID, false, false, "", "WRITE_FAILED", "write to claude stdin: "+err.Error())
		return
	}

	a.orphanSteers = nil // steer ids of finished turns can no longer produce events
	a.turn = &turnState{
		requestID: cmd.RequestID,
		startedAt: time.Now(),
		timer:     time.NewTimer(a.turnTimeout),
	}
	a.emitSendResult(cmd.RequestID, true, true, appliedAs, "", "")
	a.emitEvent("turn.start", map[string]any{"requestId": cmd.RequestID})
}

func (a *adapter) dispatchNextQueued() {
	for a.turn == nil && len(a.queue) > 0 {
		next := a.queue[0]
		a.queue = a.queue[1:]
		a.startTurn(next.cmd, next.appliedAs)
	}
}

func (a *adapter) handleCancel(cmd hubCommand) {
	active := a.turn != nil
	if cmd.RequestID != "" {
		a.emitSendResult(cmd.RequestID, true, active, "", "", "")
	}
	if !active {
		return
	}
	a.dropCurrentProc()
	a.finishTurn("cancelled", nil, "")
}

func (a *adapter) handleClaudeLine(line []byte) {
	var ev claudeEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		a.logf("ignoring non-JSON claude output: %s", truncate(redact(string(line)), 200))
		return
	}
	a.sawRuntime = true
	switch ev.Type {
	case "system":
		if ev.Subtype == "init" {
			if ev.SessionID != "" && ev.SessionID != a.sessionID {
				a.logf("claude session_id=%s (configured %s)", ev.SessionID, a.sessionID)
				a.sessionID = ev.SessionID
			}
			if ev.ClaudeCodeVersion != "" {
				a.logf("claude_code_version=%s", ev.ClaudeCodeVersion)
			}
		}
	case "assistant":
		if a.turn == nil {
			a.beginImplicitTurn()
		}
		if a.turn == nil || ev.Message == nil {
			return
		}
		for _, block := range ev.Message.Content {
			if block.Type != "text" || block.Text == "" {
				continue
			}
			a.turn.textSeen = true
			a.emitEvent("text", map[string]any{"text": block.Text})
		}
	case "result":
		a.handleClaudeResult(&ev)
	case "user", "stream_event":
		// Tool results / partial message chunks: not used by this adapter.
	default:
		// Unknown event types are ignored on purpose (forward compatible).
	}
}

// beginImplicitTurn materialises a turn that Claude Code started on its own
// from a steer message written just as the previous turn ended. It keeps the
// contract promise that every accepted send eventually gets a turn.end.
func (a *adapter) beginImplicitTurn() {
	if a.turn != nil || len(a.orphanSteers) == 0 {
		return
	}
	id := a.orphanSteers[0]
	a.orphanSteers = a.orphanSteers[1:]
	a.turn = &turnState{
		requestID: id,
		startedAt: time.Now(),
		timer:     time.NewTimer(a.turnTimeout),
		implicit:  true,
	}
	a.logf("steer %s started its own turn (previous turn had already ended)", id)
	a.emitEvent("turn.start", map[string]any{"requestId": id})
}

func (a *adapter) handleClaudeResult(ev *claudeEvent) {
	if a.turn == nil {
		// A steer written just as the previous turn ended can start its own
		// turn inside the CLI; report it instead of dropping its result.
		a.beginImplicitTurn()
	}
	if a.turn == nil {
		// Stray result (e.g. after a cancel/timeout killed the turn): ignore.
		return
	}
	a.logf("claude result subtype=%s is_error=%v terminal_reason=%s duration_ms=%d cost_usd=%s",
		ev.Subtype, ev.IsError, ev.TerminalReason, ev.DurationMs, formatCost(ev.TotalCostUSD))

	if ev.IsError {
		message := ""
		if ev.Result != nil {
			message = *ev.Result
		}
		if strings.TrimSpace(message) == "" && len(ev.Errors) > 0 {
			message = strings.Join(ev.Errors, "; ")
		}
		if strings.TrimSpace(message) == "" && ev.APIErrorStatus != nil {
			message = fmt.Sprintf("api error status %d", *ev.APIErrorStatus)
		}
		code := strings.TrimSpace(ev.Subtype)
		if code == "" {
			code = "RUNTIME_ERROR"
		}

		// A resumed session that no longer exists is unrecoverable for this
		// adapter instance: surface it as fatal so the hub can spawn a fresh one.
		if isMissingSession(message) {
			a.finishTurn("error", map[string]any{"code": "RESUME_FAILED", "message": truncate(redact(message), 2000)}, "")
			a.fatalExit("RESUME_FAILED", "configured sessionId cannot be resumed: "+message)
		}
		a.finishTurn("error", map[string]any{"code": code, "message": truncate(redact(message), 2000)}, "")
		return
	}

	reason := "completed"
	switch strings.ToLower(ev.TerminalReason) {
	case "max_turns":
		reason = "max_turns"
	case "interrupted", "interrupt", "cancelled", "canceled", "aborted":
		reason = "cancelled"
	}
	fallback := ""
	if !a.turn.textSeen && ev.Result != nil {
		// Normally assistant text blocks are already streamed; keep this as a
		// safety net so a turn never ends without its text reaching the hub.
		fallback = *ev.Result
	}
	a.finishTurn(reason, nil, fallback)
}

func (a *adapter) finishTurn(reason string, errInfo map[string]any, fallbackText string) {
	t := a.turn
	if t == nil {
		return
	}
	if t.timer != nil {
		if !t.timer.Stop() {
			select {
			case <-t.timer.C:
			default:
			}
		}
	}
	a.turn = nil
	// A session transcript only exists once the runtime produced output for a
	// turn; only then can a respawn use --resume instead of --session-id.
	if a.sawRuntime {
		a.persisted = true
	}
	if len(t.pendingSteers) > 0 {
		// Steers are normally injected into this turn. Keep the ids around for
		// the race where the CLI had already ended the turn and applied the
		// message as a fresh turn of its own (see beginImplicitTurn).
		a.orphanSteers = append(a.orphanSteers, t.pendingSteers...)
		if len(a.orphanSteers) > maxQueuedSends {
			a.orphanSteers = a.orphanSteers[len(a.orphanSteers)-maxQueuedSends:]
		}
	}

	if fallbackText != "" && !t.textSeen {
		a.emitEvent("text", map[string]any{"text": fallbackText})
	}
	if errInfo != nil {
		a.emitEvent("error", errInfo)
	}
	data := map[string]any{
		"reason":     reason,
		"requestId":  t.requestID,
		"durationMs": time.Since(t.startedAt).Milliseconds(),
	}
	if t.steerCount > 0 {
		data["steers"] = t.steerCount
	}
	a.emitEvent("turn.end", data)
	a.logf("turn %s finished reason=%s duration_ms=%d", t.requestID, reason, time.Since(t.startedAt).Milliseconds())

	a.dispatchNextQueued()
}

func (a *adapter) handleTurnTimeout() {
	if a.turn == nil {
		return
	}
	a.logf("turn %s exceeded %s, killing claude", a.turn.requestID, a.turnTimeout)
	a.dropCurrentProc()
	a.finishTurn("timeout", map[string]any{
		"code":    "TURN_TIMEOUT",
		"message": fmt.Sprintf("turn exceeded %s", a.turnTimeout),
	}, "")
}

func (a *adapter) handleProcExit(ev procExitEvent) {
	if a.proc == nil || ev.gen != a.proc.gen {
		return // stale exit from a process we already abandoned
	}
	// The exit event is only sent after both stdout/stderr hit EOF, i.e. every
	// stdout line this process produced is already buffered on claudeLines.
	// Drain them first: the final `result` event usually explains the exit
	// (e.g. a session that cannot be resumed) and must not lose to the select
	// race against the exit event.
	hadTurn := a.turn != nil
	draining := true
	for draining {
		select {
		case line := <-a.claudeLines:
			a.handleClaudeLine(line)
		default:
			draining = false
		}
	}
	if a.proc == nil || ev.gen != a.proc.gen {
		return // a drained line exited fatally or already respawned the CLI
	}
	a.proc = nil
	detail := a.describeExit(ev)
	a.logf("claude exited: %s", detail)

	switch {
	case a.turn != nil:
		a.finishTurn("error", map[string]any{"code": "RUNTIME_EXIT", "message": detail}, "")
	case hadTurn:
		// The turn was completed/errored by a drained `result`; the CLI then
		// exited on its own. Stay alive: the next send respawns with --resume.
		a.logf("claude exited after finishing the turn; will respawn on next send")
	default:
		if isMissingSession(detail) {
			a.fatalExit("RESUME_FAILED", "configured sessionId cannot be resumed: "+detail)
		}
		a.fatalExit("RUNTIME_EXITED", "claude exited outside an active turn: "+detail)
	}
}

func (a *adapter) dropCurrentProc() {
	if a.proc == nil {
		return
	}
	p := a.proc
	a.proc = nil
	p.stopAsync(shutdownGrace)
}

func (a *adapter) describeExit(ev procExitEvent) string {
	parts := make([]string, 0, 2)
	if ev.err != nil {
		parts = append(parts, "wait="+ev.err.Error())
	}
	if tail := strings.TrimSpace(redact(ev.stderr)); tail != "" {
		parts = append(parts, "stderr="+truncate(tail, 800))
	}
	if len(parts) == 0 {
		return "exit status 0"
	}
	return strings.Join(parts, "; ")
}

func (a *adapter) emitReady() {
	a.writeOut(map[string]any{
		"type":           "ready",
		"runtime":        "claude",
		"adapter":        adapterName,
		"adapterVersion": adapterVersion,
		"sessionId":      a.sessionID,
		"capabilities":   adapterCapabilities,
		"model":          a.cfg.Model,
		"provider":       a.cfg.Provider,
		"agentId":        a.cfg.AgentID,
		"turnTimeoutMs":  a.turnTimeout.Milliseconds(),
	})
}

func (a *adapter) emitSendResult(requestID string, ok, applied bool, appliedAs, code, message string) {
	msg := map[string]any{
		"type":      "send_result",
		"requestId": requestID,
		"ok":        ok,
		"applied":   applied,
	}
	if appliedAs != "" {
		// "steer" = written into the running turn; "followup" = queued/new turn.
		msg["appliedAs"] = appliedAs
	}
	if code != "" {
		msg["error"] = map[string]any{"code": code, "message": truncate(redact(message), 2000)}
	}
	a.writeOut(msg)
}

func (a *adapter) emitEvent(name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	a.writeOut(map[string]any{"type": "event", "event": name, "data": data})
}

func (a *adapter) fatalExit(code, message string) {
	a.writeOut(map[string]any{
		"type":  "fatal",
		"error": map[string]any{"code": code, "message": truncate(redact(message), 2000)},
	})
	a.logf("fatal %s: %s", code, message)
	if a.proc != nil {
		a.proc.stopAsync(shutdownGrace)
	}
	_ = a.out.Flush()
	os.Exit(1)
}

func (a *adapter) shutdown(code int) {
	if a.stopping {
		os.Exit(code)
	}
	a.stopping = true
	close(a.closed)
	if a.proc != nil {
		p := a.proc
		a.proc = nil
		_ = p.stdin.Close() // stream-json print mode exits 0 on stdin EOF
		select {
		case <-p.done:
		case <-time.After(shutdownGrace):
			p.signal(syscall.SIGTERM)
			select {
			case <-p.done:
			case <-time.After(time.Second):
				p.signal(syscall.SIGKILL)
			}
		}
	}
	_ = a.out.Flush()
	os.Exit(code)
}

func (a *adapter) writeOut(payload map[string]any) {
	if a.outErr != nil {
		return
	}
	line, err := encodeJSONLine(payload)
	if err != nil {
		a.outErr = err
		return
	}
	if _, err := a.out.Write(line); err != nil {
		a.outErr = err
		return
	}
	if err := a.out.WriteByte('\n'); err != nil {
		a.outErr = err
		return
	}
	if err := a.out.Flush(); err != nil {
		a.outErr = err
	}
}

func (a *adapter) logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[claude-adapter] "+format+"\n", args...)
}

func userMessageLine(text string) ([]byte, error) {
	payload := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "text", "text": text}},
		},
	}
	return encodeJSONLine(payload)
}

func encodeJSONLine(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func resolveCwd(cfg Config) (string, error) {
	cwd := strings.TrimSpace(cfg.Cwd)
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		cwd = wd
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("stat %s: %w", abs, err)
		}
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return "", fmt.Errorf("create cwd %s: %w", abs, err)
		}
		return abs, nil
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cwd %s is not a directory", abs)
	}
	return abs, nil
}

func resolveClaudeBin(cfg Config) (string, error) {
	candidates := make([]string, 0, 6)
	if v := strings.TrimSpace(cfg.ClaudeBin); v != "" {
		candidates = append(candidates, v)
	}
	if v := strings.TrimSpace(os.Getenv("S2_CLAUDE_BIN")); v != "" {
		candidates = append(candidates, v)
	}
	if p, err := exec.LookPath("claude"); err == nil {
		candidates = append(candidates, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "claude"))
	}
	candidates = append(candidates,
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
	)
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		abs, err := filepath.Abs(cand)
		if err != nil {
			abs = cand
		}
		return abs, nil
	}
	return "", errors.New("claude CLI not found: set config.claudeBin or S2_CLAUDE_BIN, or put claude on PATH")
}

// transcriptPath returns the Claude Code transcript file for the current
// session. Claude Code stores sessions under
// ~/.claude/projects/<slug>/<session-id>.jsonl where <slug> is the resolved
// cwd with every non-alphanumeric character replaced by '-'.
func (a *adapter) transcriptPath() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	cwd := a.cwd
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	return filepath.Join(home, ".claude", "projects", projectSlug(cwd), a.sessionID+".jsonl"), true
}

func projectSlug(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func (a *adapter) transcriptExists() bool {
	path, ok := a.transcriptPath()
	if !ok {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

var tokenPattern = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]{8,}|bearer\s+[a-z0-9._~+/=-]+|x-api-key["'\s:=]+[a-z0-9._~+/=-]+|"(?:api[_-]?key|token|secret)"\s*:\s*"[^"]*")`)

// redact removes anything that looks like a credential before text reaches
// stderr / hub error messages.
func redact(s string) string {
	return tokenPattern.ReplaceAllString(s, "<redacted>")
}

func truncate(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

func isMissingSession(message string) bool {
	return strings.Contains(strings.ToLower(message), "no conversation found")
}

func formatCost(cost *float64) string {
	if cost == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.6f", *cost)
}
