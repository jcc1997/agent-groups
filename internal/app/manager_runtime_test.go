package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

type managerFixture struct {
	env      *appEnv
	cosID    string
	leaderA  string
	leaderB  string
	niumaA   string
	niumaB   string
	roomA    string
	roomB    string
	ctx      context.Context
	fakeName string
}

func newManagerFixture(t *testing.T) *managerFixture {
	t.Helper()
	env := newAppEnv(t)
	ctx := context.Background()
	cosID, _ := env.seedCoS()
	leaderA, _, _ := env.createLeader("Leader A")
	leaderB, _, _ := env.createLeader("Leader B")
	startIdle(t, env, leaderA)
	startIdle(t, env, leaderB)
	resA, err := env.app.CreateNiuma(ctx, leaderA, shared.WorkerCreateInput{
		Name: "Niuma A", Runtime: shared.RuntimeFake, Prompt: "do A",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma A: %v", err)
	}
	resB, err := env.app.CreateNiuma(ctx, leaderB, shared.WorkerCreateInput{
		Name: "Niuma B", Runtime: shared.RuntimeFake, Prompt: "do B",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma B: %v", err)
	}
	waitStatus(t, env, resA.Agent.ID, shared.AgentIdle)
	waitStatus(t, env, resB.Agent.ID, shared.AgentIdle)
	for _, id := range []string{leaderA, leaderB, resA.Agent.ID, resB.Agent.ID} {
		waitAgentReadyEvent(t, env, id)
	}
	return &managerFixture{
		env: env, cosID: cosID, leaderA: leaderA, leaderB: leaderB,
		niumaA: resA.Agent.ID, niumaB: resB.Agent.ID,
		roomA: resA.RoomID, roomB: resB.RoomID, ctx: ctx,
	}
}

// waitAgentReadyEvent waits until the startup EventReady for agentID has been
// consumed and published. Otherwise a late ready event can overwrite a status
// the test writes directly (for example stalled) after waitStatus sees idle.
func waitAgentReadyEvent(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	waitUntil(t, "ready event for "+agentID, func() bool {
		replay, _, cancel := env.app.Bus().Subscribe(0, 512)
		cancel()
		for _, ev := range replay {
			if ev.Type != "agent.status" {
				continue
			}
			var payload struct {
				Agent  struct{ ID string } `json:"agent"`
				Reason string              `json:"reason"`
			}
			if json.Unmarshal(ev.Data, &payload) == nil && payload.Agent.ID == agentID && payload.Reason == string(runtime.EventReady) {
				return true
			}
		}
		return false
	})
}

func managerCall(t *testing.T, env *appEnv, actor, tool string, args any) (map[string]any, *shared.Error) {
	t.Helper()
	out, serr := env.callTool(actor, tool, args)
	if serr != nil {
		return nil, serr
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("tool %s result is not an object: %T", tool, out)
	}
	return m, nil
}

func managerAudit(t *testing.T, env *appEnv, action string) (actorID, target, detail string) {
	t.Helper()
	err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(target, ''), COALESCE(detail, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`,
		action,
	).Scan(&actorID, &target, &detail)
	if err != nil {
		t.Fatalf("read audit %q: %v", action, err)
	}
	return actorID, target, detail
}

func managerAuditCount(t *testing.T, env *appEnv, action string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatalf("count audit %q: %v", action, err)
	}
	return n
}

func managerAuditDelegated(t *testing.T, env *appEnv, action string) (actorID, target, delegatedBy string) {
	t.Helper()
	err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(target, ''), COALESCE(delegated_by, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`,
		action,
	).Scan(&actorID, &target, &delegatedBy)
	if err != nil {
		t.Fatalf("read audit %q: %v", action, err)
	}
	return actorID, target, delegatedBy
}

func managerInjectError(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	env.rt.events <- runtime.Event{
		Type: runtime.EventStatus, AgentID: agentID, Status: shared.AgentError,
		Error: "model bad-model unavailable", ErrorCode: runtime.CodeModelUnavailable,
	}
	waitStatus(t, env, agentID, shared.AgentError)
	waitErrorEventCount(t, env, agentID, 1)
}

func TestManagerContinueIdleSendsReminder(t *testing.T) {
	f := newManagerFixture(t)
	beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
	beforeAudits := managerAuditCount(t, f.env, "agent.continue")
	out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "已把模型换成 opencode-go/deepseek-v4.1-flash",
	})
	if serr != nil {
		t.Fatalf("worker_continue idle: %v", serr)
	}
	if out["continued"] != true || out["status"] != shared.AgentIdle {
		t.Fatalf("worker_continue result = %v", out)
	}
	if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns {
		t.Fatalf("idle continue spawned unexpectedly")
	}
	sends := f.env.waitSends(f.niumaA, 1)
	if len(sends) != 1 {
		t.Fatalf("sends = %+v, want one continue reminder", sends)
	}
	for _, want := range []string{"继续", "已把模型换成 opencode-go/deepseek-v4.1-flash", "no_reply"} {
		if !strings.Contains(sends[0].text, want) {
			t.Fatalf("continue reminder missing %q: %q", want, sends[0].text)
		}
	}
	actor, target, detail := managerAudit(t, f.env, "agent.continue")
	if actor != f.leaderA || target != f.niumaA {
		t.Fatalf("agent.continue audit actor=%q target=%q, want %q/%q", actor, target, f.leaderA, f.niumaA)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(detail), &d); err != nil {
		t.Fatalf("decode continue audit: %v", err)
	}
	if d["previousStatus"] != shared.AgentIdle || d["started"] != false || d["targetRole"] != shared.RoleNiuma {
		t.Fatalf("continue audit detail = %v", d)
	}
	if got := managerAuditCount(t, f.env, "agent.continue"); got != beforeAudits+1 {
		t.Fatalf("agent.continue audit count = %d, want %d", got, beforeAudits+1)
	}
}

func TestManagerContinueRecoversErrorAndStopped(t *testing.T) {
	t.Run("error after config fix restarts and continues", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_config", map[string]any{
			"agentId": f.niumaA, "model": "fixed-model",
		}); serr != nil {
			t.Fatalf("worker_config fix: %v", serr)
		}
		beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
		out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
			"agentId": f.niumaA, "note": "模型已修好",
		})
		if serr != nil {
			t.Fatalf("worker_continue error: %v", serr)
		}
		if out["status"] != shared.AgentIdle {
			t.Fatalf("continue error status = %v, want idle", out["status"])
		}
		if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns+1 {
			t.Fatalf("continue error did not restart runtime")
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
		evs := errorEventsFor(t, f.env, f.niumaA)
		// attempts: 1 initial error + 1 worker_config switch_model + 1 continue.
		if len(evs) != 1 || evs[0].Attempts != 3 || evs[0].RecoveryAction != recoveryActionContinue ||
			evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt == "" {
			t.Fatalf("continue error recovery event = %+v", evs)
		}
		if got := managerAuditCount(t, f.env, "agent.switch_model"); got != 1 {
			t.Fatalf("agent.switch_model audit count = %d, want 1", got)
		}
		sends := f.env.waitSends(f.niumaA, 1)
		if len(sends) != 1 || !strings.Contains(sends[0].text, "模型已修好") {
			t.Fatalf("continue error sends = %+v", sends)
		}
		ap := f.env.agent(f.niumaA)
		if ap.Model != "fixed-model" {
			t.Fatalf("restarted agent model = %q, want fixed-model", ap.Model)
		}
	})

	t.Run("failed restart does not enqueue reminder", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		f.env.rt.setSpawnErr(f.niumaA, shared.NewError(runtime.CodeModelUnavailable, "still unavailable"))
		beforeSends := len(f.env.rt.sendsFor(f.niumaA))
		beforeAudits := managerAuditCount(t, f.env, "agent.continue")
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA}); serr == nil {
			t.Fatalf("continue with failing spawn succeeded")
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentError)
		evs := errorEventsFor(t, f.env, f.niumaA)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionContinue ||
			evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" {
			t.Fatalf("failed continue event = %+v", evs)
		}
		actor, target, detail := managerAudit(t, f.env, "agent.continue")
		if actor != f.leaderA || target != f.niumaA || !strings.Contains(detail, `"result":"failed"`) {
			t.Fatalf("failed continue audit actor=%q target=%q detail=%s", actor, target, detail)
		}
		if got := managerAuditCount(t, f.env, "agent.continue"); got != beforeAudits+1 {
			t.Fatalf("failed continue audit count = %d, want %d", got, beforeAudits+1)
		}
		time.Sleep(150 * time.Millisecond)
		if got := len(f.env.rt.sendsFor(f.niumaA)); got != beforeSends {
			t.Fatalf("failed continue sent reminders: %+v", f.env.rt.sendsFor(f.niumaA))
		}
	})

	t.Run("stopped starts and continues", func(t *testing.T) {
		f := newManagerFixture(t)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_stop", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_stop: %v", serr)
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentStopped)
		beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_continue stopped: %v", serr)
		}
		if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns+1 {
			t.Fatalf("stopped continue did not start runtime")
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
		sends := f.env.waitSends(f.niumaA, 1)
		if len(sends) != 1 || !strings.Contains(sends[0].text, "继续") {
			t.Fatalf("stopped continue sends = %+v", sends)
		}
	})

	t.Run("running conflict has no side effects", func(t *testing.T) {
		f := newManagerFixture(t)
		f.env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: f.niumaA}
		waitStatus(t, f.env, f.niumaA, shared.AgentRunning)
		beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
		beforeSends := len(f.env.rt.sendsFor(f.niumaA))
		_, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA})
		if serr == nil || serr.Code != shared.CodeConflict {
			t.Fatalf("continue running: want CONFLICT, got %v", serr)
		}
		if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns || len(f.env.rt.sendsFor(f.niumaA)) != beforeSends {
			t.Fatalf("running continue triggered side effects")
		}
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentRunning {
			t.Fatalf("running status changed to %q", got)
		}
	})

	t.Run("note too long rejected", func(t *testing.T) {
		f := newManagerFixture(t)
		_, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
			"agentId": f.niumaA, "note": strings.Repeat("字", 1001),
		})
		if serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("long note: want BAD_ARG, got %v", serr)
		}
	})
}

