package hub

import (
	"net/http"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
)

// ----- M7 global meetings HTTP API (boss token; D3 §13.4) -----
//
// All five routes are boss-only (requireBoss in server.go): the boss token is
// the only HTTP credential, while the cos drives confirm/create/close
// through the MCP tools (meeting_confirm / meeting_create / meeting_close).
// The use cases live in app/meetings.go; these handlers only decode the
// request, call the app method and render the shared {ok,data}/{ok:false}
// envelope. There is no summarizer, no minutes gate and no new table.

// handleListMeetings implements GET /api/v1/meetings?status=&projectId=.
// Default statuses are requested|open|closed; cancelled meetings are only
// returned when status explicitly names cancelled (D3 §13.4).
func (s *Server) handleListMeetings(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	list, err := s.app.ListMeetings(r.Context(), query.Get("status"), query.Get("projectId"))
	if err != nil {
		writeError(w, err)
		return
	}
	if list == nil {
		list = []shared.Meeting{}
	}
	writeOK(w, map[string]any{"meetings": list})
}

// handleGetMeeting implements GET /api/v1/meetings/{id}. The boss may read any
// meeting; the detail carries participants (role/name), roomId, project /
// issue links, agenda, lifecycle times and the optional minutes fields.
func (s *Server) handleGetMeeting(w http.ResponseWriter, r *http.Request) {
	meeting, err := s.app.GetMeetingDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, meeting)
}

// handleCreateMeeting implements POST /api/v1/meetings (boss direct create =
// meeting_create): room + members + pre-meeting sites + everyone enters.
func (s *Server) handleCreateMeeting(w http.ResponseWriter, r *http.Request) {
	var in app.MeetingCreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	out, err := s.app.CreateMeetingDirect(r.Context(), shared.BossMemberID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, out)
}

// handleConfirmMeeting implements POST /api/v1/meetings/{id}/confirm:
// requested → open (idempotent replay returns the same roomId); any other
// state → 409 MEETING_STATE_CONFLICT.
func (s *Server) handleConfirmMeeting(w http.ResponseWriter, r *http.Request) {
	out, err := s.app.ConfirmMeeting(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, out)
}

// handleCloseMeeting implements POST /api/v1/meetings/{id}/close:
// requested → cancelled (card declined, no room/site change); open → closed
// (room read-only, Leader sites restored, recalled members stay, Boss has no
// site, CoS stays in CoS Chat). No minutes gate.
func (s *Server) handleCloseMeeting(w http.ResponseWriter, r *http.Request) {
	out, err := s.app.CloseMeeting(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, out)
}
