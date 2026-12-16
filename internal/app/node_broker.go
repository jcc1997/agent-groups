package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// M6.3 Hub-side Node broker (D8 §10.1).
//
// The broker implements runtime.Port so the application layer (delivery, turns,
// runtime events, obs) keeps its existing call sites and its injectable
// runtime.Port tests. Routing is resolved inside the broker from the agent's
// persisted node_id; the Port signatures stay node-agnostic.
const (
	// nodeStartAckTimeout covers DSH first-start preparation (Manager ReadyTimeout
	// 90s + PrepareTimeout 180s worst case). Tests/fake runtime ack immediately.
	nodeStartAckTimeout = 3 * time.Minute
	// nodeDeliverAckTimeout mirrors the runtime request timeout (D2 §1.2: 20s).
	nodeDeliverAckTimeout = 20 * time.Second
	// nodeControlAckTimeout bounds stop/cancel acknowledgement waits.
	nodeControlAckTimeout = 15 * time.Second

	nodeBrokerEventsBuffer = 512
)

type nodePending struct {
	nodeID  string
	agentID string
	ch      chan nodewire.Ack
}

// nodeBroker is the Hub-side executor adapter for ag-node (implements
// runtime.Port plus the optional interfaces the app already probes).
type nodeBroker struct {
	app *App

	events chan runtime.Event

	mu       sync.Mutex
	pending  map[string]nodePending // key = commandId (deliveries use the delivery id)
	sessions map[string]string      // agentId -> last sessionId reported by the node
	versions map[string]string      // agentId -> last runtimeVersion reported by the node
}

func newNodeBroker(a *App) *nodeBroker {
	return &nodeBroker{
		app:      a,
		events:   make(chan runtime.Event, nodeBrokerEventsBuffer),
		pending:  map[string]nodePending{},
		sessions: map[string]string{},
		versions: map[string]string{},
	}
}

// ----- runtime.Port -----

// Spawn sends hub.agent.start and waits for the node acknowledgement (sent
// after Manager.Spawn returns: ready, or an error with a structured code).
func (b *nodeBroker) Spawn(ctx context.Context, spec runtime.AgentSpec) error {
	agent, found, err := b.app.store.GetAgent(ctx, spec.AgentID)
	if err != nil {
		return internal(err)
	}
	if !found {
		return shared.NewError(shared.CodeAgentNotRunning, "agent not found: "+spec.AgentID)
	}
	node, err := b.app.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return err
	}
	wireSpec, err := specToWire(spec)
	if err != nil {
		return err
	}
	cmdID := id.New("cmd")
	payload, err := json.Marshal(nodewire.AgentStart{CommandID: cmdID, AgentID: spec.AgentID, Spec: wireSpec})
	if err != nil {
		return internal(err)
	}
	ack, err := b.sendAndWait(ctx, node.ID, spec.AgentID, nodewire.Frame{
		ID: cmdID, Type: nodewire.TypeAgentStart, Payload: payload,
	}, nodeStartAckTimeout)
	if err != nil {
		return err
	}
	b.mu.Lock()
	if ack.SessionID != "" {
		b.sessions[spec.AgentID] = ack.SessionID
	}
	if ack.RuntimeVersion != "" {
		b.versions[spec.AgentID] = ack.RuntimeVersion
	}
	b.mu.Unlock()
	return nil
}

// Send delivers text using a fresh delivery id (kept for runtime.Port).
func (b *nodeBroker) Send(ctx context.Context, agentID, text string, mode runtime.Mode) (runtime.Mode, error) {
	return b.SendWithRequestID(ctx, agentID, text, mode, id.New("dlv"))
}

// SendWithRequestID delivers one batch and waits for the node ack. The
// requestID (hub delivery id) doubles as the wire command id so retries with
// the same request id stay idempotent at the node.
func (b *nodeBroker) SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		requestID = id.New("dlv")
	}
	agent, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return "", internal(err)
	}
	if !found {
		return "", shared.NewError(shared.CodeAgentNotRunning, "agent not found: "+agentID)
	}
	node, err := b.app.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(nodewire.AgentDeliver{
		CommandID:  requestID,
		DeliveryID: requestID,
		AgentID:    agentID,
		Text:       text,
		Mode:       string(mode),
	})
	if err != nil {
		return "", internal(err)
	}
	ack, err := b.sendAndWait(ctx, node.ID, agentID, nodewire.Frame{
		ID: requestID, Type: nodewire.TypeAgentDeliver, Payload: payload,
	}, nodeDeliverAckTimeout)
	if err != nil {
		return "", err
	}
	applied := runtime.Mode(ack.AppliedMode)
	if applied == "" {
		applied = mode
	}
	b.mu.Lock()
	if ack.SessionID != "" {
		b.sessions[agentID] = ack.SessionID
	}
	if ack.RuntimeVersion != "" {
		b.versions[agentID] = ack.RuntimeVersion
	}
	b.mu.Unlock()
	return applied, nil
}

