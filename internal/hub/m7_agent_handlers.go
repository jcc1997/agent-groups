package hub

import (
	"net/http"

	"agent-groups/internal/domain/shared"
)

// ----- M7 (B2): agent lifecycle admin (restart / reset-session / delete) -----
//
// All three endpoints are boss-token only and work for the secretary as well as
// ordinary agents (DELETE refuses the secretary with SECRETARY_UNDELETABLE).

func (s *Server) handleRestartAgent(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.RestartAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleResetAgentSession(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.ResetAgentSession(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.app.DeleteAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"deleted": true, "agent": agent})
}
