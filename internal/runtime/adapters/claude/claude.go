// Package claude is the Claude Code runtime adapter (D2 §3.3). It drives one
// long-lived `claude -p --input-format stream-json --output-format stream-json
// --verbose` child process and translates the hub's stdio JSONL contract
// (D2 §1.2) into user messages, stream-json events and process control.
//
// Steering: a user message written while a turn is in flight is injected by
// Claude Code at the next step boundary of that same turn (running tools are not
// aborted). A mid-turn followup is queued by the adapter and runs as its own
// next turn. A steer that arrives when idle starts a turn; the applied mode is
// reported explicitly (never silently degraded).
package claude

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// Name is the runtime id.
const Name = "claude"

const (
	adapterVersion = "1.0.0"

	defaultModel = "haiku"

	defaultTurnTimeout = 175 * time.Second
	maxTurnTimeout     = 180 * time.Second

	startupGrace       = 250 * time.Millisecond
	resumeStartupGrace = 1200 * time.Millisecond
	shutdownGrace      = 2 * time.Second

	maxQueuedSends = 8
)

// Config is the adapter config document: the D2 §4 base fields plus Claude
// specific optional extensions.
type Config struct {
	adapterproto.Config
	ClaudeBin     string   `json:"claudeBin,omitempty"`
	TurnTimeoutMs int      `json:"turnTimeoutMs,omitempty"`
	Tools         []string `json:"tools,omitempty"`
	AllowedTools  []string `json:"allowedTools,omitempty"`
	StreamDeltas  *bool    `json:"streamDeltas,omitempty"`
}

// claudeEvent is the subset of Claude Code stream-json output we understand.
type claudeEvent struct {
	Type           string   `json:"type"`
	Subtype        string   `json:"subtype"`
	SessionID      string   `json:"session_id"`
	Result         *string  `json:"result"`
	IsError        bool     `json:"is_error"`
	TerminalReason string   `json:"terminal_reason"`
	DurationMs     int64    `json:"duration_ms"`
	TotalCostUSD   *float64 `json:"total_cost_usd"`
	// Usage is the raw result.usage object (tokens only; total_cost_usd is
	// deliberately ignored). Kept raw so a malformed/unknown shape can never
	// drop the result event itself.
	Usage             json.RawMessage `json:"usage"`
	APIErrorStatus    *int            `json:"api_error_status"`
	Errors            []string        `json:"errors"`
	ClaudeCodeVersion string          `json:"claude_code_version"`
	Message           *struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

type procExitEvent struct {
	gen    int
	err    error
	stderr string
}

type procReadError struct {
	gen    int
	stream string
	err    error
}

// claudeLine is one stream-json stdout line tagged with the process generation
// that produced it. After cancel/timeout drops the CLI process, that process
// can still flush buffered lines for up to its shutdown grace while a successor
// process has already started the next turn; handlers drop lines whose gen is
// not the current process generation (RT-08).
type claudeLine struct {
	gen  int
	data []byte
}

type turnState struct {
	requestID     string
	startedAt     time.Time
	timer         *time.Timer
	textSeen      bool
	steerCount    int
	pendingSteers []string
	implicit      bool
	// usage is this turn's token usage mapped from the terminal result event
	// (nil when the result carried none). It is assigned, never accumulated,
	// so duplicate result lines cannot double count.
	usage map[string]any
}

type queuedSend struct {
	cmd       adapterproto.Inbound
	appliedAs string
}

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
	_ = syscall.Kill(-p.cmd.Process.Pid, sig)
	_ = p.cmd.Process.Signal(sig)
}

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

// Adapter is one Claude Code adapter instance.
type Adapter struct {
	cfg         Config
	emit        *adapterutil.Emitter
	errWriter   io.Writer
	bin         string
	cwd         string
	agentDir    string
	sessionID   string
	resumeNext  bool
	didResume   bool
	persisted   bool
	sawRuntime  bool
	turnTimeout time.Duration
	mcpConfig   string

	hubLines    chan []byte
	claudeLines chan claudeLine
	procExits   chan procExitEvent
	readErrs    chan procReadError
	hubReadErrs chan error
	hubEOF      chan struct{}
	closed      chan struct{}

	proc         *procHandle
	gen          int
	turn         *turnState
	queue        []queuedSend
	orphanSteers []string
	stopping     bool
	finished     bool
	exitCode     int
	fatalMsg     string
	// resumeFallbackTried bounds the startup RESUME_FAILED → fresh-session
	// retry to one attempt per adapter process.
	resumeFallbackTried bool
}

