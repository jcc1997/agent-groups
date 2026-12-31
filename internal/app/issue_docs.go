package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
)

// ----- issue related docs (#73) -----

// IssueDocAddInput is the POST /api/v1/issues/{id}/docs body.
type IssueDocAddInput struct {
	Path      string `json:"path"`
	Title     string `json:"title,omitempty"`
	SortOrder int    `json:"sortOrder,omitempty"`
}

// authorizeIssueDocWrite enforces the related-doc write matrix: the CoS may
// manage any issue, a Leader only issues they own, the Boss (HTTP) may manage
// any issue, and everyone else is denied (Niuma is read-only for related docs).
func authorizeIssueDocWrite(actor shared.Agent, issue shared.Issue, action string) *shared.Error {
	switch actor.Role {
	case shared.RoleCoS, shared.RoleBoss:
		return nil
	case shared.RoleLeader:
		if strings.TrimSpace(issue.OwnerAgentID) == actor.ID {
			return nil
		}
		return shared.Forbidden("leaders can only manage related docs on issues they own").
			WithHint("related docs for other leaders' issues can only be changed by the CoS")
	default:
		return shared.Forbidden("only the cos or the responsible leader can " + action + " issue related docs")
	}
}

// isExternalDocURL reports whether raw looks like an external URL/scheme
// rather than a project-knowledge relative path.
func isExternalDocURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(low, "://") {
		return true
	}
	for _, prefix := range []string{"http:", "https:", "ftp:", "file:", "mailto:", "data:", "javascript:"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

// normalizeIssueDocPath validates and canonicalizes one related-doc path. Only
// relative project-knowledge paths are accepted: external URLs, absolute
// paths, backslashes and '..' escapes are rejected.
func normalizeIssueDocPath(raw string) (string, *shared.Error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", shared.BadArg("path is required")
	}
	if isExternalDocURL(raw) {
		return "", shared.BadArg("path must be a project knowledge relative path, not an external URL: " + raw).
			WithHint("only existing project knowledge documents can be linked; list them with kb_list or knowledge_list (root=project)")
	}
	return canonicalKnowledgeRelPath(raw)
}

// defaultIssueDocTitle derives a display title from a knowledge path (base
// name without its extension) when the caller did not supply one.
func defaultIssueDocTitle(rel string) string {
	base := path.Base(rel)
	return strings.TrimSuffix(base, path.Ext(base))
}

// issueDocTitleMaxRunes bounds the optional caller-supplied display title.
const issueDocTitleMaxRunes = 300

// requireIssueDocReadable validates that the caller may read and that the
// document actually exists in the project knowledge root (the same read path
// as kb_read). Missing documents are BAD_ARG.
func (a *App) requireIssueDocReadable(ctx context.Context, actor shared.Agent, projectID, rel string) *shared.Error {
	if perr := knowledgeRootAllowed(actor, "project", false); perr != nil {
		return perr
	}
	if _, rerr := a.docsStore().Read(ctx, files.DocRoot{Kind: "project", ProjectID: projectID}, rel); rerr != nil {
		switch {
		case errors.Is(rerr, os.ErrNotExist):
			return shared.BadArg("knowledge document not found in project: " + rel).
				WithHint("related docs must point at an existing project knowledge document; list them with kb_list or knowledge_list (root=project)")
		case errors.Is(rerr, os.ErrPermission):
			return shared.Forbidden("knowledge document is not readable: " + rel)
		case errors.Is(rerr, files.ErrIsDir):
			return shared.BadArg("knowledge path is a directory, not a document: " + rel)
		}
		if e, ok := shared.AsError(rerr); ok {
			return e
		}
		return knowledgePathError(rerr, rel)
	}
	return nil
}

