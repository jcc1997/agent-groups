package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func (s *Server) handleIssueNodeJoinToken(w http.ResponseWriter, r *http.Request) {
	raw, expires, err := s.app.IssueNodeJoinToken(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"token": raw, "expiresAt": expires})
}

func (s *Server) handleJoinNode(w http.ResponseWriter, r *http.Request) {
	var in shared.NodeJoinInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	out, err := s.app.JoinNode(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, out)
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.app.ListNodes(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"nodes": nodes})
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	node, err := s.app.GetNode(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"node": node})
}

func (s *Server) handleRenameNode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	node, err := s.app.RenameNode(r.Context(), r.PathValue("id"), in.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"node": node})
}

func (s *Server) handleRevokeNode(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RevokeNode(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

func (s *Server) handleNodeHeartbeat(w http.ResponseWriter, r *http.Request) {
	raw := bearerToken(r)
	if raw == "" {
		writeError(w, shared.NewError(shared.CodeUnauthorized, "missing node token"))
		return
	}
	var in shared.NodeJoinInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	node, err := s.app.HeartbeatNode(r.Context(), r.PathValue("id"), raw, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"node": node})
}

func (s *Server) handleNodeCapabilities(w http.ResponseWriter, r *http.Request) {
	node, err := s.app.GetNode(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	caps := node.Capabilities
	if len(caps) == 0 {
		caps = json.RawMessage("{}")
	}
	writeOK(w, map[string]any{
		"nodeId": node.ID, "status": node.Status, "version": node.Version,
		"platform": node.Platform, "arch": node.Arch, "capabilities": caps,
	})
}

// handleNodeModelsRefresh is POST /api/v1/nodes/{id}/models/refresh (boss
// token): body may be empty, {} or {"runtime":"<runtimeId>"}; returns the full
// updated node after the node's refreshed capabilities were persisted.
func (s *Server) handleNodeModelsRefresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Runtime string `json:"runtime"`
	}
	if r.Body != nil {
		defer func() { _ = r.Body.Close() }()
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			if isTimeoutError(err) {
				writeError(w, shared.NewError(shared.CodeRequestTimeout, "request body read timed out").WithRetryable())
				return
			}
			writeError(w, shared.BadArg("read request body failed"))
			return
		}
		if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &in); err != nil {
				writeError(w, shared.BadArg("invalid JSON body: "+err.Error()))
				return
			}
		}
	}
	node, err := s.app.RefreshNodeModels(r.Context(), r.PathValue("id"), in.Runtime)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"node": node})
}

// handleRequestNodeUpdate is POST /api/v1/nodes/{id}/update (boss token): pick
// a newer hub-hosted build for the node's platform and send node.update. An
// optional body {"action":"rollback"} asks the node to restore its `.prev`
// build instead (REL-4); an empty body or {"action":"update"} updates.
func (s *Server) handleRequestNodeUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if r.Body != nil {
		defer func() { _ = r.Body.Close() }()
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			if isTimeoutError(err) {
				writeError(w, shared.NewError(shared.CodeRequestTimeout, "request body read timed out").WithRetryable())
				return
			}
			writeError(w, shared.BadArg("read request body failed"))
			return
		}
		if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &in); err != nil {
				writeError(w, shared.BadArg("invalid JSON body: "+err.Error()))
				return
			}
		}
	}
	action := strings.TrimSpace(in.Action)
	id := r.PathValue("id")
	switch action {
	case "", nodewire.NodeUpdateActionUpdate:
		ticket, err := s.app.RequestNodeUpdate(r.Context(), id)
		if err != nil {
			writeError(w, err)
			return
		}
		writeOK(w, ticket)
	case nodewire.NodeUpdateActionRollback:
		ticket, err := s.app.RequestNodeRollback(r.Context(), id)
		if err != nil {
			writeError(w, err)
			return
		}
		writeOK(w, ticket)
	default:
		writeError(w, shared.BadArg("unknown node update action "+action+" (want update or rollback)"))
	}
}

func (s *Server) handleNodeJoinCommandHint(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]any{
		"command": "ag node join --hub <hub-url> --token <join-token> --name <name>",
	})
}