// New builds a Claude adapter from cfg.
func New(cfg Config) (*Adapter, error) {
	if cfg.Runtime != "" && !strings.EqualFold(cfg.Runtime, Name) {
		return nil, fmt.Errorf("config runtime %q does not match claude adapter", cfg.Runtime)
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		cfg.Model = defaultModel
	}
	cwd, err := resolveCwd(cfg.Cwd)
	if err != nil {
		return nil, fmt.Errorf("resolve cwd: %w", err)
	}
	sessionID := strings.TrimSpace(cfg.SessionID)
	resumeNext := sessionID != ""
	if sessionID == "" {
		if sessionID, err = newUUID(); err != nil {
			return nil, fmt.Errorf("generate session id: %w", err)
		}
	}
	turnTimeout := defaultTurnTimeout
	if cfg.TurnTimeoutMs > 0 {
		turnTimeout = time.Duration(cfg.TurnTimeoutMs) * time.Millisecond
	}
	if turnTimeout <= 0 || turnTimeout > maxTurnTimeout {
		turnTimeout = defaultTurnTimeout
	}
	return &Adapter{
		cfg:         cfg,
		cwd:         cwd,
		sessionID:   sessionID,
		resumeNext:  resumeNext,
		turnTimeout: turnTimeout,
		hubLines:    make(chan []byte, 64),
		claudeLines: make(chan claudeLine, 1024),
		procExits:   make(chan procExitEvent, 4),
		readErrs:    make(chan procReadError, 4),
		hubReadErrs: make(chan error, 1),
		hubEOF:      make(chan struct{}),
		closed:      make(chan struct{}),
	}, nil
}

// Run executes the adapter until the runtime stops.
func (a *Adapter) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	a.agentDir = adapterutil.AgentDir(a.cfg.Env, a.cfg.Cwd)
	defer func() {
		if r := recover(); r != nil {
			// Contain a driver panic inside the hub process (D2 v0.3 §1.1.1):
			// kill the claude agent process, drop its pid file and report the
			// failure so the supervisor restarts the driver and resumes.
			a.killAgentProcess()
			err = fmt.Errorf("claude driver panic: %v", r)
		}
		adapterutil.RemoveAgentPID(a.agentDir, 0)
	}()
	a.emit = adapterutil.NewEmitter(stdout)
	a.errWriter = stderr
	if stdin == nil {
		stdin = os.Stdin
	}
	a.logf("start claude-adapter model=%s session=%s cwd=%s timeout=%s", a.cfg.Model, a.sessionID, a.cwd, a.turnTimeout)
	bin, err := resolveClaudeBin(a.cfg.ClaudeBin)
	if err != nil {
		a.fatalExit(ctx, "RUNTIME_NOT_FOUND", err.Error())
		return a.exitErr()
	}
	a.bin = bin
	a.emitMCPConfig()
	if err := a.spawn(); err != nil {
		a.fatalExit(ctx, "RUNTIME_UNAVAILABLE", err.Error())
		return a.exitErr()
	}
	a.waitStartup(ctx)
	if a.finished {
		return a.exitErr()
	}
	a.emitReadyFrame()
	a.run(ctx, stdin)
	return a.exitErr()
}

// emitReadyFrame announces the current session/state to the supervisor. It is
// emitted once from Run, and again if a resume failure is only discovered after
// the first ready frame (handleProcExit), so the hub learns the fresh session.
func (a *Adapter) emitReadyFrame() {
	a.emit.Ready(adapterutil.ReadyFrame{
		Runtime:        Name,
		SessionID:      a.sessionID,
		Resumed:        a.didResume,
		Model:          a.cfg.Model,
		Provider:       a.cfg.Provider,
		RuntimeVersion: a.claudeVersion(),
	})
}

// resumeFreshFallback recovers when a resume failure is only discovered after
// the resume startup grace already expired (the first ready frame claimed the
// resumed session): rotate to a fresh session under a new id, replace the
// process and re-announce ready. The supervisor's ready handling is idempotent,
// so a second ready updates the session instead of being an error. Returns true
// when the failure was handled (caller must not fatal).
func (a *Adapter) resumeFreshFallback(ctx context.Context, detail string) bool {
	if !a.didResume || a.resumeFallbackTried {
		return false
	}
	a.resumeFallbackTried = true
	freshID, idErr := newUUID()
	if idErr != nil {
		a.fatalExit(ctx, "RESUME_FAILED", "fresh session id: "+idErr.Error())
		return true
	}
	a.logf("resume failed (%s); retrying with fresh session %s", detail, freshID)
	a.sessionID = freshID
	a.didResume = false
	a.persisted = false
	a.resumeNext = false
	if a.proc != nil {
		a.dropCurrentProc()
	}
	if err := a.spawn(); err != nil {
		a.fatalExit(ctx, "RUNTIME_UNAVAILABLE", err.Error())
		return true
	}
	a.emitReadyFrame()
	return true
}

func (a *Adapter) exitErr() error {
	if a.exitCode == 0 {
		return nil
	}
	if a.fatalMsg == "" {
		return errors.New("claude adapter exited with an error")
	}
	return errors.New(a.fatalMsg)
}

// emitMCPConfig writes the platform MCP config for --mcp-config (D2 §3.3).
func (a *Adapter) emitMCPConfig() bool {
	if a.cfg.MCP.URL == "" {
		return false
	}
	agentDir := a.agentDir
	if agentDir == "" {
		agentDir = adapterutil.AgentDir(a.cfg.Env, a.cwd)
	}
	if agentDir == "" {
		agentDir = a.cwd
	}
	path := filepath.Join(agentDir, "mcp.json")
	names := a.platformTokenEnvNames()
	tokenVar := names[0]
	for _, name := range names {
		if strings.TrimSpace(a.cfg.Env[name]) != "" {
			tokenVar = name
			break
		}
	}
	payload := map[string]any{
		"mcpServers": map[string]any{
			"platform": map[string]any{
				"type": "http",
				"url":  a.cfg.MCP.URL,
				"headers": map[string]any{
					"Authorization": "Bearer ${" + tokenVar + "}",
				},
			},
		},
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return false
	}
	a.mcpConfig = path
	return true
}

