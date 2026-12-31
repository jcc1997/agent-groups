package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestListAuditEntriesByActionsFiltersActionsAndWindow(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	store := db.NewStore()

	seed := []shared.AuditEntry{
		{ActorID: "a", Action: "issue.update", Target: "i1", Detail: `{"changes":{"status":{"from":"open","to":"in_progress"}}}`, CreatedAt: "2026-12-20T06:00:00Z"},
		{ActorID: "a", Action: "issue.create", Target: "i2", Detail: `{"status":"in_progress"}`, CreatedAt: "2026-12-22T00:00:00Z"},
		{ActorID: "a", Action: "issue.create", Target: "i3", Detail: `{"status":"open"}`, CreatedAt: "2026-12-23T00:00:00Z"},
		{ActorID: "a", Action: "task.updated", Target: "t1", Detail: `{}`, CreatedAt: "2026-12-24T00:00:00Z"},
		{ActorID: "a", Action: "issue.update", Target: "i4", Detail: `{}`, CreatedAt: "2026-12-25T00:00:00Z"},
	}
	for i, e := range seed {
		if err := store.InsertAuditEntry(ctx, e); err != nil {
			t.Fatalf("seed audit %d: %v", i, err)
		}
	}

	// Action filter drops task.updated; rows come back oldest first (id ASC).
	all, err := store.ListAuditEntriesByActions(ctx, []string{"issue.create", "issue.update"}, "", "", 0)
	if err != nil {
		t.Fatalf("list by actions: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("len(all) = %d, want 4: %+v", len(all), all)
	}
	if all[0].Target != "i1" || all[1].Target != "i2" || all[2].Target != "i3" || all[3].Target != "i4" {
		t.Fatalf("order = %+v, want i1,i2,i3,i4 (oldest first)", all)
	}

	// [since, until): since inclusive, until exclusive.
	windowed, err := store.ListAuditEntriesByActions(ctx,
		[]string{"issue.create", "issue.update"}, "2026-12-21T00:00:00Z", "2026-12-25T00:00:00Z", 0)
	if err != nil {
		t.Fatalf("list windowed: %v", err)
	}
	if len(windowed) != 2 || windowed[0].Target != "i2" || windowed[1].Target != "i3" {
		t.Fatalf("windowed = %+v, want i2,i3", windowed)
	}

	// Limit bounds the result.
	limited, err := store.ListAuditEntriesByActions(ctx, []string{"issue.create", "issue.update"}, "", "", 1)
	if err != nil {
		t.Fatalf("list limited: %v", err)
	}
	if len(limited) != 1 || limited[0].Target != "i1" {
		t.Fatalf("limited = %+v, want one row (i1)", limited)
	}

	// Empty actions returns nothing rather than every row.
	none, err := store.ListAuditEntriesByActions(ctx, nil, "", "", 0)
	if err != nil {
		t.Fatalf("list empty actions: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("empty actions returned %d rows: %+v", len(none), none)
	}
}
