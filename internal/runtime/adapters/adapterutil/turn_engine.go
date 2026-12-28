package adapterutil

import (
	"strings"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// DefaultTurnQueueLimit bounds the adapter-side follow-up queue when the
// adapter config does not override limits.followupQueueMax (D2 §4).
const DefaultTurnQueueLimit = 8

// DefaultMaxOrphanSteers bounds the steers carried across a finished turn into
// the implicit-turn fallback.
const DefaultMaxOrphanSteers = 8

const defaultQueueFullMessage = "too many queued sends; wait for the current turn to finish"

// SteerResult reports how an adapter handled a steer injection into the active
// turn.
type SteerResult int

const (
	// SteerApplied means the steer was written into the active turn. TurnEngine
	// records it as pending and emits the ok send_result with appliedMode
	// "steer".
	SteerApplied SteerResult = iota
	// SteerRejected means the adapter emitted a terminal failure send_result
	// for the steer; TurnEngine stops processing it.
	SteerRejected
	// SteerUnavailable means the steer could not be injected right now (for
	// example the vendor process write failed); TurnEngine falls through to the
	// normal queue / new-turn path.
	SteerUnavailable
	// SteerDeferred means the host owns the steer asynchronously (for example a
	// vendor RPC): it neither records the steer nor emits a send_result; the
	// host emits the result when the vendor responds.
	SteerDeferred
)

// IdleSteerPolicy controls how a steer that arrives with no active turn is
// handled.
type IdleSteerPolicy int

const (
	// IdleSteerDegrade applies an idle steer as a fresh followup turn with an
	// explicit agent-idle degradation (Claude/OpenCode).
	IdleSteerDegrade IdleSteerPolicy = iota
	// IdleSteerReject rejects an idle steer with IdleSteerRejectCode /
	// IdleSteerRejectMessage (Codex requires an active turn for turn/steer).
	IdleSteerReject
)

// Turn is the engine-owned state of one active turn.
type Turn struct {
	RequestID  string
	StartedAt  time.Time
	Implicit   bool
	TextSeen   bool
	SteerCount int
	// TurnID is the vendor-assigned turn identifier when the runtime exposes
	// one (Codex); it stays empty until the vendor reports it.
	TurnID string
	// AppliedAs is the applied mode reported by this turn's send_result
	// ("followup" or "steer").
	AppliedAs string
	// Degraded records that this turn came from an idle steer degraded to
	// followup; the acknowledgment carries degradeReason "agent-idle".
	Degraded bool
	// StartReported records whether this turn's ok send_result has already
	// been emitted (queued sends are acknowledged when queued).
	StartReported bool
	// Started records whether the vendor accepted the turn start. It is true
	// for non-deferred turns and becomes true on AckTurnStart for deferred
	// turns; a deferred turn is active but not started until then.
	Started bool
	// PendingSteers are the request ids of steers injected into this turn that
	// have not yet been consumed by a terminal result. They become orphan
	// steers when the turn ends.
	PendingSteers []string
	// Usage is the turn's token usage, assigned once from the terminal result
	// (never accumulated, so duplicate result lines cannot double count).
	Usage map[string]any

	timer *time.Timer
}

// QueuedSend is one adapter-side queued follow-up.
type QueuedSend struct {
	Cmd       adapterproto.Inbound
	AppliedAs string
	// Degraded echoes that the queued send was an idle steer degraded to
	// followup, so its acknowledgment and turn keep the degradation marker.
	Degraded bool
}

// TurnEmitter is the narrow frame-emission surface TurnEngine drives.
// *Emitter implements it.
type TurnEmitter interface {
	SendResult(requestID string, ok bool, appliedMode string, degraded bool, errCode, errMsg string)
	SendResultWithDegrade(requestID string, ok bool, appliedMode string, degraded bool, degradeReason, errCode, errMsg string)
	CancelResult(requestID string, ok, cancelled bool, errCode, errMsg string)
	Event(name string, data map[string]any)
}

// TurnHost is the adapter-specific side of TurnEngine: vendor process I/O,
// frame details outside the standard delivery/turn contract, and adapter
// bookkeeping. TurnEngine owns the queue, active turn, steer/cancel decisions,
// timers and standard result/event frames.
type TurnHost interface {
	// BeginTurn delivers cmd to the vendor runtime as a new turn. It returns
	// true when the turn was accepted; false when delivery failed and the host
	// already emitted the failure send_result.
	BeginTurn(cmd adapterproto.Inbound) bool
	// InjectSteer writes cmd into the active turn. A SteerApplied result is
	// recorded and acknowledged by TurnEngine; SteerRejected means the host
	// already emitted the failure result; SteerUnavailable falls through to
	// the queue/new-turn path.
	InjectSteer(turn *Turn, cmd adapterproto.Inbound) SteerResult
	// AbandonActiveTurn stops the vendor work of the active turn before the
	// engine emits its terminal turn.end (for example drop the process).
	AbandonActiveTurn(turn *Turn)
	// TurnFinished is called once the active turn has been cleared and before
	// its terminal events are emitted.
	TurnFinished(turn *Turn)
	// Logf writes adapter diagnostics.
	Logf(format string, args ...any)
}

// TurnEngineConfig configures a TurnEngine.
type TurnEngineConfig struct {
	// QueueLimit bounds the queued follow-up sends; <= 0 uses
	// DefaultTurnQueueLimit.
	QueueLimit int
	// QueueFullMessage is the QUEUE_FULL error message.
	QueueFullMessage string
	// TurnTimeout arms the active turn's timeout timer; <= 0 disables it.
	TurnTimeout time.Duration
	// MaxOrphanSteers bounds steers carried across a finished turn; <= 0 uses
	// DefaultMaxOrphanSteers.
	MaxOrphanSteers int
	// IdleSteerPolicy selects degradation or rejection for an idle steer.
	// Defaults to IdleSteerDegrade.
	IdleSteerPolicy IdleSteerPolicy
	// IdleSteerRejectCode and IdleSteerRejectMessage are the failure
	// send_result emitted for an idle steer when IdleSteerPolicy is
	// IdleSteerReject.
	IdleSteerRejectCode    string
	IdleSteerRejectMessage string
	// RequireStartedTurnForSteer makes a steer that arrives while the active
	// turn's deferred start is still unacknowledged (DeferTurnStart without
	// AckTurnStart yet) follow the idle-steer path (degrade to followup or
	// reject) instead of being injected into the pending turn.
	RequireStartedTurnForSteer bool
	// DeferTurnStart hands turn-start framing to the host: after BeginTurn
	// accepts, TurnEngine records the active turn but emits neither the
	// send_result nor turn.start; the host confirms with AckTurnStart or
	// FailTurnStart when the vendor start resolves and emits any vendor
	// turn.start notification itself.
	DeferTurnStart bool
	// CancelHandler, when non-nil, replaces the built-in synchronous cancel
	// with an adapter-supplied handler (for vendor runtimes whose cancel is an
	// asynchronous RPC and whose active turn ends on vendor completion).
	CancelHandler func(adapterproto.Inbound)
	// Emitter receives the standard frames; nil may be replaced by SetEmitter.
	Emitter TurnEmitter
	// Now and NewTimer are overridable for tests.
	Now      func() time.Time
	NewTimer func(time.Duration) *time.Timer
}

// TurnEngine is the shared delivery/turn state machine of an adapter driver.
// It is single-threaded like the adapter event loop and owns:
//   - the adapter-side follow-up queue (limit, FIFO, appliedAs, QUEUE_FULL),
//   - the active turn (request id, start/end, pending steers, usage, timer),
//   - busy steering vs explicit idle-steer degradation to followup,
//   - conditional cancel matching (ExpectedTurnID),
//   - dispatching the next queued send when a turn ends.
//
// Vendor protocol and process I/O stay in the TurnHost.
type TurnEngine struct {
	cfg  TurnEngineConfig
	emit TurnEmitter
	host TurnHost

	queue           []QueuedSend
	turn            *Turn
	orphanSteers    []string
	dispatchStopped bool

	// lastFinished* remembers the most recently finished turn so a late
	// AckTurnStart (vendor start response arriving after the turn ended) can
	// still acknowledge a direct send exactly once.
	lastFinishedRequest       string
	lastFinishedAppliedAs     string
	lastFinishedDegraded      bool
	lastFinishedStartReported bool
}

// NewTurnEngine builds a TurnEngine from cfg.
func NewTurnEngine(cfg TurnEngineConfig) *TurnEngine {
	if cfg.QueueLimit <= 0 {
		cfg.QueueLimit = DefaultTurnQueueLimit
	}
	if cfg.MaxOrphanSteers <= 0 {
		cfg.MaxOrphanSteers = DefaultMaxOrphanSteers
	}
	if cfg.QueueFullMessage == "" {
		cfg.QueueFullMessage = defaultQueueFullMessage
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.NewTimer == nil {
		cfg.NewTimer = time.NewTimer
	}
	emit := cfg.Emitter
	if emit == nil {
		emit = noopTurnEmitter{}
	}
	return &TurnEngine{cfg: cfg, emit: emit}
}

// SetEmitter attaches the frame emitter (adapters create it when Run starts).
func (e *TurnEngine) SetEmitter(emit TurnEmitter) {
	if emit != nil {
		e.emit = emit
	}
}

// SetHost attaches the adapter-side host.
func (e *TurnEngine) SetHost(host TurnHost) {
	e.host = host
}

// ActiveTurn returns the active turn, or nil when idle.
func (e *TurnEngine) ActiveTurn() *Turn {
	return e.turn
}

// HasActiveTurn reports whether a turn is active.
func (e *TurnEngine) HasActiveTurn() bool {
	return e.turn != nil
}

// QueueLen returns the number of queued follow-up sends.
func (e *TurnEngine) QueueLen() int {
	return len(e.queue)
}

// QueueLimit returns the effective follow-up queue bound.
func (e *TurnEngine) QueueLimit() int {
	return e.cfg.QueueLimit
}

// TimeoutChan returns the active turn's timeout channel, or nil when idle or
// the timer has been stopped. Adapters select on it in their event loop so
// timeout handling stays on the same single-threaded path as other events.
func (e *TurnEngine) TimeoutChan() <-chan time.Time {
	if e.turn == nil || e.turn.timer == nil {
		return nil
	}
	return e.turn.timer.C
}

// MarkTextSeen records that the active turn produced assistant text.
func (e *TurnEngine) MarkTextSeen() {
	if e.turn != nil {
		e.turn.TextSeen = true
	}
}

// SetUsage assigns the active turn's token usage. It replaces any previous
// value instead of accumulating, so duplicate terminal result lines cannot
// double count.
func (e *TurnEngine) SetUsage(usage map[string]any) {
	if e.turn != nil {
		e.turn.Usage = usage
	}
}

// HandleSend processes one validated send command. mode must be "followup",
// "steer" or "" (treated as followup); the adapter validates mode and text
// first so its protocol error codes/ordering stay unchanged.
func (e *TurnEngine) HandleSend(cmd adapterproto.Inbound, mode string) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "followup"
	}
	steerIdle := e.turn != nil && e.cfg.RequireStartedTurnForSteer && !e.turn.Started
	if mode == "steer" && e.turn != nil && !steerIdle {
		switch e.host.InjectSteer(e.turn, cmd) {
		case SteerRejected:
			return
		case SteerApplied:
			e.turn.PendingSteers = append(e.turn.PendingSteers, cmd.RequestID)
			e.turn.SteerCount++
			e.emit.SendResult(cmd.RequestID, true, "steer", false, "", "")
			return
		case SteerUnavailable:
			// Fall through to the queue / new-turn path.
		case SteerDeferred:
			// The host owns the asynchronous steer acknowledgment.
			return
		}
	}
	idleForSteer := e.turn == nil || steerIdle
	if mode == "steer" && idleForSteer && e.cfg.IdleSteerPolicy == IdleSteerReject {
		code := e.cfg.IdleSteerRejectCode
		if code == "" {
			code = "UNSUPPORTED_MODE"
		}
		e.emit.SendResult(cmd.RequestID, false, "", false, code, e.cfg.IdleSteerRejectMessage)
		return
	}
	degraded := mode == "steer" && idleForSteer
	if degraded {
		// Idle steer degrades to a fresh followup turn; report the degradation
		// explicitly even when the degraded send has to wait in the queue.
		e.host.Logf("idle steer %s applied as followup", cmd.RequestID)
	}
	if e.turn != nil || len(e.queue) > 0 {
		if len(e.queue) >= e.cfg.QueueLimit {
			e.emit.SendResult(cmd.RequestID, false, "", false, "QUEUE_FULL", e.cfg.QueueFullMessage)
			return
		}
		e.queue = append(e.queue, QueuedSend{Cmd: cmd, AppliedAs: "followup", Degraded: degraded})
		if degraded {
			e.emit.SendResultWithDegrade(cmd.RequestID, true, "followup", true, "agent-idle", "", "")
		} else {
			e.emit.SendResult(cmd.RequestID, true, "followup", false, "", "")
		}
		return
	}
	e.startTurn(cmd, "followup", degraded, false)
}

