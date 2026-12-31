package hub

import "net/http"

// Dashboard read APIs (issue 99). All four are Boss-token only (wired through
// requireBoss in server.go) and return the standard {ok:true,data:...} envelope.

func (s *Server) handleDashboardSummary(w http.ResponseWriter, r *http.Request) {
	data, err := s.app.DashboardSummary(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, data)
}

func (s *Server) handleDashboardLeaders(w http.ResponseWriter, r *http.Request) {
	data, err := s.app.DashboardLeaders(r.Context(), r.URL.Query().Get("projectId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, data)
}

func (s *Server) handleDashboardSeries(w http.ResponseWriter, r *http.Request) {
	data, err := s.app.DashboardSeries(r.Context(), r.URL.Query().Get("range"), r.URL.Query().Get("projectId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, data)
}

func (s *Server) handleDashboardPending(w http.ResponseWriter, r *http.Request) {
	data, err := s.app.DashboardPending(r.Context(), r.URL.Query().Get("projectId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, data)
}
