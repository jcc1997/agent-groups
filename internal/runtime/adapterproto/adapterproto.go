// Package adapterproto is the wire contract shared by the runtime manager (hub
// side) and the runtime adapter processes (codex / claude / pi), D2 §1.2.
//
// Hub → adapter is one JSON object per line on the adapter's stdin:
//
//	{"type":"send","requestId":"...","text":"...","mode":"followup"}
//	{"type":"cancel","requestId":"...","reason":"..."}
//	{"type":"stop"}
//
// Adapter → hub is one JSON object per line on the adapter's stdout:
//
//	{"type":"ready","protocol":1,"runtime":"codex","sessionId":"...","model":"...","provider":"...","runtimeVersion":"..."}
//	{"type":"send_result","requestId":"...","ok":true,"appliedMode":"followup"}
//	{"type":"cancel_result","requestId":"...","ok":true}
//	{"type":"event","event":"turn.start","data":{...}}
//	{"type":"fatal","error":{"code":"...","message":"..."}}
//
// The same config file shape (D2 §4) is written by the manager and read by the
// adapter.
package adapterproto

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"agent-groups/internal/protocol"
)

// Protocol is the driver protocol version carried by ready.protocol.
const Protocol = 1

const (
	// MaxLineBytes bounds one hub↔driver JSONL frame line. Larger lines fail
	// with ErrLineTooLong instead of being dropped silently.
	MaxLineBytes = 8 << 20
	// MaxNativeLineBytes bounds one raw vendor-CLI stdout line read by an
	// in-process adapter. Native events may carry a large text field that the
	// adapter clamps before it becomes a driver frame.
	MaxNativeLineBytes = 32 << 20
	// MaxEventTextBytes bounds one event text field emitted by an in-process
	// adapter so oversized model output cannot produce an oversized frame.
	MaxEventTextBytes = 1 << 20
	// MaxEventMessageBytes bounds message-like fields in normalized events
	// (errors, warnings, turn error details).
	MaxEventMessageBytes = 4000
)

// ErrLineTooLong reports a protocol line over the configured scanner limit.
var ErrLineTooLong = errors.New("protocol line exceeds maximum length")

// LineError converts bufio.ErrTooLong from a bounded line scanner into
// ErrLineTooLong carrying the byte limit; other errors are returned unchanged.
func LineError(err error, limit int) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, bufio.ErrTooLong) {
		return fmt.Errorf("%w: exceeds %d bytes", ErrLineTooLong, limit)
	}
	return err
}

// Driver is one in-process runtime driver (D2 v0.3 §1.1). The manager creates
// it per agent, runs Run in a goroutine, and exchanges the normalized JSONL
// frames (D2 §1.2) with it over an io.Pipe pair. The driver itself spawns and
// supervises the external agent process (codex app-server / claude / pi).
type Driver interface {
	// Run drives the runtime until ctx is cancelled, stdin reaches EOF, or the
	// runtime fails. It must kill the external agent process before returning.
	Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error
}

// Skill is one resolved skill (metadata for audit; the composed prompt already
// contains the skill text, so it is not injected separately). It is the
// neutral protocol.Skill shared with runtime and nodewire.
type Skill = protocol.Skill

// Config is <data>/agents/<id>/adapter-config.json (D2 §4). Adapters may embed
// it and add runtime-specific optional fields.
//
// It embeds the neutral protocol.AgentSpec (shared with runtime.AgentSpec and
// nodewire.AgentSpec) and adds only the adapter-config-local shape: Cwd, the
// nested MCP/Limits blocks, RuntimeBin/RuntimeArgs, the in-memory-only Env and
// WorktreePath. The on-disk JSON shape is preserved verbatim by MarshalJSON
// (agentId/runtime/model/... plus mcp/limits), excluding prompt fields, Skills
// and Env so prompts and secrets never reach adapter-config.json.
type Config struct {
	protocol.AgentSpec

	Cwd          string   `json:"cwd,omitempty"`
	MCP          MCP      `json:"mcp,omitempty"`
	Limits       Limits   `json:"limits,omitempty"`
	RuntimeBin   string   `json:"runtimeBin,omitempty"`
	RuntimeArgs  []string `json:"runtimeArgs,omitempty"`
	WorktreePath string   `json:"worktreePath,omitempty"`

	// Env carries per-agent environment overrides (agent token, provider
	// credentials) from the manager to the in-process driver (D2 v0.3 §1.2).
	// It is deliberately never serialized so secrets never reach the on-disk
	// adapter-config.json (D2 §6: secrets only through the process environment).
	Env map[string]string `json:"-"`
}