// HandleCancel evaluates a conditional cancel. ExpectedTurnID, when set, must
// match the active turn; a mismatch is a no-op that reports cancelled=false
// and leaves the active turn and queue untouched.
func (e *TurnEngine) HandleCancel(cmd adapterproto.Inbound) {
	if e.cfg.CancelHandler != nil {
		e.cfg.CancelHandler(cmd)
		return
	}
	active := e.turn != nil
	if expected := strings.TrimSpace(cmd.ExpectedTurnID); expected != "" && (!active || e.turn.RequestID != expected) {
		e.emit.CancelResult(cmd.RequestID, true, false, "", "")
		return
	}
	e.emit.CancelResult(cmd.RequestID, true, active, "", "")
	if !active {
		return
	}
	e.host.AbandonActiveTurn(e.turn)
	e.FinishTurn("cancelled", nil, "")
}

// FinishTurn ends the active turn, emits its terminal events and dispatches
// the next queued send. It is a no-op when no turn is active.
func (e *TurnEngine) FinishTurn(reason string, errInfo map[string]any, fallbackText string) {
	t := e.turn
	if t == nil {
		return
	}
	e.stopTurnTimer(t)
	e.turn = nil
	e.rememberFinished(t)
	e.host.TurnFinished(t)
	e.recordOrphanSteers(t)
	if fallbackText != "" && !t.TextSeen {
		e.emit.Event("text", map[string]any{"text": fallbackText})
	}
	if errInfo != nil {
		e.emit.Event("error", errInfo)
	}
	data := map[string]any{
		"reason":     reason,
		"requestId":  t.RequestID,
		"durationMs": e.cfg.Now().Sub(t.StartedAt).Milliseconds(),
	}
	if t.SteerCount > 0 {
		data["steers"] = t.SteerCount
	}
	if len(t.Usage) > 0 {
		data["usage"] = t.Usage
	}
	e.emit.Event("turn.end", data)
	e.dispatchIfAllowed()
}

