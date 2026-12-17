package hub

import (
	"net/http"
	"strings"

	"agent-groups/internal/app"
)

// M9 persona template CRUD + prompt preview (boss-only routes).

func parseIncludeDisabled(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func (s *Server) handleListPersonaTemplates(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rows, err := s.app.ListPersonaTemplates(r.Context(), q.Get("role"), parseIncludeDisabled(q.Get("includeDisabled")))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"templates": rows})
}

func (s *Server) handleCreatePersonaTemplate(w http.ResponseWriter, r *http.Request) {
	var in app.PersonaTemplateCreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	t, err := s.app.CreatePersonaTemplateBy(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"template": t})
}

func (s *Server) handlePatchPersonaTemplate(w http.ResponseWriter, r *http.Request) {
	var in app.PersonaTemplatePatchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	t, err := s.app.UpdatePersonaTemplateBy(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"template": t})
}

func (s *Server) handleDeletePersonaTemplate(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeletePersonaTemplateBy(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

func (s *Server) handleGetAgentPromptPreview(w http.ResponseWriter, r *http.Request) {
	preview, err := s.app.PromptPreview(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, preview)
}
