// Command adapter is the S2 (stage-2) Codex adapter.
//
// It implements the hub<->adapter stdio JSONL contract from
// spike/stage2/s2/CONTRACT.md and drives a real Codex turn through
// `codex app-server` (JSON-RPC over stdio).
//
// Hub -> adapter (stdin, one JSON per line):
//
//	{"type":"send","requestId":"r1","text":"...","mode":"followup|steer"}
//	{"type":"stop"}
//
// Adapter -> hub (stdout, one JSON per line):
//
//	{"type":"ready",   "runtime":"codex","sessionId":"<threadId>",
//	 "capabilities":{"followup":true,"steer":true,"resume":true,"cancel":true},
//	 "model":"...","provider":"..."}
//	{"type":"send_result","requestId":"r1","ok":true,"applied":true}
//	{"type":"event","event":"turn.start|text|turn.end|status|error","data":{...}}
//	{"type":"fatal","error":{"code":"...","message":"..."}}
//
// Only the Go standard library is used.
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
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	adapterVersion = "0.1.0"
	adapterName    = "agent-group-s2-codex-adapter"

	defaultModel = "gpt-5.6-luna"
	defaultAlt   = "gpt-6-luna"

	defaultRuntime = "codex"
	defaultEffort  = "low"
	defaultSandbox = "read-only"
	defaultPolicy  = "never"

	initTimeout       = 30 * time.Second
	threadTimeout     = 90 * time.Second
	turnStartTimeout  = 45 * time.Second
	steerTimeout      = 30 * time.Second
	interruptTimeout  = 10 * time.Second
	defaultTurnLimit  = 170 * time.Second
	minTurnLimit      = 30 * time.Second
	maxTurnLimit      = 175 * time.Second
	shutdownGrace     = 4 * time.Second
	processKillGrace  = 3 * time.Second
	maxCodexLineBytes = 32 << 20
	maxStderrLines    = 40
)

// ---------------------------------------------------------------------------
// config
// ---------------------------------------------------------------------------

// config is the `--config <json>` document. The six CONTRACT.md fields are
// mandatory; the rest are optional spike extensions (documented in NOTES.md).
type config struct {
	AgentID   string  `json:"agentId"`
	Runtime   string  `json:"runtime"`
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	Cwd       string  `json:"cwd"`
	SessionID *string `json:"sessionId"`

	Effort         string   `json:"effort"`         // codex reasoning effort, default "low"
	Sandbox        string   `json:"sandbox"`        // thread sandbox, default "read-only"
	ApprovalPolicy string   `json:"approvalPolicy"` // thread approval policy, default "never"
	CodexBin       string   `json:"codexBin"`       // default: $CODEX_BIN or "codex"
	CodexArgs      []string `json:"codexArgs"`      // extra `codex app-server` args
	FallbackModels []string `json:"fallbackModels"` // default ["gpt-6-luna"]
	TurnTimeoutMs  int64    `json:"turnTimeoutMs"`  // per-turn hard timeout, default 170000
	StreamDeltas   *bool    `json:"streamDeltas"`   // emit text.delta extras, default false
	ExtraEvents    *bool    `json:"extraEvents"`    // emit text.delta/tool/approval extras
	ApprovalMode   string   `json:"approvalMode"`   // "decline" (default) | "accept"
	DisableUserMCP *bool    `json:"disableUserMcp"` // codex -c mcp_servers={}, default true
	Debug          *bool    `json:"debug"`          // frame logging on stderr
}

