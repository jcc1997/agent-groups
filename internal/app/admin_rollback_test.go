package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// rollbackModelCaps advertises one shared model on both runtimes so rollback
// tests can switch between claude and opencode without tripping model checks.
const rollbackModelCaps = `{"runtimes":[` +
	`{"id":"claude","version":"2.1.0","models":["opus","sonnet","shared-model"],"modelsSource":"catalog","modelsStatus":"ok"},` +
	`{"id":"opencode","version":"0.2.0","models":["opencode-go/hy4-flash","shared-model"],"modelsSource":"probe","modelsStatus":"ok"}` +
	`],"modelsRefresh":true}`

func seedRollbackSession(t *testing.T, env *appEnv, agentID, sessionID string) {
	t.Helper()
	if err := env.store.SetAgentSession(context.Background(), agentID, sessionID, nowString()); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if env.app.broker != nil {
		env.app.broker.mu.Lock()
		env.app.broker.sessions[agentID] = sessionID
		env.app.broker.mu.Unlock()
	}
}

func openRollbackErrorEpisode(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	if _, created := env.app.recordErrorEpisode(context.Background(), agentID,
		"model unavailable", runtime.CodeModelUnavailable); !created {
		t.Fatalf("open error episode for %s failed", agentID)
	}
}

func rollbackAuditIDByMarker(t *testing.T, env *appEnv, agentID, marker string) string {
	t.Helper()
	audits, err := env.app.BossConfigAudits(context.Background(), agentID, 50)
	if err != nil {
		t.Fatalf("list config audits: %v", err)
	}
	for _, audit := range audits {
		if strings.Contains(string(audit.After), marker) {
			return audit.ID
		}
	}
	t.Fatalf("config audit with marker %q not found: %+v", marker, audits)
	return ""
}

func requireEffectiveRuntimeModel(t *testing.T, detail shared.AgentDetail, wantRuntime, wantModel string) {
	t.Helper()
	var eff struct {
		Runtime string `json:"runtime"`
		Model   string `json:"model"`
	}
	if err := json.Unmarshal(detail.EffectiveConfig, &eff); err != nil {
		t.Fatalf("decode effective config: %v", err)
	}
	if eff.Runtime != wantRuntime || eff.Model != wantModel {
		t.Fatalf("effective config = %s/%s, want %s/%s", eff.Runtime, eff.Model, wantRuntime, wantModel)
	}
}

func TestBossConfigRollbackRuntimeSwitchClearsSessionAndRecordsSwitch(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "rollback-switch-node", rollbackModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "回滚切换", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	leaderID := leader.Agent.ID

	// Target snapshot: claude/opus.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID,
		[]byte(`{"runtime":"claude","model":"opus","prompt":"回滚目标"}`)); err != nil {
		t.Fatalf("create rollback target: %v", err)
	}
	targetID := rollbackAuditIDByMarker(t, env, leaderID, "回滚目标")

	// Current state: opencode with a session and an open error episode.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID,
		[]byte(`{"runtime":"opencode","model":"shared-model","prompt":"当前状态"}`)); err != nil {
		t.Fatalf("switch to opencode: %v", err)
	}
	seedRollbackSession(t, env, leaderID, "sess-opencode")
	openRollbackErrorEpisode(t, env, leaderID)

	detail, err := env.app.BossConfigRollback(ctx, leaderID, targetID, true)
	if err != nil {
		t.Fatalf("rollback runtime switch: %v", err)
	}
	if detail.Agent.Runtime != "claude" || detail.Agent.Model != "opus" {
		t.Fatalf("agent after rollback = %s/%s, want claude/opus", detail.Agent.Runtime, detail.Agent.Model)
	}
	if detail.Agent.SessionID != "" {
		t.Fatalf("session id after runtime rollback = %q, want cleared", detail.Agent.SessionID)
	}
	if got := env.app.broker.SessionID(leaderID); got != "" {
		t.Fatalf("broker session after runtime rollback = %q, want forgotten", got)
	}

	evs := errorEventsFor(t, env, leaderID)
	if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionSwitchModel ||
		evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt != "" {
		t.Fatalf("error episode after runtime rollback = %+v, want switch_model attempt 2 open", evs)
	}
	actor, target, auditDetail := managerAudit(t, env, "agent.switch_model")
	if actor != shared.BossMemberID || target != leaderID {
		t.Fatalf("agent.switch_model audit actor=%q target=%q, want %q/%q", actor, target, shared.BossMemberID, leaderID)
	}
	for _, want := range []string{
		`"fromRuntime":"opencode"`, `"fromModel":"shared-model"`,
		`"toRuntime":"claude"`, `"toModel":"opus"`,
	} {
		if !strings.Contains(auditDetail, want) {
			t.Fatalf("agent.switch_model audit = %s, missing %q", auditDetail, want)
		}
	}
}

