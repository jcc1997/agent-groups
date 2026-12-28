package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// nodeModelCaps is a modern node capability snapshot: two runtimes, each with
// a reported model list (claude catalog, opencode probe).
const nodeModelCaps = `{"runtimes":[` +
	`{"id":"claude","version":"2.1.0","models":["sonnet","opus","haiku"],"modelsSource":"catalog","modelsStatus":"ok"},` +
	`{"id":"opencode","version":"0.2.0","models":["opencode-go/hy4-flash","opencode-go/deepseek-v4.1-flash"],"modelsSource":"probe","modelsStatus":"ok"}` +
	`],"modelsRefresh":true}`

func requireAppErrContains(t *testing.T, err error, code string, substrings ...string) *shared.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want %s", code)
	}
	se, ok := shared.AsError(err)
	if !ok || se.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
	for _, want := range substrings {
		if !strings.Contains(se.Message, want) {
			t.Fatalf("error message %q missing %q", se.Message, want)
		}
	}
	return se
}

func TestCreateLeaderValidatesNodeRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "macbook", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)

	// Normal paths: advertised runtime + listed model (catalog and probe).
	for _, tc := range []struct{ runtime, model string }{
		{"claude", "opus"},
		{"opencode", "opencode-go/hy4-flash"},
	} {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "正常-" + tc.runtime, Runtime: tc.runtime, Model: tc.model,
		})
		if err != nil {
			t.Fatalf("create leader runtime=%s model=%s: %v", tc.runtime, tc.model, err)
		}
		if res.Agent.Runtime != tc.runtime || res.Agent.Model != tc.model {
			t.Fatalf("created agent = runtime %q model %q, want %q/%q", res.Agent.Runtime, res.Agent.Model, tc.runtime, tc.model)
		}
	}

	before, err := env.store.ListAgents(ctx)
	if err != nil {
		t.Fatalf("list agents: %v", err)
	}

	// Model not in that node's reported runtime list.
	_, err = env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "坏模型", Runtime: "claude", Model: "gpt-9"})
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "gpt-9", "claude", "macbook")

	// Runtime not advertised by the node.
	_, err = env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "缺运行时", Runtime: "codex", Model: "anything"})
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "codex", "macbook")

	after, err := env.store.ListAgents(ctx)
	if err != nil {
		t.Fatalf("list agents after rejects: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("rejected creates persisted agents: before=%d after=%d", len(before), len(after))
	}
}

func TestCreateNiumaValidatesNodeRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "niuma-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "周", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}

	// Normal: empty model inherits the leader's listed model.
	created, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "正常继承", Runtime: "claude",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	if created.Agent.Model != "opus" {
		t.Fatalf("inherited niuma model = %q, want opus", created.Agent.Model)
	}

	before, err := env.app.ListAgentsFiltered(ctx, leader.Agent.ID, shared.RoleNiuma)
	if err != nil {
		t.Fatalf("list niuma before: %v", err)
	}

	// Explicit model not in the node's list for that runtime.
	_, err = env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "坏模型", Runtime: "claude", Model: "bad-model",
	}, shared.BossMemberID)
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "bad-model", "claude", "niuma-node")

	// Runtime not advertised by the node.
	_, err = env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "缺运行时", Runtime: "codex", Model: "anything",
	}, shared.BossMemberID)
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "codex", "niuma-node")

	// Offline target node: rejected at creation, no row written.
	rawJoin, _, err := env.app.IssueNodeJoinToken(ctx)
	if err != nil {
		t.Fatalf("issue join token: %v", err)
	}
	offline, err := env.app.JoinNode(ctx, shared.NodeJoinInput{
		Token: rawJoin, Name: "offline-niuma-node", Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(nodeModelCaps),
	})
	if err != nil {
		t.Fatalf("join offline node: %v", err)
	}
	_, err = env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "离线", Runtime: "claude", Model: "opus", NodeID: offline.Node.ID,
	}, shared.BossMemberID)
	requireAppErrContains(t, err, shared.CodeNodeOffline, "offline-niuma-node", "offline")

	after, err := env.app.ListAgentsFiltered(ctx, leader.Agent.ID, shared.RoleNiuma)
	if err != nil {
		t.Fatalf("list niuma after: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("rejected niuma creates persisted rows: before=%d after=%d", len(before), len(after))
	}
}

