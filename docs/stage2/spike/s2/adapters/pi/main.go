// Command adapter is the S2 spike adapter for the Pi runtime.
//
// It is a small stdio JSONL bridge:
//
//	hub  --(stdin JSONL: send/stop)-->  adapter  --(stdin JSONL: prompt/steer/abort)-->  pi --mode rpc
//	hub  <--(stdout JSONL: ready/send_result/event/fatal)--  adapter  <--(stdout JSONL: response/events)--  pi
//
// Only the Go standard library is used. The adapter never prints or persists the
// provider API key: it is read from the environment (OPENCODE_API_KEY /
// OPENCODE_GO_API_KEY) or from ~/.dsh/.credentials.yaml and passed to the pi
// child process environment only.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	adapterVersion = "0.1.0"

	// initTimeout bounds spawn -> get_state response. Observed ~0.3-1.5s.
	initTimeout = 90 * time.Second
	// sendAckTimeout bounds prompt/steer command acknowledgement.
	sendAckTimeout = 30 * time.Second
	// turnTimeout is the per-turn aggregate budget (contract: 180s per single
	// turn). Kept slightly below the smoke harness timeout so the adapter can
	// report a clean turn.end(timeout) before being killed.
	turnTimeout = 170 * time.Second
	// childShutdownGrace is how long pi gets to shut down after stdin EOF.
	childShutdownGrace = 6 * time.Second
)

const (
	credKeyDsh = "OPENCODE_GO_API_KEY"
)

// ---------------------------------------------------------------------------
// config
// ---------------------------------------------------------------------------

type config struct {
	AgentID   string  `json:"agentId"`
	Runtime   string  `json:"runtime"`
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	Cwd       string  `json:"cwd"`
	SessionID *string `json:"sessionId"`
}

func loadConfig(path string) (config, error) {
	var cfg config
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config: %w", err)
	}
	if cfg.Provider == "" {
		cfg.Provider = "opencode-go"
	}
	if cfg.Model == "" {
		cfg.Model = "deepseek-v4.1-flash"
	}
	if cfg.Runtime == "" {
		cfg.Runtime = "pi"
	}
	return cfg, nil
}

// ---------------------------------------------------------------------------
// stdout protocol emitter
// ---------------------------------------------------------------------------

type emitter struct {
	mu sync.Mutex
	w  *bufio.Writer
}

func newEmitter() *emitter {
	return &emitter{w: bufio.NewWriterSize(os.Stdout, 256*1024)}
}

func (e *emitter) emit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := e.w.Write(b); err != nil {
		return
	}
	if err := e.w.WriteByte('\n'); err != nil {
		return
	}
	_ = e.w.Flush()
}

func (e *emitter) ready(runtimeName, sessionID, model, provider string) {
	e.emit(map[string]any{
		"type":      "ready",
		"runtime":   runtimeName,
		"sessionId": sessionID,
		"capabilities": map[string]bool{
			// pi --mode rpc supports follow-up prompts, native steer, session
			// resume (-–session/--session-id) and abort. Approval is outside
			// the adapter contract (platform provides an approval MCP server);
			// extension UI requests are fail-closed (cancelled) in this spike.
			"followup": true,
			"steer":    true,
			"resume":   true,
			"cancel":   true,
		},
		"model":    model,
		"provider": provider,
	})
}

func (e *emitter) sendResult(requestID string, ok, applied bool, code, message string) {
	m := map[string]any{
		"type":      "send_result",
		"requestId": requestID,
		"ok":        ok,
		"applied":   applied,
	}
	if !ok {
		if code == "" {
			code = "SEND_FAILED"
		}
		m["error"] = map[string]any{"code": code, "message": message}
	}
	e.emit(m)
}

func (e *emitter) event(name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	e.emit(map[string]any{"type": "event", "event": name, "data": data})
}

func (e *emitter) fatal(code, message string) {
	e.emit(map[string]any{
		"type":  "fatal",
		"error": map[string]any{"code": code, "message": message},
	})
}

// ---------------------------------------------------------------------------
// pi rpc record (subset of the wire protocol used by this adapter)
// ---------------------------------------------------------------------------

type assistantMessageEvent struct {
	Type    string `json:"type"`
	Delta   string `json:"delta"`
	Content string `json:"content"`
}

