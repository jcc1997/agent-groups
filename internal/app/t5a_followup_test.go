package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func turnReminderState(env *appEnv, agentID string) (manualRetryFor string, reminded bool, lastRemind time.Time) {
	env.app.turnsMu.Lock()
	defer env.app.turnsMu.Unlock()
	st := env.app.turns[agentID]
	if st == nil {
		return "", false, time.Time{}
	}
	return st.manualRetryFor, st.reminded, st.lastRemind
}

func seedUnrepliedTurn(env *appEnv, agentID string, oldRemind time.Time) {
	env.app.turnsMu.Lock()
	defer env.app.turnsMu.Unlock()
	env.app.turns[agentID] = &turnState{
		last:       &shared.LastTurn{Status: turnStatusDeliveredNoReply, At: nowString()},
		reminded:   false,
		lastRemind: oldRemind,
	}
}

func TestManualRetryReminderRollbackOnDrop(t *testing.T) {
	ctx := context.Background()
	env := newAppEnvWindow(t, 150*time.Millisecond)
	leaderID, _, _ := env.createLeader("周")
	startIdle(t, env, leaderID)
	oldRemind := time.Now().Add(-11 * time.Minute)
	seedUnrepliedTurn(env, leaderID, oldRemind)

	if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err != nil {
		t.Fatalf("retry unreplied: %v", err)
	}
	// Drop the reminder at delivery time (agent became stopped/error before
	// the coalescing window flushed).
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentError, "", nowString()); err != nil {
		t.Fatalf("mark agent error: %v", err)
	}
	waitUntil(t, "manual retry reminder state rollback on drop", func() bool {
		manual, reminded, last := turnReminderState(env, leaderID)
		return manual == "" && !reminded && last.Equal(oldRemind)
	})
	if sends := len(env.rt.sendsFor(leaderID)); sends != 0 {
		t.Fatalf("dropped reminder sends = %d, want 0", sends)
	}

	// The same unreplied turn can be retried again after the drop; it must not
	// be swallowed by the stale manualRetryFor/reminded state.
	if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentIdle, "", nowString()); err != nil {
		t.Fatalf("restore agent idle: %v", err)
	}
	if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err != nil {
		t.Fatalf("retry after drop: %v", err)
	}
	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "room_say") {
		t.Fatalf("reminder sends after drop = %+v, want one room_say reminder", sends)
	}
	if manual, reminded, _ := turnReminderState(env, leaderID); manual == "" || !reminded {
		t.Fatalf("state after successful manual retry: manualRetryFor=%q reminded=%v", manual, reminded)
	}
}

func TestManualRetryReminderRollbackOnSendFailure(t *testing.T) {
	ctx := context.Background()
	env := newAppEnvWindow(t, 80*time.Millisecond)
	leaderID, _, _ := env.createLeader("周")
	startIdle(t, env, leaderID)
	oldRemind := time.Now().Add(-11 * time.Minute)
	seedUnrepliedTurn(env, leaderID, oldRemind)

	env.rt.setSendErr(shared.NewError(shared.CodeRuntimeUnavailable, "runtime missing"))
	if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err != nil {
		t.Fatalf("retry unreplied with failing send: %v", err)
	}
	waitUntil(t, "manual retry reminder state rollback on send failure", func() bool {
		manual, reminded, last := turnReminderState(env, leaderID)
		return manual == "" && !reminded && last.Equal(oldRemind)
	})
	if sends := len(env.rt.sendsFor(leaderID)); sends != 0 {
		t.Fatalf("failed reminder sends = %d, want 0", sends)
	}

	env.rt.setSendErr(nil)
	if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err != nil {
		t.Fatalf("retry after send failure: %v", err)
	}
	sends := env.waitSends(leaderID, 1)
	if len(sends) != 1 || !strings.Contains(sends[0].text, "room_say") {
		t.Fatalf("reminder sends after failure = %+v, want one room_say reminder", sends)
	}
}

