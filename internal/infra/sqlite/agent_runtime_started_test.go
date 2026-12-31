package sqlite

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestAgentRuntimeStartedAtIsNotDerivedFromStatus(t *testing.T) {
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
	setStatus := func(status string, at string) {
		t.Helper()
		if err := store.UpdateAgentStatus(ctx, "ag_rs", status, "", at); err != nil {
			t.Fatalf("UpdateAgentStatus(%s): %v", status, err)
		}
	}

	// Status changes alone never stamp a start: starting->idle and starting->stalled
	// do not prove the process came up.
	setStatus(shared.AgentIdle, "2026-12-31T10:00:00Z")
	started("")
	if moved, err := store.UpdateAgentStatusFrom(ctx, "ag_rs", shared.AgentStalled, "", "2026-12-31T10:05:00Z", []string{shared.AgentIdle}); err != nil || !moved {
		t.Fatalf("idle->stalled: moved=%v err=%v", moved, err)
	}
	started("")

	// The start is recorded explicitly by the app, when the node reports active.
	if err := store.SetAgentRuntimeStartedAt(ctx, "ag_rs", "2026-12-31T10:10:00Z"); err != nil {
		t.Fatalf("set start: %v", err)
	}
	started("2026-12-31T10:10:00Z")

	// Status moves that keep the process alive keep the recorded start.
	setStatus(shared.AgentRunning, "2026-12-31T10:30:00Z")
	started("2026-12-31T10:10:00Z")

	// Entering stopped, error, starting or archived clears it.
	setStatus(shared.AgentStopped, "2026-12-31T11:00:00Z")
	started("")
	if err := store.SetAgentRuntimeStartedAt(ctx, "ag_rs", "2026-12-31T11:06:00Z"); err != nil {
		t.Fatalf("set start: %v", err)
	}
	setStatus(shared.AgentError, "2026-12-31T12:00:00Z")
	started("")
	if err := store.SetAgentRuntimeStartedAt(ctx, "ag_rs", "2026-12-31T12:10:00Z"); err != nil {
		t.Fatalf("set start: %v", err)
	}
	setStatus(shared.AgentStarting, "2026-12-31T12:20:00Z")
	started("")
	setStatus(shared.AgentArchived, "2026-12-31T13:00:00Z")
	started("")
}

func TestClearAgentRuntimeStartedAt(t *testing.T) {
	_, store := openTaskT3TestStore(t)
	ctx := context.Background()
	now := "2026-12-31T00:00:00Z"
	if err := store.CreateAgent(ctx, shared.Agent{ID: "ag_clr", Role: shared.RoleNiuma, Name: "C", Status: shared.AgentIdle,
		Runtime: shared.RuntimeDSH, CreatedAt: now, UpdatedAt: now}, "{}"); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if err := store.SetAgentRuntimeStartedAt(ctx, "ag_clr", "2026-12-31T10:00:00Z"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := store.ClearAgentRuntimeStartedAt(ctx, "ag_clr"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	got, _, _ := store.GetAgent(ctx, "ag_clr")
	if got.RuntimeStartedAt != "" {
		t.Fatalf("runtimeStartedAt after clear = %q, want empty", got.RuntimeStartedAt)
	}
}