// fallbackPlatformTools is a safety net for when tools/list is unreachable at
// spawn time (the hub is normally up). It mirrors the current platform tool
// registry (internal/app) so a fallback never hides a real tool from the
// model; TestFallbackPlatformToolsMatchesRegistry keeps it in sync and guards
// against re-adding deleted tools such as memory_capture.
var fallbackPlatformTools = []string{
	"agent_create", "agent_delete", "agent_get", "agent_list",
	"agent_continue", "agent_restart", "agent_reset_session",
	"agent_start", "agent_stop", "agent_update",
	"board_edit", "board_read",
	"delivery_requeue",
	"hub_search",
	"issue_create", "issue_list", "issue_owner", "issue_read", "issue_update",
	"kb_context", "kb_delete", "kb_index", "kb_read", "kb_search", "kb_write",
	"knowledge_append", "knowledge_delete", "knowledge_list",
	"knowledge_read", "knowledge_search", "knowledge_write",
	"no_reply", "node_list", "notice_list", "page_router",
	"platform_skills_resync", "playbook_read", "playbook_update",
	"project_create", "project_list", "project_read", "project_update",
	"room_enter", "room_members", "room_read", "room_say",
	"settings_get", "settings_update",
	"skill_create", "skill_delete", "skill_get", "skill_list", "skill_update",
	"task_assign", "task_create", "task_list", "task_note", "task_read",
	"task_status", "task_update", "token_usage",
	"whoami", "work_overview",
	"worker_archive", "worker_config", "worker_continue", "worker_list",
	"worker_reset_session", "worker_restart", "worker_spawn", "worker_start", "worker_stop",
}

// FallbackPlatformTools returns a copy of the built-in platform tool
// allowlist used when tools/list is unreachable at spawn time.
func FallbackPlatformTools() []string {
	out := make([]string, len(fallbackPlatformTools))
	copy(out, fallbackPlatformTools)
	return out
}

// platformToolAllowlist returns Claude Code `--allowedTools` entries for the
// platform MCP server tools (mcp__platform__<tool>).
func (a *Adapter) platformToolAllowlist() []string {
	names := a.fetchPlatformToolNames()
	if len(names) == 0 {
		names = fallbackPlatformTools
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			out = append(out, "mcp__platform__"+name)
		}
	}
	return out
}

// platformTokenEnvNames returns the env var names that may hold the agent
// token, in precedence order: the configured token env and the AG_AGENT_TOKEN
// fallback that supervisor token resolution also applies.
func (a *Adapter) platformTokenEnvNames() []string {
	primary := tokenEnv(a.cfg.MCP.TokenEnv, a.cfg.TokenEnv)
	if primary == "AG_AGENT_TOKEN" {
		return []string{primary}
	}
	return []string{primary, "AG_AGENT_TOKEN"}
}

// platformToken resolves the agent bearer token for the platform MCP endpoint.
// In-process drivers receive the per-agent environment in cfg.Env (see
// runtime driverConfig/supervisor); os.Getenv remains a fallback for standalone
// adapter runs.
func (a *Adapter) platformToken() string {
	names := a.platformTokenEnvNames()
	for _, name := range names {
		if token := strings.TrimSpace(a.cfg.Env[name]); token != "" {
			return token
		}
	}
	for _, name := range names {
		if token := strings.TrimSpace(os.Getenv(name)); token != "" {
			return token
		}
	}
	return ""
}

// fetchPlatformToolNames calls MCP tools/list with the agent token.
func (a *Adapter) fetchPlatformToolNames() []string {
	if a.cfg.MCP.URL == "" {
		return nil
	}
	token := a.platformToken()
	if token == "" {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{},
	})
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.MCP.URL, bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var decoded struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return nil
	}
	names := make([]string, 0, len(decoded.Result.Tools))
	for _, tool := range decoded.Result.Tools {
		if tool.Name != "" {
			names = append(names, tool.Name)
		}
	}
	return names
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

func (a *Adapter) claudeVersion() string {
	out, err := exec.Command(a.bin, "--version").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	return adapterutil.Truncate(line, 120)
}

// claudePermissionMode maps platform permission modes to Claude CLI values.
// ADR-0008: never default to bypassPermissions.
func claudePermissionMode(platformMode string) string {
	switch strings.ToLower(strings.TrimSpace(platformMode)) {
	case "", "workspace-write", "acceptedits":
		return "acceptEdits"
	case "read-only", "readonly", "plan":
		return "plan"
	case "danger-full-access", "bypasspermissions":
		return "bypassPermissions"
	case "default":
		return "default"
	case "dontask":
		return "dontAsk"
	default:
		return "acceptEdits"
	}
}

