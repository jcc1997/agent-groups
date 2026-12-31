package runtime

// In-process "fake" runtime used by the Stage 4 E2E harness and local
// development. It spawns no process: a delivery becomes a deterministic turn
// (turn.started → optional room_say over the hub MCP endpoint → turn.finished)
// so the hub, SSE and frontend flows can be exercised without any model call.
//
// It is deliberately small and marked internal; it is selected only through
// AgentSpec.Runtime == "fake" and never by production configuration.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const fakeRuntimeName = "fake"

// fakeDeliveryMarker is the header of every delivery envelope rendered by
// internal/domain/delivery.RenderEnvelope.
const fakeDeliveryMarker = "[agent-groups delivery]"

// defaultFakeReplyTemplate is the built-in deterministic reply template.
const defaultFakeReplyTemplate = "收到: {text}"

// fakeReplyMaxBytes bounds one fake echo reply so it always fits the Hub's
// per-message text limit (rooms.MaxTextBytes = 16384; the execution plane
// cannot import the domain package, so the number is mirrored here). The
// reserve leaves room for the reply prefix and the truncation marker.
const fakeReplyMaxBytes = 16384 - 512

var fakeEnvelopeMessageRe = regexp.MustCompile(`^#(\d+) \[[^\]]+\] ([^:\n]+): (.*)$`)

// Thread lines rendered by delivery.RenderEnvelopeWithRoots:
//
//	#15 ag_x 在 #12「Frame 写好了…」的 thread 里：好，改完了
var fakeEnvelopeThreadMessageRe = regexp.MustCompile(`^#(\d+) ([^:\n]+?) 在 #\d+「.*」的 thread 里：(.*)$`)

// matchFakeEnvelopeMessage matches one top-level main or threaded envelope
// line and returns its seq text, author and body.
func matchFakeEnvelopeMessage(line string) (seqText, author, body string, ok bool) {
	if m := fakeEnvelopeMessageRe.FindStringSubmatch(line); m != nil {
		return m[1], m[2], m[3], true
	}
	if m := fakeEnvelopeThreadMessageRe.FindStringSubmatch(line); m != nil {
		return m[1], m[2], m[3], true
	}
	return "", "", "", false
}

// fakeEnvelopeMessage is one top-level message parsed from a delivery envelope.
type fakeEnvelopeMessage struct {
	seq    int64
	author string
	body   string
}

func (s *agentSupervisor) runOnceFake() error {
	s.handleReady("fake-"+s.spec.AgentID, false, fakeRuntimeName)
	select {
	case <-s.stopCh:
		return errStopped
	case <-s.m.rootCtx.Done():
		return errStopped
	}
}

func (s *agentSupervisor) sendFake(ctx context.Context, text string, mode Mode) (Mode, error) {
	if s.m.fakeScriptEngine() != nil {
		return s.sendFakeScript(ctx, text, mode)
	}
	state := s.currentState()
	if state != StateIdle && state != StateRunning && state != StateReady {
		return "", newError(CodeNotReady, true, "agent %s fake runtime is %s", s.spec.AgentID, state)
	}
	turn := s.nextFakeTurn()
	traceparent := traceparentFromContextValue(ctx)
	s.setLastTraceparent(traceparent)
	s.handleRuntimeEvent("turn.started", map[string]any{"turn": turn}, nil, traceparent)
	// Optional deterministic hold between turn.started and the reply so E2E
	// tests can observe the ephemeral H3 working indicator. Default 0 keeps
	// the fake runtime instantaneous.
	if err := s.holdFakeTurn(ctx); err != nil {
		return mode, err
	}
	// Echo guard: when the delivery already contains a fake reply (nested
	// delivery envelope / constant-template reply from another agent), do NOT
	// auto-reply again — otherwise two fake agents sharing a room would ping-pong
	// forever. The turn itself still completes normally (turn.started →
	// turn.finished + applied mode).
	if s.fakeReplyIsEcho(text) {
		s.log.Debug("fake runtime echo delivery: reply skipped", "agentId", s.spec.AgentID, "turn", turn)
	} else {
		replyText := s.fakeReplyText(text)
		if err := s.fakeRoomSay(ctx, replyText); err != nil {
			s.log.Warn("fake runtime could not deliver room_say", "error", err)
		}
	}
	s.handleRuntimeEvent("turn.finished", map[string]any{"turn": turn, "reason": "completed"}, nil, traceparent)
	return mode, nil
}