func TestLegacyOrUnsupportedNodeModelsSkipModelValidation(t *testing.T) {
	cases := []struct {
		name string
		caps string
	}{
		{"legacy omitted model fields", `{"runtimes":[{"id":"claude","version":"1.0.0"}]}`},
		{"empty modelsStatus", `{"runtimes":[{"id":"claude","models":[],"modelsStatus":""}]}`},
		{"unsupported modelsStatus", `{"runtimes":[{"id":"claude","modelsSource":"none","modelsStatus":"unsupported"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newNodeModeEnv(t)
			node := addTestNode(t, env, "old-node", tc.caps, nil)
			env.app.SetLocalNodeID(node.ID)
			res, err := env.app.CreateLeader(context.Background(), shared.CreateAgentInput{
				Name: "老节点", Runtime: "claude", Model: "any-model-42",
			})
			if err != nil {
				t.Fatalf("old node model should not be validated: %v", err)
			}
			if res.Agent.Model != "any-model-42" {
				t.Fatalf("created model = %q, want any-model-42", res.Agent.Model)
			}
		})
	}
}

func TestUpdateAgentConfigValidatesNodeRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "update-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "改配置", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	agentID := leader.Agent.ID

	// Model-only patch to an unlisted model is rejected and leaves the row intact.
	_, err = env.app.UpdateAgentConfig(ctx, agentID, []byte(`{"model":"bad-model"}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "bad-model", "claude", "update-node")
	detail, err := env.app.GetAgentDetail(ctx, agentID)
	if err != nil {
		t.Fatalf("get detail: %v", err)
	}
	if detail.Agent.Model != "opus" || detail.Agent.Runtime != "claude" {
		t.Fatalf("rejected model patch mutated agent: %s/%s", detail.Agent.Runtime, detail.Agent.Model)
	}

	// Runtime-only patch to a runtime the node does not advertise is rejected.
	_, err = env.app.UpdateAgentConfig(ctx, agentID, []byte(`{"runtime":"codex"}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "codex", "update-node")
	detail, _ = env.app.GetAgentDetail(ctx, agentID)
	if detail.Agent.Runtime != "claude" || detail.Agent.Model != "opus" {
		t.Fatalf("rejected runtime patch mutated agent: %s/%s", detail.Agent.Runtime, detail.Agent.Model)
	}

	// Valid runtime + model switch succeeds.
	detail, err = env.app.UpdateAgentConfig(ctx, agentID, []byte(`{"runtime":"opencode","model":"opencode-go/hy4-flash"}`))
	if err != nil {
		t.Fatalf("valid runtime/model switch: %v", err)
	}
	if detail.Agent.Runtime != "opencode" || detail.Agent.Model != "opencode-go/hy4-flash" {
		t.Fatalf("switched agent = %s/%s", detail.Agent.Runtime, detail.Agent.Model)
	}

	// Changing node to an offline node is rejected with NODE_OFFLINE.
	rawJoin, _, err := env.app.IssueNodeJoinToken(ctx)
	if err != nil {
		t.Fatalf("issue join token: %v", err)
	}
	offline, err := env.app.JoinNode(ctx, shared.NodeJoinInput{
		Token: rawJoin, Name: "offline-target", Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(nodeModelCaps),
	})
	if err != nil {
		t.Fatalf("join offline node: %v", err)
	}
	_, err = env.app.UpdateAgentConfig(ctx, agentID, []byte(`{"nodeId":"`+offline.Node.ID+`"}`))
	requireAppErrContains(t, err, shared.CodeNodeOffline, "offline-target", "offline")

	// Changing node to another online node validates the current runtime/model
	// against that node's capabilities: missing runtime then missing model then
	// a matching combination succeeds.
	node2 := addTestNode(t, env, "second-update-node",
		`{"runtimes":[{"id":"claude","models":["sonnet"],"modelsStatus":"ok"}]}`, nil)
	_, err = env.app.UpdateAgentConfig(ctx, agentID, []byte(`{"nodeId":"`+node2.ID+`"}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "opencode", "second-update-node")
	_, err = env.app.UpdateAgentConfig(ctx, agentID,
		[]byte(`{"nodeId":"`+node2.ID+`","runtime":"claude","model":"opus"}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "opus", "claude", "second-update-node")
	detail, err = env.app.UpdateAgentConfig(ctx, agentID,
		[]byte(`{"nodeId":"`+node2.ID+`","runtime":"claude","model":"sonnet"}`))
	if err != nil {
		t.Fatalf("valid node/runtime/model switch: %v", err)
	}
	if detail.Agent.NodeID != node2.ID || detail.Agent.Runtime != "claude" || detail.Agent.Model != "sonnet" {
		t.Fatalf("switch result = node %s %s/%s, want %s claude/sonnet",
			detail.Agent.NodeID, detail.Agent.Runtime, detail.Agent.Model, node2.ID)
	}
}

func TestWorkerConfigValidatesNodeRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "worker-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "周", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	created, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "配置校验", Runtime: "claude", Model: "opus",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID := created.Agent.ID

	_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID, []byte(`{"model":"bad-model"}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "bad-model", "claude", "worker-node")
	_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID, []byte(`{"runtime":"codex"}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "codex", "worker-node")

	detail, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID, []byte(`{"model":"haiku"}`))
	if err != nil {
		t.Fatalf("valid worker_config model: %v", err)
	}
	if detail.Agent.Model != "haiku" || detail.Agent.Runtime != "claude" {
		t.Fatalf("worker_config result = %s/%s, want claude/haiku", detail.Agent.Runtime, detail.Agent.Model)
	}
}

const claudeSonnetCaps = `{"runtimes":[{"id":"claude","models":["sonnet"],"modelsStatus":"ok"}]}`

func TestNiumaConfigClearingValidatesInheritedRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	leaderNode := addTestNode(t, env, "inherit-leader-node", nodeModelCaps, nil)
	workerNode := addTestNode(t, env, "inherit-worker-node", claudeSonnetCaps, nil)
	targetNode := addTestNode(t, env, "inherit-target-node", claudeSonnetCaps, nil)
	env.app.SetLocalNodeID(leaderNode.ID)

	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "继承源", Runtime: "opencode", Model: "opencode-go/hy4-flash", NodeID: leaderNode.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	created, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "继承校验", Runtime: "claude", Model: "sonnet", NodeID: workerNode.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID := created.Agent.ID

	// The niuma's own runtime is claude, while the leader's runtime/model are
	// opencode/opencode-go/hy4-flash. Clearing the niuma fields resolves through
	// EffectiveNiuma: model clear inherits hy4-flash on claude, runtime clear
	// inherits opencode. Both are unavailable on the claude/sonnet worker node.
	assertNiuma := func(step, wantNode string) {
		t.Helper()
		ag, found, gerr := env.store.GetAgent(ctx, niumaID)
		if gerr != nil || !found {
			t.Fatalf("%s: get niuma found=%v err=%v", step, found, gerr)
		}
		if ag.Runtime != "claude" || ag.Model != "sonnet" || ag.NodeID != wantNode {
			t.Fatalf("%s: niuma row = runtime %q model %q node %q, want claude/sonnet/%s",
				step, ag.Runtime, ag.Model, ag.NodeID, wantNode)
		}
		raw, gerr := env.store.GetAgentConfig(ctx, niumaID)
		if gerr != nil {
			t.Fatalf("%s: get config: %v", step, gerr)
		}
		if !strings.Contains(string(raw), `"model":"sonnet"`) || !strings.Contains(string(raw), `"runtime":"claude"`) {
			t.Fatalf("%s: niuma config changed after rejected patch: %s", step, raw)
		}
	}

	clearCases := []struct {
		name           string
		patch          string
		wantSubstrings []string
	}{
		{"model empty string", `{"model":""}`, []string{"opencode-go/hy4-flash", "claude", "inherit-worker-node"}},
		{"model null", `{"model":null}`, []string{"opencode-go/hy4-flash", "claude", "inherit-worker-node"}},
		{"runtime empty string", `{"runtime":""}`, []string{"opencode", "inherit-worker-node"}},
		{"runtime null", `{"runtime":null}`, []string{"opencode", "inherit-worker-node"}},
	}
	for _, tc := range clearCases {
		t.Run("worker_config "+tc.name, func(t *testing.T) {
			_, werr := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niumaID, []byte(tc.patch))
			requireAppErrContains(t, werr, shared.CodeRuntimeUnavailable, tc.wantSubstrings...)
			assertNiuma(tc.name, workerNode.ID)
		})
		t.Run("agent_config "+tc.name, func(t *testing.T) {
			_, uerr := env.app.UpdateAgentConfig(ctx, niumaID, []byte(tc.patch))
			requireAppErrContains(t, uerr, shared.CodeRuntimeUnavailable, tc.wantSubstrings...)
			assertNiuma(tc.name, workerNode.ID)
		})
	}

	// Moving nodes while clearing fields must validate the effective values
	// against the target node, not the cleared config or the old row values.
	if err := env.store.UpdateAgentStatus(ctx, niumaID, shared.AgentCreated, "", nowString()); err != nil {
		t.Fatalf("reset niuma status: %v", err)
	}
	for _, tc := range []struct {
		name           string
		patch          string
		wantSubstrings []string
	}{
		{
			"model null on target node",
			`{"model":null,"nodeId":"` + targetNode.ID + `"}`,
			[]string{"opencode-go/hy4-flash", "claude", "inherit-target-node"},
		},
		{
			"model empty on target node",
			`{"model":"","nodeId":"` + targetNode.ID + `"}`,
			[]string{"opencode-go/hy4-flash", "claude", "inherit-target-node"},
		},
		{
			"runtime null on target node",
			`{"runtime":null,"nodeId":"` + targetNode.ID + `"}`,
			[]string{"opencode", "inherit-target-node"},
		},
	} {
		t.Run("agent_config "+tc.name, func(t *testing.T) {
			_, uerr := env.app.UpdateAgentConfig(ctx, niumaID, []byte(tc.patch))
			requireAppErrContains(t, uerr, shared.CodeRuntimeUnavailable, tc.wantSubstrings...)
			assertNiuma(tc.name, workerNode.ID)
		})
	}

	// An explicit compatible runtime/model on the target node still succeeds.
	detail, err := env.app.UpdateAgentConfig(ctx, niumaID,
		[]byte(`{"runtime":"claude","model":"sonnet","nodeId":"`+targetNode.ID+`"}`))
	if err != nil {
		t.Fatalf("valid niuma node/model switch: %v", err)
	}
	if detail.Agent.NodeID != targetNode.ID || detail.Agent.Runtime != "claude" || detail.Agent.Model != "sonnet" {
		t.Fatalf("switch result = node %s %s/%s, want %s claude/sonnet",
			detail.Agent.NodeID, detail.Agent.Runtime, detail.Agent.Model, targetNode.ID)
	}

	// Clearing fields is allowed when the inherited effective values are
	// compatible with the node.
	leader2, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "继承允许", Runtime: "claude", Model: "sonnet", NodeID: targetNode.ID,
	})
	if err != nil {
		t.Fatalf("create leader2: %v", err)
	}
	created2, err := env.app.CreateNiuma(ctx, leader2.Agent.ID, shared.WorkerCreateInput{
		Prompt: "继承允许", Runtime: "claude", Model: "sonnet", NodeID: targetNode.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma2: %v", err)
	}
	cleared, err := env.app.WorkerConfigPatch(ctx, leader2.Agent.ID, created2.Agent.ID, []byte(`{"model":""}`))
	if err != nil {
		t.Fatalf("clear model with compatible inherited model: %v", err)
	}
	var effCfg struct {
		Runtime string `json:"runtime"`
		Model   string `json:"model"`
	}
	if jerr := json.Unmarshal(cleared.EffectiveConfig, &effCfg); jerr != nil {
		t.Fatalf("decode effective config: %v", jerr)
	}
	if effCfg.Runtime != "claude" || effCfg.Model != "sonnet" {
		t.Fatalf("effective config after clearing model = %s/%s, want claude/sonnet", effCfg.Runtime, effCfg.Model)
	}
	cleared, err = env.app.WorkerConfigPatch(ctx, leader2.Agent.ID, created2.Agent.ID, []byte(`{"runtime":""}`))
	if err != nil {
		t.Fatalf("clear runtime with compatible inherited runtime: %v", err)
	}
	if jerr := json.Unmarshal(cleared.EffectiveConfig, &effCfg); jerr != nil {
		t.Fatalf("decode effective config: %v", jerr)
	}
	if effCfg.Runtime != "claude" || effCfg.Model != "sonnet" {
		t.Fatalf("effective config after clearing runtime = %s/%s, want claude/sonnet", effCfg.Runtime, effCfg.Model)
	}
}

func TestCreateCoSValidatesNodeRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "cos-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)

	_, err := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: "claude", Model: "bad-model"})
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "bad-model", "claude", "cos-node")
	_, err = env.app.CreateCoS(ctx, CreateCoSInput{Runtime: "codex", Model: "anything"})
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "codex", "cos-node")

	if _, found, gerr := env.store.GetAgent(ctx, CoSAgentID); gerr != nil || found {
		t.Fatalf("rejected cos create persisted cos: found=%v err=%v", found, gerr)
	}
	if agents, lerr := env.store.ListAgents(ctx); lerr != nil || len(agents) != 0 {
		t.Fatalf("rejected cos create persisted agents: %+v err=%v", agents, lerr)
	}
	if rooms, rerr := env.store.ListRooms(ctx); rerr != nil || len(rooms) != 0 {
		t.Fatalf("rejected cos create persisted rooms: %d err=%v", len(rooms), rerr)
	}

	res, err := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: "opencode", Model: "opencode-go/hy4-flash"})
	if err != nil {
		t.Fatalf("valid cos create: %v", err)
	}
	if res.Agent.Runtime != "opencode" || res.Agent.Model != "opencode-go/hy4-flash" || res.Agent.NodeID != node.ID {
		t.Fatalf("created cos = runtime %q model %q node %q", res.Agent.Runtime, res.Agent.Model, res.Agent.NodeID)
	}
}

func TestBossConfigRollbackValidatesNode(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "rollback-node", nodeModelCaps, conn)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "回滚校验", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}

	// Build two config versions; keep the audit whose After snapshot is sonnet
	// and make haiku the current version so a successful rollback would change it.
	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"model":"sonnet"}`)); err != nil {
		t.Fatalf("update model=sonnet: %v", err)
	}
	audits, err := env.app.BossConfigAudits(ctx, leader.Agent.ID, 20)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	var targetID string
	for _, audit := range audits {
		if strings.Contains(string(audit.After), `"sonnet"`) {
			targetID = audit.ID
			break
		}
	}
	if targetID == "" {
		t.Fatalf("audit after model=sonnet not found: %+v", audits)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"model":"haiku"}`)); err != nil {
		t.Fatalf("update model=haiku: %v", err)
	}
	auditsBefore, err := env.app.BossConfigAudits(ctx, leader.Agent.ID, 50)
	if err != nil {
		t.Fatalf("list audits before rollback: %v", err)
	}
	assertRollbackUnchanged := func(step string) {
		t.Helper()
		detail, derr := env.app.GetAgentDetail(ctx, leader.Agent.ID)
		if derr != nil {
			t.Fatalf("%s: get detail: %v", step, derr)
		}
		if detail.Agent.Model != "haiku" {
			t.Fatalf("%s: agent model = %q, want current haiku", step, detail.Agent.Model)
		}
		auditsAfter, aerr := env.app.BossConfigAudits(ctx, leader.Agent.ID, 50)
		if aerr != nil {
			t.Fatalf("%s: list audits after: %v", step, aerr)
		}
		if len(auditsAfter) != len(auditsBefore) {
			t.Fatalf("%s: rejected rollback wrote audit rows: before=%d after=%d", step, len(auditsBefore), len(auditsAfter))
		}
	}

	// Node stays online but no longer advertises the snapshot's model.
	if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"claude","models":["haiku"],"modelsStatus":"ok"}]}`),
	}); err != nil {
		t.Fatalf("restrict node caps: %v", err)
	}
	_, err = env.app.BossConfigRollback(ctx, leader.Agent.ID, targetID, true)
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "sonnet", "claude", "rollback-node")
	assertRollbackUnchanged("model mismatch")

	// Node online but incompatible with this hub.
	if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "v1.0.0", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(nodeModelCaps),
	}); err != nil {
		t.Fatalf("mark node incompatible: %v", err)
	}
	_, err = env.app.BossConfigRollback(ctx, leader.Agent.ID, targetID, true)
	requireAppErrContains(t, err, shared.CodeNodeVersionIncompatible, "rollback-node", "v1.0.0")
	assertRollbackUnchanged("incompatible node")

	// Node offline (heartbeat evidence followed by disconnect).
	env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{})
	env.app.UnregisterNodeConnection(node.ID, conn)
	_, err = env.app.BossConfigRollback(ctx, leader.Agent.ID, targetID, true)
	requireAppErrContains(t, err, shared.CodeNodeOffline, "rollback-node", "offline")
	assertRollbackUnchanged("offline node")
}