func TestBossConfigRollbackInheritedRuntimeChangeClearsSession(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "rollback-inherit-node", rollbackModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "继承源", Runtime: "claude", Model: "shared-model", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	niuma, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "继承切换", Runtime: "claude", Model: "shared-model", NodeID: node.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID := niuma.Agent.ID

	// Target snapshot: no explicit runtime + inherit=true, so the effective
	// runtime is inherited from the leader (claude). The row runtime stays claude.
	if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID,
		[]byte(`{"runtime":"","model":"shared-model","inheritLeaderConfig":true,"prompt":"继承目标"}`)); err != nil {
		t.Fatalf("create inherited rollback target: %v", err)
	}
	targetID := rollbackAuditIDByMarker(t, env, niumaID, "继承目标")

	// Current state: explicit opencode overrides inheritance. The row runtime is
	// opencode, so the effective runtime is opencode before the rollback.
	if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID,
		[]byte(`{"runtime":"opencode","model":"shared-model","inheritLeaderConfig":true,"prompt":"显式当前"}`)); err != nil {
		t.Fatalf("switch niuma to explicit opencode: %v", err)
	}
	seedRollbackSession(t, env, niumaID, "sess-explicit-opencode")
	openRollbackErrorEpisode(t, env, niumaID)

	detail, err := env.app.BossConfigRollback(ctx, niumaID, targetID, true)
	if err != nil {
		t.Fatalf("rollback inherited runtime change: %v", err)
	}
	// The snapshot has no explicit runtime, so the row keeps its fallback
	// (opencode); the effective runtime changes from explicit opencode to
	// inherited claude and must invalidate the opencode session.
	if detail.Agent.Runtime != "opencode" || detail.Agent.Model != "shared-model" {
		t.Fatalf("niuma row after inherited rollback = %s/%s, want opencode/shared-model",
			detail.Agent.Runtime, detail.Agent.Model)
	}
	requireEffectiveRuntimeModel(t, detail, "claude", "shared-model")
	if detail.Agent.SessionID != "" {
		t.Fatalf("session id after inherited runtime rollback = %q, want cleared", detail.Agent.SessionID)
	}
	if got := env.app.broker.SessionID(niumaID); got != "" {
		t.Fatalf("broker session after inherited runtime rollback = %q, want forgotten", got)
	}
	evs := errorEventsFor(t, env, niumaID)
	if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionSwitchModel ||
		evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt != "" {
		t.Fatalf("error episode after inherited rollback = %+v, want switch_model attempt 2 open", evs)
	}
	actor, target, auditDetail := managerAudit(t, env, "agent.switch_model")
	if actor != shared.BossMemberID || target != niumaID {
		t.Fatalf("agent.switch_model audit actor=%q target=%q, want %q/%q", actor, target, shared.BossMemberID, niumaID)
	}
	for _, want := range []string{
		`"fromRuntime":"opencode"`, `"fromModel":"shared-model"`,
		`"toRuntime":"claude"`, `"toModel":"shared-model"`,
	} {
		if !strings.Contains(auditDetail, want) {
			t.Fatalf("agent.switch_model audit = %s, missing %q", auditDetail, want)
		}
	}
}

func TestBossConfigRollbackSameEffectiveRuntimeKeepsSession(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "rollback-same-eff-node", rollbackModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "同有效值源", Runtime: "claude", Model: "shared-model", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	niuma, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "同有效值", Runtime: "claude", Model: "shared-model", NodeID: node.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID := niuma.Agent.ID

	// Target: runtime empty + inherit=true → effective claude/shared-model.
	if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID,
		[]byte(`{"runtime":"","model":"shared-model","inheritLeaderConfig":true,"prompt":"继承同值目标"}`)); err != nil {
		t.Fatalf("create inherited target: %v", err)
	}
	targetID := rollbackAuditIDByMarker(t, env, niumaID, "继承同值目标")

	// Current: explicit runtime claude + inherit=true → same effective pair.
	if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID,
		[]byte(`{"runtime":"claude","model":"shared-model","inheritLeaderConfig":true,"prompt":"显式同值当前"}`)); err != nil {
		t.Fatalf("set explicit claude: %v", err)
	}
	seedRollbackSession(t, env, niumaID, "sess-keep")
	openRollbackErrorEpisode(t, env, niumaID)

	detail, err := env.app.BossConfigRollback(ctx, niumaID, targetID, true)
	if err != nil {
		t.Fatalf("rollback same effective runtime: %v", err)
	}
	requireEffectiveRuntimeModel(t, detail, "claude", "shared-model")
	if detail.Agent.SessionID != "sess-keep" {
		t.Fatalf("session id after same-effective rollback = %q, want kept", detail.Agent.SessionID)
	}
	if got := env.app.broker.SessionID(niumaID); got != "sess-keep" {
		t.Fatalf("broker session after same-effective rollback = %q, want kept", got)
	}
	evs := errorEventsFor(t, env, niumaID)
	if len(evs) != 1 || evs[0].Attempts != 1 {
		t.Fatalf("error episode after same-effective rollback = %+v, want unchanged attempts=1", evs)
	}
	if got := managerAuditCount(t, env, "agent.switch_model"); got != 0 {
		t.Fatalf("agent.switch_model audit count after same-effective rollback = %d, want 0", got)
	}
}