// Cancel asks the node to cancel the agent's active turn.
func (b *nodeBroker) Cancel(ctx context.Context, agentID string) error {
	return b.controlCommand(ctx, agentID, nodewire.TypeAgentCancel)
}

// Stop asks the node to stop the agent process (session data is kept).
func (b *nodeBroker) Stop(ctx context.Context, agentID string) error {
	return b.controlCommand(ctx, agentID, nodewire.TypeAgentStop)
}

func (b *nodeBroker) controlCommand(ctx context.Context, agentID, frameType string) error {
	agent, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return internal(err)
	}
	if !found {
		// Manager.Stop on an unknown agent is a no-op; keep that contract.
		return nil
	}
	node, err := b.app.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return err
	}
	cmdID := id.New("cmd")
	var payload []byte
	switch frameType {
	case nodewire.TypeAgentStop:
		payload, err = json.Marshal(nodewire.AgentStop{CommandID: cmdID, AgentID: agentID})
	case nodewire.TypeAgentCancel:
		payload, err = json.Marshal(nodewire.AgentCancel{CommandID: cmdID, AgentID: agentID})
	default:
		err = fmt.Errorf("unsupported node frame type %q", frameType)
	}
	if err != nil {
		return internal(err)
	}
	_, err = b.sendAndWait(ctx, node.ID, agentID, nodewire.Frame{
		ID: cmdID, Type: frameType, Payload: payload,
	}, nodeControlAckTimeout)
	return err
}

// Events returns the normalized runtime event stream decoded from
// node.agent.event frames. It is consumed by the existing consumeRuntimeEvents
// goroutine.
func (b *nodeBroker) Events() <-chan runtime.Event { return b.events }

// SessionID reports the last session id the node reported for agentID.
func (b *nodeBroker) SessionID(agentID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[agentID]
}

// RuntimeVersion reports the last runtime version the node reported for agentID.
func (b *nodeBroker) RuntimeVersion(agentID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.versions[agentID]
}

// ----- frame ingress -----

// HandleFrame routes one frame read from a node WebSocket. It must stay
// non-blocking (no store/database work, no blocking channel send) so the hub
// WebSocket read loop keeps draining heartbeats/acks/events.
func (b *nodeBroker) HandleFrame(nodeID string, frame nodewire.Frame) {
	switch frame.Type {
	case nodewire.TypeNodeAck:
		var ack nodewire.Ack
		if err := json.Unmarshal(frame.Payload, &ack); err != nil {
			b.app.log.Warn("node ack payload invalid", "nodeId", nodeID, "error", err)
			return
		}
		if ack.CommandID == "" {
			ack.CommandID = frame.ID
		}
		if ack.CommandID == "" {
			return
		}
		b.mu.Lock()
		p, ok := b.pending[ack.CommandID]
		if ok {
			delete(b.pending, ack.CommandID)
		}
		if ok && p.nodeID == nodeID && p.agentID != "" {
			if ack.SessionID != "" {
				b.sessions[p.agentID] = ack.SessionID
			}
			if ack.RuntimeVersion != "" {
				b.versions[p.agentID] = ack.RuntimeVersion
			}
		}
		b.mu.Unlock()
		if !ok || p.nodeID != nodeID {
			// Late ack after timeout, or from a replaced connection: ignore.
			return
		}
		select {
		case p.ch <- ack:
		default:
		}
	case nodewire.TypeNodeEvent:
		var we nodewire.AgentEvent
		if err := json.Unmarshal(frame.Payload, &we); err != nil {
			b.app.log.Warn("node agent event payload invalid", "nodeId", nodeID, "error", err)
			return
		}
		if we.AgentID == "" || we.Type == "" {
			return
		}
		if we.SessionID != "" || we.RuntimeVersion != "" {
			b.mu.Lock()
			if we.SessionID != "" {
				b.sessions[we.AgentID] = we.SessionID
			}
			if we.RuntimeVersion != "" {
				b.versions[we.AgentID] = we.RuntimeVersion
			}
			b.mu.Unlock()
		}
		ev := runtime.Event{
			Type:           runtime.EventType(we.Type),
			AgentID:        we.AgentID,
			TurnID:         we.TurnID,
			Text:           we.Text,
			Status:         we.Status,
			Error:          we.Error,
			Traceparent:    we.Traceparent,
			SessionID:      we.SessionID,
			RuntimeVersion: we.RuntimeVersion,
		}
		select {
		case b.events <- ev:
		default:
			b.app.log.Warn("node runtime event dropped (consumer too slow)", "agentId", we.AgentID, "type", we.Type)
		}
	}
}

// failPendingForNode fails every pending command routed to nodeID immediately
// (connection closed or replaced) instead of waiting for the ack timeout.
func (b *nodeBroker) failPendingForNode(nodeID string) {
	if b == nil || nodeID == "" {
		return
	}
	b.mu.Lock()
	var failed []nodePending
	for cmdID, p := range b.pending {
		if p.nodeID == nodeID {
			failed = append(failed, p)
			delete(b.pending, cmdID)
		}
	}
	b.mu.Unlock()
	for _, p := range failed {
		select {
		case p.ch <- nodewire.Ack{CommandID: "", ErrorCode: shared.CodeNodeOffline, Error: "node connection closed"}:
		default:
		}
	}
}

