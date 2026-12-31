package hub

import (
	"net/http"
	"strconv"
	"strings"

	"agent-groups/internal/domain/shared"
)

// handlePendingRequests serves GET /api/v1/pending-requests: the Boss-side
// "当前待审批" list. It calls app.PendingRequests — the same read model behind
// the CoS pending_requests MCP tool — so Dashboard #99 shows the same rows.
//
// Query: kind=handback|final_rollup|proposal, issueId, projectId, authorId,
// staleOnly=true|false, limit (1..100, default 20). Oldest first.
func (s *Server) handlePendingRequests(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	staleOnly := false
	if raw := strings.TrimSpace(q.Get("staleOnly")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, shared.BadArg("staleOnly must be true|false"))
			return
		}
		staleOnly = v
	}
	res, err := s.app.PendingRequests(r.Context(), shared.PendingRequestFilter{
		Kind:      q.Get("kind"),
		IssueID:   q.Get("issueId"),
		ProjectID: q.Get("projectId"),
		AuthorID:  q.Get("authorId"),
		StaleOnly: staleOnly,
		Limit:     queryInt(r, "limit", 0),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, res)
}