func (a *Adapter) spawn() error {
	a.gen++
	gen := a.gen
	// A session created with --session-id but never used has no transcript;
	// `--resume` on it fails with "No conversation found" (RESUME_FAILED) and
	// strands the agent in the supervisor retry loop. Only resume when there is
	// something to resume: this process persisted it, or the transcript exists.
	useResume := a.persisted || a.transcriptExists()
	if a.resumeNext && !useResume {
		a.logf("resume requested for session %s but no transcript exists; starting it fresh", a.sessionID)
	}

	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--model", a.cfg.Model,
		"--permission-mode", claudePermissionMode(a.cfg.PermissionMode),
	}
	// Recent Claude Code versions only accept bypassPermissions when the
	// bypass option is explicitly enabled as well.
	if claudePermissionMode(a.cfg.PermissionMode) == "bypassPermissions" {
		args = append(args, "--allow-dangerously-skip-permissions")
	}
	if a.mcpConfig != "" {
		args = append(args, "--mcp-config", a.mcpConfig, "--strict-mcp-config")
		if len(a.cfg.Tools) > 0 {
			args = append(args, "--tools")
			args = append(args, a.cfg.Tools...)
		}
		// Claude Code denies MCP tool calls unless they are explicitly allowed
		// (real-machine smoke: permission_denied for mcp__platform__room_say).
		// Allowlist every tool advertised by the platform MCP endpoint.
		if allowed := a.platformToolAllowlist(); len(allowed) > 0 {
			args = append(args, "--allowedTools")
			args = append(args, allowed...)
		}
	} else {
		// Hermetic pure-text mode: no built-in tools and no user MCP servers.
		args = append(args, "--tools", "")
		if len(a.cfg.Tools) > 0 {
			args = append(args, "--tools")
			args = append(args, a.cfg.Tools...)
		}
		if len(a.cfg.AllowedTools) > 0 {
			args = append(args, "--allowedTools")
			args = append(args, a.cfg.AllowedTools...)
		}
		args = append(args, "--strict-mcp-config")
	}
	// Stage 4 remediation B1: inject the app-composed final instructions.
	if prompt := strings.TrimSpace(a.cfg.SystemPrompt); prompt != "" {
		args = append(args, "--append-system-prompt", prompt)
	}
	if useResume {
		args = append(args, "--resume", a.sessionID)
	} else {
		args = append(args, "--session-id", a.sessionID)
	}

	cmd := exec.Command(a.bin, args...)
	cmd.Dir = a.cwd
	cmd.Env = adapterutil.ProcessEnv(a.cfg.Env, nil)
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
	adapterutil.ConfigureAgentProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", a.bin, err)
	}
	a.resumeNext = false
	a.didResume = useResume
	p := &procHandle{gen: gen, cmd: cmd, stdin: pipeIn, stderr: newTailBuffer(8 * 1024), done: make(chan struct{})}
	a.proc = p
	adapterutil.WriteAgentPID(a.agentDir, cmd.Process.Pid)
	a.logf("spawned claude pid=%d resume=%v session=%s", cmd.Process.Pid, useResume, a.sessionID)

	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); a.pumpClaudeStdout(p, pipeOut) }()
	go func() { defer readers.Done(); a.pumpClaudeStderr(p, pipeErr) }()
	childPID := cmd.Process.Pid
	go func() {
		readers.Wait()
		waitErr := cmd.Wait()
		adapterutil.RemoveAgentPID(a.agentDir, childPID)
		p.finish()
		select {
		case a.procExits <- procExitEvent{gen: gen, err: waitErr, stderr: p.stderr.String()}:
		case <-a.closed:
		}
	}()
	return nil
}

func (a *Adapter) pumpClaudeStdout(p *procHandle, r io.Reader) {
	scanner := adapterutil.NewNativeScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		select {
		case a.claudeLines <- claudeLine{gen: p.gen, data: []byte(line)}:
		case <-a.closed:
			return
		}
	}
	if err := scanner.Err(); err != nil {
		// Pipe closure from process exit is reported by procExits (the exit
		// handler classifies startup/crash); only real reader failures belong
		// on readErrs.
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return
		}
		select {
		case a.readErrs <- procReadError{gen: p.gen, stream: "claude stdout", err: err}:
		case <-a.closed:
		}
	}
}

func (a *Adapter) pumpClaudeStderr(p *procHandle, r io.Reader) {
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

func (a *Adapter) pumpHub(r io.Reader) {
	scanner := adapterutil.NewProtocolScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		select {
		case a.hubLines <- []byte(line):
		case <-a.closed:
			return
		}
	}
	if err := scanner.Err(); err != nil {
		select {
		case a.hubReadErrs <- adapterutil.LineReadError("claude hub stdin", adapterproto.MaxLineBytes, err):
		case <-a.closed:
		}
		return
	}
	select {
	case <-a.closed:
	default:
		close(a.hubEOF)
	}
}

