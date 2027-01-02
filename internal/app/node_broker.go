package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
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
// The broker implements runtime.AgentRuntime so the application layer
// (delivery, turns, runtime events, obs) uses one explicit contract. Routing is
// resolved inside the broker from the agent's persisted node_id; the contract
// methods stay node-agnostic. Legacy runtime.Port test fakes are adapted by
// runtime.AsAgentRuntime.
const (
	// nodeStartAckTimeout covers DSH first-start preparation (Manager ReadyTimeout
	// 90s + PrepareTimeout 180s worst case). Tests/fake runtime ack immediately.
	nodeStartAckTimeout = 3 * time.Minute
	// nodeDeliverAckTimeout mirrors the runtime request timeout (D2 §1.2: 20s).
	nodeDeliverAckTimeout = 20 * time.Second
	// nodeControlAckTimeout bounds stop/cancel acknowledgement waits.
	nodeControlAckTimeout = 15 * time.Second
	// nodeToolOutputAckTimeout bounds the Hub wait for one
	// hub.tool.output.write ack (oversized tool/knowledge result persisted to
	// the owning agent's node-local tmp). Nodes that lack support are refused
	// up front via the advertised capability; this timeout is the backstop
	// for a connected node that stops acknowledging, so a relay can never hang
	// a tool call or fall back to a Hub-local path.
	nodeToolOutputAckTimeout = 10 * time.Second
	// nodeModelsRefreshAckTimeout bounds the Hub wait for one
	// hub.node.models.refresh ack. It is larger than the node's 10s probe
	// timeout so a slow/failed probe still returns its per-runtime status.
	nodeModelsRefreshAckTimeout = 20 * time.Second
	// nodeCompactAckTimeout bounds the Hub wait for one hub.agent.compact ack.
	// Compaction is long-running (the codex and opencode adapters each allow
	// 3m), so it must not reuse the short stop/cancel control ack timeout.
	// The Hub budget must also exceed the node-side bound so a real node-side
	// failure (adapter COMPACT_TIMEOUT/COMPACT_FAILED, NOT_READY, ...) is
	// acked with its reason instead of being masked by a generic "node did not
	// acknowledge" timeout (#149): wake an idle-sleeping agent (Spawn waits up
	// to the runtime manager's 90s ReadyTimeout) + the manager's own 4m
	// CompactTimeout = 5m30s. Local to the app layer: the control plane may
	// only reference runtime.Port contract symbols.
	nodeCompactAckTimeout = 6 * time.Minute

	nodeBrokerEventsBuffer = 4096

	// #83 V1: invalid snapshot-entry noise control (in-memory only, bounded).
	//
	// nodeSnapshotInvalidTTL bounds how long a "this agent is not owned by this
	// node" verdict is cached so the ~10s snapshot loop does not re-query the DB
	// for the same dead/archived entries. The Hub drops the entry immediately
	// whenever it assigns or moves an agent to a node (forgetInvalidSnapshotCache),
	// and the TTL is the backstop so a re-assigned agent can never stay hidden.
	nodeSnapshotInvalidTTL = 5 * time.Minute
	// nodeSnapshotNoiseCap bounds the warn-once / invalid-cache maps; beyond it
	// the oldest entries are evicted (worst case: one extra WARN for that agent).
	nodeSnapshotNoiseCap = 4096
)

// snapshotInvalidVerdict is one cached "agentID is not (or no longer) owned by
// nodeID" verdict. nodeID is part of the entry so a re-assignment to another
// node misses the cache immediately.
type snapshotInvalidVerdict struct {
	nodeID string
	at     time.Time
}

type nodePending struct {
	nodeID    string
	agentID   string
	frameType string // M6.4: lets a ProcessState-less ack default by command kind
	// processStateAtSend is the node-reported state when the command was sent ("" =
	// unknown). A snapshot can arrive before the ack, so the ack is judged against
	// this state, not against the state at ack time.
	processStateAtSend string
	ch                 chan nodewire.Ack
}

// nodeAgentProjection is one agent's latest in-memory runtime projection
// reported by a node (M6.4): processState / sessionId / runtimeVersion /
// lastAppliedSeq. It is never written to SQLite.
type nodeAgentProjection struct {
	AgentID                  string
	Status                   string
	ProcessState             string
	SessionID                string
	RuntimeVersion           string
	LastAppliedSeq           int64
	LastAppliedMode          string
	LastAppliedDegraded      bool
	LastAppliedDegradeReason string
	// TurnActive is the node-reported additive active-turn state. Nil means
	// unknown (old node / no evidence); false is an explicit idle report.
	TurnActive *bool
	// TurnSeq is the node-local EventSeq of the last applied TurnActive update
	// (0 for unversioned/old-node updates). Used to reject stale acks/events.
	TurnSeq int64
	// TurnToken identifies the active turn (node-reported; empty on old nodes
	// or when inactive).
	TurnToken string
	BootID    string
	TurnRev   int64
	NodeID    string
	// LastAckedAt is the receive time of the last successful node.ack for a
	// non-tool-output command (P1-C outbound positive-evidence timestamp;
	// in-memory only, never persisted).
	LastAckedAt time.Time
}

// nodeBroker is the Hub-side executor adapter for ag-node. It implements the
// explicit runtime.AgentRuntime contract over the node WebSocket.
type nodeBroker struct {
	app *App

	events chan runtime.Event

	mu       sync.Mutex
	pending  map[string]nodePending // key = commandId (deliveries use the delivery id)
	sessions map[string]string      // agentId -> last sessionId reported by the node
	versions map[string]string      // agentId -> last runtimeVersion reported by the node
	// M6.4 per-node full snapshots (nodeID → agentID → projection): replaced
	// wholesale by node.hello and node.agent.snapshot; updated incrementally by
	// ack.ProcessState / event.SessionID. Pure memory, never persisted.
	snapshots map[string]map[string]nodeAgentProjection
	nodeBoot  map[string]string
	// runtimeStarts are queued runtime-start changes, applied after mu is released
	// (see flushRuntimeStarts). flushMu keeps batches in queue order.
	runtimeStarts []runtimeStartTransition
	flushMu       sync.Mutex

	// startAckTimeout is a test seam for nodeStartAckTimeout (wake timeout test).
	startAckTimeout time.Duration
	// toolOutputAckTimeout is a test seam for nodeToolOutputAckTimeout.
	toolOutputAckTimeout time.Duration
	// modelsRefreshAckTimeout is a test seam for nodeModelsRefreshAckTimeout.
	modelsRefreshAckTimeout time.Duration
	// #83 V1: invalid snapshot entry noise control. snapshotWarned dedupes the
	// WARN per node+agent (first time WARN, later DEBUG); snapshotInvalid caches
	// the invalid verdict per agentID for nodeSnapshotInvalidTTL so the periodic
	// snapshot path does not re-query GetAgent every time. Both in-memory only.
	snapshotNoiseMu    sync.Mutex
	snapshotWarned     map[string]time.Time              // key: nodeID + "\x00" + agentID
	snapshotInvalid    map[string]snapshotInvalidVerdict // key: agentID
	snapshotInvalidTTL time.Duration                     // test seam (default nodeSnapshotInvalidTTL)
	// compactAckTimeout is a test seam for nodeCompactAckTimeout.
	compactAckTimeout time.Duration
}

func newNodeBroker(a *App) *nodeBroker {
	return &nodeBroker{
		app:                a,
		events:             make(chan runtime.Event, nodeBrokerEventsBuffer),
		pending:            map[string]nodePending{},
		sessions:           map[string]string{},
		versions:           map[string]string{},
		snapshots:          map[string]map[string]nodeAgentProjection{},
		nodeBoot:           map[string]string{},
		snapshotWarned:     map[string]time.Time{},
		snapshotInvalid:    map[string]snapshotInvalidVerdict{},
		snapshotInvalidTTL: nodeSnapshotInvalidTTL,
	}
}