// normalize fills defaults and validates the mandatory parts.
func (c *config) normalize() error {
	if c.Runtime != "" && c.Runtime != defaultRuntime {
		return fmt.Errorf("config runtime %q does not match codex adapter", c.Runtime)
	}
	if c.Model == "" {
		c.Model = defaultModel
	}
	if c.Effort == "" {
		c.Effort = defaultEffort
	}
	if c.Sandbox == "" {
		c.Sandbox = defaultSandbox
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
	if c.TurnTimeoutMs <= 0 {
		c.TurnTimeoutMs = defaultTurnLimit.Milliseconds()
	}
	t := time.Duration(c.TurnTimeoutMs) * time.Millisecond
	if t < minTurnLimit {
		t = minTurnLimit
	}
	if t > maxTurnLimit {
		t = maxTurnLimit
	}
	c.TurnTimeoutMs = t.Milliseconds()
	if c.CodexBin == "" {
		c.CodexBin = os.Getenv("CODEX_BIN")
	}
	if c.CodexBin == "" {
		c.CodexBin = "codex"
	}
	return nil
}

// candidates returns the model attempt order: configured model first, then the
// fallback list (default gpt-6-luna).
func (c *config) candidates() []string {
	out := []string{c.Model}
	fallbacks := c.FallbackModels
	if len(fallbacks) == 0 {
		fallbacks = []string{defaultAlt}
	}
	for _, m := range fallbacks {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		dup := false
		for _, seen := range out {
			if seen == m {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, m)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// stdout emitter (adapter -> hub)
// ---------------------------------------------------------------------------

type emitter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func newEmitter(w io.Writer) *emitter {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &emitter{enc: enc}
}

func (e *emitter) emit(v any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.enc.Encode(v) // Encode writes one JSON document + '\n'
}

type capabilities struct {
	Followup bool `json:"followup"`
	Steer    bool `json:"steer"`
	Resume   bool `json:"resume"`
	Cancel   bool `json:"cancel"`
}

type outError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type outReady struct {
	Type         string       `json:"type"`
	Runtime      string       `json:"runtime"`
	SessionID    string       `json:"sessionId"`
	Capabilities capabilities `json:"capabilities"`
	Model        string       `json:"model"`
	Provider     string       `json:"provider"`
}

type outSendResult struct {
	Type      string    `json:"type"`
	RequestID string    `json:"requestId"`
	OK        bool      `json:"ok"`
	Applied   bool      `json:"applied"`
	Error     *outError `json:"error,omitempty"`
}

type outEvent struct {
	Type  string         `json:"type"`
	Event string         `json:"event"`
	Data  map[string]any `json:"data"`
}

type outFatal struct {
	Type  string   `json:"type"`
	Error outError `json:"error"`
}

// ---------------------------------------------------------------------------
// hub -> adapter messages
// ---------------------------------------------------------------------------

type inMessage struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Text      string `json:"text"`
	Mode      string `json:"mode"`
}

// ---------------------------------------------------------------------------
// codex app-server JSON-RPC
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

// callResult is the outcome of one client->server request.
type callResult struct {
	result  json.RawMessage
	rpcErr  *rpcError
	errCode string
	errMsg  string
}

func (c callResult) failed() bool {
	return c.rpcErr != nil || c.errCode != ""
}

func (c callResult) describe() string {
	if c.rpcErr != nil {
		msg := c.rpcErr.Message
		if msg == "" {
			msg = "json-rpc error"
		}
		return fmt.Sprintf("%s (code=%d)", truncate(msg, 1500), c.rpcErr.Code)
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

// ---------------------------------------------------------------------------
// adapter
// ---------------------------------------------------------------------------

type timerKind int

const (
	timerRPC timerKind = iota
	timerTurnLimit
	timerForceEnd
	timerShutdown
)

type timerEvent struct {
	kind  timerKind
	token int64
}

type stdinLine []byte
type stdinEOF struct{}
type procExited struct{}
type rpcReceived struct{ msg *rpcMessage }

type pendingSend struct {
	requestID string
	text      string
	mode      string
	queued    bool
	// resultSent guards the one-send_result-per-send contract rule: retries and
	// queue transitions must not emit a second response for the same requestId.
	resultSent bool
	// fallbackTried marks that this send already retried with an alternate model.
	fallbackTried bool
}

type adapter struct {
	cfg  config
	emit *emitter

	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	stderr   io.ReadCloser
	errRing  *stderrRing
	exited   bool
	procErr  error
	procDone chan struct{}

	nextID  int64
	pending map[int64]pendingCall

	threadID      string
	threadPath    string
	model         string
	modelProvider string
	candidates    []string
	modelIdx      int
	sessionArg    string // configured sessionId to resume, "" for a fresh thread

	activeTurn   string
	turnStarting bool
	current      *pendingSend
	queue        []*pendingSend
	turnSeq      int64
	hasText      bool

	stopping bool
	finished bool

	events    chan any
	timerCh   chan timerEvent
	signalCh  chan os.Signal
	done      chan struct{}
	startedAt time.Time
}

func newAdapter(cfg config) *adapter {
	streamDeltas := false
	if cfg.StreamDeltas != nil {
		streamDeltas = *cfg.StreamDeltas
	}
	extra := streamDeltas
	if cfg.ExtraEvents != nil {
		extra = *cfg.ExtraEvents
	}
	// Store the resolved flag back into the config copy.
	cfg.StreamDeltas = &streamDeltas
	cfg.ExtraEvents = &extra

	a := &adapter{
		cfg:        cfg,
		emit:       newEmitter(os.Stdout),
		stderr:     nil,
		errRing:    &stderrRing{},
		procDone:   make(chan struct{}),
		pending:    make(map[int64]pendingCall),
		candidates: cfg.candidates(),
		events:     make(chan any, 4096),
		timerCh:    make(chan timerEvent, 256),
		signalCh:   make(chan os.Signal, 4),
		done:       make(chan struct{}),
		startedAt:  time.Now(),
	}
	if cfg.SessionID != nil {
		a.sessionArg = strings.TrimSpace(*cfg.SessionID)
	}
	return a
}

func (a *adapter) debugf(format string, args ...any) {
	debugOn := false
	if a.cfg.Debug != nil {
		debugOn = *a.cfg.Debug
	}
	if debugOn {
		fmt.Fprintf(os.Stderr, "[%s +%dms] %s\n", adapterName,
			time.Since(a.startedAt).Milliseconds(), fmt.Sprintf(format, args...))
	}
}

func (a *adapter) event(name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	a.emit.emit(outEvent{Type: "event", Event: name, Data: data})
}

func (a *adapter) status(data map[string]any) {
	a.event("status", data)
}

func (a *adapter) errEvent(code, message string) {
	a.event("error", map[string]any{"code": code, "message": message})
}

func (a *adapter) sendResult(requestID string, ok, applied bool, errCode, errMsg string) {
	msg := outSendResult{Type: "send_result", RequestID: requestID, OK: ok, Applied: applied}
	if !ok {
		msg.Error = &outError{Code: errCode, Message: truncate(errMsg, 2000)}
	}
	a.emit.emit(msg)
}

// sendResultOnce emits at most one send_result per hub send.
func (a *adapter) sendResultOnce(ps *pendingSend, ok, applied bool, errCode, errMsg string) {
	if ps.resultSent {
		return
	}
	ps.resultSent = true
	a.sendResult(ps.requestID, ok, applied, errCode, errMsg)
}

// fatal reports an unrecoverable error and exits non-zero.
func (a *adapter) fatal(code, message string) {
	message = truncate(message, 4000)
	a.emit.emit(outFatal{Type: "fatal", Error: outError{Code: code, Message: message}})
	a.finish(1)
}

// finish tears the runtime down and exits with code.
func (a *adapter) finish(code int) {
	if a.finished {
		return
	}
	a.finished = true
	close(a.done)
	if a.stdin != nil {
		_ = a.stdin.Close()
	}
	if a.cmd != nil && a.cmd.Process != nil && !a.exited {
		_ = a.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-a.procDone:
		case <-time.After(processKillGrace):
			_ = a.cmd.Process.Kill()
			select {
			case <-a.procDone:
			case <-time.After(2 * time.Second):
			}
		}
	}
	os.Exit(code)
}

// ---------------------------------------------------------------------------
// timers / scheduling
// ---------------------------------------------------------------------------

func (a *adapter) schedule(kind timerKind, token int64, d time.Duration) {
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

func (a *adapter) onTimer(t timerEvent) {
	switch t.kind {
	case timerRPC:
		call, ok := a.pending[t.token]
		if !ok {
			return // response already handled
		}
		delete(a.pending, t.token)
		a.debugf("rpc timeout method=%s id=%d", call.method, t.token)
		call.cb(callResult{
			errCode: "RPC_TIMEOUT",
			errMsg:  fmt.Sprintf("codex app-server request %q timed out", call.method),
		})
	case timerTurnLimit:
		if t.token != a.turnSeq || a.activeTurn == "" {
			return
		}
		turnID := a.activeTurn
		a.errEvent("TURN_TIMEOUT", fmt.Sprintf("turn %s exceeded the %dms adapter turn limit; interrupting", turnID, a.cfg.TurnTimeoutMs))
		a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": turnID},
			interruptTimeout, func(cr callResult) {})
		a.schedule(timerForceEnd, a.turnSeq, 5*time.Second)
	case timerForceEnd:
		if t.token != a.turnSeq || a.activeTurn == "" {
			return
		}
		turnID := a.activeTurn
		a.debugf("force-ending turn %s after interrupt grace", turnID)
		a.event("turn.end", map[string]any{"turnId": turnID, "reason": "timeout"})
		a.activeTurn = ""
		a.current = nil
		a.turnStarting = false
		a.turnSeq++
		if a.stopping {
			a.finish(0)
			return
		}
		a.maybeStartNext()
	case timerShutdown:
		if !a.stopping {
			return
		}
		if a.activeTurn != "" {
			turnID := a.activeTurn
			a.event("turn.end", map[string]any{
				"turnId": turnID,
				"reason": "interrupted",
				"note":   "shutdown before codex turn/completed",
			})
			a.activeTurn = ""
		}
		a.finish(0)
	}
}

// ---------------------------------------------------------------------------
// codex app-server process
// ---------------------------------------------------------------------------

func (a *adapter) spawnCodex() error {
	args := []string{"app-server"}
	disableMCP := true
	if a.cfg.DisableUserMCP != nil {
		disableMCP = *a.cfg.DisableUserMCP
	}
	// The native multi_agent feature must stay off for a single-agent hub
	// adapter (it spawns nested Codex agents otherwise).
	args = append(args, "--disable", "multi_agent")
	if disableMCP {
		// Hermetic runtime: do not spawn the user's per-machine MCP servers for
		// every adapter process. Tool/MCP wiring is out of scope for this spike.
		args = append(args, "-c", "mcp_servers={}")
	}
	args = append(args, a.cfg.CodexArgs...)

	cmd := exec.Command(a.cfg.CodexBin, args...)
	cmd.Dir = a.cfg.Cwd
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
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s %s: %w", a.cfg.CodexBin, strings.Join(args, " "), err)
	}
	a.cmd = cmd
	a.stdin = stdin
	a.stdout = stdout
	a.stderr = stderr

	go a.readCodexStdout()
	go a.readCodexStderr()
	go a.readHubStdin()
	go func() {
		err := cmd.Wait()
		a.procErr = err
		close(a.procDone)
		select {
		case a.events <- procExited{}:
		case <-a.done:
		}
	}()
	return nil
}

func (a *adapter) readCodexStdout() {
	sc := bufio.NewScanner(a.stdout)
	sc.Buffer(make([]byte, 64*1024), maxCodexLineBytes)
	for sc.Scan() {
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			a.debugf("codex stdout non-JSON: %s", truncate(string(line), 300))
			continue
		}
		a.debugf("<- %s", truncate(string(line), 600))
		select {
		case a.events <- rpcReceived{msg: &msg}:
		case <-a.done:
			return
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
		a.debugf("codex stdout reader stopped: %v", err)
	}
}

func (a *adapter) readCodexStderr() {
	sc := bufio.NewScanner(a.stderr)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		a.errRing.add(sc.Text())
	}
}

func (a *adapter) readHubStdin() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		select {
		case a.events <- stdinLine(line):
		case <-a.done:
			return
		}
	}
	select {
	case a.events <- stdinEOF{}:
	case <-a.done:
	}
}

