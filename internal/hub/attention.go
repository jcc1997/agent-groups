package hub

import (
	"net/http"
	"strings"

	"agent-groups/internal/domain/shared"
)

// handleAttention serves GET /api/v1/attention: the Boss-side unified
// attention list (approval = the PendingRequests read model, anomaly = the
// work_overview anomaly kinds) — same App read model as the CoS attention
// tool, so Dashboard #99 consumes the same rows.
//
// Query: class=approval|anomaly|all (default all), kind, projectId,
// limit (1..100, default 20).
func (s *Server) handleAttention(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := s.app.Attention(r.Context(), shared.AttentionFilter{
		Class:     strings.TrimSpace(q.Get("class")),
		Kind:      strings.TrimSpace(q.Get("kind")),
		ProjectID: strings.TrimSpace(q.Get("projectId")),
		Limit:     queryInt(r, "limit", 0),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, res)
}
