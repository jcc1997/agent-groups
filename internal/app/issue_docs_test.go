package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

type issueDocsEnv struct {
	env     *appEnv
	cos     string
	leaderA string
	leaderB string
	niuma   string
	project string
	issueA  string // owned by leaderA
	issueB  string // owned by leaderB
}

func newIssueDocsEnv(t *testing.T) *issueDocsEnv {
	t.Helper()
	env := newAppEnv(t)
	ctx := context.Background()
	cosID, _ := env.seedCoS()
	leaderA, _, _ := env.createLeader("Leader A")
	leaderB, _, _ := env.createLeader("Leader B")
	niuma, _, _ := env.spawnWorker(leaderA, map[string]any{"name": "Worker A"})
	if err := env.store.UpdateAgentStatus(ctx, niuma, shared.AgentIdle, "sess-docs", nowString()); err != nil {
		t.Fatalf("make worker runnable: %v", err)
	}
	out, toolErr := env.createProjectAsBoss(t, map[string]any{"name": "Docs Project"})
	if toolErr != nil {
		t.Fatalf("create project: %v", toolErr)
	}
	projectID := out.(map[string]any)["id"].(string)
	issueOut, toolErr := env.issueCreateLegacy(leaderA, map[string]any{"projectId": projectID, "title": "Issue A"})
	if toolErr != nil {
		t.Fatalf("create issue A: %v", toolErr)
	}
	issueA := issueOut.(map[string]any)["id"].(string)
	issueOut, toolErr = env.issueCreateLegacy(leaderB, map[string]any{"projectId": projectID, "title": "Issue B"})
	if toolErr != nil {
		t.Fatalf("create issue B: %v", toolErr)
	}
	issueB := issueOut.(map[string]any)["id"].(string)
	// Project knowledge documents used as related-doc targets.
	for _, doc := range []struct{ path, body string }{
		{"docs/design.md", "# Design\n\nbody"},
		{"docs/notes.md", "# Notes"},
	} {
		if _, err := env.app.knowledge.WriteKnowledge(ctx, projectID, doc.path, doc.body); err != nil {
			t.Fatalf("write knowledge %s: %v", doc.path, err)
		}
	}
	return &issueDocsEnv{env: env, cos: cosID, leaderA: leaderA, leaderB: leaderB, niuma: niuma, project: projectID, issueA: issueA, issueB: issueB}
}

func issueDocsOut(t *testing.T, out any) map[string]any {
	t.Helper()
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("tool output is not an object: %#v", out)
	}
	return m
}

func issueDocsListPaths(t *testing.T, out any) []string {
	t.Helper()
	m := issueDocsOut(t, out)
	docs, ok := m["docs"].([]any)
	if !ok {
		t.Fatalf("issue_docs_list docs is not an array: %#v", m["docs"])
	}
	paths := make([]string, 0, len(docs))
	for _, raw := range docs {
		doc, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("doc entry is not an object: %#v", raw)
		}
		paths = append(paths, doc["path"].(string))
	}
	return paths
}

