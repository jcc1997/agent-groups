package hub

import (
	"net/http"

	"agent-groups/internal/domain/shared"
)

// handleOverrideRequirementOwner implements POST /api/v1/requirements/{id}/owner
// (Boss token only): assign, transfer or release a requirement's owner
// regardless of in-flight state. Body: {ownerAgentId, reason, scope}; an
// explicit empty ownerAgentId releases ownership. This is the legitimate
// exception to the ownership/in-flight guard: it sets the owner itself (no
// bypass token) and writes a requirement.owner.override audit row.
func (s *Server) handleOverrideRequirementOwner(w http.ResponseWriter, r *http.Request) {
	var in shared.RequirementOwnerOverrideInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.BossOverrideRequirementOwner(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}

// handleRequirementOwnerAudits implements GET /api/v1/requirements/{id}/owner/audits
// (Boss token only): ownership audit rows (claim/transfer/release/override),
// newest first.
func (s *Server) handleRequirementOwnerAudits(w http.ResponseWriter, r *http.Request) {
	limit := int(queryInt64(r, "limit", 20))
	list, err := s.app.BossRequirementOwnerAudits(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"requirementId": r.PathValue("id"), "audits": list})
}
