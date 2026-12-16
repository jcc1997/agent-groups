package hub

import (
	"net/http"

	"agent-groups/internal/app"
)

// ----- M7 (B2): secretary + sites control plane -----
//
// GET  /api/v1/secretary  → SecretaryInfo (404 SECRETARY_NOT_CREATED when absent)
// POST /api/v1/secretary  → one-time creation (+ raw agent token shown once)
// GET  /api/v1/sites      → every principal's current site (boss + agents)

func (s *Server) handleGetSecretary(w http.ResponseWriter, r *http.Request) {
	info, err := s.app.GetSecretary(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, info)
}

func (s *Server) handleCreateSecretary(w http.ResponseWriter, r *http.Request) {
	var in app.CreateSecretaryInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, cerr := s.app.CreateSecretary(r.Context(), in)
	if cerr != nil {
		writeError(w, cerr)
		return
	}
	writeOK(w, result)
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	sites, err := s.app.ListSites(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, sites)
}
