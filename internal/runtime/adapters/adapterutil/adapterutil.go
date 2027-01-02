// Package adapterutil holds the small shared pieces of the in-process codex /
// claude / pi drivers: the D2 §1.2 frame emitter, command streaming, per-agent
// env/pid helpers and diagnostics helpers.
package adapterutil

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"agent-groups/internal/runtime/adapterproto"
)

// ServiceName is the value reported in ready.runtime of the shared binary's
// adapter processes; each adapter overrides it with its runtime id.
const Protocol = adapterproto.Protocol

// Emitter serializes adapter → hub frames (one JSON per line, concurrent safe).
type Emitter struct {
	mu          sync.Mutex
	enc         *json.Encoder
	traceparent string
}

// SetTraceparent records the traceparent of the delivery currently being
// processed; subsequent event frames carry it for the hub's turn records
// (obs-shape §3, hub→driver frame propagation).
func (e *Emitter) SetTraceparent(traceparent string) {
	e.mu.Lock()
	e.traceparent = traceparent
	e.mu.Unlock()
}

func (e *Emitter) currentTraceparent() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.traceparent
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
	Type          string       `json:"type"`
	RequestID     string       `json:"requestId,omitempty"`
	OK            bool         `json:"ok"`
	AppliedMode   string       `json:"appliedMode,omitempty"`
	Degraded      bool         `json:"degraded,omitempty"`
	DegradeReason string       `json:"degradeReason,omitempty"`
	Cancelled     *bool        `json:"cancelled,omitempty"`
	Error         *ResultError `json:"error,omitempty"`
}

// EventFrame is one normalized runtime event (D2 §1.2.1).
type EventFrame struct {
	Type        string         `json:"type"`
	Event       string         `json:"event"`
	Data        map[string]any `json:"data"`
	Traceparent string         `json:"traceparent,omitempty"`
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
	e.SendResultWithDegrade(requestID, ok, appliedMode, degraded, "", errCode, errMsg)
}

