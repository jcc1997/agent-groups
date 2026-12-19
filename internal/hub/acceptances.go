package hub

import (
	"net/http"

	"agent-groups/internal/domain/shared"
)

// H1 acceptance closure Boss HTTP API (all Boss-token only):
//
//	GET  /api/v1/acceptances?status=&requirementId=
//	GET  /api/v1/acceptances/{id}/audits
//	POST /api/v1/acceptances/{id}/reject       {reason, clientRequestId?}
//	POST /api/v1/acceptances/{id}/supersede    {reason, supersededBy?}
//
// Existing approve/reject on the acceptance card
// (POST /api/v1/rooms/{id}/messages kind=decision) stays in place; the new
// reject endpoint reuses that decision path for an open room.

func (s *Server) handleListAcceptances(w http.ResponseWriter, r *http.Request) {
	list, err := s.app.BossAcceptanceList(r.Context(), r.URL.Query().Get("status"), r.URL.Query().Get("requirementId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, list)
}

func (s *Server) handleAcceptanceAudits(w http.ResponseWriter, r *http.Request) {
	limit := int(queryInt64(r, "limit", 20))
	list, err := s.app.BossAcceptanceAudits(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, list)
}

func (s *Server) handleRejectAcceptance(w http.ResponseWriter, r *http.Request) {
	var in shared.AcceptanceRejectInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.BossRejectAcceptance(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}

func (s *Server) handleSupersedeAcceptance(w http.ResponseWriter, r *http.Request) {
	var in shared.AcceptanceSupersedeInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.BossSupersedeAcceptance(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}
