package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// TestCoSAgentCreateSelectsOtherNodeAndRuntime pins #53: from the CoS side, the
// agent_create tool can place a leader/niuma on another online node and another
// runtime/model (node_list → agent_create(nodeId, runtime, model)). What is
// deliberate: nodeId defaults to the local node for a leader (leader node for a
// niuma), the target node must be online and advertise the runtime/model, and
// nodeId is immutable once the agent has started (NODE_IMMUTABLE) - moving
// means recreating on the target node.
func TestCoSAgentCreateSelectsOtherNodeAndRuntime(t *testing.T) {
	// The CoS runs on the local node; advertise toolOutput so an oversized
	// agent_create result (token + config > 1KB) relays to the node-local tmp
	// and callToolFull can read the full payload back (host-local fallback is
	// gone in node mode).
	h := newRelayHarness(t, relayToolOutputCaps, nil)
	env := h.env
	ctx := context.Background()
	local := h.node
	other := addTestNode(t, env, "build-mac", nodeModelCaps, nil)
	other2 := addTestNode(t, env, "build-mac-2", nodeModelCaps, nil)
	env.app.SetLocalNodeID(local.ID)

	if _, err := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeFake, NodeID: local.ID}); err != nil {
		t.Fatalf("create cos on local node: %v", err)
	}

	// CoS creates a leader on the other node with another runtime and model.
	out, serr := env.callToolFull(CoSAgentID, "agent_create", map[string]any{
		"role": "leader", "name": "跨节点 Leader",
		"nodeId": other.ID, "runtime": "claude", "model": "opus",
	})
	if serr != nil {
		t.Fatalf("agent_create leader on other node/runtime: %v", serr)
	}
	leaderView := out.(map[string]any)["agent"].(map[string]any)
	leaderID := leaderView["id"].(string)
	if leaderView["nodeId"] != other.ID || leaderView["runtime"] != "claude" || leaderView["model"] != "opus" {
		t.Fatalf("created leader = nodeId %v runtime %v model %v, want %s/claude/opus",
			leaderView["nodeId"], leaderView["runtime"], leaderView["model"], other.ID)
	}
	stored, found, gerr := env.store.GetAgent(ctx, leaderID)
	if gerr != nil || !found || stored.NodeID != other.ID || stored.Runtime != "claude" || stored.Model != "opus" {
		t.Fatalf("stored leader = %+v found=%v err=%v", stored, found, gerr)
	}

	// CoS creates a niuma on an explicit node + runtime too (not the leader's).
	nout, serr := env.callToolFull(CoSAgentID, "agent_create", map[string]any{
		"role": "niuma", "leaderId": leaderID, "prompt": "在另一节点/运行时上干活。",
		"nodeId": other.ID, "runtime": "opencode", "model": "opencode-go/hy4-flash",
	})
	if serr != nil {
		t.Fatalf("agent_create niuma on explicit node/runtime: %v", serr)
	}
	niumaView := nout.(map[string]any)["agent"].(map[string]any)
	if niumaView["nodeId"] != other.ID || niumaView["runtime"] != "opencode" || niumaView["model"] != "opencode-go/hy4-flash" {
		t.Fatalf("created niuma = nodeId %v runtime %v model %v, want %s/opencode/opencode-go/hy4-flash",
			niumaView["nodeId"], niumaView["runtime"], niumaView["model"], other.ID)
	}

	// A niuma without nodeId follows the leader's node (not the local node).
	ndefaultOut, serr := env.callToolFull(CoSAgentID, "agent_create", map[string]any{
		"role": "niuma", "leaderId": leaderID, "prompt": "默认跟随 leader 节点。",
	})
	if serr != nil {
		t.Fatalf("agent_create niuma default placement: %v", serr)
	}
	ndefaultView := ndefaultOut.(map[string]any)["agent"].(map[string]any)
	if ndefaultView["nodeId"] != other.ID {
		t.Fatalf("default niuma nodeId = %v, want leader node %s", ndefaultView["nodeId"], other.ID)
	}

	// A leader without nodeId defaults to the tracked local (CoS) node.
	defaultOut, serr := env.callToolFull(CoSAgentID, "agent_create", map[string]any{
		"role": "leader", "name": "默认节点 Leader", "runtime": shared.RuntimeFake,
	})
	if serr != nil {
		t.Fatalf("agent_create leader default node: %v", serr)
	}
	if got := defaultOut.(map[string]any)["agent"].(map[string]any)["nodeId"]; got != local.ID {
		t.Fatalf("default leader nodeId = %v, want local node %s", got, local.ID)
	}

	// A node that does not advertise the runtime is rejected at creation.
	_, serr = env.callTool(CoSAgentID, "agent_create", map[string]any{
		"role": "leader", "name": "缺 runtime", "nodeId": local.ID, "runtime": "claude", "model": "opus",
	})
	if serr == nil || serr.Code != shared.CodeRuntimeUnavailable {
		t.Fatalf("agent_create runtime not on node = %v, want RUNTIME_UNAVAILABLE", serr)
	}

	// Pre-start (status=created) a nodeId change is allowed; after start it is
	// NODE_IMMUTABLE (deliberate: running agents keep their node).
	preOut, serr := env.callToolFull(CoSAgentID, "agent_create", map[string]any{
		"role": "leader", "name": "待启动 Leader", "nodeId": other2.ID, "runtime": "claude", "model": "opus",
	})
	if serr != nil {
		t.Fatalf("agent_create leader on third node: %v", serr)
	}
	preID := preOut.(map[string]any)["agent"].(map[string]any)["id"].(string)
	if _, serr := env.callTool(CoSAgentID, "agent_update", map[string]any{"agentId": preID, "nodeId": other.ID}); serr != nil {
		t.Fatalf("pre-start agent_update nodeId: %v", serr)
	}
	if ag, _, _ := env.store.GetAgent(ctx, preID); ag.NodeID != other.ID {
		t.Fatalf("pre-start nodeId move stored %q, want %q", ag.NodeID, other.ID)
	}
	if _, err := env.app.StartAgent(ctx, preID); err != nil {
		t.Fatalf("start moved leader: %v", err)
	}
	_, serr = env.callTool(CoSAgentID, "agent_update", map[string]any{"agentId": preID, "nodeId": other2.ID})
	if serr == nil || serr.Code != shared.CodeNodeImmutable {
		t.Fatalf("post-start agent_update nodeId = %v, want NODE_IMMUTABLE", serr)
	}
}