type rpcRecord struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Command string `json:"command"`
	Success *bool  `json:"success"`
	Error   string `json:"error"`

	Data json.RawMessage `json:"data"`

	// event payloads
	AssistantMessageEvent *assistantMessageEvent `json:"assistantMessageEvent"`
	Message               json.RawMessage        `json:"message"`
	ToolCallID            string                 `json:"toolCallId"`
	ToolName              string                 `json:"toolName"`
	IsError               *bool                  `json:"isError"`
	Aborted               *bool                  `json:"aborted"`
	Reason                string                 `json:"reason"`

	// extension UI request
	Method string `json:"method"`
	Title  string `json:"title"`
}

type getStateData struct {
	Model struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		API      string `json:"api"`
	} `json:"model"`
	SessionID    string `json:"sessionId"`
	SessionFile  string `json:"sessionFile"`
	SessionName  string `json:"sessionName"`
	MessageCount int    `json:"messageCount"`
	IsStreaming  bool   `json:"isStreaming"`
}

// ---------------------------------------------------------------------------
// inbound hub command
// ---------------------------------------------------------------------------

type inbound struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Text      string `json:"text"`
	Mode      string `json:"mode"`
}

// ---------------------------------------------------------------------------
// pending rpc requests / timeouts
// ---------------------------------------------------------------------------

type pendingCall struct {
	timer     *time.Timer
	onResp    func(*rpcRecord)
	onTimeout func()
}

type timeoutMsg struct {
	kind string // "response" | "turn" | "init"
	id   string
}

// ---------------------------------------------------------------------------
// adapter
// ---------------------------------------------------------------------------

type adapter struct {
	cfg   config
	em    *emitter
	cred  string
	debug bool

	exeDir  string
	runDir  string
	homeDir string // PI_CODING_AGENT_DIR
	sessDir string
	cwd     string

	cmd       *exec.Cmd
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	childExit chan error
	childDown bool

	records  chan *rpcRecord
	cmds     chan inbound
	timeouts chan timeoutMsg

	pending   map[string]*pendingCall
	turnWatch map[string]*time.Timer
	seq       int

	initID          string
	ready           bool
	queue           []inbound
	shutdownStarted bool

	sessionID   string
	sessionFile string
	modelID     string
	providerID  string

	streaming bool
	current   string   // requestId bound to the active run
	awaitRun  []string // requestIds accepted, waiting for their agent_start

	stderrTail *tailBuffer
}

func newAdapter(cfg config, em *emitter) *adapter {
	return &adapter{
		cfg:        cfg,
		em:         em,
		debug:      os.Getenv("PI_ADAPTER_DEBUG") == "1",
		records:    make(chan *rpcRecord, 512),
		cmds:       make(chan inbound, 32),
		timeouts:   make(chan timeoutMsg, 32),
		pending:    make(map[string]*pendingCall),
		turnWatch:  make(map[string]*time.Timer),
		childExit:  make(chan error, 1),
		stderrTail: &tailBuffer{max: 16 * 1024},
	}
}

func (a *adapter) logf(format string, args ...any) {
	if a.debug {
		fmt.Fprintf(os.Stderr, "[pi-adapter] "+format+"\n", args...)
	}
}

// ---------------------------------------------------------------------------
// setup: paths, credentials, child process
// ---------------------------------------------------------------------------