// FinishTurnData ends the active turn and emits turn.end with the supplied
// adapter-specific payload instead of the standard engine shape. It is for
// adapters whose vendor turn.end carries protocol-specific fields (Codex).
func (e *TurnEngine) FinishTurnData(data map[string]any) {
	t := e.turn
	if t == nil {
		return
	}
	e.stopTurnTimer(t)
	e.turn = nil
	e.rememberFinished(t)
	e.host.TurnFinished(t)
	e.recordOrphanSteers(t)
	e.emit.Event("turn.end", data)
	e.dispatchIfAllowed()
}

// AckTurnStart reports that the vendor accepted a deferred turn start. It
// emits the ok send_result once, unless the turn was queued and already
// acknowledged. A late acknowledgment for the most recently finished turn is
// still emitted once, matching the vendor start response racing turn end.
func (e *TurnEngine) AckTurnStart(requestID string) {
	if t := e.turn; t != nil && t.RequestID == requestID {
		t.Started = true
		if t.StartReported {
			return
		}
		t.StartReported = true
		e.emitStartResult(t.RequestID, t.AppliedAs, t.Degraded)
		return
	}
	if e.lastFinishedRequest == requestID && !e.lastFinishedStartReported {
		e.lastFinishedStartReported = true
		e.emitStartResult(requestID, e.lastFinishedAppliedAs, e.lastFinishedDegraded)
	}
}