func TestConfigValidationSkipsUnchangedEffectiveRuntimeModel(t *testing.T) {
	newEnv := func(t *testing.T) (*appEnv, *fakeNodeConn, shared.Node, shared.CreateAgentResult, shared.WorkerCreated) {
		t.Helper()
		env := newNodeModeEnv(t)
		ctx := context.Background()
		conn := &fakeNodeConn{}
		node := addTestNode(t, env, "steady-node", nodeModelCaps, conn)
		env.app.SetLocalNodeID(node.ID)
		leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "稳态", Runtime: "claude", Model: "opus", NodeID: node.ID,
		})
		if err != nil {
			t.Fatalf("create leader: %v", err)
		}
		niuma, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
			Prompt: "稳态", Runtime: "claude", Model: "sonnet", NodeID: node.ID,
		}, shared.BossMemberID)
		if err != nil {
			t.Fatalf("create niuma: %v", err)
		}
		return env, conn, node, leader, niuma
	}

	t.Run("offline node unchanged effective runtime/model", func(t *testing.T) {
		env, conn, node, leader, niuma := newEnv(t)
		ctx := context.Background()
		env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{})
		env.app.UnregisterNodeConnection(node.ID, conn)
		off, err := env.app.GetNode(ctx, node.ID)
		if err != nil || off.Status != shared.NodeOffline {
			t.Fatalf("node status = %q err=%v, want offline", off.Status, err)
		}

		// Frontend-style saves carry runtime/model keys even when those values
		// do not change; saving a prompt on an offline node must still succeed.
		if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID,
			[]byte(`{"prompt":"离线只改提示词","runtime":"claude","model":"opus"}`)); err != nil {
			t.Fatalf("leader prompt save with unchanged runtime/model on offline node: %v", err)
		}
		if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID,
			[]byte(`{"prompt":"离线只改提示词","runtime":"claude","model":"sonnet"}`)); err != nil {
			t.Fatalf("worker prompt save with unchanged runtime/model on offline node: %v", err)
		}

		// An actual effective runtime/model change is still rejected offline.
		_, err = env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"model":"haiku"}`))
		requireAppErrContains(t, err, shared.CodeNodeOffline, "steady-node", "offline")
		_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID, []byte(`{"model":"haiku"}`))
		requireAppErrContains(t, err, shared.CodeNodeOffline, "steady-node", "offline")
	})

	t.Run("changed node capabilities unchanged effective runtime/model", func(t *testing.T) {
		env, _, node, leader, niuma := newEnv(t)
		ctx := context.Background()
		if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
			Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
			Capabilities: json.RawMessage(`{"runtimes":[{"id":"claude","models":["other-model"],"modelsStatus":"ok"}]}`),
		}); err != nil {
			t.Fatalf("change node caps: %v", err)
		}

		// The node's advertised model list changed, but the effective runtime/
		// model did not; saving unrelated fields must not trigger validation.
		if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID,
			[]byte(`{"prompt":"模型列表变了但有效值未变","runtime":"claude","model":"opus"}`)); err != nil {
			t.Fatalf("leader prompt save with unchanged runtime/model after caps change: %v", err)
		}
		if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID,
			[]byte(`{"prompt":"模型列表变了但有效值未变","runtime":"claude","model":"sonnet"}`)); err != nil {
			t.Fatalf("worker prompt save with unchanged runtime/model after caps change: %v", err)
		}

		// Changing an effective model is validated against the new model list.
		_, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"model":"opus-2"}`))
		requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "opus-2", "claude", "steady-node")
		_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID, []byte(`{"model":"sonnet-2"}`))
		requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "sonnet-2", "claude", "steady-node")
	})
}