// configDoc is the on-disk adapter-config.json shape (D2 §4). It is kept
// separate from Config so the embedded protocol.AgentSpec's wire tags (which
// include systemPrompt/guidance/skills) never reach the file.
type configDoc struct {
	AgentID        string   `json:"agentId"`
	Runtime        string   `json:"runtime"`
	Model          string   `json:"model,omitempty"`
	Provider       string   `json:"provider,omitempty"`
	Cwd            string   `json:"cwd,omitempty"`
	SessionID      string   `json:"sessionId,omitempty"`
	PermissionMode string   `json:"permissionMode,omitempty"`
	MCP            MCP      `json:"mcp,omitempty"`
	Limits         Limits   `json:"limits,omitempty"`
	TokenEnv       string   `json:"tokenEnv,omitempty"`
	RuntimeBin     string   `json:"runtimeBin,omitempty"`
	RuntimeArgs    []string `json:"runtimeArgs,omitempty"`
	Role           string   `json:"role,omitempty"`
	LeaderID       string   `json:"leaderId,omitempty"`
	RoleTemplate   string   `json:"roleTemplate,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	WorktreePath   string   `json:"worktreePath,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	MaxNiuma       int      `json:"maxNiuma,omitempty"`
}

// MarshalJSON writes the D2 §4 adapter-config.json shape without Env, Skills,
// SystemPrompt or Guidance.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(configDoc{
		AgentID:        c.AgentID,
		Runtime:        c.Runtime,
		Model:          c.Model,
		Provider:       c.Provider,
		Cwd:            c.Cwd,
		SessionID:      c.SessionID,
		PermissionMode: c.PermissionMode,
		MCP:            c.MCP,
		Limits:         c.Limits,
		TokenEnv:       c.TokenEnv,
		RuntimeBin:     c.RuntimeBin,
		RuntimeArgs:    c.RuntimeArgs,
		Role:           c.Role,
		LeaderID:       c.LeaderID,
		RoleTemplate:   c.RoleTemplate,
		ProjectID:      c.ProjectID,
		WorktreePath:   c.WorktreePath,
		Branch:         c.Branch,
		MaxNiuma:       c.MaxNiuma,
	})
}

// MCP describes the shared HTTP MCP endpoint the runtime should mount (D2 §4).
type MCP struct {
	URL      string `json:"url,omitempty"`
	TokenEnv string `json:"tokenEnv,omitempty"`
}

// Limits are per-agent delivery limits (D2 §4).
type Limits struct {
	TurnIdleTimeoutMs int `json:"turnIdleTimeoutMs,omitempty"`
	FollowupQueueMax  int `json:"followupQueueMax,omitempty"`
}