// FailTurnStart reports that a deferred turn start failed. It emits the
// failure send_result, clears the active turn when it matches requestID and
// dispatches the next queued send.
func (e *TurnEngine) FailTurnStart(requestID, errCode, errMsg string) {
	e.emit.SendResult(requestID, false, "", false, errCode, errMsg)
	if t := e.turn; t != nil && t.RequestID == requestID {
		e.stopTurnTimer(t)
		e.turn = nil
		e.host.TurnFinished(t)
		e.dispatchIfAllowed()
	}
}

// StopDispatching stops TurnEngine from starting queued sends when turns end
// (used while an adapter is shutting down).
func (e *TurnEngine) StopDispatching() {
	e.dispatchStopped = true
}

// StopTurnTimer stops the active turn's timeout timer without finishing the
// turn. It is used when an adapter's own start-ack timeout fires for a turn
// that is already running.
func (e *TurnEngine) StopTurnTimer() {
	if e.turn == nil {
		return
	}
	e.stopTurnTimer(e.turn)
	e.turn.timer = nil
}

// ResetTurnTimer stops and re-arms the active turn's timeout timer from now.
// Adapters whose timeout is an inactivity budget call it on meaningful
// progress (and when a deferred turn start is acknowledged) so the turn stays
// alive. The replaced timer is stopped and drained, so a stale firing can
// never trigger a timeout for the turn.
func (e *TurnEngine) ResetTurnTimer() {
	if e.turn == nil {
		return
	}
	e.stopTurnTimer(e.turn)
	e.turn.timer = e.newTimer()
}

