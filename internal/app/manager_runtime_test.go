package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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
	return &managerFixture{
		env: env, cosID: cosID, leaderA: leaderA, leaderB: leaderB,
		niumaA: resA.Agent.ID, niumaB: resB.Agent.ID,
		roomA: resA.RoomID, roomB: resB.RoomID, ctx: ctx,
	}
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
		if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionContinue ||
			evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt == "" {
			t.Fatalf("continue error recovery event = %+v", evs)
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
	for _, tool := range []string{"worker_start", "worker_restart", "worker_continue", "worker_reset_session"} {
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
	}
	want := map[string]expect{
		"worker_start":         {family: "worker"},
		"worker_restart":       {family: "worker"},
		"worker_continue":      {family: "worker", hasNote: true},
		"worker_reset_session": {family: "worker"},
		"worker_archive":       {family: "worker"},
		"agent_restart":        {family: "agent"},
		"agent_continue":       {family: "agent", hasNote: true},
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
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties *bool                      `json:"additionalProperties"`
		}
		if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
			t.Fatalf("%s schema is not JSON: %v", name, err)
		}
		if schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Fatalf("%s schema must be a closed object: %s", name, spec.InputSchema)
		}
		if len(schema.Required) != 1 || schema.Required[0] != "agentId" {
			t.Fatalf("%s required = %v, want [agentId]", name, schema.Required)
		}
		wantProps := 1
		if exp.hasNote {
			wantProps = 2
			if _, ok := schema.Properties["note"]; !ok {
				t.Fatalf("%s schema missing note property", name)
			}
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