// ----- runtime.AgentRuntime -----

var _ runtime.AgentRuntime = (*nodeBroker)(nil)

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
	_, err = b.sendAndWait(ctx, node.ID, spec.AgentID, nodewire.Frame{
		ID: cmdID, Type: nodewire.TypeAgentStart, Payload: payload,
	}, b.startTimeout())
	if err != nil {
		return err
	}
	// HandleFrame already folded this ack into the projection when it
	// resolved the pending command; never apply the same ack twice.
	return nil
}

// startTimeout returns nodeStartAckTimeout unless a test set a shorter seam.
func (b *nodeBroker) startTimeout() time.Duration {
	if b.startAckTimeout > 0 {
		return b.startAckTimeout
	}
	return nodeStartAckTimeout
}

// compactTimeout returns nodeCompactAckTimeout unless a test set a
// shorter seam. Compaction is a long-running command (codex allows 3m), so it
// must not reuse the short stop/cancel control ack timeout.
func (b *nodeBroker) compactTimeout() time.Duration {
	if b.compactAckTimeout > 0 {
		return b.compactAckTimeout
	}
	return nodeCompactAckTimeout
}

// Send delivers text using a fresh delivery id (kept for runtime.Port).
func (b *nodeBroker) Send(ctx context.Context, agentID, text string, mode runtime.Mode) (runtime.Mode, error) {
	return b.SendWithRequestID(ctx, agentID, text, mode, id.New("dlv"))
}

// SendWithRequestID delivers one batch (legacy seq=0 path) and waits for the
// node ack. The requestID (hub delivery id) doubles as the wire command id so
// retries with the same request id stay idempotent at the node.
func (b *nodeBroker) SendWithRequestID(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
	return b.SendWithSeq(ctx, agentID, text, mode, requestID, 0)
}

// SendWithSeq is the M6.5 optional extension of runtime.Port used by the
// delivery layer: the persisted per-agent delivery seq travels in
// AgentDeliver.Seq so the Node can dedupe (seq <= lastAppliedSeq) and persist
// its checkpoint. Retries reuse the same requestID (delivery id) and seq.
func (b *nodeBroker) SendWithSeq(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error) {
	res, err := b.SendWithSeqResult(ctx, agentID, text, mode, requestID, seq)
	return res.Applied, err
}

// SendWithSeqResult is SendWithSeq carrying the additive applied/degraded
// metadata. Node-only delivery semantics live here instead of in the app
// layer: pre-wake the node process when its snapshot reports sleeping/stopped,
// and retry once after an implicit wake when a deliver ack is AGENT_NOT_RUNNING.
func (b *nodeBroker) SendWithSeqResult(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error) {
	if err := b.preWakeForDelivery(ctx, agentID); err != nil {
		return runtime.DeliveryResult{}, err
	}
	res, err := b.sendWithSeqResultOnce(ctx, agentID, text, mode, requestID, seq)
	if err == nil {
		return res, nil
	}
	woke, werr := b.wakeAfterAgentNotRunning(ctx, agentID, err)
	if werr != nil {
		return runtime.DeliveryResult{}, werr
	}
	if woke {
		return b.sendWithSeqResultOnce(ctx, agentID, text, mode, requestID, seq)
	}
	return res, err
}

func (b *nodeBroker) sendWithSeqResultOnce(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		requestID = id.New("dlv")
	}
	agent, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return runtime.DeliveryResult{}, internal(err)
	}
	if !found {
		return runtime.DeliveryResult{}, shared.NewError(shared.CodeAgentNotRunning, "agent not found: "+agentID)
	}
	node, err := b.app.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return runtime.DeliveryResult{}, err
	}
	payload, err := json.Marshal(nodewire.AgentDeliver{
		CommandID:  requestID,
		DeliveryID: requestID,
		AgentID:    agentID,
		Seq:        seq,
		Text:       text,
		Mode:       string(mode),
	})
	if err != nil {
		return runtime.DeliveryResult{}, internal(err)
	}
	ack, err := b.sendAndWait(ctx, node.ID, agentID, nodewire.Frame{
		ID: requestID, Type: nodewire.TypeAgentDeliver, Payload: payload,
	}, nodeDeliverAckTimeout)
	if err != nil {
		return runtime.DeliveryResult{}, err
	}
	applied := runtime.Mode(strings.TrimSpace(ack.AppliedMode))
	degraded := false
	explicitDegraded := ack.Degraded != nil
	if explicitDegraded {
		degraded = *ack.Degraded
	}
	reason := strings.TrimSpace(ack.DegradeReason)
	if applied == "" {
		// Old nodes omit appliedMode when they treat a delivery as plain
		// followup. Never record a requested steer as applied=steer by guess:
		// default to followup (and mark the steer request degraded).
		applied = runtime.ModeFollowup
		if mode == runtime.ModeSteer {
			degraded = true
			if reason == "" {
				reason = "legacy-node-missing-applied-mode"
			}
		}
	}
	if applied != runtime.ModeSteer && applied != runtime.ModeFollowup {
		return runtime.DeliveryResult{}, internal(fmt.Errorf("node ack returned unknown applied mode %q", string(applied)))
	}
	// Only synthesize degraded for old nodes that omitted the field. A new
	// node's explicit degraded=false (non-degraded accepted followup) must be
	// preserved so interrupt handling still issues Cancel when appropriate.
	if applied != mode && !degraded && !explicitDegraded {
		degraded = true
	}
	// HandleFrame already applied this ack once when resolving the pending
	// command.
	turnToken := strings.TrimSpace(ack.TurnToken)
	if turnToken == "" {
		if p, ok := b.agentProjection(agentID); ok && p.TurnToken != "" {
			turnToken = p.TurnToken
		}
	}
	return runtime.DeliveryResult{Applied: applied, Degraded: degraded, DegradeReason: reason, TurnToken: turnToken}, nil
}

// SendWithRequestIDResult adapts the per-request delivery call to the
// detailed result shape (the Node wire ack carries degraded/reason too).
func (b *nodeBroker) SendWithRequestIDResult(ctx context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error) {
	return b.SendWithSeqResult(ctx, agentID, text, mode, requestID, 0)
}

// ActiveTurn reports the node-reported active-turn state for agentID.
// known=false (old node / no snapshot) means unknown; callers treat it as not
// busy for interrupts.
func (b *nodeBroker) ActiveTurn(agentID string) (active bool, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, byAgent := range b.snapshots {
		if p, ok := byAgent[agentID]; ok {
			if p.TurnActive == nil {
				return false, false
			}
			return *p.TurnActive, true
		}
	}
	return false, false
}

// ActiveTurnInfo reports the node-reported active turn state and turn token
// (additive conditional-cancel support).
func (b *nodeBroker) ActiveTurnInfo(agentID string) (active bool, turnID string, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, byAgent := range b.snapshots {
		if p, ok := byAgent[agentID]; ok {
			if p.TurnActive == nil {
				return false, "", false
			}
			return *p.TurnActive, p.TurnToken, true
		}
	}
	return false, "", false
}

// UnknownActiveTurnFallsBackToDB implements runtime.AgentRuntime. In node
// mode an old node without a TurnActive report is unknown => not busy; the
// Hub must never guess from stale DB status.
func (b *nodeBroker) UnknownActiveTurnFallsBackToDB() bool { return false }

// State implements runtime.AgentRuntime. The Hub-side broker has no local
// supervisor lifecycle state; node-reported state is exposed through
// ActiveTurn/ActiveTurnInfo and the node projection. Returning ErrUnsupported
// preserves the legacy "unknown" result for every delivery caller instead of
// guessing from node projections.
func (b *nodeBroker) State(agentID string) (runtime.State, error) {
	return "", runtime.ErrUnsupported
}