// writeRPC sends one JSON-RPC frame to codex app-server.
func (a *adapter) writeRPC(v any) {
	if a.stdin == nil {
		return
	}
	buf, err := json.Marshal(v)
	if err != nil {
		a.debugf("marshal rpc frame: %v", err)
		return
	}
	buf = append(buf, '\n')
	a.debugf("-> %s", truncate(string(buf), 600))
	if _, err := a.stdin.Write(buf); err != nil {
		a.debugf("write to codex stdin: %v", err)
	}
}

// request issues a JSON-RPC request; cb runs in the event loop when the
// response (or timeout) arrives.
func (a *adapter) request(method string, params any, timeout time.Duration, cb func(callResult)) {
	a.nextID++
	id := a.nextID
	a.pending[id] = pendingCall{method: method, cb: cb}
	raw, err := json.Marshal(params)
	if err != nil {
		delete(a.pending, id)
		cb(callResult{errCode: "BAD_REQUEST", errMsg: err.Error()})
		return
	}
	a.writeRPC(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  json.RawMessage(raw),
	})
	a.schedule(timerRPC, id, timeout)
}

// respondServerRequest answers a server->client request.
func (a *adapter) respondServerRequest(id json.RawMessage, result any) {
	a.writeRPC(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (a *adapter) respondServerRequestError(id json.RawMessage, code int, message string) {
	a.writeRPC(map[string]any{"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": message}})
}

// ---------------------------------------------------------------------------
// startup: initialize -> thread/start | thread/resume -> ready
// ---------------------------------------------------------------------------

func (a *adapter) start() {
	if err := a.spawnCodex(); err != nil {
		a.fatal("SPAWN_FAILED", err.Error())
	}
	a.debugf("codex app-server started pid=%d models=%v", a.cmd.Process.Pid, a.candidates)
	a.request("initialize", map[string]any{
		"clientInfo": map[string]any{"name": adapterName, "version": adapterVersion},
	}, initTimeout, a.onInitialized)
}

func (a *adapter) onInitialized(cr callResult) {
	if cr.failed() {
		a.fatal("INIT_FAILED", "codex app-server initialize failed: "+cr.describe())
		return
	}
	var init struct {
		UserAgent string `json:"userAgent"`
		CodexHome string `json:"codexHome"`
	}
	_ = json.Unmarshal(cr.result, &init)
	a.debugf("initialized userAgent=%q codexHome=%q", init.UserAgent, init.CodexHome)
	if a.sessionArg != "" {
		a.resumeThread()
		return
	}
	a.startThread()
}

type threadInfo struct {
	Thread struct {
		ID        string `json:"id"`
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
	} `json:"thread"`
	Model         string `json:"model"`
	ModelProvider string `json:"modelProvider"`
}

func (a *adapter) threadParams() map[string]any {
	params := map[string]any{
		"cwd":            a.cfg.Cwd,
		"sandbox":        a.cfg.Sandbox,
		"approvalPolicy": a.cfg.ApprovalPolicy,
	}
	if a.cfg.Provider != "" {
		params["modelProvider"] = a.cfg.Provider
	}
	return params
}

func (a *adapter) startThread() {
	model := a.candidates[a.modelIdx]
	params := a.threadParams()
	params["model"] = model
	a.request("thread/start", params, threadTimeout, func(cr callResult) {
		if cr.failed() {
			if a.modelIdx+1 < len(a.candidates) {
				a.modelIdx++
				a.debugf("thread/start failed for model %s (%s); retrying with %s",
					model, cr.describe(), a.candidates[a.modelIdx])
				a.status(map[string]any{
					"level":   "warning",
					"message": "thread/start failed for " + model + "; retrying with " + a.candidates[a.modelIdx],
				})
				a.startThread()
				return
			}
			a.fatal("THREAD_START_FAILED", "codex thread/start failed: "+cr.describe())
			return
		}
		a.onThreadReady(cr.result, model)
	})
}

func (a *adapter) resumeThread() {
	params := a.threadParams()
	params["threadId"] = a.sessionArg
	params["model"] = a.candidates[a.modelIdx]
	a.request("thread/resume", params, threadTimeout, func(cr callResult) {
		if cr.failed() {
			a.debugf("thread/resume %s failed: %s; starting a new thread", a.sessionArg, cr.describe())
			a.status(map[string]any{
				"level":   "warning",
				"message": "thread/resume failed for " + a.sessionArg + "; started a new thread instead",
			})
			a.sessionArg = ""
			a.startThread()
			return
		}
		a.onThreadReady(cr.result, a.candidates[a.modelIdx])
	})
}

func (a *adapter) onThreadReady(raw json.RawMessage, requestedModel string) {
	var info threadInfo
	if err := json.Unmarshal(raw, &info); err != nil || info.Thread.ID == "" {
		a.fatal("THREAD_START_FAILED", "codex thread start/resume returned no thread id: "+truncate(string(raw), 1500))
		return
	}
	a.threadID = info.Thread.ID
	a.threadPath = info.Thread.Path
	a.model = info.Model
	if a.model == "" {
		a.model = requestedModel
	}
	a.modelProvider = info.ModelProvider
	if a.cfg.Provider != "" {
		a.modelProvider = a.cfg.Provider
	}
	a.debugf("thread ready id=%s model=%s provider=%s path=%s",
		a.threadID, a.model, a.modelProvider, a.threadPath)
	a.emit.emit(outReady{
		Type:      "ready",
		Runtime:   defaultRuntime,
		SessionID: a.threadID,
		Capabilities: capabilities{
			Followup: true,
			Steer:    true,
			Resume:   true,
			Cancel:   true,
		},
		Model:    a.model,
		Provider: a.modelProvider,
	})
}

// ---------------------------------------------------------------------------
// event loop
// ---------------------------------------------------------------------------

func (a *adapter) run() {
	signal.Notify(a.signalCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for sig := range a.signalCh {
			select {
			case a.events <- sig:
			case <-a.done:
				return
			}
		}
	}()
	a.start()
	for {
		select {
		case ev := <-a.events:
			a.dispatch(ev)
		case t := <-a.timerCh:
			a.onTimer(t)
		}
		if a.finished {
			return
		}
	}
}

func (a *adapter) dispatch(ev any) {
	switch e := ev.(type) {
	case stdinLine:
		a.onHubLine(e)
	case stdinEOF:
		a.debugf("hub stdin closed")
		a.beginShutdown("stdin-eof")
	case rpcReceived:
		a.onCodexMessage(e.msg)
	case procExited:
		a.onProcExited()
	case timerEvent:
		a.onTimer(e)
	case os.Signal:
		a.debugf("received signal %s", e)
		a.beginShutdown("signal")
	}
}

func (a *adapter) beginShutdown(reason string) {
	if a.stopping {
		return
	}
	a.stopping = true
	a.debugf("shutdown requested reason=%s activeTurn=%q", reason, a.activeTurn)
	if a.activeTurn == "" && !a.turnStarting {
		a.finish(0)
		return
	}
	if a.activeTurn != "" {
		turnID := a.activeTurn
		a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": turnID},
			interruptTimeout, func(cr callResult) {})
	}
	a.schedule(timerShutdown, 0, shutdownGrace)
}

