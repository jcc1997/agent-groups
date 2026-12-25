package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

const fakeCaps = `{"runtimes":[{"id":"fake","version":"in-process"}]}`

func TestPlacementCreateLeaderDefaultAndExplicitNode(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	n1 := addTestNode(t, env, "local-node", fakeCaps, nil)
	n2 := addTestNode(t, env, "second-node", fakeCaps, nil)
	env.app.SetLocalNodeID(n1.ID)

	// Default: the tracked local node wins even though another node is online.
	r1, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "默认节点", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("create default leader: %v", err)
	}
	if r1.Agent.NodeID != n1.ID {
		t.Fatalf("default leader nodeId = %q, want local %q", r1.Agent.NodeID, n1.ID)
	}

	// Explicit: another node may be chosen.
	r2, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "指定节点", Runtime: shared.RuntimeFake, NodeID: n2.ID})
	if err != nil {
		t.Fatalf("create explicit leader: %v", err)
	}
	if r2.Agent.NodeID != n2.ID {
		t.Fatalf("explicit leader nodeId = %q, want %q", r2.Agent.NodeID, n2.ID)
	}
	stored, found, err := env.store.GetAgent(ctx, r2.Agent.ID)
	if err != nil || !found || stored.NodeID != n2.ID {
		t.Fatalf("stored agent = %+v found=%v err=%v", stored, found, err)
	}

	// Explicit unknown / revoked nodes are rejected at creation.
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "不存在", Runtime: shared.RuntimeFake, NodeID: "node_missing"}); err == nil {
		t.Fatalf("create on unknown node must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("unknown node error = %v, want NOT_FOUND", err)
	}
	if err := env.app.RevokeNode(ctx, n2.ID); err != nil {
		t.Fatalf("revoke n2: %v", err)
	}
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "已撤销", Runtime: shared.RuntimeFake, NodeID: n2.ID}); err == nil {
		t.Fatalf("create on revoked node must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNodeOffline {
		t.Fatalf("revoked node error = %v, want NODE_OFFLINE", err)
	}
}

func TestPlacementCreateWithoutAnyNodeFails(t *testing.T) {
	env := newNodeModeEnv(t)
	_, err := env.app.CreateLeader(context.Background(), shared.CreateAgentInput{Name: "无节点", Runtime: shared.RuntimeFake})
	if err == nil {
		t.Fatalf("create without any node must fail")
	}
	if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNodeOffline {
		t.Fatalf("error = %v, want NODE_OFFLINE", err)
	}
}

func TestPlacementRejectsRuntimeNotOnNodeAndOfflineAtCreate(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()

	// Online node that does not advertise the agent's runtime: rejected at
	// creation (fail fast) instead of producing an agent that can never start.
	dshOnly := addTestNode(t, env, "dsh-only", `{"runtimes":[{"id":"dsh","version":"0.2.2"}]}`, nil)
	env.app.SetLocalNodeID(dshOnly.ID)
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "缺运行时", Runtime: shared.RuntimeFake}); err == nil {
		t.Fatalf("create leader with a runtime the node does not advertise must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeRuntimeUnavailable {
		t.Fatalf("create error = %v, want RUNTIME_UNAVAILABLE", err)
	}
	// A runtime the node actually advertises is accepted.
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "匹配运行时", Runtime: "dsh"}); err != nil {
		t.Fatalf("create leader with advertised runtime: %v", err)
	}

	// Registered but never-heartbeated (offline) node: creation is rejected on
	// the spot with NODE_OFFLINE naming the node, and leaves no agent row.
	rawJoin, _, err := env.app.IssueNodeJoinToken(ctx)
	if err != nil {
		t.Fatalf("join token: %v", err)
	}
	joined, err := env.app.JoinNode(ctx, shared.NodeJoinInput{
		Token: rawJoin, Name: "offline-node", Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	})
	if err != nil {
		t.Fatalf("join offline node: %v", err)
	}
	before, _ := env.store.ListAgents(ctx)
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "离线节点", Runtime: shared.RuntimeFake, NodeID: joined.Node.ID}); err == nil {
		t.Fatalf("create on offline node must fail at creation")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNodeOffline {
		t.Fatalf("offline create error = %v, want NODE_OFFLINE", err)
	} else if !strings.Contains(e.Message, "offline-node") || !strings.Contains(e.Message, "offline") {
		t.Fatalf("offline create error message = %q, want node name and status", e.Message)
	}
	if after, _ := env.store.ListAgents(ctx); len(after) != len(before) {
		t.Fatalf("rejected offline create persisted agents: before=%d after=%d", len(before), len(after))
	}
}

