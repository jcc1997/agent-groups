package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"agent-groups/internal/domain/shared"
)

// H1 acceptance closure Boss HTTP API (all Boss-token only):
//
//	GET  /api/v1/acceptances?status=&requirementId=
//	GET  /api/v1/acceptances/{id}/audits
//	POST /api/v1/acceptances/{id}/approve       {note?}
//	POST /api/v1/acceptances/{id}/reject       {reason, clientRequestId?}
//	POST /api/v1/acceptances/{id}/supersede    {reason, supersededBy?}
//
// The direct approve endpoint resolves the acceptance (and its requirement,
// tasks, room if any) without needing an acceptance room or a leader/member
// row. The legacy room decision path (POST /api/v1/rooms/{id}/messages
// kind=decision) stays compatible for old callers; reject reuses that path
// when the room is still open.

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

// decodeOptionalJSON decodes an optional JSON body; an empty body leaves dst
// untouched (the approve endpoint's body is optional).
func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	defer func() { _ = r.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return shared.BadArg("read request body failed")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return shared.BadArg("invalid JSON body: " + err.Error())
	}
	return nil
}

func (s *Server) handleApproveAcceptance(w http.ResponseWriter, r *http.Request) {
	var in shared.AcceptanceApproveInput
	if err := decodeOptionalJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.BossApproveAcceptance(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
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
