package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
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
