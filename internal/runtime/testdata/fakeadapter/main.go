// Command fakeadapter is a test double for the codex/claude/pi adapter
// subprocess (D2 §1.2 stdio JSONL contract).
//
// The runtime manager spawns it as
//
//	fakeadapter --runtime <codex|claude|pi> --config <adapter-config.json>
//
// and talks to it over stdin/stdout: send/cancel/stop in, ready/send_result/
// cancel_result/event/fatal out.
//
// Behavior knobs (optional env):
//
//	FAKE_ADAPTER_SLOW=1          keep a turn open until cancel arrives
//	FAKE_ADAPTER_FAIL_READY=1    emit fatal instead of ready
//	FAKE_ADAPTER_EXIT_AFTER_READY=1  exit(1) right after ready
//	FAKE_ADAPTER_REJECT_MODE=steer  reject mode X with UNSUPPORTED_MODE
//	FAKE_ADAPTER_CRASH_FILE=path  append one line per start
//	FAKE_ADAPTER_CRASH_TIMES=N    exit(1) after ready for the first N starts
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type config struct {
	AgentID   string `json:"agentId"`
	Runtime   string `json:"runtime"`
	Model     string `json:"model"`
	Provider  string `json:"provider"`
	Cwd       string `json:"cwd"`
	SessionID string `json:"sessionId"`
}

type inbound struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Text      string `json:"text"`
	Mode      string `json:"mode"`
}

type outbound struct {
	Type           string         `json:"type"`
	Protocol       int            `json:"protocol,omitempty"`
	Runtime        string         `json:"runtime,omitempty"`
	SessionID      string         `json:"sessionId,omitempty"`
	Model          string         `json:"model,omitempty"`
	Provider       string         `json:"provider,omitempty"`
	RuntimeVersion string         `json:"runtimeVersion,omitempty"`
	RequestID      string         `json:"requestId,omitempty"`
	OK             *bool          `json:"ok,omitempty"`
	AppliedMode    string         `json:"appliedMode,omitempty"`
	Cancelled      *bool          `json:"cancelled,omitempty"`
	Event          string         `json:"event,omitempty"`
	Data           map[string]any `json:"data,omitempty"`
	Error          map[string]any `json:"error,omitempty"`
}

var (
	writeMu sync.Mutex
	cfg     config

	running bool
	turn    int
)

func main() {
	flags := os.Args[1:]
	var runtimeFlag, configPath string
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case "--runtime":
			if i+1 < len(flags) {
				runtimeFlag = flags[i+1]
				i++
			}
		case "--config":
			if i+1 < len(flags) {
				configPath = flags[i+1]
				i++
			}
		}
	}
	if configPath == "" {
		fatal("missing --config")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		fatal("read config: " + err.Error())
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		fatal("parse config: " + err.Error())
	}
	if runtimeFlag != "" && cfg.Runtime != "" && runtimeFlag != cfg.Runtime {
		fatal(fmt.Sprintf("runtime flag %q != config runtime %q", runtimeFlag, cfg.Runtime))
	}
	startCount := crashTick()
	logf("starting runtime=%s agent=%s pid=%d", cfg.Runtime, cfg.AgentID, os.Getpid())

	session := cfg.SessionID
	resumed := session != ""
	if session == "" {
		session = "adapter-sess-" + cfg.AgentID
	}
	if os.Getenv("FAKE_ADAPTER_FAIL_READY") == "1" {
		fatalFrame("READY_FAILED", "fake adapter configured to fail ready")
		os.Exit(1)
	}
	emit(&outbound{
		Type:           "ready",
		Protocol:       1,
		Runtime:        cfg.Runtime,
		SessionID:      session,
		Model:          cfg.Model,
		Provider:       cfg.Provider,
		RuntimeVersion: "fakeadapter-1.0",
	})
	logf("ready session=%s resumed=%v", session, resumed)

	if n := crashTimes(); n > 0 && startCount <= n {
		logf("simulated crash after ready (start %d/%d)", startCount, n)
		os.Exit(1)
	}
	if os.Getenv("FAKE_ADAPTER_EXIT_AFTER_READY") == "1" {
		os.Exit(1)
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var in inbound
		if err := json.Unmarshal([]byte(line), &in); err != nil {
			logf("bad stdin line: %v", err)
			continue
		}
		switch in.Type {
		case "send":
			handleSend(in)
		case "cancel":
			handleCancel(in)
		case "stop":
			logf("stop received")
			os.Exit(0)
		default:
			logf("ignoring command %q", in.Type)
		}
	}
	logf("stdin closed")
	os.Exit(0)
}