func (a *Adapter) waitStartup(ctx context.Context) {
	grace := startupGrace
	if a.didResume {
		grace = resumeStartupGrace
	}
	// Watching the process' own done channel as well as the buffered exit event
	// keeps a dying/resuming CLI from being reported as ready under load (the
	// exit event is emitted only after both pipes reach EOF).
	var exitEvent *procExitEvent
	timer := time.NewTimer(grace)
	defer timer.Stop()
	if proc := a.proc; proc != nil {
		select {
		case ev := <-a.procExits:
			exitEvent = &ev
		case <-proc.done:
			select {
			case ev := <-a.procExits:
				exitEvent = &ev
			case <-time.After(5 * time.Second):
			}
		case <-timer.C:
		case <-ctx.Done():
			a.shutdown(0)
			return
		}
	}
	if exitEvent == nil {
		return // still alive after the grace window: report ready
	}
	{
		ev := *exitEvent
		detail := a.describeExit(ev)
		// The CLI's final result/error line may already be buffered; classify
		// a dead session (RESUME_FAILED) or missing login (AUTH_REQUIRED) from it
		// instead of only reporting a generic exit.
		drained := a.drainStartupLines(ev.gen)
		combined := detail
		if drained != "" {
			combined += "; " + drained
		}
		if isMissingSession(combined) {
			// A session id from the hub can point at a conversation Claude no
			// longer has (a session created with --session-id but never used,
			// a deleted transcript, a changed cwd). Do not strand the agent in
			// the supervisor retry loop: try once more with a fresh session
			// under the same id (--session-id), and only then report failure.
			if a.didResume && !a.resumeFallbackTried {
				a.resumeFallbackTried = true
				freshID, idErr := newUUID()
				if idErr != nil {
					a.fatalExit(ctx, "RESUME_FAILED", "fresh session id: "+idErr.Error())
					return
				}
				a.logf("resume failed (%s); retrying with fresh session %s", combined, freshID)
				a.sessionID = freshID
				a.didResume = false
				a.persisted = false
				a.resumeNext = false
				if err := a.spawn(); err != nil {
					a.fatalExit(ctx, "RUNTIME_UNAVAILABLE", err.Error())
					return
				}
				a.waitStartup(ctx)
				return
			}
			a.fatalExit(ctx, "RESUME_FAILED", "configured sessionId cannot be resumed: "+combined)
			return
		}
		if strings.Contains(strings.ToLower(combined), "auth") || strings.Contains(strings.ToLower(combined), "login") {
			a.fatalExit(ctx, "AUTH_REQUIRED", "claude CLI is not authenticated: "+combined)
			return
		}
		a.fatalExit(ctx, "RUNTIME_EXITED", "claude exited during startup: "+combined)
	}
}

// drainStartupLines inspects already-buffered stream-json output from gen for a
// final error result (used to classify startup failures). Lines from other
// process generations are dropped.
func (a *Adapter) drainStartupLines(gen int) string {
	var detail string
	draining := true
	for draining {
		select {
		case line := <-a.claudeLines:
			if line.gen != gen {
				continue
			}
			if parsed := resultErrorDetail(line.data); parsed != "" {
				detail = parsed
			}
		default:
			draining = false
		}
	}
	return detail
}

// resultErrorDetail returns the error text of a stream-json result line, if any.
func resultErrorDetail(line []byte) string {
	var ev claudeEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		return ""
	}
	if ev.Type != "result" || (!ev.IsError && ev.Subtype != "error_during_execution") {
		return ""
	}
	parts := append([]string{}, ev.Errors...)
	if ev.Result != nil && strings.TrimSpace(*ev.Result) != "" {
		parts = append(parts, *ev.Result)
	}
	return strings.Join(parts, "; ")
}

func (a *Adapter) run(ctx context.Context, stdin io.Reader) {
	go a.pumpHub(stdin)
	for !a.finished {
		var turnC <-chan time.Time
		if a.turn != nil && a.turn.timer != nil {
			turnC = a.turn.timer.C
		}
		select {
		case line := <-a.hubLines:
			a.handleHubLine(ctx, line)
		case <-a.hubEOF:
			a.shutdown(0)
		case line := <-a.claudeLines:
			a.handleClaudeLine(ctx, line)
		case pe := <-a.readErrs:
			a.handleProcReadError(ctx, pe)
		case err := <-a.hubReadErrs:
			a.handleHubReadError(ctx, err)
		case ev := <-a.procExits:
			a.handleProcExit(ctx, ev)
		case <-turnC:
			a.handleTurnTimeout(ctx)
		case <-ctx.Done():
			a.shutdown(0)
		}
	}
}

func (a *Adapter) handleHubLine(ctx context.Context, line []byte) {
	var cmd adapterproto.Inbound
	if err := json.Unmarshal(line, &cmd); err != nil {
		a.logf("ignoring non-JSON hub line: %s", adapterutil.Truncate(redact(string(line)), 200))
		return
	}
	if cmd.Traceparent != "" {
		a.emit.SetTraceparent(cmd.Traceparent)
	}
	switch strings.ToLower(strings.TrimSpace(cmd.Type)) {
	case "send":
		a.handleSend(ctx, cmd)
	case "stop":
		a.shutdown(0)
	case "cancel", "interrupt":
		a.handleCancel(cmd)
	default:
		a.logf("ignoring unknown hub command type=%q", cmd.Type)
	}
}

func (a *Adapter) handleSend(ctx context.Context, cmd adapterproto.Inbound) {
	mode := strings.ToLower(strings.TrimSpace(cmd.Mode))
	switch mode {
	case "", "followup", "steer":
	default:
		a.emit.SendResult(cmd.RequestID, false, "", false, "UNSUPPORTED_MODE",
			fmt.Sprintf("mode %q is not supported by the claude adapter", mode))
		return
	}
	if strings.TrimSpace(cmd.Text) == "" {
		a.emit.SendResult(cmd.RequestID, false, "", false, "INVALID_ARGUMENT", "send.text must not be empty")
		return
	}
	if mode == "steer" && a.turn != nil && a.proc != nil {
		if a.injectSteer(cmd) {
			return
		}
	}
	if a.turn != nil || len(a.queue) > 0 {
		if len(a.queue) >= a.queueLimit() {
			a.emit.SendResult(cmd.RequestID, false, "", false, "QUEUE_FULL",
				"too many queued sends; wait for the current turn to finish")
			return
		}
		a.queue = append(a.queue, queuedSend{cmd: cmd, appliedAs: "followup"})
		a.emit.SendResult(cmd.RequestID, true, "followup", false, "", "")
		return
	}
	appliedAs := "followup"
	degraded := mode == "steer"
	if degraded {
		// Idle steer starts a fresh turn; report the degradation explicitly.
		a.logf("idle steer %s applied as followup", cmd.RequestID)
	}
	a.startTurn(ctx, cmd, appliedAs, degraded, false)
}