func TestManagerAgentContinueCoSAndFallback(t *testing.T) {
	f := newManagerFixture(t)
	// CoS -> leader: primary manager path.
	before := len(f.env.rt.sendsFor(f.leaderA))
	out, serr := managerCall(t, f.env, f.cosID, "agent_continue", map[string]any{
		"agentId": f.leaderA, "note": "模型可用了",
	})
	if serr != nil {
		t.Fatalf("agent_continue leader: %v", serr)
	}
	if out["continued"] != true || out["status"] != shared.AgentIdle {
		t.Fatalf("agent_continue result = %v", out)
	}
	if actor, target, delegated := managerAuditDelegated(t, f.env, "agent.continue"); actor != f.cosID || target != f.leaderA || delegated != shared.BossMemberID {
		t.Fatalf("agent_continue audit actor=%q target=%q delegated=%q", actor, target, delegated)
	}
	sends := f.env.waitSends(f.leaderA, before+1)
	if !strings.Contains(sends[len(sends)-1].text, "模型可用了") {
		t.Fatalf("leader continue reminder = %q", sends[len(sends)-1].text)
	}

	// CoS global fallback on a niuma is still available.
	if _, serr := managerCall(t, f.env, f.cosID, "agent_continue", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("agent_continue niuma fallback: %v", serr)
	}
	waitSends := f.env.waitSends(f.niumaA, 1)
	if len(waitSends) == 0 {
		t.Fatalf("niuma fallback continue did not send reminder")
	}
}

func TestManagerContinuePermissions(t *testing.T) {
	f := newManagerFixture(t)
	// Leader cannot target another leader's niuma or a leader.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaB}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("cross-leader worker_continue: want FORBIDDEN, got %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.leaderB}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("leader worker_continue on leader: want NOT_FOUND, got %v", serr)
	}
	// Niuma cannot use either continue tool.
	if _, serr := managerCall(t, f.env, f.niumaA, "worker_continue", map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma worker_continue: want TOOL_FORBIDDEN, got %v", serr)
	}
	// Leader cannot call agent_continue; CoS cannot call worker_continue.
	if _, serr := managerCall(t, f.env, f.leaderA, "agent_continue", map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader agent_continue: want TOOL_FORBIDDEN, got %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.cosID, "worker_continue", map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("cos worker_continue: want TOOL_FORBIDDEN, got %v", serr)
	}
	// CoS cannot manage the cos singleton.
	if _, serr := managerCall(t, f.env, f.cosID, "agent_continue", map[string]any{"agentId": f.cosID}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("cos agent_continue on cos: want FORBIDDEN, got %v", serr)
	}
	if got := len(f.env.rt.sendsFor(f.niumaB)); got != 0 {
		t.Fatalf("rejected continue sent %d reminders", got)
	}
}

func TestManagerStartWorker(t *testing.T) {
	f := newManagerFixture(t)
	// Stopped -> start.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_stop", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_stop: %v", serr)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentStopped)
	before := f.env.rt.spawnCountFor(f.niumaA)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("worker_start stopped: %v", serr)
	}
	if out["status"] != shared.AgentIdle || f.env.rt.spawnCountFor(f.niumaA) != before+1 {
		t.Fatalf("worker_start stopped result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.niumaA)-before)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	actor, target, _ := managerAudit(t, f.env, "agent.start")
	if actor != f.leaderA || target != f.niumaA {
		t.Fatalf("worker_start audit actor=%q target=%q", actor, target)
	}
	// Idle -> idempotent no-op.
	before = f.env.rt.spawnCountFor(f.niumaA)
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_start idle: %v", serr)
	}
	if f.env.rt.spawnCountFor(f.niumaA) != before {
		t.Fatalf("worker_start idle respawned")
	}
	// Error -> stop+start recovery.
	managerInjectError(t, f.env, f.niumaA)
	before = f.env.rt.spawnCountFor(f.niumaA)
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_start error: %v", serr)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	if f.env.rt.spawnCountFor(f.niumaA) != before+1 {
		t.Fatalf("worker_start error did not spawn")
	}
	evs := errorEventsFor(t, f.env, f.niumaA)
	if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionRetry ||
		evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt == "" {
		t.Fatalf("worker_start error recovery event = %+v", evs)
	}
	// Archived -> conflict.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_archive", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_archive: %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("worker_start archived: want CONFLICT, got %v", serr)
	}
}

func TestManagerRestartWorkerAndCoS(t *testing.T) {
	f := newManagerFixture(t)
	// Leader restarts own errored niuma.
	managerInjectError(t, f.env, f.niumaA)
	before := f.env.rt.spawnCountFor(f.niumaA)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_restart", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("worker_restart: %v", serr)
	}
	if out["status"] != shared.AgentIdle || f.env.rt.spawnCountFor(f.niumaA) != before+1 {
		t.Fatalf("worker_restart result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.niumaA)-before)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	evs := errorEventsFor(t, f.env, f.niumaA)
	if len(evs) != 1 || evs[0].RecoveryAction != recoveryActionRestart || evs[0].RecoveredAt == "" {
		t.Fatalf("worker_restart recovery event = %+v", evs)
	}
	if actor, target, _ := managerAudit(t, f.env, "agent.restart"); actor != f.leaderA || target != f.niumaA {
		t.Fatalf("worker_restart audit actor=%q target=%q", actor, target)
	}
	// CoS restarts a leader.
	before = f.env.rt.spawnCountFor(f.leaderA)
	if _, serr := managerCall(t, f.env, f.cosID, "agent_restart", map[string]any{"agentId": f.leaderA}); serr != nil {
		t.Fatalf("agent_restart leader: %v", serr)
	}
	if f.env.rt.spawnCountFor(f.leaderA) != before+1 {
		t.Fatalf("agent_restart leader did not restart")
	}
	waitStatus(t, f.env, f.leaderA, shared.AgentIdle)
	// Permissions.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_restart", map[string]any{"agentId": f.niumaB}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("cross-leader worker_restart: want FORBIDDEN, got %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "agent_restart", map[string]any{"agentId": f.leaderA}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader agent_restart: want TOOL_FORBIDDEN, got %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.cosID, "agent_restart", map[string]any{"agentId": f.cosID}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("cos agent_restart on cos: want FORBIDDEN, got %v", serr)
	}
}