func TestInheritLeaderConfigToggleValidatesEffectiveRuntimeAndModel(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	leaderNode := addTestNode(t, env, "toggle-leader-node", nodeModelCaps, nil)
	workerConn := &fakeNodeConn{}
	workerNode := addTestNode(t, env, "toggle-worker-node", claudeSonnetCaps, workerConn)
	env.app.SetLocalNodeID(leaderNode.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "开关源", Runtime: "claude", Model: "opus", NodeID: leaderNode.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}

	// inheritLeaderConfig=false with the model cleared: effective model is
	// empty until the switch flips on and inherits the leader's opus.
	inheriting, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "开关继承", Runtime: "claude", Model: "sonnet",
		Config: json.RawMessage(`{"model":null,"inheritLeaderConfig":false}`),
		NodeID: workerNode.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma with inherit disabled: %v", err)
	}
	_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, inheriting.Agent.ID,
		[]byte(`{"inheritLeaderConfig":true}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "opus", "claude", "toggle-worker-node")
	_, err = env.app.UpdateAgentConfig(ctx, inheriting.Agent.ID, []byte(`{"inheritLeaderConfig":true}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "opus", "claude", "toggle-worker-node")

	// Explicit runtime/model values keep the effective pair unchanged across
	// the inherit switch, so toggling it is allowed even with the node offline.
	explicit, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "开关不变", Runtime: "claude", Model: "sonnet", NodeID: workerNode.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma with explicit runtime/model: %v", err)
	}
	env.app.RecordNodeHeartbeat(workerNode.ID, nodewire.Heartbeat{})
	env.app.UnregisterNodeConnection(workerNode.ID, workerConn)
	off, err := env.app.GetNode(ctx, workerNode.ID)
	if err != nil || off.Status != shared.NodeOffline {
		t.Fatalf("worker node status = %q err=%v, want offline", off.Status, err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, explicit.Agent.ID, []byte(`{"inheritLeaderConfig":false}`)); err != nil {
		t.Fatalf("toggle inherit off with unchanged effective values on offline node: %v", err)
	}
	detail, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, explicit.Agent.ID,
		[]byte(`{"inheritLeaderConfig":true}`))
	if err != nil {
		t.Fatalf("toggle inherit on with unchanged effective values on offline node: %v", err)
	}
	if detail.Agent.Runtime != "claude" || detail.Agent.Model != "sonnet" {
		t.Fatalf("explicit niuma after inherit toggle = %s/%s, want claude/sonnet", detail.Agent.Runtime, detail.Agent.Model)
	}
}