func handleSend(in inbound) {
	mode := in.Mode
	if mode == "" {
		mode = "followup"
	}
	if mode != "followup" && mode != "steer" {
		ok := false
		emit(&outbound{Type: "send_result", RequestID: in.RequestID, OK: &ok, Error: map[string]any{"code": "UNSUPPORTED_MODE", "message": "mode " + mode}})
		return
	}
	if reject := os.Getenv("FAKE_ADAPTER_REJECT_MODE"); reject != "" && reject == mode {
		ok := false
		emit(&outbound{Type: "send_result", RequestID: in.RequestID, OK: &ok, Error: map[string]any{"code": "UNSUPPORTED_MODE", "message": "configured rejection"}})
		return
	}
	ok := true
	emit(&outbound{Type: "send_result", RequestID: in.RequestID, OK: &ok, AppliedMode: mode})
	turn++
	if running {
		logf("send while running: turn %d mode=%s queued", turn, mode)
		return
	}
	running = true
	emitEvent("turn.started", map[string]any{"turn": turn, "requestId": in.RequestID})
	emitEvent("status", map[string]any{"status": "running"})
	if os.Getenv("FAKE_ADAPTER_SLOW") == "1" {
		logf("slow mode: keeping turn %d open until cancel", turn)
		return
	}
	emitEvent("turn.finished", map[string]any{"turn": turn, "reason": "completed", "durationMs": 1})
	emitEvent("status", map[string]any{"status": "idle"})
	running = false
}

func handleCancel(in inbound) {
	cancelled := running
	ok := true
	emit(&outbound{Type: "cancel_result", RequestID: in.RequestID, OK: &ok, Cancelled: &cancelled})
	if cancelled {
		emitEvent("turn.finished", map[string]any{"turn": turn, "reason": "aborted", "durationMs": 1})
		emitEvent("status", map[string]any{"status": "idle"})
		running = false
	}
}

func emitEvent(name string, data map[string]any) {
	emit(&outbound{Type: "event", Event: name, Data: data})
}

func emit(v *outbound) {
	writeMu.Lock()
	defer writeMu.Unlock()
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = os.Stdout.Write(append(data, '\n'))
}

func fatal(message string) {
	fatalFrame("ADAPTER_FAILED", message)
	os.Exit(2)
}

func fatalFrame(code, message string) {
	emit(&outbound{Type: "fatal", Error: map[string]any{"code": code, "message": message}})
}

func crashTick() int {
	path := os.Getenv("FAKE_ADAPTER_CRASH_FILE")
	if path == "" {
		return 1
	}
	count := 0
	if data, err := os.ReadFile(path); err == nil {
		if strings.TrimSpace(string(data)) != "" {
			count = len(strings.Split(strings.TrimSpace(string(data)), "\n"))
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer func() { _ = file.Close() }()
	_, _ = file.WriteString("start\n")
	return count + 1
}

func crashTimes() int {
	value, err := strconv.Atoi(os.Getenv("FAKE_ADAPTER_CRASH_TIMES"))
	if err != nil {
		return 0
	}
	return value
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[fakeadapter] "+format+"\n", args...)
}

// keep time referenced for -tags builds
var _ = time.Now