// BeginImplicitTurn starts a turn for the oldest orphan steer (a steer that
// was injected into a previous turn but whose result never consumed it). It
// returns false when a turn is already active or no orphan steers remain.
func (e *TurnEngine) BeginImplicitTurn() bool {
	if e.turn != nil || len(e.orphanSteers) == 0 {
		return false
	}
	id := e.orphanSteers[0]
	e.orphanSteers = e.orphanSteers[1:]
	e.turn = &Turn{
		RequestID: id,
		StartedAt: e.cfg.Now(),
		Implicit:  true,
		Started:   true,
		timer:     e.newTimer(),
	}
	e.emit.Event("turn.start", map[string]any{"requestId": id})
	return true
}

func (e *TurnEngine) startTurn(cmd adapterproto.Inbound, appliedAs string, degraded, alreadyReported bool) bool {
	if !e.host.BeginTurn(cmd) {
		return false
	}
	e.orphanSteers = nil
	e.turn = &Turn{
		RequestID:     cmd.RequestID,
		StartedAt:     e.cfg.Now(),
		AppliedAs:     appliedAs,
		Degraded:      degraded,
		StartReported: alreadyReported,
		Started:       !e.cfg.DeferTurnStart,
		timer:         e.newTimer(),
	}
	if !e.cfg.DeferTurnStart {
		if !alreadyReported {
			e.emitStartResult(cmd.RequestID, appliedAs, degraded)
		}
		e.emit.Event("turn.start", map[string]any{"requestId": cmd.RequestID})
	}
	return true
}

func (e *TurnEngine) emitStartResult(requestID, appliedAs string, degraded bool) {
	if degraded {
		e.emit.SendResultWithDegrade(requestID, true, appliedAs, true, "agent-idle", "", "")
		return
	}
	e.emit.SendResult(requestID, true, appliedAs, false, "", "")
}

func (e *TurnEngine) rememberFinished(t *Turn) {
	e.lastFinishedRequest = t.RequestID
	e.lastFinishedAppliedAs = t.AppliedAs
	e.lastFinishedDegraded = t.Degraded
	e.lastFinishedStartReported = t.StartReported
}

func (e *TurnEngine) stopTurnTimer(t *Turn) {
	if t.timer == nil {
		return
	}
	if !t.timer.Stop() {
		select {
		case <-t.timer.C:
		default:
		}
	}
}

func (e *TurnEngine) recordOrphanSteers(t *Turn) {
	if len(t.PendingSteers) == 0 {
		return
	}
	e.orphanSteers = append(e.orphanSteers, t.PendingSteers...)
	if len(e.orphanSteers) > e.cfg.MaxOrphanSteers {
		e.orphanSteers = e.orphanSteers[len(e.orphanSteers)-e.cfg.MaxOrphanSteers:]
	}
}

func (e *TurnEngine) dispatchIfAllowed() {
	if e.dispatchStopped {
		return
	}
	e.dispatchNextQueued()
}

func (e *TurnEngine) dispatchNextQueued() {
	for e.turn == nil && len(e.queue) > 0 {
		next := e.queue[0]
		e.queue = e.queue[1:]
		e.startTurn(next.Cmd, next.AppliedAs, next.Degraded, true)
	}
}

func (e *TurnEngine) newTimer() *time.Timer {
	if e.cfg.TurnTimeout <= 0 {
		return nil
	}
	return e.cfg.NewTimer(e.cfg.TurnTimeout)
}

type noopTurnEmitter struct{}

func (noopTurnEmitter) SendResult(string, bool, string, bool, string, string) {}
func (noopTurnEmitter) SendResultWithDegrade(string, bool, string, bool, string, string, string) {
}
func (noopTurnEmitter) CancelResult(string, bool, bool, string, string) {}
func (noopTurnEmitter) Event(string, map[string]any)                    {}
