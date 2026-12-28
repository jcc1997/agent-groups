// Command fakedsh is a test double for the DSH Host + ag-dsh-host plugin.
//
// The runtime manager spawns it as `fakedsh --profile ag` with the same env a
// real DSH Host gets (DSH_HOME, AG_HUB_SOCKET, AG_AGENT_ID, AG_AGENT_TOKEN,
// AG_SESSION_ID, AG_READY_FILE, ...). It connects to the hub unix socket and
// speaks the D2 §1.2 / §3.1 frame contract:
//
//	plugin→hub: hello, ready, deliver_result, cancel_result, event, fatal, pong
//	hub→plugin: hello_result, ready_result, deliver, cancel, ping, error
//
// Behavior knobs (all optional env vars):
//
//	FAKE_DSH_NO_CONNECT=1        run but never connect (READY_TIMEOUT tests)
//	FAKE_DSH_FAIL_HELLO=1        reject hello, then exit
//	FAKE_DSH_CRASH_FILE=path     append one line per start (crash counter)
//	FAKE_DSH_CRASH_TIMES=N       exit(1) after ready for the first N starts
//	FAKE_DSH_CRASH_ON_TURN=N     exit(1) during deliver for the first N starts
//	                             (uses FAKE_DSH_CRASH_FILE as start counter)
//	FAKE_DSH_EXIT_AFTER_READY=1  exit(1) right after ready_result
//	FAKE_DSH_EMIT_TEXT=1         also emit turn.text events
//	FAKE_DSH_IGNORE_CANCEL=1     reply cancel_result ok:false UNSUPPORTED
//	FAKE_DSH_HOLD_MS=<n>         keep a turn open n ms (async so cancel/steer
//	                             can arrive mid-turn; default 0 = synchronous)
//	FAKE_DSH_HOLD_FILE=<path>    per-turn hold ms, re-read on every deliver
//	                             (overrides FAKE_DSH_HOLD_MS while readable)
//	FAKE_DSH_TIMEOUT_FIRST=1     first turn reports an error(TURN_TIMEOUT) +
//	                             turn.finished(reason=timeout) instead of completing
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type frame struct {
	Type string `json:"type"`

	Protocol int    `json:"protocol,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	Token    string `json:"token,omitempty"`

	SessionID string `json:"sessionId,omitempty"`
	Resumed   bool   `json:"resumed,omitempty"`

	RequestID     string `json:"requestId,omitempty"`
	Text          string `json:"text,omitempty"`
	Mode          string `json:"mode,omitempty"`
	AppliedMode   string `json:"appliedMode,omitempty"`
	Applied       string `json:"applied,omitempty"`
	Degraded      bool   `json:"degraded,omitempty"`
	DegradeReason string `json:"degradeReason,omitempty"`
	Cancelled     *bool  `json:"cancelled,omitempty"`
	OK            *bool  `json:"ok,omitempty"`

	Event string         `json:"event,omitempty"`
	Data  map[string]any `json:"data,omitempty"`

	Error       map[string]any `json:"error,omitempty"`
	PID         int            `json:"pid,omitempty"`
	Traceparent string         `json:"traceparent,omitempty"`
}

var (
	agentID      = envOr("AG_AGENT_ID", "agent-1")
	token        = os.Getenv("AG_AGENT_TOKEN")
	socketPath   = os.Getenv("AG_HUB_SOCKET")
	readyFile    = os.Getenv("AG_READY_FILE")
	resumeID     = os.Getenv("AG_SESSION_ID")
	emitText     = os.Getenv("FAKE_DSH_EMIT_TEXT") == "1"
	ignoreCancel = os.Getenv("FAKE_DSH_IGNORE_CANCEL") == "1"

	writeMu sync.Mutex
	conn    net.Conn
	reader  *bufio.Reader

	turnSeq            int
	currentTraceparent string
	droppedOnce        bool
	timeoutFirstDone   bool
)

// fakeActiveTurn is one in-flight fake turn. finish is idempotent so a cancel
// racing the hold timer emits exactly one turn.finished/status idle pair.
type fakeActiveTurn struct {
	id   int
	once sync.Once
}

var (
	activeMu sync.Mutex
	active   *fakeActiveTurn
)

func currentFakeTurn() *fakeActiveTurn {
	activeMu.Lock()
	defer activeMu.Unlock()
	return active
}

func (t *fakeActiveTurn) finish(reason string) {
	t.once.Do(func() {
		activeMu.Lock()
		if active == t {
			active = nil
		}
		activeMu.Unlock()
		sendEvent("turn.finished", map[string]any{"turn": t.id, "reason": reason, "durationMs": 1})
		sendEvent("status", map[string]any{"status": "idle"})
	})
}

// holdDuration is the per-turn hold budget: the value in FAKE_DSH_HOLD_FILE
// (re-read per turn so tests can hold one turn and release the next) else
// FAKE_DSH_HOLD_MS.
func holdDuration() time.Duration {
	if path := os.Getenv("FAKE_DSH_HOLD_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if ms, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return time.Duration(ms) * time.Millisecond
			}
		}
	}
	return time.Duration(envInt("FAKE_DSH_HOLD_MS")) * time.Millisecond
}

// timeoutFirst reports whether this delivery should simulate a DSH Host-side
// turn timeout (the Manager itself has no DSH turn timer).
func timeoutFirst() bool {
	if os.Getenv("FAKE_DSH_TIMEOUT_FIRST") != "1" || timeoutFirstDone {
		return false
	}
	timeoutFirstDone = true
	return true
}

var processStart int

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		version := envOr("FAKE_DSH_VERSION", "0.2.2-rc.5")
		fmt.Printf("dsh %s\n", version)
		return
	}
	logf("fakedsh starting agent=%s pid=%d session=%q", agentID, os.Getpid(), resumeID)
	if os.Getenv("FAKE_DSH_NO_CONNECT") == "1" {
		logf("FAKE_DSH_NO_CONNECT set; sleeping without connecting")
		time.Sleep(30 * time.Second)
		return
	}
	if socketPath == "" {
		logf("AG_HUB_SOCKET is required")
		os.Exit(2)
	}
	dumpEnv()
	startCount := crashTick()
	processStart = startCount

	for {
		connect()
		if err := handshake(startCount); err != nil {
			logf("handshake failed: %v", err)
			os.Exit(1)
		}
		if !droppedOnce {
			if dropMs := envInt("FAKE_DSH_DROP_ONCE_MS"); dropMs > 0 {
				droppedOnce = true
				logf("simulating plugin disconnect for %dms", dropMs)
				if conn != nil {
					_ = conn.Close()
				}
				time.Sleep(time.Duration(dropMs) * time.Millisecond)
				continue // reconnect and re-handshake
			}
		}
		reconnect := readLoop()
		if !reconnect {
			return
		}
		logf("reconnecting to hub (FAKE_DSH_RECONNECT=1)")
		time.Sleep(20 * time.Millisecond)
	}
}

// handshake performs hello + ready and waits for both hub acknowledgements.
func handshake(startCount int) error {
	send(&frame{Type: "hello", Protocol: 1, AgentID: agentID, Token: token, PID: os.Getpid()})
	first, err := readFrame()
	if err != nil || first.Type != "hello_result" {
		return fmt.Errorf("hello_result: %v", err)
	}
	if first.OK != nil && !*first.OK {
		return fmt.Errorf("hello rejected by hub")
	}
	if envOr("FAKE_DSH_FAIL_HELLO", "") == "1" {
		return fmt.Errorf("FAKE_DSH_FAIL_HELLO set")
	}

	resumed := resumeID != "" || droppedOnce
	session := resumeID
	if session == "" {
		session = "dsh-sess-" + agentID
	}
	send(&frame{Type: "ready", Protocol: 1, AgentID: agentID, SessionID: session, Resumed: resumed})
	if _, err := readFrameExpect("ready_result"); err != nil {
		return fmt.Errorf("ready_result: %w", err)
	}
	writeReadyFile(session)

	if n := crashTimes(); n > 0 && startCount <= n {
		logf("simulated crash after ready (start %d/%d)", startCount, n)
		os.Exit(1)
	}
	if os.Getenv("FAKE_DSH_EXIT_AFTER_READY") == "1" {
		logf("FAKE_DSH_EXIT_AFTER_READY set; exiting")
		os.Exit(1)
	}
	return nil
}

// readLoop consumes hub frames until the connection closes; it returns true when
// the fake host should reconnect (FAKE_DSH_RECONNECT=1) and false on exit.
func readLoop() bool {
	for {
		f, err := readFrame()
		if err != nil {
			if err != io.EOF {
				logf("read frame: %v", err)
			}
			logf("hub connection closed")
			return os.Getenv("FAKE_DSH_RECONNECT") == "1"
		}
		switch f.Type {
		case "deliver":
			handleDeliver(f)
		case "cancel":
			handleCancel(f)
		case "ping":
			send(&frame{Type: "pong"})
		case "error":
			logf("hub error frame: %v", f.Error)
		default:
			logf("ignoring frame type %q", f.Type)
		}
	}
}

func handleDeliver(f *frame) {
	if f.Traceparent != "" {
		currentTraceparent = f.Traceparent
	}
	mode := f.Mode
	if mode == "" {
		mode = "followup"
	}
	applied := mode
	degraded := false
	degradeReason := ""
	if mode == "steer" && currentFakeTurn() == nil {
		// Match the real plugin: idle steer degrades to followup explicitly.
		applied = "followup"
		degraded = true
		degradeReason = "agent-idle"
	}
	ok := true
	send(&frame{Type: "deliver_result", RequestID: f.RequestID, OK: &ok, AppliedMode: applied, Applied: applied,
		Degraded: degraded, DegradeReason: degradeReason, Traceparent: currentTraceparent})
	turnSeq++
	if currentFakeTurn() != nil {
		logf("deliver while running: turn %d steer applied=%s", turnSeq, applied)
		return
	}
	started := &fakeActiveTurn{id: turnSeq}
	activeMu.Lock()
	active = started
	activeMu.Unlock()
	sendEvent("turn.started", map[string]any{"turn": turnSeq})
	sendEvent("status", map[string]any{"status": "running"})
	if n := crashOnTurnTimes(); n > 0 && processStart <= n {
		logf("simulated crash during turn (start %d/%d)", processStart, n)
		time.Sleep(20 * time.Millisecond)
		os.Exit(1)
	}
	if emitText {
		sendEvent("turn.text", map[string]any{"turn": turnSeq, "text": "fake assistant text"})
	}
	if timeoutFirst() {
		sendEvent("error", map[string]any{"code": "TURN_TIMEOUT", "message": "fake dsh turn timed out", "retryable": true})
		started.finish("timeout")
		return
	}
	if hold := holdDuration(); hold > 0 {
		go func() {
			time.Sleep(hold)
			started.finish("completed")
		}()
		return
	}
	started.finish("completed")
}

func handleCancel(f *frame) {
	cur := currentFakeTurn()
	cancelled := cur != nil
	if ignoreCancel {
		ok := false
		send(&frame{Type: "cancel_result", RequestID: f.RequestID, OK: &ok, Error: map[string]any{"code": "UNSUPPORTED", "message": "cancel unsupported"}})
		return
	}
	ok := true
	send(&frame{Type: "cancel_result", RequestID: f.RequestID, OK: &ok, Cancelled: &cancelled})
	if cancelled {
		cur.finish("aborted")
	}
}

func sendEvent(name string, data map[string]any) {
	send(&frame{Type: "event", Event: name, AgentID: agentID, Data: data, Traceparent: currentTraceparent})
}

func connect() {
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := net.DialTimeout("unix", socketPath, time.Second)
		if err == nil {
			conn = c
			reader = bufio.NewReader(c)
			logf("connected to hub socket %s", socketPath)
			return
		}
		if time.Now().After(deadline) {
			logf("connect to %s failed: %v", socketPath, err)
			os.Exit(1)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func readFrame() (*frame, error) {
	line, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return readFrame()
	}
	var f frame
	if err := json.Unmarshal([]byte(line), &f); err != nil {
		return nil, fmt.Errorf("decode frame %q: %w", line, err)
	}
	return &f, nil
}

func readFrameExpect(typ string) (*frame, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timeout waiting for %s", typ)
		}
		f, err := readFrame()
		if err != nil {
			return nil, err
		}
		if f.Type == typ {
			return f, nil
		}
	}
}

func send(f *frame) {
	writeMu.Lock()
	defer writeMu.Unlock()
	if conn == nil {
		return
	}
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	_, _ = conn.Write(append(data, '\n'))
}

func writeReadyFile(session string) {
	if readyFile == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(readyFile), 0o700)
	payload := map[string]any{
		"agentId":   agentID,
		"sessionId": session,
		"resumed":   resumeID != "",
		"status":    "idle",
		"pid":       os.Getpid(),
		"ts":        time.Now().UTC().Format(time.RFC3339),
	}
	data, _ := json.Marshal(payload)
	_ = os.WriteFile(readyFile, data, 0o600)
}

func crashTick() int {
	path := os.Getenv("FAKE_DSH_CRASH_FILE")
	if path == "" {
		return 1
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer func() { _ = file.Close() }()
	count := 0
	if data, err := os.ReadFile(path); err == nil {
		count = len(strings.Split(strings.TrimSpace(string(data)), "\n"))
		if strings.TrimSpace(string(data)) == "" {
			count = 0
		}
	}
	_, _ = file.WriteString("start\n")
	return count + 1
}

func crashTimes() int {
	value, err := strconv.Atoi(os.Getenv("FAKE_DSH_CRASH_TIMES"))
	if err != nil {
		return 0
	}
	return value
}

func crashOnTurnTimes() int {
	value, err := strconv.Atoi(os.Getenv("FAKE_DSH_CRASH_ON_TURN"))
	if err != nil {
		return 0
	}
	return value
}

// dumpEnv records selected AG_* env for manager tests (prompt/worktree/identity
// injection assertions) when FAKE_DSH_DUMP_ENV is set.
func dumpEnv() {
	path := os.Getenv("FAKE_DSH_DUMP_ENV")
	if path == "" {
		return
	}
	keys := []string{
		"AG_CWD", "AG_AGENT_ROLE", "AG_AGENT_LEADER_ID", "AG_AGENT_ROLE_TEMPLATE",
		"AG_AGENT_PROJECT_ID", "AG_AGENT_WORKTREE", "AG_AGENT_BRANCH",
		"AG_AGENT_MAX_NIUMA", "AG_PROMPT_DIR", "AG_SESSION_ID", "AG_MODEL", "AG_PROVIDER",
		"AG_AGENT_TOKEN", "CONFORMANCE_PROVIDER_KEY", "DSH_PERMISSION_MODE",
	}
	values := map[string]string{}
	for _, key := range keys {
		values[key] = os.Getenv(key)
	}
	data, _ := json.MarshalIndent(values, "", "  ")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, append(data, '\n'), 0o600)
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stdout, "[fakedsh] "+format+"\n", args...)
}

func envInt(key string) int {
	value, err := strconv.Atoi(os.Getenv(key))
	if err != nil {
		return 0
	}
	return value
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