func TestCreateNiumaValidatesEffectiveModelFromConfig(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	leaderNode := addTestNode(t, env, "config-leader-node", nodeModelCaps, nil)
	targetNode := addTestNode(t, env, "config-target-node", claudeSonnetCaps, nil)
	env.app.SetLocalNodeID(leaderNode.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "配置清空", Runtime: "claude", Model: "opus", NodeID: leaderNode.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	before, err := env.store.ListAgents(ctx)
	if err != nil {
		t.Fatalf("list agents before: %v", err)
	}

	for _, tc := range []struct {
		name   string
		config string
	}{
		{"config model null inherits leader opus", `{"model":null}`},
		{"config model empty inherits leader opus", `{"model":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cerr := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
				Prompt: "配置清空模型", Runtime: "claude", Model: "sonnet",
				Config: json.RawMessage(tc.config), NodeID: targetNode.ID,
			}, shared.BossMemberID)
			requireAppErrContains(t, cerr, shared.CodeRuntimeUnavailable, "opus", "claude", "config-target-node")
		})
	}

	after, err := env.store.ListAgents(ctx)
	if err != nil {
		t.Fatalf("list agents after: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("rejected CreateNiuma persisted rows: before=%d after=%d", len(before), len(after))
	}
}

func TestBossConfigRollbackSkipsValidationWhenEffectiveUnchanged(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "rollback-skip-node", nodeModelCaps, conn)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "回滚跳过", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}

	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"prompt":"第一版"}`)); err != nil {
		t.Fatalf("set prompt 1: %v", err)
	}
	audits, err := env.app.BossConfigAudits(ctx, leader.Agent.ID, 20)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	var targetFirst string
	for _, audit := range audits {
		if strings.Contains(string(audit.After), "第一版") {
			targetFirst = audit.ID
			break
		}
	}
	if targetFirst == "" {
		t.Fatalf("audit with prompt 第一版 not found: %+v", audits)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"prompt":"第二版"}`)); err != nil {
		t.Fatalf("set prompt 2: %v", err)
	}
	audits, err = env.app.BossConfigAudits(ctx, leader.Agent.ID, 20)
	if err != nil {
		t.Fatalf("list audits after prompt 2: %v", err)
	}
	var targetSecond string
	for _, audit := range audits {
		if strings.Contains(string(audit.After), "第二版") {
			targetSecond = audit.ID
			break
		}
	}
	if targetSecond == "" {
		t.Fatalf("audit with prompt 第二版 not found: %+v", audits)
	}

	// Node model list changed, but the rollback changes only the prompt:
	// effective runtime/model are unchanged, so rollback succeeds.
	if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[{"id":"claude","models":["other-model"],"modelsStatus":"ok"}]}`),
	}); err != nil {
		t.Fatalf("change node caps: %v", err)
	}
	detail, err := env.app.BossConfigRollback(ctx, leader.Agent.ID, targetFirst, true)
	if err != nil {
		t.Fatalf("prompt-only rollback after node model list change: %v", err)
	}
	if !strings.Contains(string(detail.Config), "第一版") || detail.Agent.Model != "opus" {
		t.Fatalf("rollback result = config %s model %q, want 第一版/opus", detail.Config, detail.Agent.Model)
	}

	// Node offline, rollback again changes only prompt: still succeeds.
	env.app.RecordNodeHeartbeat(node.ID, nodewire.Heartbeat{})
	env.app.UnregisterNodeConnection(node.ID, conn)
	off, err := env.app.GetNode(ctx, node.ID)
	if err != nil || off.Status != shared.NodeOffline {
		t.Fatalf("node status = %q err=%v, want offline", off.Status, err)
	}
	detail, err = env.app.BossConfigRollback(ctx, leader.Agent.ID, targetSecond, true)
	if err != nil {
		t.Fatalf("prompt-only rollback on offline node: %v", err)
	}
	if !strings.Contains(string(detail.Config), "第二版") || detail.Agent.Model != "opus" {
		t.Fatalf("offline rollback result = config %s model %q, want 第二版/opus", detail.Config, detail.Agent.Model)
	}
}