// SendResultWithDegrade emits a send_result frame carrying the additive
// degradeReason used by the Hub to distinguish idle degradation from a busy
// queued followup.
func (e *Emitter) SendResultWithDegrade(requestID string, ok bool, appliedMode string, degraded bool, degradeReason, errCode, errMsg string) {
	frame := ResultFrame{Type: "send_result", RequestID: requestID, OK: ok}
	if ok {
		frame.AppliedMode = appliedMode
		frame.Degraded = degraded
		frame.DegradeReason = degradeReason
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

// CompactResult emits a compact_result frame (additive #54 C1 capability: the
// hub-side supervisor waits on it for AgentRuntime.Compact).
func (e *Emitter) CompactResult(requestID string, ok bool, errCode, errMsg string) {
	frame := ResultFrame{Type: "compact_result", RequestID: requestID, OK: ok}
	if !ok {
		frame.Error = &ResultError{Code: errCode, Message: Truncate(errMsg, 2000)}
	}
	e.Encode(frame)
}

// Event emits one normalized event frame. Oversized text/message fields are
// bounded by the shared limits (adapterproto.MaxEventTextBytes /
// MaxEventMessageBytes) so huge model output can never produce a frame over
// the driver protocol line limit; ordinary event payloads pass through
// unchanged.
func (e *Emitter) Event(name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	e.Encode(EventFrame{Type: "event", Event: name, Data: boundEventData(data), Traceparent: e.currentTraceparent()})
}

func eventFieldLimit(key string) int {
	switch key {
	case "text":
		return adapterproto.MaxEventTextBytes
	case "message", "errorMessage":
		return adapterproto.MaxEventMessageBytes
	default:
		return 0
	}
}

// boundEventData returns data unchanged when no bounded string field exceeds
// its limit; otherwise it returns a shallow copy with those fields truncated
// (the caller's map is never mutated).
func boundEventData(data map[string]any) map[string]any {
	oversized := false
	for key, value := range data {
		limit := eventFieldLimit(key)
		if limit <= 0 {
			continue
		}
		if text, ok := value.(string); ok && len(text) > limit {
			oversized = true
			break
		}
	}
	if !oversized {
		return data
	}
	out := make(map[string]any, len(data))
	for key, value := range data {
		limit := eventFieldLimit(key)
		if limit > 0 {
			if text, ok := value.(string); ok && len(text) > limit {
				out[key] = Truncate(text, limit)
				continue
			}
		}
		out[key] = value
	}
	return out
}

// ErrorEvent emits an event:error frame.
func (e *Emitter) ErrorEvent(code, message string) {
	e.errorEvent(code, message, false)
}

// RetryableErrorEvent emits an event:error frame marked retryable so the
// supervisor keeps the agent recoverable (e.g. TURN_TIMEOUT).
func (e *Emitter) RetryableErrorEvent(code, message string) {
	e.errorEvent(code, message, true)
}

func (e *Emitter) errorEvent(code, message string, retryable bool) {
	code, retryable = NormalizeError(code, message, retryable)
	e.Event("error", map[string]any{
		"code":      code,
		"message":   Truncate(message, 2000),
		"retryable": retryable,
	})
}

// Fatal emits a top-level fatal frame.
func (e *Emitter) Fatal(code, message string) {
	code, _ = NormalizeError(code, message, false)
	e.Encode(FatalFrame{Type: "fatal", Error: &ResultError{Code: code, Message: Truncate(message, 4000)}})
}

// FatalRetryable emits a fatal frame whose error is marked retryable so a
// manager may decide to retry it. The supervisor still classifies any
// non-TURN_TIMEOUT/non-crash code as a terminal error (ErrorRecoverable=false),
// so the platform never auto-loops on it.
func (e *Emitter) FatalRetryable(code, message string) {
	code, _ = NormalizeError(code, message, false)
	e.Encode(FatalFrame{Type: "fatal", Error: &ResultError{Code: code, Message: Truncate(message, 4000), Retryable: true}})
}

// CodeModelUnavailable is the unified error code emitted when the selected
// model cannot be used (unknown, inaccessible or disabled model).
const CodeModelUnavailable = "MODEL_UNAVAILABLE"

// IsModelUnavailableMessage reports whether a provider/adapter message
// explicitly describes an unusable model. This is only used inside adapters
// when translating vendor errors into the unified D2 code; the Hub never
// guesses recoverability from message text.
func IsModelUnavailableMessage(message string) bool {
	lower := strings.ToLower(message)
	// Explicit provider/model-error phrases. Directional wording avoids
	// misclassifying generic runtime errors such as "invalid model response",
	// "reasoning_effort is not supported with this model" or "tool call not
	// supported by this model".
	for _, marker := range []string{
		"model_not_found", "model not found", "modelnotfound", "no such model",
		"unknown model", "unsupported model", "model not supported",
		"model is not supported", "model unavailable", "model is unavailable",
		"model not available", "model is not available", "model does not exist",
		"model doesn't exist", "model is disabled", "model not enabled",
		"model is invalid", "model is not valid",
		"model-not-found", "model_not_available", "model-not-available", "model_unavailable",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	if strings.Contains(lower, "invalid model") {
		// "invalid model: x" / "invalid model gpt-x" are explicit; reject
		// phrases where "invalid" describes the response/output/call or a
		// non-model parameter/setting instead.
		idx := strings.Index(lower, "invalid model")
		rest := strings.TrimSpace(lower[idx+len("invalid model"):])
		if rest == "" {
			return true
		}
		for _, suffix := range []string{
			"response", "output", "reply", "answer", "result", "call", "tool",
			"parameter", "setting", "config", "option", "request", "input", "prompt",
		} {
			if strings.HasPrefix(rest, suffix) {
				return false
			}
		}
		return true
	}
	// Narrow generic branch: an unavailable/not-found/disabled phrase must
	// follow a standalone "model" word in the same clause (bounded gap), so a
	// generic "tool not found" after a colon cannot be attributed to the model.
	for _, marker := range []string{"unavailable", "not available", "not found", "does not exist", "doesn't exist", "disabled"} {
		if modelNearMarker(lower, marker) {
			return true
		}
	}
	return false
}

// modelNearMarker reports whether marker appears shortly after a standalone
// "model" word without crossing a clause boundary.
func modelNearMarker(lower, marker string) bool {
	const maxGap = 48
	for start := 0; start < len(lower); {
		idx := strings.Index(lower[start:], "model")
		if idx < 0 {
			return false
		}
		i := start + idx
		after := i + len("model")
		if (i == 0 || !isModelWordByte(lower[i-1])) && (after >= len(lower) || !isModelWordByte(lower[after])) {
			end := after + maxGap
			if end > len(lower) {
				end = len(lower)
			}
			if strings.Contains(trimAtClauseBoundary(lower[after:end]), marker) {
				return true
			}
		}
		start = after
	}
	return false
}

func trimAtClauseBoundary(s string) string {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ':', ';', ',', '!', '?', '\n', '\r':
			return s[:i]
		case '.':
			if i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == '\t' || s[i+1] == '\n' {
				return s[:i]
			}
		}
	}
	return s
}

func isModelWordByte(b byte) bool {
	return isAlphaNum(b) || b == '_'
}

// IsAuthMessage reports explicit authentication failures (used by adapters
// before model-unavailable classification so auth always takes precedence).
func IsAuthMessage(message string) bool {
	lower := strings.ToLower(message)
	for _, marker := range []string{
		"unauthorized", "unauthenticated", "authentication", "not authenticated",
		"auth_required", "auth required", "auth failed", "auth error",
		"not logged in", "login required", "please log in", "please login",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	if hasStandaloneWord(lower, "auth") || hasStandaloneWord(lower, "login") {
		return true
	}
	if strings.Contains(lower, "api key") || strings.Contains(lower, "api_key") {
		for _, marker := range []string{"invalid", "expired", "missing", "required", "revoked", "not valid", "forbidden", "incorrect"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}

func hasStandaloneWord(lower, word string) bool {
	for start := 0; start <= len(lower)-len(word); {
		idx := strings.Index(lower[start:], word)
		if idx < 0 {
			return false
		}
		i := start + idx
		beforeOK := i == 0 || !isAlphaNum(lower[i-1])
		after := i + len(word)
		afterOK := after >= len(lower) || !isAlphaNum(lower[after])
		if beforeOK && afterOK {
			return true
		}
		start = i + len(word)
	}
	return false
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// NormalizeError maps adapter/provider model-unavailable, rate-limit and
// upstream-unavailable failures onto the unified MODEL_UNAVAILABLE /
// RATE_LIMITED / UPSTREAM_UNAVAILABLE codes and makes them non-retryable.
// Precedence: AUTH_REQUIRED → MODEL_UNAVAILABLE → RATE_LIMITED →
// UPSTREAM_UNAVAILABLE; anything else is returned unchanged.
func NormalizeError(code, message string, retryable bool) (string, bool) {
	if strings.EqualFold(code, "AUTH_REQUIRED") || IsAuthMessage(message) {
		return "AUTH_REQUIRED", false
	}
	lowerCode := strings.ToLower(code)
	codeIsModel := strings.Contains(lowerCode, "model") &&
		(strings.Contains(lowerCode, "notfound") || strings.Contains(lowerCode, "not_found") ||
			strings.Contains(lowerCode, "unavailable") || strings.Contains(lowerCode, "invalid") ||
			strings.Contains(lowerCode, "unsupported"))
	if strings.EqualFold(code, CodeModelUnavailable) || codeIsModel || IsModelUnavailableMessage(message) {
		return CodeModelUnavailable, false
	}
	if strings.EqualFold(code, CodeRateLimited) || IsRateLimitMessage(code) || IsRateLimitMessage(message) {
		return CodeRateLimited, false
	}
	if strings.EqualFold(code, CodeUpstreamUnavailable) || IsUpstreamUnavailableMessage(code) || IsUpstreamUnavailableMessage(message) {
		return CodeUpstreamUnavailable, false
	}
	return code, retryable
}

// StreamInput reads hub → adapter commands from r until EOF, delivering them on
// the returned channel. The channel is closed on EOF/read error.
func StreamInput(r io.Reader) <-chan adapterproto.Inbound {
	out, _ := StreamInputWithError(r)
	return out
}

// StreamInputWithError is StreamInput with a read-error report. The error
// channel receives the scanner error (never io.EOF) when the stream stopped
// because of an oversized or failed line; it is then closed. EOF leaves it
// empty and closed.
func StreamInputWithError(r io.Reader) (<-chan adapterproto.Inbound, <-chan error) {
	out := make(chan adapterproto.Inbound, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(out)
		defer close(errs)
		scanner := NewProtocolScanner(r)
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
		if err := scanner.Err(); err != nil {
			errs <- LineReadError("hub stdin", adapterproto.MaxLineBytes, err)
		}
	}()
	return out, errs
}

// NewProtocolScanner returns a line scanner bounded to the hub↔driver protocol
// frame limit (adapterproto.MaxLineBytes).
func NewProtocolScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), adapterproto.MaxLineBytes)
	return scanner
}

// NewNativeScanner returns a line scanner bounded to the raw vendor-CLI stdout
// line limit (adapterproto.MaxNativeLineBytes).
func NewNativeScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), adapterproto.MaxNativeLineBytes)
	return scanner
}