// ---------------------------------------------------------------------------
// hub commands
// ---------------------------------------------------------------------------

func (a *adapter) onHubLine(line []byte) {
	var msg inMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		a.debugf("invalid hub JSON: %s", truncate(string(line), 300))
		a.errEvent("INVALID_MESSAGE", "adapter could not parse hub message")
		return
	}
	switch msg.Type {
	case "send":
		if a.stopping {
			a.sendResult(msg.RequestID, false, false, "SHUTTING_DOWN", "adapter is shutting down")
			return
		}
		a.onSend(msg)
	case "stop":
		a.debugf("hub stop command")
		a.beginShutdown("stop")
	default:
		a.debugf("unknown hub message type %q", msg.Type)
		a.errEvent("UNKNOWN_MESSAGE", "unsupported hub message type: "+msg.Type)
	}
}

func (a *adapter) onSend(msg inMessage) {
	mode := msg.Mode
	if mode == "" {
		mode = "followup"
	}
	switch mode {
	case "followup":
		a.onFollowup(msg.RequestID, msg.Text)
	case "steer":
		a.onSteer(msg.RequestID, msg.Text)
	default:
		a.sendResult(msg.RequestID, false, false, "UNSUPPORTED_MODE",
			"codex adapter does not support mode "+mode)
	}
}