// fakeTurnHold returns the optional AG_FAKE_TURN_HOLD_MS delay (E2E/test only;
// never read from production configuration).
func fakeTurnHold() time.Duration {
	raw := strings.TrimSpace(os.Getenv("AG_FAKE_TURN_HOLD_MS"))
	if raw == "" {
		return 0
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// holdFakeTurn waits for the optional fake turn hold, aborting promptly on
// context/stop so a held fake turn still honours cancellation.
func (s *agentSupervisor) holdFakeTurn(ctx context.Context) error {
	hold := fakeTurnHold()
	if hold <= 0 {
		return nil
	}
	timer := time.NewTimer(hold)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.stopCh:
		return errStopped
	case <-s.m.rootCtx.Done():
		return errStopped
	}
}

// fakeEnvValue reads a per-agent fake-runtime knob from the agent spec's Env
// first (tests can set it per agent) and falls back to the process env.
func (s *agentSupervisor) fakeEnvValue(key string) string {
	if v := strings.TrimSpace(s.spec.Env[key]); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(key))
}

// compactFake implements the fake runtime Compact capability for C2 tests. It
// is controllable through AG_FAKE_COMPACT (or the agent spec Env):
//   - "unsupported" -> ErrUnsupported (simulate a runtime without compaction)
//   - "fail"/"error" -> explicit failure
//   - default / "ok" -> success when idle (optional AG_FAKE_COMPACT_HOLD_MS
//     delay); a running turn returns TURN_ACTIVE like codex
func (s *agentSupervisor) compactFake(ctx context.Context) error {
	switch strings.ToLower(s.fakeEnvValue("AG_FAKE_COMPACT")) {
	case "unsupported":
		return ErrUnsupported
	case "fail", "failed", "error":
		return newError(CodeTurnFailed, false, "fake runtime compact failed")
	}
	state := s.currentState()
	if state == StateRunning {
		// Mirror codex: compaction is only safe at an idle boundary.
		return newError("TURN_ACTIVE", false, "cannot compact while a turn is active")
	}
	if state != StateIdle && state != StateReady {
		return newError(CodeNotReady, true, "agent %s fake runtime is %s", s.spec.AgentID, state)
	}
	if raw := s.fakeEnvValue("AG_FAKE_COMPACT_HOLD_MS"); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return ctx.Err()
			case <-s.stopCh:
				return errStopped
			case <-s.m.rootCtx.Done():
				return errStopped
			}
		}
	}
	return nil
}

func (s *agentSupervisor) nextFakeTurn() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	return s.generation
}

// fakeReplyTemplate returns the configured fake reply template, falling back
// to the built-in "收到: {text}" (AG_FAKE_REPLY_TEMPLATE can override it).
func fakeReplyTemplate() string {
	template := os.Getenv("AG_FAKE_REPLY_TEMPLATE")
	if template == "" {
		template = defaultFakeReplyTemplate
	}
	return template
}

// fakeReplyTextFor renders one fake reply from a template and the delivered text.
func fakeReplyTextFor(template, text string) string {
	return truncateFakeReply(strings.ReplaceAll(template, "{text}", text), fakeReplyMaxBytes)
}

// truncateFakeReply shortens a fake echo reply to at most maxBytes bytes on a
// UTF-8 rune boundary. A long delivery (e.g. one carrying a large
// instruction-refresh block) would otherwise echo past the Hub's message text
// limit and get rejected with BAD_ARG, leaving the turn without any reply.
// Truncation drops the tail and keeps the front (template prefix + delivery
// header/marker), ending with "…" so a cut reply is still recognisable.
func truncateFakeReply(reply string, maxBytes int) string {
	if maxBytes <= 0 || len(reply) <= maxBytes {
		return reply
	}
	const ellipsis = "…"
	budget := maxBytes - len(ellipsis)
	if budget <= 0 {
		return ellipsis[:0]
	}
	cut := budget
	for cut > 0 && !utf8.RuneStart(reply[cut]) {
		cut--
	}
	return reply[:cut] + ellipsis
}