// TestIssueDocsAddListRemoveAndAudit covers the happy path: CoS and the owning
// Leader add related docs, any role can list them in sort order, duplicate
// adds are idempotent, remove is idempotent, and add/remove write audits.
func TestIssueDocsAddListRemoveAndAudit(t *testing.T) {
	f := newIssueDocsEnv(t)
	env := f.env

	// CoS links a doc on any issue (title + sort order supplied).
	out, serr := env.callToolFull(f.cos, "issue_docs_add", map[string]any{
		"issueId": f.issueA, "path": "docs/design.md", "title": "Design Spec", "sortOrder": 2,
	})
	if serr != nil {
		t.Fatalf("cos issue_docs_add: %v", serr)
	}
	added := issueDocsOut(t, out)
	if added["added"] != true {
		t.Fatalf("cos add added = %v, want true", added["added"])
	}
	doc := added["doc"].(map[string]any)
	if doc["path"] != "docs/design.md" || doc["title"] != "Design Spec" || doc["addedBy"] != f.cos ||
		doc["available"] != true || doc["addedAt"] == "" {
		t.Fatalf("cos added doc = %#v", doc)
	}

	// The owning Leader adds another doc (default title = file name, sort 0).
	out, serr = env.callToolFull(f.leaderA, "issue_docs_add", map[string]any{
		"issueId": f.issueA, "path": "./docs//notes.md",
	})
	if serr != nil {
		t.Fatalf("leader issue_docs_add: %v", serr)
	}
	added = issueDocsOut(t, out)
	doc = added["doc"].(map[string]any)
	if added["added"] != true || doc["path"] != "docs/notes.md" || doc["title"] != "notes" || doc["addedBy"] != f.leaderA {
		t.Fatalf("leader added doc (canonical path/title) = %#v", added)
	}

	// Duplicate add (same issue+path) is idempotent: added=false, stored row kept.
	out, serr = env.callToolFull(f.leaderA, "issue_docs_add", map[string]any{
		"issueId": f.issueA, "path": "docs/design.md", "title": "Changed",
	})
	if serr != nil {
		t.Fatalf("duplicate issue_docs_add: %v", serr)
	}
	dup := issueDocsOut(t, out)
	if dup["added"] != false || dup["doc"].(map[string]any)["title"] != "Design Spec" {
		t.Fatalf("duplicate add = %#v, want added=false and original title", dup)
	}

	// Any role can list: ordered by sort_order (notes 0 before design 2).
	for _, actor := range []string{f.cos, f.leaderA, f.leaderB, f.niuma} {
		listOut, serr := env.callToolFull(actor, "issue_docs_list", map[string]any{"issueId": f.issueA})
		if serr != nil {
			t.Fatalf("issue_docs_list as %s: %v", actor, serr)
		}
		paths := issueDocsListPaths(t, listOut)
		if len(paths) != 2 || paths[0] != "docs/notes.md" || paths[1] != "docs/design.md" {
			t.Fatalf("issue_docs_list as %s = %v, want [notes, design]", actor, paths)
		}
	}

	// Remove (by owning Leader) is idempotent.
	out, serr = env.callToolFull(f.leaderA, "issue_docs_remove", map[string]any{"issueId": f.issueA, "path": "docs/notes.md"})
	if serr != nil {
		t.Fatalf("issue_docs_remove: %v", serr)
	}
	if removed := issueDocsOut(t, out); removed["removed"] != true || removed["path"] != "docs/notes.md" {
		t.Fatalf("remove = %#v, want removed=true", removed)
	}
	out, serr = env.callToolFull(f.leaderA, "issue_docs_remove", map[string]any{"issueId": f.issueA, "path": "docs/notes.md"})
	if serr != nil {
		t.Fatalf("second issue_docs_remove: %v", serr)
	}
	if removed := issueDocsOut(t, out); removed["removed"] != false {
		t.Fatalf("second remove = %#v, want removed=false", removed)
	}
	listOut, serr := env.callToolFull(f.niuma, "issue_docs_list", map[string]any{"issueId": f.issueA})
	if serr != nil {
		t.Fatalf("list after remove: %v", serr)
	}
	if paths := issueDocsListPaths(t, listOut); len(paths) != 1 || paths[0] != "docs/design.md" {
		t.Fatalf("list after remove = %v, want [docs/design.md]", paths)
	}

	// Audits: two successful adds (duplicate add is a no-op) + one remove.
	adds := truthAuditDetails(t, env, "issue.doc.add", f.issueA)
	if len(adds) != 2 {
		t.Fatalf("issue.doc.add audits = %d, want 2: %+v", len(adds), adds)
	}
	if adds[0]["_actor"] != f.cos || adds[0]["path"] != "docs/design.md" ||
		adds[1]["_actor"] != f.leaderA || adds[1]["path"] != "docs/notes.md" {
		t.Fatalf("issue.doc.add audit details = %+v", adds)
	}
	removes := truthAuditDetails(t, env, "issue.doc.remove", f.issueA)
	if len(removes) != 1 || removes[0]["_actor"] != f.leaderA || removes[0]["path"] != "docs/notes.md" {
		t.Fatalf("issue.doc.remove audits = %+v", removes)
	}
}

