package hub

import (
	"encoding/json"
	"net/http"

	"agent-groups/internal/platform/id"
)

const mcpProtocolVersion = "2025-06-18"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// handleMCP serves the shared MCP endpoint (streamable HTTP, JSON responses
// only). M0 registers no tools yet; the tool surface lands in M1+.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "POST only")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req rpcRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeRPCError(w, nil, -32700, "parse error")
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPCError(w, req.ID, -32600, "invalid request")
		return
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
		w.Header().Set("Mcp-Session-Id", id.New("sess"))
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
		writeRPCResult(w, req.ID, map[string]any{"tools": []any{}})
	case "tools/call":
		writeRPCResult(w, req.ID, map[string]any{
			"content": []any{map[string]any{
				"type": "text",
				"text": `{"ok":false,"error":{"code":"TOOL_NOT_FOUND","message":"no tools registered yet"}}`,
			}},
			"isError": true,
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	default:
		writeRPCError(w, req.ID, -32601, "method not found: "+req.Method)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID(reqID),
		"error":   map[string]any{"code": code, "message": message},
	})
}

func rawID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}
