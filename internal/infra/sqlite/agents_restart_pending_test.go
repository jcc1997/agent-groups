package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestAgentRestartPendingConditionalTransitions(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	store := db.NewStore()

	agent := shared.Agent{
		ID: "restart-worker", Role: shared.RoleLeader, Name: "Restart Worker",
		Status: shared.AgentCreated, Runtime: shared.RuntimeDSH,
		CreatedAt: "2026-12-28T00:00:00Z", UpdatedAt: "2026-12-28T00:00:00Z",
	}
	if err := store.CreateAgent(ctx, agent, `{"runtime":"dsh"}`); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	got, found, err := store.GetAgent(ctx, agent.ID)
	if err != nil || !found {
		t.Fatalf("GetAgent: found=%v err=%v", found, err)
	}
	if got.RestartPending {
		t.Fatalf("fresh agent RestartPending = true, want false")
	}

	// Only active statuses may queue a deferred restart.
	if set, err := store.SetAgentRestartPendingIfActive(ctx, agent.ID, "2026-12-28T00:00:01Z"); err != nil || set {
		t.Fatalf("SetIfActive(created) = %v err=%v, want false/nil", set, err)
	}
	if err := store.UpdateAgentStatus(ctx, agent.ID, shared.AgentRunning, "", "2026-12-28T00:00:02Z"); err != nil {
		t.Fatalf("set running: %v", err)
	}
	if set, err := store.SetAgentRestartPendingIfActive(ctx, agent.ID, "2026-12-28T00:00:03Z"); err != nil || !set {
		t.Fatalf("SetIfActive(running) = %v err=%v, want true/nil", set, err)
	}
	got, _, _ = store.GetAgent(ctx, agent.ID)
	if !got.RestartPending || got.UpdatedAt != "2026-12-28T00:00:03Z" {
		t.Fatalf("after set pending = %+v, want pending=true updatedAt=00:00:03Z", got)
	}

	// Repeated or concurrent queueing is idempotent (only one caller sets it).
	if set, err := store.SetAgentRestartPendingIfActive(ctx, agent.ID, "2026-12-28T00:00:04Z"); err != nil || set {
		t.Fatalf("repeated SetIfActive = %v err=%v, want false/nil", set, err)
	}
	got, _, _ = store.GetAgent(ctx, agent.ID)
	if got.UpdatedAt != "2026-12-28T00:00:03Z" {
		t.Fatalf("idempotent repeat changed updatedAt to %q", got.UpdatedAt)
	}

	// A regular status transition keeps the persisted intent.
	if moved, err := store.UpdateAgentStatusFrom(ctx, agent.ID, shared.AgentIdle, "", "2026-12-28T00:00:05Z", []string{shared.AgentRunning}); err != nil || !moved {
		t.Fatalf("running->idle = %v err=%v", moved, err)
	}
	got, _, _ = store.GetAgent(ctx, agent.ID)
	if !got.RestartPending {
		t.Fatalf("status transition cleared RestartPending")
	}

	// Consumption is single-winner: first Clear returns true, the second false.
	if cleared, err := store.ClearAgentRestartPending(ctx, agent.ID, "2026-12-28T00:00:06Z"); err != nil || !cleared {
		t.Fatalf("first Clear = %v err=%v, want true/nil", cleared, err)
	}
	if cleared, err := store.ClearAgentRestartPending(ctx, agent.ID, "2026-12-28T00:00:07Z"); err != nil || cleared {
		t.Fatalf("second Clear = %v err=%v, want false/nil", cleared, err)
	}
	got, _, _ = store.GetAgent(ctx, agent.ID)
	if got.RestartPending {
		t.Fatalf("RestartPending still true after clear")
	}

	// Archived rows can never be queued.
	if err := store.UpdateAgentStatus(ctx, agent.ID, shared.AgentArchived, "", "2026-12-28T00:00:08Z"); err != nil {
		t.Fatalf("set archived: %v", err)
	}
	if set, err := store.SetAgentRestartPendingIfActive(ctx, agent.ID, "2026-12-28T00:00:09Z"); err != nil || set {
		t.Fatalf("SetIfActive(archived) = %v err=%v, want false/nil", set, err)
	}
}