// issueRelatedDocView decides what a viewer may see for one stored related doc:
//
//   - viewer lacks project-knowledge read permission, or the stored path is
//     invalid/escapes the project root                -> visible=false (the
//     entry is dropped; its title is never leaked)
//   - referenced document was deleted                  -> visible=true, exists=false
//     (stale entry; caller withholds the title and marks missing)
//   - readable document                                -> visible=true, exists=true
func (a *App) issueRelatedDocView(ctx context.Context, actor shared.Agent, projectID string, doc shared.IssueRelatedDoc) (visible, exists bool, err error) {
	if perr := knowledgeRootAllowed(actor, "project", false); perr != nil {
		return false, false, nil
	}
	rel, perr := canonicalKnowledgeRelPath(doc.Path)
	if perr != nil {
		return false, false, nil
	}
	if _, rerr := a.docsStore().Read(ctx, files.DocRoot{Kind: "project", ProjectID: projectID}, rel); rerr != nil {
		switch {
		case errors.Is(rerr, os.ErrPermission):
			// Unreadable for this process: hide the entry instead of leaking.
			return false, false, nil
		case errors.Is(rerr, os.ErrNotExist), errors.Is(rerr, files.ErrIsDir),
			errors.Is(rerr, files.ErrPathInvalid), errors.Is(rerr, files.ErrPathEscape):
			return true, false, nil
		default:
			return false, false, rerr
		}
	}
	return true, true, nil
}

// projectIssueRelatedDoc fills the read-only available/missing projections. A
// missing document withholds its stored title (path-only stale entry) so an
// unreadable/deleted document's title is never echoed.
func projectIssueRelatedDoc(doc shared.IssueRelatedDoc, exists bool) shared.IssueRelatedDoc {
	if !exists {
		doc.Title = ""
		doc.Available = false
		doc.Missing = true
		return doc
	}
	doc.Available = true
	doc.Missing = false
	if strings.TrimSpace(doc.Title) == "" {
		doc.Title = defaultIssueDocTitle(doc.Path)
	}
	return doc
}

// ListIssueRelatedDocsForViewer returns an issue's related documents filtered
// and projected for the actor (agent ID, or shared.BossMemberID for the Boss
// HTTP API). Entries the viewer cannot read are dropped (title never leaked);
// deleted documents are returned as path-only stale entries (missing=true).
func (a *App) ListIssueRelatedDocsForViewer(ctx context.Context, actorID, issueID string) ([]shared.IssueRelatedDoc, error) {
	issueID = strings.TrimSpace(issueID)
	if issueID == "" {
		return nil, shared.BadArg("issueId is required")
	}
	actor, aerr := loadIssueActor(ctx, a.store, actorID)
	if aerr != nil {
		return nil, aerr
	}
	issue, found, err := a.store.GetIssue(ctx, issueID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("issue not found")
	}
	stored, lerr := a.store.ListIssueRelatedDocs(ctx, issueID)
	if lerr != nil {
		return nil, internal(lerr)
	}
	out := make([]shared.IssueRelatedDoc, 0, len(stored))
	for _, doc := range stored {
		visible, exists, verr := a.issueRelatedDocView(ctx, actor, issue.ProjectID, doc)
		if verr != nil {
			return nil, internal(verr)
		}
		if !visible {
			continue
		}
		out = append(out, projectIssueRelatedDoc(doc, exists))
	}
	return out, nil
}

// AddIssueRelatedDocBy links one existing project-knowledge document to an
// issue on behalf of actorID. Re-adding the same (issueId, path) is idempotent
// (added=false, existing row returned unchanged, no audit). Successful inserts
// write audit issue.doc.add.
func (a *App) AddIssueRelatedDocBy(ctx context.Context, actorID, issueID string, in IssueDocAddInput) (shared.IssueRelatedDoc, bool, error) {
	issueID = strings.TrimSpace(issueID)
	if issueID == "" {
		return shared.IssueRelatedDoc{}, false, shared.BadArg("issueId is required")
	}
	var (
		issue    shared.Issue
		doc      shared.IssueRelatedDoc
		inserted bool
	)
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		actor, aerr := loadIssueActor(ctx, q, actorID)
		if aerr != nil {
			return aerr
		}
		loaded, found, gerr := q.GetIssue(ctx, issueID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("issue not found")
		}
		issue = loaded
		if perr := authorizeIssueDocWrite(actor, issue, "issue_docs_add"); perr != nil {
			return perr
		}
		rel, perr := normalizeIssueDocPath(in.Path)
		if perr != nil {
			return perr
		}
		if perr := a.requireIssueDocReadable(ctx, actor, issue.ProjectID, rel); perr != nil {
			return perr
		}
		title := strings.TrimSpace(in.Title)
		if len([]rune(title)) > issueDocTitleMaxRunes {
			return shared.BadArg("title is too long (max 300)")
		}
		if title == "" {
			title = defaultIssueDocTitle(rel)
		}
		candidate := shared.IssueRelatedDoc{
			IssueID: issue.ID, Path: rel, Title: title,
			AddedBy: actor.ID, AddedAt: nowString(), SortOrder: in.SortOrder,
		}
		ok, ierr := q.AddIssueRelatedDoc(ctx, candidate)
		if ierr != nil {
			return ierr
		}
		inserted = ok
		if !ok {
			// Idempotent re-add: return the existing row untouched (no audit).
			existing, lerr := q.ListIssueRelatedDocs(ctx, issue.ID)
			if lerr != nil {
				return lerr
			}
			for _, d := range existing {
				if d.Path == rel {
					doc = d
					break
				}
			}
			return nil
		}
		doc = candidate
		auditDetail := map[string]any{
			"issueId": issue.ID, "path": rel, "title": title, "sortOrder": in.SortOrder,
		}
		return a.auditWith(ctx, q, actor.ID, "issue.doc.add", issue.ID, "", "", auditDetail)
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.IssueRelatedDoc{}, false, e
		}
		return shared.IssueRelatedDoc{}, false, internal(err)
	}
	// Project the returned doc for the writing actor (existence is re-checked).
	viewer, verr := loadIssueActor(ctx, a.store, actorID)
	if verr != nil {
		return shared.IssueRelatedDoc{}, false, verr
	}
	_, exists, eerr := a.issueRelatedDocView(ctx, viewer, issue.ProjectID, doc)
	if eerr != nil {
		return shared.IssueRelatedDoc{}, false, internal(eerr)
	}
	return projectIssueRelatedDoc(doc, exists), inserted, nil
}