func TestPlacementNiumaDefaultsToLeaderNodeAndAllowsOverride(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	n1 := addTestNode(t, env, "local-node", fakeCaps, nil)
	n2 := addTestNode(t, env, "second-node", fakeCaps, nil)
	env.app.SetLocalNodeID(n1.ID)

	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake, NodeID: n1.ID})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	if _, err := env.app.StartAgent(ctx, leader.Agent.ID); err != nil {
		t.Fatalf("start leader: %v", err)
	}

	// worker_spawn without nodeId defaults to the leader's node.
	raw, toolErr := env.callTool(leader.Agent.ID, "worker_spawn", map[string]any{
		"prompt": "负责执行测试并汇报证据。", "runtime": "fake",
	})
	if toolErr != nil {
		t.Fatalf("worker_spawn default: %v", toolErr)
	}
	out := raw.(map[string]any)
	agentMap := out["agent"].(map[string]any)
	defaultNiumaID := agentMap["id"].(string)
	niuma1, found, err := env.store.GetAgent(ctx, defaultNiumaID)
	if err != nil || !found {
		t.Fatalf("load default niuma: %v found=%v", err, found)
	}
	if niuma1.NodeID != n1.ID {
		t.Fatalf("default niuma nodeId = %q, want leader node %q", niuma1.NodeID, n1.ID)
	}

	// worker_spawn with an explicit nodeId places the niuma on another node.
	raw2, toolErr := env.callTool(leader.Agent.ID, "worker_spawn", map[string]any{
		"prompt": "在另一个节点执行。", "runtime": "fake", "nodeId": n2.ID,
	})
	if toolErr != nil {
		t.Fatalf("worker_spawn override: %v", toolErr)
	}
	out2 := raw2.(map[string]any)
	overrideID := out2["agent"].(map[string]any)["id"].(string)
	niuma2, found, err := env.store.GetAgent(ctx, overrideID)
	if err != nil || !found {
		t.Fatalf("load override niuma: %v found=%v", err, found)
	}
	if niuma2.NodeID != n2.ID {
		t.Fatalf("override niuma nodeId = %q, want %q", niuma2.NodeID, n2.ID)
	}

	// Direct CreateNiuma with empty NodeID uses the leader's node as well.
	direct, err := env.app.CreateNiuma(ctx, leader.Agent.ID, shared.WorkerCreateInput{
		Prompt: "直接创建", Runtime: shared.RuntimeFake,
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("CreateNiuma: %v", err)
	}
	if direct.Agent.NodeID != n1.ID {
		t.Fatalf("direct niuma nodeId = %q, want %q", direct.Agent.NodeID, n1.ID)
	}
}

func TestPlacementNodeImmutableAfterStart(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	n1 := addTestNode(t, env, "local-node", fakeCaps, nil)
	n2 := addTestNode(t, env, "second-node", fakeCaps, nil)
	env.app.SetLocalNodeID(n1.ID)

	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "周", Runtime: shared.RuntimeFake, NodeID: n1.ID})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}

	// Pre-start: nodeId may be changed; it is stripped from the config JSON.
	detail, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"nodeId":"`+n2.ID+`"}`))
	if err != nil {
		t.Fatalf("pre-start nodeId patch: %v", err)
	}
	if detail.Agent.NodeID != n2.ID {
		t.Fatalf("agent nodeId after pre-start patch = %q, want %q", detail.Agent.NodeID, n2.ID)
	}
	cfgRaw, err := env.store.GetAgentConfig(ctx, leader.Agent.ID)
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if strings.Contains(string(cfgRaw), "nodeId") || strings.Contains(string(cfgRaw), "node_id") {
		t.Fatalf("nodeId leaked into agent config JSON: %s", cfgRaw)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"nodeId":"node_missing"}`)); err == nil {
		t.Fatalf("pre-start patch to unknown node must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("unknown node patch error = %v, want NOT_FOUND", err)
	}

	if _, err := env.app.StartAgent(ctx, leader.Agent.ID); err != nil {
		t.Fatalf("start on patched node: %v", err)
	}
	// After start: any different nodeId is rejected as NODE_IMMUTABLE.
	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"nodeId":"`+n1.ID+`"}`)); err == nil {
		t.Fatalf("post-start nodeId change must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNodeImmutable {
		t.Fatalf("post-start patch error = %v, want NODE_IMMUTABLE", err)
	}
	// Re-sending the current node is a harmless no-op.
	if _, err := env.app.UpdateAgentConfig(ctx, leader.Agent.ID, []byte(`{"nodeId":"`+n2.ID+`"}`)); err != nil {
		t.Fatalf("same-node patch after start: %v", err)
	}

	// Default local node resolution still works when no local node is set:
	// with two online nodes it is ambiguous, with one it resolves to that node.
	env2 := newNodeModeEnv(t)
	only := addTestNode(t, env2, "only-node", fakeCaps, nil)
	r, err := env2.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "唯一节点", Runtime: shared.RuntimeFake})
	if err != nil {
		t.Fatalf("single-node default: %v", err)
	}
	if r.Agent.NodeID != only.ID {
		t.Fatalf("single-node leader nodeId = %q, want %q", r.Agent.NodeID, only.ID)
	}
	second := addTestNode(t, env2, "second-node", fakeCaps, nil)
	_ = second
	if _, err := env2.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "歧义", Runtime: shared.RuntimeFake}); err == nil {
		t.Fatalf("ambiguous default (two online nodes, no local) must fail")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("ambiguous default error = %v, want BAD_ARG", err)
	}
	// The tracked local node breaks the tie.
	env2.app.SetLocalNodeID(only.ID)
	if _, err := env2.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "本地优先", Runtime: shared.RuntimeFake}); err != nil {
		t.Fatalf("local-node default with two online nodes: %v", err)
	}
}
