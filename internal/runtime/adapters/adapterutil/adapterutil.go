// Package adapterutil holds the small shared pieces of the codex / claude / pi
// adapters: the D2 §1.2 stdout emitter, hub stdin streaming, config loading and
// diagnostics helpers.
package adapterutil

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"agent-groups/internal/runtime/adapterproto"
)

// ServiceName is the value reported in ready.runtime of the shared binary's
// adapter processes; each adapter overrides it with its runtime id.
const Protocol = adapterproto.Protocol

// Emitter serializes adapter → hub frames (one JSON per line, concurrent safe).
type Emitter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

// NewEmitter returns an emitter writing to w.
func NewEmitter(w io.Writer) *Emitter {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &Emitter{enc: enc}
}

// Encode writes one arbitrary frame (used for ready/results/events).
func (e *Emitter) Encode(v any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.enc.Encode(v)
}

// ResultError is the structured error shape in result frames.
type ResultError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable,omitempty"`
}

// ReadyFrame announces runtime readiness (D2 §1.2).
type ReadyFrame struct {
	Type           string `json:"type"`
	Protocol       int    `json:"protocol"`
	Runtime        string `json:"runtime"`
	SessionID      string `json:"sessionId"`
	Resumed        bool   `json:"resumed,omitempty"`
	Model          string `json:"model,omitempty"`
	Provider       string `json:"provider,omitempty"`
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
}

// ResultFrame is send_result / cancel_result (D2 §1.2).
type ResultFrame struct {
	Type        string       `json:"type"`
	RequestID   string       `json:"requestId,omitempty"`
	OK          bool         `json:"ok"`
	AppliedMode string       `json:"appliedMode,omitempty"`
	Degraded    bool         `json:"degraded,omitempty"`
	Cancelled   *bool        `json:"cancelled,omitempty"`
	Error       *ResultError `json:"error,omitempty"`
}

// EventFrame is one normalized runtime event (D2 §1.2.1).
type EventFrame struct {
	Type  string         `json:"type"`
	Event string         `json:"event"`
	Data  map[string]any `json:"data"`
}

// FatalFrame is a top-level unrecoverable error (D2 §1.2); the adapter exits
// afterwards and the hub decides whether to restart.
type FatalFrame struct {
	Type  string       `json:"type"`
	Error *ResultError `json:"error"`
}

// Ready emits the ready frame.
func (e *Emitter) Ready(f ReadyFrame) {
	f.Type = "ready"
	if f.Protocol == 0 {
		f.Protocol = Protocol
	}
	e.Encode(f)
}

// SendResult emits a send_result frame.
func (e *Emitter) SendResult(requestID string, ok bool, appliedMode string, degraded bool, errCode, errMsg string) {
	frame := ResultFrame{Type: "send_result", RequestID: requestID, OK: ok}
	if ok {
		frame.AppliedMode = appliedMode
		frame.Degraded = degraded
	} else {
		frame.Error = &ResultError{Code: errCode, Message: Truncate(errMsg, 2000)}
	}
	e.Encode(frame)
}

// CancelResult emits a cancel_result frame.
func (e *Emitter) CancelResult(requestID string, ok, cancelled bool, errCode, errMsg string) {
	frame := ResultFrame{Type: "cancel_result", RequestID: requestID, OK: ok, Cancelled: &cancelled}
	if !ok {
		frame.Error = &ResultError{Code: errCode, Message: Truncate(errMsg, 2000)}
	}
	e.Encode(frame)
}

// Event emits one normalized event frame.
func (e *Emitter) Event(name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	e.Encode(EventFrame{Type: "event", Event: name, Data: data})
}

// ErrorEvent emits an event:error frame.
func (e *Emitter) ErrorEvent(code, message string) {
	e.Event("error", map[string]any{
		"code":      code,
		"message":   Truncate(message, 2000),
		"retryable": false,
	})
}

// Fatal emits a top-level fatal frame.
func (e *Emitter) Fatal(code, message string) {
	e.Encode(FatalFrame{Type: "fatal", Error: &ResultError{Code: code, Message: Truncate(message, 4000)}})
}

// StreamInput reads hub → adapter commands from r until EOF, delivering them on
// the returned channel. The channel is closed on EOF/read error.
func StreamInput(r io.Reader) <-chan adapterproto.Inbound {
	out := make(chan adapterproto.Inbound, 64)
	go func() {
		defer close(out)
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var in adapterproto.Inbound
			if err := json.Unmarshal([]byte(line), &in); err != nil {
				continue // diagnostics on stdin must not kill the adapter
			}
			if in.Type == "" {
				continue
			}
			out <- in
		}
	}()
	return out
}

// LoadConfig reads and unmarshals a JSON adapter config document.
func LoadConfig(path string, target any) error {
	if path == "" {
		return fmt.Errorf("missing --config <path>")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	return nil
}

// ParseArgs implements the shared `adapter --runtime <rt> --config <path>`
// command grammar used by cmd/agent-groups (D2 §1.1).
func ParseArgs(name string, args []string) (configPath string, err error) {
	fs := flag.NewFlagSet(name+"-adapter", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPathFlag := fs.String("config", "", "path to the adapter config JSON")
	runtimeFlag := fs.String("runtime", "", "runtime id (must match "+name+")")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if *runtimeFlag != "" && *runtimeFlag != name {
		return "", fmt.Errorf("adapter binary for %s was asked for runtime %q", name, *runtimeFlag)
	}
	if *configPathFlag == "" {
		return "", fmt.Errorf("usage: adapter --runtime %s --config <path>", name)
	}
	return *configPathFlag, nil
}

// Truncate bounds a diagnostic string.
func Truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

// StderrRing keeps the last lines of runtime stderr for actionable fatal errors.
type StderrRing struct {
	mu    sync.Mutex
	lines []string
	max   int
}

// NewStderrRing returns a ring retaining max lines.
func NewStderrRing(max int) *StderrRing {
	if max <= 0 {
		max = 40
	}
	return &StderrRing{max: max}
}

// Add appends one line.
func (r *StderrRing) Add(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) >= r.max {
		r.lines = r.lines[1:]
	}
	r.lines = append(r.lines, Truncate(line, 400))
}

// Tail returns the last few lines joined for error messages.
func (r *StderrRing) Tail() string {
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

// DrainStderr copies runtime stderr into the ring until EOF.
func (r *StderrRing) DrainStderr(rc io.Reader) {
	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		r.Add(scanner.Text())
	}
}
