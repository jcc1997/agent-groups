package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// Node execution adapter methods.
//
// These are the node-only semantics the application used to branch on with
// `a.nodeExecution`. They live on the Hub-side nodeBroker so callers use one
// uniform contract for both execution planes: when an in-process runtime is
// injected the broker is nil and every method is nil-safe, returning the same
// default the non-node branch used to return. No app caller inspects
// `nodeExecution` (or the broker pointer) for business behavior.

// deliveryTargetReady reports whether an agent has a reachable node that can
// accept pending-delivery replay. Non-node brokers always return true.
func (b *nodeBroker) deliveryTargetReady(ctx context.Context, agentID string) bool {
	if b == nil || b.app == nil {
		return true
	}
	a := b.app
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		return true
	}
	// Terminal agents bypass the gate so replay can finalise their rows as
	// failed without sending or waking anything.
	switch agent.Status {
	case shared.AgentStopped, shared.AgentError, shared.AgentArchived:
		return true
	}
	if agent.NodeID != "" {
		return a.IsNodeConnected(agent.NodeID)
	}
	node, nerr := a.resolveNodeForAgent(ctx, agent)
	if nerr != nil {
		return false
	}
	return a.IsNodeConnected(node.ID)
}

// appliedModeAtSeq returns the node-reported applied mode for the exact
// delivery seq from the in-memory projection. ok=false for a non-node runtime
// or when the projection has no matching checkpoint.
func (b *nodeBroker) appliedModeAtSeq(agentID string, seq int64) (runtime.Mode, bool) {
	if b == nil {
		return "", false
	}
	p, ok := b.agentProjection(agentID)
	if !ok || p.LastAppliedSeq != seq {
		return "", false
	}
	m := strings.TrimSpace(p.LastAppliedMode)
	if m == string(runtime.ModeSteer) || m == string(runtime.ModeFollowup) {
		return runtime.Mode(m), true
	}
	return "", false
}

// reconcileProcessState returns the node-reported process state used by error
// reconciliation. In-process runtimes (nil broker) have no node process to
// check and preserve the historical "not_applicable" active result.
func (b *nodeBroker) reconcileProcessState(agentID string) (string, bool) {
	if b == nil || b.app == nil {
		return "not_applicable", true
	}
	p, ok := b.agentProjection(agentID)
	if !ok {
		return "", false
	}
	return p.ProcessState, p.ProcessState == nodewire.ProcessStateActive
}

// pendingRestartTargetReady reports whether a deferred "restart when idle"
// intent can be resumed now. Non-node brokers have no node connection to wait
// for and always return true; node mode waits for the node's live connection
// (its hello resumes pending restarts).
func (b *nodeBroker) pendingRestartTargetReady(nodeID string) bool {
	if b == nil || b.app == nil {
		return true
	}
	return b.app.IsNodeConnected(nodeID)
}

// resolveCreatePlacement resolves a creation-time placement target. Non-node
// runtimes keep the requested nodeId verbatim and skip node validation.
func (b *nodeBroker) resolveCreatePlacement(ctx context.Context, nodeID string) (string, shared.Node, error) {
	if b == nil || b.app == nil {
		return nodeID, shared.Node{}, nil
	}
	node, err := b.app.resolveNodeForCreate(ctx, nodeID)
	if err != nil {
		return "", shared.Node{}, err
	}
	return node.ID, node, nil
}

// validateCreateRuntimeModel checks a creation-time placement target against
// the node's advertised runtimes/models. Non-node runtimes skip the check.
func (b *nodeBroker) validateCreateRuntimeModel(node shared.Node, runtimeName, model string) error {
	if b == nil {
		return nil
	}
	return validateNodeRuntimeModel(node, runtimeName, model)
}

// prepareStartPlacement enforces the node placement check before writing
// "starting": the target node must be online and advertise the effective
// runtime, and legacy rows without a node are pinned to the resolved default.
// Non-node runtimes skip the block unchanged.
func (b *nodeBroker) prepareStartPlacement(ctx context.Context, agent *shared.Agent) error {
	if b == nil || b.app == nil || agent == nil {
		return nil
	}
	a := b.app
	eff, _, _, derr := a.effectiveConfigFor(ctx, *agent)
	if derr != nil {
		return derr
	}
	targetRuntime := firstNonEmpty(eff.Runtime, agent.Runtime)
	node, nerr := a.validateNodeForStart(ctx, *agent, targetRuntime)
	if nerr != nil {
		return nerr
	}
	if agent.NodeID == "" {
		// Pin legacy rows (created before placement) to the resolved default
		// so broker routing does not drift between calls.
		if err := a.store.UpdateAgentNode(ctx, agent.ID, node.ID, nowString()); err != nil {
			return internal(err)
		}
		// #83 V1: a fresh placement must never be hidden by a cached
		// invalid-snapshot verdict from an earlier snapshot.
		a.forgetInvalidSnapshotCache(agent.ID)
		agent.NodeID = node.ID
	}
	return nil
}