func (a *adapter) onFollowup(requestID, text string) {
	if a.threadID == "" {
		a.sendResult(requestID, false, false, "NO_SESSION", "codex thread is not ready yet")
		return
	}
	ps := &pendingSend{requestID: requestID, text: text, mode: "followup"}
	if a.activeTurn != "" || a.turnStarting {
		ps.queued = true
		a.queue = append(a.queue, ps)
		a.debugf("followup requestId=%s queued (%d waiting)", requestID, len(a.queue))
		a.sendResultOnce(ps, true, true, "", "")
		return
	}
	a.startTurn(ps, "")
}

func (a *adapter) onSteer(requestID, text string) {
	if a.threadID == "" {
		a.sendResult(requestID, false, false, "NO_SESSION", "codex thread is not ready yet")
		return
	}
	if a.activeTurn == "" {
		// Codex can only inject into an active turn. Do not silently degrade a
		// steer into a followup: the hub must decide (ADR-0002 semantics).
		a.sendResult(requestID, false, false, "NO_ACTIVE_TURN",
			"turn/steer requires an active turn; send mode=followup to start one")
		return
	}
	turnID := a.activeTurn
	params := map[string]any{
		"threadId":       a.threadID,
		"expectedTurnId": turnID,
		"input": []any{map[string]any{
			"type":          "text",
			"text":          text,
			"text_elements": []any{},
		}},
	}
	a.request("turn/steer", params, steerTimeout, func(cr callResult) {
		if cr.failed() {
			a.debugf("turn/steer rejected: %s", cr.describe())
			a.sendResult(requestID, false, false, "STEER_REJECTED", "codex turn/steer rejected: "+cr.describe())
			return
		}
		a.sendResult(requestID, true, true, "", "")
	})
}