func TestManagerResetSessionWorkerAndCoS(t *testing.T) {
	f := newManagerFixture(t)
	setSession := func(id, sess string) {
		if err := f.env.store.SetAgentSession(f.ctx, id, sess, nowString()); err != nil {
			t.Fatalf("set session: %v", err)
		}
	}
	setSession(f.niumaA, "sess-a")
	before := f.env.rt.spawnCountFor(f.niumaA)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_reset_session", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("worker_reset_session: %v", serr)
	}
	if out["status"] != shared.AgentIdle || f.env.rt.spawnCountFor(f.niumaA) != before+1 {
		t.Fatalf("worker_reset_session result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.niumaA)-before)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	if got := f.env.agent(f.niumaA).SessionID; got != "" {
		t.Fatalf("session after reset = %q, want empty", got)
	}
	if actor, target, _ := managerAudit(t, f.env, "agent.reset_session"); actor != f.leaderA || target != f.niumaA {
		t.Fatalf("worker_reset_session audit actor=%q target=%q", actor, target)
	}

	setSession(f.leaderA, "sess-leader")
	before = f.env.rt.spawnCountFor(f.leaderA)
	if _, serr := managerCall(t, f.env, f.cosID, "agent_reset_session", map[string]any{"agentId": f.leaderA}); serr != nil {
		t.Fatalf("agent_reset_session: %v", serr)
	}
	if f.env.rt.spawnCountFor(f.leaderA) != before+1 {
		t.Fatalf("agent_reset_session did not restart running leader")
	}
	waitStatus(t, f.env, f.leaderA, shared.AgentIdle)
	if got := f.env.agent(f.leaderA).SessionID; got != "" {
		t.Fatalf("leader session after reset = %q, want empty", got)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_reset_session", map[string]any{"agentId": f.niumaB}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("cross-leader worker_reset_session: want FORBIDDEN, got %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.cosID, "agent_reset_session", map[string]any{"agentId": f.cosID}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("cos agent_reset_session on cos: want FORBIDDEN, got %v", serr)
	}
	// Stopped niuma: reset only clears session and keeps status=stopped (no spawn).
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_stop", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_stop: %v", serr)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentStopped)
	setSession(f.niumaA, "sess-stopped")
	before = f.env.rt.spawnCountFor(f.niumaA)
	out, serr = managerCall(t, f.env, f.leaderA, "worker_reset_session", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("worker_reset_session stopped: %v", serr)
	}
	if out["status"] != shared.AgentStopped || f.env.rt.spawnCountFor(f.niumaA) != before {
		t.Fatalf("worker_reset_session stopped result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.niumaA)-before)
	}
	if got := f.env.agent(f.niumaA).SessionID; got != "" {
		t.Fatalf("stopped session after reset = %q, want empty", got)
	}
	// Archived cannot be reset.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_archive", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_archive: %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_reset_session", map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("reset archived: want CONFLICT, got %v", serr)
	}
}

func TestManagerArchiveWorker(t *testing.T) {
	f := newManagerFixture(t)
	beforeStops := f.env.rt.stopsFor(f.niumaA)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_archive", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("worker_archive: %v", serr)
	}
	if out["archived"] != true {
		t.Fatalf("worker_archive result = %v", out)
	}
	agent := f.env.agent(f.niumaA)
	if agent.Status != shared.AgentArchived {
		t.Fatalf("archived status = %q", agent.Status)
	}
	if f.env.rt.stopsFor(f.niumaA) != beforeStops+1 {
		t.Fatalf("worker_archive did not stop runtime")
	}
	if actor, target, _ := managerAudit(t, f.env, "agent.delete"); actor != f.leaderA || target != f.niumaA {
		t.Fatalf("worker_archive audit actor=%q target=%q", actor, target)
	}
	// Archived is terminal for lifecycle actions.
	for _, tool := range []string{"worker_start", "worker_restart", "worker_continue", "worker_reset_session", "worker_stop"} {
		if _, serr := managerCall(t, f.env, f.leaderA, tool, map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeConflict {
			t.Fatalf("%s on archived: want CONFLICT, got %v", tool, serr)
		}
	}
	// Cross-leader archive forbidden.
	if _, serr := managerCall(t, f.env, f.leaderB, "worker_archive", map[string]any{"agentId": f.niumaB}); serr != nil {
		t.Fatalf("own archive: %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_archive", map[string]any{"agentId": f.niumaB}); serr == nil || (serr.Code != shared.CodeForbidden && serr.Code != shared.CodeConflict) {
		t.Fatalf("cross archive: %v", serr)
	}
}

func TestManagerConfigProviderAndDiagnostics(t *testing.T) {
	f := newManagerFixture(t)
	// worker_config accepts provider and persists it into config.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_config", map[string]any{
		"agentId": f.niumaA, "provider": "new-provider", "model": "new-model",
	}); serr != nil {
		t.Fatalf("worker_config provider: %v", serr)
	}
	cfgRaw, err := f.env.store.GetAgentConfig(f.ctx, f.niumaA)
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	cfg, cerr := agents.Decode(cfgRaw)
	if cerr != nil {
		t.Fatalf("decode config: %v", cerr)
	}
	if cfg.Provider != "new-provider" || cfg.Model != "new-model" {
		t.Fatalf("worker_config persisted provider/model = %q/%q", cfg.Provider, cfg.Model)
	}
	// The new provider/model takes effect on the next spawn (worker_restart).
	beforeRestart := f.env.rt.spawnCountFor(f.niumaA)
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_restart", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("worker_restart after provider change: %v", serr)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	if f.env.rt.spawnCountFor(f.niumaA) != beforeRestart+1 {
		t.Fatalf("worker_restart after provider change did not spawn")
	}
	spec, ok := f.env.rt.spawnSpecFor(f.niumaA)
	if !ok || spec.Provider != "new-provider" || spec.Model != "new-model" {
		t.Fatalf("spawn spec after provider change = %+v ok=%v", spec, ok)
	}

	// Diagnostics: worker_list and agent_get expose lastError fields.
	managerInjectError(t, f.env, f.niumaA)
	out, serr := managerCall(t, f.env, f.leaderA, "worker_list", map[string]any{"status": shared.AgentError})
	if serr != nil {
		t.Fatalf("worker_list: %v", serr)
	}
	workers, _ := out["workers"].([]any)
	if len(workers) != 1 {
		t.Fatalf("worker_list error result = %v", out)
	}
	w0, _ := workers[0].(map[string]any)
	wa, _ := w0["agent"].(map[string]any)
	if wa["id"] != f.niumaA || wa["lastErrorKind"] != "model_unavailable" ||
		wa["lastErrorCode"] != runtime.CodeModelUnavailable || wa["lastError"] == "" || wa["lastErrorAt"] == "" {
		t.Fatalf("worker_list diagnostic agent = %v", wa)
	}
	rawGot, serr := f.env.callToolFull(f.cosID, "agent_get", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("agent_get: %v", serr)
	}
	got, _ := rawGot.(map[string]any)
	ga, _ := got["agent"].(map[string]any)
	if ga["lastErrorKind"] != "model_unavailable" || ga["lastError"] == "" {
		t.Fatalf("agent_get diagnostic agent = %v", ga)
	}
}