func TestWorkerConfigClearModelSwitchRuntimeUsesPostPatchRow(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "runtime-switch-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "运行时切换", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	niuma, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "运行时切换", Runtime: "claude", Model: "sonnet", NodeID: node.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}

	// Clearing model with inheritance still active inherits the leader's opus,
	// which the opencode runtime on this node does not advertise.
	_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID,
		[]byte(`{"runtime":"opencode","model":""}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "opus", "opencode", "runtime-switch-node")

	// With inheritance disabled, an explicit incompatible model is still rejected.
	_, err = env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID,
		[]byte(`{"runtime":"opencode","model":"sonnet","inheritLeaderConfig":false}`))
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "sonnet", "opencode", "runtime-switch-node")

	// With inheritance disabled and model cleared, the post-patch row model is
	// empty, so the runtime switch succeeds with no model check.
	detail, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID,
		[]byte(`{"runtime":"opencode","model":"","inheritLeaderConfig":false}`))
	if err != nil {
		t.Fatalf("clear model + switch runtime + inherit=false: %v", err)
	}
	if detail.Agent.Runtime != "opencode" || detail.Agent.Model != "" {
		t.Fatalf("niuma row after clear/switch = %s/%s, want opencode/empty", detail.Agent.Runtime, detail.Agent.Model)
	}
	var eff struct {
		Runtime string `json:"runtime"`
		Model   string `json:"model"`
	}
	if jerr := json.Unmarshal(detail.EffectiveConfig, &eff); jerr != nil {
		t.Fatalf("decode effective config: %v", jerr)
	}
	if eff.Runtime != "opencode" || eff.Model != "" {
		t.Fatalf("effective config after clear/switch = %s/%s, want opencode/empty", eff.Runtime, eff.Model)
	}
}

func TestBossConfigRollbackEmptySnapshotModelUsesPostRollbackRow(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	node := addTestNode(t, env, "rollback-model-node", nodeModelCaps, nil)
	env.app.SetLocalNodeID(node.ID)
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "回滚模型", Runtime: "claude", Model: "opus", NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	niuma, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "回滚模型", Runtime: "claude", Model: "sonnet", NodeID: node.ID,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}

	// Target snapshot: opencode + empty model + inheritLeaderConfig=false.
	// WorkerConfigPatch also clears the row model, then we deliberately create
	// row/config drift and switch the current config runtime to claude.
	if _, err := env.app.WorkerConfigPatch(ctx, leader.Agent.ID, niuma.Agent.ID,
		[]byte(`{"runtime":"opencode","model":"","inheritLeaderConfig":false}`)); err != nil {
		t.Fatalf("create target snapshot: %v", err)
	}
	audits, err := env.app.BossConfigAudits(ctx, niuma.Agent.ID, 20)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	var targetID string
	for _, audit := range audits {
		if strings.Contains(string(audit.After), `"runtime":"opencode"`) &&
			strings.Contains(string(audit.After), `"inheritLeaderConfig":false`) {
			targetID = audit.ID
			break
		}
	}
	if targetID == "" {
		t.Fatalf("target audit not found: %+v", audits)
	}
	if err := env.store.UpdateAgentRuntimeModel(ctx, niuma.Agent.ID, "opencode", "sonnet", nowString()); err != nil {
		t.Fatalf("drift row model: %v", err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, niuma.Agent.ID, []byte(`{"runtime":"claude"}`)); err != nil {
		t.Fatalf("prepare current config runtime=claude: %v", err)
	}

	// Seed a session so a rejected rollback can prove it stays untouched.
	if err := env.store.SetAgentSession(ctx, niuma.Agent.ID, "sess-before-rollback", nowString()); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	auditsBefore, err := env.app.BossConfigAudits(ctx, niuma.Agent.ID, 50)
	if err != nil {
		t.Fatalf("list audits before rollback: %v", err)
	}

	// Rollback keeps the current row model (sonnet) when the snapshot model is
	// empty, so the post-rollback effective pair is opencode/sonnet. The node
	// does not advertise sonnet on opencode, so validation rejects the rollback
	// instead of clearing agents.model to "".
	_, err = env.app.BossConfigRollback(ctx, niuma.Agent.ID, targetID, true)
	requireAppErrContains(t, err, shared.CodeRuntimeUnavailable, "sonnet", "opencode", "rollback-model-node")
	current, err := env.app.GetAgentDetail(ctx, niuma.Agent.ID)
	if err != nil {
		t.Fatalf("get niuma after rejected rollback: %v", err)
	}
	if current.Agent.Runtime != "claude" || current.Agent.Model != "sonnet" {
		t.Fatalf("niuma row after rejected rollback = %s/%s, want claude/sonnet",
			current.Agent.Runtime, current.Agent.Model)
	}
	if current.Agent.SessionID != "sess-before-rollback" {
		t.Fatalf("session after rejected rollback = %q, want preserved", current.Agent.SessionID)
	}
	auditsAfter, err := env.app.BossConfigAudits(ctx, niuma.Agent.ID, 50)
	if err != nil {
		t.Fatalf("list audits after rollback: %v", err)
	}
	if len(auditsAfter) != len(auditsBefore) {
		t.Fatalf("rejected rollback wrote config audits: before=%d after=%d", len(auditsBefore), len(auditsAfter))
	}
}
