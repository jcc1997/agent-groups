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
	"strings"
	"sync"
	"time"
)

const fakeRuntimeName = "fake"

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
	state := s.currentState()
	if state != StateIdle && state != StateRunning && state != StateReady {
		return "", newError(CodeNotReady, true, "agent %s fake runtime is %s", s.spec.AgentID, state)
	}
	turn := s.nextFakeTurn()
	traceparent := traceparentFromContextValue(ctx)
	s.setLastTraceparent(traceparent)
	s.handleRuntimeEvent("turn.started", map[string]any{"turn": turn}, nil, traceparent)
	replyText := s.fakeReplyText(text)
	if err := s.fakeRoomSay(ctx, replyText); err != nil {
		s.log.Warn("fake runtime could not deliver room_say", "error", err)
	}
	s.handleRuntimeEvent("turn.finished", map[string]any{"turn": turn, "reason": "completed"}, nil, traceparent)
	return mode, nil
}

func (s *agentSupervisor) nextFakeTurn() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	return s.generation
}

// fakeReplyText renders the deterministic reply ("收到: <text>" by default).
func (s *agentSupervisor) fakeReplyText(text string) string {
	template := os.Getenv("AG_FAKE_REPLY_TEMPLATE")
	if template == "" {
		template = "收到: {text}"
	}
	return strings.ReplaceAll(template, "{text}", text)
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

	roomID := strings.TrimSpace(s.spec.Env["AG_FAKE_ROOM_ID"])
	if roomID == "" {
		if result, err := client.callTool(callCtx, "whoami", map[string]any{}); err == nil {
			roomID = findStringField(result, 4, "directRoomId", "roomId", "room_id", "direct_room_id")
		}
	}
	if roomID == "" {
		return fmt.Errorf("no room id discovered (set AG_FAKE_ROOM_ID in AgentSpec.Env)")
	}
	if _, err := client.callTool(callCtx, "room_say", map[string]any{"roomId": roomID, "text": text}); err != nil {
		return fmt.Errorf("room_say: %w", err)
	}
	return nil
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