// ----- helpers -----

func (b *nodeBroker) sendAndWait(ctx context.Context, nodeID, agentID string, frame nodewire.Frame, timeout time.Duration) (nodewire.Ack, error) {
	if frame.ID == "" {
		return nodewire.Ack{}, internal(fmt.Errorf("node frame %s has no command id", frame.Type))
	}
	ch := make(chan nodewire.Ack, 1)
	b.mu.Lock()
	b.pending[frame.ID] = nodePending{nodeID: nodeID, agentID: agentID, ch: ch}
	b.mu.Unlock()
	if err := b.app.SendNodeFrame(ctx, nodeID, frame); err != nil {
		b.removePending(frame.ID)
		return nodewire.Ack{}, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ack := <-ch:
		if ack.ErrorCode != "" || ack.Error != "" {
			return ack, ackToError(ack)
		}
		return ack, nil
	case <-ctx.Done():
		b.removePending(frame.ID)
		return nodewire.Ack{}, ctx.Err()
	case <-timer.C:
		b.removePending(frame.ID)
		return nodewire.Ack{}, shared.NewError("NODE_ACK_TIMEOUT",
			fmt.Sprintf("node did not acknowledge %s for agent %s within %s", frame.Type, agentID, timeout)).
			WithRetryable()
	}
}

func (b *nodeBroker) removePending(cmdID string) {
	b.mu.Lock()
	delete(b.pending, cmdID)
	b.mu.Unlock()
}

// ackToError converts a node ack error into a structured app error. Unknown
// runtime codes are still surfaced verbatim (HTTPStatus falls back to 500).
func ackToError(ack nodewire.Ack) *shared.Error {
	code := strings.TrimSpace(ack.ErrorCode)
	if code == "AGENT_NOT_FOUND" {
		// Node reports a missing runtime entry; the D8 external code is
		// AGENT_NOT_RUNNING.
		code = shared.CodeAgentNotRunning
	}
	if code == "" {
		code = "NODE_COMMAND_FAILED"
	}
	msg := strings.TrimSpace(ack.Error)
	if msg == "" {
		msg = "node command failed"
	}
	if code == shared.CodeNodeOffline || code == "NODE_ACK_TIMEOUT" {
		return shared.NewError(code, msg).WithRetryable()
	}
	return shared.NewError(code, msg)
}

// specToWire converts the Hub-composed runtime.AgentSpec into the wire-safe
// contract. It is an allow-list: Hub-local Cwd/WorktreePath, the generic Env
// map and any AG_AGENT_* fallback keys never cross the wire. Only the agent's
// own MCP token (TokenEnv -> Token) is forwarded.
func specToWire(spec runtime.AgentSpec) (nodewire.AgentSpec, error) {
	tokenEnv := strings.TrimSpace(spec.TokenEnv)
	if tokenEnv == "" {
		tokenEnv = "AG_AGENT_TOKEN"
	}
	token := configToken(spec, tokenEnv)
	if token == "" {
		return nodewire.AgentSpec{}, shared.BadArg("agent MCP token is missing from runtime spec").
			WithHint("the hub stores the raw agent token in <data>/agents/<id>.json; ensure it exists before starting the agent")
	}
	skills := make([]nodewire.Skill, 0, len(spec.Skills))
	for _, skill := range spec.Skills {
		skills = append(skills, nodewire.Skill{
			ID: skill.ID, Title: skill.Title, Description: skill.Description, Content: skill.Content,
		})
	}
	return nodewire.AgentSpec{
		AgentID:          spec.AgentID,
		Runtime:          spec.Runtime,
		Model:            spec.Model,
		Provider:         spec.Provider,
		SessionID:        spec.SessionID,
		PermissionMode:   spec.PermissionMode,
		MCPURL:           spec.MCPURL,
		TokenEnv:         tokenEnv,
		Token:            token,
		Role:             spec.Role,
		LeaderID:         spec.LeaderID,
		RoleTemplate:     spec.RoleTemplate,
		ProjectID:        spec.ProjectID,
		MaxNiuma:         spec.MaxNiuma,
		Branch:           spec.Branch,
		SystemPrompt:     spec.SystemPrompt,
		Skills:           skills,
		SkillMode:        spec.SkillMode,
		Guidance:         spec.Guidance,
		TurnTimeoutMs:    spec.TurnTimeoutMs,
		FollowupQueueMax: spec.FollowupQueueMax,
	}, nil
}

// configToken reads the raw agent token from the spec env; the runtime
// manager's validateSpec already falls back to AG_AGENT_TOKEN.
func configToken(spec runtime.AgentSpec, tokenEnv string) string {
	if spec.Env == nil {
		return ""
	}
	if token := strings.TrimSpace(spec.Env[tokenEnv]); token != "" {
		return token
	}
	return strings.TrimSpace(spec.Env["AG_AGENT_TOKEN"])
}