// TestIssueDocsPermissionMatrix covers write permissions: CoS any issue,
// Leader only own issues, Niuma read-only.
func TestIssueDocsPermissionMatrix(t *testing.T) {
	f := newIssueDocsEnv(t)
	env := f.env

	cases := []struct {
		name   string
		actor  string
		issue  string
		path   string
		wantOK bool
	}{
		{"cos on other leader issue", f.cos, f.issueB, "docs/design.md", true},
		{"leaderA on own issue", f.leaderA, f.issueA, "docs/design.md", true},
		{"leaderB on own issue", f.leaderB, f.issueB, "docs/notes.md", true},
		{"leaderA on leaderB issue", f.leaderA, f.issueB, "docs/notes.md", false},
		{"leaderB on leaderA issue", f.leaderB, f.issueA, "docs/notes.md", false},
		{"niuma add", f.niuma, f.issueA, "docs/notes.md", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, serr := env.callToolFull(tc.actor, "issue_docs_add", map[string]any{"issueId": tc.issue, "path": tc.path})
			if tc.wantOK && serr != nil {
				t.Fatalf("issue_docs_add = %v, want ok", serr)
			}
			if !tc.wantOK {
				if serr == nil || serr.Code != shared.CodeForbidden {
					t.Fatalf("issue_docs_add error = %v, want FORBIDDEN", serr)
				}
			}
		})
	}
	// Niuma cannot remove either; Leader cannot remove on someone else's issue.
	for _, tc := range []struct {
		name  string
		actor string
		issue string
	}{
		{"niuma remove", f.niuma, f.issueA},
		{"leaderA remove on leaderB issue", f.leaderA, f.issueB},
	} {
		_, serr := env.callToolFull(tc.actor, "issue_docs_remove", map[string]any{"issueId": tc.issue, "path": "docs/design.md"})
		if serr == nil || serr.Code != shared.CodeForbidden {
			t.Fatalf("%s error = %v, want FORBIDDEN", tc.name, serr)
		}
	}
	// Forbidden attempts wrote no audits: issueB only has the CoS and leaderB adds.
	addsB := truthAuditDetails(t, env, "issue.doc.add", f.issueB)
	if len(addsB) != 2 {
		t.Fatalf("issueB add audits = %+v, want 2 (cos + leaderB)", addsB)
	}
	for _, a := range addsB {
		if a["_actor"] != f.cos && a["_actor"] != f.leaderB {
			t.Fatalf("issueB add audit by unexpected actor: %+v", a)
		}
	}
	if removes := truthAuditDetails(t, env, "issue.doc.remove", f.issueA); len(removes) != 0 {
		t.Fatalf("forbidden remove wrote audits: %+v", removes)
	}
	// Niuma can still read the list.
	out, serr := env.callToolFull(f.niuma, "issue_docs_list", map[string]any{"issueId": f.issueA})
	if serr != nil || len(issueDocsListPaths(t, out)) != 1 {
		t.Fatalf("niuma list = %v err=%v", out, serr)
	}
}

// TestIssueDocsPathValidation covers KB existence + external URL / traversal
// rejection.
func TestIssueDocsPathValidation(t *testing.T) {
	f := newIssueDocsEnv(t)
	env := f.env

	bad := []struct {
		name string
		path string
	}{
		{"missing doc", "docs/nope.md"},
		{"external https URL", "https://example.com/design.md"},
		{"external file URL", "file:///etc/passwd"},
		{"javascript scheme", "javascript:alert(1)"},
		{"dotdot traversal", "../secret.md"},
		{"nested traversal", "docs/../../secret.md"},
		{"absolute path", "/etc/passwd"},
		{"directory path", "docs"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, serr := env.callToolFull(f.leaderA, "issue_docs_add", map[string]any{"issueId": f.issueA, "path": tc.path})
			if serr == nil {
				t.Fatalf("issue_docs_add(%q) succeeded, want rejection", tc.path)
			}
			switch tc.name {
			case "dotdot traversal", "nested traversal", "absolute path":
				if serr.Code != shared.CodeKnowledgePathInvalid && serr.Code != shared.CodeBadArg {
					t.Fatalf("path %q error = %s, want KNOWLEDGE_PATH_INVALID/BAD_ARG", tc.path, serr.Code)
				}
			default:
				if serr.Code != shared.CodeBadArg {
					t.Fatalf("path %q error = %s %q, want BAD_ARG", tc.path, serr.Code, serr.Message)
				}
			}
		})
	}
	out, serr := env.callToolFull(f.leaderA, "issue_docs_list", map[string]any{"issueId": f.issueA})
	if serr != nil {
		t.Fatalf("list after rejected adds: %v", serr)
	}
	if paths := issueDocsListPaths(t, out); len(paths) != 0 {
		t.Fatalf("rejected adds left docs behind: %v", paths)
	}
	// A doc that exists only in another project is not linkable either.
	otherProj, toolErr := env.createProjectAsBoss(t, map[string]any{"name": "Other Project"})
	if toolErr != nil {
		t.Fatalf("create other project: %v", toolErr)
	}
	otherID := otherProj.(map[string]any)["id"].(string)
	if _, err := env.app.knowledge.WriteKnowledge(context.Background(), otherID, "docs/only-other.md", "# other"); err != nil {
		t.Fatalf("write other project doc: %v", err)
	}
	_, serr = env.callToolFull(f.leaderA, "issue_docs_add", map[string]any{"issueId": f.issueA, "path": "docs/only-other.md"})
	if serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("doc from another project error = %v, want BAD_ARG", serr)
	}
}