func TestManagerContinueBlockedStates(t *testing.T) {
	for _, status := range []string{shared.AgentStarting, shared.AgentStalled} {
		t.Run(status, func(t *testing.T) {
			f := newManagerFixture(t)
			if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, status, "sess-"+status, nowString()); err != nil {
				t.Fatalf("set status %s: %v", status, err)
			}
			beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
			beforeSends := len(f.env.rt.sendsFor(f.niumaA))
			beforeAudits := managerAuditCount(t, f.env, "agent.continue")
			_, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA})
			if serr == nil || serr.Code != shared.CodeConflict {
				t.Fatalf("continue %s: want CONFLICT, got %v", status, serr)
			}
			if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns || len(f.env.rt.sendsFor(f.niumaA)) != beforeSends {
				t.Fatalf("continue %s triggered side effects", status)
			}
			if got := f.env.agent(f.niumaA).Status; got != status {
				t.Fatalf("continue %s changed status to %q", status, got)
			}
			if got := managerAuditCount(t, f.env, "agent.continue"); got != beforeAudits {
				t.Fatalf("continue %s wrote audit: %d -> %d", status, beforeAudits, got)
			}
		})
	}
	t.Run("created starts and continues", func(t *testing.T) {
		f := newManagerFixture(t)
		if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, shared.AgentCreated, "", nowString()); err != nil {
			t.Fatalf("set created: %v", err)
		}
		before := f.env.rt.spawnCountFor(f.niumaA)
		out, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA})
		if serr != nil {
			t.Fatalf("continue created: %v", serr)
		}
		if out["status"] != shared.AgentIdle || f.env.rt.spawnCountFor(f.niumaA) != before+1 {
			t.Fatalf("continue created result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.niumaA)-before)
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
		if sends := f.env.waitSends(f.niumaA, 1); len(sends) != 1 || !strings.Contains(sends[0].text, "继续") {
			t.Fatalf("continue created sends = %+v", sends)
		}
		actor, target, detail := managerAudit(t, f.env, "agent.continue")
		var d map[string]any
		if err := json.Unmarshal([]byte(detail), &d); err != nil {
			t.Fatalf("decode created continue audit: %v", err)
		}
		if actor != f.leaderA || target != f.niumaA || d["previousStatus"] != shared.AgentCreated || d["started"] != true {
			t.Fatalf("continue created audit actor=%q target=%q detail=%s", actor, target, detail)
		}
	})
}

func TestManagerContinueDoesNotReplayOldMessages(t *testing.T) {
	f := newManagerFixture(t)
	const oldText = "旧消息-不应重放"
	if _, serr := f.env.callTool(f.leaderA, "room_say", map[string]any{
		"roomId": f.roomA,
		"messages": []map[string]any{
			{"kind": "text", "content": []any{oldText}},
		},
	}); serr != nil {
		t.Fatalf("leader room_say: %v", serr)
	}
	first := f.env.waitSends(f.niumaA, 1)
	if len(first) != 1 || !strings.Contains(first[0].text, oldText) {
		t.Fatalf("old message not delivered: %+v", first)
	}
	before := len(f.env.rt.sendsFor(f.niumaA))
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "继续处理",
	}); serr != nil {
		t.Fatalf("worker_continue: %v", serr)
	}
	sends := f.env.waitSends(f.niumaA, before+1)
	if len(sends) != before+1 {
		t.Fatalf("continue sends = %d, want %d", len(sends), before+1)
	}
	for _, s := range sends[before:] {
		if strings.Contains(s.text, oldText) {
			t.Fatalf("continue replayed old message: %q", s.text)
		}
		if !strings.Contains(s.text, "继续") || !strings.Contains(s.text, "继续处理") {
			t.Fatalf("continue reminder = %q", s.text)
		}
	}
}

func TestManagerStartRecoversStalled(t *testing.T) {
	t.Run("worker_start stalled resumes same session", func(t *testing.T) {
		f := newManagerFixture(t)
		if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, shared.AgentStalled, "sess-stalled", nowString()); err != nil {
			t.Fatalf("set stalled: %v", err)
		}
		before := f.env.rt.spawnCountFor(f.niumaA)
		out, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
		if serr != nil {
			t.Fatalf("worker_start stalled: %v", serr)
		}
		if out["status"] != shared.AgentIdle || f.env.rt.spawnCountFor(f.niumaA) != before+1 {
			t.Fatalf("worker_start stalled result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.niumaA)-before)
		}
		spec, ok := f.env.rt.spawnSpecFor(f.niumaA)
		if !ok || spec.SessionID != "sess-stalled" {
			t.Fatalf("stalled start spec = %+v ok=%v, want session sess-stalled", spec, ok)
		}
		ag := f.env.agent(f.niumaA)
		if ag.Status != shared.AgentIdle || ag.SessionID != "sess-stalled" {
			t.Fatalf("stalled agent after start = %+v", ag)
		}
	})
	t.Run("agent_start stalled leader", func(t *testing.T) {
		f := newManagerFixture(t)
		if err := f.env.store.UpdateAgentStatus(f.ctx, f.leaderA, shared.AgentStalled, "sess-leader", nowString()); err != nil {
			t.Fatalf("set stalled: %v", err)
		}
		before := f.env.rt.spawnCountFor(f.leaderA)
		out, serr := managerCall(t, f.env, f.cosID, "agent_start", map[string]any{"agentId": f.leaderA})
		if serr != nil {
			t.Fatalf("agent_start stalled: %v", serr)
		}
		if out["status"] != shared.AgentIdle || f.env.rt.spawnCountFor(f.leaderA) != before+1 {
			t.Fatalf("agent_start stalled result=%v spawns=%d", out, f.env.rt.spawnCountFor(f.leaderA)-before)
		}
	})
	t.Run("failed worker_start records failed recovery and no audit", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		f.env.rt.setSpawnErr(f.niumaA, shared.NewError(runtime.CodeModelUnavailable, "still unavailable"))
		beforeAudits := managerAuditCount(t, f.env, "agent.start")
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr == nil {
			t.Fatalf("worker_start with failing spawn succeeded")
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentError)
		evs := errorEventsFor(t, f.env, f.niumaA)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionRetry ||
			evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" {
			t.Fatalf("failed worker_start recovery event = %+v", evs)
		}
		if got := managerAuditCount(t, f.env, "agent.start"); got != beforeAudits {
			t.Fatalf("failed worker_start wrote agent.start audit: %d -> %d", beforeAudits, got)
		}
	})
}

func TestManagerWorkerToolPermissionMatrix(t *testing.T) {
	f := newManagerFixture(t)
	workerTools := []string{
		"worker_start", "worker_restart", "worker_continue", "worker_reset_session", "worker_archive",
	}
	actors := []struct {
		name   string
		actor  string
		target string
		code   string
	}{
		{"niuma", f.niumaA, f.niumaB, shared.CodeToolForbidden},
		{"cos", f.cosID, f.niumaB, shared.CodeToolForbidden},
		{"cross-leader", f.leaderA, f.niumaB, shared.CodeForbidden},
		{"leader-target", f.leaderA, f.leaderB, shared.CodeNotFound},
	}
	ids := []string{f.niumaA, f.niumaB, f.leaderA, f.leaderB}
	beforeSpawns := map[string]int{}
	beforeStops := map[string]int{}
	beforeSends := map[string]int{}
	for _, id := range ids {
		beforeSpawns[id] = f.env.rt.spawnCountFor(id)
		beforeStops[id] = f.env.rt.stopsFor(id)
		beforeSends[id] = len(f.env.rt.sendsFor(id))
	}
	actions := []string{"agent.start", "agent.restart", "agent.continue", "agent.reset_session", "agent.delete"}
	beforeAudits := map[string]int{}
	for _, action := range actions {
		beforeAudits[action] = managerAuditCount(t, f.env, action)
	}
	for _, tool := range workerTools {
		for _, tc := range actors {
			if _, serr := managerCall(t, f.env, tc.actor, tool, map[string]any{"agentId": tc.target}); serr == nil || serr.Code != tc.code {
				t.Fatalf("%s as %s: want %s, got %v", tool, tc.name, tc.code, serr)
			}
		}
		if _, serr := managerCall(t, f.env, f.leaderA, tool, map[string]any{}); serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("%s without agentId: want BAD_ARG, got %v", tool, serr)
		}
	}
	for _, id := range ids {
		if f.env.rt.spawnCountFor(id) != beforeSpawns[id] || f.env.rt.stopsFor(id) != beforeStops[id] {
			t.Fatalf("denied worker tool changed runtime counts for %s", id)
		}
		if len(f.env.rt.sendsFor(id)) != beforeSends[id] {
			t.Fatalf("denied worker tool sent to %s", id)
		}
	}
	for _, action := range actions {
		if got := managerAuditCount(t, f.env, action); got != beforeAudits[action] {
			t.Fatalf("denied worker tool wrote %s audit: %d -> %d", action, beforeAudits[action], got)
		}
	}
	if got := f.env.agent(f.niumaB).Status; got != shared.AgentIdle {
		t.Fatalf("denied worker tool changed niumaB status to %q", got)
	}
}

