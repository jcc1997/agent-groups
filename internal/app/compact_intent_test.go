package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// compactRuntimeWrapper lets C2a tests control AgentRuntime.Compact without a
// real runtime: it embeds the appEnv's AgentRuntime and overrides Compact.
type compactRuntimeWrapper struct {
	runtime.AgentRuntime
	mu      sync.Mutex
	calls   []string
	compact func(ctx context.Context, agentID string) error
}

func (w *compactRuntimeWrapper) Compact(ctx context.Context, agentID string) error {
	w.mu.Lock()
	w.calls = append(w.calls, agentID)
	fn := w.compact
	w.mu.Unlock()
	if fn != nil {
		return fn(ctx, agentID)
	}
	return nil
}

func (w *compactRuntimeWrapper) callCount(agentID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, id := range w.calls {
		if id == agentID {
			n++
		}
	}
	return n
}

// newCompactEnv builds an appEnv whose runtime is a controllable
// compactRuntimeWrapper installed through Deps before App.Start (#117):
// swapping env.app.runtime after Start raced with App.consumeRuntimeEvents.
func newCompactEnv(t *testing.T) (*appEnv, *compactRuntimeWrapper) {
	t.Helper()
	var w *compactRuntimeWrapper
	env := newAppEnvOpts(t, func(d *Deps) {
		w = &compactRuntimeWrapper{AgentRuntime: runtime.AsAgentRuntime(d.Runtime)}
		d.Runtime = w
	})
	if w == nil {
		t.Fatal("compact runtime wrapper was not installed")
	}
	return env, w
}

func setCompactTestStatus(t *testing.T, env *appEnv, agentID, status string) {
	t.Helper()
	if err := env.store.UpdateAgentStatus(context.Background(), agentID, status, "sess-"+agentID, nowString()); err != nil {
		t.Fatalf("set %s status %s: %v", agentID, status, err)
	}
}

func waitCompactState(t *testing.T, env *appEnv, agentID, want string) compactIntent {
	t.Helper()
	var intent compactIntent
	waitUntil(t, "compact intent "+want, func() bool {
		cur, ok := env.app.compactStateFor(agentID)
		if !ok {
			return false
		}
		intent = cur
		return cur.State == want
	})
	return intent
}

func waitCompactNotices(t *testing.T, env *appEnv, recipientID string) []shared.Notice {
	t.Helper()
	var out []shared.Notice
	waitUntil(t, "agent.compact notice for "+recipientID, func() bool {
		list, err := env.store.ListNotices(context.Background(), recipientID, "", 50)
		if err != nil {
			return false
		}
		out = out[:0]
		for _, n := range list {
			if n.Kind == compactNoticeKind {
				out = append(out, n)
			}
		}
		return len(out) >= 1
	})
	return out
}

func compactNoticePayload(t *testing.T, n shared.Notice) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(n.Payload, &payload); err != nil {
		t.Fatalf("decode agent.compact payload: %v (%s)", err, n.Payload)
	}
	return payload
}

// Idle target: requestCompact claims the intent into running immediately and a
// background Compact call finishes it to done, with audit rows and a durable
// notice to the requester.
func TestCompactIntentIdleRunsToDoneWithAuditAndNotice(t *testing.T) {
	env, w := newCompactEnv(t)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	w.compact = func(ctx context.Context, agentID string) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	}

	leaderID, _, _ := env.createLeader("周")
	setCompactTestStatus(t, env, leaderID, shared.AgentIdle)

	res, serr := env.callTool(leaderID, "agent_request_compact", map[string]any{})
	if serr != nil {
		t.Fatalf("agent_request_compact: %v", serr)
	}
	m := res.(map[string]any)
	if m["state"] != compactStateRunning {
		t.Fatalf("tool state = %v, want running (idle target starts immediately)", m["state"])
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("Compact was not called for an idle target")
	}
	close(release)

	intent := waitCompactState(t, env, leaderID, compactStateDone)
	if intent.RequestedBy != leaderID {
		t.Fatalf("done intent requestedBy = %q, want %q", intent.RequestedBy, leaderID)
	}
	if n := w.callCount(leaderID); n != 1 {
		t.Fatalf("Compact calls = %d, want 1", n)
	}
	waitUntil(t, "compact audit rows", func() bool {
		for _, action := range []string{
			"agent.compact_requested", "agent.compact_queued",
			"agent.compact_running", "agent.compact_done",
		} {
			if managerAuditCount(t, env, action) != 1 {
				return false
			}
		}
		return true
	})
	notices := waitCompactNotices(t, env, leaderID)
	payload := compactNoticePayload(t, notices[0])
	if payload["state"] != compactStateDone || payload["result"] != compactStateDone {
		t.Fatalf("notice payload state/result = %v/%v, want done/done", payload["state"], payload["result"])
	}
	if payload["agentId"] != leaderID {
		t.Fatalf("notice payload agentId = %v, want %s", payload["agentId"], leaderID)
	}
}