// TestIssueDocsMissingDocHidesTitle covers the read filter: a linked doc whose
// knowledge file was deleted is reported as a stale path-only entry (missing)
// without leaking its stored title; a tampered/unreadable path is hidden.
func TestIssueDocsMissingDocHidesTitle(t *testing.T) {
	f := newIssueDocsEnv(t)
	env := f.env

	if _, serr := env.callToolFull(f.leaderA, "issue_docs_add", map[string]any{
		"issueId": f.issueA, "path": "docs/design.md", "title": "Design Spec",
	}); serr != nil {
		t.Fatalf("issue_docs_add: %v", serr)
	}
	// Delete the underlying knowledge document.
	abs := filepath.Join(env.dir, "projects", f.project, "knowledge", "docs", "design.md")
	if err := os.Remove(abs); err != nil {
		t.Fatalf("remove knowledge doc: %v", err)
	}
	for _, actor := range []string{f.cos, f.leaderA, f.niuma} {
		out, serr := env.callToolFull(actor, "issue_docs_list", map[string]any{"issueId": f.issueA})
		if serr != nil {
			t.Fatalf("list as %s after delete: %v", actor, serr)
		}
		m := issueDocsOut(t, out)
		docs := m["docs"].([]any)
		if len(docs) != 1 {
			t.Fatalf("list as %s = %#v, want 1 stale entry", actor, docs)
		}
		doc := docs[0].(map[string]any)
		if doc["path"] != "docs/design.md" || doc["available"] != false || doc["missing"] != true {
			t.Fatalf("stale entry as %s = %#v, want missing/available=false", actor, doc)
		}
		if title, has := doc["title"]; has && title != "" {
			t.Fatalf("stale entry as %s leaked title: %#v", actor, title)
		}
	}
	// Forged/tampered stored path (escape attempt) is hidden entirely.
	if _, err := env.db.Exec(`INSERT INTO issue_related_docs (issue_id, path, title, added_by, added_at, sort_order)
		VALUES (?, ?, ?, ?, ?, 0)`, f.issueA, "../../etc/passwd", "LEAK", f.cos, nowString()); err != nil {
		t.Fatalf("insert forged related doc: %v", err)
	}
	out, serr := env.callToolFull(f.leaderA, "issue_docs_list", map[string]any{"issueId": f.issueA})
	if serr != nil {
		t.Fatalf("list after forged row: %v", serr)
	}
	for _, raw := range issueDocsOut(t, out)["docs"].([]any) {
		doc := raw.(map[string]any)
		if strings.Contains(doc["path"].(string), "etc/passwd") {
			t.Fatalf("forged related doc leaked into list: %#v", doc)
		}
		if title, _ := doc["title"].(string); title == "LEAK" {
			t.Fatalf("forged related doc title leaked: %#v", doc)
		}
	}
	// Removing the stale entry still works, and the read matrix itself is
	// unchanged (project knowledge is readable by every role; boss root is
	// Leader/CoS only).
	if _, serr := env.callToolFull(f.leaderA, "issue_docs_remove", map[string]any{"issueId": f.issueA, "path": "docs/design.md"}); serr != nil {
		t.Fatalf("remove stale entry: %v", serr)
	}
	if err := knowledgeRootAllowed(shared.Agent{ID: "n", Role: shared.RoleNiuma}, "project", false); err != nil {
		t.Fatalf("project knowledge read should be allowed for niuma: %v", err)
	}
	if err := knowledgeRootAllowed(shared.Agent{ID: "n", Role: shared.RoleNiuma}, "boss", false); err == nil {
		t.Fatalf("boss knowledge read should be denied for niuma")
	}
}