// fakeReplyIsEcho reports whether a delivery would only echo fake replies, so
// auto-replying again would loop forever.
//
// A delivery envelope carries the marker `[agent-groups delivery]` once in its
// header. Fake replies embed the delivery they answered for default / `{text}`
// templates, so a later delivery that includes such a reply has the marker in
// that message's body.
//
// Decision is per top-level message (not per envelope): only when EVERY newly
// delivered message is a fake reply do we skip the reply. A mixed batch — e.g.
// a new boss message plus another agent's fake reply in the same coalescing
// window — still contains a genuine message and must be answered (cold-recall
// edge: boss mentions the cos from the boss room).
//
// Templates without `{text}` produce a constant reply string; an agent-authored
// message body equal to that string is a fake reply too. Boss/system authors
// are never treated as echoes, so ordinary user text is not swallowed.
func fakeReplyIsEcho(text, template string) bool {
	messages := fakeEnvelopeMessages(text)
	if len(messages) == 0 {
		// No top-level message lines (e.g. notices-only envelope): fall back to
		// the marker count; a single marker is never an echo.
		return strings.Count(text, fakeDeliveryMarker) > 1
	}
	for _, m := range messages {
		if !fakeMessageIsEcho(m.author, m.body, template) {
			return false
		}
	}
	return true
}

// fakeMessageIsEcho reports whether one top-level delivered message is a fake
// runtime reply rather than a genuine new message.
func fakeMessageIsEcho(author, body, template string) bool {
	author = strings.TrimSpace(author)
	if author == "" || author == "boss" || author == "system" {
		return false
	}
	if strings.Contains(body, fakeDeliveryMarker) {
		return true
	}
	if strings.Contains(template, "{text}") {
		// A {text} template always embeds the delivery text (which carries the
		// marker), so a marker-free body is a genuine message.
		return false
	}
	constant := strings.TrimSpace(template)
	if constant == "" {
		return false
	}
	// Multi-line constant templates: compare on the first line (the envelope
	// message header only carries the first line of the body).
	firstLine := strings.TrimSpace(strings.SplitN(constant, "\n", 2)[0])
	return firstLine != "" && strings.TrimSpace(body) == firstLine
}

// fakeEnvelopeMessages parses the top-level messages of a delivery envelope
// (lines `#<seq> [<kind>] <author>: <text>`; bodies may span lines).
//
// Sequence numbers are strictly increasing across top-level messages in one
// delivery batch, while an embedded (nested) envelope only contains messages
// with seq <= the reply message's own seq. Lines whose seq is not greater than
// the last accepted top-level message are therefore part of the current body
// (nested reply content), not a new message. Current delivery batches are
// single-room, so one increasing sequence applies.
func fakeEnvelopeMessages(text string) []fakeEnvelopeMessage {
	lines := strings.Split(text, "\n")
	out := make([]fakeEnvelopeMessage, 0, 4)
	var lastSeq int64
	for i := 0; i < len(lines); i++ {
		seqText, author, body, ok := matchFakeEnvelopeMessage(lines[i])
		if !ok {
			continue
		}
		seq, err := strconv.ParseInt(seqText, 10, 64)
		if err != nil || seq <= lastSeq {
			continue // nested reply envelope content, not a top-level message
		}
		lastSeq = seq
		msg := fakeEnvelopeMessage{seq: seq, author: strings.TrimSpace(author), body: body}
		j := i + 1
		for ; j < len(lines); j++ {
			if nextSeq, _, _, nextOK := matchFakeEnvelopeMessage(lines[j]); nextOK {
				if ns, nerr := strconv.ParseInt(nextSeq, 10, 64); nerr == nil && ns > lastSeq {
					break // next top-level message header
				}
			}
			msg.body += "\n" + lines[j]
		}
		out = append(out, msg)
		i = j - 1
	}
	return out
}

// fakeReplyText renders the deterministic reply ("收到: <text>" by default).
func (s *agentSupervisor) fakeReplyText(text string) string {
	return fakeReplyTextFor(fakeReplyTemplate(), text)
}

// fakeReplyIsEcho is the supervisor-level echo check for one delivery text.
func (s *agentSupervisor) fakeReplyIsEcho(text string) bool {
	return fakeReplyIsEcho(text, fakeReplyTemplate())
}

