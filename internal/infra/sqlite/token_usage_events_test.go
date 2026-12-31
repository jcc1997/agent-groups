package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestAgentTokenUsageEventsAppendListAndSince(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	store := db.NewStore()

	seed := []shared.AgentTokenUsageEvent{
		{AgentID: "ag_b", At: "2026-12-31T06:00:00Z", Input: 10, Output: 2, Reasoning: 1, CacheRead: 3, CacheWrite: 4},
		{AgentID: "ag_a", At: "2026-12-31T03:00:00Z", Input: 5, Output: 1},
		{AgentID: "ag_b", At: "2026-12-31T06:00:00Z", Input: 1},
		// Negative counters clamp to 0 rather than reducing the series.
		{AgentID: "ag_c", At: "2026-12-31T09:00:00Z", Input: -5, Output: 2, Reasoning: -1},
	}
	for i, ev := range seed {
		if err := store.AddAgentTokenUsageEvent(ctx, ev); err != nil {
			t.Fatalf("add event %d: %v", i, err)
		}
	}

	all, err := store.ListAgentTokenUsageEvents(ctx, "")
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("len(all) = %d, want 4: %+v", len(all), all)
	}
	// Ordered by at then id.
	if all[0].AgentID != "ag_a" || all[1].AgentID != "ag_b" || all[2].AgentID != "ag_b" || all[3].AgentID != "ag_c" {
		t.Fatalf("order = %+v, want ag_a, ag_b, ag_b, ag_c", all)
	}
	// The negative input/reasoning were clamped: only output=2 remains.
	if all[3].Input != 0 || all[3].Output != 2 || all[3].Reasoning != 0 {
		t.Fatalf("clamped event = %+v, want input=0 output=2 reasoning=0", all[3])
	}
	// Total() is input + output + reasoning and excludes cache tokens.
	first := shared.AgentTokenUsageEvent{Input: 10, Output: 2, Reasoning: 1, CacheRead: 3, CacheWrite: 4}
	if first.Total() != 13 {
		t.Fatalf("Total() = %d, want 13", first.Total())
	}

	// since is inclusive of the boundary timestamp.
	since, err := store.ListAgentTokenUsageEvents(ctx, "2026-12-31T06:00:00Z")
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(since) != 3 {
		t.Fatalf("len(since) = %d, want 3: %+v", len(since), since)
	}
	if since[0].At != "2026-12-31T06:00:00Z" || since[2].AgentID != "ag_c" {
		t.Fatalf("since rows = %+v", since)
	}

	// The event table is separate from the cumulative row: listing events does
	// not synthesize a cumulative usage row.
	if _, ok, gerr := store.GetAgentTokenUsage(ctx, "ag_a"); gerr != nil || ok {
		t.Fatalf("cumulative usage should stay absent, ok=%v err=%v", ok, gerr)
	}
}
