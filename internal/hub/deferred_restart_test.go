package hub

import (
	"context"
	"net/http"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func waitHubAgentStatus(t *testing.T, env *testEnv, agentID, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ag, found, err := env.store.GetAgent(context.Background(), agentID)
		if err == nil && found && ag.Status == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	ag, found, err := env.store.GetAgent(context.Background(), agentID)
	t.Fatalf("agent %s status = %q (found=%v err=%v), want %q", agentID, ag.Status, found, err, want)
}

// TestAgentRestartWhenIdleHTTP pins the boss HTTP contract for the deferred
// "restart when idle" path: a running agent queues a pending restart instead
// of being stopped now, duplicate requests are idempotent, and the queued
// restart runs once (stop -> start with the latest config) when the turn
// finishes.
func TestAgentRestartWhenIdleHTTP(t *testing.T) {
	env := newTestEnv(t)
	agentID, _, _ := env.createLeader("Deferred Leader", "fake", "model-old")
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start = %d %v", status, body)
	}

	// Put the agent into an active turn (running).
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: agentID}
	waitHubAgentStatus(t, env, agentID, shared.AgentRunning)
	spawnsBefore := env.rt.spawnCountFor(agentID)

	status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, map[string]any{"when": "idle"})
	if status != http.StatusOK {
		t.Fatalf("POST restart when=idle = %d %v", status, body)
	}
	agent := dataOf(t, body)["agent"].(map[string]any)
	if agent["status"] != shared.AgentRunning {
		t.Fatalf("queued restart changed status to %v, want running", agent["status"])
	}
	if agent["restartPending"] != true {
		t.Fatalf("queued restart agent.restartPending = %v, want true (%v)", agent["restartPending"], agent)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
		t.Fatalf("queued restart spawned runtime now (%d -> %d)", spawnsBefore, got)
	}

	// A second request is idempotent: still queued, still no restart.
	status, body = env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, map[string]any{"when": "idle"})
	if status != http.StatusOK {
		t.Fatalf("duplicate POST restart when=idle = %d %v", status, body)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
		t.Fatalf("duplicate queued restart spawned runtime (%d -> %d)", spawnsBefore, got)
	}

	// Save a new model so the deferred restart must pick up the latest config.
	if status, body := env.do(http.MethodPatch, "/api/v1/agents/"+agentID+"/config", env.boss, map[string]any{"model": "model-new"}); status != http.StatusOK {
		t.Fatalf("patch config = %d %v", status, body)
	}

	// Finish the turn: the agent becomes idle and the queued restart runs once.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if env.rt.spawnCountFor(agentID) == spawnsBefore+1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore+1 {
		t.Fatalf("queued restart spawns = %d, want %d", got, spawnsBefore+1)
	}
	waitHubAgentStatus(t, env, agentID, shared.AgentIdle)
	ag, found, err := env.store.GetAgent(context.Background(), agentID)
	if err != nil || !found {
		t.Fatalf("get agent: found=%v err=%v", found, err)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+agentID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET agent = %d %v", status, body)
	}
	if detail := dataOf(t, body); detail["agent"].(map[string]any)["restartPending"] == true {
		t.Fatalf("restartPending still true after queued restart ran: %v", detail)
	}
	if ag.Model != "model-new" {
		t.Fatalf("agent row model = %q, want model-new", ag.Model)
	}
	if spec, ok := env.rt.spawnSpecFor(agentID); !ok || spec.Model != "model-new" {
		t.Fatalf("respawned spec model = %q (ok=%v), want model-new", spec.Model, ok)
	}

	// A late duplicate turn.finished must not trigger another restart.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: agentID, Status: "completed"}
	time.Sleep(150 * time.Millisecond)
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore+1 {
		t.Fatalf("duplicate turn.finished triggered another restart: spawns=%d, want %d", got, spawnsBefore+1)
	}

	// "now" (or no body) keeps the immediate restart semantics.
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, map[string]any{"when": "now"}); status != http.StatusOK {
		t.Fatalf("POST restart when=now = %d %v", status, body)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore+2 {
		t.Fatalf("immediate restart spawns = %d, want %d", got, spawnsBefore+2)
	}

	// Invalid when value is rejected before any lifecycle change.
	spawnsBefore = env.rt.spawnCountFor(agentID)
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, map[string]any{"when": "later"}); status != http.StatusBadRequest || errCodeOf(body) != shared.CodeBadArg {
		t.Fatalf("restart when=later = %d %v, want 400 BAD_ARG", status, body)
	}
	if got := env.rt.spawnCountFor(agentID); got != spawnsBefore {
		t.Fatalf("invalid when changed runtime spawns: %d -> %d", spawnsBefore, got)
	}

	// Archived agents cannot be scheduled for restart.
	if status, body := env.do(http.MethodDelete, "/api/v1/agents/"+agentID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("delete agent = %d %v", status, body)
	}
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+agentID+"/restart", env.boss, map[string]any{"when": "idle"}); status != http.StatusConflict {
		t.Fatalf("restart when=idle archived = %d %v, want 409", status, body)
	}
}
