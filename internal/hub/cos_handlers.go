package hub

import (
	"net/http"

	"agent-groups/internal/app"
)

// ----- M7 (B2): cos + sites control plane -----
//
// GET  /api/v1/cos  → CoSInfo (404 COS_NOT_CREATED when absent)
// POST /api/v1/cos  → one-time creation (+ raw agent token shown once)
// GET  /api/v1/sites      → every agent principal's current site (Boss has no site)

func (s *Server) handleGetCoS(w http.ResponseWriter, r *http.Request) {
	info, err := s.app.GetCoS(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, info)
}

func (s *Server) handleCreateCoS(w http.ResponseWriter, r *http.Request) {
	var in app.CreateCoSInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, cerr := s.app.CreateCoS(r.Context(), in)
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
