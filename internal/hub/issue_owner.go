package hub

import (
	"net/http"

	"agent-groups/internal/domain/shared"
)

// handleOverrideIssueOwner implements POST /api/v1/issues/{id}/owner
// (Boss token only): assign, transfer or release an issue's owner
// regardless of in-flight state. Body: {ownerAgentId, reason, scope}; an
// explicit empty ownerAgentId releases ownership. This is the legitimate
// exception to the ownership/in-flight guard: it sets the owner itself (no
// bypass token) and writes an issue.owner.override audit row.
func (s *Server) handleOverrideIssueOwner(w http.ResponseWriter, r *http.Request) {
	var in shared.IssueOwnerOverrideInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.BossOverrideIssueOwner(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}

// handleIssueOwnerAudits implements GET /api/v1/issues/{id}/owner/audits
// (Boss token only): ownership audit rows (claim/transfer/release/override),
// newest first.
func (s *Server) handleIssueOwnerAudits(w http.ResponseWriter, r *http.Request) {
	limit := int(queryInt64(r, "limit", 20))
	list, err := s.app.BossIssueOwnerAudits(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issueId": r.PathValue("id"), "audits": list})
}