// Busy target: the intent stays queued (no Compact call), repeated requests
// return the same queued intent without stacking, and the next idle boundary
// starts it exactly once.
func TestCompactIntentBusyQueuesUntilIdleAndDedupes(t *testing.T) {
	env, w := newCompactEnv(t)
	called := make(chan string, 4)
	w.compact = func(ctx context.Context, agentID string) error {
		called <- agentID
		return nil
	}

	cosID, _ := env.seedCoS()
	leaderID, _, _ := env.createLeader("Leader A")
	setCompactTestStatus(t, env, cosID, shared.AgentIdle)
	setCompactTestStatus(t, env, leaderID, shared.AgentRunning)

	res, serr := env.callTool(cosID, "agent_compact", map[string]any{"agentId": leaderID})
	if serr != nil {
		t.Fatalf("agent_compact (busy): %v", serr)
	}
	if st := res.(map[string]any)["state"]; st != compactStateQueued {
		t.Fatalf("busy tool state = %v, want queued", st)
	}
	// Duplicate request while queued: same state, no second intent.
	res2, serr := env.callTool(cosID, "agent_compact", map[string]any{"agentId": leaderID})
	if serr != nil {
		t.Fatalf("agent_compact duplicate: %v", serr)
	}
	if st := res2.(map[string]any)["state"]; st != compactStateQueued {
		t.Fatalf("duplicate tool state = %v, want queued", st)
	}
	select {
	case id := <-called:
		t.Fatalf("Compact ran while the agent was busy: %s", id)
	case <-time.After(100 * time.Millisecond):
	}

	// The idle boundary (turn.finished -> idle) claims the queued intent.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "completed"}
	waitStatus(t, env, leaderID, shared.AgentIdle)
	select {
	case id := <-called:
		if id != leaderID {
			t.Fatalf("Compact called for %q, want %s", id, leaderID)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Compact was not triggered at the idle boundary")
	}
	waitCompactState(t, env, leaderID, compactStateDone)
	if n := w.callCount(leaderID); n != 1 {
		t.Fatalf("Compact calls = %d, want 1 (queued intent executes once)", n)
	}

	// Another idle event must not re-run a finished intent.
	env.rt.events <- runtime.Event{Type: runtime.EventReady, AgentID: leaderID, Status: shared.AgentIdle}
	time.Sleep(80 * time.Millisecond)
	if n := w.callCount(leaderID); n != 1 {
		t.Fatalf("Compact calls after extra idle event = %d, want 1", n)
	}
}

// runtime.ErrUnsupported becomes failed(reason=unsupported) and the requester
// gets a durable agent.compact notice; the session/agent status is untouched.
func TestCompactIntentUnsupportedFailsAndNotifies(t *testing.T) {
	env, w := newCompactEnv(t)
	w.compact = func(ctx context.Context, agentID string) error { return runtime.ErrUnsupported }

	cosID, _ := env.seedCoS()
	leaderID, _, _ := env.createLeader("Leader A")
	setCompactTestStatus(t, env, cosID, shared.AgentIdle)
	setCompactTestStatus(t, env, leaderID, shared.AgentIdle)

	if _, serr := env.callTool(cosID, "agent_compact", map[string]any{"agentId": leaderID}); serr != nil {
		t.Fatalf("agent_compact: %v", serr)
	}
	intent := waitCompactState(t, env, leaderID, compactStateFailed)
	if intent.Reason != compactFailureUnsupported {
		t.Fatalf("failed reason = %q, want %q", intent.Reason, compactFailureUnsupported)
	}
	waitUntil(t, "agent.compact_failed audit", func() bool {
		return managerAuditCount(t, env, "agent.compact_failed") == 1
	})
	// No fake success, no session reset.
	if st := env.agent(leaderID).Status; st != shared.AgentIdle {
		t.Fatalf("agent status after failed compact = %q, want idle", st)
	}
	notices := waitCompactNotices(t, env, cosID)
	payload := compactNoticePayload(t, notices[0])
	if payload["state"] != compactStateFailed || payload["reason"] != compactFailureUnsupported {
		t.Fatalf("notice payload = state:%v reason:%v, want failed/unsupported",
			payload["state"], payload["reason"])
	}
}

// A non-unsupported failure scrubs agent tokens from the reason, records the
// failed state once, and never retries on later idle boundaries.
func TestCompactIntentFailureScrubsReasonAndDoesNotRetry(t *testing.T) {
	env, w := newCompactEnv(t)
	w.compact = func(ctx context.Context, agentID string) error {
		return errors.New("boom aga_secrettoken_123 while compacting")
	}

	leaderID, _, _ := env.createLeader("周")
	setCompactTestStatus(t, env, leaderID, shared.AgentIdle)

	if _, serr := env.callTool(leaderID, "agent_request_compact", map[string]any{}); serr != nil {
		t.Fatalf("agent_request_compact: %v", serr)
	}
	intent := waitCompactState(t, env, leaderID, compactStateFailed)
	if !strings.Contains(intent.Reason, "boom") {
		t.Fatalf("failed reason = %q, want the boom diagnostic", intent.Reason)
	}
	if strings.Contains(intent.Reason, "aga_secrettoken_123") {
		t.Fatalf("failed reason leaked an agent token: %q", intent.Reason)
	}
	if n := w.callCount(leaderID); n != 1 {
		t.Fatalf("Compact calls = %d, want 1", n)
	}
	// A later idle boundary must not retry the failed intent.
	env.rt.events <- runtime.Event{Type: runtime.EventReady, AgentID: leaderID, Status: shared.AgentIdle}
	time.Sleep(80 * time.Millisecond)
	if n := w.callCount(leaderID); n != 1 {
		t.Fatalf("Compact calls after idle = %d, want 1 (no automatic retry)", n)
	}
	notices := waitCompactNotices(t, env, leaderID)
	payload := compactNoticePayload(t, notices[0])
	if payload["state"] != compactStateFailed {
		t.Fatalf("notice payload state = %v, want failed", payload["state"])
	}
	if strings.Contains(string(notices[0].Payload), "aga_secrettoken_123") {
		t.Fatalf("notice payload leaked an agent token: %s", notices[0].Payload)
	}
}

// Permission matrix for the three compact tools.
func TestCompactToolsPermissions(t *testing.T) {
	env, w := newCompactEnv(t)
	w.compact = func(ctx context.Context, agentID string) error { return nil }

	cosID, _ := env.seedCoS()
	leaderA, _, _ := env.createLeader("Leader A")
	leaderB, _, _ := env.createLeader("Leader B")
	setCompactTestStatus(t, env, cosID, shared.AgentIdle)
	setCompactTestStatus(t, env, leaderA, shared.AgentIdle)
	setCompactTestStatus(t, env, leaderB, shared.AgentIdle)
	niumaA, _, _ := env.spawnWorker(leaderA, map[string]any{"name": "Niuma A"})
	niumaB, _, _ := env.spawnWorker(leaderB, map[string]any{"name": "Niuma B"})
	waitStatus(t, env, niumaA, shared.AgentIdle)
	waitStatus(t, env, niumaB, shared.AgentIdle)

	// agent_compact: CoS -> Leader only.
	if _, serr := env.callTool(leaderA, "agent_compact", map[string]any{"agentId": leaderB}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader calling agent_compact = %v, want TOOL_FORBIDDEN", serr)
	}
	if _, serr := env.callTool(cosID, "agent_compact", map[string]any{"agentId": niumaA}); serr == nil || serr.Code != shared.CodeForbidden || serr.Hint == "" {
		t.Fatalf("agent_compact on niuma = %v, want FORBIDDEN with hint", serr)
	}
	if _, serr := env.callTool(cosID, "agent_compact", map[string]any{"agentId": cosID}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("agent_compact on cos = %v, want FORBIDDEN", serr)
	}
	if res, serr := env.callTool(cosID, "agent_compact", map[string]any{"agentId": leaderA}); serr != nil {
		t.Fatalf("agent_compact cos->leader: %v", serr)
	} else if res.(map[string]any)["state"] == "" {
		t.Fatalf("agent_compact result has no state: %v", res)
	}

	// worker_compact: Leader -> own Niuma only.
	if res, serr := env.callTool(leaderA, "worker_compact", map[string]any{"agentId": niumaA}); serr != nil {
		t.Fatalf("worker_compact own niuma: %v", serr)
	} else if res.(map[string]any)["state"] == "" {
		t.Fatalf("worker_compact result has no state: %v", res)
	}
	if _, serr := env.callTool(leaderA, "worker_compact", map[string]any{"agentId": niumaB}); serr == nil || serr.Code != shared.CodeForbidden || serr.Hint == "" {
		t.Fatalf("worker_compact other leader niuma = %v, want FORBIDDEN with hint", serr)
	}
	if _, serr := env.callTool(leaderA, "worker_compact", map[string]any{"agentId": leaderB}); serr == nil || serr.Hint == "" {
		t.Fatalf("worker_compact non-niuma = %v, want rejection with hint", serr)
	}
	if _, serr := env.callTool(niumaA, "worker_compact", map[string]any{"agentId": niumaA}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma calling worker_compact = %v, want TOOL_FORBIDDEN", serr)
	}

	// agent_request_compact: any agent, no args, self only.
	if res, serr := env.callTool(niumaA, "agent_request_compact", map[string]any{}); serr != nil {
		t.Fatalf("agent_request_compact: %v", serr)
	} else if res.(map[string]any)["agentId"] != niumaA {
		t.Fatalf("agent_request_compact targeted %v, want self %s", res.(map[string]any)["agentId"], niumaA)
	}
	if _, serr := env.callTool(niumaA, "agent_request_compact", map[string]any{"agentId": niumaB}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_request_compact with arg = %v, want BAD_ARG", serr)
	}
}