// LineReadError reports a bounded line reader failure with its source and the
// applicable byte limit. A too-long line maps to adapterproto.ErrLineTooLong.
func LineReadError(source string, limit int, err error) error {
	if err == nil {
		return nil
	}
	if limit <= 0 {
		limit = adapterproto.MaxLineBytes
	}
	return fmt.Errorf("%s: %w", source, adapterproto.LineError(err, limit))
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

// ProcessEnv builds the environment of the external agent process (D2 v0.3:
// the driver runs inside the hub, so it must pass the per-agent environment to
// the vendor CLI explicitly). The hub environment is filtered to drop
// platform/agent-specific variables that must not leak between agents; then
// base (per-agent overrides from the manager, e.g. AG_AGENT_TOKEN) and finally
// the driver's own overrides are applied.
func ProcessEnv(base, overrides map[string]string) []string {
	blocked := func(key string) bool {
		switch {
		case strings.HasPrefix(key, "AG_"):
			return true
		case key == "DSH_HOME", key == "DSH_AGENTS_HOME", key == "DSH_PROFILE", key == "DSH_PROFILE_DIR", key == "DSH_AGENT_PRESET":
			return true
		}
		return false
	}
	merged := make(map[string]string, len(base)+len(overrides))
	for key, value := range base {
		if key == "" {
			continue
		}
		merged[key] = value
	}
	for key, value := range overrides {
		if key == "" {
			continue
		}
		merged[key] = value
	}

	env := make([]string, 0, len(os.Environ())+len(merged))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || blocked(key) {
			continue
		}
		if _, override := merged[key]; override {
			continue
		}
		env = append(env, entry)
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		env = append(env, key+"="+merged[key])
	}
	// On macOS with a GitHub token present, keep child git auth
	// non-interactive and never invoke the system osxkeychain helper.
	return EnsureGitAuthEnvForRuntime(env)
}