// queueLimit bounds the adapter-side follow-up queue (D2 §4 limits.followupQueueMax).
func (a *Adapter) queueLimit() int {
	if limit := a.cfg.Limits.FollowupQueueMax; limit > 0 {
		return limit
	}
	return maxQueuedSends
}

func (a *Adapter) injectSteer(cmd adapterproto.Inbound) bool {
	line, err := userMessageLine(cmd.Text)
	if err != nil {
		a.emit.SendResult(cmd.RequestID, false, "", false, "INTERNAL_ERROR", "encode steer message: "+err.Error())
		return true
	}
	if _, err := a.proc.stdin.Write(append(line, '\n')); err != nil {
		a.logf("steer %s write failed: %v", cmd.RequestID, err)
		return false
	}
	a.turn.pendingSteers = append(a.turn.pendingSteers, cmd.RequestID)
	a.turn.steerCount++
	a.emit.SendResult(cmd.RequestID, true, "steer", false, "", "")
	return true
}

func (a *Adapter) startTurn(ctx context.Context, cmd adapterproto.Inbound, appliedAs string, degraded, alreadyReported bool) {
	if a.proc == nil {
		if err := a.spawn(); err != nil {
			a.emit.SendResult(cmd.RequestID, false, "", false, "RUNTIME_UNAVAILABLE", err.Error())
			return
		}
	}
	line, err := userMessageLine(cmd.Text)
	if err != nil {
		a.emit.SendResult(cmd.RequestID, false, "", false, "INTERNAL_ERROR", "encode user message: "+err.Error())
		return
	}
	if _, err := a.proc.stdin.Write(append(line, '\n')); err != nil {
		a.dropCurrentProc()
		a.emit.SendResult(cmd.RequestID, false, "", false, "WRITE_FAILED", "write to claude stdin: "+err.Error())
		return
	}
	a.orphanSteers = nil
	a.turn = &turnState{
		requestID: cmd.RequestID,
		startedAt: time.Now(),
		timer:     time.NewTimer(a.turnTimeout),
	}
	if !alreadyReported {
		if degraded {
			a.emit.SendResultWithDegrade(cmd.RequestID, true, appliedAs, true, "agent-idle", "", "")
		} else {
			a.emit.SendResult(cmd.RequestID, true, appliedAs, degraded, "", "")
		}
	}
	a.emit.Event("turn.start", map[string]any{"requestId": cmd.RequestID})
}

func (a *Adapter) dispatchNextQueued() {
	for a.turn == nil && len(a.queue) > 0 {
		next := a.queue[0]
		a.queue = a.queue[1:]
		a.startTurn(context.Background(), next.cmd, next.appliedAs, false, true)
	}
}

func (a *Adapter) handleCancel(cmd adapterproto.Inbound) {
	active := a.turn != nil
	if expected := strings.TrimSpace(cmd.ExpectedTurnID); expected != "" && (!active || a.turn.requestID != expected) {
		a.emit.CancelResult(cmd.RequestID, true, false, "", "")
		return
	}
	a.emit.CancelResult(cmd.RequestID, true, active, "", "")
	if !active {
		return
	}
	a.dropCurrentProc()
	a.finishTurn("cancelled", nil, "")
}

// isCurrentProcGen reports whether gen belongs to the currently active CLI
// process. Lines and exits from a dropped predecessor are ignored.
func (a *Adapter) isCurrentProcGen(gen int) bool {
	return a.proc != nil && a.proc.gen == gen
}

func (a *Adapter) handleClaudeLine(ctx context.Context, line claudeLine) {
	// Every side effect (init session update, assistant text, result/error
	// handling, turn state) requires the line to come from the current process.
	if !a.isCurrentProcGen(line.gen) {
		return
	}
	var ev claudeEvent
	if err := json.Unmarshal(line.data, &ev); err != nil {
		a.logf("ignoring non-JSON claude output: %s", adapterutil.Truncate(redact(string(line.data)), 200))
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
			a.emit.Event("text", map[string]any{"text": block.Text})
		}
	case "result":
		a.handleClaudeResult(ctx, line.gen, &ev)
	case "user", "stream_event":
		// tool results / partial chunks: not needed by the hub event model
	default:
		// forward compatible: ignore unknown event types
	}
}

func (a *Adapter) beginImplicitTurn() {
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
	a.emit.Event("turn.start", map[string]any{"requestId": id})
}