func TestManagerAgentToolPermissionsFallbackAndArchive(t *testing.T) {
	f := newManagerFixture(t)
	agentTools := []string{"agent_restart", "agent_continue", "agent_reset_session"}
	ids := []string{f.niumaA, f.niumaB, f.leaderA, f.leaderB, f.cosID}
	beforeSpawns := map[string]int{}
	for _, id := range ids {
		beforeSpawns[id] = f.env.rt.spawnCountFor(id)
	}
	beforeContinue := managerAuditCount(t, f.env, "agent.continue")

	// Only cos may call agent_*; the cos singleton itself is not a valid target.
	for _, tool := range agentTools {
		for _, actor := range []string{f.leaderA, f.niumaA} {
			if _, serr := managerCall(t, f.env, actor, tool, map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeToolForbidden {
				t.Fatalf("%s as %s: want TOOL_FORBIDDEN, got %v", tool, actor, serr)
			}
		}
		if _, serr := managerCall(t, f.env, f.cosID, tool, map[string]any{"agentId": f.cosID}); serr == nil || serr.Code != shared.CodeForbidden {
			t.Fatalf("%s on cos: want FORBIDDEN, got %v", tool, serr)
		}
		if _, serr := managerCall(t, f.env, f.cosID, tool, map[string]any{"agentId": "ag_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
			t.Fatalf("%s missing: want NOT_FOUND, got %v", tool, serr)
		}
	}
	if _, serr := managerCall(t, f.env, f.cosID, "agent_continue", map[string]any{"agentId": f.niumaA, "note": strings.Repeat("字", 1001)}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_continue long note: want BAD_ARG, got %v", serr)
	}
	if _, serr := managerCall(t, f.env, f.cosID, "agent_continue", map[string]any{}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_continue without agentId: want BAD_ARG, got %v", serr)
	}
	for _, id := range ids {
		if f.env.rt.spawnCountFor(id) != beforeSpawns[id] {
			t.Fatalf("denied agent tool spawned %s", id)
		}
	}
	if got := managerAuditCount(t, f.env, "agent.continue"); got != beforeContinue {
		t.Fatalf("denied agent tool wrote continue audit: %d -> %d", beforeContinue, got)
	}

	// CoS global fallback still manages a niuma.
	beforeRestart := f.env.rt.spawnCountFor(f.niumaA)
	if _, serr := managerCall(t, f.env, f.cosID, "agent_restart", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("agent_restart niuma fallback: %v", serr)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	if f.env.rt.spawnCountFor(f.niumaA) != beforeRestart+1 {
		t.Fatalf("agent_restart niuma fallback did not spawn")
	}
	if actor, target, delegated := managerAuditDelegated(t, f.env, "agent.restart"); actor != f.cosID || target != f.niumaA || delegated != shared.BossMemberID {
		t.Fatalf("agent_restart fallback audit actor=%q target=%q delegated=%q", actor, target, delegated)
	}
	if err := f.env.store.SetAgentSession(f.ctx, f.niumaA, "sess-fallback", nowString()); err != nil {
		t.Fatalf("set session: %v", err)
	}
	beforeReset := f.env.rt.spawnCountFor(f.niumaA)
	if _, serr := managerCall(t, f.env, f.cosID, "agent_reset_session", map[string]any{"agentId": f.niumaA}); serr != nil {
		t.Fatalf("agent_reset_session niuma fallback: %v", serr)
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
	if f.env.rt.spawnCountFor(f.niumaA) != beforeReset+1 {
		t.Fatalf("agent_reset_session niuma fallback did not spawn")
	}
	if got := f.env.agent(f.niumaA).SessionID; got != "" {
		t.Fatalf("agent_reset_session fallback session = %q, want empty", got)
	}
	if actor, target, delegated := managerAuditDelegated(t, f.env, "agent.reset_session"); actor != f.cosID || target != f.niumaA || delegated != shared.BossMemberID {
		t.Fatalf("agent_reset_session fallback audit actor=%q target=%q delegated=%q", actor, target, delegated)
	}

	// Archived leader is terminal for all new CoS runtime tools.
	if _, serr := managerCall(t, f.env, f.cosID, "agent_delete", map[string]any{"agentId": f.leaderA}); serr != nil {
		t.Fatalf("agent_delete leader: %v", serr)
	}
	if actor, target, delegated := managerAuditDelegated(t, f.env, "agent.delete"); actor != f.cosID || target != f.leaderA || delegated != shared.BossMemberID {
		t.Fatalf("agent_delete audit actor=%q target=%q delegated=%q", actor, target, delegated)
	}
	beforeArchivedSpawns := f.env.rt.spawnCountFor(f.leaderA)
	for _, tool := range agentTools {
		if _, serr := managerCall(t, f.env, f.cosID, tool, map[string]any{"agentId": f.leaderA}); serr == nil || serr.Code != shared.CodeConflict {
			t.Fatalf("%s on archived leader: want CONFLICT, got %v", tool, serr)
		}
	}
	if f.env.rt.spawnCountFor(f.leaderA) != beforeArchivedSpawns {
		t.Fatalf("archived leader was spawned by a rejected tool")
	}
	if got := f.env.agent(f.leaderA).Status; got != shared.AgentArchived {
		t.Fatalf("archived leader status = %q", got)
	}
}

func TestManagerToolsRegisteredAndSchemas(t *testing.T) {
	specs := map[string]ToolSpec{}
	for _, spec := range (&App{}).ToolSpecs() {
		if _, dup := specs[spec.Name]; dup {
			t.Fatalf("tool %q registered more than once", spec.Name)
		}
		specs[spec.Name] = spec
	}
	if len(specs) != wantToolCount {
		t.Fatalf("tool count = %d, want %d", len(specs), wantToolCount)
	}
	type expect struct {
		hasNote bool
		family  string
		batch   bool
	}
	want := map[string]expect{
		"worker_start":         {family: "worker"},
		"worker_restart":       {family: "worker"},
		"worker_continue":      {family: "worker", hasNote: true},
		"worker_reset_session": {family: "worker"},
		"worker_archive":       {family: "worker"},
		"agent_restart":        {family: "agent", batch: true},
		"agent_continue":       {family: "agent", hasNote: true, batch: true},
		"agent_reset_session":  {family: "agent"},
	}
	for name, exp := range want {
		spec, ok := specs[name]
		if !ok {
			t.Fatalf("tool %q is not registered", name)
		}
		switch exp.family {
		case "worker":
			if !strings.Contains(spec.Description, "leader 专用") || !strings.Contains(spec.Description, "自己名下") {
				t.Fatalf("%s description missing leader ownership rule: %s", name, spec.Description)
			}
		case "agent":
			if !strings.Contains(spec.Description, "仅 cos") || !strings.Contains(spec.Description, "不能操作 cos") {
				t.Fatalf("%s description missing cos rule: %s", name, spec.Description)
			}
		}
		var schema struct {
			Type                 string                        `json:"type"`
			Properties           map[string]json.RawMessage    `json:"properties"`
			Required             []string                      `json:"required"`
			AnyOf                []struct{ Required []string } `json:"anyOf"`
			AdditionalProperties *bool                         `json:"additionalProperties"`
		}
		if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
			t.Fatalf("%s schema is not JSON: %v", name, err)
		}
		if schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Fatalf("%s schema must be a closed object: %s", name, spec.InputSchema)
		}
		if exp.batch {
			if len(schema.Required) != 0 {
				t.Fatalf("%s required = %v, want none (anyOf agentId|agentIds)", name, schema.Required)
			}
			anyOfSeen := map[string]bool{}
			for _, alt := range schema.AnyOf {
				for _, req := range alt.Required {
					anyOfSeen[req] = true
				}
			}
			if !anyOfSeen["agentId"] || !anyOfSeen["agentIds"] {
				t.Fatalf("%s anyOf = %v, want agentId and agentIds", name, schema.AnyOf)
			}
		} else if len(schema.Required) != 1 || schema.Required[0] != "agentId" {
			t.Fatalf("%s required = %v, want [agentId]", name, schema.Required)
		}
		wantProps := 1
		if exp.hasNote {
			wantProps = 2
			if _, ok := schema.Properties["note"]; !ok {
				t.Fatalf("%s schema missing note property", name)
			}
		}
		if exp.batch {
			if _, ok := schema.Properties["agentIds"]; !ok {
				t.Fatalf("%s schema missing agentIds property", name)
			}
			wantProps++
		}
		if _, ok := schema.Properties["agentId"]; !ok || len(schema.Properties) != wantProps {
			t.Fatalf("%s properties = %v, want agentId%s", name, schema.Properties, map[bool]string{true: "+note", false: ""}[exp.hasNote])
		}
	}
	cfgSpec, ok := specs["worker_config"]
	if !ok {
		t.Fatalf("worker_config not registered")
	}
	var cfgSchema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(cfgSpec.InputSchema, &cfgSchema); err != nil {
		t.Fatalf("worker_config schema: %v", err)
	}
	if _, ok := cfgSchema.Properties["provider"]; !ok {
		t.Fatalf("worker_config schema missing provider: %s", cfgSpec.InputSchema)
	}
}

func TestManagerNewToolsRejectUnknownArgs(t *testing.T) {
	f := newManagerFixture(t)
	cases := []struct {
		actor string
		tool  string
		args  map[string]any
	}{
		{f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA, "bogus": true}},
		{f.leaderA, "worker_restart", map[string]any{"agentId": f.niumaA, "bogus": true}},
		{f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA, "notes": "typo field"}},
		{f.leaderA, "worker_reset_session", map[string]any{"agentId": f.niumaA, "bogus": true}},
		{f.leaderA, "worker_archive", map[string]any{"agentId": f.niumaA, "bogus": true}},
		{f.cosID, "agent_restart", map[string]any{"agentId": f.niumaA, "bogus": true}},
		{f.cosID, "agent_continue", map[string]any{"agentId": f.niumaA, "notes": "typo field"}},
		{f.cosID, "agent_reset_session", map[string]any{"agentId": f.niumaA, "bogus": true}},
	}
	beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
	beforeSends := len(f.env.rt.sendsFor(f.niumaA))
	actions := []string{"agent.start", "agent.restart", "agent.continue", "agent.reset_session", "agent.delete"}
	beforeAudits := map[string]int{}
	for _, action := range actions {
		beforeAudits[action] = managerAuditCount(t, f.env, action)
	}
	for _, tc := range cases {
		if _, serr := managerCall(t, f.env, tc.actor, tc.tool, tc.args); serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("%s unknown arg: want BAD_ARG, got %v", tc.tool, serr)
		}
	}
	if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns || len(f.env.rt.sendsFor(f.niumaA)) != beforeSends {
		t.Fatalf("rejected unknown-arg calls had runtime side effects")
	}
	for _, action := range actions {
		if got := managerAuditCount(t, f.env, action); got != beforeAudits[action] {
			t.Fatalf("rejected unknown-arg calls wrote %s audit: %d -> %d", action, beforeAudits[action], got)
		}
	}
}

