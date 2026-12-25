package hub

import (
	"net/http"

	"agent-groups/internal/domain/shared"
)

// ----- M7 (B2): agent lifecycle admin (restart / reset-session / delete) -----
//
// All three endpoints are boss-token only and work for the cos as well as
// ordinary agents (DELETE refuses the cos with COS_UNDELETABLE).

func (s *Server) handleRestartAgent(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.RestartAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleRetryAgent(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.RetryAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleAgentErrorEvents(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100)
	events, err := s.app.ListAgentErrorEvents(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"events": events})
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