func (a *Adapter) handleClaudeResult(ctx context.Context, gen int, ev *claudeEvent) {
	if !a.isCurrentProcGen(gen) {
		return
	}
	usage := parseClaudeUsage(ev.Usage)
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
		// Classify unrecoverable errors before the turn-nil guard: a resume
		// failure arrives as a stray result when no turn exists, and must not be
		// downgraded to a generic RUNTIME_EXITED.
		if isMissingSession(message) {
			if a.resumeFreshFallback(ctx, message) {
				return
			}
			a.fatalExit(ctx, "RESUME_FAILED", "configured sessionId cannot be resumed: "+message)
			return
		}
		authFailure := adapterutil.IsAuthMessage(message)
		if a.turn == nil {
			a.beginImplicitTurn()
		}
		if a.turn == nil {
			if authFailure {
				a.emit.ErrorEvent("AUTH_REQUIRED", adapterutil.Truncate(redact(message), 2000))
			}
			return
		}
		code := strings.TrimSpace(ev.Subtype)
		if code == "" {
			code = "RUNTIME_ERROR"
		}
		if authFailure {
			code = "AUTH_REQUIRED"
		} else {
			code, _ = adapterutil.NormalizeError(code, message, false)
		}
		// Exactly one terminal error event per failed turn: auth precedence is
		// decided before classification and finishTurn emits the sole event.
		a.turn.usage = usage
		a.finishTurn("error", map[string]any{"code": code, "message": adapterutil.Truncate(redact(message), 2000)}, "")
		return
	}
	if a.turn == nil {
		a.beginImplicitTurn()
	}
	if a.turn == nil {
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
		fallback = *ev.Result
	}
	a.turn.usage = usage
	a.finishTurn(reason, nil, fallback)
}

// parseClaudeUsage maps the stream-json result.usage object into the shared
// per-turn token shape (input/output/reasoning + nested cache.read/write).
// Anthropic's input_tokens excludes cache tokens, so input maps directly and
// cache_read_input_tokens / cache_creation_input_tokens become
// cache.read / cache.write. total_cost_usd is never copied (tokens only).
// Claude reports thinking tokens inside output_tokens, so reasoning is 0.
func parseClaudeUsage(raw json.RawMessage) map[string]any {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) == 0 {
		return nil
	}
	take := func(key string) (int64, bool) {
		value, ok := fields[key]
		if !ok {
			return 0, false
		}
		var n json.Number
		if err := json.Unmarshal(value, &n); err != nil {
			return 0, false
		}
		i, err := n.Int64()
		if err != nil {
			f, ferr := n.Float64()
			if ferr != nil {
				return 0, false
			}
			i = int64(f)
		}
		if i < 0 {
			i = 0
		}
		return i, true
	}
	var input, output, cacheRead, cacheWrite int64
	found := false
	if v, ok := take("input_tokens"); ok {
		input, found = v, true
	}
	if v, ok := take("output_tokens"); ok {
		output, found = v, true
	}
	if v, ok := take("cache_read_input_tokens"); ok {
		cacheRead, found = v, true
	}
	if v, ok := take("cache_creation_input_tokens"); ok {
		cacheWrite, found = v, true
	}
	if !found {
		return nil
	}
	return map[string]any{
		"input":     input,
		"output":    output,
		"reasoning": int64(0),
		"cache": map[string]any{
			"read":  cacheRead,
			"write": cacheWrite,
		},
	}
}

func (a *Adapter) finishTurn(reason string, errInfo map[string]any, fallbackText string) {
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
	if a.sawRuntime {
		a.persisted = true
	}
	if len(t.pendingSteers) > 0 {
		a.orphanSteers = append(a.orphanSteers, t.pendingSteers...)
		if len(a.orphanSteers) > maxQueuedSends {
			a.orphanSteers = a.orphanSteers[len(a.orphanSteers)-maxQueuedSends:]
		}
	}
	if fallbackText != "" && !t.textSeen {
		a.emit.Event("text", map[string]any{"text": fallbackText})
	}
	if errInfo != nil {
		a.emit.Event("error", errInfo)
	}
	data := map[string]any{
		"reason":     reason,
		"requestId":  t.requestID,
		"durationMs": time.Since(t.startedAt).Milliseconds(),
	}
	if t.steerCount > 0 {
		data["steers"] = t.steerCount
	}
	if len(t.usage) > 0 {
		data["usage"] = t.usage
	}
	a.emit.Event("turn.end", data)
	a.dispatchNextQueued()
}

func (a *Adapter) handleTurnTimeout(ctx context.Context) {
	if a.turn == nil {
		return
	}
	a.dropCurrentProc()
	a.finishTurn("timeout", map[string]any{
		"code":      "TURN_TIMEOUT",
		"message":   fmt.Sprintf("turn exceeded %s", a.turnTimeout),
		"retryable": true,
	}, "")
}

// handleProcReadError turns a bounded claude stdout reader failure into a
// fatal runtime error so the supervisor restarts the driver (RT-07).
func (a *Adapter) handleProcReadError(ctx context.Context, pe procReadError) {
	if a.stopping || a.finished {
		return
	}
	if a.proc == nil || pe.gen != a.proc.gen {
		return
	}
	a.fatalExit(ctx, "RUNTIME_READ_FAILED", adapterutil.LineReadError(pe.stream, adapterproto.MaxNativeLineBytes, pe.err).Error())
}

// handleHubReadError turns a hub stdin frame reader failure into a fatal error
// instead of a silent clean shutdown.
func (a *Adapter) handleHubReadError(ctx context.Context, err error) {
	if a.stopping || a.finished {
		return
	}
	a.fatalExit(ctx, "RUNTIME_READ_FAILED", err.Error())
}