// RemoveIssueRelatedDocBy unlinks one (issueId, path) on behalf of actorID.
// Removing a missing link is idempotent (removed=false, no audit); successful
// removals write audit issue.doc.remove. It returns the canonical path.
func (a *App) RemoveIssueRelatedDocBy(ctx context.Context, actorID, issueID, rawPath string) (string, bool, error) {
	issueID = strings.TrimSpace(issueID)
	if issueID == "" {
		return "", false, shared.BadArg("issueId is required")
	}
	pathArg := strings.TrimSpace(rawPath)
	if pathArg == "" {
		return "", false, shared.BadArg("path is required")
	}
	rel, perr := canonicalKnowledgeRelPath(pathArg)
	if perr != nil {
		return "", false, perr
	}
	var removed bool
	err := a.store.WithTx(ctx, func(q ports.Queries) error {
		actor, aerr := loadIssueActor(ctx, q, actorID)
		if aerr != nil {
			return aerr
		}
		issue, found, gerr := q.GetIssue(ctx, issueID)
		if gerr != nil {
			return gerr
		}
		if !found {
			return shared.NotFound("issue not found")
		}
		if perr := authorizeIssueDocWrite(actor, issue, "issue_docs_remove"); perr != nil {
			return perr
		}
		ok, rerr := q.RemoveIssueRelatedDoc(ctx, issue.ID, rel)
		if rerr != nil {
			return rerr
		}
		removed = ok
		if !ok {
			return nil
		}
		return a.auditWith(ctx, q, actor.ID, "issue.doc.remove", issue.ID, "", "", map[string]any{
			"issueId": issue.ID, "path": rel,
		})
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return "", false, e
		}
		return "", false, internal(err)
	}
	return rel, removed, nil
}

func toolIssueDocsList(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID string `json:"issueId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	docs, err := a.ListIssueRelatedDocsForViewer(ctx, agentID, args.IssueID)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"issueId": strings.TrimSpace(args.IssueID), "docs": docs}, nil
}

func toolIssueDocsAdd(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID   string `json:"issueId"`
		Path      string `json:"path"`
		Title     string `json:"title"`
		SortOrder *int   `json:"sortOrder"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	in := IssueDocAddInput{Path: args.Path, Title: args.Title}
	if args.SortOrder != nil {
		in.SortOrder = *args.SortOrder
	}
	doc, added, err := a.AddIssueRelatedDocBy(ctx, agentID, args.IssueID, in)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"issueId": strings.TrimSpace(args.IssueID), "doc": doc, "added": added}, nil
}

func toolIssueDocsRemove(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID string `json:"issueId"`
		Path    string `json:"path"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	rel, removed, err := a.RemoveIssueRelatedDocBy(ctx, agentID, args.IssueID, args.Path)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"issueId": strings.TrimSpace(args.IssueID), "path": rel, "removed": removed}, nil
}