func TestBossConfigRollbackModelOnlyChangeKeepsSessionAndRecordsSwitch(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "rollback-model-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "回滚模型切换", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	leaderID := leader.Agent.ID

	if _, err := env.app.UpdateAgentConfig(ctx, leaderID,
		[]byte(`{"model":"sonnet","prompt":"旧模型目标"}`)); err != nil {
		t.Fatalf("create model target: %v", err)
	}
	targetID := rollbackAuditIDByMarker(t, env, leaderID, "旧模型目标")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID,
		[]byte(`{"model":"opus","prompt":"当前模型"}`)); err != nil {
		t.Fatalf("set current model: %v", err)
	}
	seedRollbackSession(t, env, leaderID, "sess-model-keep")
	openRollbackErrorEpisode(t, env, leaderID)

	detail, err := env.app.BossConfigRollback(ctx, leaderID, targetID, true)
	if err != nil {
		t.Fatalf("rollback model-only change: %v", err)
	}
	if detail.Agent.Runtime != "claude" || detail.Agent.Model != "sonnet" {
		t.Fatalf("agent after model rollback = %s/%s, want claude/sonnet", detail.Agent.Runtime, detail.Agent.Model)
	}
	if detail.Agent.SessionID != "sess-model-keep" {
		t.Fatalf("session id after model-only rollback = %q, want kept", detail.Agent.SessionID)
	}
	if got := env.app.broker.SessionID(leaderID); got != "sess-model-keep" {
		t.Fatalf("broker session after model-only rollback = %q, want kept", got)
	}
	evs := errorEventsFor(t, env, leaderID)
	if len(evs) != 1 || evs[0].Attempts != 2 || evs[0].RecoveryAction != recoveryActionSwitchModel ||
		evs[0].RecoveryResult != recoveryResultOK || evs[0].RecoveredAt != "" {
		t.Fatalf("error episode after model-only rollback = %+v, want switch_model attempt 2 open", evs)
	}
	_, target, auditDetail := managerAudit(t, env, "agent.switch_model")
	if target != leaderID {
		t.Fatalf("agent.switch_model audit target = %q, want %q", target, leaderID)
	}
	for _, want := range []string{
		`"fromRuntime":"claude"`, `"fromModel":"opus"`,
		`"toRuntime":"claude"`, `"toModel":"sonnet"`,
	} {
		if !strings.Contains(auditDetail, want) {
			t.Fatalf("agent.switch_model audit = %s, missing %q", auditDetail, want)
		}
	}
}

func TestBossConfigRollbackEmptySnapshotModelKeepsRowModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "rollback-empty-model-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "空模型回滚", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	leaderID := leader.Agent.ID

	// Snapshot stored with an empty model (UpdateAgentConfigBy keeps the row
	// model on the way in); rolling back to it must keep the current row model
	// instead of writing an empty agents.model.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID,
		[]byte(`{"model":"","prompt":"空模型目标"}`)); err != nil {
		t.Fatalf("create empty-model target: %v", err)
	}
	targetID := rollbackAuditIDByMarker(t, env, leaderID, "空模型目标")
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID,
		[]byte(`{"model":"sonnet","prompt":"当前模型"}`)); err != nil {
		t.Fatalf("set current model: %v", err)
	}

	detail, err := env.app.BossConfigRollback(ctx, leaderID, targetID, true)
	if err != nil {
		t.Fatalf("rollback empty snapshot model: %v", err)
	}
	if detail.Agent.Model != "sonnet" {
		t.Fatalf("agent model after empty-snapshot rollback = %q, want retained sonnet", detail.Agent.Model)
	}
	if !strings.Contains(string(detail.Config), "空模型目标") {
		t.Fatalf("config after empty-model rollback = %s, want snapshot config", detail.Config)
	}
	// buildAgentSpec resolves the effective pair from config then row fallback,
	// so the retained row model is what the next start will actually use.
	spec, serr := env.app.buildAgentSpec(ctx, detail.Agent)
	if serr != nil {
		t.Fatalf("build agent spec: %v", serr)
	}
	if spec.Runtime != "claude" || spec.Model != "sonnet" {
		t.Fatalf("spawn spec after empty-model rollback = %s/%s, want claude/sonnet", spec.Runtime, spec.Model)
	}
}