func TestRecoveryPreStartRawErrorsRestoreErrorStatus(t *testing.T) {
	ctx := context.Background()

	t.Run("niuma leader effective config failure", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		created, err := env.app.CreateNiuma(ctx, leaderID,
			shared.WorkerCreateInput{Name: "小周", Runtime: shared.RuntimeFake}, shared.BossMemberID)
		if err != nil {
			t.Fatalf("create niuma: %v", err)
		}
		niumaID := created.Agent.ID
		if err := env.store.UpdateAgentStatus(ctx, niumaID, shared.AgentError, "sess-n", nowString()); err != nil {
			t.Fatalf("seed niuma error: %v", err)
		}
		env.app.recordErrorEpisode(ctx, niumaID, "model old not found", runtime.CodeModelUnavailable)
		if err := env.store.PutAgentConfig(ctx, leaderID, "[]", "test", "{}", "[]", nowString()); err != nil {
			t.Fatalf("corrupt leader config: %v", err)
		}

		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, niumaID); err == nil {
			t.Fatalf("retry with corrupt leader config succeeded")
		}
		if got := env.agent(niumaID).Status; got != shared.AgentError {
			t.Fatalf("status after niuma pre-start config failure = %q, want error", got)
		}
		detail, derr := env.app.GetAgentDetail(ctx, niumaID)
		if derr != nil || detail.Agent.LastError == "" {
			t.Fatalf("niuma lastError after pre-start failure = %+v err=%v", detail.Agent, derr)
		}
		evs := errorEventsFor(t, env, niumaID)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionRetry ||
			evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" {
			t.Fatalf("niuma event after pre-start failure = %+v", evs)
		}
	})

	t.Run("direct start from error restores failure on same status", func(t *testing.T) {
		env := newAppEnv(t)
		leaderID, _, _ := env.createLeader("周")
		if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentError, "sess-direct", nowString()); err != nil {
			t.Fatalf("seed error: %v", err)
		}
		env.app.recordErrorEpisode(ctx, leaderID, "model old not found", runtime.CodeModelUnavailable)
		if err := env.store.PutAgentConfig(ctx, leaderID, "[]", "test", "{}", "[]", nowString()); err != nil {
			t.Fatalf("replace config with non-object: %v", err)
		}

		if _, err := env.app.StartAgent(ctx, leaderID); err == nil {
			t.Fatalf("start with non-object config succeeded")
		}
		if got := env.agent(leaderID).Status; got != shared.AgentError {
			t.Fatalf("status after direct error start failure = %q, want error", got)
		}
		detail, derr := env.app.GetAgentDetail(ctx, leaderID)
		if derr != nil || detail.Agent.LastError == "" {
			t.Fatalf("lastError after direct error start failure = %+v err=%v", detail.Agent, derr)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryResult != recoveryResultFailed {
			t.Fatalf("event after direct error start failure = %+v", evs)
		}
	})

	t.Run("node mode leader effective config failure", func(t *testing.T) {
		env := newNodeModeEnv(t)
		env.seedCoS()
		node := addTestNode(t, env, "node-config-fail", fakeCaps, nil)
		env.app.SetLocalNodeID(node.ID)
		created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "周", Runtime: shared.RuntimeFake, NodeID: node.ID,
		})
		if err != nil {
			t.Fatalf("create leader: %v", err)
		}
		leaderID := created.Agent.ID
		if err := env.store.UpdateAgentStatus(ctx, leaderID, shared.AgentError, "sess-l", nowString()); err != nil {
			t.Fatalf("seed leader error: %v", err)
		}
		env.app.recordErrorEpisode(ctx, leaderID, "model old not found", runtime.CodeModelUnavailable)
		if err := env.store.PutAgentConfig(ctx, leaderID, "[]", "test", "{}", "[]", nowString()); err != nil {
			t.Fatalf("corrupt leader config: %v", err)
		}

		if _, err := env.app.RetryAgent(ctx, shared.BossMemberID, leaderID); err == nil {
			t.Fatalf("retry with corrupt leader config succeeded")
		}
		if got := env.agent(leaderID).Status; got != shared.AgentError {
			t.Fatalf("status after node-mode pre-start config failure = %q, want error", got)
		}
		evs := errorEventsFor(t, env, leaderID)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryResult != recoveryResultFailed ||
			evs[0].RecoveredAt != "" {
			t.Fatalf("leader event after pre-start failure = %+v", evs)
		}
	})
}

func TestRecordRecoveryFailureRefreshesEpisodeMetadata(t *testing.T) {
	ctx := context.Background()
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	env.app.recordErrorEpisode(ctx, leaderID, "model test-model not found", runtime.CodeModelUnavailable)

	if err := env.store.UpdateAgentRuntimeModel(ctx, leaderID, shared.RuntimeClaude, "new-model", nowString()); err != nil {
		t.Fatalf("update runtime/model: %v", err)
	}
	if err := env.store.UpdateAgentNode(ctx, leaderID, "node-new", nowString()); err != nil {
		t.Fatalf("update node: %v", err)
	}
	evs := errorEventsFor(t, env, leaderID)
	if len(evs) != 1 {
		t.Fatalf("initial events = %+v, want one", evs)
	}
	ev := evs[0]
	ev.At = "2000-01-01T00:00:00Z"
	if err := env.store.UpdateAgentErrorEvent(ctx, ev); err != nil {
		t.Fatalf("reset event at: %v", err)
	}

	env.app.recordRecoveryFailure(ctx, leaderID, "new-model is unavailable", runtime.CodeModelUnavailable)
	evs = errorEventsFor(t, env, leaderID)
	if len(evs) != 1 {
		t.Fatalf("events after recovery failure = %+v, want one updated row", evs)
	}
	got := evs[0]
	if got.Runtime != shared.RuntimeClaude || got.Model != "new-model" || got.NodeID != "node-new" {
		t.Fatalf("refreshed metadata = runtime %q model %q node %q, want claude/new-model/node-new",
			got.Runtime, got.Model, got.NodeID)
	}
	if got.At == "" || got.At == "2000-01-01T00:00:00Z" {
		t.Fatalf("event at = %q, want latest failure timestamp", got.At)
	}
	if got.Message != "new-model is unavailable" {
		t.Fatalf("event message = %q", got.Message)
	}
}