func TestManagerWorkerConfigRuntimeSession(t *testing.T) {
	setSession := func(t *testing.T, f *managerFixture, id, sess string) {
		t.Helper()
		if err := f.env.store.SetAgentSession(f.ctx, id, sess, nowString()); err != nil {
			t.Fatalf("set session: %v", err)
		}
	}

	t.Run("runtime unchanged keeps session on restart", func(t *testing.T) {
		f := newManagerFixture(t)
		setSession(t, f, f.niumaA, "sess-keep")
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_config", map[string]any{
			"agentId": f.niumaA, "model": "new-model", "provider": "new-provider",
		}); serr != nil {
			t.Fatalf("worker_config model/provider: %v", serr)
		}
		if got := f.env.agent(f.niumaA).SessionID; got != "sess-keep" {
			t.Fatalf("session after model/provider change = %q, want kept", got)
		}
		before := f.env.rt.spawnCountFor(f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_restart", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_restart: %v", serr)
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
		if f.env.rt.spawnCountFor(f.niumaA) != before+1 {
			t.Fatalf("worker_restart did not spawn")
		}
		spec, ok := f.env.rt.spawnSpecFor(f.niumaA)
		if !ok || spec.SessionID != "sess-keep" || spec.Model != "new-model" || spec.Provider != "new-provider" {
			t.Fatalf("runtime-unchanged restart spec = %+v ok=%v", spec, ok)
		}
		// A later continue also keeps the same session.
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_continue: %v", serr)
		}
		if got := f.env.agent(f.niumaA).SessionID; got != "sess-keep" {
			t.Fatalf("session after continue = %q, want kept", got)
		}
	})

	t.Run("runtime change clears session for restart and continue", func(t *testing.T) {
		f := newManagerFixture(t)
		setSession(t, f, f.niumaA, "sess-old")
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_config", map[string]any{
			"agentId": f.niumaA, "runtime": shared.RuntimeDSH,
		}); serr != nil {
			t.Fatalf("worker_config runtime: %v", serr)
		}
		if got := f.env.agent(f.niumaA).SessionID; got != "" {
			t.Fatalf("session after runtime change = %q, want cleared", got)
		}
		before := f.env.rt.spawnCountFor(f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_restart", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_restart after runtime change: %v", serr)
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
		if f.env.rt.spawnCountFor(f.niumaA) != before+1 {
			t.Fatalf("worker_restart after runtime change did not spawn")
		}
		spec, ok := f.env.rt.spawnSpecFor(f.niumaA)
		if !ok || spec.SessionID != "" || spec.Runtime != shared.RuntimeDSH {
			t.Fatalf("restart after runtime change spec = %+v ok=%v, want empty session on dsh", spec, ok)
		}
		if got := f.env.agent(f.niumaA).SessionID; got != "" {
			t.Fatalf("session after runtime-change restart = %q, want empty", got)
		}

		// Continue after a runtime change starts on a fresh session too.
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_stop", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_stop: %v", serr)
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentStopped)
		setSession(t, f, f.niumaA, "sess-cont-old")
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_config", map[string]any{
			"agentId": f.niumaA, "runtime": shared.RuntimeClaude,
		}); serr != nil {
			t.Fatalf("worker_config runtime claude: %v", serr)
		}
		if got := f.env.agent(f.niumaA).SessionID; got != "" {
			t.Fatalf("session after second runtime change = %q, want cleared", got)
		}
		before = f.env.rt.spawnCountFor(f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{"agentId": f.niumaA}); serr != nil {
			t.Fatalf("worker_continue after runtime change: %v", serr)
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentIdle)
		if f.env.rt.spawnCountFor(f.niumaA) != before+1 {
			t.Fatalf("worker_continue after runtime change did not spawn")
		}
		spec, ok = f.env.rt.spawnSpecFor(f.niumaA)
		if !ok || spec.SessionID != "" || spec.Runtime != shared.RuntimeClaude {
			t.Fatalf("continue after runtime change spec = %+v ok=%v, want empty session on claude", spec, ok)
		}
	})

	t.Run("runtime or model change records switch_model", func(t *testing.T) {
		f := newManagerFixture(t)
		managerInjectError(t, f.env, f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_config", map[string]any{
			"agentId": f.niumaA, "runtime": shared.RuntimeDSH, "model": "new-model",
		}); serr != nil {
			t.Fatalf("worker_config during error: %v", serr)
		}
		evs := errorEventsFor(t, f.env, f.niumaA)
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionSwitchModel ||
			evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt != "" {
			t.Fatalf("switch_model recovery event = %+v", evs)
		}
		if actor, target, _ := managerAudit(t, f.env, "agent.switch_model"); actor != f.leaderA || target != f.niumaA {
			t.Fatalf("agent.switch_model audit actor=%q target=%q", actor, target)
		}
	})
}