// ---------------------------------------------------------------------------
// turns
// ---------------------------------------------------------------------------

func (a *adapter) startTurn(ps *pendingSend, modelOverride string) {
	a.current = ps
	a.turnStarting = true
	a.hasText = false
	params := map[string]any{
		"threadId": a.threadID,
		"input": []any{map[string]any{
			"type":          "text",
			"text":          ps.text,
			"text_elements": []any{},
		}},
	}
	if a.cfg.Effort != "" {
		params["effort"] = a.cfg.Effort
	}
	if modelOverride != "" {
		params["model"] = modelOverride
	}
	if ps.queued {
		a.debugf("starting queued requestId=%s", ps.requestID)
	}
	a.request("turn/start", params, turnStartTimeout, func(cr callResult) {
		a.turnStarting = false
		if cr.failed() {
			a.handleTurnStartFailure(ps, cr)
			return
		}
		var res struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(cr.result, &res)
		if a.current != ps {
			// A turn/completed notification raced ahead of the response.
			a.sendResultOnce(ps, true, true, "", "")
			return
		}
		if res.Turn.ID != "" {
			a.activeTurn = res.Turn.ID
		}
		a.turnSeq++
		a.schedule(timerTurnLimit, a.turnSeq, time.Duration(a.cfg.TurnTimeoutMs)*time.Millisecond)
		a.sendResultOnce(ps, true, true, "", "")
		if a.stopping && a.activeTurn != "" {
			// Shutdown raced ahead of the turn/start response; cancel the turn now.
			a.request("turn/interrupt", map[string]any{"threadId": a.threadID, "turnId": a.activeTurn},
				interruptTimeout, func(cr callResult) {})
		}
	})
}

func (a *adapter) handleTurnStartFailure(ps *pendingSend, cr callResult) {
	if a.current != ps {
		return
	}
	a.current = nil
	if fb, ok := a.fallbackModel(ps); ok {
		a.debugf("turn/start failed (%s); retrying requestId=%s with fallback model %s",
			cr.describe(), ps.requestID, fb)
		a.status(map[string]any{
			"level":   "warning",
			"message": "turn/start failed; retrying with fallback model " + fb,
		})
		a.startTurn(ps, fb)
		return
	}
	if ps.resultSent {
		a.errEvent("TURN_START_FAILED", "codex turn/start failed: "+cr.describe())
	} else {
		a.sendResultOnce(ps, false, false, "TURN_START_FAILED", "codex turn/start failed: "+cr.describe())
		a.errEvent("TURN_START_FAILED", "codex turn/start failed: "+cr.describe())
	}
	a.maybeStartNext()
}

// fallbackModel returns an alternate model for a send that has not retried yet,
// or "" when no fallback is available.
func (a *adapter) fallbackModel(ps *pendingSend) (string, bool) {
	if ps.fallbackTried || len(a.candidates) < 2 {
		return "", false
	}
	ps.fallbackTried = true
	return a.candidates[1], true
}

func (a *adapter) maybeStartNext() {
	if a.stopping || a.activeTurn != "" || a.turnStarting || len(a.queue) == 0 {
		return
	}
	ps := a.queue[0]
	a.queue = a.queue[1:]
	a.startTurn(ps, "")
}

// onTurnStarted handles the turn/started notification.
func (a *adapter) onTurnStarted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(params, &p)
	if p.Turn.ID != "" {
		a.activeTurn = p.Turn.ID
	}
	a.turnSeq++
	a.schedule(timerTurnLimit, a.turnSeq, time.Duration(a.cfg.TurnTimeoutMs)*time.Millisecond)
	a.event("turn.start", map[string]any{
		"turnId":   p.Turn.ID,
		"threadId": p.ThreadID,
	})
}

// onTurnCompleted emits turn.end exactly once per runtime turn.
func (a *adapter) onTurnCompleted(params json.RawMessage) {
	var p struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			DurationMs *int64 `json:"durationMs"`
			Error      *struct {
				Message        string          `json:"message"`
				Additional     string          `json:"additionalDetails"`
				CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		a.debugf("bad turn/completed params: %v", err)
		return
	}
	turnID := p.Turn.ID
	status := p.Turn.Status
	if status == "" {
		status = "completed"
	}
	data := map[string]any{
		"turnId":   turnID,
		"threadId": p.ThreadID,
		"reason":   status,
	}
	if p.Turn.DurationMs != nil {
		data["durationMs"] = *p.Turn.DurationMs
	}
	if p.Turn.Error != nil {
		data["errorMessage"] = truncate(p.Turn.Error.Message, 1500)
		data["errorCode"] = codexErrorCode(p.Turn.Error.CodexErrorInfo)
	}
	a.event("turn.end", data)

	current := a.current
	hadText := a.hasText
	a.current = nil
	a.activeTurn = ""
	a.turnStarting = false
	a.turnSeq++ // invalidate pending turn timers
	a.hasText = false

	if current != nil && status == "failed" && !hadText {
		if fb, ok := a.fallbackModel(current); ok {
			a.debugf("turn failed without text (%s); retrying requestId=%s with fallback model %s",
				string(p.Turn.Error.Message), current.requestID, fb)
			a.status(map[string]any{
				"level":   "warning",
				"message": "turn failed; retrying with fallback model " + fb,
			})
			a.startTurn(current, fb)
			return
		}
	}
	if a.stopping {
		a.finish(0)
		return
	}
	a.maybeStartNext()
}

