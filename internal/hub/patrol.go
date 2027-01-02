package hub

import (
	"net/http"
)

// handlePatrolStatus serves GET /api/v1/patrol/status for the Boss. It returns
// the same read model as the CoS-only patrol_status MCP tool: config, last
// tick, patrol_state findings with cooldown, recent runs and a watchdog
// summary.
func (s *Server) handlePatrolStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.app.PatrolStatus(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, status)
}
