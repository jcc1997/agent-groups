package node

import (
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

// AgentRuntimeState is the Node's single source of truth for one agent's
// runtime protocol state (#13 B4 N1). It owns the per-agent fields
// (processState / sessionID / turnActive / activeTurnToken / turnRev /
// lastApplied*) together with every transition between them and the read-only
// views Snapshot / HealthDigest / ack stamping consume.
//
// Ownership rules:
//   - the Executor never mutates these fields directly: every change goes
//     through a transition method below;
//   - the type holds no lock of its own. Callers hold the Executor's mutex
//     (e.mu) across each transition, so the existing lock order and the
//     out-of-lock backend.State() calls are unchanged;
//   - a nil *AgentRuntimeState is valid for views: it means "the Node knows
//     nothing about this agent" (known=false, never "not busy").
type AgentRuntimeState struct {
	turnRev      int64
	spec         runtime.AgentSpec
	hasSpec      bool
	sessionID    string
	processState string
	turnActive   bool
	// activeTurnToken identifies the currently active turn (empty when no
	// turn is active or before the first turn.started event). Hub cancel
	// retries carry ExpectedTurnToken so they never cancel a newer turn.
	activeTurnToken string
	lastAppliedSeq  int64
	lastAppliedMode string
	// Last application's degraded metadata is checkpointed with the seq so
	// replay/duplicate acks preserve the original interrupt outcome instead of
	// re-interpreting an applied followup as a fresh degraded accept.
	lastAppliedDegraded      bool
	lastAppliedDegradeReason string
}

// ---------------------------------------------------------------------------
// Transitions (caller holds e.mu)
// ---------------------------------------------------------------------------

// MarkStarted records a successful hub.agent.start: the resolved spec is
// cached (it carries the requested SessionID for SpecReuseCompatible, so an
// empty reset-session spec restarts while a repeated original start reuses),
// the live session is adopted, any observed turn is cleared and the agent is
// active again.
func (s *AgentRuntimeState) MarkStarted(spec runtime.AgentSpec, sessionID string) {
	s.spec = spec
	s.hasSpec = true
	s.sessionID = sessionID
	s.processState = nodewire.ProcessStateActive
	s.turnActive = false
	s.activeTurnToken = ""
	s.turnRev++
}

// MarkStopped records that the runtime is no longer running: hub.agent.stop,
// node revoke (StopAll) and a failed respawn after a spec-change restart all
// land here. Any observed turn is cleared, a non-empty session is kept for
// resume and the revision advances.
func (s *AgentRuntimeState) MarkStopped(sessionID string) {
	s.processState = nodewire.ProcessStateStopped
	s.turnActive = false
	s.activeTurnToken = ""
	s.turnRev++
	if sessionID != "" {
		s.sessionID = sessionID
	}
}

// MarkIdleSleeping puts an active agent to sleep after the idle TTL stopped
// its runtime. Only an active agent can sleep: any other state is left
// untouched and false is returned (the caller re-checks under e.mu).
func (s *AgentRuntimeState) MarkIdleSleeping(sessionID string) bool {
	if s.processState != nodewire.ProcessStateActive {
		return false
	}
	s.processState = nodewire.ProcessStateSleeping
	s.turnActive = false
	s.activeTurnToken = ""
	s.turnRev++
	if sessionID != "" {
		s.sessionID = sessionID
	}
	return true
}

// MarkWoken records an idle-sleep wake (deliver / compact wake path): the
// prepared spec resuming the preserved session is cached and the agent is
// active again. It deliberately leaves an observed turn alone, exactly like
// the wake path did before.
func (s *AgentRuntimeState) MarkWoken(spec runtime.AgentSpec, sessionID string) {
	s.processState = nodewire.ProcessStateActive
	s.sessionID = sessionID
	s.spec = spec
	s.spec.SessionID = sessionID
	s.hasSpec = true
	s.turnRev++
}

// ApplyDelivery records a successful delivery (hub.agent.deliver): the live
// session is adopted, a missing/sleeping process state is promoted to active,
// and the seq checkpoint advances when the delivery carries a seq. It returns
// the resulting process state and whether anything changed; the revision
// advances only on the process-state transition.
func (s *AgentRuntimeState) ApplyDelivery(sessionID string, seq int64, mode string, degraded bool, degradeReason string) (processState string, changed bool) {
	if sessionID != "" && s.sessionID != sessionID {
		s.sessionID = sessionID
		changed = true
	}
	if s.processState == "" || s.processState == nodewire.ProcessStateSleeping {
		s.processState = nodewire.ProcessStateActive
		s.turnRev++
		changed = true
	}
	if seq > 0 && seq > s.lastAppliedSeq {
		// The checkpoint (seq + applied mode) is written with the
		// session/processState update BEFORE the ack: the worker only writes
		// node.ack after this handler returns. Seq gaps are accepted in
		// arrival order (the Hub replays in ascending seq order); any later
		// lower seq is acknowledged as an already-applied duplicate.
		s.lastAppliedSeq = seq
		s.lastAppliedMode = mode
		s.lastAppliedDegraded = degraded
		s.lastAppliedDegradeReason = degradeReason
		changed = true
	}
	return s.processState, changed
}

// AdoptSession records a session id observed from the runtime (cancel ack,
// runtime events). It reports whether the stored id changed; the revision is
// not touched for a session-only observation.
func (s *AgentRuntimeState) AdoptSession(sessionID string) bool {
	if sessionID == "" || s.sessionID == sessionID {
		return false
	}
	s.sessionID = sessionID
	return true
}

// ObserveTurnStarted records an observed turn.started. Only an active agent
// owns turns; any other process state ignores the event (effective == "").
// token is the turn identity the caller derived (explicit turn id, or a
// seq-derived fallback). turnChanged reports that turnActive flipped (callers
// re-publish the snapshot); changed reports any mutation (the revision
// advances exactly then).
func (s *AgentRuntimeState) ObserveTurnStarted(token string) (effective string, turnChanged, changed bool) {
	if s.processState != nodewire.ProcessStateActive {
		return "", false, false
	}
	if !s.turnActive {
		s.turnActive = true
		turnChanged = true
		changed = true
	}
	if s.activeTurnToken != token {
		s.activeTurnToken = token
		changed = true
	}
	if changed {
		s.turnRev++
	}
	return token, turnChanged, changed
}

// ClearTurn clears the observed active turn (turn.finished, fatal, or a
// status/ready reconcile that confirmed the backend has no active turn). It
// reports whether a turn was actually cleared, advancing the revision.
func (s *AgentRuntimeState) ClearTurn() bool {
	if !s.turnActive {
		return false
	}
	s.turnActive = false
	s.activeTurnToken = ""
	s.turnRev++
	return true
}

// ---------------------------------------------------------------------------
// Views (read-only; safe with a nil receiver)
// ---------------------------------------------------------------------------

// AgentRuntimeView is the read-only projection of one agent's runtime state:
// the fields Snapshot / HealthDigest / ack stamping consume, with the derived
// invariants applied (TurnToken is only reported while a turn is active).
type AgentRuntimeView struct {
	// Present is false when the Node holds no state entry for the agent.
	Present    bool
	SessionID  string
	TurnActive bool
	TurnToken  string
	TurnRev    int64

	ProcessState string
	HasSpec      bool
	Spec         runtime.AgentSpec

	LastAppliedSeq           int64
	LastAppliedMode          string
	LastAppliedDegraded      bool
	LastAppliedDegradeReason string
}

// View returns the read-only projection of s.
func (s *AgentRuntimeState) View() AgentRuntimeView {
	if s == nil {
		return AgentRuntimeView{}
	}
	v := AgentRuntimeView{
		Present:                  true,
		SessionID:                s.sessionID,
		TurnActive:               s.turnActive,
		TurnRev:                  s.turnRev,
		ProcessState:             s.processState,
		HasSpec:                  s.hasSpec,
		Spec:                     s.spec,
		LastAppliedSeq:           s.lastAppliedSeq,
		LastAppliedMode:          s.lastAppliedMode,
		LastAppliedDegraded:      s.lastAppliedDegraded,
		LastAppliedDegradeReason: s.lastAppliedDegradeReason,
	}
	if s.turnActive {
		v.TurnToken = s.activeTurnToken
	}
	return v
}

// ActiveTurn is the unified active-turn view: whether a turn is observed
// active, its token (empty unless active), the state revision, and whether
// the agent is known at all. A nil state reports known=false so callers never
// mistake "unknown" for "not busy".
func (s *AgentRuntimeState) ActiveTurn() (active bool, token string, rev int64, known bool) {
	if s == nil {
		return false, "", 0, false
	}
	if !s.turnActive {
		return false, "", s.turnRev, true
	}
	return true, s.activeTurnToken, s.turnRev, true
}

// CachedSpec reports the cached runtime spec (the in-memory copy carrying the
// agent's own MCP token) and whether one is present.
func (s *AgentRuntimeState) CachedSpec() (runtime.AgentSpec, bool) {
	if s == nil || !s.hasSpec {
		return runtime.AgentSpec{}, false
	}
	return s.spec, true
}

// ProcessState returns the observed process state ("" when unknown).
func (s *AgentRuntimeState) ProcessState() string {
	if s == nil {
		return ""
	}
	return s.processState
}

// Session returns the last known runtime session id ("" when unknown).
func (s *AgentRuntimeState) Session() string {
	if s == nil {
		return ""
	}
	return s.sessionID
}

// Revision returns the state revision (turnRev) used by the Hub to order
// observations.
func (s *AgentRuntimeState) Revision() int64 {
	if s == nil {
		return 0
	}
	return s.turnRev
}

// IsActive reports whether the observed process state is active.
func (s *AgentRuntimeState) IsActive() bool {
	return s != nil && s.processState == nodewire.ProcessStateActive
}

// IsSleeping reports whether the idle TTL put the agent to sleep.
func (s *AgentRuntimeState) IsSleeping() bool {
	return s != nil && s.processState == nodewire.ProcessStateSleeping
}