func codexErrorCode(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if strings.HasPrefix(s, "\"") {
		var v string
		if err := json.Unmarshal(raw, &v); err == nil {
			return v
		}
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		for k := range obj {
			return k
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// codex JSON-RPC message handling
// ---------------------------------------------------------------------------

func (a *adapter) onCodexMessage(msg *rpcMessage) {
	// client -> server response
	if msg.Method == "" {
		if !rawIDPresent(msg.ID) {
			a.debugf("codex response without id")
			return
		}
		id, ok := rawIDInt64(msg.ID)
		if !ok {
			a.debugf("codex response with non-integer id: %s", truncate(string(msg.ID), 100))
			return
		}
		call, found := a.pending[id]
		if !found {
			a.debugf("codex response for unknown id=%d", id)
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
	// server -> client request (approvals / user input)
	if rawIDPresent(msg.ID) {
		a.onServerRequest(msg)
		return
	}
	a.onNotification(msg)
}

func (a *adapter) onNotification(msg *rpcMessage) {
	params := msg.Params
	switch msg.Method {
	case "turn/started":
		a.onTurnStarted(params)
	case "turn/completed":
		a.onTurnCompleted(params)
	case "item/agentMessage/delta":
		if a.extraEvents() {
			var p struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
				ItemID   string `json:"itemId"`
				Delta    string `json:"delta"`
			}
			_ = json.Unmarshal(params, &p)
			a.hasText = true
			a.event("text.delta", map[string]any{
				"text": p.Delta, "itemId": p.ItemID, "turnId": p.TurnID, "threadId": p.ThreadID,
			})
		}
	case "item/started":
		a.onItem(params, "started")
	case "item/completed":
		a.onItem(params, "completed")
	case "thread/status/changed":
		var p struct {
			ThreadID string `json:"threadId"`
			Status   struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		_ = json.Unmarshal(params, &p)
		a.status(map[string]any{"status": p.Status.Type, "threadId": p.ThreadID})
	case "error":
		var p struct {
			ThreadID  string `json:"threadId"`
			TurnID    string `json:"turnId"`
			WillRetry bool   `json:"willRetry"`
			Error     struct {
				Message        string          `json:"message"`
				Additional     string          `json:"additionalDetails"`
				CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		}
		_ = json.Unmarshal(params, &p)
		code := codexErrorCode(p.Error.CodexErrorInfo)
		if code == "" {
			code = "RUNTIME_ERROR"
		}
		data := map[string]any{
			"code":      code,
			"message":   truncate(p.Error.Message, 2000),
			"threadId":  p.ThreadID,
			"turnId":    p.TurnID,
			"willRetry": p.WillRetry,
		}
		if p.Error.Additional != "" {
			data["details"] = truncate(p.Error.Additional, 1000)
		}
		a.event("error", data)
	case "warning":
		var p struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(params, &p)
		a.status(map[string]any{"level": "warning", "message": truncate(p.Message, 1000)})
	case "configWarning":
		var p struct {
			Summary string `json:"summary"`
			Details string `json:"details"`
		}
		_ = json.Unmarshal(params, &p)
		msgText := p.Summary
		if msgText == "" {
			msgText = p.Details
		}
		a.status(map[string]any{"level": "warning", "message": truncate(msgText, 1000)})
	case "thread/closed":
		a.status(map[string]any{"message": "codex thread closed"})
	default:
		if a.extraEvents() {
			a.debugf("notification %s ignored", msg.Method)
		}
	}
}

func (a *adapter) extraEvents() bool {
	return a.cfg.ExtraEvents != nil && *a.cfg.ExtraEvents
}

func (a *adapter) onItem(params json.RawMessage, phase string) {
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			Type       string          `json:"type"`
			ID         string          `json:"id"`
			Text       string          `json:"text"`
			Phase      string          `json:"phase"`
			Command    string          `json:"command"`
			Cwd        string          `json:"cwd"`
			Status     string          `json:"status"`
			ExitCode   *int64          `json:"exitCode"`
			DurationMs *int64          `json:"durationMs"`
			Server     string          `json:"server"`
			Tool       string          `json:"tool"`
			Query      string          `json:"query"`
			Error      json.RawMessage `json:"error"`
		} `json:"item"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	item := p.Item
	switch item.Type {
	case "agentMessage":
		if phase != "completed" {
			return
		}
		a.hasText = true
		data := map[string]any{
			"text":     item.Text,
			"itemId":   item.ID,
			"turnId":   p.TurnID,
			"threadId": p.ThreadID,
		}
		if item.Phase != "" {
			data["phase"] = item.Phase
		}
		a.event("text", data)
	case "commandExecution", "mcpToolCall", "fileChange", "webSearch", "dynamicToolCall":
		if !a.extraEvents() {
			return
		}
		data := map[string]any{
			"phase":    phase,
			"kind":     item.Type,
			"itemId":   item.ID,
			"turnId":   p.TurnID,
			"threadId": p.ThreadID,
		}
		switch item.Type {
		case "commandExecution":
			data["command"] = truncate(item.Command, 1000)
			data["cwd"] = item.Cwd
			data["status"] = item.Status
			if item.ExitCode != nil {
				data["exitCode"] = *item.ExitCode
			}
		case "mcpToolCall":
			data["server"] = item.Server
			data["tool"] = item.Tool
			data["status"] = item.Status
		case "fileChange":
			data["status"] = item.Status
		case "webSearch":
			data["query"] = truncate(item.Query, 500)
		}
		if item.DurationMs != nil {
			data["durationMs"] = *item.DurationMs
		}
		a.event("tool", data)
	}
}

// onServerRequest answers codex server->client requests (approvals, user input,
// auth refresh). The S2 contract v1 has no hub->adapter approval channel, so the
// adapter decides with a fail-closed default and reports via events when extras
// are enabled.
func (a *adapter) onServerRequest(msg *rpcMessage) {
	var params map[string]any
	_ = json.Unmarshal(msg.Params, &params)
	if a.extraEvents() {
		summary := map[string]any{"kind": msg.Method}
		for _, k := range []string{"threadId", "turnId", "itemId", "reason", "command", "server", "tool"} {
			if v, ok := params[k]; ok {
				summary[k] = v
			}
		}
		a.event("approval", summary)
	}
	accept := a.cfg.ApprovalMode == "accept"
	decision := "decline"
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		if accept {
			decision = "accept"
		}
		a.respondServerRequest(msg.ID, map[string]any{"decision": decision})
	case "item/fileChange/requestApproval":
		if accept {
			decision = "accept"
		}
		a.respondServerRequest(msg.ID, map[string]any{"decision": decision})
	case "applyPatchApproval", "execCommandApproval":
		apDecision := "denied"
		if accept {
			apDecision = "approved"
		}
		a.respondServerRequest(msg.ID, map[string]any{"decision": apDecision})
	case "item/permissions/requestApproval":
		a.respondServerRequest(msg.ID, map[string]any{"permissions": map[string]any{}})
	case "item/tool/requestUserInput":
		a.respondServerRequest(msg.ID, map[string]any{"answers": map[string]any{}})
	case "mcpServer/elicitation/request":
		a.respondServerRequest(msg.ID, map[string]any{"action": "decline"})
	case "account/chatgptAuthTokens/refresh":
		a.respondServerRequestError(msg.ID, -32601, "adapter cannot refresh chatgpt auth tokens")
	case "attestation/generate":
		a.respondServerRequestError(msg.ID, -32601, "adapter does not support attestation/generate")
	case "item/tool/call":
		a.respondServerRequestError(msg.ID, -32601, "adapter does not expose dynamic tools")
	default:
		a.respondServerRequestError(msg.ID, -32601, "adapter does not support server request "+msg.Method)
	}
	a.debugf("server request %s answered decision=%s", msg.Method, decision)
}

func (a *adapter) onProcExited() {
	a.exited = true
	if a.stopping {
		a.finish(0)
		return
	}
	msg := "codex app-server exited unexpectedly"
	if a.procErr != nil {
		msg += ": " + a.procErr.Error()
	}
	if tail := a.errRing.tail(); tail != "" {
		msg += "; stderr tail: " + tail
	}
	msg = truncate(msg, 3000)
	if a.activeTurn != "" {
		a.event("turn.end", map[string]any{
			"turnId":       a.activeTurn,
			"reason":       "error",
			"errorMessage": msg,
		})
		a.activeTurn = ""
	}
	a.errEvent("RUNTIME_EXITED", msg)
	a.fatal("RUNTIME_EXITED", msg)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

type stderrRing struct {
	mu    sync.Mutex
	lines []string
}

func (r *stderrRing) add(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) >= maxStderrLines {
		r.lines = r.lines[1:]
	}
	r.lines = append(r.lines, truncate(line, 400))
}

func (r *stderrRing) tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) == 0 {
		return ""
	}
	n := 3
	if len(r.lines) < n {
		n = len(r.lines)
	}
	return strings.Join(r.lines[len(r.lines)-n:], " | ")
}

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "", "path to adapter config JSON")
	flag.Parse()
	if configPath == "" {
		fmt.Fprintln(os.Stderr, "usage: adapter --config <config.json>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read config: %v\n", err)
		os.Exit(2)
	}
	var cfg config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "parse config: %v\n", err)
		os.Exit(2)
	}
	if err := cfg.normalize(); err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(2)
	}
	a := newAdapter(cfg)
	a.run()
}