// AgentDir resolves the per-agent directory for pid files and diagnostics: the
// manager forwards it as AG_AGENT_DIR in Config.Env; the work directory's parent
// is the conventional fallback (<data>/agents/<id>/work -> <data>/agents/<id>).
func AgentDir(cfgEnv map[string]string, fallbackCwd string) string {
	if dir := strings.TrimSpace(cfgEnv["AG_AGENT_DIR"]); dir != "" {
		return dir
	}
	if cwd := strings.TrimSpace(fallbackCwd); cwd != "" {
		return filepath.Dir(cwd)
	}
	return strings.TrimSpace(os.Getenv("AG_AGENT_DIR"))
}

// AgentPIDPath returns the path of the external agent-process pid file for the
// agent directory (empty when no directory is known).
func AgentPIDPath(agentDir string) string {
	agentDir = strings.TrimSpace(agentDir)
	if agentDir == "" {
		if envDir := strings.TrimSpace(os.Getenv("AG_AGENT_DIR")); envDir != "" {
			agentDir = envDir
		} else {
			return ""
		}
	}
	return filepath.Join(agentDir, "agent.pid")
}

// WriteAgentPID records the external agent-process pid so the manager can reap
// orphans after a hub restart (D2 v0.3 §2: keep agent-process pid/orphan cleanup).
func WriteAgentPID(agentDir string, pid int) {
	path := AgentPIDPath(agentDir)
	if path == "" || pid <= 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(strconv.Itoa(pid)+"\n"), 0o600)
}

// RemoveAgentPID removes the pid file only when it still describes pid (or when
// pid is 0), so a restarted driver cannot delete the new process' record.
func RemoveAgentPID(agentDir string, pid int) {
	path := AgentPIDPath(agentDir)
	if path == "" {
		return
	}
	if pid > 0 {
		if data, err := os.ReadFile(path); err == nil {
			var recorded int
			if _, scanErr := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &recorded); scanErr == nil && recorded != pid {
				return
			}
		}
	}
	_ = os.Remove(path)
}
