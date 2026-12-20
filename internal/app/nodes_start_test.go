package app

import (
	"context"
	"encoding/json"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

// TestStartAgentRejectsRuntimeAfterNodeCapabilityRefresh covers LEAD-11: the
// start-time RUNTIME_UNAVAILABLE guard that stays reachable after the
// create-time check passes. An agent is created while its node advertises the
// effective runtime; the node then refreshes its capabilities (heartbeat /
// reconnect node.hello) without that runtime, so StartAgent must reject with
// RUNTIME_UNAVAILABLE (HTTP 503) and leave no side effects: the agent stays
// created (no starting/idle/error residue), no hub.agent.start frame reaches
// the node, and no agent.status event is published. Restoring the advertised
// runtime lets the same agent start normally, proving the rejection came from
// the refreshed capability set and not a broken agent.
func TestStartAgentRejectsRuntimeAfterNodeCapabilityRefresh(t *testing.T) {
	env := newNodeModeEnv(t)
	ctx := context.Background()
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "runtime-drift-node", fakeCaps, conn)
	env.app.SetLocalNodeID(node.ID)

	created, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "运行时漂移", Runtime: shared.RuntimeFake, NodeID: node.ID,
	})
	if err != nil {
		t.Fatalf("create leader while runtime advertised: %v", err)
	}
	agentID := created.Agent.ID
	if created.Agent.Status != shared.AgentCreated {
		t.Fatalf("agent status at creation = %q, want created", created.Agent.Status)
	}
	before, found, err := env.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		t.Fatalf("get created agent: found=%v err=%v", found, err)
	}

	// The node refreshes its capabilities without "fake".
	onlyDSH := `{"runtimes":[{"id":"dsh","version":"0.2.2"}]}`
	if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(onlyDSH),
	}); err != nil {
		t.Fatalf("refresh node capabilities: %v", err)
	}

	// Subscribe after creation/refresh so only start-path events are observed.
	_, events, cancel := env.app.Bus().Subscribe(env.app.Bus().LastID(), 16)
	defer cancel()

	_, err = env.app.StartAgent(ctx, agentID)
	if err == nil {
		t.Fatalf("start with runtime removed from node capabilities must fail")
	}
	appErr, ok := shared.AsError(err)
	if !ok || appErr.Code != shared.CodeRuntimeUnavailable {
		t.Fatalf("start error = %v, want %s", err, shared.CodeRuntimeUnavailable)
	}
	if got := shared.HTTPStatus(appErr.Code); got != 503 {
		t.Fatalf("HTTPStatus(%s) = %d, want 503", appErr.Code, got)
	}

	// Rejection must not send anything to the node (no spawn frame).
	conn.mu.Lock()
	sentFrames := len(conn.frames)
	conn.mu.Unlock()
	if sentFrames != 0 {
		t.Fatalf("rejected start sent %d node frame(s), want 0", sentFrames)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 0 {
		t.Fatalf("rejected start sent %d hub.agent.start frame(s), want 0", len(starts))
	}

	// Rejection must not publish a status event.
	select {
	case ev := <-events:
		t.Fatalf("rejected start published event %q, want none", ev.Type)
	default:
	}

	// The agent row must not be mutated by the rejected start: still created,
	// same UpdatedAt, no session, no error status.
	after, found, err := env.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		t.Fatalf("get agent after rejected start: found=%v err=%v", found, err)
	}
	if after.Status != shared.AgentCreated {
		t.Fatalf("agent status after rejected start = %q, want created", after.Status)
	}
	if after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("agent UpdatedAt after rejected start = %q, want unchanged %q", after.UpdatedAt, before.UpdatedAt)
	}
	if after.SessionID != "" {
		t.Fatalf("agent session after rejected start = %q, want empty", after.SessionID)
	}
	detail, derr := env.app.GetAgentDetail(ctx, agentID)
	if derr != nil {
		t.Fatalf("agent detail: %v", derr)
	}
	if detail.Agent.LastError != "" {
		t.Fatalf("agent lastError after rejected start = %q, want empty", detail.Agent.LastError)
	}

	// Restore the capability: the same agent now starts, proving the guard was
	// the refreshed capability set and the agent itself is healthy.
	if _, err := env.app.NodeConnected(ctx, node.ID, nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(fakeCaps),
	}); err != nil {
		t.Fatalf("restore node capabilities: %v", err)
	}
	started, err := env.app.StartAgent(ctx, agentID)
	if err != nil {
		t.Fatalf("start after runtime advertised again: %v", err)
	}
	if started.Status != shared.AgentIdle {
		t.Fatalf("started status = %q, want idle", started.Status)
	}
	if starts := conn.framesOfType(nodewire.TypeAgentStart); len(starts) != 1 {
		t.Fatalf("hub.agent.start frames after restore = %d, want 1", len(starts))
	}
}