// CachedDelivery implements runtime.AgentRuntime. The broker keeps no Hub-side
// requestId result cache: node-side dedupe is authoritative and old nodes may
// not provide one, so this is always a miss (the legacy assertion-miss result).
func (b *nodeBroker) CachedDelivery(agentID, requestID string) (runtime.DeliveryResult, bool) {
	return runtime.DeliveryResult{}, false
}

// CancelTurn sends a cancel bound to expectedTurnID; the node delegates to its
// runtime/adapter conditional cancel. A no-op/timeout mismatch still returns
// success (cancelled false is not distinguishable over this legacy control
// path; the message was never accepted and resend remains safe).
func (b *nodeBroker) CancelTurn(ctx context.Context, agentID, expectedTurnID string) (bool, error) {
	if err := b.controlCommandToken(ctx, agentID, nodewire.TypeAgentCancel, expectedTurnID); err != nil {
		return false, err
	}
	return true, nil
}

// Cancel asks the node to cancel the agent's active turn.
func (b *nodeBroker) Cancel(ctx context.Context, agentID string) error {
	return b.controlCommand(ctx, agentID, nodewire.TypeAgentCancel)
}

// CancelWithToken cancels only if the node's active turn still matches
// expectedTurnToken (additive optional extension used by interrupt retries
// and reconciler auto-recovery). An empty token is refused without sending any
// frame: a tokenless cancel would be unconditional and could kill a newer turn.
func (b *nodeBroker) CancelWithToken(ctx context.Context, agentID, expectedTurnToken string) error {
	expectedTurnToken = strings.TrimSpace(expectedTurnToken)
	if expectedTurnToken == "" {
		return shared.NewError(shared.CodeBadArg, "cancel requires a non-empty expected turn token")
	}
	return b.controlCommandToken(ctx, agentID, nodewire.TypeAgentCancel, expectedTurnToken)
}

// Compact implements runtime.AgentRuntime for node mode (#54 C1b). It asks the
// node that owns agentID to compact the agent's current runtime session and
// waits for the node ack (ok only after compaction finished). A node that does
// not advertise the additive `compact` capability is refused fast with
// runtime.ErrUnsupported without sending an unknown frame; a node that
// advertises it but whose runtime lacks Compact acks COMPACT_UNSUPPORTED, which
// is mapped back onto runtime.ErrUnsupported.
func (b *nodeBroker) Compact(ctx context.Context, agentID string) error {
	agent, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return internal(err)
	}
	if !found {
		return shared.NewError(shared.CodeAgentNotRunning, "agent not found: "+agentID)
	}
	node, err := b.app.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return err
	}
	if !nodeSupportsCompact(node) {
		return runtime.ErrUnsupported
	}
	cmdID := id.New("cmd")
	payload, err := json.Marshal(nodewire.AgentCompact{CommandID: cmdID, AgentID: agentID})
	if err != nil {
		return internal(err)
	}
	if _, err := b.sendAndWait(ctx, node.ID, agentID, nodewire.Frame{
		ID: cmdID, Type: nodewire.TypeAgentCompact, Payload: payload,
	}, b.compactTimeout()); err != nil {
		if se, ok := shared.AsError(err); ok && se.Code == nodewire.CodeAgentCompactUnsupported {
			return runtime.ErrUnsupported
		}
		return err
	}
	return nil
}

// Stop asks the node to stop the agent process (session data is kept).
func (b *nodeBroker) Stop(ctx context.Context, agentID string) error {
	return b.controlCommand(ctx, agentID, nodewire.TypeAgentStop)
}

func (b *nodeBroker) controlCommand(ctx context.Context, agentID, frameType string) error {
	return b.controlCommandToken(ctx, agentID, frameType, "")
}

func (b *nodeBroker) controlCommandToken(ctx context.Context, agentID, frameType, expectedTurnToken string) error {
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
		payload, err = json.Marshal(nodewire.AgentCancel{CommandID: cmdID, AgentID: agentID, ExpectedTurnToken: expectedTurnToken})
	default:
		err = fmt.Errorf("unsupported node frame type %q", frameType)
	}
	if err != nil {
		return internal(err)
	}
	_, err = b.sendAndWait(ctx, node.ID, agentID, nodewire.Frame{
		ID: cmdID, Type: frameType, Payload: payload,
	}, nodeControlAckTimeout)
	if err != nil {
		return err
	}
	// HandleFrame already applied this ack when resolving the pending command.
	return nil
}