func executableDir() string {
	if p, err := os.Executable(); err == nil && filepath.IsAbs(p) {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		return filepath.Dir(p)
	}
	if p, err := filepath.Abs(os.Args[0]); err == nil {
		return filepath.Dir(p)
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// sanitizeName keeps agent ids safe as a single path element.
func sanitizeName(s string) string {
	if s == "" {
		return "agent"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		out = "agent"
	}
	return out
}

func (a *adapter) setupPaths() error {
	a.exeDir = executableDir()
	agentID := sanitizeName(a.cfg.AgentID)
	a.runDir = filepath.Join(a.exeDir, "run", agentID)
	a.homeDir = filepath.Join(a.runDir, "home")
	a.sessDir = filepath.Join(a.runDir, "sessions")
	if a.cfg.Cwd != "" {
		a.cwd = a.cfg.Cwd
	} else {
		a.cwd = filepath.Join(a.runDir, "work")
	}
	for _, dir := range []string{a.homeDir, a.sessDir, a.cwd} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	return nil
}

// resolveCredentialValue expands "env:NAME" / "file:PATH" indirections.
func resolveCredentialValue(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case strings.HasPrefix(v, "env:"):
		return strings.TrimSpace(os.Getenv(strings.TrimSpace(v[len("env:"):]))), nil
	case strings.HasPrefix(v, "file:"):
		b, err := os.ReadFile(strings.TrimSpace(v[len("file:"):]))
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	default:
		return v, nil
	}
}

// credentialFromYAML scans a minimal YAML mapping for `KEY: value`. The DSH
// credentials file is a flat map under `refs:`; a full YAML parser is not
// available with stdlib only and is not needed here.
func credentialFromYAML(data, key string) (string, bool) {
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || !strings.HasPrefix(line, key) {
			continue
		}
		rest := strings.TrimSpace(line[len(key):])
		if !strings.HasPrefix(rest, ":") {
			continue
		}
		value := strings.TrimSpace(rest[1:])
		if value == "" {
			continue
		}
		if len(value) >= 2 {
			first, last := value[0], value[len(value)-1]
			if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		return strings.TrimSpace(value), true
	}
	return "", false
}

// loadCredential reads the OpenCode API key without ever printing it.
func loadCredential() (value, source string, err error) {
	if v := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")); v != "" {
		return v, "env:OPENCODE_API_KEY", nil
	}
	if v := strings.TrimSpace(os.Getenv(credKeyDsh)); v != "" {
		return v, "env:" + credKeyDsh, nil
	}
	home, herr := os.UserHomeDir()
	if herr != nil {
		return "", "", fmt.Errorf("no credential in env and no home dir: %w", herr)
	}
	path := filepath.Join(home, ".dsh", ".credentials.yaml")
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		return "", "", fmt.Errorf("no OPENCODE_API_KEY/OPENCODE_GO_API_KEY in env and cannot read %s: %w", path, rerr)
	}
	raw, ok := credentialFromYAML(string(data), credKeyDsh)
	if !ok {
		return "", "", fmt.Errorf("%s found but %s missing", path, credKeyDsh)
	}
	resolved, rerr := resolveCredentialValue(raw)
	if rerr != nil {
		return "", "", fmt.Errorf("resolve credential %s: %w", credKeyDsh, rerr)
	}
	if resolved == "" {
		return "", "", fmt.Errorf("credential %s resolved to an empty value", credKeyDsh)
	}
	return resolved, "file:" + path, nil
}

