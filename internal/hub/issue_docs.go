package hub

import (
	"net/http"
	"strings"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
)

// handleGetIssueDocs implements GET /api/v1/issues/{id}/docs: the issue's
// linked project-knowledge documents for the Boss viewer (deleted documents
// are flagged missing and their title withheld).
func (s *Server) handleGetIssueDocs(w http.ResponseWriter, r *http.Request) {
	issueID := r.PathValue("id")
	docs, err := s.app.ListIssueRelatedDocsForViewer(r.Context(), shared.BossMemberID, issueID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issueId": issueID, "docs": docs})
}

// handleAddIssueDoc implements POST /api/v1/issues/{id}/docs with body
// {path, title?, sortOrder?}: links an existing project-knowledge document.
func (s *Server) handleAddIssueDoc(w http.ResponseWriter, r *http.Request) {
	var in app.IssueDocAddInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	issueID := r.PathValue("id")
	doc, added, err := s.app.AddIssueRelatedDocBy(r.Context(), shared.BossMemberID, issueID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issueId": issueID, "doc": doc, "added": added})
}

// handleRemoveIssueDoc implements DELETE /api/v1/issues/{id}/docs?path=...
func (s *Server) handleRemoveIssueDoc(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, shared.BadArg("path is required"))
		return
	}
	issueID := r.PathValue("id")
	path, removed, err := s.app.RemoveIssueRelatedDocBy(r.Context(), shared.BossMemberID, issueID, relPath)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issueId": issueID, "path": path, "removed": removed})
}