// fakeRoomSay acts like a real agent calling platform tools over the shared
// hub MCP endpoint with its own agent token.
func (s *agentSupervisor) fakeRoomSay(ctx context.Context, text string) error {
	if s.spec.MCPURL == "" {
		return nil
	}
	token := s.token
	if token == "" {
		return nil
	}
	client := &fakeMCPClient{url: s.spec.MCPURL, token: token, http: &http.Client{Timeout: 10 * time.Second}}

	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := client.call(callCtx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "agent-groups-fake-runtime", "version": s.m.deps.Version},
	}); err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}

	// Resolve the reply room: explicit env → whoami → omit roomId.
	//
	// whoami may exceed the MCP 1KB inline cap once an agent (e.g. the
	// cos) belongs to many rooms; the hub then returns only
	// {truncated,tmpDir,file,hint,tool} without roomId (spill). We never read
	// hub-local tmp files: when no roomId can be discovered we simply omit
	// `roomId` from room_say — the hub's resolveRoom falls back to the caller's
	// current site (currentRoom), which is exactly the room this delivery was
	// addressed to (delivery is site-scoped).
	roomID := strings.TrimSpace(s.spec.Env["AG_FAKE_ROOM_ID"])
	if roomID == "" {
		if result, err := client.callTool(callCtx, "whoami", map[string]any{}); err == nil {
			roomID = fakeWhoamiRoomID(result)
		}
	}
	args := map[string]any{"content": []any{text}}
	if roomID != "" {
		args["roomId"] = roomID
	}
	if _, err := client.callTool(callCtx, "room_say", args); err != nil {
		return fmt.Errorf("room_say: %w", err)
	}
	return nil
}

// fakeWhoamiRoomID extracts the caller's current room from a whoami MCP result.
// The result is the decoded tools/call content text: {ok,data:{...}} (flat
// {...} is tolerated too). A spilled result ({truncated:true,tmpDir,...}) has
// no room fields and returns "" → the caller omits roomId on room_say.
func fakeWhoamiRoomID(result map[string]any) string {
	if result == nil {
		return ""
	}
	if data, ok := result["data"].(map[string]any); ok {
		result = data
	}
	if truncated, _ := result["truncated"].(bool); truncated {
		return ""
	}
	for _, key := range []string{"currentRoomId", "roomId", "room_id", "directRoomId", "direct_room_id"} {
		if value, ok := result[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	if cur, ok := result["currentRoom"].(map[string]any); ok {
		if value, ok := cur["id"].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return findStringField(result, 4, "currentRoomId", "directRoomId", "roomId", "room_id", "direct_room_id")
}

// fakeMCPClient is a minimal MCP streamable-HTTP JSON client (JSON responses
// only; the hub endpoint answers application/json).
type fakeMCPClient struct {
	url   string
	token string
	http  *http.Client

	mu     sync.Mutex
	nextID int
}

func (c *fakeMCPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id, err := c.callRaw(ctx, method, params)
	_ = id
	return id, err
}

func (c *fakeMCPClient) callRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	payload := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp http status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		data = firstSSEData(data)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("decode mcp response: %w", err)
	}
	if envelope.Error != nil {
		return nil, fmt.Errorf("mcp error %d: %s", envelope.Error.Code, envelope.Error.Message)
	}
	return envelope.Result, nil
}

// callTool invokes one MCP tool and returns its parsed result payload.
func (c *fakeMCPClient) callTool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	raw, err := c.callRaw(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if result.IsError {
		return nil, fmt.Errorf("tool %s returned an error: %s", name, firstContentText(result.Content))
	}
	text := firstContentText(result.Content)
	if text == "" {
		return nil, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		return nil, fmt.Errorf("tool %s returned non-JSON text", name)
	}
	return decoded, nil
}

func firstContentText(content []struct {
	Type string `json:"type"`
	Text string `json:"text"`
}) string {
	for _, item := range content {
		if item.Type == "text" && item.Text != "" {
			return item.Text
		}
	}
	return ""
}

// findStringField walks a decoded JSON payload looking for one of keys.
func findStringField(value any, depth int, keys ...string) string {
	if depth <= 0 {
		return ""
	}
	switch node := value.(type) {
	case map[string]any:
		for _, key := range keys {
			if raw, ok := node[key]; ok {
				if text, ok := raw.(string); ok && text != "" {
					return text
				}
			}
		}
		for _, child := range node {
			if found := findStringField(child, depth-1, keys...); found != "" {
				return found
			}
		}
	case []any:
		for _, child := range node {
			if found := findStringField(child, depth-1, keys...); found != "" {
				return found
			}
		}
	}
	return ""
}

// firstSSEData extracts the first `data: {...}` payload from an SSE response.
func firstSSEData(data []byte) []byte {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "data:") {
			return []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return data
}