func TestManagerLongLastErrorCompactInline(t *testing.T) {
	f := newManagerFixture(t)
	long := strings.Repeat("错", 1000) // 3000 UTF-8 bytes; compact view must truncate
	f.env.app.setLastErrorWithCode(f.niumaA, long, runtime.CodeModelUnavailable)

	out, serr := managerCall(t, f.env, f.leaderA, "worker_list", map[string]any{})
	if serr != nil {
		t.Fatalf("worker_list: %v", serr)
	}
	if truncated, _ := out["truncated"].(bool); truncated {
		t.Fatalf("worker_list with long lastError spilled instead of staying inline: %v", out)
	}
	workers, _ := out["workers"].([]any)
	if len(workers) != 1 {
		t.Fatalf("worker_list workers = %v", out)
	}
	w0, _ := workers[0].(map[string]any)
	wa, _ := w0["agent"].(map[string]any)
	lastErr, _ := wa["lastError"].(string)
	if utf8.RuneCountInString(lastErr) != compactLastErrorMaxRunes+1 || !strings.HasSuffix(lastErr, "…") ||
		!strings.HasPrefix(lastErr, strings.Repeat("错", compactLastErrorMaxRunes)) {
		t.Fatalf("worker_list compact lastError runes=%d suffix=%q", utf8.RuneCountInString(lastErr), lastErr)
	}
	if wa["lastErrorKind"] != "model_unavailable" || wa["lastErrorCode"] != runtime.CodeModelUnavailable || wa["lastErrorAt"] == "" {
		t.Fatalf("worker_list lost lastError diagnostics: %v", wa)
	}

	// agent_get carries detailed config/effectiveConfig and may legitimately
	// spill its envelope, but its compact agent view must still truncate
	// lastError and keep kind/code/at.
	gotRaw, serr := f.env.callToolFull(f.cosID, "agent_get", map[string]any{"agentId": f.niumaA})
	if serr != nil {
		t.Fatalf("agent_get: %v", serr)
	}
	got, _ := gotRaw.(map[string]any)
	ga, _ := got["agent"].(map[string]any)
	gotErr, _ := ga["lastError"].(string)
	if utf8.RuneCountInString(gotErr) != compactLastErrorMaxRunes+1 || !strings.HasSuffix(gotErr, "…") {
		t.Fatalf("agent_get compact lastError runes=%d suffix=%q", utf8.RuneCountInString(gotErr), gotErr)
	}
	if ga["lastErrorKind"] != "model_unavailable" || ga["lastErrorCode"] != runtime.CodeModelUnavailable || ga["lastErrorAt"] == "" {
		t.Fatalf("agent_get lost lastError diagnostics: %v", ga)
	}
}

func TestManagerContinueDuplicateCallsAreExplicit(t *testing.T) {
	f := newManagerFixture(t)
	beforeSpawns := f.env.rt.spawnCountFor(f.niumaA)
	beforeAudits := managerAuditCount(t, f.env, "agent.continue")

	// Each explicit call sends one new reminder and writes one audit row; there
	// is no implicit idempotency key / dedupe for continue.
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "first",
	}); serr != nil {
		t.Fatalf("first worker_continue: %v", serr)
	}
	if sends := f.env.waitSends(f.niumaA, 1); len(sends) != 1 || !strings.Contains(sends[0].text, "first") {
		t.Fatalf("first continue sends = %+v", sends)
	}
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_continue", map[string]any{
		"agentId": f.niumaA, "note": "second",
	}); serr != nil {
		t.Fatalf("second worker_continue: %v", serr)
	}
	sends := f.env.waitSends(f.niumaA, 2)
	if len(sends) != 2 || !strings.Contains(sends[1].text, "second") {
		t.Fatalf("duplicate continue sends = %+v", sends)
	}
	if f.env.rt.spawnCountFor(f.niumaA) != beforeSpawns {
		t.Fatalf("duplicate continue respawned an idle agent")
	}
	if got := managerAuditCount(t, f.env, "agent.continue"); got != beforeAudits+2 {
		t.Fatalf("duplicate continue audits = %d, want %d", got, beforeAudits+2)
	}
}