// envWith returns os.Environ() with the given keys replaced (not duplicated),
// so child getenv() deterministically sees the override.
func envWith(overrides map[string]string) []string {
	out := make([]string, 0, len(os.Environ())+len(overrides))
	for _, kv := range os.Environ() {
		idx := strings.IndexByte(kv, '=')
		if idx < 0 {
			out = append(out, kv)
			continue
		}
		if _, ok := overrides[kv[:idx]]; ok {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func (a *adapter) sessionHintPath() string {
	return filepath.Join(a.runDir, "session-file.txt")
}

func (a *adapter) readSessionHint() string {
	b, err := os.ReadFile(a.sessionHintPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (a *adapter) persistSessionHint() {
	if a.sessionFile == "" {
		return
	}
	_ = os.WriteFile(a.sessionHintPath(), []byte(a.sessionFile+"\n"), 0o644)
}

func (a *adapter) defaultSessionID() string {
	if a.cfg.AgentID != "" {
		return sanitizeName(a.cfg.AgentID)
	}
	return "s2-agent"
}

func (a *adapter) piArgs() []string {
	args := []string{
		"--mode", "rpc",
		"--provider", a.cfg.Provider,
		"--model", a.cfg.Model,
		"--session-dir", a.sessDir,
	}
	if a.cfg.SessionID != nil && strings.TrimSpace(*a.cfg.SessionID) != "" {
		requested := strings.TrimSpace(*a.cfg.SessionID)
		hint := a.readSessionHint()
		if hint != "" {
			if st, err := os.Stat(hint); err == nil && !st.IsDir() {
				// Exact session file wins: it survives cwd changes, which
				// --session-id does not (sessions are looked up per project).
				args = append(args, "--session", hint)
				return args
			}
		}
		args = append(args, "--session-id", requested)
		return args
	}
	args = append(args, "--session-id", a.defaultSessionID())
	return args
}

func (a *adapter) resolvePiCommand() (name string, args []string, err error) {
	piArgs := a.piArgs()
	bin := os.Getenv("PI_BIN")
	if bin == "" {
		bin = filepath.Join(a.exeDir, "node_modules", ".bin", "pi")
	}
	if st, serr := os.Stat(bin); serr == nil && !st.IsDir() {
		return bin, piArgs, nil
	}
	// Fallback for installs whose .bin shim is missing/broken: run the
	// bundled CLI entrypoint with node from PATH.
	cli := filepath.Join(a.exeDir, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
	if _, serr := os.Stat(cli); serr != nil {
		return "", nil, fmt.Errorf("pi CLI not found: neither %s nor %s exists (run ./build.sh after npm install)", bin, cli)
	}
	node, lerr := exec.LookPath("node")
	if lerr != nil {
		return "", nil, fmt.Errorf("pi CLI found at %s but node is not in PATH: %w", cli, lerr)
	}
	return node, append([]string{cli}, piArgs...), nil
}

func (a *adapter) spawnPi() error {
	name, args, err := a.resolvePiCommand()
	if err != nil {
		return err
	}
	cred, source, err := loadCredential()
	if err != nil {
		return fmt.Errorf("credential: %w", err)
	}
	a.cred = cred
	a.logf("credential source=%s len=%d", strings.SplitN(source, ":", 2)[0], len(cred))

	env := envWith(map[string]string{
		// Isolation: never touch ~/.pi. One agent = one pi home dir.
		"PI_CODING_AGENT_DIR":   a.homeDir,
		"PI_OFFLINE":            "1",
		"PI_SKIP_VERSION_CHECK": "1",
		"PI_TELEMETRY":          "0",
		// opencode-go built-in provider authenticates from OPENCODE_API_KEY.
		"OPENCODE_API_KEY": cred,
		// Keep the DSH name as well; harmless duplication, not logged.
		credKeyDsh: cred,
	})
	a.logf("spawn %s %s cwd=%s", name, strings.Join(redactArgs(args), " "), a.cwd)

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
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pi: %w", err)
	}
	a.cmd = cmd
	a.stdin = stdin
	go a.readStdout(stdout)
	go a.readStderr(stderr)
	go func() {
		a.childExit <- cmd.Wait()
	}()
	return nil
}

// readStdout reads pi stdout as byte stream, splitting only on LF, as required
// by the RPC framing rules (bufio line readers that treat U+2028 as a line
// break would corrupt JSON strings).
func (a *adapter) readStdout(r io.Reader) {
	br := bufio.NewReaderSize(r, 256*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if strings.TrimSpace(line) != "" {
				var rec rpcRecord
				if jerr := json.Unmarshal([]byte(line), &rec); jerr != nil {
					a.logf("unparsed pi stdout line (%d bytes): %v", len(line), jerr)
				} else {
					a.records <- &rec
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *adapter) readStderr(r io.Reader) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			a.stderrTail.Write([]byte(line))
			if a.debug {
				fmt.Fprintf(os.Stderr, "[pi] %s", line)
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *adapter) readStdin(r io.Reader) {
	br := bufio.NewReaderSize(r, 256*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if strings.TrimSpace(line) != "" {
				var in inbound
				if jerr := json.Unmarshal([]byte(line), &in); jerr != nil {
					a.logf("unparsed hub command (%d bytes): %v", len(line), jerr)
				} else {
					a.cmds <- in
				}
			}
		}
		if err != nil {
			a.cmds <- inbound{Type: "__eof"}
			return
		}
	}
}

// ---------------------------------------------------------------------------
// rpc write/request
// ---------------------------------------------------------------------------

func (a *adapter) nextID(prefix string) string {
	a.seq++
	return fmt.Sprintf("%s-%d", prefix, a.seq)
}

func (a *adapter) writeRPC(obj map[string]any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.stdin == nil {
		return errors.New("pi stdin is closed")
	}
	_, err = a.stdin.Write(append(b, '\n'))
	return err
}

func (a *adapter) request(prefix string, timeout time.Duration, payload map[string]any, onResp func(*rpcRecord), onTimeout func()) (string, error) {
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

func (a *adapter) notifyTimeout(m timeoutMsg) {
	select {
	case a.timeouts <- m:
	default:
	}
}

func (a *adapter) startTurnTimer(requestID string) {
	if _, ok := a.turnWatch[requestID]; ok {
		return
	}
	id := requestID
	a.turnWatch[requestID] = time.AfterFunc(turnTimeout, func() {
		a.notifyTimeout(timeoutMsg{kind: "turn", id: id})
	})
}

func (a *adapter) stopTurnTimer(requestID string) {
	if t, ok := a.turnWatch[requestID]; ok {
		t.Stop()
		delete(a.turnWatch, requestID)
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func (a *adapter) sanitize(s string) string {
	s = truncate(s, 1200)
	if a.cred != "" {
		s = strings.ReplaceAll(s, a.cred, "[REDACTED]")
	}
	return s
}

func redactArgs(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		if strings.HasPrefix(arg, "--api-key") || strings.HasPrefix(arg, "--api_key") {
			out[i] = "--api-key=[REDACTED]"
			continue
		}
		out[i] = arg
	}
	return out
}

func disposition(rec *rpcRecord) string {
	if len(rec.Data) == 0 {
		return ""
	}
	var d struct {
		Disposition string `json:"disposition"`
	}
	if err := json.Unmarshal(rec.Data, &d); err != nil {
		return ""
	}
	return d.Disposition
}

func responseError(rec *rpcRecord) string {
	if rec.Error != "" {
		return rec.Error
	}
	return "pi rejected the command"
}

func removeString(list []string, target string) []string {
	for i, v := range list {
		if v == target {
			return append(list[:i:i], list[i+1:]...)
		}
	}
	return list
}

// assistantText extracts the concatenated text blocks of an assistant message.
func assistantText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var msg struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return ""
	}
	if len(msg.Content) == 0 {
		return ""
	}
	var plain string
	if err := json.Unmarshal(msg.Content, &plain); err == nil {
		return plain
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(msg.Content, &blocks); err != nil {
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

// ---------------------------------------------------------------------------
// event handling
// ---------------------------------------------------------------------------

func (a *adapter) handleRecord(rec *rpcRecord) {
	switch rec.Type {
	case "response":
		a.handleResponse(rec)
	case "agent_start":
		a.handleAgentStart(rec)
	case "turn_start":
		a.logf("turn_start")
	case "turn_end":
		a.handleTurnEnd(rec)
	case "agent_end":
		willRetry := false
		if len(rec.Data) > 0 {
			var d struct {
				WillRetry bool `json:"willRetry"`
			}
			if err := json.Unmarshal(rec.Data, &d); err == nil {
				willRetry = d.WillRetry
			}
		}
		if willRetry {
			a.em.event("status", map[string]any{"phase": "agent_retry"})
		}
	case "agent_settled":
		a.handleAgentSettled(rec)
	case "tool_execution_start":
		a.em.event("status", map[string]any{
			"phase":      "tool_start",
			"tool":       rec.ToolName,
			"toolCallId": rec.ToolCallID,
		})
	case "tool_execution_end":
		isErr := rec.IsError != nil && *rec.IsError
		a.em.event("status", map[string]any{
			"phase":      "tool_end",
			"tool":       rec.ToolName,
			"toolCallId": rec.ToolCallID,
			"isError":    isErr,
		})
	case "extension_ui_request":
		a.handleExtensionUI(rec)
	case "error":
		a.em.event("error", map[string]any{
			"code":    "RUNTIME_ERROR",
			"message": a.sanitize(rec.Error + " " + string(rec.Message)),
		})
	case "message_start", "message_end", "message_update", "queue_update",
		"auto_retry_start", "auto_retry_end", "compaction_start", "compaction_end",
		"tool_execution_update", "bash_execution_update", "session_updated":
		// Consumed for lifecycle only; text is emitted from turn_end so that a
		// single text event always carries the complete assistant text.
		a.logf("rec %s", rec.Type)
	default:
		a.logf("unhandled pi record type=%q", rec.Type)
	}
}

func (a *adapter) handleResponse(rec *rpcRecord) {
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

func (a *adapter) handleExtensionUI(rec *rpcRecord) {
	// No approval gate is wired in this spike (capability approval=false).
	// Fail closed: cancel the dialog so pi does not hang on a blocking UI.
	a.em.event("status", map[string]any{
		"phase":  "extension_ui_request",
		"method": rec.Method,
		"note":   "approval not wired; auto-cancelled",
	})
	if err := a.writeRPC(map[string]any{
		"type":      "extension_ui_response",
		"id":        rec.ID,
		"cancelled": true,
	}); err != nil {
		a.logf("extension_ui_response write failed: %v", err)
	}
}

func (a *adapter) handleAgentStart(rec *rpcRecord) {
	a.streaming = true
	if a.current == "" {
		if len(a.awaitRun) > 0 {
			a.current = a.awaitRun[0]
			a.awaitRun = a.awaitRun[1:]
		}
		a.em.event("turn.start", map[string]any{"requestId": a.current})
		return
	}
	// A second agent_start while a request is still bound means pi restarted
	// the low-level run (retry/overflow recovery) inside the same turn.
	a.em.event("status", map[string]any{"phase": "agent_restart", "requestId": a.current})
}

func (a *adapter) handleTurnEnd(rec *rpcRecord) {
	text := assistantText(rec.Message)
	if text != "" {
		a.em.event("text", map[string]any{"text": text})
	}
}

func (a *adapter) handleAgentSettled(rec *rpcRecord) {
	aborted := rec.Aborted != nil && *rec.Aborted
	a.streaming = false
	requestID := a.current
	if requestID == "" && len(a.awaitRun) > 0 {
		// Defensive: a prompt was accepted but its agent_start was never seen.
		requestID = a.awaitRun[0]
		a.awaitRun = a.awaitRun[1:]
	}
	if requestID != "" {
		a.stopTurnTimer(requestID)
		reason := "end_turn"
		if aborted {
			reason = "aborted"
		}
		a.em.event("turn.end", map[string]any{
			"reason":    reason,
			"requestId": requestID,
			"aborted":   aborted,
		})
	}
	a.current = ""
}

func (a *adapter) onResponseTimeout(id string) {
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

func (a *adapter) onTurnTimeout(requestID string) {
	delete(a.turnWatch, requestID)
	a.awaitRun = removeString(a.awaitRun, requestID)
	running := a.current == requestID
	if running {
		a.sendAbort()
	}
	a.em.event("error", map[string]any{
		"code":    "TURN_TIMEOUT",
		"message": fmt.Sprintf("pi turn did not settle within %s", turnTimeout),
	})
	a.em.event("turn.end", map[string]any{
		"reason":    "timeout",
		"requestId": requestID,
	})
	if running {
		a.current = ""
		a.streaming = false
	}
}

// ---------------------------------------------------------------------------
// hub command handling
// ---------------------------------------------------------------------------

func (a *adapter) handleInbound(in inbound) {
	if !a.ready && in.Type != "stop" {
		a.queue = append(a.queue, in)
		return
	}
	switch in.Type {
	case "send":
		a.handleSend(in)
	case "stop":
		a.logf("stop received, shutting down")
		a.shutdown(0)
	case "cancel":
		a.sendAbort()
		a.em.event("status", map[string]any{"phase": "cancel_requested", "requestId": in.RequestID})
	case "__eof":
		a.logf("hub stdin closed, shutting down")
		a.shutdown(0)
	default:
		a.logf("unknown hub command type=%q", in.Type)
	}
}

func (a *adapter) handleSend(in inbound) {
	requestID := in.RequestID
	if requestID == "" {
		requestID = a.nextID("send")
	}
	text := in.Text
	if strings.TrimSpace(text) == "" {
		a.em.sendResult(requestID, false, false, "EMPTY_TEXT", "send.text is empty")
		return
	}
	mode := in.Mode
	if mode == "" {
		mode = "followup"
	}
	switch mode {
	case "followup":
		a.sendPrompt(requestID, text)
	case "steer":
		a.sendSteer(requestID, text)
	default:
		// Per contract: never silently degrade an unsupported mode.
		a.em.sendResult(requestID, false, false, "UNSUPPORTED_MODE", "pi adapter does not support mode "+mode)
	}
}

func (a *adapter) sendPrompt(requestID, text string) {
	a.awaitRun = append(a.awaitRun, requestID)
	a.startTurnTimer(requestID)
	payload := map[string]any{"type": "prompt", "message": text}
	if a.streaming {
		// pi requires an explicit streamingBehavior while a run is active.
		payload["streamingBehavior"] = "followUp"
	}
	a.logf("prompt requestId=%s len=%d streaming=%v", requestID, len(text), a.streaming)
	_, err := a.request("prompt", sendAckTimeout, payload, func(rec *rpcRecord) {
		ok := rec.Success != nil && *rec.Success
		if !ok {
			a.awaitRun = removeString(a.awaitRun, requestID)
			if a.current == requestID {
				a.current = ""
				a.stopTurnTimer(requestID)
				a.em.event("turn.end", map[string]any{"reason": "send_failed", "requestId": requestID})
			}
			a.em.sendResult(requestID, false, false, "SEND_REJECTED", a.sanitize(responseError(rec)))
			return
		}
		disp := disposition(rec)
		switch disp {
		case "handled":
			a.awaitRun = removeString(a.awaitRun, requestID)
			a.stopTurnTimer(requestID)
			if a.current == requestID {
				a.current = ""
			}
			a.em.sendResult(requestID, true, false, "", "")
			a.em.event("turn.end", map[string]any{"reason": "handled", "requestId": requestID})
		default:
			a.em.sendResult(requestID, true, true, "", "")
			if disp == "" {
				a.logf("prompt acks without disposition requestId=%s", requestID)
			}
		}
	}, func() {
		a.awaitRun = removeString(a.awaitRun, requestID)
		a.stopTurnTimer(requestID)
		a.em.sendResult(requestID, false, false, "SEND_TIMEOUT", "pi did not acknowledge prompt")
	})
	if err != nil {
		a.awaitRun = removeString(a.awaitRun, requestID)
		a.stopTurnTimer(requestID)
		a.em.sendResult(requestID, false, false, "PI_WRITE_FAILED", err.Error())
	}
}

func (a *adapter) sendSteer(requestID, text string) {
	a.logf("steer requestId=%s len=%d streaming=%v", requestID, len(text), a.streaming)
	_, err := a.request("steer", sendAckTimeout, map[string]any{
		"type":    "steer",
		"message": text,
	}, func(rec *rpcRecord) {
		ok := rec.Success != nil && *rec.Success
		if !ok {
			a.em.sendResult(requestID, false, false, "SEND_REJECTED", a.sanitize(responseError(rec)))
			return
		}
		a.em.sendResult(requestID, true, true, "", "")
		a.em.event("status", map[string]any{"phase": "steer_queued", "disposition": disposition(rec)})
	}, func() {
		a.em.sendResult(requestID, false, false, "SEND_TIMEOUT", "pi did not acknowledge steer")
	})
	if err != nil {
		a.em.sendResult(requestID, false, false, "PI_WRITE_FAILED", err.Error())
	}
}

func (a *adapter) sendAbort() {
	_, _ = a.request("abort", 10*time.Second, map[string]any{"type": "abort"},
		func(rec *rpcRecord) {
			ok := rec.Success != nil && *rec.Success
			a.logf("abort acked ok=%v", ok)
		}, nil)
}

// ---------------------------------------------------------------------------
// lifecycle
// ---------------------------------------------------------------------------

func (a *adapter) fatal(code, message string) {
	a.em.fatal(code, message)
	a.shutdown(1)
}

func (a *adapter) handleInitResponse(rec *rpcRecord) {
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
	if !strings.EqualFold(a.modelID, a.cfg.Model) {
		a.em.event("status", map[string]any{
			"phase":    "model_mismatch",
			"expected": a.cfg.Model,
			"actual":   a.modelID,
		})
	}
	if a.cfg.SessionID != nil && strings.TrimSpace(*a.cfg.SessionID) != "" && a.sessionID != strings.TrimSpace(*a.cfg.SessionID) {
		a.em.event("status", map[string]any{
			"phase":    "resume_id_mismatch",
			"expected": strings.TrimSpace(*a.cfg.SessionID),
			"actual":   a.sessionID,
		})
	}
	a.persistSessionHint()
	a.ready = true
	a.logf("ready sessionId=%s model=%s provider=%s", a.sessionID, a.modelID, a.providerID)
	a.em.ready("pi", a.sessionID, a.modelID, a.providerID)
	queued := a.queue
	a.queue = nil
	for _, in := range queued {
		a.handleInbound(in)
	}
}

func (a *adapter) onChildExit(err error) {
	a.childDown = true
	if a.shutdownStarted {
		return
	}
	msg := "pi process exited unexpectedly"
	if err != nil {
		msg += ": " + err.Error()
	}
	tail := strings.TrimSpace(a.sanitize(a.stderrTail.String()))
	if tail != "" {
		msg += "; stderr tail: " + truncate(tail, 800)
	}
	a.em.fatal("PI_EXITED", msg)
	a.shutdown(1)
}

func (a *adapter) stopChild() {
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
	case <-time.After(childShutdownGrace):
	}
	if a.cmd != nil && a.cmd.Process != nil {
		_ = a.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-a.childExit:
		a.childDown = true
		return
	case <-time.After(2 * time.Second):
	}
	if a.cmd != nil && a.cmd.Process != nil {
		_ = a.cmd.Process.Kill()
	}
	select {
	case <-a.childExit:
		a.childDown = true
	case <-time.After(time.Second):
	}
}

func (a *adapter) shutdown(code int) {
	if a.shutdownStarted {
		return
	}
	a.shutdownStarted = true
	for id, t := range a.turnWatch {
		t.Stop()
		delete(a.turnWatch, id)
	}
	for id, call := range a.pending {
		if call.timer != nil {
			call.timer.Stop()
		}
		delete(a.pending, id)
	}
	a.logf("shutdown code=%d", code)
	a.stopChild()
	os.Exit(code)
}

// ---------------------------------------------------------------------------
// main loop
// ---------------------------------------------------------------------------

func (a *adapter) loop() {
	initTimeoutTimer := time.AfterFunc(initTimeout, func() {
		a.notifyTimeout(timeoutMsg{kind: "init"})
	})
	var initID string
	if id, err := a.request("init", 0, map[string]any{"type": "get_state"}, a.handleInitResponse, nil); err != nil {
		a.fatal("PI_WRITE_FAILED", "cannot send get_state: "+err.Error())
		return
	} else {
		initID = id
	}
	a.initID = initID
	a.logf("waiting for get_state response id=%s", initID)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	for {
		select {
		case rec := <-a.records:
			a.handleRecord(rec)
		case in := <-a.cmds:
			a.handleInbound(in)
		case err := <-a.childExit:
			a.childDown = true
			a.onChildExit(err)
		case msg := <-a.timeouts:
			switch msg.kind {
			case "init":
				a.fatal("PI_INIT_TIMEOUT", fmt.Sprintf("pi did not answer get_state within %s", initTimeout))
			case "response":
				a.onResponseTimeout(msg.id)
			case "turn":
				a.onTurnTimeout(msg.id)
			}
		case sig := <-sigCh:
			a.logf("received signal %v", sig)
			a.shutdown(0)
		}
		if a.ready && initTimeoutTimer != nil {
			initTimeoutTimer.Stop()
			initTimeoutTimer = nil
		}
	}
}

func main() {
	configPath := flag.String("config", "", "path to adapter config JSON")
	showVersion := flag.Bool("version", false, "print adapter version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("pi-adapter %s\n", adapterVersion)
		return
	}
	if strings.TrimSpace(*configPath) == "" {
		fmt.Fprintln(os.Stderr, "usage: adapter --config <config.json>")
		os.Exit(2)
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		newEmitter().fatal("CONFIG_ERROR", err.Error())
		os.Exit(2)
	}

	em := newEmitter()
	a := newAdapter(cfg, em)
	if err := a.setupPaths(); err != nil {
		em.fatal("PATH_ERROR", err.Error())
		os.Exit(2)
	}
	if err := a.spawnPi(); err != nil {
		em.fatal("PI_SPAWN_FAILED", err.Error())
		os.Exit(2)
	}
	go a.readStdin(os.Stdin)
	a.loop()
}
