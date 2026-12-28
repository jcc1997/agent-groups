package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- M7 (B2): agent lifecycle admin (restart / reset-session / delete) -----
//
// All three endpoints are boss-token only and work for the cos as well as
// ordinary agents (DELETE refuses the cos with COS_UNDELETABLE).

func (s *Server) handleRestartAgent(w http.ResponseWriter, r *http.Request) {
	when, derr := decodeRestartWhen(r)
	if derr != nil {
		writeError(w, derr)
		return
	}
	var (
		detail shared.AgentDetail
		err    error
	)
	if when == "idle" {
		detail, err = s.app.RestartAgentWhenIdle(r.Context(), shared.BossMemberID, r.PathValue("id"))
	} else {
		detail, err = s.app.RestartAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

// decodeRestartWhen parses the optional JSON body of POST
// /api/v1/agents/{id}/restart. An absent/empty body or {"when":"now"} keeps the
// original immediate restart; {"when":"idle"} selects the deferred
// "restart when idle" (queued while active, immediate when already idle).
func decodeRestartWhen(r *http.Request) (string, error) {
	if r.Body == nil {
		return "now", nil
	}
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return "", shared.BadArg("read request body failed")
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "now", nil
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", shared.BadArg("invalid JSON body: " + err.Error())
	}
	rawWhen, ok := body["when"]
	if !ok || string(rawWhen) == "null" {
		return "now", nil
	}
	var when string
	if err := json.Unmarshal(rawWhen, &when); err != nil {
		return "", shared.BadArg(`when must be "now" or "idle"`)
	}
	switch strings.TrimSpace(when) {
	case "", "now":
		return "now", nil
	case "idle":
		return "idle", nil
	default:
		return "", shared.BadArg(`when must be "now" or "idle"`)
	}
}

func (s *Server) handleRetryAgent(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.RetryAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleAgentErrorEvents(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100)
	events, err := s.app.ListAgentErrorEvents(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"events": events})
}

func (s *Server) handleResetAgentSession(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.ResetAgentSession(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.app.DeleteAgent(r.Context(), shared.BossMemberID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"deleted": true, "agent": agent})
}
