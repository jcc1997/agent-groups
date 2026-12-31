package hub

import (
	"net/http"
	"strconv"
	"strings"

	"agent-groups/internal/domain/shared"
)

// handleAgentKnowledgeTree implements GET /api/v1/agents/{id}/knowledge/tree:
// the Boss read-only file tree of one agent's private knowledge root.
func (s *Server) handleAgentKnowledgeTree(w http.ResponseWriter, r *http.Request) {
	tree, err := s.app.AgentKnowledgeTree(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, tree)
}

// handleAgentKnowledgeFile implements
// GET /api/v1/agents/{id}/knowledge/file?path=...: one private knowledge
// document's full text for the Boss read-only UI.
func (s *Server) handleAgentKnowledgeFile(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, shared.BadArg("path is required"))
		return
	}
	file, err := s.app.AgentKnowledgeFile(r.Context(), r.PathValue("id"), relPath)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, file)
}

// handleAgentKnowledgeSearch implements
// GET /api/v1/agents/{id}/knowledge/search?q=...&limit=...: full-text search
// over one agent's private knowledge root (Boss read-only UI).
func (s *Server) handleAgentKnowledgeSearch(w http.ResponseWriter, r *http.Request) {
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, shared.BadArg("limit must be an integer"))
			return
		}
		limit = n
	}
	result, err := s.app.AgentKnowledgeSearch(r.Context(), r.PathValue("id"), r.URL.Query().Get("q"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}