// Error is the structured error carried by result/fatal frames.
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// Inbound is a hub → adapter command frame. Only Type is required; the other
// fields are populated per type.
type Inbound struct {
	Type        string `json:"type"`
	RequestID   string `json:"requestId,omitempty"`
	Text        string `json:"text,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Traceparent string `json:"traceparent,omitempty"`
	// ExpectedTurnID optionally binds a cancel to one specific turn identity.
	// Adapters compare it against their own active turn in the same serial
	// handler; a mismatch is a no-op cancel_result(cancelled=false).
	ExpectedTurnID string `json:"expectedTurnId,omitempty"`
	// IdempotencyKey is the caller's stable delivery idempotency key (the
	// manager's SendWithRequestID requestID) for a send frame. RequestID is
	// only the per-attempt wire correlation id, so adapters that can forward a
	// stable key to their vendor API (e.g. OpenCode's prompt `id`) use this
	// field to dedupe retries of the same delivery across attempts/restarts.
	// Absent/empty on legacy/untracked sends: adapters fall back to RequestID.
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

// Frame is an adapter → hub frame. Fields are a superset of the per-type
// payloads so one type is enough to decode every frame.
type Frame struct {
	Type           string          `json:"type"`
	Protocol       int             `json:"protocol,omitempty"`
	Runtime        string          `json:"runtime,omitempty"`
	SessionID      string          `json:"sessionId,omitempty"`
	Resumed        bool            `json:"resumed,omitempty"`
	Model          string          `json:"model,omitempty"`
	Provider       string          `json:"provider,omitempty"`
	RuntimeVersion string          `json:"runtimeVersion,omitempty"`
	RequestID      string          `json:"requestId,omitempty"`
	OK             *bool           `json:"ok,omitempty"`
	Cancelled      *bool           `json:"cancelled,omitempty"`
	AppliedMode    string          `json:"appliedMode,omitempty"`
	Applied        string          `json:"applied,omitempty"` // legacy spike alias
	Degraded       *bool           `json:"degraded,omitempty"`
	DegradeReason  string          `json:"degradeReason,omitempty"`
	Event          string          `json:"event,omitempty"`
	Data           json.RawMessage `json:"data,omitempty"`
	Traceparent    string          `json:"traceparent,omitempty"`
	Error          *Error          `json:"error,omitempty"`
}

// OKValue returns the decoded ok flag (false when absent).
func (f *Frame) OKValue() bool { return f.OK != nil && *f.OK }

// Mode returns the applied mode declared by a send_result/deliver_result,
// accepting both the v1 field (appliedMode) and the spike alias (applied).
func (f *Frame) Mode() string {
	if f.AppliedMode != "" {
		return f.AppliedMode
	}
	return f.Applied
}

// Encoder serializes frames as JSONL. It is safe for concurrent use.
type Encoder struct {
	mu  sync.Mutex
	enc *json.Encoder
}

// NewEncoder returns an encoder writing to w.
func NewEncoder(w io.Writer) *Encoder {
	return &Encoder{enc: json.NewEncoder(w)}
}

// Encode writes one frame followed by a newline.
func (e *Encoder) Encode(v any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.enc.Encode(v)
}

// EventData is the normalized payload of an event frame (D2 §1.2.1). Unknown
// fields are ignored, so adapters may add diagnostics.
type EventData struct {
	Turn       any    `json:"turn,omitempty"`
	TurnID     string `json:"turnId,omitempty"`
	RequestID  string `json:"requestId,omitempty"`
	Text       string `json:"text,omitempty"`
	Status     string `json:"status,omitempty"`
	Phase      string `json:"phase,omitempty"`
	Reason     any    `json:"reason,omitempty"`
	Error      any    `json:"error,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// DecodeEventData decodes data into EventData, tolerating absent/invalid data.
func DecodeEventData(raw json.RawMessage) EventData {
	var d EventData
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &d)
	}
	return d
}

// LineDecoder scans newline-delimited JSON values. Blank lines are skipped and
// malformed lines are reported through OnBadLine (and then skipped), so a stray
// diagnostic line can never corrupt the channel.
type LineDecoder struct {
	scanner      *bufio.Scanner
	maxLineBytes int
	OnBadLine    func(line string, err error)
}

// NewLineDecoder returns a decoder over r. Lines up to MaxLineBytes (8 MiB)
// are accepted.
func NewLineDecoder(r io.Reader) *LineDecoder {
	return NewLineDecoderLimit(r, MaxLineBytes)
}

// NewLineDecoderLimit returns a decoder over r accepting lines up to limit
// bytes. Exceeding limit returns an error wrapping ErrLineTooLong.
func NewLineDecoderLimit(r io.Reader, limit int) *LineDecoder {
	if limit <= 0 {
		limit = MaxLineBytes
	}
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64*1024), limit)
	return &LineDecoder{scanner: s, maxLineBytes: limit}
}

// NextRaw returns the raw bytes of the next non-empty line. It returns io.EOF
// when the stream ends.
func (d *LineDecoder) NextRaw() (json.RawMessage, error) {
	for d.scanner.Scan() {
		line := trimSpace(d.scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		out := make(json.RawMessage, len(line))
		copy(out, line)
		return out, nil
	}
	if err := d.scanner.Err(); err != nil {
		return nil, LineError(err, d.maxLineBytes)
	}
	return nil, io.EOF
}

// Reader decodes adapter → hub frames from an adapter stdout stream.
type Reader struct {
	decoder *LineDecoder
}

// NewReader returns a reader over r.
func NewReader(r io.Reader) *Reader {
	return &Reader{decoder: NewLineDecoder(r)}
}

// SetOnBadLine installs a diagnostics callback for malformed stdout lines.
func (r *Reader) SetOnBadLine(fn func(line string, err error)) {
	r.decoder.OnBadLine = fn
}

// Next returns the next decoded frame. It returns io.EOF when the stream ends.
func (r *Reader) Next() (*Frame, error) {
	for {
		raw, err := r.decoder.NextRaw()
		if err != nil {
			return nil, err
		}
		var f Frame
		if err := json.Unmarshal(raw, &f); err != nil {
			if r.decoder.OnBadLine != nil {
				r.decoder.OnBadLine(string(raw), err)
			}
			continue
		}
		if f.Type == "" {
			if r.decoder.OnBadLine != nil {
				r.decoder.OnBadLine(string(raw), fmt.Errorf("missing frame type"))
			}
			continue
		}
		return &f, nil
	}
}

func trimSpace(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}