func TestManagerLifecycleSerializedWithSlowSpawn(t *testing.T) {
	type asyncErr = *shared.Error
	callAsync := func(t *testing.T, f *managerFixture, actor, tool string, args map[string]any) <-chan asyncErr {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal %s args: %v", tool, err)
		}
		ch := make(chan asyncErr, 1)
		go func() {
			_, cerr := f.env.app.CallTool(context.Background(), actor, tool, raw)
			if cerr == nil {
				ch <- nil
				return
			}
			se, _ := shared.AsError(cerr)
			ch <- se
		}()
		return ch
	}
	waitAsync := func(t *testing.T, ch <-chan asyncErr) asyncErr {
		t.Helper()
		select {
		case err := <-ch:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent lifecycle action")
			return nil
		}
	}
	slowSpawn := func(t *testing.T, f *managerFixture, agentID string) (entered chan struct{}, release chan struct{}) {
		t.Helper()
		entered = make(chan struct{})
		release = make(chan struct{})
		var once sync.Once
		f.env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
			if spec.AgentID == agentID {
				once.Do(func() { close(entered) })
				<-release
			}
			return nil
		})
		return entered, release
	}
	waitEntered := func(t *testing.T, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("spawn hook was not entered")
		}
	}
	assertBlocked := func(t *testing.T, ch <-chan asyncErr, what string) {
		t.Helper()
		select {
		case err := <-ch:
			t.Fatalf("%s completed while spawn was blocked (err=%v)", what, err)
		case <-time.After(60 * time.Millisecond):
		}
	}
	setStopped := func(t *testing.T, f *managerFixture) {
		t.Helper()
		if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("set stopped: %v", err)
		}
	}

	t.Run("archive during slow start ends archived", func(t *testing.T) {
		f := newManagerFixture(t)
		setStopped(t, f)
		entered, release := slowSpawn(t, f, f.niumaA)
		before := f.env.rt.spawnCountFor(f.niumaA)
		startCh := callAsync(t, f, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
		waitEntered(t, entered)
		archiveCh := callAsync(t, f, f.leaderA, "worker_archive", map[string]any{"agentId": f.niumaA})
		assertBlocked(t, archiveCh, "worker_archive")
		close(release)
		if err := waitAsync(t, startCh); err != nil {
			t.Fatalf("worker_start: %v", err)
		}
		if err := waitAsync(t, archiveCh); err != nil {
			t.Fatalf("worker_archive: %v", err)
		}
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentArchived {
			t.Fatalf("final status = %q, want archived", got)
		}
		if got := f.env.rt.spawnCountFor(f.niumaA); got != before+1 {
			t.Fatalf("spawns = %d, want %d", got, before+1)
		}
		time.Sleep(80 * time.Millisecond)
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentArchived {
			t.Fatalf("late event revived archived agent to %q", got)
		}
	})

	t.Run("stop during slow start ends stopped", func(t *testing.T) {
		f := newManagerFixture(t)
		setStopped(t, f)
		entered, release := slowSpawn(t, f, f.niumaA)
		before := f.env.rt.spawnCountFor(f.niumaA)
		startCh := callAsync(t, f, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
		waitEntered(t, entered)
		stopCh := callAsync(t, f, f.leaderA, "worker_stop", map[string]any{"agentId": f.niumaA})
		assertBlocked(t, stopCh, "worker_stop")
		close(release)
		if err := waitAsync(t, startCh); err != nil {
			t.Fatalf("worker_start: %v", err)
		}
		if err := waitAsync(t, stopCh); err != nil {
			t.Fatalf("worker_stop: %v", err)
		}
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentStopped {
			t.Fatalf("final status = %q, want stopped", got)
		}
		if got := f.env.rt.spawnCountFor(f.niumaA); got != before+1 {
			t.Fatalf("spawns = %d, want %d", got, before+1)
		}
		time.Sleep(80 * time.Millisecond)
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentStopped {
			t.Fatalf("late event changed stopped agent to %q", got)
		}
	})

	t.Run("concurrent starts do not duplicate spawn", func(t *testing.T) {
		f := newManagerFixture(t)
		setStopped(t, f)
		entered, release := slowSpawn(t, f, f.niumaA)
		before := f.env.rt.spawnCountFor(f.niumaA)
		start1 := callAsync(t, f, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
		waitEntered(t, entered)
		start2 := callAsync(t, f, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
		assertBlocked(t, start2, "second worker_start")
		close(release)
		if err := waitAsync(t, start1); err != nil {
			t.Fatalf("first worker_start: %v", err)
		}
		if err := waitAsync(t, start2); err != nil {
			t.Fatalf("second worker_start: %v", err)
		}
		if got := f.env.rt.spawnCountFor(f.niumaA); got != before+1 {
			t.Fatalf("spawns = %d, want %d (no duplicate spawn)", got, before+1)
		}
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentIdle {
			t.Fatalf("final status = %q, want idle", got)
		}
	})

	t.Run("continue during slow start waits then reminds", func(t *testing.T) {
		f := newManagerFixture(t)
		setStopped(t, f)
		entered, release := slowSpawn(t, f, f.niumaA)
		before := f.env.rt.spawnCountFor(f.niumaA)
		startCh := callAsync(t, f, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
		waitEntered(t, entered)
		continueCh := callAsync(t, f, f.leaderA, "worker_continue", map[string]any{
			"agentId": f.niumaA, "note": "after start",
		})
		assertBlocked(t, continueCh, "worker_continue")
		close(release)
		if err := waitAsync(t, startCh); err != nil {
			t.Fatalf("worker_start: %v", err)
		}
		if err := waitAsync(t, continueCh); err != nil {
			t.Fatalf("worker_continue: %v", err)
		}
		if got := f.env.rt.spawnCountFor(f.niumaA); got != before+1 {
			t.Fatalf("spawns = %d, want %d", got, before+1)
		}
		sends := f.env.waitSends(f.niumaA, 1)
		if len(sends) != 1 || !strings.Contains(sends[0].text, "after start") {
			t.Fatalf("continue sends = %+v", sends)
		}
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentIdle {
			t.Fatalf("final status = %q, want idle", got)
		}
	})
}

func TestStartAgentDoesNotOverwriteConcurrentArchiveStatus(t *testing.T) {
	t.Run("spawn success", func(t *testing.T) {
		f := newManagerFixture(t)
		if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("set stopped: %v", err)
		}
		f.env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
			if spec.AgentID == f.niumaA {
				if err := f.env.store.UpdateAgentStatus(context.Background(), f.niumaA, shared.AgentArchived, "", nowString()); err != nil {
					return err
				}
			}
			return nil
		})
		before := f.env.rt.spawnCountFor(f.niumaA)
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr == nil || serr.Code != shared.CodeConflict {
			t.Fatalf("worker_start with concurrent archive: want CONFLICT, got %v", serr)
		}
		time.Sleep(50 * time.Millisecond)
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentArchived {
			t.Fatalf("status after late start completion = %q, want archived", got)
		}
		if f.env.rt.spawnCountFor(f.niumaA) != before+1 {
			t.Fatalf("spawn count = %d, want %d", f.env.rt.spawnCountFor(f.niumaA), before+1)
		}
	})

	t.Run("spawn failure", func(t *testing.T) {
		f := newManagerFixture(t)
		if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, shared.AgentStopped, "", nowString()); err != nil {
			t.Fatalf("set stopped: %v", err)
		}
		f.env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
			if spec.AgentID == f.niumaA {
				if err := f.env.store.UpdateAgentStatus(context.Background(), f.niumaA, shared.AgentArchived, "", nowString()); err != nil {
					return err
				}
				return shared.NewError(runtime.CodeModelUnavailable, "boom")
			}
			return nil
		})
		if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr == nil {
			t.Fatalf("worker_start with failing spawn succeeded")
		}
		if got := f.env.agent(f.niumaA).Status; got != shared.AgentArchived {
			t.Fatalf("status after failed spawn = %q, want archived", got)
		}
		if evs := errorEventsFor(t, f.env, f.niumaA); len(evs) != 0 {
			t.Fatalf("failed spawn over archived opened error events: %+v", evs)
		}
	})
}

func TestStartAgentSpawnFailureAfterFatalEventCountsAttempt(t *testing.T) {
	f := newManagerFixture(t)
	if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, shared.AgentStopped, "", nowString()); err != nil {
		t.Fatalf("set stopped: %v", err)
	}
	f.env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
		if spec.AgentID != f.niumaA {
			return nil
		}
		// Simulate a runtime fatal event winning the status race while Spawn
		// is still in flight, before Spawn returns its own error.
		f.env.rt.events <- runtime.Event{
			Type: runtime.EventFatal, AgentID: f.niumaA,
			Error: "fatal during spawn", ErrorCode: runtime.CodeModelUnavailable,
		}
		waitStatus(t, f.env, f.niumaA, shared.AgentError)
		waitErrorEventCount(t, f.env, f.niumaA, 1)
		return shared.NewError(runtime.CodeModelUnavailable, "spawn failed after fatal")
	})
	if _, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA}); serr == nil {
		t.Fatalf("worker_start with failing spawn succeeded")
	}
	waitStatus(t, f.env, f.niumaA, shared.AgentError)
	evs := errorEventsFor(t, f.env, f.niumaA)
	if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionRetry ||
		evs[0].RecoveryResult != recoveryResultFailed || evs[0].RecoveredAt != "" {
		t.Fatalf("spawn-failure-after-fatal episode = %+v, want one episode attempts=2 retry/failed", evs)
	}
	ag := f.env.agent(f.niumaA)
	if ag.Status != shared.AgentError || ag.LastError != "fatal during spawn" {
		t.Fatalf("agent after spawn-failure-after-fatal = %+v, want error with event lastError", ag)
	}
	// recordErrorEpisode inserts the episode row first and sends the
	// agent.error Notice right after; data_version based polling can observe
	// the row before the async notice insert commits (and a premature
	// t.Fatalf cancels the test ctx mid-insert). Wait for the notice instead
	// of asserting immediately, then still pin exactly one per episode.
	waitUntil(t, "leader agent.error notice", func() bool {
		return len(agentErrorNotices(t, f.env, f.leaderA)) == 1
	})
	if notices := agentErrorNotices(t, f.env, f.leaderA); len(notices) != 1 {
		t.Fatalf("leader agent.error notices = %d, want 1 (no duplicate episode notice)", len(notices))
	}
}

func TestStartAgentIdempotentWhenStatusBecameIdleBeforeStarting(t *testing.T) {
	for _, initial := range []string{shared.AgentStalled, shared.AgentStarting} {
		t.Run(initial, func(t *testing.T) {
			f := newManagerFixture(t)
			if err := f.env.store.UpdateAgentStatus(f.ctx, f.niumaA, initial, "sess-before", nowString()); err != nil {
				t.Fatalf("set %s: %v", initial, err)
			}
			oldHook := startBeforeStatusHook
			t.Cleanup(func() { startBeforeStatusHook = oldHook })
			startBeforeStatusHook = func(agentID string) {
				if agentID != f.niumaA {
					return
				}
				if err := f.env.store.UpdateAgentStatus(context.Background(), f.niumaA, shared.AgentIdle, "", nowString()); err != nil {
					t.Fatalf("flip to idle in pre-start hook: %v", err)
				}
			}
			before := f.env.rt.spawnCountFor(f.niumaA)
			out, serr := managerCall(t, f.env, f.leaderA, "worker_start", map[string]any{"agentId": f.niumaA})
			if serr != nil {
				t.Fatalf("worker_start when %s became idle pre-start: %v", initial, serr)
			}
			if out["status"] != shared.AgentIdle {
				t.Fatalf("worker_start result = %v, want idle", out)
			}
			if f.env.rt.spawnCountFor(f.niumaA) != before {
				t.Fatalf("pre-start idempotent start spawned unexpectedly")
			}
			ag := f.env.agent(f.niumaA)
			if ag.Status != shared.AgentIdle || ag.SessionID != "sess-before" {
				t.Fatalf("agent after pre-start idempotent start = %+v", ag)
			}
		})
	}
}
