package sqlite

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestAgentRuntimeStartedAtFollowsStatusWriters(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	now := "2026-12-31T00:00:00Z"
	if err := store.CreateAgent(ctx, shared.Agent{ID: "ag_rs", Role: shared.RoleLeader, Name: "RS", Status: shared.AgentStarting,
		Runtime: shared.RuntimeDSH, CreatedAt: now, UpdatedAt: now}, "{}"); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	started := func(want string) {
		t.Helper()
		got, ok, err := store.GetAgent(ctx, "ag_rs")
		if err != nil || !ok {
			t.Fatalf("get agent: ok=%v err=%v", ok, err)
		}
		if got.RuntimeStartedAt != want {
			t.Fatalf("status %s: runtimeStartedAt = %q, want %q", got.Status, got.RuntimeStartedAt, want)
		}
	}
	setFrom := func(status string, from []string, at string) {
		t.Helper()
		moved, err := store.UpdateAgentStatusFrom(ctx, "ag_rs", status, "", at, from)
		if err != nil || !moved {
			t.Fatalf("UpdateAgentStatusFrom(%s): moved=%v err=%v", status, moved, err)
		}
	}
	set := func(status, at string) {
		t.Helper()
		if err := store.UpdateAgentStatus(ctx, "ag_rs", status, "", at); err != nil {
			t.Fatalf("UpdateAgentStatus(%s): %v", status, err)
		}
	}

	// Still starting: no start time yet.
	started("")

	// starting -> idle is the runtime coming up.
	setFrom(shared.AgentIdle, []string{shared.AgentStarting}, "2026-12-31T10:00:00Z")
	started("2026-12-31T10:00:00Z")

	// Alive-to-alive transitions keep the original start.
	set(shared.AgentRunning, "2026-12-31T10:30:00Z")
	started("2026-12-31T10:00:00Z")
	set(shared.AgentStalled, "2026-12-31T10:40:00Z")
	started("2026-12-31T10:00:00Z")
	set(shared.AgentIdle, "2026-12-31T10:50:00Z")
	started("2026-12-31T10:00:00Z")

	// Stopping clears it.
	set(shared.AgentStopped, "2026-12-31T11:00:00Z")
	started("")

	// A restart moves stopped -> starting -> idle and stamps the new start.
	setFrom(shared.AgentStarting, []string{shared.AgentStopped}, "2026-12-31T11:05:00Z")
	started("")
	setFrom(shared.AgentIdle, []string{shared.AgentStarting}, "2026-12-31T11:06:00Z")
	started("2026-12-31T11:06:00Z")

	// An error exit clears it; recovering back to idle stamps again.
	set(shared.AgentError, "2026-12-31T12:00:00Z")
	started("")
	setFrom(shared.AgentIdle, []string{shared.AgentError}, "2026-12-31T12:10:00Z")
	started("2026-12-31T12:10:00Z")

	// Archiving clears it.
	set(shared.AgentArchived, "2026-12-31T13:00:00Z")
	started("")
}
