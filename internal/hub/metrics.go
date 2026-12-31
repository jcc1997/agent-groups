package hub

import (
	"net/http"
	"strconv"
	"strings"

	"agent-groups/internal/domain/shared"
)

// handleLeadTimeMetrics serves GET /api/v1/metrics/lead-time (Boss-token only,
// wired through requireBoss in server.go). It is a read-only wrapper around
// App.LeadTimeMetrics and returns the standard {ok:true,data:...} envelope.
func (s *Server) handleLeadTimeMetrics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	top := 0
	if raw := strings.TrimSpace(q.Get("top")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeError(w, shared.BadArg("top must be a non-negative integer"))
			return
		}
		top = n
	}
	data, err := s.app.LeadTimeMetrics(r.Context(), shared.LeadTimeFilter{
		ProjectID: q.Get("projectId"),
		Range:     q.Get("range"),
		Bucket:    q.Get("bucket"),
		Top:       top,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, data)
}
