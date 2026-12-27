package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestAgentTokenUsageUpsertGetListAndPersist(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	store := db.NewStore()

	if got, ok, err := store.GetAgentTokenUsage(ctx, "ag_missing"); err != nil || ok {
		t.Fatalf("missing usage = %+v found=%v err=%v, want not found", got, ok, err)
	}
	if err := store.AddAgentTokenUsage(ctx, "ag_b", shared.TokenUsage{Input: 10, Output: 2, Reasoning: 1, CacheRead: 3, CacheWrite: 4}, "2026-12-27T00:00:01Z"); err != nil {
		t.Fatalf("add first: %v", err)
	}
	// Second add accumulates every counter and advances updatedAt.
	if err := store.AddAgentTokenUsage(ctx, "ag_b", shared.TokenUsage{Input: 5, Output: 8, Reasoning: 2, CacheRead: 1, CacheWrite: 0}, "2026-12-27T00:00:02Z"); err != nil {
		t.Fatalf("add second: %v", err)
	}
	if err := store.AddAgentTokenUsage(ctx, "ag_a", shared.TokenUsage{Input: 1}, "2026-12-27T00:00:03Z"); err != nil {
		t.Fatalf("add ag_a: %v", err)
	}
	wantB := shared.AgentTokenUsage{
		AgentID:    "ag_b",
		TokenUsage: shared.TokenUsage{Input: 15, Output: 10, Reasoning: 3, CacheRead: 4, CacheWrite: 4},
		UpdatedAt:  "2026-12-27T00:00:02Z",
	}
	if got, ok, err := store.GetAgentTokenUsage(ctx, "ag_b"); err != nil || !ok || got != wantB {
		t.Fatalf("get ag_b = %+v found=%v err=%v, want %+v", got, ok, err, wantB)
	}
	// Negative counters are clamped to 0 and never reduce cumulative totals.
	if err := store.AddAgentTokenUsage(ctx, "ag_b", shared.TokenUsage{Input: -100, Output: -1, Reasoning: -2, CacheRead: -3, CacheWrite: -4}, "2026-12-27T00:00:04Z"); err != nil {
		t.Fatalf("add negative: %v", err)
	}
	wantB.UpdatedAt = "2026-12-27T00:00:04Z"
	if got, ok, err := store.GetAgentTokenUsage(ctx, "ag_b"); err != nil || !ok || got != wantB {
		t.Fatalf("get ag_b after negative = %+v found=%v err=%v, want %+v", got, ok, err, wantB)
	}
	list, err := store.ListAgentTokenUsage(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 || list[0].AgentID != "ag_a" || list[1] != wantB {
		t.Fatalf("list = %+v, want ag_a then %+v", list, wantB)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopen the same DB: cumulative rows persist.
	db2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = db2.Close() }()
	if got, ok, err := db2.NewStore().GetAgentTokenUsage(ctx, "ag_b"); err != nil || !ok || got != wantB {
		t.Fatalf("after reopen = %+v found=%v err=%v, want %+v", got, ok, err, wantB)
	}
}
