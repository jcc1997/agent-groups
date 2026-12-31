package sqlite

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestIssueRelatedDocsStoreRoundTripDedupeRemove covers #73 T1 storage:
// add/list ordering, (issue_id, path) dedupe, issue isolation, and idempotent
// remove.
func TestIssueRelatedDocsStoreRoundTripDedupeRemove(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	seedTaskT3Project(t, store, "proj-rd")
	seedTaskT3Issue(t, store, "proj-rd", "iss-rd-1")
	seedTaskT3Issue(t, store, "proj-rd", "iss-rd-2")

	docs := []shared.IssueRelatedDoc{
		{IssueID: "iss-rd-1", Path: "docs/b.md", Title: "B", AddedBy: "ag_leader", AddedAt: "2026-01-01T00:00:02Z", SortOrder: 2},
		{IssueID: "iss-rd-1", Path: "docs/a.md", Title: "A", AddedBy: "ag_leader", AddedAt: "2026-01-01T00:00:03Z", SortOrder: 1},
		{IssueID: "iss-rd-1", Path: "docs/c.md", Title: "C", AddedBy: "ag_cos", AddedAt: "2026-01-01T00:00:01Z", SortOrder: 1},
	}
	for _, doc := range docs {
		inserted, err := store.AddIssueRelatedDoc(ctx, doc)
		if err != nil || !inserted {
			t.Fatalf("AddIssueRelatedDoc(%s): inserted=%v err=%v", doc.Path, inserted, err)
		}
	}

	// Same issue + same path is a no-op: no duplicate, existing row untouched.
	dup := docs[1]
	dup.Title = "changed"
	if inserted, err := store.AddIssueRelatedDoc(ctx, dup); err != nil || inserted {
		t.Fatalf("duplicate AddIssueRelatedDoc: inserted=%v err=%v, want false/nil", inserted, err)
	}

	listed, err := store.ListIssueRelatedDocs(ctx, "iss-rd-1")
	if err != nil {
		t.Fatalf("ListIssueRelatedDocs: %v", err)
	}
	var gotPaths []string
	for _, doc := range listed {
		gotPaths = append(gotPaths, doc.Path)
	}
	// Ordered by sort_order, then added_at, then path: c (1, 00:01), a (1, 00:03), b (2).
	if want := []string{"docs/c.md", "docs/a.md", "docs/b.md"}; !reflect.DeepEqual(gotPaths, want) {
		t.Fatalf("list order = %v, want %v", gotPaths, want)
	}
	if listed[1].Title != "A" || listed[1].AddedBy != "ag_leader" || listed[1].SortOrder != 1 {
		t.Fatalf("duplicate add mutated existing row: %+v", listed[1])
	}

	// Same path on another issue is a separate row.
	if inserted, err := store.AddIssueRelatedDoc(ctx, shared.IssueRelatedDoc{
		IssueID: "iss-rd-2", Path: "docs/a.md", Title: "A2", AddedBy: "ag_leader", AddedAt: "2026-01-01T00:00:04Z",
	}); err != nil || !inserted {
		t.Fatalf("other issue same path: inserted=%v err=%v, want true/nil", inserted, err)
	}
	other, err := store.ListIssueRelatedDocs(ctx, "iss-rd-2")
	if err != nil || len(other) != 1 || other[0].Path != "docs/a.md" || other[0].Title != "A2" {
		t.Fatalf("iss-rd-2 docs = %+v err=%v", other, err)
	}

	// Remove is idempotent.
	if removed, err := store.RemoveIssueRelatedDoc(ctx, "iss-rd-1", "docs/a.md"); err != nil || !removed {
		t.Fatalf("remove docs/a.md: removed=%v err=%v, want true/nil", removed, err)
	}
	if removed, err := store.RemoveIssueRelatedDoc(ctx, "iss-rd-1", "docs/a.md"); err != nil || removed {
		t.Fatalf("second remove docs/a.md: removed=%v err=%v, want false/nil", removed, err)
	}
	afterRemove, err := store.ListIssueRelatedDocs(ctx, "iss-rd-1")
	if err != nil || len(afterRemove) != 2 {
		t.Fatalf("after remove = %+v err=%v, want 2 docs", afterRemove, err)
	}
	for _, doc := range afterRemove {
		if doc.Path == "docs/a.md" {
			t.Fatalf("removed doc still listed: %+v", doc)
		}
	}

	// No rows -> non-nil empty slice.
	empty, err := store.ListIssueRelatedDocs(ctx, "iss-rd-none")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list = %#v err=%v, want non-nil []", empty, err)
	}
}

// TestMigrationCreatesIssueRelatedDocs covers upgrading a v100 database:
// the issue-related-docs migration creates issue_related_docs (with its
// unique issue+path key) and the table is usable afterwards.
func TestMigrationCreatesIssueRelatedDocs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	ctx := context.Background()
	now := "2026-01-01T00:00:00Z"

	db, err := openWithMigrations(path, nil)
	if err != nil {
		t.Fatalf("open v100: %v", err)
	}
	if v, _ := db.SchemaVersion(); v != BaseVersion {
		t.Fatalf("v100 user_version = %d, want %d", v, BaseVersion)
	}
	var before int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='issue_related_docs'`).Scan(&before); err != nil {
		t.Fatalf("count v100 issue_related_docs: %v", err)
	}
	if before != 0 {
		t.Fatalf("issue_related_docs exists before its migration")
	}
	store := db.NewStore()
	if err := store.CreateProject(ctx, shared.Project{ID: "proj-mig", Name: "mig", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	if err := store.CreateIssue(ctx, shared.Issue{ID: "iss-mig", ProjectID: "proj-mig", Title: "mig issue", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close v100: %v", err)
	}

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("open upgrade: %v", err)
	}
	defer func() { _ = db2.Close() }()
	if v, _ := db2.SchemaVersion(); v != LatestVersion {
		t.Fatalf("upgraded user_version = %d, want %d", v, LatestVersion)
	}
	if LatestVersion < 102 {
		t.Fatalf("LatestVersion = %d, want >= 102 (post-release migrations exist)", LatestVersion)
	}
	store2 := db2.NewStore()
	doc := shared.IssueRelatedDoc{IssueID: "iss-mig", Path: "docs/plan.md", Title: "plan", AddedBy: "ag_leader", AddedAt: now}
	if inserted, err := store2.AddIssueRelatedDoc(ctx, doc); err != nil || !inserted {
		t.Fatalf("add after migration: inserted=%v err=%v", inserted, err)
	}
	if inserted, err := store2.AddIssueRelatedDoc(ctx, doc); err != nil || inserted {
		t.Fatalf("dedupe after migration: inserted=%v err=%v, want false/nil", inserted, err)
	}
	listed, err := store2.ListIssueRelatedDocs(ctx, "iss-mig")
	if err != nil || len(listed) != 1 || listed[0].Path != "docs/plan.md" {
		t.Fatalf("list after migration = %+v err=%v", listed, err)
	}
	// Unique index / PK on (issue_id, path) exists.
	var idx int
	if err := db2.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name='idx_issue_related_docs_issue'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("idx_issue_related_docs_issue count = %d err=%v, want 1", idx, err)
	}
}
