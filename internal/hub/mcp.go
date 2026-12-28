package hub

import (
	"encoding/json"
	"net/http"

	"agent-groups/internal/domain/shared"
)

const mcpProtocolVersion = "2025-06-18"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// handleMCP serves the shared MCP endpoint (streamable HTTP, JSON responses
// only, D3 §1). Identity is the agent bound to the bearer token.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	defer func() { _ = r.Body.Close() }()
	ident, ok := identityFrom(r.Context())
	if !ok || ident.Kind != "agent" || ident.AgentID == "" {
		writeError(w, shared.NewError(shared.CodeUnauthorized, "agent token required"))
		return
	}

	// Bound concurrent /mcp handlers before reading up to 1MB request bodies,
	// then apply the per-agent request rate limit (SEC-5: initialize/tools/list
	// no longer bypass all limits; tools/call keeps its stricter 10 QPS).
	if !s.acquireMCPInFlight() {
		w.Header().Set("Retry-After", "1")
		writeRPCErrorStatus(w, http.StatusTooManyRequests, nil, -32000, "MCP concurrency limit exceeded; retry shortly")
		return
	}
	defer s.releaseMCPInFlight()
	if !s.allowMCPRate(ident.AgentID) {
		w.Header().Set("Retry-After", "1")
		writeRPCErrorStatus(w, http.StatusTooManyRequests, nil, -32000, "MCP rate limit exceeded (per-agent QPS); retry shortly")
		return
	}

	var req rpcRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		if isTimeoutError(err) {
			writeRPCErrorStatus(w, http.StatusRequestTimeout, nil, -32000, "request body read timed out")
			return
		}
		writeRPCError(w, nil, -32700, "parse error")
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPCError(w, req.ID, -32600, "invalid request")
		return
	}

	if req.Method != "initialize" {
		if err := s.checkMCPSession(r, ident.AgentID); err != nil {
			writeError(w, err)
			return
		}
	}

	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		protocol := p.ProtocolVersion
		if protocol == "" {
			protocol = mcpProtocolVersion
		}
		sessionID, err := s.newMCPSession(ident.AgentID)
		if err != nil {
			writeError(w, shared.InternalErr("failed to allocate MCP session"))
			return
		}
		w.Header().Set("Mcp-Session-Id", sessionID)
		writeRPCResult(w, req.ID, map[string]any{
			"protocolVersion": protocol,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":       "agent-groups",
				"version":    s.version,
				"apiVersion": "1",
			},
		})
	case "tools/list":
		writeRPCResult(w, req.ID, map[string]any{"tools": s.app.ToolSpecs()})
	case "tools/call":
		var p rpcCallParams
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			writeRPCResult(w, req.ID, toolResult(map[string]any{
				"ok":    false,
				"error": shared.BadArg("tools/call requires params.name and params.arguments"),
			}, true))
			return
		}
		data, err := s.app.CallTool(r.Context(), ident.AgentID, p.Name, p.Arguments)
		if err != nil {
			e, isDomain := shared.AsError(err)
			if !isDomain {
				e = shared.InternalErr("tool execution failed")
			}
			protocol := e.Code == shared.CodeToolNotFound || e.Code == shared.CodeUnauthorized || e.Code == shared.CodeProtocolMismatch
			writeRPCResult(w, req.ID, toolResult(map[string]any{"ok": false, "error": e}, protocol))
			return
		}
		writeRPCResult(w, req.ID, toolResult(map[string]any{"ok": true, "data": data}, false))
	case "notifications/initialized", "notifications/cancelled":
		// session validated above
		w.WriteHeader(http.StatusAccepted)
	default:
		writeRPCError(w, req.ID, -32601, "method not found: "+req.Method)
	}
}

// toolResult wraps a tool payload as an MCP CallToolResult (D3 §1.5): the text
// content is JSON carrying ok/data|error; isError only for protocol failures.
func toolResult(payload map[string]any, isError bool) map[string]any {
	text, err := json.Marshal(payload)
	if err != nil {
		text = []byte(`{"ok":false,"error":{"code":"INTERNAL","message":"encode tool result"}}`)
	}
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(text)}},
		"structuredContent": payload,
		"isError":           isError,
	}
}

func writeRPCResult(w http.ResponseWriter, reqID json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID(reqID),
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, reqID json.RawMessage, code int, message string) {
	writeRPCErrorStatus(w, http.StatusOK, reqID, code, message)
}

func writeRPCErrorStatus(w http.ResponseWriter, status int, reqID json.RawMessage, code int, message string) {
	writeJSON(w, status, map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID(reqID),
		"error":   map[string]any{"code": code, "message": message},
	})
}

func rawID(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