func (a *Adapter) handleProcExit(ctx context.Context, ev procExitEvent) {
	if a.proc == nil || ev.gen != a.proc.gen {
		return
	}
	hadTurn := a.turn != nil
	resultDetail := ""
	draining := true
	for draining {
		select {
		case line := <-a.claudeLines:
			if line.gen != ev.gen {
				continue
			}
			if parsed := resultErrorDetail(line.data); parsed != "" {
				resultDetail = parsed
			}
			a.handleClaudeLine(ctx, line)
		default:
			draining = false
		}
	}
	if a.finished {
		return
	}
	if a.proc == nil || ev.gen != a.proc.gen {
		return
	}
	a.proc = nil
	detail := a.describeExit(ev)
	if resultDetail != "" {
		detail += "; result=" + resultDetail
	}
	switch {
	case a.turn != nil:
		a.finishTurn("error", map[string]any{"code": "RUNTIME_EXIT", "message": detail}, "")
	case hadTurn:
		a.logf("claude exited after finishing the turn; will respawn on next send")
	default:
		if isMissingSession(detail) {
			if a.resumeFreshFallback(ctx, detail) {
				return
			}
			a.fatalExit(ctx, "RESUME_FAILED", "configured sessionId cannot be resumed: "+detail)
			return
		}
		a.fatalExit(ctx, "RUNTIME_EXITED", "claude exited outside an active turn: "+detail)
	}
}

// killAgentProcess force-kills the claude agent process tree (panic containment
// and manager stop watchdog).
func (a *Adapter) killAgentProcess() {
	if a.proc == nil || a.proc.cmd == nil || a.proc.cmd.Process == nil {
		adapterutil.RemoveAgentPID(a.agentDir, 0)
		return
	}
	pid := a.proc.cmd.Process.Pid
	adapterutil.RemoveAgentPID(a.agentDir, pid)
	a.proc.signal(syscall.SIGKILL)
	_ = a.proc.cmd.Process.Kill()
}

func (a *Adapter) dropCurrentProc() {
	if a.proc == nil {
		return
	}
	p := a.proc
	a.proc = nil
	p.stopAsync(shutdownGrace)
}

func (a *Adapter) describeExit(ev procExitEvent) string {
	parts := make([]string, 0, 2)
	if ev.err != nil {
		parts = append(parts, "wait="+ev.err.Error())
	}
	if tail := strings.TrimSpace(redact(ev.stderr)); tail != "" {
		parts = append(parts, "stderr="+adapterutil.Truncate(tail, 800))
	}
	if len(parts) == 0 {
		return "exit status 0"
	}
	return strings.Join(parts, "; ")
}

func (a *Adapter) fatalExit(ctx context.Context, code, message string) {
	if a.finished {
		return
	}
	message = adapterutil.Truncate(redact(message), 2000)
	a.emit.Fatal(code, message)
	a.logf("fatal %s: %s", code, message)
	a.exitCode = 1
	a.fatalMsg = code + ": " + message
	if a.proc != nil {
		a.proc.stopAsync(shutdownGrace)
	}
	a.finished = true
	_ = ctx
}

func (a *Adapter) shutdown(code int) {
	if a.stopping {
		return
	}
	a.stopping = true
	a.finished = true
	a.exitCode = code
	select {
	case <-a.closed:
	default:
		close(a.closed)
	}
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
}

func (a *Adapter) logf(format string, args ...any) {
	if a.errWriter != nil {
		fmt.Fprintf(a.errWriter, "[claude-adapter] "+format+"\n", args...)
		return
	}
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
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func resolveCwd(raw string) (string, error) {
	cwd := strings.TrimSpace(raw)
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

func resolveClaudeBin(explicit string) (string, error) {
	if v := strings.TrimSpace(explicit); v != "" {
		// An explicit path is authoritative: never silently fall back to a
		// different CLI (that would hide a packaging error).
		info, err := os.Stat(v)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			return "", fmt.Errorf("configured claude binary %q is missing or not executable", v)
		}
		if abs, err := filepath.Abs(v); err == nil {
			return abs, nil
		}
		return v, nil
	}
	candidates := make([]string, 0, 6)
	if v := strings.TrimSpace(os.Getenv("CLAUDE_BIN")); v != "" {
		candidates = append(candidates, v)
	}
	if p, err := exec.LookPath("claude"); err == nil {
		candidates = append(candidates, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "claude"))
	}
	candidates = append(candidates, "/opt/homebrew/bin/claude", "/usr/local/bin/claude")
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		if abs, err := filepath.Abs(cand); err == nil {
			return abs, nil
		}
		return cand, nil
	}
	return "", errors.New("claude CLI not found: set config.claudeBin/CLAUDE_BIN or put claude on PATH")
}

func (a *Adapter) transcriptExists() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	cwd := a.cwd
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	path := filepath.Join(home, ".claude", "projects", projectSlug(cwd), a.sessionID+".jsonl")
	_, err = os.Stat(path)
	return err == nil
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

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

var tokenPattern = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]{8,}|bearer\s+[a-z0-9._~+/=-]+|x-api-key["'\s:=]+[a-z0-9._~+/=-]+|"(?:api[_-]?key|token|secret)"\s*:\s*"[^"]*")`)

func redact(s string) string {
	return tokenPattern.ReplaceAllString(s, "<redacted>")
}

func isMissingSession(message string) bool {
	return strings.Contains(strings.ToLower(message), "no conversation found")
}
