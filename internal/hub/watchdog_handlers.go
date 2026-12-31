package hub

import (
	"net/http"
	"strings"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
)

// bossWatchdogActor is the Boss principal for the management HTTP endpoints.
func bossWatchdogActor() shared.Agent {
	return shared.Agent{ID: shared.BossMemberID, Role: shared.RoleBoss, Name: "Boss"}
}

// handleListWatchdogs serves GET /api/v1/watchdogs (optional ?targetAgentId=).
func (s *Server) handleListWatchdogs(w http.ResponseWriter, r *http.Request) {
	list, err := s.app.ListWatchdogsForActor(r.Context(), bossWatchdogActor(), strings.TrimSpace(r.URL.Query().Get("targetAgentId")))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"watchdogs": list})
}

type watchdogHTTPCreateBody struct {
	Name          string `json:"name"`
	TargetAgentID string `json:"targetAgentId"`
	Message       string `json:"message"`
	Trigger       string `json:"trigger"`
	Cron          string `json:"cron"`
	At            string `json:"at"`
	AfterSeconds  *int   `json:"afterSeconds"`
	ExpiresAt     string `json:"expiresAt"`
}

// handleCreateWatchdog serves POST /api/v1/watchdogs (body as watchdog_create).
func (s *Server) handleCreateWatchdog(w http.ResponseWriter, r *http.Request) {
	var body watchdogHTTPCreateBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "watchdog"
	}
	in := app.WatchdogCreateInput{
		Name:          name,
		TargetAgentID: body.TargetAgentID,
		Message:       body.Message,
		Trigger:       app.InferWatchdogTrigger(body.Trigger, body.Cron, body.At, body.AfterSeconds),
		Schedule:      body.Cron,
		At:            body.At,
		AfterSeconds:  body.AfterSeconds,
		ExpiresAt:     body.ExpiresAt,
	}
	res, err := s.app.CreateWatchdogForActor(r.Context(), bossWatchdogActor(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	out := map[string]any{"watchdog": res.Watchdog}
	if res.Watchdog.CallbackURL != "" {
		out["callbackUrl"] = res.Watchdog.CallbackURL
	}
	if res.Secret != "" {
		out["secret"] = res.Secret
	}
	writeOK(w, out)
}

type watchdogHTTPUpdateBody struct {
	Name         *string `json:"name"`
	Message      *string `json:"message"`
	Cron         *string `json:"cron"`
	At           *string `json:"at"`
	AfterSeconds *int    `json:"afterSeconds"`
	ExpiresAt    *string `json:"expiresAt"`
	Paused       *bool   `json:"paused"`
}

// handlePatchWatchdog serves PATCH /api/v1/watchdogs/{id} (body as watchdog_update).
func (s *Server) handlePatchWatchdog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body watchdogHTTPUpdateBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, err)
		return
	}
	current, found, err := s.app.Store().GetWatchdog(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	if !found {
		writeError(w, shared.NotFound("watchdog not found"))
		return
	}
	in := app.BuildWatchdogUpdateInput(current, id, body.Name, body.Message, body.Cron, body.At, body.ExpiresAt, body.AfterSeconds, body.Paused)
	after, err := s.app.UpdateWatchdogForActor(r.Context(), bossWatchdogActor(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"watchdog": after})
}

// handleDeleteWatchdog serves DELETE /api/v1/watchdogs/{id} (idempotent cancel).
func (s *Server) handleDeleteWatchdog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.app.CancelWatchdogForActor(r.Context(), bossWatchdogActor(), id); err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"watchdogId": id, "cancelled": true})
}