// TestCoSNodeRuntimeGuidance pins the minimal #53 guidance fill: prompts/cos.md
// and the agent_create/agent_update nodeId schema descriptions tell the CoS how
// to pick a node/runtime and why a started agent cannot move.
func TestCoSNodeRuntimeGuidance(t *testing.T) {
	cos := agents.CoSPrompt()
	for _, want := range []string{
		"node_list", "agent_create(nodeId=…, runtime=…)", "local 节点", "跟随 Leader 的节点",
		"NODE_IMMUTABLE", "agent_update", "agent_restart",
	} {
		if !strings.Contains(cos, want) {
			t.Fatalf("CoSPrompt missing %q", want)
		}
	}
	createNode := guidanceToolProps(t, "agent_create")["nodeId"].Description
	for _, want := range []string{"node_list", "local/CoS 所在节点", "niuma 跟随 leader", "在线", "runtime/模型"} {
		if !strings.Contains(createNode, want) {
			t.Fatalf("agent_create.nodeId description missing %q: %q", want, createNode)
		}
	}
	updateNode := guidanceToolProps(t, "agent_update")["nodeId"].Description
	for _, want := range []string{"启动前", "NODE_IMMUTABLE", "新建"} {
		if !strings.Contains(updateNode, want) {
			t.Fatalf("agent_update.nodeId description missing %q: %q", want, updateNode)
		}
	}
}