// PersistToolOutput implements runtime.AgentRuntime. It relays one oversized
// tool/knowledge result to the Node that owns agentID and waits (bounded) for
// the node-local tmp ack. The full serialized JSON travels in the
// authenticated Hub↔Node WebSocket frame; the Node persists it under
// <workspaceRoot>/<agentId>/.agent-groups/tmp and returns that node-local
// tmpDir/file. Old nodes that do not advertise toolOutput support fail fast;
// a connected but silent node fails after the bounded ack timeout. Never
// returns or falls back to a Hub-local path.
func (b *nodeBroker) PersistToolOutput(ctx context.Context, agentID, tool, data string) (runtime.ToolOutput, error) {
	if b == nil || b.app == nil {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputFailed, "node broker is not configured")
	}
	if len(data) == 0 {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputFailed, "tool output is empty")
	}
	agent, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return runtime.ToolOutput{}, internal(err)
	}
	if !found {
		return runtime.ToolOutput{}, shared.NewError(shared.CodeAgentNotRunning, "agent not found: "+agentID)
	}
	node, err := b.app.resolveNodeForAgent(ctx, agent)
	if err != nil {
		return runtime.ToolOutput{}, err
	}
	if !nodeSupportsToolOutput(node) {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputUnsupported,
			"node "+node.Name+" does not support node-local tool output").
			WithHint("upgrade the node to a build that advertises toolOutput support")
	}
	timeout := b.toolOutputTimeout()
	cmdID := id.New("cmd")
	payload, err := json.Marshal(nodewire.ToolOutputWrite{
		CommandID: cmdID, AgentID: agentID, Tool: tool, Data: data, Bytes: len(data),
	})
	if err != nil {
		return runtime.ToolOutput{}, internal(err)
	}
	frame := nodewire.Frame{ID: cmdID, Type: nodewire.TypeToolOutputWrite, Payload: payload}
	// Both ends call SetReadLimit(MaxFrameBytes): reject a result that cannot
	// fit one wire frame before creating a pending command.
	raw, err := json.Marshal(frame)
	if err != nil {
		return runtime.ToolOutput{}, internal(err)
	}
	if len(raw) > nodewire.MaxFrameBytes {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputTooLarge,
			fmt.Sprintf("tool result (%d bytes serialized) exceeds the node wire frame limit (%d bytes)", len(data), nodewire.MaxFrameBytes)).
			WithHint("narrow the request or use offsetLines/maxLines pagination")
	}
	ack, err := b.sendAndWait(ctx, node.ID, agentID, frame, timeout)
	if err != nil {
		if se, ok := shared.AsError(err); ok {
			return runtime.ToolOutput{}, se
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return runtime.ToolOutput{}, shared.NewError("NODE_ACK_TIMEOUT",
				fmt.Sprintf("node did not acknowledge tool output for agent %s within %s", agentID, timeout)).
				WithRetryable()
		}
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputFailed,
			"node tool output relay failed before acknowledgement").WithRetryable()
	}
	tmpDir := strings.TrimSpace(ack.TmpDir)
	file := strings.TrimSpace(ack.File)
	if tmpDir == "" || file == "" {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputFailed,
			"node ack did not include a node-local tmpDir/file")
	}
	if file != filepath.Base(file) || file == "." || file == ".." || strings.ContainsAny(file, `/\`) {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputFailed,
			"node ack returned an invalid tool output file name")
	}
	if ack.Bytes != 0 && ack.Bytes != len(data) {
		return runtime.ToolOutput{}, shared.NewError(nodewire.CodeToolOutputFailed,
			"node ack byte count does not match the persisted result")
	}
	return runtime.ToolOutput{TmpDir: tmpDir, File: file, Bytes: len(data)}, nil
}

// toolOutputTimeout returns nodeToolOutputAckTimeout unless a test set a
// shorter seam.
func (b *nodeBroker) toolOutputTimeout() time.Duration {
	if b.toolOutputAckTimeout > 0 {
		return b.toolOutputAckTimeout
	}
	return nodeToolOutputAckTimeout
}

// modelsRefreshTimeout returns nodeModelsRefreshAckTimeout unless a test set a
// shorter seam.
func (b *nodeBroker) modelsRefreshTimeout() time.Duration {
	if b.modelsRefreshAckTimeout > 0 {
		return b.modelsRefreshAckTimeout
	}
	return nodeModelsRefreshAckTimeout
}

// nodeSupportsToolOutput reports whether a node advertised node-local
// tool-output persistence (hub.tool.output.write). Old nodes omit the field
// and are refused cleanly instead of being sent an unknown frame.
func nodeSupportsToolOutput(node shared.Node) bool {
	if len(node.Capabilities) == 0 {
		return false
	}
	var caps struct {
		ToolOutput bool `json:"toolOutput"`
	}
	if err := json.Unmarshal(node.Capabilities, &caps); err != nil {
		return false
	}
	return caps.ToolOutput
}

// nodeSupportsCompact reports whether a node advertised the additive
// hub.agent.compact capability (#54 C1b). Old nodes omit the field and are
// refused fast with runtime.ErrUnsupported instead of being sent an unknown
// frame.
func nodeSupportsCompact(node shared.Node) bool {
	if len(node.Capabilities) == 0 {
		return false
	}
	var caps struct {
		Compact bool `json:"compact"`
	}
	if err := json.Unmarshal(node.Capabilities, &caps); err != nil {
		return false
	}
	return caps.Compact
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

// ForgetSession drops the last session id remembered for agentID. The hub's
// agents.session_id column is the single source of truth: when the hub clears
// a session (reset-session, runtime switch) the broker must not resurrect the
// old id through its in-memory cache — that is how a Claude UUID once got
// handed to OpenCode (POST /api/session 400) after a runtime switch.
func (b *nodeBroker) ForgetSession(agentID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.sessions, agentID)
}

// RuntimeVersion reports the last runtime version the node reported for agentID.
func (b *nodeBroker) RuntimeVersion(agentID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.versions[agentID]
}

// ----- M6.6 ownership / fence helpers -----
//
// Every inbound ack/event/snapshot/hello is attributed to the authenticated
// nodeID of its WebSocket. Before it may touch projection/delivery state we
// check that the node still exists and is not revoked, and that the referenced
// agent exists in the DB and is placed on that node (agents.node_id == nodeID;
// archived agents are ignored). These are a couple of indexed point reads per
// frame; WS frame volume is low and correctness (no cross-node confusion) beats
// caching complexity.

// nodeFrameAllowed reports whether nodeID exists and has not been revoked.
func (b *nodeBroker) nodeFrameAllowed(nodeID string) bool {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	node, found, err := b.app.store.GetNode(ctx, nodeID)
	if err != nil || !found {
		return false
	}
	return node.RevokedAt == ""
}

// agentOwnedByNode reports whether agentID exists, is not archived, and is
// placed on nodeID (agents.node_id == nodeID).
func (b *nodeBroker) agentOwnedByNode(nodeID, agentID string) bool {
	nodeID = strings.TrimSpace(nodeID)
	agentID = strings.TrimSpace(agentID)
	if nodeID == "" || agentID == "" {
		return false
	}
	valid, err := b.snapshotEntryValid(nodeID, agentID)
	return err == nil && valid
}

// snapshotEntryValid classifies one snapshot/hello agent entry against the DB:
// valid means the agent exists, is not archived and is placed on nodeID. A nil
// error with valid=false is a definitive verdict (unknown / foreign / archived);
// err != nil is a transient lookup failure that must not be cached as invalid.
func (b *nodeBroker) snapshotEntryValid(nodeID, agentID string) (valid bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ag, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	if ag.NodeID != nodeID || ag.Status == shared.AgentArchived {
		return false, nil
	}
	return true, nil
}

// snapshotInvalidFresh reports whether a recent, unexpired "not owned by
// nodeID" verdict is cached for agentID (#83 V1).
func (b *nodeBroker) snapshotInvalidFresh(nodeID, agentID string, now time.Time) bool {
	b.snapshotNoiseMu.Lock()
	defer b.snapshotNoiseMu.Unlock()
	v, ok := b.snapshotInvalid[agentID]
	if !ok || v.nodeID != nodeID {
		return false
	}
	if now.Sub(v.at) < b.effectiveSnapshotInvalidTTLLocked() {
		return true
	}
	delete(b.snapshotInvalid, agentID)
	return false
}

func (b *nodeBroker) effectiveSnapshotInvalidTTLLocked() time.Duration {
	if b.snapshotInvalidTTL > 0 {
		return b.snapshotInvalidTTL
	}
	return nodeSnapshotInvalidTTL
}

// noteInvalidSnapshotEntry records one dropped snapshot entry: the same
// nodeID+agentID WARNs only once (later occurrences log at DEBUG). When
// cacheVerdict is true (the verdict just came from a DB lookup) the invalid
// verdict is also cached; a cache hit keeps the original TTL clock instead of
// refreshing it, so a re-assigned agent is always retried within
// nodeSnapshotInvalidTTL.
func (b *nodeBroker) noteInvalidSnapshotEntry(nodeID, agentID string, snap nodewire.AgentSnapshot, now time.Time, cacheVerdict bool) {
	key := nodeID + "\x00" + agentID
	b.snapshotNoiseMu.Lock()
	if cacheVerdict && (len(b.snapshotWarned) >= nodeSnapshotNoiseCap || len(b.snapshotInvalid) >= nodeSnapshotNoiseCap) {
		b.pruneSnapshotNoiseLocked(now)
	}
	_, warned := b.snapshotWarned[key]
	if !warned {
		b.snapshotWarned[key] = now
	}
	if cacheVerdict {
		b.snapshotInvalid[agentID] = snapshotInvalidVerdict{nodeID: nodeID, at: now}
	}
	b.snapshotNoiseMu.Unlock()
	if !warned {
		b.app.log.Warn("node snapshot entry ignored: agent not owned by node or unknown/archived",
			"nodeId", nodeID, "agentId", agentID, "status", snap.Status, "processState", snap.ProcessState)
		return
	}
	b.app.log.Debug("node snapshot entry ignored again",
		"nodeId", nodeID, "agentId", agentID, "status", snap.Status, "processState", snap.ProcessState)
}

// clearSnapshotInvalid drops a cached invalid verdict (and its warn-once mark)
// for nodeID+agentID once the agent is observed owned again, so a later
// re-assignment that becomes invalid can WARN once more.
func (b *nodeBroker) clearSnapshotInvalid(nodeID, agentID string) {
	b.snapshotNoiseMu.Lock()
	delete(b.snapshotInvalid, agentID)
	delete(b.snapshotWarned, nodeID+"\x00"+agentID)
	b.snapshotNoiseMu.Unlock()
}

// forgetSnapshotInvalid drops every cached invalid verdict / warn-once mark for
// agentID (any node). Called when the Hub assigns or moves an agent to a node
// so a fresh placement is never hidden by the short invalid-entry cache.
func (b *nodeBroker) forgetSnapshotInvalid(agentID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	suffix := "\x00" + agentID
	b.snapshotNoiseMu.Lock()
	delete(b.snapshotInvalid, agentID)
	for key := range b.snapshotWarned {
		if strings.HasSuffix(key, suffix) {
			delete(b.snapshotWarned, key)
		}
	}
	b.snapshotNoiseMu.Unlock()
}

// forgetInvalidSnapshotCache drops any cached "not owned by node" snapshot
// verdict for agentID (#83 V1). Called when the Hub assigns or moves an agent
// to a node so a fresh placement is never hidden by the short invalid cache.
func (a *App) forgetInvalidSnapshotCache(agentID string) {
	if a == nil || a.broker == nil {
		return
	}
	a.broker.forgetSnapshotInvalid(agentID)
}

// pruneSnapshotNoiseLocked drops expired entries and evicts the oldest ones
// while a map is still over nodeSnapshotNoiseCap. Caller holds snapshotNoiseMu.
func (b *nodeBroker) pruneSnapshotNoiseLocked(now time.Time) {
	ttl := b.effectiveSnapshotInvalidTTLLocked()
	for id, v := range b.snapshotInvalid {
		if now.Sub(v.at) >= ttl {
			delete(b.snapshotInvalid, id)
		}
	}
	for key, at := range b.snapshotWarned {
		if now.Sub(at) >= ttl {
			delete(b.snapshotWarned, key)
		}
	}
	for len(b.snapshotInvalid) > nodeSnapshotNoiseCap {
		oldest, oldestAt := "", time.Time{}
		for id, v := range b.snapshotInvalid {
			if oldest == "" || v.at.Before(oldestAt) {
				oldest, oldestAt = id, v.at
			}
		}
		delete(b.snapshotInvalid, oldest)
	}
	for len(b.snapshotWarned) > nodeSnapshotNoiseCap {
		oldest, oldestAt := "", time.Time{}
		for key, at := range b.snapshotWarned {
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = key, at
			}
		}
		delete(b.snapshotWarned, oldest)
	}
}

// filterSnapshotAgents validates a hello/snapshot agent list against the DB:
// only existing, non-archived agents placed on nodeID survive (deduplicated,
// first occurrence wins). Unknown / foreign / archived entries are dropped —
// they must never enter the projection or drive reconcile.
//
// #83 V1: the same node+agent WARNs only once (later occurrences are DEBUG),
// and a definitive invalid verdict is cached for nodeSnapshotInvalidTTL so the
// periodic snapshot path does not re-query GetAgent for the same entries.
func (b *nodeBroker) filterSnapshotAgents(nodeID string, agents []nodewire.AgentSnapshot) []nodewire.AgentSnapshot {
	if len(agents) == 0 {
		return nil
	}
	nodeID = strings.TrimSpace(nodeID)
	now := time.Now()
	out := make([]nodewire.AgentSnapshot, 0, len(agents))
	seen := make(map[string]bool, len(agents))
	for _, snap := range agents {
		agentID := strings.TrimSpace(snap.AgentID)
		if agentID == "" {
			continue
		}
		if seen[agentID] {
			continue
		}
		if b.snapshotInvalidFresh(nodeID, agentID, now) {
			b.noteInvalidSnapshotEntry(nodeID, agentID, snap, now, false)
			continue
		}
		valid, err := b.snapshotEntryValid(nodeID, agentID)
		if err != nil {
			// Transient lookup failure: drop this round's entry without caching
			// or WARN-spamming (the next snapshot retries the lookup).
			b.app.log.Debug("node snapshot entry skipped: agent lookup failed",
				"nodeId", nodeID, "agentId", agentID, "error", err)
			continue
		}
		if !valid {
			b.noteInvalidSnapshotEntry(nodeID, agentID, snap, now, true)
			continue
		}
		// Observed owned again: drop any stale invalid verdict / warn-once mark.
		b.clearSnapshotInvalid(nodeID, agentID)
		seen[agentID] = true
		snap.AgentID = agentID
		out = append(out, snap)
	}
	return out
}

// ----- frame ingress -----

// HandleFrame routes one frame read from a node WebSocket. It must stay
// non-blocking (no blocking channel send) so the hub WebSocket read loop keeps
// draining heartbeats/acks/events. M6.6 ownership checks perform only small
// indexed point reads and reject foreign/unknown/revoked frames before they can
// touch the projection or resolve a pending command.
func (b *nodeBroker) HandleFrame(nodeID string, frame nodewire.Frame) {
	// Fence: frames from a revoked/unknown node are dropped outright (a late
	// frame racing the revoke must not apply acks/events/snapshots).
	if !b.nodeFrameAllowed(nodeID) {
		b.app.log.Warn("node frame ignored: node unknown or revoked", "nodeId", nodeID, "type", frame.Type)
		return
	}
	// P1: accepted frames refresh the node's in-memory last-frame evidence.
	b.app.RecordNodeFrame(nodeID)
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
		// Resolve the pending command first (without removing it): an ack may
		// only settle a command that was sent to THIS node for an agent that is
		// actually owned by this node. Otherwise ignore + warn and leave the
		// pending command to timeout (never apply a foreign ack/wake result).
		b.mu.Lock()
		p, ok := b.pending[ack.CommandID]
		b.mu.Unlock()
		if !ok || p.nodeID != nodeID {
			// Node update/rollback commands are not tracked by the agent
			// broker; let the app consume their UPDATE_FAILED/success ack.
			if b.app.handleNodeUpdateAck(nodeID, ack) {
				return
			}
			// Late ack after timeout, or from a replaced connection: ignore.
			return
		}
		if p.agentID != "" && !b.agentOwnedByNode(nodeID, p.agentID) {
			b.app.log.Warn("node ack ignored: agent not owned by node or archived",
				"nodeId", nodeID, "agentId", p.agentID, "commandId", ack.CommandID, "frameType", p.frameType)
			return
		}
		b.mu.Lock()
		p, ok = b.pending[ack.CommandID]
		if ok && p.nodeID == nodeID {
			delete(b.pending, ack.CommandID)
			b.applyAckCommandLocked(p.agentID, nodeID, ack, p.frameType, p.processStateAtSend)
		}
		b.mu.Unlock()
		b.flushRuntimeStarts()
		if !ok {
			return
		}
		select {
		case p.ch <- ack:
		default:
		}
	case nodewire.TypeNodePong:
		// P1 active-probe reply: pure in-memory connection evidence (the hub
		// ingress already checked the frame epoch before routing here).
		var p nodewire.NodePong
		if err := json.Unmarshal(frame.Payload, &p); err != nil {
			b.app.log.Warn("node pong payload invalid", "nodeId", nodeID, "error", err)
			return
		}
		b.app.RecordNodePong(nodeID, p)
	case nodewire.TypeNodeSnapshot:
		var snap nodewire.Snapshot
		if err := json.Unmarshal(frame.Payload, &snap); err != nil {
			b.app.log.Warn("node snapshot payload invalid", "nodeId", nodeID, "error", err)
			return
		}
		// Drop entries that are unknown / foreign / archived before the
		// replace-all apply, so an over-reporting node cannot claim agents of
		// another node or fabricate projection rows.
		b.applySnapshot(nodeID, b.filterSnapshotAgents(nodeID, snap.Agents))
	case nodewire.TypeNodeEvent:
		var we nodewire.AgentEvent
		if err := json.Unmarshal(frame.Payload, &we); err != nil {
			b.app.log.Warn("node agent event payload invalid", "nodeId", nodeID, "error", err)
			return
		}
		if we.AgentID == "" || we.Type == "" {
			return
		}
		if !b.agentOwnedByNode(nodeID, we.AgentID) {
			b.app.log.Warn("node agent event ignored: agent not owned by node or unknown/archived",
				"nodeId", nodeID, "agentId", we.AgentID, "type", we.Type)
			return
		}
		eventTurnActive := (*bool)(nil)
		switch we.Type {
		case runtime.EventTurnStarted:
			eventTurnActive = boolPtrFlag(true)
		case runtime.EventTurnFinished:
			eventTurnActive = boolPtrFlag(false)
		}
		if we.SessionID != "" || we.RuntimeVersion != "" || we.BootID != "" || eventTurnActive != nil || we.TurnRev > 0 {
			b.mu.Lock()
			b.resetNodeBootLocked(nodeID, we.BootID)
			if eventTurnActive != nil || we.TurnRev > 0 || we.BootID != "" {
				b.upsertProjectionLocked(nodeID, we.AgentID, func(p *nodeAgentProjection) {
					applyTurnActiveLocked(p, eventTurnActive, we.TurnToken, we.BootID, we.TurnRev, we.EventSeq)
				})
			}
			if we.SessionID != "" {
				b.sessions[we.AgentID] = we.SessionID
			}
			if we.RuntimeVersion != "" {
				b.versions[we.AgentID] = we.RuntimeVersion
			}
			b.upsertProjectionLocked(nodeID, we.AgentID, func(p *nodeAgentProjection) {
				if we.SessionID != "" {
					p.SessionID = we.SessionID
				}
				if we.RuntimeVersion != "" {
					p.RuntimeVersion = we.RuntimeVersion
				}
			})
			b.mu.Unlock()
		}
		// Both nodewire.AgentEvent and runtime.Event are the neutral
		// protocol.Event: conversion carries every shared field by construction.
		ev := runtime.Event(we)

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

// snapshotProcessStateLocked returns the node-reported processState for one agent on
// one node, or "" when unknown. Caller holds b.mu.
func (b *nodeBroker) snapshotProcessStateLocked(nodeID, agentID string) string {
	return b.snapshots[nodeID][agentID].ProcessState
}

func (b *nodeBroker) sendAndWait(ctx context.Context, nodeID, agentID string, frame nodewire.Frame, timeout time.Duration) (nodewire.Ack, error) {
	if frame.ID == "" {
		return nodewire.Ack{}, internal(fmt.Errorf("node frame %s has no command id", frame.Type))
	}
	ch := make(chan nodewire.Ack, 1)
	b.mu.Lock()
	b.pending[frame.ID] = nodePending{nodeID: nodeID, agentID: agentID, frameType: frame.Type,
		processStateAtSend: b.snapshotProcessStateLocked(nodeID, agentID), ch: ch}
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
		subject := "for node " + nodeID
		if agentID != "" {
			subject = "for agent " + agentID
		}
		return nodewire.Ack{}, shared.NewError(shared.CodeNodeAckTimeout,
			fmt.Sprintf("node did not acknowledge %s %s within %s", frame.Type, subject, timeout)).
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
// own MCP token (TokenEnv -> Token) and the four per-agent git identity fields
// (GIT_AUTHOR_NAME/EMAIL, GIT_COMMITTER_NAME/EMAIL as the additive
// gitAuthor*/gitCommitter* wire fields; empty committer falls back to author)
// are forwarded.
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
	gitAuthorName := strings.TrimSpace(spec.Env["GIT_AUTHOR_NAME"])
	gitAuthorEmail := strings.TrimSpace(spec.Env["GIT_AUTHOR_EMAIL"])
	gitCommitterName := strings.TrimSpace(spec.Env["GIT_COMMITTER_NAME"])
	if gitCommitterName == "" {
		gitCommitterName = gitAuthorName
	}
	gitCommitterEmail := strings.TrimSpace(spec.Env["GIT_COMMITTER_EMAIL"])
	if gitCommitterEmail == "" {
		gitCommitterEmail = gitAuthorEmail
	}
	shared := spec.AgentSpec
	shared.TokenEnv = tokenEnv
	return nodewire.AgentSpec{
		AgentSpec:         shared,
		Token:             token,
		GitAuthorName:     gitAuthorName,
		GitAuthorEmail:    gitAuthorEmail,
		GitCommitterName:  gitCommitterName,
		GitCommitterEmail: gitCommitterEmail,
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

// ----- M6.4 snapshot projection / implicit wake -----

// applySnapshot replaces the full in-memory agent projection of one node
// (node.hello.Agents and node.agent.snapshot are both replace-all views; an
// empty list clears every previously reported agent for that node).
func (b *nodeBroker) applySnapshot(nodeID string, agents []nodewire.AgentSnapshot) {
	b.applySnapshotWithBoot(nodeID, "", agents)
}

func (b *nodeBroker) applySnapshotWithBoot(nodeID, bootID string, agents []nodewire.AgentSnapshot) {
	defer b.flushRuntimeStarts()
	b.mu.Lock()
	defer b.mu.Unlock()
	bootID = strings.TrimSpace(bootID)
	if bootID == "" {
		for _, snap := range agents {
			if id := strings.TrimSpace(snap.BootID); id != "" {
				bootID = id
				break
			}
		}
	}
	b.resetNodeBootLocked(nodeID, bootID)
	b.applySnapshotLocked(nodeID, agents)
}

// resetNodeBootLocked resets a node's in-memory projection when its process
// BootID changes (node restart): old EventSeq/TurnActive/TurnToken ordering
// must not leak into the new process. Same/empty BootID is a no-op.
func (b *nodeBroker) resetNodeBootLocked(nodeID, bootID string) {
	bootID = strings.TrimSpace(bootID)
	if nodeID == "" {
		return
	}
	if b.nodeBoot == nil {
		b.nodeBoot = map[string]string{}
	}
	old := strings.TrimSpace(b.nodeBoot[nodeID])
	if bootID == "" {
		// New-BootID -> legacy/old-node downgrade: reset the node projection
		// and forget the boot so subsequent legacy frames use legacy rules.
		if old != "" {
			delete(b.snapshots, nodeID)
			delete(b.nodeBoot, nodeID)
		}
		return
	}
	if old != bootID {
		// Includes legacy (old=="") -> new BootID upgrade: the new process
		// boot takes over and clears old EventSeq/TurnSeq ordering.
		delete(b.snapshots, nodeID)
	}
	b.nodeBoot[nodeID] = bootID
}

func boolPtrFlag(v bool) *bool { return &v }

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func (b *nodeBroker) applySnapshotLocked(nodeID string, agents []nodewire.AgentSnapshot) {
	if b.snapshots == nil {
		b.snapshots = map[string]map[string]nodeAgentProjection{}
	}
	old := b.snapshots[nodeID]
	next := make(map[string]nodeAgentProjection, len(agents))
	for _, snap := range agents {
		agentID := strings.TrimSpace(snap.AgentID)
		if agentID == "" {
			continue
		}
		prev := old[agentID] // zero value when unknown
		bootID := strings.TrimSpace(snap.BootID)
		if bootID == "" {
			bootID = strings.TrimSpace(b.nodeBoot[nodeID])
		}
		if bootID != "" && prev.BootID != "" && prev.BootID != bootID {
			prev = nodeAgentProjection{}
		}
		ps := strings.TrimSpace(snap.ProcessState)
		isStopSleep := ps == nodewire.ProcessStateStopped || ps == nodewire.ProcessStateSleeping
		turnRev := snap.TurnRev
		turnSeq := snap.EventSeq
		// Staleness: within a versioned boot (TurnRev>0), an older or
		// rev-less snapshot is stale. Legacy projections (no TurnRev) use
		// EventSeq when both sides carry one; unversioned legacy frames
		// (seq=0) are accepted so old nodes can still converge stop->active.
		stale := false
		if prev.TurnRev > 0 {
			if turnRev == 0 || turnRev < prev.TurnRev {
				stale = true
			} else if turnRev == prev.TurnRev && turnSeq < prev.TurnSeq {
				stale = true
			}
		} else if prev.TurnSeq > 0 && turnSeq > 0 && turnSeq < prev.TurnSeq {
			stale = true
		}
		// lastAppliedSeq/mode can advance (deliver ack) without changing
		// TurnRev/EventSeq; an older snapshot must not roll them back.
		if !stale && snap.LastAppliedSeq < prev.LastAppliedSeq {
			stale = true
		}
		if stale {
			// Discard the entire stale snapshot: no field writes, no forced
			// process/turn cleanup, no TurnRev bump.
			next[agentID] = prev
			if prev.SessionID != "" {
				b.sessions[agentID] = prev.SessionID
			}
			continue
		}
		turnActive := cloneBoolPtr(snap.TurnActive)
		turnToken := strings.TrimSpace(snap.TurnToken)
		if prev.TurnSeq > turnSeq {
			turnSeq = prev.TurnSeq
		}
		if turnActive != nil && !*turnActive {
			turnToken = ""
		} else if turnActive != nil && *turnActive && turnToken == "" {
			turnToken = prev.TurnToken
		}
		if prev.TurnRev > turnRev {
			turnRev = prev.TurnRev
		}
		// An explicit stopped/sleeping process clears turn state for a
		// non-stale frame; never synthesize/bump TurnRev here.
		if isStopSleep {
			turnActive = boolPtrFlag(false)
			turnToken = ""
		}
		if bootID == "" {
			bootID = prev.BootID
		}
		b.queueRuntimeStartLocked(agentID, decideRuntimeStart(prev.ProcessState, strings.TrimSpace(snap.ProcessState)))
		next[agentID] = nodeAgentProjection{
			AgentID:                  agentID,
			Status:                   snap.Status,
			ProcessState:             snap.ProcessState,
			SessionID:                snap.SessionID,
			RuntimeVersion:           prev.RuntimeVersion,
			LastAppliedSeq:           snap.LastAppliedSeq,
			LastAppliedMode:          strings.TrimSpace(snap.LastAppliedMode),
			LastAppliedDegraded:      snap.LastAppliedDegraded,
			LastAppliedDegradeReason: snap.LastAppliedDegradeReason,
			TurnActive:               turnActive,
			TurnSeq:                  turnSeq,
			TurnToken:                turnToken,
			BootID:                   bootID,
			TurnRev:                  turnRev,
			NodeID:                   nodeID,
		}
		if snap.SessionID != "" {
			b.sessions[agentID] = snap.SessionID
		} else {
			delete(b.sessions, agentID)
		}
	}
	for agentID := range old {
		if _, ok := next[agentID]; !ok {
			delete(b.sessions, agentID)
			delete(b.versions, agentID)
		}
	}
	b.snapshots[nodeID] = next
}

// HandleSnapshot consumes one node.agent.snapshot payload (full replace),
// applying the same M6.6 revocation fence + ownership filter as inbound WS
// frames (this entry point is also used by tests/tools).
func (b *nodeBroker) HandleSnapshot(nodeID string, snap nodewire.Snapshot) {
	if !b.nodeFrameAllowed(nodeID) {
		b.app.log.Warn("node snapshot ignored: node unknown or revoked", "nodeId", nodeID)
		return
	}
	b.applySnapshot(nodeID, b.filterSnapshotAgents(nodeID, snap.Agents))
}

func (b *nodeBroker) upsertProjectionLocked(nodeID, agentID string, mutate func(*nodeAgentProjection)) {
	if b.snapshots == nil {
		b.snapshots = map[string]map[string]nodeAgentProjection{}
	}
	byAgent := b.snapshots[nodeID]
	if byAgent == nil {
		byAgent = map[string]nodeAgentProjection{}
		b.snapshots[nodeID] = byAgent
	}
	p, ok := byAgent[agentID]
	if !ok {
		p = nodeAgentProjection{AgentID: agentID, NodeID: nodeID}
	}
	mutate(&p)
	byAgent[agentID] = p
}

// applyTurnActiveLocked updates TurnActive with (BootID, TurnRev) ordering.
// A versioned frame (rev>0) is authoritative over legacy frames; a legacy
// projection (no TurnRev) accepts unversioned legacy frames so old nodes can
// still converge, and orders EventSeq only when both sides carry one.
func applyTurnActiveLocked(p *nodeAgentProjection, active *bool, token, bootID string, rev, seq int64) {
	if p == nil {
		return
	}
	bootID = strings.TrimSpace(bootID)
	if bootID != "" {
		p.BootID = bootID
	}
	if rev > 0 {
		if p.TurnRev > 0 && rev < p.TurnRev {
			return
		}
		p.TurnRev = rev
		if seq > p.TurnSeq {
			p.TurnSeq = seq
		}
	} else if p.TurnRev > 0 {
		// Unversioned frame on a TurnRev projection: only a newer EventSeq
		// can apply; seq=0 is stale.
		if seq == 0 || seq < p.TurnSeq {
			return
		}
		p.TurnSeq = seq
	} else {
		// Legacy/old-node frame: seq=0 carries no ordering evidence and is
		// accepted; positive seq only rejects an older positive seq.
		if seq > 0 && p.TurnSeq > 0 && seq < p.TurnSeq {
			return
		}
		if seq > p.TurnSeq {
			p.TurnSeq = seq
		}
	}
	if active != nil {
		p.TurnActive = cloneBoolPtr(active)
		if !*active {
			p.TurnToken = ""
		}
	}
	token = strings.TrimSpace(token)
	if token != "" && (p.TurnActive == nil || *p.TurnActive) {
		p.TurnToken = token
	}
}

// applyAckCommandLocked folds one node.ack into the in-memory projection:
// sessionId/runtimeVersion always; processState from Ack.ProcessState, or a
// command-kind default when an older node omits it (start/deliver→active,
// stop→stopped, cancel→unchanged). Error acks never change the process state.
func (b *nodeBroker) applyAckCommandLocked(agentID, nodeID string, ack nodewire.Ack, frameType, sentState string) {
	if agentID == "" {
		return
	}
	if frameType == nodewire.TypeToolOutputWrite {
		// Tool-output persistence is not an agent lifecycle command: its ack
		// carries only node-local tmpDir/file/bytes metadata and must not
		// create/update a runtime projection.
		return
	}
	if ack.SessionID != "" {
		b.sessions[agentID] = ack.SessionID
	}
	if ack.RuntimeVersion != "" {
		b.versions[agentID] = ack.RuntimeVersion
	}
	if ack.ErrorCode != "" || ack.Error != "" {
		return
	}
	b.resetNodeBootLocked(nodeID, ack.BootID)
	ackedAt := time.Now().UTC()
	state := strings.TrimSpace(ack.ProcessState)
	if state == "" {
		switch frameType {
		case nodewire.TypeAgentStart, nodewire.TypeAgentDeliver:
			state = nodewire.ProcessStateActive
		case nodewire.TypeAgentStop:
			state = nodewire.ProcessStateStopped
		}
	}
	b.queueRuntimeStartLocked(agentID, decideCommandRuntimeStart(frameType, sentState, b.snapshots[nodeID][agentID].ProcessState, state))
	b.upsertProjectionLocked(nodeID, agentID, func(p *nodeAgentProjection) {
		if state != "" {
			p.ProcessState = state
		}
		if ack.SessionID != "" {
			p.SessionID = ack.SessionID
		}
		if ack.RuntimeVersion != "" {
			p.RuntimeVersion = ack.RuntimeVersion
		}
		// M6.5: a successful ack echoes the applied seq (duplicate-seq acks echo
		// the row seq too); checkpoint = max seen. Snapshot frames remain the
		// full authority and are applied wholesale elsewhere.
		if ack.Seq > p.LastAppliedSeq {
			p.LastAppliedSeq = ack.Seq
			p.LastAppliedMode = strings.TrimSpace(ack.AppliedMode)
			if ack.Degraded != nil {
				p.LastAppliedDegraded = *ack.Degraded
			}
			p.LastAppliedDegradeReason = ack.DegradeReason
		}
		applyTurnActiveLocked(p, ack.TurnActive, ack.TurnToken, ack.BootID, ack.TurnRev, ack.EventSeq)
		// P1-C: successful command ack is outbound positive evidence.
		p.LastAckedAt = ackedAt
	})
}

// agentProjection returns the latest projection reported for agentID (any node).
func (b *nodeBroker) agentProjection(agentID string) (nodeAgentProjection, bool) {
	if b == nil {
		return nodeAgentProjection{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, byAgent := range b.snapshots {
		if p, ok := byAgent[agentID]; ok {
			return p, true
		}
	}
	return nodeAgentProjection{}, false
}

// autoWakeStatus reports whether the visible DB status allows an implicit wake
// on delivery. M6.6: idle/running/stalled may be woken — `stalled` means the
// process was lost (hub/node restart reconcile) but the session is resumable,
// so a delivery resumes it via hub.agent.start like an idle/sleeping agent.
// Explicit stopped/created/error/archived (and starting) are never auto-woken
// and keep the existing failure semantics.
func autoWakeStatus(status string) bool {
	switch status {
	case shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
		return true
	}
	return false
}

// preWakeForDelivery checks the M6.4 snapshot before a delivery attempt: when
// the node reports the agent process as sleeping (idle TTL) or stopped (Node
// restart, no in-memory spec) and the DB status is still runnable, send
// hub.agent.start with the DB-composed spec + DB session id — without changing
// the visible agents.status — so the following deliver lands on an active
// process. Snapshot active or unknown → no extra start.
func (b *nodeBroker) preWakeForDelivery(ctx context.Context, agentID string) error {
	if b == nil || b.app == nil {
		return nil
	}
	a := b.app
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return internal(err)
	}
	if !found || !autoWakeStatus(agent.Status) {
		return nil
	}
	p, ok := b.agentProjection(agentID)
	if !ok {
		return nil
	}
	if p.ProcessState != nodewire.ProcessStateSleeping && p.ProcessState != nodewire.ProcessStateStopped {
		return nil
	}
	return b.autoWakeAgent(ctx, agentID, "snapshot_"+p.ProcessState)
}

// wakeAfterAgentNotRunning handles a deliver ack with AGENT_NOT_RUNNING when
// the snapshot was missing or stale: wake once (same status gate, same
// per-agent serialization) and let the caller retry the deliver exactly once.
func (b *nodeBroker) wakeAfterAgentNotRunning(ctx context.Context, agentID string, lastErr error) (bool, error) {
	if b == nil || b.app == nil {
		return false, nil
	}
	se, ok := shared.AsError(lastErr)
	if !ok || se.Code != shared.CodeAgentNotRunning {
		return false, nil
	}
	agent, found, err := b.app.store.GetAgent(ctx, agentID)
	if err != nil {
		return false, internal(err)
	}
	if !found || !autoWakeStatus(agent.Status) {
		return false, nil
	}
	if err := b.autoWakeAgent(ctx, agentID, "agent_not_running"); err != nil {
		return false, err
	}
	return true, nil
}

// autoWakeAgent sends hub.agent.start for an agent whose visible DB status still
// allows implicit wake, without calling StartAgent and without changing
// agents.status (a stalled agent converges to idle only on runtime
// confirmation). It shares the per-agent lifecycle lock with explicit start/
// stop/restart/archive, so concurrent deliveries and manager actions issue at
// most one Spawn. Lock order: callers may hold the per-agent delivery lock; the
// lifecycle lock is always acquired after it and lifecycle helpers never take
// the delivery lock.
//
// App.autoWakeAgent delegates here; a nil broker (injected in-process runtime)
// is a no-op with the historical "not node mode" result.
func (a *App) autoWakeAgent(ctx context.Context, agentID, reason string) error {
	return a.broker.autoWakeAgent(ctx, agentID, reason)
}

func (b *nodeBroker) autoWakeAgent(ctx context.Context, agentID, reason string) error {
	if b == nil || b.app == nil {
		return nil
	}
	a := b.app
	unlock := a.lockAgentLifecycle(agentID)
	defer unlock()

	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return internal(err)
	}
	if !found {
		return shared.NewError(shared.CodeAgentNotRunning, "agent not found: "+agentID)
	}
	if !autoWakeStatus(agent.Status) {
		return shared.NewError(shared.CodeAgentNotRunning, "agent is "+agent.Status+"; not auto-waking")
	}
	// Another delivery or explicit start may have woken it before we acquired
	// the lifecycle lock.
	if b.agentProcessActive(agentID) {
		return nil
	}
	spec, serr := a.buildAgentSpec(ctx, agent)
	if serr != nil {
		return serr
	}
	// NOTE: no broker-session fallback here. The DB (agents.session_id) is the
	// single source of truth for resuming; buildAgentSpec already carries it.
	// Falling back to b.sessions could resurrect a session the hub had just
	// cleared (runtime switch / reset-session) — the failure that turned
	// Funny Sam's Claude UUID into an OpenCode "Expected a string starting
	// with ses" 400 loop.
	if err := a.runtime.Spawn(ctx, spec); err != nil {
		if se, ok := shared.AsError(err); ok && se.Code == "NODE_ACK_TIMEOUT" {
			return shared.NewError(shared.CodeWakeTimeout,
				"wake agent "+agentID+" timed out waiting for node start ack").
				WithHint("the node may be busy or offline; retry after it reconnects").
				WithRetryable()
		}
		return err
	}
	// The visible agents.status is intentionally left unchanged (stalled waits
	// for a runtime ready/idle confirmation). Explicit StartAgent treats an
	// active node projection as already started so it cannot spawn a duplicate.
	a.log.Info("agent auto-woke for delivery", "agentId", agentID, "reason", reason,
		"sessionId", spec.SessionID)
	return nil
}

// agentProcessActive reports whether the node projection says this agent's
// runtime process is active.
func (b *nodeBroker) agentProcessActive(agentID string) bool {
	if b == nil {
		return false
	}
	p, ok := b.agentProjection(agentID)
	return ok && p.ProcessState == nodewire.ProcessStateActive
}

// decorateRuntimeProjection fills the M6.4 read-only projections on an Agent
// (node execution mode only; in-process unit-test runtimes keep zero values so
// the legacy API shape is unchanged): processState from the broker snapshot/ack
// projection (empty = unknown), sessionState derived (live|resumable|missing),
// nodeStatus/nodeName from the agent's node via decorateNode.
func (a *App) decorateRuntimeProjection(ctx context.Context, agent *shared.Agent) {
	if a == nil {
		return
	}
	a.broker.decorateRuntimeProjection(ctx, agent)
}

func (b *nodeBroker) decorateRuntimeProjection(ctx context.Context, agent *shared.Agent) {
	if b == nil || b.app == nil || agent == nil {
		return
	}
	a := b.app
	processState := ""
	effectiveSession := agent.SessionID
	if p, ok := b.agentProjection(agent.ID); ok {
		processState = p.ProcessState
		if p.SessionID != "" {
			effectiveSession = p.SessionID
		}
	}
	agent.ProcessState = processState
	agent.SessionState = deriveSessionState(processState, effectiveSession)
	if nodeID := strings.TrimSpace(agent.NodeID); nodeID != "" {
		if node, found, err := a.store.GetNode(ctx, nodeID); err == nil && found {
			dn := a.decorateNode(node, time.Now().UTC())
			agent.NodeStatus = dn.Status
			agent.NodeName = dn.Name
		}
	}
	// P1-C read-only bidirectional channel health projection (in-memory derived
	// from node evidence + broker projection + DB status; never persisted).
	agent.Health = a.ChannelHealthForAgent(*agent, time.Now().UTC())
}

// deriveSessionState maps (node process state, known session id) to the M6.4
// sessionState projection: active+session=live; sleeping/stopped (or unknown
// process state) + session=resumable; no session=missing.
func deriveSessionState(processState, sessionID string) string {
	if strings.TrimSpace(sessionID) == "" {
		return shared.SessionStateMissing
	}
	if processState == nodewire.ProcessStateActive {
		return shared.SessionStateLive
	}
	return shared.SessionStateResumable
}
