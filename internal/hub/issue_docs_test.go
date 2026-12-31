package hub

import (
	"net/http"
	"net/url"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestIssueDocsHTTPEndpoints covers the Boss HTTP contract for issue related
// docs: GET/POST/DELETE /api/v1/issues/{id}/docs and relatedDocs on
// GET /api/v1/issues/{id}.
func TestIssueDocsHTTPEndpoints(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, _ := env.createLeader("Issue Docs Leader", "dsh", "")

	projData, errPayload := env.createProjectAsBoss(map[string]any{"name": "Issue Docs Project"})
	if errPayload != nil {
		t.Fatalf("project_create: %v", errPayload)
	}
	projectID := projData.(map[string]any)["id"].(string)
	// Seed a project knowledge document (the related-doc target).
	status, body := env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/knowledge/file", env.boss, map[string]any{
		"path": "docs/design.md", "content": "# Design\n\nbody",
	})
	if status != http.StatusOK {
		t.Fatalf("PUT knowledge file = %d %v", status, body)
	}
	status, body = env.do(http.MethodPost, "/api/v1/projects/"+projectID+"/issues", env.boss, map[string]any{"title": "Docs Issue"})
	if status != http.StatusOK {
		t.Fatalf("POST issue = %d %v", status, body)
	}
	issueID := body["data"].(map[string]any)["issue"].(map[string]any)["id"].(string)

	// Auth: Boss token required.
	if status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID+"/docs", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET docs without token = %d %v, want 401", status, body)
	}
	if status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID+"/docs", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("GET docs with agent token = %d %v, want 403", status, body)
	}

	// Empty initially, and the issue detail carries a non-nil empty relatedDocs.
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID+"/docs", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET docs = %d %v", status, body)
	}
	if docs, ok := body["data"].(map[string]any)["docs"].([]any); !ok || len(docs) != 0 {
		t.Fatalf("initial docs = %#v, want []", body["data"].(map[string]any)["docs"])
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue detail = %d %v", status, body)
	}
	if docs, ok := body["data"].(map[string]any)["relatedDocs"].([]any); !ok || len(docs) != 0 {
		t.Fatalf("issue detail relatedDocs = %#v, want []", body["data"].(map[string]any)["relatedDocs"])
	}

	// Add a doc.
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+issueID+"/docs", env.boss, map[string]any{
		"path": "docs/design.md", "title": "Design Spec", "sortOrder": 1,
	})
	if status != http.StatusOK {
		t.Fatalf("POST docs = %d %v", status, body)
	}
	addData := body["data"].(map[string]any)
	if addData["added"] != true {
		t.Fatalf("POST docs added = %v, want true", addData["added"])
	}
	doc := addData["doc"].(map[string]any)
	if doc["path"] != "docs/design.md" || doc["title"] != "Design Spec" || doc["available"] != true || doc["addedBy"] != shared.BossMemberID {
		t.Fatalf("POST docs doc = %#v", doc)
	}

	// Duplicate add is idempotent.
	status, body = env.do(http.MethodPost, "/api/v1/issues/"+issueID+"/docs", env.boss, map[string]any{"path": "docs/design.md"})
	if status != http.StatusOK || body["data"].(map[string]any)["added"] != false {
		t.Fatalf("duplicate POST docs = %d %v, want added=false", status, body)
	}

	// List + issue detail reflect the link.
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID+"/docs", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET docs after add = %d %v", status, body)
	}
	if docs := body["data"].(map[string]any)["docs"].([]any); len(docs) != 1 || docs[0].(map[string]any)["path"] != "docs/design.md" {
		t.Fatalf("docs after add = %#v", body["data"].(map[string]any)["docs"])
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET issue detail after add = %d %v", status, body)
	}
	if docs := body["data"].(map[string]any)["relatedDocs"].([]any); len(docs) != 1 || docs[0].(map[string]any)["title"] != "Design Spec" {
		t.Fatalf("issue detail relatedDocs after add = %#v", body["data"].(map[string]any)["relatedDocs"])
	}

	// Validation errors: missing doc, external URL, unknown issue, missing path on DELETE.
	for _, tc := range []struct {
		name string
		path string
	}{
		{"missing doc", "docs/nope.md"},
		{"external URL", "https://example.com/design.md"},
		{"traversal", "../secret.md"},
	} {
		status, body := env.do(http.MethodPost, "/api/v1/issues/"+issueID+"/docs", env.boss, map[string]any{"path": tc.path})
		if status == http.StatusOK {
			t.Fatalf("POST docs %q succeeded: %v", tc.path, body)
		}
	}
	if status, body = env.do(http.MethodPost, "/api/v1/issues/iss_missing/docs", env.boss, map[string]any{"path": "docs/design.md"}); status != http.StatusNotFound {
		t.Fatalf("POST docs unknown issue = %d %v, want 404", status, body)
	}
	if status, body = env.do(http.MethodDelete, "/api/v1/issues/"+issueID+"/docs", env.boss, nil); status != http.StatusBadRequest {
		t.Fatalf("DELETE docs without path = %d %v, want 400", status, body)
	}

	// Delete (idempotent) via ?path=.
	status, body = env.do(http.MethodDelete, "/api/v1/issues/"+issueID+"/docs?path="+url.QueryEscape("docs/design.md"), env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["removed"] != true {
		t.Fatalf("DELETE docs = %d %v, want removed=true", status, body)
	}
	status, body = env.do(http.MethodDelete, "/api/v1/issues/"+issueID+"/docs?path="+url.QueryEscape("docs/design.md"), env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["removed"] != false {
		t.Fatalf("second DELETE docs = %d %v, want removed=false", status, body)
	}
	status, body = env.do(http.MethodGet, "/api/v1/issues/"+issueID+"/docs", env.boss, nil)
	if status != http.StatusOK || len(body["data"].(map[string]any)["docs"].([]any)) != 0 {
		t.Fatalf("docs after delete = %d %v, want empty", status, body)
	}
}