// prepareNodeIDUpdate applies the nodeId branch of a config update. Non-node
// runtimes refuse a different explicit nodeId with the historical in-process
// error; node mode resolves the default node, enforces immutability after the
// first start, and resolves the target node for validation.
func (b *nodeBroker) prepareNodeIDUpdate(ctx context.Context, agent shared.Agent, requested string) (changedNodeID string, targetNode shared.Node, targetNodeResolved bool, err error) {
	if b == nil || b.app == nil {
		if requested != "" && requested != agent.NodeID {
			return "", shared.Node{}, false, shared.NewError(shared.CodeNodeImmutable,
				"node cannot be changed when using an in-process runtime")
		}
		return "", shared.Node{}, false, nil
	}
	a := b.app
	if requested == "" {
		resolved, derr := a.defaultNodeID(ctx)
		if derr != nil {
			return "", shared.Node{}, false, derr
		}
		requested = resolved
	}
	if requested != agent.NodeID {
		if agent.Status != shared.AgentCreated {
			return "", shared.Node{}, false, shared.NewError(shared.CodeNodeImmutable,
				"node cannot be changed after the agent has started").
				WithHint("stop or recreate the agent on the target node; running agents keep their node")
		}
		node, nerr := a.resolveNodeForCreate(ctx, requested)
		if nerr != nil {
			return "", shared.Node{}, false, nerr
		}
		if node.ID != agent.NodeID {
			return node.ID, node, true, nil
		}
	}
	return "", shared.Node{}, false, nil
}

// validateConfigPlacement validates the effective runtime/model (and any node
// change) of an existing agent against its node. Non-node runtimes skip the
// check and do not decode the prior config snapshot.
func (b *nodeBroker) validateConfigPlacement(ctx context.Context, agent shared.Agent, beforeRaw json.RawMessage, afterCfg agents.Config, oldRuntime, oldModel, newRuntime, newModel, changedNodeID string, targetNode shared.Node, targetNodeResolved bool) error {
	if b == nil || b.app == nil {
		return nil
	}
	a := b.app
	beforeCfg, berr := agents.Decode(beforeRaw)
	if berr != nil {
		return berr
	}
	oldEffRuntime, oldEffModel, effErr := a.effectiveRuntimeModelForConfig(ctx, agent, beforeCfg, oldRuntime, oldModel)
	if effErr != nil {
		return effErr
	}
	effRuntime, effModel, effErr := a.effectiveRuntimeModelForConfig(ctx, agent, afterCfg, newRuntime, newModel)
	if effErr != nil {
		return effErr
	}
	if changedNodeID == "" && oldEffRuntime == effRuntime && oldEffModel == effModel {
		return nil
	}
	if !targetNodeResolved {
		node, nerr := a.resolveNodeForCreate(ctx, agent.NodeID)
		if nerr != nil {
			return nerr
		}
		targetNode = node
	}
	return validateNodeRuntimeModel(targetNode, effRuntime, effModel)
}

// lastAckedAtForNode returns the newest successful command-ack timestamp
// across the agent projections reported for nodeID (nil broker = zero time).
func (b *nodeBroker) lastAckedAtForNode(nodeID string) time.Time {
	if b == nil {
		return time.Time{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out time.Time
	for _, p := range b.snapshots[nodeID] {
		if p.LastAckedAt.After(out) {
			out = p.LastAckedAt
		}
	}
	return out
}

// runReconcilerTick is the nodeBroker-owned entry guard for the node
// reconciler sweep. A nil broker (in-process runtime) makes it a no-op.
func (b *nodeBroker) runReconcilerTick(ctx context.Context, now time.Time) {
	if b == nil || b.app == nil {
		return
	}
	b.app.runNodeReconcilerTick(ctx, now)
}
