package hub

import (
	"net/http"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
)

// handleReadProjectBoard implements GET /api/v1/projects/{id}/board?path=...
// with the same shape as the board_read MCP tool.
func (s *Server) handleReadProjectBoard(w http.ResponseWriter, r *http.Request) {
	result, err := s.app.ReadBoardDocument(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"), nil)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}

// handleEditProjectBoard implements POST /api/v1/projects/{id}/board/ops
// with body {path, ops}; the actor is Boss and the response matches board_edit.
func (s *Server) handleEditProjectBoard(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string          `json:"path"`
		Ops  []whiteboard.Op `json:"ops"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.EditBoardDocument(r.Context(), shared.BossMemberID, r.PathValue("id"), in.Path, in.Ops)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}
